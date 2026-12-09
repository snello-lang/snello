// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// What a value of the form lends, read off the instructions that make
// it rather than off its expression's shape. A borrow lends the place
// it is made of; a value made from parts, a literal, a tuple or a
// variant, lends what each part lends; a call's result lends what the
// argument it borrows from lends, by the rule for returned borrows, and
// a generic call's what its arguments of a type parameter's type lend;
// the value of an if, a match, a ?? or a ? lends what each value stored
// into it lends. A borrow of a value the statement made, and holds
// until its end, is a borrow of a temporary, unless the value is data
// that lives for the whole program: a literal, a constant, or a string
// chosen among such. Whatever shape an expression has, its value is
// made by these instructions, so the escape check and the rule on a
// borrow of a temporary, which read this, see every shape the same way.

// noLend ends a chain of the instructions that make a temporary: no
// instruction, or no more.
const noLend = -1

// A lentPlace is a place a value lends from: lent, the place itself
// borrowed, ref s; or read, a borrow the place holds passed on, r in
// (r, 1) or a borrow variable lent again. A temporary lent, ref f(),
// is a place too, a temporary operand; a temporary read is a carried
// value, which lends what its holder took where the value was made.
type lentPlace struct {
	place Operand
	lent  bool
	mut   bool      // for a place lent, whether it is lent mut
	moved bool      // for a place read, whether the value was moved out of it: it is given whole, with what it holds
	call  bool      // lent to a call whose result holds it: the result's type says how, since a callee may give a mut borrow of what it was lent ref, as a lock's guard is
	expr  ast.Expr  // for a place a borrow is made of, the expression the borrow is made of, and where
	at    token.Pos // NoPos for a place read
}

// carried reports whether lp is a carried value read.
func (lp lentPlace) carried() bool { return lp.place.IsTemp() && !lp.lent }

// defsOf indexes where each temporary of the form is made, in the
// blocks control reaches: the instruction that makes it, and for the
// value of an if, a match, a ?? or a ?, each store of an arm's value
// into it. It is built once per form, when a value is first followed.
func (m *formBorrows) defsOf() {
	f := m.form
	if m.defsFor == f {
		return
	}

	m.defsFor = f
	m.firstDef = growFilled(m.firstDef, len(f.Temps), noLend)
	m.nextDef = growFilled(m.nextDef, len(f.Instrs), noLend)
	m.following = growFilled(m.following, len(f.Temps), 0)
	for _, b := range f.order {
		blk := f.Blocks[b]
		for i := blk.To - 1; i >= blk.From; i-- { // each block's own in order once the chains are read from their heads
			t := madeInto(&f.Instrs[i])
			if t == NoTemp {
				continue
			}

			m.nextDef[i] = m.firstDef[t]
			m.firstDef[t] = i
		}
	}
}

// growFilled returns s with n elements, each v.
func growFilled(s []int, n, v int) []int {
	if cap(s) < n {
		s = make([]int, n)
	}

	s = s[:n]
	for i := range s {
		s[i] = v
	}

	return s
}

// madeInto is the temporary the instruction makes or stores a value
// into, or NoTemp.
func madeInto(in *Instr) int {
	switch in.Op {
	case OpBorrow, OpMake, OpCall:
		if in.To.IsValue() && in.To.Path == "" {
			return in.To.Temp
		}
	case OpStore:
		if in.Place.IsValue() && in.Place.Path == "" {
			return in.Place.Temp
		}
	}

	return NoTemp
}

// lends returns the temporary a borrow in the value o is of, the first
// met, or NoTemp, and leaves the places o lends from in m.lent, the
// temporaries among them, until the next call of lends, held, partLends,
// bringsBorrow, keptTemporary or partOfTemporary: o a place, read for
// the borrow it holds, or a value made here.
func (m *formBorrows) lends(o Operand) int {
	m.lent = m.lent[:0]
	return m.follow(o)
}

