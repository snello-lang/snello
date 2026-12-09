// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"math/bits"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// pathLimit is the most steps through a borrow, the "*" parts, a loan's
// path in its holder has, and partsLimit the most parts of any kind: a
// copy that would make a longer one is refused, the borrow held too
// deep in its holder to follow. A path grows without end only through
// borrows, values nesting by value as deep as their types, which
// partsLimit stands far above. Every function then has finitely many
// loans, its variables and places being finite and their paths bounded,
// so the copies reach their fixed point whatever the program, a place
// given a borrow of itself included: the access paths of pointer
// analysis are bounded the same way, k-limited after Jones and Muchnick,
// "Flow analysis and optimization of LISP-like structures". A refusal,
// rather than a path cut to its prefix, keeps every "*" a read through a
// borrow goes by. No place in the repository's programs comes near
// either.
const (
	pathLimit  = 16
	partsLimit = 256
)

// pairsIndexed is how many pairs a copy makes before its pairs and the
// loans they make are found through maps rather than by a scan: a copy
// of a few pairs, as most are, allocates nothing for them.
const pairsIndexed = 16

// The borrow pass decides where a borrow is live along the paths a
// function can take, not by the order of its lines. The pass over a
// body's form (formborrows.go) records what happens in it, in blocks
// joined by the edges control can take, the form's own: the arms of an
// if, a match, a ?? or a select, a loop's body back to its head and out
// of it, a break and a continue. At the body's end three passes run over
// the blocks to a fixed point: liveness, backwards, finds where a
// variable may still be used before it is given another value or
// dropped; the loans in effect, forwards, find which borrows a variable
// may hold at each point; and the variables dropped, forwards, which may
// be gone there.
// A loan is live where it is in effect and its holder is live, and
// every access, drop and new loan is checked against what is live where
// it is made. A closure's body has a graph of its own.

// A flowKind says what an event does.
type flowKind uint8

const (
	evUse    flowKind = iota // v, or a part of it, is read
	evLoan                   // the loan i is made
	evCopy                   // the copy i: a variable takes what another holds
	evAssign                 // v, or the part path of it, is given a value
	evAccess                 // the access i is made
	evDrop                   // the drop i: a variable dies
	evReturn                 // the return i lends a borrow its function's source must hold
)

// A useKind says how a variable's first use found for a message reads
// what it holds.
type useKind uint8

const (
	usedPlainly    useKind = iota // read, or lent
	usedByDrop                    // by its Drop, where it is dropped
	usedByReplaced                // by the Drop of the value it is given another value in place of
)

// A flowEvent is one thing a block does, in the order it does them.
type flowEvent struct {
	kind     flowKind
	replaced bool // a use by the Drop of the value v is given another value in place of
	v        *Var
	path     string
	i        int
	pos      token.Pos
}

// A flowBlock is a straight run of events and the blocks control may
// go to after it, with what the passes found at its two ends.
type flowBlock struct {
	events  []flowEvent
	succs   []int
	preds   []int
	liveIn  []uint64 // the variables live where the block begins
	liveOut []uint64
	in      []uint64 // the loans in effect where the block begins
	out     []uint64
	gone    []uint64 // the variables that may be dropped where the block begins
	goneOut []uint64
}

// A flowAccess is an access to a place, checked against the loans live
// where it is made.
type flowAccess struct {
	e     ast.Expr
	p     place
	what  access
	pos   token.Pos
	seq   int
	block int  // the block it is made in
	gone  bool // a later access at the same position, in the same block, takes its place
}

// A dropWhy says where a variable is dropped, for the message.
type dropWhy uint8

const (
	dropBlock     dropWhy = iota // at the end of the block that declares it
	dropPass                     // at the end of a pass of the loop that declares it
	dropLeave                    // where a break or continue leaves its block
	dropExit                     // at the end of the function's body, after the deferred calls that borrow the variable run
	dropStatement                // a temporary a match or if-binding borrows from, where its statement ends
	dropCondition                // a temporary an if\'s or a for\'s condition borrows from, once the condition is decided
)

// A flowDrop is a variable dying where its block ends.
type flowDrop struct {
	v    *Var
	pos  token.Pos
	why  dropWhy
	seq  int
	runs bool // the variable's type runs a Drop, which may read what it borrows: the drop is a use of it
}

// A flowCopy is a variable taking every loan another has in effect: q
// := r, h := g, or r = h.src, which takes what h holds in its part
// path, into the part toPath of to. A store through a borrow variable,
// m.src = ref t with m := mut h, is one too, the other way round: each
// place the variable through points to takes what was stored through
// it. pairs holds the loans each new loan comes from, the second -1
// for a plain copy, and the new loan.
type flowCopy struct {
	to, from     *Var
	path, toPath string
	through      bool
	flat         bool // the loans copied all go in the part toPath: a borrow of what a borrow variable points to reaches whatever it holds, in parts its own type does not name
	lent         bool // a place behind the borrow variable from was lent, which is why to takes what from holds (borrow.lent)
	selfStored   bool // reported storing a borrow of a borrowed parameter's own place behind it (copyPair)
	tooDeep      bool // reported a borrow it would hold through more than pathLimit parts (copyPair)
	call         bool // the loans it gives are lent for a call or a statement, as the loan it is made beside (borrow.call)
	taken        bool // not a store the program wrote: what a holder takes of what a place holds, or what a mut borrow in a value points at takes of the value; a borrow of the taker itself among it is no borrow, and is passed over unsaid
	pos          token.Pos
	pairs        [][3]int
	reached      []int           // the loans a store through a borrow made behind a further borrow, which it goes on through (throughOn)
	pairAt       map[[2]int]int  // the pair of each two loans, by index into pairs, once there are many (indexed)
	loanAt       map[loanKey]int // the loan each new pair made, by what it is, once there are many
}

// A loanKey is what makes two loans one: the same in every way but the
// position they were made at.
type loanKey struct {
	holder   *Var
	place    place
	hpath    string
	mut      bool
	own      bool
	lent     bool
	read     bool
	call     bool
	loop     bool
	variable bool
	atExit   bool
}

func keyOf(b borrow) loanKey {
	return loanKey{b.holder, b.place, b.hpath, b.mut, b.own, b.lent, b.read, b.call, b.loop, b.variable, b.atExit}
}

// pairOf returns the loan the copy cp made of the loans a and b, and
// whether it made one.
func (cp *flowCopy) pairOf(a, b int) (int, bool) {
	if cp.pairAt != nil {
		i, ok := cp.pairAt[[2]int{a, b}]
		if !ok {
			return -1, false
		}

		return cp.pairs[i][2], true
	}

	for _, p := range cp.pairs {
		if p[0] == a && p[1] == b {
			return p[2], true
		}
	}

	return -1, false
}

// A flowReturn is a borrow returned out of v, to be followed through
// the loans in effect at the return to the function's source.
type flowReturn struct {
	v    *Var
	pos  token.Pos
	seq  int
	part returnedPart // the part of v the borrow is of, which a body keeping a trait's word judges by (word.go)
}

// A flowError is an error found at the body's end, reported in the order
// the pass met what it is about.
type flowError struct {
	seq    int
	pos    token.Pos
	msg    string
	access bool
	kept   bool // a borrow kept past the drop the error's seq is of
	held   bool // ... naming the holder that keeps it
	lent   bool // ... lent for a call, a copy of what a holder holds

	returned  bool // a borrow a return gives out of what it may not
	stored    *Var // the parameter a borrow is stored in, where the caller cannot follow it
	temporary bool // ... a borrow of a temporary, a mut view's header, stored with what it lends
}

// A bitset is a set of small integers.
type bitset []uint64

