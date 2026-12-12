// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package server

import (
	"encoding/json"
	"strconv"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
	"github.com/snello-lang/snello/lsp/jsonrpc"
	"github.com/snello-lang/snello/lsp/protocol"
)

// The token types and modifiers of the legend, the protocol's own but
// mutable and controlFlow, each a number by its place in the legend's
// lists: a type the index of its name, a modifier the bit of its place.
const (
	tokenNamespace tokenKind = iota
	tokenTypeName
	tokenStruct
	tokenEnum
	tokenInterface
	tokenTypeParameter
	tokenFunction
	tokenMethod
	tokenProperty
	tokenEnumMember
	tokenVariable
	tokenParameter
	tokenKeyword
	tokenDecorator
	tokenNone // no token: a name the checker gives no object
)

const (
	modifierDeclaration tokenModifiers = 1 << iota
	modifierReadonly
	modifierDefaultLibrary
	modifierMutable
	modifierControlFlow
)

// tokenTypes and tokenModifierNames are the legend, in the order of the
// numbers above.
var (
	tokenTypes         = []string{"namespace", "type", "struct", "enum", "interface", "typeParameter", "function", "method", "property", "enumMember", "variable", "parameter", "keyword", "decorator"}
	tokenModifierNames = []string{"declaration", "readonly", "defaultLibrary", "mutable", "controlFlow"}

	// controlFlow holds the keywords of the statements that direct
	// control: a branch, a loop, a jump, a deferred call and a task's
	// start, and the words inside them, else, range, case and default.
	controlFlow = map[token.Kind]bool{
		token.BREAK: true, token.CASE: true, token.CONTINUE: true, token.DEFAULT: true, token.DEFER: true,
		token.ELSE: true, token.FOR: true, token.IF: true, token.MATCH: true, token.RANGE: true,
		token.RETURN: true, token.SELECT: true, token.SPAWN: true, token.SWITCH: true,
	}
)

// A tokenKind is a token type, its number in the legend.
type tokenKind uint32

// tokenModifiers is a set of modifiers, a bit each.
type tokenModifiers uint32

// semanticLegend returns the legend the server announces.
func semanticLegend() *protocol.SemanticTokensOptions {
	return &protocol.SemanticTokensOptions{
		Legend: protocol.SemanticTokensLegend{TokenTypes: tokenTypes, TokenModifiers: tokenModifierNames},
		Full:   true,
	}
}

// semanticTokens answers textDocument/semanticTokens/full from the view
// of the last check of the document: no tokens for a document no check
// holds, which the grammar colours, and the protocol's ContentModified
// for a file the check did not type, since it or a file beside it does
// not parse, whose view is of other text or none; the editor keeps the tokens it
// has and asks again on the next change.
func (s *Server) semanticTokens(m *jsonrpc.Message) {
	var p protocol.SemanticTokensParams
	if err := json.Unmarshal(m.Params, &p); err != nil {
		s.fail(m.ID, jsonrpc.InvalidParams, err.Error())
		return
	}

	path := pathOf(p.TextDocument.URI)
	v := s.views[path]
	if v == nil || v.byPath[path] == nil {
		s.reply(m.ID, protocol.SemanticTokens{Data: []uint32{}})
		return
	}

	file := v.byPath[path]
	if !v.typed(file) {
		s.fail(m.ID, jsonrpc.ContentModified, "the package does not parse")
		return
	}

	src, err := v.source(file.Name())
	if err != nil {
		s.fail(m.ID, jsonrpc.RequestFailed, err.Error())
		return
	}

	s.reply(m.ID, protocol.SemanticTokens{Data: v.tokens(file, src, s.encoding)})
}

// refreshTokens asks an editor that takes it for every document's
// tokens again, after a check: a change to one file can change what a
// name of another resolves to, and a file answered ContentModified
// while a file beside it did not parse is coloured once it does. The
// editor's answer, which carries nothing, is passed over.
func (s *Server) refreshTokens() {
	if !s.refreshes {
		return
	}

	s.requests++
	m, err := jsonrpc.Request(json.RawMessage(strconv.Itoa(s.requests)), protocol.MethodSemanticRefresh, nil)
	if err != nil {
		s.logf("%s: %v", protocol.MethodSemanticRefresh, err)
		return
	}

	s.write(m)
}

