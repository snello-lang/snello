// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"unicode/utf8"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// An error of the checker has two forms. Its message says everything in
// one line, for tools. Its detail, a scanner.Detail, is what a person sees
// beside the lines of the program: a headline, marks, the reason, and
// fixes. This file holds what the functions that build the details share.
// Those functions are in the files named detail followed by a subject:
// detailmoves.go, detailborrows.go, detailtypes.go, and so on.
//
// A detail is built only for a program that is refused, so its functions
// may search the syntax again for what they need.

// ownedClosure is the advice for a closure that borrows and is given to a
// function that keeps it.
const ownedClosure = "pass a closure that borrows nothing, or give it what it needs by value"

// nameDistance sets how different two names may be for one to be suggested
// in place of the other: one letter for every nameDistance letters of the
// name, and one more.
const nameDistance = 3

// markOf returns a mark that covers the word at pos and says text.
func (c *Checker) markOf(pos token.Pos, text string) scanner.Mark {
	return scanner.Mark{Pos: c.position(pos), Text: text}
}

// markOn returns a mark that covers the whole of n, an expression or a
// type, and says text.
func (c *Checker) markOn(n ast.Node, text string) scanner.Mark {
	return scanner.Mark{Pos: c.position(n.Pos()), Of: writtenAs(n), Text: text}
}

// rewrite returns an edit that replaces n, an expression or a type, with
// text.
func (c *Checker) rewrite(n ast.Node, text string) scanner.Edit {
	return scanner.Edit{Pos: c.position(n.Pos()), Old: writtenAs(n), New: text}
}

// namesNear returns every name visible in the scope being checked.
func (c *Checker) namesNear() []string {
	var names []string
	for _, obj := range c.scope.Visible() {
		names = append(names, obj.Name())
	}

	return names
}

// exported returns the names that the imported package exports.
func (p *PkgName) exported() []string {
	if p.pkg == nil {
		return nil
	}

	var names []string
	for _, name := range p.pkg.scope.Names() {
		if ast.IsExported(name) {
			names = append(names, name)
		}
	}

	return names
}

// marked returns the declaration of the parameter v as it would be written
// with keep before it: keep name ref string.
func marked(v *Var) string { return token.KEEP.String() + " " + v.name + " " + v.typ.String() }

// keepFix returns the advice to declare the parameter v with keep.
func keepFix(v *Var) string { return "write " + marked(v) }

// writtenAs returns the source text of n, an expression or a type, or ""
// for any other node.
func writtenAs(n ast.Node) string {
	switch n := n.(type) {
	case ast.Type:
		return ast.SourceType(n)
	case ast.Expr:
		return ast.Source(n)
	}

	return ""
}

// nearest returns the name in names that is closest to name, counting
// letters changed, added, removed, or swapped with their neighbour. It
// returns "" when none is close enough, and the first of two that are
// equally close.
func nearest(name string, names []string) string {
	best, least := "", utf8.RuneCountInString(name)/nameDistance+1
	for _, other := range names {
		if other == name || other == "_" {
			continue
		}

		if d := distance([]rune(name), []rune(other), least); d < least {
			best, least = other, d
		}
	}

	return best
}

// distance returns how many letters must be changed, added, removed, or
// swapped with their neighbour to turn a into b. It returns limit as soon
// as the count reaches it.
func distance(a, b []rune, limit int) int {
	if len(a)-len(b) >= limit || len(b)-len(a) >= limit {
		return limit
	}

	before, last, row := make([]int, len(b)+1), make([]int, len(b)+1), make([]int, len(b)+1)
	for j := range last {
		last[j] = j
	}

	for i := 1; i <= len(a); i++ {
		row[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}

			row[j] = min(last[j]+1, row[j-1]+1, last[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				row[j] = min(row[j], before[j-2]+1)
			}
		}

		before, last, row = last, row, before
	}

	return min(last[len(b)], limit)
}
