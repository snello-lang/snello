// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/parser"
)

// TestSpawnHandle checks spawn written as an expression: its value is a
// task.Handle of the call's result, with no import of task written, the
// result is Send as the arguments are, and a check with no importer to
// load task from says so.
func TestSpawnHandle(t *testing.T) {
	const prelude = "package main\nimport \"rc\"\n" +
		"func n() int { return 1 }\nfunc nothing() {}\nfunc two() (int, string) { return (1, \"a\".Clone()) }\n" +
		"func shared() rc.Rc<int> { return rc.New(1) }\nfunc lent(s ref string) ref string { return s }\n"
	for _, tt := range []struct {
		src  string
		typ  string
		want []string
	}{
		{"func f() { h := spawn n(); _ = h }", "task.Handle<int>", nil},
		{"func f() { h := spawn nothing(); _ = h }", "task.Handle<()>", nil},
		{"func f() { h := spawn two(); _ = h }", "task.Handle<(int, string)>", nil},
		{"func f() { k := 2; h := spawn func() int { return k }(); _ = h }", "task.Handle<int>", nil},
		{"func f() { h := spawn shared(); _ = h }", "", []string{"cannot spawn for a handle: rc.Rc<int> stays in its task"}},
		{"func f(s string) { h := spawn func() { print(s) }(); print(len(s)); _ = h }", "", []string{"use of moved value s; moved at 8:31"}},
		{"func f() { s := \"a\".Clone(); h := spawn lent(ref s); _ = h }", "", []string{"a spawned task cannot hold a borrow"}},
	} {
		if tt.want != nil {
			got := checkErrors(t, prelude+tt.src)
			if len(got) != 1 || !strings.Contains(got[0], tt.want[0]) {
				t.Errorf("%q: got errors %q, want one containing %q", tt.src, got, tt.want[0])
			}

			continue
		}

		f, file, err := parser.ParseFile("test.snello", []byte(prelude+tt.src))
		if err != nil {
			t.Fatalf("%q: parse error: %v", tt.src, err)
		}

		info := &Info{}
		if _, err := libraryConfig().Check("", file, f, info); err != nil {
			t.Errorf("%q: %v", tt.src, err)
			continue
		}

		if got := lastDefineType(f, info); got != tt.typ {
			t.Errorf("%q: the handle's type is %s, want %s", tt.src, got, tt.typ)
		}
	}

	f, file, err := parser.ParseFile("test.snello", []byte("package main\nfunc n() int { return 1 }\nfunc f() { h := spawn n(); _ = h }"))
	if err != nil {
		t.Fatal(err)
	}

	const want = "spawn as an expression needs the task package, which nothing loads here"
	if _, err := Check(file, f, nil); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("a check with no importer: %v, want %q", err, want)
	}
}

