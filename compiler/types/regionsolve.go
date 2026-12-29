// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// precisionLimit is the work the path-sensitive rules may do for one
// body, in words: for each loan they are asked of, the relations between
// each two of the regions that may hold it, at each point, led on
// through each. What is asked past it keeps the first decision, which is
// the stricter, so that checking a body takes a bounded time.
const precisionLimit = 1 << 26

// An accessKind says what an instruction does to a place, for whether
// it collides with a loan of one that overlaps it.
type accessKind uint8

const (
	accessRead  accessKind = iota // read, or lent ref
	accessLent                    // lent mut
	accessWrite                   // given another value, which drops what it held: what a borrow in it points at is untouched
	accessMove                    // moved out of
	accessDrop                    // dropped where its scope ends, as a write
)

// A regionPlace is a place by its node, a variable or a temporary, and
// the path from it, with a * for each borrow it goes through and a ^ for
// each owned pointer.
type regionPlace struct {
	node int
	path string
}

// A regionAccess is one access a step makes.
type regionAccess struct {
	place regionPlace
	kind  accessKind
	lends bool    // a borrow made, which reads the place or changes it as its kind says
	why   dropWhy // for a drop, where the value dies
	expr  ast.Expr
	pos   token.Pos
	takes int // for a conversion's tentative take, one more than its instruction's index: a collision makes it a copy, and is no error
}

// A regionFlow says that what one region holds the other holds, from
// the step that gives a value.
type regionFlow struct {
	from, to region
	step     int
}

// A regionLoan is a borrow made of a place, in the region of the borrow.
type regionLoan struct {
	place    regionPlace
	region   region
	step     int
	mut      bool
	eased    int           // when not 0, the call it is lent mut to, whose result only reads: past it, it is as one lent ref
	quiet    bool          // of a place reached through a ref, which nothing may change: no access collides with it
	atExit   bool          // a deferred call's, of a whole variable or a field of one: only moving or dropping it before the function returns collides
	pointed  bool          // ... of a borrow variable, which the call reads its borrow from when it runs: pointing the variable elsewhere collides too
	deferred *ast.CallExpr // the deferred call it is lent to, or nil
	captures bool          // a closure made takes it, of a variable the closure reaches
	expr     ast.Expr
	pos      token.Pos
}

// A regionStep is one thing a body does: the accesses it makes, the
// regions of what it reads, then those of what it gives a new value.
// The relations it makes hold after the first and before what follows.
type regionStep struct {
	accesses, uses, defines span
	killed                  regionPlace // the place given a value, whose loans end
	kills                   bool
	returns                 bool      // it takes what the function returns
	pos, at                 token.Pos // where it is, and where its expression begins
}

// A span is a run of one of the pass's lists.
type span struct{ from, to int }

// A regionFault is a relation or an access the rules refuse.
type regionFault struct {
	pos       token.Pos
	loan      int  // the loan an access collides with, or -1
	leaves    bool // the loan is of a variable the body does not own, and reaches a value of the caller's
	access    regionAccess
	step      int    // the step that makes the access
	undecided bool   // the body asked too much of the path-sensitive rules to be decided by them
	from      region // for a relation that leaves the body, the two regions
	to        region
	why       string
	rule      bool            // of a rule no region decides, why being the whole message
	detail    *scanner.Detail // with rule set, the detail of the error, or nil
}

// solve decides the body whose steps and relations the pass recorded.
func (p *regionPass) solve() {
	if len(p.loans) == 0 && len(p.universal) == 0 {
		return
	}

	p.out = slices.Grow(p.out[:0], int(p.count))[:p.count]
	for i := range p.out {
		p.out[i] = p.out[i][:0]
	}

	for i, f := range p.flows {
		p.out[f.from] = append(p.out[f.from], i)
	}

	for i := range p.loans {
		p.decideLoan(i)
	}

	for _, u := range p.universal {
		p.decideLeaving(u)
	}
}

// liveness finds where each region is live: at the start of a step and
// in its middle, where its relations hold, what the step reads among
// them. A region is live where a value that has it may still be used, or
// dropped by a Drop that reads it.
// It is worked out when first asked for: a body whose loans nothing can
// collide with asks nothing.
func (p *regionPass) liveness() {
	if p.lively {
		return
	}

	p.lively = true
	words := p.words
	p.liveStart = growZero(p.liveStart, len(p.steps)*words)
	p.liveMiddle = growZero(p.liveMiddle, len(p.steps)*words)
	work := make([]uint64, words)
	for again := true; again; {
		again = false
		for _, b := range slices.Backward(p.form.order) {
			blk := p.blocks[b]
			for s := blk.steps.to - 1; s >= blk.steps.from; s-- {
				clear(work)
				if s == blk.steps.to-1 {
					for _, next := range p.form.Blocks[b].Succs {
						bitset(work).union(p.startOf(p.blocks[next].steps.from))
					}

					p.endedAt(b, work)
				} else {
					copy(work, p.startOf(s+1))
				}

				step := &p.steps[s]
				for _, g := range p.regionsIn[step.uses.from:step.uses.to] {
					bitset(work).set(int(g))
				}

				p.middleOf(s).union(work)
				for _, g := range p.regionsIn[step.defines.from:step.defines.to] {
					bitset(work).del(int(g))
				}

				for _, g := range p.regionsIn[step.uses.from:step.uses.to] {
					bitset(work).set(int(g))
				}

				if p.startOf(s).union(work) && p.loops {
					again = true
				}
			}
		}
	}
}

