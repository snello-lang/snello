// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import "slices"

// A generic declaration says more of its type parameters than where its
// parameters and fields name them. A bound, I: Iterator<T>, says what a
// value of I gives is a T. A function it takes, f func(T) U, makes a U of
// a T, and one that is lent something, f func(ref T) U, may make a U that
// holds what it is lent. These are the ties between them.
//
// They are read two ways by one function, as the rule for a result's
// regions is: the body of the declaration relies on them, and each call
// of it, and each instance of a declared type, makes them. A body relies
// on nothing a bound says: it is by the bound's methods that it has a T of
// an I, and those say it themselves.

// writtenRegion stands for the region of a borrow an impl line or a bound
// writes itself, as Iterator<ref string> does, until it is known which
// regions it is one with.
const writtenRegion = region(-1)

// A declarationTies is what a declaration says of its type parameters.
type declarationTies struct {
	of        *Named // the declared type, nil for a function's declaration
	params    []*TypeParam
	functions []*Signature // the functions its parameters take, or a value of it reaches
	reaches   bool         // a value of the declared type has a way into what its type arguments hold: a function, or a bound that lends
	walked    []*Named     // the declared types a value of it is made of, each walked once
}

// tiesOf is what the generic type n says of its parameters.
func tiesOf(n *Named) declarationTies {
	d := declarationTies{of: n, params: n.tparams}
	if len(n.tparams) > 0 {
		d.walk(n, nil)
		d.reaches = d.reaches || len(d.functions) > 0
		d.walked = nil
	}

	return d
}

// walk finds the functions a value of type t reaches, what one of them
// returns among them. For a declared type that is through the fields of
// the types it is made of, in whose place their arguments are; for a
// function's declaration a declared type it takes has ties of its own.
// A declaration met again inside itself with other arguments is not
// walked again, since its arguments may grow for ever: what it reaches
// there is left unsaid, so nothing relies on it.
func (d *declarationTies) walk(t Type, inside []*Named) {
	switch t := t.(type) {
	case *Signature:
		d.functions = append(d.functions, t)
		d.walk(t.results, inside)
	case *Ref:
		d.walk(t.elem, inside)
	case *Pointer:
		d.walk(t.elem, inside)
	case *Slice:
		d.walk(t.elem, inside)
	case *Array:
		d.walk(t.elem, inside)
	case *Option:
		d.walk(t.elem, inside)
	case *Chan:
		d.walk(t.elem, inside)
	case *Map:
		d.walk(t.key, inside)
		d.walk(t.value, inside)
	case *Result:
		d.walk(t.val, inside)
		d.walk(t.err, inside)
	case *Tuple:
		for _, e := range t.elems {
			d.walk(e, inside)
		}
	case *Struct:
		for _, f := range t.fields {
			d.walk(f.typ, inside)
		}
	case *Enum:
		for _, v := range t.variants {
			for _, f := range v.fields {
				d.walk(f.typ, inside)
			}
		}
	case *Named:
		d.walkNamed(t, inside)
	}
}

// walkNamed is walk for a declared type.
func (d *declarationTies) walkNamed(t *Named, inside []*Named) {
	same := func(in *Named) bool { return Identical(in, t) }
	if d.of == nil || slices.ContainsFunc(d.walked, same) {
		return
	}

	origin := t.Origin()
	d.reaches = d.reaches || slices.ContainsFunc(origin.tparams, (*TypeParam).lends)
	if slices.ContainsFunc(inside, func(in *Named) bool { return in.Origin() == origin }) {
		d.reaches = true
		return
	}

	d.walked = append(d.walked, t)
	d.walk(t.Underlying(), append(inside, t))
}

// none reports whether the declaration ties nothing.
func (d *declarationTies) none() bool {
	if len(d.functions) > 0 {
		return false
	}

	for _, p := range d.params {
		for _, b := range p.bounds {
			if b != nil {
				return false
			}
		}
	}

	return true
}