// A loopSpan is a loop of the graph, known by its head, the block each
// pass begins in; the blocks it holds are those whose innermost loop is
// it or one inside it, which loopOf records.
type loopSpan struct{ head int }

// A flow is the graph of one function's or closure's body.
type flow struct {
	blocks       []flowBlock
	cur          int
	loans        []borrow
	accesses     []flowAccess
	drops        []flowDrop
	copies       []flowCopy
	rets         []flowReturn
	errs         []flowError
	deferred     []*Var        // the holders of what deferred calls borrow, live until the function returns
	outside      map[*Var]*Var // what the caller owns behind each parameter that carries a borrow, and the parameter
	held         map[*Var]bool // of those, each that stands for a borrow a parameter taken by value holds, in a body that keeps a trait's word (word.go)
	behind       map[*Var]*Var // for each of those, the variable standing for what is behind it, however deep, made when a read first goes through it
	temporaries  []*Var        // the holders standing for temporaries, which a returned borrow may not be of
	slots        []*Var        // ... those of them that are mut views' headers, slots of the function
	loopHolders  []*Var        // the holders standing for range loops, which hold what they range over for every pass
	goneReported []*Var        // the variables a borrow kept past whose drop was refused, which a copy lent for a call reports no more
	parent       *flow         // for a closure's body, the graph of the body it is written in
	loops        []loopSpan    // the blocks of each loop, for a message: a use reached by coming back round the loop is in its next pass
	loopOf       []int         // the head of the innermost loop each block is in, or -1
	holders      []*Var        // the variables standing in the graph for temporaries and loops (newHolder), given back to spare when the graph is freed
	spare        []*Var
	outer        token.Pos // for a closure's body, where the closure begins: a variable declared before it may be used after the body
	seq          int
	back         bool         // an edge goes to a block made before its source, a loop: the passes iterate to a fixed point; without one, each block is reached from blocks made before it, and one pass in that order decides
	vars         map[*Var]int // the variables the solver numbers, kept and emptied for each body solved

	// The loans each variable holds, as a chain through the loans: the
	// first and last loan of each variable, by its number, and the loan
	// after each loan with the same holder, -1 at the ends.
	first, last, next []int

	// The solver's memory, kept with the graph: the blocks' sets, the
	// variables live where the body ends, and two sets to work in.
	words    []uint64
	exit     bitset
	scratch  bitset
	scratch2 bitset
	scratch3 bitset
}

// flows keeps the graphs for reuse across bodies and checks, since a
// body's graph is gone once it is solved.
var flows = sync.Pool{New: func() any { return new(flow) }}

// newFlow starts the graph of a body. The graphs are kept for reuse.
func (c *Checker) newFlow(outer token.Pos) *flow {
	f := flows.Get().(*flow)
	f.outer = outer
	f.cur = f.newBlock()
	return f
}

// freeFlow empties a graph and keeps it for the next body.
func (c *Checker) freeFlow(f *flow) {
	f.blocks = f.blocks[:0]
	f.loans, f.accesses, f.drops, f.copies, f.rets, f.errs = f.loans[:0], f.accesses[:0], f.drops[:0], f.copies[:0], f.rets[:0], f.errs[:0]
	f.loops, f.seq = f.loops[:0], 0
	f.deferred, f.parent, f.outside, f.held, f.behind, f.back = f.deferred[:0], nil, nil, nil, nil, false
	f.temporaries, f.slots, f.loopHolders, f.loopOf, f.goneReported = f.temporaries[:0], f.slots[:0], f.loopHolders[:0], f.loopOf[:0], f.goneReported[:0]
	f.spare, f.holders = append(f.spare, f.holders...), f.holders[:0]
	flows.Put(f)
}

// newBlock adds an empty block reached from preds.
func (f *flow) newBlock(preds ...int) int {
	n := len(f.blocks)
	if n < cap(f.blocks) {
		f.blocks = f.blocks[:n+1]
		b := &f.blocks[n]
		b.events, b.succs, b.preds = b.events[:0], b.succs[:0], b.preds[:0]
	} else {
		f.blocks = append(f.blocks, flowBlock{})
	}

	for _, p := range preds {
		f.edge(p, n)
	}

	return n
}

func (f *flow) edge(from, to int) {
	f.blocks[from].succs = append(f.blocks[from].succs, to)
	f.blocks[to].preds = append(f.blocks[to].preds, from)
	if to <= from {
		f.back = true
	}
}

// flowAdd records an event in the current block, or holds it while the
// place an assignment writes is typed. Nothing is recorded where
// control cannot reach.
func (c *Checker) flowAdd(ev flowEvent) {
	f := c.flow
	if f == nil {
		return
	}

	b := &f.blocks[f.cur]
	b.events = append(b.events, ev)
}

// flowUse records a read of v, when v could hold a borrow: a use keeps
// what its variable holds lent, and a variable whose type holds none, a
// string or an int, has nothing to keep.
func (c *Checker) flowUse(v *Var, pos token.Pos) {
	if t := v.typ; t == Typ[Invalid] || holdsBorrow(t) || isSignature(t) {
		c.flowAdd(flowEvent{kind: evUse, v: v, pos: pos})
	}
}

// flowReplacedUse records the use of v by the Drop of the value it is
// given another value in place of, at pos, which reads what it borrows.
func (c *Checker) flowReplacedUse(v *Var, pos token.Pos) {
	c.flowAdd(flowEvent{kind: evUse, v: v, pos: pos, replaced: true})
}

// flowAssign records that v, or the part path of it, is given a value,
// which lets go of what the part held. A part of a value whose borrows
// are one region holds none of its own to let go of: they are held by
// the value (regionOf).
func (c *Checker) flowAssign(v *Var, path string) {
	c.flowAdd(flowEvent{kind: evAssign, v: v, path: path})
}

// flowLoan records that b.holder holds a borrow of b.place from here.
// A place that holds borrows itself, a borrow variable or a struct with
// a borrow in it, is reached through: the holder takes what the place
// holds now, as a copy, since that is what it can reach, and what the
// place holds later is not its concern. A copy is never a deferred
// call's whole variable: defer show(t) saves t's view of what it
// borrows when the defer runs, so a write to that place, which drops
// the bytes the view sees, collides with it as with any borrow, while
// the call holds it until the function returns.
func (c *Checker) flowLoan(b borrow) {
	f := c.flow
	if f == nil {
		return
	}

	if b.holder == b.v && c.refuseSelfLoan(b, b.pos) {
		return // a value reached through itself, v.r = ref v.own, holds nothing of itself
	}

	b.hpath = regionOf(b.holder, b.hpath)                                   // held by the value the part is in, when its borrows are one region
	b.own = !b.read && !b.call && isBorrow(partType(b.holder.typ, b.hpath)) // the holder's part is this borrow

	f.loans = append(f.loans, b)
	c.flowAdd(flowEvent{kind: evLoan, i: len(f.loans) - 1})
	if b.call {
		return // lent for a call or a statement: the loan alone
	}

	switch {
	case isBorrow(b.v.typ):
		c.flowCopyOf(flowCopy{to: b.holder, from: b.v, toPath: b.hpath, flat: true, lent: true, taken: true, pos: b.pos})
	case holdsBorrow(placeType(b.place)) && isBorrow(placeType(place{b.holder, b.hpath})):
		behind, from := joinPath(b.hpath, "*"), holderPath(b.place)
		c.flowCopyOf(flowCopy{to: b.holder, from: b.v, path: from, toPath: behind, flat: !samePart(b.v, from, b.holder, behind), taken: true, pos: b.pos}) // m := mut h reaches what h holds through m: m.src = ... lets go of it
	case holdsBorrow(placeType(b.place)):
		c.flowCopyOf(flowCopy{to: b.holder, from: b.v, path: holderPath(b.place), toPath: b.hpath, flat: true, taken: true, pos: b.pos}) // the borrow is somewhere in the part, which is no borrow: what the place holds is held in the whole part, behind wherever the borrow is
	}
}

