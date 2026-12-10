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

// The borrow pass over the form: the graph of flow.go built from the
// form's blocks, with the instructions as its events, solved once the
// form is read. A temporary whose value is or holds a borrow
// has a holder of its own in the graph where the order matters: a borrow
// made into a temporary, lent for the call that takes it or until its
// statement drops it; a value a call or a statement with several values
// takes, lent its sources while the temporary is used; a value carried
// out of a variable its statement stores, holding what it lends before
// any store; and a temporary a binding is taken from. Any other value
// says what it lends where it is stored, by its expression, so that
// what a variable holds is decided in the form's order.

// A storedFrom says where the value a store puts in its place comes
// from, which decides how what the value lends is followed.
type storedFrom uint8

const (
	storedValue storedFrom = iota // a value made here, or a place read whole
	storedPart                    // a part of a temporary, an element ranged over or what a pattern binds
	storedApart                   // a part of a place a pattern takes apart
)

// borrowPasses keeps the scratch of the borrow pass for reuse across
// bodies and checkers, as the lowering's and the graphs are kept.
var borrowPasses = sync.Pool{New: func() any { return new(formBorrows) }}

// freePasses gives the scratch of the two passes over the form back for
// reuse, with nothing of the package in it.
func (c *Checker) freePasses() {
	if m := c.moves; m != nil {
		m.c, m.f = nil, nil
		movePasses.Put(m)
		c.moves = nil
	}

	if m := c.borrowPass; m != nil {
		m.checker, m.form, m.defsFor, m.denied = nil, nil, nil, nil
		clear(m.holders)
		if len(m.names) > cacheMax {
			clear(m.names)
		}
		borrowPasses.Put(m)
		c.borrowPass = nil
	}

	if p := c.regionPass; p != nil {
		p.release()
		regionPasses.Put(p)
		c.regionPass = nil
	}
}

// formGraphs, when a test sets it, is given each pass once its graph is
// solved, for the test to print the graph and the pass's table.
var formGraphs func(*formBorrows)

// besideRegions, when a test sets it, is given each body this pass has
// checked with what it refused and what the pass over regions refuses of
// the same body, for the test to compare the two.
var besideRegions func(c *Checker, f *Form, refused []string, regions *regionPass)

// A formBorrows is the pass over one form, kept with the checker and
// reused across bodies.
type formBorrows struct {
	checker *Checker
	form    *Form
	refused int               // the temporary of a mut borrow the ref rule refused, which the call it is given to says nothing more of
	denied  ast.Expr          // the place that borrow was written of, which the store replace makes of it says nothing more of
	moved   Operand           // the place the step before moved, which the move pass refuses when a borrow reaches it
	holders []*Var            // per temporary, the holder standing for it in the graph when it is or holds a borrow, or is bound from; nil otherwise
	marked  []bool            // per temporary, whether its holder is marked as a temporary's
	carried []bool            // per temporary, whether its holder holds what the value, carried, lent where it was made: what follows the value reads the holder
	at      int               // the instruction whose operands are being read: the one stepped, or the one a value followed was made by
	name    []byte            // scratch for the fields a place is named by
	names   map[string]string // the fields names made so far, one string each

	// Where each temporary is made, for following what a value lends
	// (formlends.go): built for defsFor when first asked, the first
	// instruction making each temporary and the next making the same
	// one after each instruction, and the temporaries being followed.
	defsFor   *Form
	firstDef  []int
	nextDef   []int
	following []int
	lent      []lentPlace // what the value last followed lends

	fieldNames []string // scratch for the fields a struct literal's operands are given to
	seenNamed  []*Named // scratch for the named types canHold has looked into
}

// formBorrows runs the borrow pass over f, the form of a body of
// signature sig, for a closure beginning at outer, then the passes of
// the closures written in the body under its graph, reporting what they
// refuse.
func (c *Checker) formBorrows(f *Form, sig *Signature, outer token.Pos) {
	saved, outerSig := c.flow, c.sig
	reported := len(c.errors)
	c.flow, c.sig = c.newFlow(outer), sig // the recorders decide by the body's own signature: a closure's parameters are its own
	if outer != token.NoPos {
		c.flow.parent = saved // a closure's body sees what the variables of the body around it hold
	}

	m := c.borrowPass
	if m == nil {
		m = borrowPasses.Get().(*formBorrows)
		m.checker = c
		c.borrowPass = m
	}

	m.form, m.defsFor = f, nil // a form's scratch is reused for the next body: its index is built again
	m.moved, m.refused, m.denied = Temp(NoTemp), NoTemp, nil
	m.holders = slices.Grow(m.holders[:0], len(f.Temps))[:len(f.Temps)]
	clear(m.holders)
	m.marked = slices.Grow(m.marked[:0], len(f.Temps))[:len(f.Temps)]
	clear(m.marked)
	m.carried = slices.Grow(m.carried[:0], len(f.Temps))[:len(f.Temps)]
	clear(m.carried)
	fl := c.flow
	for range f.Blocks[1:] {
		fl.newBlock()
	}

	fl.loopOf = slices.Grow(fl.loopOf[:0], len(f.Blocks))
	for b := range f.Blocks {
		for _, s := range f.Blocks[b].Succs {
			fl.edge(b, s)
		}

		fl.loopOf = append(fl.loopOf, f.Blocks[b].Loop)
		if f.Blocks[b].Head {
			fl.loops = append(fl.loops, loopSpan{head: b})
		}
	}

	c.flowParams(sig)
	c.flowCaptures(f.Vars)
	for _, b := range f.order { // what control cannot reach is not checked
		fl.cur = b
		for i := f.Blocks[b].From; i < f.Blocks[b].To; i++ {
			m.at = i
			m.step(&f.Instrs[i])
		}
	}

	c.solve()
	if formGraphs != nil {
		formGraphs(m) // a test reads the graph before it is freed
	}

	m.keptUses()
	c.eachFlowError(func(e flowError) { c.errorf(e.pos, e.msg) })
	if besideRegions != nil {
		var refused []string
		for _, e := range c.errors[reported:] {
			refused = append(refused, e.Error())
		}

		besideRegions(c, f, refused, c.checkRegions(f, sig, m))
	}

	for _, cf := range f.closures { // a closure written in this body: its graph sees this one as its parent
		c.formBorrows(cf.form, cf.sig, cf.pos)
	}

	if outer == token.NoPos {
		clear(c.heldClosures)
	}

	c.freeFlow(c.flow)
	c.flow, c.sig = saved, outerSig
}

