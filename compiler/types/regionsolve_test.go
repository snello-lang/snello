// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// oracleLimit is the size of a body the oracle decides, its regions by
// its points: past it the rules written plainly take too long.
const oracleLimit = 60_000

// A regionPair is two regions, the first related to the second.
type regionPair struct{ from, to region }

// A regionOracle decides a body by the path-sensitive rules as they are
// published, one set for each relation they name and each rule applied
// until none adds a thing, to hold the solver to: which says the same of
// every body, by a faster way. It shares with it only what the pass
// recorded.
type regionOracle struct {
	p       *regionPass
	next    [][]int               // per point, the points control goes to
	live    []map[region]bool     // per point, the regions live there
	subsets []map[regionPair]bool // per point, the relations that hold
}

// newRegionOracle works out where each region is live and where each
// relation holds.
func newRegionOracle(p *regionPass) *regionOracle {
	points := 2 * len(p.steps)
	o := &regionOracle{p: p, next: make([][]int, points), live: make([]map[region]bool, points), subsets: make([]map[regionPair]bool, points)}
	for point := range points {
		o.live[point], o.subsets[point] = map[region]bool{}, map[regionPair]bool{}
		if point%2 == 0 {
			o.next[point] = []int{point + 1}
		} else {
			o.next[point] = p.after(point/2, nil)
		}
	}

	o.findLive()
	for _, f := range p.flows {
		o.subsets[2*f.step+1][regionPair{f.from, f.to}] = true
	}

	for again := true; again; {
		again = false
		for point, held := range o.subsets {
			for a := range held { // what leads on from a relation is one
				for b := range held {
					if pair := (regionPair{a.from, b.to}); a.to == b.from && a.from != b.to && !held[pair] {
						held[pair], again = true, true
					}
				}
			}

			for _, to := range o.next[point] { // and goes on while both its regions are live
				for pair := range held {
					if o.live[to][pair.from] && o.live[to][pair.to] && !o.subsets[to][pair] {
						o.subsets[to][pair], again = true, true
					}
				}
			}
		}
	}

	return o
}

// findLive marks each point from which a region may still be used, a
// region of the caller's at all of them.
func (o *regionOracle) findLive() {
	p := o.p
	for again := true; again; {
		again = false
		for step := range p.steps {
			s := &p.steps[step]
			uses, defines := p.regionsIn[s.uses.from:s.uses.to], p.regionsIn[s.defines.from:s.defines.to]
			for g := region(0); g < p.count; g++ {
				middle := slices.Contains(uses, g) || slices.Contains(p.universal, g)
				for _, to := range o.next[2*step+1] {
					middle = middle || o.live[to][g] && !o.emptied(step, g)
				}

				start := middle && !slices.Contains(defines, g) || slices.Contains(uses, g) || slices.Contains(p.universal, g)
				if middle && !o.live[2*step+1][g] {
					o.live[2*step+1][g], again = true, true
				}

				if start && !o.live[2*step][g] {
					o.live[2*step][g], again = true, true
				}
			}
		}
	}
}

// emptied reports whether the step ends a block that leaves the variable
// the region g is of empty: what is dropped further on is not what it
// held.
func (o *regionOracle) emptied(step int, g region) bool {
	b := o.p.steps[step].blockEnd(o.p, step)
	if b < 0 || !o.p.empties.any {
		return false
	}

	v := o.p.nodeOf(g)
	return v >= 0 && v < len(o.p.form.Vars) && o.p.empties.atEnd(b).has(v)
}

// holding returns, per point, the regions that hold what from holds at
// the point at, a loan of the caller's when loan is nil.
func (o *regionOracle) holding(from region, at int, loan *regionLoan) []map[region]bool {
	p := o.p
	held := make([]map[region]bool, len(o.next))
	for i := range held {
		held[i] = map[region]bool{}
	}

	held[at][from] = true
	for again := true; again; {
		again = false
		for point := range held {
			for pair := range o.subsets[point] {
				if held[point][pair.from] && !held[point][pair.to] {
					held[point][pair.to], again = true, true
				}
			}

			s := &p.steps[point/2]
			if point%2 == 1 && loan != nil && s.kills && point/2 != loan.step && s.killed.node == loan.place.node && pathWithin(loan.place.path, s.killed.path) {
				continue // the place lent is given another value
			}

			for _, to := range o.next[point] {
				for g := range held[point] {
					if o.live[to][g] && !held[to][g] {
						held[to][g], again = true, true
					}
				}
			}
		}
	}

	return held
}

// refused returns what the rules refuse of the body: each loan an access
// collides with, each that leaves with a value of the caller's, and each
// region of the caller's related to another it is not known to outlive.
func (o *regionOracle) refused() []string {
	p := o.p
	var out []string
	for i := range p.loans {
		loan := &p.loans[i]
		if loan.quiet {
			continue
		}

		held := o.holding(loan.region, 2*loan.step+1, loan)
		collides, leaves := false, false
		for point, regions := range held {
			inScope := false
			for g := range regions {
				inScope = inScope || o.live[point][g]
				leaves = leaves || slices.Contains(p.universal, g)
			}

			if point%2 == 1 || !inScope {
				continue
			}

			s := &p.steps[point/2]
			for _, a := range p.accesses[s.accesses.from:s.accesses.to] {
				collides = collides || loan.collides(a, point/2)
			}
		}

		if collides {
			out = append(out, "collides "+p.text(loan.place))
		}

		if leaves && p.outsideOf(loan) {
			out = append(out, "leaves "+p.text(loan.place))
		}
	}

	for _, u := range p.universal {
		known := p.knownFrom(u)
		for _, regions := range o.holding(u, 0, nil) {
			if slices.ContainsFunc(p.universal, func(v region) bool { return regions[v] && !known.has(int(v)) }) {
				out = append(out, "given "+regionText(p, u))
				break
			}
		}
	}

	slices.Sort(out)
	return slices.Compact(out)
}

// solvedAs says what the solver refused of the body, as the oracle does.
func solvedAs(p *regionPass) []string {
	var out []string
	for _, f := range p.faults {
		switch {
		case f.rule:
		case f.leaves:
			out = append(out, "leaves "+p.text(p.loans[f.loan].place))
		case f.loan >= 0:
			out = append(out, "collides "+p.text(p.loans[f.loan].place))
		default:
			out = append(out, "given "+regionText(p, f.from))
		}
	}

	slices.Sort(out)
	return slices.Compact(out)
}

// TestRegionOracle decides every body of the example programs, of the
// programs the checker must refuse and of the tables of the tests of the
// pass by the published rules too: the solver says the same of each.
func TestRegionOracle(t *testing.T) {
	decided, refused := 0, 0
	saved := checkedRegions
	checkedRegions = func(p *regionPass) {
		if int(p.count)*len(p.steps) > oracleLimit || len(p.loans) == 0 && len(p.universal) == 0 || p.precision > precisionLimit {
			return
		}

		decided++
		p.liveness()
		for _, f := range p.flows { // one that begins where nothing uses what it begins at is let go of at once; the first step's are the parameters'
			if from := int(f.from); f.step > 0 && !p.middleOf(f.step).has(from) && !p.always.has(from) && !slices.ContainsFunc(p.loans, func(l regionLoan) bool { return l.region == f.from }) && !p.reachedAt(f) {
				t.Errorf("%v: the relation %d > %d is made where no value that has the first is used\n%s", p.checker.file.Position(p.steps[f.step].pos), f.from, f.to, p.form)
				break
			}
		}

		want := newRegionOracle(p).refused()
		if len(want) > 0 {
			refused++
		}

		if got := solvedAs(p); !slices.Equal(got, want) {
			t.Errorf("%v: the solver refuses %q, the rules %q\n%s", p.checker.file.Position(p.steps[len(p.steps)-1].pos), got, want, p.form)
		}
	}
	defer func() { checkedRegions = saved }()

	paths, err := filepath.Glob(filepath.Join("testdata", "errors", "*.snello"))
	if err != nil {
		t.Fatal(err)
	}

	conf := libraryConfig()
	for _, path := range append(paths, examplePrograms(t)...) {
		f, file, err := parseFile(t, path)
		if err != nil {
			continue // a program the parser refuses
		}

		conf.Check("", file, f, nil)
	}

	for _, tt := range slices.Concat(regionFormTests, regionPlaceTests, regionDeferTests, regionCallTests, regionSolveTests, regionRuleTests, regionEmptyTests) {
		checkErrors(t, regionDecls+tt.src)
	}

	if decided < 5000 || refused < 30 {
		t.Errorf("%d bodies decided, %d refused: the programs are not the ones meant", decided, refused)
	}
}

// regionSolveTests are the programs that need the solver to follow the
// paths of a body, with what is refused of each.
var regionSolveTests = []regionTest{
	// What returns on one path is lent on no other.
	{"func f(names mut []string) ref string { if x := names.First() { return x }; names.Push(\"d\".Clone()); return ref names[0] }", nil},
	{"func f(names mut []string) ref string { x := ref names[0]; names.Push(\"d\".Clone()); return x }", []string{"names.*.[] lent, names.* lent mut"}},
	// A variable pointed elsewhere lets go of what it pointed at.
	{"func f() { a := \"a\".Clone(); b := \"b\".Clone(); r := ref a; r = ref b; a = \"c\".Clone(); print(r) }", nil},
	{"func f(c bool) { a := \"a\".Clone(); b := \"b\".Clone(); r := ref a; if c { r = ref b }; a = \"c\".Clone(); print(r) }", []string{"a lent, a changed"}},
	// A loop's next pass meets what the last one lent.
	{"func f(xs []string) { last := \"\"; r := ref last; for i := 0; i < 2; i++ { r = ref xs[0] }; print(r) }", nil},
	{"func f(xs []string) { last := \"\"; r := ref last; for i := 0; i < 2; i++ { xs.Push(\"a\".Clone()); print(r); r = ref xs[0] } }", []string{"xs.[] lent, xs lent mut"}},
	// The place lent given another value ends the loan of what it held.
	{"func f(a Node, b Node) { n := mut a; m := mut n.value; n = mut b; *m = \"x\".Clone(); print(n.n) }", nil},
}

// TestRegionSolve checks the programs that turn on the paths of a body.
func TestRegionSolve(t *testing.T) { runRegionTests(t, regionSolveTests) }

// TestRegionPrecision checks that a body asking too much of the
// path-sensitive rules is refused by the first steps and not followed
// for ever.
func TestRegionPrecision(t *testing.T) {
	var b strings.Builder
	b.WriteString("func f(names mut []string) ref string {\n")
	for range 1200 {
		b.WriteString("if x := names.First() { return x }\n")
	}

	b.WriteString("names.Push(\"d\".Clone())\nreturn ref names[0] }")
	got := checkErrors(t, regionDecls+b.String())
	if len(got) != 1 || !strings.Contains(got[0], "the function is too long to follow each of its paths") {
		t.Errorf("a body past the limit: %.300q, want one refusal that says it is too long", got)
	}
}

