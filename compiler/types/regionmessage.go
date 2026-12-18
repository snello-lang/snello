// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"
	"strings"

	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// tooLong is said of a refusal the bound on a body's work left to the
// stricter rule.
const tooLong = "the function is too long to follow each of its paths: move a part of it into another"

// A regionHolder is what keeps a loan in scope where an access collides
// with it: a variable or a temporary, by its node, with the step that
// uses it next, or a value of the caller's, by its region.
type regionHolder struct {
	node  int
	holds region // the region of it that holds the loan
	step  int    // the next use, or -1
	again bool   // the use is in a loop's next pass
	owner region // the caller's region that holds it, or -1
}

// A pathPoint is a step the search for a use has reached, and the head of
// the loop its way there last came back round, or -1.
type pathPoint struct{ step, loop int }

// accessLabels says what an access that collides with a loan does, at the
// place it is made.
var accessLabels = [...]string{accessRead: "used here", accessLent: "lent mut here", accessWrite: "changed here", accessMove: "moved here", accessDrop: "dropped here"}

// report gives the checker each refusal of the body, worded, the first
// met along the body first. One mistake is refused once: a loan is
// reported where it first collides, a place accessed once whichever
// loans it collides with, and what follows from a closure or a deferred
// call refused by a rule of its own is not said again.
func (p *regionPass) report() {
	if len(p.faults) == 0 {
		return
	}

	slices.SortStableFunc(p.faults, inReading)
	loans, places, unsaid := map[int]bool{}, map[token.Pos]bool{}, token.NoPos
	unsaidWhy := "cannot keep this borrow: what it is of may change or end while it is used"
	for i := range p.faults {
		f := &p.faults[i]
		if f.loan >= 0 && (loans[f.loan] || p.follows(f) || len(loans) > 0 && p.heldByItself(f)) {
			continue
		}

		p.detail = f.detail
		pos, message := p.worded(f)
		if message == "" { // told of by another refusal, as a signature with two borrowed parameters is
			unsaid = pos
			if v := p.ofParameter(f); v != nil {
				unsaidWhy = "cannot return a borrow of local " + v.name // taken by value, so it dies at return
			}

			continue
		}

		if places[pos] && !f.rule {
			continue
		}

		if f.loan >= 0 {
			loans[f.loan] = true
		}

		if !f.rule {
			places[pos] = true
		}

		if f.undecided {
			message += "; " + tooLong
			if p.detail != nil {
				p.detail.Advice = tooLong
			}
		}

		p.checker.errorDetail(pos, message, p.detail)
	}

	if unsaid != token.NoPos && len(p.checker.errors) == 0 { // a refusal is never lost for want of a word
		p.checker.errorf(unsaid, unsaidWhy)
	}
}

// ofParameter returns the parameter or the receiver whose own storage the
// loan of the fault is of, or nil.
func (p *regionPass) ofParameter(f *regionFault) *Var {
	if f.loan < 0 {
		return nil
	}

	place := p.loans[f.loan].place
	if place.node >= len(p.form.Vars) || pathReaches(place.path) || !p.isParam(p.form.Vars[place.node]) {
		return nil
	}

	return p.form.Vars[place.node]
}

// inReading orders two refusals as a reader meets them, those of a loan
// before those of the caller's side, which the same statement may break.
func inReading(a, b regionFault) int {
	if loanA, loanB := a.loan >= 0 && !a.leaves, b.loan >= 0 && !b.leaves; loanA != loanB {
		if loanA {
			return -1
		}

		return 1
	}

	return int(a.pos) - int(b.pos)
}

// heldByItself reports whether a variable lent mut is kept lent by
// itself: one of a type that reaches itself, whose nodes share a region,
// so that what another node did to it is refused by another loan.
func (p *regionPass) heldByItself(f *regionFault) bool {
	loan := &p.loans[f.loan]
	return loan.mut && loan.place.path == "" && p.holderOf(f).node == loan.place.node
}

// follows reports whether the fault of a loan follows from a refusal a
// rule of its own made: the loan is what a refused deferred call
// borrows, or a closure put where none that borrows may go holds it.
func (p *regionPass) follows(f *regionFault) bool {
	if by := p.loans[f.loan].deferred; by != nil && slices.Contains(p.refusedDefers, by) {
		return true
	}

	if p.loans[f.loan].captures && p.closureRefused {
		return true
	}

	if len(p.refusedClosures) == 0 {
		return false
	}

	h := p.holderOf(f)
	return h.node >= 0 && h.node < len(p.form.Vars) && slices.Contains(p.refusedClosures, h.node)
}

