// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// The lowering of calls: what a call names, what it takes and in which
// order, the receiver lent last when it is an owned place.

// A callee is what a call names, resolved once per call: the object its
// name refers to, when it has one, and the signature the call runs.
type callee struct {
	obj    Object     // the function, method, builtin, variant, part or type named; nil for a value called or a type written out
	named  bool       // the callee is a name, bare or selected
	isType bool       // a conversion written as T(x) with T a type expression
	sig    *Signature // what runs: the instance's for a generic function, the callee's type otherwise; nil for a builtin, a variant or a conversion
}

// calledBy resolves what the call x names, by what the typing recorded.
func (c *Checker) calledBy(x *ast.CallExpr) callee {
	var k callee
	id := calleeName(x.Fun)
	if id == nil {
		_, k.isType = unparen(x.Fun).(*ast.TypeExpr)
	} else {
		k.named, k.obj = true, c.info.Uses[id]
		if inst, ok := c.info.Instances[id]; ok {
			k.sig = inst.Type
			return k
		}
	}

	switch k.obj.(type) {
	case *Builtin, *Variant, *Part, *TypeName:
		return k
	}

	k.sig, _ = c.info.Types[x.Fun].(*Signature)
	return k
}

// names reports whether the callee is a name, of a function, a method,
// a builtin, a variant or a type, which is not evaluated.
func (k callee) names() bool {
	switch k.obj.(type) {
	case *Func, *Builtin, *Variant, *Part, *TypeName:
		return true
	case nil:
		return k.isType || k.named && k.sig != nil // a method the language declares, which no object stands for
	}

	return false
}

// makes reports whether the call makes a value rather than running a
// function: a variant's constructor or a conversion.
func (k callee) makes() bool {
	switch k.obj.(type) {
	case *Variant, *Part, *TypeName:
		return true
	}

	return k.isType
}

// conversion reports whether the call is a conversion, T(x).
func (k callee) conversion() bool {
	_, isType := k.obj.(*TypeName)
	return isType || k.isType
}

// builtin returns the builtin the call names, or nil.
func (k callee) builtin() *Builtin {
	b, _ := k.obj.(*Builtin)
	return b
}

// call lowers a call: the callee read when it is a place, the receiver
// read, the arguments left to right, each given to its parameter, the
// receiver lent last, and the call into a temporary. A variant written
// as a call and a conversion make their value from the arguments.
// replace is followed by the store of its value into the place it was
// lent, which the place is evaluated once for.
func (l *lowering) call(x *ast.CallExpr) Operand {
	k := l.c.calledBy(x)
	first := len(l.f.Instrs)
	args, recv := l.callArgs(x, k)
	t := l.typeOf(x)
	tmp := l.temp(t, true, x)
	if src := callSourceIndex(k.sig, recv); src >= 0 && src < len(args) && holdsBorrow(t) {
		l.derives(tmp, args[src]) // a result that borrows from a temporary is of that temporary
	}

	op := OpCall
	if k.makes() {
		op = OpMake
	}

	l.emit(Instr{Op: op, To: tmp, Args: args, Expr: x, Pos: x.Pos()})
	if b := k.builtin(); b != nil && b.id == BuiltinReplace && len(args) == 2 {
		if lent := l.borrowMade(args[0], first); lent != nil { // replace(mut p, v) gives p the value v once what p held is taken: a store, after the call, into the place its first argument lent, evaluated once
			place := lent.Place
			if isBorrow(l.typeOf(lent.Expr)) {
				place = l.sub(place, []byte("*")) // p a borrow, lent again: the store goes into what it points at
			}

			l.f.Temps[tmp.Temp].Carried = true // the result holds what p held before the store lets go of it
			l.emit(Instr{Op: OpStore, Place: place, To: args[1], Expr: lent.Expr, Pos: x.Pos()})
		}
	}

	if isNever(t) { // a call that never returns ends the function: what every open scope declares is dropped
		l.leave(0, x.Pos(), x)
	}

	return tmp
}

