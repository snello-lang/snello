// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"strings"
	"testing"
)

// closures holds a program that returns a closure capturing a number
// by copy, passes it and a named function as function values, and calls
// a closure that borrows a string.
const closures = `package main

import "fmt"

func adder(n int) func(int) int { return func(x int) int { return x + n } }

func apply(f func(int) int, x int) int { return f(x) }

func double(x int) int { return x * 2 }

func main() {
	add := adder(3)
	name := "ann".Clone()
	greet := func() string { return "hi " + name }
	fmt.Println(add(4), apply(add, 10), apply(double, 5), greet())
}`

// TestClosures holds func literals and function values to their shape:
// each closure is a function of its own over its environment, named
// after the function that writes it, and a named function used as a
// value is called through a wrapper of the same shape. The corpus's
// closures program runs them.
func TestClosures(t *testing.T) {
	ir := emitSource(t, closures)
	for _, fn := range []string{"sn__adder$func1", "sn_main$func1", "sn_fnval_sn__double"} {
		if !strings.Contains(ir, " @"+fn+"(ptr %env") {
			t.Errorf("no function @%s over an environment", fn)
		}
	}
}