// worded is where a refusal is reported and what it says.
func (p *regionPass) worded(f *regionFault) (token.Pos, string) {
	switch {
	case f.rule:
		return f.pos, f.why
	case f.loan < 0:
		return p.givenAway(f.from, f.to)
	case f.leaves:
		return p.leaves(&p.loans[f.loan], p.reached(f.loan))
	}

	loan := &p.loans[f.loan]
	holder := p.holderOf(f)
	ends := f.access.kind == accessDrop || p.isReturn(f.step) && f.access.kind == accessMove // the place is gone, whatever is done to it after
	switch {
	case ends && f.access.kind == accessDrop && holder.owner >= 0:
		return p.leaves(loan, holder.owner)
	case f.access.kind == accessMove && loan.place.node < len(p.form.Vars) && (holder.owner >= 0 || holder.node == loan.place.node): // returned with a borrow of its own data in it
		holder = regionHolder{node: loan.place.node, holds: p.heldAt(loan), step: f.step, owner: -1}
	case ends:
		return p.keptPast(f, loan, holder)
	}

	by := p.holderText(holder)
	if by != "" {
		by = " by " + by
	}

	what, taken := p.collisionText(f, loan)+by, p.takenAt(f, holder)
	p.detail = p.collisionDetail(f, loan, holder, p.holderText(holder), taken)
	return f.pos, what + " at " + p.checker.lineCol(taken) + p.useText(holder, f.pos)
}

// collisionText says what the access does and what its place is.
func (p *regionPass) collisionText(f *regionFault, loan *regionLoan) string {
	accessed, lent := p.placeText(f.access.place), p.placeText(loan.place)
	if f.access.expr != nil && f.access.kind != accessMove {
		accessed = exprText(f.access.expr)
	}

	switch f.access.kind {
	case accessRead:
		if f.access.lends {
			return "cannot borrow " + accessed + " as ref: " + lent + " is already borrowed as mut"
		}

		return "cannot use " + accessed + ": " + lent + " is borrowed as mut"
	case accessLent:
		if loan.mut && !loan.easedAt(f.step) {
			return "cannot borrow " + accessed + " as mut: " + lent + " is already borrowed as mut"
		}

		return "cannot borrow " + accessed + " as mut: " + lent + " is borrowed as ref"
	case accessMove:
		return "cannot move " + accessed + ": " + lent + " is borrowed"
	}

	if n := f.access.place.node - len(p.form.Vars); n >= 0 && n < len(p.form.Temps) && p.form.Temps[n].Slot {
		return "cannot make the view " + accessed + " again: the one it made before is still held"
	}

	return "cannot assign to " + accessed + ": " + lent + " is borrowed"
}

// placeText names a place for a message, up to its first element: what
// is behind a borrow by the borrow, and a value made in a statement by
// its expression.
func (p *regionPass) placeText(place regionPlace) string {
	if n := place.node - len(p.form.Vars); n >= 0 {
		if n < len(p.form.Temps) && IsFormatArgs(p.form.Temps[n].Type) {
			return "the Args " + exprText(p.form.Temps[n].Expr) + " is called with" // what a call lays out for the Args it builds
		}

		if n < len(p.form.Temps) {
			return temporaryText(p.form.Temps[n].Expr)
		}

		return "the deferred call"
	}

	var b strings.Builder
	b.WriteString(p.form.Vars[place.node].name)
	for part := range strings.SplitSeq(place.path, ".") {
		switch {
		case part == "", part == "*", part == "^":
			continue
		case part == "[]" || part[0] == '?':
			return b.String()
		}

		b.WriteByte('.')
		b.WriteString(strings.TrimSuffix(part, "k"))
	}

	return b.String()
}

// holderText names who holds a loan, "" for a call it was lent to.
func (p *regionPass) holderText(h regionHolder) string {
	n := h.node - len(p.form.Vars)
	switch {
	case h.node < 0:
		return ""
	case n < 0:
		return p.form.Vars[h.node].name
	case n >= len(p.form.Temps):
		return "the deferred call"
	case p.form.Temps[n].Loop:
		return "the range loop"
	}

	return p.form.Temps[n].Named
}

