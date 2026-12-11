// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import "slices"

// A borrow's region is part of its type. Every type has a fixed number
// of regions, one for each borrow written in it, in the order the type
// is read, and a declared type that holds a borrow has two, whatever
// its fields: its hold, how long the mut borrows it holds itself last,
// and its data, the ref borrows it holds and whatever is behind a
// borrow it holds. Nothing is written in a program: the checker numbers
// the regions of a body's variables and temporaries, and relates them
// wherever a value of one type goes where another is wanted.

// A region is a number standing for how long a borrow lasts, within the
// body being checked.
type region int32

// A regionEnv says what the type parameters of a declaration stand for,
// with the regions of each: every mention of a parameter is the same
// type with the same regions.
type regionEnv struct {
	params []*TypeParam
	args   []regioned

	// Where params and args begin, so that an environment of two
	// parameters, which few declarations pass, is one allocation.
	firstParams [2]*TypeParam
	firstArgs   [2]regioned
}

// newRegionEnv returns an environment of no parameters.
func newRegionEnv() *regionEnv {
	env := &regionEnv{}
	env.params, env.args = env.firstParams[:0], env.firstArgs[:0]
	return env
}

// A regioned is a type with its regions. The type may name the type
// parameters of env, whose regions are env's and not among regions.
type regioned struct {
	typ     Type
	regions []region
	env     *regionEnv
}

// A regionVariance is how a declared type uses its data and each of its
// type parameters: invariant says one is found behind a mut borrow of
// the type, where a value may be written as well as read, so that two
// types of it are related both ways.
type regionVariance struct {
	data   bool
	params []bool
	ties   declarationTies // what its bounds and the functions its fields take say of its parameters
}

// regionCount is the number of regions a type has of its own, read where
// env says what its type parameters stand for: one env knows has those
// of what it stands for, and any other stands for itself, with one for
// whatever a value of it holds. A function type has none where it is a
// part of another type, since a closure that borrows may be put in none;
// a variable, a parameter or a temporary of a function type has one, for
// what the closure captures (withRegions).
func regionCount(t Type, env *regionEnv) int {
	switch t := t.(type) {
	case *TypeParam:
		if env.knows(t) {
			return 0
		}

		return 1
	case *Ref:
		return 1 + regionCount(t.elem, env)
	case *Slice:
		return regionCount(t.elem, env)
	case *Array:
		return regionCount(t.elem, env)
	case *Option:
		return regionCount(t.elem, env)
	case *Result:
		return regionCount(t.val, env) + regionCount(t.err, env)
	case *Map:
		return regionCount(t.key, env) + regionCount(t.value, env)
	case *Tuple:
		count := 0
		for _, e := range t.elems {
			count += regionCount(e, env)
		}

		return count
	case *Named:
		count := 0
		if ownBorrows(t) {
			count = 2
		}

		for _, a := range typeArgs(t) {
			count += regionCount(a, env)
		}

		return count
	}

	return 0 // owned data, which holds no borrow, and what a trait hides
}

// knows reports whether the environment says what the type parameter
// stands for.
func (env *regionEnv) knows(t *TypeParam) bool {
	return env != nil && slices.Contains(env.params, t)
}

// ownBorrows reports whether the declaration of n holds a borrow itself,
// whatever its type arguments hold.
func ownBorrows(n *Named) bool { return holdsBorrow(n.Origin()) }

// fillRegions appends to out the regions of a type t found in a
// declared type whose hold and data are given, read in env: a mut borrow
// the value holds itself is hold, and a ref borrow, what is behind a
// borrow, and what a type parameter that stands for itself holds, is
// data.
func fillRegions(t Type, env *regionEnv, hold, data region, out []region) []region {
	switch t := t.(type) {
	case *TypeParam:
		if !env.knows(t) {
			out = append(out, data)
		}
	case *Ref:
		if t.mut {
			out = append(out, hold)
		} else {
			out = append(out, data)
		}

		return fillRegions(t.elem, env, data, data, out)
	case *Slice:
		return fillRegions(t.elem, env, hold, data, out)
	case *Array:
		return fillRegions(t.elem, env, hold, data, out)
	case *Option:
		return fillRegions(t.elem, env, hold, data, out)
	case *Result:
		return fillRegions(t.err, env, hold, data, fillRegions(t.val, env, hold, data, out))
	case *Map:
		return fillRegions(t.value, env, hold, data, fillRegions(t.key, env, hold, data, out))
	case *Tuple:
		for _, e := range t.elems {
			out = fillRegions(e, env, hold, data, out)
		}
	case *Named:
		if ownBorrows(t) {
			out = append(out, hold, data)
		}

		for _, a := range typeArgs(t) {
			out = fillRegions(a, env, hold, data, out)
		}
	}

	return out
}

