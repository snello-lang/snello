// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
)

// A blankValue is the value a declaration gives the blank name, held
// until every value of the declaration is made: the value, its type
// and where the name stands.
type blankValue struct {
	v   value
	t   types.Type
	pos token.Pos
}

// stmts writes the statements of a block.
func (e *Emitter) stmts(list []ast.Stmt) {
	for _, s := range list {
		e.stmt(s)
	}
}

// blockStmt writes a nested block as a scope of its own.
func (e *Emitter) blockStmt(b *ast.BlockStmt) {
	e.push(false)
	e.stmts(b.List)
	if e.fn.terminated {
		e.popLeft()
		return
	}

	e.pop(b.Rbrace)
}

// stmt writes one statement, at its location, and then drops the
// temporaries it made.
func (e *Emitter) stmt(s ast.Stmt) {
	outer, outerLine := e.fn.loc, e.fn.line
	if e.fn.subprogram != 0 && s.Pos().IsValid() {
		e.fn.line = e.lineOf(s.Pos())
		e.fn.loc = e.locationAt(e.fn.line)
	}

	defer func() { e.fn.loc, e.fn.line = outer, outerLine }()
	mark := len(e.fn.temps)
	e.stmtInner(s)
	if e.fn.terminated {
		e.fn.temps = e.fn.temps[:mark] // dropped by the leave the statement wrote
		return
	}

	e.dropTemps(mark, s.Pos())
}

func (e *Emitter) stmtInner(s ast.Stmt) {
	switch s := s.(type) {
	case *ast.BlockStmt:
		e.blockStmt(s)
	case *ast.DeclStmt:
		e.declStmt(s.Decl)
	case *ast.ExprStmt:
		v := e.expr(s.X)
		if !e.fn.terminated {
			e.discard(v, e.typeOf(s.X), s.Pos())
		}
	case *ast.IncDecStmt:
		e.incDec(s)
	case *ast.AssignStmt:
		e.assign(s)
	case *ast.ReturnStmt:
		e.returnStmt(s)
	case *ast.BranchStmt:
		e.branchStmt(s)
	case *ast.IfStmt:
		e.ifStmt(s)
	case *ast.IfBindStmt:
		e.ifBind(s)
	case *ast.ForStmt:
		e.forStmt(s)
	case *ast.RangeStmt:
		e.rangeStmt(s)
	case *ast.DeferStmt:
		e.deferStmt(s)
	case *ast.SendStmt:
		e.sendStmt(s)
	case *ast.SpawnStmt:
		e.spawnStmt(s)
	case *ast.SelectStmt:
		e.selectStmt(s)
	case *ast.EmptyStmt:
	default:
		e.unsupported(s.Pos(), strings.TrimPrefix(fmt.Sprintf("%T", s), "*ast.")+" statements")
	}
}

// declStmt writes var x T = v: a slot for each name, holding the value
// given or the zero of its type. The blank name holds nothing: its
// value is made in its turn and dropped once every value is made, as :=
// drops its blank's, and with no value there is nothing to drop. A
// const declared in a function is a constant global, as one declared
// at the top level is, under a name of its own, since two functions may
// each declare one of a name.
func (e *Emitter) declStmt(d *ast.VarDecl) {
	if d.Const {
		for i, name := range d.Names {
			if name.Name == "_" {
				continue // its value was checked, and nothing reads it
			}

			k := e.info.Defs[name].(*types.Const)
			sym := lower.ObjName(k) + "." + strconv.Itoa(len(e.localConst))
			value := ""
			if i < len(d.Values) {
				value = e.staticValue(d.Values[i], k.Type())
			}

			if value == "" {
				e.unsupported(name.Pos(), "a const whose value is not a literal")
				return
			}

			e.localConst[k] = sym
			put(&e.globalDefs, "@", sym, " = internal constant ", e.irType(k.Type(), name.Pos()), " ", value, "\n")
		}

		return
	}

	var parts []value
	if len(d.Values) == 1 && len(d.Names) > 1 {
		parts, _ = e.spread(d.Values[0], len(d.Names))
	}

	var blanks []blankValue
	for i, name := range d.Names {
		v := e.info.Defs[name].(*types.Var)
		vt := e.sub(v.Type())
		blank := name.Name == "_"
		var init value
		switch {
		case parts != nil:
			init = parts[i]
		case i < len(d.Values):
			init = e.valueTo(d.Values[i], vt)
		case blank:
			continue
		default:
			t := e.irType(vt, name.Pos())
			init = value{t, zero(t)}
		}

		if blank {
			blanks = append(blanks, blankValue{init, vt, name.Pos()})
			continue
		}

		slot := e.local(v)
		e.store(init, slot)
		e.own(slot, vt)
	}

	for _, b := range blanks {
		e.discard(b.v, b.t, b.pos)
	}
}

