// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// elementParam, keyParam and errorParam stand for the types a
// predeclared method's container holds, so that the method's signature
// is read as a generic function's is: Push takes a mut []T and a T.
var (
	elementParam = NewTypeParam(NewTypeName(token.NoPos, "T", nil), 0)
	errorParam   = NewTypeParam(NewTypeName(token.NoPos, "E", nil), 1)
)

// makes records a value made from its parts: each part is given to the
// part of the value it fills.
func (p *regionPass) makes(i int, in *Instr) {
	p.views = slices.DeleteFunc(p.views, func(v operandView) bool { return v.expr == in.Expr }) // the place of a compound assignment, whose value is kept where it is read
	for _, a := range in.Args {
		p.useOperand(a)
		p.usePieces(in, a)
		p.keepRead(i, a)
	}

	to := p.nodes[p.temporary(in.To.Temp)]
	defer func() { p.define(to.regions) }()
	if in.binary != token.ILLEGAL { // j += k through the type's own operator is a call of its method, as j + k is
		p.operator(OperatorMethod(pointee(p.checker.info.Types[in.Expr]), in.binary, false), in, to)
		return
	}

	if len(to.regions) == 0 {
		return
	}

	if IsFormatArgs(to.typ) { // the Args a call builds of its arguments holds a borrow of each
		p.allInto(in.Args, to.regions[0])
		return
	}

	switch x := unparen(in.Expr).(type) {
	case *ast.FuncLit:
		p.allInto(in.Args, to.regions[0])
		return
	case *ast.CompositeLit:
		if len(in.Args) != 1 || !p.sameValue(in, in.Args[0]) {
			p.literal(x, in, to)
			return
		}
	case *ast.TupleExpr:
		if len(in.Args) == len(x.Elts) && !(len(in.Args) == 1 && p.sameValue(in, in.Args[0])) {
			for i, a := range in.Args {
				if part, ok := to.tupleElement(i); ok {
					p.given(a, part, in.Expr, in.Pos)
				}
			}

			return
		}
	case *ast.UnaryExpr:
		if (x.Op == token.REF || x.Op == token.MUT) && len(in.Args) == 1 && !p.sameValue(in, in.Args[0]) {
			p.lendMade(x, in, to)
			return
		}
	case *ast.CallExpr:
		if !(len(in.Args) == 1 && p.sameValue(in, in.Args[0])) { // a variant or a conversion, written as a call
			p.variant(p.checker.calledBy(x), in, to)
			return
		}
	case *ast.CoalesceExpr, *ast.TryExpr:
		if len(in.Args) != 1 || !p.sameValue(in, in.Args[0]) {
			p.unwraps(in, to)
			return
		}
	case *ast.SelectorExpr:
		if _, method := to.typ.(*Signature); method { // a method value holds its receiver
			p.allInto(in.Args, to.regions[0])
			return
		}
	}

	for _, a := range in.Args { // one value carried, or the operands of an operator, which gives none of them
		if len(in.Args) == 1 {
			p.given(a, to, in.Expr, in.Pos)
		}
	}
}

// usePieces uses what the pieces of a string sum view: a + b + c joins
// the three at once, so the sum a + b, an operand of the rest, is no
// value yet, and its own operands are read where the last is.
func (p *regionPass) usePieces(in *Instr, a Operand) {
	if !p.joins(in) || !a.IsValue() || a.Path != "" {
		return
	}

	i := p.firstMade[a.Temp]
	if i == noInstr || !p.joins(&p.form.Instrs[i]) {
		return
	}

	for _, piece := range p.form.Instrs[i].Args {
		p.useOperand(piece)
		p.usePieces(&p.form.Instrs[i], piece)
	}
}

// sameValue reports whether the operand is the value the instruction
// makes, carried into a temporary of its own.
func (p *regionPass) sameValue(in *Instr, a Operand) bool {
	return p.form.Temps[in.To.Temp].Carried || a.IsTemp() && a.Temp != NoTemp && a.Path == "" && p.form.Temps[a.Temp].Expr == in.Expr
}

