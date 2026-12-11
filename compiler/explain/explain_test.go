// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package explain

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// source is the program the errors of the tests are of.
const source = "package p\n\nfunc add(words mut []ref string, name ref string) {\n\tif true {\n\t\twords.Push(name)\n\t}\n}\n\nvar é, b = 1, coutn\nvar 日本, e\u0301, wide = 1, 2, 3\n"

// at is the place in source where the n-th text begins, the first being 0.
func at(name, text string, n int) token.Position {
	offset := -1
	for range n + 1 {
		offset += 1 + strings.Index(source[offset+1:], text)
	}

	line := strings.Count(source[:offset], "\n")
	return token.Position{Filename: name, Offset: offset, Line: line + 1, Column: offset - strings.LastIndex(source[:offset], "\n")}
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
			Head: "name is kept", Label: "kept here", Marks: []scanner.Mark{{Pos: at("p.snello", "name ref", 0), Text: "lent here"}}, Fix: "write keep name ref string",
		}}, `p.snello:5:3: name is kept

  3 | func add(words mut []ref string, name ref string) {
    |                                  ---- lent here
    ...
  5 |         words.Push(name)
    |         ^^^^^^^^^^ kept here

  fix: write keep name ref string

`},
		{"a message alone", scanner.Error{Pos: at("p.snello", "words.Push", 0), Msg: "cannot use it: it is gone"}, `p.snello:5:3: cannot use it: it is gone

  5 | words.Push(name)
    | ^^^^^^^^^^

`},
		{"a message that ends in advice", scanner.Error{Pos: at("p.snello", "name)", 0), Msg: "name is a ref; write it out"}, `p.snello:5:14: name is a ref

  5 | words.Push(name)
    |            ^^^^

  fix: write it out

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
		{"a guess, past a letter of two bytes", scanner.Error{Pos: at("p.snello", "coutn", 0), Msg: "undefined: coutn", Detail: &scanner.Detail{Fix: "did you mean count?"}}, `p.snello:9:16: undefined: coutn

  9 | var é, b = 1, coutn
    |               ^^^^^

  did you mean count?

`},
		{"a borrow, marked with what it is of", scanner.Error{Pos: at("p.snello", "ref string", 1), Msg: "m"}, `p.snello:3:39: m

  3 | func add(words mut []ref string, name ref string) {
    |                                       ^^^^^^^^^^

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
