// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package parser

import (
	"errors"
	"testing"

	"github.com/snello-lang/snello/compiler/fix"
	"github.com/snello-lang/snello/compiler/scanner"
)

// TestTell checks what is said about lines with a known mistake: the
// headline, the place it is shown at, and the line with the fix applied. A
// line with another mistake gets no detail.
func TestTell(t *testing.T) {
	for _, tt := range []struct{ line, head, at, want string }{
		{"while x > 0 { x -= 1 }", "there is no while: every loop is a for", "while", "for x > 0 { x -= 1 }"},
		{"loop { x -= 1; y() }", "", "", ""}, // a literal of a type named loop, which the checker refuses
		{"let x = 3", "there is no let: a variable is made with :=", "let", "x := 3"},
		{"let mut x = 3", "there is no let: a variable is made with :=", "let", "x := 3"},
		{"let x: int = 3", "there is no let: a variable is made with :=", "let", ""},
		{"throw x", "there is no throw: a failure is a value, returned", "throw", ""},
		{"for x in xs { y(x) }", "a for goes over the values of something with := range", "in", "for x := range xs { y(x) }"},
		{"y := x > 1 ? 1 : 2", "? does not choose between two values: if does", "?", "y := if x > 1 { 1 } else { 2 }"},
		{"f(a, x > 1 ? g(1, 2) : 2, b)", "? does not choose between two values: if does", "?", "f(a, if x > 1 { g(1, 2) } else { 2 }, b)"},
		{"if a and b { y() }", "two conditions are joined with &&", "and", "if a && b { y() }"},
		{"if a or b { y() }", "two conditions are joined with ||", "or", "if a || b { y() }"},
		{"y(f(1)", "this ( is not closed", "(", "y(f(1))"},
		{"y(xs[1)", "this [ is not closed", "[", "y(xs[1])"},
		{"x := 1 y := 2", "", "", ""},
		{"if a { y() } elif b { y() }", "", "", ""}, // elif is not the line's first word
		{"} elif x { y() }", "another condition is written else if", "elif", "} else if x { y() }"},
		{"x := )", "", "", ""},
	} {
		src := "package p\n\nfunc f() {\n\t" + tt.line + "\n}\n"
		_, _, err := ParseFile("p.snello", []byte(src))
		var list scanner.ErrorList
		if !errors.As(err, &list) {
			if tt.head != "" {
				t.Errorf("%s: %v, want a list of errors", tt.line, err)
			}

			continue
		}

		d := list[0].Detail
		if d == nil || tt.head == "" {
			if d != nil || tt.head != "" {
				t.Errorf("%s: %+v, want %q", tt.line, d, tt.head)
			}

			continue
		}

		at := list[0].Pos
		if d.At != nil {
			at = *d.At
		}

		if d.Head != tt.head || len(src) < at.Offset+len(tt.at) || src[at.Offset:at.Offset+len(tt.at)] != tt.at {
			t.Errorf("%s: %q at %v, want %q at %q", tt.line, d.Head, at, tt.head, tt.at)
		}

		got := ""
		if len(d.Fixes) > 0 {
			if out, _, ok := fix.Apply([]byte(src), "p.snello", d.Fixes[0].Edits); ok {
				got = string(out[len("package p\n\nfunc f() {\n\t") : len(out)-len("\n}\n")])
			}
		}

		if got != tt.want {
			t.Errorf("%s: corrected to %q, want %q", tt.line, got, tt.want)
		}
	}
}

// TestTellSignature corrects the colons and the arrow of a declaration,
// spaced or not, and leaves the colon of a type parameter's bound.
func TestTellSignature(t *testing.T) {
	for src, want := range map[string]string{
		"func add(a: int, b: int) int { return a }":      "func add(a int, b int) int { return a }",
		"func add(a:int, b:int) int { return a }":        "func add(a int, b int) int { return a }",
		"func add(a: int) -> int { return a }":           "func add(a int) int { return a }",
		"func add(a int) -> int { return a }":            "func add(a int) int { return a }",
		"func most<T: Ord>(a: T, b: T) T { return a }":   "func most<T: Ord>(a T, b T) T { return a }",
		"func (p: ref Point) X(a: int) int { return a }": "func (p ref Point) X(a int) int { return a }",
	} {
		_, _, err := ParseFile("p.snello", []byte("package p\n\n"+src+"\n"))
		var list scanner.ErrorList
		if !errors.As(err, &list) || list[0].Detail == nil || len(list[0].Detail.Fixes) == 0 {
			t.Errorf("%s: %v, want an error with a fix", src, err)
			continue
		}

		out, _, ok := fix.Apply([]byte("package p\n\n"+src+"\n"), "p.snello", list[0].Detail.Fixes[0].Edits)
		if !ok || string(out) != "package p\n\n"+want+"\n" {
			t.Errorf("%s: %t, %q, want %q", src, ok, out, want)
		}
	}
}