// follow is lends without emptying m.lent: what o lends is added to it.
func (m *formBorrows) follow(o Operand) int {
	if !o.IsTemp() {
		if m.holds(o) {
			m.lent = append(m.lent, lentPlace{place: o, moved: m.movedBefore(o, m.at)})
		}

		return NoTemp
	}

	if o.Temp == NoTemp {
		return NoTemp
	}

	m.defsOf()
	t := o.Temp
	if m.carried[t] {
		m.lent = append(m.lent, lentPlace{place: Temp(t)}) // a carried value: the places it read may have been stored since, and its holder took what they held
		return NoTemp
	}

	if m.following[t] != 0 { // a value made of itself is no value a program makes; followed once
		return NoTemp
	}

	m.following[t] = 1
	defer func() { m.following[t] = 0 }()
	tmp := NoTemp
	outer := m.at
	for i := m.firstDef[t]; i != noLend; i = m.nextDef[i] {
		m.at = i // the operands followed from here are this instruction's
		if found := m.madeBy(&m.form.Instrs[i]); tmp == NoTemp {
			tmp = found
		}
	}

	m.at = outer

	return tmp
}

// movedBefore reports whether the place o, an operand of the
// instruction at, was moved where it was evaluated for it: of the
// instructions before at in its block, the last that names the place
// moves it. Only a value that holds a mut borrow is asked: a move gives
// it whole, with what it holds, where anything else lends it.
func (m *formBorrows) movedBefore(o Operand, at int) bool {
	if o.IsTemp() || !HoldsMutBorrow(m.form.Vars[o.Var].typ) { // asked of the variable: a ref taken out of a value that holds a mut borrow too is a part of what was moved
		return false
	}

	from := 0
	for _, blk := range m.form.Blocks {
		if blk.From <= at && at < blk.To {
			from = blk.From
			break
		}
	}

	for i := at - 1; i >= from; i-- {
		if in := &m.form.Instrs[i]; in.Place == o {
			return in.Op == OpMove
		}
	}

	return false
}

// holds reports whether the place o holds a borrow, which it passes on
// when it is read: its value is or carries one.
func (m *formBorrows) holds(o Operand) bool {
	_, kind, t := m.placeOf(o)
	if kind == notPlace {
		return false
	}

	if t == nil { // a part a pattern binds: what the whole holds
		t = m.form.Vars[o.Var].typ
	}

	return holdsBorrow(t)
}

// madeBy follows what the instruction in, which makes or fills a
// temporary, puts in it.
func (m *formBorrows) madeBy(in *Instr) int {
	switch in.Op {
	case OpBorrow:
		tmp := m.borrowOf(in.Place, in.Mut, m.written(in.To), false)
		if n := len(m.lent); n > 0 && m.lent[n-1].place == in.Place && !in.Place.IsTemp() {
			m.lent[n-1].expr, m.lent[n-1].at = in.Expr, in.Pos // where the place is lent, which a call's result lending it accesses
		}

		return tmp
	case OpStore:
		return m.follow(in.To) // an arm's value, into the value an if, a match, a ?? or a ? gives
	case OpMake:
		return m.madeOf(in)
	case OpCall:
		return m.called(in)
	}

	return NoTemp
}

// written reports whether the borrow made into t is of the place
// itself, written in the program, ref x or mut x, rather than one the
// lowering makes of an owned value given where a borrow is wanted, a
// borrow variable passed on, or a place sliced.
func (m *formBorrows) written(t Operand) bool {
	u, ok := unparen(m.form.Temps[t.Temp].Expr).(*ast.UnaryExpr)
	return ok && (u.Op == token.REF || u.Op == token.MUT)
}

// borrowOf follows a borrow of the place o: a place of a variable lends
// itself, but one whose value is a borrow, lent on where the program
// wrote no ref, passes that borrow on; a part of a value made here
// reached through a borrow it is or holds lends what that borrow lends;
// any other part of it is the temporary, unless it is data that lives
// for the whole program. mut says the place is lent mut; itself says a
// borrow made here is lent itself, its own slot the temporary, as a mut
// view's header is by mut xs[1:].
func (m *formBorrows) borrowOf(o Operand, mut, written, itself bool) int {
	if !o.IsTemp() {
		_, _, t := m.placeOf(o)
		m.lent = append(m.lent, lentPlace{place: o, lent: !isBorrow(t), mut: mut}) // ref x of a borrow variable is x's own borrow passed on, a borrow of a borrow being a borrow of its target
		return NoTemp
	}

	if o.Temp == NoTemp {
		return NoTemp
	}

	if t := m.form.Temps[o.Temp].Type; t == nil || t == Typ[Invalid] {
		return NoTemp // a value the typing refused, reported there
	}

	if m.reachedThroughBorrow(o) && !(itself && o.Path == "") { // a borrow value lent itself is the temporary's own slot
		return m.follow(Temp(o.Temp))
	}

	if m.static(o.Temp) {
		return NoTemp
	}

	m.lent = append(m.lent, lentPlace{place: Temp(o.Temp), lent: true}) // a temporary lent, which what holds the value holds
	return o.Temp
}

