// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"
	"strings"
	"sync"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// regionPasses keeps the memory of the pass over regions for reuse
// across bodies and checkers.
var regionPasses = sync.Pool{New: func() any {
	p := &regionPass{heads: map[int][]int{}, lentLater: map[ast.Expr]bool{}}
	p.relates, p.knows = p.flow, p.know
	return p
}}

// A regionPass checks the borrows of one body by the regions of its
// types. It gives every variable and temporary of the form its type with
// regions, records what each instruction reads, gives a value and
// relates, and solves the body (regionsolve.go). What an instruction
// relates is what its typing says: a value given where a type is wanted
// is one call of relate, whatever gives it.
type regionPass struct {
	checker *Checker
	form    *Form
	sig     *Signature
	moves   *formBorrows // answers which temporaries are data of the program

	nodes     []regioned            // the variables, then the temporaries, then what the deferred calls hold
	count     region                // the regions numbered so far
	numbers   []region              // every region by its number, which the types' lists are runs of
	arguments []regioned            // the types of the arguments of the call being recorded
	wanted    []regioned            // ... and of its parameters
	throughs  []throughBorrow       // the borrows each place found is reached through, in runs
	views     []operandView         // the operands read where they lie
	outcome   resultRegions         // what resultOf writes a result's regions by
	relates   func(from, to region) // flow, for each value related
	knows     func(from, to region) // know
	lent      []int                 // per temporary, the loan its borrow made, or -1

	blocks    []regionBlock
	block     int // the one being recorded
	steps     []regionStep
	accesses  []regionAccess
	regionsIn []region // what the steps' spans of regions are runs of
	flows     []regionFlow
	loans     []regionLoan
	endOf     []int // per step, the block it ends and 1, or 0
	loops     bool  // an edge goes to a block control reaches first from elsewhere

	universal []region // the regions of the caller's values, live through the body
	always    bitset   // ... as a set, once every region is numbered
	known     []regionFlow
	named     []int      // per universal region, the node it is of, the result's being none
	params    []regioned // what the receiver and each parameter is given, with the caller's regions
	result    regioned
	deferred  []int
	heads     map[int][]int     // per loop head, the borrows its loop holds for every pass
	lentLater map[ast.Expr]bool // the places a borrow is made of, by the expression that names each

	faults     []regionFault
	closures   []closureUse // the closures put where one that borrows may not go
	keeps      []keepCall   // ... and those given to a callee that may keep them
	defersSeen []*Instr
	denied     ast.Expr // what a mut borrow refused through a ref is of

	words                 int
	liveStart, liveMiddle []uint64
	out                   [][]int // per region, the relations from it
	reach                 []uint64
	work                  []region
	points                []int
	precision             int // the work the path-sensitive rules did for the body
	visited               []int
	round                 int
}

// A regionBlock is the steps of one block of the form.
type regionBlock struct{ steps span }

// A throughBorrow is a borrow a place is reached through.
type throughBorrow struct {
	region region
	mut    bool
}

// An operandView is a place an operator or a builtin reads where it
// lies, a string or a slice and not a copy of it: lent from where the
// operand is evaluated until the operator runs, so that no operand after
// it changes what it views.
type operandView struct {
	place  Operand
	expr   ast.Expr
	region region
}

// A reachedPlace is a place with the type of what is there and the
// borrows on the way to it, the outermost first.
type reachedPlace struct {
	place   regionPlace
	typ     regioned
	through []throughBorrow
	known   bool // the type there is known
}

// checkRegions runs the pass over the form f of a body of signature sig
// and returns what the rules refuse.
func (c *Checker) checkRegions(f *Form, sig *Signature, moves *formBorrows) *regionPass {
	p := c.regionPass
	if p == nil {
		p = regionPasses.Get().(*regionPass)
		c.regionPass = p
	}

	p.reset(c, f, sig, moves)
	p.number()
	place := slices.Grow(p.work[:0], len(f.Blocks))[:len(f.Blocks)]
	p.work = place
	for i, b := range f.order {
		place[b] = region(i)
	}

	for _, b := range f.order {
		for _, next := range f.Blocks[b].Succs {
			p.loops = p.loops || place[next] <= place[b]
		}

		for i := f.Blocks[b].From; i < f.Blocks[b].To; i++ {
			in := &f.Instrs[i]
			if in.Op == OpBorrow && in.Expr != nil {
				p.lentLater[in.Expr] = true
			}

			if in.Op == OpBorrow && f.Temps[in.To.Temp].Loop {
				for _, next := range f.Blocks[b].Succs {
					if f.Blocks[next].Head {
						p.heads[next] = append(p.heads[next], p.temporary(in.To.Temp))
					}
				}
			}
		}
	}

	for _, b := range f.order {
		blk := &f.Blocks[b]
		p.block = b
		p.blocks[b].steps.from = len(p.steps)
		p.begin(blk.Pos)
		if b == 0 {
			p.enter()
		}

		for _, n := range p.heads[b] {
			p.use(n)
		}

		for i := blk.From; i < blk.To; i++ {
			p.instruction(i)
		}

		p.endStep()
		p.blocks[b].steps.to = len(p.steps)
		p.endOf[len(p.steps)-1] = b + 1
	}

	p.words = int(p.count+63) / 64
	p.always = growZero(p.always, p.words)
	for _, g := range p.universal {
		p.always.set(int(g))
	}

	p.solve()
	p.decideClosures()
	return p
}