// borrowMade returns the instruction, among those from first on, that
// made the borrow temporary o of a place, or nil: a borrow of a value
// made in the statement is of no place.
func (l *lowering) borrowMade(o Operand, first int) *Instr {
	for i := len(l.f.Instrs) - 1; i >= first; i-- {
		if in := &l.f.Instrs[i]; in.Op == OpBorrow && in.To == o {
			return in
		}
	}

	return nil
}

// callSourceIndex is the operand a call's result borrows from, among the
// operands callArgs gives, the receiver first when recv says there is
// one: a receiver that is a borrow, or the argument of the one borrowed
// parameter; -1 for none. A receiver taken by value dies with the call,
// so no returned borrow is of it, and one of what it holds is its
// signature's to say, with keep.
func callSourceIndex(sig *Signature, recv bool) int {
	if sig == nil {
		return -1
	}

	if recv && isBorrow(sig.recv.typ) {
		return 0
	}

	i := borrowedParam(sig)
	if i >= 0 && recv {
		i++
	}

	return i
}

// callSources appends to at the operands a call's result may borrow from,
// as callSourceIndex numbers them: a receiver that is lent, with each
// parameter marked keep; else those marked keep alone; and with none
// marked, what callSourceIndex gives.
func callSources(sig *Signature, recv bool, at []int) []int {
	if sig == nil {
		return at
	}

	before := 0 // the receiver's place, ahead of the parameters'
	lent := recv && isBorrow(sig.recv.typ)
	if recv {
		before = 1
		if lent || sig.recv.keep() {
			at = append(at, 0)
		}
	}

	for i, p := range sig.params {
		if p.keep() {
			at = append(at, before+i)
		}
	}

	if len(at) == 0 {
		if first := callSourceIndex(sig, recv); first >= 0 {
			at = append(at, first)
		}
	}

	return at
}

// callArgs evaluates what a call takes, in order, and returns the
// operands, the receiver's lend first when the callee is a method, and
// whether there is one.
func (l *lowering) callArgs(x *ast.CallExpr, k callee) ([]Operand, bool) {
	if k.conversion() && len(x.Args) == 1 {
		return l.args(l.converted(x, x.Args[0])), false
	}

	if !k.names() {
		if x == l.spawning && !isFuncLit(x.Fun) {
			l.keep(x.Fun, "spawned", x.Fun.Pos()) // the task runs the closure value: one that borrows cannot go; a closure written here moves what it captures instead
		}

		if p, ok := l.placeRead(x.Fun); ok { // a closure held in a variable or a field is read
			l.emit(Instr{Op: OpRead, Place: p, Expr: x.Fun, Pos: x.Fun.Pos()})
		} else {
			called := l.called
			l.called = unparen(x.Fun)
			l.take(l.value(x.Fun, nil)) // a closure written here, or a call that gives a function: made before the arguments
			l.called = called
		}
	}

	start := len(l.argStack)
	var recvPlace Operand
	var recvExpr ast.Expr
	var recv *Var
	if l.c.hasReceiver(x, k.sig) {
		sel := unparen(x.Fun).(*ast.SelectorExpr)
		recv, recvExpr = k.sig.recv, sel.X
		l.argStack = append(l.argStack, Operand{}) // the receiver's place among the operands, filled once it is lent
		if p, ok := l.placeOf(sel.X); ok && isBorrow(recv.typ) {
			l.keys(sel.X)
			recvPlace = p
			l.emit(Instr{Op: OpRead, Place: p, Expr: sel.X, Pos: sel.X.Pos()}) // the receiver is read before the arguments, and lent after them
		} else {
			recvPlace = l.value(sel.X, recv.typ) // a part of a value made here is lent now, a borrow made here is given, a value made here is lent after the arguments and stays the statement's
			if !isBorrow(recv.typ) || l.isBorrowTemp(recvPlace) {
				l.take(recvPlace)
				recv = nil // given, not lent after the arguments
			}
		}
	}

	builtin := k.builtin()
	var kind VariadicKind
	var each Type
	if k.sig != nil && k.sig.variadic {
		kind, each = k.sig.variadicArg()
	}

	formatAt, formats := FormatForm(k.sig, x.Args, l.typeOf)
	for i, arg := range x.Args {
		if formats && i >= formatAt && x == l.deferring { // a deferred call builds its Args when it runs, of what it reads then, as a deferred print does
			a := l.value(arg, Typ[Any])
			l.take(a)
			l.takeParts(a)
			l.argStack = append(l.argStack, a)
			continue
		}

		if formats && i == formatAt { // the format and its arguments, made the Args the parameter takes
			a := l.formatArgs(x, formatAt, k.sig.params[formatAt].typ)
			l.take(a)
			l.takeParts(a)
			l.argStack = append(l.argStack, a)
			break
		}

		if builtin != nil && !(builtin.id == BuiltinReplace && i == 1) { // a builtin reads its arguments, but the value replace puts in the place
			a := l.read(arg)
			if l.isBorrowTemp(a) {
				l.take(a) // lent for the call
			}

			l.argStack = append(l.argStack, a)
			continue
		}

		a, early := Operand{}, false
		if x.Indexed {
			a, early = l.reachedValue(arg) // the key an assignment's place evaluated before the values (eachIndex)
		}

		if !early {
			a = l.passArg(x, k, i, arg, kind, each)
		}

		l.argStack = append(l.argStack, a)
	}

	if recv != nil {
		if r, ok := recv.typ.(*Ref); ok { // the receiver is lent last, after the arguments; a borrow variable is lent again
			recvPlace = l.lendFor(recvPlace, recvExpr, l.refOf(l.typeOf(recvExpr), r))
		}
	}

	if recvExpr != nil {
		l.argStack[start] = recvPlace
	}

	for _, a := range l.argStack[start:] {
		l.given(a)
	}

	args := l.args(l.argStack[start:]...)
	l.argStack = l.argStack[:start]
	return args, recvExpr != nil
}

