// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package fix applies and proves the fixes that errors offer.
//
// A fix is a list of edits, each of which names the text it replaces.
// Extent finds that text in a file, Apply writes the file with the edits
// made, and Prove checks the program again with each fix applied, and
// removes the fixes that do not work. A person is shown only fixes that
// were proved.
package fix

import (
	"bytes"
	"slices"
	"strings"

	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

const (
	newline        = "\n"
	windowsNewline = "\r\n" // the end of a line in a file written on Windows
)

// A Change is an edit located in a file: the text that replaces the bytes
// at At.
type Change struct {
	At   Span   // what is replaced; empty for text that is only added
	Text string // what replaces it
}

// A Span is a range of bytes of a text, from From up to To, which is not
// included.
type Span struct{ From, To int }

// Extent returns the span of src that starts at offset from and contains
// the same tokens as text, whatever the spaces and line breaks between
// them. It returns false when the tokens differ, or when there is a
// comment among them that text does not have, which replacing the span
// would delete.
func Extent(src []byte, from int, text string) (Span, bool) {
	if from < 0 || from > len(src) {
		return Span{}, false
	}

	var have, want scanner.Scanner
	haveFile, wantFile := token.NewFile("", len(src)-from), token.NewFile("", len(text))
	quiet := func(token.Position, string) {}
	have.Init(haveFile, src[from:], quiet)
	want.Init(wantFile, []byte(text), quiet)
	end := 0
	for first := true; ; first = false {
		_, wantKind, wantText := want.Scan()
		if wantKind == token.EOF || wantKind == token.SEMICOLON && wantText == newline {
			break
		}

		pos, kind, lit := have.Scan()
		for !first && kind == token.SEMICOLON && lit == newline { // a line that ends inside the text
			pos, kind, lit = have.Scan()
		}

		if kind != wantKind || lit != wantText || first && haveFile.Offset(pos) != 0 {
			return Span{}, false
		}

		if lit == "" { // an operator, spelled one way
			lit = kind.String()
		}

		end = haveFile.Offset(pos) + len(lit)
	}

	return Span{from, from + end}, end > 0 && !commented(src[from:from+end], text)
}

// Apply returns src with edits applied, and the spans of the result that
// are new, in order. src is the text of the file called name, and edits of
// other files are ignored. It returns false when the text an edit replaces
// is not at its position, or when two edits overlap.
func Apply(src []byte, name string, edits []scanner.Edit) ([]byte, []Span, bool) {
	changes, ok := Changes(src, name, edits)
	if !ok {
		return nil, nil, false
	}

	out, spans := write(src, changes)
	return out, spans, true
}

// Changes returns the edits of the file called name as changes of its text
// src, sorted by position. An edit that appears twice is returned once. An
// added line ends as the lines of src do. It returns false in the same
// cases as Apply.
func Changes(src []byte, name string, edits []scanner.Edit) ([]Change, bool) {
	lineEnd := newline
	if bytes.Contains(src, []byte(windowsNewline)) {
		lineEnd = windowsNewline
	}

	var changes []Change
	for _, e := range edits {
		if e.Pos.Filename != name {
			continue
		}

		at := Span{e.Pos.Offset, e.Pos.Offset}
		if !e.Pos.IsValid() || at.From > len(src) {
			return nil, false
		}

		if e.Old != "" {
			var ok bool
			if at, ok = Extent(src, e.Pos.Offset, e.Old); !ok {
				return nil, false
			}
		}

		c := Change{at, strings.ReplaceAll(e.New, newline, lineEnd+indentOf(src, at.From))}
		if !slices.Contains(changes, c) {
			changes = append(changes, c)
		}
	}

	slices.SortStableFunc(changes, func(a, b Change) int { return a.At.From - b.At.From })
	for i := 1; i < len(changes); i++ {
		if a, b := changes[i-1].At, changes[i].At; b.From < a.To || a == b {
			return nil, false
		}
	}

	return changes, true
}

// commented reports whether stretch contains a comment that text does not.
func commented(stretch []byte, text string) bool {
	for _, mark := range []string{"//", "/*"} {
		if bytes.Count(stretch, []byte(mark)) != strings.Count(text, mark) {
			return true
		}
	}

	return false
}

// indentOf returns the spaces and tabs that begin the line containing
// offset.
func indentOf(src []byte, offset int) string {
	line := src[bytes.LastIndexByte(src[:offset], '\n')+1 : offset]
	return string(line[:len(line)-len(bytes.TrimLeft(line, " \t"))])
}

// write returns src with changes applied, and the spans of the result that
// are new. changes must be sorted and must not overlap.
func write(src []byte, changes []Change) ([]byte, []Span) {
	var out []byte
	var spans []Span
	last := 0
	for _, c := range changes {
		out = append(out, src[last:c.At.From]...)
		old := string(src[c.At.From:c.At.To])
		from, to := added(old, c.Text)
		spans = append(spans, Span{len(out) + from, len(out) + to})
		out = append(out, c.Text...)
		last = c.At.To
	}

	return append(out, src[last:]...), spans
}

// added returns the range of text that is new compared with old. When text
// only adds to old, the range is the addition; when it only removes, the
// range is empty; otherwise it is all of text.
func added(old, text string) (from, to int) {
	for from < min(len(old), len(text)) && old[from] == text[from] {
		from++
	}

	same := 0
	for same < min(len(old), len(text))-from && old[len(old)-1-same] == text[len(text)-1-same] {
		same++
	}

	switch {
	case from+same == len(old): // nothing of old is gone
		return from, len(text) - same
	case from+same == len(text):
		return from, from
	}

	return 0, len(text)
}
