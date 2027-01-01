// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/native"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
	"github.com/snello-lang/snello/compiler/version"
	"github.com/snello-lang/snello/lsp/jsonrpc"
	"github.com/snello-lang/snello/lsp/protocol"
	"github.com/snello-lang/snello/std"
)

// stdCopies is the directory, in the part of the cache a version of the
// compiler keeps, the standard library's sources are copied to for an
// editor to open a definition in; the copies are
// written with copyDirMode and copyMode, read-only, since an edit to
// one changes nothing, and made writable, copyWritable, to be replaced.
// The fence opens and closes a Markdown block of Snello code, and
// markdownMarks are the characters Markdown reads as marks, which a doc
// comment's text escapes.
const (
	stdCopies     = native.KindStd + "/src"
	copyDirMode   = 0o755
	copyMode      = 0o444
	copyWritable  = 0o644
	fenceOpen     = "```snello\n"
	fence         = "\n```"
	markdownMarks = "\\`*_{}[]<>()#+-.!|~"
	markdownCode  = "\t"
	escape        = '\\'
	packageClause = "package "
)

// answer answers the requests about the documents that waited for the
// check, in the order they came.
func (s *Server) answer() {
	for _, m := range s.queries {
		s.query(m)
	}

	s.queries = nil
}

// complete answers the completions that wait, and reports whether there were
// any. They come before the check of what changed, which they do not read:
// each runs a check of its own, at its place, and the developer is typing.
func (s *Server) complete() bool {
	var waiting []*jsonrpc.Message
	s.queries = slices.DeleteFunc(s.queries, func(m *jsonrpc.Message) bool {
		if m.Method != protocol.MethodCompletion {
			return false
		}

		waiting = append(waiting, m)
		return true
	})

	for _, m := range waiting {
		s.query(m)
	}

	return len(waiting) > 0
}

// cancel drops a request that waits and that the editor no longer wants, as
// when its document changes or a lens is scrolled out of sight, and answers
// that it was cancelled. A request already answered is passed over.
func (s *Server) cancel(m *jsonrpc.Message) {
	var p protocol.CancelParams
	if err := json.Unmarshal(m.Params, &p); err != nil {
		s.logf("%s: %v", m.Method, err)
		return
	}

	waiting := len(s.lenses) + len(s.queries)
	s.lenses = slices.DeleteFunc(s.lenses, func(r lensRequest) bool { return bytes.Equal(r.id, p.ID) })
	s.queries = slices.DeleteFunc(s.queries, func(q *jsonrpc.Message) bool { return bytes.Equal(q.ID, p.ID) })
	if len(s.lenses)+len(s.queries) < waiting {
		s.fail(p.ID, jsonrpc.RequestCancelled, "cancelled")
	}
}

// query answers one request about a document, and turns a panic in it
// into the request's error, so that a fault on a check's half-typed
// results answers the request rather than ending the server.
func (s *Server) query(m *jsonrpc.Message) {
	defer func() {
		if r := recover(); r != nil {
			s.logf("%s panicked: %v", m.Method, r)
			s.fail(m.ID, jsonrpc.InternalError, fmt.Sprintf("the server failed on this request: %v", r))
		}
	}()

	switch m.Method {
	case protocol.MethodHover:
		s.hover(m)
	case protocol.MethodDefinition:
		s.definition(m)
	case protocol.MethodDocumentSymbol:
		s.documentSymbol(m)
	case protocol.MethodWorkspaceSymbol:
		s.workspaceSymbol(m)
	case protocol.MethodReferences:
		s.references(m)
	case protocol.MethodImplementation:
		s.implementation(m)
	case protocol.MethodCodeLens:
		s.codeLens(m)
	case protocol.MethodCodeAction:
		s.codeAction(m)
	case protocol.MethodPrepareRename:
		s.prepareRename(m)
	case protocol.MethodRename:
		s.rename(m)
	case protocol.MethodCompletion:
		s.completion(m)
	case protocol.MethodRunnables:
		s.runnables(m)
	case protocol.MethodFormatting:
		s.formatting(m)
	case protocol.MethodSemanticTokens:
		s.semanticTokens(m)
	}
}

