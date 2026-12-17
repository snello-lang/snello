// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package server

import (
	"bytes"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/fix"
	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
	"github.com/snello-lang/snello/lsp/protocol"
)

const (
	mainPackage  = "main"  // the package of a program
	testSuffix   = "_test" // ends the name of the package of external tests
	blockComment = "/*"    // begins a comment that may run over lines
)

// A library is a package that a file may import: its path, the name its
// package clause gives it, and, for one of the file's own module, the paths
// it imports.
type library struct {
	path, name string
	imports    []string
}

// importPaths returns the items of the import paths that begin with what
// the quoted text of ctx holds up to offset, in order, each written over the
// quoted text.
func (s *Server) importPaths(name string, text []byte, ctx context, offset int) []protocol.CompletionItem {
	typed := string(text[ctx.start:offset])
	r := protocol.Range{Start: positionOf(text, ctx.start, s.encoding), End: positionOf(text, ctx.end, s.encoding)}
	items := []protocol.CompletionItem{}
	for _, l := range s.librariesFor(name) {
		if strings.HasPrefix(l.path, typed) {
			items = append(items, protocol.CompletionItem{Label: l.path, Kind: protocol.CompletionItemKindModule, TextEdit: &protocol.TextEdit{Range: r, NewText: l.path}})
		}
	}

	return items
}

// packagesToImport returns the items of the packages that the file could
// import and whose names nothing visible there has: choosing one writes its
// name and adds its import.
func (s *Server) packagesToImport(typed typing, v *view, file *token.File) []protocol.CompletionItem {
	taken := make(map[string]bool)
	for _, obj := range v.info.Visible {
		taken[obj.Name()] = true
	}

	var items []protocol.CompletionItem
	for _, l := range s.toImport(typed, v, file) {
		if taken[l.name] {
			continue
		}

		if edits := s.importEdits(l.path, typed, v, file); edits != nil {
			items = append(items, protocol.CompletionItem{
				Label: l.name, LabelDetails: &protocol.CompletionItemLabelDetails{Description: l.path},
				Kind: protocol.CompletionItemKindModule, Detail: "import " + strconv.Quote(l.path), AdditionalTextEdits: edits,
			})
		}
	}

	return items
}

// membersToImport returns the items after a dot whose name before it is no
// variable and no import, but the name of packages that the file could
// import: their members, each of which adds the import when it is chosen.
// The file is checked again with each package imported.
func (s *Server) membersToImport(typed typing, v *view, file *token.File) []protocol.CompletionItem {
	name := unresolved(v, file, file.Pos(typed.start))
	if name == "" {
		return nil
	}

	var items []protocol.CompletionItem
	for _, l := range s.toImport(typed, v, file) {
		edits := s.importEdits(l.path, typed, v, file)
		if l.name != name || edits == nil {
			continue
		}

		text, _, _ := fix.Apply(typed.text, file.Name(), types.ImportEdits(v.syntax[file], file, l.path))
		imported := typed
		imported.text, imported.start = text, typed.start+len(text)-len(typed.text)
		w, again := s.completionCheck(imported)
		if again == nil {
			continue
		}

		for _, item := range completions(w, again, again.Pos(imported.start), true) {
			item.LabelDetails, item.AdditionalTextEdits = &protocol.CompletionItemLabelDetails{Description: l.path}, edits
			items = append(items, item)
		}
	}

	return items
}

// importEdits returns the edits of the document that import the package at
// path, or nil when its imports are not written in a way they can be added
// to: while one is being typed, or where a new line would fall inside a
// comment that begins beside an import.
func (s *Server) importEdits(path string, typed typing, v *view, file *token.File) []protocol.TextEdit {
	changes, ok := fix.Changes(typed.text, file.Name(), types.ImportEdits(v.syntax[file], file, path))
	if !ok {
		return nil
	}

	var edits []protocol.TextEdit
	for _, c := range changes {
		if bytes.Contains(typed.text[:c.At.From], []byte(blockComment)) && contextAt(typed.path, typed.text, c.At.From).kind == inComment {
			return nil
		}

		at := protocol.Range{Start: positionOf(typed.text, c.At.From, s.encoding), End: positionOf(typed.text, c.At.To, s.encoding)}
		edits = append(edits, protocol.TextEdit{Range: at, NewText: c.Text})
	}

	return edits
}

// toImport returns the packages that the file could import and does not:
// without its own package, but for its external tests, and without those
// that import its own, directly or through another, since an import of one
// would be a cycle.
func (s *Server) toImport(typed typing, v *view, file *token.File) []library {
	f := v.syntax[file]
	all := s.librariesFor(typed.path)
	refused := make(map[string]bool)
	for _, spec := range f.Imports {
		if path, err := strconv.Unquote(spec.Path.Value); err == nil {
			refused[path] = true
		}
	}

	if own := ownPath(typed.path); own != "" && !strings.HasSuffix(f.Name.Name, testSuffix) {
		for _, path := range importersOf(own, all) {
			refused[path] = true
		}
	}

	return slices.DeleteFunc(slices.Clone(all), func(l library) bool { return refused[l.path] })
}

