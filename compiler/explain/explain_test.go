// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package explain

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/fix"
	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
)

const (
	// told separates the program from the expected text in a file of
	// testdata. program is the file name that the program is checked as.
	told    = "---\n"
	program = "main.snello"

	// unfixable begins the name of a program for which no fix may be shown.
	// The ones that suggest themselves compile, and change what the program
	// does.
	unfixable = "nofix-"
)

// update rewrites the expected texts in testdata with what is printed now.
// Read the differences before keeping them: go test ./compiler/explain
// -run TestTold -update.
var update = flag.Bool("update", false, "write what is told of each program into testdata")

// way matches a line that says what to do about an error.
var way = regexp.MustCompile(`(?m)^  (fix:|write:|[a-z])`)

// source is the program the errors of the tests are of.
const source = "package p\n\nfunc add(words mut []ref string, name ref string) {\n\tif true {\n\t\twords.Push(name)\n\t}\n}\n\nvar é, b = 1, coutn\nvar 日本, e\u0301, wide = 1, 2, 3\n"

// TestTold checks each program of testdata and compares what a person is
// shown with the text stored after the program. Every error must say what
// to do.
func TestTold(t *testing.T) {
	names, err := filepath.Glob("testdata/*.txt")
	if err != nil || len(names) == 0 {
		t.Fatalf("no programs: %v", err)
	}

	for _, name := range names {
		t.Run(strings.TrimSuffix(filepath.Base(name), ".txt"), func(t *testing.T) {
			text, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}

			src, want, _ := strings.Cut(string(text), told)
			got := tell(t, src)
			if *update {
				if err := os.WriteFile(name, []byte(src+told+got), 0o644); err != nil {
					t.Fatal(err)
				}

				return
			}

			if got != want {
				t.Errorf("got\n%s\nwant\n%s", got, want)
			}

			if strings.HasPrefix(filepath.Base(name), unfixable) && strings.Contains(got, firstFix) {
				t.Errorf("a fix is shown that would change what the program does:\n%s", got)
			}

			for _, one := range strings.Split(strings.TrimSpace(got), "\n\n"+program+":") {
				if !way.MatchString(one) {
					t.Errorf("nothing to do is said of\n%s", one)
				}
			}
		})
	}
}

// TestEveryRefusal checks the programs that the checker's own tests
// refuse. Every error must say what to do, in words or as the code to
// write: a fix is shown only once it is proved, so it cannot be all an
// error has. And Span, which an editor shows an error by, must give the
// bytes the terminal underlines.
func TestEveryRefusal(t *testing.T) {
	names, err := filepath.Glob("../types/testdata/errors/*.snello")
	if err != nil || len(names) == 0 {
		t.Fatalf("no programs: %v", err)
	}

	for _, name := range names {
		_, _, err := importer.LoadProgramFrom(importer.Options{}.Load([]string{name}), &types.Info{})
		var list scanner.ErrorList
		if !errors.As(err, &list) {
			t.Errorf("%s: %v, want a list of errors", name, err)
			continue
		}

		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}

		lines := strings.Split(string(src), newline)
		for _, e := range list {
			d := Tell(e)
			if !d.Told && d.Advice == "" && d.Write == "" {
				t.Errorf("%v: what to do is not said", e)
			}

			place, of := Shown(e)
			from, to, ok := Span(src, place, of)
			m := markAt(lines, place, of, mainMark, "")
			lineStart := len(strings.Join(lines[:place.Line-1], newline)) + min(place.Line-1, 1)
			if !ok || from != lineStart+m.from || to != lineStart+m.to {
				t.Errorf("%v: Span gives %d to %d, the terminal underlines %d to %d", e, from, to, lineStart+m.from, lineStart+m.to)
			}
		}
	}
}