func (p *regionPass) startOf(step int) bitset {
	return p.liveStart[step*p.words : (step+1)*p.words]
}

func (p *regionPass) middleOf(step int) bitset {
	return p.liveMiddle[step*p.words : (step+1)*p.words]
}

// growZero returns s with n words, all zero.
func growZero(s []uint64, n int) []uint64 {
	s = slices.Grow(s[:0], n)[:n]
	clear(s)
	return s
}

// reachedFrom returns the regions that may hold what g holds, whatever
// the point.
func (p *regionPass) reachedFrom(g region) bitset { return p.spread(g, false) }

// spread is reachedFrom, and with apart leaves out what is reached only
// through the region of a type parameter: that is the type parameter's to
// answer for, since a type that stands for it and holds no borrow carries
// nothing.
func (p *regionPass) spread(g region, apart bool) bitset {
	reach := growZero(p.reach, p.words)
	p.reach = reach
	bitset(reach).set(int(g))
	work := append(p.work[:0], g)
	for len(work) > 0 {
		from := work[len(work)-1]
		work = work[:len(work)-1]
		if apart && from != g && p.standing(from) != nil {
			continue
		}

		for _, i := range p.out[from] {
			if to := p.flows[i].to; !bitset(reach).has(int(to)) {
				bitset(reach).set(int(to))
				work = append(work, to)
			}
		}
	}

	p.work = work
	return reach
}

// meets reports whether two sets have a member in common.
func (s bitset) meets(t bitset) bool {
	for i := range s {
		if s[i]&t[i] != 0 {
			return true
		}
	}

	return false
}

// decideLoan checks the loan i against the accesses made while it is in
// scope, and against leaving the body by a value of the caller's. It is
// first followed as though each relation held at every point, which
// refuses more than it must; what that refuses the path-sensitive rules
// decide.
func (p *regionPass) decideLoan(i int) {
	loan := &p.loans[i]
	if loan.quiet {
		return
	}

	p.liveness()
	reach := p.reachedFrom(loan.region)
	caller := bitset(reach).meets(p.always)
	outside := caller && p.outsideOf(loan)
	inScope := func(step int, middle bool) bool {
		if caller {
			return true
		}

		if middle {
			return p.middleOf(step).meets(reach)
		}

		return p.startOf(step).meets(reach)
	}

	faults := p.collisions(i, inScope)
	if len(faults) == 0 && !outside {
		return
	}

	holds := p.precisely(reach, loan.region, 2*loan.step+1, loan)
	if holds == nil {
		for i := range faults {
			faults[i].undecided = true
		}

		p.refuse(i, faults, outside)
		return
	}

	faults = p.collisions(i, func(step int, middle bool) bool {
		return holds.live(p, step, middle)
	})
	p.refuse(i, faults, outside && holds.anywhere(p.always))
}

// refuse records what is refused of the i-th loan. A collision with a
// conversion's tentative take refuses nothing: the conversion copies.
func (p *regionPass) refuse(i int, faults []regionFault, outside bool) {
	for _, f := range faults {
		if f.access.takes > 0 {
			p.form.Instrs[f.access.takes-1].Takes = false
			continue
		}

		p.faults = append(p.faults, f)
	}

	if outside {
		p.faults = append(p.faults, regionFault{pos: p.loans[i].pos, loan: i, leaves: true})
	}
}

// outsideOf reports whether the loan is of a variable the body does not
// own itself, one a closure captures or a package's, which may not
// reach a value of the caller's.
func (p *regionPass) outsideOf(loan *regionLoan) bool {
	n := loan.place.node
	if pathReaches(loan.place.path) || n >= len(p.form.Vars) {
		return false
	}

	v := p.form.Vars[n]
	return v.global || p.captured(v)
}

