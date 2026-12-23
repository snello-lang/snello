// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package format

import (
	"bytes"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// The precedences the spacing of binary operators reads, in Snello's
// numbering, which puts ?? below ||: the additive operators and the
// multiplicative.
const (
	addPrec = 5
	mulPrec = 6
)

// fileNode prints the file: its clause, its imports and its
// declarations, a blank line between each.
func (p *printer) fileNode(file *ast.File) {
	head := p.begin()
	p.token(token.PACKAGE, "package")
	p.space()
	p.ident(file.Name)
	p.end(head)
	if len(file.Imports) > 0 {
		p.lines(2, 2)
		p.imports(file)
	}

	previous := token.ILLEGAL
	for _, d := range file.Decls {
		kind := declKind(d)
		least := 1
		if kind != previous || file.Docs != nil && file.Docs.Lead[d] != nil || kind == token.FUNC && p.spansLines(d) {
			least = 2
		}

		previous = kind
		p.lines(least, 2)
		p.decl(d)
	}
}

// declKind returns the keyword a declaration begins with: a blank line
// goes between two declarations of different keywords, a run of
// constants and the type after it.
func declKind(decl ast.Decl) token.Kind {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		return token.FUNC
	case *ast.TraitDecl:
		return token.TRAIT
	case *ast.VarDecl:
		if d.Const {
			return token.CONST
		}

		return token.VAR
	}

	return token.TYPE
}

// spansLines reports whether d, a function, has a body over lines,
// before which a blank line always goes.
func (p *printer) spansLines(decl ast.Decl) bool {
	f, ok := decl.(*ast.FuncDecl)
	return ok && f.Body != nil && p.line(f.Body.Lbrace) != p.line(f.Body.Rbrace)
}

// decl prints a top-level declaration.
func (p *printer) decl(decl ast.Decl) {
	outer := p.begin()
	defer p.end(outer)
	switch d := decl.(type) {
	case *ast.FuncDecl:
		p.funcDecl(d)
	case *ast.TypeDecl:
		p.typeDecl(d)
	case *ast.TraitDecl:
		p.traitDecl(d)
	case *ast.VarDecl:
		p.varDecl(d)
	}
}

// funcDecl prints a function or a method: its signature, and its body, or
// nothing for one the runtime provides.
func (p *printer) funcDecl(decl *ast.FuncDecl) {
	p.token(token.FUNC, "func")
	head := p.begin()
	p.space()
	if decl.Recv != nil {
		p.token(token.LPAREN, "(")
		p.keep(decl.Recv)
		p.param(decl.Recv)
		p.token(token.RPAREN, ")")
		p.space()
	}

	if decl.Of != nil {
		p.typ(decl.Of)
		p.token(token.PERIOD, ".")
	}

	p.ident(decl.Name)
	p.typeParams(decl.TypeParams)
	p.params(decl.Params)
	p.results(decl.Results)
	p.end(head)
	if decl.Body != nil {
		p.space()
		p.funcBody(decl.Body)
	}
}

// typeParams prints <K: Hash + Eq, V>.
func (p *printer) typeParams(typeParams []*ast.TypeParam) {
	if len(typeParams) == 0 {
		return
	}

	p.token(token.LSS, "<")
	for i, tp := range typeParams {
		if i > 0 {
			p.token(token.COMMA, ",")
			p.space()
		}

		p.ident(tp.Name)
		for j, b := range tp.Bounds {
			if j == 0 {
				p.token(token.COLON, ":")
			} else {
				p.space()
				p.token(token.ADD, "+")
			}

			p.space()
			p.typ(b)
		}
	}

	p.token(token.GTR, ">")
}

// params prints a parameter list, keeping the line breaks its author
// wrote between parameters.
func (p *printer) params(params []*ast.Param) {
	groups := paramGroups(params)
	p.list(token.LPAREN, "(", token.RPAREN, ")", len(groups), func(i int) token.Pos { return groups[i][0].Pos() }, func(i int) { p.paramGroup(groups[i]) }, false)
}

// paramGroups returns ps in the groups their author wrote, i, j int a
// group of two: the parameters of a group share one type, the node
// itself.
func paramGroups(params []*ast.Param) [][]*ast.Param {
	var groups [][]*ast.Param
	for i, x := range params {
		if i > 0 && x.Name != nil && params[i-1].Name != nil && x.Type == params[i-1].Type {
			groups[len(groups)-1] = append(groups[len(groups)-1], x)
			continue
		}

		groups = append(groups, []*ast.Param{x})
	}

	return groups
}

// paramGroup prints the names of a group and their one type, after the
// keep that marks them.
func (p *printer) paramGroup(group []*ast.Param) {
	p.keep(group[0])
	for _, x := range group[:len(group)-1] {
		p.ident(x.Name)
		p.token(token.COMMA, ",")
		p.space()
	}

	p.param(group[len(group)-1])
}

// keep prints the word keep before a parameter or a receiver marked so.
func (p *printer) keep(param *ast.Param) {
	if param.Keep.IsValid() {
		p.token(token.KEEP, token.KEEP.String())
		p.space()
	}
}

// param prints one parameter: its name, the ... of a variadic one, its
// type, and the attributes written on it, a variant's field's.
func (p *printer) param(param *ast.Param) {
	if param.Name != nil {
		p.ident(param.Name)
		p.space()
	}

	if param.Dots.IsValid() {
		p.token(token.ELLIPSIS, "...")
	}

	p.typ(param.Type)
	p.attrsOf(param)
}

// results prints a function's results: one bare, several in
// parentheses.
func (p *printer) results(resultTypes []ast.Type) {
	switch len(resultTypes) {
	case 0:
	case 1:
		p.space()
		p.typ(resultTypes[0])
	default:
		p.space()
		p.types(resultTypes)
	}
}

