// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strings"
	"testing"
)

// keepTest is a program with parameters marked keep: what it shows, its
// declarations and the body of its main, and the refusal it is given,
// none for one that is right.
type keepTest struct{ name, decls, main, refused string }

// keepRight are programs that are right. Each is refused without the
// word, but those that show what needs none.
var keepRight = []keepTest{
	{"stored in an argument", `func add(words mut []ref string, keep name ref string) {
	words.Push(name)
}`, `	a := "a".Clone()
	xs := []ref string{}
	add(mut xs, ref a)
	fmt.Println(*xs[0], a)`, ""},
	{"stored in the receiver", `struct Lexer {
	text ref string
}

func (l mut Lexer) Reset(keep text ref string) {
	l.text = text
}`, `	a := "a".Clone()
	b := "b".Clone()
	l := Lexer{text: ref a}
	l.Reset(ref b)
	fmt.Println(*l.text, b)`, ""},
	{"returned, one of two", `func longest(keep a ref string, keep b ref string) ref string {
	return if len(a) > len(b) { a } else { b }
}`, `	a := "a".Clone()
	b := "bb".Clone()
	fmt.Println(*longest(ref a, ref b))`, ""},
	{"the key of a lookup is not held", `func find(keep words mut []string, w ref string) ref string {
	for i := 0; i < len(words); i++ {
		if words[i] == *w {
			return ref words[i]
		}
	}

	words.Push(w.Clone())
	return ref words[len(words) - 1]
}`, `	words := []string{"a".Clone()}
	r := ref words[0]
	{
		w := "b".Clone()
		r = find(mut words, ref w)
	}
	fmt.Println(*r, len(words))`, ""},
	{"a trait's method, on its type", `trait Sink {
	func (s mut Self) Put(keep item ref string)
}

struct Names impl Sink {
	xs []ref string
}

func (n mut Names) Put(keep item ref string) {
	n.xs.Push(item)
}

func fill<S: Sink>(s mut S, keep w ref string) {
	s.Put(w)
}`, `	a := "a".Clone()
	n := Names{xs: []ref string{}}
	n.Put(ref a)
	fmt.Println(*n.xs[0])`, ""},
	{"a trait's method, through a bound", `trait Sink {
	func (s mut Self) Put(keep item ref string)
}

struct Names impl Sink {
	xs []ref string
}

func (n mut Names) Put(keep item ref string) {
	n.xs.Push(item)
}

func fill<S: Sink>(s mut S, keep w ref string) {
	s.Put(w)
}`, `	a := "a".Clone()
	n := Names{xs: []ref string{}}
	fill(mut n, ref a)
	fmt.Println(*n.xs[0])`, ""},
	{"a receiver stored in an argument", `struct Own {
	s string
}

func (keep o ref Own) Put(words mut []ref string) {
	words.Push(ref o.s)
}`, `	o := Own{s: "s".Clone()}
	xs := []ref string{}
	o.Put(mut xs)
	fmt.Println(*xs[0])`, ""},
	{"a method returning an argument", `struct Own {
	s string
}

func (o ref Own) Pick(keep a ref string) ref string {
	return if len(a) > 0 { a } else { ref o.s }
}`, `	o := Own{s: "s".Clone()}
	a := "a".Clone()
	fmt.Println(*o.Pick(ref a))`, ""},
	{"a function type that keeps", `func add(words mut []ref string, keep name ref string) {
	words.Push(name)
}

func run(f func(words mut []ref string, keep w ref string), words mut []ref string, keep w ref string) {
	f(words, w)
}`, `	a := "a".Clone()
	xs := []ref string{}
	run(add, mut xs, ref a)
	run(func(ws mut []ref string, w ref string) {}, mut xs, ref a)
	fmt.Println(len(xs), *xs[0])`, ""},
	{"closures", ``, `	a := "a".Clone()
	xs := []ref string{}
	put := func(ws mut []ref string, keep w ref string) { ws.Push(w) }
	put(mut xs, ref a)
	last := func(keep x ref string, keep y ref string) ref string { return y }
	fmt.Println(*xs[0], *last(ref a, "z"))`, ""},
	{"a deferred call", `func add(words mut []ref string, keep name ref string) {
	words.Push(name)
}

func later(words mut []ref string, keep w ref string) {
	defer add(words, w)
}`, `	a := "a".Clone()
	xs := []ref string{}
	later(mut xs, ref a)
	fmt.Println(*xs[0])`, ""},
	{"a borrow of a type parameter", `func add<T>(words mut []ref T, keep w ref T) {
	words.Push(w)
}`, `	a := "a".Clone()
	xs := []ref string{}
	add(mut xs, ref a)
	ys := []ref int{}
	n := 3
	add(mut ys, ref n)
	fmt.Println(*xs[0], *ys[0])`, ""},
	{"a small value gives what it holds", `struct View impl Copy {
	s ref string
}

func (keep v View) Take() ref string {
	return v.s
}`, `	a := "a".Clone()
	r := ref a
	{
		v := View{s: ref a}
		r = v.Take()
	}
	fmt.Println(*r)`, ""},
	{"stored through a mut borrow a value holds", `struct Out {
	to mut []ref string
}

func put(o Out, keep w ref string) {
	o.to.Push(w)
}`, `	a := "a".Clone()
	xs := []ref string{}
	put(Out{to: mut xs}, ref a)
	fmt.Println(*xs[0])`, ""},
	{"changed after the last use", `func add(words mut []ref string, keep name ref string) {
	words.Push(name)
}`, `	a := "a".Clone()
	xs := []ref string{}
	add(mut xs, ref a)
	fmt.Println(*xs[0])
	a = "b".Clone()
	fmt.Println(a)`, ""},
	{"an implementation that keeps less", `trait Sink {
	func (s mut Self) Put(keep item ref string)
}

struct Count impl Sink {
	n int
}

func (c mut Count) Put(item ref string) {
	c.n += len(item)
}`, `	a := "a".Clone()
	c := Count{n: 0}
	c.Put(ref a)
	fmt.Println(c.n)`, ""},
	{"stored in the receiver, which is returned", `struct Query {
	parts []ref string
}

func (q mut Query) Where(keep w ref string) mut Query {
	q.parts.Push(w)
	return q
}`, `	a := "a".Clone()
	b := "b".Clone()
	q := Query{parts: []ref string{}}
	q.Where(ref a).Where(ref b)
	fmt.Println(len(q.parts), *q.parts[1])`, ""},
	{"in a loop", `func add(words mut []ref string, keep name ref string) {
	words.Push(name)
}`, `	names := []string{"a".Clone(), "b".Clone()}
	xs := []ref string{}
	for _, n := range ref names {
		add(mut xs, n)
	}
	fmt.Println(len(xs), *xs[1])`, ""},
	{"a trait value", `trait Pick {
	func (p ref Self) Best(keep a ref string, keep b ref string) ref string
}

struct First impl Pick {}

func (f ref First) Best(keep a ref string, b ref string) ref string {
	return a
}`, `	a := "a".Clone()
	b := "b".Clone()
	var p Pick = First{}
	fmt.Println(*p.Best(ref a, ref b))`, ""},
	{"two names of one type", `func longest(keep a, b ref string) ref string {
	return if len(a) > len(b) { a } else { b }
}`, `	a := "a".Clone()
	fmt.Println(*longest(ref a, "bc"))`, ""},
	{"a function type with no names", `func add(words mut []ref string, keep name ref string) {
	words.Push(name)
}

func run(f func(mut []ref string, keep ref string), words mut []ref string, keep w ref string) {
	f(words, w)
}`, `	a := "a".Clone()
	xs := []ref string{}
	run(add, mut xs, ref a)
	fmt.Println(*xs[0])`, ""},
	{"a function of a T, given to Reduce", `func longer(keep a, b ref string) ref string {
	return if len(a) > len(b) { a } else { b }
}`, `	xs := []string{"a".Clone(), "bbb".Clone(), "cc".Clone()}
	fmt.Println(*(iter.Over(ref xs).Reduce(func(keep a, b ref string) ref string { return if len(a) > len(b) { a } else { b } }) ?? "none"))
	fmt.Println(*(iter.Over(ref xs).Reduce(longer) ?? "none"))`, ""},
	{"a store of a T in a slice of T", `func add(words mut []ref string, keep w ref string) {
	words.Push(w)
}

func run<T>(f func(mut []T, T), words mut []T, x T) {
	f(words, x)
}`, `	xs := []ref string{}
	a := "a".Clone()
	run(add, mut xs, ref a)
	fmt.Println(*xs[0])`, ""},
	{"a literal from a method of a small value, whose source changes", `struct View impl Copy { s ref string }
func (v View) Kind() ref string { return "view" }`, `	w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
	v := View{s: ref w}
	r := v.Kind()
	w = "c".Clone()
	fmt.Println(*r)`, ""},
	{"the same where the value holds a mut borrow", `struct Out { to mut []ref string }
func (o Out) Label() ref string { return "out" }
func (o Out) Add(x ref string) ref string { return x }`, `	xs := []ref string{}
	l := Out{to: mut xs}.Label()
	xs.Push("b")
	fmt.Println(*l, len(xs))`, ""},
	{"the same from a local value", `struct View { s ref string }
func (v View) Kind() ref string { return match len(v.s) { 0 => "empty", _ => "full" } }
func kind(s ref string) string { return View{s: s}.Kind().Clone() }
func label() ref string {
	s := "x".Clone()
	return View{s: ref s}.Kind()
}`, ` fmt.Println(*label(), kind("a")) `, ""},
	{"a marked receiver taken by value", `struct View { s ref string }
func (keep v View) Take(x ref string) ref string { return v.s }`, ` fmt.Println(1) `, ""},
}

