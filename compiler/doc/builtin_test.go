// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package doc

import (
	"testing"

	"github.com/snello-lang/snello/compiler/types"
)

// TestBuiltin reads the predeclared names, parsed and never checked:
// Option with its variants, a slice's method among the functions, and
// links that name something.
func TestBuiltin(t *testing.T) {
	p, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}

	if p.Type("Option") == nil || !p.Resolve("Option.Some") {
		t.Error("Option or its variant Some is missing")
	}

	if p.Func("Push") == nil {
		t.Error("the slice method Push is missing")
	}

	for _, b := range p.Broken {
		t.Errorf("%s: [%s] names nothing", b.Pos, b.Name)
	}
}

// TestBuiltinNamesEveryPredeclared holds the file that documents the
// predeclared names to the compiler's universe: every type, trait,
// function and constant the checker predeclares is declared in it, so
// that a name added to the language, Word among the traits, is
// documented where snello doc reads it, or the test says which is not.
func TestBuiltinNamesEveryPredeclared(t *testing.T) {
	p, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range types.Universe.Names() {
		switch types.Universe.Lookup(name).(type) {
		case *types.TypeName: // a type or a trait
			if p.Type(name) == nil {
				t.Errorf("the predeclared type or trait %s is not declared in builtin.snello", name)
			}
		case *types.Builtin, *types.Func:
			if name == "close" || name == "panic" { // kept to be refused, documented in the file's prose and declared nowhere
				continue
			}

			if p.Func(name) == nil {
				t.Errorf("the predeclared function %s is not declared in builtin.snello", name)
			}
		}
	}
}
