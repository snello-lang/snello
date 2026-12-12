// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strings"
	"testing"
)

// lengthDecls are the declarations the length tests' statements use.
const lengthDecls = "package p\n" +
	"const capacity = 4\n" +
	"struct Ring<T, N: int> { slots [N]T?; count int }\n" +
	"func (r mut Ring<T, N>) Push(v T) bool { return r.count < N }\n" +
	"func Sum<N: int>(xs ref [N]f64) f64 { return 0.0 }\n" +
	"func Drain<T, N: int>(r mut Ring<T, N>) int { return N }\n" +
	"func Pair<N: int>(a ref [N]int, b ref [N]int) int { return N }\n"

// TestLength checks the length an instance gives a length parameter:
// its value, its text and its identity, by value.
func TestLength(t *testing.T) {
	a, b := NewLength(1024), NewLength(1024)
	if a.Value() != 1024 || a.String() != "1024" || a.Underlying() != a {
		t.Errorf("NewLength(1024) is %d, written %q", a.Value(), a.String())
	}

	if !Identical(a, b) || Identical(a, NewLength(4)) || Identical(a, Typ[Int]) {
		t.Error("two lengths are identical when their values are, and no other type is a length")
	}

	n := NewTypeParam(NewTypeName(0, "N", nil), 0)
	n.length = true
	shape := NewShapeArray(Typ[Int], n)
	if got := subst(shape, map[*TypeParam]Type{n: NewLength(4)}); !Identical(got, NewArray(Typ[Int], 4)) {
		t.Errorf("[N]int with N given 4 is %s, want [4]int", got)
	}

	if got := subst(shape, nil); !Identical(got, shape) {
		t.Errorf("[N]int with N given nothing is %s, want [N]int", got)
	}
}

// TestLengthParams checks the rule of a length parameter: given as a
// literal, a constant or an expression in parentheses, inferred from an
// array and through a generic type, passed on, used as a value and as
// an array's length, with the zero value of an array it sizes and
// make([N]T, v); and its refusals.
func TestLengthParams(t *testing.T) {
	tests := []struct {
		src  string
		want string // a part of the one error, or "" for none
	}{
		{`r := Ring<byte, 1024>{}; _ = r.Push(1)`, ""},
		{`r := Ring<string, capacity>{}; _ = Drain(mut r)`, ""},
		{`r := Ring<int, (1 << 4)>{}; _ = len(r.slots)`, ""},
		{`xs := [4]f64{}; _ = Sum(ref xs) + Sum<2>(ref [2]f64{1, 2})`, ""},
		{`a := [3]int{}; b := [4]int{}; _ = Pair(ref a, ref b)`, "cannot use"},
		{`r := Ring<byte, int>{}`, "Ring's N is a length: give it a constant int, not int"},
		{`r := Ring<1024, byte>{}`, "Ring's T is a type, not 1024"},
		{`r := Ring<byte, (-1)>{}`, "array length must be a non-negative integer constant, not -1"},
		{`n := 4; r := Ring<byte, n>{}`, "array length must be a non-negative integer constant: n is not constant"},
		{`xs := make([3]int, 7); _ = xs`, ""},
		{`xs := make([3]string, "x")`, "so the element is Copy: string is not"},
		{`xs := make([3]int)`, "make([3]int, v) takes one value"},
	}
	for _, tt := range tests {
		got := checkErrors(t, lengthDecls+"func f() { "+tt.src+" }\n")
		switch {
		case tt.want == "" && len(got) > 0:
			t.Errorf("%s: got %q, want no error", tt.src, got)
		case tt.want != "" && (len(got) == 0 || !strings.Contains(got[0], tt.want)):
			t.Errorf("%s: got %q, want an error containing %q", tt.src, got, tt.want)
		}
	}
}

// TestLengthDecls checks where a length parameter is declared and how
// its name is used in the declaration: bounded by int alone, a value
// in the body and not a constant, an array's length in a type only by
// itself, the zero value of an array it sizes, and passed on.
func TestLengthDecls(t *testing.T) {
	tests := []struct {
		src  string
		want string // a part of the one error, or "" for none
	}{
		{`struct W<N: int> { xs [N][N]int }`, ""},
		{`enum E<N: int> { Some2(xs [N]int); Empty }`, ""},
		{`trait Sized<N: int> { func (s ref Self) Width() int }`, ""},
		{`func f<T, N: int>() [N]T? { return [N]T?{} }`, ""},
		{`func f<N: int>() [N]byte { return [N]byte{} }`, ""},
		{`func f<N: int>() int { k := N * 2; return k }`, ""},
		{`func f<N: int>(r mut Ring<int, N>) int { return Drain(mut r) }`, ""},
		{`struct W<N: u8> { x int }`, "a length parameter is bounded by int alone"},
		{`struct W<N: int + Ord> { x int }`, "a length parameter is bounded by int alone"},
		{`struct W<T: string> { x int }`, "a type parameter is bounded by traits, or by int for a length"},
		{`struct W<T, N: int> { xs [N * 2]T }`, "an array's length in a generic declaration is a length parameter or a constant"},
		{`func f<N: int>() int { const h = N / 2; return h }`, "N is a length each instance gives, not a constant"},
		{`func f<N: int>() { var x N }`, "N is not a type"},
		{`func f<T, N: int>() [N]T { return [N]T{} }`, "[N]T has no zero value: T has none"},
		{`func f<N: int>() [N]int { return [N]int{1} }`, "is written empty, [N]int{}, or made with make([N]int, v)"},
		{`func f<N: int>(r ref Ring<N, N>) {}`, "Ring's T is a type, not the length N"},
	}
	for _, tt := range tests {
		got := checkErrors(t, lengthDecls+tt.src+"\n")
		switch {
		case tt.want == "" && len(got) > 0:
			t.Errorf("%s: got %q, want no error", tt.src, got)
		case tt.want != "" && (len(got) == 0 || !strings.Contains(got[0], tt.want)):
			t.Errorf("%s: got %q, want an error containing %q", tt.src, got, tt.want)
		}
	}
}

// TestLengthIndex checks a constant index into an array a length
// parameter sizes against each instance's length, at the call that
// makes the instance, and leaves one within it alone.
func TestLengthIndex(t *testing.T) {
	src := lengthDecls + "func fifth<N: int>(xs ref [N]int) int { return xs[5] }\n" +
		"func f() int { a := [8]int{}; b := [4]int{}; return fifth(ref a) + fifth(ref b) }\n"
	got := checkErrors(t, src)
	if len(got) != 1 || !strings.Contains(got[0], "fifth<4>: index 5 out of bounds for [4]int") {
		t.Errorf("got %q, want the index refused in fifth<4> alone", got)
	}
}
