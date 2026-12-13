// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strings"
	"testing"
)

// TestMoves checks the move pass rule by rule on small programs: what
// moves, what lends, what a branch or a loop does to a move, and what
// an assignment restores. The negative programs under testdata/errors
// cover the messages; these cover the edges between them.
func TestMoves(t *testing.T) {
	tests := []struct {
		src  string
		want []string
	}{
		// What moves and what does not.
		{"func f() { s := \"a\"; t := s; stow(t); stow(s) }", []string{"use of moved value s; moved at"}},
		{"func f() { x := 1; y := x; print(x, y) }", nil},                             // Copy
		{"func f() { s := \"a\"; _ = s; stow(s) }", []string{"use of moved value s"}}, // _ = x drops x, so it moves
		{"func f() { s := \"a\"; t := \"b\"; _, u := s, t; stow(u); stow(s) }", []string{"use of moved value s"}},
		{"func f() { s := \"a\"; t := \"b\"; var u string; _, u = s, t; stow(u); stow(s) }", []string{"use of moved value s"}},
		{"func f() { x := 1; _ = x; print(x) }", nil},                                                                              // a Copy value is copied, as anywhere
		{"func f() { p := Pair{a: \"x\", b: \"y\"}; stow(p.a); _ = p }", []string{"use of partially moved value p; p.a moved at"}}, // the blank takes the whole, which a moved part leaves incomplete
		{"func f() { s := \"a\"; for i := 0; i < 2; i += 1 { _ = s } }", []string{"s moved in a previous iteration of the loop"}},  // dropped on the first pass
		{"func f(c bool) { s := \"a\"; if c { _ = s }; stow(s) }", []string{"use of moved value s"}},                               // dropped on one path
		{"func f(n mut int) { _ = n; *n = 1 }", []string{"use of moved value n"}},                                                  // a mut borrow is not Copy: the blank takes it, as q := p does
		{"func f() { s := \"a\"; read(s); stow(s) }", nil},                                                                         // a ref parameter lends
		{"func f() { s := \"a\"; fmt.Println(s); stow(s) }", nil},                                                                  // any lends
		{"func f() { s := \"a\"; t := s + \"b\"; stow(s); stow(t) }", nil},                                                         // operators read
		{"func f() { s := \"a\"; t := \"b\"; t += s; stow(s) }", nil},                                                              // so does +=
		{"func f() { s := \"a\"; p := &s; stow(s); print(p) }", []string{"use of moved value s"}},
		{"func f() { s := \"a\"; xs := []string{s}; stow(s); print(xs) }", []string{"use of moved value s"}},
		{"func f() { s := \"a\"; pair := (s, 1); stow(s); print(pair) }", []string{"use of moved value s"}},
		{"func f() { s := \"a\"; n := Node{value: s, next: None, n: 0}; stow(s); print(n) }", []string{"use of moved value s"}},
		{"func f() { s := \"a\"; defer stow(s); stow(s) }", []string{"use of moved value s"}},
		{"func f() string? { s := \"a\"; o := Some(s); stow(s); return o }", []string{"use of moved value s"}},
		{"func f() { n := Node{value: \"a\", next: None, n: 0}; v := take(mut n.value); stow(v); print(n) }", nil},
		// A part of a value no name holds stays where it is: the whole is dropped with the statement.
		{"func pick(ps mut []Pair) mut Pair { return mut ps[0] }\nfunc f(ps mut []Pair) { s := pick(mut ps).a; stow(s) }", []string{"cannot move pick(...).a out of a borrow"}},
		{"func pick(ps mut []Pair) mut Pair { return mut ps[0] }\nfunc f(ps mut []Pair) { s := pick(mut ps).a.Clone(); stow(s) }", nil}, // cloned, not moved
		{"func pick(ns mut []Node) mut Node { return mut ns[0] }\nfunc f(ns mut []Node) { n := pick(mut ns).n; print(n) }", nil},        // a Copy part is read
		{"func mkp() *Node { return &mk(\"a\") }\nfunc f() { s := (*mkp()).value; stow(s) }", []string{"cannot move (*mkp()).value out of a temporary"}},
		{"func mkp() *Node { return &mk(\"a\") }\nfunc f() { n := *mkp(); stow(n.value) }", []string{"cannot move *mkp() out of a temporary"}},
		{"func mkp() *Node { return &mk(\"a\") }\nfunc f() { p := mkp(); n := *p; stow(n.value) }", nil}, // bound first
		{"func mkp() *Node { return &mk(\"a\") }\nfunc f() *Node { return (*mkp()).next ?? return &mk(\"b\") }", []string{"cannot move (*mkp()).next out of a temporary"}},
		// Assignment restores the name.
		{"func f() { s := \"a\"; stow(s); s = \"b\"; stow(s) }", nil},
		{"func f() { n := Node{value: \"a\", next: None, n: 0}; v := n.value; n.value = \"b\"; stow(v); print(n) }", nil},
		{"func f() { n := Node{value: \"a\", next: None, n: 0}; v := n.value; print(n.n); stow(v); stow(n.value) }", []string{"use of moved value n.value"}},
		// Branches join, and a branch that leaves does not count.
		{"func f(c bool) { s := \"a\"; if c { stow(s) } else { stow(s) }; stow(s) }", []string{"use of moved value s"}},
		{"func f(c bool) { s := \"a\"; if c { stow(s); return }; stow(s) }", nil},
		{"func f(c bool) { s := \"a\"; if c { stow(s) } else { return }; stow(s) }", []string{"use of moved value s"}},

		// A value given back after a move: owned where every path gave it back, moved where one did not.
		{"func f(c bool) { s := \"a\"; stow(s); if c { s = \"b\" }; stow(s) }", []string{"use of moved value s"}},
		{"func f(c bool) { s := \"a\"; stow(s); if c { s = \"b\" } else { s = \"c\" }; stow(s) }", nil},
		{"func f(c bool) { s := \"a\"; stow(s); if c { s = \"b\"; stow(s) } else { s = \"c\" }; stow(s) }", []string{"use of moved value s"}},
		{"func f(c bool) { s := \"a\"; stow(s); if c { s = \"b\"; stow(s); s = \"d\" } else { s = \"c\" }; stow(s) }", nil},
		{"func f(o string?) string? { match o { Some(v) => stow(v), None => o = Some(\"a\") }; return o }", []string{"use of moved value o"}},
		{"func f(o string?) string? { match o { Some(v) => o = Some(v), None => o = Some(\"a\") }; return o }", nil},
		{"func f(c bool) { s := \"a\"; stow(s); for c { s = \"b\" }; stow(s) }", []string{"use of moved value s"}},       // the body may not run
		{"func f(c bool) { s := \"a\"; stow(s); for c { s = \"b\"; stow(s); s = \"c\" } }", nil},                         // owned again within the iteration
		{"func f(c bool, d bool) { s := \"a\"; if c { stow(s); if d { s = \"b\" } else { s = \"c\" } }; stow(s) }", nil}, // a move inside a branch, given back by a nested branch set
		{"func f(c bool, d bool) { s := \"a\"; if c { stow(s); if d { s = \"b\" } }; stow(s) }", []string{"use of moved value s"}},
		{"func f(c bool) { s := \"a\"; stow(s); for { s = \"b\"; break }; stow(s) }", nil},                                                          // a loop with no condition runs its body
		{"func f(c bool) { s := \"a\"; stow(s); for { if c { break }; s = \"b\"; break }; stow(s) }", []string{"use of moved value s"}},             // but one exit gave nothing back
		{"func f(c bool) { p := Pair{a: \"x\", b: \"y\"}; stow(p.a); if c { p.a = \"1\" } else { p.a = \"2\" }; keepPair(p) }", nil},                // a part given back on every path clears the partial move
		{"func f(c bool) { p := Pair{a: \"x\", b: \"y\"}; stow(p.a); if c { p.a = \"1\" } else { p = Pair{a: \"1\", b: \"2\"} }; stow(p.a) }", nil}, // the whole on one path counts for the part
		{"func f(o string?) string? { match o { None => o = Some(\"a\"), Some(v) => o = Some(v) }; return o }", nil},                                // the arm order does not matter
		{"func f(o string?) string? { match o { None => {}, Some(v) => o = Some(v) }; return o }", []string{"use of moved value o"}},
		{"func f(c bool) { s := \"a\"; stow(s); g := func() { s = \"b\" }; if c { g() }; stow(s) }", []string{"use of moved value s"}}, // a closure may never run
		{"func f(o string?) string { s := \"a\"; t := o ?? return s; stow(s); return t }", nil},
		{"func f(o string?) string { s := \"a\"; t := o ?? s; stow(s); return t }", []string{"use of moved value s"}},
		{"func f(st State) { s := \"a\"; match st { Closed => stow(s), Open(_) => {}, Failed(_) => {} }; stow(s) }", []string{"use of moved value s"}},
		{"func f(st State) { s := \"a\"; match st { Closed => { stow(s); return }, _ => {} }; stow(s) }", nil},
		// Loops.
		{"func f() { s := \"a\"; for { stow(s); break } }", nil},
		{"func f(ch chan int) { s := \"a\"; for { select { case v := <-ch: stow(s); break; default: break } } }", nil},                                    // a break in a select leaves the loop
		{"func f() { s := \"a\"; for { match Some(1) { Some(n) => { stow(s); break }, None => {} } } }", nil},                                             // and in a match
		{"func f(o int?) { s := \"a\"; for { match o { Some(_) => stow(s), None => break } } }", []string{"s moved in a previous iteration of the loop"}}, // the arm that does not break comes round
		{"func f() { s := \"a\"; for { match Some(1) { Some(_) => { stow(s); break }, None => {} } }; stow(s) }", []string{"use of moved value s"}},       // the break is the loop's one exit, and s left on it
		{"func f(ch chan int) { s := \"a\"; for { select { case v := <-ch: stow(s); break } }; stow(s) }", []string{"use of moved value s"}},
		{"func f() { break }", []string{"break is not inside a loop"}},
		{"func f(o int?) { match o { Some(_) => break, None => {} } }", []string{"break is not inside a loop"}}, // a match is not a loop
		{"func f(o int?) { match o { Some(_) => continue, None => {} } }", []string{"continue is not inside a loop"}},
		{"func f() { for { g := func() { break } } }", []string{"break is not inside a loop"}}, // a closure is a function of its own
		{"func f(c bool) { s := \"a\"; for { if c { stow(s); continue }; break } }", []string{"s moved in a previous iteration of the loop"}},
		{"func f() { for i := 0; i < 2; i += 1 { s := \"a\"; stow(s) } }", nil}, // declared inside
		{"func f() { s := \"a\"; for i := 0; i < 2; i += 1 { stow(s); s = \"b\" } }", nil},
		{"func f(xs []string) { for _, x := range xs { stow(x) }; print(xs) }", []string{"use of moved value xs"}},
		{"func f(xs []string) { for _, x := range ref xs { read(x) }; print(xs) }", nil},
		// Taking apart.
		{"func f(o string?) { if s := o { stow(s) }; print(o) }", []string{"use of moved value o"}},
		{"func f(o int?) { if n := o { print(n) }; print(o) }", nil},
		{"func f(st State) { match st { Failed(r) => stow(r), _ => {} }; print(st) }", []string{"use of moved value st"}},
		{"func f(st State) { match st { Failed(_) => {}, _ => {} }; print(st) }", nil},
		{"func f(st ref State) string { return match st { Failed(r) => r.Clone(), _ => \"\" } }", nil},
		{"func f(p (string, int)) { s, n := p; stow(s); print(n, p) }", []string{"use of moved value p"}},
		// A binding may reuse the name of the value it takes apart: the move is the old name's.
		{"func f(o string?) { match o { Some(o) => stow(o), None => {} } }", nil},
		{"func f(o string?) { if o := o { stow(o) } }", nil},
		{"func f(o string?) { if o := o { stow(o) }; print(o) }", []string{"use of moved value o"}},
		{"func f(o string?) { match o { Some(o) => stow(o), None => {} }; print(o) }", []string{"use of moved value o"}},
		{"func f(o string?) { if o := ref o { read(o) }; print(o) }", nil},
		// A part of a value no name holds is read or lent where it is, and never moved out of it.
		{"func f() { s := mk(\"a\").value; stow(s) }", []string{"cannot move mk(...).value out of a temporary"}},
		{"func f() { stow(mk(\"a\").value) }", []string{"cannot move mk(...).value out of a temporary"}},
		{"func f() { if n := mk(\"a\").next { print(n) } }", []string{"cannot move mk(...).next out of a temporary"}},
		{"func f() { match mk(\"a\").next { Some(n) => print(n), None => {} } }", []string{"cannot move mk(...).next out of a temporary"}},
		{"func f() { n := mk(\"a\").next ?? return; print(n) }", []string{"cannot move mk(...).next out of a temporary"}},
		{"struct Bag { xs []string }\nfunc bag() Bag { return Bag{xs: []string{}} }\nfunc f() { for _, n := range bag().xs { print(n) } }", []string{"cannot move bag().xs out of a temporary"}},
		{"func f() { print(read(ref mk(\"a\").value), mk(\"a\").value.Len(), mk(\"a\").n) }", nil},
		{"struct Bag { xs []string }\nfunc bag() Bag { return Bag{xs: []string{}} }\nfunc f() { if n := ref mk(\"a\").next { print(n) }; for _, n := range ref bag().xs { print(n) }; s := mk(\"a\").value.Clone(); stow(s) }", nil},
		// Flags for the base of a selector and for an assignment target reach no further than the place.
		{"func f() { s := \"a\"; stow(s); print(mk(s).n) }", []string{"use of moved value s"}},
		{"func f(xs []int) { s := \"a\"; stow(s); xs[len(s)] = 1 }", []string{"use of moved value s"}},
		{"func f(p mut string) { q := p; *p = \"b\"; print(q) }", []string{"use of moved value p"}},
		{"func f() { n := Node{value: \"a\", next: None, n: 0}; stow(n.value); n.n = 1 }", nil},
		{"func f() { n := Node{value: \"a\", next: None, n: 0}; m := n; n.n = 1; print(m) }", []string{"use of moved value n"}},
		// A scrutinee consumed by a later arm is gone after every arm.
		{"func f(st State) { s := \"a\"; match st { Closed => stow(s), Failed(r) => stow(r), _ => {} }; stow(s) }", []string{"use of moved value s"}},
		{"func f(st State) { match st { Closed => {}, Failed(r) => stow(r), _ => {} }; print(st) }", []string{"use of moved value st"}},
		// A branch's value leaves with the expression.
		{"func f(c bool) { s := \"a\"; t := match c { true => s, false => \"b\" }; stow(s); stow(t) }", []string{"use of moved value s"}},
		{"func f(c bool) { s := \"a\"; t := if c { s } else { \"b\" }; stow(s); stow(t) }", []string{"use of moved value s"}},
		{"func f(st State) string { return match st { Failed(r) => r, _ => \"\" } }", nil},
		// A closure sees what moved before it.
		{"func f() { s := \"a\"; stow(s); g := func() int { return len(s) }; g() }", []string{"use of moved value s"}},
		// Closures and receivers.
		{"func f() { s := \"a\"; g := func() int { return len(s) }; stow(s); g() }", []string{"cannot move s: s is borrowed by g"}}, // the closure holds s
		{"func f() { s := \"a\"; defer func() { stow(s) }(); stow(s) }", []string{"use of moved value s"}},
		{"func f() { s := \"a\"; g := func() { stow(s) }; g(); g() }", []string{"cannot move s out of a closure, which may run more than once"}},                                       // a second run would find it gone
		{"func f() { s := \"a\"; run := func(g func()) { g() }; run(func() { stow(s) }) }", []string{"cannot move s out of a closure, which may run more than once"}},                  // the callee may call it twice
		{"func f() { n := Node{value: \"a\", next: None, n: 0}; g := func() { stow(n.value) }; g() }", []string{"cannot move n.value out of a closure, which may run more than once"}}, // a part of a capture
		{"func f() { s := \"a\"; g := func() { t := \"b\"; stow(t) }; g(); g(); stow(s) }", nil},                                                                                       // a closure moves its own variables
		{"func f() { s := \"a\"; g := func() { stow(s.Clone()) }; g(); g(); stow(s) }", nil},
		{"func f() { s := \"a\"; (func() { stow(s) })() }", nil}, // called where it is written: runs once
		{"func f(n Node) { n.Consume(); print(n) }", []string{"use of moved value n"}},
		{"func f(n Node) { n.Peek(); print(n) }", nil},
	}
	for _, tt := range tests {
		got := checkErrors(t, prelude+"func (n Node) Consume() {}\nfunc (n ref Node) Peek() {}\nfunc mk(s string) Node { return Node{value: s, next: None, n: 0} }\nstruct Pair { a string; b string }\nfunc keepPair(p Pair) {}\n"+tt.src)
		if len(got) != len(tt.want) {
			t.Errorf("%s:\n  got %d errors %q\n  want %d %q", tt.src, len(got), got, len(tt.want), tt.want)
			continue
		}

		for i := range got {
			if !strings.Contains(got[i], tt.want[i]) {
				t.Errorf("%s:\n  got  %q\n  want %q", tt.src, got[i], tt.want[i])
			}
		}
	}
}

