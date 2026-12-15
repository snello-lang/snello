// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
)

// A spawn statement becomes a call of sn_spawn with a trampoline and a
// block of arguments: the receiver and the arguments are evaluated
// here, moved into a block the task owns, and the trampoline, one per
// spawn statement, calls the function with them and frees the block.
// The callee drops its parameters as it does for any call, so nothing
// is dropped here. A closure as the callee is lifted to a function
// whose first parameters are the variables it captures: the checker
// made every capture a move or a copy, so each is a value the task
// owns, passed like an argument and dropped by the lifted function
// when it ends.

// A handle is what a spawn written as an expression gives: the channel
// of one slot the task's result or panic goes through, made once the
// operands are evaluated, since an operand may leave the statement,
// whose second handle the task takes; and the type of what goes
// through it, a Result of the call's result and task.Panic.
type handle struct {
	done value
	elem types.Type
}

// chanOperand writes the channel an operation is on, which the
// operation borrows: a handle a call made, which no place holds, is a
// temporary of the statement and is dropped at its end.
func (e *Emitter) chanOperand(x ast.Expr) value {
	t := e.typeOf(x)
	ch := e.valueTo(x, lower.ValueType(t))
	if _, owned := t.Underlying().(*types.Chan); owned && !e.isPlace(x) {
		e.hold(e.spill(ch), t)
	}

	return ch
}

// receive writes <-ch: the value received as Some, or None once the
// channel has ended and is empty.
func (e *Emitter) receive(x *ast.UnaryExpr) value {
	opt := e.typeOf(x)
	elem := lower.ValueType(opt).Underlying().(*types.Option).Elem()
	ch := e.chanOperand(x.X)
	got := e.slot(e.irType(elem, x.Pos()))
	e.zero(got, elem, x.Pos())
	ok := e.rt("sn_chan_recv", "i1", ch, value{"ptr", got})
	return e.optionOf(opt, ok, e.load(e.irType(elem, x.Pos()), got), x.Pos())
}

// sendStmt writes ch <- v: the value, moved out of its place, goes to
// the runtime by address and is copied into the channel; a value the
// runtime reports undelivered, since no receiving handle remains, is
// dropped here.
func (e *Emitter) sendStmt(s *ast.SendStmt) {
	ch := e.chanOperand(s.Chan)
	elem := lower.ValueType(e.typeOf(s.Chan)).Underlying().(*types.Chan).Elem()
	v := e.spill(e.valueTo(s.Value, elem))
	delivered := e.rt("sn_chan_send", "i1", ch, value{"ptr", v})
	if needsDrop(elem) {
		drop, done := e.block("undelivered"), e.block("delivered")
		e.branch(delivered.s, done, drop)
		e.label(drop)
		e.dropOf(v, elem, s.Pos())
		e.jump(done)
		e.label(done)
	}
}

// rangeChan writes a loop receiving from the channel ch until it has
// ended and is empty. Each value received is owned by the loop
// variable, or dropped at once when the loop binds none.
func (e *Emitter) rangeChan(s *ast.RangeStmt, ch value, elem types.Type) {
	got := e.slot(e.irType(elem, s.Pos()))
	again, body, end := e.block("range.recv"), e.block("range.body"), e.block("range.end")
	e.jump(again)
	e.label(again)
	e.zero(got, elem, s.Pos())
	ok := e.rt("sn_chan_recv", "i1", ch, value{"ptr", got})
	e.branch(ok.s, body, end)
	e.label(body)
	e.fn.loops = append(e.fn.loops, loop{next: again, end: end, frame: len(e.fn.frames)})
	e.push(true)
	if s.Key == nil || isBlank(s.Key) {
		e.dropIfNeeded(got, elem, s.Pos())
	} else {
		e.rangeVar(s.Key, s.Tok, got, elem, true)
	}

	e.stmts(s.Body.List)
	if !e.fn.terminated {
		e.pop(s.Body.Rbrace)
		e.jump(again)
	} else {
		e.popLeft()
	}

	e.fn.loops = e.fn.loops[:len(e.fn.loops)-1]
	e.label(end)
}