// assign writes x := v, x = v and x op= v.
func (e *Emitter) assign(s *ast.AssignStmt) {
	if s.Tok != token.DEFINE {
		defer e.forget(e.orderAssignment(s.Lhs, s.Rhs))
	}

	if len(s.Lhs) != 1 || len(s.Rhs) != 1 {
		e.assignMany(s)
		return
	}

	lhs, rhs := s.Lhs[0], s.Rhs[0]
	if s.Tok == token.ASSIGN && isBlank(lhs) && e.dropTaken(rhs) {
		return
	}

	if call := ast.IndexCall(lhs); call != nil && s.Tok != token.DEFINE && s.Tok != token.ASSIGN {
		defer e.forget(e.indexOnce(rhs, call))
	}

	switch s.Tok {
	case token.DEFINE, token.ASSIGN:
		t := e.target(lhs, s.Tok)
		if t == nil {
			t = e.typeOf(rhs) // _ = x
		}

		e.storeTo(lhs, s.Tok, e.valueTo(rhs, t), t)
	default:
		t := lower.ValueType(e.typeOf(lhs))
		if call, ok := e.operatorCall(t, s.Tok.Binary(), false, lhs, []ast.Expr{rhs}, s.Pos()); ok {
			p := e.placeAt(e.lvalue(lhs), e.typeOf(lhs))
			e.store(call, p) // a += b on a type with an Add: the old value went into the method
			return
		}

		if lower.OldReadFirst(e.info, lhs, rhs, s.Tok) {
			e.changedCompound(s, t)
			return
		}

		ir := e.irType(t, lhs.Pos())
		var v value
		early := lower.ThroughMap(e.info, lhs) // a map's entry, which reaching the place makes: the value is evaluated before, and sees no entry
		if early {
			v = e.valueTo(rhs, t)
		}

		p := e.placeAt(e.lvalue(lhs), e.typeOf(lhs))
		if !early && !isString(t) {
			old := e.load(ir, p)
			e.store(e.arith(s.Tok.Binary(), old, e.valueTo(rhs, t), t, s.TokPos), p)
			return
		}

		if isString(t) {
			if !early {
				v = e.valueTo(rhs, t)
			}

			e.appendString(p, v, rhs, s.TokPos)
			return
		}

		old := e.load(ir, p) // a map's entry, its value already evaluated
		e.store(e.arith(s.Tok.Binary(), old, v, t, s.TokPos), p)
	}
}

// changedCompound writes x op= v when v may change what x reads. The
// old value is read first, left to right, a copy of a string, then v is
// evaluated, and only then is the place reached again and given the
// result: a value that grows the slice or the map x is in, or replaces
// the string x holds, leaves no pointer to the place behind, and
// xs[0] += grow(mut xs) adds to the element as it was, in the slice as
// it is. A map's entry is made by the store, after the value.
func (e *Emitter) changedCompound(s *ast.AssignStmt, t types.Type) {
	lhs, rhs := s.Lhs[0], s.Rhs[0]
	old := e.expr(lhs)
	if isString(t) {
		old = e.rt("sn_string_clone", "%sn_string", old)
	}

	v := e.valueTo(rhs, t)
	p := e.placeAt(e.lvalue(lhs), e.typeOf(lhs))
	if !isString(t) {
		e.store(e.arith(s.Tok.Binary(), old, v, t, s.TokPos), p)
		return
	}

	e.dropOf(p, t, s.TokPos)
	e.store(old, p)
	e.appendString(p, v, rhs, s.TokPos)
}

// indexOnce evaluates, for c[k] op= v written through an index trait's
// call, v and then the call, after orderAssignment evaluated k: every
// read and store of the place goes through the one borrow the call
// gives, so IndexMut runs once, after the value. It returns what it
// saved, for forget.
func (e *Emitter) indexOnce(rhs ast.Expr, call *ast.CallExpr) []ast.Expr {
	saved := make([]ast.Expr, 0, 2)
	if !lower.IsConstant(e.info, rhs) {
		saved = append(saved, e.save(rhs))
	}

	return append(saved, e.save(call))
}

// appendString writes s += v for the string at p and the string v, the
// value of rhs: in place when s owns the room, else into a block twice
// as large; v is dropped after unless rhs lent it.
func (e *Emitter) appendString(p string, v value, rhs ast.Expr, pos token.Pos) {
	r := e.spill(v)
	e.rt("sn_string_append", "void", value{"ptr", p}, value{"ptr", r})
	if !e.isLent(rhs) {
		e.dropOf(r, types.Typ[types.String], pos)
	}
}

// orderAssignment evaluates what an assignment evaluates before it
// reaches its places, in this order: the index and key operands of each
// place in lhs, left to right, then the values rhs. The values are
// written before the places, so a place's operand whose order against a
// value is visible is saved first in a slot, which expr reads back
// while the assignment is written: m[tick()] = tick() puts the first
// tick's value under the key, and ys[i] = f() writes ys at i as it was
// before f changed it; with several places, every operand is saved
// before any store. An operand that may change its own place, as
// grow(mut xs) changes xs[0][grow(mut xs)], is evaluated before the
// place is reached by operandsFirst, as the store reaches it. A map's
// entry is made by the store, after the values. It returns what it
// saved, for forget.
func (e *Emitter) orderAssignment(lhs, rhs []ast.Expr) []ast.Expr {
	var opsSmall [8]ast.Expr
	ops := opsSmall[:0]
	for _, place := range lhs {
		lower.PlaceOperands(place, func(op ast.Expr) { ops = append(ops, op) })
	}

	several := len(lhs) > 1 // each store is made in turn, and may change a later place's operand: i, xs[i] = 2, 5 writes xs at the old i
	var saved []ast.Expr
	for k, op := range ops {
		if lower.IsConstant(e.info, op) || !several && !lower.OrderedBefore(e.info, op, ops[k+1:]) && !lower.OrderedBefore(e.info, op, rhs) {
			continue
		}

		saved = append(saved, e.save(op))
	}

	return saved
}