// TestValueThrough follows borrows and owned pointers down to the value
// a receiver taken by value wants, counting the layers, and finds none
// for a type that is neither, for a want that is a borrow, and for a
// value no layer reaches.
func TestValueThrough(t *testing.T) {
	pointer := NewPointer(Typ[Int])
	tests := []struct {
		name   string
		t      Type
		want   Type
		found  Type
		layers int
	}{
		{"through a ref", NewRef(Typ[Int], false), Typ[Int], Typ[Int], 1},
		{"through a mut", NewRef(Typ[Int], true), Typ[Int], Typ[Int], 1},
		{"through a pointer", pointer, Typ[Int], Typ[Int], 1},
		{"through a borrow of a pointer", NewRef(pointer, true), Typ[Int], Typ[Int], 2},
		{"the pointer a borrow reaches", NewRef(pointer, false), pointer, pointer, 1},
		{"no borrow", Typ[Int], Typ[Int], nil, 0},
		{"another type", NewRef(Typ[Int], false), Typ[String], nil, 0},
		{"a borrow wanted", NewRef(Typ[Int], false), NewRef(Typ[Int], false), nil, 0},
	}
	for _, tt := range tests {
		found, layers, ok := valueThrough(tt.t, tt.want)
		if ok != (tt.found != nil) || ok && (!Identical(found, tt.found) || layers != tt.layers) {
			t.Errorf("%s: valueThrough(%v, %v) = %v, %d layers, %v; want %v, %d layers", tt.name, tt.t, tt.want, found, layers, ok, tt.found, tt.layers)
		}
	}
}