// ties gives each relation the declaration makes between what its type
// parameters stand for in env: lend those that say what a function it
// takes may make of what it is given and lent, and tie every other. whole
// is everything such a function may be lent a part of: the parameters of
// a call, or the value of a declared type.
func (d *declarationTies) ties(env *regionEnv, whole []regioned, tie, lend func(from, to region)) {
	for _, p := range d.params {
		for _, b := range p.bounds {
			if b == nil {
				continue
			}

			for t := range b.lineage() {
				boundTies(p, t, env, tie)
			}
		}
	}

	for _, f := range d.functions {
		for _, q := range typeParamsIn(f.results, nil) {
			if made := (regioned{typ: q, env: env}).resolved(); made.env != nil || len(made.regions) > 0 {
				d.makes(f, made, env, whole, lend)
			}
		}
	}
}

// makes gives lend each region that what the function f makes, of a type
// parameter that stands for made, may hold: those of the type arguments
// it is given, and those of what it may be lent a part of. It is the rule
// for a result (resultOf): the borrow of what f is given goes to the
// borrows made holds itself, and what is behind that borrow, to all of
// it; and what may be written through made is theirs as well.
func (d *declarationTies) makes(f *Signature, made regioned, env *regionEnv, whole []regioned, lend func(from, to region)) {
	var written []region
	made.everyWritten(func(g region) { written = append(written, g) })
	holds := func(h region, behind bool) {
		made.every(func(g region) {
			switch {
			case !slices.Contains(written, g):
				lend(h, g)
			case behind:
				lend(h, g)
				lend(g, h)
			}
		})
	}
	for _, p := range f.params {
		for _, q := range typeParamsIn(p.typ, nil) {
			given := regioned{typ: q, env: env}
			var behind []region
			given.everyBehind(func(h region) { behind = append(behind, h) })
			given.every(func(h region) { holds(h, slices.Contains(behind, h)) })
		}
	}

	lent, any := lentTo(f)
	if !any && len(lent) == 0 {
		return
	}

	from := func(t Type) bool {
		return any || slices.ContainsFunc(lent, func(u Type) bool { return canHoldBy(t, u, (*TypeParam).lends) })
	}
	lends := func(w regioned) {
		if behind, lasts, _, ok := w.target(); ok { // it is lent on, and what is behind it is behind what is lent
			holds(lasts, false)
			w = behind
		}

		w.every(func(h region) { holds(h, true) })
	}
	for _, w := range whole {
		t := w.typ
		if d.of != nil {
			t = d.of // whose functions are written in its own parameters
		}

		if !isSignature(t) && from(t) {
			lends(w)
		}
	}

	for i, q := range env.params { // a value of a type parameter no parameter names, what another function gives
		if from(q) {
			env.args[i].every(func(h region) { holds(h, true) })
		}
	}
}

// boundTies ties what p, bounded by t, stands for in env with what t is
// given: what the type that stands there implements t with, as its own
// declaration says, is what t's arguments stand for.
func boundTies(p *TypeParam, t *Trait, env *regionEnv, tie func(from, to region)) {
	wanted := traitArgs(t)
	if t.rhs != nil {
		wanted = []Type{t.rhs} // which a type may list an operator with more than once
	}

	borrowed, mut := false, t.takesValue()
	for _, a := range wanted {
		w := regioned{typ: a, env: env}
		w.everyArgument(a, func(region) { borrowed = true })
		mut = mut || w.holdsMut()
	}

	if !borrowed {
		return
	}

	held := regioned{typ: p, env: env}.resolved()
	given, within := held.implementing(t)
	if given == nil { // an operator's other operand, a part of which the result may hold
		for _, a := range wanted {
			pour(held, regioned{typ: a, env: env}, tie)
		}

		return
	}

	// A borrow the impl line writes is one region with every other it
	// writes, and may be of what the value holds. One a bound writes is
	// the type parameter's own.
	written := writtenRegion
	if held.standsForItself() {
		written = held.regions[0]
	}

	var one []region
	relates := func(from, to region) {
		switch {
		case from == writtenRegion && to == writtenRegion:
		case from == writtenRegion:
			one = append(one, to)
		case to == writtenRegion:
			one = append(one, from)
		default:
			tie(from, to)
		}
	}
	for i, a := range given {
		want := regioned{wanted[i], fillRegions(wanted[i], env, writtenRegion, writtenRegion, nil), env}
		relateWays(regioned{a, fillRegions(a, within, written, written, nil), within}, want, true, relates)
	}

	if len(one) == 0 {
		return
	}

	held.everyGiven(mut, func(g region) { one = append(one, g) })
	for _, g := range one[1:] {
		tie(one[0], g)
		tie(g, one[0])
	}
}

