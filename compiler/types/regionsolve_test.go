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
					middle = middle || o.live[to][g]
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
				out = append(out, "given "+p.regionText(u))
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
		case f.loan >= 0:
			out = append(out, "collides "+p.text(p.loans[f.loan].place))
		case f.from == f.to:
			out = append(out, "leaves "+strings.TrimSuffix(strings.TrimPrefix(f.why, "a borrow of "), " leaves the body"))
		default:
			out = append(out, "given "+p.regionText(f.from))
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
	saved := besideRegions
	besideRegions = func(c *Checker, f *Form, _ []string, p *regionPass) {
		if int(p.count)*len(p.steps) > oracleLimit || len(p.loans) == 0 && len(p.universal) == 0 || p.precision > precisionLimit {
			return
		}

		decided++
		want := newRegionOracle(p).refused()
		if len(want) > 0 {
			refused++
		}

		if got := solvedAs(p); !slices.Equal(got, want) {
			t.Errorf("%v: the solver refuses %q, the rules %q\n%s", c.file.Position(p.steps[len(p.steps)-1].pos), got, want, f)
		}
	}
	defer func() { besideRegions = saved }()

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

	for _, tt := range slices.Concat(regionFormTests, regionCallTests, regionSolveTests) {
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
	for range 400 {
		b.WriteString("if x := names.First() { return x }\n")
	}

	b.WriteString("names.Push(\"d\".Clone())\nreturn ref names[0] }")
	if got := regionFaults(t, b.String()); len(got) == 0 {
		t.Error("a body past the limit is accepted")
	}
}
