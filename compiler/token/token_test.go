// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package token

import "testing"

// TestFileSet gives each file of a set its own positions, and resolves
// a position to the file it is in.
func TestFileSet(t *testing.T) {
	fset := NewFileSet()
	a := fset.AddFile("a.snello", 10)
	b := fset.AddFile("b.snello", 5)
	a.AddLine(4) // a second line starts at offset 4
	b.AddLine(2)
	tests := []struct {
		pos  Pos
		want string
	}{
		{a.Pos(0), "a.snello:1:1"},
		{a.Pos(4), "a.snello:2:1"},
		{a.Pos(10), "a.snello:2:7"}, // one past the end is still the file's
		{b.Pos(0), "b.snello:1:1"},
		{b.Pos(3), "b.snello:2:2"},
		{NoPos, "-"},
	}
	for _, tt := range tests {
		if got := fset.Position(tt.pos).String(); got != tt.want {
			t.Errorf("Position(%d) = %s, want %s", tt.pos, got, tt.want)
		}
	}

	if a.Pos(0) == b.Pos(0) || fset.File(b.Pos(0)) != b || fset.File(a.Pos(10)) != a || fset.File(Pos(100)) != nil {
		t.Errorf("the files share positions or a position names the wrong file: a at %d, b at %d", a.Pos(0), b.Pos(0))
	}

	lone := NewFile("c.snello", 3)
	if lone.Pos(0) != 1 || lone.Offset(lone.Pos(2)) != 2 || !lone.Holds(lone.Pos(3)) || lone.Holds(lone.Pos(4)) {
		t.Errorf("a file on its own starts at 1 and holds its size: %d", lone.Pos(0))
	}

	if a.Size() != 10 || len(a.Lines()) != 2 || a.Lines()[1] != 4 {
		t.Errorf("a's size and line starts = %d %v, want 10 [0 4]", a.Size(), a.Lines())
	}

	for _, p := range []Pos{a.Pos(0), b.Pos(5) + 1} {
		if got := b.Position(p); got.IsValid() || got.Filename != "b.snello" {
			t.Errorf("b.Position(%d), a position b does not hold, = %+v, want b's name and no line", p, got)
		}
	}
}

// TestAddFileLines checks that a file added with its line starts
// resolves positions as one whose lines were added one by one, after the
// files before it, and that line starts out of order, not from 0 or past
// the file's end add nothing.
func TestAddFileLines(t *testing.T) {
	fset := NewFileSet()
	a := fset.AddFile("a.snello", 10)
	b := fset.AddFileLines("b.snello", 5, []int{0, 2})
	if b == nil || b.Pos(0) <= a.Pos(10) || fset.Position(b.Pos(3)).String() != "b.snello:2:2" {
		t.Fatalf("b added with its lines resolves %v", fset.Position(b.Pos(3)))
	}

	for _, lines := range [][]int{nil, {1}, {0, 2, 2}, {0, 3, 2}, {0, 6}} {
		before := len(fset.Files())
		if f := fset.AddFileLines("c.snello", 5, lines); f != nil || len(fset.Files()) != before {
			t.Errorf("line starts %v were added", lines)
		}
	}
}

// TestIsRefused tells the keyword the parser refuses, switch, from the
// keywords a construct begins with.
func TestIsRefused(t *testing.T) {
	for k := range NumKinds {
		kind := Kind(k)
		if want := kind == SWITCH; kind.IsRefused() != want {
			t.Errorf("%s.IsRefused() = %v, want %v", kind, kind.IsRefused(), want)
		}
	}
}

// TestKeywords lists every reserved word, each one Lookup gives a
// keyword for, and no word that is not one.
func TestKeywords(t *testing.T) {
	words := Keywords()
	if len(words) != int(keywordEnd-keywordBeg-1) {
		t.Fatalf("%d keywords, want %d", len(words), keywordEnd-keywordBeg-1)
	}

	for _, w := range words {
		if !Lookup(w).IsKeyword() {
			t.Errorf("%q is listed and is no keyword", w)
		}
	}

	if Lookup("main").IsKeyword() {
		t.Error("main is a keyword")
	}
}