// operandsFirst evaluates the operands of the place x, the index and
// key of each element on the way, then those of after, the bounds a
// slice expression takes of x or the arguments of a method called on
// it, before any part of x is reached, when one of them may change what
// x reaches: each up to the last that may is saved, in the order
// written, as saveAhead saves it, and x is reached after. A bound or an
// argument that grows the slice x is in, as grow(mut xs) grows xs in
// xs[0][grow(mut xs)], so leaves no address of the old elements behind;
// the checker's form of x reaches it after its operands too. A place
// reached from a value made here is reached as the value is made, and
// nothing reaches into a temporary. It returns what it saved, for
// forget.
func (e *Emitter) operandsFirst(x ast.Expr, after ...ast.Expr) []ast.Expr {
	if _, variable := lower.PlaceRoot(e.info, x).(*types.Var); !variable {
		return nil
	}

	var opsSmall [8]ast.Expr
	ops := opsSmall[:0]
	lower.PlaceOperands(x, func(op ast.Expr) { ops = append(ops, op) })
	for _, op := range after {
		if op != nil {
			ops = append(ops, op)
		}
	}

	last := -1
	for k, op := range ops {
		if lower.MayChange(e.info, op, x) {
			last = k
		}
	}

	var saved []ast.Expr
	for _, op := range ops[:last+1] {
		saved = e.saveAhead(op, saved)
	}

	return saved
}

// saveAhead saves the operand op ahead of the place it is evaluated
// before, appending what it saved to saved: a value, its own; a borrow
// written out, ref p or mut p, only the operands of the place p, which
// is reached at its turn, after what changes it; any other place, the
// operands of the place, then its value, which an operation that reads
// it takes and one that lends it leaves, reaching the place at its turn
// with its operands saved. A constant, or an operand saved already, is
// left as it is.
func (e *Emitter) saveAhead(op ast.Expr, saved []ast.Expr) []ast.Expr {
	if _, done := e.fn.pre[op]; done || lower.IsConstant(e.info, op) {
		return saved
	}

	if u, ok := op.(*ast.UnaryExpr); ok && (u.Op == token.REF || u.Op == token.MUT) {
		lower.PlaceOperands(u.X, func(in ast.Expr) { saved = e.saveAhead(in, saved) })
		return saved
	}

	if e.isPlace(op) {
		lower.PlaceOperands(op, func(in ast.Expr) { saved = e.saveAhead(in, saved) })
	}

	return append(saved, e.save(op))
}

// save evaluates the operand op into a slot that expr reads back, and
// returns op.
func (e *Emitter) save(op ast.Expr) ast.Expr {
	if e.fn.pre == nil {
		e.fn.pre = make(map[ast.Expr]string)
	}

	e.fn.pre[op] = e.spill(e.expr(op))
	return op
}

// forget drops what orderAssignment or operandsFirst saved, once the
// assignment or the place is written.
func (e *Emitter) forget(saved []ast.Expr) {
	for _, x := range saved {
		delete(e.fn.pre, x)
	}
}

// assignMany writes a, b := x, y or a, b = y, x: every right side goes
// into a temporary before any left side changes, as Snello and Go
// require. With one right side, a tuple, each name takes one element.
func (e *Emitter) assignMany(s *ast.AssignStmt) {
	if s.Tok != token.DEFINE && s.Tok != token.ASSIGN {
		e.unsupported(s.TokPos, "this assignment of several values")
		return
	}

	values, kinds := make([]value, len(s.Lhs)), make([]types.Type, len(s.Lhs))
	switch {
	case len(s.Rhs) == 1 && len(s.Lhs) > 1:
		var tuple *types.Tuple
		values, tuple = e.spread(s.Rhs[0], len(s.Lhs))
		for i := range kinds {
			kinds[i] = tuple.At(i)
		}
	case len(s.Lhs) == len(s.Rhs):
		for i, rhs := range s.Rhs {
			kinds[i] = e.target(s.Lhs[i], s.Tok)
			if kinds[i] == nil {
				kinds[i] = e.typeOf(rhs) // _
			}

			values[i] = e.valueTo(rhs, kinds[i])
		}
	default:
		e.unsupported(s.TokPos, "this assignment of several values")
		return
	}

	for i, lhs := range s.Lhs {
		e.storeTo(lhs, s.Tok, values[i], kinds[i])
	}
}