// reset empties the pass for the next body, keeping its memory.
func (p *regionPass) reset(c *Checker, f *Form, sig *Signature, moves *formBorrows) {
	p.checker, p.form, p.sig, p.moves = c, f, sig, moves
	p.nodes, p.lent, p.count = p.nodes[:0], p.lent[:0], 0
	p.steps, p.accesses, p.regionsIn = p.steps[:0], p.accesses[:0], p.regionsIn[:0]
	p.flows, p.loans, p.endOf, p.loops = p.flows[:0], p.loans[:0], p.endOf[:0], false
	p.universal, p.known, p.named = p.universal[:0], p.known[:0], p.named[:0]
	p.params, p.result, p.deferred = p.params[:0], regioned{}, p.deferred[:0]
	p.faults, p.precision = p.faults[:0], 0
	p.closures, p.keeps, p.defersSeen, p.denied = p.closures[:0], p.keeps[:0], p.defersSeen[:0], nil
	p.blocks = slices.Grow(p.blocks[:0], len(f.Blocks))[:len(f.Blocks)]
	clear(p.blocks)
	p.throughs, p.views = p.throughs[:0], p.views[:0]
	clear(p.heads)
	clear(p.lentLater)
}

// release lets go of everything of the package the pass checked, for
// its memory to be kept for another.
func (p *regionPass) release() {
	p.reset(nil, &Form{}, nil, nil)
	clear(p.nodes[:cap(p.nodes)])
	clear(p.accesses[:cap(p.accesses)])
	clear(p.loans[:cap(p.loans)])
	clear(p.params[:cap(p.params)])
	clear(p.faults[:cap(p.faults)])
	clear(p.closures[:cap(p.closures)])
	clear(p.keeps[:cap(p.keeps)])
	clear(p.defersSeen[:cap(p.defersSeen)])
	clear(p.arguments[:cap(p.arguments)])
	clear(p.wanted[:cap(p.wanted)])
	clear(p.outcome.sources[:cap(p.outcome.sources)])
}

// numbered returns n new regions.
func (p *regionPass) numbered(n int) []region {
	from := int(p.count)
	p.count += region(n)
	for len(p.numbers) < int(p.count) {
		p.numbers = append(p.numbers, region(len(p.numbers)))
	}

	return p.numbers[from:p.count:p.count] // no room left: what is appended to it is a copy
}

// fresh numbers a new region.
func (p *regionPass) fresh() region {
	p.count++
	return p.count - 1
}

// withRegions gives a type regions of its own, the type parameters env
// knows keeping theirs.
func (p *regionPass) withRegions(t Type, env *regionEnv) regioned {
	n := regionCount(t)
	if _, closure := t.(*Signature); closure {
		n = 1 // what the closure captures
	}

	if n == 0 {
		return regioned{t, nil, env}
	}

	return regioned{t, p.numbered(n), env}
}

// asParameter is the type of a parameter with regions of its own. A
// tuple's borrows have two, as a declared type's do, its hold and its
// data: a signature names none, so a body may put one element's borrow
// where another's may be written, and a call ties them.
func (p *regionPass) asParameter(t Type, env *regionEnv) regioned {
	if _, ok := t.(*Tuple); !ok || regionCount(t) == 0 {
		return p.withRegions(t, env)
	}

	hold, data := p.fresh(), p.fresh()
	return regioned{t, fillRegions(t, hold, data, nil), env}
}

// number gives the form's variables and temporaries their regions. What
// a parameter is given, and what a variable a closure captures holds,
// are the caller's: their regions are live through the body, and known
// to outlive one another only as the type says. A parameter is a
// variable of the body like any other, given its value where the body
// begins.
func (p *regionPass) number() {
	f := p.form
	for i, v := range f.Vars {
		r := p.withRegions(v.typ, nil)
		p.nodes = append(p.nodes, r)
		if p.captured(v) && !isSignature(v.typ) {
			p.callers(r, i)
		}
	}

	for i := range f.Temps {
		p.nodes = append(p.nodes, p.withRegions(onceBorrowed(f.Temps[i].Type), nil))
	}

	for range f.Temps {
		p.lent = append(p.lent, -1)
	}

	if p.sig != nil {
		if p.sig.recv != nil {
			p.params = append(p.params, p.asParameter(p.sig.recv.typ, nil))
			p.callers(p.params[0], p.indexOf(p.sig.recv))
		}

		for _, v := range p.sig.params {
			given := p.asParameter(v.typ, nil)
			p.params = append(p.params, given)
			if !isSignature(v.typ) { // whether a closure may be kept is decided apart (keep.go)
				p.callers(given, p.indexOf(v))
			}
		}

		before := p.count
		p.result = p.resultOf(p.sig, p.params, p.sig.recv != nil, nil, p.bodyWord(), p.knows)
		for g := before; g < p.count; g++ {
			p.universal, p.named = append(p.universal, g), append(p.named, -1)
		}
	}
}