// allInto gives everything the operands hold to the region g.
func (p *regionPass) allInto(args []Operand, g region) {
	for _, a := range args {
		if a.IsTemp() && a.Temp == NoTemp {
			continue
		}

		if r := p.place(a); r.known {
			r.typ.every(func(h region) { p.flow(h, g) })
		}
	}
}

// lendMade records a borrow written of a value made in the statement, or
// of a mut view, whose header is a slot the borrow is of.
func (p *regionPass) lendMade(x *ast.UnaryExpr, in *Instr, to regioned) {
	a := in.Args[0]
	if a.IsTemp() && a.Temp == NoTemp {
		return
	}

	r := p.place(a)
	if !r.known {
		return
	}

	if !isBorrow(r.typ.typ) {
		p.lent[in.To.Temp] = p.borrow(r, to, x.Op == token.MUT, x.X, in.Pos)
		return
	}

	p.give(r.typ, to)
	if a.IsTemp() && p.form.Temps[a.Temp].Slot {
		g := p.fresh()
		p.loans = append(p.loans, regionLoan{place: r.place, region: g, step: p.step(), mut: x.Op == token.MUT, expr: x.X, pos: in.Pos})
		p.flow(g, to.regions[0])
	}
}

// unwraps gives what an option or a result holds.
func (p *regionPass) unwraps(in *Instr, to regioned) {
	for _, a := range in.Args {
		if a.IsTemp() && a.Temp == NoTemp {
			continue
		}

		name := SomeVariant.name
		r := p.place(a)
		behind := r.typ
		for isBorrow(behind.typ) {
			behind, _, _, _ = behind.target()
			behind = behind.resolved()
		}

		if behind.typ != nil {
			if _, result := behind.typ.Underlying().(*Result); result {
				name = OkVariant.name
			}
		}

		a.Path = joinPath(a.Path, "?"+name+".?0")
		p.given(a, to, in.Expr, in.Pos)
	}
}

// literal gives each element of a literal to the field or the element it
// fills; a value written for every field goes to all of them.
func (p *regionPass) literal(x *ast.CompositeLit, in *Instr, to regioned) {
	next := 0
	take := func() (Operand, bool) {
		if next >= len(in.Args) {
			return Operand{}, false
		}

		next++
		return in.Args[next-1], true
	}
	elem, isList := to.element()
	key, value, isMap := to.entry()
	st, _ := to.underlying().typ.(*Struct)
	for i, elt := range x.Elts {
		name := ""
		if st != nil && i < len(st.fields) {
			name = st.fields[i].name
		}

		each := false
		switch e := elt.(type) {
		case *ast.KeyValueExpr:
			id, isName := e.Key.(*ast.Ident)
			if !isName || p.checker.info.Types[e.Key] != nil {
				if a, ok := take(); ok && isMap { // an index holds no borrow
					p.given(a, key, in.Expr, in.Pos)
				}
			} else {
				name = id.Name
			}
		case *ast.PartsElt:
			each = true
		}

		a, ok := take()
		if !ok {
			return
		}

		switch {
		case isList:
			p.given(a, elem, in.Expr, in.Pos)
		case isMap:
			p.given(a, value, in.Expr, in.Pos)
		case each || st == nil:
			if r := p.place(a); r.known {
				pour(r.typ, to, p.relates)
			}
		default:
			if f, ok := to.field(name); ok {
				p.given(a, f, in.Expr, in.Pos)
			}
		}
	}
}

// Calls.

// calls records a call: the callee's signature is read with regions of
// its own, each argument is given to its parameter, and the result is
// given from the type the signature says.
func (p *regionPass) calls(i int, in *Instr) {
	for _, a := range in.Args {
		p.useOperand(a)
		p.keepRead(i, a)
	}

	if in.Send {
		return // a channel carries nothing that holds a borrow
	}

	to := p.nodes[p.temporary(in.To.Temp)]
	switch x := in.Expr.(type) {
	case *ast.CallExpr:
		p.callExpr(i, x, in, to)
	case *ast.UnaryExpr:
		p.operator(OperatorMethod(pointee(p.checker.info.Types[x.X]), x.Op, true), in, to)
	case *ast.BinaryExpr:
		p.operator(OperatorMethod(pointee(p.checker.info.Types[x.X]), x.Op, false), in, to)
	}

	p.define(to.regions)
}