// keepWrong are programs that use what was kept once it is gone, change it
// while it is held, or write the word where it says nothing.
var keepWrong = []keepTest{
	{"add inner", `func add(words mut []ref string, keep name ref string) {
	words.Push(name)
}`, `	xs := []ref string{}
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		add(mut xs, ref w)
	}
	fmt.Println(*xs[0])`, "cannot keep a borrow of w in xs"},
	{"reset inner", `struct Lexer {
	text ref string
}

func (l mut Lexer) Reset(keep text ref string) {
	l.text = text
}`, `	a := "a".Clone()
	l := Lexer{text: ref a}
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		l.Reset(ref w)
	}
	fmt.Println(*l.text)`, "cannot keep a borrow of w in l"},
	{"longest second", `func longest(keep a ref string, keep b ref string) ref string {
	return if len(a) > len(b) { a } else { b }
}`, `	a := "a".Clone()
	r := ref a
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		r = longest(ref a, ref w)
	}
	fmt.Println(*r)`, "cannot keep a borrow of w in r"},
	{"longest first", `func longest(keep a ref string, keep b ref string) ref string {
	return if len(a) > len(b) { a } else { b }
}`, `	a := "a".Clone()
	r := ref a
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		r = longest(ref w, ref a)
	}
	fmt.Println(*r)`, "cannot keep a borrow of w in r"},
	{"find words change", `func find(keep words mut []string, w ref string) ref string {
	for i := 0; i < len(words); i++ {
		if words[i] == *w {
			return ref words[i]
		}
	}

	words.Push(w.Clone())
	return ref words[len(words) - 1]
}`, `	words := []string{"a".Clone()}
	r := find(mut words, "a")
	words.Clear()
	fmt.Println(*r)`, "cannot borrow words as mut: words is borrowed as ref by r"},
	{"trait bound", `trait Sink {
	func (s mut Self) Put(keep item ref string)
}

struct Names impl Sink {
	xs []ref string
}

func (n mut Names) Put(keep item ref string) {
	n.xs.Push(item)
}

func fill<S: Sink>(s mut S, keep w ref string) {
	s.Put(w)
}`, `	n := Names{xs: []ref string{}}
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		fill(mut n, ref w)
	}
	fmt.Println(*n.xs[0])`, "cannot keep a borrow of w in n"},
	{"fill unmarked", `trait Sink {
	func (s mut Self) Put(keep item ref string)
}

struct Names impl Sink {
	xs []ref string
}

func (n mut Names) Put(keep item ref string) {
	n.xs.Push(item)
}

func fill<S: Sink>(s mut S, w ref string) {
	s.Put(w)
}`, `	fmt.Println(1)`, "write keep w"},
	{"impl more", `trait Sink {
	func (s mut Self) Put(item ref string)
}

struct Names impl Sink {
	xs []ref string
}

func (n mut Names) Put(keep item ref string) {
	n.xs.Push(item)
}

func fill<S: Sink>(s mut S, keep w ref string) {
	s.Put(w)
}`, `	fmt.Println(1)`, "Names.Put keeps item, and Sink.Put does not say so"},
	{"receiver inner", `struct Own {
	s string
}

func (keep o ref Own) Put(words mut []ref string) {
	words.Push(ref o.s)
}`, `	xs := []ref string{}
	{
		o := Own{s: "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()}
		o.Put(mut xs)
	}
	fmt.Println(*xs[0])`, "cannot keep a borrow of o in xs"},
	{"function type unmarked", `func add(words mut []ref string, keep name ref string) {
	words.Push(name)
}

func run(f func(mut []ref string, ref string), words mut []ref string, w ref string) {
	f(words, w)
}`, `	a := "a".Clone()
	xs := []ref string{}
	run(add, mut xs, ref a)
	fmt.Println(len(xs))`, "cannot use add (func(mut []ref string, keep ref string)) as func(mut []ref string, ref string)"},
	{"function type inner", `func add(words mut []ref string, keep name ref string) {
	words.Push(name)
}

func run(f func(words mut []ref string, keep w ref string), words mut []ref string, keep w ref string) {
	f(words, w)
}`, `	xs := []ref string{}
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		run(add, mut xs, ref w)
	}
	fmt.Println(*xs[0])`, "cannot keep a borrow of w in xs"},
	{"closure inner", ``, `	xs := []ref string{}
	put := func(ws mut []ref string, keep w ref string) { ws.Push(w) }
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		put(mut xs, ref w)
	}
	fmt.Println(*xs[0])`, "cannot keep a borrow of w in xs"},
	{"defer inner", `func add(words mut []ref string, keep name ref string) {
	words.Push(name)
}

func later(words mut []ref string, keep w ref string) {
	defer add(words, w)
}`, `	xs := []ref string{}
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		later(mut xs, ref w)
	}
	fmt.Println(*xs[0])`, "cannot keep a borrow of w in xs"},
	{"store local", `func add(words mut []ref string, keep name ref string) {
	s := name.Clone()
	words.Push(ref s)
}`, `	fmt.Println(1)`, "words is the caller's, and s is dropped when the function returns"},
	{"generic inner", `func add<T>(words mut []ref T, keep w ref T) {
	words.Push(w)
}`, `	xs := []ref string{}
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		add(mut xs, ref w)
	}
	fmt.Println(*xs[0])`, "cannot keep a borrow of w in xs"},
	{"change while held", `func add(words mut []ref string, keep name ref string) {
	words.Push(name)
}`, `	a := "a".Clone()
	xs := []ref string{}
	add(mut xs, ref a)
	a = "b".Clone()
	fmt.Println(*xs[0])`, "cannot assign to a: a is borrowed by xs"},
	{"int", `func f(keep n int) {}`, `	fmt.Println(1)`, "keep is for a borrow: n is int"},
	{"nowhere", `func show(keep s ref string) {
	fmt.Println(*s)
}`, `	fmt.Println(1)`, "show has nowhere to keep s"},
	{"variadic", `func f(words mut []ref string, keep ws ...ref string) {}`, `	fmt.Println(1)`, "keep is not written on a variadic ...ref parameter"},
	{"return unmarked", `func pick(keep a ref string, b ref string) ref string {
	return b
}`, `	fmt.Println(1)`, "write keep b"},
	{"view inner", `struct View impl Copy {
	s ref string
}

func (keep v View) Take() ref string {
	return v.s
}`, `	a := "a".Clone()
	r := ref a
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		r = View{s: ref w}.Take()
	}
	fmt.Println(*r)`, "cannot keep a borrow of w in r"},
	{"view bound", `trait Taker {
	func (keep t Self) Take() ref string
}

struct View impl Taker, Copy {
	s ref string
}

func (keep v View) Take() ref string {
	return v.s
}

func take<T: Taker>(t T) ref string {
	return t.Take()
}`, `	a := "a".Clone()
	r := ref a
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		r = take(View{s: ref w})
	}
	fmt.Println(*r)`, "cannot keep a borrow of w in r"},
	{"mut kept twice", `struct Hold {
	at mut string
}

func (h mut Hold) Set(keep s mut string) {
	h.at = s
}`, `	a := "a".Clone()
	b := "b".Clone()
	h := Hold{at: mut a}
	h.Set(mut b)
	b = "c".Clone()
	*h.at = "d".Clone()
	fmt.Println(b)`, "cannot assign to b: b is borrowed by h"},
	{"mut kept read", `struct Hold {
	at mut string
}

func (h mut Hold) Set(keep s mut string) {
	h.at = s
}`, `	a := "a".Clone()
	b := "b".Clone()
	h := Hold{at: mut a}
	h.Set(mut b)
	r := ref b
	*h.at = "d".Clone()
	fmt.Println(*r)`, "cannot borrow b as ref: b is already borrowed as mut by h"},
	{"unnamed", `func show(keep ref string) ref string {
	return "a"
}`, `	fmt.Println(1)`, "a parameter marked keep needs a name of its own"},
	{"closure second", ``, `	a := "a".Clone()
	last := func(x ref string, y ref string) ref string { return y }
	fmt.Println(*last(ref a, "z"))`, "write keep y"},
	{"a T stored where the types do not say", `func add(words mut []ref string, keep w ref string) {
	words.Push(w)
}

func run<T>(f func(mut []ref string, T), words mut []ref string, x T) {
	f(words, x)
}`, `	xs := []ref string{}
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		run(add, mut xs, ref w)
	}
	fmt.Println(*xs[0])`, "cannot use add"},
	{"given to a function that returns it", `func longer(keep a, b ref string) ref string {
	return if len(a) > len(b) { a } else { b }
}

func same<T>(f func(T, T) T) func(T, T) T {
	return f
}`, `	a := "a".Clone()
	r := ref a
	g := same<ref string>(longer)
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		r = g(ref a, ref w)
	}
	fmt.Println(*r)`, "longer keeps b after the call and cannot be passed to same"},
	{"a store of a T inner", `func add(words mut []ref string, keep w ref string) {
	words.Push(w)
}

func run<T>(f func(mut []T, T), words mut []T, x T) {
	f(words, x)
}`, `	xs := []ref string{}
	{
	a := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa".Clone()
	run(add, mut xs, ref a)
	}
	fmt.Println(*xs[0])`, "cannot keep a borrow of a in xs"},
	{"a T stored in a slice of U", `func put(words mut []ref string, keep w ref string) {
	words.Push(w)
}

func run<T, U>(f func(mut []U, T), words mut []U, x T) {
	f(words, x)
}`, `	xs := []ref string{}
	{
		a := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa".Clone()
		run(put, mut xs, ref a)
	}
	fmt.Println(*xs[0])`, "cannot use put"},
	{"Reduce inner", `func longer(keep a, b ref string) ref string {
	return if len(a) > len(b) { a } else { b }
}`, `	a := "a".Clone()
	r := ref a
	{
		xs := []string{"a".Clone(), "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb".Clone()}
		r = iter.Over(ref xs).Reduce(longer) ?? ref a
	}
	fmt.Println(*r)`, "cannot keep a borrow of xs in r"},
	{"a closure that returns the first, where the type marks the second", ``, `	a := "a".Clone()
	r := ref a
	f := func(x ref string, y ref string) ref string { return x }
	var g func(x ref string, keep y ref string) ref string = f
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		r = g(ref w, ref a)
	}
	fmt.Println(*r)`, "as func(ref string, keep ref string) ref string"},
	{"the same in a field", `struct H { f func(a ref string, keep b ref string) ref string }`, `	a := "a".Clone()
	r := ref a
	h := H{f: func(a ref string, b ref string) ref string { return a }}
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		r = (h.f)(ref w, ref a)
	}
	fmt.Println(*r)`, "in field f"},
	{"stored in a T by a function given", `func add(words mut []ref string, keep w ref string) { words.Push(w) }
func run<T>(f func(t mut T, keep x ref string), t mut T, x ref string) { f(t, x) }`, `	xs := []ref string{}
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		run(add, mut xs, ref w)
	}
	fmt.Println(*xs[0])`, "write keep x"},
	{"the same, marked, and its caller", `func add(words mut []ref string, keep w ref string) { words.Push(w) }
func run<T>(f func(t mut T, keep x ref string), t mut T, keep x ref string) { f(t, x) }`, `	xs := []ref string{}
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		run(add, mut xs, ref w)
	}
	fmt.Println(*xs[0])`, "cannot keep a borrow of w in xs"},
	{"stored through a value of a T", `struct Out { to mut []ref string }
func put(o Out, keep w ref string) { o.to.Push(w) }
func run<T>(f func(t T, keep x ref string), t T, x ref string) { f(t, x) }`, `	xs := []ref string{}
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		run(put, Out{to: mut xs}, ref w)
	}
	fmt.Println(*xs[0])`, "write keep x"},
	{"stored in a slice of a T", `func run<T>(f func(t mut []T, keep x ref string), t mut []T, x ref string) { f(t, x) }`, `	xs := []ref string{}
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		run(func(t mut []ref string, keep x ref string) { t.Push(x) }, mut xs, ref w)
	}
	fmt.Println(*xs[0])`, "write keep x"},
	{"by a function in a field", `func add(words mut []ref string, keep w ref string) { words.Push(w) }
struct Two<T> { f func(t mut T, keep x ref string); t T }
func (b mut Two<T>) Go(x ref string) { (b.f)(mut b.t, x) }`, `	b := Two<[]ref string>{f: add, t: []ref string{}}
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		b.Go(ref w)
	}
	fmt.Println(*b.t[0])`, "write keep x"},
	{"by a method whose trait says nothing", `trait Sink { func (s mut Self) Put(item ref string) }
struct Any<T> impl Sink { xs []T; f func(xs mut []T, keep x ref string) }
func (n mut Any<T>) Put(item ref string) { (n.f)(mut n.xs, item) }`, `	b := Any<ref string>{xs: []ref string{}, f: func(xs mut []ref string, keep x ref string) { xs.Push(x) }}
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		b.Put(ref w)
	}
	fmt.Println(*b.xs[0])`, "write keep item"},
	{"stored in a T beside another holder", `func put<T>(xs mut []T, others mut []ref string, keep w ref string, f func(xs mut []T, keep x ref string)) { f(xs, w) }`, `	xs := []ref string{}
	ys := []ref string{}
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		put(mut xs, mut ys, ref w, func(zs mut []ref string, keep x ref string) { zs.Push(x) })
	}
	fmt.Println(*xs[0])`, "cannot keep a borrow of w in xs"},
	{"a mut stored in a T", `struct Hold { at mut string }
func set(h mut Hold, keep s mut string) { h.at = s }
func run<T>(f func(t mut T, keep x mut string), t mut T, x mut string) { f(t, x) }`, `	a := "a".Clone()
	b := "b".Clone()
	h := Hold{at: mut a}
	run(set, mut h, mut b)
	r := ref b
	*h.at = "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
	fmt.Println(*r)`, "write keep x"},
	{"through a generic trait", `trait Putter<T> { func (s mut Self) Put(t mut T, keep x ref string) }
struct P impl Putter<[]ref string> { n int }
func (p mut P) Put(t mut []ref string, keep x ref string) { t.Push(x) }
func run<T, S: Putter<T>>(s mut S, t mut T, keep x ref string) { s.Put(t, x) }`, `	xs := []ref string{}
	p := P{n: 1}
	{
		w := "wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww".Clone()
		run(mut p, mut xs, ref w)
	}
	fmt.Println(*xs[0], p.n)`, "cannot keep a borrow of w in xs"},
	{"of a marked parameter's own value", `struct Both { own string; s ref string }
struct S { n string }
func (s ref S) F(keep v Both) ref string { return ref v.own }`, ` fmt.Println(1) `, "cannot return a borrow of local v"},
	{"what a receiver taken by value holds", `struct View { s ref string }
func (v View) Take(x ref string) ref string { return v.s }`, ` fmt.Println(1) `, "write keep v"},
	{"a lock lent again while its guard is stored", `func grab(guards mut []sync.Guard<int>, keep lock ref sync.Mutex<int>) {
	guards.Push(lock.Lock())
}`, `	lock := sync.NewMutex(1)
	guards := []sync.Guard<int>{}
	grab(mut guards, ref lock)
	again := lock.Lock()
	fmt.Println(len(guards), *again.Get())`, "cannot borrow lock as ref: lock is already borrowed as mut by guards"},
	{"a method that keeps in its receiver, as a value", `struct Names {
	all []ref string
}

func (n mut Names) Put(keep name ref string) {
	n.all.Push(name)
}`, `	names := Names{all: []ref string{}}
	put := names.Put
	put("a")
	fmt.Println(len(names.all))`, "cannot use Put as a value: it keeps name"},
}

