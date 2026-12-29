// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"
	"strings"
	"sync"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// regionPasses keeps the memory of the pass over regions for reuse
// across bodies and checkers.
var regionPasses = sync.Pool{New: func() any {
	p := &regionPass{heads: map[int][]int{}, lentLater: map[ast.Expr]bool{}}
	p.relates, p.lends, p.knows = p.flow, p.lendFlow, p.know
	return p
}}

// checkedRegions, when a test sets it, is given the pass over each body
// once it has decided.
var checkedRegions func(*regionPass)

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

	nodes     []regioned            // the variables, then the temporaries, then what the deferred calls hold
	count     region                // the regions numbered so far
	numbers   []region              // every region by its number, which the types' lists are runs of
	detail    *scanner.Detail       // what the refusal being worded says beside its message
	sourcesAt []int                 // the operands the result of the call being recorded may borrow from
	arguments []regioned            // the types of the arguments of the call being recorded
	wanted    []regioned            // ... and of its parameters
	throughs  []throughBorrow       // the borrows each place found is reached through, in runs
	views     []operandView         // the operands read where they lie
	outcome   resultRegions         // what resultOf writes a result's regions by
	relates   func(from, to region) // flow, for each value related
	lends     func(from, to region) // lendFlow, for what a function may make of what it is lent
	knows     func(from, to region) // know
	lent      []int                 // per temporary, the loan its borrow made, or -1
	firstMade []int                 // per temporary, the first instruction that makes it, and per instruction the next that makes the same one
	nextMade  []int

	blocks    []regionBlock
	block     int // the one being recorded
	steps     []regionStep
	accesses  []regionAccess
	regionsIn []region // what the steps' spans of regions are runs of
	flows     []regionFlow
	loans     []regionLoan
	endOf     []int     // per step, the block it ends and 1, or 0
	stepOf    []int     // per instruction, its step
	loops     bool      // an edge goes to a block control reaches first from elsewhere
	empties   emptyVars // where a variable moved away holds no value

	universal []region // the regions of the caller's values, live through the body
	always    bitset   // ... as a set, once every region is numbered
	known     []regionFlow
	named     []int      // per universal region, the node it is of, the result's being none
	params    []regioned // what the receiver and each parameter is given, with the caller's regions
	result    regioned
	env       *regionEnv   // what each type parameter the body names holds
	envs      []*regionEnv // the environments made for the body, reused
	envsUsed  int
	lively    bool            // where each region is live is worked out
	said      declarationTies // what the declaration says of them
	naming    int             // the node a type parameter met is named by
	mentioned []*TypeParam    // the memory standsIn lists them in
	vacant    []region        // the regions of those that hold no borrow whatever they stand for
	lendings  []lending       // the flows that let a type parameter's values hold what a function is lent
	deferred  []int
	deferAt   []int             // the step of each deferred call's defer statement
	declared  []int             // per variable, the step it was last declared at, -1 for one the body is given
	heads     map[int][]int     // per loop head, the borrows its loop holds for every pass
	lentLater map[ast.Expr]bool // the places a borrow is made of, by the expression that names each

	faults          []regionFault
	closures        []closureUse // the closures put where one that borrows may not go
	keeps           []keepCall   // ... and those given to a callee that may keep them
	defersSeen      []*Instr
	refusedClosures []int // the variables a closure that borrows was put in, which is refused
	refusedDefers   []*ast.CallExpr
	closureRefused  bool     // a closure that borrows was put where none may go
	denied          ast.Expr // what a mut borrow refused through a ref is of

	words                 int
	liveStart, liveMiddle []uint64
	out                   [][]int // per region, the relations from it
	reach                 []uint64
	allowed               []uint64
	leaving               []uint64
	work                  []region
	points                []int
	precision             int // the work the path-sensitive rules did for the body
	visited               []int
	round                 int
}

// A regionBlock is the steps of one block of the form.
type regionBlock struct{ steps span }

