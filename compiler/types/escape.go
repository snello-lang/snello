// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// The escape pass keeps a borrow inside the
// function that can see its owner. Owned data cannot hold one: a map,
// channel or pointer of a type that holds a borrow is refused as a
// type, a slice or an array of one holds what its elements borrow and
// is a borrow itself, and a closure that captures a local is a borrow
// that cannot be stored, sent, spawned or returned. A returned borrow
// is tied to one source, the receiver or the only borrowed parameter,
// so a signature with two borrowed parameters and a borrowed result is
// refused, and a return of a borrow of anything else is.

// A capture is a variable of the body around a closure that the closure
// refers to, and how: read from the form of the closure's body.
type capture struct {
	v       *Var
	mode    captureMode
	changes bool // the body assigns the variable or lends it mut, whether or not it moves it too
	reads   bool // the body reads the variable, or borrows or moves it, beside assigning it: a value moved before the closure is gone for it
}

// A pendingStore is a storable question asked while the declarations
// were being resolved.
type pendingStore struct {
	elem Type
	kind string
	pos  token.Pos
}

// A captureMode says what a closure does with a variable it captures;
// the strongest use seen wins.
type captureMode int8

const (
	byCopy captureMode = iota // a Copy value only read: copied into the closure when it is made, so no borrow
	byRef                     // read only: the closure borrows it
	byMut                     // assigned, or lent mut: the closure borrows it mut
	byMove                    // moved: the variable is dead outside, and the closure owns the value
)

// A captureUse is a set of the uses that a closure's body makes of a
// variable.
type captureUse uint8

const (
	useReads   captureUse = 1 << iota // it reads the variable, borrows it or moves it
	useChanges                        // it assigns the variable or lends it mut
)

// A returnSource says whether a function may return a borrow of its
// receiver or of a parameter, and why not.
type returnSource int8

const (
	sourceMay      returnSource = iota
	sourceLent                  // a variadic ...ref parameter, lent for the call alone
	sourceDies                  // taken by value: it dies at return
	sourceUnmarked              // a parameter not marked keep, where the result borrows the receiver or those that are
)

// heldWalks keeps the walks done for the next asking, as flows keeps
// the graphs.
var heldWalks = sync.Pool{New: func() any { return new(heldWalk) }}

// A heldWalk is one asking of what a declared type holds of borrows:
// the declared types met and not answered yet, in the order they were
// met, and the first of them the type being walked leans on. Declared
// types may reach each other through slices, a section of parts of
// sections, and such a group has one answer, known when the first of
// them met is done; until then each has only what it found itself.
type heldWalk struct {
	met []metType
	low int
}

// A metType is a declared type a heldWalk met and has not answered: the
// most it found so far, and the first met type it leans on, itself when
// none before it.
type metType struct {
	named *Named
	found borrowHeld
	low   int
}

// holdsBorrow reports whether a value of type t carries a borrow: a
// ref or mut, or a struct, enum, option, result, tuple, array, slice or
// map with such a part. A slice of borrows, the one a program writes and
// the one Split, SplitN, Fields and Lines give of the pieces of the
// string they lend, holds what its elements borrow for as long as it
// is used, and a map what its keys and its values borrow. A channel or
// pointer never does, since one that would is refused as a type.
func holdsBorrow(t Type) bool { return heldBy(t, nil) >= heldRef }

// HoldsMutBorrow reports whether a value of type t carries a mut
// borrow: a mut, or a struct, enum, option, result, tuple, array, slice
// or map with one in a part, whichever part it is. A call given such a
// value may change what the borrow points to.
func HoldsMutBorrow(t Type) bool { return heldBy(t, nil) == heldMut }

// heldBy is what a value of type t holds of borrows, within the walk w,
// nil when none is open: the most any part of it holds, a mut borrow
// ending the search.
func heldBy(t Type, w *heldWalk) borrowHeld {
	switch t := t.(type) {
	case *Ref:
		if t.mut {
			return heldMut
		}

		return heldRef
	case *Slice:
		return heldBy(t.elem, w)
	case *Option:
		return heldBy(t.elem, w)
	case *Array:
		return heldBy(t.elem, w)
	case *Result:
		return max(heldBy(t.val, w), heldBy(t.err, w))
	case *Map:
		return max(heldBy(t.key, w), heldBy(t.value, w))
	case *Tuple:
		most := heldNone
		for _, e := range t.elems {
			if most = max(most, heldBy(e, w)); most == heldMut {
				break
			}
		}

		return most
	case *Struct:
		return heldByFields(t.fields, w)
	case *Enum:
		most := heldNone
		for _, v := range t.variants {
			if most = max(most, heldByFields(v.fields, w)); most == heldMut {
				break
			}
		}

		return most
	case *Named:
		return t.held(w)
	}

	return heldNone
}