func (p *regionPass) operator(fn *Func, in *Instr, to regioned) {
	if fn == nil {
		return
	}

	sig, _ := fn.typ.(*Signature)
	p.give(p.callOf(fn, sig, true, p.typesOf(in.Args), in), to)
}

// typesOf is the types of the operands with their regions, kept until
// the next call is recorded.
func (p *regionPass) typesOf(args []Operand) []regioned {
	p.arguments = slices.Grow(p.arguments[:0], len(args))[:len(args)]
	types := p.arguments
	for i, a := range args {
		types[i] = regioned{}
		if a.IsTemp() && a.Temp == NoTemp {
			continue
		}

		if r := p.place(a); r.known {
			types[i] = r.typ
		} else {
			types[i] = r.whole
		}
	}

	return types
}

func (p *regionPass) callExpr(i int, x *ast.CallExpr, in *Instr, to regioned) {
	k := p.checker.calledBy(x)
	args := p.typesOf(in.Args)
	if k.obj == nil || !k.names() {
		if callee, ok := p.calleeOf(i, x); ok {
			p.useOperand(callee)
		}
	}

	if len(to.regions) == 0 && to.env == nil && !slices.ContainsFunc(args, holdsBehind) {
		return // nothing the call is given can be kept in another, and it gives nothing
	}

	if b := k.builtin(); b != nil {
		p.builtin(b, args, in, to)
		return
	}

	if k.sig == nil {
		for _, a := range args {
			pour(a, to, p.relates)
		}

		return
	}

	receiver := p.checker.hasReceiver(x, k.sig) // not counted from the operands: an Args is one operand for a format and its arguments
	fn, _ := k.obj.(*Func)
	if fn == nil && receiver && len(args) > 0 {
		if decl, env := p.predeclared(x, args[0]); decl != nil {
			p.bindInto(env, decl, k.sig, in)
			p.give(p.called(decl, env, true, false, args, nil, x.Ellipsis.IsValid(), in), to)
			return
		}
	}

	p.sourcesAt = callSources(k.sig, receiver, p.sourcesAt[:0])
	for _, source := range p.sourcesAt {
		if source >= len(in.Args) || k.sig.stores(source, receiver, true) {
			continue
		}

		if view, ok := p.headerOf(in.Args[source]); ok && !canHold(to.typ, p.form.Temps[in.Args[source].Temp].Type) {
			args[source] = p.place(view).typ // a result that cannot hold the view's header points into what the view does
			p.useOperand(view)
		}
	}

	p.give(p.callOf(fn, k.sig, receiver, args, in), to)
}

// holdsBehind reports whether a value of type r holds more than the
// borrow it is itself: what a callee may store another borrow in, or
// take one out of.
func holdsBehind(r regioned) bool {
	if r.env != nil {
		return true // a part of a generic type, whose arguments may hold any
	}

	own := 0
	if isBorrow(r.typ) {
		own = 1
	}

	return len(r.regions) > own
}

// calleeOf returns the closure the call x, the i-th instruction, runs:
// one held in a variable, or written there. It is read where it runs,
// after the arguments.
func (p *regionPass) calleeOf(i int, x *ast.CallExpr) (Operand, bool) {
	fun := unparen(x.Fun)
	for j := i - 1; j >= 0; j-- {
		in := &p.form.Instrs[j]
		switch {
		case in.Op == OpRead && in.Expr == x.Fun:
			return in.Place, true
		case in.Op == OpMake && in.Expr != nil && unparen(in.Expr) == fun, in.Op == OpCall && in.Expr != nil && unparen(in.Expr) == fun:
			return in.To, true
		}
	}

	return Operand{}, false
}