// TestRegionPaths checks that a borrow is live along the paths a function
// can take, not by the order of its lines: each kind of edge a
// form has, a branch, a loop's next pass, a break, a continue, a for loop's
// post statement, a closure's body, and the end of a block, which drops
// what it declares.
func TestRegionPaths(t *testing.T) {
	const helpers = "struct Holder { src ref string; n int }\nfunc fill(h mut Holder) {}\nfunc cond() bool { return true }\nfunc step(r ref []int) int { return 1 }\n"
	tests := []struct {
		src  string
		want []string
	}{
		// A local dies at the end of its block; a borrow of it held outside may not be used after.
		{"func f() { s := \"a\"; r := ref s; { t := \"b\".Clone(); r = ref t }; print(r) }", []string{"cannot keep a borrow of t in r: t is dropped at the end of its block at 17:64, used at 17:73"}},
		{"func f() { s := \"a\"; r := ref s; { t := \"b\".Clone(); r = ref t; print(r) } }", nil},
		{"func f() { s := \"a\"; r := ref s; { t := \"b\".Clone(); r = ref t; print(r) }; r = ref s; print(r) }", nil}, // given another borrow before its next use
		{"func f() { s := \"a\"; r := ref s; if cond() { t := \"b\".Clone(); r = ref t }; print(r) }", []string{"cannot keep a borrow of t in r: t is dropped at the end of its block"}},
		{"func f() { s := \"a\"; r := ref s; match cond() { true => { t := \"b\".Clone(); r = ref t }, false => {} }; print(r) }", []string{"cannot keep a borrow of t in r: t is dropped at the end of its block"}},
		{"func f() { s := \"a\"; r := ref s; if t := Some(\"b\".Clone()) { r = ref t }; print(r) }", []string{"cannot keep a borrow of t in r: t is dropped at the end of its block"}}, // an if binding is the body's
		// A field holds what is stored into it, and gives it up when given another value.
		{"func f() { s := \"a\"; h := Holder{src: ref s, n: 0}; { t := \"b\".Clone(); h.src = ref t }; print(h.src) }", []string{"cannot keep a borrow of t in h: t is dropped at the end of its block"}},
		{"func f() { s := \"a\"; h := Holder{src: ref s, n: 0}; { t := \"b\".Clone(); h.src = ref t; h.src = ref s }; print(h.src) }", nil},
		{"func f() { s := \"a\"; h := Holder{src: ref s, n: 0}; { t := \"b\".Clone(); h.src = ref t; h = Holder{src: ref s, n: 1} }; print(h.src) }", nil},        // the whole given a value lets go of every field's
		{"func f() { s := \"a\"; h := Holder{src: ref s, n: 0}; { t := \"b\".Clone(); h.src = ref t }; print(h.n) }", []string{"cannot keep a borrow of t in h"}}, // h is one value, whatever field is read
		{"func f() { s := \"a\"; h := Holder{src: ref s, n: 0}; { t := \"b\".Clone(); h = Holder{src: ref t, n: 1} }; print(h.n) }", []string{"cannot keep a borrow of t in h"}},
		{"func f() { s := \"a\"; h := Holder{src: ref s, n: 0}; s = \"c\"; print(h.n) }", []string{"cannot assign to s: s is borrowed by h"}},
		// A mut parameter is the caller's: a signature cannot say it now borrows anything but itself.
		{"func g(h mut Holder) { t := \"b\".Clone(); h.src = ref t }", []string{"cannot store a borrow of t in h: h is the caller's, and t is dropped when the function returns"}},
		{"func g(h mut Holder, s ref string) { h.src = s }", []string{"cannot store a borrow of s in h: h is the caller's"}},
		{"func g(h mut Holder) { h.src = h.src }", nil}, // what it held already
		{"func g(h mut Holder) { h.n = 2 }", nil},
		// Branches are exact: an access collides only with what is live on its own path.
		{"func f() { s := \"a\".Clone(); r := ref s; if cond() { s = \"b\".Clone() } else { print(r) } }", nil},
		{"func f() { s := \"a\".Clone(); r := ref s; if cond() { s = \"b\".Clone() }; print(r) }", []string{"cannot assign to s: s is borrowed by r at 17:30, used at 17:79"}},
		{"func f() { s := \"a\".Clone(); r := ref s; match cond() { true => stow(s), false => print(r) } }", nil},
		{"func f(o string?) { s := \"a\".Clone(); r := ref s; x := o ?? { stow(s); return }; print(r); print(x) }", nil}, // the side that leaves never reaches the use
		// A borrow given another value lets go of the old one; a branch that does not give it one keeps it.
		{"func f() { s := \"a\".Clone(); z := \"z\"; r := ref s; r = ref z; s = \"b\".Clone(); print(r) }", nil},
		{"func f() { s := \"a\".Clone(); z := \"z\"; r := ref s; if cond() { r = ref z }; s = \"b\".Clone(); print(r) }", []string{"cannot assign to s: s is borrowed by r"}},
		{"func f() { s := \"a\".Clone(); z := \"z\"; r := ref s; if cond() { r = ref z } else { r = ref z }; s = \"b\".Clone(); print(r) }", nil},
		// A copy holds what its source held: a mut borrow moved on, a closure copied.
		{"func f() { n := 0; a := mut n; b := a; print(n); *b += 1 }", []string{"cannot use n: n is borrowed as mut by b"}},
		{"func f() { xs := []int{1}; g := func() { xs.Push(1) }; h := g; r := ref xs; h(); print(r) }", []string{"a closure that borrows cannot be copied to another variable"}},
		// An assignment's store comes after its value: the value may read the borrow the store ends.
		{"func f() { s := \"a\".Clone(); r := ref s; s = (*r).Clone(); print(s) }", nil},
		{"func f() { s := \"a\".Clone(); r := ref s; s = \"b\".Clone(); print(r) }", []string{"cannot assign to s: s is borrowed by r"}},
		// A loop's next pass reaches what its body reads before the borrow is made.
		{"func f() { s := \"a\"; r := ref s; for i := 0; i < 2; i += 1 { print(r); t := \"b\".Clone(); r = ref t } }", []string{"cannot keep a borrow of t in r: t is dropped at the end of its block at 17:100, used in the next pass of the loop at 17:68"}},
		{"func f() { s := \"a\"; r := ref s; for i := 0; i < 2; i += 1 { t := \"b\".Clone(); r = ref t; print(r) } }", nil},
		{"func f() { s := \"a\"; r := ref s; for i := 0; i < 2; i += 1 { r = ref s; print(r); t := \"b\".Clone(); r = ref t } }", nil}, // given another borrow before the read, on every pass
		{"func f() { s := \"a\"; r := ref s; for i := 0; i < 2; i += 1 { t := \"b\".Clone(); r = ref t; if i == 1 { break } }; print(r) }", []string{"cannot keep a borrow of t in r: t is dropped where its block is left"}},
		{"func f() { s := \"a\"; r := ref s; for i := 0; i < 2; i += 1 { t := \"b\".Clone(); r = ref t; continue }; print(r) }", []string{"cannot keep a borrow of t in r"}},
		{"func f() { s := \"a\"; r := ref s; for { t := \"b\".Clone(); r = ref t; break }; print(r) }", []string{"cannot keep a borrow of t in r: t is dropped where its block is left"}},
		{"func f(xs []string) { s := \"a\"; r := ref s; for _, x := range ref xs { t := x.Clone(); r = ref t }; print(r) }", []string{"cannot keep a borrow of t in r"}},
		{"func f(xs []string) { s := \"a\"; r := ref s; for _, x := range xs { r = ref x }; print(r) }", []string{"cannot keep a borrow of x in r: x is dropped at the end of the loop's pass"}}, // a range loop's variables are each pass's own
		{"func f() { xs := []int{1}; r := ref xs; for i := 0; i < 2; i += step(r) { xs.Push(1) } }", []string{"cannot borrow xs as mut: xs is borrowed as ref by r"}},                            // the post statement runs after the body
		{"func f() { xs := []int{1}; for i := 0; i < 2; i += 1 { xs.Push(1); r := ref xs; print(r) } }", nil},
		// A value is made before it is stored: one that reads the place it is given to, or another place
		// the statement gives a value or declares, keeps what it read, a = id(a) as a = ref t.
		{"func f() { s := \"a\"; a := ref s; { t := \"b\".Clone(); a = ref t; a = a }; print(a) }", []string{"cannot keep a borrow of t in a"}},
		{"func id(s ref string) ref string { return s }\nfunc f() { s := \"a\"; a := ref s; { t := \"b\".Clone(); a = ref t; a = id(a) }; print(a) }", []string{"cannot keep a borrow of t in a"}},
		{"func f() { s := \"a\"; a := ref s; { t := \"b\".Clone(); a = ref t; a = (a) }; print(a) }", []string{"cannot keep a borrow of t in a"}},
		{"func f() { s := \"a\"; a := ref s; { t := \"b\".Clone(); a = ref t; a = match 1 { _ => a } }; print(a) }", []string{"cannot keep a borrow of t in a"}},
		{"func f() { s := \"a\"; a := ref s; { t := \"b\".Clone(); a = ref t; a = if cond() { a } else { ref s } }; print(a) }", []string{"cannot keep a borrow of t in a"}},
		{"func f() { s := \"a\"; h := Holder{src: ref s, n: 0}; { t := \"b\".Clone(); h.src = ref t; h.src = h.src }; print(h.src) }", []string{"cannot keep a borrow of t in h"}},
		{"func f() { s := \"a\"; h := Holder{src: ref s, n: 0}; { t := \"b\".Clone(); h.src = ref t; h = h }; print(h.src) }", []string{"cannot keep a borrow of t in h"}},
		{"func f() { s := \"a\"; o := Some(ref s); { t := \"b\".Clone(); o = Some(ref t); o = o }; print(o) }", []string{"cannot keep a borrow of t in o"}},
		{"func f() { s := \"a\"; p := (ref s, 1); { t := \"b\".Clone(); p = (ref t, 1); p, _ = p, 1 }; print(p) }", []string{"cannot keep a borrow of t in p"}},
		{"func f() { s := \"a\"; p := (ref s, 1); { t := \"b\".Clone(); p = (ref t, 1); p = (p) }; print(p) }", []string{"cannot keep a borrow of t in p"}},
		{"func f() { s := \"a\"; a := ref s; b := ref s; { t := \"b\".Clone(); a = ref t; a, b = b, a }; print(b) }", []string{"cannot keep a borrow of t in b"}},
		{"func f() { s := \"a\"; a := ref s; h := Holder{src: ref s, n: 0}; { t := \"b\".Clone(); a = ref t; a, h.src = a, a }; print(h.src) }", []string{"cannot keep a borrow of t in h"}},
		{"func f() { t := \"b\".Clone(); s := \"a\"; a := ref t; b := ref s; a, c := b, a; consume(t); print(c) }\nfunc consume(s string) {}", []string{"cannot move t: t is borrowed by c"}}, // a is assigned, c declared
		{"func f() { t := \"b\".Clone(); r := ref t; { r := r; consume(t); print(r) } }\nfunc consume(s string) {}", []string{"cannot move t: t is borrowed by r"}},                           // the new r holds what the r it shadows held
		{"func f() { s := \"a\"; a := ref s; b := ref s; { t := \"b\".Clone(); a = ref t; a, b = b, a; print(b) }; print(a) }", nil},                                                          // a holds s again, b dies with t
		{"func f() { s := \"a\"; a := ref s; a = a; r := ref s; { r := r; print(r) }; print(a) }", nil},
		// An if-binding that binds an owned value's part moves it first, as a match does: the binding holds what it held.
		{"func f(o (mut int)?) { if p := o { *p = 2 } }", nil},
		{"func f(o (mut int)?) { if p := o { *p = 2 }; print(o) }", []string{"use of moved value o"}},
		// A tuple holds the borrow a part makes, (mut j, 1) as a name given mut j does; passed to a call it lends j once.
		{"func bump(t (mut int, int)) int { a, _ := t; *a = 2; return 9 }\nfunc f() { j := 0; n := bump((mut j, 1)); print(n, j) }", nil},
		{"func bump(t (mut int, int)) int { a, _ := t; *a = 2; return 9 }\nfunc f() { j := 0; t := (mut j, 1); n := bump(t); print(n, j) }", nil},
		{"func two(t (mut int, int), k mut int) int { return 9 }\nfunc f() { j := 0; n := two((mut j, 1), mut j); print(n) }", []string{"cannot borrow j as mut: j is already borrowed as mut"}},
		{"func first(xs ref []int) ref int { return ref xs[0] }\nfunc two(t (ref int, int), k mut []int) int { return 9 }\nfunc f() { xs := []int{1}; n := two((first(ref xs), 1), mut xs); print(n) }", []string{"cannot borrow xs as mut: xs is borrowed as ref"}}, // a borrow another call returned stays lent
		// A closure's body is a graph of its own; a variable from outside it may be used after it.
		{"func f() { s := \"a\"; r := ref s; set := func() { t := \"b\".Clone(); r = ref t }; set(); print(r) }", []string{"cannot store a borrow in r from inside a closure: r is declared outside it"}},
		{"func f() { s := \"a\"; r := ref s; show := func() { t := \"b\".Clone(); q := ref t; print(q) }; show(); print(r) }", nil},
		{"func f() { xs := []int{1}; r := ref xs; g := func() { xs.Push(1) }; g(); print(r) }", []string{"cannot borrow xs as mut: xs is borrowed as ref by r"}}, // made here, the closure borrows what it captures
		// A returned borrow is followed on every path to the return.
		{"func g(s ref string) ref string { r := s; if cond() { z := \"z\"; r = ref z; return r }; return r }", []string{"cannot return a borrow of local z"}},
		{"func g(s ref string, t ref string) ref string { return s }", []string{"returns a borrow but has two borrowed parameters"}},
	}
	for _, tt := range tests {
		got := checkErrors(t, prelude+helpers+tt.src)
		if len(got) != len(tt.want) {
			t.Errorf("%s:\n  got %d errors %q\n  want %d %q", tt.src, len(got), got, len(tt.want), tt.want)
			continue
		}

		for i := range got {
			if !strings.Contains(got[i], tt.want[i]) {
				t.Errorf("%s:\n  got  %q\n  want %q", tt.src, got[i], tt.want[i])
			}
		}
	}
}