// bodyWord is the word the body keeps of its trait's declaration, or
// nil.
func (p *regionPass) bodyWord() []bool {
	if w := p.checker.word; w != nil && w.sig == p.sig {
		return w.param
	}

	return nil
}

func (p *regionPass) know(from, to region) {
	p.known = append(p.known, regionFlow{from: from, to: to})
}

// onceBorrowed is the type of a borrow of a borrow as one borrow of its
// target, mut when both are: what a borrow variable lent again gives.
func onceBorrowed(t Type) Type {
	for {
		outer, ok := t.(*Ref)
		if !ok {
			return t
		}

		inner, ok := outer.elem.(*Ref)
		if !ok {
			return t
		}

		t = &Ref{inner.elem, outer.mut && inner.mut}
	}
}

func (p *regionPass) isParam(v *Var) bool {
	return p.sig != nil && (p.sig.recv == v || slices.Contains(p.sig.params, v))
}

func (p *regionPass) captured(v *Var) bool {
	return p.form.closure != token.NoPos && capturedBy(v, p.form.closure) && !p.isParam(v)
}

// indexOf is the index of the parameter v among the form's variables,
// which declares every one first.
func (p *regionPass) indexOf(v *Var) int { return slices.Index(p.form.Vars, v) }

// callers records that the regions of r, which the variable at index i
// is given, are the caller's.
func (p *regionPass) callers(r regioned, i int) {
	for _, g := range r.regions {
		if !slices.Contains(p.universal, g) {
			p.universal, p.named = append(p.universal, g), append(p.named, i)
		}
	}

	r.outlives(p.knows)
}

// enter gives each parameter its value, in the body's first step.
func (p *regionPass) enter() {
	given := p.params
	if p.sig == nil {
		return
	}

	if p.sig.recv != nil {
		p.give(given[0], p.nodes[p.indexOf(p.sig.recv)])
		given = given[1:]
	}

	for i, v := range p.sig.params {
		p.give(given[i], p.nodes[p.indexOf(v)])
	}
}

func (p *regionPass) temporary(t int) int { return len(p.form.Vars) + t }

// Recording.

// begin begins a step at pos.
func (p *regionPass) begin(pos token.Pos) {
	if len(p.steps) > 0 && p.steps[len(p.steps)-1].accesses.to < 0 {
		p.endStep()
	}

	p.steps = append(p.steps, regionStep{
		accesses: span{len(p.accesses), -1},
		uses:     span{len(p.regionsIn), -1},
		defines:  span{-1, -1},
		pos:      pos,
	})
	p.endOf = append(p.endOf, 0)
}

// endStep ends the step being recorded. A step's uses are recorded
// before what it defines.
func (p *regionPass) endStep() {
	s := &p.steps[len(p.steps)-1]
	if s.accesses.to >= 0 {
		return
	}

	s.accesses.to = len(p.accesses)
	if s.defines.from < 0 {
		s.uses.to = len(p.regionsIn)
		s.defines = span{s.uses.to, s.uses.to}
	} else {
		s.defines.to = len(p.regionsIn)
	}
}

func (p *regionPass) step() int { return len(p.steps) - 1 }

// use records that the node n is read, all it holds with it.
func (p *regionPass) use(n int) { p.regionsIn = append(p.regionsIn, p.nodes[n].regions...) }

// define records that the step gives the regions a new value: what they
// held before is nothing anyone may read again.
func (p *regionPass) define(regions []region) {
	s := &p.steps[p.step()]
	if s.defines.from < 0 {
		s.uses.to = len(p.regionsIn)
		s.defines.from = len(p.regionsIn)
	}

	p.regionsIn = append(p.regionsIn, regions...)
}

func (p *regionPass) access(place regionPlace, kind accessKind, e ast.Expr, pos token.Pos) {
	if p.changesShared(place, kind, pos) {
		return
	}

	p.accesses = append(p.accesses, regionAccess{place, kind, e, pos})
}

func (p *regionPass) flow(from, to region) {
	if from != to {
		p.flows = append(p.flows, regionFlow{from, to, p.step()})
	}
}

// give relates a value of type from given where to is wanted, with what
// the shape of the type given to says.
func (p *regionPass) give(from, to regioned) {
	relate(from, to, p.relates)
	to.outlives(p.relates)
}

// Places.

