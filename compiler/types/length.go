// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strconv"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/scanner"
)

// A length parameter, N: int, is a type parameter that stands for a
// constant int, the length an instance gives it: Ring<byte, 1024>. Its
// name is declared as a constant whose length is the parameter, as the
// length a match arm's shape [N]E binds is, so that N is a value in the
// body and the length of an array in a type, [N]T. An instance maps the
// parameter to a Length, as it maps a type parameter to a type.

// A Length is the length an instance gives a length parameter.
type Length struct {
	n int64
}

// NewLength returns the length n, as an instance holds it.
func NewLength(n int64) *Length { return &Length{n: n} }

// Value returns the length.
func (l *Length) Value() int64 { return l.n }

// Underlying returns the length itself.
func (l *Length) Underlying() Type { return l }

// String writes the length as a program writes it, 1024.
func (l *Length) String() string { return strconv.FormatInt(l.n, 10) }

// lengthOfArray is what an array's length is as a type argument: the
// length parameter it is written with, or its length.
func lengthOfArray(a *Array) Type {
	if a.lenParam != nil {
		return a.lenParam
	}

	return NewLength(a.len)
}

// lengthBound reports whether a type parameter's bounds make it a
// length parameter: the one bound int, the predeclared one.
func (c *Checker) lengthBound(p *ast.TypeParam) bool {
	if len(p.Bounds) != 1 {
		return false
	}

	n, ok := p.Bounds[0].(*ast.NamedType)
	return ok && n.Pkg == nil && len(n.Args) == 0 && n.Name.Name == Typ[Int].name && c.resolve(n.Name.Name) == Universe.Lookup(Typ[Int].name)
}

// typeBounds refuses a bound of the type parameter p that is a type and
// no trait: int beside another bound, another integer type, or any
// other type. It returns the bounds left to read as traits.
func (c *Checker) typeBounds(p *ast.TypeParam) []ast.Type {
	var traits []ast.Type
	for _, b := range p.Bounds {
		n, ok := b.(*ast.NamedType)
		if !ok || n.Pkg != nil {
			traits = append(traits, b)
			continue
		}

		tn, ok := c.resolve(n.Name.Name).(*TypeName)
		if !ok || traitOf(tn) != nil {
			traits = append(traits, b)
			continue
		}

		if basic, ok := tn.typ.(*Basic); ok && basic.info&IsInteger != 0 {
			c.errorDetail(b.Pos(), "a length parameter is bounded by int alone", &scanner.Detail{Write: "<N: int>"})
		} else {
			c.errorf(b.Pos(), n.Name.Name+" is not a trait: a type parameter is bounded by traits, or by int for a length")
		}
	}

	return traits
}

// typeArg resolves the type argument a written for the parameter p of
// the generic declaration named of: a type for a type parameter, and a
// length for a length parameter, a constant int or a length parameter
// of the declaration around it passed on.
func (c *Checker) typeArg(a ast.Type, p *TypeParam, of string) Type {
	if p.length {
		return c.lengthArg(a, p, of)
	}

	if l, ok := a.(*ast.LengthArg); ok {
		c.errorf(a.Pos(), of+"'s "+p.obj.name+" is a type, not "+exprText(l.X))
		return Typ[Invalid]
	}

	if id, ok := lengthName(a); ok {
		if k, ok := c.resolve(id.Name).(*Const); ok && k.length != nil {
			c.errorf(a.Pos(), of+"'s "+p.obj.name+" is a type, not the length "+id.Name)
			return Typ[Invalid]
		}
	}

	return c.typ(a)
}