// tokens returns the semantic tokens of file, whose text is src, in the
// protocol's numbers, positions counted in enc. The text is scanned
// once and each token answered in order, so the tokens come sorted and
// never overlap: a keyword is a keyword, of control flow for one that
// directs it, an attribute's @ and the names of its path decorators,
// and a name a token for the object the checker resolved it to, none
// for a name it gives none; a keyword after a dot, f.default of a
// field's part, is a name.
func (v *view) tokens(file *token.File, src []byte, enc string) []uint32 {
	names := v.namesOf(file)
	var sc scanner.Scanner
	sc.Init(file, src, func(token.Position, string) {})
	w := tokenWriter{src: src, enc: enc}
	for last := token.ILLEGAL; ; {
		pos, tok, lit := sc.Scan()
		if tok == token.EOF {
			break
		}

		offset := file.Offset(pos)
		named := tok == token.IDENT || tok.IsKeyword() && last == token.PERIOD
		last = tok
		switch {
		case named:
			id := names.idents[pos]
			if id == nil {
				continue
			}

			if typ, mods := v.tokenOf(id, &names); typ != tokenNone {
				w.add(offset, len(lit), typ, mods)
			}
		case controlFlow[tok]:
			w.add(offset, len(lit), tokenKeyword, modifierControlFlow)
		case tok.IsKeyword():
			w.add(offset, len(lit), tokenKeyword, 0)
		case tok == token.AT && names.attrs[pos]:
			w.add(offset, len("@"), tokenDecorator, 0)
		}
	}

	return w.data
}

// A fileNames is what the tokens of a file read of its tree, gathered
// in one walk: each name by its position, the @ of each attribute and
// the names of its path, the receivers and parameters the file
// declares, and the expression before the dot of each selected name, in
// an expression or a type.
type fileNames struct {
	idents    map[token.Pos]*ast.Ident
	attrs     map[token.Pos]bool
	attrNames map[*ast.Ident]bool
	params    map[types.Object]bool
	bodiless  map[*ast.Ident]types.Object
	selected  map[*ast.Ident]ast.Expr
}

// namesOf walks the tree of file, its attributes with it, for what its
// tokens read.
func (v *view) namesOf(file *token.File) fileNames {
	syntax := v.syntax[file]
	names := fileNames{
		idents:    make(map[token.Pos]*ast.Ident),
		attrs:     make(map[token.Pos]bool),
		attrNames: make(map[*ast.Ident]bool),
		params:    make(map[types.Object]bool),
		bodiless:  make(map[*ast.Ident]types.Object),
		selected:  make(map[*ast.Ident]ast.Expr),
	}

	visit := func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			names.idents[n.NamePos] = n
		case *ast.SelectorExpr:
			names.selected[n.Sel] = n.X
		case *ast.NamedType:
			if n.Pkg != nil {
				names.selected[n.Name] = n.Pkg
			}
		case *ast.FuncDecl:
			v.paramsOf(n, &names)
		case *ast.FuncLit:
			for _, p := range n.Type.Params {
				if p.Name != nil && v.info.Defs[p.Name] != nil {
					names.params[v.info.Defs[p.Name]] = true
				}
			}
		}

		return true
	}

	ast.Inspect(syntax, visit)
	for _, attrs := range syntax.Attrs {
		for _, a := range attrs {
			names.attrs[a.At] = true
			for _, id := range attrPath(a.X) {
				names.attrNames[id] = true
			}

			ast.Inspect(a.X, visit)
		}
	}

	return names
}

// paramsOf records the receiver and the parameters fd declares: by
// their objects, which the checker gives a body's names, and, for a
// required method of a trait, which has no body and whose names the
// checker records nothing for, by its signature, as hover finds them.
func (v *view) paramsOf(fd *ast.FuncDecl, names *fileNames) {
	declared := fd.Params
	if fd.Recv != nil {
		declared = append([]*ast.Param{fd.Recv}, fd.Params...)
	}

	var sig *types.Signature
	if fn := v.info.Defs[fd.Name]; fn != nil {
		sig, _ = fn.Type().(*types.Signature)
	}

	for _, p := range declared {
		if p.Name == nil {
			continue
		}

		obj := v.info.Defs[p.Name]
		if obj == nil && fd.Body == nil && sig != nil {
			obj = paramIn(fd, sig, p.Name)
			if obj != nil {
				names.bodiless[p.Name] = obj
			}
		}

		if obj != nil {
			names.params[obj] = true
		}
	}
}

// tokenOf returns the token type and modifiers of the name id: a
// decorator for a name of an attribute's path, the token of the object
// the checker resolved it to, with declaration on the name a
// declaration introduces, and for a selected name with no object the
// member it is.
func (v *view) tokenOf(id *ast.Ident, names *fileNames) (tokenKind, tokenModifiers) {
	if names.attrNames[id] {
		return tokenDecorator, 0
	}

	obj, declared := v.info.Defs[id], true
	if obj == nil {
		obj = names.bodiless[id]
	}

	if obj == nil {
		obj, declared = v.info.Uses[id], false
	}

	if obj == nil {
		return v.memberToken(id, names)
	}

	typ, mods := objectToken(obj, names.params[obj])
	if declared {
		mods |= modifierDeclaration
	}

	return typ, mods
}