// place follows an operand to the place it names, its type, and the
// borrows on the way: a step through a borrow the operand leaves out,
// r.f with r a borrow, is written, so that two names of one place are
// one path.
func (p *regionPass) place(o Operand) reachedPlace {
	n := o.Var
	if o.IsTemp() {
		n = p.temporary(o.Temp)
	}

	r := reachedPlace{place: regionPlace{node: n}, typ: p.nodes[n].resolved(), known: p.nodes[n].typ != nil}
	first := len(p.throughs)
	var b strings.Builder
	add := func(part string) {
		if b.Len() > 0 {
			b.WriteByte('.')
		}

		b.WriteString(part)
	}
	behind := func() { // through the borrow or the pointer what is there is
		if to, lasts, mut, ok := r.typ.target(); ok {
			p.throughs = append(p.throughs, throughBorrow{lasts, mut})
			r.typ = to.resolved()
			add("*")
		} else if ptr, ok := r.typ.typ.(*Pointer); ok {
			r.typ = regioned{ptr.elem, nil, r.typ.env}.resolved()
			add("^")
		}
	}
	for path := o.Path; path != ""; {
		part, rest, _ := strings.Cut(path, ".")
		path = rest
		if part == "*" {
			behind()
			continue
		}

		for range 2 {
			if t := r.typ.typ; t != nil && (isBorrow(t) || isPointer(t)) {
				behind()
			}
		}

		if !r.known {
			add(part)
			continue
		}

		next, ok := regioned{}, false
		switch {
		case part == "[]":
			if next, ok = r.typ.element(); !ok {
				next, ok = containerPart(r.typ)
			}
		case part[0] == '?' && part[1] >= '0' && part[1] <= '9': // a tuple's element
			next, ok = r.typ.tupleElement(int(part[1] - '0'))
		case part[0] == '?': // a variant, whose field's index is the next part
			var index string
			index, path, _ = strings.Cut(path, ".")
			next, ok = r.typ.variantPart(part[1:], int(index[1]-'0'))
			part += "." + index
		default:
			if next, ok = r.typ.field(part); !ok { // a field after an option is its value's
				if inner, some := r.typ.variantPart(SomeVariant.name, 0); some {
					next, ok = inner.field(part)
				}
			}
		}

		add(part)
		if ok {
			r.typ = next.resolved()
		} else {
			r.typ, r.known = regioned{}, false
		}
	}

	r.place.path = b.String()
	r.through = p.throughs[first:len(p.throughs):len(p.throughs)]
	return r
}

func isPointer(t Type) bool {
	_, ok := t.(*Pointer)
	return ok
}

// containerPart is the element of a map or a string, which holds no
// borrow.
func containerPart(r regioned) (regioned, bool) {
	switch t := r.typ.Underlying().(type) {
	case *Map:
		return regioned{t.value, nil, r.env}, true
	case *Basic:
		if t.kind == String {
			return regioned{typ: Typ[Uint8]}, true
		}
	}

	return regioned{}, false
}

// tupleElement is the i-th element of a tuple.
func (r regioned) tupleElement(i int) (regioned, bool) {
	r = r.underlying()
	t, ok := r.typ.(*Tuple)
	if !ok || i >= len(t.elems) {
		return regioned{}, false
	}

	skip := 0
	for _, e := range t.elems[:i] {
		skip += regionCount(e)
	}

	return r.part(t.elems[i], skip), true
}

// Borrowing.

// borrow makes a loan of the place r, mut when mut says so, into the
// borrow to. A place reached through borrows is lent again: what it
// gives lasts no longer than they do, back to the first ref, whose
// target nothing on the way may change.
func (p *regionPass) borrow(r reachedPlace, to regioned, mut bool, e ast.Expr, pos token.Pos) int {
	into, lasts, _, ok := to.target()
	if !ok {
		return -1
	}

	g := p.fresh()
	loan := regionLoan{place: r.place, region: g, step: p.step(), mut: mut, expr: e, pos: pos}
	for i := len(r.through) - 1; i >= 0; i-- {
		p.flow(r.through[i].region, g)
		if !r.through[i].mut {
			loan.quiet = true
			break
		}
	}

	if n := r.place.node - len(p.form.Vars); n >= 0 && n < len(p.form.Temps) && !strings.Contains(r.place.path, "*") && p.moves.static(n) {
		loan.quiet = true // data of the program, which no statement drops
	}

	p.flow(g, lasts)
	if r.known {
		relate(r.typ, into, p.relates)
		if mut {
			relate(into, r.typ, p.relates)
		}
	}

	to.outlives(p.relates)
	p.loans = append(p.loans, loan)
	return len(p.loans) - 1
}

// through steps to what the borrow at r points at, when r is one: a
// borrow of a borrow is a borrow of its target.
func (p *regionPass) throughTo(r reachedPlace) reachedPlace {
	for {
		to, lasts, mut, ok := r.typ.target()
		if !ok {
			return r
		}

		r.through = append(slices.Clone(r.through), throughBorrow{lasts, mut})
		r.typ = to.resolved()
		if r.place.path == "" {
			r.place.path = "*"
		} else {
			r.place.path += ".*"
		}
	}
}