// implementing returns what the type of r gives for the arguments of the
// trait t where it implements t, and the environment they are read in.
func (r regioned) implementing(t *Trait) ([]Type, *regionEnv) {
	env := r.env
	if _, ok := r.typ.(*Named); ok {
		env, _, _ = r.declared()
	}

	return listedArguments(r.typ, t), env
}

// listedArguments returns what the type h gives for the arguments of the
// trait t, as its declaration's impl list or its own bounds write them.
// Nil when nothing written says.
func listedArguments(h Type, t *Trait) []Type {
	var listed []*Trait
	switch h := h.(type) {
	case *TypeParam:
		listed = h.bounds
	case *Trait:
		return argumentsOf(h, t)
	case *Named:
		listed = h.Origin().impls
	}

	for _, tr := range listed {
		if tr == nil {
			continue
		}

		if args := argumentsOf(tr, t); args != nil {
			return args
		}
	}

	return nil
}

// argumentsOf returns what the trait given, or a trait it refines, gives
// for the arguments of t; nil when it is not one of t's instances.
func argumentsOf(given, t *Trait) []Type {
	for tr := range given.lineage() {
		if tr.origin() == t.origin() && tr.rhs == nil {
			return traitArgs(tr)
		}
	}

	return nil
}

// traitArgs is what an instance of a trait gives for its parameters, or
// the parameters of a declaration.
func traitArgs(t *Trait) []Type {
	if len(t.targs) > 0 || len(t.tparams) == 0 {
		return t.targs
	}

	args := make([]Type, len(t.tparams))
	for i, p := range t.tparams {
		args[i] = p
	}

	return args
}

// lentTo returns the types of what a function is lent, what each borrow
// written in its parameters points at. any says one of them can be lent a
// part of anything: a declared type that holds a borrow, whose fields say
// of what, or a trait.
func lentTo(f *Signature) (lent []Type, any bool) {
	var walk func(t Type)
	walk = func(t Type) {
		switch t := t.(type) {
		case *Ref:
			_, trait := t.elem.Underlying().(*Trait)
			any = any || trait
			elem := t.elem
			for {
				s, ok := elem.(*Slice)
				if !ok {
					break
				}

				elem = s.elem // a view is of a slice or an array, which both hold it
			}

			lent = append(lent, elem)
			walk(t.elem)
		case *Slice:
			walk(t.elem)
		case *Array:
			walk(t.elem)
		case *Option:
			walk(t.elem)
		case *Result:
			walk(t.val)
			walk(t.err)
		case *Map:
			walk(t.key)
			walk(t.value)
		case *Tuple:
			for _, e := range t.elems {
				walk(e)
			}
		case *Named:
			any = any || ownBorrows(t)
			for _, a := range typeArgs(t) {
				walk(a)
			}
		}
	}
	for _, p := range f.params {
		walk(p.typ)
	}

	return lent, any
}

// lends reports whether a bound of the type parameter has a method or a
// field that may lend a part of a value or store one in it, which of the
// language's own traits only those given a type have. Nothing else a body
// does with one reaches what it holds.
func (t *TypeParam) lends() bool {
	return slices.ContainsFunc(t.bounds, func(b *Trait) bool {
		return b != nil && (!b.standard || b.rhs != nil || len(b.targs) > 0)
	})
}