// isQuery reports whether method is a request the server answers from
// its documents' checks, after the check of what changed before it.
func isQuery(method string) bool {
	switch method {
	case protocol.MethodHover, protocol.MethodDefinition, protocol.MethodDocumentSymbol, protocol.MethodWorkspaceSymbol,
		protocol.MethodReferences, protocol.MethodPrepareRename, protocol.MethodRename, protocol.MethodCompletion, protocol.MethodRunnables,
		protocol.MethodSemanticTokens, protocol.MethodImplementation, protocol.MethodCodeAction:
		return true
	}

	return false
}

// hover answers a hover: the declaration of the name under the cursor,
// as the checker types it, with its doc comment below it, a package's
// with the package's own, as snello doc gives it, on its name, its
// import's path or the package clause; or the type of the expression
// one of whose tokens is under it; or nothing.
func (s *Server) hover(m *jsonrpc.Message) {
	v, src, t, ok := s.targetOf(m)
	if !ok {
		return
	}

	if t == nil || t.obj == nil && t.typ == nil && t.pkg == nil && t.builtin == nil {
		s.reply(m.ID, nil)
		return
	}

	var text, doc string
	switch pn, _ := t.obj.(*types.PkgName); {
	case t.builtin != nil:
		text, doc = t.builtin.decl, t.builtin.doc
	case pn != nil && pn.Imported() != nil:
		text, doc = types.ObjectString(pn, nil), v.packageDoc(pn.Imported())
	case t.obj != nil:
		text, doc = v.declaration(t.obj)
	case t.pkg != nil:
		text, doc = packageClause+t.pkg.Name(), v.packageDoc(t.pkg)
		if t.pkg.Path() != "" {
			text += " (" + strconv.Quote(t.pkg.Path()) + ")"
		}
	default:
		text = t.typ.String()
	}

	if text == "" {
		s.reply(m.ID, nil)
		return
	}

	if s.markup == protocol.MarkupKindMarkdown {
		text, doc = fenceOpen+text+fence, markdownOf(doc)
	}

	if doc != "" {
		text += "\n\n" + doc
	}

	r := protocol.Range{Start: positionOf(src, t.start, s.encoding), End: positionOf(src, t.end, s.encoding)}
	s.reply(m.ID, protocol.Hover{Contents: protocol.MarkupContent{Kind: s.markup, Value: text}, Range: &r})
}

// definition answers a definition: where the name under the cursor is
// declared, in its package's file or, for the standard library's, in
// its copy in the cache, and for a name the language declares, where
// builtinFile documents it, in its copy; or nothing, for no name.
func (s *Server) definition(m *jsonrpc.Message) {
	v, _, t, ok := s.targetOf(m)
	if !ok {
		return
	}

	if t == nil || t.obj == nil && t.builtin == nil && t.pkg == nil {
		s.reply(m.ID, nil)
		return
	}

	d := t.builtin
	if b, ok := builtinOf(t.obj); ok {
		d = &b
	}

	var loc protocol.Location
	found := true
	var err error
	switch {
	case d != nil:
		loc, err = s.builtinLocation(*d)
	case t.pkg != nil:
		loc, found, err = s.packageLocation(v, t.pkg)
	default:
		loc, found, err = s.declarationOf(v, t.obj)
	}

	switch {
	case err != nil:
		s.fail(m.ID, jsonrpc.InternalError, err.Error())
	case !found:
		s.reply(m.ID, nil)
	default:
		s.reply(m.ID, loc)
	}
}