// target is the type a value stored into lhs takes: the declared type
// of a name := introduces, otherwise the type of the place.
func (e *Emitter) target(lhs ast.Expr, tok token.Kind) types.Type {
	if name, ok := lhs.(*ast.Ident); ok && tok == token.DEFINE {
		if obj, declared := e.info.Defs[name]; declared {
			return e.sub(obj.Type())
		}
	}

	return e.typeOf(lhs)
}

// storeTo writes v, of type t, into lhs: a declaration for a name :=
// introduces, a drop for _, an assignment otherwise, including a name
// := reuses, which drops what the place held before.
func (e *Emitter) storeTo(lhs ast.Expr, tok token.Kind, v value, t types.Type) {
	if isBlank(lhs) {
		e.discard(v, t, lhs.Pos())
		return
	}

	if name, ok := lhs.(*ast.Ident); ok && tok == token.DEFINE {
		if obj, declared := e.info.Defs[name].(*types.Var); declared {
			if e.inMemory(v) && ownSlot(v.s) { // a large value in a slot of its own is the variable's slot, with no copy (large.go)
				e.fn.vars[obj] = v.s
				e.declareVar(obj, v.s, 0)
				e.own(v.s, e.sub(obj.Type()))
				return
			}

			slot := e.local(obj)
			e.store(v, slot)
			e.own(slot, e.sub(obj.Type()))
			return
		}
	}

	p := e.lvalue(lhs)
	if needsDrop(t) {
		e.dropOf(p, t, lhs.Pos())
	}

	e.store(v, p)
}

// spread reads a tuple value and returns its n elements and the tuple's
// type. A Copy tuple behind a ref borrow is read through the borrow, a
// copy of it.
func (e *Emitter) spread(x ast.Expr, n int) ([]value, *types.Tuple) {
	whole := e.typeOf(x)
	if r, ok := whole.(*types.Ref); ok {
		whole = r.Elem()
	}

	t := whole.Underlying().(*types.Tuple)
	v := e.valueTo(x, whole)
	parts := make([]value, n)
	for i := range parts {
		parts[i] = e.extract(v, i, e.irType(t.At(i), x.Pos()))
	}

	return parts, t
}

// incDec writes x++ and x--.
func (e *Emitter) incDec(s *ast.IncDecStmt) {
	p := e.placeAt(e.lvalue(s.X), e.typeOf(s.X))
	t := lower.ValueType(e.typeOf(s.X))
	ir := e.irType(t, s.X.Pos())
	old := e.load(ir, p)
	op := token.ADD
	if s.Tok == token.DEC {
		op = token.SUB
	}

	one := value{ir, "1"}
	if isFloat(t) {
		one.s = hexFloat(1, bits(t))
	}

	e.store(e.arith(op, old, one, t, s.TokPos), p)
}

// returnStmt writes a return: with deferred calls pending, the value
// is computed first, then the calls run, then the frames are dropped
// and the value returned.
func (e *Emitter) returnStmt(s *ast.ReturnStmt) {
	switch len(s.Results) {
	case 0:
		e.leaveFunction(s.Pos())
		e.inst("ret void")
	case 1:
		v := e.valueTo(s.Results[0], e.fn.sig.Results())
		e.leaveFunction(s.Pos())
		if e.fn.sig.Results() == types.Unit { // a generic function returning its T, given (): the function is void, and the value was evaluated for its effects
			e.inst("ret void")
			break
		}

		e.returnValue(v)
	}

	e.fn.terminated = true
}

// branchStmt writes break and continue as jumps to the innermost
// loop's blocks, after the drops of the loop body's variables.
func (e *Emitter) branchStmt(s *ast.BranchStmt) {
	if len(e.fn.loops) == 0 {
		e.unsupported(s.TokPos, s.Tok.String()+" outside a loop")
		return
	}

	e.leave(e.loopFrame(), s.Pos())
	l := e.fn.loops[len(e.fn.loops)-1]
	if s.Tok == token.BREAK {
		e.jump(l.end)
	} else {
		e.jump(l.next)
	}
}

// ifStmt writes an if: the condition branches to the then block or
// the else block, and both join after. An init statement runs in a
// scope of its own, so its names end with the if.
func (e *Emitter) ifStmt(s *ast.IfStmt) {
	if s.Init != nil {
		e.push(false)
		e.stmt(s.Init)
	}

	c := e.scopedBool(s.Cond)
	then, end := e.block("then"), e.block("end")
	els := end
	if s.Else != nil {
		els = e.block("else")
	}

	e.branch(c.s, then, els)
	e.label(then)
	e.blockStmt(s.Body)
	if !e.fn.terminated {
		e.jump(end)
	}

	if s.Else != nil {
		e.label(els)
		e.stmt(s.Else)
		if !e.fn.terminated {
			e.jump(end)
		}
	}

	e.label(end)
	if s.Init != nil {
		e.pop(s.Body.Rbrace)
	}
}