// resolved is the type itself where r is a type parameter its
// environment knows.
func (r regioned) resolved() regioned {
	for r.env != nil {
		p, ok := r.typ.(*TypeParam)
		if !ok {
			break
		}

		at := -1
		for i, q := range r.env.params {
			if q == p {
				at = i
				break
			}
		}

		if at < 0 {
			break
		}

		r = r.env.args[at]
		if r.standsForItself() {
			break
		}
	}

	return r
}

// standsForItself reports whether r is a type parameter of the body
// being checked, whose region is its own.
func (r regioned) standsForItself() bool {
	_, ok := r.typ.(*TypeParam)
	return ok && len(r.regions) > 0
}

// part is the type t found in r, whose regions begin after the first
// skip of r's.
func (r regioned) part(t Type, skip int) regioned {
	return regioned{t, r.regions[skip : skip+regionCount(t, r.env)], r.env}
}

// argument is the i-th type argument of r, an instance of a generic
// declaration.
func (r regioned) argument(i int) regioned {
	n := r.typ.(*Named)
	skip := 0
	if ownBorrows(n) {
		skip = 2
	}

	args := typeArgs(n)
	for _, a := range args[:i] {
		skip += regionCount(a, r.env)
	}

	return r.part(args[i], skip)
}

// own is the hold and the data of a declared type that has them.
func (r regioned) own() (hold, data region) {
	if ownBorrows(r.typ.(*Named)) {
		return r.regions[0], r.regions[1]
	}

	return 0, 0
}

// declared returns the environment a declared type's own declaration is
// read in, its parameters standing for the arguments, and its hold and
// data.
func (r regioned) declared() (env *regionEnv, hold, data region) {
	n := r.typ.(*Named)
	hold, data = r.own()

	origin := n.Origin()
	if len(origin.tparams) > 0 && len(typeArgs(n)) == len(origin.tparams) {
		env = newRegionEnv()
		env.params = origin.tparams
		for i := range origin.tparams {
			env.args = append(env.args, r.argument(i))
		}
	}

	return env, hold, data
}

// underlying is what a declared type is declared as, with its regions;
// r itself for any other type.
func (r regioned) underlying() regioned {
	r = r.resolved()
	n, ok := r.typ.(*Named)
	if !ok {
		return r
	}

	env, hold, data := r.declared()
	t := n.Origin().Underlying()
	return regioned{t, fillRegions(t, env, hold, data, nil), env}
}

// field is the type of the field of that name of a struct; false when r
// is no struct or has no such field.
func (r regioned) field(name string) (regioned, bool) {
	r = r.resolved()
	t, env, hold, data := r.typ, r.env, region(0), region(0)
	n, declared := t.(*Named)
	if declared {
		t = n.Origin().Underlying()
	}

	if q, ok := t.(*TypeParam); ok { // a field its bounds give it
		f := q.boundField(name)
		if f == nil || len(r.regions) == 0 {
			return regioned{}, false
		}

		return regioned{f.typ, fillRegions(f.typ, r.env, r.regions[0], r.regions[0], nil), r.env}, true
	}

	st, ok := t.(*Struct)
	if !ok {
		return regioned{}, false
	}

	f := fieldNamed(st.fields, name)
	switch {
	case f == nil:
		return regioned{}, false
	case declared && holdsTypeParam(f.typ):
		env, hold, data = r.declared()
	case declared: // of a type its own, which names nothing of the instance's
		env = nil
		hold, data = r.own()
	}

	return regioned{f.typ, fillRegions(f.typ, env, hold, data, nil), env}, true
}

