// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strings"
	"testing"
)

// regionDeferTests are the programs of deferred calls.
var regionDeferTests = []regionTest{
	// A deferred call reaches what it borrows where the function returns.
	{"func f(r mut Items) ref string { defer r.clear(); return ref r.xs[0] }", []string{"r.*.xs.[] lent, r.* lent mut"}},
	{"func f(r mut Items) ref string { defer func() { r.clear() }(); return ref r.xs[0] }", []string{"r.*.xs.[] lent, r lent mut"}},
	{"func f(r mut Items) int { defer r.clear(); return len(r.xs) }", nil},
	{"func f(r mut Items, c bool) ref string { if c { return ref r.xs[0] }; defer r.clear(); return \"a\" }", nil}, // no path from the first return reaches the defer
	{"func f() { s := \"a\".Clone(); defer func() { print(s) }(); stow(s) }", []string{"s lent, s moved"}},
	{"func f() { n := Node{value: \"a\"}; defer func() { print(n.n) }(); n.n = 2 }", nil},
	{"func f() { defer print(Node{value: \"a\".Clone()}.value) }", []string{"Node{...}.value lent, Node{...} dropped"}},
	// ... wherever the defer stands: a loop comes back to a way out written before it.
	{"func f(r mut Items) ref string { for i := 0; i < 2; i++ { if i == 0 { defer r.clear() } else { return ref r.xs[0] } }; return \"z\" }", []string{"r.*.xs.[] lent, r.* lent mut"}},
	{"func f(r mut Items) ref string { for i := 0; i < 2; i++ { if i > 0 { return ref r.xs[0] }; defer func() { r.clear() }() }; return \"z\" }", []string{"r.*.xs.[] lent, r lent mut"}},
	{"func f(r mut Items) ref string { for i := 0; i < 2; i++ { defer r.clear() }; return \"z\" }", nil},
	// It is a call like any other: what its signature says it may keep is held from the defer.
	{"func later(into mut []ref string, w ref string) { defer into.Push(w) }", []string{"what w borrows is given to into"}},
	{"func add<T>(into mut []T, w T) { into.Push(w) }\nfunc later(into mut []ref string, w ref string) { defer add(into, w) }", []string{"what w borrows is given to into"}},
	{"func add<T>(into mut []T, w T) { into.Push(w) }\nfunc later<T>(into mut []T, w T) { defer add(into, w) }\nfunc f() { words := []ref string{}; { w := \"w\".Clone(); later(mut words, ref w) }; print(len(words)) }", []string{"w lent, w dropped"}},
	{"func add(into mut []string, w string) { into.Push(w) }\nfunc f() int { xs := []string{}; defer add(mut xs, \"b\".Clone()); return len(xs) }", nil},
	{"func later(into mut []ref string) { first := into[0]; defer into.Push(first) }", nil},
	{"func later(into mut []ref string) { s := \"a\".Clone(); defer into.Push(ref s) }", []string{"s lent, s dropped"}},
	// One that prints reads a variable lent to it where it runs, so the variable may be changed before.
	{"func f() { s := \"a\".Clone(); defer print(ref s); s = \"b\".Clone() }", nil},
	{"func f() { xs := []int{1}; defer print(ref xs); xs.Push(2) }", nil},
	{"func f() { s := \"a\".Clone(); defer print(ref s); stow(s) }", []string{"s lent, s moved"}},
	// A field of such a variable is reached where the call runs, as the variable is.
	{"func f() { n := Node{value: \"a\".Clone()}; defer print(ref n.value); n.value = \"b\".Clone(); n.n = 2 }", nil},
	{"func f(r mut Items) { defer r.xs.Push(\"a\".Clone()); r.xs.Push(\"b\".Clone()); print(len(r.xs)) }", nil},
	{"func f() { n := Node{value: \"a\".Clone()}; defer print(ref n.value); stow(n.value) }", []string{"n.value lent, n.value moved"}},
	{"func f() { n := Node{value: \"a\".Clone()}; defer print(ref n.value); m := n; print(m.n) }", []string{"n.value lent, n moved"}},
	{"func f(r mut Items, o mut Items) { defer r.xs.Push(\"a\".Clone()); r = o }", []string{"r.*.xs lent, r changed"}},
	{"func f(r mut Items) ref string { defer r.xs.Clear(); return ref r.xs[0] }", []string{"r.*.xs.[] lent, r.*.xs lent mut"}},
	// The variables declared after a defer are dropped before its call runs.
	{"func f() { a := Node{value: \"a\".Clone()}; l := Line{text: ref a.value}; r := mut l; defer print(r.text); b := Node{value: \"b\".Clone()}; r.text = ref b.value }", []string{"b.value lent, b dropped"}},
	{"func f() { a := Node{value: \"a\".Clone()}; b := Node{value: \"b\".Clone()}; l := Line{text: ref a.value}; r := mut l; defer print(r.text); r.text = ref b.value }", nil},
	{"func f() { n := Node{value: \"a\".Clone()}; defer print(ref n.value); later := Node{value: \"b\".Clone()}; n.value = later.value.Clone() }", nil},
}