// An operandView is a place an operator or a builtin reads where it
// lies, a string or a slice and not a copy of it: lent from where the
// operand is evaluated until the operator runs, so that no operand after
// it changes what it views.
type operandView struct {
	read   int // the read that took it, as an operand says it
	expr   ast.Expr
	region region
}

// checkBorrows checks the borrows of the form f of a body of signature
// sig, then those of each closure written in it.
func (c *Checker) checkBorrows(f *Form, sig *Signature) {
	saved := c.sig
	c.sig = sig // a closure's parameters are its own
	p := c.checkRegions(f, sig)
	p.report()
	for _, in := range f.Instrs { // a conversion neither pass made a copy takes its variable's value
		if in.Takes {
			c.info.Moves[in.Expr] = true
		}
	}

	c.keepCalls = append(c.keepCalls, p.keeps...) // refused at the package's end, when what the callee keeps is known
	if checkedRegions != nil {
		checkedRegions(p)
	}

	for _, closure := range f.closures {
		c.checkBorrows(closure.form, closure.sig)
	}

	c.sig = saved
	if f.closure == token.NoPos {
		clear(c.heldClosures)
	}
}

// checkRegions runs the pass over the form f of a body of signature sig
// and returns what the rules refuse.
func (c *Checker) checkRegions(f *Form, sig *Signature) *regionPass {
	p := c.regionPass
	if p == nil {
		p = regionPasses.Get().(*regionPass)
		c.regionPass = p
	}

	p.reset(c, f, sig)
	p.indexMade()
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
			if in.Op == OpMove {
				p.empties.track(in)
			}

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

	p.empties.find()
	for _, returns := range [...]bool{false, true} { // the ways out last: a deferred call runs at one wherever the defer stands, and nothing follows one
		for _, b := range f.order {
			if returns == (len(f.Blocks[b].Succs) == 0) {
				p.recordBlock(b)
			}
		}
	}

	p.words = int(p.count+63) / 64
	p.always = growZero(p.always, p.words)
	for _, g := range p.universal {
		p.always.set(int(g))
	}

	recorded := len(p.faults) // by rules no region decides
	p.solve()
	p.decideLendings(recorded)
	p.decideClosures()
	return p
}

// reset empties the pass for the next body, keeping its memory.
func (p *regionPass) reset(c *Checker, f *Form, sig *Signature) {
	p.checker, p.form, p.sig = c, f, sig
	p.nodes, p.lent, p.count = p.nodes[:0], p.lent[:0], 0
	p.steps, p.accesses, p.regionsIn = p.steps[:0], p.accesses[:0], p.regionsIn[:0]
	p.lendings, p.vacant = p.lendings[:0], p.vacant[:0]
	p.flows, p.loans, p.endOf, p.loops = p.flows[:0], p.loans[:0], p.endOf[:0], false
	p.universal, p.known, p.named = p.universal[:0], p.known[:0], p.named[:0]
	p.params, p.result, p.deferred, p.deferAt = p.params[:0], regioned{}, p.deferred[:0], p.deferAt[:0]
	p.declared = slices.Grow(p.declared[:0], len(f.Vars))[:len(f.Vars)]
	for i := range p.declared {
		p.declared[i] = -1
	}
	p.faults, p.precision, p.envsUsed, p.lively = p.faults[:0], 0, 0, false
	p.closures, p.keeps, p.defersSeen, p.denied = p.closures[:0], p.keeps[:0], p.defersSeen[:0], nil
	p.refusedClosures, p.refusedDefers, p.closureRefused = p.refusedClosures[:0], p.refusedDefers[:0], false
	p.blocks = slices.Grow(p.blocks[:0], len(f.Blocks))[:len(f.Blocks)]
	clear(p.blocks)
	p.stepOf = slices.Grow(p.stepOf[:0], len(f.Instrs))[:len(f.Instrs)]
	p.throughs, p.views = p.throughs[:0], p.views[:0]
	p.empties.reset(f)
	clear(p.heads)
	clear(p.lentLater)
}