// step records the events of one instruction.
func (m *formBorrows) step(in *Instr) {
	c, f := m.checker, m.form
	if m.writesThroughRef(in) {
		return
	}

	switch in.Op {
	case OpRead:
		if in.Capture {
			return // a closure's capture: the closure's making is the access
		}

		p, kind, _ := m.placeOf(in.Place)
		if kind == notPlace {
			if in.Place.Temp != NoTemp && m.holders[in.Place.Temp] == nil {
				m.made(in.Place, in.Pos) // a value chosen by an if or a match, read where its arms join: made here
			}

			m.use(in.Place, in.Pos)
			return
		}

		c.flowUse(p.v, basePos(in.Expr)) // a use keeps what the variable holds lent
		what := readAccess
		if in.Mut {
			what = mutAccess // an arm's bindings reach the place through a mut borrow
		}

		c.access(in.Expr, p, what, in.Expr.Pos())
	case OpMove:
		if in.Capture {
			return
		}

		if p, kind, _ := m.placeOf(in.Place); kind == placeOwned {
			c.flowUse(p.v, basePos(in.Expr)) // what the value holds goes with it: a use of what the variable holds, as a read is
			c.access(in.Expr, p, moveAccess, in.Expr.Pos())
		} else {
			m.use(in.Place, in.Pos)
		}
	case OpBorrow:
		if !in.Capture {
			m.borrowed(in)
		}
	case OpMake, OpCall:
		if lit := funcLitOf(in.Expr); lit != nil && in.Op == OpMake {
			c.closureAccesses(lit) // where the closure is made; a send names the literal again, as a call
		}

		m.uses(in.Args, in.Pos)
		m.made(in.To, in.Pos)
		if call, ok := in.Expr.(*ast.CallExpr); ok && in.Op == OpCall && (m.refused == NoTemp || !slices.Contains(in.Args, Temp(m.refused))) {
			m.stores(call, in.Args)
		}
	case OpStore:
		m.store(in)
		if !in.Place.IsTemp() {
			if v := f.Vars[in.Place.Var]; reachesBorrow(v.typ, nil) { // most variables hold no mut borrow of a value that holds a borrow, and are asked no more
				m.tiedAt(v, starredPath(v, in.Place.Path), in.Pos) // the value stored into was given a borrow: what its mut borrows point at take what it holds
			}
		}
		if in.To.IsValue() && !f.Temps[in.To.Temp].Carried {
			m.use(in.To, in.Pos) // after the store's access, which what a value lent for the statement still collides with; a carried value is held until the store copies it
		}
	case OpDrop:
		if in.Place.IsTemp() {
			m.dropTemp(in.Place.Temp, in.Pos, in.why)
			return
		}

		m.dropVar(f.Vars[in.Place.Var], in.Pos, in.why)
	case OpLeave:
		for _, a := range in.Args {
			if a.IsTemp() {
				m.dropTemp(a.Temp, in.Pos, in.why)
			} else {
				m.dropVar(f.Vars[a.Var], in.Pos, in.why)
			}
		}
	case OpDefer:
		m.uses(in.Args, in.Pos)
		if call, ok := in.Expr.(*ast.CallExpr); ok {
			if holder := c.flowDeferred(in.Pos); holder != nil {
				rest := make([]operand, len(call.Args)) // the variadic arguments, as the typing left them: one it refused has no type
				for i, a := range call.Args {
					if c.info.Types[a] != nil {
						rest[i].mode = value
					}
				}

				recv := len(in.Args) - len(call.Args) // the receiver's operand comes first, when there is one
				c.deferHolds(holder, call, c.calledBy(call).sig, rest, in.Pos, func(i int) ast.Expr {
					if j := recv + i; j >= 0 && j < len(in.Args) {
						return m.partOfTemporary(in.Args[j])
					}

					return nil
				})
			}
		}
	case OpReturn:
		m.uses(in.Args, in.Pos)
		m.returned(in)
	}
}

// keptUses checks each closure value the body puts where a closure that
// borrows may not go, from the loans before the use: stored, sent or
// spawned, it is refused here; given to a parameter its callee may keep,
// it is refused at the package's end, when what the callee keeps is
// known (keepCalls).
func (m *formBorrows) keptUses() {
	c := m.checker
	for _, k := range m.form.kept {
		op := c.valueOf(k.expr)
		if k.param == nil {
			c.cannotBe(op, k.how, k.pos)
		} else if what := c.borrowsWhat(op, k.pos); what != "" {
			c.keepCalls = append(c.keepCalls, keepCall{k.param, k.callee, what, k.pos}) // refused at the package's end, when what the callee keeps is known
		}
	}
}

// valueOf is the value of e as an operand, with the type the typing
// gave it.
func (c *Checker) valueOf(e ast.Expr) operand {
	return operand{mode: value, typ: c.info.Types[e], expr: e}
}

// returned checks what the returned value lets out of the function: a
// borrow must come from the function's source,
// followed through the loans in effect at the return, and a closure
// that borrows cannot leave. The value a ? returns is the function's
// own result, which lets nothing out that its expression's type did
// not say.
func (m *formBorrows) returned(in *Instr) {
	if _, try := in.Expr.(*ast.TryExpr); try {
		return
	}

	c := m.checker
	op := c.valueOf(in.Expr)
	if len(c.keptParams(op)) > 0 {
		return // a parameter returned: what the function keeps, checked at its calls by the typing
	}

	pos := in.Expr.Pos()
	if isSignature(op.typ) {
		c.cannotBe(op, "returned", pos)
		return
	}

	if !holdsBorrow(c.sig.results) || len(in.Args) == 0 {
		return
	}

	if tmp := m.lends(in.Args[0]); tmp != NoTemp {
		c.errorf(pos, "cannot return a borrow of a temporary: "+temporaryText(m.form.Temps[tmp].Expr)+" is dropped "+m.droppedWhere(tmp))
		return
	}

	for _, lp := range m.lent {
		if lp.carried() {
			c.sourcePlace(place{m.holders[lp.place.Temp], ""}, placeOwned, false, pos) // what the value's holder took where the value was made
			continue
		}

		p, kind, _ := m.placeOf(lp.place)
		if kind == placeOwned && m.throughBorrow(lp.place) {
			kind = placeBorrowed // a field's borrow on the way, rb.b.s with b a borrow: what it points at, not the local
		}

		c.sourcePlace(p, kind, lp.lent, pos)
	}
}