// spawnStmt writes spawn f(x), spawn v.M(x) or spawn func() { ... }().
func (e *Emitter) spawnStmt(s *ast.SpawnStmt) {
	if x, ok := s.Call.(*ast.CallExpr); ok {
		e.spawn(x, nil, s.Pos())
	}
}

// spawnExpr writes h := spawn f(x): the channel the handle and the
// task share, the spawn with the task's handle in its block, and the
// value, a task.Handle holding the other.
func (e *Emitter) spawnExpr(x *ast.SpawnExpr) value {
	call, ok := x.Call.(*ast.CallExpr)
	if !ok {
		return unit // reported by the parser
	}

	t := e.typeOf(x).(*types.Named)
	st := t.Underlying().(*types.Struct)
	field := st.Field(0)
	h := &handle{elem: field.Type().Underlying().(*types.Chan).Elem()}
	e.spawn(call, h, x.Pos())
	if h.done.s == "" {
		return unit // the spawn was not written
	}

	return e.insert(value{e.irType(t, x.Pos()), "zeroinitializer"}, h.done, fieldIndex(st, field.Name()))
}

// spawn writes the spawn of the call x, with a handle when the spawn
// is an expression.
func (e *Emitter) spawn(x *ast.CallExpr, h *handle, pos token.Pos) {
	fun := x.Fun
	for {
		p, ok := fun.(*ast.ParenExpr)
		if !ok {
			break
		}

		fun = p.X
	}

	if lit, ok := fun.(*ast.FuncLit); ok {
		e.spawnClosure(x, lit, h, pos)
		return
	}

	if sig, ok := e.funcValueCallee(fun); ok {
		e.spawnValue(x, sig, h, pos)
		return
	}

	if e.liftedCallee(fun) {
		e.spawnLifted(x, h, pos)
		return
	}

	name, sig, recv := e.spawnee(fun, pos)
	if name == "" {
		return
	}

	wants, values := e.callOperands(recv, x.Args, x.Ellipsis.IsValid(), sig)
	e.unframeLast(sig, x.Ellipsis.IsValid(), values) // the task outlives this frame
	e.spawnCall(e.spawnStem(), sig.Results(), wants, values, func(args []value) value {
		return e.callValues(name, sig, wants, args, pos)
	}, h, pos)
}

// liftedCallee reports whether the callee fun is called only as the
// call it is written in: a library function the compiler writes in
// place of the call, or a method reached through a trait value or a
// type parameter's bound, which no symbol names.
func (e *Emitter) liftedCallee(fun ast.Expr) bool {
	var name *ast.Ident
	switch fun := fun.(type) {
	case *ast.Ident:
		name = fun
	case *ast.SelectorExpr:
		name = fun.Sel
	default:
		return false
	}

	fn, ok := e.info.Uses[name].(*types.Func)
	if !ok {
		return false
	}

	if lower.Key(fn) != "" {
		return true
	}

	sig := fn.Type().(*types.Signature)
	if fn.Static() || sig.Recv() == nil {
		return false
	}

	switch lower.ValueType(sig.Recv().Type()).(type) {
	case *types.Trait, *types.TypeParam:
		return true
	}

	return false
}

