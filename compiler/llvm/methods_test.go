// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"fmt"
	"strings"
	"testing"
)

// slicePieces copies every length from none to twenty, past the
// sixteen bytes a piece's two fixed moves take, into a slice that holds
// it and one that holds three; moves an overlapping range to the start;
// extends a slice with room twice; and copies into a view.
const slicePieces = `package main

import "fmt"

func main() {
	for n := 0; n <= 20; n++ {
		src := []byte{}
		for i := 0; i < n; i++ {
			src.Push(byte(i + 1))
		}

		dst := make([]byte, 20)
		short := make([]byte, 3)
		fmt.Println(n, dst.Copy(ref src), dst, short.Copy(ref src), short)
	}

	xs := []int{0, 1, 2, 3, 4, 5, 6, 7}
	xs.CopyWithin(2, 7)
	fmt.Println(xs)
	room := make([]int, 0, 16)
	room.Extend(ref xs)
	room.Extend(ref xs)
	fmt.Println(room, cap(room))
	views := []int{1, 2, 3, 4}
	v := mut views[0:2]
	fmt.Println(v.Copy(ref xs), views)
}
`

// stringMethod writes Runes as a call of the runtime's sn_runes into a
// slice.
func TestStringRunes(t *testing.T) {
	body := irFunction(t, emitSource(t, `package main
func main() { rs := "añ".Runes(); print(len(rs)) }`), "sn_main")
	if !strings.Contains(body, "call void @sn_runes(") {
		t.Errorf("Runes is not written as sn_runes:\n%s", body)
	}
}

// TestSliceGrowthCold holds the runtime calls by which Push and Extend
// grow a slice to noinline cold, and no other call of the program.
func TestSliceGrowthCold(t *testing.T) {
	body := irFunction(t, emitSource(t, `package main
func main() {
	xs := []int{}
	ys := []int{1}
	xs.Push(len(ys))
	xs.Extend(ref ys)
	print(len(xs))
}`), "sn_main")
	cold := map[string]bool{"@sn_slice_push(": false, "@sn_slice_reserve(": false}
	for _, line := range strings.Split(body, "\n") {
		marked := strings.Contains(line, coldCallAttrs)
		growth := false
		for name := range cold {
			if strings.Contains(line, name) {
				growth = true
				cold[name] = marked
			}
		}

		if marked && !growth {
			t.Errorf("a call other than a slice's growth is cold: %s", line)
		}
	}

	for name, marked := range cold {
		if !marked {
			t.Errorf("the call of %s is not cold:\n%s", name, body)
		}
	}
}

// TestSlicePieces runs Copy at every length of a piece and past it,
// CopyWithin over an overlap, Extend into room it has and Copy into a
// view, in both builds.
func TestSlicePieces(t *testing.T) {
	var want strings.Builder
	for n := 0; n <= 20; n++ {
		dst := make([]byte, 20)
		short := make([]byte, 3)
		for i := 0; i < n; i++ {
			dst[i] = byte(i + 1)
			if i < len(short) {
				short[i] = byte(i + 1)
			}
		}

		fmt.Fprintln(&want, n, n, dst, min(n, len(short)), short)
	}

	want.WriteString("[2 3 4 5 6 5 6 7]\n[2 3 4 5 6 5 6 7 2 3 4 5 6 5 6 7] 16\n2 [2 3 3 4]\n")
	runBuilds(t, "pieces", slicePieces, want.String())
}

// TestSliceMethodPanics holds each slice method a program can misuse to
// a panic in both builds, with its message, and in a debug build the
// line of the call: a Grow past the elements a block can count, one
// whose length and count pass the largest int, a Grow and an Extend on
// a view, and a CopyWithin of a range a slice expression could not
// take. A Grow that wrapped would leave a capacity larger than its
// block and every later Push writing past it.
func TestSliceMethodPanics(t *testing.T) {
	for name, c := range map[string]struct{ call, says string }{
		"grow-past-block":   {"xs.Grow(2305843009213693952)", "growslice: cap out of range"},
		"grow-past-int":     {"xs.Grow(9223372036854775807)", "growslice: cap out of range"},
		"grow-view":         {"grow(mut xs[0:1])", "Grow on a sub-slice"},
		"extend-view":       {"extend(mut xs[0:1], ref ys)", "Extend on a sub-slice"},
		"copywithin-order":  {"xs.CopyWithin(1, 0)", "slice bounds out of range [1:0]"},
		"copywithin-length": {"xs.CopyWithin(0, 3)", "slice bounds out of range [:3] with length 2"},
	} {
		src := "package main\n\nfunc grow(v mut []int) { v.Grow(4) }\n\nfunc extend(v mut []int, ys ref []int) { v.Extend(ys) }\n\nfunc main() {\n\txs := []int{1, 2}\n\tys := []int{3}\n\t" + c.call + "\n\tfor i := 0; i < 64; i++ {\n\t\txs.Push(i)\n\t}\n\tprint(len(xs), len(ys))\n}\n"
		for _, debug := range []bool{false, true} {
			_, stderr, code := run(t, name, src, debug)
			if code != 2 || !strings.Contains(stderr, c.says) {
				t.Errorf("%s, debug %v: exit %d, stderr %q, want a panic saying %q", name, debug, code, stderr, c.says)
			}

			if debug && !strings.Contains(stderr, name+".snello:10") {
				t.Errorf("%s: the trace %q does not name the call's line", name, stderr)
			}
		}
	}
}
