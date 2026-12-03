// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package spec

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/types"
)

// specDir is the specification, from this package's directory.
const specDir = "../../_docs/spec"

// TestExamples holds the compiler to every example of the
// specification: it compiles, but for each line marked // ERROR "text",
// which is refused with one message holding the text, and no other line
// is refused. The examples are checked by the parser and the checker,
// the standard library found by the importer a build uses.
func TestExamples(t *testing.T) {
	blocks, err := Blocks(specDir)
	if err != nil {
		t.Fatal(err)
	}

	conf := &types.Config{Importer: importer.NewImporter(nil)}
	checked := 0
	for _, b := range blocks {
		if b.Lang != LangSnello {
			continue
		}

		if b.Marker == "" {
			t.Errorf("%s:%d: an example with no marker: write <!-- spec: program|declarations|statements|fragment --> before it", b.File, b.Line)
			continue
		}

		if b.Marker == MarkerFragment {
			continue
		}

		src, offset, ok := b.Source()
		if !ok {
			t.Errorf("%s:%d: unknown marker %q", b.File, b.Line, b.Marker)
			continue
		}

		checked++
		got := map[int][]string{}
		f, file, err := parser.ParseFile(b.File, []byte(src))
		if err == nil {
			_, err = conf.Check("", file, f, nil)
		}

		if err != nil {
			list, ok := err.(scanner.ErrorList)
			if !ok {
				t.Errorf("%s:%d: %v", b.File, b.Line, err)
				continue
			}

			for _, e := range list {
				got[e.Pos.Line] = append(got[e.Pos.Line], e.Msg)
			}
		}

		// The line of the specification a line of the example is on.
		where := func(line int) string { return fmt.Sprintf("%s:%d", b.File, b.Line+line-offset) }
		want := ErrorMarks(src)
		for line, text := range want {
			switch msgs := got[line]; {
			case len(msgs) == 0:
				t.Errorf("%s: not refused, want a message holding %q", where(line), text)
			case len(msgs) > 1:
				t.Errorf("%s: %d errors, want one: %q", where(line), len(msgs), msgs)
			case !strings.Contains(msgs[0], text):
				t.Errorf("%s: refused with %q, want a message holding %q", where(line), msgs[0], text)
			}
		}

		for line, msgs := range got {
			if _, ok := want[line]; !ok {
				t.Errorf("%s: refused with %q, which the example does not mark", where(line), msgs[0])
			}
		}
	}

	if checked == 0 {
		t.Fatal("the specification has no checked example")
	}
}

// TestGrammar holds the specification's grammar together: every name it
// uses is defined, none twice, and once Start is, every production is
// reached from it.
func TestGrammar(t *testing.T) {
	blocks, err := Blocks(specDir)
	if err != nil {
		t.Fatal(err)
	}

	productions, err := Grammar(blocks)
	if err != nil {
		t.Fatal(err)
	}

	for _, problem := range GrammarProblems(productions) {
		t.Error(problem)
	}
}

// FileBlocks finds each fenced block with its marker, a marker only on
// the line right before its fence, and refuses a block not closed.
func TestFileBlocks(t *testing.T) {
	text := "# T\n\n<!-- spec: statements -->\n```go\nx := 1\n```\n\n<!-- spec: program -->\n\nprose\n```go\ny\n```\n```ebnf\na = b .\n```\n"
	blocks, err := FileBlocks("t.md", text)
	if err != nil {
		t.Fatal(err)
	}

	got := []string{}
	for _, b := range blocks {
		got = append(got, fmt.Sprintf("%d %s %q %q", b.Line, b.Lang, b.Marker, b.Text))
	}

	want := []string{`4 go "statements" "x := 1\n"`, `11 go "" "y\n"`, `14 ebnf "" "a = b .\n"`}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}

	if _, err := FileBlocks("t.md", "```go\nx\n"); err == nil {
		t.Error("a block that is not closed was read")
	}
}

// Source puts a declarations example in the package p and a statements
// example in a function's body, and counts the lines put before it.
func TestSource(t *testing.T) {
	tests := []struct {
		marker string
		src    string
		offset int
		ok     bool
	}{
		{MarkerProgram, "x\n", 0, true},
		{MarkerDecls, "package p\n\nx\n", 2, true},
		{MarkerStatements, "package p\n\nfunc example() {\nx\n}\n", 3, true},
		{MarkerFragment, "", 0, false},
	}
	for _, tt := range tests {
		src, offset, ok := Block{Marker: tt.marker, Text: "x\n"}.Source()
		if src != tt.src || offset != tt.offset || ok != tt.ok {
			t.Errorf("%s: got %q, %d, %v; want %q, %d, %v", tt.marker, src, offset, ok, tt.src, tt.offset, tt.ok)
		}
	}
}

// ErrorMarks reads the text of each // ERROR mark by its line.
func TestErrorMarks(t *testing.T) {
	marks := ErrorMarks("a\nb // ERROR \"no b\"\nc // ERROR \"no c\"  \n")
	if len(marks) != 2 || marks[2] != "no b" || marks[3] != "no c" {
		t.Errorf("got %v", marks)
	}
}

// ParseGrammar reads names, quoted tokens, ranges and comments, and
// refuses what the notation does not have.
func TestParseGrammar(t *testing.T) {
	productions, err := ParseGrammar("a = b { \"x\" | c } [ `\"` ] .\nd = /* prose */ .\ne = \"0\" … \"9\" .\n")
	if err != nil {
		t.Fatal(err)
	}

	if len(productions) != 3 || !slices.Equal(productions[0].Uses, []string{"b", "c"}) || len(productions[1].Uses) != 0 {
		t.Errorf("got %+v", productions)
	}

	for _, bad := range []string{"a = b", "a = ( b .", "a = b ) .", "= b .", "a = $ ."} {
		if _, err := ParseGrammar(bad); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
}

// GrammarProblems finds a name defined twice, one used and undefined,
// and, once the start is defined, one not reached from it.
func TestGrammarProblems(t *testing.T) {
	without := []Production{{Name: "a", Uses: []string{"b"}, Where: "1"}, {Name: "a", Where: "2"}}
	if got := GrammarProblems(without); len(got) != 2 {
		t.Errorf("got %q, want the duplicate and the undefined name", got)
	}

	with := []Production{{Name: Start, Uses: []string{"a"}, Where: "1"}, {Name: "a", Where: "2"}, {Name: "lost", Where: "3"}}
	if got := GrammarProblems(with); len(got) != 1 || !strings.Contains(got[0], "lost is not reached") {
		t.Errorf("got %q, want lost not reached", got)
	}
}