// flowCopy records that the part toPath of to takes every loan the
// part path of from has in effect here, each in the part of to that
// reaches it.
func (c *Checker) flowCopy(to, from *Var, path, toPath string, pos token.Pos) {
	c.flowCopyOf(flowCopy{to: to, from: from, path: path, toPath: toPath, pos: pos})
}

func (c *Checker) flowCopyOf(cp flowCopy) {
	f := c.flow
	if f == nil {
		return
	}

	if n := len(f.copies); n < cap(f.copies) {
		old := f.copies[:n+1][n]
		cp.pairs, cp.reached = old.pairs[:0], old.reached[:0] // the lists of a copy of a graph freed before, kept for reuse as the graph's lists are
	}

	f.copies = append(f.copies, cp)
	c.flowAdd(flowEvent{kind: evCopy, i: len(f.copies) - 1})
}

// flowThrough records a store through a borrow, m itself or its part
// prefix, into the part path of m, which holds a "*" where the borrow is
// passed through: each place the borrow points to takes what was
// stored.
func (c *Checker) flowThrough(m *Var, prefix, path string, pos token.Pos) {
	f := c.flow
	if f == nil {
		return
	}

	c.flowCopyOf(flowCopy{to: m, from: m, path: regionOf(m, path), toPath: prefix, through: true, pos: pos})
}

// flowDeferred records that what a deferred call borrows is held until
// the function returns, by a holder of its own, which it returns.
func (c *Checker) flowDeferred(pos token.Pos) *Var {
	f := c.flow
	if f == nil {
		return nil
	}

	v := NewVar(pos, "", Typ[Invalid])
	f.deferred = append(f.deferred, v)
	return v
}

// flowDrop records the drop of v at pos, for the reason why; runs says
// the variable's Drop may read what it borrows, a use of it.
func (c *Checker) flowDrop(v *Var, pos token.Pos, why dropWhy, runs bool) {
	f := c.flow
	f.seq++
	f.drops = append(f.drops, flowDrop{v: v, pos: pos, why: why, seq: f.seq, runs: runs})
	c.flowAdd(flowEvent{kind: evDrop, v: v, i: len(f.drops) - 1})
}

// flowAccess records an access to the place p, made by e at pos.
func (c *Checker) flowAccess(e ast.Expr, p place, what access, pos token.Pos) {
	f := c.flow
	if f == nil {
		return
	}

	for i := len(f.accesses) - 1; i >= 0 && f.accesses[i].pos >= pos; i-- { // a call's arguments come after its receiver
		if a := &f.accesses[i]; a.pos == pos && a.p.v == p.v && a.block == f.cur && (!onlyReads(what) || onlyReads(a.what)) {
			a.gone = true // one access seen twice, as a receiver is read before the arguments and lent after them: the later one stands, unless it only reads what the earlier changed or lent mut; one per arm of a match is each arm's own
			break
		}
	}

	f.seq++
	f.accesses = append(f.accesses, flowAccess{e: e, p: p, what: what, pos: pos, seq: f.seq, block: f.cur})
	c.flowAdd(flowEvent{kind: evAccess, i: len(f.accesses) - 1})
}

// onlyReads reports whether an access only reads the place: a read or a ref
// borrow, which another ref borrow may stand beside.
func onlyReads(what access) bool { return what == readAccess || what == refAccess }

// flowReturn records a borrow returned out of v, of its part part.
func (c *Checker) flowReturn(v *Var, pos token.Pos, part returnedPart) {
	f := c.flow
	if f == nil {
		return
	}

	f.seq++
	f.rets = append(f.rets, flowReturn{v, pos, f.seq, part})
	c.flowAdd(flowEvent{kind: evReturn, i: len(f.rets) - 1})
}

// dropsHere reports whether v is dropped where its scope ends: a
// variable of the body, not a field, a package variable or one the
// checker stands in for.
func dropsHere(v *Var) bool { return !v.field && !v.global && v.pos != token.NoPos }

// dropRuns reports whether dropping a value of type t reads what it
// holds: a type with a Drop method that holds a borrow.
func dropRuns(t Type) bool { return holdsBorrow(t) && dropReads(t) }

// holdsTemporary records that the holder v stands for a temporary,
// which a returned borrow may not be of.
func (c *Checker) holdsTemporary(v *Var) { c.flow.temporaries = append(c.flow.temporaries, v) }

// holdsSlot records that the holder v of a temporary stands for a mut
// view's header, a slot of the function, which is dropped when the
// function returns.
func (c *Checker) holdsSlot(v *Var) { c.flow.slots = append(c.flow.slots, v) }

// temporaryEnd says where the temporary the holder v stands for is
// dropped, for a message.
func (c *Checker) temporaryEnd(v *Var) string {
	if slices.Contains(c.flow.slots, v) {
		return "when the function returns"
	}

	return "when its statement ends"
}

// newHolder makes a variable standing in the graph for what no variable
// of the program holds, a temporary's or a loop's borrows, assigned at
// pos.
func (c *Checker) newHolder(pos token.Pos, name string) *Var {
	f := c.flow
	var v *Var
	if n := len(f.spare); n > 0 { // a holder of a graph freed before, which nothing names once its graph is
		v, f.spare = f.spare[n-1], f.spare[:n-1]
		*v = Var{object: object{name: name, typ: Typ[Invalid], pos: pos}}
	} else {
		v = NewVar(pos, name, Typ[Invalid])
	}

	f.holders = append(f.holders, v)
	c.flowAssign(v, "")
	return v
}

// loopLoan lends the place p to the range loop whose holder is holder,
// for every pass, at pos.
func (c *Checker) loopLoan(holder *Var, p place, mut bool, pos token.Pos) {
	c.flowLoan(borrow{holder: holder, place: p, mut: mut, pos: pos, loop: true})
}

// withoutDeref is the path without the * that ends it: the place a
// borrow read through it is of.
func withoutDeref(path string) string { return strings.TrimSuffix(strings.TrimSuffix(path, "*"), ".") }

func (s bitset) has(i int) bool { return s[i/64]&(1<<(i%64)) != 0 }
func (s bitset) set(i int)      { s[i/64] |= 1 << (i % 64) }
func (s bitset) del(i int)      { s[i/64] &^= 1 << (i % 64) }

// union adds t to s and reports whether s grew.
func (s bitset) union(t bitset) bool {
	grew := false
	for i, w := range t {
		if s[i]|w != s[i] {
			s[i] |= w
			grew = true
		}
	}

	return grew
}

// each calls f for every member, in order.
func (s bitset) each(f func(int) bool) {
	for i, w := range s {
		for w != 0 {
			j := bits.TrailingZeros64(w)
			if !f(i*64 + j) {
				return
			}

			w &^= 1 << j
		}
	}
}

// varIndex numbers v among the variables of the graph.
func (f *flow) varIndex(v *Var) int {
	if i, ok := f.vars[v]; ok {
		return i
	}

	i := len(f.vars)
	f.vars[v] = i
	f.first, f.last = append(f.first, -1), append(f.last, -1)
	return i
}