// useText says which use keeps the loan in scope, and marks it in the
// detail. at is the place of the refusal: a use there is the refused
// access itself, which the detail has labelled already, so it gets no
// mark.
func (p *regionPass) useText(h regionHolder, at token.Pos) string {
	n := h.node - len(p.form.Vars)
	switch {
	case h.owner >= 0 && p.namedBy(h.owner) < 0:
		return ", and the function returns it"
	case h.owner >= 0:
		return ", and " + p.form.Vars[p.namedBy(h.owner)].name + " outlives the function"
	case h.node < 0:
		return ""
	case n >= len(p.form.Temps):
		return ", and the deferred call runs when the function returns"
	case n >= 0 || h.step < 0:
		return ""
	}

	s := &p.steps[h.step]
	used := func(text string) {
		if p.detail != nil && s.pos != at {
			p.detail.Marks = append(p.detail.Marks, p.checker.markOf(s.pos, text))
		}
	}

	where := p.checker.lineCol(s.pos)
	for _, a := range p.accesses[s.accesses.from:s.accesses.to] {
		if a.place.node != h.node {
			continue
		}

		switch a.kind {
		case accessDrop:
			used("used by the Drop of " + p.form.Vars[h.node].name + " here")
			return ", used when " + p.form.Vars[h.node].name + " is dropped at " + where + ", by its Drop"
		case accessWrite:
			if pathReaches(a.place.path) {
				continue // written through the borrow the variable is or holds
			}

			used("used by the Drop of the value " + p.form.Vars[h.node].name + " had")
			return ", used when " + p.form.Vars[h.node].name + " is given another value at " + where + ", by the Drop of the one it had"
		}
	}

	if h.again {
		used("used here in the next pass of the loop")
		return ", used in the next pass of the loop at " + where
	}

	used("still used here")
	return ", used at " + where
}

// keptPast words a borrow kept past the drop of what it is of.
func (p *regionPass) keptPast(f *regionFault, loan *regionLoan, h regionHolder) (token.Pos, string) {
	if n := loan.place.node - len(p.form.Vars); n >= 0 {
		if h.node >= p.temporary(len(p.form.Temps)) {
			of := p.placeText(loan.place)
			fix := ": keep " + of + " in a variable first, and print from it"
			if IsFormatArgs(p.form.Temps[n].Type) { // an Args lives in its statement, in no variable
				fix = ": format it into a string first, with fmt.Sprintf, and print the string"
			}

			return exprPos(loan.expr, loan.pos), "a deferred call reads what it prints when it runs, after the defer statement drops " + of + fix
		}

		if !p.form.Temps[n].Bound {
			p.detail = p.checker.temporaryDetail(p.form.Temps[n].Expr, p.takenAt(f, h), p.holderOrThis(h)+" keeps", p.droppedWhere(n), false)
			return p.takenAt(f, h), "cannot keep a borrow of a temporary: " + p.placeText(loan.place) + " is dropped " + p.droppedWhere(n)
		}
	}

	name, in := p.placeText(regionPlace{node: loan.place.node}), p.holderText(h)
	if in != "" {
		in = " in " + in
	}

	advice := "declare " + name + " where it lives as long as what borrows it"
	if loan.place.node >= len(p.form.Vars) { // a value that no variable holds
		advice = "keep " + name + " in a variable that lives as long as what borrows it"
	}

	p.detail = &scanner.Detail{
		Head: name + " is dropped before " + p.keeperText(h), Label: "borrowed here",
		Marks:  []scanner.Mark{p.checker.markOf(f.pos, name+" is dropped here")},
		Advice: advice,
	}
	taken := p.takenAt(f, h)
	return taken, "cannot keep a borrow of " + name + in + ": " + name + " is dropped" + dropWhere(f.access.why) + p.checker.lineCol(f.pos) + p.useText(h, taken)
}

// keeperText returns the end of the sentence "s is dropped before ...":
// the variable that holds the loan of h, or "its borrow is last used" when
// no name does.
func (p *regionPass) keeperText(h regionHolder) string {
	if name := p.holderText(h); name != "" {
		return name + ", which borrows it"
	}

	return "its borrow is last used"
}

// holderOrThis returns the name of what holds the loan of h, or "this"
// when it has none, to begin a sentence.
func (p *regionPass) holderOrThis(h regionHolder) string {
	if name := p.holderText(h); name != "" {
		return name
	}

	return "this"
}