// funcBody prints a function's body: on one line when its author wrote
// it on one and its statements fit on one, and as a block otherwise.
func (p *printer) funcBody(block *ast.BlockStmt) {
	if p.line(block.Lbrace) == p.line(block.Rbrace) && simple(block.List) {
		p.oneLineBlock(block)
		return
	}

	p.block(block)
}

// simple reports whether every statement of list fits on the one line
// of a body written on one: none holds a block of its own, which is
// always laid out over lines, and the body around it with it.
func simple(list []ast.Stmt) bool {
	for _, s := range list {
		switch s.(type) {
		case *ast.BlockStmt, *ast.IfStmt, *ast.IfBindStmt, *ast.ForStmt, *ast.RangeStmt, *ast.SelectStmt:
			return false
		}
	}

	return true
}

// oneLineBlock prints { s; t }, or {} for an empty block.
func (p *printer) oneLineBlock(block *ast.BlockStmt) {
	p.token(token.LBRACE, "{")
	list := statements(block.List)
	if len(list) == 0 {
		p.token(token.RBRACE, "}")
		return
	}

	p.space()
	for i, s := range list {
		if i > 0 {
			p.separator()
			p.space()
		}

		p.stmt(s)
	}

	p.space()
	p.token(token.RBRACE, "}")
}

// commentsBeforeNext prints the comments written before the next source
// token, whatever it is, while the printer is still a step in: the end
// of a case or of a list broken over lines.
func (p *printer) commentsBeforeNext() {
	if p.nextToken < len(p.tokens) {
		p.flushComments(p.tokens[p.nextToken].pos)
	}
}

// commentsBefore prints the comments written before the next source
// token of kind, a closing bracket, while the printer is still inside
// the brackets, so that they keep the indentation of what they follow.
func (p *printer) commentsBefore(kind token.Kind) {
	if i := p.find(kind, ""); i >= 0 {
		p.flushComments(p.tokens[i].pos)
	}
}

// separator prints the ; between two members on one line, the source's
// own when it has one.
func (p *printer) separator() {
	if p.nextToken < len(p.tokens) && p.tokens[p.nextToken].kind == token.SEMICOLON {
		p.token(token.SEMICOLON, ";")
		return
	}

	p.synthetic(";")
}

// typeDecl prints a struct's, an enum's or a type's declaration.
func (p *printer) typeDecl(decl *ast.TypeDecl) {
	switch def := decl.Def.(type) {
	case *ast.StructType:
		p.token(token.STRUCT, "struct")
		p.typeHead(decl)
		p.fields(def.Fields)
	case *ast.EnumType:
		p.token(token.ENUM, "enum")
		p.typeHead(decl)
		p.variants(def.Variants)
	default:
		p.token(token.TYPE, "type")
		p.space()
		p.ident(decl.Name)
		p.typeParams(decl.TypeParams)
		p.space()
		p.typ(decl.Def)
		if len(decl.Impls) > 0 {
			p.space()
			p.token(token.IMPL, "impl")
			p.space()
			p.typeList(decl.Impls)
		}
	}
}

// typeHead prints what follows struct or enum: the name, the type
// parameters, the traits it implements and its attributes.
func (p *printer) typeHead(decl *ast.TypeDecl) {
	head := p.begin()
	p.space()
	p.ident(decl.Name)
	p.typeParams(decl.TypeParams)
	if len(decl.Impls) > 0 {
		p.space()
		p.token(token.IMPL, "impl")
		p.space()
		p.typeList(decl.Impls)
	}

	p.attrsOf(decl)
	p.end(head)
	p.space()
}

// types prints types in parentheses, several results or a tuple, keeping
// the line breaks their author wrote between them.
func (p *printer) types(types []ast.Type) {
	p.list(token.LPAREN, "(", token.RPAREN, ")", len(types), func(i int) token.Pos { return types[i].Pos() }, func(i int) { p.typ(types[i]) }, false)
}

// typeList prints types separated by a comma and a space.
func (p *printer) typeList(types []ast.Type) {
	for i, t := range types {
		if i > 0 {
			p.token(token.COMMA, ",")
			p.space()
		}

		p.typ(t)
	}
}

// attrsOf prints the attributes written on n, each after a space.
func (p *printer) attrsOf(node ast.Node) {
	for _, a := range p.attrs[node] {
		p.space()
		p.token(token.AT, "@")
		p.expr(a.X)
	}
}

// fields prints a struct's body: on one line as written, or a field a
// line, the names, types, defaults and attributes of a run of fields
// aligned in columns.
func (p *printer) fields(fields []*ast.Field) {
	if p.oneLine(token.LBRACE, token.RBRACE) {
		p.members(len(fields), func(i int) { p.field(fields[i], false) })
		return
	}

	p.token(token.LBRACE, "{")
	p.indent++
	for i, f := range fields {
		p.lines(1, 2)
		if i == 0 {
			p.lines(1, 1)
		}

		p.field(f, true)
	}

	p.commentsBefore(token.RBRACE)
	p.indent--
	p.lines(1, 1)
	p.token(token.RBRACE, "}")
}

// field prints a field; in columns, each part ends a cell, so that the
// parts of a run of fields align. A part the field leaves out is an
// empty cell only when a part follows it, so that the field's comment
// takes the column after its last part, aligned with the comments and
// the parts of the fields around it.
func (p *printer) field(field *ast.Field, columns bool) {
	outer := p.begin()
	defer p.end(outer)
	gap := p.space
	if columns {
		gap = p.sep
	}

	for i, n := range field.Names {
		if i > 0 {
			p.token(token.COMMA, ",")
			p.space()
		}

		p.ident(n)
	}

	if len(field.Names) > 0 {
		gap()
	}

	p.typ(field.Type)
	if columns {
		p.sep()
	}

	skipped := 0 // the cells of parts left out, written only before a part that follows
	if field.Defaults != nil {
		p.space()
		p.token(token.ASSIGN, "=")
		p.space()
		p.exprList(field.Defaults.Values, 1)
		if columns {
			p.sep()
		}
	} else if columns {
		skipped++
	}

	if len(p.attrs[field]) > 0 {
		for range skipped {
			p.sep()
		}

		p.attrsOf(field)
		if columns {
			p.sep()
		}
	}
}