// forStmt writes the three loop forms: the init in a scope of its own,
// then a block testing the condition, the body, a block running the
// post statement that continue jumps to, and the block after that
// break jumps to.
func (e *Emitter) forStmt(s *ast.ForStmt) {
	e.push(false)
	if s.Init != nil {
		e.stmt(s.Init)
	}

	cond, body, post, end := e.block("for.cond"), e.block("for.body"), e.block("for.post"), e.block("for.end")
	e.jump(cond)
	e.label(cond)
	if s.Cond != nil {
		c := e.scopedBool(s.Cond)
		e.branch(c.s, body, end)
	} else {
		e.jump(body)
	}

	e.label(body)
	e.fn.loops = append(e.fn.loops, loop{next: post, end: end, frame: len(e.fn.frames)})
	e.push(true)
	e.stmts(s.Body.List)
	if !e.fn.terminated {
		e.pop(s.Body.Rbrace)
		e.jump(post)
	} else {
		e.popLeft()
	}

	e.fn.loops = e.fn.loops[:len(e.fn.loops)-1]
	e.label(post)
	if s.Post != nil {
		e.stmt(s.Post)
	}

	e.jump(cond)
	e.label(end)
	e.pop(s.Body.Rbrace)
}

// partsLoop writes a loop over a type's parts once for each part of the
// type the instance being written gives it, each copy a scope of its
// own with the part's field named and its type in place of f.type; a
// copy that returns leaves the next to a block of its own.
func (e *Emitter) partsLoop(s *ast.RangeStmt, part *types.Part, copies []lower.PartCopy) {
	outer := e.subst
	if e.partCopy == nil {
		e.partCopy = make(map[*types.Part]lower.PartCopy)
	}

	for _, c := range copies {
		lower.NameParts(e.info, part, c)
		e.subst, e.partCopy[part] = c.Sub, c
		e.push(false)
		e.stmts(s.Body.List)
		if !e.fn.terminated {
			e.pop(s.Body.Rbrace)
		} else {
			e.popLeft()
			e.label(e.block("parts.next"))
		}
	}

	e.subst = outer
	delete(e.partCopy, part)
}

// rangeStmt writes for k, v := range x over a slice, an array, a
// string, a map or a channel: an index loop with the key and value
// bound at the top of each pass. A value reached through a mut borrow
// is bound as a pointer into the collection. An owned collection is
// used up by the loop and dropped after it. A loop over a type's parts
// is written out per part by partsLoop.
func (e *Emitter) rangeStmt(s *ast.RangeStmt) {
	if part, copies := lower.PartsOf(e.info, s, e.subst, e.partCopy); part != nil {
		e.partsLoop(s, part, copies)
		return
	}

	e.push(false)
	p, t, held := e.consumed(s.X)
	if held != "" {
		e.hold(held, e.typeOf(s.X)) // an owned collection is used up by the loop and dropped after it
	}

	consume := held != ""
	if fn := types.IteratorNext(t); fn != nil { // first: a map or channel type with Next is an iterator, as the checker read it
		e.rangeNext(s, p, t.(*types.Named), fn)
		e.pop(s.Body.Rbrace)
		return
	}

	switch u := t.Underlying().(type) {
	case *types.Map:
		e.rangeMap(s, p, u, consume)
	case *types.Chan:
		e.rangeChan(s, e.load("ptr", p), u.Elem())
	default:
		if isString(t) {
			e.rangeString(s, p)
			break
		}

		e.rangeIndexed(s, p, t, consume)
	}

	e.pop(s.Body.Rbrace)
}

// rangeNext writes a loop over the iterator at p, calling its Next
// until it gives None and binding each item, or the two parts of an
// item that is a pair; an item the loop binds nothing to is dropped.
func (e *Emitter) rangeNext(s *ast.RangeStmt, p string, t *types.Named, fn *types.Func) {
	name, sig := e.methodNameOf(nil, t, fn.Name(), s.Pos())
	if sig == nil {
		return
	}

	opt := sig.Results().(*types.Option)
	ir := e.irType(sig.Results(), s.Pos())
	cond, body, end := e.block("range.cond"), e.block("range.body"), e.block("range.end")
	e.jump(cond)
	e.label(cond)
	got := e.spill(e.callValues(name, sig, []types.Type{sig.Recv().Type()}, []value{{"ptr", p}}, s.Pos()))
	has, val := e.optionParts(ir, got, opt)
	e.branch(has.s, body, end)
	e.label(body)
	e.fn.loops = append(e.fn.loops, loop{next: cond, end: end, frame: len(e.fn.frames)})
	e.push(true)
	if s.Value == nil {
		e.rangeItem(s.Key, s.Tok, val, opt.Elem())
	} else {
		k, kt := e.tupleElem(val, opt.Elem(), 0)
		v, vt := e.tupleElem(val, opt.Elem(), 1)
		e.rangeItem(s.Key, s.Tok, k, kt)
		e.rangeItem(s.Value, s.Tok, v, vt)
	}

	e.stmts(s.Body.List)
	if !e.fn.terminated {
		e.pop(s.Body.Rbrace)
		e.jump(cond)
	} else {
		e.popLeft()
	}

	e.fn.loops = e.fn.loops[:len(e.fn.loops)-1]
	e.label(end)
}

