// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"regexp"
	"testing"
)

// traitValues holds two types in a slice of a trait, one with the
// trait's default method and one with its own.
const traitValues = `package main

import "fmt"

trait Shape {
	func (s ref Self) Area() int
	func (s ref Self) Name() string { return "shape".Clone() }
}

struct Square impl Shape { side int }

func (s ref Square) Area() int { return s.side * s.side }

struct Rect impl Shape { w int; h int }

func (r ref Rect) Area() int { return r.w * r.h }

func (r ref Rect) Name() string { return "rect".Clone() }

func total(xs ref []Shape) int {
	n := 0
	for _, x := range xs {
		n += x.Area()
	}
	return n
}

func main() {
	shapes := []Shape{Square{side: 3}, Rect{w: 2, h: 5}}
	for _, s := range ref shapes {
		fmt.Println(s.Name(), s.Area())
	}
	fmt.Println(total(ref shapes))
}`

// traitTable matches a table of a type's methods as a trait value, a
// type of the program's own named in the program's space after its
// name's length.
var traitTable = regexp.MustCompile(`(?m)^@sn__\d+(\w+)_as_Shape_tab = internal constant \[3 x ptr\] \[ptr @sn__\w+_as_Shape_drop, ptr @sn__\w+_as_Shape_Area, ptr @sn__\w+_as_Shape_Name\]`)

// TestTraitValues holds the module to one table per type and trait, its
// drop first and then the trait's methods in order, a default method's
// included. The corpus's traits program runs calls through them.
func TestTraitValues(t *testing.T) {
	var types []string
	for _, m := range traitTable.FindAllStringSubmatch(emitSource(t, traitValues), -1) {
		types = append(types, m[1])
	}

	if len(types) != 2 || types[0] != "Square" || types[1] != "Rect" {
		t.Errorf("tables for %v, want one for Square and one for Rect", types)
	}
}