func heldByFields(fields []*Var, w *heldWalk) borrowHeld {
	most := heldNone
	for _, f := range fields {
		if most = max(most, heldBy(f.typ, w)); most == heldMut {
			break
		}
	}

	return most
}

// held caches on the named type what it holds of borrows, within the
// walk w. Types that reach each other hold the same, since each holds
// the others: the answer of such a group is the most any of them
// found, and it is known when the first of them met is done, which is
// when that type leans on none met before it. Until then a type met
// again answers with what it found so far and is leant on, and a type
// done that leans on an earlier one stays unanswered with what it
// found. A mut borrow is the most there is, so it answers every type
// met since at once, each of which reaches the one that found it. Each
// type is walked once, whatever reaches it.
func (n *Named) held(w *heldWalk) borrowHeld {
	if n.borrowState != heldUnknown {
		return n.borrowState
	}

	if n.Underlying() == nil {
		return heldNone // not resolved yet: asked again once it is
	}

	if w != nil {
		return n.heldIn(w)
	}

	w = heldWalks.Get().(*heldWalk) // a walk begun here ends with every type it met answered, and is kept for the next
	w.low = 0
	found := n.heldIn(w)
	heldWalks.Put(w)
	return found
}

// heldIn is held for a type not answered yet, within the open walk w.
func (n *Named) heldIn(w *heldWalk) borrowHeld {
	for i := range w.met {
		if w.met[i].named == n {
			w.low = min(w.low, w.met[i].low)
			return w.met[i].found
		}
	}

	at, outer := len(w.met), w.low
	w.met, w.low = append(w.met, metType{named: n, found: heldNone, low: at}), at
	found := heldBy(n.underlying, w)
	leans := w.low
	w.low = min(outer, leans)
	if found == heldMut || leans >= at {
		for _, m := range w.met[at:] {
			m.named.borrowState = found
		}

		w.met = w.met[:at]
		return found
	}

	w.met[at].found, w.met[at].low = found, leans
	return found
}

// storable reports whether elem may be held by owned data of the given
// kind, a channel or pointer, reporting why not: a borrow
// in owned data has no owner to be tied to, and a channel carries its
// values to another task, so they must be Send as well. Before the
// declarations are resolved the question waits, since elem may be a
// struct whose fields are not known yet.
func (c *Checker) storable(elem Type, kind string, pos token.Pos) bool {
	if !c.declared {
		c.pending = append(c.pending, pendingStore{elem, kind, pos})
		return true
	}

	if !holdsBorrow(elem) {
		return kind != "a channel" || c.sendable(elem, pos) // what a channel carries is owned by another task
	}

	verb := " cannot hold "
	if kind == "a channel" {
		verb = " cannot carry "
	}

	if n, ok := elem.(*Named); ok {
		name := n.obj.name
		if n.targs != nil {
			name = n.String() // an instance is told by its arguments: iter.Take<deque.Iter<int>, ref int>
		}

		c.errorDetail(pos, kind+verb+name+": it holds a borrow", unborrowedDetail(kind+verb+name+", which holds a borrow", "what it borrows may end before it"))
	} else {
		c.errorDetail(pos, kind+verb+"a borrow", unborrowedDetail(kind+verb+"a borrow", "what it borrows may end before it"))
	}

	return false
}

// storableParts asks the storable question for every piece of owned
// data written inside t, a pointer or channel, as typ asks
// it when a type is written: for a type the checker builds itself, a
// trait's field with the implementing type in place of Self.
func (c *Checker) storableParts(t Type, pos token.Pos) {
	walkTypes(t, func(t Type) {
		switch t := t.(type) {
		case *Pointer:
			c.storable(t.elem, "a pointer", pos)
		case *Chan:
			c.storable(t.elem, "a channel", pos)
		}
	})
}

// ownedParts refuses an instance that would put a borrow where the
// checker does not follow it: a type argument that holds a borrow may
// make an instance, which then holds the borrow, but not one that keeps
// the argument in a channel or a pointer, written in t or in the fields
// of an instance inside t whose arguments hold a borrow, nor one that
// is or keeps a trait value of a trait given the argument. A slice and
// a map of one are followed, as the slice Split gives is. Each instance
// is looked into once, which also ends the walk of a type that refers
// to itself. Before the declarations are resolved the question waits,
// as storable's does, since an instance's fields are not known yet.
func (c *Checker) ownedParts(t Type, pos token.Pos) {
	if !c.declared {
		c.pendingOwned = append(c.pendingOwned, pendingStore{t, "", pos})
		return
	}

	walkTypes(t, func(t Type) {
		switch t := t.(type) {
		case *Pointer:
			c.ownedElem(t.elem, "a pointer", pos)
		case *Chan:
			c.ownedElem(t.elem, "a channel", pos)
		case *Trait:
			c.traitValueHides(t, func(int) token.Pos { return pos })
		case *Named:
			switch {
			case t.orig == nil || t.partsSeen:
			case slices.ContainsFunc(t.targs, holdsBorrow):
				t.partsSeen = true
				c.ownedParts(t.Underlying(), pos)
				c.instanceHides(t, pos)
			case slices.ContainsFunc(t.targs, holdsTypeParam):
				t.partsSeen = true
				c.instanceHides(t, pos)
			}
		}
	})
}

