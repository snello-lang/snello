// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"

	"github.com/snello-lang/snello/compiler/ast"
)

// A generic body is checked once, with its type parameters standing for
// themselves, and a type argument may hold a borrow the body cannot see.
// A call relates the regions of what each argument gives for a type
// parameter (regioncall.go); what is left to ask of the instance is that
// it keeps no borrow where none may be kept.

// A binding is a type parameter of a declaration and what it stands for
// in a call.
type binding struct {
	p      *TypeParam
	arg    Type
	behind bool // met only behind a written borrow, ref T, where a T that is a borrow itself is written as one
}

// passBorrows checks a call of fn, whose signature in the call is inst,
// when a type argument holds a borrow: an instance that would keep one
// in a map, a channel or a pointer is refused, and what the argument
// would hide in a trait value is asked once every body is checked.
func (c *Checker) passBorrows(e *ast.CallExpr, fn *Func, inst *Signature) {
	decl := genericSig(fn)
	if decl == nil {
		return
	}

	borrowed := false
	for _, b := range c.bindingsOf(e, decl, inst) {
		if holdsBorrow(b.arg) {
			borrowed = true
			c.pendingHides = append(c.pendingHides, pendingHide{b.p, b.arg, e.Lparen, exprText(e.Fun)})
		}
	}

	if borrowed {
		c.ownedParts(inst, e.Lparen)
	}
}

// genericSig returns the declared signature fn was made from by
// substitution, or fn's own when it has type parameters of its own:
// what a call of fn is matched against. Nil when fn is not generic.
func genericSig(fn *Func) *Signature {
	root := fn.Origin()
	decl, ok := root.typ.(*Signature)
	if !ok || root == fn && decl.tparams == nil {
		return nil
	}

	return decl
}

// isFuncLit reports whether e is a closure written out.
func isFuncLit(e ast.Expr) bool {
	_, ok := unparen(e).(*ast.FuncLit)
	return ok
}

// bindingsOf returns what each type parameter of decl, the signature the
// callee of e is declared with, stands for in the call, whose signature
// is inst. A type argument met only behind a written borrow is read from
// what the call was checked with, or from what the receiver implements
// its trait with, since a borrow of a borrow is written as one.
func (c *Checker) bindingsOf(e *ast.CallExpr, decl, inst *Signature) []binding {
	var checked []binding
	if args := c.typeArgsOf(e); len(args) == len(decl.tparams) {
		for i, p := range decl.tparams {
			checked = append(checked, binding{p: p, arg: args[i]})
		}
	}

	return bindings(decl, inst, checked)
}

// typeArgsOf returns the type arguments the call e, or nil, was checked
// with, written or inferred.
func (c *Checker) typeArgsOf(e *ast.CallExpr) []Type {
	if e == nil {
		return nil
	}

	if id := calleeName(e.Fun); id != nil {
		return c.info.Instances[id].TypeArgs
	}

	return nil
}

// bindings matches a declared signature against the signature it has
// in a call and returns what each type parameter stands for, in the
// order the parameters are met: those known, the receiver's, the
// parameters', the result's.
func bindings(decl, inst *Signature, known []binding) []binding {
	bs := known
	if decl.recv != nil && inst.recv != nil {
		bs = bind(decl.recv.typ, inst.recv.typ, bs)
	}

	for i, p := range decl.params {
		if i < len(inst.params) {
			bs = bind(p.typ, inst.params[i].typ, bs)
		}
	}

	bs = bind(decl.results, inst.results, bs)
	for i := range bs {
		if bs[i].behind {
			if t := implementedWith(bs, bs[i].p); t != nil {
				bs[i].arg, bs[i].behind = t, false
			}
		}
	}

	return bs
}

// implementedWith returns the type argument p of a trait stands for in
// the trait another of the bindings implements, or nil.
func implementedWith(bs []binding, p *TypeParam) Type {
	for _, b := range bs {
		for _, t := range b.p.bounds {
			if t == nil {
				continue
			}

			i := slices.Index(traitArgs(t), Type(p))
			if i < 0 {
				continue
			}

			given := listedArguments(b.arg, t)
			if given == nil {
				return nil
			}

			if n, ok := b.arg.(*Named); ok && len(n.targs) > 0 {
				return subst(given[i], n.substitution())
			}

			return given[i]
		}
	}

	return nil
}

// bind matches the declared type d against t, the same type with
// arguments in place of type parameters, and appends what each type
// parameter met for the first time stands for.
func bind(d, t Type, bs []binding) []binding {
	if d == nil || t == nil {
		return bs
	}

	switch d := d.(type) {
	case *TypeParam:
		for i := range bs {
			if bs[i].p == d {
				if bs[i].behind {
					bs[i].arg, bs[i].behind = t, false
				}

				return bs
			}
		}

		return append(bs, binding{p: d, arg: t})
	case *Ref:
		t, ok := t.(*Ref)
		if !ok {
			return bs
		}

		p, bare := d.elem.(*TypeParam)
		if !bare {
			return bind(d.elem, t.elem, bs)
		}

		if !slices.ContainsFunc(bs, func(b binding) bool { return b.p == p }) {
			bs = append(bs, binding{p: p, arg: t.elem, behind: true})
		}
	case *Pointer:
		if t, ok := t.(*Pointer); ok {
			return bind(d.elem, t.elem, bs)
		}
	case *Option:
		if t, ok := t.(*Option); ok {
			return bind(d.elem, t.elem, bs)
		}
	case *Slice:
		if t, ok := t.(*Slice); ok {
			return bind(d.elem, t.elem, bs)
		}
	case *Array:
		if t, ok := t.(*Array); ok {
			return bind(d.elem, t.elem, bs)
		}
	case *Chan:
		if t, ok := t.(*Chan); ok {
			return bind(d.elem, t.elem, bs)
		}
	case *Result:
		if t, ok := t.(*Result); ok {
			return bind(d.err, t.err, bind(d.val, t.val, bs))
		}
	case *Map:
		if t, ok := t.(*Map); ok {
			return bind(d.value, t.value, bind(d.key, t.key, bs))
		}
	case *Tuple:
		if t, ok := t.(*Tuple); ok && len(t.elems) == len(d.elems) {
			for i := range d.elems {
				bs = bind(d.elems[i], t.elems[i], bs)
			}
		}
	case *Signature:
		if t, ok := t.(*Signature); ok && len(t.params) == len(d.params) {
			for i := range d.params {
				bs = bind(d.params[i].typ, t.params[i].typ, bs)
			}

			return bind(d.results, t.results, bs)
		}
	case *Named:
		if t, ok := t.(*Named); ok {
			da, ta := typeArgs(d), typeArgs(t)
			for i := range min(len(da), len(ta)) {
				bs = bind(da[i], ta[i], bs)
			}
		}
	}

	return bs
}