// builtin records a call of a builtin: take gives the value a place
// held, and replace takes one for it; no other gives a borrow.
func (p *regionPass) builtin(b *Builtin, args []regioned, in *Instr, to regioned) {
	if b.id != BuiltinTake && b.id != BuiltinReplace || len(args) == 0 || args[0].typ == nil {
		for _, a := range args {
			pour(a, to, p.relates)
		}

		return
	}

	held, _, _, ok := args[0].target()
	if !ok {
		return
	}

	p.give(held, to)
	if len(args) > 1 {
		p.given(in.Args[1], held, in.Expr, in.Pos)
	}
}

// variant records a variant written as a call, or a conversion.
func (p *regionPass) variant(k callee, in *Instr, to regioned) {
	for i, a := range in.Args {
		if v, ok := k.obj.(*Variant); ok {
			if part, ok := to.variantPart(v.name, i); ok {
				p.given(a, part, in.Expr, in.Pos)
			}

			continue
		}

		p.given(a, to, in.Expr, in.Pos)
	}
}

// predeclared returns the signature of the predeclared method the call x
// names on the receiver, written over type parameters for what the
// receiver holds, and what they stand for; nil for a method of a type
// that holds nothing.
func (p *regionPass) predeclared(x *ast.CallExpr, receiver regioned) (*Signature, *regionEnv) {
	sel, ok := unparen(x.Fun).(*ast.SelectorExpr)
	if !ok {
		return nil, nil
	}

	for isBorrow(receiver.typ) {
		receiver, _, _, _ = receiver.target()
		receiver = receiver.resolved()
	}

	if receiver.typ == nil {
		return nil, nil
	}

	base := receiver.underlying()
	var over Type
	env := p.newEnv()
	env.params = append(env.params, elementParam)
	hold := func(r regioned) { env.args = append(env.args, p.withRegions(r.resolved().typ, r.resolved().env)) }
	switch t := base.typ.(type) {
	case *Slice:
		hold(base.part(t.elem, 0))
		over = NewSlice(elementParam)
	case *Array:
		hold(base.part(t.elem, 0))
		over = NewSlice(elementParam)
	case *Option:
		hold(base.part(t.elem, 0))
		over = NewOption(elementParam)
	case *Result:
		hold(base.part(t.val, 0))
		hold(base.part(t.err, regionCount(t.val, base.env)))
		env.params = append(env.params, errorParam)
		over = NewResult(elementParam, errorParam)
	case *Map:
		key, value, _ := base.entry()
		hold(key)
		hold(value)
		env.params = append(env.params, errorParam)
		over = NewMap(elementParam, errorParam)
	default:
		return nil, nil
	}

	sig := builtinMethod(over, sel.Sel.Name)
	if sig == nil {
		return nil, nil
	}

	decl := *sig
	if r, lent := sig.recv.typ.(*Ref); lent {
		decl.recv = param("", &Ref{over, r.mut})
	}

	return &decl, env
}

// bindInto adds to env what the type parameters of decl stand for in the
// instance inst, whose call is made by the instruction in, or nil: those
// env has aside.
func (p *regionPass) bindInto(env *regionEnv, decl, inst *Signature, in *Instr) {
	var call *ast.CallExpr
	if in != nil {
		call, _ = in.Expr.(*ast.CallExpr)
	}

	for _, b := range p.checker.bindingsOf(call, decl, inst) {
		if !env.knows(b.p) {
			env.params = append(env.params, b.p)
			env.args = append(env.args, p.withRegions(b.arg, nil).resolved())
		}
	}
}

