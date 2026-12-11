// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"
	"strings"
	"testing"
)

// regionDecls declares what the programs of the pass's tests use.
const regionDecls = `package p
import (
	"sync"
)
struct Node { value string; n int }
struct Line { text ref string }
struct Cursor { text ref string; at mut Line }
struct Pair { first ref string; second ref string }
struct Link { label ref string; next mut Link? }
struct Own { r ref string; own string }
struct Items { xs []string }
struct Walk { items ref Items; i int }
struct Lexer { src ref string; pos int }
struct Out<T> { items []T }
struct Both<A, B> { a A; b B }
func (c mut Cursor) mark() { c.at.text = c.text }
func (c mut Items) clear() { c.xs.Clear() }
func (c ref Items) Iter() Walk { return Walk{items: c, i: 0} }
func (w mut Walk) Next() (int, ref string)? { if w.i >= len(w.items.xs) { return None }
w.i++
return Some((w.i-1, ref w.items.xs[w.i-1])) }
func stow(s string) {}
func guarded(m ref sync.Mutex<int>) {}
`

// regionDeclBodies is how many bodies regionDecls holds.
const regionDeclBodies = 6

// accessWords says what each access does, for a test.
var accessWords = [...]string{accessRead: "read", accessLent: "lent mut", accessWrite: "changed", accessMove: "moved", accessDrop: "dropped"}

// A regionTest is a program and what the pass over regions refuses of
// it: "a lent, a changed" for a loan and the access that collides, and
// for what leaves the body the words of the fault.
type regionTest struct {
	src  string
	want []string
}

// regionFaults returns what the pass refuses of the program src, whose
// declarations regionDecls gives.
func regionFaults(t *testing.T, src string) []string {
	t.Helper()
	var got []string
	bodies := 0
	saved := checkedRegions
	checkedRegions = func(p *regionPass) {
		if p.checker.file.Name() != "test.snello" {
			return
		}

		bodies++
		for _, f := range p.faults {
			said := f.why
			switch {
			case f.leaves:
				said = "a borrow of " + p.text(p.loans[f.loan].place) + " leaves the body"
			case f.loan < 0 && !f.rule:
				said = "what " + regionText(p, f.from) + " borrows is given to " + regionText(p, f.to)
			case f.loan >= 0:
				said = p.text(p.loans[f.loan].place) + " lent, " + p.text(f.access.place) + " " + accessWords[f.access.kind]
			}

			if !slices.Contains(got, said) {
				got = append(got, said)
			}
		}
	}
	defer func() { checkedRegions = saved }()

	checkErrors(t, regionDecls+src)
	if bodies <= regionDeclBodies {
		t.Errorf("%s: no body reaches the pass", src)
	}

	return got
}

// runRegionTests checks each program's faults, in any order.
func runRegionTests(t *testing.T, tests []regionTest) {
	t.Helper()
	for _, tt := range tests {
		got := regionFaults(t, tt.src)
		slices.Sort(got)
		want := slices.Clone(tt.want)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s\n\trefuses %q\n\twant    %q", tt.src, got, want)
		}
	}
}

