// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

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
}

// regionCount is the number of regions a type has of its own: a type
// parameter's are those of what it stands for. A function type has none
// where it is a part of another type, since a closure that borrows may
// be put in none; a variable, a parameter or a temporary of a function
// type has one, for what the closure captures (withRegions).
func regionCount(t Type) int {
	switch t := t.(type) {
	case *Ref:
		return 1 + regionCount(t.elem)
	case *Slice:
		return regionCount(t.elem)
	case *Array:
		return regionCount(t.elem)
	case *Option:
		return regionCount(t.elem)
	case *Result:
		return regionCount(t.val) + regionCount(t.err)
	case *Tuple:
		count := 0
		for _, e := range t.elems {
			count += regionCount(e)
		}

		return count
	case *Named:
		count := 0
		if ownBorrows(t) {
			count = 2
		}

		for _, a := range typeArgs(t) {
			count += regionCount(a)
		}

		return count
	}

	return 0 // owned data, which holds no borrow, and what a type parameter or a trait hides
}

// ownBorrows reports whether the declaration of n holds a borrow itself,
// whatever its type arguments hold.
func ownBorrows(n *Named) bool { return holdsBorrow(n.Origin()) }

// fillRegions appends to out the regions of a type t found in a
// declared type whose hold and data are given: a mut borrow the value
// holds itself is hold, and a ref borrow, or anything behind a borrow,
// is data.
func fillRegions(t Type, hold, data region, out []region) []region {
	switch t := t.(type) {
	case *Ref:
		if t.mut {
			out = append(out, hold)
		} else {
			out = append(out, data)
		}

		return fillRegions(t.elem, data, data, out)
	case *Slice:
		return fillRegions(t.elem, hold, data, out)
	case *Array:
		return fillRegions(t.elem, hold, data, out)
	case *Option:
		return fillRegions(t.elem, hold, data, out)
	case *Result:
		return fillRegions(t.err, hold, data, fillRegions(t.val, hold, data, out))
	case *Tuple:
		for _, e := range t.elems {
			out = fillRegions(e, hold, data, out)
		}
	case *Named:
		if ownBorrows(t) {
			out = append(out, hold, data)
		}

		for _, a := range typeArgs(t) {
			out = fillRegions(a, hold, data, out)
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
	}

	return r
}

// part is the type t found in r, whose regions begin after the first
// skip of r's.
func (r regioned) part(t Type, skip int) regioned {
	return regioned{t, r.regions[skip : skip+regionCount(t)], r.env}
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
		skip += regionCount(a)
	}

	return r.part(args[i], skip)
}

// declared returns the environment a declared type's own declaration is
// read in, its parameters standing for the arguments, and its hold and
// data.
func (r regioned) declared() (env *regionEnv, hold, data region) {
	n := r.typ.(*Named)
	if ownBorrows(n) {
		hold, data = r.regions[0], r.regions[1]
	}

	origin := n.Origin()
	if len(origin.tparams) > 0 && len(typeArgs(n)) == len(origin.tparams) {
		env = &regionEnv{params: origin.tparams}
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
	return regioned{t, fillRegions(t, hold, data, nil), env}
}

// field is the type of the field of that name of a struct; false when r
// is no struct or has no such field.
func (r regioned) field(name string) (regioned, bool) {
	r = r.resolved()
	t, env, hold, data := r.typ, r.env, region(0), region(0)
	if n, ok := t.(*Named); ok {
		env, hold, data = r.declared()
		t = n.Origin().Underlying()
	}

	st, ok := t.(*Struct)
	if !ok {
		return regioned{}, false
	}

	f := fieldNamed(st.fields, name)
	if f == nil {
		return regioned{}, false
	}

	return regioned{f.typ, fillRegions(f.typ, hold, data, nil), env}, true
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

		return r.part(t.err, regionCount(t.val)), name == ErrVariant.name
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
				return regioned{f, fillRegions(f, hold, data, nil), env}, true
			}
		}
	}

	return regioned{}, false
}

// element is the type of an element of a slice or an array; false for
// any other type, and for a map, which holds no borrow.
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

	if r.env != nil {
		r.everyArgument(r.typ, f)
	}
}