// heldAt is the region of the loan's own variable that holds it, or the
// variable's first when none does.
func (p *regionPass) heldAt(loan *regionLoan) region {
	reach := bitset(p.reachedFrom(loan.region))
	regions := p.nodes[loan.place.node].regions
	for _, g := range regions {
		if reach.has(int(g)) {
			return g
		}
	}

	if len(regions) == 0 {
		return loan.region
	}

	return regions[0]
}

// takenAt is where the holder took the loan of the fault f: the
// statement that gave it to a variable, or where the borrow was made.
func (p *regionPass) takenAt(f *regionFault, h regionHolder) token.Pos {
	loan := &p.loans[f.loan]
	if h.node < 0 || h.node >= len(p.form.Vars) {
		return loan.pos
	}

	given := loan.step // where the holder was last given a value whole, which let go of what it held
	for step := given; step < f.step; step++ {
		if s := &p.steps[step]; slices.Contains(p.regionsIn[s.defines.from:s.defines.to], h.holds) {
			given = step
		}
	}

	return p.steps[p.firstHeld(loan, h.holds, given)].at
}

// firstHeld is the first step, from the step from on, after which the
// region to holds the loan: the relations made so far lead to it from
// the loan's region.
func (p *regionPass) firstHeld(loan *regionLoan, to region, from int) int {
	for i := range p.flows {
		step := p.flows[i].step
		if step < from || i+1 < len(p.flows) && p.flows[i+1].step == step {
			continue // told of at the step's last relation
		}

		held := []region{loan.region}
		for k := 0; k < len(held); k++ {
			if held[k] == to {
				return step
			}

			for _, o := range p.out[held[k]] {
				if f := p.flows[o]; f.step <= step && !slices.Contains(held, f.to) {
					held = append(held, f.to)
				}
			}
		}
	}

	return loan.step
}

// droppedWhere says where the n-th temporary is dropped, for a message.
func (p *regionPass) droppedWhere(n int) string {
	switch {
	case p.form.Temps[n].Slot:
		return "when the function returns"
	case p.form.Temps[n].Bound:
		return "when its statement ends" // a name bound from it keeps it past the expression
	}

	return "when the statement ends"
}

// leaves words a loan of the body's own that reaches a value of the
// caller's, of region to: returned, or stored where the function cannot
// keep it alive.
func (p *regionPass) leaves(loan *regionLoan, to region) (token.Pos, string) {
	step := p.crossing(loan.region, to)
	pos, name := p.steps[step].at, p.placeText(loan.place)
	i := p.namedBy(to)
	temporary := loan.place.node >= len(p.form.Vars)
	switch {
	case (i < 0 || p.steps[step].returns) && temporary:
		p.detail = p.checker.temporaryDetail(p.form.Temps[loan.place.node-len(p.form.Vars)].Expr, pos, "this returns", p.droppedWhere(loan.place.node-len(p.form.Vars)), true)
		return pos, "cannot return a borrow of a temporary: " + name + " is dropped " + p.droppedWhere(loan.place.node-len(p.form.Vars))
	case i < 0 || p.steps[step].returns:
		p.detail = p.checker.localReturnDetail(p.form.Vars[loan.place.node], pos)
		if v := p.form.Vars[loan.place.node]; p.isParam(v) && !pathReaches(loan.place.path) && mayReturn(p.sig, v) == sourceUnmarked {
			return pos, "cannot return a borrow of local " + v.name // of the value itself, which dies at return, whatever is marked
		}

		return pos, p.returnsText(p.form.Vars[loan.place.node], loan.place)
	case p.captured(p.form.Vars[i]):
		return pos, storedOutside(p.form.Vars[i])
	case temporary && p.form.Temps[loan.place.node-len(p.form.Vars)].Slot:
		return pos, "cannot store a borrow of " + name + " in " + p.form.Vars[i].name + ": " + name + " is a mut view, whose header lives in this function, and " + p.form.Vars[i].name + " is the caller's; keep an index instead"
	case temporary:
		return pos, "cannot keep a borrow of a temporary: " + name + " is dropped " + p.droppedWhere(loan.place.node-len(p.form.Vars))
	}

	return pos, "cannot store a borrow of " + name + " in " + p.form.Vars[i].name + ": " + p.form.Vars[i].name + " is the caller's, and " + name + " is dropped when the function returns"
}

