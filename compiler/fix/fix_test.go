// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package fix

import (
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// fileName names the one file of the tests' programs.
const fileName = "p.snello"

// TestExtent finds a text that is spaced differently in the source. It
// finds nothing when a token differs, when the text starts further on, or
// when the source has a comment that the text does not.
func TestExtent(t *testing.T) {
	for _, tt := range []struct {
		src, at, text, want string
	}{
		{"x := f(a, b) + 1", "f(", "f(a, b)", "f(a, b)"},
		{"x := f( a,b ) + 1", "f(", "f(a, b)", "f( a,b )"},
		{"x := f(\n\ta,\n\tb) + 1", "f(", "f(a, b)", "f(\n\ta,\n\tb)"},
		{"func f(m Result<int, List<int>>) {}", "Result", "Result<int, List<int>>", "Result<int, List<int>>"},
		{"s := \"a // b\" + c", "\"a", "\"a // b\" + c", "\"a // b\" + c"},
		{"x := ref  xs[0]", "ref", "ref xs[0]", "ref  xs[0]"},
		{"x := f(a /* why */, b)", "f(", "f(a, b)", ""},
		{"x := f(a, c)", "f(", "f(a, b)", ""},
		{"x :=  f(a)", " f", "f(a)", ""},
		{"x := f(a", "f(", "f(a)", ""},
	} {
		from := strings.Index(tt.src, tt.at)
		got := ""
		if s, ok := Extent([]byte(tt.src), from, tt.text); ok {
			got = tt.src[s.From:s.To]
		}

		if got != tt.want {
			t.Errorf("%q in %q: %q, want %q", tt.text, tt.src, got, tt.want)
		}
	}

	if _, ok := Extent([]byte("a"), 2, "a"); ok {
		t.Error("a place past the end holds a text")
	}
}

// TestApply applies edits given in any order, applies a repeated edit
// once, and indents an added line. It checks which parts are reported as
// new. Two different edits of one place, and an edit of a text that is not
// there, are refused.
func TestApply(t *testing.T) {
	const src = "func f() {\n\ttake(xs)\n\tuse(xs)\n}\n"
	at := func(text, old, with string) scanner.Edit { return edit(src, text, old, with) }
	for _, tt := range []struct {
		name  string
		edits []scanner.Edit
		want  string
		added []string
	}{
		{"around", []scanner.Edit{at("xs)\n}", "xs", "ref xs"), at("xs)\n\tuse", "xs", "xs.Clone()")}, "func f() {\n\ttake(xs.Clone())\n\tuse(ref xs)\n}\n", []string{".Clone()", "ref "}},
		{"once", []scanner.Edit{at("take", "take", "give"), at("take", "take", "give")}, "func f() {\n\tgive(xs)\n\tuse(xs)\n}\n", []string{"give"}},
		{"a line", []scanner.Edit{at("take", "", "copied := xs.Clone()\n")}, "func f() {\n\tcopied := xs.Clone()\n\ttake(xs)\n\tuse(xs)\n}\n", []string{"copied := xs.Clone()\n\t"}},
		{"taken out", []scanner.Edit{at("take(xs)", "take(xs)", "xs")}, "func f() {\n\txs\n\tuse(xs)\n}\n", []string{"xs"}},
		{"one place twice", []scanner.Edit{at("take", "take", "give"), at("take", "take", "keep")}, "", nil},
		{"not there", []scanner.Edit{at("take", "give", "keep")}, "", nil},
	} {
		out, spans, ok := Apply([]byte(src), fileName, tt.edits)
		if ok != (tt.want != "") || string(out) != tt.want {
			t.Errorf("%s: %t, %q, want %q", tt.name, ok, out, tt.want)
			continue
		}

		var added []string
		for _, s := range spans {
			added = append(added, string(out[s.From:s.To]))
		}

		if !slices.Equal(added, tt.added) {
			t.Errorf("%s: marked %q, want %q", tt.name, added, tt.added)
		}
	}
}

// TestApplyWindows ends an added line as the lines of the file end.
func TestApplyWindows(t *testing.T) {
	const src = "func f() {\r\n\ttake(xs)\r\n}\r\n"
	out, _, ok := Apply([]byte(src), fileName, []scanner.Edit{edit(src, "take", "", "copied := xs.Clone()\n")})
	if want := "func f() {\r\n\tcopied := xs.Clone()\r\n\ttake(xs)\r\n}\r\n"; !ok || string(out) != want {
		t.Errorf("%t, %q, want %q", ok, out, want)
	}
}

// edit returns an edit of src at the first occurrence of text.
func edit(src, text, old, with string) scanner.Edit {
	offset := strings.Index(src, text)
	line := 1 + strings.Count(src[:offset], "\n")
	return scanner.Edit{Pos: token.Position{Filename: fileName, Offset: offset, Line: line, Column: offset - strings.LastIndex(src[:offset], "\n")}, Old: old, New: with}
}