// TestKeepWord checks programs with parameters marked keep: those that are
// right are accepted, and each other is refused, with the reason.
func TestKeepWord(t *testing.T) {
	for _, tt := range append(keepRight, keepWrong...) {
		imports := "\"fmt\""
		if strings.Contains(tt.main, "iter.") {
			imports = "(\n\"fmt\"\n\"iter\"\n)"
		} else if strings.Contains(tt.main, "sync.") {
			imports = "(\n\"fmt\"\n\"sync\"\n)"
		}

		src := "package main\n\nimport " + imports + "\n\n" + tt.decls + "\n\nfunc main() {\n" + tt.main + "\n}\n"
		got := strings.Join(checkErrors(t, src), "\n")
		if tt.refused == "" && got != "" || !strings.Contains(got, tt.refused) {
			t.Errorf("%s: got %q, want %q\n%s", tt.name, got, tt.refused, src)
		}
	}
}

// TestCallSources checks which operands a result may borrow from: the
// receiver that is lent with those marked, else those marked alone, else
// the one that holds a borrow.
func TestCallSources(t *testing.T) {
	for _, tt := range []struct {
		decl string
		want string
	}{
		{"func f(a ref string) ref string { return a }", "0"},
		{"func f(n int, a ref string) ref string { return a }", "1"},
		{"func f(keep a, b ref string) ref string { return b }", "0 1"},
		{"func f(a ref string, keep b ref string) ref string { return b }", "1"},
		{"struct S { s string }\nfunc (x ref S) f(a ref string) ref string { return ref x.s }", "0"},
		{"struct S { s string }\nfunc (x ref S) f(keep a ref string) ref string { return a }", "0 1"},
		{"struct V { s ref string }\nfunc (keep v V) f() ref string { return v.s }", "0"},
		{"struct V { s ref string }\nfunc (v V) f() ref string { return \"a\" }", ""},
		{"struct V { s ref string }\nfunc (v V) f(a ref string) ref string { return a }", "1"},
		{"func f(n int) int { return n }", ""},
	} {
		got := []string{}
		saved := checkedRegions
		checkedRegions = func(p *regionPass) {
			if p.sig == nil { // a package variable's value, of a package the check loads, which is no function
				return
			}

			got = got[:0]
			for _, i := range callSources(p.sig, p.sig.recv != nil, nil) {
				got = append(got, string(rune('0'+i)))
			}
		}
		errs := checkErrors(t, "package p\n"+tt.decl)
		checkedRegions = saved
		if len(errs) > 0 || strings.Join(got, " ") != tt.want {
			t.Errorf("%s: sources %q, want %q, errors %v", tt.decl, strings.Join(got, " "), tt.want, errs)
		}
	}
}