// release lets go of everything of the package the pass checked, for
// its memory to be kept for another.
func (p *regionPass) release() {
	p.reset(nil, &Form{}, nil)
	clear(p.nodes[:cap(p.nodes)])
	clear(p.accesses[:cap(p.accesses)])
	clear(p.loans[:cap(p.loans)])
	clear(p.params[:cap(p.params)])
	clear(p.faults[:cap(p.faults)])
	clear(p.closures[:cap(p.closures)])
	clear(p.keeps[:cap(p.keeps)])
	clear(p.defersSeen[:cap(p.defersSeen)])
	clear(p.refusedDefers[:cap(p.refusedDefers)])
	clear(p.arguments[:cap(p.arguments)])
	clear(p.mentioned[:cap(p.mentioned)])
	clear(p.lendings[:cap(p.lendings)])
	for _, env := range p.envs {
		*env = regionEnv{}
	}

	clear(p.wanted[:cap(p.wanted)])
	clear(p.outcome.sources[:cap(p.outcome.sources)])
	clear(p.outcome.held[:cap(p.outcome.held)])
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

// recordBlock records the steps of the block b.
func (p *regionPass) recordBlock(b int) {
	blk := &p.form.Blocks[b]
	p.block = b
	p.blocks[b].steps.from = len(p.steps)
	p.begin(blk.Pos)
	p.empties.begin(b)
	if b == 0 {
		p.enter()
	}

	for _, n := range p.heads[b] {
		p.use(n)
	}

	for i := blk.From; i < blk.To; i++ {
		p.instruction(i)
		if p.empties.any {
			p.empties.step(&p.form.Instrs[i])
		}
	}

	p.empties.end(b)
	if p.empties.leaves(b) {
		p.begin(p.steps[p.step()].pos) // what the last instruction took is let go of before the way goes on
	}

	p.endStep()
	p.blocks[b].steps.to = len(p.steps)
	p.endOf[len(p.steps)-1] = b + 1
}

// newEnv returns an environment of no parameters, for the body being
// recorded alone.
func (p *regionPass) newEnv() *regionEnv {
	if p.envsUsed == len(p.envs) {
		p.envs = append(p.envs, newRegionEnv())
	}

	env := p.envs[p.envsUsed]
	p.envsUsed++
	env.params, env.args = env.firstParams[:0], env.firstArgs[:0]
	return env
}

// fresh numbers a new region.
func (p *regionPass) fresh() region {
	p.count++
	return p.count - 1
}

// withRegions gives a type regions of its own, the type parameters env
// knows keeping theirs, as those of the body do.
func (p *regionPass) withRegions(t Type, env *regionEnv) regioned {
	if (env == nil || env == p.env) && holdsTypeParam(t) {
		p.standsIn(t)
		env = p.env
	}

	n := regionCount(t, env)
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
	if _, ok := t.(*Tuple); !ok || regionCount(t, env) == 0 {
		return p.withRegions(t, env)
	}

	hold, data := p.fresh(), p.fresh()
	return regioned{t, fillRegions(t, env, hold, data, nil), env}
}

// number gives the form's variables and temporaries their regions. What
// a parameter is given, and what a variable a closure captures holds,
// are the caller's: their regions are live through the body, and known
// to outlive one another only as the type says. A parameter is a
// variable of the body like any other, given its value where the body
// begins.
func (p *regionPass) number() {
	f := p.form
	p.stand()
	for i, v := range f.Vars {
		p.naming = i
		if !p.captured(v) {
			p.nodes = append(p.nodes, p.withRegions(v.typ, nil))
			continue
		}

		r := p.withRegions(v.typ, p.env)
		p.nodes = append(p.nodes, r)
		if !isSignature(v.typ) {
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
			p.params = append(p.params, p.asParameter(p.sig.recv.typ, p.env))
			p.callers(p.params[0], p.indexOf(p.sig.recv))
		}

		for _, v := range p.sig.params {
			given := p.asParameter(v.typ, p.env)
			p.params = append(p.params, given)
			if !isSignature(v.typ) { // whether a closure may be kept is decided apart (keep.go)
				p.callers(given, p.indexOf(v))
			}
		}

		p.keeping(p.sig, p.params, p.sig.recv != nil, p.sig.relays(), p.knows)
		before := p.count
		p.result = p.resultOf(p.sig, p.params, p.sig.recv != nil, p.env, p.bodyWord(), p.knows)
		p.result.outlives(p.knows, p.knows)
		for g := before; g < p.count; g++ {
			p.universal, p.named = append(p.universal, g), append(p.named, -1)
		}
	}

	if len(p.said.functions) > 0 && p.env != nil {
		p.said.ties(p.env, p.params, p.knows, p.knows)
	}
}

// stand gives each type parameter of the declaration one region, the
// caller's, for what its values hold: a body is checked once, with its
// type parameters standing for themselves, and a value of one that comes
// from the caller is as another is. What the declaration says of them
// (regionties.go) the body may rely on.
//
// So a value of a type parameter never holds a borrow of the body's own.
// Where a function the body is given may make one that does, f func(ref
// T) U of a local lent to it, the type parameter takes no type argument
// that holds a borrow (regionlend.go).
func (p *regionPass) stand() {
	p.env, p.said, p.naming = nil, declarationTies{functions: p.said.functions[:0]}, 0
	if p.sig == nil {
		return
	}

	if p.sig.recv != nil {
		p.naming = p.indexOf(p.sig.recv)
		p.standsIn(p.sig.recv.typ)
	}

	closure := p.form.closure != token.NoPos
	for _, v := range p.sig.params {
		p.naming = p.indexOf(v)
		p.standsIn(v.typ)
		if !closure {
			p.said.walk(v.typ, nil)
		}
	}

	p.naming = 0
	for _, q := range p.sig.tparams {
		p.standsIn(q)
	}

	p.standsIn(p.sig.results)
	if closure && p.env != nil { // what one makes of its parameters holds what they do, for whoever calls it
		p.said.functions = append(p.said.functions, p.sig)
	}
}

// standsIn gives a region to each type parameter t mentions that has none.
func (p *regionPass) standsIn(t Type) {
	p.mentioned = typeParamsIn(t, p.mentioned[:0])
	for _, q := range p.mentioned {
		if p.env.knows(q) {
			continue
		}

		if p.env == nil {
			p.env = p.newEnv()
		}

		g := p.numbered(1)
		p.env.params, p.env.args = append(p.env.params, q), append(p.env.args, regioned{q, g, p.env})
		p.universal, p.named = append(p.universal, g[0]), append(p.named, p.naming)
		if q.arm {
			p.vacant = append(p.vacant, g[0])
		}
	}
}

// standing returns the type parameter whose region g is, or nil.
func (p *regionPass) standing(g region) *TypeParam {
	if p.env == nil {
		return nil
	}

	for i := range p.env.args {
		if p.env.args[i].regions[0] == g {
			return p.env.params[i]
		}
	}

	return nil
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
// target: what a borrow variable lent again gives, a ref of a borrow or a
// mut of a mut. A mut of a ref stays as it is: it is the place a ref is
// kept in, an element or a map's value that may be pointed elsewhere,
// and it holds the container lent mut while it is used.
func onceBorrowed(t Type) Type {
	for {
		outer, ok := t.(*Ref)
		if !ok {
			return t
		}

		inner, ok := outer.elem.(*Ref)
		if !ok || outer.mut && !inner.mut {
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

	r.outlives(p.knows, p.knows)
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

	p.accesses = append(p.accesses, regionAccess{place: place, kind: kind, expr: e, pos: pos})
}

// lentNow marks the access just recorded as a borrow made, where a
// message would say read.
func (p *regionPass) lentNow() {
	if n := len(p.accesses); n > p.steps[p.step()].accesses.from {
		p.accesses[n-1].lends = true
	}
}

// flow records that the region to holds what from does from the step
// being recorded on.
func (p *regionPass) flow(from, to region) {
	if from != to && !slices.Contains(p.vacant, from) && !slices.Contains(p.vacant, to) {
		p.flows = append(p.flows, regionFlow{from, to, p.step()})
	}
}

// give relates a value of type from given where to is wanted, with what
// the shape of the type given to says.
func (p *regionPass) give(from, to regioned) {
	relate(from, to, p.relates)
	to.outlives(p.relates, p.lends)
}

// instruction records the i-th instruction of the form.
func (p *regionPass) instruction(i int) {
	in := &p.form.Instrs[i]
	if in.Op == OpLeave {
		p.leave(in)
		return
	}

	p.begin(in.Pos)
	p.stepOf[i] = p.step()
	if t := madeInto(in); t != NoTemp && in.Op != OpStore { // a loop makes it again: what was lent through the borrow it was is lent by that no more
		s := &p.steps[p.step()]
		s.killed, s.kills = regionPlace{p.temporary(t), "*"}, true
	}

	p.steps[p.step()].at = exprPos(in.Expr, in.Pos)
	if p.changesThroughRef(i, in) {
		in.Takes = false
		return
	}

	switch in.Op {
	case OpRead:
		p.read(i, in)
	case OpMove:
		p.move(in)
	case OpBorrow:
		p.lend(i, in)
	case OpMake:
		p.makes(i, in)
	case OpCall:
		p.calls(i, in)
	case OpStore:
		p.stores(i, in)
	case OpDrop:
		p.drops(in.Place, in.why, in.Pos)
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
		in.Takes = false
		return // the borrow that follows is the access
	}

	if p.lentLater[in.Expr] && !in.Mut {
		in.Takes = false
		return // what a call lends once its arguments are evaluated: the borrow is the access
	}

	kind := accessRead
	if in.Mut {
		kind = accessLent // an arm's bindings reach the place mut
	}

	if in.Takes { // a conversion that may take the variable: as a move, which any live loan collides with
		p.access(r.place, accessMove, in.Expr, exprPos(in.Expr, in.Pos))
		n := len(p.accesses)
		if n > p.steps[p.step()].accesses.from && p.accesses[n-1].kind == accessMove && p.accesses[n-1].expr == in.Expr {
			p.accesses[n-1].takes = i + 1
		} else {
			in.Takes = false // not recorded, so not checked: it copies
		}

		return
	}

	p.access(r.place, kind, in.Expr, exprPos(in.Expr, in.Pos))
	if kind != accessRead || r.known && IsCopy(r.typ.typ) || p.takenNext(i) {
		return
	}

	g := p.numbered(1) // what the operand views, until what takes it runs
	loan := regionLoan{place: r.place, region: g[0], step: p.step(), expr: in.Expr, pos: in.Pos}
	loan.quiet = p.lentAgain(r.through, g[0])
	p.views = append(p.views, operandView{i + 1, in.Expr, g[0]})
	p.loans = append(p.loans, loan)
	p.define(g)
}

// takenNext reports whether the instruction after the i-th, a read,
// takes the value it read: nothing comes between the two.
func (p *regionPass) takenNext(i int) bool {
	return i+1 < len(p.form.Instrs) && !p.joins(&p.form.Instrs[i+1]) && slices.ContainsFunc(p.form.Instrs[i+1].Args, func(o Operand) bool { return o.Read == i+1 })
}

// joins reports whether the instruction adds two strings, which may be
// two pieces of a longer sum: its pieces are read where the whole sum is
// made.
func (p *regionPass) joins(in *Instr) bool {
	x, ok := in.Expr.(*ast.BinaryExpr)
	if !ok || in.Op != OpMake || x.Op != token.ADD {
		return false
	}

	t := p.form.Temps[in.To.Temp].Type // nil where what is added has no type, in a file being written
	return t != nil && isString(t)
}

func (p *regionPass) move(in *Instr) {
	if in.Place.IsTemp() && in.Place.Temp == NoTemp {
		return
	}

	r := p.place(in.Place)
	p.use(r.place.node)
	p.access(r.place, accessMove, in.Expr, exprPos(in.Expr, in.Pos))
}

func (p *regionPass) lend(i int, in *Instr) {
	r := p.place(in.Place)
	p.use(r.place.node)
	to := p.nodes[p.temporary(in.To.Temp)]
	kind := accessRead
	if in.Mut {
		kind = accessLent
	}

	if in.Capture { // the closure reaches the variable itself when it runs
		p.access(r.place, kind, in.Expr, p.closureMade(i, in.Pos))
		if len(to.regions) > 0 {
			g := p.fresh()
			p.loans = append(p.loans, regionLoan{place: r.place, region: g, step: p.step(), mut: in.Mut, captures: true, expr: in.Expr, pos: in.Pos})
			p.lent[in.To.Temp] = len(p.loans) - 1
			p.flow(g, to.regions[0])
			p.nodes[r.place.node].every(func(h region) { p.flow(h, to.regions[0]) })
		}

		p.define(to.regions)
		return
	}

	r = p.throughTo(r)
	p.access(r.place, kind, in.Expr, exprPos(in.Expr, in.Pos))
	p.lentNow()
	p.lent[in.To.Temp] = p.borrow(r, to, in.Mut, in.Expr, in.Pos)
	p.define(to.regions)
}

// closureMade is where the closure that takes what the i-th instruction
// captures is written.
func (p *regionPass) closureMade(i int, pos token.Pos) token.Pos {
	for _, in := range p.form.Instrs[i+1:] {
		if in.Op == OpMake && slices.Contains(in.Args, p.form.Instrs[i].To) {
			return exprPos(in.Expr, pos)
		}
	}

	return pos
}

// stores records a value given to a place: the place is written, what it
// held is dropped, and let go of where no other part holds it, and the
// value is related to the place's type.
func (p *regionPass) stores(i int, in *Instr) {
	if in.Place.IsTemp() && in.Place.Temp == NoTemp {
		return
	}

	to := p.place(in.Place)
	if in.Decl && !in.Place.IsTemp() && in.Place.Path == "" {
		p.declared[in.Place.Var] = p.step()
	}

	p.storesClosure(in, to)
	dropped := p.dropsOld(i, in, to)
	item, ranged := p.ranged(in.To)
	if ranged {
		p.use(p.place(item).place.node) // an item is lent out of what the loop walks
	} else if in.To.IsValue() || !in.To.IsTemp() {
		p.useOperand(in.To)
	}

	if len(to.through) > 0 || strings.Contains(to.place.path, "[]") {
		p.use(to.place.node) // reached through what the variable holds
	}

	if !in.Decl && !dropped {
		p.access(to.place, accessWrite, in.Expr, exprPos(in.Expr, in.Pos))
	}

	p.keepRead(i, in.To)
	if ranged {
		p.passItem(item, in, to)
	} else if to.known {
		p.given(in.To, to.typ, in.Expr, in.Pos)
	} else {
		p.given(in.To, to.whole, in.Expr, in.Pos)
	}

	p.define(p.definedBy(in.Place, to))
	s := &p.steps[p.step()]
	s.killed, s.kills = to.place, !strings.Contains(to.place.path, "[]")
}

// dropsOld records the drop of the value the place of the i-th
// instruction, a store, holds, when a Drop of it runs that reads what it
// borrows, and reports whether one does. It is a step of its own before
// the store's: what the old value borrows is let go of there, and is no
// part of what the new one does. A temporary holds none before its
// store: it is given a value once each time it is made, an arm's or a
// block's, and what it was given in a loop's last pass was taken then.
func (p *regionPass) dropsOld(i int, in *Instr, to reachedPlace) bool {
	fresh := in.Decl || in.Place.IsTemp() && in.Place.Path == ""
	if fresh || !to.known || p.empties.has(in.Place) || !dropRuns(to.typ.typ) {
		return false
	}

	to.typ.every(func(g region) { p.regionsIn = append(p.regionsIn, g) })
	p.access(to.place, accessWrite, in.Expr, exprPos(in.Expr, in.Pos))
	at := p.steps[p.step()].at
	p.begin(in.Pos)
	p.steps[p.step()].at = at
	p.stepOf[i] = p.step()
	return true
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
	if o.Read > 0 {
		for _, v := range p.views {
			if v.read == o.Read {
				p.regionsIn = append(p.regionsIn, v.region)
			}
		}
	}
}

// keepRead keeps what the operand o of the i-th instruction held where
// it was taken out of its place: a store into the variable between the
// two lets go of nothing, since the value taken holds it still.
func (p *regionPass) keepRead(i int, o Operand) {
	if o.IsTemp() || o.Read == 0 {
		return // a part a pattern binds is taken here
	}

	stored := func(in Instr) bool { return in.Op == OpStore && !in.Place.IsTemp() && in.Place.Var == o.Var }
	if !slices.ContainsFunc(p.form.Instrs[o.Read:i], stored) {
		return
	}

	for s := p.stepOf[o.Read-1] + 1; s < p.step(); s++ {
		if step := &p.steps[s]; step.kills && step.killed.node == o.Var && step.defines.to >= 0 {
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

	if r.typ.typ == nil { // a part whose type is not known: the item holds what the whole does
		pour(r.whole, to.typ, p.relates)
		return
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

		at := 1
		if in.Key {
			at = 0
		}

		if part, ok := inner.tupleElement(at); ok {
			p.give(part, to.typ)
		}

		return
	}

	if len(to.typ.regions) == 0 && to.typ.env == nil {
		return
	}

	item := in.To
	if _, _, ok := r.typ.entry(); ok && in.Key { // a key, which no pass changes, beside a value lent mut
		item.Path = strings.TrimSuffix(item.Path, "[]") + mapKey
	}

	p.given(item, to.typ, in.Expr, in.Pos)
}

// drops records the drop of a variable or a temporary: the storage goes,
// and a Drop that runs reads what the value borrows. None runs for a
// variable that is empty.
func (p *regionPass) drops(o Operand, why dropWhy, pos token.Pos) {
	if o.IsTemp() && o.Temp == NoTemp {
		return
	}

	r := p.place(o)
	t := p.nodes[r.place.node].typ
	if t != nil && !p.empties.has(o) && dropRuns(t) || o.IsTemp() && p.form.Temps[o.Temp].Named != "" {
		p.use(r.place.node)
	}

	p.accesses = append(p.accesses, regionAccess{place: r.place, kind: accessDrop, why: why, pos: pos})
	p.define(p.nodes[r.place.node].regions)
}

func (p *regionPass) returns(i int, in *Instr) {
	p.steps[p.step()].returns = true
	p.returnsClosure(in)
	for _, a := range in.Args {
		p.useOperand(a)
		p.keepRead(i, a)
		if a.IsTemp() && a.Temp == NoTemp {
			continue
		}

		if try, ok := in.Expr.(*ast.TryExpr); ok { // the None or the Err of the value
			r := p.place(a)
			if fail, ok := r.typ.variantPart(ErrVariant.name, 0); r.known && ok {
				if to, ok := p.result.variantPart(ErrVariant.name, 0); ok {
					p.passesError(try, fail, to)
				}
			}

			continue
		}

		p.given(a, p.result, in.Expr, in.Pos)
	}
}

// passesError gives the error x? passes on to the function's own: the
// same, or what the variant that wraps it holds.
func (p *regionPass) passesError(x *ast.TryExpr, fail, to regioned) {
	if wrap := p.checker.info.Wraps[x]; wrap != nil {
		if field, ok := to.variantPart(wrap.name, 0); ok {
			p.give(fail, field)
			return
		}
	}

	p.give(fail, to)
}

// dropRuns reports whether dropping a value of type t reads what it
// holds: a type with a Drop method that holds a borrow.
func dropRuns(t Type) bool { return holdsBorrow(t) && dropReads(t) }

// freePasses gives the scratch of the passes over the form back for
// reuse, with nothing of the package in it.
func (c *Checker) freePasses() {
	if m := c.moves; m != nil {
		m.c, m.f = nil, nil
		movePasses.Put(m)
		c.moves = nil
	}

	if p := c.regionPass; p != nil {
		p.release()
		regionPasses.Put(p)
		c.regionPass = nil
	}
}