// variantPart is the type of the i-th field of the variant of that name
// of an option, a result or an enum.
func (r regioned) variantPart(name string, i int) (regioned, bool) {
	r = r.resolved()
	switch t := r.typ.(type) {
	case *Option:
		return r.part(t.elem, 0), name == SomeVariant.name
	case *Result:
		if name == OkVariant.name {
			return r.part(t.val, 0), true
		}

		return r.part(t.err, regionCount(t.val, r.env)), name == ErrVariant.name
	case *Named:
		env, hold, data := r.declared()
		en, ok := t.Origin().Underlying().(*Enum)
		if !ok {
			u := r.underlying()
			if _, again := u.typ.(*Named); again {
				return regioned{}, false
			}

			return u.variantPart(name, i)
		}

		for _, v := range en.variants {
			if v.name == name && i < len(v.fields) {
				f := v.fields[i].typ
				return regioned{f, fillRegions(f, env, hold, data, nil), env}, true
			}
		}
	}

	return regioned{}, false
}

// element is the type of an element of a slice or an array; false for
// any other type, a map among them, whose key and value are its entry.
func (r regioned) element() (regioned, bool) {
	r = r.underlying()
	switch t := r.typ.(type) {
	case *Slice:
		return r.part(t.elem, 0), true
	case *Array:
		return r.part(t.elem, 0), true
	}

	return regioned{}, false
}

// entry is the types of a key and a value of a map; false for any other
// type.
func (r regioned) entry() (key, value regioned, ok bool) {
	r = r.underlying()
	t, ok := r.typ.(*Map)
	if !ok {
		return regioned{}, regioned{}, false
	}

	return r.part(t.key, 0), r.part(t.value, regionCount(t.key, r.env)), true
}

// target is what a borrow points at, with whether the borrow is mut and
// its region; ok is false when r is no borrow.
func (r regioned) target() (to regioned, lasts region, mut, ok bool) {
	r = r.resolved()
	b, ok := r.typ.(*Ref)
	if !ok {
		return regioned{}, 0, false, false
	}

	return r.part(b.elem, 1), r.regions[0], b.mut, true
}

// every calls f with each region of r, those of the type parameters it
// mentions among them.
func (r regioned) every(f func(region)) {
	for _, g := range r.regions {
		f(g)
	}

	if r.env != nil && !r.standsForItself() {
		r.everyArgument(r.typ, f)
	}
}

// everyArgument calls f with the regions of each type parameter t
// mentions.
func (r regioned) everyArgument(t Type, f func(region)) {
	switch t := t.(type) {
	case *TypeParam:
		if r.env.knows(t) {
			regioned{t, nil, r.env}.resolved().every(f)
		}
	case *Ref:
		r.everyArgument(t.elem, f)
	case *Slice:
		r.everyArgument(t.elem, f)
	case *Array:
		r.everyArgument(t.elem, f)
	case *Option:
		r.everyArgument(t.elem, f)
	case *Result:
		r.everyArgument(t.val, f)
		r.everyArgument(t.err, f)
	case *Map:
		r.everyArgument(t.key, f)
		r.everyArgument(t.value, f)
	case *Tuple:
		for _, e := range t.elems {
			r.everyArgument(e, f)
		}
	case *Named:
		for _, a := range typeArgs(t) {
			r.everyArgument(a, f)
		}
	}
}

// relate gives a value of type from where one of type to is wanted, and
// calls flow for each pair of regions it relates: what the first holds,
// the second holds. A ref borrow is read through, so what it points at
// is related one way; a mut borrow may be written through, so what it
// points at is related both ways, and a store through either borrow is
// seen by the other. Every place a value goes, an assignment, an
// argument, a result, a pattern, is this one function.
func relate(from, to regioned, flow func(from, to region)) { relateWays(from, to, false, flow) }

