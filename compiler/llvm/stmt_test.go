// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"regexp"
	"strings"
	"testing"
)

// changedPlaces reaches a place an operand of which changes what the
// place is in, a bound or an index that grows the slice or the map
// around it, or replaces the string, directly or through a mut borrow
// held in another variable: a read, a view ref and mut, its high bound,
// an assignment by index and of the value, a compound assignment, ++, a
// ref lent, a match, a range, len and a method of a view, through a
// field, a map with a key built in the statement, a string, three
// levels down, in a loop, two places at once, a method's receiver, ref
// and mut, declared and predeclared, with an argument lent from a
// place, and calls that print around the operand, which run left to
// right and once each.
const changedPlaces = `package main

import "fmt"

func grow(xs mut [][4]int) int {
	for i := 0; i < 100; i++ {
		xs.Push([4]int{9, 9, 9, 9})
	}

	return 1
}

func growRows(xs mut [][]int) int {
	for i := 0; i < 100; i++ {
		xs.Push([]int{9, 9, 9, 9})
	}

	return 1
}

func growMap(m mut map[string][]int) int {
	for i := 0; i < 100; i++ {
		m[fmt.Sprint(i)] = []int{9}
	}

	return 1
}

func replace(s mut string) int {
	*s = fmt.Sprint("other", 1)
	return 1
}

struct Box {
	rows [][4]int
}

func growBox(b mut Box) int {
	return grow(mut b.rows)
}

struct Cell {
	v [4]int
}

func (c ref Cell) Get(i int) int {
	return c.v[i]
}

func (c mut Cell) Set(i int) {
	c.v[i] = 5
}

func (c ref Cell) Pair(other ref [4]int, i int) int {
	return c.v[i] + other[i]
}

func growCells(cs mut []Cell) int {
	for i := 0; i < 100; i++ {
		cs.Push(Cell{v: [4]int{9, 9, 9, 9}})
	}

	return 1
}

func say(n int) int {
	fmt.Println("say", n)
	return n
}

func reachAliasMutview() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	r := mut xs
	w := mut xs[0][grow(r):]
	w[0] = 5
	fmt.Println(xs[0])
}

func reachAliasRead() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	r := mut xs
	fmt.Println(xs[0][grow(r)])
}

func reachAliasView() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	r := mut xs
	v := ref xs[0][grow(r):]
	fmt.Println(v)
}

func reachAssignIndex() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	xs[0][grow(mut xs)] = 5
	fmt.Println(xs[0])
}

func reachAssignRow() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	xs[0] = [4]int{grow(mut xs), 0, 0, 0}
	fmt.Println(xs[0], len(xs))
}

func reachAssignValue() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	xs[0][1] = grow(mut xs) + 4
	fmt.Println(xs[0])
}

func reachCompoundIndex() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	xs[0][grow(mut xs)] += 3
	fmt.Println(xs[0])
}

func reachCompoundValue() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	xs[0][1] += grow(mut xs) + 2
	fmt.Println(xs[0])
}

func reachDeepRead() {
	xs := [][][4]int{[][4]int{[4]int{1, 2, 3, 4}}}
	fmt.Println(xs[0][0][grow(mut xs[0])])
}

func reachFieldAssign() {
	b := Box{rows: [][4]int{[4]int{1, 2, 3, 4}}}
	b.rows[0][growBox(mut b)] = 5
	fmt.Println(b.rows[0])
}

func reachFieldRead() {
	b := Box{rows: [][4]int{[4]int{1, 2, 3, 4}}}
	fmt.Println(b.rows[0][growBox(mut b)])
}

func reachIncdec() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	xs[0][grow(mut xs)]++
	fmt.Println(xs[0])
}

func reachLenView() {
	xs := [][]int{[]int{1, 2, 3, 4}}
	fmt.Println(len(xs[0][growRows(mut xs):]))
}

func reachLendRef() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	r := ref xs[0][grow(mut xs)]
	fmt.Println(*r)
}

func reachLoop() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	for i := 0; i < 3; i++ {
		xs[0][grow(mut xs)] += i
	}
	fmt.Println(xs[0], len(xs))
}

func reachMapAssign() {
	m := map[string][]int{"a": []int{1, 2, 3, 4}}
	m["a"][growMap(mut m)] = 5
	fmt.Println(m["a"])
}

func reachMapBuiltAssign() {
	m := map[string][]int{"a": []int{1, 2, 3, 4}}
	m[fmt.Sprint("a")][growMap(mut m)] = 5
	fmt.Println(m["a"])
}

func reachMapBuiltKey() {
	m := map[string][]int{"a": []int{1, 2, 3, 4}}
	fmt.Println(m[fmt.Sprint("a")][growMap(mut m)])
}

func reachMapRead() {
	m := map[string][]int{"a": []int{1, 2, 3, 4}}
	fmt.Println(m["a"][growMap(mut m)])
}

func reachMatch() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	match xs[0][grow(mut xs)] {
		2 => fmt.Println("two"),
		_ => fmt.Println("other"),
	}
}

func reachMethodBuiltin() {
	rows := [][]int{[]int{1, 2, 3}}
	fmt.Println(rows[0].Contains(growRows(mut rows) + 1))
}

func reachMethodLent() {
	cs := []Cell{Cell{v: [4]int{1, 2, 3, 4}}}
	others := [][4]int{[4]int{10, 20, 30, 40}, [4]int{50, 60, 70, 80}}
	fmt.Println(cs[say(0)].Pair(ref others[say(1)], growCells(mut cs)))
}

func reachMethodMut() {
	cs := []Cell{Cell{v: [4]int{1, 2, 3, 4}}}
	cs[0].Set(growCells(mut cs))
	fmt.Println(cs[0].v)
}

func reachMethodRef() {
	cs := []Cell{Cell{v: [4]int{1, 2, 3, 4}}}
	fmt.Println(cs[0].Get(growCells(mut cs)))
}

func reachMethodString() {
	ss := []string{fmt.Sprint("ab", "cd")}
	fmt.Println(ss[0].HasPrefix(fmt.Sprint("a", replace(mut ss[0]))))
}

func reachMethodView() {
	xs := [][]int{[]int{1, 2, 3, 4}}
	fmt.Println(xs[0][growRows(mut xs):].Contains(2))
}

func reachMutviewArray() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	w := mut xs[0][grow(mut xs):]
	w[0] = 5
	fmt.Println(xs[0])
}

func reachOrder() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	fmt.Println(xs[say(0)][say(1):say(3)])
}

func reachOrderAssign() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	xs[say(0)][say(1)] = say(7)
	fmt.Println(xs[0])
}

func reachOrderChange() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	fmt.Println(xs[say(0)][grow(mut xs)+say(1)])
}

func reachOrderView() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	fmt.Println(xs[say(0)][say(1):grow(mut xs)+2])
}

func reachRangeView() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	for _, v := range xs[0][grow(mut xs):] {
		fmt.Println(v)
	}
}

func reachReadArray() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	fmt.Println(xs[0][grow(mut xs)])
}

func reachReadSlice() {
	xs := [][]int{[]int{1, 2, 3, 4}}
	fmt.Println(xs[0][growRows(mut xs)])
}

func reachStringRead() {
	s := fmt.Sprint("ab", "cd")
	fmt.Println(s[replace(mut s)])
}

func reachStringView() {
	s := fmt.Sprint("ab", "cd")
	v := ref s[replace(mut s):]
	fmt.Println(v)
}

func reachTwoPlaces() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	ys := [][4]int{[4]int{5, 6, 7, 8}}
	xs[0][grow(mut xs)], ys[0][grow(mut ys)] = 10, 20
	fmt.Println(xs[0], ys[0])
}

func reachViewArray() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	v := ref xs[0][grow(mut xs):]
	fmt.Println(v)
}

func reachViewHigh() {
	xs := [][4]int{[4]int{1, 2, 3, 4}}
	v := ref xs[0][:grow(mut xs)+1]
	fmt.Println(v)
}

func reachViewSlice() {
	xs := [][]int{[]int{1, 2, 3, 4}}
	v := ref xs[0][growRows(mut xs):]
	fmt.Println(v)
}

func main() {
	reachAliasMutview()
	reachAliasRead()
	reachAliasView()
	reachAssignIndex()
	reachAssignRow()
	reachAssignValue()
	reachCompoundIndex()
	reachCompoundValue()
	reachDeepRead()
	reachFieldAssign()
	reachFieldRead()
	reachIncdec()
	reachLenView()
	reachLendRef()
	reachLoop()
	reachMapAssign()
	reachMapBuiltAssign()
	reachMapBuiltKey()
	reachMapRead()
	reachMatch()
	reachMethodBuiltin()
	reachMethodLent()
	reachMethodMut()
	reachMethodRef()
	reachMethodString()
	reachMethodView()
	reachMutviewArray()
	reachOrder()
	reachOrderAssign()
	reachOrderChange()
	reachOrderView()
	reachRangeView()
	reachReadArray()
	reachReadSlice()
	reachStringRead()
	reachStringView()
	reachTwoPlaces()
	reachViewArray()
	reachViewHigh()
	reachViewSlice()
}
`