// asStored returns the relation from from to to, of two of the caller's
// variables, as the one a message tells of. A store relates what is
// behind a mut borrow both ways, so the same statement may relate the two
// variables the other way round as well: the value stored is the one
// whose own borrow goes into the other.
func (p *regionPass) asStored(from, to region) (region, region) {
	source, target := p.namedBy(from), p.namedBy(to)
	if source < 0 || target < 0 || source == target {
		return from, to
	}

	into := func(g region, v int) (region, bool) { // the first region of v that holds what g does
		reach := p.spread(g, true)
		for i, u := range p.universal {
			if p.named[i] == v && reach.has(int(u)) {
				return u, true
			}
		}

		return 0, false
	}
	own := func(v int) region { return p.universal[slices.Index(p.named, v)] }
	if _, stored := into(own(source), target); stored {
		return from, to
	}

	if held, stored := into(own(target), source); stored {
		return own(target), held
	}

	return from, to
}

// givenAway words a relation from one region of the caller's to another.
func (p *regionPass) givenAway(from, to region) (token.Pos, string) {
	from, to = p.asStored(from, to)
	step := p.crossing(from, to)
	pos := p.steps[step].at
	source, target := p.namedBy(from), p.namedBy(to)
	switch {
	case source < 0:
		return pos, ""
	case target < 0:
		return pos, p.returnsText(p.form.Vars[source], p.lentThrough(from, to, source))
	case p.captured(p.form.Vars[target]):
		return pos, storedOutside(p.form.Vars[target])
	case source == target:
		name := p.form.Vars[source].name
		if at := p.placeText(p.lentThrough(from, to, source)); at != name {
			return pos, "cannot store a borrow of " + at + " in " + name + ": " + name + " is the caller's, which may change or free " + at + " while the borrow is kept; keep an index, or keep the borrow in a value of its own beside " + name
		}

		return pos, "cannot store what " + name + " borrows in another part of it: " + name + " is the caller's, and a signature cannot say that the one outlives the other"
	}

	return pos, p.storedInCallers(p.form.Vars[source], p.form.Vars[target])
}

// storedInCallers words a borrow of what, of the caller's, stored in
// another value of the caller's, which the signature says where what is
// marked keep and in takes a borrow.
func (p *regionPass) storedInCallers(what, in *Var) string {
	refused := "cannot store a borrow of " + what.name + " in " + in.name + ": " + in.name + " is the caller's, "
	unmarked := p.isParam(what) && holdsBorrow(what.typ) && !what.lent() && !what.keep()
	if unmarked && (isSignature(in.typ) || takesBorrow(in.typ, p.sig.relays())) {
		p.detail = p.checker.unkeptDetail(what, p.checker.functionNamed(what)+" keeps "+what.name+" after it returns, and its signature does not say so", "kept here")
	}

	if unmarked && isSignature(in.typ) { // what a function the body is given stores it in, of a type parameter's type, which the function's names first
		return "cannot keep a borrow of " + what.name + " after the call: the signature does not say that it is kept: write keep " + what.name
	}

	if unmarked && takesBorrow(in.typ, p.sig.relays()) {
		return refused + "and the signature does not say that it may hold " + what.name + ": write keep " + what.name
	}

	return refused + "and a signature cannot say that it borrows " + what.name
}

func storedOutside(v *Var) string {
	return "cannot store a borrow in " + v.name + " from inside a closure: " + v.name + " is declared outside it, and what the closure borrows ends with each call; store in the function that owns the variable, or return what is to be stored from the closure"
}