// spawnLifted spawns a call whose callee only its call reaches: the
// receiver and the arguments are evaluated here, in order, and moved
// into the task's block, the checker having refused any the call would
// lend; the task's trampoline makes the call as it is written, each
// operand read from the block, as a deferred call's thunk does.
func (e *Emitter) spawnLifted(x *ast.CallExpr, h *handle, pos token.Pos) {
	var operands []ast.Expr
	if sel, ok := ast.Unparen(x.Fun).(*ast.SelectorExpr); ok && e.packageOf(sel.X) == nil {
		operands = append(operands, sel.X) // the receiver, evaluated before the arguments
	}

	operands = append(operands, x.Args...)
	wants := make([]types.Type, len(operands))
	values := make([]value, len(operands))
	for i, op := range operands {
		wants[i] = e.sub(e.typeOf(op))
		values[i] = e.expr(op)
	}

	e.spawnCall(e.spawnStem(), e.sub(e.typeOf(x)), wants, values, func(args []value) value {
		if e.fn.pre == nil {
			e.fn.pre = make(map[ast.Expr]string, len(operands))
		}

		for i, op := range operands {
			e.fn.pre[op] = e.spill(args[i])
		}

		var r value
		e.scoped(pos, func() { r = e.expr(x) }) // the call's own temporaries are dropped with it
		for _, op := range operands {
			delete(e.fn.pre, op)
		}

		return r
	}, h, pos)
}

// funcValueCallee reports whether the callee fun is a function value,
// not a function or a method named there: a variable, a field holding
// one, or a value an expression gives, and returns its signature.
func (e *Emitter) funcValueCallee(fun ast.Expr) (*types.Signature, bool) {
	sig, ok := lower.ValueType(e.typeOf(fun)).(*types.Signature)
	if !ok {
		return nil, false
	}

	switch fun := fun.(type) {
	case *ast.Ident:
		_, ok := e.info.Uses[fun].(*types.Var)
		return sig, ok
	case *ast.SelectorExpr:
		_, ok := e.info.Uses[fun.Sel].(*types.Var) // a field holding a function value
		return sig, ok && e.packageOf(fun.X) == nil
	}

	return sig, true
}

// spawnValue spawns a call of a function value: the pair goes into the
// task's block before the arguments, and the trampoline calls its
// function with the address of the box the block holds. A closure that
// borrows cannot be spawned, so the box holds all a closure has.
func (e *Emitter) spawnValue(x *ast.CallExpr, sig *types.Signature, h *handle, pos token.Pos) {
	f := e.valueTo(x.Fun, sig) // the function value first, as a call evaluates it
	wants, values := e.callOperands(nil, x.Args, x.Ellipsis.IsValid(), sig)
	e.unframeLast(sig, x.Ellipsis.IsValid(), values) // the task outlives this frame
	e.spawnCall(e.spawnStem(), sig.Results(), append([]types.Type{sig}, wants...), append([]value{f}, values...), func(args []value) value {
		return e.callPair(e.spill(args[0]), sig, args[1:], "", pos) // the box the trampoline's copy of the pair holds
	}, h, pos)
}

// spawnClosure lifts a spawned closure to a function of its captures
// and its parameters, written like any function body with the
// captures as parameters under their own names, and spawns it with the
// captured values and the arguments. A capture the closure moved, or
// would have borrowed, leaves its variable empty here; a Copy value it
// only reads is copied.
func (e *Emitter) spawnClosure(x *ast.CallExpr, lit *ast.FuncLit, h *handle, pos token.Pos) {
	sig := e.typeOf(lit).(*types.Signature)
	captured := e.captures(lit)
	params := make([]*types.Var, 0, len(captured)+len(sig.Params()))
	values := make([]value, 0, len(captured)+len(x.Args))
	wants := make([]types.Type, 0, len(captured)+len(x.Args))
	for _, cap := range captured {
		t := e.sub(cap.Var.Type())
		params = append(params, cap.Var) // the variable itself: the body reaches it as the parameter it became
		wants = append(wants, t)
		at := e.varSlot(cap.Var, pos)
		v := e.load(e.irType(t, pos), at)
		if !cap.Copied && needsDrop(t) { // moved into the task: the place is emptied
			e.zero(at, t, pos)
		}

		values = append(values, v)
	}

	params = append(params, e.info.Types[lit].(*types.Signature).Params()...) // the declaration's own objects, which the body names
	lifted := types.NewSignature(nil, params, sig.Results())
	argWants, args := e.callOperands(nil, x.Args, x.Ellipsis.IsValid(), sig)
	e.unframeLast(sig, x.Ellipsis.IsValid(), args) // the task outlives this frame
	wants, values = append(wants, argWants...), append(values, args...)
	stem := e.spawnStem()
	name := lower.SpawnTask(stem) + "_fn"
	e.nclosure++
	e.writeBody(name, e.within+".func"+strconv.Itoa(e.nclosure), lifted, params, nil, nil, lit.Body, pos)
	e.spawnCall(stem, lifted.Results(), wants, values, func(args []value) value {
		return e.callValues(name, lifted, wants, args, pos)
	}, h, pos)
}

