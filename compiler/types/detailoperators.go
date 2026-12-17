// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// The details of the errors about operators: two sides of different
// types, and a comparison of a type that has no order or no equality.

// orderings gives, for each comparison operator, the test of Cmp's result
// that means the same, and "" for any other token.
var orderings = [...]string{token.LSS: "== Less", token.LEQ: "!= Greater", token.GTR: "== Greater", token.GEQ: "!= Less"}

// A listed is the place where a type or type parameter names the traits it
// implements.
type listed struct {
	mark scanner.Mark // marks the place
	edit scanner.Edit // adds a trait there
}

// unlikeDetail returns the detail of the operation e, whose two sides have
// the different types x and y.
func (c *Checker) unlikeDetail(e *ast.BinaryExpr, x, y Type) *scanner.Detail {
	d := &scanner.Detail{
		Head:  "the two sides of " + e.Op.String() + " differ: " + named(e.X) + " is " + aType(x) + ", and " + named(e.Y) + " is " + aType(y),
		Marks: []scanner.Mark{c.markOn(e.X, givenText(x)), c.markOn(e.Y, givenText(y))},
	}

	for _, side := range []struct {
		of       ast.Expr
		have, to Type
	}{{e.X, x, y}, {e.Y, y, x}} {
		if o, ok := side.have.(*Option); ok && Identical(o.elem, side.to) {
			d.Head = named(side.of) + " may be None, so " + e.Op.String() + " cannot use it yet"
			c.tellConversions(d, side.of, side.have, side.to, "")
			return d
		}
	}

	if hasInfo(x, IsNumeric) && hasInfo(y, IsNumeric) && !holdsEvery(x, y) { // the narrower side takes the type of the wider
		c.tellConversions(d, e.Y, y, x, "")
		c.tellConversions(d, e.X, x, y, "")
		return d
	}

	if hasInfo(x, IsString) {
		c.tellConversions(d, e.Y, y, x, "")
		return d
	}

	c.tellConversions(d, e.X, x, y, "")
	c.tellConversions(d, e.Y, y, x, "")
	return d
}

// unorderedDetail returns the detail of the operator of e applied to two
// values of type t, which does not support it. For <, <=, > and >=, the
// fix compares with Cmp.
func (c *Checker) unorderedDetail(e *ast.BinaryExpr, t Type) *scanner.Detail {
	test := ""
	if int(e.Op) < len(orderings) {
		test = orderings[e.Op]
	}

	if test == "" {
		return c.undefinedOperator(e, t)
	}

	d := &scanner.Detail{
		Head:  e.Op.String() + " compares numbers and text, and " + named(e.X) + " is " + aType(t),
		Marks: []scanner.Mark{c.markOn(e.X, aType(t)), c.markOn(e.Y, aType(t))},
	}

	d.Advice = "compare with Cmp, which a type that lists Ord has"
	compared := scanner.Edit{Pos: c.position(e.X.Pos()), Old: writtenAs(e), New: operandText(e.X) + ".Cmp(ref " + operandText(e.Y) + ") " + test}
	if listed, ok := c.listing(t, OrdTrait); ok {
		d.Marks = append(d.Marks, listed.mark)
		say := "ask that " + t.String() + " has an order, and compare with Cmp"
		if _, generic := t.(*TypeParam); !generic {
			say = "list Ord" + derivedHow(OrdTrait) + ", and compare with Cmp"
		}

		d.Fixes = []scanner.Fix{{Say: say, Edits: []scanner.Edit{listed.edit, compared}}}
	} else {
		d.Fixes = []scanner.Fix{{Say: "compare with Cmp", Edits: []scanner.Edit{compared}}}
	}

	return d
}

// unequalDetail returns the detail of a comparison of two values of type t
// with == or !=, when t does not list Eq. The fix lists it.
func (c *Checker) unequalDetail(e *ast.BinaryExpr, t Type) *scanner.Detail {
	d := &scanner.Detail{
		Head:  aType(t) + " cannot be compared with " + e.Op.String(),
		Marks: []scanner.Mark{c.markOn(e.X, aType(t))},
	}

	if listed, ok := c.listing(t, EqTrait); ok {
		d.Marks = append(d.Marks, listed.mark)
		d.Fixes = []scanner.Fix{{Say: "list Eq" + derivedHow(EqTrait), Edits: []scanner.Edit{listed.edit}}}
	}

	return d
}

// undefinedOperator returns the detail of an operator that the type t does
// not have, and that no other form replaces.
func (c *Checker) undefinedOperator(e *ast.BinaryExpr, t Type) *scanner.Detail {
	return &scanner.Detail{
		Head: aType(t) + " has no " + e.Op.String(), Advice: "use a type that has it, or call a method that does the same",
		Marks: []scanner.Mark{c.markOn(e.X, aType(t)), c.markOn(e.Y, aType(t))},
	}
}

// listing returns the place where t lists its traits, with the edit that
// adds tr to them. It returns false when t is not declared in the package,
// is generic, or implements tr already.
func (c *Checker) listing(t Type, tr *Trait) (listed, bool) {
	if implements(t, tr) {
		return listed{}, false
	}

	name := tr.obj.name
	switch t := t.(type) {
	case *TypeParam:
		for _, f := range c.syntax {
			for _, d := range f.Decls {
				for _, p := range typeParamsOf(d) {
					if p.Name.NamePos != t.obj.pos {
						continue
					}

					with := p.Name.Name + ": " + name
					old := p.Name.Name
					if len(p.Bounds) > 0 {
						old = p.Name.Name + ": " + ast.SourceType(p.Bounds[0])
						with = old + " + " + name
					}

					return listed{c.markOf(p.Name.NamePos, t.String()+" may be any type"), scanner.Edit{Pos: c.position(p.Name.NamePos), Old: old, New: with}}, true
				}
			}
		}
	case *Named:
		d := c.typeDeclared(t)
		if d == nil || len(d.TypeParams) > 0 {
			return listed{}, false
		}

		old := d.Name.Name
		with := old + " impl " + name
		if len(d.Impls) > 0 {
			old += " impl " + ast.SourceType(d.Impls[0])
			with = old + ", " + name
		}

		return listed{c.markOf(d.Name.NamePos, "declared here"), scanner.Edit{Pos: c.position(d.Name.NamePos), Old: old, New: with}}, true
	}

	return listed{}, false
}

// typeDeclared returns the declaration of t, or nil when another package
// declares it.
func (c *Checker) typeDeclared(t *Named) *ast.TypeDecl {
	for _, f := range c.syntax {
		for _, d := range f.Decls {
			if d, ok := d.(*ast.TypeDecl); ok && d.Name != nil && d.Name.NamePos == t.obj.pos {
				return d
			}
		}
	}

	return nil
}

// typeParamsOf returns the type parameters of a function or type
// declaration.
func typeParamsOf(d ast.Decl) []*ast.TypeParam {
	switch d := d.(type) {
	case *ast.FuncDecl:
		return d.TypeParams
	case *ast.TypeDecl:
		return d.TypeParams
	}

	return nil
}

// operandText returns the text of e, in parentheses when a selector or a
// ref beside it would otherwise apply to a part of e alone.
func operandText(e ast.Expr) string {
	switch e.(type) {
	case *ast.BinaryExpr, *ast.UnaryExpr, *ast.CoalesceExpr, *ast.IfExpr, *ast.MatchExpr:
		return "(" + writtenAs(e) + ")"
	}

	return writtenAs(e)
}
