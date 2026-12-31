// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import "slices"

// Identical reports whether x and y are the same type. Named types are
// identical only when they are the same declaration; every other kind
// is identical when its parts are, as in go/types.
func Identical(x, y Type) bool {
	if x == y {
		return true
	}

	switch x := x.(type) {
	case *Basic:
		y, ok := y.(*Basic)
		return ok && x.kind == y.kind
	case *Pointer:
		y, ok := y.(*Pointer)
		return ok && Identical(x.elem, y.elem)
	case *Ref:
		y, ok := y.(*Ref)
		return ok && x.mut == y.mut && Identical(x.elem, y.elem)
	case *Option:
		y, ok := y.(*Option)
		return ok && Identical(x.elem, y.elem)
	case *Result:
		y, ok := y.(*Result)
		return ok && Identical(x.val, y.val) && Identical(x.err, y.err)
	case *Slice:
		y, ok := y.(*Slice)
		return ok && Identical(x.elem, y.elem)
	case *Array:
		y, ok := y.(*Array)
		return ok && x.len == y.len && x.lenParam == y.lenParam && Identical(x.elem, y.elem)
	case *Map:
		y, ok := y.(*Map)
		return ok && Identical(x.key, y.key) && Identical(x.value, y.value)
	case *Chan:
		y, ok := y.(*Chan)
		return ok && x.dir == y.dir && Identical(x.elem, y.elem)
	case *Tuple:
		y, ok := y.(*Tuple)
		return ok && identicalLists(x.elems, y.elems)
	case *Signature:
		y, ok := y.(*Signature)
		return ok && sameFunction(x, y) && slices.EqualFunc(x.params, y.params, sameKeep)
	case *Struct:
		y, ok := y.(*Struct)
		return ok && identicalFields(x.fields, y.fields)
	case *Enum:
		y, ok := y.(*Enum)
		return ok && identicalVariants(x.variants, y.variants)
	case *Named:
		return false // not the same pointer, checked above
	case *Length:
		y, ok := y.(*Length)
		return ok && x.n == y.n
	}

	return false
}

// AssignableTo reports whether a value of type v can be assigned to a
// place of type t without a conversion:
//
//   - the types are identical;
//   - a mut borrow goes where a ref borrow is wanted;
//   - a bidirectional channel goes where a directional one is wanted;
//   - a function goes where one that may keep more is wanted;
//   - the underlying types are identical and at most one side is
//     named, so a []int literal can be assigned to `type IDs []int`.
//
// Literals take their type from context before this question is asked,
// and the implicit borrow of an owned argument passed to a ref
// parameter is a rule of calls, not of assignment.
func AssignableTo(v, t Type) bool {
	if Identical(v, t) {
		return true
	}

	if vr, ok := v.(*Ref); ok {
		tr, ok := t.(*Ref)
		return ok && !tr.mut && (vr.mut && Identical(vr.elem, tr.elem) || narrows(vr.elem, tr.elem))
	}

	if isNamed(v) && isNamed(t) {
		return false
	}

	if have, ok := v.Underlying().(*Signature); ok {
		want, ok := t.Underlying().(*Signature)
		return ok && sameFunction(have, want) && !keepsMore(have, want) && givesWithin(have, want)
	}

	return narrows(v, t) || Identical(v.Underlying(), t.Underlying())
}

// narrows reports whether v is a channel both ways and t the same
// channel one way, which a handle, or a borrow of one, converts to.
func narrows(v, t Type) bool {
	vc, ok := v.Underlying().(*Chan)
	if !ok || vc.dir != SendRecv {
		return false
	}

	tc, ok := t.Underlying().(*Chan)
	return ok && Identical(vc.elem, tc.elem)
}

func isChan(t Type) bool {
	_, ok := t.Underlying().(*Chan)
	return ok
}

// chanOf is the channel type t is, itself or behind a borrow, or nil.
func chanOf(t Type) *Chan {
	if t == nil {
		return nil
	}

	c, _ := pointee(t).Underlying().(*Chan)
	return c
}