// spawnCall writes the block of a task's values, the trampoline that
// makes the call with them, by invoke, and frees the block, and the
// spawn. A
// result the function returns is dropped by the trampoline, as the
// statement discards it; with a handle the block also holds the task's
// channel handle and the result, which the trampoline sends after the
// call, or the panic that ended it.
func (e *Emitter) spawnCall(stem string, results types.Type, wants []types.Type, values []value, invoke func(args []value) value, h *handle, pos token.Pos) {
	parts := make([]string, len(values), len(values)+2)
	for i, v := range values {
		parts[i] = v.typ
	}

	fields := wants
	if h != nil {
		parts, fields = append(parts, "ptr"), append(append([]types.Type(nil), wants...), types.NewChan(types.SendRecv, h.elem))
		if results != types.Unit {
			parts, fields = append(parts, e.irType(results, pos)), append(fields, results)
		}
	}

	st := "{ " + strings.Join(parts, ", ") + " }"
	call := func() value {
		args := make([]value, len(values))
		for i, v := range values {
			args[i] = e.load(v.typ, e.gep(st, "%p", i))
		}

		return invoke(args)
	}

	if h == nil {
		e.helper(lower.SpawnEntry(stem), "void", []string{"ptr %p"}, func() {
			e.discard(call(), results, pos)
			e.endEntry()
		})
	} else {
		e.caughtEntry(stem, st, call, results, h.elem, len(values), pos)
	}

	block := value{"ptr", e.slot(st)} // in the spawning function's frame: the runtime copies it into the task's record
	for i, v := range values {
		e.store(v, e.gep(st, block.s, i))
	}

	if h != nil {
		h.done = e.rt("sn_chan_handle", "ptr", e.sizeOf(h.elem), value{"i64", strconv.FormatInt(e.align(h.elem), 10)}, value{"ptr", e.constBytes(e.madeAt(pos))}) // one slot, with the task's handle counted
		e.store(h.done, e.gep(st, block.s, len(values)))                                                                                                          // the task's handle, which sn_chan_handle counted
	}

	bound := e.op("load volatile i32, ptr @"+e.spawnBound(stem), "i32") // the bound the analysis of the linked program writes, read as it stands
	var align int64 = 1                                                 // the arguments' alignment, an aligned struct's among them: the runtime copies them to a place aligned so
	for _, f := range fields {
		align = max(align, e.align(f))
	}

	args := "ptr @" + lower.SpawnEntry(stem) + ", " + block.typed() + ", i64 " + strconv.FormatInt(e.structSize(fields), 10) + ", i64 " + strconv.FormatInt(align, 10) + ", " + bound.typed()
	if h == nil {
		e.declare("sn_spawn", "declare void @sn_spawn(ptr, ptr, i64, i64, i32)")
		e.inst("call void @sn_spawn(" + args + ")")
		return
	}

	e.declare("sn_spawn_handle", "declare void @sn_spawn_handle(ptr, ptr, i64, i64, i32, ptr)") // the channel says where the task's own scope is
	e.inst("call void @sn_spawn_handle(" + args + ", " + h.done.typed() + ")")
}

