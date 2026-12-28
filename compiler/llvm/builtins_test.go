// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"regexp"
	"strings"
	"testing"
)

// subSlices takes a sub-string and a sub-slice, each with and without an
// end; boundChanges slices a value that a bound replaces, through a mut
// borrow, with one of a single element, before the slice is taken.
const (
	subSlices = `package main
import "os"
func main() {
	s := os.Args[0].Clone()
	xs := []int{1, 2, 3}
	n := len(os.Args)
	print(s[n:].Len(), s[0:n].Len(), len(xs[n:]), len(xs[0:n]))
}
`
	boundChanges = `package main

func cut(s mut string) int {
	*s = "a".Clone()
	return 4
}

func shrink(xs mut []int) int {
	*xs = []int{7}
	return 4
}

func main() {
	s := "hello".Clone()
	xs := []int{1, 2, 3, 4, 5}
	FORM
	print(len(xs), s.Len())
}
`
)

// builtinCall writes replace(mut place, v) through the place's address,
// taken first: the new value is built, then the old one loaded out and
// the new one stored in, so the place is never empty.
func TestReplace(t *testing.T) {
	body := irFunction(t, emitSource(t, `package main
struct Box { name string }
func main() { b := Box{name: "a".Clone()}; old := replace(mut b.name, "b".Clone()); print(old, b.name) }`), "sn_main")
	gep := strings.Index(body, " = getelementptr inbounds %Box")
	if gep < 0 {
		t.Fatalf("main takes no address of the field:\n%s", body)
	}

	p := body[strings.LastIndex(body[:gep], "%"):gep] // the address's name
	load := strings.Index(body, "load %sn_string, ptr "+p+",")
	if load < gep {
		t.Fatalf("main does not load the old value through %s:\n%s", p, body)
	}

	line := body[load:]
	line = line[strings.Index(line, "\n")+1:]
	if !strings.HasPrefix(strings.TrimSpace(line), "store %sn_string") || !strings.Contains(line[:strings.Index(line, "\n")], "ptr "+p+",") {
		t.Errorf("main does not store the new value through %s right after loading the old one:\n%s", p, body)
	}
}

// refusedSlice is a debug build's refusal of a slice expression: the last
// of its tests, for the negative length of a slice released, and the
// block a failed one goes to, which calls the runtime and does not
// return.
var refusedSlice = regexp.MustCompile(`icmp slt i64 %\S+, 0[^\n]*\n[^\n]*or i1 [^\n]*\n[^\n]*br i1 [^\n]*label %slice\.bad[^\n]*\n+slice\.bad\S*:\n[^\n]*@sn_slice_sub\([^\n]*\n\s*unreachable`)

// TestSliceInline writes a slice expression in a release build in
// place, tested against the length and ending in sn_slice_bounds. A debug
// build also checks that the value was not released: a string's through
// the runtime, and a slice's in place, the runtime called on the path
// that fails alone.
func TestSliceInline(t *testing.T) {
	body := irFunction(t, emitSource(t, subSlices), "sn_main")
	if strings.Contains(body, "@sn_substr(") || strings.Contains(body, "@sn_slice_sub(") || strings.Count(body, "call void @sn_slice_bounds(") != 4 {
		t.Errorf("a release build's slicing is not written in place with its four checks:\n%s", body)
	}

	debug, err := emit(t, "slices", subSlices, Config{Debug: true})
	if err != nil {
		t.Fatal(err)
	}

	body = irFunction(t, string(debug), "sn_main")
	if !strings.Contains(body, "@sn_substr(") {
		t.Errorf("a debug build's slicing of a string does not go through the runtime:\n%s", body)
	}

	calls := strings.Count(body, "@sn_slice_sub(")
	if calls == 0 || len(refusedSlice.FindAllString(body, -1)) != calls {
		t.Errorf("a debug build does not test every slicing of a slice in place, a negative length among the tests, and call the runtime for one that fails alone:\n%s", body)
	}
}

// TestSliceBoundChanges holds a slice expression whose bound replaces
// the value sliced to the value as it is once the bounds are known: the
// length is read after them, so a bound past the new length panics in
// both builds and no view reaches past the new block.
func TestSliceBoundChanges(t *testing.T) {
	for name, c := range map[string]struct{ form, says string }{
		"string-both": {"t := s[0:cut(mut s)]; print(t)", "slice bounds out of range [:4] with length 1"},
		"string-high": {"t := s[:cut(mut s)]; print(t)", "slice bounds out of range [:4] with length 1"},
		"string-low":  {"t := s[cut(mut s):]; print(t)", "slice bounds out of range [4:1]"},
		"slice-both":  {"ys := xs[0:shrink(mut xs)]; print(len(ys))", "slice bounds out of range [:4] with length 1"},
		"slice-high":  {"ys := xs[:shrink(mut xs)]; print(len(ys))", "slice bounds out of range [:4] with length 1"},
		"slice-low":   {"ys := xs[shrink(mut xs):]; print(len(ys))", "slice bounds out of range [4:1]"},
	} {
		src := strings.Replace(boundChanges, "FORM", c.form, 1)
		for _, debug := range []bool{false, true} {
			_, stderr, code := run(t, name, src, debug)
			if code != 2 || !strings.Contains(stderr, c.says) {
				t.Errorf("%s, debug %v: exit %d, stderr %q, want a panic saying %q", name, debug, code, stderr, c.says)
			}
		}
	}
}

// TestArraySliceBounds holds a slice of an array, bounds computed as the
// program runs, to its length in both builds: past it, below the low
// bound or below zero, the program stops with a slice's own message and
// reads nothing past the array.
func TestArraySliceBounds(t *testing.T) {
	for name, c := range map[string]struct{ form, says string }{
		"array-past":    {"v := ref a[1:n+4]; print(len(v))", "slice bounds out of range [:5] with length 4"},
		"array-crossed": {"v := ref a[n+2:n]; print(len(v))", "slice bounds out of range [3:1]"},
		"array-low":     {"v := ref a[n-2:]; print(len(v))", "slice bounds out of range [-1:]"},
	} {
		src := "package main\nimport \"os\"\nfunc main() {\n\tvar a [4]int\n\tn := len(os.Args)\n\t" + c.form + "\n}\n"
		for _, debug := range []bool{false, true} {
			_, stderr, code := run(t, name, src, debug)
			if code != 2 || !strings.Contains(stderr, c.says) {
				t.Errorf("%s, debug %v: exit %d, stderr %q, want a panic saying %q", name, debug, code, stderr, c.says)
			}
		}
	}
}

// make([N]T, v) is written as a loop storing v into each slot, of the
// length the instance gives, and an instance's symbol names its length,
// so two lengths of one generic function are two functions.
func TestMakeArray(t *testing.T) {
	out := emitSource(t, `package main
func fill<N: int>(v byte) [N]byte { return make([N]byte, v) }
func main() { a := fill<3>('a'); b := fill<5>('b'); print(len(a), len(b)) }`)
	three, five := irFunction(t, out, "sn__fill_len3"), irFunction(t, out, "sn__fill_len5")
	for _, body := range []string{three, five} {
		if !strings.Contains(body, "fill.cond") || !strings.Contains(body, "store i8 ") {
			t.Errorf("make([N]byte, v) is not a loop storing v:\n%s", body)
		}
	}

	if !strings.Contains(three, "icmp slt i64 %") || !strings.Contains(three, ", 3") || !strings.Contains(five, ", 5") {
		t.Errorf("the loops do not run to each instance's length:\n%s\n%s", three, five)
	}
}
