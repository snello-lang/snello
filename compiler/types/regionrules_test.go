// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"testing"

	"github.com/snello-lang/snello/compiler/token"
)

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
	{"func f() { s := \"a\".Clone(); g := func() { print(s) }; h := g; h() }", []string{"a closure that borrows cannot be copied to another variable: it is used where it is made, bound with :=, called, or passed to a call; use the closure by the name it was bound to"}},
	{"func f() { s := \"a\".Clone(); g := func() {}; g = func() { print(s) }; g() }", []string{"a closure that borrows cannot be assigned with =: it is used where it is made, bound with :=, called, or passed to a call; give each closure a name of its own, with :="}},
	{"func f(c bool) { s := \"a\".Clone(); g := if c { func() { print(s) } } else { func() {} }; g() }", []string{"a closure that borrows cannot be chosen by if or match, or come out of a block: it is used where it is made, bound with :=, called, or passed to a call; choose inside the closure instead, or bind each closure to its own name"}},
	{"func f() func() { xs := []int{}; return xs.Clear }", []string{"xs.Clear borrows its receiver xs and cannot be returned"}},
	// ... a closure written in another told what its variables hold.
	{"func f() { s := \"a\".Clone(); g := func() { print(s) }; h := func() func() { return g }; h()() }", []string{"closure g captures s by borrow and cannot be returned"}},
	{"func f() { k := func() {}; h := func() { s := \"a\".Clone(); k = func() { print(s) } }; h(); k() }", []string{"cannot store a borrow in k from inside a closure: k is declared outside it, and what the closure borrows ends with each call; store in the function that owns the variable, or return what is to be stored from the closure"}},
	// A deferred call borrows whole variables.
	{"func f() { xs := []int{1}; defer show(ref xs[0]) }\nfunc show(n ref int) {}", []string{"a deferred call borrows only a whole variable or a field of one, one that is a borrow or holds none: ref xs[0] is not one; take the value, or call it before the function returns"}},
	{"func f() { xs := []int{1}; defer show(ref xs) }\nfunc show(xs ref []int) {}", nil},
	{"func f() { s := \"a\".Clone(); g := func() { print(s) }; defer g() }", []string{"a deferred call cannot call g: it is a closure that borrows; defer the closure itself, func() { ... }()"}},
	{"func f(s ref string) { l := Line{text: s}; defer func() { print(l.text) }() }", []string{"a deferred call borrows only a whole variable or a field of one, one that is a borrow or holds none: the closure captures l, which holds one"}},
}

// TestRegionRules checks the rules no region decides, with the whole
// message of each.
func TestRegionRules(t *testing.T) { runRegionTests(t, regionRuleTests) }