// rangeItem binds x to an iterator's item at p, which is the loop's own
// to move out of, or drops the item when the loop binds nothing.
func (e *Emitter) rangeItem(x ast.Expr, tok token.Kind, p string, t types.Type) {
	if x == nil || isBlank(x) {
		if needsDrop(t) {
			e.dropOf(p, t, token.NoPos)
		}

		return
	}

	e.rangeVar(x, tok, p, t, true)
}

// rangeString writes a loop over the runes of the string at p: each
// step decodes the rune at the offset and moves on by its width, which
// the step after the body, where a continue goes, adds.
func (e *Emitter) rangeString(s *ast.RangeStmt, p string) {
	base := e.load("ptr", e.gep("%sn_string", p, 0))
	n := e.load("i64", e.gep("%sn_string", p, 1))
	i, w, r := e.slot("i64"), e.slot("i64"), e.slot("i32")
	e.store(value{"i64", "0"}, i)
	cond, body, post, end := e.block("range.cond"), e.block("range.body"), e.block("range.post"), e.block("range.end")
	e.jump(cond)
	e.label(cond)
	cur := e.load("i64", i)
	more := e.op("icmp slt i64 "+cur.s+", "+n.s, "i1")
	e.branch(more.s, body, end)
	e.label(body)
	at := e.elem("i8", base.s, cur.s)
	left := e.op("sub i64 "+n.s+", "+cur.s, "i64")
	e.declare("sn_utf8_decode", "declare i32 @sn_utf8_decode(ptr, i64, ptr)")
	width := e.op("call i32 @sn_utf8_decode(ptr "+at+", i64 "+left.s+", ptr "+r+")", "i32")
	e.store(e.op("sext i32 "+width.s+" to i64", "i64"), w)
	e.fn.loops = append(e.fn.loops, loop{next: post, end: end, frame: len(e.fn.frames)})
	e.push(true)
	e.rangeVar(s.Key, s.Tok, e.spill(cur), types.Typ[types.Int], false)
	e.rangeVar(s.Value, s.Tok, r, types.Typ[types.Rune], false)
	e.stmts(s.Body.List)
	if !e.fn.terminated {
		e.pop(s.Body.Rbrace)
		e.jump(post)
	} else {
		e.popLeft()
	}

	e.fn.loops = e.fn.loops[:len(e.fn.loops)-1]
	e.label(post)
	e.store(e.op("add i64 "+cur.s+", "+e.load("i64", w).s, "i64"), i)
	e.jump(cond)
	e.label(end)
}

// rangeIndexed writes a range over a slice, an array or a string.
func (e *Emitter) rangeIndexed(s *ast.RangeStmt, p string, t types.Type, consume bool) {
	var elemType types.Type = types.Typ[types.Uint8]
	var base value
	var n value
	switch u := t.Underlying().(type) {
	case *types.Slice:
		elemType = u.Elem()
		base = e.load("ptr", e.gep("%sn_slice", p, 0))
		n = e.load("i64", e.gep("%sn_slice", p, 1))
	case *types.Array:
		elemType = u.Elem()
		base = value{"ptr", p}
		n = value{"i64", fmt.Sprint(u.Len())}
	case *types.Basic:
		base = e.load("ptr", e.gep("%sn_string", p, 0))
		n = e.load("i64", e.gep("%sn_string", p, 1))
	default:
		e.unsupported(s.X.Pos(), "ranging over a value of type "+t.String())
		return
	}

	i := e.slot("i64")
	e.store(value{"i64", "0"}, i)
	cond, body, post, end := e.block("range.cond"), e.block("range.body"), e.block("range.post"), e.block("range.end")
	e.jump(cond)
	e.label(cond)
	cur := e.load("i64", i)
	more := e.op("icmp slt i64 "+cur.s+", "+n.s, "i1")
	e.branch(more.s, body, end)
	e.label(body)
	e.fn.loops = append(e.fn.loops, loop{next: post, end: end, frame: len(e.fn.frames)})
	e.push(true)
	item := e.elem(e.irType(elemType, s.Pos()), base.s, cur.s)
	if s.Key != nil && !isBlank(s.Key) { // the index is kept only where the loop names it
		e.rangeVar(s.Key, s.Tok, e.spill(cur), types.Typ[types.Int], false)
	}

	e.rangeVar(s.Value, s.Tok, item, elemType, consume)

	e.stmts(s.Body.List)
	if !e.fn.terminated {
		e.pop(s.Body.Rbrace)
		e.jump(post)
	} else {
		e.popLeft()
	}

	e.fn.loops = e.fn.loops[:len(e.fn.loops)-1]
	e.label(post)
	e.store(e.op("add i64 "+cur.s+", 1", "i64"), i)
	e.jump(cond)
	e.label(end)
}