// hold links the loan i into the chain of the loans its holder holds,
// after the ones there.
func (f *flow) hold(i int) {
	h := f.varIndex(f.loans[i].holder)
	for len(f.next) <= i {
		f.next = append(f.next, -1)
	}

	f.next[i] = -1
	if f.last[h] < 0 {
		f.first[h] = i
	} else {
		f.next[f.last[h]] = i
	}

	f.last[h] = i
}

// heldFirst returns the first loan v holds, or -1; the next follow
// through next.
func (f *flow) heldFirst(v *Var) int {
	if i, ok := f.vars[v]; ok {
		return f.first[i]
	}

	return -1
}

// solve runs the passes over the graph of the body just read, leaving
// what collides in the graph's errors.
func (c *Checker) solve() {
	f := c.flow
	if len(f.loans) == 0 && len(f.rets) == 0 && len(f.copies) == 0 {
		return // no variable holds a borrow and none is returned: nothing to decide
	}

	if f.vars == nil {
		f.vars = make(map[*Var]int)
	} else {
		clear(f.vars)
	}

	f.first, f.last, f.next = f.first[:0], f.last[:0], f.next[:0]
	for bi := range f.blocks {
		for _, ev := range f.blocks[bi].events {
			if ev.v != nil {
				f.varIndex(ev.v)
			}
		}
	}

	for i := range f.loans {
		f.varIndex(f.loans[i].v)
		f.hold(i)
	}

	c.copyLoans()
	nv, nl := (len(f.vars)+63)/64, (len(f.loans)+63)/64
	ns := max(nv, nl)
	need := len(f.blocks)*(4*nv+2*nl) + nv + 3*ns + nl
	if cap(f.words) < need {
		f.words = make([]uint64, need)
	}

	words := f.words[:need]
	clear(words)
	take := func(n int) []uint64 {
		w := words[:n:n]
		words = words[n:]
		return w
	}

	f.exit, f.scratch, f.scratch2, f.scratch3 = take(nv), take(ns), take(ns), take(ns)
	for bi := range f.blocks {
		b := &f.blocks[bi]
		b.liveIn, b.liveOut, b.gone, b.goneOut = take(nv), take(nv), take(nv), take(nv)
		b.in, b.out = take(nl), take(nl)
	}

	for v, i := range f.vars {
		if c.liveAtExit(v) {
			f.exit.set(i)
		}
	}

	c.liveness()
	c.forwards()
	c.checkFlow(take(nl))
}

// eachFlowError calls report with each error the body's graph found, in
// the order the pass met what they are about, two accesses at one
// position being one seen twice, as the operand of a borrow is read and
// then lent: the later, more specific message wins. A borrow kept past
// a drop, by its holder and by a call lent what the holder holds, is
// one refusal too: the one naming its holder wins; a mut view stored in a parameter is one,
// named by the owner of what it lends; and a return is one, by the
// first of the ways it reaches what it may not give out.
func (c *Checker) eachFlowError(report func(flowError)) {
	f := c.flow
	slices.SortStableFunc(f.errs, func(a, b flowError) int { return a.seq - b.seq })
	for i, e := range f.errs {
		if i+1 < len(f.errs) && e.access && f.errs[i+1].access && f.errs[i+1].pos == e.pos {
			continue
		}

		if e.kept && e.lent && c.heldKept(e.seq) || e.temporary && c.storedOwner(e, i) || e.returned && i > 0 && f.errs[i-1].returned && f.errs[i-1].seq == e.seq && f.errs[i-1].pos == e.pos {
			continue
		}

		report(e)
	}
}

// storedOwner reports whether the store e, the i-th refusal, of a
// temporary's borrow into a parameter is refused already: for what the
// temporary lends, whose owner the message names, or for another
// temporary the stored value may be, v of one view or of the next.
func (c *Checker) storedOwner(e flowError, i int) bool {
	for j, o := range c.flow.errs {
		if o.stored == e.stored && o.pos == e.pos && (!o.temporary || j < i) {
			return true
		}
	}

	return false
}

// heldKept reports whether a refusal of a borrow kept past the drop seq
// names the holder that keeps it.
func (c *Checker) heldKept(seq int) bool {
	for _, e := range c.flow.errs {
		if e.seq == seq && e.held {
			return true
		}
	}

	return false
}

// liveAtExit reports whether v outlives the body: a variable from
// outside a closure, which may be used after the closure's body, and
// the holder of what a deferred call borrows, which runs as the
// function returns.
func (c *Checker) liveAtExit(v *Var) bool {
	f := c.flow
	if v.pos == token.NoPos || v.global {
		return false
	}

	return f.outer != token.NoPos && v.pos < f.outer || slices.Contains(f.deferred, v)
}

// copyLoans makes the loans the copies give, until no copy has a source
// loan without its new loan: a plain copy gives its new holder a loan
// of each place the source's part may hold; a store through a borrow
// variable gives each place the variable points to a loan of each
// place stored through it.
func (c *Checker) copyLoans() {
	f := c.flow
	for grew := true; grew; {
		grew = false
		for ci := range f.copies {
			cp := &f.copies[ci]
			srcs := f.heldFirst(cp.from)
			for a := srcs; a >= 0; a = f.next[a] {
				la := f.loans[a]
				if cp.through {
					if strings.Contains(la.hpath, "*") || !la.mut || !pathWithin(cp.toPath, la.hpath) { // a mut loan of where the borrow points, held at it or in a part that holds it, which is all a store can go through, among them a mut borrow held as what a place behind the borrow holds, which may be where it points; not one stored through it
						continue
					}

					for b := srcs; b >= 0; b = f.next[b] {
						lb := f.loans[b]
						star := strings.Index(lb.hpath, "*")
						if star < 0 || lb.pos != cp.pos || !pathWithin(lb.hpath, cp.path) || lb.v == cp.from || f.outside[lb.v] == cp.from || lb.v == la.v || lb.mut && !HoldsMutBorrow(placeType(la.place)) { // and a mut borrow goes only where there is one to hold: a value of ref borrows alone takes none
							continue // only what this store put there, every other store having its copy of its own; what the variable held of itself already, l.text = l.title, stays where it was; and a loan of the target itself, which says where the borrow points, is nothing stored in it
						}

						if _, ok := cp.pairOf(a, b); ok {
							continue // made on an earlier round
						}

						rest := strings.TrimPrefix(lb.hpath[star+1:], ".")
						nb := borrow{holder: la.v, place: lb.place, mut: lb.mut, pos: lb.pos, hpath: starredPath(la.v, joinPath(la.path, rest)), lent: lb.lent, read: lb.read}
						dst, made := c.copyPair(cp, a, b, nb)
						grew = made || grew
						if made && strings.Contains(nb.hpath, "*") && !slices.Contains(cp.reached, dst) {
							cp.reached = append(cp.reached, dst) // what the store reached is behind another borrow: it goes on through it, once for each loan it reached
						}
					}

					continue
				}

				hpath := cp.toPath
				switch {
				case pathWithin(la.hpath, cp.path): // the loan is in the part copied: it keeps its place under the new part, g = h with h.src lent puts it in g.src
					if !cp.flat {
						hpath = joinPath(cp.toPath, strings.TrimPrefix(strings.TrimPrefix(la.hpath, cp.path), "."))
					}
				case pathWithin(cp.path, la.hpath): // a part of what the loan covers is copied
					if la.own && pathWithin(cp.path, joinPath(la.hpath, "*")) {
						// what a borrow points at is copied, x := *r or y := r.s: r's own borrow of the place is not what x holds; any other loan held there may be what r points at holds, and is copied
						if rest := c.behindOf(la.v); rest != nil { // behind a parameter's borrow, or a captured variable's, is the caller's value, which nothing here saw being given what it holds: what is read out of it is the caller's still
							_, made := c.copyPair(cp, a, -1, borrow{holder: cp.to, place: place{rest, ""}, pos: cp.pos, hpath: cp.toPath, lent: cp.lent || la.lent, call: cp.call})
							grew = made || grew
						}

						continue
					}
				default:
					continue
				}

				_, made := c.copyPair(cp, a, -1, borrow{holder: cp.to, place: la.place, mut: la.mut, pos: cp.pos, hpath: hpath, loop: la.loop, variable: la.variable, lent: cp.lent || la.lent, read: la.read, call: cp.call, own: la.own && !cp.flat})
				grew = made || grew
			}

			for i := 0; i < len(cp.reached); i++ { // the list grows as each step reaches further
				grew = c.throughOn(cp, cp.reached[i]) || grew
			}
		}
	}
}

