// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package fix

import (
	"bytes"
	"runtime"
	"slices"
	"sync"

	"github.com/snello-lang/snello/compiler/scanner"
)

const (
	// provedMost is how many errors have their fixes proved, beginning
	// with the first. It is more than a person corrects before checking
	// again, and it bounds the cost of a program with many errors.
	provedMost = 8

	// shownMost is how many fixes an error keeps. A second one is for a
	// different intention, such as a copy instead of a borrow.
	shownMost = 2
)

// A program is the program with edits applied: those of one fix, and of the
// fixes it needs beside it.
type program struct {
	source  func(name string) ([]byte, error) // returns the original text of a file
	changes map[string][]Change               // the changes of each file they edit
	texts   map[string][]byte                 // the text of each of those files with the edits applied
}

// A spot is a position in a file.
type spot struct {
	name   string
	offset int
}

// Prove checks the fixes that the errors of err offer, and removes the
// ones that do not work. An error keeps at most two, marked Proved; only
// the first errors are tried, and the fixes of the others are removed.
//
// read returns the text of a file. check checks the program again, reading
// its files through the function it is given, and returns the errors it
// finds. Both are called from several goroutines at once, because each fix
// is applied alone, to its own copy of the program: a fix is never
// accepted because of another one.
//
// A fix works when the check that follows it meets three conditions. Its
// error is gone. No new error is on a line the fix wrote. And there is no
// new error of the same or an earlier Stage, which could have kept the
// check from finding the first error again.
//
// A fix that Moves a value works only when the check finds no new error at
// all, and no error before the Flow stage. A use of the value after the
// move is refused in the Flow stage and on another line, and it is the fix
// that made it an error; and a function with an error of an earlier stage
// is not checked for moves, so nothing would be known of the use.
//
// A file that does not parse is not checked any further, so a fix of a
// syntax error is judged with the other syntax errors fixed too, and is
// removed when they cannot be. A type error elsewhere in a function is left
// as it is, and keeps the moves and borrows of that function from being
// checked: they may have errors of their own once the types are right.
func Prove(err error, read func(name string) ([]byte, error), check func(read func(name string) ([]byte, error)) error) {
	list, ok := scanner.Every(err)
	if !ok {
		return
	}

	var wait sync.WaitGroup
	turns := make(chan struct{}, runtime.GOMAXPROCS(0))
	offering := 0
	for _, e := range list {
		if e.Detail == nil || e.Detail.Told || len(e.Detail.Fixes) == 0 {
			continue
		}

		if offering++; offering > provedMost {
			break
		}

		wait.Go(func() {
			turns <- struct{}{}
			defer func() { <-turns }()
			prove(list, e, read, check)
		})
	}

	wait.Wait()
	for _, e := range list {
		if e.Detail != nil {
			e.Detail.Fixes = slices.DeleteFunc(e.Detail.Fixes, func(f scanner.Fix) bool { return !f.Proved })
		}
	}
}

// read returns the text of the file called name, with the edits applied.
func (p *program) read(name string) ([]byte, error) {
	if text, ok := p.texts[name]; ok {
		return text, nil
	}

	return p.source(name)
}

// now returns the position of e after the edits are applied.
func (p *program) now(e *scanner.Error) spot {
	offset := e.Pos.Offset
	for _, c := range p.changes[e.Pos.Filename] {
		if c.At.To <= e.Pos.Offset {
			offset += len(c.Text) - (c.At.To - c.At.From)
		}
	}

	return spot{e.Pos.Filename, offset}
}

// wrote reports whether e is on a line that edits wrote.
func (p *program) wrote(edits []scanner.Edit, e *scanner.Error) bool {
	own := p.places(edits, e.Pos.Filename)
	text, shift := p.texts[e.Pos.Filename], 0
	for _, c := range p.changes[e.Pos.Filename] {
		from := c.At.From + shift
		shift += len(c.Text) - (c.At.To - c.At.From)
		first := 1 + bytes.Count(text[:from], []byte(newline))
		last := first + bytes.Count([]byte(c.Text), []byte(newline))
		if own[c.At.From] && e.Pos.Line >= first && e.Pos.Line <= last {
			return true
		}
	}

	return false
}