// given relates the operand o where a value of type to is wanted: a
// value of its type, or the place lent where a borrow of it is wanted,
// as a pattern binds a part of a value matched through a borrow. A mut
// borrow read out from behind a borrow lasts no longer than that borrow.
func (p *regionPass) given(o Operand, to regioned, e ast.Expr, pos token.Pos) {
	if o.IsTemp() && o.Temp == NoTemp {
		return
	}

	r := p.place(o)
	if !r.known {
		pour(p.nodes[r.place.node], to, p.relates)
		return
	}

	wanted := to.resolved()
	if b, ok := wanted.typ.(*Ref); ok && !isBorrow(r.typ.typ) {
		if o.IsTemp() && o.Path == "" && regionCount(b.elem) == 0 && p.form.Temps[o.Temp].Type == nil {
			return
		}

		kind := accessRead
		if b.mut {
			kind = accessLent
		}

		p.access(r.place, kind, e, pos)
		p.borrow(r, wanted, b.mut, e, pos)
		return
	}

	p.give(r.typ, to)
	for i := len(r.through) - 1; i >= 0; i-- {
		to.everyHeldMut(func(g region) { p.flow(r.through[i].region, g) })
		if !r.through[i].mut {
			break
		}
	}
}

// definedBy returns the regions a value given to the place r gives anew:
// all of its variable's when it is the whole of it, and else those no
// other part of the variable has. None for a place reached through a
// borrow or an element, which the variable holds beside others, nor of a
// variable a deferred call borrows, which reads it when it runs, however
// it was given what it holds by then.
func (p *regionPass) definedBy(o Operand, r reachedPlace) []region {
	if p.viewed(r.place.node) {
		return nil
	}

	whole := p.nodes[r.place.node]
	if r.place.path == "" {
		return whole.regions
	}

	if !r.known || strings.Contains(r.place.path, "*") || strings.Contains(r.place.path, "[]") {
		return nil
	}

	if regionCount(r.typ.typ) == 0 {
		return nil
	}

	other := map[region]bool{}
	p.beside(whole, o.Path, other)
	return slices.DeleteFunc(slices.Clone(whole.regions), func(g region) bool { return other[g] })
}

// viewed reports whether a deferred call borrows the variable.
func (p *regionPass) viewed(node int) bool {
	return slices.ContainsFunc(p.loans, func(loan regionLoan) bool { return loan.atExit && loan.place.node == node })
}

// beside adds to other the regions of every part of r but the one at
// path.
func (p *regionPass) beside(r regioned, path string, other map[region]bool) {
	if path == "" {
		return
	}

	add := func(q regioned) { q.every(func(g region) { other[g] = true }) }
	part, rest, _ := strings.Cut(path, ".")
	r = r.resolved()
	if u := r.underlying(); u.typ != nil {
		switch t := u.typ.(type) {
		case *Struct:
			for _, f := range t.fields {
				q, ok := r.field(f.name)
				if !ok {
					continue
				}

				if f.name == part {
					p.beside(q, rest, other)
				} else {
					add(q)
				}
			}

			return
		case *Tuple:
			for i := range t.elems {
				q, _ := u.tupleElement(i)
				if "?"+string(rune('0'+i)) == part {
					p.beside(q, rest, other)
				} else {
					add(q)
				}
			}

			return
		}
	}

	add(r)
}

// Instructions.

// instruction records the i-th instruction of the form.
func (p *regionPass) instruction(i int) {
	in := &p.form.Instrs[i]
	if in.Op == OpLeave {
		p.leave(in)
		return
	}

	p.begin(in.Pos)
	if p.changesThroughRef(i, in) {
		return
	}

	switch in.Op {
	case OpRead:
		p.read(i, in)
	case OpMove:
		p.move(in)
	case OpBorrow:
		p.lend(in)
	case OpMake:
		p.makes(i, in)
	case OpCall:
		p.calls(i, in)
	case OpStore:
		p.stores(i, in)
	case OpDrop:
		p.drops(in.Place, in.Pos)
	case OpDefer:
		p.defers(i, in)
	case OpReturn:
		p.returns(i, in)
	}
}

func exprPos(e ast.Expr, pos token.Pos) token.Pos {
	if e != nil {
		return e.Pos()
	}

	return pos
}

func (p *regionPass) read(i int, in *Instr) {
	if in.Place.IsTemp() && in.Place.Temp == NoTemp {
		return
	}

	r := p.place(in.Place)
	p.use(r.place.node)
	if in.Capture && in.Place.Path == "" && !IsCopy(p.nodes[r.place.node].typ) {
		return // the borrow that follows is the access
	}

	if p.lentLater[in.Expr] && !in.Mut {
		return // what a call lends once its arguments are evaluated: the borrow is the access
	}

	kind := accessRead
	if in.Mut {
		kind = accessLent // an arm's bindings reach the place mut
	}

	p.access(r.place, kind, in.Expr, exprPos(in.Expr, in.Pos))
	p.unview(in.Place)
	if kind == accessRead && r.known && !IsCopy(r.typ.typ) && !p.takenNext(i, in.Place) {
		g := p.numbered(1)
		p.views = append(p.views, operandView{in.Place, in.Expr, g[0]})
		p.loans = append(p.loans, regionLoan{place: r.place, region: g[0], step: p.step(), expr: in.Expr, pos: in.Pos})
		p.define(g)
	}
}