// throughOn takes the store of the copy cp one step through the borrow
// the loan d, which the store made, is held behind: d is held in its
// holder's part behind a borrow there, b.items[0].name with the element
// a mut borrow, so each mut loan of the holder where that borrow is, or
// in a part that holds it, gives the place it is of a loan of what d is
// of, as the store through the first borrow gave d. A loan it makes
// behind a further borrow joins cp.reached, and copyLoans takes it the
// next step, each pair made once, so that the steps are part of the
// fixed point and cost what the pairs they make cost. Each pair is of
// cp, made in order, so that it is in effect where the store is.
func (c *Checker) throughOn(cp *flowCopy, d int) bool {
	f := c.flow
	ld := f.loans[d]
	star := strings.Index(ld.hpath, "*")
	prefix, rest := strings.TrimSuffix(ld.hpath[:star], "."), strings.TrimPrefix(ld.hpath[star+1:], ".")
	grew := false
	for a := f.heldFirst(ld.holder); a >= 0; a = f.next[a] {
		la := f.loans[a]
		if strings.Contains(la.hpath, "*") || !la.mut || !pathWithin(prefix, la.hpath) {
			continue // as at the first borrow: a mut loan of where the borrow points, held at it or in a part that holds it
		}

		if ld.v == la.v {
			continue // a loan of the target itself, which says where the borrow points, is nothing stored in it
		}

		if _, ok := cp.pairOf(a, d); ok {
			continue // made on an earlier round
		}

		nb := borrow{holder: la.v, place: ld.place, mut: ld.mut, pos: ld.pos, hpath: starredPath(la.v, joinPath(la.path, rest)), lent: ld.lent, read: ld.read}
		dst, made := c.copyPair(cp, a, d, nb)
		grew = made || grew
		if made && strings.Contains(nb.hpath, "*") && !slices.Contains(cp.reached, dst) {
			cp.reached = append(cp.reached, dst)
		}
	}

	return grew
}

// copyPair records that the copy cp makes the loan nb from the loans a
// and b, making nb unless the copy made it already, and returns the
// loan, -1 when none is made, and whether the pair is new.
func (c *Checker) copyPair(cp *flowCopy, a, b int, nb borrow) (int, bool) {
	f := c.flow
	if dst, ok := cp.pairOf(a, b); ok {
		return dst, false
	}

	if nb.holder == nb.v {
		if !cp.taken {
			c.refuseSelfBorrow(cp, nb)
		}

		return -1, false // a variable reached through itself, cur = mut m.next where m borrowed cur, holds nothing of itself
	}

	nb.hpath = regionOf(nb.holder, nb.hpath)

	if through, parts := strings.Count(nb.hpath, "*"), pathParts(nb.hpath); through > pathLimit || parts > partsLimit {
		if !cp.tooDeep {
			cp.tooDeep = true
			deep := strconv.Itoa(pathLimit) + " borrows"
			if through <= pathLimit {
				deep = strconv.Itoa(partsLimit) + " parts"
			}

			c.flow.errs = append(c.flow.errs, flowError{seq: c.flow.seq, pos: cp.pos, msg: "cannot follow a borrow of " + nb.v.name + " in " + nb.holder.name + ": it would be held through more than " + deep + " of " + nb.holder.name + "; keep a borrow of a part nearer its top"})
		}

		return -1, false
	}

	key := keyOf(nb) // the same loan in every way, its flags among them, or none is merged
	dst := -1
	if cp.loanAt != nil {
		if d, ok := cp.loanAt[key]; ok {
			dst = d
		}
	} else {
		for _, p := range cp.pairs {
			if keyOf(f.loans[p[2]]) == key {
				dst = p[2]
				break
			}
		}
	}

	if dst < 0 {
		f.loans = append(f.loans, nb)
		dst = len(f.loans) - 1
		f.varIndex(nb.v)
		f.hold(dst)
	}

	cp.pairs = append(cp.pairs, [3]int{a, b, dst})
	switch {
	case cp.pairAt != nil:
		cp.pairAt[[2]int{a, b}] = len(cp.pairs) - 1
		cp.loanAt[key] = dst
	case len(cp.pairs) >= pairsIndexed: // many: index them all from here on
		cp.pairAt = make(map[[2]int]int, 2*len(cp.pairs))
		cp.loanAt = make(map[loanKey]int, 2*len(cp.pairs))
		for i, p := range cp.pairs {
			cp.pairAt[[2]int{p[0], p[1]}] = i
			cp.loanAt[keyOf(f.loans[p[2]])] = p[2]
		}
	}

	return dst, true
}

// liveness finds, backwards, the variables live where each block
// begins and ends: those some path from there reaches a use of before
// it is given another value or dropped.
func (c *Checker) liveness() {
	f := c.flow
	for changed := true; changed; {
		changed = false
		for bi := len(f.blocks) - 1; bi >= 0; bi-- {
			b := &f.blocks[bi]
			out := bitset(b.liveOut)
			if len(b.succs) == 0 {
				out.union(f.exit)
			}

			for _, s := range b.succs {
				out.union(f.blocks[s].liveIn)
			}

			live := f.scratch[:len(out)]
			copy(live, out)
			for i := len(b.events) - 1; i >= 0; i-- {
				c.liveStep(live, b.events[i])
			}

			if bitset(b.liveIn).union(live) {
				changed = true
			}
		}

		changed = changed && f.back
	}
}

// liveStep takes the live set after ev to the one before it. A drop
// ends a variable; one whose Drop may read what it borrows uses it.
func (c *Checker) liveStep(live bitset, ev flowEvent) {
	f := c.flow
	switch ev.kind {
	case evUse:
		live.set(f.vars[ev.v])
	case evAssign:
		if ev.path == "" {
			live.del(f.vars[ev.v])
		}
	case evDrop:
		live.del(f.vars[ev.v])
		if f.drops[ev.i].runs {
			live.set(f.vars[ev.v])
		}
	}
}

// forwards finds the loans in effect where each block begins and ends,
// those some path from where they were made reaches with their holder,
// or the part of it they are in, given no other value on the way; and
// the variables that may be dropped there.
func (c *Checker) forwards() {
	f := c.flow
	for changed := true; changed; {
		changed = false
		for bi := range f.blocks {
			b := &f.blocks[bi]
			in, gone := bitset(b.in), bitset(b.gone)
			for _, p := range b.preds {
				in.union(f.blocks[p].out)
				gone.union(f.blocks[p].goneOut)
			}

			cur, dropped := f.scratch[:len(in)], f.scratch2[:len(gone)]
			copy(cur, in)
			copy(dropped, gone)
			for _, ev := range b.events {
				c.forwardStep(cur, dropped, ev)
			}

			if bitset(b.out).union(cur) {
				changed = true
			}

			if bitset(b.goneOut).union(dropped) {
				changed = true
			}
		}

		changed = changed && f.back
	}
}

