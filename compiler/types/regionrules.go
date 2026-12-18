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

// The rules here ask nothing of how long a borrow lasts: what a ref
// reaches is not changed, nor is a package variable; a closure that
// borrows is used where it is made; and a deferred call borrows whole
// variables. The regions answer one question for them, whether a closure
// borrows, which its region says: some loan reaches it.

// A closureUse is a value of a function type put where a closure that
// borrows may not go, decided once every relation of the body is known.
// how completes the message and way says what to do in its place; param
// and callee are set for an argument, refused at the package's end when
// its callee keeps it.
type closureUse struct {
	expr    ast.Expr
	held    *Var // the variable whose value it is, when no expression names it
	how     string
	way     string
	pos     token.Pos
	made    bool // it must be used where it is made, how saying where it was put instead
	into    int  // the variable it was put in, or -1
	param   *Var
	callee  string
	outside *Var // the variable from outside a closure its body stores the value in
}

// broke records that the code at pos breaks a rule, with the message that
// says so.
func (p *regionPass) broke(pos token.Pos, message string) { p.brokeAs(pos, message, nil) }

// brokeAs is broke with a detail, which may be nil.
func (p *regionPass) brokeAs(pos token.Pos, message string, detail *scanner.Detail) {
	p.faults = append(p.faults, regionFault{pos: pos, loan: -1, why: message, rule: true, detail: detail})
}

// throughRef reports whether the place is reached through a ref borrow.
func (r reachedPlace) throughRef() bool {
	for _, b := range r.through {
		if !b.mut {
			return true
		}
	}

	return false
}

// changesThroughRef refuses the i-th instruction when it changes what a
// ref borrow reaches, or lends or gives it mut, and reports whether it
// did. The instruction is then not one the body runs.
func (p *regionPass) changesThroughRef(i int, in *Instr) bool {
	if in.Op != OpStore && (in.Op != OpBorrow || !in.Mut) || in.Place.IsTemp() && in.Place.Temp == NoTemp {
		return false
	}

	n := in.Place.Var
	if in.Place.IsTemp() {
		n = p.temporary(in.Place.Temp)
	}

	if root := p.nodes[n]; root.typ != nil && len(root.regions) == 0 && root.env == nil {
		return false // no borrow on the way
	}

	r := p.place(in.Place)
	message := ""
	switch {
	case in.Op == OpStore && r.throughRef():
		message = "cannot assign to " + p.written(in) + " through a ref " + p.throughWhat(in)
	case in.Op == OpBorrow && (r.throughRef() || !in.Capture && isBorrow(r.typ.typ) && !isMut(r.typ.typ)): // a ref variable lent again as mut is a borrow of what it points at
		message = "cannot borrow " + p.written(in) + " as mut through a ref " + p.throughWhat(in)
	case in.Op == OpStore && isMut(r.typ.typ) && p.readsThroughRef(in.To):
		message = "cannot give " + p.written(in) + " a mut borrow reached through a ref borrow"
	default:
		return false
	}

	if in.Op == OpBorrow {
		p.denied = in.Expr
	} else if p.denied != nil && in.Expr == p.denied {
		return true // replace(mut r.f, v): the mut borrow was refused, and the store it makes of the same place with it
	}

	var detail *scanner.Detail
	if in.Expr != nil {
		detail = p.checker.unchangedDetail(in.Expr, "this changes it", "changed here")
	}

	p.brokeAs(in.Pos, message, detail)
	return true
}

// readsThroughRef reports whether the value o, stored, is a place, read
// and not moved, that a ref reaches.
func (p *regionPass) readsThroughRef(o Operand) bool {
	if o.IsTemp() && (o.Temp == NoTemp || o.Path == "") || p.movedOut(o) {
		return false
	}

	return p.place(o).throughRef()
}

// written is what a message calls the place of an instruction: the
// expression it comes from, or the variable and the path.
func (p *regionPass) written(in *Instr) string {
	switch {
	case in.Expr != nil:
		return exprText(in.Expr)
	case in.Place.IsTemp():
		return "a value"
	}

	return joinPath(p.form.Vars[in.Place.Var].name, in.Place.Path)
}

// throughWhat names the ref the place of an instruction is reached
// through: the method's receiver, or a borrow.
func (p *regionPass) throughWhat(in *Instr) string {
	if in.Expr != nil && !in.Place.IsTemp() && p.checker.recv != nil && p.form.Vars[in.Place.Var] == p.checker.recv {
		return "receiver"
	}

	return "borrow"
}

// changesShared refuses an access that changes or takes a package
// variable, which every task reaches, and reports whether it did.
func (p *regionPass) changesShared(place regionPlace, kind accessKind, pos token.Pos) bool {
	if kind == accessRead || place.node >= len(p.form.Vars) || !p.form.Vars[place.node].global {
		return false
	}

	v := p.form.Vars[place.node]
	p.brokeAs(pos, v.name+" is a package variable, shared by every task; change it through a sync.Mutex, a sync.Atomic or a sync.Counter it holds", &scanner.Detail{
		Head: v.name + " cannot change: every task reaches a package variable", Label: accessLabels[kind], Marks: []scanner.Mark{p.checker.markOf(v.pos, "declared for the whole package")},
		Write: sharedForm(v),
	})
	return true
}

