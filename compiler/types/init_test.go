// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"testing"

	"github.com/snello-lang/snello/compiler/parser"
)

// TestInit tells, for each form a package variable's value takes, how
// the variable gets it: none, a value the binary holds as it is, a
// literal or an array or a struct of literals, a field left out taking
// its default, or a value made on first use, which anything else is, a
// constant's name or an expression of one, a slice, a call, an array or
// a struct with such a part, and every name one call gives values to.
func TestInit(t *testing.T) {
	const src = `package p
struct Point { x int; y int = 2 }
struct Pair { a Point; b Point }
const Count = 3
const Label = "n"
var none int
var number = 7
var negative = -7
var parenthesized = (7)
var folded = Count * 2 + 1
var text = Label
var flag = true
var table = [3]int{1, -2, 3}
var counted = [3]int{1, -2, Count}
var nested = [2][2]int{[2]int{1, 2}, [2]int{3, 4}}
var point = Point{x: 1}
var both = Point{x: 1, y: Count}
var pair = Pair{a: Point{x: 1}, b: Point{x: 2, y: 3}}
var points = [2]Point{Point{x: 1}, Point{x: 2}}
var slice = []int{1, 2}
var call = count()
var mixed = [2]int{1, count()}
var field = Point{x: count()}
var inner = Pair{a: Point{x: count()}, b: Point{x: 1}}
var first, second = two()
func count() int { return Count }
func two() (int, int) { return (1, 2) }
`
	f, file, err := parser.ParseFile("p.snello", []byte(src))
	if err != nil {
		t.Fatal(err)
	}

	pkg, err := (&Config{Standard: true}).Check("p", file, f, &Info{})
	if err != nil {
		t.Fatal(err)
	}

	for init, names := range map[Init][]string{
		InitNone:   {"none"},
		InitStatic: {"number", "negative", "parenthesized", "flag", "table", "nested", "point", "pair", "points"},
		InitMade:   {"folded", "text", "counted", "both", "slice", "call", "mixed", "field", "inner", "first", "second"},
	} {
		for _, name := range names {
			v, ok := pkg.Scope().Lookup(name).(*Var)
			if !ok {
				t.Fatalf("%s is no variable of the package", name)
			}

			if got := pkg.Init(v); got != init {
				t.Errorf("%s gets its value by %d, want %d", name, got, init)
			}
		}
	}
}