// forwardStep takes the loans in effect and the variables dropped
// before ev to those after it. A drop leaves what the variable holds in
// effect: a value copied out of its block holds it still.
func (c *Checker) forwardStep(in, dropped bitset, ev flowEvent) {
	f := c.flow
	switch ev.kind {
	case evLoan:
		in.set(ev.i)
	case evCopy:
		cp := &f.copies[ev.i]
		if cp.through {
			c.throughEnds(cp, in)
		}

		for _, p := range cp.pairs {
			if in.has(p[0]) && (p[1] < 0 || in.has(p[1])) {
				in.set(p[2])
			}
		}
	case evAssign:
		for i := f.heldFirst(ev.v); i >= 0; i = f.next[i] {
			if pathWithin(f.loans[i].hpath, ev.path) {
				in.del(i)
			}
		}

		if ev.path == "" {
			dropped.del(f.vars[ev.v])
		}
	case evDrop:
		dropped.set(f.vars[ev.v])
	}
}

// throughEnds lets go of what the place a store through a borrow writes
// held before, m.src = ref z with m := mut h ends h's hold on what src
// held, when the borrow has one place it may point to here; pointing to
// one of several, m = mut h2 on some path, it may leave each as it was.
func (c *Checker) throughEnds(cp *flowCopy, in bitset) {
	f := c.flow
	target := -1
	for i := f.heldFirst(cp.from); i >= 0; i = f.next[i] {
		if b := &f.loans[i]; in.has(i) && b.hpath == cp.toPath && !strings.Contains(b.hpath, "*") {
			if target >= 0 {
				return
			}

			target = i
		}
	}

	if target < 0 {
		return
	}

	la := &f.loans[target]
	rest := strings.TrimPrefix(cp.path[strings.Index(cp.path, "*")+1:], ".")
	part := joinPath(la.place.path, rest)
	for i := f.heldFirst(la.v); i >= 0; i = f.next[i] {
		if pathWithin(f.loans[i].hpath, part) {
			in.del(i)
		}
	}
}

// pathWithin reports whether the part p of a variable is the part q or
// inside it; every part is inside the whole, "".
func pathWithin(p, q string) bool {
	return q == "" || p == q || len(p) > len(q) && p[:len(q)] == q && p[len(q)] == '.'
}

// joinPath writes the part q of the part p of a variable.
func joinPath(p, q string) string {
	switch {
	case p == "":
		return q
	case q == "":
		return p
	}

	return p + "." + q
}

// pathParts returns the number of parts of the path p, 0 for the whole.
func pathParts(p string) int {
	if p == "" {
		return 0
	}

	return strings.Count(p, ".") + 1
}

// checkFlow walks each block with what the passes found and checks
// every access, drop, new loan and return against the loans live where
// it is. Few events need the live set, so it is computed for those.
func (c *Checker) checkFlow(reported bitset) {
	f := c.flow
	for bi := range f.blocks {
		b := &f.blocks[bi]
		in, dropped := f.scratch[:len(b.in)], f.scratch3[:len(b.gone)]
		copy(in, b.in)
		copy(dropped, b.gone)
		for i, ev := range b.events {
			switch ev.kind {
			case evAccess:
				if a := &f.accesses[ev.i]; !a.gone && c.collidesAny(in, a.p, a.what) {
					c.checkAccess(a, in, c.liveAfter(bi, i), bi, i)
				}
			case evDrop:
				if d := &f.drops[ev.i]; c.lendsAny(in, d.v) {
					c.checkDrop(d, in, c.liveAfter(bi, i), reported, bi, i)
				}
			case evLoan:
				c.checkGone(ev.i, dropped, reported)
				c.checkEscape(ev.i, reported)
			case evCopy:
				for _, p := range f.copies[ev.i].pairs {
					if in.has(p[0]) && (p[1] < 0 || in.has(p[1])) {
						if f.copies[ev.i].call && slices.Contains(f.goneReported, f.loans[p[2]].v) {
							continue // lent for a call, of a variable a keeping of it was already refused for
						}

						c.checkGone(p[2], dropped, reported)
						c.checkEscape(p[2], reported)
					}
				}
			case evReturn:
				r := f.rets[ev.i]
				c.followReturn(r.v, r.part, r.pos, r.seq, in, nil)
			}

			c.forwardStep(in, dropped, ev)
		}
	}
}

// collidesAny reports whether a loan in effect collides with an access
// to p, and lendsAny whether one lends v: whether the event needs the
// live set at all.
func (c *Checker) collidesAny(in bitset, p place, what access) bool {
	f := c.flow
	found := false
	in.each(func(li int) bool {
		found = f.loans[li].collides(p, what)
		return !found
	})

	return found
}

func (c *Checker) lendsAny(in bitset, v *Var) bool {
	f := c.flow
	found := false
	in.each(func(li int) bool {
		found = f.loans[li].v == v
		return !found
	})

	return found
}

// checkGone reports a loan made of a variable that may already be
// dropped: a borrow a block's value carries out of the block it
// borrows, { t := "b".Clone(); ref t }. A borrow variable is a
// pointer, whose owner is elsewhere.
func (c *Checker) checkGone(li int, dropped, reported bitset) {
	f := c.flow
	b := &f.loans[li]
	if reported.has(li) || isBorrow(b.v.typ) && !b.variable || !dropped.has(f.vars[b.v]) {
		return
	}

	reported.set(li)
	f.goneReported = append(f.goneReported, b.v)
	for _, d := range f.drops {
		if d.v == b.v {
			f.errs = append(f.errs, flowError{seq: d.seq, pos: b.pos, msg: "cannot keep a borrow of " + b.v.name + ": " + b.v.name + " is dropped" + dropWhere(d.why) + c.lineCol(d.pos), kept: true, lent: b.call})
			return
		}
	}
}

// checkEscape reports a borrow stored where its function cannot follow
// it: into what the caller owns behind a parameter, of anything but
// that same place, l.text = name with l a mut parameter; or, from a
// closure's body, into a variable outside it, of anything. Neither a
// signature nor a closure can say the place now borrows it, so the
// caller or the closure's maker would not keep it alive.
func (c *Checker) checkEscape(li int, reported bitset) {
	f := c.flow
	b := &f.loans[li]
	if reported.has(li) || b.call {
		return
	}

	what := b.v.name
	if param := f.outside[b.v]; param != nil {
		what = param.name
	}

	if param := f.outside[b.holder]; param != nil && f.outside[b.v] != param && !c.fromOutside(param) {
		reported.set(li)
		why, temporary := param.name+" is the caller's, and a signature cannot say that it borrows "+what, slices.Contains(f.temporaries, b.v)
		if temporary {
			why = what + " is a mut view, whose header lives in this function, and " + param.name + " is the caller's"
		}

		f.errs = append(f.errs, flowError{seq: f.seq, pos: b.pos, msg: "cannot store a borrow of " + what + " in " + param.name + ": " + why, stored: param, temporary: temporary})
		return
	}

	holder := b.holder
	if v := f.outside[holder]; v != nil {
		holder = v // what a captured variable that is a borrow points at: the store went through it
	}

	if c.fromOutside(holder) && f.outside[b.v] != holder { // whatever the borrow is of, but what the variable held already, and however the store reaches it: an assignment, a Push, a call that stores or a borrow of it
		reported.set(li)
		f.errs = append(f.errs, flowError{seq: f.seq, pos: b.pos, msg: "cannot store a borrow in " + holder.name + " from inside a closure: " + holder.name + " is declared outside it, and what the closure borrows ends with each call"})
	}
}