// Closures.

// storesClosure records what the store in does with a value of a
// function type: a closure that borrows is bound where it is made, and
// nothing else.
func (p *regionPass) storesClosure(in *Instr, to reachedPlace) {
	if in.Expr == nil {
		return
	}

	use := closureUse{pos: in.Expr.Pos(), made: true, into: -1}
	if !in.Place.IsTemp() {
		use.into = in.Place.Var
	}

	switch o := in.To; {
	case o.IsValue() && isSignature(p.form.Temps[o.Temp].Type) && p.form.Temps[o.Temp].Expr != nil:
		use.expr = p.form.Temps[o.Temp].Expr
	case !o.IsTemp() && o.Path == "" && isSignature(p.form.Vars[o.Var].typ):
		use.held = p.form.Vars[o.Var]
	default:
		return
	}

	switch {
	case in.Place.IsTemp():
		use.how, use.way = "chosen by if or match, or come out of a block", "choose inside the closure instead, or bind each closure to its own name"
	case p.form.closure != token.NoPos && p.captured(p.form.Vars[in.Place.Var]):
		use.outside = p.form.Vars[in.Place.Var]
	case in.Place.Path != "" || !isSignature(to.typ.typ):
		return // stored in data, which the lowering records
	case in.Decl && in.To.IsTemp():
		return
	case in.Decl:
		use.how, use.way = "copied to another variable", "use the closure by the name it was bound to"
	default:
		use.how, use.way = "assigned with =", "give each closure a name of its own, with :="
	}

	p.closures = append(p.closures, use)
}

// returnsClosure records a closure the function returns.
func (p *regionPass) returnsClosure(in *Instr) {
	if _, try := in.Expr.(*ast.TryExpr); !try && in.Expr != nil && isSignature(p.checker.info.Types[in.Expr]) && len(p.checker.keptParams(p.checker.valueOf(in.Expr))) == 0 { // a parameter returned is one the function keeps, which its calls are checked against
		p.closures = append(p.closures, closureUse{expr: in.Expr, how: "returned", pos: in.Expr.Pos(), into: -1})
	}
}

// decideClosures refuses each closure that borrows found where one may
// not go, and records for the closures written in the body which of its
// variables hold one.
func (p *regionPass) decideClosures() {
	c := p.checker
	for _, in := range p.defersSeen {
		p.defersWhole(in)
	}

	for _, k := range p.form.kept {
		p.closures = append(p.closures, closureUse{expr: k.expr, how: k.how, pos: k.pos, into: -1, param: k.param, callee: k.callee})
	}

	for _, use := range p.closures {
		what := ""
		if use.held != nil {
			what = p.heldBy(use.held)
		} else {
			what = p.borrowsWhat(use.expr)
		}

		p.closureRefused = p.closureRefused || what != "" && use.param == nil
		switch {
		case what == "":
		case use.param != nil:
			p.keeps = append(p.keeps, keepCall{use.param, use.callee, what, use.pos, ownedClosure})
		case use.outside != nil:
			p.broke(use.pos, storedOutside(use.outside))
		case use.made:
			if use.into >= 0 {
				p.refusedClosures = append(p.refusedClosures, use.into)
			}

			p.broke(use.pos, "a closure that borrows cannot be "+use.how+": it is used where it is made, bound with :=, called, or passed to a call; "+use.way)
		default:
			p.brokeAs(use.pos, what+" and cannot be "+use.how, borrowingClosureDetail(what, use.how))
		}
	}

	if len(p.form.closures) == 0 {
		return
	}

	for _, v := range p.form.Vars {
		if isSignature(v.typ) && !p.captured(v) {
			if held := p.heldBy(v); held != "" {
				if c.heldClosures == nil {
					c.heldClosures = map[*Var]string{}
				}

				c.heldClosures[v] = held
			}
		}
	}
}

// borrowsWhat names what the closure e borrows, "" when its value is
// none that borrows: one written out, a variable that holds one, a
// method taken as a value, or any of them chosen by a branch.
func (p *regionPass) borrowsWhat(e ast.Expr) string {
	c, what := p.checker, ""
	c.eachValue(e, func(e ast.Expr) {
		if what != "" {
			return
		}

		if captures := c.capturesOf(e); captures != nil {
			what = "closure captures " + captures[0].v.name + " by borrow"
			if _, method := c.receiverCaptured(e); method {
				what = exprText(e) + " borrows its receiver " + captures[0].v.name
			}

			return
		}

		if id, ok := unparen(e).(*ast.Ident); ok {
			if v, ok := c.refersTo(id).(*Var); ok && isSignature(v.typ) {
				if held := p.heldBy(v); held != "" {
					what = "closure " + v.name + " captures " + held + " by borrow"
				}
			}
		}
	})

	return what
}

