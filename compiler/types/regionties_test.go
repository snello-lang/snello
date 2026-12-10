// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strings"
	"testing"
)

// tiesPrelude declares what the programs of generic declarations use.
const tiesPrelude = `package p
import (
	"deque"
	"iter"
)
struct Words impl iter.Iterator<ref string> { items ref []string; i int }
func (w mut Words) Next() ref string? { w.i++; return w.items.First() }
struct View { s ref string }
struct Bag<T> impl Sink<T> { items []T }
func (b mut Bag<T>) Put(v T?) { if x := v { b.items.Push(x) } }
trait Sink<T> { func (s mut Self) Put(v T?); func (s mut Self) PutAll(v T) { s.Put(Some(v)) } }
trait Named { var text ref string }
struct Label impl Named { n int }
`

// TestRegionTies checks what a generic declaration says of its type
// parameters: in its body, which may rely on no more, and at a call or
// in a declared type, which makes it so.
func TestRegionTies(t *testing.T) {
	tests := []struct {
		src  string
		want string // in the first message, "" for none
	}{
		// A bound ties what a value holds to what its type gives.
		{"func gather<T, I: iter.Iterator<T>>(it mut I, out mut []T) { if x := it.Next() { out.Push(x) } }\nfunc f() { out := []ref string{}; { s := []string{\"a\".Clone()}; w := Words{items: ref s, i: 0}; gather(mut w, mut out) }; print(len(out)) }", "cannot keep a borrow of s in out"},
		{"func gather<T, I: iter.Iterator<T>>(it mut I, out mut []T) { if x := it.Next() { out.Push(x) } }\nfunc f() { out := []ref string{}; s := []string{\"a\".Clone()}; w := Words{items: ref s, i: 0}; gather(mut w, mut out); print(len(out)) }", ""},
		// ... and is given: a store through one.
		{"func fill<T, S: Sink<T>>(s mut S, v T) { s.Put(Some(v)) }\nfunc f() { b := Bag<ref string>{items: []ref string{}}; { s := \"a\".Clone(); fill<ref string, Bag<ref string>>(mut b, ref s) }; print(len(b.items)) }", "cannot keep a borrow of s in b"},
		{"func f() { b := Bag<ref string>{items: []ref string{}}; { s := \"a\".Clone(); b.PutAll(ref s) }; print(len(b.items)) }", "cannot keep a borrow of s in b"},
		// A borrow the bound writes itself is the caller's in the body.
		{"func gather<I: iter.Iterator<ref string>>(it mut I, out mut []ref string) { if x := it.Next() { out.Push(x) } }", "cannot store a borrow of it in out"},
		{"func fill<S: Sink<ref string>>(s mut S, text ref string) { s.Put(Some(text)) }", "cannot store a borrow of text in s"},
		{"func next<I: iter.Iterator<ref string>>(it mut I) ref string? { return it.Next() }", ""},
		// The items of an iterator over a container hold what the container's elements do, and not the borrow the iterator holds.
		{"func find<T: Eq>(xs ref deque.Deque<T>, v ref T) int? { for i, x := range xs.Iter().Enumerate() { if x.Eq(v) { return Some(i) } }; return None }", ""},
		// A copy read out of an element holds what its type arguments do, and not the container.
		{"struct At<T> { i int }\nstruct Entry<V> { val V; next At<Entry<V>>? }\nstruct Slots<T> { xs []T }\nfunc (s ref Slots<T>) Get(i At<T>) ref T? { if i.i < len(s.xs) { return Some(ref s.xs[i.i]) }; return None }\nfunc (s mut Slots<T>) Clear() { s.xs.Clear() }\nfunc f<V>(s mut Slots<Entry<V>>, i At<Entry<V>>) At<Entry<V>>? { if e := s.Get(i) { next := e.next; s.Clear(); return next }; return None }", ""},
		// A declared type ties its own arguments.
		{"struct Peek<I: iter.Iterator<ref string>> { it I; last ref string }\nfunc (p mut Peek<I>) Step() { if x := p.it.Next() { p.last = x } }\nfunc f() { z := \"z\"; keep := ref z; { s := []string{\"a\".Clone()}; p := Peek<Words>{it: Words{items: ref s, i: 0}, last: ref z}; p.Step(); keep = p.last }; print(keep) }", "cannot keep a borrow of s in keep"},
		// A function ties what it makes to what it is given.
		{"func conv<T, U>(x T, u mut U, f func(T) U) { *u = f(x) }\nfunc f() { z := View{s: \"z\"}; { s := \"a\".Clone(); conv(View{s: ref s}, mut z, func(x View) View { return View{s: x.s} }) }; print(z.s) }", "cannot keep a borrow of s in z"},
		{"func fold<T, U>(xs ref []T, init U, f func(ref T) U) U { last := init; for _, x := range xs { last = f(x) }; return last }\nfunc f() { z := \"z\"; keep := ref z; { xs := []string{\"a\".Clone()}; keep = fold<string, ref string>(ref xs, ref z, func(x ref string) ref string { return x }) }; print(keep) }", "cannot keep a borrow of xs in keep"},
		{"func fold<T, U>(xs ref []T, init U, f func(ref T) U) U { last := init; for _, x := range xs { last = f(x) }; return last }\nfunc f() { xs := []string{\"a\".Clone()}; n := fold(ref xs, 0, func(x ref string) int { return len(x) }); xs.Clear(); print(n) }", ""},
		// ... of what can hold what it is lent, and of no other parameter.
		{"func made<T, U, K>(n ref K, x T, f func(T) U, g func(ref T) U) U { return f(x) }\nfunc f() { r := 0; { n := 1; r = made(ref n, \"a\".Clone(), func(s string) int { return len(s) }, func(s ref string) int { return len(s) }) }; print(r) }", ""},
		// What an impl line gives for the arguments of its trait is what they stand for, whatever else the type's arguments are.
		{"struct Texts<X> impl iter.Iterator<ref string> { tag X; items ref []string; i int }\nfunc (w mut Texts<X>) Next() ref string? { w.i++; return w.items.First() }\nfunc first<T, I: iter.Iterator<T>>(it mut I) T? { return it.Next() }\nfunc f() { z := \"z\"; r := ref z; { s := []string{\"a\".Clone()}; w := Texts<ref string>{tag: ref z, items: ref s, i: 0}; r = first(mut w) ?? ref z }; print(r) }", "cannot keep a borrow of s in r"},
		{"struct Texts<X> impl iter.Iterator<ref string> { tag X; items ref []string; i int }\nfunc (w mut Texts<X>) Next() ref string? { w.i++; return w.items.First() }\nfunc f() { z := \"z\"; r := ref z; { s := []string{\"a\".Clone()}; w := Texts<ref string>{tag: ref z, items: ref s, i: 0}; for _, x := range w.Enumerate() { r = x; break } }; print(r) }", "cannot keep a borrow of s in r"},
		{"trait Mapper<T, U> { func (s ref Self) Map(x T) U }\nstruct Text impl Mapper<View, ref string> { n int }\nfunc (t ref Text) Map(x View) ref string { return x.s }\nfunc apply<T, U, M: Mapper<T, U>>(m ref M, x T) U { return m.Map(x) }\nfunc f() { z := \"z\"; r := ref z; m := Text{n: 1}; { t := \"t\".Clone(); r = apply(ref m, View{s: ref t}) }; print(r) }", "cannot keep a borrow of t in r"},
		{"trait Into<U> { func (s Self) Into() U }\nstruct W impl Into<ref string> { n ref string }\nfunc (w W) Into() ref string { return w.n }\nfunc conv<U, T: Into<U>>(x T) U { return x.Into() }\nfunc f() { z := \"z\"; r := ref z; { s := \"a\".Clone(); r = conv<ref string, W>(W{n: ref s}) }; print(r) }", "cannot keep a borrow of s in r"},
		{"trait Into<U> { func (s Self) Into() U }\nstruct W impl Into<int> { n int }\nfunc (w W) Into() int { return w.n }\nfunc conv<U, T: Into<U> + Copy>(xs ref []T) []U { out := []U{}; for _, x := range xs { out.Push((*x).Into()) }; return out }\nfunc f() { xs := []W{W{n: 1}}; r := conv<int, W>(ref xs); print(r[0]) }", ""},
		{"struct Texts impl iter.Iterator<ref string> { items ref []string }\nfunc (w mut Texts) Next() ref string? { return w.items.First() }\nfunc f() { z := \"z\"; r := ref z; { s := []string{\"a\".Clone()}; w := Texts{items: ref s}; for _, x := range w.Map(func(x ref string) ref string { return x }).Take(1).Enumerate() { r = x } }; print(r) }", "cannot keep a borrow of s in r"},
		{"struct Texts impl iter.Iterator<ref string> { items ref []string }\nfunc (w mut Texts) Next() ref string? { return w.items.First() }\nfunc f() { z := \"z\"; r := ref z; s := []string{\"a\".Clone()}; { w := Texts{items: ref s}; for _, x := range w.Map(func(x ref string) ref string { return x }).Take(1).Enumerate() { r = x } }; print(r) }", ""},
		// ... and a type argument that is a borrow is the argument, where the declaration writes a borrow of it.
		{"trait Taker<T> { func (s mut Self) Put(x ref T) }\nstruct List<T: Copy> impl Taker<T> { items []T }\nfunc (l mut List<T>) Put(x ref T) { l.items.Push(*x) }\nfunc put<T, S: Taker<T>>(s mut S, x ref T) { s.Put(x) }\nfunc f() { l := List<ref string>{items: []ref string{}}; { s := \"a\".Clone(); t := ref s; put<ref string, List<ref string>>(mut l, ref t) }; print(len(l.items)) }", "cannot keep a borrow of s in l"},
		{"trait Keep<T: Copy> { func (s mut Self) Put(v ref T); func (s mut Self) Twice(v ref T) { s.Put(v) } }\nstruct Box<X: Copy> impl Keep<X> { items []X }\nfunc (b mut Box<X>) Put(v ref X) { b.items.Push(*v) }\nfunc f() { b := Box<ref string>{items: []ref string{}}; { s := \"a\".Clone(); t := ref s; b.Twice(ref t) }; print(len(b.items)) }", "cannot keep a borrow of s in b"},
		// A function may be lent something inside a value.
		{"struct V { s ref string }\nfunc over<U>(x V, f func(V) U) U { return f(x) }\nfunc f() { z := \"z\"; r := ref z; { t := \"t\".Clone(); r = over(V{s: ref t}, func(v V) ref string { return v.s }) }; print(r) }", "cannot keep a borrow of t in r"},
		{"func g<T, U>(x ref T, f func((ref T)?) U) U { return f(Some(x)) }\nfunc f() { z := \"z\"; r := ref z; { t := \"t\".Clone(); r = g(ref t, func(x (ref string)?) ref string { return x ?? \"lit\" }) }; print(r) }", "cannot keep a borrow of t in r"},
		// A type argument that is a borrow itself is the argument, whatever it is written behind.
		{"func get<T: Copy>(x ref T) T { return *x }\nfunc f() { z := \"z\"; r := ref z; { s := \"a\".Clone(); t := ref s; r = get<ref string>(t) }; print(r) }", "cannot keep a borrow of s in r"},
		// A field a bound gives is the value's own.
		{"func point<T: Named>(t mut T) { s := \"a\".Clone(); t.text = ref s }", "cannot store a borrow of s in t"},
		{"func point<T: Named>(t mut T, s ref string) { t.text = s }", "cannot store a borrow of s in t"},
		{"func text<T: Named>(t ref T) ref string { return t.text }", ""},
		// A value taken as the type an arm says it has holds what it held.
		{"func shown<V>(v ref V) string { return match V { string => v.Clone(), E? => match v { Some(e) => shown<E>(e), None => \"\" }, _ => \"\" } }", ""},
		// A method that may keep what one argument borrows in another is no value.
		{"func f() { b := Bag<ref string>{items: []ref string{}}; g := b.Put; { s := \"a\".Clone(); g(Some(ref s)) }; print(len(b.items)) }", "cannot use Put as a value"},
		{"func f() { b := Bag<int>{items: []int{}}; g := b.Put; g(Some(1)); print(len(b.items)) }", ""},
	}
	for _, tt := range tests {
		got := checkErrors(t, tiesPrelude+tt.src)
		switch {
		case tt.want == "" && len(got) > 0:
			t.Errorf("%s\n\trefused with %q", tt.src, got)
		case tt.want != "" && (len(got) == 0 || !strings.Contains(got[0], tt.want)):
			t.Errorf("%s\n\tgot  %q\n\twant %q", tt.src, got, tt.want)
		}
	}
}
