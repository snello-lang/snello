// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/internal/backendtest"
)

// TestScalars counts the scalars of IR types through arrays, literal
// structs, named types and vectors, and holds large to more than
// largeScalars of them.
func TestScalars(t *testing.T) {
	e := &Emitter{namedScalars: map[string]int64{"%sn__Grid": 100, "%sn__Pair": 2}}
	for _, c := range []struct {
		typ   string
		want  int64
		large bool
	}{
		{"i64", 1, false}, {"ptr", 1, false}, {"<4 x i32>", 1, false}, {"{}", 0, false},
		{"%sn_string", 3, false}, {"%sn_map", 8, false}, {"%sn__Pair", 2, false},
		{"[64 x i64]", 64, false}, {"[64 x i8]", 64, false}, {"[65 x i8]", 65, true},
		{"[8 x [9 x i8]]", 72, true}, {"[21 x %sn_string]", 63, false}, {"[22 x %sn_string]", 66, true},
		{"{ i1, [63 x i64] }", 64, false}, {"{ i1, [64 x i64] }", 65, true},
		{"%sn__Grid", 100, true}, {"{ i32, %sn__Grid }", 101, true}, {"[2 x { i8, %sn__Pair }]", 6, false},
	} {
		if got := e.scalars(c.typ); got != c.want {
			t.Errorf("scalars(%s) = %d, want %d", c.typ, got, c.want)
		}

		if got := e.large(c.typ); got != c.large {
			t.Errorf("large(%s) = %v, want %v", c.typ, got, c.large)
		}
	}
}

// TestDefinedResult holds a function of a large result to returning
// nothing and taking the memory to write it in first, and any other to
// its own result and parameters.
func TestDefinedResult(t *testing.T) {
	e := &Emitter{}
	params := []string{"ptr %env", "i64 %a0"}
	if result, list := e.definedResult(false, "i64", params); result != "i64" || !slices.Equal(list, params) {
		t.Errorf("a small result: %s (%v)", result, list)
	}

	result, list := e.definedResult(true, "[100 x i64]", params)
	if want := []string{"ptr sret([100 x i64]) align 8 " + intoParam, "ptr %env", "i64 %a0"}; result != "void" || !slices.Equal(list, want) {
		t.Errorf("a large result: %s (%v), want void (%v)", result, list, want)
	}
}

// TestLargeValueIR holds the IR of a large array, 100 words, to memory:
// zeroed with memset, copied with memcpy, passed as an address and
// returned into its caller's memory, with no load, store, insertvalue
// or extractvalue of the whole; and an array of 64 words to the
// aggregate value it was, unchanged.
func TestLargeValueIR(t *testing.T) {
	ir := emitSource(t, `package main
func give(k int) [100]int { var a [100]int; a[k] = k; return a }
func take(a [100]int, k int) int { b := a; b[k] = 1; return a[k] + b[k] }
func small(k int) [64]int { var a [64]int; a[k] = k; return a }
func main() { k := len("abc"); g := give(k); s := small(k); print(take(g, k), s[k], Some(g).IsSome()) }
`)
	for _, want := range []string{
		"define internal void @sn__give(ptr sret([100 x i64]) align 8 " + intoParam + ", i64 %a0)",
		"call void @sn__give(ptr sret([100 x i64]) align 8 %s",
		"define internal i64 @sn__take(ptr %a0, i64 %a1)",
		"call void @llvm.memset.p0.i64(",
		"call void @llvm.memcpy.p0.p0.i64(",
		"define internal [64 x i64] @sn__small(i64 %a0)",
		"store [64 x i64] zeroinitializer",
	} {
		if !strings.Contains(ir, want) {
			t.Errorf("the module has no %q", want)
		}
	}

	whole := regexp.MustCompile(`(load|store|insertvalue|extractvalue|call|ret|phi|select) [^\n]*\[100 x i64\] [%z@]`)
	if found := whole.FindAllString(ir, -1); len(found) > 0 {
		t.Errorf("the large array is a value in %d instructions, the first %q", len(found), found[0])
	}
}