// TestTell splits messages without a detail into a headline, a reason and
// an instruction. A message stays whole when its colon is part of the
// program's text, or comes after a single name.
func TestTell(t *testing.T) {
	for msg, want := range map[string]scanner.Detail{
		"cannot spawn f: it is a conversion; spawn a closure that calls it": {Head: "cannot spawn f", Why: "it is a conversion", Advice: "spawn a closure that calls it"},
		"v is dropped at once: give it a name":                              {Head: "v is dropped at once", Advice: "give it a name"},
		"v needs a name: keep is a word of the language":                    {Head: "v needs a name", Why: "keep is a word of the language"},
		"cannot read m[\"a: b\"] here":                                      {Head: "cannot read m[\"a: b\"] here"},
		"fmt.Printf: no such flag":                                          {Head: "fmt.Printf: no such flag"},
		"nothing more":                                                      {Head: "nothing more"},
	} {
		got := Tell(&scanner.Error{Msg: msg})
		if got.Head != want.Head || got.Why != want.Why || got.Advice != want.Advice {
			t.Errorf("%q: %q, %q, %q, want %q, %q, %q", msg, got.Head, got.Why, got.Advice, want.Head, want.Why, want.Advice)
		}
	}
}

// TestShown shows an error at the place its Detail names, and at its
// own position when the Detail names none or there is no Detail, with
// the text the Detail says is there.
func TestShown(t *testing.T) {
	own := token.Position{Filename: program, Offset: 30, Line: 3, Column: 9}
	named := token.Position{Filename: program, Offset: 12, Line: 2, Column: 3}
	for _, tt := range []struct {
		e     *scanner.Error
		place token.Position
		of    string
	}{
		{&scanner.Error{Pos: own, Msg: "m"}, own, ""},
		{&scanner.Error{Pos: own, Msg: "m", Detail: &scanner.Detail{Why: "w", Of: "a.b"}}, own, "a.b"},
		{&scanner.Error{Pos: own, Msg: "m", Detail: &scanner.Detail{At: &named}}, named, ""},
	} {
		if place, of := Shown(tt.e); place != tt.place || of != tt.of {
			t.Errorf("%+v: shown at %v of %q, want %v of %q", tt.e.Detail, place, of, tt.place, tt.of)
		}
	}
}

// TestSpan underlines in source what a mark at a line and column of it
// names: a name with its fields, ref and the name after it, a letter of
// two bytes, a single character that is no name, the text a mark gives
// when it is written there and the word when it is not, and no line when
// the place is not in the source.
func TestSpan(t *testing.T) {
	lines := strings.SplitAfter(source, "\n")
	for _, tt := range []struct {
		line, column int
		of, want     string
	}{
		{5, 3, "", "words.Push"},
		{3, 39, "", "ref string"},
		{9, 5, "", "é"},
		{3, 9, "", "("},
		{5, 3, "words.Push(name)", "words.Push(name)"},
		{5, 3, "words.Pop()", "words.Push"},
		{10, 5, "", "日本"},
	} {
		start := len(strings.Join(lines[:tt.line-1], ""))
		pos := token.Position{Filename: program, Offset: start + tt.column - 1, Line: tt.line, Column: tt.column}
		from, to, ok := Span([]byte(source), pos, tt.of)
		if !ok || from != pos.Offset || source[from:to] != tt.want {
			t.Errorf("%d:%d of %q: %d, %d, %v, %q, want %q from %d", tt.line, tt.column, tt.of, from, to, ok, source[from:max(from, to)], tt.want, pos.Offset)
		}
	}

	if from, to, ok := Span([]byte(source), token.Position{Filename: program, Offset: 1, Line: 5, Column: 3}, ""); !ok || source[from:to] != "words.Push" {
		t.Errorf("a place whose offset is not of its line: %d, %d, %v, want words.Push by its line and column", from, to, ok)
	}

	for _, pos := range []token.Position{{}, {Filename: program, Line: 99, Column: 1}} {
		if _, _, ok := Span([]byte(source), pos, ""); ok {
			t.Errorf("%v: a span, want none for a place the source does not have", pos)
		}
	}
}

