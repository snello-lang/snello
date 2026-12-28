// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"cmp"
	"slices"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// The rules of a struct that implements Opaque: only its own package
// makes a value of it. It has no zero value (zeroWalk.has), so nothing
// makes one by leaving it out and no conversion gives one; another
// package writes no literal of it, builds none by reflection and sees
// none as another type through a borrow (viewRefused); and it exports no
// field, so another package changes nothing in a value it was given.

// opaqueElsewhere reports whether t is an Opaque struct of a package
// other than pkg.
func opaqueElsewhere(t Type, pkg *Package) bool {
	n, ok := t.(*Named)
	return ok && n.obj.pkg != pkg && n.Implements(OpaqueTrait)
}

// opaqueLiteral refuses a literal of another package's Opaque struct,
// and reports whether it did.
func (c *Checker) opaqueLiteral(e *ast.CompositeLit, t Type) bool {
	if !opaqueElsewhere(t, c.pkg) {
		return false
	}

	maker := makerOf(t)
	if maker == "" {
		maker = "its package's functions"
	}

	c.errorf(e.Lbrace, "cannot build "+t.String()+" with a literal: it is Opaque, so only package "+t.(*Named).obj.pkg.name+" makes one; use "+maker)
	c.looseElements(e.Elts)
	return true
}

// noZero says that t, a type without a zero value, has none, and of an
// Opaque struct why: each refusal of a zero value goes on from there.
func noZero(t Type) string {
	if n, ok := t.(*Named); ok && n.Implements(OpaqueTrait) {
		return t.String() + " is Opaque, made only by package " + n.obj.pkg.name + ", and has no zero value"
	}

	return t.String() + " has no zero value"
}

// opaqueUse is what a program does instead of what only the package of
// n, an Opaque struct, may.
func opaqueUse(n *Named) string {
	return "; use what package " + n.obj.pkg.name + " exports for it"
}

// makerOf returns the name a program calls the first exported function
// by that gives a value of t, an Opaque struct: one of the type itself,
// simd.AES.Detect, or else one of its package, sync.NewSharded, and one
// that takes a t, which a program without one cannot call, only when
// there is no other. It returns "" when the package exports none, and
// when t is not Opaque.
func makerOf(t Type) string {
	n, ok := t.(*Named)
	if !ok || !n.Implements(OpaqueTrait) {
		return ""
	}

	pkg, taker := n.obj.pkg, ""
	for _, m := range n.Origin().methods {
		if m.static && ast.IsExported(m.name) && gives(m, n) {
			name := pkg.name + "." + n.obj.name + "." + m.name
			if !asksFor(m, n) {
				return name
			}

			taker = cmp.Or(taker, name)
		}
	}

	for _, name := range pkg.Scope().Names() {
		if fn, ok := pkg.Scope().Lookup(name).(*Func); ok && ast.IsExported(name) && gives(fn, n) {
			if !asksFor(fn, n) {
				return pkg.name + "." + name
			}

			taker = cmp.Or(taker, pkg.name+"."+name)
		}
	}

	return taker
}

// gives reports whether fn returns a value of n, whatever its type
// arguments, alone or in an option or a result.
func gives(fn *Func, n *Named) bool {
	sig, ok := fn.typ.(*Signature)
	if !ok {
		return false
	}

	t := sig.results
	switch r := t.(type) {
	case *Option:
		t = r.elem
	case *Result:
		t = r.val
	}

	given, ok := t.(*Named)
	return ok && given.Origin() == n.Origin()
}

// asksFor reports whether fn, which gives a value of n, has a parameter
// that holds one, whatever its type arguments: a value, a borrow, or a
// slice of them.
func asksFor(fn *Func, n *Named) bool {
	return slices.ContainsFunc(fn.typ.(*Signature).params, func(p *Var) bool {
		found := false
		walkTypes(p.typ, func(t Type) {
			held, ok := t.(*Named)
			found = found || ok && held.Origin() == n.Origin()
		})

		return found
	})
}

// checkOpaque refuses Opaque, or a trait that refines it, listed on n at
// pos, when n cannot be: a type that is no struct, one that exports a
// field, and one that implements Reflect, which lets every package
// build it. It reports whether it refused.
func (c *Checker) checkOpaque(n *Named, pos token.Pos) bool {
	st, ok := n.Underlying().(*Struct)
	if !ok {
		c.errorf(pos, n.obj.name+" cannot be Opaque: only a struct can be; hold its value in a struct, in a field that is not exported")
		return true
	}

	if n.Implements(ReflectTrait) {
		c.errorf(pos, n.obj.name+" cannot be Opaque and Reflect: Reflect lets every package build one, and Opaque lets none; keep one of the two")
		return true
	}

	for _, f := range st.fields {
		if ast.IsExported(f.name) {
			c.errorf(pos, n.obj.name+" cannot be Opaque: its field "+f.name+" is exported, so any package could change it; give it a name that begins with a lower-case letter, and export a method that reads it")
			return true
		}
	}

	return false
}