// returnsText says why a borrow of v, lent at place, is not returned.
func (p *regionPass) returnsText(v *Var, place regionPlace) string {
	c := p.checker
	switch {
	case v.global:
		return "cannot return a borrow of " + v.name + ": a returned borrow is tied to the receiver or a borrowed parameter"
	case v.lent():
		return lentReturn(v)
	case p.captured(v):
		return "cannot return a borrow of " + v.name + " from a closure: " + v.name + " is captured, and a closure's returned borrow is tied to its parameters"
	case !p.isParam(v):
		return "cannot return a borrow of local " + v.name
	case c.word != nil && c.word.sig == p.sig:
		return p.breaksWord(v, place)
	}

	switch mayReturn(p.sig, v) {
	case sourceMay:
		if p.form.closure != token.NoPos {
			return "cannot return a borrow of " + v.name + ": a closure's returned borrow is tied to its first borrowed parameter, or to those marked keep: write keep " + v.name
		}

		return "" // the signature has two such parameters, which is refused where it is written
	case sourceLent:
		return lentReturn(v)
	case sourceUnmarked:
		p.detail = p.checker.unkeptDetail(v, "the result borrows "+v.name+", and the signature does not say so", "returned here")
		if p.sig.recv != nil && isBorrow(p.sig.recv.typ) {
			return "cannot return a borrow of " + v.name + ": a method's returned borrow is tied to its receiver, or to what is marked keep: write keep " + v.name
		}

		return "cannot return a borrow of " + v.name + ": the returned borrow is tied to what is marked keep: write keep " + v.name
	}

	return "cannot return a borrow of local " + v.name
}

// breaksWord says how a returned borrow of v breaks the word the body
// keeps of its trait's declaration.
func (p *regionPass) breaksWord(v *Var, place regionPlace) string {
	w := p.checker.word
	if v != p.sig.recv {
		if i := slices.Index(p.sig.params, v); i >= 0 && i < len(w.param) && !w.param[i] {
			return "cannot return a borrow of " + v.name + ": " + w.what + " declares " + v.name + " with neither Self nor a type parameter of the trait, and returns only what such parameters borrow; return a value that borrows nothing of " + v.name + ", as one that holds a clone"
		}
	}

	at := p.placeText(place)
	if through := p.mutOnTheWay(place); through != "" {
		return "cannot return a borrow through " + through + ": it is a mut borrow, and " + w.what + " returns only what is reached through ref borrows, since the next call could change or free it; hold a ref borrow where " + through + " holds a mut one"
	}

	if at == v.name {
		if strings.Contains(place.path, "*") {
			at = "what " + v.name + " points at"
		} else {
			return "cannot return " + v.name + ": it is the borrow " + w.what + " is given, and it returns only what its receiver and parameters borrow"
		}
	}

	return "cannot return a borrow of " + at + ": " + v.name + " owns it, and " + w.what + " returns only what " + v.name + " borrows; keep the value outside " + v.name + ", and hold a ref borrow of it in " + v.name
}

// mutOnTheWay names the mut borrow in a field the place is reached
// through, behind the borrow its variable is, or "".
func (p *regionPass) mutOnTheWay(place regionPlace) string {
	if place.node >= len(p.form.Vars) {
		return ""
	}

	path := strings.TrimPrefix(strings.TrimPrefix(place.path, "*"), ".")
	at := regionPlace{place.node, ""}
	if path != place.path {
		at.path = "*"
	}

	for part := range strings.SplitSeq(path, ".") {
		if part == "*" && at.path != "" {
			if r := p.place(Operand{Var: at.node, Path: at.path}); r.known && isMut(r.typ.typ) {
				return p.placeText(at)
			}
		}

		at.path = joinPath(at.path, part)
	}

	return ""
}

// Finding what a message names.

// namedBy is the index of the variable the caller's region g is of, or
// -1 for the result's.
func (p *regionPass) namedBy(g region) int {
	if i := slices.Index(p.universal, g); i >= 0 {
		return p.named[i]
	}

	return -1
}

// isReturn reports whether the step takes what the function returns.
func (p *regionPass) isReturn(step int) bool { return p.steps[step].returns }

// crossing is the last step that makes a relation on a way from the
// region from to the region to: the statement that gives the value away.
func (p *regionPass) crossing(from, to region) int {
	reach := slices.Clone(p.reachedFrom(from))
	leads := func(g region) bool { return g == to || bitset(p.reachedFrom(g)).has(int(to)) }
	for i := len(p.flows) - 1; i >= 0; i-- {
		if f := p.flows[i]; bitset(reach).has(int(f.from)) && leads(f.to) {
			return f.step
		}
	}

	return 0
}

// lentThrough is the place whose loan carries the region from of the
// variable v to the region to, the variable itself when none does.
func (p *regionPass) lentThrough(from, to region, v int) regionPlace {
	whole := regionPlace{node: v}
	reach := slices.Clone(p.reachedFrom(from))
	for i := len(p.loans) - 1; i >= 0; i-- {
		loan := &p.loans[i]
		if loan.place.node == v && bitset(reach).has(int(loan.region)) && bitset(p.reachedFrom(loan.region)).has(int(to)) {
			return loan.place
		}
	}

	return whole
}