// TestWrite writes errors beside the lines they are about: with the places
// each names and what to write, with a message alone, with two places of a
// line that are the same thing, past a letter of two bytes, of another
// file, and of one whose source is not to be had.
func TestWrite(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  scanner.Error
		want string
	}{
		{"marks and a fix", scanner.Error{Pos: at("p.snello", "words.Push", 0), Msg: "long", Detail: &scanner.Detail{
			Head: "name is kept", Label: "kept here", Marks: []scanner.Mark{{Pos: at("p.snello", "name ref", 0), Text: "lent here"}}, Why: "a caller reads it", Advice: "write keep name ref string",
		}}, `p.snello:5:3: name is kept

  3 | func add(words mut []ref string, name ref string) {
    |                                  ---- lent here
  4 |     if true {
  5 |         words.Push(name)
    |         ^^^^^^^^^^ kept here

  why: a caller reads it

  write keep name ref string

`},
		{"a message alone", scanner.Error{Pos: at("p.snello", "words.Push", 0), Msg: "cannot use it: it is gone"}, `p.snello:5:3: cannot use it

  5 | words.Push(name)
    | ^^^^^^^^^^

  why: it is gone

`},
		{"a message that ends in advice", scanner.Error{Pos: at("p.snello", "name)", 0), Msg: "name is a ref; write it out"}, `p.snello:5:14: name is a ref

  5 | words.Push(name)
    |            ^^^^

  write it out

`},
		{"a message whose last clause is no advice", scanner.Error{Pos: at("p.snello", "name)", 0), Msg: "name is gone; moved above"}, `p.snello:5:14: name is gone; moved above

  5 | words.Push(name)
    |            ^^^^

`},
		{"two places that say the same", scanner.Error{Pos: at("p.snello", "add", 0), Msg: "m", Detail: &scanner.Detail{
			Marks: []scanner.Mark{{Pos: at("p.snello", "words", 0), Text: "lent"}, {Pos: at("p.snello", "name", 0), Text: "lent"}},
		}}, `p.snello:3:6: m

  3 | func add(words mut []ref string, name ref string) {
    |          -----                   ---- lent
    |      ^^^

`},
		{"a guess, past a letter of two bytes", scanner.Error{Pos: at("p.snello", "coutn", 0), Msg: "undefined: coutn", Detail: &scanner.Detail{Advice: "did you mean count?"}}, `p.snello:9:16: undefined: coutn

  9 | var é, b = 1, coutn
    |               ^^^^^

  did you mean count?

`},
		{"a borrow, marked with what it is of", scanner.Error{Pos: at("p.snello", "ref string", 1), Msg: "m"}, `p.snello:3:39: m

  3 | func add(words mut []ref string, name ref string) {
    |                                       ^^^^^^^^^^

`},
		{"a place before the error's, of several words", scanner.Error{Pos: at("p.snello", "name)", 0), Msg: "m", Detail: &scanner.Detail{At: place("words.Push"), Of: "words.Push(name)", Label: "all of it"}}, `p.snello:5:3: m

  5 | words.Push(name)
    | ^^^^^^^^^^^^^^^^ all of it

`},
		{"a correction proved, one that is not, and a form", scanner.Error{Pos: at("p.snello", "words.Push", 0), Msg: "m", Detail: &scanner.Detail{
			Fixes: []scanner.Fix{
				{Say: "guess", Edits: []scanner.Edit{{Pos: at("p.snello", "true", 0), Old: "true", New: "false"}}},
				{Say: "keep it", Proved: true, Edits: []scanner.Edit{{Pos: at("p.snello", "name ref", 0), New: "keep "}, {Pos: at("p.snello", "words.Push", 0), New: "kept := name\n"}}},
				{Say: "take it out", Proved: true, Edits: []scanner.Edit{{Pos: at("p.snello", "words.Push", 0), Old: "words.Push(name)", New: "words.Push"}}},
			},
			Write: "one\ntwo", Advice: "what a correction says better",
		}}, `p.snello:5:3: m

  5 | words.Push(name)
    | ^^^^^^^^^^

  fix: keep it
    3 | func add(words mut []ref string, keep name ref string) {
      |                                  +++++
    4 |     if true {
    5 |         kept := name
      |         ++++++++++++

  or:  take it out
    5 | words.Push

  write: one
         two

`},
		{"a place in another file", scanner.Error{Pos: at("p.snello", "add", 0), Msg: "m", Detail: &scanner.Detail{Marks: []scanner.Mark{{Pos: at("dir/q.snello", "words.Push", 0), Text: "there"}}}}, `p.snello:3:6: m

  3 | func add(words mut []ref string, name ref string) {
    |      ^^^
  in q.snello:
  5 | words.Push(name)
    | ---------- there

`},
		{"places that are nowhere", scanner.Error{Pos: at("p.snello", "add", 0), Msg: "m", Detail: &scanner.Detail{Label: "here", Marks: []scanner.Mark{{Pos: token.Position{Filename: "p.snello"}, Text: "a"}, {Text: "b"}}}}, `p.snello:3:6: m

  3 | func add(words mut []ref string, name ref string) {
    |      ^^^ here

`},
		{"a place whose source is not to be had", scanner.Error{Pos: at("p.snello", "add", 0), Msg: "m", Detail: &scanner.Detail{Marks: []scanner.Mark{{Pos: at("gone.snello", "add", 0), Text: "there"}}}}, `p.snello:3:6: m

  3 | func add(words mut []ref string, name ref string) {
    |      ^^^
  in gone.snello:3:6: there

`},
		{"past letters that take two columns, and one written over another", scanner.Error{Pos: at("p.snello", "wide", 0), Msg: "m"}, "p.snello:10:" + strconv.Itoa(at("p.snello", "wide", 0).Column) + ": m\n\n  10 | var 日本, e\u0301, wide = 1, 2, 3\n     |              ^^^^\n\n"},
		{"a source that is not to be had", scanner.Error{Pos: at("gone.snello", "add", 0), Msg: "m; write n"}, "gone.snello:3:6: m; write n\n"},
	} {
		var b strings.Builder
		read := func(name string) ([]byte, error) {
			if name == "gone.snello" {
				return nil, errors.New("gone")
			}

			return []byte(source), nil
		}
		if err := Write(&b, scanner.ErrorList{&tt.err}, read); err != nil || b.String() != tt.want {
			t.Errorf("%s: %v, got\n%s\nwant\n%s", tt.name, err, b.String(), tt.want)
		}
	}
}