// unview forgets the view of the place o made where it was read before:
// what takes the place from here takes what it is now.
func (p *regionPass) unview(o Operand) {
	p.views = slices.DeleteFunc(p.views, func(v operandView) bool { return v.place == o })
}

// takenNext reports whether the instruction after the i-th takes the
// place o: nothing comes between the two.
func (p *regionPass) takenNext(i int, o Operand) bool {
	return i+1 < len(p.form.Instrs) && slices.Contains(p.form.Instrs[i+1].Args, o)
}

func (p *regionPass) move(in *Instr) {
	if in.Place.IsTemp() && in.Place.Temp == NoTemp {
		return
	}

	r := p.place(in.Place)
	p.use(r.place.node)
	p.access(r.place, accessMove, in.Expr, exprPos(in.Expr, in.Pos))
	p.unview(in.Place)
}

func (p *regionPass) lend(in *Instr) {
	r := p.place(in.Place)
	p.use(r.place.node)
	to := p.nodes[p.temporary(in.To.Temp)]
	kind := accessRead
	if in.Mut {
		kind = accessLent
	}

	if in.Capture { // the closure reaches the variable itself when it runs
		p.access(r.place, kind, in.Expr, exprPos(in.Expr, in.Pos))
		if len(to.regions) > 0 {
			g := p.fresh()
			p.loans = append(p.loans, regionLoan{place: r.place, region: g, step: p.step(), mut: in.Mut, expr: in.Expr, pos: in.Pos})
			p.lent[in.To.Temp] = len(p.loans) - 1
			p.flow(g, to.regions[0])
			p.nodes[r.place.node].every(func(h region) { p.flow(h, to.regions[0]) })
		}

		p.define(to.regions)
		return
	}

	r = p.throughTo(r)
	p.access(r.place, kind, in.Expr, exprPos(in.Expr, in.Pos))
	p.lent[in.To.Temp] = p.borrow(r, to, in.Mut, in.Expr, in.Pos)
	p.define(to.regions)
}

// stores records a value given to a place: the place is written, what it
// held is let go of where no other part holds it, and the value is
// related to the place's type.
func (p *regionPass) stores(i int, in *Instr) {
	if in.Place.IsTemp() && in.Place.Temp == NoTemp {
		return
	}

	to := p.place(in.Place)
	p.storesClosure(in, to)
	item, ranged := p.ranged(in.To)
	if ranged {
		p.use(p.place(item).place.node) // an item is lent out of what the loop walks
	} else if in.To.IsValue() || !in.To.IsTemp() {
		p.useOperand(in.To)
	}

	if len(to.through) > 0 || strings.Contains(to.place.path, "[]") {
		p.use(to.place.node) // reached through what the variable holds
	}

	if !in.Decl {
		if to.known && dropRuns(to.typ.typ) {
			to.typ.every(func(g region) { p.regionsIn = append(p.regionsIn, g) }) // the old value's Drop reads what it borrows
		}

		p.access(to.place, accessWrite, in.Expr, exprPos(in.Expr, in.Pos))
	}

	p.keepRead(i, in.To)
	if ranged {
		p.passItem(item, in, to)
	} else if to.known {
		p.given(in.To, to.typ, in.Expr, in.Pos)
	}

	p.define(p.definedBy(in.Place, to))
	s := &p.steps[p.step()]
	s.killed, s.kills = to.place, !strings.Contains(to.place.path, "[]")
}

func (p *regionPass) useOperand(o Operand) {
	if o.IsTemp() && o.Temp == NoTemp {
		return
	}

	r := p.place(o)
	copied := r.known && o.Path != "" && IsCopy(r.typ.typ)
	if o.IsTemp() && !copied || strings.Contains(o.Path, "?") { // a part a pattern binds is read here
		p.use(r.place.node)
		return
	}

	if !r.known {
		return
	}

	r.typ.every(func(g region) { p.regionsIn = append(p.regionsIn, g) }) // read by an instruction of its own before: what its value holds is used here
	for _, v := range p.views {
		if v.place == o {
			p.regionsIn = append(p.regionsIn, v.region)
		}
	}
}