// variants prints an enum's body: on one line as written, or a variant
// a line, its attributes and comment aligned.
func (p *printer) variants(variants []*ast.Variant) {
	if p.oneLine(token.LBRACE, token.RBRACE) {
		p.members(len(variants), func(i int) { p.variant(variants[i], false) })
		return
	}

	p.token(token.LBRACE, "{")
	p.indent++
	for i, v := range variants {
		p.lines(1, 2)
		if i == 0 {
			p.lines(1, 1)
		}

		p.variant(v, true)
	}

	p.commentsBefore(token.RBRACE)
	p.indent--
	p.lines(1, 1)
	p.token(token.RBRACE, "}")
}

// variant prints an enum's variant; in columns, the variant and its
// attributes each end a cell, as a struct's field does, so that the
// attributes of a run of variants align and a comment takes the column
// after the variant's last part.
func (p *printer) variant(variant *ast.Variant, columns bool) {
	outer := p.begin()
	defer p.end(outer)
	p.ident(variant.Name)
	if variant.Fields != nil {
		p.params(variant.Fields)
	}

	if columns {
		p.sep()
	}

	if len(p.attrs[variant]) > 0 {
		p.attrsOf(variant)
		if columns {
			p.sep()
		}
	}
}

// members prints the members of a body written on one line, { a; b },
// or {} for none.
func (p *printer) members(count int, member func(int)) {
	p.token(token.LBRACE, "{")
	if count == 0 {
		p.token(token.RBRACE, "}")
		return
	}

	p.space()
	for i := range count {
		if i > 0 {
			p.separator()
			p.space()
		}

		member(i)
	}

	p.space()
	p.token(token.RBRACE, "}")
}

// oneLine reports whether the next source tokens open and close, as
// open and close, a body written on one line.
func (p *printer) oneLine(open, close token.Kind) bool {
	i := p.find(open, "")
	if i < 0 {
		return false
	}

	depth := 0
	for j := i; j < len(p.tokens); j++ {
		switch p.tokens[j].kind {
		case open:
			depth++
		case close:
			depth--
			if depth == 0 {
				return p.tokens[j].line == p.tokens[i].line
			}
		}
	}

	return false
}

// traitDecl prints a trait: what it refines, its fields and its
// methods, on one line as written or a member a line.
func (p *printer) traitDecl(decl *ast.TraitDecl) {
	p.token(token.TRAIT, "trait")
	head := p.begin()
	p.space()
	p.ident(decl.Name)
	p.typeParams(decl.TypeParams)
	if len(decl.Refines) > 0 {
		p.token(token.COLON, ":")
		p.space()
		p.typeList(decl.Refines)
	}

	p.end(head)
	p.space()
	members := len(decl.Fields) + len(decl.Methods)
	member := func(i int) {
		if i < len(decl.Fields) {
			p.token(token.VAR, "var") // a trait's field is declared as a variable is
			p.space()
			p.field(decl.Fields[i], false)
			return
		}

		p.funcDecl(decl.Methods[i-len(decl.Fields)])
	}

	if p.oneLine(token.LBRACE, token.RBRACE) {
		p.members(members, member)
		return
	}

	p.token(token.LBRACE, "{")
	p.indent++
	for i := range members {
		p.lines(1, 2)
		if i == 0 {
			p.lines(1, 1)
		}

		member(i)
	}

	p.commentsBefore(token.RBRACE)
	p.indent--
	p.lines(1, 1)
	p.token(token.RBRACE, "}")
}

// varDecl prints const or var, its names, its type and its values.
func (p *printer) varDecl(decl *ast.VarDecl) {
	if decl.Const {
		p.token(token.CONST, "const")
	} else {
		p.token(token.VAR, "var")
	}

	p.space()
	for i, n := range decl.Names {
		if i > 0 {
			p.token(token.COMMA, ",")
			p.space()
		}

		p.ident(n)
	}

	if decl.Type != nil {
		p.space()
		p.typ(decl.Type)
	}

	if len(decl.Values) > 0 {
		p.space()
		p.token(token.ASSIGN, "=")
		p.space()
		p.exprList(decl.Values, 1)
	}
}

// statements returns list without its empty statements, which print as
// nothing.
func statements(list []ast.Stmt) []ast.Stmt {
	out := make([]ast.Stmt, 0, len(list))
	for _, s := range list {
		if _, empty := s.(*ast.EmptyStmt); !empty {
			out = append(out, s)
		}
	}

	return out
}

// block prints a block a statement a line: no blank line after its {
// or before its }, at most one between two statements, and one after a
// statement whose block spans lines when another statement follows.
func (p *printer) block(block *ast.BlockStmt) {
	p.token(token.LBRACE, "{")
	p.indent++
	p.stmtList(block.List)
	p.commentsBefore(token.RBRACE)
	p.indent--
	p.lines(1, 1)
	p.token(token.RBRACE, "}")
}

// stmtList prints statements a line each, inside a block or a case.
func (p *printer) stmtList(list []ast.Stmt) {
	blankAfter := false
	for i, s := range statements(list) {
		switch {
		case i == 0:
			p.lines(1, 1)
		case blankAfter:
			p.lines(2, 2)
		default:
			p.lines(1, 2)
		}

		start := p.output.Len()
		p.stmt(s)
		blankAfter = endsBlock(p.output.Bytes()[start:])
	}
}

