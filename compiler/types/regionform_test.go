// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"fmt"
	"os"
	"regexp"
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
func keep(s string) {}
func guarded(m ref sync.Mutex<int>) {}
`

// regionDeclBodies is how many bodies regionDecls holds.
const regionDeclBodies = 6

// accessWords says what each access does, for a test.
var accessWords = [...]string{accessRead: "read", accessLent: "lent mut", accessWrite: "changed", accessMove: "moved", accessDrop: "dropped"}

// besideSource is the program checkErrors checks, for TestMain to write
// beside a difference.
var besideSource []byte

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
	saved := besideRegions
	besideRegions = func(c *Checker, _ *Form, _ []string, p *regionPass) {
		if c.file.Name() != "test.snello" {
			return
		}

		bodies++
		for _, f := range p.faults {
			said := f.why
			if f.loan >= 0 {
				said = p.text(p.loans[f.loan].place) + " lent, " + p.text(f.access.place) + " " + accessWords[f.access.kind]
			}

			if !slices.Contains(got, said) {
				got = append(got, said)
			}
		}
	}
	defer func() { besideRegions = saved }()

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
	{"func f() { s := \"a\".Clone(); r := ref s; keep(s); print(r) }", []string{"s lent, s moved"}},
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
	// A deferred call reaches what it borrows where the function returns.
	{"func f(r mut Items) ref string { defer r.clear(); return ref r.xs[0] }", []string{"r.*.xs.[] lent, r.* lent mut"}},
	{"func f(r mut Items) ref string { defer func() { r.clear() }(); return ref r.xs[0] }", []string{"r.*.xs.[] lent, r lent mut"}},
	{"func f(r mut Items) int { defer r.clear(); return len(r.xs) }", nil},
	{"func f(r mut Items, c bool) ref string { if c { return ref r.xs[0] }; defer r.clear(); return \"a\" }", nil}, // no path from the first return reaches the defer
	{"func f() { s := \"a\".Clone(); defer func() { print(s) }(); keep(s) }", []string{"s lent, s moved"}},
	{"func f() { n := Node{value: \"a\"}; defer func() { print(n.n) }(); n.n = 2 }", nil},
	{"func f() { defer print(Node{value: \"a\".Clone()}.value) }", []string{"Node{...}.value lent, Node{...} dropped"}},
	// A closure holds what it captures while it may run.
	{"func f() { xs := []int{1}; g := func() { xs.Push(1) }; r := ref xs; g(); print(r) }", []string{"xs lent, xs read"}},
	// A borrow of one parameter is given to no other.
	{"func f(c mut Line, s ref string) { c.text = s }", []string{"what s borrows is given to c"}},
	{"func f(v mut Both<ref string, mut Line>) { v.b.text = v.a }", []string{"what v borrows is given to v"}},
	// The value read stays what it was when its place is given another in the same statement.
	{"func f() { a := \"a\".Clone(); b := \"b\".Clone(); r := ref a; s := ref b; r, s = s, r; a = \"c\".Clone(); print(s) }", []string{"a lent, a changed"}},
}

// TestRegionForm checks what the pass refuses of the programs of one
// body.
func TestRegionForm(t *testing.T) { runRegionTests(t, regionFormTests) }

// TestMain runs every test of the package with the pass over regions
// beside the one in use, when REGIONS names a file, and writes to it
// each body the two decide differently: each program the tests hold is
// then compared, whatever it is there for.
func TestMain(m *testing.M) {
	path := os.Getenv("REGIONS")
	if path == "" {
		os.Exit(m.Run())
	}

	out, err := os.Create(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	bodies := 0
	ruled := regexp.MustCompile(`through a ref|is a package variable|closure.* cannot be |closure that borrows|a deferred call (borrows only|cannot call)|borrows its receiver .* cannot be|cannot give .* a mut borrow reached`) // the rules no region decides
	besideRegions = func(c *Checker, f *Form, refused []string, regions *regionPass) {
		bodies++
		var rules, ours []string
		refused = slices.DeleteFunc(refused, func(message string) bool {
			if ruled.MatchString(message) {
				rules = append(rules, message)
				return true
			}

			return false
		})
		decided := slices.DeleteFunc(slices.Clone(regions.faults), func(f regionFault) bool {
			if f.rule && ruled.MatchString(f.why) {
				ours = append(ours, c.file.Position(f.pos).String()+": "+f.why)
				return true
			}

			return false
		})
		slices.Sort(rules)
		slices.Sort(ours)
		sameRules := slices.Equal(slices.Compact(rules), slices.Compact(ours))
		if sameRules && (len(refused) > 0) == (len(decided) > 0) {
			return
		}

		src := ""
		if text := besideSource; text != nil && strings.HasPrefix(c.file.Name(), "test.snello") {
			src = "\n    " + strings.ReplaceAll(string(text), "\n", "\n    ")
		}

		where := "?"
		if len(f.Instrs) > 0 {
			where = c.file.Position(f.Instrs[0].Pos).String()
		}

		if !sameRules {
			fmt.Fprintf(out, "RULES %s: %q\n    ours %q%s\n", where, rules, ours, src)
		}

		if (len(refused) > 0) == (len(decided) > 0) {
			return
		}

		if len(refused) > 0 {
			fmt.Fprintf(out, "ACCEPTS %s: %s\n", where, refused[0]+src)
			return
		}

		fault := decided[0]
		why := fault.why
		if fault.loan >= 0 {
			loan := regions.loans[fault.loan]
			why = fmt.Sprintf("access %d of %s collides with the loan of %s (mut %v) made at %s", fault.access.kind, regions.text(fault.access.place), regions.text(loan.place), loan.mut, c.file.Position(loan.pos))
		}

		fmt.Fprintf(out, "REFUSES %s: %s\n", c.file.Position(fault.pos), why+src)
	}
	code := m.Run()
	fmt.Fprintf(out, "BODIES %d\n", bodies)
	out.Close()
	os.Exit(code)
}
