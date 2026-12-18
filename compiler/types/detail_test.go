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
			"s cannot change while xs borrows it", "changed here, xs borrows s here, still used here", "use xs for the last time before s is changed"},
		{"func f() { xs := []int{1}; r := ref xs[0]; xs.Push(2); print(*r) }", "xs cannot change while r borrows it", "may move every element to a larger place, r borrows xs here, still used here", "use r for the last time before xs is changed"},
		{"func f() { xs := []ref string{}; { s := \"a\".Clone(); xs.Push(ref s) }; print(len(xs)) }",
			"s is dropped before xs, which borrows it", "borrowed here, s is dropped here, still used here", "declare s where it lives as long as what borrows it"},
		{"func eat(s string) {}\nfunc f() { s := \"a\".Clone(); eat(s); print(s) }", "s is used after it was moved into eat", "used here, moved here, since a string is not copied, eat asks for the string itself, not a borrow", "use s before it is moved, or make another"},
		{"struct N { v string }\nfunc eat(n N) {}\nfunc f() { n := N{v: \"a\".Clone()}; eat(n); eat(n) }", "n is used after it was moved into eat", "used here, moved here, since an N is not copied, eat asks for the N itself, not a borrow", "use n before it is moved, or make another"},
		{"func add(xs mut []ref string, s ref string) { xs.Push(s) }", "add keeps s after it returns, and its signature does not say so", "kept here, lent for the call alone", "write keep s ref string"},
		{"struct S { s string }\nfunc (x ref S) f(a ref string) ref string { return a }", "the result borrows a, and the signature does not say so", "returned here, lent for the call alone", "write keep a ref string"},
		{"func f(a ref string, b ref string) ref string { return a }", "f returns a borrow, and does not say whether of a or b", ", lent here, lent here", "mark each it may return with keep, as in keep a ref string"},
		{"func f() { count := 1; print(coutn); print(count) }", "coutn is not defined here", "", "did you mean count?"},
		{"struct W impl Add { s []ref string }\nfunc (v W) Add(keep o W) W { return o }", "W.Add keeps o, and Add.Add does not say so", "kept here", "store a clone, or write keep in the trait as well where it is yours"}, // the language's own trait has no place to show
		{"func f() { xs := []int{1}; t := spawn func() int { ys := xs; return len(ys) }(); print(len(xs)); print(t.Join().IsOk()) }", "xs is used after it was moved into a task", "used here, moved here, since the task uses it", "use xs before the task takes it, or give the task a value of its own"},
		{"func longer(keep a, b ref string) ref string { return a }\nfunc same<T>(f func(T, T) T) func(T, T) T { return f }\nfunc f() { g := same<ref string>(longer); print(len(g(\"a\", \"b\"))) }",
			"longer keeps b after the call, and same keeps it after the call", "passed here, kept here: returned", "write keep in the function type same takes"},
		{"func f() { print(zzz) }", "zzz is not defined here", "", ""},
		{"struct V {\n r ref []int\n own []int\n}\nfunc f() { a := []int{7}; v := V{r: ref a, own: []int{1}}; v.r = ref v.own; v.own = []int{2}; print(len(v.r)) }",
			"v.own cannot be changed: v holds a borrow of it", "changed here, v borrows v.own here, still used here", "keep an index instead, or keep the borrow in a value of its own beside v"},
		{"struct I {\n xs []int\n n int\n}\nstruct V {\n r ref I\n own I\n}\nfunc f() { a := I{xs: []int{7}, n: 1}; v := V{r: ref a, own: I{xs: []int{1}, n: 1}}; v.r = ref v.own; v.own.n = 2; print(v.r.n) }",
			"v.own.n cannot be changed: v holds a borrow of v.own", "changed here, v borrows v.own here, still used here", "keep an index instead, or keep the borrow in a value of its own beside v"},
		{"struct V {\n r ref []int\n own []int\n}\nfunc f() { a := []int{7}; v := V{r: ref a, own: []int{1}}; v.r = ref v.own; w := v; print(len(w.r)) }",
			"v cannot be moved: it holds a borrow of itself", "moved here, v borrows v.own here", "lend v where it is needed, and leave it in place"}, // the move is the use: it is marked once
	} {
		list := detailsOf(t, "package p\n"+tt.src)
		if len(list) != 1 {
			t.Errorf("%s: %d errors, want one: %v", tt.src, len(list), list)
			continue
		}

		told := explain.Tell(list[0])
		head, fix := told.Head, told.Advice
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

// TestBorrowForValue checks the fixes offered where a borrow is given and
// the value itself is required, before any is proved. Written ref x or mut
// x, in parentheses or not, the borrow is replaced whole: by the value,
// which is marked as a move, or by a clone. Returned, the result may be
// made a borrow of the same kind instead. A variable that holds a borrow
// has no value to give, and is borrowed again or cloned.
func TestBorrowForValue(t *testing.T) {
	const moves = " (moves)"
	for _, tt := range []struct{ src, want string }{
		{"func take(s string) {}\nfunc f() { s := \"a\".Clone(); take(ref s) }", "give it the value itself (moves): s; copy it: s.Clone()"},
		{"func take(s string) {}\nfunc f() { s := \"a\".Clone(); take(mut s) }", "give it the value itself (moves): s; copy it: s.Clone()"},
		{"func take(s string) {}\nfunc f() { s := \"a\".Clone(); take((ref s)) }", "give it the value itself (moves): s; copy it: s.Clone()"},
		{"struct N { v string }\nfunc take(s string) {}\nfunc f() { n := N{v: \"a\".Clone()}; take(ref n.v) }", "give it the value itself (moves): n.v; copy it: n.v.Clone()"},
		{"func f() { s := \"a\".Clone(); var t string = ref s; print(t) }", "give it the value itself (moves): s; copy it: s.Clone()"},
		{"struct N { v string }\nfunc f(n ref N) string { return ref n.v }", "give the caller the value itself (moves): n.v; lend it to the caller: ref string; give the caller a copy: n.v.Clone()"},
		{"struct N { v string }\nfunc f(n mut N) string { return mut n.v }", "give the caller the value itself (moves): n.v; lend it to the caller: mut string; give the caller a copy: n.v.Clone()"},
		{"func take(s string) {}\nfunc f(r ref string) { take(r) }", "borrow it: ref r; copy it: r.Clone()"},
	} {
		list := detailsOf(t, "package p\n"+tt.src)
		if len(list) != 1 || list[0].Detail == nil {
			t.Errorf("%s: want one error with a detail: %v", tt.src, list)
			continue
		}

		var fixes []string
		for _, f := range list[0].Detail.Fixes {
			said := f.Say
			if f.Moves {
				said += moves
			}

			var written []string
			for _, e := range f.Edits {
				written = append(written, e.New)
			}

			fixes = append(fixes, said+": "+strings.Join(written, ", "))
		}

		if got := strings.Join(fixes, "; "); got != tt.want {
			t.Errorf("%s:\n  got  %q\n  want %q", tt.src, got, tt.want)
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
