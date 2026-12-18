// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// A parameter marked keep says that what is lent there may still be used
// after the call returns: by the result, which callSources answers, or by
// another argument the function stored it in, which is answered here. The
// signature says it alone. The body relies on it and each call makes it,
// by one function, so that neither says less than the other.

// operand returns the receiver or the parameter that is the call's i-th
// operand, the receiver first when receiver says there is one.
func (s *Signature) operand(i int, receiver bool) *Var {
	if receiver {
		if i == 0 {
			return s.recv
		}

		i--
	}

	return s.params[i]
}

// operands is the number of operands a call of s has.
func (s *Signature) operands(receiver bool) int {
	if receiver {
		return 1 + len(s.params)
	}

	return len(s.params)
}

// takesBorrow reports whether a function given a value of type t may
// store a borrow in it: one lent mut that holds a borrow, or may where a
// type parameter it names stands for one that does, or one that holds a
// mut borrow itself. With opaque, the body that runs is not the
// declaration's own, a function value's or a trait's method's, and knows
// what a type parameter stands for: what is given by value may then be a
// value that holds a mut borrow.
func takesBorrow(t Type, opaque bool) bool {
	if r, lent := t.(*Ref); lent {
		return r.mut && (holdsBorrow(r.elem) || holdsTypeParam(r.elem))
	}

	return HoldsMutBorrow(t) || opaque && holdsTypeParam(t) && !isSignature(t)
}

// opaqueCall reports whether the body a call of fn runs is not that of the
// declaration decl the call goes by: a function value's, with fn nil, or
// one a type gives for a trait's.
func opaqueCall(fn *Func, decl *Signature) bool {
	return fn == nil || fn.static || decl.relays() || decl.recv != nil && isSelf(pointee(decl.recv.typ))
}

// relays reports whether the function takes a function that keeps what it
// is given, and so may keep for its own caller, by a call of it, what its
// own body could not.
func (s *Signature) relays() bool {
	return slices.ContainsFunc(s.params, func(v *Var) bool {
		f, ok := v.typ.(*Signature)
		return ok && slices.ContainsFunc(f.params, (*Var).keep)
	})
}

// isSelf reports whether t is the Self of a trait.
func isSelf(t Type) bool {
	p, ok := t.(*TypeParam)
	return ok && p.obj.name == "Self"
}

// stores reports whether the function may store its i-th operand in
// another: it is marked keep, and another takes a borrow.
func (s *Signature) stores(i int, receiver, opaque bool) bool {
	if !s.operand(i, receiver).keep() {
		return false
	}

	for j := range s.operands(receiver) {
		if j != i && takesBorrow(s.operand(j, receiver).typ, opaque) {
			return true
		}
	}

	return false
}

// storesMut reports whether what the function may store its i-th operand
// in may hold a mut borrow, through which what is stored may be changed.
func (s *Signature) storesMut(i int, receiver, opaque bool) bool {
	for j := range s.operands(receiver) {
		if t := s.operand(j, receiver).typ; j != i && takesBorrow(t, opaque) && (holdsTypeParam(t) || HoldsMutBorrow(pointee(t))) {
			return true
		}
	}

	return false
}

// lendsMut reports whether a value of type t gives a mut borrow to whoever
// holds it ref, as a lock gives its guard: by a method of its own, or of a
// part of it. seen holds the types asked about on the way.
func lendsMut(t Type, seen []*Named) bool {
	n, ok := t.(*Named)
	if !ok || slices.Contains(seen, n) {
		return false
	}

	for _, m := range n.Methods() {
		if sig, ok := m.typ.(*Signature); ok && sig.recv != nil && isBorrow(sig.recv.typ) && !isMut(sig.recv.typ) && HoldsMutBorrow(sig.results) {
			return true
		}
	}

	s, ok := n.Underlying().(*Struct)
	return ok && slices.ContainsFunc(s.fields, func(f *Var) bool { return lendsMut(f.typ, append(seen, n)) })
}

// keeping gives tie each relation a parameter marked keep makes, with
// params what the receiver and the parameters of decl are given: what is
// lent there, every argument that takes a borrow may hold. Where what is
// kept may be written through, what those hold it may hold as well.
func (p *regionPass) keeping(decl *Signature, params []regioned, receiver, opaque bool, tie func(from, to region)) {
	for i := range min(decl.operands(receiver), len(params)) {
		if !decl.stores(i, receiver, opaque) {
			continue
		}

		var written []region
		params[i].everyWritten(func(g region) { written = append(written, g) })
		for j := range min(decl.operands(receiver), len(params)) {
			t := decl.operand(j, receiver).typ
			if j == i || !takesBorrow(t, opaque) {
				continue
			}

			into := params[j]
			if behind, _, _, lent := into.target(); lent {
				into = behind
			}

			holds := func(g region) {
				for _, kept := range params[i].regions {
					tie(kept, g)
				}

				for _, back := range written {
					tie(g, back)
				}
			}
			if holdsTypeParam(t) {
				into.every(holds) // whatever the types that stand there hold
				continue
			}

			for _, g := range into.regions {
				holds(g)
			}
		}
	}
}

