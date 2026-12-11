// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import "testing"

// regionCallTests are the programs of calls: what a callee may do with
// its arguments is what its signature says.
var regionCallTests = []regionTest{
	// A value put through a mut borrow is held by what it borrows, whatever puts it there.
	{"func f() { xs := []ref string{}; { s := \"a\".Clone(); xs.Push(ref s) }; print(len(xs)) }", []string{"s lent, s dropped"}},
	{"func f() { xs := []ref string{}; { s := \"a\".Clone(); xs.Insert(0, ref s) }; print(len(xs)) }", []string{"s lent, s dropped"}},
	{"func put<T>(dst mut T, v T) { *dst = v }\nfunc f() { l := Line{text: \"z\"}; { s := \"a\".Clone(); put(mut l, Line{text: ref s}) }; print(l.text) }", []string{"s lent, s dropped"}},
	{"func add<T>(out mut Out<T>, v T) { out.items.Push(v) }\nfunc f() { o := Out<ref string>{items: []ref string{}}; { s := \"a\".Clone(); add(mut o, ref s) }; print(len(o.items)) }", []string{"s lent, s dropped"}},
	{"func f() { xs := []ref string{}; { s := \"a\".Clone(); c := Both<ref string, mut []ref string>{a: ref s, b: mut xs}; c.b.Push(c.a) }; print(len(xs)) }", []string{"s lent, s dropped"}},
	// take and replace give what the place held.
	{"func f() { s := \"a\".Clone(); xs := []ref string{ref s}; was := take(mut xs); s = \"b\".Clone(); print(len(was)) }", []string{"s lent, s changed"}},
	{"func f() { s := \"a\".Clone(); xs := []ref string{ref s}; was := take(mut xs); xs.Push(\"z\"); print(len(was)) }", nil},
	// A result holds its source as what it can do with it.
	{"func all(xs mut []int) ref []int { return xs }\nfunc f(xs []int) { r := all(mut xs); print(len(xs), r) }", nil},
	{"func all(xs mut []int) ref []int { return xs }\nfunc f(xs []int) { r := all(mut xs); xs.Push(1); print(r) }", []string{"xs lent, xs lent mut"}},
	{"func one(xs mut []int) mut int { return mut xs[0] }\nfunc f(xs []int) { r := one(mut xs); print(len(xs)); *r = 1 }", []string{"xs lent, xs read"}},
	{"func restart(l mut Lexer) Lexer { was := *l; l.pos = 0; return was }\nfunc f(s string) { l := Lexer{src: ref s, pos: 0}; was := restart(mut l); print(l.pos, was.pos) }", nil},
	// A result that cannot hold the header of a view points into what the view does.
	{"func one(xs mut []int) mut int { return mut xs[0] }\nfunc f(xs mut []int) mut int { return one(mut xs[1:]) }", nil},
	{"func all(xs mut []int) mut []int { return xs }\nfunc f(xs mut []int) mut []int { return all(mut xs[1:]) }", []string{"xs[1:] lent, xs[1:] dropped"}},
	{"func hold(xs mut []int) ref int { return ref xs[0] }\nfunc f() { xs := []int{1, 2}; h := hold(mut xs[0:2]); xs.Clear(); print(h) }", []string{"xs lent, xs lent mut"}},
	// A type only the result or a function names is given what the arguments hold.
	{"func mapped<T, U>(xs ref []T, f func(ref T) U) []U { return []U{} }\nfunc f() { var all []ref string; { xs := []string{\"a\".Clone()}; all = mapped(ref xs, func(x ref string) ref string { return x }) }; print(len(all)) }", []string{"xs lent, xs dropped"}},
	{"func mapped<T, U>(xs ref []T, f func(ref T) U) []U { return []U{} }\nfunc f() { xs := []string{\"a\".Clone()}; n := mapped(ref xs, func(x ref string) int { return len(x) }); xs.Clear(); print(n) }", nil},
	// A guard locks out a second lock.
	{"func f(m ref sync.Mutex<int>) { a := m.Lock(); b := m.Lock(); print(a.Get(), b.Get()) }", []string{"m.* lent, m.* read"}},
	// An argument keeps what it was where it was evaluated.
	{"func two(r ref string, n int) {}\nfunc f(c bool) { s := \"a\".Clone(); t := \"t\".Clone(); r := ref s; two(r, if c { r = ref t; s = \"b\".Clone(); 1 } else { 2 }) }", []string{"s lent, s changed"}},
	{"func two(l Line, n int) {}\nfunc f(c bool) { s := \"a\".Clone(); t := \"t\".Clone(); l := Line{text: ref s}; two(l, if c { l.text = ref t; s = \"b\".Clone(); 1 } else { 2 }) }", []string{"s lent, s changed"}},
	{"func f(n Node) { x := n.value + fresh(mut n); print(x) }\nfunc fresh(n mut Node) string { n.value = \"b\".Clone(); return \"c\".Clone() }", []string{"n.value lent, n lent mut"}},
	{"func f(n Node) { x := n.value == fresh(mut n); print(x) }\nfunc fresh(n mut Node) string { n.value = \"b\".Clone(); return \"c\".Clone() }", []string{"n.value lent, n lent mut"}},
	// ... through a borrow, read again after, and in a longer sum, whose pieces are joined at once.
	{"func fresh(n mut Node) string { n.value = \"b\".Clone(); return \"c\".Clone() }\nfunc f(a Node) { r := ref a; print(r.value + fresh(mut a)) }", []string{"a lent, a lent mut"}},
	{"func fresh(n int, s mut string) string { *s = \"b\".Clone(); return \"c\".Clone() }\nfunc f(s string) { print(s + fresh(len(s), mut s)) }", []string{"s lent, s lent mut"}},
	{"func eat(s string) int { return len(s) }\nfunc f(s string) { print(s, eat(s)) }", []string{"s lent, s moved"}},
	{"func fresh(s mut string) string { *s = \"b\".Clone(); return \"c\".Clone() }\nfunc f(s string) { print(\"x\" + s + \"y\" + fresh(mut s)) }", []string{"s lent, s lent mut"}},
	{"func fresh(s mut string) string { *s = \"b\".Clone(); return \"c\".Clone() }\nfunc f(s string) { print(\"x\" + s.Trim() + fresh(mut s)) }", []string{"s lent, s lent mut"}},
	{"func f(xs []string) string { out := \"\"; for _, x := range xs { out = out + x + x.Clone(); out += x }; return out }", nil},
	{"func f(s string) { s += fresh(mut s); print(s) }\nfunc fresh(s mut string) string { *s = \"b\".Clone(); return \"c\".Clone() }", nil}, // a compound assignment keeps what it read
	{"func f(n Node) { x := n.n + next(mut n); print(x) }\nfunc next(n mut Node) int { n.n = 2; return 3 }", nil},                           // a number is copied where it is read
	{"func f(n Node) { x := n.value + tail(ref n); n.value = \"z\".Clone(); print(x) }\nfunc tail(n ref Node) string { return \"c\".Clone() }", nil},
	// What an operator takes by value it lets go of with its result.
	{"struct Acc impl Add { out mut []int }\nfunc (a Acc) Add(o Acc) Acc { return a }\nfunc f() { xs := []int{}; ys := []int{}; c := Acc{out: mut xs} + Acc{out: mut ys}; print(len(c.out)); print(len(xs)) }", nil},
	{"struct Acc impl Add { out mut []int }\nfunc (a Acc) Add(o Acc) Acc { return a }\nfunc f() { xs := []int{}; ys := []int{}; c := Acc{out: mut xs} + Acc{out: mut ys}; print(len(xs)); print(len(c.out)) }", []string{"xs lent, xs read"}},
	// A compound assignment through a type's own operator is a call of it: the place holds what the operand holds.
	{"struct J impl Add, Copy { r ref string }\nfunc (j J) Add(o J) J { return J{r: o.r} }\nfunc f() { x := \"x\".Clone(); j := J{r: ref x}; { w := \"w\".Clone(); j += J{r: ref w} }; print(j.r) }", []string{"w lent, w dropped"}},
	{"struct J impl Add, Copy { r ref string }\nfunc (j J) Add(o J) J { return J{r: o.r} }\nfunc f() { x := \"x\".Clone(); js := []J{J{r: ref x}}; { w := \"w\".Clone(); js[0] += J{r: ref w} }; print(js[0].r) }", []string{"w lent, w dropped"}},
	{"struct J impl Add, Copy { r ref string }\nfunc (j J) Add(o J) J { return J{r: o.r} }\nstruct H { j J }\nfunc f() { x := \"x\".Clone(); h := H{j: J{r: ref x}}; { w := \"w\".Clone(); h.j += J{r: ref w} }; print(h.j.r) }", []string{"w lent, w dropped"}},
	{"struct J impl Add, Copy { r ref string }\nfunc (j J) Add(o J) J { return J{r: o.r} }\nfunc f() { x := \"x\".Clone(); w := \"w\".Clone(); j := J{r: ref x}; j += J{r: ref w}; print(j.r) }", nil},
	{"struct J impl Add, Copy { r ref string }\nfunc (j J) Add(o J) J { return J{r: o.r} }\nfunc acc(m mut J, o J) { *m += o }", []string{"what o borrows is given to m"}},
	// An operator of a type gives what its operands hold, part by part, so a value behind a borrow is added to as any is.
	{"struct J impl Add, Copy { r ref string }\nfunc (j J) Add(o J) J { return J{r: o.r} }\nfunc acc(m mut J) { *m += J{r: \"a\"} }\nfunc sum(m mut J) { *m = *m + *m }", nil},
	{"struct J impl Add, Copy { r ref string }\nfunc (j J) Add(o J) J { return J{r: o.r} }\nfunc acc<T: Add + Copy>(m mut T, k T) { *m += k }\nfunc f() { x := \"x\".Clone(); j := J{r: ref x}; { w := \"w\".Clone(); acc(mut j, J{r: ref w}) }; print(j.r) }", []string{"w lent, w dropped"}},
}

// TestRegionCall checks what the pass refuses of the programs of calls.
func TestRegionCall(t *testing.T) { runRegionTests(t, regionCallTests) }