// caughtEntry writes the trampoline of a task with a handle: the call
// in a function of its own, run under the runtime's mark, which puts
// its result in the block at index n+1, after the channel at n; and
// the entry, which offers the handle Ok with the result or Err with
// the panic, drops the value when the handle was dropped before, gives
// the task's channel handle up and frees the block.
func (e *Emitter) caughtEntry(stem string, st string, call func() value, results, elem types.Type, n int, pos token.Pos) {
	e.helper(lower.SpawnBody(stem), "void", []string{"ptr %p"}, func() {
		r := call()
		if results != types.Unit {
			e.store(r, e.gep(st, "%p", n+1))
		}

		e.inst("ret void")
		e.fn.terminated = true
	})

	e.helper(lower.SpawnEntry(stem), "void", []string{"ptr %p"}, func() {
		str := e.irType(types.Typ[types.String], pos)
		msg := e.slot(str)
		e.store(value{str, "zeroinitializer"}, msg)
		caught := e.rt("sn_catch", "i1", value{"ptr", "@" + lower.SpawnBody(stem)}, value{"ptr", "%p"}, value{"ptr", msg}, value{"i1", "true"})
		r := e.slot(e.irType(elem, pos))
		failed, returned, send := e.block("task.failed"), e.block("task.returned"), e.block("task.send")
		e.branch(caught.s, failed, returned)
		e.label(failed)
		e.rt("sn_handle_failed", "void", e.load("ptr", e.gep(st, "%p", n))) // cancels the task's group, if one took it
		panicType := elem.(*types.Result).Err()
		panicked := e.insert(value{e.irType(panicType, pos), "zeroinitializer"}, e.load(str, msg), 0) // the message is the Panic's one field
		e.store(e.variantValue(elem, types.ErrVariant, []value{panicked}, pos), r)
		e.jump(send)
		e.label(returned)
		got := unit
		if results != types.Unit {
			got = e.load(e.irType(results, pos), e.gep(st, "%p", n+1))
		}

		e.store(e.variantValue(elem, types.OkVariant, []value{got}, pos), r)
		e.jump(send)
		e.label(send)
		done := e.gep(st, "%p", n)
		offered := e.rt("sn_chan_offer", "i1", e.load("ptr", done), value{"ptr", r})
		drop, end := e.block("task.drop"), e.block("task.end")
		e.branch(offered.s, end, drop)
		e.label(drop)
		e.dropOf(r, elem, pos)
		e.jump(end)
		e.label(end)
		e.dropOf(done, types.NewChan(types.SendRecv, elem), pos) // the task's handle, of both ends
		e.endEntry()
	})
}

// endEntry ends a task's trampoline: the function returns, and the
// record's copy of the block goes with the task.
func (e *Emitter) endEntry() {
	e.inst("ret void")
	e.fn.terminated = true
}

// spawnee names the function a spawned call of fun runs, with its
// signature and its receiver expression when it is a method call: a
// function of the program or a library, an instance of a generic one,
// or a method of a declared type taking its receiver by value, which
// the checker made sure of. Anything else is not written yet.
func (e *Emitter) spawnee(fun ast.Expr, pos token.Pos) (string, *types.Signature, ast.Expr) {
	switch fun := fun.(type) {
	case *ast.Ident:
		if fn, ok := e.info.Uses[fun].(*types.Func); ok && lower.HasSymbol(fn) {
			name, sig := e.calleeName(fun, fn)
			return name, sig, nil
		}
	case *ast.SelectorExpr:
		fn, ok := e.info.Uses[fun.Sel].(*types.Func)
		if !ok || !lower.HasSymbol(fn) {
			break
		}

		if e.packageOf(fun.X) != nil {
			name, sig := e.calleeName(fun.Sel, fn)
			return name, sig, nil
		}

		if fn.Static() { // a function of a type: no receiver
			name, sig := e.staticCallee(fun, pos)
			return name, sig, nil
		}

		sig := fn.Type().(*types.Signature)
		if named, ok := lower.ValueType(sig.Recv().Type()).(*types.Named); ok {
			name, sig := e.methodNameOf(fun.Sel, named, fun.Sel.Name, pos)
			if sig == nil {
				return "", nil, nil
			}

			return name, sig, fun.X
		}
	}

	e.unsupported(pos, "a spawned call of this kind")
	return "", nil, nil
}

