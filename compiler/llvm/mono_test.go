// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import "testing"

// instances calls a generic function and a generic type's method at
// two type arguments each.
const instances = `package main

import "fmt"

struct Pair<T> { a T; b T }

func (p ref Pair<T>) First() ref T { return ref p.a }

func larger<T: Ord>(a ref T, b ref T) bool { return a.Cmp(b) == Greater }

func main() {
	ints := Pair<int>{a: 2, b: 1}
	words := Pair<string>{a: "a".Clone(), b: "b".Clone()}
	fmt.Println(larger(ref ints.a, ref ints.b), larger(ref words.a, ref words.b), *ints.First(), *words.First())
}`

// TestInstances writes one instance of a generic function or method
// per type argument, each named by it. The corpus's generics program
// runs them.
func TestInstances(t *testing.T) {
	ir := emitSource(t, instances)
	for _, fn := range []string{"sn__larger_int", "sn__larger_string", "sn_sn_g4Pair_int_First", "sn_sn_g4Pair_string_First"} {
		irFunction(t, ir, fn)
	}
}