// reachedThroughBorrow reports whether the part o of a value made here
// is reached through a borrow: the value is one, or a * on the path is
// of one, so that the part is what the borrow points at and not the
// value's own.
func (m *formBorrows) reachedThroughBorrow(o Operand) bool {
	t := m.form.Temps[o.Temp].Type
	return isBorrow(t) || derefsBorrow(t, o.Path)
}

// derefsBorrow reports whether the path, from a value of type t, goes
// through a * of a borrow, the value or one it holds in a field: what
// the path reaches is then what the borrow points at.
func derefsBorrow(t Type, path string) bool {
	for path != "" && t != nil {
		part, rest, _ := strings.Cut(path, ".")
		path = rest
		if part == "*" && isBorrow(t) {
			return true
		}

		if part[0] == '?' {
			continue // the part a pattern binds, inside the same value
		}

		t = stepType(t, part)
	}

	return false
}

// madeOf follows a value made from parts: a borrow of a value made here,
// ref f(), is a borrow of it; a closure lends what it captures, which
// the closure's own checks decide; a method value, h.m.Push, lends what
// its receiver, its one part, is lent as, which every call of it uses;
// any other value holding a borrow lends what each part lends.
func (m *formBorrows) madeOf(in *Instr) int {
	switch x := unparen(in.Expr).(type) {
	case *ast.FuncLit:
		return NoTemp
	case *ast.SelectorExpr:
		if len(in.Args) == 1 { // the receiver the lowering lent for the method value
			return m.followEach(in.Args)
		}
	case *ast.UnaryExpr:
		if (x.Op == token.REF || x.Op == token.MUT) && len(in.Args) == 1 {
			a := in.Args[0]
			if x.Op == token.MUT && a.IsValue() && a.Path == "" && m.form.Temps[a.Temp].View { // mut s[1:]: a mut borrow of the header the slice expression made in the statement, and through it of what the view lends
				tmp := m.borrowOf(a, true, true, true)
				m.follow(a)
				return tmp
			}

			return m.borrowOf(a, x.Op == token.MUT, true, false)
		}
	}

	if t := m.form.Temps[in.To.Temp].Type; t == nil || !holdsBorrow(t) {
		return NoTemp // a value holding no borrow lends nothing, whatever it is made of
	}

	return m.followEach(in.Args)
}

// followEach follows each of args and returns the first temporary one
// borrows.
func (m *formBorrows) followEach(args []Operand) int {
	tmp := NoTemp
	for _, a := range args {
		if found := m.follow(a); tmp == NoTemp {
			tmp = found
		}
	}

	return tmp
}

// called follows a call's result (resultOf), each place it lends from
// that was lent to the call itself marked so.
func (m *formBorrows) called(in *Instr) int {
	first := len(m.lent)
	tmp := m.resultOf(in)
	for i := first; i < len(m.lent); i++ {
		m.lent[i].call = m.lentTo(in, m.lent[i].place)
	}

	return tmp
}

// lentTo reports whether the place was lent to the call in itself, by
// an operand that is a borrow of it, and not held by a value the call
// was given: the callee was handed the place, and may give back a mut
// borrow of what it was lent ref, as a lock's guard is.
func (m *formBorrows) lentTo(in *Instr, place Operand) bool {
	for _, a := range in.Args {
		if !a.IsValue() || a.Path != "" {
			continue
		}

		if i := m.firstDef[a.Temp]; i != noLend && m.nextDef[i] == noLend {
			if lent := &m.form.Instrs[i]; lent.Op == OpBorrow && lent.Place == place {
				return true
			}
		}
	}

	return false
}