// rangeMap writes a range over a map in insertion order, through the
// runtime's walk of its entries.
func (e *Emitter) rangeMap(s *ast.RangeStmt, p string, m *types.Map, consume bool) {
	e.declare("sn_map_next", "declare i64 @sn_map_next(ptr, i64)")
	i := e.slot("i64")
	e.store(e.op("call i64 @sn_map_next(ptr "+p+", i64 0)", "i64"), i)
	cond, body, post, end := e.block("range.cond"), e.block("range.body"), e.block("range.post"), e.block("range.end")
	e.jump(cond)
	e.label(cond)
	cur := e.load("i64", i)
	more := e.op("icmp sge i64 "+cur.s+", 0", "i1")
	e.branch(more.s, body, end)
	e.label(body)
	e.fn.loops = append(e.fn.loops, loop{next: post, end: end, frame: len(e.fn.frames)})
	e.push(true)
	keys := e.load("ptr", e.gep("%sn_map", p, 0))
	vals := e.load("ptr", e.gep("%sn_map", p, 1))
	e.rangeVar(s.Key, s.Tok, e.elem(e.irType(m.Key(), s.Pos()), keys.s, cur.s), m.Key(), consume)
	e.rangeVar(s.Value, s.Tok, e.elem(e.irType(m.Value(), s.Pos()), vals.s, cur.s), m.Value(), consume)
	e.stmts(s.Body.List)
	if !e.fn.terminated {
		e.pop(s.Body.Rbrace)
		e.jump(post)
	} else {
		e.popLeft()
	}

	e.fn.loops = e.fn.loops[:len(e.fn.loops)-1]
	e.label(post)
	next := e.op("add i64 "+cur.s+", 1", "i64")
	e.store(e.op("call i64 @sn_map_next(ptr "+p+", i64 "+next.s+")", "i64"), i)
	e.jump(cond)
	e.label(end)
}

// rangeVar binds one range variable to the item at the address p, of
// Snello type itemType: a new name for :=, an assignment for =, nothing
// for _. When the loop consumes its collection, an item bound by value
// leaves it.
func (e *Emitter) rangeVar(x ast.Expr, tok token.Kind, p string, itemType types.Type, consume bool) {
	if x == nil || isBlank(x) {
		return
	}

	var vt types.Type
	if tok != token.DEFINE {
		vt = e.typeOf(x)
		e.storeTo(x, tok, e.boundItem(p, itemType, vt, x.Pos()), vt)
	} else {
		name := x.(*ast.Ident)
		v := e.info.Defs[name].(*types.Var)
		vt = e.sub(v.Type())
		slot := e.local(v)
		e.store(e.boundItem(p, itemType, vt, name.Pos()), slot)
		e.own(slot, vt)
	}

	if _, borrow := vt.(*types.Ref); consume && !borrow && needsDrop(vt) {
		e.zero(p, itemType, x.Pos())
	}
}

// boundItem returns the item of type itemType at the address p as a
// range variable of type to holds it: the address when the variable
// borrows the item, the item's ref when the item is a borrow the
// variable reads through, a mut borrow of a string being the string's
// view, and the item itself otherwise.
func (e *Emitter) boundItem(p string, itemType, to types.Type, pos token.Pos) value {
	itemType = namedAs(itemType, to)
	switch {
	case depth(to) > depth(itemType):
		return value{"ptr", p}
	case depth(to) < depth(itemType):
		return e.elementRef(p, itemType, pos)
	}

	return e.load(e.irType(to, pos), p)
}

// A deferred call runs on every exit of its function, a return or a
// panic: the defer statement saves what the call needs into a record
// in the function's frame, the arguments, a receiver it takes by value, a callee that is
// a value, and the address of a receiver it lends; the call is a function
// of its own, the thunk, taking the record's address; the statement
// sets the record's flag and registers the record with the thunk on
// the runtime's guard stack, and a return takes the guard off and
// calls the thunk, last registered first among the function's values
// and deferred calls. The flag is cleared at the function's entry, so
// a return that a defer statement did not reach skips its call.