// callOf records a call of fn, or of a function value when fn is nil,
// whose signature in the call is inst, and returns the result's type.
func (p *regionPass) callOf(fn *Func, inst *Signature, receiver bool, args []regioned, in *Instr) regioned {
	decl, env := inst, (*regionEnv)(nil)
	var word []bool
	if fn != nil {
		if g, ok := fn.Origin().typ.(*Signature); ok && inst != nil && g.generic() {
			decl, env = g, p.newEnv()
			p.bindInto(env, g, inst, in)
		}

		if fn.wordKept() {
			word = p.checker.wordParams(fn, decl)
		}
	}

	if decl == nil {
		return regioned{}
	}

	if fn == nil && decl.generic() { // of a type parameter of the body's own
		p.standsIn(decl)
		env = p.env
	}

	spread := false
	if in != nil {
		if x, ok := in.Expr.(*ast.CallExpr); ok {
			spread = x.Ellipsis.IsValid()
		}
	}

	result := p.called(decl, env, receiver && decl.recv != nil, opaqueCall(fn, decl), args, word, spread, in)
	if fn == nil && env != nil && decl.recv == nil { // a function value: what it gives is what its signature says it makes
		makes := declarationTies{functions: []*Signature{decl}}
		makes.ties(env, args, p.relates, p.lends)
		for _, v := range decl.params { // a borrow its result writes may be of what a type parameter's value holds
			regioned{typ: v.typ, env: env}.everyArgument(v.typ, func(h region) {
				for _, g := range result.regions {
					p.lends(h, g)
				}
			})
		}
	}

	return result
}

// generic reports whether the signature names a type parameter, its own
// or its receiver's type's.
func (s *Signature) generic() bool {
	var found [4]*TypeParam
	if len(s.tparams) > 0 || s.recv != nil && len(typeParamsIn(s.recv.typ, found[:0])) > 0 {
		return true
	}

	for _, p := range s.params {
		if len(typeParamsIn(p.typ, found[:0])) > 0 {
			return true
		}
	}

	return len(typeParamsIn(s.results, found[:0])) > 0
}

// wordParams says which parameters of fn, an implementation keeping its
// trait's word, its result may hold the borrows of; every one when the
// declaration was checked elsewhere.
func (c *Checker) wordParams(fn *Func, decl *Signature) []bool {
	root := fn
	for root.origin != nil {
		root = root.origin
	}

	if w := c.words[root]; w != nil {
		return w.param
	}

	all := make([]bool, len(decl.params))
	for i := range all {
		all[i] = true
	}

	return all
}

// called gives each argument to its parameter in decl, read with regions
// of the call's own, and returns the result's type.
func (p *regionPass) called(decl *Signature, env *regionEnv, receiver, opaque bool, args []regioned, word []bool, spread bool, in *Instr) regioned {
	params := p.wanted[:0]
	defer func() { p.wanted = params }()
	first := 0
	if receiver {
		recv := p.asParameter(decl.recv.typ, env)
		params, first = append(params, recv), 1
		if len(args) > 0 {
			p.giveArgument(args[0], recv)
		}
	}

	kind, each := decl.variadicArg()
	for i := range decl.params {
		params = append(params, p.asParameter(decl.params[i].typ, env))
	}

	for i := first; i < len(args); i++ {
		if i-first >= decl.fixed() && (kind == VariadicAny || !decl.variadic) {
			break
		}

		_, t, at, packed := argSlot(decl, i-first, spread, kind, each)
		want := params[first+at]
		if !Identical(t, decl.params[at].typ) || packed { // one argument of a variadic parameter, whose slice holds it
			if list, _, _, ok := want.target(); ok {
				want = list
			}

			elem, ok := want.element()
			if !ok {
				continue
			}

			if r, lent := t.(*Ref); lent && !isBorrow(elem.resolved().typ) {
				want = regioned{r, append([]region{p.fresh()}, elem.regions...), env}
			} else {
				want = elem
			}
		}

		p.giveArgument(args[i], want)
	}

	p.tieCall(decl, env, params)
	p.keeping(decl, params, receiver, opaque, p.relates)
	result := p.resultOf(decl, params, receiver, env, word, p.relates)
	p.lentAs(decl, params, receiver, opaque, in)
	return result
}

// tieCall makes what the declaration called says of its type parameters,
// which env says what stand for, with params what its receiver and its
// parameters are given.
func (p *regionPass) tieCall(decl *Signature, env *regionEnv, params []regioned) {
	if env == nil {
		return
	}

	said := declarationTies{}
	if env != p.env {
		said.params = env.params
	}

	for _, v := range decl.params {
		said.walk(v.typ, nil)
	}

	if !said.none() {
		said.ties(env, params, p.relates, p.lends)
	}
}

