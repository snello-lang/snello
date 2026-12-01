// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package format

import (
	"testing"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// TestTrim takes the escapes out and the spaces at a line's end off,
// and keeps the spaces and tabs inside escaped text, a literal's and a
// comment's, the last byte of a literal before a line's end among them.
func TestTrim(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"x := 1   \n", "x := 1\n"},
		{"s := \xff\"a  \"\xff  \n", "s := \"a  \"\n"},
		{"\xff`raw  \nlines \t`\xff\n", "`raw  \nlines \t`\n"},
		{"a \xff// c \xff\n", "a // c \n"},
		{"end  ", "end"},
	} {
		if got := string(trim([]byte(c.in))); got != c.want {
			t.Errorf("trim(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestLayout aligns the cells of a run of lines in columns, leaves out a
// column every line leaves empty, and closes the columns at a form feed,
// so that the lines after it align on their own.
func TestLayout(t *testing.T) {
	in := "\ta\vint\v\v// one\n\tlonger\vstring\v\v// two\n\f\tb\vbool\n"
	want := "\ta      int    // one\n\tlonger string // two\n\n\tb bool\n"
	got, err := layout([]byte(in))
	if err != nil {
		t.Fatal(err)
	}

	if string(got) != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

// TestClamp keeps a count of line breaks within its bounds.
func TestClamp(t *testing.T) {
	for _, c := range []struct{ n, lo, hi, want int }{{0, 1, 2, 1}, {5, 1, 2, 2}, {1, 1, 2, 1}, {3, 0, 0, 0}} {
		if got := clamp(c.n, c.lo, c.hi); got != c.want {
			t.Errorf("clamp(%d, %d, %d) = %d, want %d", c.n, c.lo, c.hi, got, c.want)
		}
	}
}

// TestScanTokens reads a source's tokens with their lines, leaves out
// the semicolons a line's end puts in, appends to the list it is given,
// and finds a name or a literal by its text where the source has it.
func TestScanTokens(t *testing.T) {
	src := []byte("package p\n\n// note\nvar s = \"a b\"\nvar n = 12\n")
	tokens := scanTokens(src, make([]srcToken, 0, 1))
	want := []struct {
		kind token.Kind
		line int32
	}{
		{token.PACKAGE, 1}, {token.IDENT, 1},
		{token.VAR, 4}, {token.IDENT, 4}, {token.ASSIGN, 4}, {token.STRING, 4},
		{token.VAR, 5}, {token.IDENT, 5}, {token.ASSIGN, 5}, {token.INT, 5},
	}
	if len(tokens) != len(want) {
		t.Fatalf("%d tokens, want %d: %v", len(tokens), len(want), tokens)
	}

	for i, w := range want {
		if tokens[i].kind != w.kind || tokens[i].line != w.line {
			t.Errorf("token %d: %v on line %d, want %v on line %d", i, tokens[i].kind, tokens[i].line, w.kind, w.line)
		}
	}

	file := token.NewFileSet().AddFile("p.snello", len(src))
	p := &printer{buffers: &buffers{tokens: tokens}, file: file, source: src, base: -file.Offset(0)}
	if !p.written(tokens[5], `"a b"`) || !p.written(tokens[9], "12") || p.written(tokens[9], "13") {
		t.Error("a literal is not matched by its source text")
	}
}

// TestRelease gives a printer's buffers back emptied, holding no
// comment of the tree formatted.
func TestRelease(t *testing.T) {
	comment := &ast.Comment{Text: "// note"}
	b := &buffers{comments: []*ast.Comment{comment}}
	b.output.WriteString("text")
	release(b)
	if len(b.comments) != 0 || b.output.Len() != 0 || b.comments[:1][0] != nil {
		t.Errorf("released buffers keep %d comments, %d bytes, %v", len(b.comments), b.output.Len(), b.comments[:1][0])
	}
}