// everyArgument calls f with the regions of each type parameter t
// mentions.
func (r regioned) everyArgument(t Type, f func(region)) {
	switch t := t.(type) {
	case *TypeParam:
		if a := (regioned{t, nil, r.env}).resolved(); a.typ != Type(t) {
			a.every(f)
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
func relate(from, to regioned, flow func(from, to region)) {
	from, to = from.resolved(), to.resolved()
	if from.typ == nil || to.typ == nil {
		return // refused by the typing, and reported there
	}

	source, lends := from.typ.(*Ref)
	wanted, borrows := to.typ.(*Ref)
	switch {
	case lends && borrows:
		relateBorrows(from, to, source, wanted, flow)
		return
	case lends: // the value behind the borrow, copied out
		relate(from.part(source.elem, 1), to, flow)
		return
	case borrows: // a value, where the place it is in is lent: what it holds, the borrow holds
		pour(from, to, flow)
		return
	}

	a, fromNamed := from.typ.(*Named)
	b, toNamed := to.typ.(*Named)
	switch {
	case fromNamed && toNamed && a.Origin() == b.Origin():
		relateDeclared(from, to, flow)
		return
	case fromNamed:
		relate(from.underlying(), to, flow)
		return
	case toNamed:
		relate(from, to.underlying(), flow)
		return
	}

	relateParts(from, to, flow)
}

// relateBorrows relates two borrows. A borrow of a borrow given where a
// borrow is wanted is the inner one passed on: of a ref, a copy of it,
// which lasts as it does; of a mut, lent again through the outer, which
// lasts no longer than either.
func relateBorrows(from, to regioned, source, wanted *Ref, flow func(from, to region)) {
	behind, into := from.part(source.elem, 1).resolved(), to.part(wanted.elem, 1).resolved()
	inner, nested := behind.typ.(*Ref)
	_, wantsNested := into.typ.(*Ref)
	switch {
	case nested && !wantsNested:
		if inner.mut {
			flow(from.regions[0], to.regions[0])
		}

		relate(behind, to, flow)
		return
	case wantsNested && !nested:
		flow(from.regions[0], to.regions[0])
		relate(from, into, flow)
		return
	}

	flow(from.regions[0], to.regions[0])
	relate(behind, into, flow)
	if wanted.mut {
		relate(into, behind, flow)
	}
}

// relateDeclared relates two instances of one declaration: hold to hold,
// data to data, each argument to its own, the data and an argument both
// ways where the declaration has it behind a mut borrow.
func relateDeclared(from, to regioned, flow func(from, to region)) {
	n := from.typ.(*Named)
	v := n.Origin().regionVariance()
	if ownBorrows(n) {
		flow(from.regions[0], to.regions[0])
		flow(from.regions[1], to.regions[1])
		if v.data {
			flow(to.regions[1], from.regions[1])
		}
	}

	for i := range min(len(typeArgs(n)), len(v.params)) {
		a, b := from.argument(i), to.argument(i)
		relate(a, b, flow)
		if v.params[i] {
			relate(b, a, flow)
		}
	}
}

// relateParts relates two types that are neither borrows nor declared:
// each part of the one to the same part of the other.
func relateParts(from, to regioned, flow func(from, to region)) {
	if a, ok := from.element(); ok {
		if b, ok := to.element(); ok { // a view of an array is a slice
			relate(a, b, flow)
			return
		}
	}

	switch a := from.typ.(type) {
	case *Signature:
		if len(from.regions) > 0 && len(to.regions) > 0 {
			flow(from.regions[0], to.regions[0])
		}

		return
	case *Option:
		if b, ok := to.typ.(*Option); ok {
			relate(from.part(a.elem, 0), to.part(b.elem, 0), flow)
			return
		}
	case *Result:
		if b, ok := to.typ.(*Result); ok {
			relate(from.part(a.val, 0), to.part(b.val, 0), flow)
			relate(from.part(a.err, regionCount(a.val)), to.part(b.err, regionCount(b.val)), flow)
			return
		}
	case *Tuple:
		if b, ok := to.typ.(*Tuple); ok && len(a.elems) == len(b.elems) {
			i, j := 0, 0
			for k := range a.elems {
				relate(from.part(a.elems[k], i), to.part(b.elems[k], j), flow)
				i += regionCount(a.elems[k])
				j += regionCount(b.elems[k])
			}

			return
		}
	}

	pour(from, to, flow)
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
		r.part(t.err, regionCount(t.val)).everyHeldMut(f)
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
		r.part(t.err, regionCount(t.val)).everyBehind(f)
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
	}
}

// outlives calls flow for what the shape of r says of its regions: what
// is behind a borrow lasts at least as long as the borrow, and a
// declared type's data as long as its hold.
func (r regioned) outlives(flow func(from, to region)) {
	r = r.resolved()
	switch t := r.typ.(type) {
	case *Ref:
		to := r.part(t.elem, 1)
		to.every(func(g region) { flow(g, r.regions[0]) })
		to.outlives(flow)
	case *Slice:
		r.part(t.elem, 0).outlives(flow)
	case *Array:
		r.part(t.elem, 0).outlives(flow)
	case *Option:
		r.part(t.elem, 0).outlives(flow)
	case *Result:
		r.part(t.val, 0).outlives(flow)
		r.part(t.err, regionCount(t.val)).outlives(flow)
	case *Tuple:
		skip := 0
		for _, e := range t.elems {
			r.part(e, skip).outlives(flow)
			skip += regionCount(e)
		}
	case *Named:
		if ownBorrows(t) {
			flow(r.regions[1], r.regions[0])
		}

		for i := range typeArgs(t) {
			r.argument(i).outlives(flow)
		}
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
		w.use(t.key, n, v, true)
		w.use(t.value, n, v, true)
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