// traitValueHides refuses a trait value of the instance t of a trait when
// an argument holds a borrow, which the value would hide, and reports
// whether it did. at is where the i-th argument is written.
func (c *Checker) traitValueHides(t *Trait, at func(i int) token.Pos) bool {
	for i, a := range t.targs {
		if holdsBorrow(a) {
			c.errorf(at(i), "a trait value cannot hold a borrow: "+t.String()+" would hide what "+a.String()+" borrows, which a bound may take instead")
			return true
		}
	}

	return false
}

// ownedElem refuses elem in owned data of the given kind when it holds
// a borrow, as storable does; one that holds none was asked about where
// its type was written.
func (c *Checker) ownedElem(elem Type, kind string, pos token.Pos) {
	if holdsBorrow(elem) {
		c.storable(elem, kind, pos)
	}
}

// resolvePending answers the storable questions asked before the
// declarations were resolved.
func (c *Checker) resolvePending() {
	c.declared = true
	for _, p := range c.pending {
		c.storable(p.elem, p.kind, p.pos)
	}

	c.pending = nil
	for _, p := range c.pendingOwned {
		c.ownedParts(p.elem, p.pos)
	}

	c.pendingOwned = nil
	for _, k := range c.pendingKeys {
		c.keyable(k.key, k.pos)
	}

	c.pendingKeys = nil
	for _, sig := range c.pendingKeeps {
		c.checkKeeps("", sig, true)
	}

	c.pendingKeeps = nil
}

// checkSources checks a signature that returns a borrow: a caller must
// know what it is of. The receiver when that is lent, the only parameter
// that holds a borrow, or those marked keep; with several and none
// marked, the signature does not say.
func (c *Checker) checkSources(name string, sig *Signature, pos token.Pos) {
	if !holdsBorrow(sig.results) || sig.recv != nil && (isBorrow(sig.recv.typ) || sig.recv.keep()) {
		return
	}

	var first *Var
	var borrowed []string
	var marks []scanner.Mark
	for _, p := range sig.params {
		if p.keep() {
			return
		}

		if holdsBorrow(p.typ) && !p.lent() { // a variadic ...ref parameter is never the source
			if first == nil {
				first = p
			}

			borrowed = append(borrowed, p.name)
			marks = append(marks, c.markOf(p.pos, "lent here"))
		}
	}

	if len(borrowed) < 2 { // with none, every return of a borrow is of a local and reported there
		return
	}

	count := "two"
	if len(borrowed) > 2 {
		count = strconv.Itoa(len(borrowed))
	}

	which := strings.Join(borrowed, " or ")
	c.errorDetail(pos, name+" returns a borrow but has "+count+" borrowed parameters: write keep before each it may return, "+which, &scanner.Detail{
		Head: name + " returns a borrow, and does not say whether of " + which, Marks: marks, Advice: "mark each it may return with keep, as in " + marked(first),
	})
}

// captureModeOf is how a closure captures v given the strongest use it
// makes of it: a number read by a closure is copied in, so the closure
// holds no borrow and may be returned; a borrow variable, Copy too, stays
// a borrow, and so does a function value, whose borrows are the holder's,
// not the type's.
func captureModeOf(v *Var, mode captureMode) captureMode {
	if mode == byRef && IsCopy(v.typ) && !holdsBorrow(v.typ) && !isSignature(v.typ) {
		return byCopy
	}

	return mode
}

// capturesOf returns what a closure literal borrows, nil for one that
// stands on its own: a Copy value it only reads is copied in and is no
// borrow. A method taken as a value, xs.Push, is a closure that borrows
// its receiver as the method takes it, and goes only where such a
// closure may.
func (c *Checker) capturesOf(e ast.Expr) []capture {
	if cap, ok := c.receiverCaptured(e); ok {
		return []capture{cap}
	}

	lit, ok := unparen(e).(*ast.FuncLit)
	if !ok {
		return nil
	}

	var borrowed []capture
	for _, cap := range c.captured[lit] {
		if cap.mode != byCopy {
			borrowed = append(borrowed, cap)
		}
	}

	return borrowed
}