// TestWriteOther writes an error that is no list of a program's as it is.
func TestWriteOther(t *testing.T) {
	var b strings.Builder
	if err := Write(&b, errors.New("no such file"), nil); err != nil || b.String() != "no such file\n" {
		t.Errorf("got %q, %v", b.String(), err)
	}
}

// at is the place in source where the n-th text begins, the first being 0.
func at(name, text string, n int) token.Position {
	offset := -1
	for range n + 1 {
		offset += 1 + strings.Index(source[offset+1:], text)
	}

	line := strings.Count(source[:offset], "\n")
	return token.Position{Filename: name, Offset: offset, Line: line + 1, Column: offset - strings.LastIndex(source[:offset], "\n")}
}

// place returns a pointer to the position of text in source.
func place(text string) *token.Position {
	pos := at("p.snello", text, 0)
	return &pos
}

// tell returns what a person is shown when src is checked.
func tell(t *testing.T, src string) string {
	t.Helper()
	read := func(name string) ([]byte, error) {
		if name == program {
			return []byte(src), nil
		}

		return os.ReadFile(name)
	}

	check := func(read func(name string) ([]byte, error)) error {
		_, _, err := importer.LoadProgramFrom(importer.Options{Read: read}.Load([]string{program}), &types.Info{})
		return err
	}

	err := check(read)
	if err == nil {
		t.Fatal("the program is not refused")
	}

	fix.Prove(err, read, check)
	var b strings.Builder
	if err := Write(&b, err, read); err != nil {
		t.Fatal(err)
	}

	return b.String()
}