// keptByTypes reports whether the function op, which marks a parameter
// keep, may be given for the parameter the call being checked has at
// index at, of the function type want, which marks none: Reduce takes a
// func(T, T) T, and what is given for a T goes into a T alone, as the two
// being one type parameter says, so a call of it by that type knows as
// much as the mark tells. The callee may only call it: one that keeps it
// could let it be called by a type that says nothing.
func (c *Checker) keptByTypes(op operand, want Type, at int, arg ast.Expr) bool {
	have, ok := op.typ.(*Signature)
	if !ok {
		return false
	}

	sig, ok := want.(*Signature)
	if !ok || !sameFunction(have, sig) {
		return false
	}

	param, callee := declared(c.calling, at)
	if param == nil {
		return false
	}

	decl, ok := param.typ.(*Signature)
	if !ok || len(decl.params) != len(have.params) || holdsBorrow(decl.results) {
		return false
	}

	marked := ""
	for i, p := range have.params {
		if !p.keep() || sig.params[i].keep() {
			continue
		}

		shared, ok := decl.params[i].typ.(*TypeParam)
		if !ok {
			return false
		}

		for j, q := range have.params {
			into := decl.params[j].typ
			if j != i && takesBorrow(q.typ, true) && (holdsBorrow(pointee(into)) || slices.ContainsFunc(typeParamsIn(into, nil), func(t *TypeParam) bool { return t != shared })) {
				return false // stored where the types do not say
			}
		}

		marked = p.name
	}

	if marked == "" {
		return false
	}

	name := "the closure"
	if _, written := unparen(arg).(*ast.FuncLit); !written {
		name = exprText(arg)
	}

	c.keepCalls = append(c.keepCalls, keepCall{param, callee, name + " keeps " + marked + " after the call", arg.Pos(), "write keep in the function type " + callee + " takes"})
	return true
}

// keepsBeyond reports that the method have marks a parameter keep where the
// trait's want, whose own is unmarked, does not.
func (c *Checker) keepsBeyond(kept, unmarked *Var, have, want string) {
	c.errorDetail(kept.pos, have+" keeps "+kept.name+", and "+want+" does not say so: write keep there as well, or store a clone", &scanner.Detail{
		Head: have + " keeps " + kept.name + ", and " + want + " does not say so", Label: "kept here",
		Marks: []scanner.Mark{c.markOf(unmarked.pos, "not marked here")}, Advice: "store a clone, or write keep in the trait as well where it is yours",
	})
}

// keepable checks the marks of the function type sig, once the types it
// names are resolved.
func (c *Checker) keepable(sig *Signature) {
	if !c.declared {
		c.pendingKeeps = append(c.pendingKeeps, sig)
		return
	}

	c.checkKeeps("", sig, true)
}

// checkKeeps checks where the word keep is written in the signature of
// the function called name: on what holds a borrow, and where the
// function has somewhere to keep it, its result or an argument that takes
// a borrow. A function type, which name is empty for, answers the first
// alone. With opaque, a trait declares it.
func (c *Checker) checkKeeps(name string, sig *Signature, opaque bool) {
	receiver := sig.recv != nil
	for i := range sig.operands(receiver) {
		v := sig.operand(i, receiver)
		switch {
		case !v.keep() || v.typ == Typ[Invalid]:
		case name != "" && v.name == "":
			c.errorf(v.pos, "a parameter marked keep needs a name of its own: keep is a word of the language, as ref and mut are; give it one, keep name ref string")
		case sig.variadic && v == sig.params[len(sig.params)-1] && isBorrow(v.typ):
			c.errorf(v.pos, token.KEEP.String()+" is not written on a variadic ...ref parameter: what is given for "+v.name+" is lent for the call alone; leave the word out")
		case !holdsBorrow(v.typ) && !isSelf(v.typ):
			c.errorf(v.pos, token.KEEP.String()+" is for a borrow: "+v.name+" is "+v.typ.String()+", and nothing is lent there; leave the word out")
		case name != "" && !holdsBorrow(sig.results) && !sig.stores(i, receiver, opaque) && !hasInvalid(sig): // a type of the signature that failed was reported already, and may be the borrow
			c.errorf(v.pos, name+" has nowhere to keep "+v.name+": it returns no borrow, and no mut argument holds one; leave the word out")
		}
	}
}
