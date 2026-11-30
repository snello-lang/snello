// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"
	"testing"

	"github.com/snello-lang/snello/compiler/token"
)

// TestVisible lists a scope's names and its enclosing scopes', the
// innermost first and each scope's by name, a name the inner scope
// declares hiding the outer one's; and Names a scope's own alone.
func TestVisible(t *testing.T) {
	outer := NewScope(nil)
	inner := NewScope(outer)
	for _, obj := range []Object{NewVar(token.NoPos, "b", Typ[Int]), NewVar(token.NoPos, "x", Typ[Int]), NewVar(token.NoPos, "a", Typ[Int])} {
		outer.Insert(obj)
	}

	hiding := NewVar(token.NoPos, "x", Typ[String])
	inner.Insert(hiding)
	inner.Insert(NewVar(token.NoPos, "y", Typ[Int]))
	var names []string
	for _, obj := range inner.Visible() {
		names = append(names, obj.Name())
		if obj.Name() == "x" && obj != hiding {
			t.Error("the outer x is visible beside the inner one")
		}
	}

	if want := []string{"x", "y", "a", "b"}; !slices.Equal(names, want) {
		t.Errorf("Visible: %q, want %q", names, want)
	}

	if got := outer.Names(); !slices.Equal(got, []string{"a", "b", "x"}) {
		t.Errorf("Names: %q, want the scope's own, sorted", got)
	}
}

// TestScopeFind checks a scope that reads each declaration the first
// time its name is looked up: it knows every name before reading any,
// a lookup reads the declaration once, Held lists those read and
// nothing more, Insert refuses a name it declares unread, and Visible
// reads them all.
func TestScopeFind(t *testing.T) {
	var found []string
	s := NewScope(nil)
	s.lazy = &lazyScope{names: []string{"a", "b", "c"}}
	s.lazy.find = func(name string) Object {
		if !slices.Contains(s.lazy.names, name) {
			return nil
		}

		found = append(found, name)
		obj := NewVar(token.NoPos, name, Typ[Int])
		s.set(obj)
		return obj
	}

	if s.Len() != 3 || !slices.Equal(s.Names(), s.lazy.names) || len(s.Held()) != 0 {
		t.Errorf("before a lookup: Len %d, Names %q, Held %q", s.Len(), s.Names(), s.Held())
	}

	b := s.Lookup("b")
	if b == nil || s.Lookup("b") != b || s.Lookup("z") != nil {
		t.Error("a lookup did not read b once, or found z, which the scope does not declare")
	}

	if !slices.Equal(s.Held(), []string{"b"}) {
		t.Errorf("Held %q, want b alone", s.Held())
	}

	if old := s.Insert(NewVar(token.NoPos, "c", Typ[Int])); old == nil || old.Name() != "c" {
		t.Error("Insert put c in place of the one the scope declares")
	}

	if len(s.Visible()) != 3 || !slices.Equal(found, []string{"b", "c", "a"}) {
		t.Errorf("Visible read %q, want each declaration once", found)
	}
}