// borrowed records a borrow made into a temporary: the access to the
// place, and the temporary's holder, lent the place for the call that
// takes it or until the statement drops it; for a range loop, lent for
// every pass, read at the start of each. A borrow of a part of a
// temporary, or of what a value made here lends, is held by nothing of
// its own: the loop's holder lends what the value lends.
func (m *formBorrows) borrowed(in *Instr) {
	c := m.checker
	t := &m.form.Temps[in.To.Temp]
	p, kind, _ := m.placeOf(in.Place)
	if kind == notPlace {
		m.use(in.Place, in.Pos)
		if !t.Loop {
			return
		}

		h := m.holder(in.To, in.Pos, "")
		c.sources(m.form.Temps[in.Place.Temp].Expr, func(src ast.Expr, _, _ bool) {
			if p, kind := through(c.placeOf(src)); kind != notPlace {
				c.loopLoan(h, p, in.Mut, in.Pos)
			}
		})

		m.eachPass(h, in.Pos)
		return
	}

	c.flowUse(p.v, basePos(in.Expr)) // what the variable holds is reached through the borrow, a use of it as a read is
	h := m.holder(in.To, in.Pos, t.Named)
	if t.Slot { // the header's slot written again, as a variable assigned: refused while an earlier borrow of it is used, unless the borrow of what the view slices is refused for it there
		c.access(t.Expr, place{h, ""}, writeAccess, in.Expr.Pos())
	}

	c.access(in.Expr, p, borrowAccess(in.Mut), in.Expr.Pos())
	if t.Loop {
		p, _ = through(p, kind)
		c.loopLoan(h, p, in.Mut, in.Pos)
		m.eachPass(h, in.Pos)
		return
	}

	if t.Named == "" && (t.Given || t.Carried) { // taken by a call or a statement: it holds what the place holds now, as a variable given it would, lent for the call alone, so that a later argument changing what it points at collides
		f := c.flow
		loans, copies := len(f.loans), len(f.copies)
		if !m.readOut(h, in, p, kind) {
			c.flowLoan(borrow{holder: h, place: p, mut: in.Mut, pos: in.Pos})
		}

		for i := loans; i < len(f.loans); i++ {
			f.loans[i].call = true
		}

		for i := copies; i < len(f.copies); i++ {
			f.copies[i].call = true
		}

		return
	}

	c.flowLoan(borrow{holder: h, place: p, mut: in.Mut, pos: in.Pos, call: t.Named == ""}) // a construct's holder is named in a message; a borrow lent for a call is not
}

// readOut records that h, the holder of the borrow temporary in makes,
// holds what the place p holds, and reports whether it did: a ref
// borrow held in a part of a value, a field or an element, lent again
// as ref is that borrow read out, a copy of it, as a binding of it is,
// so the value it is in stays free, xs.Push(xs[0]) lending xs to Push
// alone, and what the borrow points at stays lent for the call.
func (m *formBorrows) readOut(h *Var, in *Instr, p place, kind placeKind) bool {
	if in.Mut || in.Place.Path == "" || !m.isRef(in.Place) {
		return false
	}

	switch kind {
	case placeOwned, placeBorrowed:
		m.checker.derivePlace(h, "", false, p, kind, true, false, in.Pos)
		return true
	case placeIndexed:
		return m.checker.copyElement(h, "", p, in.Pos)
	}

	return false
}

// writesThroughRef refuses a step that would change what a ref borrow
// reaches, all the way down, a mut borrow or an owned pointer held among
// it included: a store to a place reached through a ref, a mut borrow of
// one, and a mut borrow of one stored into a place that holds it mut, a
// pattern's binding or a range's piece. Every construct that writes or
// lends mut, an assignment, a method or a call that takes mut, a range or
// a pattern that binds mut, is one of these steps, so the rule is kept
// here once, whatever form the program writes it in; a move out of such
// a place, the last way to take a mut borrow from behind a ref, is the
// move pass's, which refuses every move out through a borrow. It reports
// whether it refused the step.
func (m *formBorrows) writesThroughRef(in *Instr) bool {
	moved := m.moved
	m.moved = Temp(NoTemp)
	if in.Op == OpMove {
		m.moved = in.Place
	}

	var message string
	switch {
	case in.Op == OpStore && m.throughRef(in.Place):
		message = "cannot assign to " + m.textOf(in, in.Place) + " through a ref " + m.throughWhat(in)
	case in.Op == OpBorrow && in.Mut && (m.throughRef(in.Place) || !in.Capture && m.isRef(in.Place)): // a place a ref reaches, or a ref variable lent again as mut, which is a borrow of what it points at
		message = "cannot borrow " + m.textOf(in, in.Place) + " as mut through a ref " + m.throughWhat(in)
	case in.Op == OpStore && in.To != moved && (!in.To.IsTemp() || in.To.Path != "") && m.throughRef(in.To) && isMut(m.operandType(in.Place)): // a place, a variable or a part of a temporary, given by value and not moved, which the move pass refuses
		message = "cannot give " + m.textOf(in, in.Place) + " a mut borrow reached through a ref borrow"
	default:
		return false
	}

	if in.Op == OpBorrow {
		m.refused, m.denied = in.To.Temp, in.Expr
	} else if m.denied != nil && in.Expr == m.denied {
		return true // replace(mut r.f, v) through a ref: the mut borrow was refused, and the store it makes of the same place, written once, with it
	}

	m.checker.errorf(in.Pos, message)
	return true
}

// throughRef reports whether the place o is reached through a ref
// borrow: some part of its path steps into what a ref points at.
func (m *formBorrows) throughRef(o Operand) bool {
	return reachedThrough(m.rootType(o), o.Path)
}

// isRef reports whether the place o holds a ref borrow.
func (m *formBorrows) isRef(o Operand) bool {
	r, ok := m.operandType(o).(*Ref)
	return ok && !r.mut
}

// operandType is the type of the place or temporary o; nil when it is
// not known.
func (m *formBorrows) operandType(o Operand) Type {
	return partType(m.rootType(o), o.Path)
}

// rootType is the type of the variable or temporary o names, before its
// path.
func (m *formBorrows) rootType(o Operand) Type {
	switch {
	case !o.IsTemp():
		return m.form.Vars[o.Var].typ
	case o.Temp != NoTemp && o.Temp < len(m.form.Temps):
		return m.form.Temps[o.Temp].Type
	}

	return nil
}

// throughWhat names what the step's place is reached through, for a
// message: the method's receiver, or a borrow.
func (m *formBorrows) throughWhat(in *Instr) string {
	if in.Expr == nil {
		return "borrow"
	}

	return m.checker.throughWhat(in.Expr)
}