// collisions walks from where the loan i is made through the points it
// is in scope at, and returns the accesses that collide with it.
func (p *regionPass) collisions(i int, inScope func(step int, middle bool) bool) []regionFault {
	loan := &p.loans[i]
	var faults []regionFault
	p.round++
	p.visited = growMarks(p.visited, 2*len(p.steps))
	work := append(p.points[:0], 2*loan.step+1)
	for len(work) > 0 {
		point := work[len(work)-1]
		work = work[:len(work)-1]
		step, middle := point/2, point%2 == 1
		if p.visited[point] == p.round || !inScope(step, middle) {
			continue
		}

		p.visited[point] = p.round
		s := &p.steps[step]
		if !middle {
			for _, a := range p.accesses[s.accesses.from:s.accesses.to] {
				if loan.collides(a, step) {
					faults = append(faults, regionFault{pos: a.pos, loan: i, access: a, step: step})
				}
			}

			work = append(work, point+1)
			continue
		}

		if s.kills && step != loan.step && s.killed.node == loan.place.node && pathWithin(loan.place.path, s.killed.path) {
			continue // the place lent is another value from here
		}

		work = p.after(step, work)
	}

	p.points = work
	return faults
}

// growMarks returns s with at least n marks.
func growMarks(s []int, n int) []int {
	if len(s) < n {
		s = append(s, make([]int, n-len(s))...)
	}

	return s
}

// after appends the points control goes to after the step.
func (p *regionPass) after(step int, out []int) []int {
	b := p.steps[step].blockEnd(p, step)
	if b < 0 {
		return append(out, 2*(step+1))
	}

	for _, next := range p.form.Blocks[b].Succs {
		out = append(out, 2*p.blocks[next].steps.from)
	}

	return out
}

// blockEnd is the block the step ends, or -1 when another follows it in
// its block.
func (s *regionStep) blockEnd(p *regionPass, step int) int {
	if b := p.endOf[step]; b > 0 {
		return b - 1
	}

	return -1
}

// collides reports whether the access a, made by the step, collides with the loan: the
// places overlap, and one of the two changes or takes the place. What a
// borrow on the way to the place lent points at is no part of a place
// written over or dropped.
func (l *regionLoan) collides(a regionAccess, step int) bool {
	if l.place.node != a.place.node {
		return false
	}

	inside := pathWithin(l.place.path, a.place.path)
	if !inside && !pathWithin(a.place.path, l.place.path) {
		return false
	}

	if l.atExit {
		if a.kind == accessDrop && a.why == dropExit && pathReaches(l.place.path) {
			return false // the deferred calls have run, and what a borrow points at outlives the variable it is in
		}

		return a.kind == accessMove || a.kind == accessDrop || l.pointed && a.kind == accessWrite && a.place.path == ""
	}

	if (!l.mut || l.easedAt(step)) && a.kind == accessRead {
		return false
	}

	if inside && (a.kind == accessWrite || a.kind == accessDrop) && pathReaches(l.place.path[len(a.place.path):]) {
		return false
	}

	return true
}

// easedAt reports whether the loan is as one lent ref at the step: the
// call it was lent mut to is over. The steps from the loan to the call
// evaluate the call's other arguments.
func (l *regionLoan) easedAt(step int) bool {
	return l.eased > 0 && (step < l.step || step > l.eased)
}

// pathReaches reports whether the path goes through a borrow.
func pathReaches(path string) bool {
	for i := range len(path) {
		if path[i] == '*' {
			return true
		}
	}

	return false
}

// decideLeaving refuses a relation the body makes from the region u of
// the caller's to another the caller does not know u to outlive.
func (p *regionPass) decideLeaving(u region) {
	reach := bitset(append(p.leaving[:0], p.spread(u, true)...))
	p.leaving = reach
	allowed := p.knownFrom(u)
	refused := false
	for _, v := range p.universal {
		if reach.has(int(v)) && !allowed.has(int(v)) {
			refused = true
			break
		}
	}

	if !refused {
		return
	}

	p.liveness()

	holds := p.precisely(reach, u, 0, nil)
	for _, v := range p.universal {
		if !reach.has(int(v)) || allowed.has(int(v)) {
			continue
		}

		one := make(bitset, p.words)
		one.set(int(v))
		if holds == nil || holds.anywhere(one) {
			p.faults = append(p.faults, regionFault{loan: -1, from: u, to: v})
			return
		}
	}
}

// knownFrom returns the regions the caller knows u outlives, u itself
// among them. What is known of a type parameter's region says nothing of
// another that reaches it: where the type that stands for it holds no
// borrow, no call makes the two relations one.
func (p *regionPass) knownFrom(u region) bitset {
	allowed := bitset(growZero(p.allowed, p.words))
	p.allowed = allowed
	allowed.set(int(u))
	for again := true; again; {
		again = false
		for _, k := range p.known {
			if allowed.has(int(k.from)) && !allowed.has(int(k.to)) && (k.from == u || p.standing(k.from) == nil) {
				allowed.set(int(k.to))
				again = true
			}
		}
	}

	return allowed
}

