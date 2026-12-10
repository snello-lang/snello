// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import "testing"

// TestLowerPlaces pins the paths of places: a store through a mut
// parameter writes the field behind the borrow without a read of it, an
// index operand is evaluated before the value and the element stored
// to, a written deref is the same place as the bare field; a Copy field
// of a value a call returns is read from the temporary, which the
// statement then drops; and a field of a pointer or an owned value is
// moved out by its path.
func TestLowerPlaces(t *testing.T) {
	const decls = "struct Node { value string; next *Node?; n int }\n" +
		"func mkp() *Node { return &Node{value: \"a\", next: None, n: 1} }\n"
	tests := []struct{ src, want string }{
		{"func f(p mut Node, xs []int, i int) { p.next = None; xs[i] = 1; (*p).n = 2 }", `b0:
  t0 = make()
  store p.*.next <- t0
  read i
  t1 = make()
  store xs.[] <- t1
  t2 = make()
  store p.*.n <- t2
  leave(i, xs)
  ->
`},
		{"func f() { n := (*mkp()).n; print(n) }", `b0:
  t0 = call()
  read t0.*.n
  store n <- t0.*.n
  drop t0
  read n
  t1 = call(n)
  leave(n)
  ->
`},
		{"func f(p *Node, q Node) { s := p.value; t := q.value; print(len(s), len(t)) }", `b0:
  move p.*.value
  store s <- p.*.value
  move q.value
  store t <- q.value
  read s
  t0 = call(s)
  read t
  t1 = call(t)
  t2 = call(t0, t1)
  leave(t, s, q, p)
  ->
`},
	}
	for _, tt := range tests {
		if got := lowered(t, "package p\n"+decls+tt.src); got != tt.want {
			t.Errorf("%s\nlowered:\n%s\nwant:\n%s", tt.src, got, tt.want)
		}
	}
}

// TestPartType reads the type of a part a pattern or an element names
// off the type of the whole: through a borrow, an element, a field, a
// tuple's element and a variant's field, an option's and an enum's;
// nil for a part the type does not have.
func TestPartType(t *testing.T) {
	str := Typ[String]
	view := NewRef(str, false)
	tests := []struct {
		t    Type
		path string
		want Type
	}{
		{NewSlice(view), "[]", view},
		{NewRef(NewSlice(view), false), "[]", view}, // a part of a borrow is the part of what it points at
		{NewTuple(view, Typ[Int]), "?0", view},
		{NewTuple(view, Typ[Int]), "?1", Typ[Int]},
		{NewOption(view), "?Some.?0", view},
		{NewRef(NewOption(view), false), "?Some.?0", view},
		{NewTuple(view, Typ[Int]), "?2", nil},
		{NewOption(view), "?Ok.?0", nil},
		{Typ[Int], "x", nil},
	}
	for _, tt := range tests {
		if got := partType(tt.t, tt.path); got != tt.want && !(got != nil && tt.want != nil && Identical(got, tt.want)) {
			t.Errorf("partType(%v, %q) = %v, want %v", tt.t, tt.path, got, tt.want)
		}
	}
}

// TestCutStep cuts a path a step at a time, a variant's name and its
// field's index as one step, and every other part alone.
func TestCutStep(t *testing.T) {
	tests := []struct{ path, step, rest string }{
		{"m.*.n", "m", "*.n"},
		{"*", "*", ""},
		{"?Some.?0.*.s", "?Some.?0", "*.s"},
		{"?A.?1", "?A.?1", ""},
		{"?0.n", "?0", "n"},
		{"[].?Ok.?0", "[]", "?Ok.?0"},
		{"?A", "?A", ""},
	}
	for _, tt := range tests {
		if step, rest := cutStep(tt.path); step != tt.step || rest != tt.rest {
			t.Errorf("cutStep(%q) = %q, %q, want %q, %q", tt.path, step, rest, tt.step, tt.rest)
		}
	}
}