// TestRegionModel checks that a borrow is followed as a program runs, where
// the order of its text does not: a copy of a borrow, a guard that
// fails, a match that consumes its value, a closure's body, a range
// loop's elements and its passes, a deferred call, a Drop, a block's
// value, and a store through a borrow.
func TestRegionModel(t *testing.T) {
	const helpers = "struct Holder { src ref string; n int }\nstruct Peek impl Drop { src ref string }\nfunc (p mut Peek) Drop() { print(p.src) }\nfunc cond() bool { return true }\nfunc drain(xs []string) {}\nstruct Count { n int; name string }\nfunc bump(c mut Count) { c.n += 1 }\nfunc keep2(c Count) {}\nfunc show(h mut Holder) {}\nfunc peek(x ref int) {}\nfunc apply(g func()) { g() }\nstruct Wrap { in Holder }\nstruct Point { h mut Holder }\nstruct Server { n int; name string }\nfunc (s mut Server) cleanup() { s.n = 0 }\nfunc keep3(s Server) {}\nfunc get() int? { return Some(1) }\n"
	tests := []struct {
		src  string
		want []string
	}{
		// A value may borrow its own data, which neither moves nor changes while the borrow is used.
		{"struct V { r ref string; own string }\nfunc f(a ref string) { v := V{r: a, own: \"b\".Clone()}; v.r = ref v.own; print(v.r) }", nil},
		{"struct V { r ref string; own string }\nfunc f(a ref string) { v := V{r: a, own: \"b\".Clone()}; x := ref v.own; v.r = x; print(v.r) }", nil},
		{"struct V { r ref string?; own string }\nfunc f() { v := V{r: None, own: \"b\".Clone()}; v.r = Some(ref v.own); print(v.r) }", nil},
		{"struct In { r ref string }\nstruct V { in In; own string }\nfunc f(a ref string) { v := V{in: In{r: a}, own: \"b\".Clone()}; v.in.r = ref v.own; print(v.in.r) }", nil},
		{"struct V { r ref string; own string }\nfunc f(v V) V { v.r = ref v.own; return v }", []string{"cannot move v: v.own is borrowed by v"}},
		{"struct V { r ref string; own string }\nfunc (v mut V) point() { v.r = ref v.own }", []string{"cannot store a borrow of v.own in v: v is the caller's, which may change or free v.own while the borrow is kept"}},
		{"struct V { r ref string; own string }\nfunc f(v mut V) { v.r = v.r }", nil},                                               // what it held already
		{"struct N { v int; next *N? }\nfunc f(head mut N) { cur := mut head; for { n := cur.next ?? break; cur = mut *n } }", nil}, // a chain walked through a borrow

		// A copy of a ref borrow holds what it held: the source may be given another without freeing it.
		{"func g(p ref string) ref string { z := \"z\".Clone(); r := ref z; q := r; r = p; print(r); return q }", []string{"cannot return a borrow of local z"}},
		{"func f() { s := \"a\".Clone(); z := \"z\".Clone(); r := ref s; q := r; r = ref z; stow(s); print(q, r) }", []string{"cannot move s: s is borrowed by q"}},
		{"func f() { s := \"a\"; r := ref s; { h := Holder{src: ref s, n: 0}; r = h.src }; print(r) }", nil}, // r holds s, which outlives h
		{"func f() { s := \"a\".Clone(); r := ref s; q := r; r = ref s; s = \"b\".Clone(); print(r) }", []string{"cannot assign to s: s is borrowed by r"}},
		// A borrow read through another keeps what it points to lent, not the variable: the variable may point elsewhere.
		{"func f(m mut map[string]string, n mut map[string]string) { r := ref m; x := r.Get(\"a\"); r = ref n; print(x) }", nil},
		{"func f(m mut map[string]string, n mut map[string]string) { r := ref m; x := r.Get(\"a\"); r = ref n; m.Remove(\"a\"); print(x) }", []string{"cannot borrow m as mut: m is borrowed as ref by x"}},
		{"func f(m mut map[string]string) { r := mut m; x := r.Get(\"a\"); r.Remove(\"a\"); print(x) }", []string{"cannot borrow r as mut: r is borrowed as ref by x"}},
		// A guard that fails goes on to the next arm, with what it did.
		{"func f() { s := \"a\".Clone(); z := \"z\".Clone(); r := ref s; n := 1; match n { 1 if (if n == 1 { r = ref z; false } else { false }) => print(1), _ => stow(z) }; print(r) }", []string{"cannot move z: z is borrowed by r"}},
		{"func f() { s := \"a\".Clone(); z := \"z\".Clone(); r := ref s; n := 1; match { (if n == 1 { r = ref z; false } else { false }) => print(1), n > 0 => stow(z), _ => {} }; print(r) }", []string{"cannot move z: z is borrowed by r"}},
		// A match that binds a part by value consumes its value before any arm.
		{"func f() { o := Some(\"p\".Clone()); r := ref o; n := 1; match o { Some(x) if n == 0 => stow(x), Some(y) => { stow(y); print(r) }, None => {} } }", []string{"cannot move o: o is borrowed by r"}},
		// A value carried out of a block or an arm holds what the block's names held.
		{"func f() { s := \"a\"; x := if cond() { t := \"b\".Clone(); ref t } else { ref s }; print(x) }", []string{"cannot keep a borrow of t: t is dropped at the end of its block"}},
		{"func f() { s := \"a\"; x := match cond() { true => { t := \"b\".Clone(); ref t }, false => ref s }; print(x) }", []string{"cannot keep a borrow of t: t is dropped at the end of its block"}},
		{"func f(m mut map[string]string) { x := match m.Get(\"a\") { Some(v) => v, None => return }; m.Remove(\"a\"); print(x) }", []string{"cannot borrow m as mut: m is borrowed as ref by x"}},
		{"func f() { s := \"a\"; x := if cond() { r := ref s; r } else { ref s }; print(x) }", nil},
		// A closure's body may not store a borrow in a variable from outside it, nor through one.
		{"func f() { s := \"a\"; z := \"z\"; r := ref s; set := func() { r = ref z }; set(); print(r) }", []string{"cannot store a borrow in r from inside a closure"}},
		{"func f() { s := \"a\"; r := ref s; outer := func() { t := \"b\".Clone(); inner := func() { r = ref t }; inner() }; outer(); print(r) }", []string{"cannot store a borrow in r from inside a closure"}},
		{"func f() { s := \"a\"; r := ref s; show := func() { q := r; print(q) }; show() }", nil},
		// A closure reads a borrow variable it captures when it is called: the variable may not point elsewhere meanwhile.
		{"func f() { s := \"a\"; r := ref s; g := func() { print(r) }; { t := \"b\".Clone(); r = ref t }; g() }", []string{"cannot assign to r: r is borrowed by g"}},
		// A closure assigned with = holds what it captures, as one bound with := does.
		{"func f() { g := func() {}; { t := \"b\".Clone(); g = func() { print(t) } }; g() }", []string{"a closure that borrows cannot be assigned with ="}},
		{"func f() { s := \"a\".Clone(); g := func() {}; g = func() { print(s) }; stow(s); g() }", []string{"a closure that borrows cannot be assigned with ="}},
		// A range loop's borrowed elements keep the collection lent, past a break; a loop over nothing runs none of its body.
		{"func f(xs []string) { for _, x := range ref xs { drain(xs); print(x); break } }", []string{"cannot move xs: xs is borrowed by x"}},
		{"func f(xs mut []int) { for _, x := range xs { xs.Clear(); print(*x); break } }", []string{"cannot borrow xs as mut: xs is already borrowed as mut by x"}},
		{"func f(xs []string) { s := \"a\".Clone(); z := \"z\"; r := ref s; stow(s); for _, x := range ref xs { r = ref z }; print(r) }", []string{"cannot move s: s is borrowed by r"}},
		// A store through a mut borrow is a store into what it points to, and lets go of what it held, when the borrow has one place it may point to.
		{"func f() { s := \"a\"; h := Holder{src: ref s, n: 0}; { t := \"b\".Clone(); m := mut h; m.src = ref t }; print(h.src) }", []string{"cannot keep a borrow of t in h: t is dropped at the end of its block"}},
		{"func f() { s := \"a\"; z := \"z\"; h := Holder{src: ref s, n: 0}; m := mut h; m.src = ref z; print(h.src) }", nil},
		{"func f() { s := \"a\"; z := \"z\"; h := Holder{src: ref s, n: 0}; m := mut h; { t := \"b\".Clone(); m.src = ref t; m.src = ref z }; print(h.src) }", []string{"cannot keep a borrow of t in h: t is dropped at the end of its block"}},                     // a store through a borrow lets go of nothing
		{"func f() { s := \"a\"; z := \"z\"; h := Holder{src: ref s, n: 0}; m := mut h; { t := \"b\".Clone(); m.src = ref t; m.src = ref z; print(m.src) }; print(h.src) }", []string{"cannot keep a borrow of t in h: t is dropped at the end of its block"}},       // a store through a borrow lets go of nothing
		{"func f() { s := \"a\"; z := \"z\"; h := Holder{src: ref s, n: 0}; h2 := Holder{src: ref s, n: 0}; { t := \"b\".Clone(); h.src = ref t; m := mut h; if cond() { m = mut h2 }; m.src = ref z }; print(h.src) }", []string{"cannot keep a borrow of t in h"}}, // m may point to h2: h keeps what it held
		// A struct copied to another variable keeps each borrow in the field that holds it: the field may be given another.
		{"func f() { s := \"a\"; g := Holder{src: ref s, n: 0}; { t := \"b\".Clone(); h := Holder{src: ref t, n: 0}; g = h; g.src = ref s }; print(g.src) }", nil},
		{"func f() { s := \"a\"; g := Holder{src: ref s, n: 0}; { t := \"b\".Clone(); h := Holder{src: ref t, n: 0}; g = h; g.n = 1 }; print(g.src) }", []string{"cannot keep a borrow of t in g"}},
		// A closure may give a variable holding a borrow a value that carries none.
		{"func f() { s := \"a\"; cur := Some(ref s); clear := func() { cur = None }; clear(); print(cur) }", nil},
		{"func f() { s := \"a\"; cur := Some(ref s); set := func() { z := \"z\".Clone(); cur = Some(ref z) }; set(); print(cur) }", []string{"cannot store a borrow in cur from inside a closure"}},
		// A mut parameter is the caller's: the store cannot be seen by the caller, so it is refused where it is written.
		{"func g(h mut Holder, t ref string) { h.src = t }", []string{"cannot store a borrow of t in h: h is the caller's"}},
		// A deferred call holds what it borrows until the function returns.
		{"func f() { { t := \"b\".Clone(); defer read(ref t) } }", []string{"cannot keep a borrow of t in the deferred call: t is dropped at the end of its block", "and the deferred call runs when the function returns"}},
		{"func f() { s := \"a\".Clone(); defer read(s); stow(s) }", []string{"cannot move s: s is borrowed by the deferred call"}},
		{"func f() { s := \"a\".Clone(); defer func() { print(s) }(); stow(s) }", []string{"cannot move s: s is borrowed by the deferred call"}},
		{"func f() { s := \"a\".Clone(); defer read(ref s) }", nil},
		{"func f() int { c := Count{n: 1, name: \"c\"}; defer bump(mut c); c.n += 1; s := ref c; return s.n }", nil}, // a whole variable is reached only when the call runs
		{"func f() { c := Count{n: 1, name: \"c\"}; defer bump(mut c); keep2(c) }", []string{"cannot move c: c is borrowed by the deferred call"}},
		{"func f() { s := \"a\"; h := Holder{src: ref s, n: 1}; defer show(mut h); h.n = 2 }", []string{"a deferred call borrows only a whole variable or a field of one, one that is a borrow or holds none: mut h is not one"}}, // what h borrows would be read when the call runs
		{"func f() { xs := []int{1}; defer peek(ref xs[0]); grow(mut xs) }", []string{"a deferred call borrows only a whole variable or a field of one, one that is a borrow or holds none: ref xs[0] is not one"}},               // an element may move before then
		{"struct G { a string }\nfunc of(a string) G { return G{a: a} }\nfunc f() { defer fmt.Println(of(\"d\".Clone()).a) }", []string{"a deferred call reads what it prints when it runs, after the defer statement drops of(...): keep of(...) in a variable first"}},
		{"struct G { a string }\nfunc of(a string) G { return G{a: a} }\nfunc f() { g := of(\"d\".Clone()); defer fmt.Println(g.a) }", nil},
		{"const shown = \"%v %v\\n\"\nfunc f() { g := \"x\".Clone(); defer fmt.Printf(\"%v\\n\", g); defer fmt.Printf(shown, g, 1) }", nil},                                                                                                                                                                                                                             // a format, a literal or a constant, outlives the function
		{"func f() { defer peek(ref os.O_RDONLY); defer peek(ref 3) }", nil},                                                                                                                                                                                                                                                                                            // another package's constant outlives the function as this one's does
		{"enum E { A([]int); B(int) }\nfunc mk() E { return A([]int{1}) }\nfunc f() int { z := []int{7}; r := ref z[0]; match ref mk() { A(items) => { r = ref items[0] }, _ => {} }; return *r }", []string{"cannot keep a borrow of mk() in r: mk() is dropped at the end of the statement that begins at"}},                                                          // a binding of a temporary kept past its statement
		{"struct W { xs []int }\nfunc mk() W { return W{xs: []int{1}} }\nfunc (w ref W) Items() ref []int { return ref w.xs }\nfunc f() int { z := 7; r := ref z; for _, x := range mk().Items() { r = x }; return *r }", []string{"cannot keep a borrow of mk() in r: mk() is dropped at the end of the statement that begins at"}},                                    // a range's variable of a temporary kept past the loop
		{"struct B { xs []string }\nfunc (b ref B) First() (ref string)? { return None }\nfunc mkb() B { return B{xs: []string{\"a\"}} }\nfunc f() { z := \"z\"; r := ref z; if match mkb().First() { Some(v) => { r = v; true }, None => false } { print(r) } }", []string{"cannot keep a borrow of mkb() in r: mkb() is dropped after the condition that begins at"}}, // a condition's temporary dies once it is decided
		{"func f() { z := \"z\"; t := (ref z, 0); { w := \"w\".Clone(); t = (ref w, 1) }; print(t) }", []string{"cannot keep a borrow of w in t: w is dropped at the end of its block"}},                                                                                                                                                                                // a tuple carries its elements' borrows
		{"func f() { z := \"z\"; a := ref z; { w := \"w\".Clone(); a, _ = (ref w, 1) }; print(a) }", []string{"cannot keep a borrow of w in a: w is dropped at the end of its block"}},                                                                                                                                                                                  // a part of a tuple taken apart carries the tuple's
		{"struct W { xs []int }\nfunc mk() W { return W{xs: []int{1}} }\nfunc (w ref W) Items() ref []int { return ref w.xs }\nfunc f() int { n := 0; for _, x := range mk().Items() { n += *x }; return n }", nil},                                                                                                                                                     // used inside the loop
		{"struct G { a string }\nfunc of(a string) G { return G{a: a} }\nfunc f() { defer print(of(\"d\".Clone()).a) }", []string{"after the defer statement drops of(...)"}},                                                                                                                                                                                           // a built-in prints a part of a temporary too
		{"struct G { a string; xs []string }\nstruct H { g G }\nfunc h(a string) H { return H{g: G{a: a}} }\nfunc f() { defer fmt.Println(h(\"d\".Clone()).g.xs[0]) }", []string{"after the defer statement drops h(...)"}},
		{"func v() []string { return []string{\"v\".Clone()} }\nfunc f() { defer fmt.Println(v()[0]); defer fmt.Println(v()[0].Len()) }", []string{"after the defer statement drops v()"}},
		// A deferred call on a borrow variable reads it when it runs: it may not be pointed elsewhere before, and what it points to is held as it would be by the variable.
		{"func (s mut Server) Run() { defer s.cleanup(); s.n = 1 }", nil},
		{"func f(a mut Server, b mut Server) { s := mut *a; defer s.cleanup(); s = mut *b }", []string{"cannot assign to s: s is borrowed by the deferred call"}},
		{"func f() { h := Server{n: 0, name: \"s\"}; r := mut h; defer r.cleanup(); r.n = 1; keep3(h) }", []string{"cannot move h: h is borrowed by the deferred call"}},
		{"func f() { h := Server{n: 0, name: \"s\"}; r := mut h; defer func() { r.cleanup() }(); r.n = 1 }", nil},
		{"func f() { s := \"a\"; r := ref s; { t := \"b\".Clone(); r = ref t; defer read(r) } }", []string{"cannot keep a borrow of t in the deferred call: t is dropped at the end of its block"}},
		// A closure that borrows is used where it is made: bound with :=, called, or passed to a call.
		{"func f() { s := \"a\"; g := if cond() { func() { print(s) } } else { func() {} }; g() }", []string{"a closure that borrows cannot be chosen by if or match, or come out of a block"}},
		{"func f() { s := \"a\".Clone(); g := func() { print(s) }; g(); stow(s) }", nil},
		{"func f(xs mut []int) { n := 0; apply(func() { n += 1 }) }", nil},
		{"func f() { s := \"a\".Clone(); r := ref s; func() { stow(s) }(); print(r) }", []string{"cannot move s: s is borrowed by r"}}, // a closure that moves what it captures moves it where it is made
		// A deferred call borrows only whole variables that hold no borrow.
		{"func f() { s := \"a\"; h := Holder{src: ref s, n: 1}; defer func() { print(h.n) }() }", []string{"a deferred call borrows only a whole variable or a field of one, one that is a borrow or holds none: the closure captures h, which holds one"}},
		{"func f() { s := \"a\".Clone(); g := func() { print(s) }; defer g() }", []string{"a deferred call cannot call g: it is a closure that borrows"}},
		{"func f() { s := \"a\".Clone(); defer apply(func() { print(s) }) }", []string{"a deferred call borrows only a whole variable or a field of one, one that is a borrow or holds none", "defer a closure that makes the call"}},
		{"func f() { s := \"a\"; g := match cond() { true => func() { print(s) }, false => func() {} }; g() }", []string{"a closure that borrows cannot be chosen by if or match, or come out of a block"}},
		{"func f() { c := Count{n: 1, name: \"c\"}; defer func() { print(c.n) }(); c.n = 2 }", nil},
		// Each arm of a match makes its own accesses.
		{"func f(st mut State) { r := ref st; match st { Failed(x) => { *x = \"n\".Clone(); print(r) }, _ => {} } }", []string{"cannot borrow st as mut: st is borrowed as ref by r"}},
		// A return or a call that never returns drops what every open block declares; replacing a value whose Drop reads a borrow runs that Drop.
		{"func f() { s := \"a\"; p := Peek{src: ref s}; t := \"b\".Clone(); p.src = ref t; return }", []string{"cannot keep a borrow of t in p", "used when p is dropped"}},
		{"func f() { s := \"a\"; p := Peek{src: ref s}; t := \"b\".Clone(); p.src = ref t; os.Exit(1) }", []string{"cannot keep a borrow of t in p", "used when p is dropped"}},
		{"func f() { s := \"a\"; p := Peek{src: ref s}; t := \"b\".Clone(); p.src = ref t; if cond() { os.Exit(1) }; p.src = ref s }", []string{"cannot keep a borrow of t in p", "used when p is dropped"}},
		{"func f() int? { s := \"a\"; p := Peek{src: ref s}; { t := \"b\".Clone(); p.src = ref t; n := get()?; p.src = ref s; print(n) }; return Some(0) }", []string{"cannot keep a borrow of t in p", "used when p is dropped"}},
		// A guard that fails drops what its pattern bound by value, on its way to the next arm.
		{"func f() { s := \"a\".Clone(); r := ref s; o := Some(\"p\".Clone()); match o { Some(v) if (if cond() { r = ref v; false } else { false }) => print(1), _ => print(r) } }", []string{"cannot keep a borrow of v in r: v is dropped at the end of its block"}},
		{"func f() { s := \"a\".Clone(); r := ref s; o := Some(\"p\".Clone()); match o { Some(v) if (if cond() { r = ref v; true } else { false }) => print(r), _ => print(1) } }", nil},
		// A select case and the right side of || are each their own path; a break leaves only the innermost loop.
		{"func f(ch chan string) { s := \"a\"; r := ref s; select {\ncase <-ch:\n t := \"b\".Clone(); r = ref t\ndefault:\n}\nprint(r) }", []string{"cannot keep a borrow of t in r: t is dropped at the end of its block"}},
		{"func f(c bool) { s := \"a\"; r := ref s; { t := \"b\".Clone(); r = ref t; ok := c || (if true { r = ref s; true } else { r = ref s; true }); print(ok) }; print(r) }", []string{"cannot keep a borrow of t in r"}},
		{"func f() { s := \"a\"; r := ref s; for i := 0; i < 2; i += 1 { print(r); for j := 0; j < 2; j += 1 { t := \"b\".Clone(); r = ref t; break } } }", []string{"cannot keep a borrow of t in r", "used in the next pass of the loop"}},
		{"func f() { s := \"a\"; p := Peek{src: ref s}; { t := \"b\".Clone(); p.src = ref t }; p = Peek{src: ref s} }", []string{"cannot keep a borrow of t in p"}},
		// && and || evaluate their right side only on one path.
		{"func f(c bool) { s := \"a\"; r := ref s; { t := \"b\".Clone(); r = ref t; ok := c && (if true { r = ref s; true } else { r = ref s; true }); print(ok) }; print(r) }", []string{"cannot keep a borrow of t in r"}},
		// A literal or a variant carried out of a block holds what it holds.
		{"func f() { s := \"a\"; h := if cond() { t := \"b\".Clone(); Holder{src: ref t, n: 1} } else { Holder{src: ref s, n: 0} }; print(h.src) }", []string{"cannot keep a borrow of t: t is dropped at the end of its block"}},
		// A store reaching the caller's places is followed through a copy, a literal and a field.
		{"func g(l mut Holder, name ref string) { m := l; m.src = name }", []string{"cannot store a borrow of name in l: l is the caller's"}},
		{"func g(l mut Wrap, name ref string) { l.in = Holder{src: name, n: 0} }", []string{"cannot store a borrow of name in l: l is the caller's"}},
		{"func g(w Point, name ref string) { w.h.src = name }", []string{"cannot store a borrow of name in w: w is the caller's"}},
		{"func g(w Point, name ref string) { local := Holder{src: name, n: 0}; w.h = mut local; w.h.src = name; print(w.h.n) }", nil}, // the field pointed at the function's own
		{"func g(l mut Holder) { l.src = l.src }", nil},
		{"func f() { s := \"a\"; h := Holder{src: ref s, n: 0}; w := Point{h: mut h}; { t := \"b\".Clone(); w.h.src = ref t }; print(h.src) }", []string{"cannot keep a borrow of t in h"}},
		// A Drop may read what its value borrows: the drop is a use, so what it borrows must outlive it.
		{"func f() { s := \"a\"; p := Peek{src: ref s}; { t := \"b\".Clone(); p.src = ref t } }", []string{"cannot keep a borrow of t in p: t is dropped at the end of its block", "used when p is dropped"}},
		{"func f() { s := \"a\"; p := Peek{src: ref s}; print(p.src) }", nil},
		// A store into an element through a borrow of the slice reaches the slice: it adds what it stores, and lets go of nothing.
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc set<T>(xs mut []T, x T) { xs[0] = x }\nfunc f() { a := \"a\".Clone(); b := bagOf<ref string>(ref a, ref a); { t := \"t\".Clone(); mb := mut b; mb.items[0] = ref t }; print(b.items) }", []string{"cannot keep a borrow of t in b"}},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc set<T>(xs mut []T, x T) { xs[0] = x }\nfunc f() { a := \"a\".Clone(); b := bagOf<ref string>(ref a, ref a); { t := \"t\".Clone(); mv := mut b.items; mv[0] = ref t }; print(b.items) }", []string{"cannot keep a borrow of t in b"}},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc set<T>(xs mut []T, x T) { xs[0] = x }\nfunc f() { a := \"a\".Clone(); b := bagOf<ref string>(ref a, ref a); { t := \"t\".Clone(); mv := mut b.items[0:1]; mv[0] = ref t }; print(b.items) }", []string{"cannot keep a borrow of t in b"}},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc set<T>(xs mut []T, x T) { xs[0] = x }\nfunc f() { a := \"a\".Clone(); b := bagOf<ref string>(ref a, ref a); o := Some(b); { t := \"t\".Clone(); if p := mut o { p.items[0] = ref t } }; print(o) }", []string{"cannot keep a borrow of t in o"}},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc set<T>(xs mut []T, x T) { xs[0] = x }\nfunc f() { a := \"a\".Clone(); b := bagOf<ref string>(ref a, ref a); { t := \"t\".Clone(); set(mut b.items, ref t) }; print(b.items) }", []string{"cannot keep a borrow of t in b"}},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc set<T>(xs mut []T, x T) { xs[0] = x }\nfunc f() { a := \"a\".Clone(); b := bagOf<ref string>(ref a, ref a); c := \"c\".Clone(); mv := mut b.items; mv[1] = ref c; print(b.items) }", nil},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc set<T>(xs mut []T, x T) { xs[0] = x }\nfunc f() { a := \"a\".Clone(); b := bagOf<ref string>(ref a, ref a); c := \"c\".Clone(); mv := mut b.items; mv[1] = ref c; c = \"d\".Clone(); print(b.items, c) }", []string{"cannot assign to c: c is borrowed by b"}},
		// An element of a slice of borrows read out is a copy of what the slice holds, as a ref field read out is: the slice stays free, the owners lent.
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc set<T>(xs mut []T, x T) { xs[0] = x }\nfunc f() { a := \"a\".Clone(); b := bagOf<ref string>(ref a, ref a); c := \"c\".Clone(); x := b.items[0]; b = bagOf<ref string>(ref c, ref c); print(x, b.items) }", nil},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc set<T>(xs mut []T, x T) { xs[0] = x }\nfunc f() { a := \"a\".Clone(); b := bagOf<ref string>(ref a, ref a); x := b.items[0]; b.items.Push(x); print(b.items) }", nil},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc set<T>(xs mut []T, x T) { xs[0] = x }\nfunc f() { a := \"a\".Clone(); b := bagOf<ref string>(ref a, ref a); x := b.items[0]; a = \"z\".Clone(); print(x) }", []string{"cannot assign to a: a is borrowed by x"}},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc set<T>(xs mut []T, x T) { xs[0] = x }\nfunc f() { a := \"a\".Clone(); b := bagOf<ref string>(ref a, ref a); r := ref b.items; x := r[0]; a = \"z\".Clone(); print(x) }", []string{"cannot assign to a: a is borrowed by x"}},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc set<T>(xs mut []T, x T) { xs[0] = x }\nfunc f() { a := \"a\".Clone(); b := bagOf<ref string>(ref a, ref a); c := \"c\".Clone(); x := b.items.First() ?? return; b = bagOf<ref string>(ref c, ref c); print(x, b.items) }", nil},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc set<T>(xs mut []T, x T) { xs[0] = x }\nfunc f() { a := \"a\".Clone(); b := bagOf<ref string>(ref a, ref a); x := b.items.Last() ?? return; a = \"z\".Clone(); print(x) }", []string{"cannot assign to a: a is borrowed by x"}},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc set<T>(xs mut []T, x T) { xs[0] = x }\nfunc f() { a := \"a\".Clone(); b := bagOf<ref string>(ref a, ref a); for _, x := range b.items { b.items.Push(x) } }", []string{"cannot borrow b.items as mut: b.items is borrowed as ref by the range loop"}},
		// A value read through a borrow held in a field holds what the borrow points at holds.
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nstruct MutView<T> { r mut []T }\nstruct Named { name ref string; n int }\nstruct Inner { s ref string }\nstruct Outer { r ref Inner }\nfunc f() { t := \"t\".Clone(); inner := Inner{s: ref t}; h := Outer{r: ref inner}; x := h.r.s; t = \"u\".Clone(); print(x) }", []string{"cannot assign to t: t is borrowed by x"}},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nstruct MutView<T> { r mut []T }\nstruct Named { name ref string; n int }\nstruct Inner { s ref string }\nstruct Outer { r ref Inner }\nfunc f() { t := \"t\".Clone(); inner := Inner{s: ref t}; h := Outer{r: ref inner}; x := (*h.r).s; t = \"u\".Clone(); print(x) }", []string{"cannot assign to t: t is borrowed by x"}},
		// A store into an element through a mut borrow held in a field, or into a part of an element, reaches the slice.
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nstruct MutView<T> { r mut []T }\nstruct Named { name ref string; n int }\nstruct Inner { s ref string }\nstruct Outer { r ref Inner }\nfunc f() { t := \"t\".Clone(); a := \"a\".Clone(); b := bagOf<ref string>(ref a, ref a); { u := \"u\".Clone(); h := MutView<ref string>{r: mut b.items}; h.r[0] = ref u }; print(b.items) }", []string{"cannot keep a borrow of u in b"}},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nstruct MutView<T> { r mut []T }\nstruct Named { name ref string; n int }\nstruct Inner { s ref string }\nstruct Outer { r ref Inner }\nfunc f() { t := \"t\".Clone(); n := Named{name: ref t, n: 1}; b := bagOf<Named>(n, n); { u := \"u\".Clone(); mv := mut b.items; mv[0].name = ref u }; print(*b.items[0].name) }", []string{"cannot keep a borrow of u in b"}},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nstruct MutView<T> { r mut []T }\nstruct Named { name ref string; n int }\nstruct Inner { s ref string }\nstruct Outer { r ref Inner }\nfunc f() { t := \"t\".Clone(); n := Named{name: ref t, n: 1}; b := bagOf<Named>(n, n); { u := \"u\".Clone(); mv := mut b.items; mv[0] = Named{name: ref u, n: 2} }; print(*b.items[0].name) }", []string{"cannot keep a borrow of u in b"}},
		// A value made part of a value of another type, a nested literal or a generic call's result, is held in the whole part it goes into: a part read out of it holds what it borrows.
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct MutView<T> { r mut []T }\nstruct Named { name ref string; n int }\nstruct Inner { s ref string }\nstruct Outer { r ref Inner }\nstruct Wraps { o Outer }\nfunc f() { t := \"t\".Clone(); inner := Inner{s: ref t}; w := Wraps{o: Outer{r: ref inner}}; x := *w.o.r; t = \"u\".Clone(); print(x.s) }", []string{"cannot assign to t: t is borrowed by x"}},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct MutView<T> { r mut []T }\nstruct Named { name ref string; n int }\nstruct Inner { s ref string }\nstruct Outer { r ref Inner }\nstruct Wraps { o Outer }\nfunc f() { t := \"t\".Clone(); n := Named{name: ref t, n: 1}; b := bagOf<Named>(n, n); x := b.items[0]; t = \"u\".Clone(); print(x.n) }", []string{"cannot assign to t: t is borrowed by x"}},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct MutView<T> { r mut []T }\nstruct Named { name ref string; n int }\nstruct Inner { s ref string }\nstruct Outer { r ref Inner }\nstruct Wraps { o Outer }\nfunc f() { t := \"t\".Clone(); n := Named{name: ref t, n: 1}; b := bagOf<Named>(n, n); x := b.items[0].name; t = \"u\".Clone(); print(x) }", []string{"cannot assign to t: t is borrowed by x"}},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct MutView<T> { r mut []T }\nstruct Named { name ref string; n int }\nstruct Inner { s ref string }\nstruct Outer { r ref Inner }\nstruct Wraps { o Outer }\nfunc f() { t := \"t\".Clone(); n := Named{name: ref t, n: 1}; b := bagOf<Named>(n, n); x := ref b.items[0]; t = \"u\".Clone(); print(x.n) }", []string{"cannot assign to t: t is borrowed by x"}},
		// A store through an element that is a mut borrow reaches what it points to; a Push through a borrow held in a field is refused, as one through a borrow variable is.
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct MutView<T> { r mut []T }\nstruct Named { name ref string; n int }\nstruct Inner { s ref string }\nstruct Outer { r ref Inner }\nstruct Wraps { o Outer }\nfunc f() { t := \"t\".Clone(); a := \"a\".Clone(); n := Named{name: ref a, n: 1}; { b := oneOf<mut Named>(mut n); u := \"u\".Clone(); b.items[0].name = ref u }; print(n.name) }", []string{"cannot keep a borrow of u in n"}},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct MutView<T> { r mut []T }\nstruct Named { name ref string; n int }\nstruct Inner { s ref string }\nstruct Outer { r ref Inner }\nstruct Wraps { o Outer }\nfunc f() { t := \"t\".Clone(); a := \"a\".Clone(); b := bagOf<ref string>(ref a, ref a); { u := \"u\".Clone(); h := MutView<ref string>{r: mut b.items}; h.r.Push(ref u) }; print(b.items) }", []string{"cannot keep a borrow of u in b: u is dropped at the end of its block"}},
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct MutView<T> { r mut []T }\nstruct Named { name ref string; n int }\nstruct Inner { s ref string }\nstruct Outer { r ref Inner }\nstruct Wraps { o Outer }\nfunc f() { t := \"t\".Clone(); a := \"a\".Clone(); n := Named{name: ref a, n: 1}; b := oneOf<mut Named>(mut n); b.items[0].name = ref t; print(n.name) }", nil},
		// An element read through a borrow of a value holding the slice, a variable or a field, holds what the slice holds.
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct HB { r ref Bag<ref string> }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Out { mr mut In }\nstruct Wo { o Out }\nstruct Pr { r mut In2 }\nstruct WP { o Pr }\nstruct MV<T> { r mut []T }\nfunc f() { t := \"t\".Clone(); bag := oneOf<ref string>(ref t); x := ref bag; y := x.items[0]; t = \"u\".Clone(); print(y) }", []string{"cannot assign to t: t is borrowed by y"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct HB { r ref Bag<ref string> }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Out { mr mut In }\nstruct Wo { o Out }\nstruct Pr { r mut In2 }\nstruct WP { o Pr }\nstruct MV<T> { r mut []T }\nfunc f() { t := \"t\".Clone(); bag := oneOf<ref string>(ref t); x := mut bag; y := x.items[0]; t = \"u\".Clone(); print(y) }", []string{"cannot assign to t: t is borrowed by y"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct HB { r ref Bag<ref string> }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Out { mr mut In }\nstruct Wo { o Out }\nstruct Pr { r mut In2 }\nstruct WP { o Pr }\nstruct MV<T> { r mut []T }\nfunc f() { t := \"t\".Clone(); bag := oneOf<ref string>(ref t); h := HB{r: ref bag}; y := h.r.items[0]; t = \"u\".Clone(); print(y) }", []string{"cannot assign to t: t is borrowed by y"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct HB { r ref Bag<ref string> }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Out { mr mut In }\nstruct Wo { o Out }\nstruct Pr { r mut In2 }\nstruct WP { o Pr }\nstruct MV<T> { r mut []T }\nfunc f() { t := \"t\".Clone(); bag := oneOf<ref string>(ref t); h := HB{r: ref bag}; y := ref h.r.items[0]; t = \"u\".Clone(); print(y) }", []string{"cannot assign to t: t is borrowed by y"}},
		// A store goes on through every borrow its path passes: two borrows, a borrow of a value holding the element, a borrow field inside an element.
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct HB { r ref Bag<ref string> }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Out { mr mut In }\nstruct Wo { o Out }\nstruct Pr { r mut In2 }\nstruct WP { o Pr }\nstruct MV<T> { r mut []T }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { u := \"u\".Clone(); k := In2{m: mut h}; mk := mut k; mk.m.s = ref u }; print(h.s) }", []string{"cannot keep a borrow of u in h"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct HB { r ref Bag<ref string> }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Out { mr mut In }\nstruct Wo { o Out }\nstruct Pr { r mut In2 }\nstruct WP { o Pr }\nstruct MV<T> { r mut []T }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { u := \"u\".Clone(); b := oneOf<mut In>(mut h); mb := mut b; mb.items[0].s = ref u }; print(h.s) }", []string{"cannot keep a borrow of u in h"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct HB { r ref Bag<ref string> }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Out { mr mut In }\nstruct Wo { o Out }\nstruct Pr { r mut In2 }\nstruct WP { o Pr }\nstruct MV<T> { r mut []T }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { u := \"u\".Clone(); w := Wo{o: Out{mr: mut h}}; x := mut w.o; x.mr.s = ref u }; print(h.s) }", []string{"cannot keep a borrow of u in h"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct HB { r ref Bag<ref string> }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Out { mr mut In }\nstruct Wo { o Out }\nstruct Pr { r mut In2 }\nstruct WP { o Pr }\nstruct MV<T> { r mut []T }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { u := \"u\".Clone(); k := In2{m: mut h}; w := WP{o: Pr{r: mut k}}; w.o.r.m.s = ref u }; print(h.s) }", []string{"cannot keep a borrow of u in h"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct HB { r ref Bag<ref string> }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Out { mr mut In }\nstruct Wo { o Out }\nstruct Pr { r mut In2 }\nstruct WP { o Pr }\nstruct MV<T> { r mut []T }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { u := \"u\".Clone(); b := oneOf<mut In>(mut h); v := MV<mut In>{r: mut b.items}; v.r[0].s = ref u }; print(h.s) }", []string{"cannot keep a borrow of u in h"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct HB { r ref Bag<ref string> }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Out { mr mut In }\nstruct Wo { o Out }\nstruct Pr { r mut In2 }\nstruct WP { o Pr }\nstruct MV<T> { r mut []T }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { u := \"u\".Clone(); k := In2{m: mut h}; hold := oneOf<In2>(k); hold.items[0].m.s = ref u }; print(h.s) }", []string{"cannot keep a borrow of u in h"}},
		// A value reached through a ref borrow is read only, a mut borrow held there among it.
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct HB { r ref Bag<ref string> }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Out { mr mut In }\nstruct Wo { o Out }\nstruct Pr { r mut In2 }\nstruct WP { o Pr }\nstruct MV<T> { r mut []T }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; k := In2{m: mut h}; r := ref k; r.m.s = ref t }", []string{"cannot assign to r.m.s through a ref borrow"}},
		// A read through a borrow skips only the borrow's own loan: one copied in from a generic result or a nested literal may be what it points at holds.
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nfunc twoOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Ot { r ref In }\nstruct Wt { o Ot }\nstruct OH { o In2? }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; rs := oneOf<ref In>(ref h); e := rs.items[0]; x := *e; t = \"z\".Clone(); print(x.s) }", []string{"cannot assign to t: t is borrowed by x"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nfunc twoOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Ot { r ref In }\nstruct Wt { o Ot }\nstruct OH { o In2? }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; rs := oneOf<ref In>(ref h); e := rs.items.Pop() ?? return; x := *e; t = \"z\".Clone(); print(x.s) }", []string{"cannot assign to t: t is borrowed by x"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nfunc twoOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Ot { r ref In }\nstruct Wt { o Ot }\nstruct OH { o In2? }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; rs := oneOf<ref In>(ref h); e := rs.items.First() ?? return; x := *e; t = \"z\".Clone(); print(x.s) }", []string{"cannot assign to t: t is borrowed by x"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nfunc twoOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Ot { r ref In }\nstruct Wt { o Ot }\nstruct OH { o In2? }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; w := Wt{o: Ot{r: ref h}}; e := w.o.r; x := *e; t = \"z\".Clone(); print(x.s) }", []string{"cannot assign to t: t is borrowed by x"}},
		// A mut borrow taken out of a slice of them, or bound out of an option, is what the slice or the option holds: a store through it reaches the target.
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nfunc twoOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Ot { r ref In }\nstruct Wt { o Ot }\nstruct OH { o In2? }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { bb := oneOf<mut In>(mut h); u := \"u\".Clone(); m := bb.items.Pop() ?? return; m.s = ref u }; print(h.s) }", []string{"cannot keep a borrow of u in h"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nfunc twoOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Ot { r ref In }\nstruct Wt { o Ot }\nstruct OH { o In2? }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { bb := oneOf<mut In>(mut h); u := \"u\".Clone(); m := bb.items.Remove(0); m.s = ref u }; print(h.s) }", []string{"cannot keep a borrow of u in h"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nfunc twoOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Ot { r ref In }\nstruct Wt { o Ot }\nstruct OH { o In2? }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { bb := oneOf<mut In>(mut h); u := \"u\".Clone(); for _, m := range mut bb.items { m.s = ref u } }; print(h.s) }", []string{"cannot keep a borrow of u in h"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nfunc twoOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Ot { r ref In }\nstruct Wt { o Ot }\nstruct OH { o In2? }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { bb := oneOf<mut In>(mut h); u := \"u\".Clone(); rb := ref bb; for _, m := range rb.items { m.s = ref u } }; print(h.s) }", []string{"cannot assign to m.s through a ref borrow"}},
		{"struct In { s ref string }\nfunc two<T>(a T) [1]T { return [1]T{a} }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; xs := two<mut In>(mut h); u := \"u\".Clone(); r := ref xs; for _, m := range r { m.s = ref u } }", []string{"cannot assign to m.s through a ref borrow"}},
		{"struct In { s ref string }\nstruct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; bb := oneOf<mut In>(mut h); view := ref bb.items[0].s; for _, m := range bb.items { m.s = ref t }; print(view) }", nil},
		{"struct G { rows []int }\nstruct H { m mut G }\nstruct O impl Index<int, H> { h H }\nfunc (o ref O) Index(i int) ref H { return ref o.h }\nfunc f(o mut O) { o[0].m.rows = []int{} }", []string{"cannot assign to o[0].m.rows through a ref borrow"}},
		{"struct KS { m mut []int }\nstruct Q { xs []int }\nstruct MS { m mut map[string]int }\nfunc f(h ref KS) int { s := 0; for _, x := range h.m { s += *x }; return s }", nil},
		{"struct KS { m mut []int }\nstruct Q { xs []int }\nstruct MS { m mut map[string]int }\nfunc f(h ref KS) int { s := 0; for i := range h.m { s += i }; return s }", nil},
		{"struct KS { m mut []int }\nstruct Q { xs []int }\nstruct MS { m mut map[string]int }\nfunc f(h ref MS) int { s := 0; for _, v := range h.m { s += *v }; return s }", nil},
		{"struct KS { m mut []int }\nstruct Q { xs []int }\nstruct MS { m mut map[string]int }\nfunc (q mut Q) total() int { n := 0; for i := range q.xs { n += q.xs[i] }; return n }", nil},
		{"struct KS { m mut []int }\nstruct Q { xs []int }\nstruct MS { m mut map[string]int }\nfunc f(xs mut []int) int { n := 0; for i := range xs { n += xs[i] }; return n }", nil},
		{"struct KS { m mut []int }\nstruct Q { xs []int }\nstruct MS { m mut map[string]int }\nfunc f(q mut Q) int { n := 0; for _, x := range q.xs { n += *x + len(q.xs) }; return n }", []string{"cannot use q.xs: q.xs is borrowed as mut by the range loop"}},
		{"struct KS { m mut []int }\nstruct Q { xs []int }\nstruct MS { m mut map[string]int }\nfunc f(h ref KS) int { var r ref []int = h.m; return len(r) }", nil},
		{"struct KS { m mut []int }\nstruct Q { xs []int }\nstruct MS { m mut map[string]int }\nfunc f(h ref KS) { push := h.m.Push; push(5) }", []string{"cannot borrow h.m as mut through a ref borrow"}},
		{"struct KS { m mut []int }\nstruct Q { xs []int }\nstruct MS { m mut map[string]int }\nfunc f() { xs := []int{1}; push := xs.Push; e := ref xs[0]; push(2); print(*e) }", []string{"cannot borrow xs[0] as ref: xs is already borrowed as mut by push"}},
		{"struct In { s ref string }\nstruct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; bb := oneOf<mut In>(mut h); for i, p := range bb.items { print(i, p.s) }; for i := range bb.items { print(i) } }", nil},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nfunc f() { xs := []int{1}; inner := oneOf<mut []int>(mut xs); outer := oneOf<Bag<mut []int>>(inner); for _, m := range outer.items[0].items { m.Push(2) }; print(len(outer.items)) }", nil},
		{"struct It { buf []int; i int }\nfunc (it mut It) Next() int? { it.buf = []int{it.i + 100}; if it.i >= 3 { return None }; it.i += 1; return Some(it.i) }\nfunc f() { its := []It{It{buf: []int{7}, i: 0}}; z := 0; var stow ref int = ref z; for x := range its[0] { stow = ref its[0].buf[0]; print(x) }; print(*stow) }", []string{"cannot borrow its[0].buf[0] as ref: its is already borrowed as mut by the range loop"}},
		{"func pusher(xs mut []int) func(int) { return xs.Push }", []string{"xs.Push borrows its receiver xs and cannot be returned"}},
		{"struct HP { p func(int) }\nfunc keepIt(f func(int)) HP { return HP{p: f} }\nfunc f() { xs := []int{1}; h := HP{p: xs.Push}; v := ref xs[0]; h.p(2); print(*v) }", []string{"xs.Push borrows its receiver xs and cannot be stored"}},
		{"func f() { xs := []int{1}; t := (xs.Push, 1); v := ref xs[0]; print(*v); _ = t }", []string{"xs.Push borrows its receiver xs and cannot be stored"}},
		{"func f() { xs := []int{1}; o := Some(xs.Push); v := ref xs[0]; print(*v); _ = o }", []string{"xs.Push borrows its receiver xs and cannot be stored"}},
		{"func f() { xs := []int{1}; var p func(int) = func(i int) {}; p = xs.Push; v := ref xs[0]; p(2); print(*v) }", []string{"a closure that borrows cannot be assigned with ="}},
		{"struct HP { p func(int) }\nfunc keepIt(f func(int)) HP { return HP{p: f} }\nfunc f() { xs := []int{1}; h := keepIt(xs.Push); v := ref xs[0]; h.p(2); print(*v) }", []string{"xs.Push borrows its receiver xs and cannot be passed to keepIt, which keeps f"}},
		{"struct SH { q int?; s string? }\nfunc f(r ref SH, ch chan int) { select { case r.q = <-ch: print(1) } }", []string{"cannot assign to r.q through a ref borrow"}},
		{"struct SH { q int?; s string? }\nfunc f(ch chan string) { h := SH{q: None, s: Some(\"a\".Clone())}; x := ref h.s; select { case h.s = <-ch: print(2) }; print(x) }", []string{"cannot assign to h.s: h.s is borrowed by x"}},
		// A slice and an array of borrows a program writes.
		{"func f() { a := \"a\".Clone(); xs := []ref string{ref a}; mv := mut xs; { t := \"t\".Clone(); mv.Push(ref t) }; print(xs) }", []string{"cannot keep a borrow of t in xs: t is dropped at the end of its block"}},
		{"func f() { a := \"a\".Clone(); xs := []ref string{ref a}; mv := mut xs; { t := \"t\".Clone(); mv.Insert(0, ref t) }; print(xs) }", []string{"cannot keep a borrow of t in xs: t is dropped at the end of its block"}},
		{"func f() { a := \"a\".Clone(); xs := []ref string{ref a}; { t := \"t\".Clone(); ys := []ref string{ref t}; mv := mut xs; mv.Extend(ref ys) }; print(xs) }", []string{"cannot keep a borrow of t in xs: t is dropped at the end of its block"}},
		{"func f() { a := \"a\".Clone(); xss := [][]ref string{[]ref string{ref a}}; { t := \"t\".Clone(); xss[0].Push(ref t) }; print(len(xss)) }", []string{"cannot keep a borrow of t in xss: t is dropped at the end of its block"}},
		{"func f() { a := \"a\".Clone(); b := \"b\".Clone(); xs := []ref string{ref a}; mv := mut xs; mv.Push(ref b); mv.Insert(0, ref b); b = \"z\".Clone(); print(xs) }", []string{"cannot assign to b: b is borrowed by xs"}},
		{"func f() { a := \"a\".Clone(); b := \"b\".Clone(); xs := []ref string{ref a}; mv := mut xs; mv.Push(ref b); mv.Insert(0, ref b); print(xs) }", nil},
		{"func f() { a := \"a\".Clone(); b := \"b\".Clone(); xs := [2]ref string{ref a, ref b}; b = \"z\".Clone(); print(*xs[1]) }", []string{"cannot assign to b: b is borrowed by xs"}},
		{"struct In { n int }\nfunc f() { h := In{n: 1}; k := In{n: 2}; xs := [2]mut In{mut h, mut k}; xs[0].n = 3; print(h.n); xs[1].n = 4 }", []string{"cannot use h.n: h is borrowed as mut by xs"}},
		{"func f() { a := \"a\".Clone(); xs := []ref string{ref a}; xs.Clear(); a = \"z\".Clone(); print(len(xs)) }", []string{"cannot assign to a: a is borrowed by xs"}},
		{"func f() { a := \"a\".Clone(); xs := []ref string{ref a}; xs = []ref string{}; a = \"z\".Clone(); print(len(xs)) }", nil},
		{"func f() { a := \"a\".Clone(); xs := []ref string{ref a}; n := 0; for i := range xs { n += i }; for i, w := range xs { n += i + len(w) }; for _, w := range mut xs { n += len(w) }; print(n) }", nil},
		// A type that holds a borrow and a slice of itself, and a range that lends elements that own memory.
		{"struct View { kids []View; tok ref string }\nfunc count(n ref View) int { total := 1; for _, k := range n.kids { total += count(k) }; return total }\nfunc f() { a := \"a\".Clone(); root := View{tok: ref a, kids: []View{}}; root.kids.Push(View{tok: ref a, kids: []View{}}); print(count(ref root)) }", nil},
		{"struct Tree<T> { kids []Tree<T>; v T }\nfunc f() { a := \"a\".Clone(); t := Tree<ref string>{v: ref a, kids: []Tree<ref string>{}}; a = \"z\".Clone(); print(len(t.kids)) }", []string{"cannot assign to a: a is borrowed by t"}},
		{"func f() { a := \"a\".Clone(); lines := [][]ref string{[]ref string{ref a}}; n := 0; for _, ws := range lines { n += len(ws) }; print(n, len(lines)) }", nil},
		{"func f() { a := \"a\".Clone(); lines := [][]ref string{[]ref string{ref a}}; for _, ws := range lines { ws.Push(ref a) }; print(len(lines)) }", []string{"cannot borrow ws as mut: ws is a ref borrow"}},
		// A clone of a slice of views holds what the slice holds, and not the slice.
		{"func f() { a := \"a\".Clone(); b := \"b\".Clone(); xs := []ref string{ref a}; ys := xs.Clone(); xs.Push(ref b); xs = []ref string{}; print(len(ys), len(xs)) }", nil},
		{"func f() { a := \"a\".Clone(); xs := []ref string{ref a}; ys := xs.Clone(); a = \"z\".Clone(); print(len(ys)) }", []string{"cannot assign to a: a is borrowed by ys"}},
		{"func f() { a := \"a\".Clone(); lines := [][]ref string{[]ref string{ref a}}; more := lines.Clone(); a = \"z\".Clone(); print(len(more)) }", []string{"cannot assign to a: a is borrowed by more"}},
		{"struct In { n int }\nfunc f() int { h := In{n: 1}; xs := [1]mut In{mut h}; m := xs[0]; return m.n }", []string{"cannot move xs[0] out of the array"}},
		{"struct SH { q int?; s string? }\nfunc f(ch chan int) { h := SH{q: None, s: None}; select { case h.q = <-ch: print(h.q) }; print(h.q) }", nil},
		{"func f() { xs := []int{1}; push := xs.Push; push(2); print(xs) }", nil},
		{"struct Bag { items []string }\nfunc f(b mut Bag) { r := ref b.items[0]; for _, v := range b.items { *v = \"z\".Clone() }; print(r) }", []string{"cannot borrow b.items as mut: b.items is borrowed as ref by r"}},
		{"struct Bag { items []string }\nfunc f(b mut Bag) { for _, v := range b.items { *v = \"z\".Clone() }; r := ref b.items[0]; print(r) }", nil},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nfunc twoOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Ot { r ref In }\nstruct Wt { o Ot }\nstruct OH { o In2? }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { bb := oneOf<mut In>(mut h); u := \"u\".Clone(); m := mut bb.items[0]; m.s = ref u }; print(h.s) }", []string{"cannot keep a borrow of u in h"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nfunc twoOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Ot { r ref In }\nstruct Wt { o Ot }\nstruct OH { o In2? }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { u := \"u\".Clone(); oh := OH{o: Some(In2{m: mut h})}; if p := mut oh.o { p.m.s = ref u } }; print(h.s) }", []string{"cannot keep a borrow of u in h"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nfunc twoOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Ot { r ref In }\nstruct Wt { o Ot }\nstruct OH { o In2? }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { u := \"u\".Clone(); o := Some(In2{m: mut h}); match mut o { Some(p) => { p.m.s = ref u }, None => {} } }; print(h.s) }", []string{"cannot keep a borrow of u in h"}},
		// An element read through a mut borrow of the slice and stored back is no borrow of the slice by itself.
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nfunc twoOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct Ot { r ref In }\nstruct Wt { o Ot }\nstruct OH { o In2? }\nfunc f() { t := \"t\".Clone(); b := twoOf<ref string>(ref t, ref t); mb := mut b; mb.items[0] = mb.items[1]; print(b.items) }", nil},
		// Nothing is changed through a ref borrow, whichever way the write reaches past a mut borrow or an owned pointer held there.
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct KS { m mut []int }\nstruct Q { xs []int }\nstruct PQ { p *Q }\nenum EA { A(mut In); B }\nenum EG<T> { AG(T); BG }\nfunc lengthen(xs mut []int) { xs.Push(1) }\nstruct L { next ref L?; s ref string }\nfunc f() { t := \"t\".Clone(); xs := []int{1}; k := KS{m: mut xs}; r := ref k; *r.m = []int{9} }", []string{"cannot assign to *r.m through a ref borrow"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct KS { m mut []int }\nstruct Q { xs []int }\nstruct PQ { p *Q }\nenum EA { A(mut In); B }\nenum EG<T> { AG(T); BG }\nfunc lengthen(xs mut []int) { xs.Push(1) }\nstruct L { next ref L?; s ref string }\nfunc f() { t := \"t\".Clone(); xs := []int{1}; k := KS{m: mut xs}; r := ref k; (*r.m).Push(5) }", []string{"cannot borrow (*r.m) as mut through a ref borrow"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct KS { m mut []int }\nstruct Q { xs []int }\nstruct PQ { p *Q }\nenum EA { A(mut In); B }\nenum EG<T> { AG(T); BG }\nfunc lengthen(xs mut []int) { xs.Push(1) }\nstruct L { next ref L?; s ref string }\nfunc f() { t := \"t\".Clone(); xs := []int{1}; k := KS{m: mut xs}; r := ref k; lengthen(r.m) }", []string{"cannot borrow r.m as mut through a ref borrow"}},
		{"struct In { s ref string }\nstruct In2 { m mut In }\nstruct Bag<T> { items []T }\nfunc setG<T>(x mut T, v T) { *x = v }\nfunc (b ref Bag<T>) put<U>(x mut U, v U) { *x = v }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; k := In2{m: mut h}; r := ref k; setG(r.m, In{s: ref t}) }", []string{"cannot borrow r.m as mut through a ref borrow"}},
		{"struct In { s ref string }\nstruct In2 { m mut In }\nstruct Bag<T> { items []T }\nfunc setG<T>(x mut T, v T) { *x = v }\nfunc (b ref Bag<T>) put<U>(x mut U, v U) { *x = v }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; k := In2{m: mut h}; r := ref k; setG<In>(r.m, In{s: ref t}) }", []string{"cannot borrow r.m as mut through a ref borrow"}},
		{"struct In { s ref string }\nstruct In2 { m mut In }\nstruct Bag<T> { items []T }\nfunc setG<T>(x mut T, v T) { *x = v }\nfunc (b ref Bag<T>) put<U>(x mut U, v U) { *x = v }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; k := In2{m: mut h}; r := ref k; bag := Bag<int>{items: []int{}}; bag.put(r.m, In{s: ref t}) }", []string{"cannot borrow r.m as mut through a ref borrow"}},
		{"struct In { s ref string }\nstruct In2 { m mut In }\nstruct Bag<T> { items []T }\nfunc setG<T>(x mut T, v T) { *x = v }\nfunc (b ref Bag<T>) put<U>(x mut U, v U) { *x = v }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; k := In2{m: mut h}; setG(k.m, In{s: ref t}) }", nil},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct KS { m mut []int }\nstruct Q { xs []int }\nstruct PQ { p *Q }\nenum EA { A(mut In); B }\nenum EG<T> { AG(T); BG }\nfunc lengthen(xs mut []int) { xs.Push(1) }\nstruct L { next ref L?; s ref string }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; k := In2{m: mut h}; r := ref k; (*r.m).s = ref t }", []string{"cannot assign to (*r.m).s through a ref borrow"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct KS { m mut []int }\nstruct Q { xs []int }\nstruct PQ { p *Q }\nenum EA { A(mut In); B }\nenum EG<T> { AG(T); BG }\nfunc lengthen(xs mut []int) { xs.Push(1) }\nstruct L { next ref L?; s ref string }\nfunc f() { t := \"t\".Clone(); q := Q{xs: []int{1}}; pp := PQ{p: &q}; r := ref pp; *r.p = Q{xs: []int{9}} }", []string{"cannot assign to *r.p through a ref borrow"}},
		// A store through a mut borrow bound out of a variant, a Result or a tuple, or through a borrow's field to its end, reaches the target.
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct KS { m mut []int }\nstruct Q { xs []int }\nstruct PQ { p *Q }\nenum EA { A(mut In); B }\nenum EG<T> { AG(T); BG }\nfunc lengthen(xs mut []int) { xs.Push(1) }\nstruct L { next ref L?; s ref string }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { u := \"u\".Clone(); e := A(mut h); match e { A(p) => { p.s = ref u }, B => {} } }; print(h.s) }", []string{"cannot keep a borrow of u in h"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct KS { m mut []int }\nstruct Q { xs []int }\nstruct PQ { p *Q }\nenum EA { A(mut In); B }\nenum EG<T> { AG(T); BG }\nfunc lengthen(xs mut []int) { xs.Push(1) }\nstruct L { next ref L?; s ref string }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { u := \"u\".Clone(); e := A(mut h); match mut e { A(p) => { p.s = ref u }, B => {} } }; print(h.s) }", []string{"cannot keep a borrow of u in h"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct KS { m mut []int }\nstruct Q { xs []int }\nstruct PQ { p *Q }\nenum EA { A(mut In); B }\nenum EG<T> { AG(T); BG }\nfunc lengthen(xs mut []int) { xs.Push(1) }\nstruct L { next ref L?; s ref string }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { u := \"u\".Clone(); e := AG<mut In>(mut h); match e { AG(p) => { p.s = ref u }, BG => {} } }; print(h.s) }", []string{"cannot keep a borrow of u in h"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct KS { m mut []int }\nstruct Q { xs []int }\nstruct PQ { p *Q }\nenum EA { A(mut In); B }\nenum EG<T> { AG(T); BG }\nfunc lengthen(xs mut []int) { xs.Push(1) }\nstruct L { next ref L?; s ref string }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { u := \"u\".Clone(); var r Result<mut In, int> = Ok(mut h); match r { Ok(p) => { p.s = ref u }, Err(_) => {} } }; print(h.s) }", []string{"cannot keep a borrow of u in h"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct KS { m mut []int }\nstruct Q { xs []int }\nstruct PQ { p *Q }\nenum EA { A(mut In); B }\nenum EG<T> { AG(T); BG }\nfunc lengthen(xs mut []int) { xs.Push(1) }\nstruct L { next ref L?; s ref string }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { u := \"u\".Clone(); var r Result<mut In, int> = Ok(mut h); p := r ?? return; p.s = ref u }; print(h.s) }", []string{"cannot keep a borrow of u in h"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct KS { m mut []int }\nstruct Q { xs []int }\nstruct PQ { p *Q }\nenum EA { A(mut In); B }\nenum EG<T> { AG(T); BG }\nfunc lengthen(xs mut []int) { xs.Push(1) }\nstruct L { next ref L?; s ref string }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { u := \"u\".Clone(); var tp (mut In, int) = (mut h, 1); match tp { (p, _) => { p.s = ref u } } }; print(h.s) }", []string{"cannot keep a borrow of u in h"}},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct KS { m mut []int }\nstruct Q { xs []int }\nstruct PQ { p *Q }\nenum EA { A(mut In); B }\nenum EG<T> { AG(T); BG }\nfunc lengthen(xs mut []int) { xs.Push(1) }\nstruct L { next ref L?; s ref string }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; { u := \"u\".Clone(); k := In2{m: mut h}; mk := mut k; *mk.m = In{s: ref u} }; print(h.s) }", []string{"cannot keep a borrow of u in h"}},
		// ... and a value that outlives the target may be stored so; the target holds a borrow of nothing of its own.
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct KS { m mut []int }\nstruct Q { xs []int }\nstruct PQ { p *Q }\nenum EA { A(mut In); B }\nenum EG<T> { AG(T); BG }\nfunc lengthen(xs mut []int) { xs.Push(1) }\nstruct L { next ref L?; s ref string }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; u := \"u\".Clone(); { e := A(mut h); match e { A(p) => { *p = In{s: ref u} }, B => {} } }; print(h.s) }", nil},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct KS { m mut []int }\nstruct Q { xs []int }\nstruct PQ { p *Q }\nenum EA { A(mut In); B }\nenum EG<T> { AG(T); BG }\nfunc lengthen(xs mut []int) { xs.Push(1) }\nstruct L { next ref L?; s ref string }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; u := \"u\".Clone(); { var tp (mut In, int) = (mut h, 1); match tp { (p, _) => { *p = In{s: ref u} } } }; print(h.s) }", nil},
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct KS { m mut []int }\nstruct Q { xs []int }\nstruct PQ { p *Q }\nenum EA { A(mut In); B }\nenum EG<T> { AG(T); BG }\nfunc lengthen(xs mut []int) { xs.Push(1) }\nstruct L { next ref L?; s ref string }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; u := \"u\".Clone(); { bb := oneOf<mut In>(mut h); p := bb.items.Pop() ?? return; *p = In{s: ref u} }; print(h.s) }", nil},
		// A loan merged into another only when every flag matches: a borrow's own loan and a copied one stay apart.
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct KS { m mut []int }\nstruct Q { xs []int }\nstruct PQ { p *Q }\nenum EA { A(mut In); B }\nenum EG<T> { AG(T); BG }\nfunc lengthen(xs mut []int) { xs.Push(1) }\nstruct L { next ref L?; s ref string }\nfunc f() { t := \"t\".Clone(); h := L{next: None, s: ref t}; k := L{next: Some(ref h), s: ref t}; rs := oneOf<ref L>(ref k); r := ref h; if len(t) > 0 { r = rs.items[0] }; r2 := r; out := *r2; { t3 := \"t3\".Clone(); h = L{next: None, s: ref t3} }; n := out.next ?? return; print(n.s) }", []string{"cannot assign to h: h is borrowed by out"}},
		// First on a slice of mut borrows gives a ref of the element in its slot: the slice stays borrowed while it is read.
		{"struct Bag<T> { items []T }\nfunc oneOf<T>(a T) Bag<T> { return Bag<T>{items: []T{a}} }\nstruct In { s ref string }\nstruct In2 { m mut In }\nstruct KS { m mut []int }\nstruct Q { xs []int }\nstruct PQ { p *Q }\nenum EA { A(mut In); B }\nenum EG<T> { AG(T); BG }\nfunc lengthen(xs mut []int) { xs.Push(1) }\nstruct L { next ref L?; s ref string }\nfunc f() { t := \"t\".Clone(); h := In{s: ref t}; h2 := In{s: ref t}; bb := oneOf<mut In>(mut h); x := bb.items.First() ?? return; bb.items.Push(mut h2); print(x.s) }", []string{"bb.items is borrowed as ref by x"}},
		// A value nests as deep as its type: a store into a part of a deep struct, and a copy of it, are followed whatever the depth.
		{"struct In { s ref string }\nstruct S0 { x In }\nstruct S1 { x S0 }\nstruct S2 { x S1 }\nstruct S3 { x S2 }\nstruct S4 { x S3 }\nstruct S5 { x S4 }\nstruct S6 { x S5 }\nstruct S7 { x S6 }\nstruct S8 { x S7 }\nstruct S9 { x S8 }\nstruct S10 { x S9 }\nstruct S11 { x S10 }\nstruct S12 { x S11 }\nstruct S13 { x S12 }\nstruct S14 { x S13 }\nstruct S15 { x S14 }\nstruct S16 { x S15 }\nstruct S17 { x S16 }\nstruct S18 { x S17 }\nfunc f() { t := \"t\".Clone(); t2 := \"t2\".Clone(); v := S18{x: S17{x: S16{x: S15{x: S14{x: S13{x: S12{x: S11{x: S10{x: S9{x: S8{x: S7{x: S6{x: S5{x: S4{x: S3{x: S2{x: S1{x: S0{x: In{s: ref t}}}}}}}}}}}}}}}}}}}}; v.x.x.x.x.x.x.x.x.x.x.x.x.x.x.x.x.x.x.x.s = ref t2; w := v; print(w.x.x.x.x.x.x.x.x.x.x.x.x.x.x.x.x.x.x.x.s) }", nil},
		// An element taken out by Pop or Remove is what it borrows, not the slice: the slice is given it back.
		{"struct Bag<T> { items []T }\nfunc bagOf<T>(a T, b T) Bag<T> { return Bag<T>{items: []T{a, b}} }\nstruct MutView<T> { r mut []T }\nstruct Named { name ref string; n int }\nstruct Inner { s ref string }\nstruct Outer { r ref Inner }\nfunc f() { t := \"t\".Clone(); a := \"a\".Clone(); b := bagOf<ref string>(ref a, ref t); x := b.items.Pop() ?? return; y := b.items.Remove(0); b.items.Push(x); b.items.Push(y); print(b.items) }", nil},
		// A value read out of a place behind a borrow holds what the place holds, not the place: the place is free to be given another.
		{"struct L { text ref string }\nfunc f(l mut L) L { return replace(mut *l, L{text: \"n\"}) }", nil},
		{"struct L { text ref string }\nfunc f(l mut L) { was := *l; *l = L{text: \"n\"}; print(*was.text) }", nil},
		{"func f(ws mut []ref string) { last := ws.Pop() ?? return; ws.Insert(0, last); print(*last) }", nil},
		{"func f(ws mut []ref string) ref string { gone := ws.Remove(0); ws.Push(gone); return gone }", nil},
		{"func f(ws mut []ref string) []ref string { copy := ws.Clone(); ws.Clear(); ws.Push(\"l\"); return copy }", nil},
		{"struct L { text ref string }\nstruct P { line L; words []ref string }\nfunc f(p mut P) L { return replace(mut p.line, L{text: \"n\"}) }", nil},
		{"struct L { text ref string }\nstruct P { line L; words []ref string }\nfunc f(p mut P) { first := p.words.First() ?? return; p.words.Push(first); p.words = []ref string{first}; print(*first) }", nil},
		{"struct L { text ref string }\nstruct P { line L; words []ref string }\nfunc f(p mut P) []ref string { old := take(mut p.words); p.words.Push(\"l\"); return old }", nil},
		{"struct L { text ref string }\nfunc f(ls mut []L) L { last := ls.Pop() ?? return L{text: \"none\"}; ls.Push(L{text: \"n\"}); return last }", nil},
		{"struct L { text ref string }\nfunc f() { s := \"s\".Clone(); l := L{text: ref s}; r := mut l; was := replace(mut *r, L{text: \"n\"}); *r = L{text: \"m\"}; print(*was.text, *l.text) }", nil},
		{"func f() { s := \"s\".Clone(); ws := []ref string{ref s}; r := mut ws; last := r.Pop() ?? return; r.Push(last); r.Push(\"l\"); print(*last, len(ws)) }", nil},
		// It holds what the place held: the owner of that may not change, go or be given to another parameter while it is used.
		{"struct L { text ref string }\nfunc f() { s := \"s\".Clone(); l := L{text: ref s}; r := mut l; was := replace(mut *r, L{text: \"n\"}); s = \"c\".Clone(); print(*was.text) }", []string{"cannot assign to s: s is borrowed by was"}},
		{"func f() { s := \"s\".Clone(); ws := []ref string{ref s}; r := mut ws; last := r.Pop() ?? return; s = \"c\".Clone(); print(*last) }", []string{"cannot assign to s: s is borrowed by last"}},
		{"func f() { s := \"s\".Clone(); ws := []ref string{ref s}; r := mut ws; copy := r.Clone(); s = \"c\".Clone(); print(*copy[0]) }", []string{"cannot assign to s: s is borrowed by copy"}},
		{"struct L { text ref string }\nfunc same(l ref L) ref L { return l }\nfunc f() { s := \"s\".Clone(); l := L{text: ref s}; r := same(ref l); y := r.text; s = \"c\".Clone(); print(*y) }", []string{"cannot assign to s: s is borrowed by y"}},
		{"struct L { text ref string }\nfunc f() ref string { s := \"s\".Clone(); l := L{text: ref s}; r := mut l; return r.text }", []string{"cannot return a borrow of local s"}},
		{"struct L { text ref string }\nstruct P { line L; words []ref string }\nfunc f(p mut P, out mut []ref string) { old := replace(mut p.line, L{text: \"n\"}); out.Push(old.text) }", []string{"cannot store a borrow of p in out"}},
		{"func f(ws mut []ref string, out mut []ref string) { last := ws.Pop() ?? return; out.Push(last) }", []string{"cannot store a borrow of ws in out"}},
		// What replace gives is read before the place is stored: whatever takes the value, wherever it is written, holds what the place held.
		{"struct L { text ref string }\nfunc f() L { s := \"s\".Clone(); l := L{text: ref s}; return replace(mut l, L{text: \"n\"}) }", []string{"cannot return a borrow of local s"}},
		{"struct L { text ref string }\nfunc f() L? { s := \"s\".Clone(); l := L{text: ref s}; return Some(replace(mut l, L{text: \"n\"})) }", []string{"cannot return a borrow of local s"}},
		{"struct L { text ref string }\nfunc f() L { s := \"s\".Clone(); l := L{text: ref s}; r := mut l; return replace(mut *r, L{text: \"n\"}) }", []string{"cannot return a borrow of local s"}},
		{"struct L { text ref string }\nfunc f() { s := \"s\".Clone(); l := L{text: ref s}; y := L{text: \"l\"}; y = replace(mut l, L{text: \"n\"}); s = \"c\".Clone(); print(*y.text) }", []string{"cannot assign to s: s is borrowed by y"}},
		{"struct L { text ref string }\nfunc id<T>(v T) T { return v }\nfunc f() { s := \"s\".Clone(); l := L{text: ref s}; y := id(replace(mut l, L{text: \"n\"})); s = \"c\".Clone(); print(*y.text) }", []string{"cannot assign to s: s is borrowed by y"}},
		{"struct L { text ref string }\nfunc f() { s := \"s\".Clone(); l := L{text: ref s}; y := Some(replace(mut l, L{text: \"n\"})); s = \"c\".Clone(); print(y.IsSome()) }", []string{"cannot assign to s: s is borrowed by y"}},
		{"struct L { text ref string }\nfunc f() { s := \"s\".Clone(); l := L{text: ref s}; y := replace(mut l, L{text: \"n\"}).text; s = \"c\".Clone(); print(*y) }", []string{"cannot assign to s: s is borrowed by y"}},
		{"struct L { text ref string }\nfunc f() { s := \"s\".Clone(); l := L{text: ref s}; ys := []L{}; ys.Push(replace(mut l, L{text: \"n\"})); s = \"c\".Clone(); print(*ys[0].text) }", []string{"cannot assign to s: s is borrowed by ys"}},
		{"struct L { text ref string }\nfunc f(c bool) { s := \"s\".Clone(); l := L{text: ref s}; y := if c { replace(mut l, L{text: \"n\"}) } else { L{text: \"l\"} }; s = \"c\".Clone(); print(*y.text) }", []string{"cannot assign to s: s is borrowed by y"}},
		{"struct L { text ref string }\nfunc f() { s := \"s\".Clone(); l := L{text: ref s}; y, n := (replace(mut l, L{text: \"n\"}), 1); s = \"c\".Clone(); print(*y.text, n) }", []string{"cannot assign to s: s is borrowed by y"}},
		{"struct L { text ref string }\nfunc id<T>(v T) T { return v }\nfunc f() { s := \"s\".Clone(); l := L{text: ref s}; y := id(replace(mut l, L{text: \"n\"})); print(*y.text); l = L{text: \"m\"}; s = \"c\".Clone(); print(*l.text, s) }", nil},
		{"struct L { text ref string }\nfunc id<T>(v T) T { return v }\nfunc f(l mut L) L { return id(replace(mut *l, L{text: \"n\"})) }", nil},
		// A method that stores a borrow in its receiver is no value: a call through one says nothing of what the receiver then holds.
		{"func f() { xs := []ref string{}; push := xs.Push; { t := \"t\".Clone(); push(ref t) }; print(len(xs)) }", []string{"cannot use Push as a value: it keeps a borrow in its receiver"}},
		{"func f() { xs := []ref string{}; insert := xs.Insert; print(len(xs)); _ = insert }", []string{"cannot use Insert as a value: it keeps a borrow in its receiver"}},
		{"func f() { xs := []ref string{}; extend := xs.Extend; print(len(xs)); _ = extend }", []string{"cannot use Extend as a value: it keeps a borrow in its receiver"}},
		{"struct H { src ref string; n int }\nfunc f() { hs := []H{}; push := hs.Push; print(len(hs)); _ = push }", []string{"cannot use Push as a value: it keeps a borrow in its receiver"}},
		{"func f() { xs := []int{}; push := xs.Push; push(1); print(len(xs)) }", nil},
		// A closure gives a variable from outside it what the variable held already, by an assignment as by a Push, and nothing else by either.
		{"func f() { a := \"a\".Clone(); xs := []ref string{ref a, ref a}; again := func() { xs[1] = xs[0] }; again(); print(len(xs)) }", nil},
		{"func f() { a := \"a\".Clone(); xs := []ref string{ref a, ref a}; again := func() { first := xs[0]; xs[1] = first; xs.Push(first) }; again(); print(len(xs)) }", nil},
		{"func f() { a := \"a\".Clone(); xs := []ref string{ref a}; set := func() { t := \"t\".Clone(); xs[0] = ref t }; set(); print(len(xs)) }", []string{"cannot store a borrow in xs from inside a closure"}},
		// A ref borrow held in a field or an element and given to a call is that borrow read out: what it is in stays free, and what it points at stays lent for the call.
		{"func f() { a := \"a\".Clone(); xs := []ref string{ref a}; xs.Push(xs[0]); print(len(xs)) }", nil},
		{"func f(xs mut []ref string) { xs.Push(xs[0]) }", nil},
		{"struct H { src ref string; n int }\nfunc clobber(w ref string, s mut string) { *s = \"b\".Clone(); print(w) }\nfunc f() { s := \"s\".Clone(); h := H{src: ref s, n: 1}; clobber(h.src, mut s) }", []string{"cannot borrow s as mut: s is borrowed as ref"}},
		{"func clobber(w ref string, s mut string) { *s = \"b\".Clone(); print(w) }\nfunc f() { s := \"s\".Clone(); xs := []ref string{ref s}; clobber(xs[0], mut s) }", []string{"cannot borrow s as mut: s is borrowed as ref"}},
		{"struct H { src ref string; n int }\nfunc same(w ref string) ref string { return w }\nfunc f() ref string { s := \"s\".Clone(); h := H{src: ref s, n: 1}; return same(h.src) }", []string{"cannot return a borrow of local s"}},
		// What is read out of a parameter's value and returned from a local is the parameter's still: a method's returned borrow is tied to its receiver.
		{"struct H { src ref string; n int }\nstruct Reg { name string }\nfunc (r ref Reg) pick(h ref H) ref string { y := h.src; return y }", []string{"cannot return a borrow of h: a method's returned borrow is tied to its receiver"}},
		{"struct H { src ref string; n int }\nstruct Reg { name string }\nfunc (r ref Reg) pick(h ref H) H { y := *h; return y }", []string{"cannot return a borrow of h: a method's returned borrow is tied to its receiver"}},
		{"struct H { src ref string; n int }\nstruct Reg { name string }\nfunc (r ref Reg) pick(h H) ref string { y := h.src; return y }", []string{"cannot return a borrow of h: a method's returned borrow is tied to its receiver"}},
		{"struct H { src ref string; n int }\nstruct Reg { name string }\nfunc (r ref Reg) pick(h ref H) (ref string)? { y := Some(h.src); return y }", []string{"cannot return a borrow of h: a method's returned borrow is tied to its receiver"}},
		{"struct W { all []ref string }\nstruct Reg { name string }\nfunc (r ref Reg) pick(w ref W) ref string { y := w.all[0]; return y }", []string{"cannot return a borrow of w: a method's returned borrow is tied to its receiver"}},
		{"struct W { all []ref string }\nstruct Reg { name string }\nfunc (r ref Reg) pick(w ref W) []ref string { y := w.all.Clone(); return y }", []string{"cannot return a borrow of w: a method's returned borrow is tied to its receiver"}},
		{"struct W { all []ref string }\nstruct Reg { name string }\nfunc (r ref Reg) pick(w ref W) ref string { first := w.all.First() ?? return \"none\"; return first }", []string{"cannot return a borrow of w: a method's returned borrow is tied to its receiver"}},
		{"struct H { src ref string; n int }\nstruct Reg { name string }\nfunc pick(h ref H) ref string { y := h.src; return y }", nil},
		{"struct W { all []ref string }\nstruct Reg { name string }\nfunc pick(w ref W) []ref string { y := w.all.Clone(); return y }", nil},
		{"struct H { src ref string; n int }\nstruct Reg { name string }\nfunc (r ref Reg) own(h ref H) ref string { y := ref r.name; print(len(h.src)); return y }", nil},
		// The borrows a value holds are one region: what is read out of any part holds what the whole holds, and what a mut borrow in the value points at takes what the value holds, where the value is made or stored into. A callee, a Drop or a closure given the value has nothing to add.
		{"struct P { a ref string; b ref string }\nfunc swap(p mut P) { was := p.a; p.a = p.b; p.b = was }\nfunc f() { long := \"l\".Clone(); p := P{a: ref long, b: \"lit\"}; kept := p.a; { short := \"s\".Clone(); p.b = ref short; swap(mut p); kept = p.a }; print(*kept) }", []string{"cannot keep a borrow of short in kept"}},
		{"struct P { a ref string; b ref string }\nfunc swap(p mut P) { was := p.a; p.a = p.b; p.b = was }\nfunc f() { long := \"l\".Clone(); p := P{a: ref long, b: \"lit\"}; kept := p.a; { short := \"s\".Clone(); p.b = ref short; r := mut p; swap(r); kept = p.a }; print(*kept) }", []string{"cannot keep a borrow of short in kept"}},
		{"struct P { a ref string; b ref string }\nfunc swap(p mut P) { was := p.a; p.a = p.b; p.b = was }\nfunc f() { long := \"l\".Clone(); p := P{a: ref long, b: \"lit\"}; kept := p.a; { short := \"s\".Clone(); p.b = ref short; mix := swap; mix(mut p); kept = p.a }; print(*kept) }", []string{"cannot keep a borrow of short in kept"}},
		{"struct P { a ref string; b ref string }\nfunc swap(p mut P) { was := p.a; p.a = p.b; p.b = was }\nfunc f() { long := \"l\".Clone(); p := P{a: ref long, b: \"lit\"}; kept := p.a; { short := \"s\".Clone(); p.b = ref short; mix := func() { was := p.a; p.a = p.b; p.b = was }; mix(); kept = p.a }; print(*kept) }", []string{"cannot keep a borrow of short in kept"}},
		{"struct P { a ref string; b ref string }\nfunc swap(p mut P) { was := p.a; p.a = p.b; p.b = was }\nstruct W { p mut P }\nfunc inside(w mut W) { swap(w.p) }\nfunc f() { long := \"l\".Clone(); p := P{a: ref long, b: \"lit\"}; kept := p.a; { short := \"s\".Clone(); p.b = ref short; w := W{p: mut p}; inside(mut w); kept = p.a }; print(*kept) }", []string{"cannot keep a borrow of short in kept"}},
		{"struct K { src ref string; out mut []ref string }\nfunc (k mut K) step() { k.out.Push(k.src) }\nfunc f() { words := []ref string{}; { text := \"t\".Clone(); k := K{src: ref text, out: mut words}; k.step() }; print(len(words)) }", []string{"cannot keep a borrow of text in words"}},
		{"struct K { src ref string; out mut []ref string }\nfunc (k mut K) step() { k.out.Push(k.src) }\nfunc run(k K) { k.out.Push(k.src) }\nfunc f() { words := []ref string{}; { text := \"t\".Clone(); run(K{src: ref text, out: mut words}) }; print(len(words)) }", []string{"cannot keep a borrow of text in words"}},
		{"struct K { src ref string; out mut []ref string }\nfunc run(k K) { k.out.Push(k.src) }\nfunc f() { words := []ref string{}; { text := \"t\".Clone(); k := K{src: ref text, out: mut words}; run(k) }; print(len(words)) }", []string{"cannot keep a borrow of text in words"}},
		{"struct K { src ref string; out mut []ref string }\nfunc (k mut K) step() { k.out.Push(k.src) }\nfunc f() { words := []ref string{}; { text := \"t\".Clone(); k := K{src: ref text, out: mut words}; step := func() { k.out.Push(k.src) }; step() }; print(len(words)) }", []string{"cannot keep a borrow of text in words"}},
		{"struct P { a ref string; b ref string }\nfunc swap(p mut P) { was := p.a; p.a = p.b; p.b = was }\nfunc f() { a := \"a\".Clone(); b := \"b\".Clone(); p := P{a: ref a, b: ref b}; swap(mut p); kept := p.a; print(*kept, *p.b, a, b) }", nil},
		{"struct K { src ref string; out mut []ref string }\nfunc (k mut K) step() { k.out.Push(k.src) }\nfunc f() { text := \"t\".Clone(); words := []ref string{}; k := K{src: ref text, out: mut words}; k.step(); k.step(); print(len(words), *words[0], text) }", nil},
		{"struct L { src ref string; tok ref string; pos int }\nfunc (l mut L) next() { l.tok = l.src; l.pos += 1 }\nfunc f() { text := \"t\".Clone(); l := L{src: ref text, tok: \"\", pos: 0}; l.next(); l.next(); print(*l.tok, l.pos, text) }", nil},
		{"func again(xs mut []ref string) { xs.Push(xs[0]) }\nfunc f() { a := \"a\".Clone(); xs := []ref string{ref a}; again(mut xs); first := xs[0]; xs.Push(first); print(len(xs), a) }", nil},
		{"struct A impl Add { src ref string; out mut []ref string }\nfunc (a A) Add(o A) A { a.out.Push(a.src); return o }\nfunc f() { words := []ref string{}; other := []ref string{}; { text := \"t\".Clone(); a := A{src: ref text, out: mut words}; b := A{src: \"lit\", out: mut other}; c := a + b; print(len(c.out)) }; print(len(words)) }", []string{"cannot keep a borrow of text in words"}}, // an operator's method is a callee as any
		{"struct A impl Add { src ref string; out mut []ref string }\nfunc (a A) Add(o A) A { a.out.Push(a.src); return o }\nfunc f() { text := \"t\".Clone(); words := []ref string{}; other := []ref string{}; a := A{src: ref text, out: mut words}; b := A{src: \"lit\", out: mut other}; c := a + b; print(len(c.out), len(words), text) }", nil},
		// A value holds a mut borrow wherever in it the borrow is: after a ref as before one, in a literal, a tuple and a call's result.
		{"struct B { label ref string; out mut []string }\nfunc f() { label := \"l\".Clone(); names := []string{\"a\".Clone()}; both := B{label: ref label, out: mut names}; first := ref names[0]; both.out.Push(\"b\".Clone()); print(*first, *both.label) }", []string{"cannot borrow names[0] as ref: names is already borrowed as mut by both"}},
		{"func f() { label := \"l\".Clone(); names := []string{\"a\".Clone()}; pair := (ref label, mut names); first := ref names[0]; tag, out := pair; out.Push(\"b\".Clone()); print(*first, *tag) }", []string{"cannot borrow names[0] as ref: names is already borrowed as mut by pair"}},
		{"struct B { label ref string; out mut []string }\nfunc wrap(out mut []string) B { return B{label: \"lit\", out: out} }\nfunc f() { names := []string{\"a\".Clone()}; both := wrap(mut names); first := ref names[0]; both.out.Push(\"b\".Clone()); print(*first) }", []string{"cannot borrow names[0] as ref: names is already borrowed as mut by both"}},
		{"struct B { label ref string; out mut []string }\nfunc f() { label := \"l\".Clone(); names := []string{\"a\".Clone()}; both := B{label: ref label, out: mut names}; second := ref label; both.out.Push(\"b\".Clone()); print(*second, *both.label, len(both.out)) }", nil},
		{"func f() { label := \"l\".Clone(); names := []string{\"a\".Clone()}; pair := (ref label, mut names); second := ref label; tag, out := pair; out.Push(\"b\".Clone()); print(*second, *tag) }", nil},
		// replace(mut r, v) with r a borrow stores into what r points at, as *r = v does.
		{"struct L { text ref string }\nfunc f() { s := \"s\".Clone(); l := L{text: ref s}; r := mut l; { short := \"t\".Clone(); old := replace(mut r, L{text: ref short}); print(*old.text) }; print(*l.text) }", []string{"cannot keep a borrow of short in l"}},
		{"struct L { text ref string }\nstruct W { line mut L }\nfunc f() { s := \"s\".Clone(); l := L{text: ref s}; w := W{line: mut l}; { short := \"t\".Clone(); old := replace(mut w.line, L{text: ref short}); print(*old.text) }; print(*l.text) }", []string{"cannot keep a borrow of short in l"}},
		{"struct L { text ref string }\nfunc f(l mut L, text ref string) { old := replace(mut l, L{text: text}); print(*old.text) }", []string{"cannot store a borrow of text in l"}},
		{"func f() { ns := []int{1, 2, 3}; r := mut ns; old := replace(mut r, []int{4}); first := ref ns[0]; r.Push(5); print(*first, len(old)) }", []string{"cannot borrow ns[0] as ref: ns is already borrowed as mut by r"}},
		{"struct L { text ref string }\nfunc f() { s := \"s\".Clone(); l := L{text: ref s}; r := mut l; old := replace(mut r, L{text: \"lit\"}); print(*old.text, *l.text) }", nil},
		{"struct L { text ref string }\nfunc f() L { l := L{text: \"first\"}; return replace(mut l, L{text: \"second\"}) }", nil},
		// A value made reading a variable its statement stores keeps what it read, whatever shape it has: a part of a call's result, one call giving several, what take gives.
		{"struct Q { head ref string; tail ref string }\nfunc split(text ref string) Q { return Q{head: text, tail: text} }\nfunc f() { s := \"s\".Clone(); rest := ref s; rest = split(rest).tail; s = \"c\".Clone(); print(*rest) }", []string{"cannot assign to s: s is borrowed by rest"}},
		{"func both(text ref string) (ref string, ref string) { return (text, text) }\nfunc f() { s := \"s\".Clone(); rest := ref s; head := rest; rest, head = both(rest); s = \"c\".Clone(); print(*rest, *head) }", []string{"cannot assign to s: s is borrowed by"}},
		{"func f() { s := \"s\".Clone(); ws := []ref string{ref s}; ws = take(mut ws); s = \"c\".Clone(); print(*ws[0]) }", []string{"cannot assign to s: s is borrowed by ws"}},
		{"func same(ws []ref string) []ref string { return ws }\nfunc f() { s := \"s\".Clone(); ws := []ref string{ref s}; ws = same(take(mut ws)); s = \"c\".Clone(); print(*ws[0]) }", []string{"cannot assign to s: s is borrowed by ws"}},
		{"struct Q { head ref string; tail ref string }\nfunc split(text ref string) Q { return Q{head: text, tail: text} }\nfunc f() { s := \"s\".Clone(); rest := ref s; rest = split(rest).tail; print(*rest, s) }", nil},
		// A method whose result borrows its receiver is no value: a call through one names no receiver for the result to be tied to.
		{"func f() { s := \"s\".Clone(); ws := []ref string{ref s}; pop := ws.Pop; print(len(ws)); _ = pop }", []string{"cannot use Pop as a value: its result borrows its receiver"}},
		{"func f() { ns := []string{\"a\".Clone()}; head := ns.First; print(len(ns)); _ = head }", []string{"cannot use First as a value: its result borrows its receiver"}},
		{"struct X { v string }\nfunc (x ref X) Get() ref string { return ref x.v }\nfunc (x mut X) Slot() mut string { return mut x.v }\nfunc (x ref X) Size() int { return len(x.v) }\nfunc f() { x := X{v: \"v\".Clone()}; get := x.Get; print(len(x.v)); _ = get }", []string{"cannot use Get as a value: its result borrows its receiver"}},
		{"struct X { v string }\nfunc (x ref X) Get() ref string { return ref x.v }\nfunc (x mut X) Slot() mut string { return mut x.v }\nfunc (x ref X) Size() int { return len(x.v) }\nfunc f() { x := X{v: \"v\".Clone()}; slot := x.Slot; print(len(x.v)); _ = slot }", []string{"cannot use Slot as a value: its result borrows its receiver"}},
		{"struct X { v string }\nfunc (x ref X) Get() ref string { return ref x.v }\nfunc (x mut X) Slot() mut string { return mut x.v }\nfunc (x ref X) Size() int { return len(x.v) }\nfunc f() { x := X{v: \"v\".Clone()}; size := x.Size; ns := []int{1}; pop := ns.Pop; print(size(), pop() ?? 0) }", nil},
		// A range over an iterator calls its Next on each pass: the iterator was tied where it was built, as any value is.
		{"struct K { src ref string; out mut []ref string; left int }\nfunc (k mut K) Next() int? { if k.left == 0 { return None }; k.left -= 1; k.out.Push(k.src); return Some(k.left) }\nfunc f() { words := []ref string{}; { text := \"t\".Clone(); k := K{src: ref text, out: mut words, left: 1}; for n := range k { print(n) } }; print(len(words)) }", []string{"cannot keep a borrow of text in words"}},
		{"struct K { src ref string; out mut []ref string; left int }\nfunc (k mut K) Next() int? { if k.left == 0 { return None }; k.left -= 1; k.out.Push(k.src); return Some(k.left) }\nfunc f() { words := []ref string{}; { text := \"t\".Clone(); for n := range (K{src: ref text, out: mut words, left: 1}) { print(n) } }; print(len(words)) }", []string{"cannot keep a borrow of text in words"}},
		{"struct K { src ref string; out mut []ref string; left int }\nfunc (k mut K) Next() int? { if k.left == 0 { return None }; k.left -= 1; k.out.Push(k.src); return Some(k.left) }\nfunc f() { text := \"t\".Clone(); words := []ref string{}; k := K{src: ref text, out: mut words, left: 1}; for n := range k { print(n) }; print(len(words), text) }", nil},
		// One region, with no call at all: a view read out of one part holds what the other part holds; a part given another lets go of nothing, and the variable given another does.
		{"struct P { a ref string; b ref string }\nfunc f() { long := \"l\".Clone(); kept := ref long; { short := \"s\".Clone(); p := P{a: ref long, b: ref short}; kept = p.a }; print(*kept) }", []string{"cannot keep a borrow of short in kept"}},
		{"struct P { a ref string; b ref string }\nfunc f() { long := \"l\".Clone(); short := \"s\".Clone(); p := P{a: ref long, b: ref short}; kept := p.a; print(*kept, *p.b) }", nil},
		{"struct P { a ref string; b ref string }\nfunc f() { a := \"a\".Clone(); b := \"b\".Clone(); p := P{a: ref a, b: ref b}; p.a = ref b; a = \"c\".Clone(); print(*p.a, *p.b) }", []string{"cannot assign to a: a is borrowed by p"}},
		{"struct P { a ref string; b ref string }\nfunc f() { a := \"a\".Clone(); b := \"b\".Clone(); p := P{a: ref a, b: ref b}; p = P{a: ref b, b: ref b}; a = \"c\".Clone(); print(*p.a, *p.b) }", nil},
		{"struct P { a ref string; b ref string }\nfunc turn(p P) P { return P{a: p.b, b: p.a} }\nfunc f() { long := \"l\".Clone(); kept := ref long; { short := \"s\".Clone(); p := P{a: ref long, b: ref short}; q := turn(p); kept = q.a }; print(*kept) }", []string{"cannot keep a borrow of short in kept"}},
		{"struct P { a ref string; b ref string }\nfunc f() { long := \"l\".Clone(); kept := ref long; p := P{a: ref long, b: \"lit\"}; { short := \"s\".Clone(); r := ref short; p.b = r; kept = p.a }; print(*kept) }", []string{"cannot keep a borrow of short in"}}, // a borrow copied into one part is held by the value
		// The tie is made where the value is: a slice of such values, a value made in the statement, one that is dropped, one a closure is given, one stored into later.
		{"struct K { src ref string; out mut []ref string }\nfunc (k mut K) step() { k.out.Push(k.src) }\nfunc f() { words := []ref string{}; { text := \"t\".Clone(); ks := []K{}; ks.Push(K{src: ref text, out: mut words}); print(len(ks)) }; print(len(words)) }", []string{"cannot keep a borrow of text in words"}},
		{"struct L { text ref string }\nstruct C { text ref string; at mut L; log mut []ref string }\nfunc f() { text := \"t\".Clone(); l := L{text: \"none\"}; { words := []ref string{}; c := C{text: ref text, at: mut l, log: mut words}; c.at.text = c.text; print(len(c.log)) }; print(*l.text, text) }", nil}, // a mut borrow goes only where there is one to hold: the line takes no borrow of the slice beside it
		{"struct K { src ref string; out mut []ref string }\nfunc (k mut K) step() { k.out.Push(k.src) }\nfunc all(ks mut []K) { ks[0].step() }\nfunc f() { words := []ref string{}; { text := \"t\".Clone(); ks := []K{K{src: ref text, out: mut words}}; all(mut ks) }; print(len(words)) }", []string{"cannot keep a borrow of text in words"}},
		{"struct K { src ref string; out mut []ref string }\nfunc (k mut K) step() { k.out.Push(k.src) }\nfunc f() { words := []ref string{}; { text := \"t\".Clone(); K{src: ref text, out: mut words}.step() }; print(len(words)) }", []string{"cannot keep a borrow of text in words"}},
		{"struct K { src ref string; out mut []ref string }\nfunc (k mut K) step() { k.out.Push(k.src) }\nfunc run(k mut K) { k.step() }\nfunc f() { words := []ref string{}; { text := \"t\".Clone(); run(mut K{src: ref text, out: mut words}) }; print(len(words)) }", []string{"cannot keep a borrow of text in words"}},
		{"struct F impl Drop { src ref string; out mut []ref string }\nfunc (x mut F) Drop() { x.out.Push(x.src) }\nfunc f() { words := []ref string{}; { text := \"t\".Clone(); print(len(F{src: ref text, out: mut words}.src)) }; print(len(words)) }", []string{"cannot keep a borrow of text in words"}},
		{"struct F impl Drop { src ref string; out mut []ref string }\nfunc (x mut F) Drop() { x.out.Push(x.src) }\nfunc f() { words := []ref string{}; { text := \"t\".Clone(); x := F{src: ref text, out: mut words}; print(len(x.src)) }; print(len(words)) }", []string{"cannot keep a borrow of text in words"}},
		{"struct K { src ref string; out mut []ref string }\nfunc (k mut K) step() { k.out.Push(k.src) }\nfunc f() { words := []ref string{}; { text := \"t\".Clone(); maybe := Some(K{src: ref text, out: mut words}); n := maybe.Map(func(k K) int { k.out.Push(k.src); return 0 }); print(n ?? 1) }; print(len(words)) }", []string{"cannot keep a borrow of text in words"}},
		{"struct K { src ref string; out mut []ref string }\nfunc (k mut K) step() { k.out.Push(k.src) }\nfunc f() { first := \"f\".Clone(); words := []ref string{}; { other := \"o\".Clone(); k := K{src: ref first, out: mut words}; k.src = ref other; print(len(k.out)) }; print(len(words)) }", []string{"cannot keep a borrow of other in words"}},
		// What stays written as before: a value moved takes what it holds with it, a ref beside a mut stays a ref through a call, a mut borrow is chosen by an if, a tuple parameter is taken apart, and a type holds two mut borrows of its own kind.
		{"struct B { label ref string; out mut []string }\nfunc f() { label := \"l\".Clone(); names := []string{}; other := []string{}; outer := B{label: \"none\", out: mut other}; { both := B{label: ref label, out: mut names}; outer = both }; outer.out.Push(\"x\".Clone()); print(*outer.label) }", nil},
		{"struct B { label ref string; out mut []string }\nfunc pass(b B) B { return b }\nfunc f() { label := \"l\".Clone(); names := []string{}; both := pass(B{label: ref label, out: mut names}); print(label); both.out.Push(\"s\".Clone()); print(*both.label) }", nil},
		{"struct K { src ref string; out mut []ref string }\nfunc (k mut K) step() { k.out.Push(k.src) }\nfunc run(k mut K) { k.step() }\nfunc f(c bool) { text := \"t\".Clone(); w1 := []ref string{}; w2 := []ref string{}; a := K{src: ref text, out: mut w1}; b := K{src: ref text, out: mut w2}; run(if c { mut a } else { mut b }); print(len(w1), len(w2), text) }", nil},
		{"struct L { text ref string }\nfunc mark(p (ref string, mut L)) { s, at := p; at.text = s }\nfunc f() { text := \"t\".Clone(); l := L{text: \"none\"}; mark((ref text, mut l)); print(*l.text, text) }", nil},
		{"struct N { label ref string; up mut N?; peer mut N? }\nfunc (n mut N) size() int { return len(n.label) }\nfunc f() { name := \"n\".Clone(); root := N{label: ref name, up: None, peer: None}; other := N{label: ref name, up: None, peer: None}; leaf := N{label: ref name, up: Some(mut root), peer: Some(mut other)}; print(leaf.size()) }", nil},
		{"struct N { label ref string; up mut N? }\nfunc f() { name := \"n\".Clone(); top := N{label: \"g\", up: None}; root := N{label: ref name, up: Some(mut top)}; { short := \"s\".Clone(); leaf := N{label: ref short, up: Some(mut root)}; print(len(leaf.label)) }; print(*top.label) }", []string{"cannot keep a borrow of short in top"}},
	}
	for _, tt := range tests {
		got := checkErrors(t, prelude+helpers+tt.src)
		if len(got) != 1 && len(tt.want) > 0 || len(tt.want) == 0 && len(got) != 0 {
			t.Errorf("%s:\n  got %d errors %q\n  want one with %q", tt.src, len(got), got, tt.want)
			continue
		}

		for _, w := range tt.want {
			if !strings.Contains(got[0], w) {
				t.Errorf("%s:\n  got  %q\n  want %q in it", tt.src, got[0], w)
			}
		}
	}
}

// reachedAt reports whether another relation of the step f is made at
// leads to its first region, as a call's own regions are led to.
func (p *regionPass) reachedAt(f regionFlow) bool {
	return slices.ContainsFunc(p.flows, func(g regionFlow) bool { return g.step == f.step && g.to == f.from })
}
