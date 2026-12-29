// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import "testing"

// loudDecls is a type whose Drop reads what it borrows, and what may be
// done with a value of it.
const loudDecls = "struct Loud impl Drop { at ref int }\nfunc (l mut Loud) Drop() { print(*l.at) }\nstruct Held { l Loud; n int }\n" +
	"func loud(x ref int) Loud { return Loud{at: x} }\nfunc end(l Loud) {}\nfunc two(l Loud, n int) {}\nfunc set(x mut int) int { *x = 2; return 1 }\nfunc bit() bool { return true }\n"

// regionEmptyTests are the programs that turn on where a variable whose
// Drop reads what it borrows still holds its value.
var regionEmptyTests = []regionTest{
	// A value moved out of its variable ends the borrow, whatever takes it.
	{loudDecls + "func f() { x := 1; l := loud(ref x); _ = l; x = 2 }", nil},
	{loudDecls + "func f() { x := 1; l := loud(ref x); var _ = l; x = 2 }", nil},
	{loudDecls + "func f() { x := 1; l := loud(ref x); end(l); x = 2 }", nil},
	{loudDecls + "func f() { x := 1; l := loud(ref x); { k := l; print(*k.at) }; x = 2 }", nil},
	{loudDecls + "func f() { x := 1; y := 1; k := loud(ref y); l := loud(ref x); k = l; _ = k; x = 2 }", nil},
	{loudDecls + "func f() { x := 1; l := loud(ref x); { ls := []Loud{l}; print(len(ls)) }; x = 2 }", nil},
	{loudDecls + "func f() { x := 1; l := loud(ref x); match l { k => { _ = k } }; x = 2 }", nil},
	{loudDecls + "func f() { x := 1; l := loud(ref x); match l { k if bit() => { end(k) }, k => { _ = k } }; x = 2 }", nil},
	{loudDecls + "func f() { x := 1; o := Some(loud(ref x)); _ = o; x = 2 }", nil},
	{loudDecls + "func f() { x := 1; y := 1; l := loud(ref x); k := loud(ref y); _, _ = l, k; x = 2; y = 2 }", nil},
	{loudDecls + "func f(y ref int, c bool) Loud { x := 1; k := loud(y); l := loud(ref x); if c { _ = l; return k }; end(l); x = 2; return k }", nil},
	{"func f() { m := sync.NewMutex(1); g := m.Lock(); _ = g; h := m.Lock(); print(*h.Get()) }", nil},
	{"func end(g sync.Guard<int>) {}\nfunc f() { m := sync.NewMutex(1); g := m.Lock(); end(g); h := m.Lock(); print(*h.Get()) }", nil},
	// ... and one that still holds it, or whose value lives on elsewhere, does not.
	{loudDecls + "func f() { x := 1; l := loud(ref x); x = 2 }", []string{"x lent, x changed"}},
	{loudDecls + "func f() { x := 1; l := loud(ref x); k := l; x = 2 }", []string{"x lent, x changed"}},
	{loudDecls + "func f() { x := 1; l := loud(ref x); ls := []Loud{l}; x = 2 }", []string{"x lent, x changed"}},
	{"func f() { m := sync.NewMutex(1); g := m.Lock(); h := m.Lock() }", []string{"m lent, m read"}},
	// A closure may move what it captures on one way of its own, and the function drops the value then.
	{loudDecls + "func f() { x := 1; l := loud(ref x); func() { if bit() { _ = l } }(); x = 2 }", []string{"x lent, x changed"}},
	{loudDecls + "func f() { x := 1; l := loud(ref x); func() { _ = l }(); x = 2 }", []string{"x lent, x changed"}},
	{loudDecls + "func f() { x := 1; l := loud(ref x); if bit() { _ = l } else { func() { if bit() { _ = l } }() }; x = 2 }", []string{"x lent, x changed"}},
	// Moved on every way to a point, or on one of them.
	{loudDecls + "func f() { x := 1; l := loud(ref x); if bit() { _ = l } else { end(l) }; x = 2 }", nil},
	{loudDecls + "func f() { x := 1; l := loud(ref x); match bit() { true => { _ = l }, false => { end(l) } }; x = 2 }", nil},
	{loudDecls + "func f() { x := 1; l := loud(ref x); if bit() { _ = l; x = 2 } }", nil},
	{loudDecls + "func f() { x := 1; l := loud(ref x); if bit() { _ = l }; x = 2 }", []string{"x lent, x changed"}},
	{loudDecls + "func f() { x := 1; l := loud(ref x); match bit() { true => { _ = l }, false => {} }; x = 2 }", []string{"x lent, x changed"}},
	{"func f(early bool) { m := sync.NewMutex(1); g := m.Lock(); if early { _ = g }; h := m.Lock() }", []string{"m lent, m read"}},
	// A loop: moved on each pass, on the way out, and on some ways out.
	{loudDecls + "func f() { x := 1; for i := 0; i < 2; i++ { l := loud(ref x); _ = l; x = 2 } }", nil},
	{loudDecls + "func f() { x := 1; l := loud(ref x); for i := 0; i < 2; i++ { _ = l; x = 2; l = loud(ref x) } }", nil},
	{loudDecls + "func f() { x := 1; l := loud(ref x); for { if bit() { _ = l; break } }; x = 2 }", nil},
	{loudDecls + "func f() { x := 1; l := loud(ref x); for { if bit() { _ = l; break }; if bit() { break } }; x = 2 }", []string{"x lent, x changed"}},
	{loudDecls + "func f() { x := 1; l := loud(ref x); for i := 0; i < 2; i++ { _ = l; l = loud(ref x) }; x = 2 }", []string{"x lent, x changed"}},
	// Given another value, it is counted for that one.
	{loudDecls + "func f() { x := 1; l := loud(ref x); _ = l; x = 2; l = loud(ref x) }", nil},
	{loudDecls + "func f() { x := 1; y := 1; l := loud(ref x); _ = l; l = loud(ref y); x = 2 }", nil},
	{loudDecls + "func f() { x := 1; y := 1; l := loud(ref x); if bit() { l = loud(ref y) } else { _ = l }; x = 2 }", nil}, // the last thing one way does is to end it
	{loudDecls + "func f() { x := 1; l := loud(ref x); _ = l; l = loud(ref x); x = 2 }", []string{"x lent, x changed"}},
	{loudDecls + "func f() { x := 1; l := loud(ref x); _ = l; if bit() { l = loud(ref x) }; x = 2 }", []string{"x lent, x changed"}},
	// Given another while it holds one, it drops the old, which borrows no more.
	{loudDecls + "func f() { x := 1; y := 1; l := loud(ref x); l = loud(ref y); x = 2 }", nil},
	{"func f() { m := sync.NewMutex(1); n := sync.NewMutex(2); g := m.Lock(); g = n.Lock(); h := m.Lock(); print(*h.Get()) }", nil},
	{loudDecls + "func f() { x := 1; y := 1; l := loud(ref x); x = 2; l = loud(ref y) }", []string{"x lent, x changed"}},
	{loudDecls + "func f() { x := 1; y := 1; l := loud(ref x); l = loud(ref y); y = 2 }", []string{"y lent, y changed"}},
	{loudDecls + "func f() { y := 1; l := loud(ref y); { x := 1; l = loud(ref x) } }", []string{"x lent, x dropped"}},
	// An arm's value goes into a temporary, which held none from the pass before.
	{loudDecls + "func f() { y := 1; for i := 0; i < 2; i++ { x := 1; end(if bit() { loud(ref y) } else { loud(ref x) }); x = 2 } }", nil},
	// A value on its way is held until what takes it runs.
	{loudDecls + "func f() { x := 1; l := loud(ref x); two(l, set(mut x)) }", []string{"x lent, x lent mut"}},
	{loudDecls + "func f() { x := 1; l := loud(ref x); two(l, if bit() { x = 2; 1 } else { 2 }) }", []string{"x lent, x changed"}},
	{loudDecls + "func f() { x := 1; l := loud(ref x); _, n := l, set(mut x); print(n) }", []string{"x lent, x lent mut"}},
	{"func f() { m := sync.NewMutex(1); g := m.Lock(); _, h := g, m.Lock(); print(*h.Get()) }", []string{"m lent, m read"}},
	{loudDecls + "func f() { y := 1; l := loud(ref y); for { x := 1; l = loud(ref x); two(l, if bit() { break } else { 2 }); break } }", []string{"x lent, x dropped"}},
	// Given another value while the old is on its way, it holds the new one after.
	{loudDecls + "func f() { x := 1; y := 1; l := loud(ref y); two(l, if bit() { l = loud(ref x); 1 } else { 2 }); x = 2 }", []string{"x lent, x changed"}},
	// A variable moved in parts is counted still.
	{loudDecls + "func f() { x := 1; h := Held{l: loud(ref x), n: 1}; _ = h.l; x = 2 }", []string{"x lent, x changed"}},
	{loudDecls + "func f() { x := 1; o := Some(loud(ref x)); match o { Some(l) => { _ = l }, None => {} }; x = 2 }", []string{"x lent, x changed"}},
}

// TestRegionEmpty checks that a Drop where a scope ends, or where a
// variable is given another value, counts as a use of what the variable
// borrows only where it may still hold the value.
func TestRegionEmpty(t *testing.T) { runRegionTests(t, regionEmptyTests) }