// rangeString decodes each rune with the runtime's one decoder and
// adds its width in the block after the body, where a continue goes.
func TestRangeString(t *testing.T) {
	out := emitSource(t, `package main
func main() {
	s := "añb"
	for i, r := range s { if r == 'b' { continue }; print(i, r) }
}`)
	body := irFunction(t, out, "sn_main")
	for _, want := range []string{
		"call i32 @sn_utf8_decode(ptr",
		"range.post",
		"alloca i32",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the loop lacks %q:\n%s", want, body)
		}
	}

	if !strings.Contains(out, "declare i32 @sn_utf8_decode(ptr, i64, ptr)") {
		t.Error("the decoder is not declared")
	}
}

// A deferred call is a thunk over a record whose first member is the
// flag: cleared in the entry block, so that a return a defer statement
// did not reach skips the call, set where the statement runs, and the
// record registered on the guard stack.
func TestDeferRecord(t *testing.T) {
	out := emitSource(t, `package main
import "fmt"
func work(on bool) {
	if on {
		defer fmt.Println("deferred")
	}
	fmt.Println("body")
}
func main() { work(false) }`)
	body := irFunction(t, out, "sn__work")
	entry := body[:strings.Index(body, "\n  br ")]
	m := regexp.MustCompile(`(%s\d+) = alloca \{ i1, `).FindStringSubmatch(entry)
	if m == nil {
		t.Fatalf("no record in the entry block:\n%s", body)
	}

	rec := m[1]
	for _, want := range []string{
		"store i1 false, ptr " + rec + ", align 1", // cleared at the entry, a byte's alignment
	} {
		if !strings.Contains(entry, want) {
			t.Errorf("the entry block lacks %q:\n%s", want, body)
		}
	}

	for _, want := range []string{
		"store i1 true, ptr " + rec + ", align 1",
		"call void @sn_guard_at(ptr %sn.self, ptr " + rec + ", ptr @sn__work$defer1",
		"call void @sn_unguard_at(ptr %sn.self, ptr " + rec + ")",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("work lacks %q:\n%s", want, body)
		}
	}

	if !strings.Contains(out, "define internal void @sn__work$defer1(") {
		t.Error("no thunk written")
	}
}