// TestDeferredPath holds the places a deferred call reaches where it
// runs: a variable, what a borrow variable points at, and a field of
// either, and nothing through an element, a pointer or a variant.
func TestDeferredPath(t *testing.T) {
	tests := []struct {
		path           string
		fields, behind bool
	}{
		{"", true, false},
		{"lines", true, false},
		{"log.lines", true, false},
		{"*", true, true},
		{"*.log.lines", true, true},
		{"[]", false, false},
		{"xs.[].name", false, false},
		{"*.xs.[]", false, true},
		{"box.^.name", false, false},
		{"slot.?0", false, false},
		{"*.inner.*", false, true},
	}
	for _, tt := range tests {
		if fields, behind := deferredPath(tt.path); fields != tt.fields || behind != tt.behind {
			t.Errorf("deferredPath(%q) = %v, %v, want %v, %v", tt.path, fields, behind, tt.fields, tt.behind)
		}
	}
}

// TestRegionDefer checks what the pass refuses of a deferred call.
func TestRegionDefer(t *testing.T) { runRegionTests(t, regionDeferTests) }

// TestRegionDeferredParts refuses an argument a deferred call would read
// after the defer statement drops what it borrows: a part, a view and
// what a call's result borrows of a value made here, but not the whole
// value made for the call, which the call keeps.
func TestRegionDeferredParts(t *testing.T) {
	const decls = "struct Row { name string }\nfunc row() Row { return Row{name: \"r\".Clone()} }\nfunc mk() string { return \"m\".Clone() }\n"
	tests := []struct {
		src  string
		want []string
	}{
		{"func f() { defer fmt.Println(row().name) }", []string{"after the defer statement drops row()"}},
		{"func f() { defer fmt.Println(mk()[0:1]) }", []string{"after the defer statement drops mk()"}},
		{"func f() { defer fmt.Println(mk().Trim()) }", []string{"after the defer statement drops mk()"}},
		{"func f() { defer fmt.Println(mk()) }", nil},
		{"func f() { r := row(); defer fmt.Println(r.name) }", nil},
	}
	for _, tt := range tests {
		got := checkErrors(t, prelude+decls+tt.src)
		if len(got) != len(tt.want) {
			t.Errorf("%s:\n  got %q\n  want %q", tt.src, got, tt.want)
			continue
		}

		for i := range got {
			if !strings.Contains(got[i], tt.want[i]) {
				t.Errorf("%s:\n  got %q\n  want it to contain %q", tt.src, got[i], tt.want[i])
			}
		}
	}
}

// TestRegionDeferredStores checks a store made after a defer, or in a
// later pass of its loop, into what the deferred call reaches when it
// runs.
func TestRegionDeferredStores(t *testing.T) {
	tests := []struct {
		src  string
		want string // in a message, "" for none
	}{
		// A variable the call borrows is given no other value.
		{"import \"fmt\"\nfunc f() { s := \"a\".Clone(); for i := 0; i < 2; i++ { if i == 0 { defer fmt.Println(s) } else { s = \"b\".Clone() } } }", "cannot assign to s: s is borrowed by the deferred call"},
		{"struct B { n string }\nfunc (b ref B) Show() { print(b.n) }\nfunc f() { x := B{n: \"x\".Clone()}; r := ref x; for i := 0; i < 2; i++ { if i == 0 { defer r.Show() } else { y := B{n: \"y\".Clone()}; r = ref y } } }", "cannot assign to r: r is borrowed by the deferred call"},
		{"func f() { z := \"z\"; r := ref z; for i := 0; i < 2; i++ { if i == 0 { defer func() { print(r) }() } else { y := \"y\".Clone(); r = ref y } } }", "cannot assign to r: r is borrowed by the deferred call"},
		// What is stored through a borrow it holds lasts until it runs.
		{"struct L { text ref string }\nfunc show(l mut L) { print(l.text) }\nfunc f() { z := \"z\"; l := L{text: ref z}; m := mut l; defer show(m); { s := \"a\".Clone(); m.text = ref s } }", "cannot keep a borrow of s in the deferred call"},
		{"struct L { text ref string }\nfunc f() { z := \"z\"; l := L{text: ref z}; m := mut l; defer func() { print(m.text) }(); { s := \"a\".Clone(); m.text = ref s } }", "cannot keep a borrow of s in the deferred call"},
		{"struct L { text ref string }\nfunc (l mut L) Show() { print(l.text) }\nfunc f() { z := \"z\"; l := L{text: ref z}; m := mut l; for i := 0; i < 2; i++ { if i == 0 { defer m.Show() } else { s := \"a\".Clone(); m.text = ref s } } }", "cannot keep a borrow of s in the deferred call"},
		// A value it was given a copy of is another.
		{"import \"fmt\"\nfunc f() { z := \"z\"; p := (ref z, 1); defer fmt.Println(p); { s := \"a\".Clone(); p = (ref s, 2) } }", ""},
		// The last deferred runs first.
		{"func clear(xs mut []string) { xs.Clear() }\nfunc show(s ref string) { print(s) }\nfunc f() { xs := []string{\"a\".Clone()}; r := ref xs[0]; defer show(r); defer clear(mut xs) }", "cannot borrow xs as mut: xs is borrowed as ref by the deferred call"},
	}
	for _, tt := range tests {
		got := checkErrors(t, "package p\n"+tt.src)
		switch {
		case tt.want == "" && len(got) > 0:
			t.Errorf("%s\n\trefused with %q", tt.src, got)
		case tt.want != "" && !strings.Contains(strings.Join(got, "\n"), tt.want):
			t.Errorf("%s\n\tgot  %q\n\twant %q", tt.src, got, tt.want)
		}
	}
}