// deferStmt writes defer f(x): the saved values, the record, the flag
// and the guard here, and the thunk into the module.
func (e *Emitter) deferStmt(s *ast.DeferStmt) {
	call, ok := s.Call.(*ast.CallExpr)
	if !ok {
		e.unsupported(s.Pos(), "defer of something that is not a call")
		return
	}

	if len(e.fn.loops) > 0 {
		e.unsupported(s.Pos(), "defer inside a loop")
		return
	}

	var saved []ast.Expr
	var vals []value
	save := func(x ast.Expr) {
		saved = append(saved, x)
		vals = append(vals, e.expr(x))
	}

	lent := lower.DeferredLent(e.info, call)
	var vars []*types.Var // the variables arguments are lent from, reached through their addresses when the call runs
	var varsAt []string
	for i, a := range call.Args {
		if i >= len(lent) || lent[i] == nil {
			save(a)
			continue
		}

		if v := lent[i]; !slices.Contains(vars, v) {
			vars = append(vars, v)
			varsAt = append(varsAt, e.varSlot(v, a.Pos()))
		}
	}

	var recv *types.Var // a receiver lent, reached through its address
	var recvAt string
	switch fun := call.Fun.(type) {
	case *ast.SelectorExpr: // a method: its receiver, by value or by address
		switch {
		case e.packageOf(fun.X) != nil, lower.TypeFunc(e.info, fun): // a function of a package or of a type: no receiver to save
		case !e.lentReceiver(fun):
			save(fun.X)
		default:
			recv = lower.FieldRoot(e.info, fun.X)
			if recv == nil {
				e.unsupported(fun.X.Pos(), "a deferred call's receiver that is not a variable")
				return
			}

			recvAt = e.varSlot(recv, fun.X.Pos())
		}
	case *ast.Ident: // a function value in a variable; a named function needs nothing
		if _, variable := e.info.Uses[fun].(*types.Var); variable {
			save(fun)
		}
	default:
		save(fun)
	}

	members := []string{"i1"}
	for _, v := range vals {
		members = append(members, v.typ)
	}

	if recv != nil {
		members = append(members, "ptr")
	}

	for range vars {
		members = append(members, "ptr")
	}

	typ := "{ " + strings.Join(members, ", ") + " }"
	rec := e.slot(typ)
	put(&e.fn.allocas, "  store i1 false, ptr ", rec, ", align ", e.alignOf("i1"), "\n") // the flag, first in the record, cleared at the entry
	for i, v := range vals {
		e.store(v, e.gep(typ, rec, i+1))
	}

	at := len(vals) + 1 // the first address after the saved values
	if recv != nil {
		e.store(value{"ptr", recvAt}, e.gep(typ, rec, at))
		at++
	}

	for i := range vars {
		e.store(value{"ptr", varsAt[i]}, e.gep(typ, rec, at+i))
	}

	e.nthunk++
	thunk := e.symbol + symbolPart + "defer" + strconv.Itoa(e.nthunk)
	e.helper(thunk, "void", []string{"ptr %rec"}, func() {
		for i, x := range saved {
			e.fn.pre[x] = e.gep(typ, "%rec", i+1)
		}

		if recv != nil || len(vars) > 0 {
			e.fn.captured = make(map[*types.Var]string, len(vars)+1)
		}

		at := len(vals) + 1
		if recv != nil {
			e.fn.captured[recv] = e.load("ptr", e.gep(typ, "%rec", at)).s
			at++
		}

		for i, v := range vars {
			e.fn.captured[v] = e.load("ptr", e.gep(typ, "%rec", at+i)).s
		}

		e.scoped(call.Pos(), func() { // the call's own temporaries are dropped with it
			v := e.expr(call)
			e.discard(v, e.typeOf(call), call.Pos())
		})

		e.inst("ret void")
	})

	e.store(value{"i1", "true"}, rec)
	e.guardAt(rec, "@"+thunk)
	e.seq++
	e.fn.defers = append(e.fn.defers, deferred{rec, thunk, e.seq})
}

// runDefer writes a deferred call at a return: when its statement ran,
// its guard comes off, so that a panic in the call does not run it
// again, and the thunk makes the call.
func (e *Emitter) runDefer(d deferred) {
	set := e.load("i1", d.rec)
	run, skip := e.block("defer"), e.block("defer.skip")
	e.branch(set.s, run, skip)
	e.label(run)
	e.unguard(d.rec)
	e.inst("call void @" + d.thunk + "(ptr " + d.rec + ")")
	e.jump(skip)
	e.label(skip)
}

// leaveFunction writes what a return runs: the temporaries pending,
// the variables of every open frame, innermost first, and the deferred
// calls that ran, each before every value registered before it, so
// that a deferred call runs before the drops of what it may borrow, as
// a panic's unwinding of the guard stack runs it.
func (e *Emitter) leaveFunction(pos token.Pos) {
	var order []owned
	for _, v := range slices.Backward(e.fn.temps[e.fn.frames[0].mark:]) {
		order = append(order, v)
	}

	for _, f := range slices.Backward(e.fn.frames) {
		for _, v := range slices.Backward(f.vars) {
			order = append(order, v)
		}
	}

	d := len(e.fn.defers)
	for _, v := range order {
		for ; d > 0 && e.fn.defers[d-1].seq > v.seq; d-- {
			e.runDefer(e.fn.defers[d-1])
		}

		e.dropVars([]owned{v}, pos)
	}

	for ; d > 0; d-- {
		e.runDefer(e.fn.defers[d-1])
	}
}

// lentReceiver reports whether a method call lends its receiver, by
// ref or mut, so that the deferred call reads the variable when it
// runs, rather than taking it by value, as Option's and Result's
// Expect, Unwrap, UnwrapOr, Map and MapErr do; every other predeclared
// method lends its receiver.
func (e *Emitter) lentReceiver(sel *ast.SelectorExpr) bool {
	fn, ok := e.info.Uses[sel.Sel].(*types.Func)
	if !ok {
		return !consuming[sel.Sel.Name]
	}

	_, ok = fn.Type().(*types.Signature).Recv().Type().(*types.Ref)
	return ok
}

// The predeclared methods that take their receiver by value.
var consuming = map[string]bool{"Expect": true, "Unwrap": true, "UnwrapOr": true, "Map": true, "MapErr": true}

func isBlank(x ast.Expr) bool {
	id, ok := x.(*ast.Ident)
	return ok && id.Name == "_"
}