// TestTakenOutOfPlaces holds ??, a match, an if that binds, ? and a
// range by value to the rule that an index lends and never moves: a
// value that is not Copy taken out of an element is refused, wherever
// the element is reached from; through a borrow each lends, and a Copy
// value is copied.
func TestTakenOutOfPlaces(t *testing.T) {
	const decls = "package p\n" +
		"struct Row { name string?; count int?; tags []string }\n" +
		"enum Item { Named(name string, n int); Blank }\n" +
		"struct Table { rows []Row }\n" +
		"func use(s string) {}\n" +
		"func rows() []Row { return []Row{} }\n" +
		"func first(xs ref []Row) ref Row { return ref xs[0] }\n"
	tests := []struct {
		name, src, want string
	}{
		{"?? on an array element", "func f(xs [2]string?) { use(xs[0] ?? \"-\") }", "cannot move xs[0] out of the array"},
		{"?? on a field's element", "func f(t Table) { use(t.rows[0].name ?? \"-\") }", "cannot move t.rows[0].name out of the slice"},
		{"?? on an element of an element", "func f(grid [][]string?) { use(grid[0][1] ?? \"-\") }", "cannot move grid[0][1] out of the slice"},
		{"?? on a map's slice", "func f(m map[string][]string?) { use(m[\"k\"][0] ?? \"-\") }", "out of the slice"},
		{"?? on a Result", "func f(rs []Result<string, int>) { use(rs[0] ?? \"-\") }", "cannot move rs[0] out of the slice"},
		{"?? through a pointer to a slice", "func f(p *[]Row) { use(p[0].name ?? \"-\") }", "out of the slice"},
		{"?? on a temporary's element", "func f() { use(rows()[0].name ?? \"-\") }", "out of a temporary"},
		{"match on an enum element", "func f(xs []Item) { match xs[0] { Named(n, _) => use(n), Blank => {} } }", "cannot move xs[0] out of the slice"},
		{"match on a tuple element", "func f(ps [](string?, int)) { match ps[0] { (Some(s), _) => use(s), _ => {} } }", "cannot move ps[0] out of the slice"},
		{"generic element", "func f<T>(xs []T?, d T) T { return xs[0] ?? d }", "cannot move xs[0] out of the slice"},
		{"? on a Result element", "func f(rs []Result<string, int>) Result<int, int> { s := rs[0]?; return Ok(len(s)) }", "cannot move rs[0] out of the slice"},
		{"range over an element", "func f(xs []Row) { for _, t := range xs[0].tags { use(t) } }", "cannot move xs[0].tags out of the slice"},
		{"element in a closure", "func f(xs []Row) { g := func() { use(xs[0].name ?? \"-\") }; g() }", "cannot move xs[0].name out of the slice"},
		{"Copy value out of an element", "func f(xs []Row) int { return xs[0].count ?? 0 }", ""},
		{"match binding Copy parts", "func f(xs []Item) int { return match xs[0] { Named(_, n) => n, Blank => 0 } }", ""},
		{"match binding nothing", "func f(xs []Row) int { return match xs[0].name { Some(_) => 1, None => 0 } }", ""},
		{"match lent mut", "func f(xs mut []Row) { match mut xs[0].name { Some(s) => *s = \"x\".Clone(), None => {} } }", ""},
		{"match through a mut borrow", "func f(xs mut []Row) { match xs[0].name { Some(s) => *s = \"x\".Clone(), None => {} } }", ""},
		{"?? lent", "func f(xs []Row) { s := ref xs[0].name ?? \"-\"; print(s) }", ""},
		{"? through a borrow", "func f(r ref Row) int? { s := r.name?; return Some(len(s)) }", ""},
		{"? on a call's borrow", "func f(xs ref []Row) int? { s := first(xs).name?; return Some(len(s)) }", ""},
		{"? on a borrow of an option", "func f(o mut (Row?)) int? { r := o?; return Some(len(r.tags)) }", ""},
		{"? Copy error through a borrow", "func f(r ref (Result<string, int>)) Result<int, int> { s := r?; return Ok(len(s)) }", ""},
		{"range lent over an element", "func f(xs []Row) { for _, t := range ref xs[0].tags { print(t) } }", ""},
		{"range of indexes over an element", "func f(xs []Row) int { n := 0; for i := range xs[0].tags { n += i }; return n }", ""},
		{"? error through a borrow", "func f(r ref (Result<string, string>)) Result<int, string> { s := r?; return Ok(len(s)) }", "cannot pass on the error of r through a borrow: its type string is not Copy"},
	}
	for _, tt := range tests {
		got := checkErrors(t, decls+tt.src)
		switch {
		case tt.want == "" && len(got) > 0:
			t.Errorf("%s: %s\n  refused: %q", tt.name, tt.src, got)
		case tt.want != "" && (len(got) != 1 || !strings.Contains(got[0], tt.want)):
			t.Errorf("%s: %s\n  got %q\n  want one error containing %q", tt.name, tt.src, got, tt.want)
		}
	}
}
