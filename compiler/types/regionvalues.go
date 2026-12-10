// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// What a temporary is made of: the pass asks whether one is data of the
// program, which nothing drops, and whether one is a borrow of a view's
// header, which a result seldom can hold.

// noInstr ends a list of instructions.
const noInstr = -1

// indexMade indexes where each temporary of the form is made, in the
// blocks control reaches: the instruction that makes it, and for the
// value of an if, a match, a ?? or a ?, each store of an arm's value
// into it.
func (p *regionPass) indexMade() {
	f := p.form
	p.firstMade = slices.Grow(p.firstMade[:0], len(f.Temps))[:len(f.Temps)]
	p.nextMade = slices.Grow(p.nextMade[:0], len(f.Instrs))[:len(f.Instrs)]
	for i := range p.firstMade {
		p.firstMade[i] = noInstr
	}

	for _, b := range f.order {
		for i := f.Blocks[b].To - 1; i >= f.Blocks[b].From; i-- {
			if t := madeInto(&f.Instrs[i]); t != NoTemp {
				p.nextMade[i], p.firstMade[t] = p.firstMade[t], i
			}
		}
	}
}

// madeInto is the temporary the instruction makes or stores a value
// into, or NoTemp.
func madeInto(in *Instr) int {
	switch in.Op {
	case OpBorrow, OpMake, OpCall:
		if in.To.IsValue() && in.To.Path == "" {
			return in.To.Temp
		}
	case OpStore:
		if in.Place.IsValue() && in.Place.Path == "" {
			return in.Place.Temp
		}
	}

	return NoTemp
}

// static reports whether the value in the temporary t is data of the
// program, which outlives every statement: a literal or one of the
// language's constants, or the string of an if or a match whose arms
// are each one. The value of an if or a match of numbers is copied into
// a slot of the function, which the statement ends.
func (p *regionPass) static(t int) bool {
	found := false
	for i := p.firstMade[t]; i != noInstr; i = p.nextMade[i] {
		in := &p.form.Instrs[i]
		switch {
		case in.Op == OpMake && len(in.Args) == 0 && p.checker.static(in.Expr):
		case in.Op == OpStore && in.To.IsValue() && in.To.Path == "" && stringValue(p.form.Temps[in.To.Temp].Type) && p.static(in.To.Temp):
		default:
			return false
		}

		found = true
	}

	return found
}

// stringValue reports whether a value of type t, stored into the value
// of an if or a match, is a string: t is string, or t is nil, the value
// of an if that follows an else, which the typing gives no type of its
// own and whose arms static checks one by one.
func stringValue(t Type) bool {
	return t == nil || isString(t)
}

// headerOf returns the view the operand o is a mut borrow of the header
// of, mut s[1:], when it is one.
func (p *regionPass) headerOf(o Operand) (Operand, bool) {
	if !o.IsValue() || o.Path != "" {
		return Operand{}, false
	}

	i := p.firstMade[o.Temp]
	if i == noInstr || p.nextMade[i] != noInstr || p.form.Instrs[i].Op != OpMake {
		return Operand{}, false
	}

	in := &p.form.Instrs[i]
	u, ok := unparen(in.Expr).(*ast.UnaryExpr)
	if !ok || u.Op != token.MUT || len(in.Args) != 1 || !in.Args[0].IsValue() || !p.form.Temps[in.Args[0].Temp].View {
		return Operand{}, false
	}

	return in.Args[0], true
}

// canHold reports whether a value of type t can hold a value of type u:
// is one, or holds one in an element, a field, a variant or a type
// argument, a named type looked into once. A type parameter, a trait
// and a function can hold anything.
func canHold(t, u Type) bool { return canHoldBy(t, u, func(*TypeParam) bool { return true }) }

// canHoldBy is canHold, where opaque says whether a type parameter that is
// not u can hold one.
func canHoldBy(t, u Type, opaque func(*TypeParam) bool) bool {
	var seen []*Named
	var holds func(t Type) bool
	any := func(types []Type) bool { return slices.ContainsFunc(types, holds) }
	fields := func(vars []*Var) bool {
		return slices.ContainsFunc(vars, func(v *Var) bool { return holds(v.typ) })
	}
	holds = func(t Type) bool {
		if Identical(t, u) {
			return true
		}

		switch t := t.(type) {
		case *TypeParam:
			return opaque(t)
		case *Trait, *Signature:
			return true
		case *Named:
			if slices.Contains(seen, t) {
				return false
			}

			seen = append(seen, t)
			return holds(t.Underlying()) || any(typeArgs(t))
		case *Ref:
			return holds(t.elem)
		case *Pointer:
			return holds(t.elem)
		case *Option:
			return holds(t.elem)
		case *Slice:
			return holds(t.elem)
		case *Array:
			return holds(t.elem)
		case *Chan:
			return holds(t.elem)
		case *Result:
			return holds(t.val) || holds(t.err)
		case *Map:
			return holds(t.key) || holds(t.value)
		case *Tuple:
			return any(t.elems)
		case *Struct:
			return fields(t.fields)
		case *Enum:
			return slices.ContainsFunc(t.variants, func(v *Variant) bool { return fields(v.fields) })
		}

		return false
	}
	return holds(t)
}