// resultOf follows a call's result, when it holds a borrow: what take
// and replace give holds what the place held, an element a declared
// method reads out holds what the slice holds, and otherwise by the rule
// for returned borrows it lends what the receiver that is a borrow, or
// the argument of the one borrowed parameter, lends; a generic call's
// result lends what each argument of a type parameter's type lends
// (passing.go), and, when its declared result holds no borrow, nothing
// else.
func (m *formBorrows) resultOf(in *Instr) int {
	call, ok := in.Expr.(*ast.CallExpr)
	if t := m.form.Temps[in.To.Temp].Type; !ok || t == nil || !holdsBorrow(t) {
		return NoTemp
	}

	c := m.checker
	k := c.calledBy(call)
	recv := len(in.Args) > len(call.Args) // the receiver comes first, when the callee is a method
	tmp := NoTemp
	passed, generic := c.passed[call]
	if !generic || !passed.only {
		if recv && k.obj == nil { // a method the language declares: its result borrows its receiver
			if m.readsElement(in.Args[0], m.form.Temps[in.To.Temp].Type) {
				tmp = m.followHeld(in.Args[0]) // an element of a slice of borrows read out, by First, Last, Pop or Remove: what the slice holds, not the slice
			} else {
				tmp = m.follow(in.Args[0])
			}
		} else if f, ok := k.obj.(*Func); recv && ok && f.wordKept() {
			tmp = m.followHeld(in.Args[0])  // a method keeping its trait's word: its result holds what the receiver holds, never the receiver
			for _, a := range in.Args[1:] { // and what each argument holds, a lent value's by what it holds, as a generic call's result does
				if found := m.followHeld(a); tmp == NoTemp {
					tmp = found
				}
			}
		} else if b := k.builtin(); b != nil && (b.id == BuiltinTake || b.id == BuiltinReplace) && len(in.Args) > 0 {
			tmp = m.followHeld(in.Args[0]) // the value taken out of the place holds what the place held, and not the place
		} else if src := callSourceIndex(k.sig, recv); src >= 0 && src < len(in.Args) {
			tmp = m.followSource(in.Args[src], m.form.Temps[in.To.Temp].Type)
		}
	}

	if !generic {
		return tmp
	}

	for i, a := range passed.all { // the receiver first when there is one, then the arguments, as the operands are
		if i >= len(in.Args) || !slices.Contains(passed.args, a.x) {
			continue
		}

		found := NoTemp
		if isBorrow(a.decl) {
			found = m.followHeld(in.Args[i]) // a parameter declared ref T: the result holds what the value lent holds, not the borrow
		} else {
			found = m.follow(in.Args[i])
		}

		if tmp == NoTemp {
			tmp = found
		}
	}

	return tmp
}

// readsElement reports whether a method the language declares, called
// on the receiver o, gives what the slice holds as its result, and not
// a borrow of the slice: an element itself, which First, Last, Pop and
// Remove give of a slice of ref borrows, whose ref is the borrow, and
// Pop and Remove of any slice whose elements hold a borrow, which take
// the element out; and a clone of a slice whose elements hold ref
// borrows, a second slice of the same views. An element read out is a
// copy of a view's or a borrow's address into what the slice borrows,
// as an element read by index is. First and Last give a ref of an
// element that is not a ref borrow in its slot, which keeps the slice
// borrowed, so that the slot is not given another value while it is
// read. The receiver is the slice behind each borrow it is lent
// through, a borrow variable lent again being a borrow of a borrow.
func (m *formBorrows) readsElement(o Operand, result Type) bool {
	var recv Type
	if o.IsTemp() {
		if o.Temp != NoTemp {
			recv = m.form.Temps[o.Temp].Type
		}
	} else {
		_, _, recv = m.placeOf(o)
	}

	for r, ok := recv.(*Ref); ok; r, ok = recv.(*Ref) {
		recv = r.elem
	}

	if recv == nil {
		return false
	}

	s, ok := recv.Underlying().(*Slice)
	if !ok {
		return false
	}

	mut, holds := borrowIn(s.elem)
	if !holds {
		return false
	}

	if opt, ok := result.(*Option); ok {
		result = opt.elem
	}

	if Identical(result, recv) {
		return !mut // a clone holds what the first slice holds
	}

	return Identical(result, s.elem)
}

// followSource follows the operand o a call's result of type result
// borrows from.
func (m *formBorrows) followSource(o Operand, result Type) int {
	if view, ok := m.headerOf(o); ok && !m.canHold(result, m.form.Temps[o.Temp].Type) {
		return m.follow(view) // a result that cannot hold the header, a mut int of firstOf(mut s[1:]), points into what the view does
	}

	return m.follow(o)
}