// textOf is what a message calls the place o of the step in: the
// expression the step comes from, or the place's variable and path.
func (m *formBorrows) textOf(in *Instr, o Operand) string {
	if in.Expr != nil {
		return exprText(in.Expr)
	}

	if o.IsTemp() {
		return "a value"
	}

	return joinPath(m.form.Vars[o.Var].name, o.Path)
}

// placeOf is the place an operand names as the graph names one, the
// variable and its fields up to the first element, how it is
// reached, owned, through a borrow or through an element, and the type
// of the value at the end of the path. A borrow in a field is a part of
// the owned value, which the store's rule reaches through; only a
// variable that is a borrow reaches its places through a borrow. The
// parts a pattern names are no fields: a binding holds what the whole
// lends.
func (m *formBorrows) placeOf(o Operand) (place, placeKind, Type) {
	if o.IsTemp() {
		return place{}, notPlace, nil
	}

	v := m.form.Vars[o.Var]
	kind, t := placeOwned, v.typ
	fields := o.Path
	if i := strings.Index(fields, "[]"); i >= 0 {
		fields = strings.TrimSuffix(fields[:i], ".") // the graph names a place up to its first element
	}

	plain := !strings.ContainsAny(fields, "*?") // the fields alone: the path itself names them
	named := m.name[:0]
	for path := o.Path; path != ""; {
		part, rest, _ := strings.Cut(path, ".")
		path = rest
		switch {
		case part == "*":
			if _, ok := t.(*Ref); ok && kind == placeOwned && len(named) == 0 {
				kind = placeBorrowed
			}
		case part == "[]":
			kind = placeIndexed
		case part[0] == '?':
			t = nil // the parts a pattern names are no fields: a binding holds what the whole lends
			continue
		case kind != placeIndexed && !plain:
			if len(named) > 0 {
				named = append(named, '.')
			}

			named = append(named, part...)
		}

		t = stepType(t, part)
	}

	m.name = named
	if !plain {
		fields = m.nameOfFields(named)
	}

	return place{v, fields}, kind, t
}

// nameOfFields is the string of the fields named in b, made once per
// name: the places of a body are named by few names, many times.
func (m *formBorrows) nameOfFields(b []byte) string {
	if s, ok := m.names[string(b)]; ok {
		return s
	}

	if m.names == nil {
		m.names = make(map[string]string)
	}

	s := string(b)
	m.names[s] = s
	return s
}

// root is the operand a pattern's part is bound from: the operand
// without the parts the pattern names.
func root(o Operand) Operand {
	if i := strings.Index(o.Path, "?"); i >= 0 {
		o.Path = strings.TrimSuffix(o.Path[:i], ".")
	}

	return o
}

// holder makes the holder standing for the temporary t in the graph,
// assigned where it is made.
func (m *formBorrows) holder(t Operand, pos token.Pos, name string) *Var {
	h := m.checker.newHolder(pos, name)
	m.holders[t.Temp] = h
	return h
}

// use records that the temporary o, or the temporary a part of it is
// reached from, is used here, when it has a holder.
func (m *formBorrows) use(o Operand, pos token.Pos) {
	if o.IsValue() {
		if h := m.holders[o.Temp]; h != nil {
			m.checker.flowUse(h, pos)
		}
	}
}

func (m *formBorrows) uses(args []Operand, pos token.Pos) {
	for _, a := range args {
		m.use(a, pos)
	}
}

// eachPass records that the loop whose head the block being written
// goes to reads its holder h at the start of each pass, as the loop
// walks what it holds.
func (m *formBorrows) eachPass(h *Var, pos token.Pos) {
	fl := m.checker.flow
	fl.loopHolders = append(fl.loopHolders, h) // named the range loop in a message
	for _, s := range m.form.Blocks[fl.cur].Succs {
		if m.form.Blocks[s].Head {
			cur := fl.cur
			fl.cur = s
			m.checker.flowUse(h, pos)
			fl.cur = cur
			return
		}
	}
}

// made gives the temporary t, filled by a make, a call or the arms of
// an if or a match, a holder of what its value lends, when the value is
// or holds a borrow and a call or a statement with several values takes
// it, or it is carried, or a binding is taken from a part of it. A value
// taken by a call lends each source where the source stands, which the
// instruction that lends it accessed; a carried value holds what it
// lends where the place is stored; a literal, a tuple, a variant or a
// closure holds what its parts lend. The loans live while the temporary
// is used, as the loans lent for a call do.
func (m *formBorrows) made(t Operand, pos token.Pos) {
	if t.Temp == NoTemp {
		return
	}

	c, info := m.checker, &m.form.Temps[t.Temp]
	e := info.Expr
	lends := (info.Given || info.Carried) && info.Type != nil && (holdsBorrow(info.Type) || isSignature(info.Type))
	tie := info.Type != nil && ties(info.Type) && !m.storedNext(t) // a mut borrow of a value that holds a borrow, in a value made here: tied whoever takes it, a call, a method on it or its Drop; one stored into a variable is tied there
	if !info.Bound && !lends && !tie {
		return // stored, taken apart or dropped: a value lends its sources only where a call or a statement with several values takes it, and a store says what it lends
	}

	h := m.holder(t, pos, m.nameOf(info))
	if !lends && !tie {
		m.markTemporary(t.Temp, h) // bound from, holding nothing of its own: a borrow of it returned is of a temporary
		return
	}

	f := c.flow
	first, firstCopy := len(f.loans), len(f.copies)
	switch {
	case isFuncLit(e) || isSignature(info.Type):
		c.holdValue(h, "", info.Type, e, pos) // a closure holds what it captures
	case info.Carried:
		m.holdMade(h, "", info.Type, t, pos) // what a variable the value is stored in would hold
		m.carried[t.Temp] = true
	default:
		m.lends(t) // what the value lends, followed on the form; each place was accessed where it is lent, as the borrow made there
		for _, lp := range m.lent {
			m.holdLent(h, "", info.Type, lp, pos)
		}
	}

	if tie {
		m.tied(h, "", info.Type, pos)
	}

	for i := first; i < len(f.loans); i++ {
		if f.loans[i].holder == h {
			f.loans[i].call = true // lent for a call or a statement, held by no variable
		}
	}

	for i := firstCopy; i < len(f.copies); i++ {
		if f.copies[i].to == h {
			f.copies[i].call = true // what a borrow variable given to the call holds, lent for the call as well
		}
	}
}

