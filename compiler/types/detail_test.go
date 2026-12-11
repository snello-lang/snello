// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/explain"
	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/scanner"
)

// TestDetails checks what a person is told of a refusal beside its
// message: the sentence, what each place is, in the order they are named,
// and what to write.
func TestDetails(t *testing.T) {
	for _, tt := range []struct{ src, head, marks, fix string }{
		{"func f() { xs := []ref string{}; s := \"a\".Clone(); xs.Push(ref s); s = \"b\".Clone(); print(len(xs)) }",
			"cannot assign to s: s is borrowed by xs", "changed here, borrowed here, still used here", ""},
		{"func f() { xs := []int{1}; r := ref xs[0]; xs.Push(2); print(*r) }", "cannot borrow xs as mut: xs is borrowed as ref by r", "lent mut here, borrowed here, still used here", ""},
		{"func f() { xs := []ref string{}; { s := \"a\".Clone(); xs.Push(ref s) }; print(len(xs)) }",
			"cannot keep a borrow of s in xs: s is dropped first", "borrowed here, s is dropped here, still used here", "declare s where it lives as long as what borrows it"},
		{"func eat(s string) {}\nfunc f() { s := \"a\".Clone(); eat(s); print(s) }", "use of moved value s", "used here, moved here", "clone it where it moves, s.Clone(), or lend it there with ref"},
		{"struct N { v string }\nfunc eat(n N) {}\nfunc f() { n := N{v: \"a\".Clone()}; eat(n); eat(n) }", "use of moved value n", "used here, moved here", "lend it where it moves, with ref"},
		{"func add(xs mut []ref string, s ref string) { xs.Push(s) }", "s is kept after the call, and the signature does not say so", "kept here, lent here", "write keep s ref string"},
		{"struct S { s string }\nfunc (x ref S) f(a ref string) ref string { return a }", "the result borrows a, and the signature does not say so", "returned here, lent here", "write keep a ref string"},
		{"func f(a ref string, b ref string) ref string { return a }", "f returns a borrow, and does not say whether of a or b", ", lent here, lent here", "mark each it may return with keep, as in keep a ref string"},
		{"func f() { count := 1; print(coutn); print(count) }", "undefined: coutn", "", "did you mean count?"},
		{"struct W impl Add { s []ref string }\nfunc (v W) Add(keep o W) W { return o }", "W.Add keeps o, and Add.Add does not say so", "kept here", "store a clone, or write keep in the trait as well where it is yours"}, // the language's own trait has no place to show
		{"func f() { xs := []int{1}; t := spawn func() int { ys := xs; return len(ys) }(); print(len(xs)); print(t.Join().IsOk()) }", "use of moved value xs", "used here, moved here", "clone it into a variable before the closure, and use that inside"},
		{"func longer(keep a, b ref string) ref string { return a }\nfunc same<T>(f func(T, T) T) func(T, T) T { return f }\nfunc f() { g := same<ref string>(longer); print(len(g(\"a\", \"b\"))) }",
			"longer keeps b after the call, and same keeps it after the call", "passed here, kept here: returned", "write keep in the function type same takes"},
		{"func f() { print(zzz) }", "undefined: zzz", "", ""},
	} {
		list := detailsOf(t, "package p\n"+tt.src)
		if len(list) != 1 {
			t.Errorf("%s: %d errors, want one: %v", tt.src, len(list), list)
			continue
		}

		head, fix := explain.Say(list[0])
		var marks []string
		if d := list[0].Detail; d != nil && (d.Label != "" || len(d.Marks) > 0) {
			marks = append(marks, d.Label)
			for _, m := range d.Marks {
				marks = append(marks, m.Text)
			}
		}

		if got := strings.Join(marks, ", "); head != tt.head || got != tt.marks || fix != tt.fix {
			t.Errorf("%s:\n  got  %q, %q, %q\n  want %q, %q, %q", tt.src, head, got, fix, tt.head, tt.marks, tt.fix)
		}
	}
}

// TestNearest finds the name that was meant: letters changed, left out,
// added or exchanged, one for each three the name has and one more, and
// none for a name that is like no other.
func TestNearest(t *testing.T) {
	names := []string{"count", "Println", "x", "y", "words"}
	for name, want := range map[string]string{"coutn": "count", "cont": "count", "Printn": "Println", "println": "Println", "word": "words", "z": "", "total": "", "count": ""} {
		if got := nearest(name, names); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

// detailsOf returns the errors of a program as they are recorded.
func detailsOf(t *testing.T, src string) scanner.ErrorList {
	t.Helper()
	f, file, err := parser.ParseFile("test.snello", []byte(src))
	if err != nil {
		t.Fatalf("%q: parse error: %v", src, err)
	}

	_, err = libraryConfig().Check("", file, f, nil)
	list, _ := err.(scanner.ErrorList)
	return list
}