// canHold reports whether a value of type t can hold a value of type u:
// is one, or holds one in an element, a field, a variant or a type
// argument, a named type looked into once. A type parameter, a trait
// and a function can hold anything.
func (m *formBorrows) canHold(t, u Type) bool {
	m.seenNamed = m.seenNamed[:0]
	return m.holdsValue(t, u)
}

func (m *formBorrows) holdsValue(t, u Type) bool {
	if Identical(t, u) {
		return true
	}

	switch t := t.(type) {
	case *TypeParam, *Trait, *Signature:
		return true
	case *Named:
		if slices.Contains(m.seenNamed, t) {
			return false
		}

		m.seenNamed = append(m.seenNamed, t)
		return m.holdsValue(t.Underlying(), u) || m.anyHoldsValue(typeArgs(t), u)
	case *Ref:
		return m.holdsValue(t.elem, u)
	case *Pointer:
		return m.holdsValue(t.elem, u)
	case *Option:
		return m.holdsValue(t.elem, u)
	case *Slice:
		return m.holdsValue(t.elem, u)
	case *Array:
		return m.holdsValue(t.elem, u)
	case *Chan:
		return m.holdsValue(t.elem, u)
	case *Result:
		return m.holdsValue(t.val, u) || m.holdsValue(t.err, u)
	case *Map:
		return m.holdsValue(t.key, u) || m.holdsValue(t.value, u)
	case *Tuple:
		return m.anyHoldsValue(t.elems, u)
	case *Struct:
		return m.fieldsHold(t.fields, u)
	case *Enum:
		for _, v := range t.variants {
			if m.fieldsHold(v.fields, u) {
				return true
			}
		}
	}

	return false
}

func (m *formBorrows) anyHoldsValue(ts []Type, u Type) bool {
	for _, t := range ts {
		if m.holdsValue(t, u) {
			return true
		}
	}

	return false
}

func (m *formBorrows) fieldsHold(vs []*Var, u Type) bool {
	for _, v := range vs {
		if m.holdsValue(v.typ, u) {
			return true
		}
	}

	return false
}

// headerOf returns the view the operand o is a mut borrow of the header
// of, mut s[1:], when it is one.
func (m *formBorrows) headerOf(o Operand) (Operand, bool) {
	if !o.IsValue() || o.Path != "" {
		return Operand{}, false
	}

	m.defsOf()
	i := m.firstDef[o.Temp]
	if i == noLend || m.nextDef[i] != noLend || m.form.Instrs[i].Op != OpMake {
		return Operand{}, false
	}

	in := &m.form.Instrs[i]
	u, ok := unparen(in.Expr).(*ast.UnaryExpr)
	if !ok || u.Op != token.MUT || len(in.Args) != 1 || !in.Args[0].IsValue() || !m.form.Temps[in.Args[0].Temp].View {
		return Operand{}, false
	}

	return in.Args[0], true
}

// held is lends for what the value a borrow o is made of holds, rather
// than for the borrow: a place read for the borrow it holds, or a value
// made here followed; o made otherwise is followed as it is.
func (m *formBorrows) held(o Operand) int {
	m.lent = m.lent[:0]
	return m.followHeld(o)
}

// followHeld is held without emptying m.lent.
func (m *formBorrows) followHeld(o Operand) int {
	if !o.IsValue() || o.Path != "" {
		return m.follow(o)
	}

	m.defsOf()
	i := m.firstDef[o.Temp]
	if i == noLend || m.nextDef[i] != noLend {
		return m.follow(o)
	}

	in := &m.form.Instrs[i]
	switch {
	case in.Op == OpBorrow:
		return m.follow(m.lentValue(in.Place))
	case in.Op == OpMake && m.written(in.To) && len(in.Args) == 1:
		return m.follow(in.Args[0])
	}

	return m.follow(o)
}

// lentValue is where the value a borrow of the place o lends is: o
// itself, or what o points at when o holds a borrow, which lent again
// is a borrow of its target.
func (m *formBorrows) lentValue(o Operand) Operand {
	if !o.IsTemp() && isBorrow(m.operandType(o)) {
		o.Path = joinPath(o.Path, "*")
	}

	return o
}