// fromOutside reports whether v is a variable the closure being checked
// captures: one declared before it, in a body around it.
func (c *Checker) fromOutside(v *Var) bool {
	f := c.flow
	return f.outer != token.NoPos && v.pos != token.NoPos && v.pos < f.outer && !v.global && !c.isParam(v)
}

// refuseSelfBorrow reports the copy cp storing nb, a borrow of a place
// of its own holder, in that holder, v.r = ref v.own: a value would
// borrow its own data, which changes or goes with the value while the
// borrow is kept. A holder that is a borrow reaches its places through
// it, behind what it points at: cur = mut cur.next walks a chain, and
// stores nothing of cur's own, unless cur is a borrowed parameter,
// whose places are the caller's value. A borrow read out of the place,
// v.r = v.r, is what the value held already. Each copy is reported
// once.
func (c *Checker) refuseSelfBorrow(cp *flowCopy, nb borrow) {
	if !cp.selfStored && c.refuseSelfLoan(nb, cp.pos) {
		cp.selfStored = true
	}
}

// refuseSelfLoan reports the loan nb, of a place of its own holder, at
// pos, and reports whether it did: a value may not borrow its own data,
// and a borrowed parameter may not keep a borrow of what the caller
// owns behind it; a borrow read out of the place is what the value held
// already, and a borrow variable reaches its places through what it
// points at.
func (c *Checker) refuseSelfLoan(nb borrow, pos token.Pos) bool {
	if nb.read {
		return false
	}

	own := !isBorrow(nb.holder.typ)
	if !own && !(strings.Contains(nb.hpath, "*") && c.isBorrowedParam(nb.holder)) {
		return false
	}

	at := joinPath(nb.holder.name, nb.place.path)
	msg := "cannot store a borrow of " + at + " in " + nb.holder.name + ": " + nb.holder.name + " is the caller's, which may change or free " + at + " while the borrow is kept"
	if own {
		msg = "cannot store a borrow of " + at + " in " + nb.holder.name + ": a value cannot borrow its own data, which changes or goes with it"
	}

	c.flow.errs = append(c.flow.errs, flowError{seq: c.flow.seq, pos: pos, msg: msg})
	return true
}

// isBorrowedParam reports whether v is a parameter of the function being
// checked that is a borrow, whose places are the caller's.
func (c *Checker) isBorrowedParam(v *Var) bool {
	return isBorrow(v.typ) && c.isParam(v)
}

// flowParams gives each parameter that carries a borrow a borrow of what
// the caller owns behind it, a variable of its own standing for it, so
// that a store reaching the caller's places is seen however it gets
// there: through a copy, a literal or a field. What the caller's value
// holds in turn, read out through the parameter, is stood for as well
// (behindOf), so that it is known for the caller's. What reaches the
// caller's places is followed where it has a way out of the body: when
// a parameter is lent mut, which a store goes through; when the result
// holds a borrow and a parameter is not one the function may return a
// borrow of, a method's beside its receiver, which a return would give
// the caller; in a closure, whose parameters are its caller's too; and
// in a body that keeps a trait's word.
func (c *Checker) flowParams(sig *Signature) {
	f := c.flow
	if f == nil || sig == nil || !(c.hasMutParam(sig) || returnsNotSource(sig) || f.outer != token.NoPos || c.keepsWord()) {
		return // a declaration's values have no parameters
	}

	for i := -1; i < len(sig.params); i++ {
		p := sig.recv
		if i >= 0 {
			p = sig.params[i]
		}

		if p == nil {
			continue
		}

		c.standFor(p)
		if c.keepsWord() {
			c.flowHeld(p)
		}
	}
}

// returnsNotSource reports whether sig returns a value that holds a
// borrow while its receiver or a parameter holds one the function may
// not return: what is read out of that one must then be known for it
// wherever in the body it goes.
func returnsNotSource(sig *Signature) bool {
	if !holdsBorrow(sig.results) {
		return false
	}

	if sig.recv != nil && holdsBorrow(sig.recv.typ) && mayReturn(sig, sig.recv) != sourceMay {
		return true
	}

	for _, p := range sig.params {
		if holdsBorrow(p.typ) && mayReturn(sig, p) != sourceMay {
			return true
		}
	}

	return false
}

// flowCaptures gives each variable a closure's body captures what a
// parameter is given, a variable standing for what it holds where the
// closure is made: the closure's maker owns it as a caller owns what is
// behind a parameter, so a store of it into another captured variable,
// by an Extend of one into the other as by an assignment, is seen.
func (c *Checker) flowCaptures(vars []*Var) {
	f := c.flow
	if f == nil || f.outer == token.NoPos {
		return
	}

	for _, v := range vars {
		if v.pos != token.NoPos && v.pos < f.outer && !v.global && !c.isParam(v) && holdsBorrow(v.typ) {
			c.standFor(v)
		}
	}
}

// standFor gives the variable p, a parameter or a variable a closure
// captures, a variable of its own standing for what is behind each
// borrow it carries; what that holds in turn is stood for where a read
// goes through it (behindOf).
func (c *Checker) standFor(p *Var) {
	f := c.flow
	stand := func(path string, mut bool) {
		if f.outside == nil {
			f.outside = make(map[*Var]*Var)
		}

		o := NewVar(p.pos, p.name, Typ[Invalid])
		f.outside[o] = p
		c.flowLoan(borrow{holder: p, place: place{o, ""}, mut: mut, pos: p.pos, hpath: path}) // in the field that carries it: w.h = mut local lets go of the caller's
	}

	borrowPaths(p.typ, "", stand)
}

// behindOf returns the variable standing for what is behind o, a
// variable that stands for what a parameter or a captured variable
// borrows, and nil for any other: the caller's value there holds
// borrows no one here saw stored, so a slice's element or a field read
// out through the borrow, at any depth, is held as the caller's, and
// goes into no other parameter. What is behind that is the same.
func (c *Checker) behindOf(o *Var) *Var {
	f := c.flow
	p := f.outside[o]
	if p == nil {
		return nil
	}

	if rest := f.behind[o]; rest != nil {
		return rest
	}

	if f.behind == nil {
		f.behind = make(map[*Var]*Var)
	}

	rest := NewVar(p.pos, p.name, Typ[Invalid])
	f.outside[rest] = p
	f.behind[o], f.behind[rest] = rest, rest
	if c.keepsWord() {
		if f.held == nil {
			f.held = make(map[*Var]bool)
		}

		f.held[rest] = true // stored behind the parameter: the parameter's to give, as a trait's word has it
	}

	return rest
}

