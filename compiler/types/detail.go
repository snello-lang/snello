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

// What a refusal says to a person who is shown the program: its message
// tells the whole in one line, and the detail beside it what is wrong, what
// each place is, and what to write.

// ownedClosure is what to do for a closure that borrows, given where it is
// kept.
const ownedClosure = "pass a closure that borrows nothing, or give it what it needs by value"

// nameDistance is how many letters of a name may be wrong for another to
// be taken for what was meant, one for each three it has.
const nameDistance = 3

// cloneFix is what to write for the value text names, used once the
// instruction moved took it away.
func (c *Checker) cloneFix(text string, moved *Instr) string {
	t := c.info.Types[moved.Expr]
	switch {
	case moved.Capture: // the closure takes the variable itself, whatever its body does with it
		return "clone it into a variable before the closure, and use that inside"
	case t == nil || !cloneable(t):
		return "lend it where it moves, with ref"
	}

	return "clone it where it moves, " + text + ".Clone(), or lend it there with ref"
}

// marked is how the parameter v is written marked keep.
func marked(v *Var) string { return token.KEEP.String() + " " + v.name + " " + v.typ.String() }

// keepFix is what to write for the parameter v, kept and not marked.
func keepFix(v *Var) string { return "write " + marked(v) }

// markOf is a mark at pos.
func (c *Checker) markOf(pos token.Pos, text string) scanner.Mark {
	return scanner.Mark{Pos: c.position(pos), Text: text}
}

// undefined reports a name that is not defined, with the one of names it
// is most like, when one is near enough to be what was meant.
func (c *Checker) undefined(name *ast.Ident, msg string, names []string) {
	var detail *scanner.Detail
	if near := nearest(name.Name, names); near != "" {
		detail = &scanner.Detail{Head: msg, Fix: "did you mean " + near + "?"}
	}

	c.errorDetail(name.Pos(), msg, detail)
}

// namesNear are the names visible where the checker is.
func (c *Checker) namesNear() []string {
	var names []string
	for _, obj := range c.scope.Visible() {
		names = append(names, obj.Name())
	}

	return names
}

// exported are the names the package p gives another.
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

// nearest returns the one of names that takes the fewest letters changed,
// added, left out or exchanged with the next to make of name, or "" when
// none is near: the first of two as near.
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

// distance is the number of letters changed, added, left out or exchanged
// with the next between a and b, or limit when it is no less.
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