// static reports whether the value made into t is data that lives for
// the whole program: a literal or a constant, or a string each value
// stored into which is so. A number chosen by an if is copied into the
// if's value, which a borrow would point at after the statement drops
// it; a string's bytes are where the literal put them.
func (m *formBorrows) static(t int) bool {
	m.defsOf()
	c, f := m.checker, m.form
	made := false
	for i := m.firstDef[t]; i != noLend; i = m.nextDef[i] {
		in := &f.Instrs[i]
		switch {
		case in.Op == OpMake && len(in.Args) == 0 && c.static(in.Expr):
		case in.Op == OpStore && in.To.IsValue() && in.To.Path == "" && stringValue(f.Temps[in.To.Temp].Type) && m.static(in.To.Temp):
		default:
			return false
		}

		made = true
	}

	return made
}

// stringValue reports whether a value of type t, stored into the value
// of an if or a match, is a string: t is string, or t is nil, the value
// of an if that follows an else, which the typing gives no type of its
// own and whose arms static checks one by one.
func stringValue(t Type) bool {
	return t == nil || isString(t)
}

// throughBorrow reports whether the place o is reached through a
// borrow on its path: a * of a borrow the variable is, or holds in a
// field, so that the place is what the borrow points at.
func (m *formBorrows) throughBorrow(o Operand) bool {
	return derefsBorrow(m.form.Vars[o.Var].typ, o.Path)
}

// partOfTemporary returns the expression of a value the statement made
// that the operand o, given to a deferred call, borrows from, or nil:
// the deferred call keeps the value it is given, the whole of a value
// made for it, but not what that value lends, nor a part, a view or
// what a call's result borrows of a value made here, which the defer
// statement drops before the call runs.
func (m *formBorrows) partOfTemporary(o Operand) ast.Expr {
	if !o.IsValue() {
		return nil
	}

	if o.Path == "" {
		m.defsOf()
		if i := m.firstDef[o.Temp]; i != noLend && m.nextDef[i] == noLend {
			in := &m.form.Instrs[i]
			if in.Op == OpBorrow && in.Place.IsValue() && in.Place.Path == "" && !m.form.Temps[o.Temp].View {
				o = Temp(in.Place.Temp) // the value made for the call, kept by it: what it lends is what matters
			}
		}
	}

	if tmp := m.lends(o); tmp != NoTemp && tmp != o.Temp {
		return m.form.Temps[tmp].Expr
	}

	if o.Path != "" && !m.reachedThroughBorrow(o) {
		return m.form.Temps[o.Temp].Expr // a part of the value, which goes with it
	}

	return nil
}

// bringsBorrow reports whether the value o lends a place or a
// temporary: what the value a borrow o is made of holds, when lent says
// the parameter takes it lent.
func (m *formBorrows) bringsBorrow(o Operand, lent bool) bool {
	tmp := NoTemp
	if lent {
		tmp = m.held(o)
	} else {
		tmp = m.lends(o)
	}

	return tmp != NoTemp || len(m.lent) > 0
}

// partLends is lends for the part of a value a pattern binds, o a
// value made here and the path the pattern took: an element of a tuple
// or a field of a variant made here lends what the operand it was made
// from lends, and any other part what the whole lends.
func (m *formBorrows) partLends(o Operand) int {
	for o.IsValue() && o.Path != "" && !m.carried[o.Temp] { // a carried value's parts are what its holder holds
		part, rest, _ := strings.Cut(o.Path, ".")
		args, ok := m.partsOf(o.Temp, part)
		if !ok {
			break
		}

		if part[1] < '0' || part[1] > '9' { // a variant's name: the field's index follows
			part, rest, _ = strings.Cut(rest, ".")
			if part == "" || part[0] != '?' {
				break
			}
		}

		i, err := strconv.Atoi(part[1:])
		if err != nil || i >= len(args) {
			break
		}

		o = args[i]
		if !o.IsTemp() {
			if rest != "" {
				o.Path = joinPath(o.Path, rest)
			}

			return m.lends(o)
		}

		o.Path = rest
	}

	if !o.IsTemp() {
		return m.lends(o)
	}

	return m.lends(Temp(o.Temp))
}