// IsCopy reports whether assigning a value of type t copies it rather
// than moving it. The property is computed from structure, never
// declared: numbers, bool and ref borrows are Copy; strings, owned
// pointers, slices, maps, channel handles and mut borrows are not; a
// struct, enum, array, tuple, option or result is Copy when every part
// is. A declared type that lists NoCopy is not, nor is what holds one.
//
// A function value is Copy: a closure that owns what it captures runs
// once where it is written and is no value, and one that borrows is
// kept where it is made by the borrow pass.
func IsCopy(t Type) bool {
	switch t := t.(type) {
	case *Basic:
		return t.kind != String && t.kind != Invalid && t.kind != Any && t.kind != Never
	case *Ref:
		return !t.mut
	case *Signature:
		return true
	case *Option:
		return IsCopy(t.elem)
	case *Result:
		return IsCopy(t.val) && IsCopy(t.err)
	case *Array:
		return IsCopy(t.elem)
	case *Tuple:
		return allCopy(t.elems)
	case *Struct:
		return allCopyVars(t.fields)
	case *Enum:
		for _, v := range t.variants {
			if !allCopyVars(v.fields) {
				return false
			}
		}

		return true
	case *Named:
		return t.isCopy()
	case *TypeParam:
		return t.HasBound(CopyTrait)
	}

	return false // pointers, slices, maps
}

// isWord reports whether one atomic instruction of the processor reads
// and writes a value of t whole, which sync.Atomic<T> takes as its
// word form: an integer type, bool, an enum whose variants carry no
// fields, and a type declared over one of them that has no Drop, is not
// NoCopy and writes no Eq or Clone of its own. Each is Copy and at most eight
// bytes, and its Eq is its bits' equality, which a compare-and-swap of
// the word is; a floating-point type is left out for that reason, since
// NaN is not equal to itself, and so is a declared type with an Eq of
// its own.
func isWord(t Type) bool {
	switch t := t.(type) {
	case *Basic:
		switch t.kind {
		case Bool, Int8, Int16, Int32, Int64, Int, Uint8, Uint16, Uint32, Uint64, Uint:
			return true
		}
	case *Enum:
		for _, v := range t.variants {
			if len(v.fields) > 0 {
				return false
			}
		}

		return true
	case *Named:
		return !t.alwaysMoves() && t.Underlying() != nil && isWord(t.Underlying()) && !t.Writes("Eq") && !t.Writes("Clone")
	case *TypeParam:
		return t.HasBound(WordTrait)
	}

	return false
}

// Writes reports whether n declares the method name itself, rather than
// having it derived. The compiler calls Eq, Cmp, Hash and Clone by name on
// a type that need not list their traits, so one of those counts only with
// the signature its trait gives it: Hash() string is another method.
func (n *Named) Writes(name string) bool {
	m := n.Method(name)
	if m == nil || m.derived {
		return false
	}

	for _, tr := range [...]*Trait{EqTrait, OrdTrait, HashTrait, CloneTrait} {
		if want := tr.required[0]; want.name == name {
			return sameMethod(m.typ.(*Signature), subst(want.typ, map[*TypeParam]Type{tr.self: n}).(*Signature))
		}
	}

	return true
}

// alwaysMoves reports whether n is never Copy, whatever its parts are: a
// type with a Drop, whose copy would be dropped twice, and one that
// lists NoCopy.
func (n *Named) alwaysMoves() bool {
	return n.Implements(DropTrait) || n.Implements(NoCopyTrait)
}

// isCopy caches the answer on the named type. A declaration
// that reaches itself without a pointer in between has no finite size
// and is rejected elsewhere; here it counts as Copy so the recursion
// ends.
func (n *Named) isCopy() bool {
	if n.copyState == copyUnknown && n.Underlying() != nil {
		n.copyState = copyYes // provisional, so that a cycle back to n ends here
		if n.alwaysMoves() || !IsCopy(n.underlying) {
			n.copyState = copyNo
		}
	}

	return n.copyState == copyYes
}

// hasZero reports whether type t has a zero value, one that is a real
// value of it: "" for a string, 0 for a number, None for an option, an
// empty slice or map, an Err of the error's zero for a result, the
// first variant of an enum with its fields zero. A channel handle, an
// owned pointer, a borrow, a function value and a trait value have
// none, since their zero would be a null that every use followed; a
// type that implements Drop has none, since it owns something its zero
// would not; an Opaque struct has none, since only its package makes
// one; a type parameter has none, since generic code is checked
// once for every type argument; and a composite with such a part has
// none either. A declaration, a literal, make, a map read and take may
// not make the zero of a type without one.
func hasZero(t Type) bool {
	return (&zeroWalk{defaults: true}).has(t)
}

