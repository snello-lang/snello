// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import "testing"

// regionRuleTests are the programs of the rules no region decides.
var regionRuleTests = []regionTest{
	// What a ref reaches is not changed, nor lent mut.
	{"func f(n ref Node) { n.n = 1 }", []string{"cannot assign to n.n through a ref borrow"}},
	{"func f(n ref Node) { m := mut n.value; print(m) }", []string{"cannot borrow n.value as mut through a ref borrow"}},
	{"func (n ref Node) set() { n.n = 1 }", []string{"cannot assign to n.n through a ref receiver"}},
	{"func f(c ref Cursor) { c.at.text = \"a\" }", []string{"cannot assign to c.at.text through a ref borrow"}},
	{"func f(c mut Cursor) { c.at.text = \"a\" }", nil},
	// A package variable is every task's.
	{"var shared = 1\nfunc f() { shared = 2 }", []string{"shared is a package variable, shared by every task; change it through a sync.Mutex, a sync.Atomic or a sync.Counter it holds"}},
	{"var shared = 1\nfunc f() int { return shared }", nil},
	// A closure that borrows is used where it is made.
	{"func f() func() { s := \"a\".Clone(); return func() { print(s) } }", []string{"closure captures s by borrow and cannot be returned"}},
	{"func f() func() { s := \"a\".Clone(); g := func() { print(s) }; return g }", []string{"closure g captures s by borrow and cannot be returned"}},
	{"func f() func() int { n := 1; return func() int { return n } }", nil}, // a number is copied in
	{"func f() { s := \"a\".Clone(); g := func() { print(s) }; h := g; h() }", []string{"a closure that borrows cannot be copied to another variable: it is used where it is made, bound with :=, called, or passed to a call"}},
	{"func f() { s := \"a\".Clone(); g := func() {}; g = func() { print(s) }; g() }", []string{"a closure that borrows cannot be assigned with =: it is used where it is made, bound with :=, called, or passed to a call"}},
	{"func f(c bool) { s := \"a\".Clone(); g := if c { func() { print(s) } } else { func() {} }; g() }", []string{"a closure that borrows cannot be chosen by if or match, or come out of a block: it is used where it is made, bound with :=, called, or passed to a call"}},
	{"func f() func() { xs := []int{}; return xs.Clear }", []string{"xs.Clear borrows its receiver xs and cannot be returned"}},
	// ... a closure written in another told what its variables hold.
	{"func f() { s := \"a\".Clone(); g := func() { print(s) }; h := func() func() { return g }; h()() }", []string{"closure g captures s by borrow and cannot be returned"}},
	{"func f() { k := func() {}; h := func() { s := \"a\".Clone(); k = func() { print(s) } }; h(); k() }", []string{"cannot store a borrow in k from inside a closure: k is declared outside it, and what the closure borrows ends with each call"}},
	// A deferred call borrows whole variables.
	{"func f() { xs := []int{1}; defer show(ref xs[0]) }\nfunc show(n ref int) {}", []string{"a deferred call borrows only a whole variable, one that is a borrow or holds none: ref xs[0] is not one; take the value, or call it before the function returns"}},
	{"func f() { xs := []int{1}; defer show(ref xs) }\nfunc show(xs ref []int) {}", nil},
	{"func f() { s := \"a\".Clone(); g := func() { print(s) }; defer g() }", []string{"a deferred call cannot call g: it is a closure that borrows; defer the closure itself, func() { ... }()"}},
	{"func f(s ref string) { l := Line{text: s}; defer func() { print(l.text) }() }", []string{"a deferred call borrows only a whole variable, one that is a borrow or holds none: the closure captures l, which holds one"}},
}

// TestRegionRules checks the rules no region decides, with the whole
// message of each.
func TestRegionRules(t *testing.T) { runRegionTests(t, regionRuleTests) }