// relateWays is relate, and for both the same of to given where from is
// wanted, in one walk: each level of a type behind a mut borrow would
// double the walk else.
func relateWays(from, to regioned, both bool, flow func(from, to region)) {
	from, to = from.resolved(), to.resolved()
	if from.typ == nil || to.typ == nil {
		return // refused by the typing, and reported there
	}

	if len(from.regions) == 0 && from.env == nil || len(to.regions) == 0 && to.env == nil {
		return // one of the two holds no borrow
	}

	one := func(a, b region) {
		flow(a, b)
		if both {
			flow(b, a)
		}
	}
	source, lends := from.typ.(*Ref)
	wanted, borrows := to.typ.(*Ref)
	switch {
	case lends && borrows:
		behind, into := from.part(source.elem, 1).resolved(), to.part(wanted.elem, 1).resolved()
		if isBorrow(behind.typ) == isBorrow(into.typ) {
			one(from.regions[0], to.regions[0])
			relateWays(behind, into, both || wanted.mut, flow)
			return
		}

		relateNested(from, to, behind, into, flow)
		if both {
			relateNested(to, from, into, behind, flow)
		}

		return
	case lends && !both: // the value behind the borrow, copied out
		relate(from.part(source.elem, 1), to, flow)
		return
	case lends, borrows: // a value, where the place it is in is lent: what it holds, the borrow holds
		pour(from, to, flow)
		return
	}

	a, fromNamed := from.typ.(*Named)
	b, toNamed := to.typ.(*Named)
	switch {
	case fromNamed && toNamed && a.Origin() == b.Origin():
		v := a.Origin().regionVariance()
		if ownBorrows(a) {
			one(from.regions[0], to.regions[0])
			flow(from.regions[1], to.regions[1])
			if both || v.data {
				flow(to.regions[1], from.regions[1])
			}
		}

		for i := range min(len(typeArgs(a)), len(v.params)) {
			relateWays(from.argument(i), to.argument(i), both || v.params[i], flow)
		}

		return
	case fromNamed:
		relateWays(from.underlying(), to, both, flow)
		return
	case toNamed:
		relateWays(from, to.underlying(), both, flow)
		return
	}

	if a, ok := from.element(); ok {
		if b, ok := to.element(); ok { // a view of an array is a slice
			relateWays(a, b, both, flow)
			return
		}
	}

	if key, value, ok := from.entry(); ok {
		if k, v, ok := to.entry(); ok {
			relateWays(key, k, both, flow)
			relateWays(value, v, both, flow)
			return
		}
	}

	switch a := from.typ.(type) {
	case *Signature:
		if len(from.regions) > 0 && len(to.regions) > 0 {
			one(from.regions[0], to.regions[0])
		}

		return
	case *Option:
		if b, ok := to.typ.(*Option); ok {
			relateWays(from.part(a.elem, 0), to.part(b.elem, 0), both, flow)
			return
		}
	case *Result:
		if b, ok := to.typ.(*Result); ok {
			relateWays(from.part(a.val, 0), to.part(b.val, 0), both, flow)
			relateWays(from.part(a.err, regionCount(a.val, from.env)), to.part(b.err, regionCount(b.val, to.env)), both, flow)
			return
		}
	case *Tuple:
		if b, ok := to.typ.(*Tuple); ok && len(a.elems) == len(b.elems) {
			i, j := 0, 0
			for k := range a.elems {
				relateWays(from.part(a.elems[k], i), to.part(b.elems[k], j), both, flow)
				i += regionCount(a.elems[k], from.env)
				j += regionCount(b.elems[k], to.env)
			}

			return
		}
	}

	pour(from, to, flow)
}

// relateNested relates two borrows of which one is of a borrow: a borrow
// of a borrow given where a borrow is wanted is the inner one passed on,
// of a ref, a copy of it, which lasts as it does, and of a mut, lent
// again through the outer, which lasts no longer than either.
func relateNested(from, to, behind, into regioned, flow func(from, to region)) {
	if inner, nested := behind.typ.(*Ref); nested {
		if inner.mut {
			flow(from.regions[0], to.regions[0])
		}

		relate(behind, to, flow)
		return
	}

	flow(from.regions[0], to.regions[0])
	relate(from, into, flow)
}

// pour relates every region of from to every region of to, both ways: a
// value made from another in a way the types do not say, which is
// taken to hold all the other holds wherever it can.
func pour(from, to regioned, flow func(from, to region)) {
	from.every(func(a region) {
		to.every(func(b region) {
			flow(a, b)
			flow(b, a)
		})
	})
}

// everyHeldMut calls f with the region of each mut borrow a value of
// type r holds itself, not behind another borrow: what such a value is
// read out through, it lasts no longer than.
func (r regioned) everyHeldMut(f func(region)) {
	r = r.resolved()
	switch t := r.typ.(type) {
	case *Ref:
		if t.mut {
			f(r.regions[0])
		}
	case *Slice:
		r.part(t.elem, 0).everyHeldMut(f)
	case *Array:
		r.part(t.elem, 0).everyHeldMut(f)
	case *Option:
		r.part(t.elem, 0).everyHeldMut(f)
	case *Result:
		r.part(t.val, 0).everyHeldMut(f)
		r.part(t.err, regionCount(t.val, r.env)).everyHeldMut(f)
	case *Map:
		key, value, _ := r.entry()
		key.everyHeldMut(f)
		value.everyHeldMut(f)
	case *Tuple:
		for i := range t.elems {
			e, _ := r.tupleElement(i)
			e.everyHeldMut(f)
		}
	case *Named:
		if ownBorrows(t) {
			f(r.regions[0])
		}

		for i := range typeArgs(t) {
			r.argument(i).everyHeldMut(f)
		}
	case *TypeParam:
		r.every(f) // what it stands for may be one
	}
}

