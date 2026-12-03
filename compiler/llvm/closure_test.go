// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"bytes"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/lower"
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

// usesTime holds a program that loads time, a package whose own module
// makes a function value of one of its functions.
const usesTime = `package main

import (
	"fmt"
	"time"
)

func main() {
	fmt.Println(time.Now().Year() > 0)
}`

// TestAdapterLinkage holds the adapter of a named function used as a
// value to its linkage and its name in a program built as snello build
// builds it, its module beside the packages': in an optimized build the
// module's own, so that the optimizer writes it in at a call through
// the value before its loop passes run on the caller, and in a
// package's module named after the package, so that no two functions
// of the binary have one name and a panic's trace passes every one; in
// a debug build, which optimizes nothing, one the modules share, under
// one name.
func TestAdapterLinkage(t *testing.T) {
	for _, c := range []struct {
		debug bool
		want  string
	}{
		{false, "define internal i64 @sn_fnval_sn__double("},
		{true, "define linkonce_odr hidden i64 @sn_fnval_sn__double("},
	} {
		module, _ := emitBuild(t, "closures", closures, Config{Debug: c.debug})
		if !bytes.Contains(module, []byte(c.want)) {
			t.Errorf("debug %v: the program's module has no %q", c.debug, c.want)
		}
	}

	for _, debug := range []bool{false, true} {
		_, packages := emitBuild(t, "time", usesTime, Config{Debug: debug})
		found := 0
		for _, p := range packages {
			for _, line := range strings.Split(string(p.Module), "\n") {
				if !strings.HasPrefix(line, "define ") || !strings.Contains(line, "@"+adapterPrefix) {
					continue
				}

				found++
				owned := strings.HasPrefix(line, "define internal ") && strings.Contains(line, "$"+lower.StdPrefix(p.Path)+"(")
				shared := strings.HasPrefix(line, "define linkonce_odr hidden ") && !strings.Contains(line, "$"+lower.StdPrefix(p.Path))
				if debug && !shared || !debug && !owned {
					t.Errorf("debug %v: the module of %s defines an adapter as %s", debug, p.Path, line)
				}
			}
		}

		if found == 0 {
			t.Errorf("debug %v: no package's module defines an adapter", debug)
		}
	}
}
