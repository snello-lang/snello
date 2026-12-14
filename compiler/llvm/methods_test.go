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

// TestSearchBodies holds the predeclared methods written in Snello to
// calls of builtin's functions, each call to its own, with no function
// of the runtime's behind them; SplitOnce to the search alone, whose
// offset the two views are made of; and the module to the bodies its
// program calls, and no other.
func TestSearchBodies(t *testing.T) {
	out := emitSource(t, `package main
func main() {
	s := "key=value, other=thing"
	b := s.Bytes()
	at := s.Index("=") ?? -1
	last := s.LastIndex("=") ?? -1
	once := s.SplitOnce("=").IsSome()
	few := len(s.SplitN(",", 2))
	every := len(s.SplitAfter(","))
	found := b.Find("other".Bytes()) ?? -1
	first := b.Index(ref 'k') ?? -1
	print(at, last, once, few, every, found, first, s.Contains("thing"), s.Count("e"), s.ReplaceAll("=", ":"))
}`)
	body := irFunction(t, out, "sn_main")
	for _, call := range []string{
		"@sn_builtin_stringIndex(",
		"@sn_builtin_stringLastIndex(",
		"@sn_builtin_stringSplitN(",
		"@sn_builtin_find(",
		"@sn_builtin_indexByte(",
		"@sn_builtin_stringContains(",
		"@sn_builtin_stringCount(",
		"@sn_builtin_stringReplace(",
	} {
		if !strings.Contains(body, "call ") || !strings.Contains(body, call) {
			t.Errorf("main does not call %s:\n%s", call, body)
		}
	}

	if n := strings.Count(body, "@sn_builtin_stringIndex("); n != 2 { // Index, and SplitOnce's search
		t.Errorf("main calls builtin's stringIndex %d times, want 2, for Index and for SplitOnce", n)
	}

	if n := strings.Count(body, "@sn_builtin_stringSplitN("); n != 2 { // SplitN and SplitAfter
		t.Errorf("main calls builtin's stringSplitN %d times, want 2, for SplitN and for SplitAfter", n)
	}

	for _, gone := range []string{"@sn_string_index(", "@sn_string_contains(", "@sn_split_once(", "@sn_bytes_find(", "@sn_split_n(", "@sn_string_replace("} {
		if strings.Contains(out, gone) {
			t.Errorf("the module names %s, a function the runtime no longer has", gone)
		}
	}

	for _, unreached := range []string{"@sn_builtin_stringSplit(", "@sn_builtin_stringIndexByte(", "@sn_builtin_split("} {
		if strings.Contains(out, unreached) {
			t.Errorf("the module holds %s, a body its program does not call", unreached)
		}
	}
}

// TestSplitShape holds each split method to the count and the flag
// builtin's splitN takes for it: SplitN its own count and no separator
// kept, SplitAfter every piece and SplitAfterN its count, each piece
// keeping its separator.
func TestSplitShape(t *testing.T) {
	sep, count := value{"%sn_string", "%sep"}, value{"i64", "%n"}
	for _, c := range []struct {
		name     string
		args     []value
		n, after string
	}{
		{"SplitN", []value{sep, count}, "%n", "false"},
		{"SplitAfter", []value{sep}, maxInt, "true"},
		{"SplitAfterN", []value{sep, count}, "%n", "true"},
	} {
		n, after := splitShape(c.name, c.args)
		if n.s != c.n || after.s != c.after {
			t.Errorf("%s: count %s and after %s, want %s and %s", c.name, n.s, after.s, c.n, c.after)
		}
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