// everyBehind calls f with each region a value of type r holds behind a
// borrow of its own: the data of a declared type, and what each borrow
// points at.
func (r regioned) everyBehind(f func(region)) {
	r = r.resolved()
	switch t := r.typ.(type) {
	case *Ref:
		r.part(t.elem, 1).every(f)
	case *Slice:
		r.part(t.elem, 0).everyBehind(f)
	case *Array:
		r.part(t.elem, 0).everyBehind(f)
	case *Option:
		r.part(t.elem, 0).everyBehind(f)
	case *Result:
		r.part(t.val, 0).everyBehind(f)
		r.part(t.err, regionCount(t.val, r.env)).everyBehind(f)
	case *Map:
		key, value, _ := r.entry()
		key.everyBehind(f)
		value.everyBehind(f)
	case *Tuple:
		for i := range t.elems {
			e, _ := r.tupleElement(i)
			e.everyBehind(f)
		}
	case *Named:
		if ownBorrows(t) {
			f(r.regions[1])
		}

		for i := range typeArgs(t) { // the declaration may have an argument behind a borrow of its own
			r.argument(i).every(f)
		}
	case *TypeParam:
		r.every(f)
	}
}

// everyWritten calls f with each region of r that is behind a mut borrow,
// where a value may be written as well as read.
func (r regioned) everyWritten(f func(region)) {
	r = r.resolved()
	switch t := r.typ.(type) {
	case *Ref:
		if t.mut {
			r.part(t.elem, 1).every(f)
		} else {
			r.part(t.elem, 1).everyWritten(f)
		}
	case *Slice:
		r.part(t.elem, 0).everyWritten(f)
	case *Array:
		r.part(t.elem, 0).everyWritten(f)
	case *Option:
		r.part(t.elem, 0).everyWritten(f)
	case *Result:
		r.part(t.val, 0).everyWritten(f)
		r.part(t.err, regionCount(t.val, r.env)).everyWritten(f)
	case *Map:
		key, value, _ := r.entry()
		key.everyWritten(f)
		value.everyWritten(f)
	case *Tuple:
		for i := range t.elems {
			e, _ := r.tupleElement(i)
			e.everyWritten(f)
		}
	case *Named:
		v := t.Origin().regionVariance()
		if ownBorrows(t) && v.data {
			f(r.regions[1])
		}

		for i := range typeArgs(t) {
			if a := r.argument(i); i < len(v.params) && v.params[i] {
				a.every(f)
			} else {
				a.everyWritten(f)
			}
		}
	}
}

// outlives calls flow for what the shape of r says of its regions: what
// is behind a borrow lasts at least as long as the borrow, and a
// declared type's data as long as its hold. lend is called for what a
// function a declared type holds may make of something lent to it.
func (r regioned) outlives(flow, lend func(from, to region)) {
	r = r.resolved()
	switch t := r.typ.(type) {
	case *Ref:
		to := r.part(t.elem, 1)
		to.every(func(g region) { flow(g, r.regions[0]) })
		to.outlives(flow, lend)
	case *Slice:
		r.part(t.elem, 0).outlives(flow, lend)
	case *Array:
		r.part(t.elem, 0).outlives(flow, lend)
	case *Option:
		r.part(t.elem, 0).outlives(flow, lend)
	case *Result:
		r.part(t.val, 0).outlives(flow, lend)
		r.part(t.err, regionCount(t.val, r.env)).outlives(flow, lend)
	case *Map:
		key, value, _ := r.entry()
		key.outlives(flow, lend)
		value.outlives(flow, lend)
	case *Tuple:
		skip := 0
		for _, e := range t.elems {
			r.part(e, skip).outlives(flow, lend)
			skip += regionCount(e, r.env)
		}
	case *Named:
		if ownBorrows(t) {
			flow(r.regions[1], r.regions[0])
		}

		if len(typeArgs(t)) == 0 {
			return
		}

		for i := range typeArgs(t) {
			r.argument(i).outlives(flow, lend)
		}

		r.tied(flow, lend)
	}
}