// keepRead keeps what the place o held where it was read for the i-th
// instruction: a store into its variable between the two lets go of
// nothing, since the value read holds it still.
func (p *regionPass) keepRead(i int, o Operand) {
	if o.IsTemp() {
		return
	}

	stored := false
	for j := i - 1; j >= 0; j-- {
		in := &p.form.Instrs[j]
		if (in.Op == OpRead || in.Op == OpMove) && in.Place == o {
			break
		}

		if in.Op == OpStore && !in.Place.IsTemp() && in.Place.Var == o.Var {
			stored = true
		}

		if j == 0 {
			return // read by nothing before it: a part a pattern binds
		}
	}

	if !stored {
		return
	}

	for s := range p.steps[:p.step()] {
		step := &p.steps[s]
		if step.kills && step.killed.node == o.Var && step.defines.to >= 0 {
			step.defines.to = step.defines.from
		}
	}
}

// ranged returns the borrow or the value a range loop walks when o is
// the item it gives on a pass.
func (p *regionPass) ranged(o Operand) (Operand, bool) {
	base, ok := strings.CutSuffix(o.Path, "[]")
	if !ok {
		return Operand{}, false
	}

	o.Path = strings.TrimSuffix(base, ".")
	return o, true
}

// passItem gives a loop's variable the item of a pass: an element, lent
// where the variable is a borrow of one, a map's key or value, or what
// an iterator's Next returns.
func (p *regionPass) passItem(walked Operand, in *Instr, to reachedPlace) {
	if !to.known {
		return
	}

	r := p.place(walked)
	for {
		next, lasts, mut, ok := r.typ.target()
		if !ok {
			break
		}

		r.through = append(slices.Clone(r.through), throughBorrow{lasts, mut})
		r.typ = next.resolved()
		r.place.path = strings.TrimPrefix(r.place.path+".*", ".")
	}

	if fn := IteratorNext(r.typ.typ); fn != nil {
		receiver := p.place(walked).typ
		if _, _, _, ok := receiver.target(); !ok {
			receiver = regioned{&Ref{r.typ.typ, true}, append([]region{p.fresh()}, r.typ.regions...), r.typ.env}
		}

		sig, _ := fn.typ.(*Signature)
		item := p.callOf(fn, sig, true, []regioned{receiver}, nil)
		inner, ok := item.variantPart(SomeVariant.name, 0)
		if !ok {
			return
		}

		pair, isPair := inner.resolved().typ.(*Tuple)
		if !isPair || Identical(pair, to.typ.typ) {
			p.give(inner, to.typ)
			return
		}

		for i := range pair.elems { // one of two variables: the part of the pair of its type
			if part, ok := inner.tupleElement(i); ok && Identical(part.resolved().typ, to.typ.typ) {
				p.give(part, to.typ)
			}
		}

		return
	}

	if regionCount(to.typ.typ) == 0 {
		return
	}

	item := in.To
	if b, ok := to.typ.typ.(*Ref); ok { // a key or a value of a map, whose own type says which
		at := p.place(item)
		if at.known && !isBorrow(at.typ.typ) && !Identical(at.typ.typ, b.elem) {
			at.typ = regioned{typ: b.elem}
			if _, ok := r.typ.typ.Underlying().(*Map); ok && !b.mut {
				at.place.path += "k" // a key, which no pass changes, beside a value lent mut
			}

			p.access(at.place, accessRead, in.Expr, in.Pos)
			p.borrow(at, to.typ, b.mut, in.Expr, in.Pos)
			return
		}
	}

	p.given(item, to.typ, in.Expr, in.Pos)
}

// drops records the drop of a variable or a temporary: the storage goes,
// and a Drop that runs reads what the value borrows.
func (p *regionPass) drops(o Operand, pos token.Pos) {
	if o.IsTemp() && o.Temp == NoTemp {
		return
	}

	r := p.place(o)
	t := p.nodes[r.place.node].typ
	if t != nil && dropRuns(t) || o.IsTemp() && p.form.Temps[o.Temp].Named != "" {
		p.use(r.place.node)
	}

	p.access(r.place, accessDrop, nil, pos)
	p.define(p.nodes[r.place.node].regions)
}

// leave records a way out: the deferred calls run when the body is left,
// then each drop in turn.
func (p *regionPass) leave(in *Instr) {
	if in.why == dropExit {
		p.begin(in.Pos)
		for _, n := range p.deferred {
			p.use(n)
		}

		for i := range p.loans { // a deferred call reaches what it borrows now
			if loan := &p.loans[i]; loan.atExit && p.leads(p.blockOf(loan.step), p.block) {
				kind := accessRead
				if loan.mut {
					kind = accessLent
				}

				p.use(loan.place.node)
				p.access(loan.place, kind, loan.expr, loan.pos)
			}
		}
	}

	for _, o := range in.Args {
		p.begin(in.Pos)
		p.drops(o, in.Pos)
	}
}

// blockOf is the block of a step recorded.
func (p *regionPass) blockOf(step int) int {
	for _, b := range p.form.order {
		if s := p.blocks[b].steps; s.from <= step && (step < s.to || b == p.block) {
			return b
		}
	}

	return p.block
}