// receiverCaptured returns the variable a method value e borrows, its
// receiver's, when the method takes the receiver as a borrow and the
// receiver is a variable's place.
func (c *Checker) receiverCaptured(e ast.Expr) (capture, bool) {
	sel, ok := unparen(e).(*ast.SelectorExpr)
	if !ok {
		return capture{}, false
	}

	sig, ok := c.info.Types[e].(*Signature)
	if !ok || sig.recv == nil {
		return capture{}, false
	}

	r, lent := sig.recv.typ.(*Ref)
	if !lent {
		return capture{}, false
	}

	p, kind := c.placeOf(sel.X)
	if kind == notPlace {
		return capture{}, false
	}

	mode := byRef
	if r.mut {
		mode = byMut
	}

	return capture{v: p.v, mode: mode, reads: true}, true
}

// kept records what a value put into owned data, sent, spawned or
// returned says of the function: a parameter so kept is one the
// function keeps, which its callers are checked against. how says
// which, for the message. Whether a closure that borrows may go there
// the borrow pass decides.
func (c *Checker) kept(op operand, how string, pos token.Pos) {
	if op.mode == invalid || op.expr == nil {
		return
	}

	c.keepParam(op, how, pos) // a parameter of the function, which the function then keeps: its callers are checked against that; whether a closure that borrows goes there the borrow pass decides
}

func isSignature(t Type) bool {
	_, ok := t.(*Signature)
	return ok
}

// returned records what the value of a return statement says of the
// function: a parameter returned is one the function keeps, which its
// callers are checked against. What else the value lets out, the borrow
// pass decides (regionmessage.go).
func (c *Checker) returned(e ast.Expr, op operand) {
	if op.mode == invalid {
		return
	}

	c.keepParam(op, "returned", e.Pos()) // a parameter returned is what the function keeps, checked at its calls; what else the value lets out the borrow pass decides
}

// calleeOf resolves the function, variant or closure variable a call
// names, in its own package or through another's, bufio.NewReader. Nil
// for a method call, whose callee depends on the receiver's type, and
// for a name that did not resolve.
func (c *Checker) calleeOf(e *ast.CallExpr) Object {
	if fun, ok := e.Fun.(*ast.Ident); ok {
		return c.refersTo(fun)
	}

	return c.named(e.Fun)
}

// borrowedParam is the index of the one parameter that holds a borrow,
// a variadic ...ref one aside, since no borrow of it is returned, or -1. A generic function may take a borrow through a type parameter
// instead, wrap(ref s), so with no borrowed parameter the first one of
// a type parameter's type is the source.
func borrowedParam(sig *Signature) int {
	for i, p := range sig.params {
		if holdsBorrow(p.typ) && !p.lent() {
			return i
		}
	}

	for i, p := range sig.params {
		if _, ok := p.typ.(*TypeParam); ok {
			return i
		}
	}

	return -1
}

// mayReturn says whether the function of sig may return a borrow of v,
// its receiver or a parameter, and why not.
func mayReturn(sig *Signature, v *Var) returnSource {
	switch {
	case v.lent():
		return sourceLent
	case sig.recv == v && isBorrow(v.typ):
		return sourceMay
	case !holdsBorrow(v.typ):
		return sourceDies
	case v.keep():
		return sourceMay
	case sig.recv == v:
		return sourceUnmarked
	case sig.recv != nil && isBorrow(sig.recv.typ), slices.ContainsFunc(sig.params, func(p *Var) bool { return p.keep() }):
		return sourceUnmarked
	}

	return sourceMay
}

// lentReturn refuses a returned borrow of v, a variadic ...ref
// parameter, whose arguments the caller lays out for the call alone,
// from the function's body or from a closure inside it.
func lentReturn(v *Var) string {
	return "cannot return a borrow of " + v.name + ": the arguments of a variadic ...ref parameter are lent for the call alone; return a clone, or take one ref parameter for the value returned"
}

// slotType returns the type of what the i-th element of the literal x
// is given to: the field key names, or the i-th, a slice's or an
// array's element, a map's value or a tuple's i-th element; nil when
// the literal's type is not known. The escape check and the lowering
// decide what an element brings in by it.
func (c *Checker) slotType(x ast.Expr, i int, key ast.Expr) Type {
	if id, ok := key.(*ast.Ident); ok {
		if f, ok := c.info.Uses[id].(*Var); ok && f.field {
			return f.typ // a struct's field; a map's key is a value, which says nothing of the slot
		}
	}

	t := c.info.Types[x]
	if t == nil {
		return nil
	}

	switch u := t.Underlying().(type) {
	case *Struct:
		if i < len(u.fields) {
			return u.fields[i].typ
		}
	case *Slice:
		return u.elem
	case *Array:
		return u.elem
	case *Map:
		return u.value
	case *Tuple:
		if i < len(u.elems) {
			return u.elems[i]
		}
	}

	return nil
}
