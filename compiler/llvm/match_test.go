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

// A match on a field's name is decided for each copy of the loop when
// the program is compiled, as the checker decides it: the arm a field's
// name takes is the only one written, so a function only the blank
// field calls is made for the blank field's type alone, and no name is
// compared while the program runs.
func TestNameArm(t *testing.T) {
	const src = `package main

import "fmt"

struct Header { Tag u8; _ u16; Size u32 }

func padding<T>() int { return match T { u16 => 2, _ => 0 } }

func count<T>() int {
	return match T {
		struct => {
			n := 0
			for f := range fields(T) {
				n += match f.name {
					"_" => padding<f.type>(),
					"Tag" | "Size" => 1,
					_ => 100,
				}
			}

			n
		},
		_ => 0,
	}
}

func main() { fmt.Println(count<Header>()) }
`
	module, err := emit(t, "names", src, Config{})
	if err != nil {
		t.Fatal(err)
	}

	ir := string(module)
	if !strings.Contains(ir, "@sn__padding_u16(") {
		t.Error("padding<u16> is not written for the blank field")
	}

	for _, unwritten := range []string{"@sn__padding_u8(", "@sn__padding_u32("} {
		if strings.Contains(ir, unwritten) {
			t.Errorf("%s is written, though no field's name takes its arm", unwritten)
		}
	}

	if strings.Contains(ir, "@sn_string_eq") || strings.Contains(ir, "@memcmp") {
		t.Error("a field's name is compared while the program runs")
	}
}

// A decided arm that binds the name is given the copy's name, so the
// backend decides every match on a name the checker decides, and
// writes no arm the checker never walked.
func TestNameArmBinds(t *testing.T) {
	const src = `package main

import "fmt"

struct S { Label string; _ u16 }

func size<T>() int { return match T { u16 => 2, _ => refuse("only the blank field's type is sized") } }

func count<T>() int {
	return match T {
		struct => {
			n := 0
			for f := range fields(T) {
				n += match f.name {
					"_" => size<f.type>(),
					name => len(name),
				}
			}

			n
		},
		_ => 0,
	}
}

func main() { fmt.Println(count<S>()) }
`
	module, err := emit(t, "binds", src, Config{})
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(string(module), "@sn__size_string(") {
		t.Error("size<string> is written, though the checker decided no field takes that arm")
	}

	for _, debug := range []bool{false, true} {
		if out, stderr, code := run(t, "binds", src, debug); out != "7\n" || code != 0 {
			t.Errorf("debug %v: printed %q, exit %d, %s; want 7", debug, out, code, stderr)
		}
	}
}
