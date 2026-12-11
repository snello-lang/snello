// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"testing"

	"github.com/snello-lang/snello/compiler/token"
)

// isRune and isRuneSlice name the operands that convert to a string as
// runes: a rune, which is an i32, a type declared over it, and a slice
// of either.
func TestRuneOperands(t *testing.T) {
	letter := NewNamed(NewTypeName(token.NoPos, "Letter", nil), Typ[Int32], nil)
	tests := []struct {
		typ         Type
		rune, slice bool
	}{
		{Typ[Int32], true, false},
		{aliases[1], true, false},
		{letter, true, false},
		{Typ[Int], false, false},
		{Typ[Uint8], false, false},
		{NewSlice(Typ[Int32]), false, true},
		{NewSlice(letter), false, true},
		{NewSlice(Typ[Uint8]), false, false},
		{Typ[String], false, false},
	}
	for _, tt := range tests {
		if got := isRune(tt.typ); got != tt.rune {
			t.Errorf("isRune(%s) = %v, want %v", tt.typ, got, tt.rune)
		}

		if got := isRuneSlice(tt.typ); got != tt.slice {
			t.Errorf("isRuneSlice(%s) = %v, want %v", tt.typ, got, tt.slice)
		}
	}
}

// TestBorrowsCompared checks that a ref is Eq and Hash where what it
// borrows is, by itself and as a part, and a mut borrow never is.
func TestBorrowsCompared(t *testing.T) {
	view, change, number := NewRef(Typ[String], false), NewRef(Typ[String], true), NewRef(Typ[Float64], false)
	tests := []struct {
		typ      Type
		eq, hash bool
	}{
		{view, true, true},
		{change, false, false},
		{number, true, false},
		{NewRef(NewSlice(Typ[Int]), false), false, false},
		{NewOption(view), true, true},
		{NewTuple(view, Typ[Int]), true, true},
		{NewTuple(change, Typ[Int]), false, false},
	}
	for _, tt := range tests {
		if eq, hash := comparable(tt.typ), hashable(tt.typ); eq != tt.eq || hash != tt.hash {
			t.Errorf("%s is Eq %v and Hash %v, want %v and %v", tt.typ, eq, hash, tt.eq, tt.hash)
		}
	}
}