// endsBlock reports whether printed, a statement as printed, spans
// lines and ends with a block's }, after which the standard asks for a
// blank line.
func endsBlock(printed []byte) bool {
	last := bytes.LastIndexAny(printed, "\n\f") // a form feed ends a line too
	if last < 0 {
		return false
	}

	rest := bytes.TrimLeft(printed[last+1:], "\t \xff")
	return len(rest) > 0 && rest[0] == '}'
}

// stmt prints a statement.
func (p *printer) stmt(stmt ast.Stmt) {
	outer := p.begin()
	p.clause(stmt)
	p.end(outer)
}

// clause prints a statement that is a piece of another, the init of an if
// or a for: the lines it goes on to are at the depth of the other's.
func (p *printer) clause(stmt ast.Stmt) {
	switch s := stmt.(type) {
	case *ast.BlockStmt:
		p.block(s)
	case *ast.DeclStmt:
		p.varDecl(s.Decl)
	case *ast.ExprStmt:
		p.expr(s.X)
	case *ast.SendStmt:
		p.expr(s.Chan)
		p.space()
		p.token(token.ARROW, "<-")
		p.space()
		p.expr(s.Value)
	case *ast.IncDecStmt:
		p.expr(s.X)
		p.token(s.Tok, s.Tok.String())
	case *ast.AssignStmt:
		depth := 1
		if len(s.Lhs) > 1 && len(s.Rhs) > 1 {
			depth++
		}

		p.exprList(s.Lhs, depth)
		p.space()
		p.token(s.Tok, s.Tok.String())
		p.space()
		p.exprList(s.Rhs, depth)
	case *ast.SpawnStmt:
		p.token(token.SPAWN, "spawn")
		p.space()
		p.expr(s.Call)
	case *ast.DeferStmt:
		p.token(token.DEFER, "defer")
		p.space()
		p.expr(s.Call)
	case *ast.ReturnStmt:
		p.token(token.RETURN, "return")
		if len(s.Results) > 0 {
			p.space()
			p.exprList(s.Results, 1)
		}
	case *ast.BranchStmt:
		p.token(s.Tok, s.Tok.String())
	case *ast.IfStmt:
		p.ifStmt(s)
	case *ast.IfBindStmt:
		p.ifBindStmt(s)
	case *ast.ForStmt:
		p.forStmt(s)
	case *ast.RangeStmt:
		p.rangeStmt(s)
	case *ast.SelectStmt:
		p.selectStmt(s)
	}
}

// ifStmt prints if, its init, its condition, its block and its else.
func (p *printer) ifStmt(stmt *ast.IfStmt) {
	p.token(token.IF, "if")
	head := p.begin()
	p.space()
	if stmt.Init != nil {
		p.clause(stmt.Init)
		p.token(token.SEMICOLON, ";")
		p.space()
	}

	p.expr(stmt.Cond)
	p.end(head)
	p.space()
	p.block(stmt.Body)
	p.elseOf(stmt.Else)
}

// ifBindStmt prints if pattern := value, its block and its else.
func (p *printer) ifBindStmt(stmt *ast.IfBindStmt) {
	p.token(token.IF, "if")
	head := p.begin()
	p.space()
	p.pattern(stmt.Pat)
	p.space()
	p.token(token.DEFINE, ":=")
	p.space()
	p.expr(stmt.Value)
	p.end(head)
	p.space()
	p.block(stmt.Body)
	p.elseOf(stmt.Else)
}

// elseOf prints the else of an if, on its closing brace's line.
func (p *printer) elseOf(elseStmt ast.Stmt) {
	if elseStmt == nil {
		return
	}

	p.space()
	p.token(token.ELSE, "else")
	p.space()
	if b, ok := elseStmt.(*ast.BlockStmt); ok {
		p.block(b)
		return
	}

	p.stmt(elseStmt)
}

// forStmt prints for, with no clause, a condition, or all three.
func (p *printer) forStmt(stmt *ast.ForStmt) {
	p.token(token.FOR, "for")
	head := p.begin()
	switch {
	case stmt.Init == nil && stmt.Post == nil && stmt.Cond == nil:
	case stmt.Init == nil && stmt.Post == nil:
		p.space()
		p.expr(stmt.Cond)
	default:
		p.space()
		if stmt.Init != nil {
			p.clause(stmt.Init)
		}

		p.token(token.SEMICOLON, ";")
		p.space()
		if stmt.Cond != nil {
			p.expr(stmt.Cond)
		}

		p.token(token.SEMICOLON, ";")
		if stmt.Post != nil {
			p.space()
			p.clause(stmt.Post)
		}
	}

	p.end(head)
	p.space()
	p.block(stmt.Body)
}

// rangeStmt prints for k, v := range x.
func (p *printer) rangeStmt(stmt *ast.RangeStmt) {
	p.token(token.FOR, "for")
	head := p.begin()
	p.space()
	if stmt.Key != nil {
		p.expr(stmt.Key)
		if stmt.Value != nil {
			p.token(token.COMMA, ",")
			p.space()
			p.expr(stmt.Value)
		}

		p.space()
		p.token(stmt.Tok, stmt.Tok.String())
		p.space()
	}

	p.token(token.RANGE, "range")
	p.space()
	p.expr(stmt.X)
	p.end(head)
	p.space()
	p.block(stmt.Body)
}