// holderOf finds who holds the loan of the fault f where its access is
// made: what is used next of what holds it, or else the caller.
func (p *regionPass) holderOf(f *regionFault) regionHolder {
	none := regionHolder{node: -1, step: -1, owner: -1}
	loan := &p.loans[f.loan]
	holds := slices.Clone(p.reachedFrom(loan.region))
	live := p.startOf(f.step)
	for i := range holds {
		holds[i] &= live[i]
	}

	for t := range p.form.Temps {
		if n := p.temporary(t); p.form.Temps[t].Loop && slices.ContainsFunc(p.nodes[n].regions, func(g region) bool { return bitset(holds).has(int(g)) }) {
			return regionHolder{node: n, step: -1, owner: -1} // the loop, which gave what it holds to its variable
		}
	}

	if step, g, again := p.nextUse(f.step, holds); step >= 0 {
		if node := p.nodeOf(g); node >= 0 {
			return regionHolder{node: node, holds: g, step: step, again: again, owner: -1}
		}

		return none
	}

	if u := p.reached(f.loan); u >= 0 {
		return regionHolder{node: -1, step: -1, owner: u}
	}

	return none
}

// reached is the region of the caller's the i-th loan reaches, one it is
// returned in before any other, or -1.
func (p *regionPass) reached(i int) region {
	from, first := p.loans[i].region, region(-1)
	reach := slices.Clone(p.reachedFrom(from))
	for _, u := range p.universal {
		if !bitset(reach).has(int(u)) {
			continue
		}

		if p.steps[p.crossing(from, u)].returns {
			return u
		}

		if first < 0 {
			first = u
		}
	}

	return first
}

// nextUse finds the first step, on some way from the step from, that
// uses a region of the set, which region, and whether the way there came
// back round a loop the step is in.
func (p *regionPass) nextUse(from int, set []uint64) (int, region, bool) {
	seen := make([]bool, len(p.steps))
	queue := []pathPoint{{from, -1}}
	for len(queue) > 0 {
		at := queue[0]
		queue = queue[1:]
		s := &p.steps[at.step]
		if at.step != from || at.loop >= 0 || p.usesItself(from, set) {
			for _, g := range p.regionsIn[s.uses.from:s.uses.to] {
				if bitset(set).has(int(g)) {
					return at.step, g, p.inLoop(at.loop, p.blockOf(at.step))
				}
			}
		}

		block := p.endOf[at.step] - 1
		if block < 0 {
			queue = append(queue, pathPoint{at.step + 1, at.loop})
			continue
		}

		for _, next := range p.form.Blocks[block].Succs {
			first := p.blocks[next].steps.from
			if seen[first] {
				continue
			}

			seen[first] = true
			loop := at.loop
			if p.form.Blocks[next].Head && first <= p.blocks[block].steps.from {
				loop = next
			}

			queue = append(queue, pathPoint{first, loop})
		}
	}

	return -1, 0, false
}

// usesItself reports whether the step uses a region of the set in the
// middle of what it does, as a call uses what it was given.
func (p *regionPass) usesItself(step int, set []uint64) bool {
	s := &p.steps[step]
	return slices.ContainsFunc(p.regionsIn[s.uses.from:s.uses.to], func(g region) bool { return bitset(set).has(int(g)) })
}

// inLoop reports whether the block is in the loop whose head is given.
func (p *regionPass) inLoop(head, block int) bool {
	if head < 0 {
		return false
	}

	for b := block; b >= 0; b = p.form.Blocks[b].Loop {
		if b == head {
			return true
		}

	}

	return false
}

// nodeOf is the node the region g is of: a variable, a temporary or a
// deferred call.
func (p *regionPass) nodeOf(g region) int {
	for i := range p.nodes {
		if slices.Contains(p.nodes[i].regions, g) {
			return i
		}
	}

	return -1
}

// dropWhere says where a drop is, for a message.
func dropWhere(why dropWhy) string {
	// dropExit reads as the end of a block, which it is.
	switch why {
	case dropPass:
		return " at the end of the loop's pass at "
	case dropLeave:
		return " where its block is left at "
	case dropStatement:
		return " at the end of the statement that begins at "
	case dropCondition:
		return " after the condition that begins at "
	}

	return " at the end of its block at "
}