// everyGiven calls f with each region of r, a value that implements a
// trait, that a borrow its methods give or are given may be of. The mut
// borrows it holds itself are among them when mut says a method may give
// one, or one of what it points at. A type argument's are where the
// declaration has a way to reach into one, a bound that lends or a
// function; of any other it knows nothing but its name.
func (r regioned) everyGiven(mut bool, f func(region)) {
	n, ok := r.typ.(*Named)
	if !ok {
		r.every(f)
		return
	}

	if ownBorrows(n) {
		if mut {
			f(r.regions[0])
		}

		f(r.regions[1])
	}

	origin := n.Origin()
	if !origin.regionVariance().ties.reaches {
		return
	}

	for i := range origin.tparams {
		r.argument(i).every(f)
	}
}

// takesValue reports whether a method of the trait takes a value of Self,
// its receiver or another, and not a borrow of one: what it gives may be
// of what a mut borrow the value holds points at, as no method lent the
// value gives.
func (t *Trait) takesValue() bool {
	self := t.origin().self
	return slices.ContainsFunc(slices.Concat(t.required, t.defaults), func(m *Func) bool {
		sig, ok := m.typ.(*Signature)
		return ok && (sig.recv != nil && !isBorrow(sig.recv.typ) ||
			slices.ContainsFunc(sig.params, func(p *Var) bool { return !isBorrow(p.typ) && mentions(p.typ, self) }))
	})
}

// holdsMut reports whether a value of type r holds a mut borrow, what
// its type parameters stand for among it; one that stands for itself
// may.
func (r regioned) holdsMut() bool {
	if r = r.resolved(); HoldsMutBorrow(r.typ) {
		return true
	}

	for _, q := range typeParamsIn(r.typ, nil) {
		a := regioned{typ: q, env: r.env}.resolved()
		if a.typ == Type(q) || a.holdsMut() {
			return true
		}
	}

	return false
}

// typeParamsIn appends to out the type parameters t mentions.
func typeParamsIn(t Type, out []*TypeParam) []*TypeParam {
	switch t := t.(type) {
	case *TypeParam:
		out = append(out, t)
	case *Ref:
		return typeParamsIn(t.elem, out)
	case *Pointer:
		return typeParamsIn(t.elem, out)
	case *Slice:
		return typeParamsIn(t.elem, out)
	case *Array:
		return typeParamsIn(t.elem, out)
	case *Option:
		return typeParamsIn(t.elem, out)
	case *Chan:
		return typeParamsIn(t.elem, out)
	case *Result:
		return typeParamsIn(t.err, typeParamsIn(t.val, out))
	case *Map:
		return typeParamsIn(t.value, typeParamsIn(t.key, out))
	case *Tuple:
		for _, e := range t.elems {
			out = typeParamsIn(e, out)
		}
	case *Signature:
		for _, p := range t.params {
			out = typeParamsIn(p.typ, out)
		}

		return typeParamsIn(t.results, out)
	case *Named:
		for _, a := range typeArgs(t) {
			out = typeParamsIn(a, out)
		}
	case *Trait:
		for _, a := range t.targs {
			out = typeParamsIn(a, out)
		}
	}

	return out
}

// borrowsBeside reports whether a bound of p says its values give, or
// are given, a borrow the bound writes itself, Iterator<ref string>,
// which no type parameter stands for.
func borrowsBeside(p *TypeParam) bool {
	for _, b := range p.bounds {
		if b == nil {
			continue
		}

		for t := range b.lineage() {
			for _, a := range t.targs {
				if holdsBorrow(a) {
					return true
				}
			}

			for _, f := range t.fields {
				if holdsBorrow(f.typ) {
					return true
				}
			}

			for _, m := range slices.Concat(t.required, t.defaults) {
				if sig, ok := m.typ.(*Signature); ok && sig.recv != nil && !isBorrow(sig.recv.typ) && holdsBorrow(sig.results) {
					return true // what it returns is not its receiver's, which the call takes
				}
			}
		}
	}

	return false
}