// TestLargeValueCopies counts the whole copies of a large array, 800
// bytes, each function makes: a callee takes the caller's copy for its
// parameter and copies it no more; a variable := a call's result takes
// the result's slot; and an Arc's last handle drops the value in its
// cell, with no copy out of it first.
func TestLargeValueCopies(t *testing.T) {
	ir := emitSource(t, `package main
import "sync"
func give(k int) [100]int { var a [100]int; a[k] = k; return a }
func take(a [100]int, k int) int { b := a; b[k] = 1; return a[k] + b[k] }
func shared(k int) int { s := sync.NewArc(give(k)); t := s.Clone(); return len(s.Get()) + len(t.Get()) }
func main() { k := len("abc"); g := give(k); print(take(g, k), Some(g).IsSome(), shared(k)) }
`)
	copies := regexp.MustCompile(`memcpy[^\n]*i64 800,`)
	for name, want := range map[string]int{
		"sn__take":   1, // b := a, the parameter itself not copied
		"sn__shared": 0, // give's result passed on to NewArc as it is
		"sn_main":    3, // g copied for take, which leaves g, and for Some, whose copy is written into the option; g := give(k) copies nothing
		"sn_sn_g11sn_sync_Arc_array_100_int_Drop": 0,
	} {
		if got := len(copies.FindAllString(irFunction(t, ir, name), -1)); got != want {
			t.Errorf("%s copies the array %d times, want %d", name, got, want)
		}
	}
}

// TestIRBytesMatchLLVM holds irBytes to LLVM's own layout: for every
// named type a program's module defines, from programs of arrays,
// enums, options, structs of an Align attribute and vectors, and for
// literal types of each kind, the size irBytes gives is the one clang
// folds getelementptr from null to. A copy or a fill of the wrong size
// would write past a value or leave part of it.
func TestIRBytesMatchLLVM(t *testing.T) {
	if _, err := exec.LookPath(Compiler()); err != nil {
		t.Skip("no clang")
	}

	literals := []string{"i1", "i16", "{ i8, i64 }", "{ i1, [3 x i8] }", "[5 x { i32, i8 }]", "{ i8, <16 x i8> }", "{ ptr, [65 x i8], i1 }", "{}"}
	def := regexp.MustCompile(`(?m)^(%[\w.$-]+) = type (.+)$`)
	for _, name := range []string{"large-values", "aligned", "simd-values"} {
		src, err := os.ReadFile(filepath.Join(backendtest.Shared, name+".snello"))
		if err != nil {
			t.Fatal(err)
		}

		ir := emitSource(t, string(src))
		e := &Emitter{namedBytes: map[string]int64{}, naturalAligns: map[string]int64{}, namedAligns: map[string]int64{}}
		var module strings.Builder
		for _, line := range strings.Split(ir, "\n") {
			if strings.HasPrefix(line, "target ") {
				module.WriteString(line + "\n")
			}
		}

		typesOf := append([]string{}, literals...)
		for _, m := range def.FindAllStringSubmatch(ir, -1) {
			module.WriteString(m[0] + "\n")
			e.namedBytes[m[1]] = e.irBytes(m[2])
			e.naturalAligns[m[1]] = e.naturalAlign(m[2])
			typesOf = append(typesOf, m[1])
		}

		for i, typ := range typesOf {
			fmt.Fprintf(&module, "@s%d = global i64 ptrtoint (ptr getelementptr (%s, ptr null, i32 1) to i64)\n", i, typ)
		}

		cmd := exec.Command(Compiler(), "-Wno-override-module", "-O1", "-S", "-emit-llvm", "-x", "ir", "-", "-o", "-")
		cmd.Stdin = strings.NewReader(module.String())
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}

		folded := map[int]int64{}
		for _, m := range regexp.MustCompile(`(?m)^@s(\d+) = .*global i64 (\d+)`).FindAllStringSubmatch(string(out), -1) {
			i, _ := strconv.Atoi(m[1])
			folded[i], _ = strconv.ParseInt(m[2], 10, 64)
		}

		for i, typ := range typesOf {
			want, ok := folded[i]
			if !ok {
				t.Errorf("%s: clang did not fold the size of %s", name, typ)
				continue
			}

			if got := e.irBytes(typ); got != want {
				t.Errorf("%s: irBytes(%s) = %d, clang's is %d", name, typ, got, want)
			}
		}
	}
}