// selectStmt prints select, each case at its indentation and the case's
// statements one deeper.
func (p *printer) selectStmt(stmt *ast.SelectStmt) {
	p.token(token.SELECT, "select")
	p.space()
	p.token(token.LBRACE, "{")
	for i, c := range stmt.Body {
		p.lines(1, 2)
		if i == 0 {
			p.lines(1, 1)
		}

		head := p.begin()
		if c.Comm == nil {
			p.token(token.DEFAULT, "default")
		} else {
			p.token(token.CASE, "case")
			p.space()
			p.clause(c.Comm)
		}

		p.token(token.COLON, ":")
		p.end(head)
		p.indent++
		p.stmtList(c.Body)
		p.commentsBeforeNext()
		p.indent--
	}

	p.lines(1, 1)
	p.token(token.RBRACE, "}")
}

// list prints count members between open and close, separated by commas,
// keeping the line breaks the author wrote: a member that began a line
// in the source begins one, a step deeper, and a list whose close was
// on a line of its own ends with a comma and the close on its own line.
// braced lists, a composite literal's, put a space inside the brackets
// when they are on one line and their first member is a loop.
func (p *printer) list(open token.Kind, openText string, close token.Kind, closeText string, count int, pos func(int) token.Pos, member func(int), spaced bool) {
	p.token(open, openText)
	if count == 0 {
		p.emptyList(close, closeText)
		return
	}

	broken := false
	for i := range count {
		if i > 0 {
			p.token(token.COMMA, ",")
		}

		if p.breaksBefore(pos(i), p.line(pos(i))) {
			if !broken {
				broken = true
				p.indent++
			}

			p.lines(1, 1)
		} else if i > 0 || spaced {
			p.space()
		}

		outer := p.begin()
		member(i)
		p.end(outer)
	}

	closeLine := p.peekLine(close)
	if closeLine > p.lastLine {
		if p.nextToken < len(p.tokens) && p.tokens[p.nextToken].kind == token.COMMA {
			p.token(token.COMMA, ",")
		} else {
			p.synthetic(",")
		}

		if broken {
			p.commentsBeforeNext()
			p.indent--
			broken = false
		}

		p.lines(1, 1)
	} else {
		if p.nextToken < len(p.tokens) && p.tokens[p.nextToken].kind == token.COMMA {
			p.nextToken++ // a trailing comma before a close on the same line goes
		}

		if spaced {
			p.space()
		}
	}

	if broken {
		p.indent--
	}

	p.token(close, closeText)
}

// emptyList prints the end of a list with no members, after its opening
// bracket: the comments inside it a step deeper, or else the close against
// the open, wherever their author wrote it.
func (p *printer) emptyList(close token.Kind, closeText string) {
	p.indent++
	p.commentsBefore(close)
	p.indent--
	closeLine := p.peekLine(close)
	if p.lastKind != token.COMMENT {
		p.lastLine = max(p.lastLine, closeLine)
	} else if closeLine > p.lastLine {
		p.lines(1, 1)
	}

	p.token(close, closeText)
}

// exprList prints expressions separated by a comma and a space.
func (p *printer) exprList(exprs []ast.Expr, depth int) {
	for i, x := range exprs {
		if i > 0 {
			p.token(token.COMMA, ",")
			p.space()
		}

		p.expr0(x, depth)
	}
}

// ident prints a name, which may be a keyword selected as a name,
// f.default.
func (p *printer) ident(name *ast.Ident) {
	kind := token.IDENT
	if k := token.Lookup(name.Name); k != token.IDENT && p.find(token.IDENT, name.Name) != p.nextToken {
		kind = k
	}

	p.token(kind, name.Name)
}

// expr prints an expression at the outermost depth.
func (p *printer) expr(expr ast.Expr) { p.expr1(expr, token.LowestPrec, 1) }

// expr0 prints an expression at depth.
func (p *printer) expr0(expr ast.Expr, depth int) { p.expr1(expr, token.LowestPrec, depth) }

// inside prints the expression between two brackets at depth: the lines it
// goes on to are a step deeper than the opening bracket's.
func (p *printer) inside(expr ast.Expr, depth int) {
	outer := p.begin()
	p.expr0(expr, depth)
	p.end(outer)
}

// expr1 prints x, an operand of an operator of precedence prec1, at
// depth: how deep in calls, indexes and binary expressions it is, which
// the spacing of binary operators reads.
func (p *printer) expr1(expr ast.Expr, precedence, depth int) {
	switch x := expr.(type) {
	case *ast.Ident:
		p.ident(x)
	case *ast.BasicLit:
		p.token(x.Kind, x.Value)
	case *ast.ParenExpr:
		p.token(token.LPAREN, "(")
		p.inside(x.X, max(depth-1, 1))
		p.token(token.RPAREN, ")")
	case *ast.TupleExpr:
		if len(x.Elts) > 1 {
			depth++
		}

		p.list(token.LPAREN, "(", token.RPAREN, ")", len(x.Elts), func(i int) token.Pos { return x.Elts[i].Pos() }, func(i int) { p.expr0(x.Elts[i], depth) }, false)
	case *ast.SelectorExpr:
		p.expr1(x.X, token.HighestPrec, depth)
		p.token(token.PERIOD, ".")
		p.ident(x.Sel)
	case *ast.IndexExpr:
		p.expr1(x.X, token.HighestPrec, 1)
		p.token(token.LBRACK, "[")
		p.inside(x.Index, depth+1)
		p.token(token.RBRACK, "]")
	case *ast.SliceExpr:
		p.sliceExpr(x, depth)
	case *ast.CallExpr:
		p.callExpr(x, depth)
	case *ast.UnaryExpr:
		p.unaryExpr(x, depth)
	case *ast.BinaryExpr:
		p.binaryExpr(x, precedence, cutoff(x, depth), depth)
	case *ast.SpawnExpr:
		p.token(token.SPAWN, "spawn")
		p.space()
		p.expr0(x.Call, depth)
	case *ast.CoalesceExpr:
		p.coalesce(x, depth)
	case *ast.TypeExpr:
		p.typ(x.Type)
	case *ast.TryExpr:
		p.expr1(x.X, token.HighestPrec, depth)
		p.token(token.QUESTION, "?")
	case *ast.CompositeLit:
		p.compositeLit(x)
	case *ast.KeyValueExpr:
		p.expr(x.Key)
		p.token(token.COLON, ":")
		p.space()
		p.expr(x.Value)
	case *ast.PartExpr:
		p.expr1(x.X, token.HighestPrec, depth)
		p.token(token.PERIOD, ".")
		p.token(token.LBRACK, "[")
		p.ident(x.Part)
		p.token(token.RBRACK, "]")
	case *ast.PartsElt:
		p.partsElt(x)
	case *ast.FuncLit:
		p.funcType(x.Type)
		p.space()
		p.funcBody(x.Body)
	case *ast.IfExpr:
		p.ifExpr(x)
	case *ast.MatchExpr:
		p.matchExpr(x)
	}
}