// calleeName names a function at a call, instantiated when it is
// generic.
func (e *Emitter) calleeName(id *ast.Ident, fn *types.Func) (string, *types.Signature) {
	if e.isGeneric(fn) {
		return e.callInstance(id, fn, nil)
	}

	return lower.FuncName(fn), fn.Type().(*types.Signature)
}

// A select evaluates every case's channel, and a send case's value, on
// entry, hands them to sn_select as an array of cases, and runs the
// body of the case it chose, each under a test of the chosen index, so
// a break inside a case leaves the loop around the select as the
// language says. A receive case gets its value as the Option the
// ordinary receive would build, pre-evaluated for the case's own
// statement, so a binding, an assignment and a bare receive are
// written by the paths that write them anywhere else. The value of a
// send case that was not chosen, or was chosen and not delivered, since
// no receiver remained, is dropped after the select, since the move out
// of its place happened on entry.

// selectStmt writes a select statement.
func (e *Emitter) selectStmt(s *ast.SelectStmt) {
	type sent struct {
		index int
		slot  string
		typ   types.Type
	}

	type received struct {
		index int
		recv  *ast.UnaryExpr
		got   string
	}

	var sends []sent
	var recvs []received
	hasDefault := false
	n := 0
	for _, cc := range s.Body {
		if cc.Comm == nil {
			hasDefault = true
		} else {
			n++
		}
	}

	cases := e.slot("[" + strconv.Itoa(max(n, 1)) + " x %sn_case]")
	at := func(i int) string {
		return e.op("getelementptr inbounds ["+strconv.Itoa(max(n, 1))+" x %sn_case], ptr "+cases+", i64 0, i64 "+strconv.Itoa(i), "ptr").s
	}

	setCase := func(i int, ch value, v string, send bool) {
		c := at(i)
		e.store(ch, e.gep("%sn_case", c, 0))
		e.store(value{"ptr", v}, e.gep("%sn_case", c, 1))
		e.store(value{"i8", strconv.Itoa(boolBit(send))}, e.gep("%sn_case", c, 2))
		e.store(value{"i8", "0"}, e.gep("%sn_case", c, 3))
	}

	i := 0
	for _, cc := range s.Body {
		if cc.Comm == nil {
			continue
		}

		if send, ok := cc.Comm.(*ast.SendStmt); ok {
			ch := e.chanOperand(send.Chan)
			elem := lower.ValueType(e.typeOf(send.Chan)).Underlying().(*types.Chan).Elem()
			v := e.spill(e.valueTo(send.Value, elem))
			setCase(i, ch, v, true)
			sends = append(sends, sent{i, v, elem})
			i++
			continue
		}

		recv := receiveOf(cc.Comm)
		ch := e.chanOperand(recv.X)
		elem := lower.ValueType(e.typeOf(recv.X)).Underlying().(*types.Chan).Elem()
		got := e.slot(e.irType(elem, recv.Pos()))
		e.zero(got, elem, recv.Pos())
		setCase(i, ch, got, false)
		recvs = append(recvs, received{i, recv, got})
		i++
	}

	chosen := e.rt("sn_select", "i32", value{"ptr", cases}, value{"i32", strconv.Itoa(n)}, value{"i1", strconv.FormatBool(hasDefault)})
	for _, snd := range sends { // a case not taken, or taken and undelivered, leaves its value here: ok is set only for one delivered
		if !needsDrop(snd.typ) {
			continue
		}

		unsent := e.op("icmp eq "+e.load("i8", e.gep("%sn_case", at(snd.index), 3)).typed()+", 0", "i1")
		drop, next := e.block("unsent"), e.block("sent")
		e.branch(unsent.s, drop, next)
		e.label(drop)
		e.dropOf(snd.slot, snd.typ, s.Pos())
		e.jump(next)
		e.label(next)
	}

	for _, r := range recvs { // the option the receive would have built, from the case's verdict
		opt := e.typeOf(r.recv)
		elem := lower.ValueType(opt).Underlying().(*types.Option).Elem()
		ok := e.op("trunc "+e.load("i8", e.gep("%sn_case", at(r.index), 3)).typed()+" to i1", "i1")
		e.fn.pre[r.recv] = e.spill(e.optionOf(opt, ok, e.load(e.irType(elem, r.recv.Pos()), r.got), r.recv.Pos()))
	}

	end := e.block("select.end")
	i = 0
	for _, cc := range s.Body {
		var cond value
		if cc.Comm == nil {
			cond = e.op("icmp slt "+chosen.typed()+", 0", "i1") // the default
		} else {
			cond = e.op("icmp eq "+chosen.typed()+", "+strconv.Itoa(i), "i1")
			i++
		}

		body, next := e.block("case"), e.block("case.next")
		e.branch(cond.s, body, next)
		e.label(body)
		e.push(false)
		switch cc.Comm.(type) {
		case nil, *ast.SendStmt: // the send happened in sn_select
		default:
			e.stmt(cc.Comm) // the receive, pre-evaluated: a binding, an assignment or a discard
			delete(e.fn.pre, receiveOf(cc.Comm))
		}

		e.stmts(cc.Body)
		if !e.fn.terminated {
			e.pop(cc.Case)
			e.jump(end)
		} else {
			e.popLeft()
		}

		e.label(next)
	}

	e.jump(end)
	e.label(end)
}