// hasOwnZero is hasZero with a field's default counted as no part of
// the type: whether the type would have a zero value but for the
// defaults it declares, which a literal of another package may still
// build from its exported fields.
func hasOwnZero(t Type) bool {
	return (&zeroWalk{}).has(t)
}

// hasOwnZeroGiven is hasOwnZero with a type parameter that is a part of
// the type counted as having a zero value: whether the type's own
// declaration gives it one, for whatever type argument has one, as a
// type declared over a tuple of its parameters does, Pair<T> over
// (T, T). A type declared over a type parameter itself, Wrap<T> over T,
// is whatever its argument is, Drop included, and has none.
func hasOwnZeroGiven(t Type) bool {
	return (&zeroWalk{params: true}).has(t)
}

// A zeroWalk is a question whether a type has a zero value: with a
// field's default counted as part of the type, with a type parameter
// counted as having one, and the declared types the walk is inside, so
// that a type that contains itself, which is reported as invalid
// elsewhere, ends it: one met again counts as having a zero value.
type zeroWalk struct {
	defaults bool
	params   bool
	depth    int // how many composites the walk is inside: a type parameter counts by params only inside one
	inside   map[*Named]bool
}

// has reports whether t has a zero value, by the walk's question.
func (w *zeroWalk) has(t Type) bool {
	switch t := t.(type) {
	case *Basic:
		return t.kind != Any && t.kind != Never
	case *Option, *Slice, *Map:
		return true
	case *Result:
		return w.part(t.err)
	case *Array:
		return w.part(t.elem)
	case *Tuple:
		for _, e := range t.elems {
			if !w.part(e) {
				return false
			}
		}

		return true
	case *Struct:
		if w.defaults && t.hasDefaults() {
			return false // a zero would fill the fields past the defaults the type declares
		}

		return w.all(t.fields)
	case *Enum:
		return len(t.variants) > 0 && w.all(t.variants[0].fields)
	case *TypeParam:
		return w.params && w.depth > 0
	case *Named:
		if w.inside[t] {
			return true
		}

		if w.inside == nil {
			w.inside = map[*Named]bool{}
		}

		w.inside[t] = true
		defer delete(w.inside, t)
		return !implements(t, DropTrait) && !t.Implements(OpaqueTrait) && w.has(t.Underlying())
	}

	return false // channels, pointers, borrows, functions, traits
}

// part reports whether t, a part of a composite, has a zero value.
func (w *zeroWalk) part(t Type) bool {
	w.depth++
	ok := w.has(t)
	w.depth--
	return ok
}

// all reports whether every variable of vs, a composite's parts, has a
// zero value.
func (w *zeroWalk) all(vs []*Var) bool {
	for _, v := range vs {
		if !w.part(v.typ) {
			return false
		}
	}

	return true
}

// isNamed reports whether t is a declared or basic type, the types that
// do not assign to each other across a name, as in Go.
func isNamed(t Type) bool {
	switch t.(type) {
	case *Basic, *Named, *TypeParam:
		return true
	}

	return false
}

func identicalLists(xs, ys []Type) bool {
	if len(xs) != len(ys) {
		return false
	}

	for i := range xs {
		if !Identical(xs[i], ys[i]) {
			return false
		}
	}

	return true
}

// identicalVars compares parameter types; names do not matter.
// identicalTypes reports whether two type lists are identical pairwise.
func identicalTypes(xs, ys []Type) bool {
	if len(xs) != len(ys) {
		return false
	}

	for i := range xs {
		if !Identical(xs[i], ys[i]) {
			return false
		}
	}

	return true
}

func identicalVars(xs, ys []*Var) bool {
	if len(xs) != len(ys) {
		return false
	}

	for i := range xs {
		if !Identical(xs[i].typ, ys[i].typ) {
			return false
		}
	}

	return true
}

// sameKeep reports whether two parameters are both marked keep, or
// neither.
func sameKeep(x, y *Var) bool { return x.keep() == y.keep() }

// sameFunction reports whether two signatures take and give the same,
// whatever each says it keeps.
func sameFunction(x, y *Signature) bool {
	return x.variadic == y.variadic && identicalVars(x.params, y.params) && Identical(x.results, y.results)
}

// keepsMore reports whether a parameter or the receiver of have is
// marked keep where the one of want in its place is not: a call that goes
// by want would not know that have keeps it.
func keepsMore(have, want *Signature) bool {
	marked, _ := keptBeyond(have, want)
	return marked != nil
}