// formatArgs lowers the format at among the arguments of the call x and
// the arguments after it: each argument lent, as a value made here is,
// and the value of type args, fmt.Args, made of the borrows, which it
// holds for as long as it lives. The Args lends as well what the call
// lays out in its frame, the pairs of each argument's address and the
// function that formats it, a temporary of the statement, laid out
// again when the statement runs again: an Args lives in the statement
// it was written in.
func (l *lowering) formatArgs(x *ast.CallExpr, at int, args Type) Operand {
	f := x.Args[at]
	frame := l.temp(args, true, x) // of the call, not of the format, a constant the program's data holds
	l.emit(Instr{Op: OpMake, To: frame, Expr: x, Pos: f.Pos()})
	start := len(l.argStack)
	l.argStack = append(l.argStack, l.lendAs(frame, x, l.ref(args, false), f.Pos()))
	for _, arg := range x.Args[at+1:] {
		want := l.typeOf(arg)
		if !isBorrow(want) {
			want = l.ref(want, false)
		}

		l.argStack = append(l.argStack, l.value(arg, want))
	}

	made := l.madeAs(args, f, l.argStack[start:], true, f.Pos())
	l.argStack = l.argStack[:start]
	return made
}

// hasReceiver reports whether the call x of sig gives a receiver, first
// among the operands its lowering makes: a method called on a value,
// not a function of a package.
func (c *Checker) hasReceiver(x *ast.CallExpr, sig *Signature) bool {
	sel, ok := unparen(x.Fun).(*ast.SelectorExpr)
	if !ok || sig == nil || sig.recv == nil {
		return false
	}

	_, isPkg := c.info.Uses[selectorBase(sel)].(*PkgName)
	return !isPkg
}

// passArg evaluates the i-th argument arg of the call x to k as the call
// gives it to its parameter, a builtin's but replace's value aside,
// which callArgs reads.
func (l *lowering) passArg(x *ast.CallExpr, k callee, i int, arg ast.Expr, kind VariadicKind, each Type) Operand {
	builtin := k.builtin()
	replaced := builtin != nil && builtin.id == BuiltinReplace && i == 1
	var want Type
	var param *Var
	packed := false
	if k.sig != nil && (i < k.sig.fixed() || k.sig.variadic) {
		param, want, _, packed = argSlot(k.sig, i, x.Ellipsis.IsValid(), kind, each)
	} else if v, ok := k.obj.(*Variant); ok {
		want = l.borrowField(x, v, i) // a ref field given an owned value lends it, as a struct's ref field does
	}

	l.keepArg(arg, i, k, param, packed || replaced, x == l.spawning)

	if r, ok := want.(*Ref); ok && isBorrow(l.typeOf(arg)) && !Identical(r.elem, l.typeOf(arg)) { // a borrow variable passed on is lent again, not moved: a borrow of the variable for the call; given where a borrow of it is wanted, value lends the variable itself
		if p, ok := l.placeOrPart(arg); ok {
			l.emit(Instr{Op: OpRead, Place: p, Expr: arg, Pos: arg.Pos()})
			return l.lendFor(p, arg, l.ref(l.typeOf(arg), r.mut))
		}
	}

	a := l.value(arg, want)
	if want != nil && !isBorrow(want) || k.makes() || replaced || l.isBorrowTemp(a) {
		l.take(a) // given by value, the callee or the variant owns it; a borrow made for the call ends when the call returns
		l.takeParts(a)
	}

	return a
}