// regionFormTests are the programs of one body: what each instruction
// but a call reads, gives a value and relates.
var regionFormTests = []regionTest{
	// A borrow and what its place may not meet while it is used.
	{"func f() { s := \"a\".Clone(); r := ref s; print(s, r) }", nil},
	{"func f() { s := \"a\".Clone(); r := ref s; stow(s); print(r) }", []string{"s lent, s moved"}},
	{"func f() { s := \"a\".Clone(); r := ref s; s = \"b\".Clone(); print(r) }", []string{"s lent, s changed"}},
	{"func f() { n := Node{value: \"a\"}; r := mut n; print(n.n); r.n = 1 }", []string{"n lent, n.n read"}},
	{"func f() { n := Node{value: \"a\"}; r := mut n.value; n.n = 1; *r = \"b\".Clone() }", nil}, // another part
	{"func f() { z := \"z\"; r := ref z; { s := \"a\".Clone(); r = ref s }; print(r) }", []string{"s lent, s dropped"}},
	// A copy of a ref borrow outlives the borrow it is read through.
	{"func f(l Line) ref string { return l.text }", nil},
	{"func f() { s := \"a\".Clone(); r := ref s; { l := Line{text: ref s}; r = l.text }; print(r) }", nil},
	{"func f(t mut [2]ref string) { was := t[0]; t[0] = t[1]; t[1] = was }", nil},
	// A part given another borrow lets go of the first only when no other part holds its region.
	{"func f() { a := \"a\".Clone(); b := \"b\".Clone(); l := Line{text: ref a}; l.text = ref b; a = \"c\".Clone(); print(l.text) }", nil},
	{"func f() { a := \"a\".Clone(); b := \"b\".Clone(); p := Pair{first: ref a, second: ref b}; p.first = ref b; a = \"c\".Clone(); print(p.second) }", []string{"a lent, a changed"}},
	{"func f() { a := \"a\".Clone(); b := \"b\".Clone(); l := Line{text: ref a}; m := mut l; m.text = ref b; a = \"c\".Clone(); print(l.text) }", []string{"a lent, a changed"}},
	// What is stored through a mut borrow is held by what it borrows.
	{"func f() { l := Line{text: \"z\"}; m := mut l; { s := \"a\".Clone(); m.text = ref s }; print(l.text) }", []string{"s lent, s dropped"}},
	{"func f() { l := Line{text: \"z\"}; { s := \"a\".Clone(); c := Cursor{text: ref s, at: mut l}; c.mark() }; print(l.text) }", []string{"s lent, s dropped"}},
	// A chain, and a tree, of mut borrows of one type.
	{"func f(s ref string) { a := Link{label: s, next: None}; b := Link{label: s, next: Some(mut a)}; c := Link{label: s, next: Some(mut b)}; d := Link{label: s, next: Some(mut c)}; print(d.label) }", nil},
	{"func f(s ref string) { a := Link{label: s, next: None}; b := Link{label: s, next: Some(mut a)}; c := Link{label: s, next: Some(mut a)}; print(b.label, c.label) }", []string{"a lent, a lent mut"}},
	// A value that borrows its own data is neither moved nor changed there while the borrow is used.
	{"func f(a ref string) { v := Own{r: a, own: \"b\".Clone()}; v.r = ref v.own; print(v.r) }", nil},
	{"func f(a ref string) { v := Own{r: a, own: \"b\".Clone()}; v.r = ref v.own; v.own = \"c\".Clone(); print(v.r) }", []string{"v.own lent, v.own changed"}},
	{"func f(v Own) Own { v.r = ref v.own; return v }", []string{"v.own lent, v moved", "v.own lent, v dropped"}},
	{"struct Closer impl Drop { r ref string; own string }\nfunc (c mut Closer) Drop() {}\nfunc f(a ref string) { v := Closer{r: a, own: \"b\".Clone()}; v.r = ref v.own; print(v.r) }", []string{"v.own lent, v dropped"}},
	{"func (v mut Own) point() { v.r = ref v.own }", []string{"what v borrows is given to v"}},
	// The storage of a value made in a statement ends with it.
	{"func f(c bool) ref int { return ref (if c { 1 } else { 2 }) }", []string{"... lent, ... dropped"}},
	{"func f(x int?) int { r := ref (x ?? -1); return 0 }", nil},
	{"func f() ref string { return \"a\" }", nil}, // data of the program
	// A loop holds what it ranges over, and gives each pass an item of it.
	{"func f(xs mut []string) { for _, x := range xs { xs.Clear(); print(x) } }", []string{"xs.* lent, xs.* lent mut"}},
	{"func f() { b := Items{xs: []string{\"x\"}}; z := \"z\"; last := ref z; for _, s := range b.Iter() { last = s }; b.xs.Push(\"y\".Clone()); print(last) }", []string{"b lent, b.xs lent mut"}},
	{"func f() { b := Items{xs: []string{\"x\"}}; for _, s := range b.Iter() { print(s) }; b.xs.Push(\"y\".Clone()) }", nil},
	// A part a later part changes is what it was, however often its variable is read.
	{"func f() { a := \"a\".Clone(); b := \"b\".Clone(); r := ref a; p := (r, if true { r = ref b; a = \"q\".Clone(); r } else { r }); print(p) }", []string{"a lent, a changed"}},
	{"func f() { a := \"a\".Clone(); b := \"b\".Clone(); r := ref a; p := Pair{first: r, second: if true { r = ref b; a = \"q\".Clone(); r } else { r }}; print(p.first) }", []string{"a lent, a changed"}},
	// A map's key is lent as a key, whatever the type of the value beside it.
	{"func f(m mut map[string]string) { for k, v := range m { *v = k.Clone() } }", nil},
	{"func f(m mut map[int]int) { for k, v := range m { *v += 1; print(k) } }", nil},
	{"func f(m mut map[string]string) { z := \"z\"; r := ref z; for k, v := range m { r = k }; m.Insert(\"c\", \"d\"); print(r) }", []string{"m.* lent, m.* lent mut"}},
	// A closure holds what it captures while it may run.
	{"func f() { xs := []int{1}; g := func() { xs.Push(1) }; r := ref xs; g(); print(r) }", []string{"xs lent, xs read"}},
	// A borrow of one parameter is given to no other.
	{"func f(c mut Line, s ref string) { c.text = s }", []string{"what s borrows is given to c"}},
	{"func f(v mut Both<ref string, mut Line>) { v.b.text = v.a }", []string{"what v borrows is given to v"}},
	// The value read stays what it was when its place is given another in the same statement.
	{"func f() { a := \"a\".Clone(); b := \"b\".Clone(); r := ref a; s := ref b; r, s = s, r; a = \"c\".Clone(); print(s) }", []string{"a lent, a changed"}},
	// The error ? passes on in a variant that wraps it is held by what it borrows, as one passed on as it is.
	{"enum Bad { First(ref string); Other }\nfunc fail(w ref string) Result<int, ref string> { return Err(w) }\nfunc f() Result<int, Bad> { w := \"w\".Clone(); n := fail(ref w)?; return Ok(n) }", []string{"w lent, w dropped"}},
	{"enum Bad { First(ref string); Other }\nfunc fail(w ref string) Result<int, ref string> { return Err(w) }\nfunc f(w ref string) Result<int, Bad> { n := fail(w)?; return Ok(n) }", nil},
}