// boolBit is 1 for true and 0 for false, as C stores a bool.
func boolBit(b bool) int {
	if b {
		return 1
	}

	return 0
}

// receiveOf returns the receive expression of a select case that is
// not a send: the expression of an expression statement, or the right
// side of an assignment.
func receiveOf(comm ast.Stmt) *ast.UnaryExpr {
	var x ast.Expr
	switch comm := comm.(type) {
	case *ast.ExprStmt:
		x = comm.X
	case *ast.AssignStmt:
		x = comm.Rhs[0]
	}

	for {
		p, ok := x.(*ast.ParenExpr)
		if !ok {
			break
		}

		x = p.X
	}

	return x.(*ast.UnaryExpr)
}

// spawnStem returns the stem of the next spawn of the function being
// written, its symbol and the spawn's count in it, sn_main$spawn1, from
// which the spawn's task and bound are named (lower.SpawnTask), so that
// no module's spawns are named as another's.
func (e *Emitter) spawnStem() string {
	e.nspawn++
	return e.symbol + symbolPart + "spawn" + strconv.Itoa(e.nspawn)
}

// spawnBound returns the name of the variable of the bound of the stack
// of the spawn of stem's task, written once with the linkage of the
// task's own functions, lower.Unbounded until the analysis of the linked
// program writes the bound it proves over it, by its name. It is
// externally initialized, a value the optimizer may not assume, and
// kept by its name (keptByName): an optimizer that merged the variables
// one function reads into one block, as arm64's code generation does,
// would leave the analysis no name to find a bound by.
func (e *Emitter) spawnBound(stem string) string {
	name := lower.SpawnBound(stem)
	if !e.state[name] {
		e.state[name] = true
		link := e.helperLinkage()
		unbounded := uint32(lower.Unbounded)
		put(&e.globalDefs, "@", name, " = ", link, "externally_initialized global i32 ", strconv.Itoa(int(int32(unbounded))), e.group(name, link, true), "\n") // the IR writes an i32 signed
		e.keptByName = append(e.keptByName, name)
	}

	return name
}