// TestRegionWritesThroughRef holds the one rule every write and every mut lend
// passes on the lowered form: a store to a place reached through a ref,
// a mut borrow of one, and a mut borrow taken out of one by value are
// refused, whatever construct made the step, and the same steps through
// mut borrows, reads, and ref borrows are not.
func TestRegionWritesThroughRef(t *testing.T) {
	inner := NewStruct([]*Var{NewField(token.NoPos, "n", Typ[Int])})
	holder := NewStruct([]*Var{NewField(token.NoPos, "m", NewRef(inner, true))})
	shared := NewVar(token.NoPos, "r", NewRef(holder, false))
	owned := NewVar(token.NoPos, "w", NewRef(holder, true))
	piece := NewVar(token.NoPos, "x", NewRef(inner, true))
	view := NewVar(token.NoPos, "v", NewRef(inner, false))
	chosen := NewVar(token.NoPos, "o", NewOption(NewRef(inner, false)))
	at := func(v int, path string) Operand { return Operand{Var: v, Path: path} }
	tests := []struct {
		name string
		in   Instr
		want string // the message, "" for none
	}{
		{"store through a ref and a mut borrow it reaches", Instr{Op: OpStore, Place: at(0, "*.m.*.n"), To: Temp(0)}, "cannot assign to r.*.m.*.n through a ref borrow"},
		{"store to what a ref points at", Instr{Op: OpStore, Place: at(0, "*"), To: Temp(0)}, "cannot assign to r.* through a ref borrow"},
		{"mut borrow of a mut borrow a ref reaches", Instr{Op: OpBorrow, Place: at(0, "*.m"), To: Temp(0), Mut: true}, "cannot borrow r.*.m as mut through a ref borrow"},
		{"mut borrow moved out through a ref, which the move pass refuses", Instr{Op: OpMove, Place: at(0, "*.m")}, ""},
		{"mut borrow stored out through a ref", Instr{Op: OpStore, Place: at(2, ""), To: at(0, "*.m")}, "cannot give x a mut borrow reached through a ref borrow"},
		{"mut borrow stored out of a temporary's ref", Instr{Op: OpStore, Place: at(2, ""), To: Operand{Var: NoVar, Temp: 0, Path: "*.m"}}, "cannot give x a mut borrow reached through a ref borrow"},
		{"a ref variable lent again as mut", Instr{Op: OpBorrow, Place: at(0, ""), To: Temp(0), Mut: true}, "cannot borrow r as mut through a ref borrow"},
		{"a ref variable a closure captures to point it elsewhere", Instr{Op: OpBorrow, Place: at(0, ""), To: Temp(0), Mut: true, Capture: true}, ""},
		{"store through mut borrows alone", Instr{Op: OpStore, Place: at(1, "*.m.*.n"), To: Temp(0)}, ""},
		{"mut borrow through mut borrows alone", Instr{Op: OpBorrow, Place: at(1, "*.m"), To: Temp(0), Mut: true}, ""},
		{"ref borrow through a ref", Instr{Op: OpBorrow, Place: at(0, "*.m.*"), To: Temp(0)}, ""},
		{"read through a ref", Instr{Op: OpRead, Place: at(0, "*.m.*.n")}, ""},
		{"a ref variable pointed elsewhere", Instr{Op: OpStore, Place: at(0, ""), To: Temp(0)}, ""},
		{"a mut borrow read out through a ref into a ref", Instr{Op: OpStore, Place: at(3, ""), To: at(0, "*.m")}, ""},
		{"store through a ref an option holds", Instr{Op: OpStore, Place: at(4, "?Some.?0.*.n"), To: Temp(0)}, "cannot assign to o.?Some.?0.*.n through a ref borrow"},
	}
	for _, tt := range tests {
		p := regionPasses.New().(*regionPass)
		form := &Form{Vars: []*Var{shared, owned, piece, view, chosen}, Temps: []TempInfo{{Type: NewRef(holder, false)}}, Instrs: []Instr{tt.in}}
		p.reset(&Checker{}, form, nil)
		p.number()
		p.begin(token.NoPos)
		refused := p.changesThroughRef(0, &form.Instrs[0])
		got := ""
		if len(p.faults) > 0 {
			got = p.faults[0].why
		}

		if got != tt.want || refused != (tt.want != "") {
			t.Errorf("%s: refused %v with %q, want %q", tt.name, refused, got, tt.want)
		}
	}

	// A mut borrow moved out through a ref and then stored is the move
	// pass's to refuse: the store after the move says nothing more.
	p := regionPasses.New().(*regionPass)
	form := &Form{Vars: []*Var{shared, owned, piece}, Instrs: []Instr{{Op: OpMove, Place: at(0, "*.m")}, {Op: OpStore, Place: at(2, ""), To: Operand{Var: 0, Path: "*.m", Read: 1}}}}
	p.reset(&Checker{}, form, nil)
	p.number()
	p.begin(token.NoPos)
	if p.changesThroughRef(1, &form.Instrs[1]) || len(p.faults) > 0 {
		t.Errorf("a store of what the step before moved: refused with %v, want nothing", p.faults)
	}
}
