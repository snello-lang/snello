// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package parser

import (
	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// typeStart is the set of tokens that can begin a type. Callers test
// it before calling parseType where a type is optional, as in a result
// list, or where a line may hold something else, as in a struct body.
var typeStart = newKindSet(
	token.IDENT, token.SELF, token.MUL, token.REF, token.MUT,
	token.LBRACK, token.MAP, token.CHAN, token.ARROW, token.FUNC,
	token.LPAREN, token.STRUCT,
)

// parseType parses a type expression. The grammar, from loosest to
// tightest binding:
//
//	Type   = Prefix ["?"]
//	Prefix = ("ref" | "mut" | "*") Prefix | Core
//	Core   = Named | "Self" | "[" "]" Type | "[" N "]" Type
//	       | "map" "[" Type "]" Type | ("chan" | "chan<-" | "<-chan") Type
//	       | "func" Params [Results] | "(" Type {"," Type} ")"
//	       | "struct" "{" Fields "}"
//	Named  = ident ["." ident] ["<" Type {"," Type} ">"]
//
// So the postfix "?" applies to the whole pointer or borrow before it
// (*Node? is an optional pointer, ref T? an optional borrow) but inside a
// container it applies to the element ([]int? is a slice of optional
// ints), because a container's element is itself a full Type.
//
//	*Node<T>?      OptionType{PointerType{NamedType}}
//	[]int?         SliceType{OptionType{NamedType}}
//	ref []T        RefType{SliceType{NamedType}}
//
// parseType is the entry point for every type in the language; the
// other functions in this file parse one form each and recurse through
// it for their element types. On a token that cannot start a type it
// reports an error and returns a placeholder, so callers always get a
// node and need not check for nil.
func (p *Parser) parseType() ast.Type {
	typ := p.parsePrefixedType()
	if p.tok == token.QUESTION {
		typ = &ast.OptionType{Elem: typ, Question: p.pos}
		p.next()
	}

	return typ
}

// parsePrefixedType parses the "ref", "mut" and "*" prefixes, as many
// as there are, in front of a core type. The prefixes nest right to
// left, so "ref *Node" is a borrow of a pointer, and the postfix "?" is
// left to parseType so that it applies outside all of them.
//
//	*Node          PointerType{NamedType}
//	mut *Tree      RefType{Mut: true, PointerType{NamedType}}
func (p *Parser) parsePrefixedType() ast.Type {
	switch p.tok {
	case token.REF, token.MUT:
		pos, mut := p.pos, p.tok == token.MUT
		p.next()
		return &ast.RefType{Ref: pos, Mut: mut, Elem: p.parsePrefixedType()}
	case token.MUL:
		pos := p.pos
		p.next()
		return &ast.PointerType{Star: pos, Elem: p.parsePrefixedType()}
	}

	return p.parseCoreType()
}

// parseCoreType dispatches on the current token to the parser for one
// core type form: a name, Self, a slice or array, a map, a channel, a
// function, a tuple or a struct. The map form is short enough to parse
// in place. When the token starts no type at all it reports "expected
// type" and returns a NamedType called "_", so the tree stays complete.
//
//	map[string]Entry    MapType{NamedType, NamedType}
//	Self                SelfType
func (p *Parser) parseCoreType() ast.Type {
	pos := p.pos

	switch p.tok {
	case token.IDENT:
		return p.parseNamedType()
	case token.SELF:
		p.next()
		return &ast.SelfType{Self: pos}
	case token.LBRACK:
		return p.parseSliceOrArrayType()
	case token.MAP:
		p.next()
		p.expect(token.LBRACK)
		key := p.parseType()
		p.expect(token.RBRACK)
		return &ast.MapType{Map: pos, Key: key, Value: p.parseType()}
	case token.CHAN, token.ARROW:
		return p.parseChanType()
	case token.FUNC:
		return p.parseFuncType()
	case token.LPAREN:
		return p.parseTupleType()
	case token.STRUCT:
		p.error(pos, "a struct is declared with a name, struct Name { ... }; a value that carries nothing is ()")
		p.parseStructType() // skip it
		return &ast.NamedType{Name: &ast.Ident{NamePos: pos, Name: "_"}}
	}

	p.errorExpected(pos, "type")
	return &ast.NamedType{Name: &ast.Ident{NamePos: pos, Name: "_"}}
}

// parseNamedType parses: ident ["." (ident | "type")] ["<" types ">"].
// The first identifier is the name until a "." shows it was a package,
// or the field of a loop over a type's fields, whose type is f.type.
//
//	int                 NamedType{Name: int}
//	http.Request        NamedType{Pkg: http, Name: Request}
//	arena.Index<Node>   NamedType{Pkg: arena, Name: Index, Args: [Node]}
//	f.type              NamedType{Pkg: f, Name: type}
func (p *Parser) parseNamedType() *ast.NamedType {
	typ := &ast.NamedType{Name: p.parseIdent()}
	if p.tok == token.PERIOD {
		p.next()
		typ.Pkg, typ.Name = typ.Name, p.parseNameOrType()
	}

	if p.tok == token.LSS {
		typ.Args = p.parseTypeArgs()
	}

	return typ
}

// parseNameOrType parses an identifier, or the keyword type or default,
// read as a name: what follows the "." of f.type, a field's type, and
// of f.default, its default.
func (p *Parser) parseNameOrType() *ast.Ident {
	if p.tok == token.TYPE || p.tok == token.DEFAULT {
		id := &ast.Ident{NamePos: p.pos, Name: p.tok.String()}
		p.next()
		return id
	}

	return p.parseIdent()
}

// parseTypeArgs parses "<" Type {"," Type} ">". In a type, "<" always
// opens a type argument list; the ambiguity with less-than exists only
// in expressions and is resolved there. At least one argument is
// required, so "List<>" is an error. The closing ">" goes through
// expectGtr because the scanner delivers the end of a nested list such
// as Index<entry<K, V>> as a single ">>" token.
//
//	<T>                 [NamedType]
//	<K, Index<V>>       [NamedType, NamedType{Args: [NamedType]}]
func (p *Parser) parseTypeArgs() []ast.Type {
	p.expect(token.LSS)

	var args []ast.Type
	for {
		args = append(args, p.parseTypeArg())
		if p.tok != token.COMMA {
			break
		}

		p.next()
	}

	p.expectGtr()
	return args
}

// parseTypeArg parses one type argument: a type, or a length for a
// parameter that is one, an integer literal or a constant expression in
// parentheses. A name is a type here, which the checker reads as the
// constant it names where a length is wanted.
//
//	Ring<byte, 1024>        LengthArg{BasicLit}
//	Ring<byte, (1 << 10)>   LengthArg{ParenExpr}
//	Pair<(int, string)>     TupleType
func (p *Parser) parseTypeArg() ast.Type {
	switch {
	case p.tok == token.INT:
		lit := &ast.BasicLit{ValuePos: p.pos, Kind: p.tok, Value: p.lit}
		p.next()
		return &ast.LengthArg{X: lit}
	case p.tok == token.LPAREN && p.parenIsExpr():
		lparen := p.expect(token.LPAREN)
		x := p.parseExpr()
		p.expect(token.RPAREN)
		return &ast.LengthArg{X: &ast.ParenExpr{Lparen: lparen, X: x}}
	}

	return p.parseType()
}

// parenIsExpr reports, at a "(", whether what the parentheses hold is an
// expression rather than a tuple type: a literal or an operator at their
// top level, outside the brackets of an array's length, which no type
// has, nor inside the angle brackets of a type's arguments, whose ">>"
// closes two lists, a "*" counting as one only after an operand, where
// it multiplies and does not start a pointer type. A "[" after an
// operand indexes it, and its "]" ends an operand; any other "[" starts
// an array or a slice type, [4]*int, whose "]" does not. It reads ahead
// and comes back.
func (p *Parser) parenIsExpr() bool {
	saved := p.save()
	defer p.restore(saved)
	p.next()
	depth, angles, afterOperand := 1, 0, false
	var indexes []bool // for each open "[", whether it indexes an operand
	for p.tok != token.EOF {
		closesIndex := false
		switch p.tok {
		case token.LPAREN:
			depth++
		case token.RPAREN:
			depth--
		case token.LBRACK:
			indexes = append(indexes, afterOperand)
		case token.RBRACK:
			if n := len(indexes); n > 0 {
				closesIndex = indexes[n-1]
				indexes = indexes[:n-1]
			}
		case token.LSS: // List<int> in a tuple type: a comparison is no length
			angles++
		case token.GTR:
			if angles > 0 {
				angles--
			}
		case token.SHR: // the >> that closes List<List<int>>, a shift only outside a type's arguments
			if angles > 0 {
				angles = max(angles-2, 0)
				p.next()
				continue
			}
		}

		if depth == 0 {
			return false
		}

		if depth == 1 && len(indexes) == 0 && angles == 0 {
			switch p.tok {
			case token.INT, token.FLOAT, token.CHAR, token.STRING,
				token.ADD, token.SUB, token.QUO, token.REM, token.AND, token.OR, token.XOR, token.SHL, token.SHR, token.AND_NOT,
				token.EQL, token.NEQ, token.LEQ, token.GEQ, token.LAND, token.LOR, token.NOT:
				return true
			case token.MUL:
				if afterOperand {
					return true
				}
			}
		}

		afterOperand = p.tok == token.IDENT || p.tok == token.RPAREN || closesIndex
		p.next()
	}

	return false
}

// parseSliceOrArrayType parses "[" "]" Type or "[" N "]" Type, the
// two forms that begin with a bracket. The decision is made by the
// token after the bracket: a "]" means slice, anything else is the
// array length, an expression the checker requires to be constant.
//
//	[]*Node        SliceType{PointerType{NamedType}}
//	[16]float64    ArrayType{Len: BasicLit 16, Elem: NamedType}
//	[2 * N]byte    ArrayType{Len: BinaryExpr, Elem: NamedType}
func (p *Parser) parseSliceOrArrayType() ast.Type {
	pos := p.expect(token.LBRACK)
	if p.tok == token.RBRACK {
		p.next()
		return &ast.SliceType{Lbrack: pos, Elem: p.parseType()}
	}

	length := p.parseExpr()
	p.expect(token.RBRACK)
	return &ast.ArrayType{Lbrack: pos, Len: length, Elem: p.parseType()}
}

// parseChanType parses: "chan" Type | "chan" "<-" Type | "<-" "chan" Type.
// The direction is read from the arrow's side of "chan", as in Go. An
// arrow on both sides is not consumed as a direction; it is left for
// the element type, which reports "expected 'chan'".
//
//	chan Job               ChanType{Dir: SendRecv}
//	chan<- Result<T, E>    ChanType{Dir: SendOnly}
//	<-chan struct{}        ChanType{Dir: RecvOnly}
func (p *Parser) parseChanType() *ast.ChanType {
	typ := &ast.ChanType{Begin: p.pos, Dir: ast.SendRecv}
	if p.tok == token.ARROW {
		p.next()
		typ.Dir = ast.RecvOnly
	}

	p.expect(token.CHAN)
	if p.tok == token.ARROW && typ.Dir == ast.SendRecv {
		p.next()
		typ.Dir = ast.SendOnly
	}

	typ.Elem = p.parseType()
	return typ
}

// parseFuncType parses: "func" Params [Results]. The same function
// serves a function type in a field or parameter and, once declarations
// arrive, the signature of a func declaration after its name.
//
//	func(ref T) bool                  FuncType{Params: [T], Results: [bool]}
//	func(xs ref []T) (List<T>, int)   FuncType{Params: [xs], Results: 2}
func (p *Parser) parseFuncType() *ast.FuncType {
	pos := p.expect(token.FUNC)
	return &ast.FuncType{Func: pos, Params: p.parseParams(), Results: p.parseResults()}
}

// parseParams parses "(" [Param {"," Param}] ")". A parameter is a type
// alone, as in func(T) U, or names followed by a type, as in
// (from, to NodeID, w int). An identifier followed by a comma is held
// back until the parser sees what ends the group: a type makes the held
// identifiers names of that type; a closing parenthesis makes them
// types themselves. This mirrors go/parser, which faces the same
// question with the same syntax.
//
//	(T, U)               two unnamed params: Type T, Type U
//	(from, to NodeID)    two named params, both with Type NodeID
//	(x int, f func(T))   two named params
//	(keep a, b ref T)    two named params, both marked keep
//
// A group of names shares one Type node, so (from, to NodeID) yields
// two Param values whose Type fields point at the same NamedType.
func (p *Parser) parseParams() []*ast.Param {
	return p.params(false)
}

// params parses a parameter list; variant says it is a variant's fields,
// which take attributes as a struct's fields do, where a function's
// parameters, and those of a function type inside the list, take none.
func (p *Parser) params(variant bool) []*ast.Param {
	p.expect(token.LPAREN)

	// Identifiers whose role is not yet known. Parameter lists are short,
	// so the buffer keeps them on the stack rather than the heap.
	var buf [4]*ast.Ident
	names := buf[:0]

	var params []*ast.Param
	keep := token.NoPos // where the word keep stands before the names held back
	for p.tok != token.RPAREN && p.tok != token.EOF {
		if p.tok == token.KEEP {
			switch {
			case variant:
				p.error(p.pos, "keep is written on a parameter: a variant's field is kept as its type says")
			case len(names) > 0:
				p.error(p.pos, "keep marks every name that shares the type: give "+names[0].Name+" a type of its own, "+names[0].Name+" ref T, keep b ref T")
			default:
				keep = p.pos
			}

			p.next()
		}

		if p.tok == token.IDENT && p.peek() == token.COMMA {
			names = append(names, p.parseIdent())
			p.next()
			continue
		}

		group := len(params) // the first parameter the type just read is given to
		if p.tok == token.IDENT && (typeStart[p.peek()] || p.peek() == token.ELLIPSIS) {
			names = append(names, p.parseIdent())
			dots := p.parseDots()
			typ := p.parseType()
			for _, name := range names {
				params = append(params, &ast.Param{Name: name, Keep: keep, Dots: dots, Type: typ})
			}
		} else {
			if len(names) > 0 { // types, the first of them alone marked
				params = appendTypeParams(params, names, keep)
				keep = token.NoPos
			}

			group = len(params)
			dots := p.parseDots()
			params = append(params, &ast.Param{Keep: keep, Dots: dots, Type: p.parseType()})
		}

		keep = token.NoPos
		if p.tok == token.AT { // a variant's field takes attributes as a struct's does; a function's parameter takes none
			at := p.pos
			attrs := p.readAttrs()
			if !variant {
				p.error(at, "an attribute is written on a field, a variant or a struct or enum: a parameter takes none")
			} else {
				for _, param := range params[group:] {
					p.keepAttrs(attrs, param)
				}
			}
		}

		names = names[:0]
		if p.tok != token.COMMA {
			break
		}

		p.next()
	}

	params = appendTypeParams(params, names, keep)
	p.expect(token.RPAREN)
	for i, param := range params {
		if param.Dots.IsValid() && i < len(params)-1 {
			p.error(param.Dots, "can only use ... with the final parameter")
		}
	}

	return params
}

// parseDots consumes the ... of a variadic parameter, if present, and
// returns its position.
func (p *Parser) parseDots() token.Pos {
	if p.tok != token.ELLIPSIS {
		return token.NoPos
	}

	pos := p.pos
	p.next()
	return pos
}

// appendTypeParams adds one unnamed parameter per held-back identifier,
// each identifier being a type name after all. For (T, U) it turns the
// held identifiers T and U into Param{Type: NamedType T} and
// Param{Type: NamedType U}. A keep before them marks the first, as it
// marks the one type it is written before.
func appendTypeParams(params []*ast.Param, names []*ast.Ident, keep token.Pos) []*ast.Param {
	for _, name := range names {
		params = append(params, &ast.Param{Keep: keep, Type: &ast.NamedType{Name: name}})
		keep = token.NoPos
	}

	return params
}

// parseResults parses an optional result list: one type, or several in
// parentheses. No type at all means no results. Result names are not
// part of Snello, so the parenthesized form is a plain type list.
//
//	func() int               [int]
//	func() (*Node, error)    [PointerType, error]
//	func() (int, int)?       [OptionType{TupleType}]
//	func()                   nil
func (p *Parser) parseResults() []ast.Type {
	if p.tok == token.LPAREN {
		pos := p.pos
		elems := p.parseTypeList()
		if p.tok != token.QUESTION {
			return elems
		}

		// (A, B)? is one result, an optional tuple, as it is anywhere
		// else a type is written.
		var typ ast.Type = &ast.TupleType{Lparen: pos, Elems: elems}
		if len(elems) == 1 {
			typ = elems[0]
		}

		opt := &ast.OptionType{Elem: typ, Question: p.pos}
		p.next()
		return []ast.Type{opt}
	}

	if typeStart[p.tok] {
		return []ast.Type{p.parseType()}
	}

	return nil
}

// parseTupleType parses "(" Type {"," Type} ")". A single parenthesized
// type is just that type, which is how a type is grouped under a "?":
// (ref string, ref string)? is an optional pair, and (A)? is the same
// as A?.
//
//	(A, B)      TupleType{Elems: [A, B]}
//	(A)         NamedType A
func (p *Parser) parseTupleType() ast.Type {
	pos := p.pos
	elems := p.parseTypeList()
	if len(elems) == 1 {
		return elems[0]
	}

	return &ast.TupleType{Lparen: pos, Elems: elems}
}

// parseTypeList parses "(" [Type {"," Type}] ")" and returns the types.
// It is the shared loop behind tuple types and parenthesized results;
// the caller decides what the list means.
//
//	()              nil
//	(int, string)   [int, string]
func (p *Parser) parseTypeList() []ast.Type {
	p.expect(token.LPAREN)

	var types []ast.Type
	for p.tok != token.RPAREN && p.tok != token.EOF {
		types = append(types, p.parseType())
		if p.tok != token.COMMA {
			break
		}

		p.next()
	}

	p.expect(token.RPAREN)
	return types
}

// parseStructType parses "struct" "{" {Field ";"} "}", the body of a
// struct declaration after its name. A struct exists only by
// declaration; in type position the keyword is refused (parseType).
//
//	struct Empty {}                     StructType{Fields: nil}
//	struct Rect { w, h float64; Point } StructType{Fields: [w h, Point]}
func (p *Parser) parseStructType() *ast.StructType {
	pos := p.expect(token.STRUCT)
	return &ast.StructType{Struct: pos, Fields: p.parseFieldList()}
}

// parseFieldList parses a brace-delimited list of fields: names followed
// by a type, one per line. The scanner's semicolon insertion ends each
// line, so a field is a line.
//
//	{
//		id   int           Field{Names: [id], Type: int}
//		next *Node?        Field{Names: [next], Type: OptionType}
//	}
//
// On a line that cannot start a field it reports one error and skips to
// the end of the line; on a line with trailing junk after the field it
// does the same. If the skip runs into a declaration keyword, the struct
// was never closed, and the list ends so that the declaration loop can
// pick up where the struct left off.
func (p *Parser) parseFieldList() []*ast.Field {
	if !p.expectLbrace() {
		return nil
	}

	var fields []*ast.Field
	for p.tok != token.RBRACE && p.tok != token.EOF {
		if !typeStart[p.tok] {
			p.errorExpected(p.pos, "field or '}'")
			if !p.skipFieldLine() {
				return fields
			}

			continue
		}

		fields = append(fields, p.parseField())
		if !p.expectSemi() && !p.skipFieldLine() {
			return fields
		}
	}

	p.expect(token.RBRACE)
	return fields
}

// skipFieldLine recovers inside a field list by skipping the rest of
// the line. It reports whether the list continues: false means a
// declaration start was reached, so the struct was never closed and the
// token is left for the declaration loop.
//
//	a int b }       skips "b", stops at "}": the list continues
//	a int b <nl>    skips "b", consumes the newline: the list continues
//	type            already at a declaration keyword: returns false
func (p *Parser) skipFieldLine() bool {
	p.advance(fieldEnd)
	switch p.tok {
	case token.SEMICOLON:
		p.next()
		return true
	case token.RBRACE:
		return true
	}

	return false
}

// parseField parses: ident {"," ident} Type ["=" ExprList]. As in
// parseParams, an identifier is a name only if a comma or a type follows
// it; a type alone is refused, since no type is embedded. The
// expressions after = are the fields' defaults, which the checker
// requires to be constant, one for each name.
//
//	id int          Field{Names: [id], Type: int}
//	w, h float64    Field{Names: [w, h], Type: float64}
//	port int = 80   Field{Names: [port], Type: int, Defaults: {Values: [80]}}
//	Point           refused: a field needs a name
func (p *Parser) parseField() *ast.Field {
	field := &ast.Field{}
	if p.tok == token.IDENT && (p.peek() == token.COMMA || typeStart[p.peek()]) {
		for {
			field.Names = append(field.Names, p.parseIdent())
			if p.tok != token.COMMA {
				break
			}

			p.next()
		}
	}

	field.Type = p.parseType()
	if len(field.Names) == 0 {
		p.error(field.Type.Pos(), "a field needs a name before its type: no type is embedded in another")
	}

	if p.tok == token.ASSIGN {
		pos := p.pos
		p.next()
		field.Defaults = &ast.FieldDefaults{Assign: pos, Values: p.parseExprList(token.SEMICOLON)}
	}

	p.parseAttrs(field, false)
	return field
}