// lengthArg resolves a written for the length parameter p of of: a
// literal or an expression in parentheses, a constant's name, or a
// length parameter's, passed on. Anything else is refused.
func (c *Checker) lengthArg(a ast.Type, p *TypeParam, of string) Type {
	if l, ok := a.(*ast.LengthArg); ok {
		return NewLength(c.arrayLen(l.X))
	}

	n, ok := a.(*ast.NamedType)
	if ok && len(n.Args) == 0 {
		var x ast.Expr = n.Name
		var obj Object
		if n.Pkg != nil {
			x = &ast.SelectorExpr{X: n.Pkg, Sel: n.Name}
			obj = c.qualified(n.Pkg, n.Name)
		} else {
			obj = c.resolve(n.Name.Name)
		}

		if k, ok := obj.(*Const); ok && k.length != nil { // a length parameter of the declaration around, passed on
			c.lookup(n.Name)
			return k.length
		}

		if _, isType := obj.(*TypeName); !isType && obj != nil { // a constant, or a value that is none, which the array's message refuses
			return NewLength(c.arrayLen(x))
		}
	}

	if t := c.typ(a); t != Typ[Invalid] {
		c.errorf(a.Pos(), of+"'s "+p.obj.name+" is a length: give it a constant int, not "+t.String())
	}

	return Typ[Invalid]
}

// lengthArrayLit checks e, a literal of t, an array whose length a
// parameter gives: written empty, its zero value, the zero value of
// its element in every slot, which an element with none does not have.
// Its elements are not written, since how many fit is each instance's.
func (c *Checker) lengthArrayLit(e *ast.CompositeLit, t Type, a *Array) operand {
	switch {
	case len(e.Elts) > 0:
		c.errorDetail(e.Lbrace, "an array of a length parameter's length is written empty, "+t.String()+"{}, or made with make("+t.String()+", v)", &scanner.Detail{Head: "an array whose length is a parameter cannot list its elements", Write: t.String() + "{}"})
		c.looseElements(e.Elts)
		return invalidOperand
	case !hasZero(a.elem):
		c.errorf(e.Lbrace, t.String()+" has no zero value: "+a.elem.String()+" has none")
		return invalidOperand
	}

	return operand{value, t, nil, nil}
}

// lengthIndex records the index of e, into an array a length parameter
// sizes, when it is a constant, for each instance to hold to its length.
func (c *Checker) lengthIndex(e *ast.IndexExpr) {
	if !c.constantExpr(e.Index) {
		return
	}

	_, v := c.constValue(e.Index, nil, "index")
	if v.kind != ConstInt || !v.i.IsInt64() {
		return
	}

	if c.lengthIndexes == nil {
		c.lengthIndexes = make(map[*ast.IndexExpr]int64)
	}

	c.lengthIndexes[e] = v.i.Int64()
}

// lengthIndex refuses the constant index e of the instance sub when it
// is past the length the instance gives its array.
func (w *reachWalk) lengthIndex(e *ast.IndexExpr, sub map[*TypeParam]Type) {
	at, ok := w.lengthIndexes[e]
	if !ok || sub == nil {
		return
	}

	a, ok := pointee(w.info.Types[e.X]).Underlying().(*Array)
	if !ok || a.lenParam == nil {
		return
	}

	if length, ok := subst(a.lenParam, sub).(*Length); ok && at >= length.n {
		w.report(w.where() + "index " + strconv.FormatInt(at, 10) + " out of bounds for " + subst(a, sub).String() + "; use an index below every length the function is used with, or check the length first")
	}
}

// isLength reports whether x names a length parameter, or the length a
// match arm's shape binds: a value each instance gives.
func (c *Checker) isLength(x ast.Expr) bool {
	id, ok := unparen(x).(*ast.Ident)
	if !ok {
		return false
	}

	k, ok := c.resolve(id.Name).(*Const)
	return ok && k.length != nil
}

// lengthName returns the name a written type argument is when it is a
// name alone, which may name a constant.
func lengthName(a ast.Type) (*ast.Ident, bool) {
	n, ok := a.(*ast.NamedType)
	if !ok || n.Pkg != nil || len(n.Args) > 0 {
		return nil, false
	}

	return n.Name, true
}