// storedNext reports whether the temporary t, made by the instruction
// being stepped, is next stored whole into a variable's place or made
// part of a larger value, a literal or a variant, which is tied in its
// turn: the first instruction after it, in its block, that names it.
func (m *formBorrows) storedNext(t Operand) bool {
	to := len(m.form.Instrs)
	for _, blk := range m.form.Blocks {
		if blk.From <= m.at && m.at < blk.To {
			to = blk.To
			break
		}
	}

	named := func(o Operand) bool { return o.IsValue() && o.Temp == t.Temp }
	for i := m.at + 1; i < to; i++ {
		in := &m.form.Instrs[i]
		switch {
		case in.Op == OpStore && in.To == t:
			return !in.Place.IsTemp()
		case in.Op == OpMake && slices.Contains(in.Args, t):
			return !isBorrow(m.form.Temps[in.To.Temp].Type) // held by the value made of it; a borrow made of it, mut f(), holds nothing of it
		case named(in.To) || named(in.Place) || slices.ContainsFunc(in.Args, named):
			return false
		}
	}

	return false
}

// funcLitOf is the closure e is, or nil.
func funcLitOf(e ast.Expr) *ast.FuncLit {
	lit, _ := unparen(e).(*ast.FuncLit)
	return lit
}

// nameOf names a temporary's holder for a message: a temporary a
// binding is taken from by the expression whose value it holds; the
// holder of a value lent for a call is named by nothing.
func (m *formBorrows) nameOf(t *TempInfo) string {
	if t.Bound {
		return exprText(unparen(t.Expr))
	}

	return ""
}

// stores records what a call stores where its callee says: Push, Insert
// and Extend put their argument in the receiver, and a generic call puts
// what one argument holds into another lent mut. Whatever else a callee
// does with a value it is given, it stores in it nothing but what the
// value held, and the value's borrows are one region, tied to what its
// mut borrows point at where it was made (formregion.go): a call adds
// nothing to that.
func (m *formBorrows) stores(call *ast.CallExpr, args []Operand) {
	c := m.checker
	k := c.calledBy(call)
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok && k.sig != nil && k.sig.recv != nil && k.obj == nil {
		m.storedElement(call, sel, k.sig, args)
	}

	if _, ok := k.obj.(*Func); ok && k.sig != nil {
		m.passStores(call, args)
	}
}

// keptTemporary returns the expression of the temporary a borrow the
// i-th operand of a call keeps is of, or nil: what the value lent holds
// when lent says the parameter takes it lent, else what the value is or
// holds. What else it lends is left in m.lent.
func (m *formBorrows) keptTemporary(args []Operand, i int, lent bool) ast.Expr {
	if i >= len(args) {
		m.lent = m.lent[:0]
		return nil
	}

	tmp := NoTemp
	if lent {
		tmp = m.held(args[i])
	} else {
		tmp = m.lends(args[i])
	}

	if tmp = m.statementTemporary(tmp); tmp != NoTemp {
		return m.form.Temps[tmp].Expr
	}

	return nil
}

// statementTemporary is the first temporary a value lends that its
// statement drops, which nothing past the statement may keep, given
// tmp, the first one lends found, with the rest in m.lent; NoTemp when
// each is a mut view's header, which its block drops: what keeps one
// holds a loan of it, and the header's drop ends the loan.
func (m *formBorrows) statementTemporary(tmp int) int {
	if tmp == NoTemp || !m.form.Temps[tmp].Slot {
		return tmp
	}

	for _, lp := range m.lent {
		if t := lp.place.Temp; lp.place.IsTemp() && lp.lent && t != NoTemp && !m.form.Temps[t].Slot {
			return t
		}
	}

	return NoTemp
}

// droppedWhere says where the temporary t is dropped, for a message.
func (m *formBorrows) droppedWhere(t int) string {
	if m.form.Temps[t].Slot {
		return "when the function returns"
	}

	return "when the statement ends"
}

// storedElement records what a predeclared method that stores an
// element keeps, when the element holds a borrow: Push, Insert, Extend
// and Copy put more borrows into the slice, which then holds what each
// argument holds, as an assignment's target holds what its value does,
// so that the slice is not used past what another piece came from. The
// store adds and lets go of nothing, an element of an index not known
// here: into a slice a variable owns, into one that is an element of
// another, which stands for its elements, and through a mut borrow of
// the slice, where what the borrow points to takes it, as a store by
// index through the borrow does. A borrow of a temporary is never kept.
// args are the call's operands, the receiver first.
func (m *formBorrows) storedElement(e *ast.CallExpr, sel *ast.SelectorExpr, sig *Signature, args []Operand) {
	c := m.checker
	arg, elem := storedBy(sel.Sel.Name, sig)
	if arg < 0 || arg >= len(e.Args) || !holdsBorrow(elem) {
		return
	}

	x := e.Args[arg]
	if u, ok := unparen(x).(*ast.UnaryExpr); ok && u.Op == token.REF {
		x = u.X // the place a message names
	}

	recv, ok := m.receiverPlace(args[0])
	if !ok {
		c.errorf(x.Pos(), "cannot keep a borrow in "+exprText(sel.X)+": "+sel.Sel.Name+" stores it where the checker cannot follow it")
		return
	}

	if tmp := m.keptTemporary(args, arg+1, sel.Sel.Name == "Extend" || sel.Sel.Name == "Copy"); tmp != nil { // Extend takes the slice lent: its elements are what is kept; Push and Insert keep the borrow they are given
		c.errorf(x.Pos(), keepTemporary(tmp))
		return
	}

	p, _, _ := m.placeOf(recv)
	path := m.lentValue(recv).Path // a borrow of the slice, lent again for the call: the slice is what it points at

	t := m.operandType(Operand{Var: recv.Var, Path: path}) // the slice's own type, whose elements say how what they hold is borrowed
	starred := starredPath(p.v, path)
	if !strings.Contains(starred, "*") {
		m.holdAll(p.v, p.path, t, x.Pos()) // what the element lends, which keptTemporary followed, held by the variable's part up to its first element
		return
	}

	part, borrow := elementThrough(joinPath(starred, "[]")) // mv.Push(ref t) with mv := mut parts, as mv[0] = ref t: what the borrow points to takes it
	m.holdAll(p.v, part, t, x.Pos())
	c.flowThrough(p.v, borrow, part, x.Pos())
}