// heldBy returns the name of a variable the closure in v borrows, "" for
// none: the first whose loan reaches v's region, or for a variable from
// outside the closure being checked, what the body around it found.
func (p *regionPass) heldBy(v *Var) string {
	i := p.indexOf(v)
	if i < 0 || p.captured(v) {
		return p.checker.heldClosures[v]
	}

	if slices.Contains(p.refusedClosures, i) {
		return "" // refused where it was put there
	}

	held := ""
	for l := range p.loans {
		loan := &p.loans[l]
		if loan.place.node >= len(p.form.Vars) || !bitset(p.reachedFrom(loan.region)).has(int(p.nodes[i].regions[0])) {
			continue
		}

		if loan.captures {
			return p.form.Vars[loan.place.node].name
		}

		if held == "" {
			held = p.form.Vars[loan.place.node].name
		}
	}

	return held
}

// Deferred calls.

// defersWhole refuses what a deferred call may not borrow. It runs where
// the function returns, so it borrows only a variable that is there
// then, a whole one that holds no borrow or a borrow variable, or a
// field of one reached through fields alone.
func (p *regionPass) defersWhole(in *Instr) {
	c := p.checker
	call, ok := in.Expr.(*ast.CallExpr)
	if !ok {
		return
	}

	switch fun := unparen(call.Fun).(type) {
	case *ast.FuncLit:
		for _, captured := range c.captured[fun] {
			if lent := captured.mode == byRef || captured.mode == byMut; lent && holdsBorrow(captured.v.typ) && !isBorrow(captured.v.typ) {
				p.refusedDefers = append(p.refusedDefers, call)
				p.broke(in.Pos, "a deferred call borrows only a whole variable or a field of one, one that is a borrow or holds none: the closure captures "+captured.v.name+", which holds one")
			}
		}
	case *ast.Ident:
		if p.borrowsWhat(fun) != "" {
			p.refusedDefers = append(p.refusedDefers, call)
			p.broke(in.Pos, "a deferred call cannot call "+fun.Name+": it is a closure that borrows; defer the closure itself, func() { ... }()")
		}
	}

	sig := c.calledBy(call).sig
	if sig == nil {
		return // a builtin, which views what it reads until it runs, as any variadic any does: the region of the call says so
	}

	if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sig.recv != nil && holdsBorrow(sig.recv.typ) {
		p.defersVariable(call, sig.recv.typ, sel.X)
	}

	kind, each := sig.variadicArg()
	formatAt, formats := FormatForm(sig, call.Args, func(e ast.Expr) Type { return c.info.Types[e] })
	for i, arg := range call.Args {
		if i >= sig.fixed() && kind == VariadicAny || formats && i >= formatAt { // what a print reads, or an Args formats, the call views until it runs
			break
		}

		_, t, _, packed := argSlot(sig, i, call.Ellipsis.IsValid(), kind, each)
		if !packed && (holdsBorrow(t) || isSignature(t) && p.borrowsWhat(arg) != "") { // an argument moved into the call's own slice is held by nothing
			p.defersVariable(call, t, arg)
		}
	}
}

// fieldRoot is the variable a chain of fields is reached from, v.a.b,
// when the chain reaches each field inside the value before it: no
// field after the variable is a pointer or a borrow, through which the
// field would be another value's.
func (c *Checker) fieldRoot(e ast.Expr) (*ast.Ident, bool) {
	for {
		switch x := unparen(e).(type) {
		case *ast.Ident:
			return x, true
		case *ast.SelectorExpr:
			v, field := c.info.Uses[x.Sel].(*Var)
			if !field || !v.field {
				return nil, false
			}

			if _, root := unparen(x.X).(*ast.Ident); !root {
				switch c.info.Types[x.X].(type) {
				case *Pointer, *Ref:
					return nil, false
				}
			} else if _, ok := c.info.Types[x.X].(*Pointer); ok {
				return nil, false
			}

			e = x.X
		default:
			return nil, false
		}
	}
}

// defersVariable refuses the receiver or the argument e of the deferred
// call, lent as t, when it is not a whole variable, a field of one, a
// literal or a constant.
func (p *regionPass) defersVariable(call *ast.CallExpr, t Type, e ast.Expr) {
	x := unparen(e)
	if lends(x) {
		x = unparen(x.(*ast.UnaryExpr).X)
	}

	if p.checker.static(x) {
		return
	}

	if id, ok := p.checker.fieldRoot(x); ok && !isSignature(t) {
		if q, kind := p.checker.placeOf(id); kind == placeOwned && (isBorrow(q.v.typ) || !holdsBorrow(q.v.typ)) {
			return
		}
	}

	fix := "take the value, or call it before the function returns"
	if isSignature(t) {
		fix = "defer a closure that makes the call, func() { ... }()"
	}

	p.refusedDefers = append(p.refusedDefers, call)
	p.broke(e.Pos(), "a deferred call borrows only a whole variable or a field of one, one that is a borrow or holds none: "+exprText(e)+" is not one; "+fix)
}