// borrowPaths calls f with the part of a value of type t that is or
// carries a borrow, and whether it is mut: each struct field on its
// own, the whole of anything else borrowIn looks into.
func borrowPaths(t Type, path string, f func(path string, mut bool)) {
	switch u := t.(type) {
	case *Named:
		if holdsBorrow(u) {
			borrowPaths(u.Underlying(), path, f)
		}

		return
	case *Struct:
		for _, fld := range u.fields {
			borrowPaths(fld.typ, joinPath(path, fld.name), f)
		}

		return
	}

	if mut, ok := borrowIn(t); ok {
		f(path, mut)
	}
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

// liveAfter computes the variables live just after the event ei of
// block bi, backwards from the block's end, in the second scratch set.
func (c *Checker) liveAfter(bi, ei int) bitset {
	f := c.flow
	b := &f.blocks[bi]
	live := f.scratch2[:len(b.liveOut)]
	copy(live, b.liveOut)
	if len(b.succs) == 0 {
		live.union(f.exit)
	}

	for i := len(b.events) - 1; i > ei; i-- {
		c.liveStep(live, b.events[i])
	}

	return live
}

// holderText names a loan's holder for a message: "" for a holder no
// variable is, a call's, which a message names by where it lent.
func (c *Checker) holderText(b *borrow) string {
	switch {
	case b.loop, c.flow != nil && slices.Contains(c.flow.loopHolders, b.holder): // a loop's holder has no name, and holds what it copies from what it ranges over
		return "the range loop"
	case c.flow != nil && slices.Contains(c.flow.deferred, b.holder):
		return "the deferred call"
	}

	return b.holder.name
}

// useText writes the use that keeps the loan b live, found from the
// event ei of block bi, for a message: one reached by coming back round
// a loop is in its next pass, wherever it stands in the source, and one
// reached straight on is not, though it stands before, as the place an
// assignment writes, reached after its value.
func (c *Checker) useText(b *borrow, bi, ei int) string {
	use, by, again := c.findUse(b, bi, ei)
	switch {
	case slices.Contains(c.flow.deferred, b.holder):
		return ", and the deferred call runs when the function returns"
	case use == token.NoPos && c.liveAtExit(b.holder):
		if by := c.holderText(b); by != "" {
			return ", and " + by + " outlives the closure"
		}

		return ", and the borrow outlives the closure"
	case use == token.NoPos:
		return ""
	case by == usedByDrop:
		return ", used when " + b.holder.name + " is dropped at " + c.lineCol(use) + ", by its Drop"
	case by == usedByReplaced:
		return ", used when " + b.holder.name + " is given another value at " + c.lineCol(use) + ", by the Drop of the one it had"
	case again:
		return ", used in the next pass of the loop at " + c.lineCol(use)
	}

	return ", used at " + c.lineCol(use)
}

// checkAccess reports an access that collides with a loan live where
// it is made: the first such loan.
func (c *Checker) checkAccess(a *flowAccess, in, live bitset, bi, ei int) {
	f := c.flow
	in.each(func(li int) bool {
		b := &f.loans[li]
		if !b.collides(a.p, a.what) || !c.loanLive(li, live, bi, ei) {
			return true
		}

		msg := c.collision(a.e, a.p, a.what, b)
		if !b.call {
			msg += c.useText(b, bi, ei)
		}

		f.errs = append(f.errs, flowError{seq: a.seq, pos: a.pos, msg: msg, access: true})
		return false
	})
}

// checkDrop reports a loan of a variable dropped here that is live: a
// borrow kept past its owner's end, once for each loan.
func (c *Checker) checkDrop(d *flowDrop, in, live bitset, reported bitset, bi, ei int) {
	f := c.flow
	in.each(func(li int) bool {
		b := &f.loans[li]
		if b.v != d.v || b.holder == d.v || reported.has(li) || !c.loanLive(li, live, bi, ei) {
			return true
		}

		if isBorrow(d.v.typ) && !b.variable {
			return true // a borrow variable is a pointer: what is lent through it is its owner's, which lives on; a closure that reads the variable itself does not
		}

		if d.why == dropExit && slices.Contains(f.deferred, b.holder) {
			return true // a deferred call runs before the drop of what it borrows, which is declared before it
		}

		reported.set(li)
		f.goneReported = append(f.goneReported, d.v)
		in := ""
		if by := c.holderText(b); by != "" {
			in = " in " + by
		}

		msg := "cannot keep a borrow of " + d.v.name + in + ": " + d.v.name + " is dropped" + dropWhere(d.why) + c.lineCol(d.pos)
		f.errs = append(f.errs, flowError{seq: d.seq, pos: b.pos, msg: msg + c.useText(b, bi, ei), kept: true, held: true})
		return true
	})
}

// loanLive reports whether the loan li, in effect just after the event
// ei of block bi, is live: whether its holder is, and for a loan held in
// a part of its holder, whether some path reaches a use of the holder
// before that part is given another value, so that c.r = grow(mut a)
// lets go of what c.r held before grow lends a. What reaches a place
// through a holder copied the holder's loans when it did, so the
// holder's own liveness and the part's are all there is. A holder that
// outlives the body is live whatever its parts are given.
func (c *Checker) loanLive(li int, live bitset, bi, ei int) bool {
	f := c.flow
	b := &f.loans[li]
	if !live.has(f.vars[b.holder]) {
		return false
	}

	if b.hpath == "" || b.loop || c.liveAtExit(b.holder) {
		return true
	}

	use, _, _ := c.firstUse(b.holder, b.hpath, bi, ei)
	return use != token.NoPos
}

// findUse finds the first use of the loan b's holder that some path
// from just after the event ei of block bi reaches before the holder
// is given another value or dropped, how it uses the holder, and
// whether it is in a loop's next pass; none for a range loop, whose
// use is its next pass. It runs only for a message.
func (c *Checker) findUse(b *borrow, bi, ei int) (token.Pos, useKind, bool) {
	if b.loop {
		return token.NoPos, usedPlainly, false
	}

	return c.firstUse(b.holder, b.hpath, bi, ei)
}

// firstUse finds the first use of v some path from just after the event
// ei of block bi reaches before v, or its part part when part is not
// the whole, "", is given another value, or v is dropped, how it uses
// v, and whether it is in a loop's next pass: the
// path came back round a loop, to a block made no later than the one it
// left, and the use is among that loop's blocks. A use after the loop,
// or in the pass of an outer loop, is reached straight on.
func (c *Checker) firstUse(v *Var, part string, bi, ei int) (token.Pos, useKind, bool) {
	f := c.flow
	seen := make([]bool, len(f.blocks))
	type at struct {
		block, from int
		loop        int // the loop the path last came back round, or -1
	}
	queue := []at{{bi, ei + 1, -1}}
	for len(queue) > 0 {
		q := queue[0]
		queue = queue[1:]
		blk := &f.blocks[q.block]
		stop := false
		for _, ev := range blk.events[q.from:] {
			if ev.v != v {
				continue
			}

			switch {
			case ev.kind == evUse && ev.replaced:
				return ev.pos, usedByReplaced, f.inLoop(q.loop, q.block)
			case ev.kind == evUse:
				return ev.pos, usedPlainly, f.inLoop(q.loop, q.block)
			case ev.kind == evDrop && f.drops[ev.i].runs:
				return f.drops[ev.i].pos, usedByDrop, f.inLoop(q.loop, q.block)
			case ev.kind == evDrop, ev.kind == evAssign && pathWithin(part, ev.path):
				stop = true
			}

			if stop {
				break
			}
		}

		if stop {
			continue
		}

		for _, s := range blk.succs {
			if !seen[s] {
				seen[s] = true
				loop := q.loop
				if s <= q.block && f.isHead(s) { // a block may be made before one that goes on to it: only an edge to a head goes round
					loop = f.loopAround(s, q.block)
				}

				queue = append(queue, at{s, 0, loop})
			}
		}
	}

	return token.NoPos, usedPlainly, false
}

// isHead reports whether block b is the head of a loop, where its passes
// begin.
func (f *flow) isHead(b int) bool {
	return slices.ContainsFunc(f.loops, func(l loopSpan) bool { return l.head == b })
}

// loopAround returns the loop whose head the edge from the block from
// goes back to, or -1: an edge to a block that is not a head goes on,
// not round.
func (f *flow) loopAround(to, from int) int {
	for i, l := range f.loops {
		if l.head == to {
			return i
		}
	}

	return -1
}

// inLoop reports whether the block b is among the blocks of the loop
// loop, none for -1.
func (f *flow) inLoop(loop, b int) bool {
	if loop < 0 {
		return false
	}

	for h := b; h >= 0; h = f.loopOf[h] { // the block itself, its head, and the heads around it
		if h == f.loops[loop].head {
			return true
		}
	}

	return false
}
