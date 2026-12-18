// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package scanner

import (
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/snello-lang/snello/compiler/token"
)

// A Stage is a part of the check of a program. The stages run in order,
// and an error of one stage may keep the later ones from running on the
// same code. So an error that is absent may be hidden by an error of an
// earlier stage.
type Stage int

const (
	Syntax Stage = iota // the scanner and the parser
	Types               // the names and the types of every expression
	Flow                // the moves and borrows of each body, and the checks made once all bodies are known
)

// An Error is an error in a program, found by the scanner, the parser or
// the checker.
type Error struct {
	Pos    token.Position
	Msg    string  // the whole error in one line, for tools
	Detail *Detail // the error as a person is shown it, or nil when there is only Msg
	Stage  Stage   // the stage that found it
}

// A Detail is an error as a person is shown it, beside the lines of the
// program. Every field may be empty.
type Detail struct {
	// Head is the headline: one sentence that says what is wrong. When it
	// is empty, Msg is used.
	Head string

	// At is where the mistake is, when that is not where the error was
	// found: an unknown word may only be noticed at the word after it. Of
	// and Label describe this place: the source text to underline, and
	// what is said under it.
	At    *token.Position
	Of    string
	Label string

	// Marks are the other places that explain the error, such as the
	// declaration that requires another type.
	Marks []Mark

	// Why is the rule of the language behind the error, when no mark
	// shows the reason.
	Why string

	// Fixes are the corrections that might work, the likeliest first.
	// They are shown only once they are Proved.
	Fixes []Fix

	// Write is the code to write, with ... for the parts that only the
	// programmer can decide. Advice says in words what to do, and is
	// shown when there is no proved fix.
	Write  string
	Advice string

	// Holes are edits that leave a part to fill in. They do not compile
	// as they are, so only an editor offers them.
	Holes []Fix

	// Cause holds the errors of a package that an import failed to load.
	// They are shown instead of this error.
	Cause ErrorList

	// Told is set when an earlier error already says what this one does.
	// A person is not shown this one.
	Told bool
}

// A Mark is a place in the program with a note on it. Of is the source
// text to underline, written as ast.Source writes it; when it is empty,
// the word at Pos is underlined.
type Mark struct {
	Pos  token.Position
	Of   string
	Text string
}

// A Fix is a change to the program that may correct an error.
type Fix struct {
	Say     string // what it does, in a few words
	Edits   []Edit // the changes to make, in one file or several
	Renames string // the name it writes in place of one that is not defined, or ""
	Moves   bool   // whether it gives a value away, which no later use of the value may follow
	Proved  bool   // whether the program was checked with it, and the error was gone
}

// An Edit replaces the text Old at Pos with New. When Old is empty, New is
// added before Pos. Old is written as ast.Source writes it, so it may be
// spaced differently in the file. Each line after the first in New is
// indented like the line that contains Pos.
type Edit struct {
	Pos      token.Position
	Old, New string
}

// An ErrorList collects errors in the order they were reported. Its
// zero value is ready to use.
type ErrorList []*Error

// Error returns the position and message, formatted for a terminal.
func (e *Error) Error() string {
	if e.Pos.IsValid() {
		return e.Pos.String() + ": " + e.Msg
	}

	return e.Msg
}

// Add appends an error.
func (l *ErrorList) Add(pos token.Position, msg string) {
	*l = append(*l, &Error{Pos: pos, Msg: msg})
}

// AddDetail appends an error with its detail, which may be nil, and the
// stage that found it.
func (l *ErrorList) AddDetail(pos token.Position, msg string, detail *Detail, stage Stage) {
	*l = append(*l, &Error{pos, msg, detail, stage})
}

// Every returns the errors that err holds, each once. An import that
// failed because of errors in the imported package is replaced with those
// errors. It returns false when err holds no ErrorList.
func Every(err error) (ErrorList, bool) {
	var list ErrorList
	if !errors.As(err, &list) {
		return nil, false
	}

	return list.every(nil), true
}

// Reported returns the errors of Every that a person is shown: all but
// those whose Detail says Told.
func Reported(err error) (ErrorList, bool) {
	list, ok := Every(err)
	return slices.DeleteFunc(list, func(e *Error) bool { return e.Detail != nil && e.Detail.Told }), ok
}

// every appends the errors of l to all, as Every describes, and returns it.
func (l ErrorList) every(all ErrorList) ErrorList {
	for _, e := range l {
		switch {
		case e.Detail != nil && e.Detail.Cause != nil:
			all = e.Detail.Cause.every(all)
		case !slices.Contains(all, e):
			all = append(all, e)
		}
	}

	return all
}

// Len returns the number of errors.
func (l ErrorList) Len() int { return len(l) }

// Sort orders the list by position.
func (l ErrorList) Sort() {
	sort.SliceStable(l, func(i, j int) bool {
		a, b := l[i].Pos, l[j].Pos
		if a.Filename != b.Filename {
			return a.Filename < b.Filename
		}

		return a.Offset < b.Offset
	})
}

// Error returns the first error and a count of the rest, so a list can
// stand in for a single error.
func (l ErrorList) Error() string {
	switch len(l) {
	case 0:
		return "no errors"
	case 1:
		return l[0].Error()
	}

	return fmt.Sprintf("%s (and %d more errors)", l[0], len(l)-1)
}

// Err returns the list as an error, or nil when it is empty, so a caller
// can write `if err := list.Err(); err != nil`.
func (l ErrorList) Err() error {
	if len(l) == 0 {
		return nil
	}

	return l
}