// A preciseHold says which regions hold one loan at each point.
type preciseHold struct {
	index   map[region]int // the regions that may hold it
	regions []region
	words   int
	holds   []uint64 // per point, the regions that hold it
}

// live reports whether a region live at the point holds the loan.
func (h *preciseHold) live(p *regionPass, step int, middle bool) bool {
	point, live := 2*step, p.startOf(step)
	if middle {
		point, live = point+1, p.middleOf(step)
	}

	found := false
	h.at(point).each(func(i int) bool {
		g := int(h.regions[i])
		found = live.has(g) || p.always.has(g)
		return !found
	})
	return found
}

// anywhere reports whether a region of the set holds the loan at any
// point.
func (h *preciseHold) anywhere(set bitset) bool {
	for i, g := range h.regions {
		if !set.has(int(g)) {
			continue
		}

		for point := 0; point*h.words < len(h.holds); point++ {
			if h.at(point).has(i) {
				return true
			}
		}
	}

	return false
}

func (h *preciseHold) at(point int) bitset {
	return h.holds[point*h.words : (point+1)*h.words]
}

// precisely decides which regions hold what from holds, from the point
// at, by the path-sensitive rules: a relation holds from the point that
// makes it and goes on while both its regions are live, one that leads
// on from another among them; a region related to one that holds the
// loan holds it; and what a region holds goes on while it is live, until
// the place lent is given another value. Only the regions of may, which
// the first decision reached, can hold it. Nil when the body is past
// precisionLimit.
func (p *regionPass) precisely(may bitset, from region, at int, loan *regionLoan) *preciseHold {
	h := &preciseHold{index: map[region]int{}}
	may.each(func(g int) bool {
		h.index[region(g)] = len(h.regions)
		h.regions = append(h.regions, region(g))
		return true
	})
	n, points := len(h.regions), 2*len(p.steps)
	h.words = (n + 63) / 64
	p.precision += n * n * h.words * points
	if p.precision > precisionLimit {
		return nil
	}

	h.holds = make([]uint64, points*h.words)
	related := make([]uint64, points*n*h.words) // per point and region, the regions related to it
	row := func(point, i int) bitset {
		return related[(point*n+i)*h.words : (point*n+i+1)*h.words]
	}
	for _, f := range p.flows {
		i, ok := h.index[f.from]
		j, ok2 := h.index[f.to]
		if ok && ok2 {
			row(2*f.step+1, i).set(j)
		}
	}

	h.at(at).set(h.index[from])
	live := make(bitset, h.words)
	liveAt := func(point int) bitset {
		set := p.startOf(point / 2)
		if point%2 == 1 {
			set = p.middleOf(point / 2)
		}

		clear(live)
		for i, g := range h.regions {
			if set.has(int(g)) || p.always.has(int(g)) {
				live.set(i)
			}
		}

		return live
	}

	queued := make([]bool, points)
	work := make([]int, 0, points)
	push := func(point int) {
		if !queued[point] {
			queued[point] = true
			work = append(work, point)
		}
	}
	for _, b := range slices.Backward(p.form.order) {
		for s := p.blocks[b].steps.to - 1; s >= p.blocks[b].steps.from; s-- {
			push(2*s + 1)
			push(2 * s)
		}
	}

	var next []int
	for len(work) > 0 {
		point := work[len(work)-1]
		work = work[:len(work)-1]
		queued[point] = false
		for k := range n { // what leads on from a relation is one
			for i := range n {
				if row(point, i).has(k) {
					row(point, i).union(row(point, k))
				}
			}
		}

		for grew := true; grew; {
			grew = false
			h.at(point).each(func(i int) bool {
				grew = h.at(point).union(row(point, i)) || grew
				return true
			})
		}

		step := point / 2
		next = next[:0]
		if point%2 == 0 {
			next = append(next, point+1)
		} else {
			next = p.after(step, next)
		}

		s := &p.steps[step]
		ended := point%2 == 1 && loan != nil && s.kills && step != loan.step && s.killed.node == loan.place.node && pathWithin(loan.place.path, s.killed.path)
		for _, to := range next {
			alive, grew := liveAt(to), false
			for i := range n {
				if !alive.has(i) {
					continue
				}

				for w := range h.words {
					if add := row(point, i)[w] & alive[w] &^ row(to, i)[w]; add != 0 {
						row(to, i)[w] |= add
						grew = true
					}
				}
			}

			if !ended {
				for w := range h.words {
					if add := h.at(point)[w] & alive[w] &^ h.at(to)[w]; add != 0 {
						h.at(to)[w] |= add
						grew = true
					}
				}
			}

			if grew {
				push(to)
			}
		}
	}

	return h
}