// storedBy returns the argument a predeclared method named name, of
// the signature sig, stores in its receiver, and the type of what is
// stored: the element Push and Insert are given, and the slice Extend
// and Copy are lent, each element of which is kept in the receiver; -1
// and nil for a method that stores none.
func storedBy(name string, sig *Signature) (int, Type) {
	switch name {
	case "Push":
		return 0, paramType(sig, 0)
	case "Insert":
		return 1, paramType(sig, 1)
	case "Extend", "Copy":
		if r, ok := paramType(sig, 0).(*Ref); ok {
			if s, ok := r.elem.(*Slice); ok {
				return 0, s
			}
		}
	}

	return -1, nil
}

// receiverPlace returns the place the borrow temporary o was made of, a
// call's receiver lent for the call, and whether it is a variable's
// place: a value made in the statement has none.
func (m *formBorrows) receiverPlace(o Operand) (Operand, bool) {
	if !o.IsValue() || o.Path != "" {
		return o, !o.IsTemp()
	}

	m.defsOf()
	i := m.firstDef[o.Temp]
	if i == noLend || m.nextDef[i] != noLend {
		return Operand{}, false
	}

	in := &m.form.Instrs[i]
	return in.Place, in.Op == OpBorrow && !in.Place.IsTemp()
}

// keepTemporary is the message refusing a borrow of the temporary tmp
// kept past its statement.
func keepTemporary(tmp ast.Expr) string {
	return "cannot keep a borrow of a temporary: " + temporaryText(tmp) + " is dropped when the statement ends"
}

// store records a store: the access to the place, what it lets go of,
// and what it holds once the value is in it. A store is one assignment
// wherever its value comes from, a value made here, a part of a
// temporary or a part of a place a pattern takes apart, x, n = f() as
// x = f(): only how what the value lends is followed differs.
func (m *formBorrows) store(in *Instr) {
	c := m.checker
	if in.Place.IsTemp() { // an arm's value, into the temporary of the if or the match that chooses it: what it lends is decided where the chosen value is read, or stored, by the expression
		m.usedWhereMade(in.To, "chosen by if or match, or come out of a block", in.Expr.Pos())
		return
	}

	p, kind, t := m.placeOf(in.Place)
	pos := in.Expr.Pos()
	from, whole := storedValue, Operand{}
	if r := root(in.To); in.To.IsValue() && (in.To.Path != "" || m.form.Temps[m.form.Temps[in.To.Temp].Origin].Bound) {
		from = storedPart // a part of a temporary, an element ranged over or what a pattern binds: the place holds the temporary, dropped where its statement ends, and what the value lends
	} else if !in.To.IsTemp() && r.Path != in.To.Path {
		from, whole = storedApart, r // a pattern takes a place apart: the place holds what the whole lends
		if v := m.form.Vars[r.Var]; r.Path == "" && isBorrow(v.typ) && !bindsInto(p.v.typ, partType(v.typ, in.To.Path)) {
			whole = r.sub("*") // matched through a borrow, a binding of the part's own type reads what is stored there: what the borrow points at holds it
		}
	}

	through := m.storedThrough(in.Place, p, kind)
	if kind != placeOwned || through != "" {
		c.flowUse(p.v, basePos(in.Expr)) // a store through a borrow, or into an element, reaches the place through what the variable holds, a use of it; a field of a value the variable owns is written in place, reading nothing it holds
	}

	if c.flow.outer != token.NoPos && t != nil && isSignature(t) && m.closureBorrows(in.To, pos) && c.closureStore(p, pos) {
		return // a closure's body storing a closure that borrows in a variable from outside it; a borrow stored there is refused where what the variable holds is followed, with every other way of storing one
	}

	if in.Decl {
		if from == storedValue && isSignature(p.v.typ) && !in.To.IsTemp() {
			m.usedWhereMade(in.To, "copied to another variable", pos)
		}

		c.flowAssign(p.v, "") // a declaration gives the variable its value: what it held on a loop's last pass is let go
		m.holdStored(from, p.v, "", p.v.typ, in, whole, pos)
		return
	}

	if kind == placeOwned && p.path == "" && isBorrow(p.v.typ) {
		c.access(in.Expr, p, rebindAccess, accessPos(in.Expr)) // a closure that reads it when called would see the new borrow
		c.flowAssign(p.v, "")                                  // the assignment points it somewhere else
		m.holdStored(from, p.v, "", p.v.typ, in, whole, pos)
		return
	}

	c.access(in.Expr, p, writeAccess, accessPos(in.Expr))
	starred := ""
	if t != nil && holdsBorrow(t) {
		starred = starredPath(p.v, in.Place.Path) // the store's path as the variable holds it, each borrow it goes through marked
	}

	switch {
	case kind == placeOwned && p.path == "" && isSignature(t):
		m.usedWhereMade(in.To, "assigned with =", pos)
		c.flowAssign(p.v, "")
	case kind == placeIndexed && strings.Contains(starred, "*"):
		part, borrow := elementThrough(starred) // mv[0] = ref t with mv := mut parts, mb.items[0] = ref t with mb := mut bag, b.items[0].name = ref t with the element a mut borrow, h.items[0].m.s = ref t with the elements' m one
		m.holdStored(from, p.v, part, t, in, whole, pos)
		c.flowThrough(p.v, borrow, part, pos) // what the borrow points to takes it, and lets go of nothing: an element of an index not known here
	case strings.Contains(starred, "*"):
		borrow := strings.TrimSuffix(starred[:strings.Index(starred, "*")], ".") // m.src = ref t through m := mut h, mk.m.s = ref u through mk and then k.m, *mk.m = v
		c.flowAssign(p.v, starred)                                               // the part given a value lets go of what it held
		m.holdStored(from, p.v, starred, t, in, whole, pos)
		c.flowThrough(p.v, borrow, starred, pos) // each place the borrows point to takes it, through every borrow on the path
	case t != nil && holdsBorrow(t):
		c.storeHolds(p, kind, through, t, func(part string) { m.holdStored(from, p.v, part, t, in, whole, pos) }, pos)
	}
}

// elementThrough returns, for the path of a store into an element that
// goes through a borrow, the part of the variable that holds what is
// stored and the borrow the store first goes through, whose target
// takes it and passes it on through any further borrow (throughOn):
// "*.items" and "" for mv.items[0] = r with mv a borrow, the slice
// standing for the element, whose index is not known; and the whole
// path and "items.[]" for b.items[0].name = r with the element itself a
// borrow, which the store reaches through.
func elementThrough(path string) (part, borrow string) {
	star := strings.Index(path, "*")
	borrow = strings.TrimSuffix(path[:star], ".")
	if i := strings.Index(path, "[]"); i > strings.LastIndex(path, "*") {
		return strings.TrimSuffix(path[:i], "."), borrow
	}

	return path, borrow
}

