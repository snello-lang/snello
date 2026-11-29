// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package lower

import (
	"testing"

	"github.com/snello-lang/snello/compiler/ast"
)

// TestReached reaches what main calls, through closures, generic bodies
// and package variables, and every method of a type a reached body holds
// a value of, which a trait, an operator or a backend may call with no
// body naming it; a package function no reached body names, and the
// methods of a type no reached code makes, are left out.
func TestReached(t *testing.T) {
	f, info := checkSource(t, `package main
trait Shape {
	func (s ref Self) Area() int
}
struct Box {
	w int
}
func (b ref Box) Area() int { return b.w * b.w }
func (b ref Box) Grow() int { return b.w + 1 }
func (b ref Box) Unused() int { return 0 }
func (b ref Box) String() string { return "box" }
func helper() int { return 1 }
func viaClosure() int { return 2 }
func viaGeneric() int { return 3 }
func viaVar() int { return 4 }
func orphan() int { return orphanCallee() }
func orphanCallee() int { return 5 }
struct Ghost {
	n int
}
func (g ref Ghost) Haunt() int { return g.n }
func makeGhost() Ghost { return Ghost{n: 1} }
func twice<T>(x T) int { return viaGeneric() }
var start = viaVar()
func main() {
	b := Box{w: 2}
	f := func() int { return viaClosure() }
	print(helper(), f(), twice(1), b.Grow(), start)
}`)
	reached := Reached(info, nil, []*ast.File{f})
	names := map[string]bool{}
	for fn := range reached {
		names[fn.Name()] = true
	}

	for _, want := range []string{"main", "helper", "viaClosure", "twice", "viaGeneric", "viaVar", "Grow", "Area", "String", "Unused"} {
		if !names[want] {
			t.Errorf("%s is not reached", want)
		}
	}

	for _, unwanted := range []string{"orphan", "orphanCallee", "makeGhost", "Haunt"} {
		if names[unwanted] {
			t.Errorf("%s is reached", unwanted)
		}
	}
}

// TestReachedWithoutMain prunes nothing for a package with no main.
func TestReachedWithoutMain(t *testing.T) {
	f, info := checkSource(t, `package lib
func Helper() int { return 1 }`)
	if reached := Reached(info, nil, []*ast.File{f}); reached != nil {
		t.Errorf("a package without main reaches %d functions, want nil, which prunes nothing", len(reached))
	}
}