// tied calls flow for what the declaration of r, an instance of a
// generic type, says of its parameters.
func (r regioned) tied(flow, lend func(from, to region)) {
	origin := r.typ.(*Named).Origin()
	ties := &origin.regionVariance().ties
	if ties.none() {
		return
	}

	env, _, data := r.declared()
	if env == nil {
		return
	}

	ties.ties(env, []regioned{r}, flow, lend)
	one, found := data, ownBorrows(origin) // the borrows its bounds write are its data, where it has some, and one with each other where it has none
	for i, p := range origin.tparams {
		if !borrowsBeside(p) {
			continue
		}

		r.argument(i).every(func(g region) {
			if found {
				flow(g, one)
				flow(one, g)
			} else {
				one, found = g, true
			}
		})
	}
}

// regionVariance says how the declaration n uses its data and its type
// parameters, worked out once. Declarations that reach each other are
// walked together until nothing more is found behind a mut borrow: what
// is found is only ever added, so the walk ends.
func (n *Named) regionVariance() *regionVariance {
	if n.variance != nil {
		return n.variance
	}

	w := &varianceWalk{found: map[*Named]*regionVariance{}}
	for w.grew = true; w.grew; {
		w.grew = false
		clear(w.seen)
		w.walked = w.walked[:0]
		w.declaration(n)
	}

	for d, v := range w.found { // each was walked to the same end
		v.ties = tiesOf(d)
		d.variance = v
	}

	return n.variance
}

// A varianceWalk finds how a group of declarations use their data and
// parameters: what each was found to use so far, those walked in this
// round, and whether the round found more.
type varianceWalk struct {
	found  map[*Named]*regionVariance
	seen   map[*Named]bool
	walked []*Named
	grew   bool
}

// declaration walks the declaration n once in a round and returns what
// is known of it.
func (w *varianceWalk) declaration(n *Named) *regionVariance {
	if n.variance != nil {
		return n.variance
	}

	v := w.found[n]
	if v == nil {
		v = &regionVariance{params: make([]bool, len(n.tparams))}
		w.found[n] = v
	}

	if w.seen == nil {
		w.seen = map[*Named]bool{}
	}

	if !w.seen[n] {
		w.seen[n] = true
		w.use(n.Underlying(), n, v, false)
	}

	return v
}

// use walks the type t, found in the declaration n, behind a mut borrow
// when invariant says so.
func (w *varianceWalk) use(t Type, n *Named, v *regionVariance, invariant bool) {
	switch t := t.(type) {
	case *TypeParam:
		for i, p := range n.tparams {
			if p == t && invariant {
				w.mark(&v.params[i])
			}
		}
	case *Ref:
		if invariant {
			w.mark(&v.data)
		}

		w.use(t.elem, n, v, invariant || t.mut)
	case *Slice:
		w.use(t.elem, n, v, invariant)
	case *Array:
		w.use(t.elem, n, v, invariant)
	case *Option:
		w.use(t.elem, n, v, invariant)
	case *Pointer:
		w.use(t.elem, n, v, invariant)
	case *Chan:
		w.use(t.elem, n, v, true)
	case *Map:
		w.use(t.key, n, v, invariant)
		w.use(t.value, n, v, invariant)
	case *Result:
		w.use(t.val, n, v, invariant)
		w.use(t.err, n, v, invariant)
	case *Tuple:
		for _, e := range t.elems {
			w.use(e, n, v, invariant)
		}
	case *Signature: // a function takes what its parameters name and gives what its result does
		if invariant {
			w.mark(&v.data)
		}

		for _, p := range t.params {
			w.use(p.typ, n, v, true)
		}

		w.use(t.results, n, v, true)
	case *Struct:
		for _, f := range t.fields {
			w.use(f.typ, n, v, invariant)
		}
	case *Enum:
		for _, variant := range t.variants {
			for _, f := range variant.fields {
				w.use(f.typ, n, v, invariant)
			}
		}
	case *Named:
		inner := w.declaration(t.Origin())
		if ownBorrows(t) && (invariant || inner.data) {
			w.mark(&v.data)
		}

		for i, a := range typeArgs(t) {
			w.use(a, n, v, invariant || i < len(inner.params) && inner.params[i])
		}
	}
}

func (w *varianceWalk) mark(b *bool) {
	if !*b {
		*b = true
		w.grew = true
	}
}