// storedThrough returns the part of the place p, the variable's own
// value reached as kind, that is a borrow the store into o goes
// through, or "": a borrow field the path continues past, w.m.src
// through w.m, or one the path dereferences, *h.r through h.r, whose
// store changes what h.r points at and not h.r.
func (m *formBorrows) storedThrough(o Operand, p place, kind placeKind) string {
	if kind != placeOwned {
		return ""
	}

	if prefix := refPrefix(p); prefix != "" {
		return prefix
	}

	if i := strings.Index(o.Path, "*"); i > 0 {
		if fields := strings.TrimSuffix(o.Path[:i], "."); fields == p.path && isBorrow(placeType(place{p.v, fields})) {
			return fields
		}
	}

	return ""
}

// holdStored records that the part path of v, of type t, holds what the
// value the store in puts there lends, followed as from says it comes:
// a part of a temporary by what the binding holds, a statement's
// temporary among it held, and its drop ending the binding's use; a
// part of a place a pattern takes apart by what the place whole lends;
// any other value by its own expression.
func (m *formBorrows) holdStored(from storedFrom, v *Var, path string, t Type, in *Instr, whole Operand, pos token.Pos) {
	switch from {
	case storedPart:
		if holdsBorrow(t) {
			m.bind(v, path, t, in.To, pos)
		}
	case storedApart:
		m.holdPlace(v, path, t, whole, m.movedBefore(whole, m.at), pos)
	default:
		m.hold(v, path, t, in)
	}
}

// usedWhereMade refuses the value o, a closure that borrows, anywhere
// but where it is made: bound with :=, called, or passed straight to a
// call, how saying where it was put instead. What it borrows is then
// known where it is used, with nothing to follow.
func (m *formBorrows) usedWhereMade(o Operand, how string, pos token.Pos) {
	if m.closureBorrows(o, pos) {
		m.checker.errorf(pos, "a closure that borrows cannot be "+how+": it is used where it is made, bound with :=, called, or passed to a call")
	}
}

// closureBorrows reports whether the value o is a closure that borrows:
// one written here that captures by borrow, or a variable holding one
// before pos.
func (m *formBorrows) closureBorrows(o Operand, pos token.Pos) bool {
	c := m.checker
	switch {
	case o.IsValue():
		e := m.form.Temps[o.Temp].Expr
		return e != nil && c.closureExprBorrows(e)
	case !o.IsTemp() && o.Path == "":
		v := m.form.Vars[o.Var]
		return isSignature(v.typ) && c.heldBy(v, pos) != nil
	}

	return false
}

// hold records that the part path of v, of type t, holds what the
// value stored by in lends: what the stored temporary's holder holds,
// copied, or what the value's expression lends, or what the place read
// holds. A borrow of a temporary is refused where a variable would keep
// it.
func (m *formBorrows) hold(v *Var, path string, t Type, in *Instr) {
	c := m.checker
	if !in.To.IsTemp() {
		if from := m.form.Vars[in.To.Var]; isMut(t) && in.To.Path == "" && isMut(from.typ) {
			c.flowCopy(v, from, "", path, in.Expr.Pos()) // q := p moves a mut borrow: q holds what p held
			return
		}

		m.holdPlace(v, path, t, in.To, m.movedBefore(in.To, m.at), in.Expr.Pos())
		return
	}

	if in.To.Temp == NoTemp {
		return
	}

	h := m.holders[in.To.Temp]
	if info := &m.form.Temps[in.To.Temp]; h != nil && info.Carried {
		c.flowCopy(v, h, "", path, in.Expr.Pos()) // what the holder took as the value was made, before the statement's stores
		return
	}

	if _, ok := borrowIn(t); ok {
		if tmp := m.statementTemporary(m.lends(in.To)); tmp != NoTemp {
			c.errorf(in.Expr.Pos(), keepTemporary(m.form.Temps[tmp].Expr)) // what the value lends, followed through the instructions that make it, whatever its shape
			return
		}
	}

	m.holdMade(v, path, t, in.To, in.Expr.Pos())
}

// holdMade records that the part path of v, of type t, holds what the
// value o made here lends, followed on the form: each field of a struct
// literal in its part, any other value whole. A closure holds what it
// captures, which the closure's own checks decide by its captures.
func (m *formBorrows) holdMade(v *Var, path string, t Type, o Operand, pos token.Pos) {
	if e := m.form.Temps[o.Temp].Expr; isSignature(t) || isFuncLit(e) {
		m.checker.holdValue(v, path, t, e, pos)
		return
	}

	if fields, args, ok := m.structMade(o.Temp); ok {
		for i, a := range args {
			m.lends(a)
			m.holdAll(v, joinPath(path, fields[i]), t, pos) // l := Lexer{src: ref s}: l holds s, in its field src
		}

		return
	}

	m.lends(o)
	m.holdAll(v, path, t, pos)
}

// structMade returns the field each operand of the struct literal made
// into t is given to, and the operands, when one literal of a struct
// type makes t and each of its elements is one operand, a field named
// or written in its place.
func (m *formBorrows) structMade(t int) ([]string, []Operand, bool) {
	m.defsOf()
	i := m.firstDef[t]
	if i == noLend || m.nextDef[i] != noLend || m.form.Instrs[i].Op != OpMake {
		return nil, nil, false
	}

	in := &m.form.Instrs[i]
	lit, ok := unparen(in.Expr).(*ast.CompositeLit)
	if ok && len(in.Args) == 1 && in.Args[0].IsValue() && in.Args[0].Path == "" && m.form.Temps[in.Args[0].Temp].Expr == in.Expr {
		return m.structMade(in.Args[0].Temp) // the literal carried into a temporary of its own, before its statement's stores
	}

	if !ok || len(lit.Elts) != len(in.Args) {
		return nil, nil, false
	}

	typ := m.form.Temps[t].Type
	if typ == nil {
		return nil, nil, false
	}

	st, ok := typ.Underlying().(*Struct)
	if !ok {
		return nil, nil, false
	}

	fields := m.fieldNames[:0]
	for j, elt := range lit.Elts {
		switch elt := elt.(type) {
		case *ast.KeyValueExpr:
			key, ok := elt.Key.(*ast.Ident)
			if !ok {
				return nil, nil, false
			}

			fields = append(fields, key.Name)
		case *ast.PartsElt:
			return nil, nil, false
		default:
			if j >= len(st.fields) {
				return nil, nil, false
			}

			fields = append(fields, st.fields[j].name)
		}
	}

	m.fieldNames = fields
	return fields, in.Args, true
}

