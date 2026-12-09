// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"testing"

	"github.com/snello-lang/snello/compiler/token"
)

// TestBorrowParts asks of a type how many of its parts hold a borrow,
// two or more being one region, and whether a mut borrow in it reaches
// a value that holds one, which the value is then tied to.
func TestBorrowParts(t *testing.T) {
	view := NewRef(Typ[String], false)
	views := NewSlice(view)
	field := func(name string, typ Type) *Var { return NewField(token.NoPos, name, typ) }
	pair := NewStruct([]*Var{field("first", view), field("second", view)})
	tests := []struct {
		name    string
		typ     Type
		parts   int
		reaches bool
		ties    bool // a mut borrow of a value that holds a borrow, and a borrow beside it
	}{
		{"a number", Typ[Int], 0, false, false},
		{"a slice of views", views, 1, false, false},
		{"a struct with one view", NewStruct([]*Var{field("text", view), field("n", Typ[Int])}), 1, false, false},
		{"a struct with two views", pair, 2, false, false},
		{"a mut borrow of a number", NewRef(Typ[Int], true), 1, false, false},
		{"a mut borrow of a slice of views", NewRef(views, true), 1, true, false},
		{"a view and a mut borrow of views", NewStruct([]*Var{field("source", view), field("out", NewRef(views, true))}), 2, true, true},
		{"a slice of mut borrows of pairs", NewSlice(NewRef(pair, true)), 1, true, true},
		{"a ref of a mut borrow of views", NewRef(NewRef(views, true), false), 1, false, false},
		{"an option of a mut borrow of a pair", NewOption(NewRef(pair, true)), 1, true, false},
	}
	for _, tt := range tests {
		if got := borrowParts(tt.typ); got != tt.parts {
			t.Errorf("%s: %d parts hold a borrow, want %d", tt.name, got, tt.parts)
		}

		if got := reachesBorrow(tt.typ, nil); got != tt.reaches {
			t.Errorf("%s: reaches a borrow through a mut borrow = %v, want %v", tt.name, got, tt.reaches)
		}

		if got := ties(tt.typ); got != tt.ties {
			t.Errorf("%s: ties what its mut borrow points at = %v, want %v", tt.name, got, tt.ties)
		}
	}
}

// TestRegionOf holds where a loan given at a part of a variable is
// held: the root of the value the part is in when that value holds a
// borrow in two parts or more, the variable or what the last borrow on
// the path points at, and the part itself otherwise.
func TestRegionOf(t *testing.T) {
	view := NewRef(Typ[String], false)
	views := NewSlice(view)
	field := func(name string, typ Type) *Var { return NewField(token.NoPos, name, typ) }
	pair := NewStruct([]*Var{field("first", view), field("second", view)})
	line := NewStruct([]*Var{field("text", view), field("n", Typ[Int])})
	sink := NewStruct([]*Var{field("source", view), field("out", NewRef(views, true))})
	tests := []struct {
		name       string
		typ        Type
		path, want string
	}{
		{"the variable itself", pair, "", ""},
		{"a field of two views", pair, "first", ""},
		{"the one view of a struct", line, "text", "text"},
		{"behind a borrow of two views", NewRef(pair, true), "*.second", "*"},
		{"behind a borrow of one view", NewRef(line, true), "*.text", "*.text"},
		{"a field beside a mut borrow", sink, "source", ""},
		{"what the mut borrow points at", sink, "out.*", "out.*"},
		{"an element behind the mut borrow", sink, "out.*.[]", "out.*.[]"},
		{"a holder of no type", Typ[Invalid], "first", "first"},
	}
	for _, tt := range tests {
		v := NewVar(token.NoPos, "v", tt.typ)
		if got := regionOf(v, tt.path); got != tt.want {
			t.Errorf("%s: regionOf(%q) = %q, want %q", tt.name, tt.path, got, tt.want)
		}
	}

	for path, want := range map[string]string{"": "", "first": "", "*": "*", "*.first": "*", "out.*.[]": "out.*", "a.*.b.*.c": "a.*.b.*"} {
		if got := regionRoot(path); got != want {
			t.Errorf("regionRoot(%q) = %q, want %q", path, got, want)
		}
	}
}