// places returns the offsets that edits begin at in the original text of
// the file called name.
func (p *program) places(edits []scanner.Edit, name string) map[int]bool {
	places := make(map[int]bool)
	for _, e := range edits {
		if e.Pos.Filename == name {
			places[e.Pos.Offset] = true
		}
	}

	return places
}

// mends reports whether f, a fix of e, works, as Prove defines it. before
// holds the errors of the original program, e among them, and after is
// what the check returned with f applied.
func (p *program) mends(before scanner.ErrorList, e *scanner.Error, f *scanner.Fix, after error) bool {
	left, ok := scanner.Every(after)
	if after != nil && !ok { // refused, with no error of the program's to tell why
		return false
	}

	known := make(map[spot]bool, len(before))
	for _, b := range before {
		known[p.now(b)] = true
	}

	own := p.now(e)
	for _, l := range left {
		at := spot{l.Pos.Filename, l.Pos.Offset}
		if e.Stage == scanner.Syntax && l.Stage == scanner.Syntax { // it does not parse yet, so nothing is known of the fix
			return false
		}

		if at == own || !known[at] && (f.Moves || l.Stage <= e.Stage || p.wrote(f.Edits, l)) {
			return false
		}

		if f.Moves && l.Stage < scanner.Flow { // its function's moves may not have been checked
			return false
		}
	}

	return true
}

// prove tries the fixes of e in order, and marks the ones that work until
// shownMost do. before holds the errors of the original program, e among
// them.
func prove(before scanner.ErrorList, e *scanner.Error, read func(name string) ([]byte, error), check func(read func(name string) ([]byte, error)) error) {
	others, parses := beside(before, e, read, check)
	if !parses {
		return
	}

	proved := 0
	for i := range e.Detail.Fixes {
		f := &e.Detail.Fixes[i]
		p, ok := corrected(append(slices.Clone(others), f.Edits...), read)
		if !ok || !p.mends(before, e, f, check(p.read)) {
			continue
		}

		f.Proved = true
		if proved++; proved == shownMost {
			return
		}
	}
}

// beside returns the edits that have to be made beside a fix of e before a
// check can judge it. There are none unless e is a syntax error and the
// program has others, which would keep it from being typed: then they are
// the first fix of each other one. It returns false when the program cannot
// be made to parse that way, or when those edits alone remove e.
func beside(before scanner.ErrorList, e *scanner.Error, read func(name string) ([]byte, error), check func(read func(name string) ([]byte, error)) error) ([]scanner.Edit, bool) {
	if e.Stage != scanner.Syntax || len(before) < 2 {
		return nil, true
	}

	var edits []scanner.Edit
	for _, other := range before {
		switch {
		case other == e || other.Stage != scanner.Syntax:
		case other.Detail == nil || len(other.Detail.Fixes) == 0:
			return nil, false
		default:
			edits = append(edits, other.Detail.Fixes[0].Edits...)
		}
	}

	p, ok := corrected(edits, read)
	if !ok {
		return nil, false
	}

	left, _ := scanner.Every(check(p.read))
	at := p.now(e)
	return edits, slices.ContainsFunc(left, func(l *scanner.Error) bool { return at == spot{l.Pos.Filename, l.Pos.Offset} })
}

// corrected returns the program with edits applied. It returns false when
// a file cannot be read, or the text an edit replaces is not at its
// position.
func corrected(edits []scanner.Edit, source func(name string) ([]byte, error)) (*program, bool) {
	p := &program{source: source, changes: make(map[string][]Change), texts: make(map[string][]byte)}
	for _, e := range edits {
		name := e.Pos.Filename
		if _, made := p.texts[name]; made {
			continue
		}

		src, err := source(name)
		if err != nil {
			return nil, false
		}

		changes, ok := Changes(src, name, edits)
		if !ok {
			return nil, false
		}

		p.changes[name] = changes
		p.texts[name], _ = write(src, changes)
	}

	return p, len(p.texts) > 0
}
