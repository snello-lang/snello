// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"
	"testing"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/parser"
)

// TestLowerCalls pins the form of calls by what the callee is and how
// the receiver and the arguments are given: a method on an owned place
// reads the receiver first and lends it after the arguments; a mut
// method the same; a variadic call gives each extra argument to the
// element type and a spread gives the slice; a variant written as a
// call makes its value, a ref field of it, and Some of an option of a
// borrow, lending an owned variable given them; a closure held in a
// variable is read before its arguments; and a temporary receiver given
// by value is the callee's, not dropped by the statement.
func TestLowerCalls(t *testing.T) {
	const decls = "struct B { n int; name string }\nenum State { Closed; Open(id int) }\nenum Held { Holder(ref string); Empty }\n" +
		"func (b ref B) Get(k int) int { return b.n }\nfunc (b mut B) Set(k int) { b.n = k }\nfunc (b B) Consume() int { return 0 }\n" +
		"func taken(s string) int { return 0 }\nfunc many(xs ...string) {}\nfunc mkb() B { return B{n: 0, name: \"b\"} }\n"
	tests := []struct{ src, want string }{
		{"func f() { n := mkb().Consume(); print(n) }", `b0:
  t0 = call()
  t1 = call(t0)
  store n <- t1
  read n
  t2 = call(n)
  leave(n)
  ->
`},
		{"func f(b B, s string) { n := b.Get(taken(s)); print(n) }", `b0:
  read b
  move s
  t0 = call(s)
  t1 = borrow ref b
  t2 = call(t1, t0)
  store n <- t2
  read n
  t3 = call(n)
  leave(n, s, b)
  ->
`},
		{"func f(s string) { b := B{n: 0, name: s}; b.Set(1) }", `b0:
  t0 = make()
  move s
  t1 = make(t0, s)
  store b <- t1
  read b
  t2 = make()
  t3 = borrow mut b
  t4 = call(t3, t2)
  leave(b, s)
  ->
`},
		{"func f(a string, ys []string) { many(a.Clone(), a); many(ys...) }", `b0:
  read a
  t0 = borrow ref a
  t1 = call(t0)
  move a
  t2 = call(t1, a)
  move ys
  t3 = call(ys)
  leave(ys, a)
  ->
`},
		{"func f(s string) { st := Open(len(s)); print(st) }", `b0:
  read s
  t0 = call(s)
  t1 = make(t0)
  store st <- t1
  read st
  t2 = call(st)
  leave(st, s)
  ->
`},
		{"func f(g func(string) int, s string) { n := g(s); print(n) }", `b0:
  read g
  move s
  t0 = call(s)
  store n <- t0
  read n
  t1 = call(n)
  leave(n, s, g)
  ->
`},
		{"func f(s string) { h := Holder(s); print(s) }", `b0:
  t0 = borrow ref s
  t1 = make(t0)
  store h <- t1
  read s
  t2 = call(s)
  leave(h, s)
  ->
`},
		{"func f(s string) { var o (ref string)? = Some(s); print(s) }", `b0:
  t0 = borrow ref s
  t1 = make(t0)
  store o <- t1
  read s
  t2 = call(s)
  leave(o, s)
  ->
`},
		// replace(mut r, v) with r a borrow stores into what r points at, the place evaluated once.
		{"func f(r mut string) { old := replace(mut r, \"z\"); print(old) }", `b0:
  t0 = borrow mut r
  t1 = make()
  t2 = call(t0, t1)
  store r.* <- t1
  store old <- t2
  read old
  t3 = call(old)
  leave(old)
  ->
`},
	}
	for _, tt := range tests {
		if got := lowered(t, "package p\n"+decls+tt.src); got != tt.want {
			t.Errorf("%s\nlowered:\n%s\nwant:\n%s", tt.src, got, tt.want)
		}
	}
}

// TestConversionTakes decides, for each conversion between a string and
// its bytes, whether it takes its variable's value: only when no path
// reads the variable after it, no loan of it is live, and the variable
// is the body's own, whole, and in no match guard.
func TestConversionTakes(t *testing.T) {
	src := prelude + `
func taken() string { out := []byte{}; out.Push('a'); return string(out) }
func takenBack() []byte { s := "a".Clone(); return []byte(s) }
func parameter(out []byte) string { return string(out) }
func readAfter() string { out := []byte{}; s := string(out); out.Push('b'); return s }
func borrowedAcross() string { out := []byte{}; view := ref out; s := string(out); print(len(view)); return s }
func nextPass() string { out := []byte{}; text := ""; for i := 0; i < 2; i++ { text = text + string(out) }; return text }
func deferred() string { out := []byte{}; defer func() { print(len(out)) }(); return string(out) }
func captured() string { out := []byte{}; again := func() int { return len(out) }; s := string(out); print(again()); return s }
func onePath(read bool) string { out := []byte{}; s := string(out); if read { print(len(out)) }; return s }
func reassigned() string { out := []byte{}; s := string(out); out = []byte{}; out.Push('c'); return s + string(out) }
func borrowed(out ref []byte) string { return string(out) }
`
	want := map[string][]bool{
		"taken":          {true},
		"takenBack":      {true},
		"parameter":      {true},
		"readAfter":      {false},
		"borrowedAcross": {false},
		"nextPass":       {false},
		"deferred":       {false},
		"captured":       {false},
		"onePath":        {false},
		"reassigned":     {true, true},
		"borrowed":       {false},
	}

	f, file, err := parser.ParseFile("test.snello", []byte(src))
	if err != nil {
		t.Fatal(err)
	}

	info := &Info{}
	if _, err := libraryConfig().Check("", file, f, info); err != nil {
		t.Fatal(err)
	}

	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || want[fd.Name.Name] == nil {
			continue
		}

		var got []bool
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 {
				return true
			}

			if bytesAndString(info.Types[call.Args[0]], info.Types[call]) || bytesAndString(pointee(info.Types[call.Args[0]]), info.Types[call]) {
				got = append(got, info.Moves[call.Args[0]])
			}

			return true
		})

		if !slices.Equal(got, want[fd.Name.Name]) {
			t.Errorf("%s: takes %v, want %v", fd.Name.Name, got, want[fd.Name.Name])
		}
	}
}
