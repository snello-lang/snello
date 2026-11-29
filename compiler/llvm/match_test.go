// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"strings"
	"testing"
)

// matches matches variants with their payloads, literals with a
// wildcard, binds a tuple and an option with if, and matches on a type
// parameter.
const matches = `package main

import "fmt"

enum Shape { Dot; Line(int); Box(int, int) }

func area(s ref Shape) int {
	return match s {
		Dot => 0,
		Line(n) => *n,
		Box(w, h) => *w * *h,
	}
}

func word(n int) string {
	return match n {
		1 => "one",
		2 => "two",
		_ => "many",
	}
}

func show<T>(v ref T) string {
	return match T {
		int => "int",
		string => "string",
		_ => "other",
	}
}

func main() {
	shapes := []Shape{Dot, Line(4), Box(2, 3)}
	for _, s := range shapes {
		fmt.Printf("%d ", area(s))
	}
	fmt.Println(word(1), word(2), word(9))
	if (k, v) := "a=b".SplitOnce("=") {
		fmt.Println(k, v)
	}
	if n := "x".Index("y") {
		fmt.Println("found", n)
	} else {
		fmt.Println("none")
	}
	fmt.Println(show(ref 1), show(ref "s"), show(ref 1.5))
}`

// TestMatch runs a match on variants with their payloads, on literals
// with a wildcard, an if that binds a tuple and one that binds an
// option, and a match on a type parameter, in both builds; and holds the
// match on a type to the one arm its instance takes: the int instance
// has no test and no panic of an arm missed.
func TestMatch(t *testing.T) {
	runBuilds(t, "matches", matches, "0 4 6 one two many\na b\nnone\nint string other\n")
	body := irFunction(t, emitSource(t, matches), "sn__show_int")
	if strings.Contains(body, "br i1") || strings.Contains(body, "sn_panic") {
		t.Errorf("the int instance of a match on T tests or panics:\n%s", body)
	}
}