// TestOneExitBlock holds a function's returns to one exit block: each
// stores its value into one slot and branches there, so that the
// optimizer takes a returned option apart into scalars, one phi each,
// rather than merging the whole values of several rets into one phi it
// cannot take apart.
func TestOneExitBlock(t *testing.T) {
	body := irFunction(t, emitSource(t, `package main
import "fmt"
func pick(on bool) int? {
	if on {
		return Some(1)
	}

	return None
}

func main() { fmt.Println(pick(true)) }`), "sn__pick")
	if got := strings.Count(body, "\n  ret "); got != 1 {
		t.Errorf("pick returns from %d places, want one exit block:\n%s", got, body)
	}

	if got := strings.Count(body, "br label %return."); got != 2 {
		t.Errorf("pick has %d branches to its exit block, want 2:\n%s", got, body)
	}
}

// TestPlaceReachedLast runs changedPlaces in both builds: each place is
// reached after the operands that change it, so that no address of the
// elements before they moved is read or written, and its operands run
// in the order written.
func TestPlaceReachedLast(t *testing.T) {
	runBuilds(t, "places", changedPlaces, `[1 5 3 4]
2
[2 3 4]
[1 5 3 4]
[1 0 0 0] 101
[1 5 3 4]
[1 5 3 4]
[1 5 3 4]
2
[1 5 3 4]
2
[1 3 3 4]
3
2
[1 5 3 4] 301
[1 5 3 4]
[1 5 3 4]
2
2
two
true
say 0
say 1
62
[1 5 3 4]
2
false
true
[1 5 3 4]
say 0
say 1
say 3
[2 3]
say 0
say 1
say 7
[1 7 3 4]
say 0
say 1
3
say 0
say 1
[2 3]
2
3
4
2
2
116
ther1
[1 10 3 4] [5 20 7 8]
[2 3 4]
[1 2]
[2 3 4]
`)
}