// TestTaskBoundaries checks what crosses into a spawned task and onto
// a channel: a spawned closure moves what it captures, every capture,
// argument and receiver is Send, a channel carries only Send values,
// a send and Open take the channel directions into account, and close
// is gone.
func TestTaskBoundaries(t *testing.T) {
	const prelude = "package main\nimport \"rc\"\n" +
		"struct W { r rc.Rc<int> }\nfunc (w W) Run() {}\n" +
		"trait Shape { func (s ref Self) Area() f64 }\ntrait Job: Send { func (j ref Self) Run() }\n" +
		"struct C impl Shape, Job { r f64 }\nfunc (c ref C) Area() f64 { return c.r }\nfunc (c ref C) Run() {}\n"
	tests := []struct {
		src  string
		want []string
	}{
		// A spawned closure moves what it captures; a Copy value is copied in.
		{"func f() { names := []string{\"a\"}; spawn func() { print(names) }(); print(names) }", []string{"use of moved value names"}},
		{"func f() { n := 1; spawn func() { print(n) }(); print(n) }", nil},
		{"func f() { names := []string{\"a\"}; for i := 0; i < 2; i++ { spawn func() { print(names) }() } }", []string{"names moved in a previous iteration of the loop"}},
		{"func f() { names := []string{\"a\"}; func() { spawn func() { print(names) }() }(); print(names) }", []string{"use of moved value names"}},
		{"func f() { names := []string{\"a\"}; g := func() { print(len(names)) }; spawn g() }", []string{"closure g captures names by borrow and cannot be spawned"}},
		{"func f() { names := []string{\"a\"}; g := func() { spawn func() { print(names) }() }; g(); g() }", []string{"cannot move names out of a closure, which may run more than once"}}, // a second run would spawn with names gone
		{"func f(xs ref []int) { spawn func() { print(len(xs)) }() }", []string{"cannot spawn with xs: ref []int is a borrow"}},
		{"func f() { names := []string{\"a\"}; spawn func() { r := ref names; print(len(names)); print(len(r)) }() }", nil}, // the body's borrows are of the task's own value
		{"func f() { names := []string{\"a\"}; r := ref names; spawn func() { print(len(names)) }(); print(len(r)) }", []string{"cannot move names: names is borrowed by r at 10:36, used at 10:100"}},

		// A spawn runs a function, a method or a function value: a parameter, a local, a field, a call's
		// result or an element; a built-in, a conversion and a variant are none.
		{"func run(g func(int)) { spawn g(1) }\nfunc f() { k := 2; h := func(x int) { print(x + k) }; spawn h(1); fs := []func(int){h}; spawn fs[0](3) }", nil},
		{"func f() { spawn print(1) }", []string{"cannot spawn print, a built-in: spawn runs a function, a method or a function value"}},
		{"func f() { x := 1; spawn f64(x) }", []string{"cannot spawn f64, a conversion"}},
		{"func f() { spawn Some(1) }", []string{"cannot spawn Some, a variant"}},
		{"func f() { s := \"a\"; r := ref s; spawn print(r) }", []string{"cannot spawn print, a built-in"}},

		// Send at the spawn: captures, arguments, the receiver, a trait value, a type parameter.
		{"func f() { r := rc.New(1); spawn func() { print(r.Get()) }() }", []string{"cannot spawn with r: rc.Rc<int> stays in its task"}},
		{"func show(r rc.Rc<int>) {}\nfunc f() { r := rc.New(1); spawn show(r.Clone()) }", []string{"cannot spawn with r.Clone(): rc.Rc<int> stays in its task"}},
		{"func f() { w := W{r: rc.New(1)}; spawn w.Run() }", []string{"cannot spawn with w.Run: rc.Rc<int> stays in its task"}},
		{"func f() { var s Shape = C{r: 1.0}; spawn func() { print(s.Area()) }() }", []string{"cannot spawn with s: Shape does not refine Send"}},
		{"func f() { var j Job = C{r: 1.0}; spawn func() { j.Run() }() }", nil},
		{"func f<T>(v T) { spawn func() { v2 := v; print(1) }() }", []string{"cannot spawn with v: T is not bounded by Send"}},
		{"func f<T: Send>(v T) { spawn func() { v2 := v; print(1) }() }", nil},

		// A channel handle is owned: moved by an assignment, a call and a
		// capture, cloned for another task, borrowed by every operation.
		{"func f() { ch := make(chan int); c := ch; ch <- 1; c <- 2 }", []string{"use of moved value ch"}},
		{"func use(ch chan int) {}\nfunc f() { ch := make(chan int); use(ch); ch <- 1 }", []string{"use of moved value ch"}},
		{"func f() { ch := make(chan int); spawn func() { ch <- 1 }(); print(<-ch) }", []string{"use of moved value ch"}},
		{"func f() { ch := make(chan int); for i := 0; i < 2; i++ { spawn func() { ch <- i }() } }", []string{"ch moved in a previous iteration of the loop"}},
		{"func f() { ch := make(chan int); c := ch.Clone(); spawn func() { c <- 1 }(); print(<-ch) }", nil},
		{"func f() { ch := make(chan int, 4); ch <- 1; print(<-ch); print(len(ch), cap(ch)); for v := range ch { print(v) }; select { case v := <-ch: print(v); case ch <- 3: print(0) }; for range ch {}; c := ch; print(c.Open()) }", nil},
		{"func f(in <-chan int) { c := in.Clone(); c <- 1 }", []string{"cannot send on a receive-only channel"}}, // a clone keeps the direction
		{"struct H { ch chan int }\nfunc (h ref H) C() chan int { return h.ch }", []string{"cannot move h.ch out of a borrow"}},
		{"struct H impl Copy { ch chan int }", []string{"H does not implement Copy: field ch has type chan int, which is not Copy"}},
		{"struct H impl Clone { ch chan int }\nfunc f(h ref H) { h2 := h.Clone(); h2.ch <- 1 }", nil},
		{"func f() { ch := make(chan int); _ = ch; ch <- 1 }", []string{"use of moved value ch"}}, // the blank drops the handle
		{"func f() { ch := make(chan int); c := ch; select { case v := <-ch: print(v) }; c <- 1 }", []string{"use of moved value ch"}},
		{"func f() { ch := make(chan int); c := ch; select { case ch <- 1: print(0) }; c <- 1 }", []string{"use of moved value ch"}},
		{"func f(ch chan string) { s := \"a\"; select { case ch <- s: print(0) }; t := s; print(t) }", []string{"use of moved value s"}}, // a select's send moves the value, as a send statement does
		{"func f(ch chan int) { print(len(ref ch)) }", nil},
		{"struct H { ch chan int }\nfunc f(h mut H) { c := take(mut h.ch); c <- 1 }", []string{"cannot take h.ch: chan int has no zero value to leave behind"}}, // take would leave a null handle

		// A function in the same task borrows the handle, and a borrow of a
		// channel both ways converts to a borrow of either direction.
		{"func one(in ref <-chan int) int { return <-in ?? 0 }\nfunc put(out ref chan<- int) { out <- 1; print(out.Open()) }\nfunc all(in ref <-chan int) { for v := range in { print(v) } }\nfunc f() { ch := make(chan int, 2); put(ref ch); print(one(ref ch), len(ch)); all(ref ch); put(mut ch) }", nil},
		{"func f(in ref <-chan int) { in <- 1 }", []string{"cannot send on a receive-only channel"}},
		{"func f(out chan<- int) { print(<-out) }", []string{"cannot receive from a send-only channel"}},
		{"func f(out chan<- int) { select { case v := <-out: print(v) } }", []string{"cannot receive from a send-only channel"}},
		{"func f(out ref chan<- int) { for v := range out { print(v) } }", []string{"cannot range over a value of type ref chan<- int"}},
		{"func both(c ref chan int) {}\nfunc f(in <-chan int) { both(ref in) }", []string{"cannot use a value of type ref <-chan int as ref chan int"}},
		{"func recv(c mut <-chan int) {}\nfunc f(ch chan int) { recv(mut ch) }", []string{"cannot use a value of type mut chan int as mut <-chan int"}}, // a mut borrow could store a narrower handle in the wider place

		// A channel carries only Send values, decided where the type is written.
		{"func f() { ch := make(chan rc.Rc<int>); print(cap(ch)) }", []string{"a channel cannot carry rc.Rc<int>: rc.Rc<int> stays in its task"}},
		{"func f() { ch := make(chan ref string); print(cap(ch)) }", []string{"a channel cannot carry a borrow"}},
		{"func f<T>(v T) { ch := make(chan T); print(cap(ch)) }", []string{"a channel cannot carry T: T is not bounded by Send"}},
		{"func f<T: Send>(v T) { ch := make(chan T); print(cap(ch)) }", nil},
		{"struct Q { in <-chan rc.Rc<int> }", []string{"a channel cannot carry rc.Rc<int>: rc.Rc<int> stays in its task"}}, // asked before the declarations were resolved

		// close is gone, Open asks a sending handle whether a receiver remains, and range, by channel direction.
		{"func f(ch chan int, out chan<- int) { print(ch.Open(), out.Open()) }", nil},
		{"func f(ch chan int) { close(ch) }", []string{"close is gone: a channel ends when its last sending handle is dropped"}},
		{"func f(in <-chan int) { print(in.Open()) }", []string{"Open is not a field or method of <-chan int"}},
		{"func f(in <-chan int, ch chan int) { for v := range in { print(v) }; for range ch {} }", nil},
		{"func f(out chan<- int) { for v := range out { print(v) } }", []string{"cannot range over a value of type chan<- int"}},
		{"func f(in <-chan int) { for i, v := range in { print(i, v) } }", []string{"range over in permits only one iteration variable"}}, // the value received is the one variable, as in Go
		{"func f(s ref string) { for i, w := range s.Fields() { print(i, w) }; for i := range s.Fields() { print(i + 1) } }", nil},        // a slice of borrows ranges as any slice: the index, and the index and the piece
	}
	for _, tt := range tests {
		got := checkErrors(t, prelude+tt.src)
		if len(got) != len(tt.want) {
			t.Errorf("%q: got %d errors %q, want %q", tt.src, len(got), got, tt.want)
			continue
		}

		for i := range got {
			if !strings.Contains(got[i], tt.want[i]) {
				t.Errorf("%q: error %q does not contain %q", tt.src, got[i], tt.want[i])
			}
		}
	}
}