// leads reports whether control may go from the block from to the block
// to, or they are one.
func (p *regionPass) leads(from, to int) bool {
	seen := make([]bool, len(p.form.Blocks))
	work := []int{from}
	for len(work) > 0 {
		b := work[len(work)-1]
		work = work[:len(work)-1]
		if b == to {
			return true
		}

		if !seen[b] {
			seen[b] = true
			work = append(work, p.form.Blocks[b].Succs...)
		}
	}

	return false
}

// defers records a deferred call, which holds its arguments until the
// function returns.
func (p *regionPass) defers(i int, in *Instr) {
	p.defersSeen = append(p.defersSeen, in)
	held := regioned{typ: &Tuple{}}
	for _, a := range in.Args {
		p.useOperand(a)
		if a.IsTemp() && a.Temp == NoTemp {
			continue
		}

		r := p.place(a)
		if !r.known {
			continue
		}

		own := p.withRegions(r.typ.typ, r.typ.env)
		p.give(r.typ, own)
		held.regions = append(held.regions, own.regions...)
		if (!a.IsTemp() || a.Path != "") && !IsCopy(r.typ.typ) && !isBorrow(r.typ.typ) && !p.movedOut(i, a) { // what a deferred print reads, it views until it runs
			seen := regioned{&Ref{r.typ.typ, false}, append([]region{p.fresh()}, own.regions...), r.typ.env}
			p.borrow(r, seen, false, in.Expr, in.Pos)
			held.regions = append(held.regions, seen.regions[0])
		}

		if a.IsTemp() && a.Path == "" && p.lent[a.Temp] >= 0 {
			loan := &p.loans[p.lent[a.Temp]]
			loan.atExit = loan.place.path == "" || loan.place.path == "*" && loan.place.node < len(p.form.Vars)
			if loan.atExit && loan.place.path == "*" {
				loan.pointed, loan.quiet = true, false
			}
		}
	}

	if x, ok := in.Expr.(*ast.CallExpr); ok { // the closure it runs is evaluated now too, and held
		if k := p.checker.calledBy(x); k.obj == nil || !k.names() {
			if callee, ok := p.calleeOf(i, x); ok {
				p.useOperand(callee)
				if r := p.place(callee); r.known {
					own := p.withRegions(r.typ.typ, r.typ.env)
					p.give(r.typ, own)
					held.regions = append(held.regions, own.regions...)
				}

				p.capturesAtExit(i, callee)
			}
		}
	}

	p.nodes = append(p.nodes, held)
	p.deferred = append(p.deferred, len(p.nodes)-1)
}

// capturesAtExit marks the borrows the closure of a deferred call, the
// i-th instruction, holds of what it captures as the call's: it reaches
// each variable where the function returns.
func (p *regionPass) capturesAtExit(i int, closure Operand) {
	for j := i - 1; j >= 0; j-- {
		in := &p.form.Instrs[j]
		if in.Op != OpMake || in.To != closure {
			continue
		}

		for _, a := range in.Args {
			if a.IsTemp() && a.Temp != NoTemp && p.lent[a.Temp] >= 0 {
				loan := &p.loans[p.lent[a.Temp]]
				loan.atExit, loan.pointed = true, isBorrow(p.form.Vars[loan.place.node].typ)
			}
		}

		return
	}
}

// movedOut reports whether the place o was moved, and not read, for the
// i-th instruction.
func (p *regionPass) movedOut(i int, o Operand) bool {
	for j := i - 1; j >= 0; j-- {
		if in := &p.form.Instrs[j]; in.Place == o && (in.Op == OpRead || in.Op == OpMove) {
			return in.Op == OpMove
		}
	}

	return false
}

func (p *regionPass) returns(i int, in *Instr) {
	p.returnsClosure(in)
	for _, a := range in.Args {
		p.useOperand(a)
		p.keepRead(i, a)
		if a.IsTemp() && a.Temp == NoTemp {
			continue
		}

		if _, try := in.Expr.(*ast.TryExpr); try { // the None or the Err of the value
			r := p.place(a)
			if fail, ok := r.typ.variantPart(ErrVariant.name, 0); r.known && ok {
				if to, ok := p.result.variantPart(ErrVariant.name, 0); ok {
					p.give(fail, to)
				}
			}

			continue
		}

		p.given(a, p.result, in.Expr, in.Pos)
	}
}

// text names a place for a message.
func (p *regionPass) text(place regionPlace) string {
	switch n := place.node - len(p.form.Vars); {
	case n < 0:
		return joinPath(p.form.Vars[place.node].name, place.path)
	case n < len(p.form.Temps):
		return joinPath(exprText(p.form.Temps[n].Expr), place.path)
	}

	return "a deferred call"
}

// regionText names what a region of the caller's is of.
func (p *regionPass) regionText(g region) string {
	for i, u := range p.universal {
		if u == g && p.named[i] >= 0 {
			return p.form.Vars[p.named[i]].name
		}
	}

	return "the result"
}