// librariesFor returns the packages that a file at name may import, sorted
// by path: every package of the standard library, and every one of the
// file's module and of the modules it requires that is no program, which no
// import reaches. They are read once, and again after a file is opened or
// saved, or closed without its changes.
func (s *Server) librariesFor(name string) []library {
	dir := filepath.Dir(name)
	stdDir, _, _ := importer.StdPackage(dir)
	m, err := importer.FindModule(dir)
	if err != nil {
		m = nil
	}

	key := stdDir
	if m != nil {
		key = m.Dir
	}

	if known, ok := s.libraries[key]; ok {
		return known
	}

	var all []library
	for _, p := range importer.Paths() {
		if p == builtinPackage {
			continue
		}

		l := library{path: p, name: path.Base(p)}
		if stdDir != "" { // a checkout of the compiler, whose packages import each other
			in, _ := s.libraryIn(filepath.Join(stdDir, filepath.FromSlash(p)), p)
			l.imports = in.imports
		}

		all = append(all, l)
	}

	if m != nil {
		all = append(all, s.librariesOf(m)...)
	}

	slices.SortFunc(all, func(a, b library) int { return strings.Compare(a.path, b.path) })
	all = slices.CompactFunc(all, func(a, b library) bool { return a.path == b.path })
	if s.libraries == nil {
		s.libraries = make(map[string][]library)
	}

	s.libraries[key] = all
	return all
}

// librariesOf returns the packages of the module m and of the modules it
// requires, as the module cache holds them, that are no programs.
func (s *Server) librariesOf(m *importer.Module) []library {
	var all []library
	for _, dir := range importer.Packages(m.Dir) {
		if p, ok := m.PathOf(dir); ok {
			if l, ok := s.libraryIn(dir, p); ok {
				all = append(all, l)
			}
		}
	}

	if m.ResolveCached() != nil {
		return all
	}

	for _, r := range m.Requires {
		for _, dir := range importer.Packages(r.Dir) {
			rest, err := filepath.Rel(r.Dir, dir)
			if err != nil {
				continue
			}

			if l, ok := s.libraryIn(dir, path.Join(r.Name, filepath.ToSlash(rest))); ok {
				all = append(all, l)
			}
		}
	}

	return all
}

// libraryIn returns the package in dir, which is imported as path, and false
// when it is a program or has no source file for this platform.
func (s *Server) libraryIn(dir, path string) (library, bool) {
	l := library{path: path}
	names, err := importer.SourceFiles(dir, platform.Host())
	if err != nil {
		return l, false
	}

	for _, name := range names {
		src, err := s.read(name)
		if err != nil {
			continue
		}

		l.imports = append(l.imports, importsOf(name, src)...)
		if l.name == "" {
			l.name = importer.PackageName(src)
		}
	}

	return l, l.name != "" && l.name != mainPackage
}

// ownPath returns the path that the package of the file at name is imported
// by, or "" when it has none.
func ownPath(name string) string {
	dir := filepath.Dir(name)
	if _, path, ok := importer.StdPackage(dir); ok {
		return path
	}

	m, err := importer.FindModule(dir)
	if err != nil || m == nil {
		return ""
	}

	path, _ := m.PathOf(dir)
	return path
}

// importersOf returns path and the paths of the packages of all that import
// it, directly or through another.
func importersOf(path string, all []library) []string {
	found := []string{path}
	for i := 0; i < len(found); i++ {
		for _, l := range all {
			if slices.Contains(l.imports, found[i]) && !slices.Contains(found, l.path) {
				found = append(found, l.path)
			}
		}
	}

	return found
}

// unresolved returns the name before the dot that pos follows when the check
// found nothing it refers to, or "".
func unresolved(v *view, file *token.File, pos token.Pos) string {
	var name *ast.Ident
	ast.Inspect(v.syntax[file], func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if id, ok := n.X.(*ast.Ident); ok && n.Sel != nil && n.Sel.NamePos == pos {
				name = id
			}
		case *ast.NamedType:
			if n.Name != nil && n.Name.NamePos == pos {
				name = n.Pkg
			}
		}

		return name == nil
	})

	if name == nil || v.info.Uses[name] != nil {
		return ""
	}

	return name.Name
}

// onKey reports whether the name at pos is a key written in a struct's
// literal, where no package may stand.
func onKey(v *view, file *token.File, pos token.Pos) bool {
	found := false
	ast.Inspect(v.syntax[file], func(n ast.Node) bool {
		if pair, ok := n.(*ast.KeyValueExpr); ok {
			id, ok := pair.Key.(*ast.Ident)
			found = found || ok && id.NamePos == pos
		}

		return !found
	})

	return found
}

// declarationKeywords returns the items of the keywords that begin a
// declaration, when the place typed is where one may begin: outside every
// bracket, at the start of a line. An import is offered before the first
// declaration alone.
func declarationKeywords(typed typing) []protocol.CompletionItem {
	begins := []token.Kind{token.CONST, token.ENUM, token.FUNC, token.STRUCT, token.TRAIT, token.TYPE, token.VAR}
	file := token.NewFile(typed.path, len(typed.text))
	var s scanner.Scanner
	s.Init(file, typed.text, func(token.Position, string) {})
	depth, declared, last := 0, false, token.ILLEGAL
	for {
		pos, kind, _ := s.Scan()
		if kind == token.EOF || file.Offset(pos) >= typed.start {
			break
		}

		switch kind {
		case token.LBRACE, token.LPAREN, token.LBRACK:
			depth++
		case token.RBRACE, token.RPAREN, token.RBRACK:
			depth--
		default:
			declared = declared || slices.Contains(begins, kind)
		}

		last = kind
	}

	if depth != 0 || last != token.SEMICOLON {
		return nil
	}

	if !declared {
		begins = append(begins, token.IMPORT)
	}

	var items []protocol.CompletionItem
	for _, kind := range begins {
		items = append(items, protocol.CompletionItem{Label: kind.String(), Kind: protocol.CompletionItemKindKeyword})
	}

	return items
}