// memberToken returns the token of a selected name the checker gives
// no object: a method the language declares of the type before the
// dot, xs.Push, and a member of a part fields(T) or variants(T) gives,
// f.name or f.type, a field of the part's; none for any other.
func (v *view) memberToken(id *ast.Ident, names *fileNames) (tokenKind, tokenModifiers) {
	x, ok := names.selected[id]
	if !ok {
		return tokenNone, 0
	}

	if part, ok := x.(*ast.Ident); ok {
		if _, ok := v.info.Uses[part].(*types.Part); ok {
			return tokenProperty, 0
		}
	}

	if recv := v.info.Types[x]; recv != nil && types.BuiltinMethod(receiverOf(recv), id.Name) != nil {
		return tokenMethod, modifierDefaultLibrary
	}

	return tokenNone, 0
}

// objectToken returns the token type and modifiers of a name that
// resolves to obj, param saying whether obj is a receiver or a
// parameter: a constant is a readonly variable, the protocol having no
// type for one; a package's variable, never assigned, is readonly; a
// variable or a parameter whose type is a mut borrow is mutable; a name
// the language declares is of the default library.
func objectToken(obj types.Object, param bool) (tokenKind, tokenModifiers) {
	var mods tokenModifiers
	if types.Universe.Lookup(obj.Name()) == obj {
		mods |= modifierDefaultLibrary
	}

	switch obj := obj.(type) {
	case *types.PkgName:
		return tokenNamespace, mods
	case *types.TypeName:
		return typeToken(obj.Type()), mods
	case *types.Func:
		if sig, ok := obj.Type().(*types.Signature); ok && sig.Recv() != nil {
			return tokenMethod, mods
		}

		return tokenFunction, mods
	case *types.Builtin:
		return tokenFunction, mods
	case *types.Variant:
		return tokenEnumMember, mods
	case *types.Const:
		if obj.Length() != nil {
			return tokenTypeParameter, mods
		}

		return tokenVariable, mods | modifierReadonly
	case *types.Var:
		if ref, ok := obj.Type().(*types.Ref); ok && ref.Mut() {
			mods |= modifierMutable
		}

		switch {
		case obj.IsField():
			return tokenProperty, mods
		case param:
			return tokenParameter, mods
		case obj.IsGlobal():
			return tokenVariable, mods | modifierReadonly
		}
	}

	return tokenVariable, mods
}

// typeToken returns the token type of a name of the type t.
func typeToken(t types.Type) tokenKind {
	if _, ok := t.(*types.TypeParam); ok {
		return tokenTypeParameter
	}

	switch t.Underlying().(type) {
	case *types.Struct:
		return tokenStruct
	case *types.Enum:
		return tokenEnum
	case *types.Trait:
		return tokenInterface
	}

	return tokenTypeName
}

// attrPath returns the names of the attribute x writes, its package's
// and its own: cli and Help of cli.Help("..."), Count of Count, Range
// of Range{min: 1}, written in parentheses before a body or not.
func attrPath(x ast.Expr) []*ast.Ident {
	if paren, ok := x.(*ast.ParenExpr); ok {
		x = paren.X
	}

	if call, ok := x.(*ast.CallExpr); ok {
		x = call.Fun
	}

	switch x := x.(type) {
	case *ast.CompositeLit:
		if t, ok := x.Type.(*ast.NamedType); ok && t.Pkg != nil {
			return []*ast.Ident{t.Pkg, t.Name}
		} else if ok {
			return []*ast.Ident{t.Name}
		}
	case *ast.Ident:
		return []*ast.Ident{x}
	case *ast.SelectorExpr:
		if pkg, ok := x.X.(*ast.Ident); ok {
			return []*ast.Ident{pkg, x.Sel}
		}

		return []*ast.Ident{x.Sel}
	}

	return nil
}

// A tokenWriter writes tokens in the protocol's numbers, each token's
// line and start relative to the one before it, as the tokens come in
// order of their offsets.
type tokenWriter struct {
	src       []byte
	enc       string
	data      []uint32
	at        int    // the offset the line and lineStart were counted to
	line      uint32 // the line of at
	lineStart int    // the offset of the line's start
	lastLine  uint32 // the line of the token before
	lastChar  uint32 // its start on that line
}

// add writes the token of length bytes at offset.
func (w *tokenWriter) add(offset, length int, typ tokenKind, mods tokenModifiers) {
	for ; w.at < offset; w.at++ {
		if w.src[w.at] == '\n' {
			w.line++
			w.lineStart = w.at + 1
		}
	}

	char := units(w.src[w.lineStart:offset], w.enc)
	deltaChar := char
	if w.line == w.lastLine {
		deltaChar = char - w.lastChar
	}

	w.data = append(w.data, w.line-w.lastLine, deltaChar, units(w.src[offset:offset+length], w.enc), uint32(typ), uint32(mods))
	w.lastLine, w.lastChar = w.line, char
}