// bind records what the binding v, its part path of type t, holds of
// the part o of a value made here. Taken by value from a value the
// statement owns, it holds what the part holds. Reached through a
// borrow, a binding of the part's own type reads what is stored there
// and holds what that holds; one of a borrow of the part borrows the
// value the part is in, and holds behind its borrow what the value
// holds.
func (m *formBorrows) bind(v *Var, path string, t Type, o Operand, pos token.Pos) {
	x, through := m.borrowedOf(o.Temp)
	if !through || o.Path == "" {
		m.partLends(o)
		m.holdAll(v, path, t, pos)
		return
	}

	for x.IsValue() { // a borrow of a borrow, range ref xs: the value both reach
		y, ok := m.borrowedOf(x.Temp)
		if !ok {
			break
		}

		y.Path = joinPath(y.Path, x.Path)
		x = y
	}

	part := Operand{Var: x.Var, Temp: x.Temp, Path: joinPath(x.Path, o.Path)}
	whole := m.form.Temps[x.Temp].Type
	if !x.IsTemp() {
		whole = m.form.Vars[x.Var].typ
	}

	if !bindsInto(v.typ, partType(whole, part.Path)) {
		m.partLends(part) // a borrow read out of the part
		m.holdAll(v, path, t, pos)
		return
	}

	m.lends(Temp(o.Temp)) // the value the part is in, borrowed
	m.holdAll(v, path, t, pos)
	if x.IsValue() {
		m.lends(Temp(x.Temp)) // what the value holds, behind the binding's borrow
		m.holdAll(v, joinPath(path, "*"), t, pos)
	}
}

// holdAll records that the part path of v, of type t, holds each thing
// the value last followed lends, m.lent.
func (m *formBorrows) holdAll(v *Var, path string, t Type, pos token.Pos) {
	for _, lp := range m.lent {
		m.holdLent(v, path, t, lp, pos)
	}
}

// bindsInto reports whether a binding of type t taken from a part of
// type part borrows the part rather than holding its value: t is a
// borrow of the part's type, or the part's type is not known.
func bindsInto(t, part Type) bool {
	if part == nil {
		return true
	}

	r, ok := t.(*Ref)
	return ok && Identical(r.elem, part) && !Identical(t, part)
}

// holdLent records that the part path of v, of type t, holds one thing
// a value lends: what a carried value's holder holds; a temporary, held
// until its statement drops it; a place lent, borrowed; or a place
// read, what it holds.
func (m *formBorrows) holdLent(v *Var, path string, t Type, lp lentPlace, pos token.Pos) {
	switch {
	case lp.carried():
		m.checker.flowCopyOf(flowCopy{to: v, from: m.holders[lp.place.Temp], toPath: path, flat: true, pos: pos})
	case lp.place.IsTemp():
		m.checker.flowLoan(borrow{holder: v, place: place{m.temporaryHolder(lp.place.Temp, pos), ""}, pos: pos, hpath: path})
	case lp.lent:
		mut, ok := borrowIn(t)
		if p, kind, _ := m.placeOf(lp.place); ok && kind != notPlace {
			m.checker.derivePlace(v, path, mut && (lp.mut || lp.call), p, kind, false, false, pos) // held mut when the value holds a mut borrow and the place was lent mut, so a place lent ref beside one lent mut, (ref a, mut b), is held ref; a call's result holds what it was lent as its type says
		}
	default:
		m.holdPlace(v, path, t, lp.place, lp.moved, pos)
	}
}

// holdPlace records that the part path of v, of type t, holds what the
// place o, read as a value, lends, as derive does for a place read: a
// ref borrow the place holds is copied, any other place is borrowed; a
// place behind a * is read through the borrow, x := *r holding what r
// points at holds.
func (m *formBorrows) holdPlace(v *Var, path string, t Type, o Operand, moved bool, pos token.Pos) {
	mut, ok := borrowIn(t)
	if !ok {
		return
	}

	deref := strings.HasSuffix(o.Path, "*")
	if deref {
		o.Path = withoutDeref(o.Path)
	}

	p, kind, _ := m.placeOf(o)
	switch {
	case kind == notPlace:
	case moved: // given whole: v holds what the place held, and the place, moved from, lends nothing
		from := holderPath(p)
		m.checker.flowCopyOf(flowCopy{to: v, from: p.v, path: from, toPath: path, flat: !samePart(p.v, from, v, path), pos: pos})
	default:
		m.checker.derivePlace(v, path, mut, p, kind, true, deref, pos)
	}
}

// temporaryHolder returns the holder standing for the temporary t in
// the graph, made at pos when t has none yet and named by t's
// expression, which a message about what keeps it reads, marked as a
// temporary: a borrow of it returned is refused, and its drop, where its
// statement or for a mut view's header its block ends, ends what
// borrows it.
func (m *formBorrows) temporaryHolder(t int, pos token.Pos) *Var {
	h := m.holders[t]
	switch {
	case h == nil:
		h = m.holder(Temp(t), pos, exprText(unparen(m.form.Temps[t].Expr)))
	case h.name == "":
		h.name = exprText(unparen(m.form.Temps[t].Expr)) // made unnamed, as a borrow is, and lent now
	}

	if !m.marked[t] {
		m.markTemporary(t, h)
	}

	return h
}

// markTemporary records that h, the holder of the temporary t, stands
// for a temporary, once.
func (m *formBorrows) markTemporary(t int, h *Var) {
	m.marked[t] = true
	m.checker.holdsTemporary(h)
	if m.form.Temps[t].Slot {
		m.checker.holdsSlot(h)
	}
}

// dropTemp records the drop of the temporary t, when it has a holder. A
// borrow made here is lent until the statement drops it; a value's
// loans end with its last use, a loop's holder is read at each pass,
// and a mut view's header, which its block drops, lends while what
// keeps it is used.
func (m *formBorrows) dropTemp(t int, pos token.Pos, why dropWhy) {
	if h := m.holders[t]; h != nil {
		info := &m.form.Temps[t]
		m.checker.flowDrop(h, pos, why, isBorrow(info.Type) && !info.Loop && !info.Slot)
	}
}

// dropVar records the drop of a variable where its scope ends or a
// path leaves it, for the reason why.
func (m *formBorrows) dropVar(v *Var, pos token.Pos, why dropWhy) {
	if dropsHere(v) {
		m.checker.flowDrop(v, pos, why, dropRuns(v.typ))
	}
}