// packageLocation returns where pkg, a package the check loaded, is
// declared for a reader: the package clause of its file that carries
// its comment, or else of its first, in the order of their names, as a
// definition into the standard library opens its copy; false for a
// package with no source file in the check.
func (s *Server) packageLocation(v *view, pkg *types.Package) (protocol.Location, bool, error) {
	files := v.packageFiles(pkg)
	if len(files) == 0 {
		return protocol.Location{}, false, nil
	}

	f := files[0]
	for _, g := range files {
		if g.doc != "" {
			f = g
			break
		}
	}

	path, err := pathOfFile(token.NewFile(f.name, len(f.src)), f.src)
	if err != nil {
		return protocol.Location{}, false, err
	}

	return protocol.Location{URI: s.uriOfPath(path), Range: protocol.Range{
		Start: positionOf(f.src, f.clause, s.encoding),
		End:   positionOf(f.src, f.clause+len(pkg.Name()), s.encoding),
	}}, true, nil
}

// builtinLocation returns where builtinFile documents d: its name, in
// the document it was found in, or in the file's copy in the cache.
func (s *Server) builtinLocation(d builtinDecl) (protocol.Location, error) {
	path := d.path
	var src []byte
	var err error
	if path != "" {
		src, err = s.read(path)
	} else if src, err = std.Sources.ReadFile(builtinFile); err == nil {
		path, err = pathOfFile(token.NewFile(builtinFile, len(src)), src)
	}

	if err != nil {
		return protocol.Location{}, err
	}

	return protocol.Location{URI: s.uriOfPath(path), Range: protocol.Range{
		Start: positionOf(src, d.start, s.encoding),
		End:   positionOf(src, d.end, s.encoding),
	}}, nil
}

// declarationOf returns where obj, an object of v, is declared: the
// token of its name, in its file or in the cache's copy of the
// standard library's; false for an object the language declares.
func (s *Server) declarationOf(v *view, obj types.Object) (protocol.Location, bool, error) {
	if !obj.Pos().IsValid() {
		return protocol.Location{}, false, nil
	}

	file := v.fileOf(obj.Pos())
	if file == nil {
		return protocol.Location{}, false, nil
	}

	src, err := v.source(file.Name())
	if err != nil {
		return protocol.Location{}, false, err
	}

	path, err := pathOfFile(file, src)
	if err != nil {
		return protocol.Location{}, false, err
	}

	start := file.Offset(obj.Pos())
	_, end, ok := tokenAt(file.Name(), src, start)
	if !ok {
		end = start
	}

	return protocol.Location{URI: s.uriOfPath(path), Range: protocol.Range{
		Start: positionOf(src, start, s.encoding),
		End:   positionOf(src, end, s.encoding),
	}}, true, nil
}

// targetOf reads a request about a place in a document, and returns the
// view of the document's last check, its text as the check read it and
// what the place holds, as place does; ok is false when the request is
// refused, as it is answered already.
func (s *Server) targetOf(m *jsonrpc.Message) (v *view, src []byte, t *target, ok bool) {
	var p protocol.TextDocumentPositionParams
	if err := json.Unmarshal(m.Params, &p); err != nil {
		s.fail(m.ID, jsonrpc.InvalidParams, err.Error())
		return nil, nil, nil, false
	}

	v, src, t = s.place(p)
	return v, src, t, true
}

// place returns the view of the last check of the document p names,
// its text as the check read it, and what the place p names holds; a
// nil target for nothing or a document no check has read. builtinFile,
// which nothing checks, is answered from its text as the editor holds
// it, with no view: a name it declares or uses, whose definition is in
// the document itself.
func (s *Server) place(p protocol.TextDocumentPositionParams) (*view, []byte, *target) {
	path := pathOf(p.TextDocument.URI)
	if isBuiltinFile(path) {
		src, err := s.read(path)
		if err != nil {
			return nil, nil, nil
		}

		d, ok := builtinAt(src, offsetOf(src, p.Position, s.encoding))
		if !ok {
			return nil, src, nil
		}

		d.path = path
		return nil, src, &target{builtin: &d, start: d.start, end: d.end}
	}

	v := s.views[path]
	if v == nil || v.byPath[path] == nil {
		return nil, nil, nil
	}

	file := v.byPath[path]
	src, err := v.source(file.Name())
	if err != nil {
		return nil, nil, nil
	}

	return v, src, v.at(file, src, offsetOf(src, p.Position, s.encoding))
}