func (p *regionPass) giveArgument(arg, want regioned) {
	if arg.typ != nil {
		p.give(arg, want)
	}
}

// lentAs holds each place lent to a call, once the call returns, as what
// may be done with it by what holds it then: the result, or an argument
// the callee may have stored it in. One lent ref that a mut borrow may be
// reached through is held mut: a lock's guard changes what the lock
// keeps, so the lock is not taken again while the guard is used. One lent
// mut where nothing left holds a mut borrow is held ref: the call is
// over, and what is left of it only reads.
func (p *regionPass) lentAs(decl *Signature, params []regioned, receiver, opaque bool, in *Instr) {
	if in == nil || in.Op != OpCall {
		return
	}

	p.sourcesAt = callSources(decl, receiver, p.sourcesAt[:0])
	for _, source := range p.sourcesAt {
		if source >= len(in.Args) || source >= len(params) || !isBorrow(params[source].typ) {
			continue
		}

		a := in.Args[source]
		if !a.IsTemp() || a.Temp == NoTemp || a.Path != "" || p.lent[a.Temp] < 0 {
			continue
		}

		stored := decl.stores(source, receiver, opaque) && decl.storesMut(source, receiver, opaque)
		loan := &p.loans[p.lent[a.Temp]]
		switch {
		case !isMut(params[source].typ):
			if HoldsMutBorrow(decl.results) || stored && lendsMut(pointee(params[source].typ), nil) {
				loan.mut, loan.quiet = true, false
			}
		case !stored && !p.nodes[p.temporary(in.To.Temp)].holdsMut():
			loan.eased = p.step()
		}
	}
}

// resultOf is the result's type with the regions the rule for returned
// borrows gives it: each borrow in it lasts as its sources do, the
// receiver that is a borrow, the one borrowed parameter, or those marked
// keep (callSources). What may be
// written through in the result is the source's own, both ways. tie is
// given each relation the rule says, which a call makes and a body may
// rely on. With word, a trait's, the result holds what the receiver and
// the parameters word marks hold, and no borrow of the receiver.
func (p *regionPass) resultOf(decl *Signature, params []regioned, receiver bool, env *regionEnv, word []bool, tie func(from, to region)) regioned {
	n := regionCount(decl.results, env)
	if n == 0 {
		return regioned{decl.results, nil, env}
	}

	r := &p.outcome
	*r = resultRegions{pass: p, env: env, tie: tie, lasts: p.fresh(), sources: r.sources[:0], held: r.held[:0]}
	first := 0
	if receiver {
		first = 1
	}

	inner := func(source regioned) {
		behind, _, _, lent := source.target()
		if lent {
			source = behind
		}

		r.sources = append(r.sources, resultSource{source, lent})
		source.every(func(g region) { tie(g, r.lasts) })
	}
	marked := receiver && decl.recv.keep() || slices.ContainsFunc(decl.params, func(v *Var) bool { return v.keep() })
	if word != nil {
		held := r.held[:0]
		if receiver && len(params) > 0 {
			held = append(held, params[0])
		}

		for i, marked := range word {
			if marked && first+i < len(params) {
				held = append(held, params[first+i])
			}
		}

		r.held = held
		if !marked && !slices.ContainsFunc(held, func(source regioned) bool { return !Identical(source.typ, decl.results) }) { // an operator of a type gives one of it: what its operands hold, part by part
			result := p.withRegions(decl.results, env)
			for _, source := range held {
				relate(source, result, tie)
			}

			return result
		}

		for _, source := range held {
			inner(source)
		}
	}

	if word == nil || marked {
		var sources [4]int
		for _, source := range callSources(decl, receiver, sources[:0]) {
			if source >= len(params) || word != nil && !decl.operand(source, receiver).keep() {
				continue
			}

			if _, lasts, _, ok := params[source].target(); ok {
				tie(lasts, r.lasts)
			}

			inner(params[source])
		}
	}

	return regioned{decl.results, r.fill(decl.results, false, nil), env}
}