// keepArg records where the i-th argument arg of a call goes when it is a
// closure: to a parameter its callee may keep, which the package's end
// decides; stored, by a variant, a parameter that keeps it or a slot that
// does, kept says, a variadic any or the place replace fills; and
// spawned, into the task the call starts, when spawned says so.
func (l *lowering) keepArg(arg ast.Expr, i int, k callee, param *Var, kept, spawned bool) {
	_, variant := k.obj.(*Variant)
	p, callee := declared(k.obj, i)
	switch {
	case p != nil && p.pos != token.NoPos && mayHoldClosure(p.typ):
		l.keepFor(arg, p, callee)
		if spawned {
			l.keep(arg, "spawned", arg.Pos())
		}
	case variant, param != nil && param.kept, kept:
		l.keep(arg, "stored", arg.Pos())
	case spawned:
		l.keep(arg, "spawned", arg.Pos())
	}
}

// lendFor lends the place p, written as e, for the call, as a borrow of
// type ref: the loan ends when the call returns.
func (l *lowering) lendFor(p Operand, e ast.Expr, ref *Ref) Operand {
	t := l.lendAs(p, e, ref, e.Pos())
	l.take(t)
	return t
}

// converted evaluates the operand of a conversion: a borrow seen as
// another type is the borrow itself; the value is taken when it is the
// same value under another name, and read, a copy made, between numbers
// and between a string and its bytes or runes.
func (l *lowering) converted(x *ast.CallExpr, arg ast.Expr) Operand {
	if r, view := l.typeOf(x).(*Ref); view && conversionTakes(pointee(l.typeOf(arg)), r.elem) {
		return l.value(arg, nil) // a borrow seen as another type: the borrow itself, lending what it lends
	}

	if target := l.typeOf(x); conversionTakes(pointee(l.typeOf(arg)), target) {
		a := l.value(arg, target)
		l.take(a)
		return a
	}

	read := l.read(arg)
	if from, to := l.typeOf(arg), l.typeOf(x); read.Read > 0 && !read.IsTemp() && read.Path == "" && bytesAndString(from, to) {
		l.f.Instrs[read.Read-1].Takes = true // the conversion may take the variable's bytes: the passes decide
	}

	return read
}

// bytesAndString reports whether a conversion from a value of type from
// to type to is between a string and its bytes, both owned, either way.
func bytesAndString(from, to Type) bool {
	return from != nil && to != nil && (isString(from) && isByteSlice(to) || isByteSlice(from) && isString(to))
}

// borrowField is the type of the i-th field of the variant v that the
// call x makes, as the call's type has it, Some's of an option of a
// borrow or a generic enum's instance, when it is a borrow; nil
// otherwise.
func (l *lowering) borrowField(x *ast.CallExpr, v *Variant, i int) Type {
	var field Type
	switch t := l.typeOf(x).(type) {
	case *Option:
		if v == SomeVariant {
			field = t.elem
		}
	case *Result:
		switch v {
		case OkVariant:
			field = t.val
		case ErrVariant:
			field = t.err
		}
	case *Named:
		if en, ok := t.Underlying().(*Enum); ok && v.index < len(en.variants) && i < len(en.variants[v.index].fields) {
			field = en.variants[v.index].fields[i].typ
		}
	}

	if !isBorrow(field) {
		return nil
	}

	return field
}
