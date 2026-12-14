// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strconv"
	"strings"
	"testing"
)

// implicitDecls declares types whose every method the compiler calls on
// its own, Eq, Hash, Cmp, Clone, String, Drop and Next, reaches a refuse
// for any lane type but f64, a struct deriving them from such a field,
// and one printed field by field.
const implicitDecls = `package p

import (
	"fmt"
)

func only<T: Copy>(v T) T {
	return match T {
		f64 => v,
		_ => refuse("Box works on f64 alone"),
	}
}

struct Box<T: Copy> impl Eq, Hash, Ord, Clone, fmt.Stringer {
	v T
}

func (a ref Box<T>) Eq(b ref Box<T>) bool { _ = only<T>(a.v); return true }
func (a ref Box<T>) Hash() u64 { _ = only<T>(a.v); return 1 }
func (a ref Box<T>) Cmp(b ref Box<T>) Ordering { _ = only<T>(a.v); return Equal }
func (a ref Box<T>) Clone() Box<T> { return Box<T>{v: only<T>(a.v)} }
func (a ref Box<T>) String() string { _ = only<T>(a.v); return "box" }

struct Owned<T: Copy> impl Drop {
	v T
}

func (o mut Owned<T>) Drop() { _ = only<T>(o.v) }

struct Count<T: Copy> {
	v T
	left int
}

func (c mut Count<T>) Next() T? {
	if c.left == 0 {
		return None
	}

	c.left--
	return Some(only<T>(c.v))
}

struct Held impl Eq, Hash, Ord, Clone {
	b Box<int>
}

struct Shown {
	b Box<int>
}

struct Outer {
	o Owned<int>
}

func same<T: Eq>(x ref T, y ref T) bool { return Some(x) == Some(y) }
func sorted<T: Ord>(xs mut []T) { xs.Sort() }
func show<T: fmt.Stringer>(v ref T) { fmt.Println(v) }
func made<T: Copy>(v T) Owned<T> { return Owned<T>{v: v} }

`

// TestImplicitCalls refuses a program where a method the compiler calls
// on its own reaches a refuse, as one called by name is refused, at the
// line of what calls it: a comparison of the type and of what holds it,
// a search, a key of a map, a sort, a clone, a print, a value made and
// dropped, and a range over an iterator, directly and inside generic
// functions; and passes the same program for a type no method refuses.
func TestImplicitCalls(t *testing.T) {
	for _, tt := range []struct {
		body string
		want string // the chain and the message, or "" for a body that passes
	}{
		{"_ = a == b", "Box.Eq<int>"},
		{"_ = Some(a) != Some(b)", "Box.Eq<int>"},
		{"_ = (a, 1) == (b, 1)", "Box.Eq<int>"},
		{"_ = Held{b: a} == Held{b: b}", "Box.Eq<int>"},
		{"h := Held{b: a}\n\t_ = h.Eq(ref h)", "Box.Eq<int>"},
		{"_ = []Box<int>{a}.Contains(ref b)", "Box.Eq<int>"},
		{"xs := []Box<int>{a}\n\t_ = xs.Index(ref b)", "Box.Eq<int>"},
		{"xs := []Box<int>{a}\n\t_ = xs.RemoveValue(ref b)", "Box.Eq<int>"},
		{"m := map[Box<int>]int{}\n\tm.Insert(a, 1)", "Box.Hash<int>"},
		{"m := map[Box<int>]int{a: 1}\n\t_ = m", "Box.Hash<int>"},
		{"m := map[Box<int>]int{}\n\tm[a] = 1", "Box.Hash<int>"},
		{"m := map[Held]int{}\n\t_ = m.Contains(ref Held{b: a})", "Box.Hash<int>"},
		{"xs := []Box<int>{a}\n\txs.Sort()", "Box.Cmp<int>"},
		{"h := Held{b: a}\n\t_ = h.Clone()", "Box.Clone<int>"},
		{"xs := []Box<int>{a}\n\t_ = xs.Clone()", "Box.Clone<int>"},
		{"xs := []Box<int>{a}\n\txs.Extend(ref xs.Clone())", "Box.Clone<int>"},
		{"fmt.Println(a)", "Box.String<int>"},
		{"fmt.Println(Shown{b: a})", "Box.String<int>"},
		{"_ = fmt.Sprintf(\"%v\", []Box<int>{a})", "Box.String<int>"},
		{"print(a)", "Box.String<int>"},
		{"o := Owned<int>{v: 1}\n\t_ = o", "Owned.Drop<int>"},
		{"x := Outer{o: Owned<int>{v: 1}}\n\t_ = x", "Owned.Drop<int>"},
		{"c := Count<int>{v: 1, left: 1}\n\tfor v := range c {\n\t\t_ = v\n\t}", "Count.Next<int>"},
		{"_ = same<Box<int>>(ref a, ref b)", "same<Box<int>>, Box.Eq<int>"},
		{"xs := []Box<int>{a}\n\tsorted<Box<int>>(mut xs)", "sorted<Box<int>>, Box.Cmp<int>"},
		{"show<Box<int>>(ref a)", "show<Box<int>>, Box.String<int>"},
		{"o := made<int>(1)\n\t_ = o", "made<int>, Owned.Drop<int>"},
		{"x := Box<f64>{v: 1.0}\n\t_ = x == x\n\t_ = same<Box<f64>>(ref x, ref x)\n\tm := map[Box<f64>]int{x: 1}\n\t_ = m\n\tfmt.Println(x)\n\to := made<f64>(1.0)\n\t_ = o\n\tc := Count<f64>{v: 1.0, left: 1}\n\tfor v := range c {\n\t\t_ = v\n\t}", ""},
	} {
		src := implicitDecls + "func f(a Box<int>, b Box<int>) {\n\t" + tt.body + "\n}\n"
		errs := checkErrors(t, src)
		first := strings.Count(implicitDecls, "\n") + 2 // the body's first line; what calls the method is on it or the next
		switch {
		case tt.want == "" && len(errs) > 0:
			t.Errorf("%s: refused, %v", tt.body, errs)
		case tt.want != "" && (len(errs) != 1 || !strings.Contains(errs[0], tt.want+", only<int>: Box works on f64 alone")):
			t.Errorf("%s: %v, want %q", tt.body, errs, tt.want)
		case tt.want != "" && !strings.Contains(errs[0], ":"+strconv.Itoa(first)+":") && !strings.Contains(errs[0], ":"+strconv.Itoa(first+1)+":"):
			t.Errorf("%s: reported at %q, want the line of what calls the method", tt.body, errs[0])
		}
	}
}