// A resultRegions gives a result's borrows their regions: lasts, how
// long each lasts, and for what may be written through them the regions
// of the source itself.
type resultRegions struct {
	pass    *regionPass
	env     *regionEnv
	tie     func(from, to region)
	lasts   region
	sources []resultSource
	held    []regioned // the receiver and the parameters a trait's word says the result holds
	shared  region
	made    bool
}

// A resultSource is what a result's borrows come from: what is behind a
// borrow the call is lent, or a value it is given.
type resultSource struct {
	regioned
	lent bool
}

// everyShared calls f with each region of what may be written through
// the source: all that is behind a borrow, and of a value given only
// what its own borrows point at.
func (s resultSource) everyShared(f func(region)) {
	if s.lent {
		s.every(f)
	} else {
		s.everyBehind(f)
	}
}

// within is the region of what may be written through a result: tied
// both ways to what may be written through the source.
func (r *resultRegions) within() region {
	if !r.made {
		r.made, r.shared = true, r.pass.fresh()
		for _, source := range r.sources {
			source.everyShared(func(g region) {
				r.tie(g, r.shared)
				r.tie(r.shared, g)
			})
		}

		r.tie(r.shared, r.lasts)
	}

	return r.shared
}

// fill appends the regions of the type t found in the result, behind a
// mut borrow when written says so.
func (r *resultRegions) fill(t Type, written bool, out []region) []region {
	which := func(written bool) region {
		if written {
			return r.within()
		}

		return r.lasts
	}
	switch t := t.(type) {
	case *TypeParam:
		if !r.env.knows(t) {
			out = append(out, which(written))
		}
	case *Ref:
		out = append(out, which(written))
		if regionCount(t.elem, r.env) > 0 && len(r.sources) == 1 {
			if found, ok := partOfType(r.sources[0].regioned, t.elem, 0); ok { // what is lent is a part of the source
				return append(out, found.regions...)
			}
		}

		return r.fill(t.elem, written || t.mut, out)
	case *Slice:
		return r.fill(t.elem, written, out)
	case *Array:
		return r.fill(t.elem, written, out)
	case *Option:
		return r.fill(t.elem, written, out)
	case *Result:
		return r.fill(t.err, written, r.fill(t.val, written, out))
	case *Map:
		return r.fill(t.value, written, r.fill(t.key, written, out))
	case *Tuple:
		for _, e := range t.elems {
			out = r.fill(e, written, out)
		}
	case *Named:
		v := t.Origin().regionVariance()
		if ownBorrows(t) {
			out = append(out, which(written), which(written || v.data))
		}

		for i, a := range typeArgs(t) {
			out = r.fill(a, written || i < len(v.params) && v.params[i], out)
		}
	}

	return out
}

// partDepth is how deep partOfType looks for a part of a type.
const partDepth = 4

// partOfType finds in r a part of the type t: r itself, what a borrow in
// it points at, an element or a field.
func partOfType(r regioned, t Type, depth int) (regioned, bool) {
	r = r.resolved()
	if r.typ == nil || depth > partDepth {
		return regioned{}, false
	}

	if Identical(r.typ, t) {
		return r, true
	}

	if to, _, _, ok := r.target(); ok {
		return partOfType(to, t, depth+1)
	}

	if e, ok := r.element(); ok {
		return partOfType(e, t, depth+1)
	}

	if key, value, ok := r.entry(); ok { // the value first: what a map's method lends is its value, or a key beside it, both of the one map
		if found, ok := partOfType(value, t, depth+1); ok {
			return found, true
		}

		return partOfType(key, t, depth+1)
	}

	if inner, ok := r.variantPart(SomeVariant.name, 0); ok {
		return partOfType(inner, t, depth+1)
	}

	if st, ok := r.underlying().typ.(*Struct); ok {
		for _, f := range st.fields {
			if q, ok := r.field(f.name); ok && len(q.regions) > 0 {
				if found, ok := partOfType(q, t, depth+1); ok {
					return found, true
				}
			}
		}
	}

	return regioned{}, false
}