// borrowedOf returns what the temporary t is a borrow of, when one
// borrow, written or made by the lowering, is all that makes it.
func (m *formBorrows) borrowedOf(t int) (Operand, bool) {
	m.defsOf()
	i := m.firstDef[t]
	if i == noLend || m.nextDef[i] != noLend {
		return Operand{}, false
	}

	in := &m.form.Instrs[i]
	switch {
	case in.Op == OpBorrow:
		return in.Place, true
	case in.Op == OpMake && m.written(in.To) && len(in.Args) == 1:
		return in.Args[0], in.Args[0].Temp != NoTemp || !in.Args[0].IsTemp()
	}

	return Operand{}, false
}

// cutStep cuts the first step off path: a part, or a variant's name and
// its field's index together, "?Some.?0", which partType reads as one
// step.
func cutStep(path string) (step, rest string) {
	step, rest, _ = strings.Cut(path, ".")
	if rest != "" && len(step) > 1 && step[0] == '?' && (step[1] < '0' || step[1] > '9') {
		index, after, _ := strings.Cut(rest, ".")
		return path[:len(step)+1+len(index)], after
	}

	return step, rest
}

// reachedThrough walks path from a value of type t and reports whether
// it steps into what a ref points at: a place a ref reaches is read
// only, all the way down.
func reachedThrough(t Type, path string) bool {
	for path != "" && t != nil {
		var step string
		step, path = cutStep(path)
		if r, ok := t.(*Ref); ok && !r.mut {
			return true // a field, an element or a pattern's part of what a ref reaches, or the value itself
		}

		t = partType(t, step)
	}

	return false
}

// partType is the type of the part path of a value of type t: through
// a borrow or a pointer, an element, a field, a tuple's element or a
// variant's field, as a pattern names them, a part of a borrow being
// the part of what it points at; nil when it is not known.
func partType(t Type, path string) Type {
	for path != "" && t != nil {
		part, rest, _ := strings.Cut(path, ".")
		path = rest
		if r, ok := t.(*Ref); ok && part != "*" {
			t = r.elem // a part of what a borrow points at, as a pattern or an element through it reaches
		}

		if part[0] != '?' {
			next := stepType(t, part)
			if next == t && part != "*" {
				return nil // a part stepType does not know, which it answers with t
			}

			t = next
			continue
		}

		if len(part) < 2 {
			return nil
		}

		if part[1] >= '0' && part[1] <= '9' { // a tuple's element
			i, err := strconv.Atoi(part[1:])
			if err != nil {
				return nil
			}

			tu, ok := t.Underlying().(*Tuple)
			if !ok || i >= len(tu.elems) {
				return nil
			}

			t = tu.elems[i]
			continue
		}

		index, after, _ := strings.Cut(path, ".") // a variant's name, then its field's index
		path = after
		i, err := strconv.Atoi(strings.TrimPrefix(index, "?"))
		if err != nil {
			return nil
		}

		t = variantField(t, part[1:], i)
	}

	return t
}

// variantField is the type of the i-th field of the variant named name
// of a value of type t, an option's Some, a result's Ok or Err, or an
// enum's, nil when it has none.
func variantField(t Type, name string, i int) Type {
	switch u := t.Underlying().(type) {
	case *Option:
		if name == "Some" && i == 0 {
			return u.elem
		}
	case *Result:
		switch {
		case name == "Ok" && i == 0:
			return u.val
		case name == "Err" && i == 0:
			return u.err
		}
	case *Enum:
		for _, v := range u.variants {
			if v.name == name && i < len(v.fields) {
				return v.fields[i].typ
			}
		}
	}

	return nil
}

// partsOf returns what the value made into t was made from, when it is
// one tuple made here, or one variant named by part, ?Name: the
// operands its elements or fields were given.
func (m *formBorrows) partsOf(t int, part string) ([]Operand, bool) {
	if len(part) < 2 || part[0] != '?' {
		return nil, false
	}

	m.defsOf()
	i := m.firstDef[t]
	if i == noLend || m.nextDef[i] != noLend || m.form.Instrs[i].Op != OpMake {
		return nil, false
	}

	in := &m.form.Instrs[i]
	switch x := unparen(in.Expr).(type) {
	case *ast.TupleExpr:
		return in.Args, part[1] >= '0' && part[1] <= '9'
	case *ast.CallExpr:
		v, ok := m.checker.calleeOf(x).(*Variant)
		return in.Args, ok && v.name == part[1:]
	}

	return nil, false
}