// TestRegionForm checks what the pass refuses of the programs of one
// body.
func TestRegionForm(t *testing.T) { runRegionTests(t, regionFormTests) }

// regionText names what a region of the caller's is of.
func regionText(p *regionPass, g region) string {
	if i := p.namedBy(g); i >= 0 {
		return p.form.Vars[i].name
	}

	return "the result"
}

// TestRegionBorrows checks the borrows of programs whose temporaries,
// patterns and calls the pass has rules for.
func TestRegionBorrows(t *testing.T) {
	const decls = "struct Lens { text ref string }\nfunc take(s string) int { return 0 }\nfunc give(s string) string { return s }\nfunc grown(xs mut []int) ref []int { return xs }\nfunc idx(s ref string) int { return 0 }\n" +
		"func pick<T>(n int, m ref map[string]T) (ref T)? { return None }\nenum E { A(items []int); B }\nfunc mk() E { return A([]int{1}) }\n" +
		"struct W { xs []int }\nfunc mkw() W { return W{xs: []int{1}} }\nfunc (w ref W) Items() ref []int { return ref w.xs }\n" +
		"struct B2 { xs []string }\nfunc (b ref B2) First() (ref string)? { return None }\nfunc mkb() B2 { return B2{xs: []string{\"a\"}} }\n" +
		"struct Two { a string; src ref string }\nstruct B3 { n int }\nfunc (b B3) Pick(s ref string) (ref string)? { return Some(s) }\nfunc mkb3() B3 { return B3{n: 1} }\n"
	tests := []struct {
		src  string
		want []string
	}{
		{"func f() { s := \"a\"; a := ref s; { t := \"b\".Clone(); a = ref t; a = a }; print(a) }", []string{"cannot keep a borrow of t in a: t is dropped at the end of its block"}},
		{"func f(s string) { var _, x = Lens{text: ref s}, take(s); print(x) }", nil},
		{"func f(m mut map[string]int) { v := m.Get(\"a\"); m.Insert(\"b\", 1); print(v) }", []string{"cannot borrow m as mut: m is borrowed as ref by v"}},
		{"func f(s string) { xs := []int{0}; xs[idx(ref s)] = take(s); print(xs) }", nil},
		{"func f(s string) { var r, x = ref s, give(s); print(read(r), x) }", []string{"cannot move s: s is borrowed at"}},
		{"func f(xs []int) { var r, q ref []int = xs, grown(mut xs); print(r, q) }", []string{"cannot borrow xs as mut: xs is borrowed as ref at"}},
		{"func f() { m := map[string]string{}; if v := pick(0, ref m) { m.Remove(\"a\"); print(v) } }", []string{"cannot borrow m as mut: m is borrowed as ref by v"}},
		{"func f() int { z := []int{7}; r := ref z[0]; match ref mk() { A(items) => { r = ref items[0] }, _ => {} }; return *r }", []string{"cannot keep a borrow of mk() in r: mk() is dropped at the end of the statement that begins at"}},
		{"func f() int { z := 7; r := ref z; for _, x := range mkw().Items() { r = x }; return *r }", []string{"cannot keep a borrow of mkw() in r: mkw() is dropped at the end of the statement that begins at"}},
		{"func f() { z := \"z\"; r := ref z; if match mkb().First() { Some(v) => { r = v; true }, None => false } { print(r) } }", []string{"cannot keep a borrow of mkb() in r: mkb() is dropped after the condition that begins at"}},
		{"func f() { g := func(h mut Two) { h.src = ref h.a }; _ = g }", []string{"cannot store a borrow of h.a in h: h is the caller's"}},
		{"func f(t string) { g := func(s ref string) ref string { return s }; r := g(ref t); stow(t); print(r) }", []string{"cannot move t: t is borrowed by r"}},
		{"func f() int { outer := func() int { t := \"b\".Clone(); k := func() int { return len(t) }; inner := func() func() int { return k }; return inner()() }; return outer() }", []string{"closure k captures t by borrow and cannot be returned"}},
		{"func f(c bool, s string) { if c { return } else { return }; r := ref s; stow(s); print(r) }", nil},
		{"func f() { xs := []int{1, 2, 3}; print(xs[0:1], grow(mut xs)) }", []string{"cannot borrow xs as mut: xs is borrowed as ref at"}},
		{"func f(n int, s string) { r := ref s; for i := 0; i < 2; i += 1 { match n { 1 => print(1), _ => print(2) }; print(r); stow(s) } }", []string{"s moved in a previous iteration of the loop", "cannot move s: s is borrowed by r at 31:27, used in the next pass of the loop at"}},
		{"func f(s string) (ref string)? { if v := mkb3().Pick(ref s) { return Some(v) }; return None }", []string{"cannot return a borrow of local s"}}, // s is taken by value: it dies when f returns
		{"func f(s ref string) (ref string)? { if v := mkb3().Pick(s) { return Some(v) }; return None }", nil},
		// A binding through a borrow reads the borrow stored in the part, of the part's own type, or borrows the part, of a borrow of it.
		{"func f() string { var stow ref string = \"z\"; for _, x := range give(\"a,b\").Split(\",\") { stow = x }; return stow.Clone() }", []string{"cannot keep a borrow of give(...) in stow: give(...) is dropped at the end of the statement"}},
		{"func f(p ref string) ref string { for _, x := range p.Split(\",\") { return x }; return p }", nil},
		{"func f(p ref string) ref string { parts := p.Split(\",\"); for _, x := range ref parts { return *x }; return p }", nil},
		{"func f(p ref string) ref string { o := Some(p); r := ref o; return match r { Some(x) => x, None => p } }", nil},
		{"func f(p ref string) ref string { o := Some(p); return match ref o { Some(x) => x, None => p } }", nil},
		{"func f(p ref string) ref string { t := (p, 1); r := ref t; a, b := *r; return a }", nil},
		// A borrow a call takes holds what its place holds, which a later argument may not change.
		{"struct Row2 { name string }\nstruct L2 { r ref Row2; n int }\nfunc change(r mut Row2) int { r.name = \"z\".Clone(); return 0 }\nfunc show(r ref Row2, n int) { print(r.name) }\nfunc f() { row := Row2{name: \"a\".Clone()}; l := L2{r: ref row, n: 1}; show(l.r, change(mut row)) }", []string{"cannot borrow row as mut: row is borrowed as ref"}},
		{"func f() string { var stow ref string = \"z\"; var other ref string = \"z\"; { s := \"m\".Clone(); x := ref s; stow, other = *x, \"q\" }; return stow.Clone() + other.Clone() }", []string{"cannot keep a borrow of s in stow: s is dropped at the end of its block"}},
		{"func f<T>(s string) T? { return match T { struct => Some(T{ for f := range fields(T) { [f]: match f.type { string => s, _ => f.default ?? return None } } }), _ => None } }", []string{"s moved in a previous iteration of the loop"}},
		{"func f<T>(v mut T, w T) { match T { enum => match v { for c := range variants(T) => { *v = w } }, _ => {} } }", []string{"cannot assign to *v: v is borrowed by the arm written for each variant"}},
		{"func f<T>(s string) T? { return match T { struct => Some(T{ for f := range fields(T) { [f]: match f.type { func() int => func() int { return len(s) }, _ => f.default ?? return None } } }), _ => None } }", []string{"closure captures s by borrow and cannot be stored", "a closure that borrows cannot be chosen by if or match"}},
	}
	for _, tt := range tests {
		got := checkErrors(t, prelude+decls+tt.src)
		if len(got) != len(tt.want) {
			t.Errorf("%s:\n  got %d errors %q\n  want %d %q", tt.src, len(got), got, len(tt.want), tt.want)
			continue
		}

		for i := range got {
			if !strings.Contains(got[i], tt.want[i]) {
				t.Errorf("%s:\n  got %q\n  want it to contain %q", tt.src, got[i], tt.want[i])
			}
		}
	}
}

// text names a place by its path, for a test.
func (p *regionPass) text(place regionPlace) string {
	switch n := place.node - len(p.form.Vars); {
	case n < 0:
		return joinPath(p.form.Vars[place.node].name, place.path)
	case n < len(p.form.Temps):
		return joinPath(exprText(p.form.Temps[n].Expr), place.path)
	}

	return "a deferred call"
}

// TestOnceBorrowed holds which borrows of a borrow a temporary is read as
// one: a ref of either and a mut of a mut are one borrow of the target,
// and a mut of a ref is the place the ref is kept in.
func TestOnceBorrowed(t *testing.T) {
	text := Typ[String]
	view, change := NewRef(text, false), NewRef(text, true)
	tests := []struct{ typ, want Type }{
		{&Ref{view, false}, view},
		{&Ref{change, false}, view},
		{&Ref{change, true}, change},
		{&Ref{view, true}, &Ref{view, true}},
		{&Ref{&Ref{change, true}, true}, change},
		{view, view},
		{text, text},
	}
	for _, tt := range tests {
		if got := onceBorrowed(tt.typ); !Identical(got, tt.want) {
			t.Errorf("onceBorrowed(%s) = %s, want %s", tt.typ, got, tt.want)
		}
	}
}