// sliceExpr prints x[lo:hi], with spaces around the colon when both
// bounds are written and one is a binary expression, at the outermost
// depth.
func (p *printer) sliceExpr(expr *ast.SliceExpr, depth int) {
	p.expr1(expr.X, token.HighestPrec, 1)
	p.token(token.LBRACK, "[")
	outer := p.begin()
	blanks := false
	if depth <= 1 && expr.Low != nil && expr.High != nil {
		_, lowBinary := expr.Low.(*ast.BinaryExpr)
		_, highBinary := expr.High.(*ast.BinaryExpr)
		blanks = lowBinary || highBinary
	}

	if expr.Low != nil {
		p.expr0(expr.Low, depth+1)
		if blanks {
			p.space()
		}
	}

	p.token(token.COLON, ":")
	if expr.High != nil {
		if blanks {
			p.space()
		}

		p.expr0(expr.High, depth+1)
	}

	p.end(outer)
	if p.peekLine(token.RBRACK) > p.lastLine {
		p.lines(1, 1)
	}

	p.token(token.RBRACK, "]")
}

// callExpr prints a call, its type arguments and its arguments, with
// the line breaks between them its author wrote.
func (p *printer) callExpr(expr *ast.CallExpr, depth int) {
	p.expr1(expr.Fun, token.HighestPrec, depth)
	if len(expr.TypeArgs) > 0 {
		p.token(token.LSS, "<")
		p.typeList(expr.TypeArgs)
		p.token(token.GTR, ">")
	}

	if len(expr.Args) > 1 {
		depth++
	}

	last := len(expr.Args) - 1
	p.list(token.LPAREN, "(", token.RPAREN, ")", len(expr.Args), func(i int) token.Pos { return expr.Args[i].Pos() }, func(i int) {
		p.expr0(expr.Args[i], depth)
		if i == last && expr.Ellipsis.IsValid() {
			p.token(token.ELLIPSIS, "...")
		}
	}, false)
}

// unaryExpr prints a prefix operator and its operand: ref and mut with a
// space after them, every other operator against its operand.
func (p *printer) unaryExpr(expr *ast.UnaryExpr, depth int) {
	switch expr.Op {
	case token.REF, token.MUT:
		p.token(expr.Op, expr.Op.String())
		p.space()
	default:
		p.token(expr.Op, expr.Op.String())
	}

	p.expr1(expr.X, token.UnaryPrec, depth)
}

// binaryExpr prints expr with a space on each side of an
// operator whose precedence is below cutoff, and none on the sides of
// one at or above it, so that a*b + c shows how it groups.
func (p *printer) binaryExpr(expr *ast.BinaryExpr, precedence, cutoff, depth int) {
	prec := expr.Op.Precedence()
	blank := prec < cutoff
	p.expr1(expr.X, prec, depth+diffPrec(expr.X, prec))
	if blank {
		p.space()
	}

	p.token(expr.Op, expr.Op.String())
	if blank {
		p.space()
	}

	p.expr1(expr.Y, prec+1, depth+1)
}

// cutoff returns the precedence from which binary operators of expr go
// without spaces: an expression that mixes additive and
// multiplicative operators keeps spaces around
// the additive ones only; deeper, inside a call's arguments or an
// index, the additive ones lose theirs too.
func cutoff(expr *ast.BinaryExpr, depth int) int {
	hasAdd, hasMul, problem := walkBinary(expr)
	switch {
	case problem > 0:
		return problem + 1
	case hasAdd && hasMul && depth == 1:
		return mulPrec
	case hasAdd && hasMul:
		return addPrec
	case depth == 1:
		return mulPrec + 1
	}

	return addPrec
}

// walkBinary reports whether x holds additive and multiplicative
// operators, and the precedence a pair of tokens would need spaces from
// so as not to read as another token, x / *p as a comment's start or
// x - -y as a decrement.
func walkBinary(expr *ast.BinaryExpr) (hasAdd, hasMul bool, problem int) {
	switch expr.Op.Precedence() {
	case addPrec:
		hasAdd = true
	case mulPrec:
		hasMul = true
	}

	for _, side := range []ast.Expr{expr.X, expr.Y} {
		switch s := side.(type) {
		case *ast.BinaryExpr:
			if s.Op.Precedence() < expr.Op.Precedence() {
				continue // grouped by parentheses the tree keeps
			}

			a, m, pr := walkBinary(s)
			hasAdd, hasMul, problem = hasAdd || a, hasMul || m, max(problem, pr)
		case *ast.UnaryExpr:
			if side == expr.X {
				continue
			}

			switch expr.Op.String() + s.Op.String() {
			case "/*", "&&", "&^":
				problem = mulPrec
			case "++", "--":
				problem = max(problem, addPrec)
			}
		}
	}

	return hasAdd, hasMul, problem
}