// pathOfFile returns the path of a file a check read, src its text: its
// own, or for a file of the standard library, which the compiler holds
// and the disk does not, its copy in the cache, written when the cache
// has none of this version or one that differs.
func pathOfFile(file *token.File, src []byte) (string, error) {
	if filepath.IsAbs(file.Name()) {
		return file.Name(), nil
	}

	path := stdPathOf(file.Name())
	if path == "" {
		return "", errors.New("no cache to copy the standard library's " + file.Name() + " to: " + native.CacheEnv + " is " + native.CacheOff)
	}

	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, src) {
		useStdCopies()
		return path, nil
	}

	err := writeWhole(path, src)
	useStdCopies()
	return path, err
}

// useStdCopies renews the time of this version's copies of the standard
// library in the cache, one entry of it, so that the cache's trimmer
// keeps the copies an editor still opens.
func useStdCopies() {
	if cache, ok := native.VersionDir(); ok {
		native.UseEntry(filepath.Join(cache, stdCopies))
	}
}

// stdPathOf returns the path of the file a check names name: the name,
// a path, or for a file of the standard library, named by its path
// under std/, the path of its copy for this version of the compiler in
// the cache; "" for a library's file with the cache off.
func stdPathOf(name string) string {
	if filepath.IsAbs(name) {
		return name
	}

	cache, ok := native.VersionDir()
	if !ok || !fs.ValidPath(name) {
		return ""
	}

	return filepath.Join(cache, stdCopies, filepath.FromSlash(name))
}

// checkoutStd returns the std/ directory of a checkout of the compiler
// when file is a file of one of its standard packages, or "".
func checkoutStd(file string) string {
	if !filepath.IsAbs(file) {
		return ""
	}

	stdDir, _, ok := importer.StdPackage(filepath.Dir(file))
	if !ok {
		return ""
	}

	return stdDir
}

// stdCopyOf reports whether dir is a directory of the standard
// library's copies in the cache, and the import path of the package it
// is a copy of, "" for a copy of another version's.
func stdCopyOf(dir string) (path string, ok bool) {
	cache, ok := native.CacheDir()
	if !ok {
		return "", false
	}

	rel, err := filepath.Rel(cache, dir)
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}

	of, path, _ := strings.Cut(filepath.ToSlash(rel), "/")
	path, ok = strings.CutPrefix(path+"/", stdCopies+"/")
	if !ok || of != version.Current {
		return "", ok
	}

	return strings.TrimSuffix(path, "/"), true
}

// markdownOf returns a doc comment's text as Markdown shows it as
// written: every mark Markdown reads escaped, but in a line indented
// as code, which Markdown shows as written.
func markdownOf(doc string) string {
	var b strings.Builder
	for line := range strings.SplitAfterSeq(doc, "\n") {
		if strings.HasPrefix(line, markdownCode) {
			b.WriteString(line)
			continue
		}

		for _, r := range line {
			if strings.ContainsRune(markdownMarks, r) {
				b.WriteRune(escape)
			}

			b.WriteRune(r)
		}
	}

	return b.String()
}

// writeWhole writes src to path through a file beside it that takes its
// place once written, so that no reader, another server's or an
// editor's, finds a file half written.
func writeWhole(path string, src []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), copyDirMode); err != nil {
		return err
	}

	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}

	_, err = f.Write(src)
	if err == nil {
		err = f.Chmod(copyMode)
	}

	if closeErr := f.Close(); err == nil {
		err = closeErr
	}

	if err == nil {
		os.Chmod(path, copyWritable) // a copy there, read-only, which a rename on Windows does not replace
		err = os.Rename(f.Name(), path)
	}

	if err != nil {
		os.Remove(f.Name())
	}

	return err
}

// isMarkup reports whether kind is a form the server writes a hover in.
func isMarkup(kind string) bool {
	return kind == protocol.MarkupKindMarkdown || kind == protocol.MarkupKindPlainText
}
