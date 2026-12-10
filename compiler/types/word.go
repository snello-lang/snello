// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"
)

// An implementation keeps its trait's word. A generic body that calls a
// trait's method, Next() T?, holds what it returns as built from what
// it gave, the borrows stored in the receiver and its arguments, and a
// generic call's result is followed from outside on that word. So an
// implementation whose result holds a borrow where the trait declares a
// value of its type parameter returns only borrows stored inside its
// receiver and the parameters the trait declares with Self or a type
// parameter, reached through ref borrows: never a borrow of what the
// receiver owns, nor a reborrow through a mut, which would give two
// live items or one the next call frees.

// A word is what an implementation keeps of its trait's declaration
// when the trait declares a result with a value of a type parameter in
// it, not behind a borrow the declaration writes, Next() T? or Get()
// (T, ref int), and the implementation's result holds a borrow. A value
// behind a declared borrow, Peek() ref T?, is reached through that
// borrow, which the rule for returned borrows ties to the receiver.
type word struct {
	sig   *Signature
	what  string // the trait's method, Iterator<ref int>.Next, for a message
	param []bool // whether the trait declares each parameter with Self or a trait parameter
}

// noteWord records that have, the implementation of the trait owner's
// method want, keeps its word, when the trait's declaration of the
// result holds a value of a type parameter outside any borrow it writes
// and have's result holds a borrow.
func (c *Checker) noteWord(have *Func, owner *Trait, want *Func) {
	decl, ok := want.Origin().typ.(*Signature)
	hsig, ok2 := have.typ.(*Signature)
	if !ok || !ok2 || !paramByValue(decl.results) || !holdsBorrow(hsig.results) || have.origin != nil {
		return // the implementation's own body is checked only when it is a declaration
	}

	w := &word{sig: hsig, what: owner.String() + "." + want.name, param: make([]bool, len(decl.params))}
	for i, p := range decl.params {
		w.param[i] = holdsTypeParam(p.typ)
	}

	if c.words == nil {
		c.words = make(map[*Func]*word)
	}

	c.words[have] = w
	have.word = true
}

// wordKept reports whether f, or the declaration f is an instance of,
// keeps its trait's word: a call of it gives a result that holds what
// the receiver and the arguments hold, read out of them, and lends the
// receiver nothing of its own, so the next item may be pulled while one
// is held.
func (f *Func) wordKept() bool {
	if f.origin != nil {
		return f.origin.word
	}

	return f.word
}

// paramByValue reports whether a value of type t holds a value of a
// type parameter that no borrow written in t leads to: T, T?, (T, ref
// int), []T, W<T>; not ref T?. A function type counts, since what it
// returns is such a value.
func paramByValue(t Type) bool {
	switch t := t.(type) {
	case *TypeParam:
		return true
	case *Ref:
		return false
	case *Pointer:
		return paramByValue(t.elem)
	case *Option:
		return paramByValue(t.elem)
	case *Slice:
		return paramByValue(t.elem)
	case *Array:
		return paramByValue(t.elem)
	case *Chan:
		return paramByValue(t.elem)
	case *Map:
		return paramByValue(t.key) || paramByValue(t.value)
	case *Result:
		return paramByValue(t.val) || paramByValue(t.err)
	case *Tuple:
		return slices.ContainsFunc(t.elems, paramByValue)
	case *Signature:
		return holdsTypeParam(t)
	case *Named:
		return slices.ContainsFunc(typeArgs(t), holdsTypeParam)
	}

	return false
}