// diffPrec returns 0 when expr is a binary expression of the
// precedence given, whose depth is its parent's, and 1 otherwise.
func diffPrec(expr ast.Expr, precedence int) int {
	if b, ok := expr.(*ast.BinaryExpr); ok && b.Op.Precedence() == precedence {
		return 0
	}

	return 1
}

// coalesce prints x ?? else, its else an expression or a return, a
// break, a continue or a block that leaves.
func (p *printer) coalesce(expr *ast.CoalesceExpr, depth int) {
	p.expr1(expr.X, token.COALESCE.Precedence(), depth)
	p.space()
	p.token(token.COALESCE, "??")
	p.space()
	switch e := expr.Else.(type) {
	case ast.Expr:
		p.expr1(e, token.COALESCE.Precedence(), depth)
	case *ast.BlockStmt:
		p.funcBody(e)
	case ast.Stmt:
		p.clause(e)
	}
}

// compositeLit prints T{...}: no spaces inside the braces on one line,
// unless its member is a loop over parts, and a member a line as written.
func (p *printer) compositeLit(expr *ast.CompositeLit) {
	if expr.Type != nil {
		p.typ(expr.Type)
	}

	spaced := false
	if len(expr.Elts) > 0 {
		_, spaced = expr.Elts[0].(*ast.PartsElt)
	}

	p.list(token.LBRACE, "{", token.RBRACE, "}", len(expr.Elts), func(i int) token.Pos { return expr.Elts[i].Pos() }, func(i int) { p.expr0(expr.Elts[i], 1) }, spaced)
}

// partsElt prints a member written once for each part a loop gives,
// for f := range fields(T) { [f]: value }.
func (p *printer) partsElt(expr *ast.PartsElt) {
	p.token(token.FOR, "for")
	p.space()
	p.ident(expr.Var)
	p.space()
	p.token(token.DEFINE, ":=")
	p.space()
	p.token(token.RANGE, "range")
	p.space()
	p.expr(expr.X)
	p.space()
	p.token(token.LBRACE, "{")
	first := expr.Value.Pos()
	if expr.Key != nil {
		first = p.tokens[max(p.find(token.LBRACK, ""), p.nextToken)].pos
	}

	broken := p.line(first) > p.lastLine
	if broken {
		p.indent++
		p.lines(1, 1)
	} else {
		p.space()
	}

	outer := p.begin()
	if expr.Key != nil {
		p.token(token.LBRACK, "[")
		p.ident(expr.Key)
		p.token(token.RBRACK, "]")
		p.token(token.COLON, ":")
		p.space()
	}

	p.expr(expr.Value)
	p.end(outer)
	if broken {
		p.commentsBeforeNext()
		p.indent--
		p.lines(1, 1)
	} else {
		p.space()
	}

	p.token(token.RBRACE, "}")
}

// ifExpr prints if used as a value: on one line as written, or its
// blocks over lines.
func (p *printer) ifExpr(expr *ast.IfExpr) {
	p.token(token.IF, "if")
	head := p.begin()
	p.space()
	p.expr(expr.Cond)
	p.end(head)
	p.space()
	p.funcBody(expr.Then)
	if expr.Else == nil {
		return
	}

	p.space()
	p.token(token.ELSE, "else")
	p.space()
	switch e := expr.Else.(type) {
	case *ast.BlockStmt:
		p.funcBody(e)
	case *ast.IfExpr:
		p.ifExpr(e)
	}
}

// matchExpr prints match, its subject and its arms: an arm a line, each
// pattern => body with a trailing comma, or the arms on one line as
// written.
func (p *printer) matchExpr(expr *ast.MatchExpr) {
	p.token(token.MATCH, "match")
	head := p.begin()
	p.space()
	if !expr.Conds {
		p.expr(expr.X)
		p.space()
	}

	p.end(head)
	if p.oneLine(token.LBRACE, token.RBRACE) {
		p.token(token.LBRACE, "{")
		p.space()
		for i, arm := range expr.Arms {
			if i > 0 {
				p.token(token.COMMA, ",")
				p.space()
			}

			p.arm(arm, expr.Conds)
		}

		if p.nextToken < len(p.tokens) && p.tokens[p.nextToken].kind == token.COMMA {
			p.nextToken++ // a trailing comma on one line goes
		}

		p.space()
		p.token(token.RBRACE, "}")
		return
	}

	p.token(token.LBRACE, "{")
	p.indent++
	for i, arm := range expr.Arms {
		p.lines(1, 2)
		if i == 0 {
			p.lines(1, 1)
		}

		p.arm(arm, expr.Conds)
		if p.nextToken < len(p.tokens) && p.tokens[p.nextToken].kind == token.COMMA {
			p.token(token.COMMA, ",")
		} else {
			p.synthetic(",")
		}
	}

	p.commentsBefore(token.RBRACE)
	p.indent--
	p.lines(1, 1)
	p.token(token.RBRACE, "}")
}

// arm prints one arm: its pattern, or its condition in a match with no
// value, its guard, => and its body.
func (p *printer) arm(arm *ast.MatchArm, conditions bool) {
	head := p.begin()
	if conditions && arm.Guard != nil {
		p.expr(arm.Guard)
	} else {
		p.pattern(arm.Pat)
		if arm.Guard != nil {
			p.space()
			p.token(token.IF, "if")
			p.space()
			p.expr(arm.Guard)
		}
	}

	p.space()
	p.token(token.FATARROW, "=>")
	p.end(head)
	p.space()
	body := p.begin()
	defer p.end(body)
	switch b := arm.Body.(type) {
	case *ast.BlockStmt:
		p.funcBody(b)
	case ast.Expr:
		p.expr(b)
	case ast.Stmt:
		p.clause(b)
	}
}