// givesWithin reports whether what have returns borrows from nothing that
// want does not say: with none marked the result is of the first borrowed
// parameter, which a type that marks another leaves out.
func givesWithin(have, want *Signature) bool {
	if !holdsBorrow(have.results) {
		return true
	}

	said := callSources(want, false, nil)
	return !slices.ContainsFunc(callSources(have, false, nil), func(i int) bool { return !slices.Contains(said, i) })
}

// keptBeyond returns the first parameter of have that is marked keep
// where the one of want in its place is not, with that one, or nils.
func keptBeyond(have, want *Signature) (marked, unmarked *Var) {
	if have.recv != nil && want.recv != nil && have.recv.keep() && !want.recv.keep() {
		return have.recv, want.recv
	}

	for i, p := range have.params {
		if i < len(want.params) && p.keep() && !want.params[i].keep() {
			return p, want.params[i]
		}
	}

	return nil, nil
}

// identicalFields compares fields by name and type, in order.
func identicalFields(xs, ys []*Var) bool {
	if len(xs) != len(ys) {
		return false
	}

	for i := range xs {
		if xs[i].name != ys[i].name || !Identical(xs[i].typ, ys[i].typ) {
			return false
		}
	}

	return true
}

func identicalVariants(xs, ys []*Variant) bool {
	if len(xs) != len(ys) {
		return false
	}

	for i := range xs {
		if xs[i].name != ys[i].name || !identicalVars(xs[i].fields, ys[i].fields) {
			return false
		}
	}

	return true
}

func allCopy(ts []Type) bool {
	for _, t := range ts {
		if !IsCopy(t) {
			return false
		}
	}

	return true
}

func allCopyVars(vs []*Var) bool {
	for _, v := range vs {
		if !IsCopy(v.typ) {
			return false
		}
	}

	return true
}

// dropReads reports whether dropping a value of type t may run a Drop
// method that reads what the value borrows: t implements Drop, or holds
// by value a part that does, or holds elements that do in a slice or a
// map. Such a drop is a use of what the value borrows. What a pointer
// holds cannot hold a borrow, so a Drop behind one reads none; a slice
// and a map can, the slice Collect gives over borrowed items, and their
// drop drops each element.
func dropReads(t Type) bool {
	return dropPartIn(t, map[*Named]bool{}, anyDrop)
}

// guards reports whether a value of type t holds a part with a Drop
// that itself holds a borrow, a lock's guard: dropping the value runs a
// Drop that may end what that part borrows. A Drop beside a borrow, in
// a struct or tuple that has none of its own, reads no borrow.
func guards(t Type) bool {
	return dropPartIn(t, map[*Named]bool{}, holdsBorrow)
}

// anyDrop counts every part with a Drop, for dropReads.
func anyDrop(Type) bool { return true }

// dropPartIn reports whether t holds, by value, a part of a type that
// implements Drop for which which reports true, or elements of one in
// a slice or a map.
func dropPartIn(t Type, inside map[*Named]bool, which func(Type) bool) bool {
	switch t := t.(type) {
	case *Named:
		if inside[t] {
			return false // a type that contains itself is refused elsewhere
		}

		inside[t] = true
		if implements(t, DropTrait) && which(t) {
			return true
		}

		return t.Underlying() != nil && dropPartIn(t.Underlying(), inside, which)
	case *Struct:
		return slices.ContainsFunc(t.fields, func(f *Var) bool { return dropPartIn(f.typ, inside, which) })
	case *Enum:
		return slices.ContainsFunc(t.variants, func(v *Variant) bool {
			return slices.ContainsFunc(v.fields, func(f *Var) bool { return dropPartIn(f.typ, inside, which) })
		})
	case *Tuple:
		return slices.ContainsFunc(t.elems, func(e Type) bool { return dropPartIn(e, inside, which) })
	case *Array:
		return dropPartIn(t.elem, inside, which)
	case *Slice:
		return dropPartIn(t.elem, inside, which)
	case *Option:
		return dropPartIn(t.elem, inside, which)
	case *Result:
		return dropPartIn(t.val, inside, which) || dropPartIn(t.err, inside, which)
	case *Map:
		return dropPartIn(t.key, inside, which) || dropPartIn(t.value, inside, which)
	}

	return false
}