// typ prints a type.
func (p *printer) typ(typeNode ast.Type) {
	switch t := typeNode.(type) {
	case *ast.NamedType:
		if t.Pkg != nil {
			p.ident(t.Pkg)
			p.token(token.PERIOD, ".")
		}

		p.ident(t.Name)
		if len(t.Args) > 0 {
			p.token(token.LSS, "<")
			p.typeList(t.Args)
			p.token(token.GTR, ">")
		}
	case *ast.SelfType:
		p.token(token.SELF, "Self")
	case *ast.PointerType:
		p.token(token.MUL, "*")
		p.typeIn(t.Elem, ast.IsOption(t.Elem))
	case *ast.OptionType:
		p.typeIn(t.Elem, ast.OptionNeedsParens(t.Elem))
		p.token(token.QUESTION, "?")
	case *ast.RefType:
		if t.Mut {
			p.token(token.MUT, "mut")
		} else {
			p.token(token.REF, "ref")
		}

		p.space()
		p.typeIn(t.Elem, ast.IsOption(t.Elem))
	case *ast.SliceType:
		p.token(token.LBRACK, "[")
		p.emptyList(token.RBRACK, "]")
		p.typ(t.Elem)
	case *ast.ArrayType:
		p.token(token.LBRACK, "[")
		p.expr(t.Len)
		p.token(token.RBRACK, "]")
		p.typ(t.Elem)
	case *ast.LengthArg:
		p.expr(t.X)
	case *ast.MapType:
		p.token(token.MAP, "map")
		p.token(token.LBRACK, "[")
		p.typ(t.Key)
		p.token(token.RBRACK, "]")
		p.typ(t.Value)
	case *ast.ChanType:
		p.chanType(t)
	case *ast.FuncType:
		p.funcType(t)
	case *ast.TupleType:
		p.types(t.Elems)
	}
}

// typeIn prints typeNode, in parentheses when parens says it needs them for
// the ? around it to mean what the tree holds.
func (p *printer) typeIn(typeNode ast.Type, parens bool) {
	if !parens {
		p.typ(typeNode)
		return
	}

	p.token(token.LPAREN, "(")
	p.typ(typeNode)
	p.token(token.RPAREN, ")")
}

// chanType prints chan T, chan<- T or <-chan T.
func (p *printer) chanType(typeNode *ast.ChanType) {
	switch typeNode.Dir {
	case ast.RecvOnly:
		p.token(token.ARROW, "<-")
		p.token(token.CHAN, "chan")
	case ast.SendOnly:
		p.token(token.CHAN, "chan")
		p.token(token.ARROW, "<-")
	default:
		p.token(token.CHAN, "chan")
	}

	p.space()
	p.typ(typeNode.Elem)
}

// funcType prints func(params) results.
func (p *printer) funcType(typeNode *ast.FuncType) {
	p.token(token.FUNC, "func")
	head := p.begin()
	p.params(typeNode.Params)
	p.results(typeNode.Results)
	p.end(head)
}

// pattern prints a pattern.
func (p *printer) pattern(pattern ast.Pattern) {
	switch x := pattern.(type) {
	case *ast.WildcardPat:
		p.token(token.IDENT, "_")
	case *ast.IdentPat:
		p.ident(x.Name)
	case *ast.LitPat:
		p.patternLit(x.Lit)
	case *ast.RangePat:
		p.patternLit(x.Lo)
		p.token(token.RANGEINC, "..=")
		p.patternLit(x.Hi)
	case *ast.TuplePat:
		p.patternList(x.Elts)
	case *ast.VariantPat:
		p.expr(x.Path)
		if p.nextToken < len(p.tokens) && p.tokens[p.nextToken].kind == token.LPAREN { // none after a variant without fields, io.NotExist
			p.patternList(x.Args)
		}
	case *ast.OrPat:
		p.alternatives(x.Alts)
	case *ast.TypePat:
		p.typePat(x)
	case *ast.PartsPat:
		p.token(token.FOR, "for")
		p.space()
		p.ident(x.Var)
		p.space()
		p.token(token.DEFINE, ":=")
		p.space()
		p.token(token.RANGE, "range")
		p.space()
		p.expr(x.X)
	}
}

// patternLit prints a literal of a pattern, whose value holds the sign that
// is a token of its own in the source.
func (p *printer) patternLit(lit *ast.BasicLit) {
	value, negative := strings.CutPrefix(lit.Value, "-")
	if negative {
		p.token(token.SUB, "-")
	}

	p.token(lit.Kind, value)
}

// patternList prints patterns in parentheses, keeping the line breaks
// their author wrote between them.
func (p *printer) patternList(patterns []ast.Pattern) {
	p.list(token.LPAREN, "(", token.RPAREN, ")", len(patterns), func(i int) token.Pos { return patterns[i].Pos() }, func(i int) { p.pattern(patterns[i]) }, false)
}

// alternatives prints patterns separated by a bar with a space on each
// side.
func (p *printer) alternatives(patterns []ast.Pattern) {
	for i, x := range patterns {
		if i > 0 {
			p.space()
			p.token(token.OR, "|")
			p.space()
		}

		p.pattern(x)
	}
}

// typePat prints the arm of a match on a type: its types joined by a
// bar, or its kind.
func (p *printer) typePat(pattern *ast.TypePat) {
	if pattern.Kind != "" {
		kind := token.STRUCT
		if pattern.Kind == "enum" {
			kind = token.ENUM
		}

		p.token(kind, pattern.Kind)
		return
	}

	for i, t := range pattern.Types {
		if i > 0 {
			p.space()
			p.token(token.OR, "|")
			p.space()
		}

		p.typ(t)
	}
}
