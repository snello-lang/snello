// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strconv"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// The callees that take no slice after ..., which noSpread names.
const (
	spreadBuiltin spreadless = iota
	spreadVariant
	spreadConversion

	// passEach is what to write in place of ... where no slice is taken.
	passEach = "pass each value by itself"
)

// spreadless says what kind of callee a call with ... names that takes
// no slice.
type spreadless int

// failureAdvice says how the function being checked reports a failure
// where a program wrote panic: by the Err or the None its result type
// has; in main, which returns nothing, by ending the program; and in any
// other function by a result that can say so. A package variable's value,
// which is in no function, is itself the Result or the option.
func (c *Checker) failureAdvice() string {
	if c.sig == nil {
		return "make the value a Result or an option, an Err or a None"
	}

	switch c.refine(c.sig.results).(type) {
	case *Result:
		return "return an Err"
	case *Option:
		return "return None"
	}

	if main, ok := c.pkg.scope.Lookup("main").(*Func); ok && main.typ == Type(c.sig) {
		return "print the failure, and end the program with os.Exit(1)"
	}

	return "make the function return a Result or an option, and return an Err or a None"
}

// call checks a conversion, a built-in, a variant constructor, or a
// call of a function or method value.
func (c *Checker) call(e *ast.CallExpr, expected Type) operand {
	x := c.callInner(e, expected)
	if c.notePrint != nil && !c.printsNumber { // the check of the call recorded what PrintSite reads
		PrintSite(c.info, e, c.notePrint)
	}

	return x
}

func (c *Checker) callInner(e *ast.CallExpr, expected Type) operand {
	if ident, ok := e.Fun.(*ast.Ident); ok {
		if _, obj := c.scope.LookupParent(ident.Name); obj != nil {
			switch obj := obj.(type) {
			case *Part:
				c.recordUse(ident, obj)
				c.notSpawned(e, "a variant")
				return c.variantBuild(e, obj)
			case *Builtin:
				c.recordUse(ident, obj)
				if len(e.TypeArgs) > 0 {
					c.errorf(e.Lparen, obj.name+" takes no type arguments")
				}

				c.noSpread(e, spreadBuiltin, obj.name)
				c.notSpawned(e, "a built-in")
				return c.builtinCall(e, obj)
			case *Variant:
				c.recordUse(ident, obj)
				c.noSpread(e, spreadVariant, obj.name)
				c.notSpawned(e, "a variant")
				return c.variantCall(e, obj, expected)
			}
		}
	}

	if v := c.packageVariant(e.Fun); v != nil {
		c.noSpread(e, spreadVariant, v.name)
		c.notSpawned(e, "a variant")
		return c.variantCall(e, v, expected)
	}

	callee := c.callee
	c.callee = unparen(e.Fun)
	f := c.expr(e.Fun, nil)
	c.callee = callee // an inner call set its own: f().With(1) is a call of With
	if f.mode == invalid {
		c.exprs(e.Args)
		return invalidOperand
	}

	if f.mode == typeOperand {
		c.noSpread(e, spreadConversion, "")
		c.notSpawned(e, "a conversion")
		return c.conversion(e, c.convertedType(e, f.typ))
	}

	sig, ok := f.typ.(*Signature)
	if !ok {
		c.errorf(e.Lparen, "cannot call a value of type "+f.typ.String())
		c.exprs(e.Args)
		return invalidOperand
	}

	if e == c.spawning {
		c.spawned(e, f, sig)
	}

	calling := c.calling
	c.calling = f.obj
	defer func() { c.calling = calling }() // an argument's own call sets its own
	switch {
	case sig.tparams != nil:
		if sig = c.genericCall(e, sig, f.obj, expected); sig == nil {
			return invalidOperand
		}
	case len(e.TypeArgs) > 0:
		c.errorf(e.Lparen, exprText(e.Fun)+" is not generic and takes no type arguments")
		c.exprs(e.Args)
		return invalidOperand
	default:
		c.args(e, sig)
	}

	if fn, ok := f.obj.(*Func); ok {
		c.passBorrows(e, fn, sig) // a type argument that holds a borrow: what the call passes along
		c.recordHideEdge(e, fn, sig)
	}

	if parsed, of, ok := c.timeLayout(e, f.obj, sig); ok {
		c.checkTimeLayout(e, exprText(e.Fun), parsed, of)
	}

	if _, ok := e.Fun.(*ast.SelectorExpr); ok && sig.recv != nil {
		if n, ok := receiverBase(sig.recv.typ).(*Named); ok && n.orig != nil {
			c.recordCall(n.orig.tparams, n.targs, e.Lparen, n.obj.name) // the method is an instance's, made per type argument
		}
	}

	if diverges(f.obj) {
		return operand{value, Typ[Never], nil, nil}
	}

	return operand{value, sig.results, nil, nil}
}

// conversionTakes reports whether the conversion of a value of type v
// to t takes the value, the same value under another name: not between
// numbers, which copy, and not between a string and its bytes or runes.
func conversionTakes(v, t Type) bool {
	return v != nil && t != nil && !(hasInfo(v, IsNumeric) && hasInfo(t, IsNumeric)) && Identical(v.Underlying(), t.Underlying())
}

// viewRefused says why a borrow of a value of type v may not be seen
// here as a borrow of t, its underlying type or a type declared over
// the same one, or "" when it may. Reading a declared type as its
// underlying type is anyone's; seeing a borrowed value as a declared
// type, or changing a value of a declared type through another type,
// is the declaring package's alone, so that code outside it changes no
// value of the package's type it was only lent, and lends none under
// it. An Opaque struct of another package is seen as no other type at
// all, since a view would read its fields. A value the program owns
// converts freely, by the value rules.
func (c *Checker) viewRefused(v, t Type, mut bool) string {
	if n, ok := t.(*Named); ok && n.obj.pkg != c.pkg {
		return "only package " + pkgName(n.obj.pkg) + ", which declares " + n.obj.name + ", may see a value as one"
	}

	if opaqueElsewhere(v, c.pkg) {
		n := v.(*Named)
		return n.String() + " is Opaque, so only package " + n.obj.pkg.name + " sees one as another type" + opaqueUse(n)
	}

	if n, ok := v.(*Named); ok && mut && n.obj.pkg != c.pkg {
		return "a mut view changes " + n.obj.name + " where its methods do not see it; only package " + pkgName(n.obj.pkg) + ", which declares it, may"
	}

	return ""
}

// pkgName names the package pkg for a message, the language's own for
// a predeclared type.
func pkgName(pkg *Package) string {
	if pkg == nil {
		return "builtin"
	}

	return pkg.name
}

// paramType returns the type of the i-th parameter of sig, or nil.
func paramType(sig *Signature, i int) Type {
	if i < len(sig.params) {
		return sig.params[i].typ
	}

	return nil
}

// args checks the arguments of a call against the parameters. An
// argument for a ref parameter is checked with the borrowed type as its
// hint, so a literal or None gets the type the parameter holds. Each
// argument past the fixed parameters is checked against the variadic
// parameter's element, T for ...T and ref T for ...ref T, as if it were
// a parameter of its own, or, after ..., the one argument against the
// parameter's slice. A last parameter of type fmt.Args takes a format
// and its arguments, or an Args passed on (formatArgs).
func (c *Checker) args(e *ast.CallExpr, sig *Signature) {
	fixed := sig.fixed()
	if !c.argCount(e, sig) {
		c.exprs(e.Args)
		return
	}

	kind, each := sig.variadicArg()
	formatAt, takesFormat := FormatParam(sig)
	for i, arg := range e.Args {
		if takesFormat && i == formatAt {
			c.formatArgs(e, sig, formatAt)
			return
		}

		if i >= fixed && kind == VariadicAny {
			c.expr(arg, nil) // a variadic any parameter takes anything
			continue
		}

		p, pt, at, packed := argSlot(sig, i, e.Ellipsis.IsValid(), kind, each)
		op := c.expr(arg, paramHint(pt))
		if c.keptByTypes(op, pt, at, arg) {
			op.typ = pt
		}

		if !c.fits(op, pt, arg.Pos(), "argument") {
			continue
		}

		c.argEffects(e, arg, op, p, at, packed)
	}
}

// noSpread refuses ... in a call that passes no slice: of a built-in, a
// variant or a conversion, which callee says, named name. The message
// is made only when there is one to report. The arguments are checked
// as they are written.
func (c *Checker) noSpread(e *ast.CallExpr, callee spreadless, name string) {
	if !e.Ellipsis.IsValid() {
		return
	}

	why, how := "a conversion takes one value", "pass the one value it converts"
	switch callee {
	case spreadBuiltin:
		why, how = "the built-in "+name+" takes its arguments one by one", passEach
	case spreadVariant:
		why, how = name+" is a variant, whose fields take one value each", passEach
	}

	c.errorf(e.Ellipsis, "cannot use ... in a call of "+ast.Source(e.Fun)+": "+why+"; "+how)
}

// argCount checks the number of a call's arguments against sig, and
// a ..., which passes a slice as the variadic parameter of a program's
// own: one argument for each fixed parameter, and any number more, or
// one more after ..., for a variadic one.
func (c *Checker) argCount(e *ast.CallExpr, sig *Signature) bool {
	fixed := sig.fixed()
	kind, _ := sig.VariadicParam()
	if at, ok := FormatParam(sig); ok {
		switch {
		case e.Ellipsis.IsValid():
			c.errorf(e.Ellipsis, "cannot use ... in a call of "+exprText(e.Fun)+": it takes a format and its arguments, not a slice; "+passEach)
			return false
		case len(e.Args) <= at:
			c.errorf(e.Lparen, "wrong number of arguments: have "+strconv.Itoa(len(e.Args))+", want "+strconv.Itoa(at+1)+" or more: a format and its arguments last")
			return false
		}

		return true
	}

	if e.Ellipsis.IsValid() {
		switch {
		case kind == NotVariadic:
			c.errorf(e.Ellipsis, "cannot use ... in a call of "+exprText(e.Fun)+": it has no variadic parameter; "+passEach)
			return false
		case kind == VariadicAny:
			c.errorf(e.Ellipsis, "cannot use ... in a call of "+exprText(e.Fun)+": it takes each argument by its own type, not a slice; "+passEach)
			return false
		case len(e.Args) != fixed+1 && fixed == 0:
			c.errorf(e.Ellipsis, "wrong number of arguments: have "+strconv.Itoa(len(e.Args))+" with ..., want 1: the slice alone; pass one slice that holds every value")
			return false
		case len(e.Args) != fixed+1:
			c.errorf(e.Ellipsis, "wrong number of arguments: have "+strconv.Itoa(len(e.Args))+" with ..., want "+strconv.Itoa(fixed+1)+": "+plural(fixed, "fixed argument")+", then the slice")
			return false
		}

		return true
	}

	if len(e.Args) < fixed || (!sig.variadic && len(e.Args) > fixed) {
		c.errorDetail(e.Lparen, "wrong number of arguments: have "+strconv.Itoa(len(e.Args))+", want "+strconv.Itoa(fixed), c.countDetail(e, sig))
		return false
	}

	return true
}

// argSlot returns what the i-th argument of a call of sig is checked
// against: the parameter, the type the argument must have, the index of
// the parameter, and whether the argument is packed into a slice the
// function owns. An argument past the fixed parameters goes to the
// variadic one: after ... the slice itself, and otherwise one element,
// of the type each, which variadicArg gives once per call; an element
// of a ...T parameter is moved into the function's slice, which it may
// keep, as a slice literal's element is.
func argSlot(sig *Signature, i int, spread bool, kind VariadicKind, each Type) (*Var, Type, int, bool) {
	fixed := sig.fixed()
	if i < fixed || !sig.variadic {
		return sig.params[i], sig.params[i].typ, i, false
	}

	p := sig.params[fixed]
	if spread {
		return p, p.typ, fixed, false
	}

	return p, each, fixed, kind == VariadicOwned
}

// variadicArg says what the variadic parameter of s takes, and the
// type each argument for it must have: T for ...T, ref T for ...ref T.
func (s *Signature) variadicArg() (VariadicKind, Type) {
	kind, elem := s.VariadicParam()
	if kind == VariadicLent {
		return kind, NewRef(elem, false)
	}

	return kind, elem
}

// diverges reports whether a call of obj never returns: os.Exit, which
// the library declares without a body and the compiler provides, ends
// the program, testing.Fail, which the runtime provides, ends the test,
// and buffer's rawBounds and rawEmpty end the program at an index past
// a slot or at an empty one; the checker knows them, since a function
// cannot say so in its signature yet.
func diverges(obj Object) bool {
	fn, ok := obj.(*Func)
	if !ok || fn.pkg == nil {
		return false
	}

	switch fn.pkg.path {
	case "os":
		return fn.name == "Exit"
	case "testing":
		return fn.name == "Fail"
	case "buffer":
		return fn.name == "rawBounds" || fn.name == "rawEmpty"
	}

	return false
}

// genericVariant checks a variant of a generic enum: its type
// arguments come from the type the context expects, the arguments
// written, Leaf<int>(1), and the values, in that order.
func (c *Checker) genericVariant(e *ast.CallExpr, v *Variant, expected Type) operand {
	if expected == Typ[Invalid] {
		c.exprs(e.Args)
		return invalidOperand
	}

	if len(e.Args) != len(v.fields) {
		c.errorf(e.Lparen, v.name+" has "+strconv.Itoa(len(v.fields))+" fields, not "+strconv.Itoa(len(e.Args)))
		c.exprs(e.Args)
		return invalidOperand
	}

	in := newInference(v.parent.tparams)
	if !c.explicit(in, e.TypeArgs, v.name, e.Fun) {
		c.exprs(e.Args)
		return invalidOperand
	}

	in.unify(v.parent, expected)
	slots := varTypes(v.fields)
	ops := c.evaluate(in, e.Args, slots, func(i int, op operand) {
		c.kept(op, "stored", e.Args[i].Pos()) // a variant holds what it is given
	})
	targs, ok := c.complete(in, v.name, e.Fun)
	if !ok {
		return invalidOperand
	}

	t := Instantiate(v.parent, targs)
	c.ownedParts(t, e.Fun.Pos())
	en, ok := t.Underlying().(*Enum)
	if !ok { // a declaration refused for growing has no instances, and was reported where it is declared
		return invalidOperand
	}

	fields := en.variants[v.index].fields
	for i, op := range ops {
		c.fits(op, fields[i].typ, e.Args[i].Pos(), "field "+fields[i].name)
	}

	return operand{value, t, nil, nil}
}

// argEffects runs what passing op for the parameter p does, once the
// argument fits: a kept or spawned argument may not be a borrow, an
// argument for a ref or mut parameter is lent for the call, and any
// other is moved unless it is Copy. Only the parameter's shape matters,
// so a generic call runs it before its type arguments are known.
func (c *Checker) argEffects(e *ast.CallExpr, arg ast.Expr, op operand, p *Var, i int, packed bool) {
	switch {
	case c.keepArg(op, i, arg.Pos()):
		if e == c.spawning {
			c.kept(op, "spawned", arg.Pos())
			c.spawnArg(arg, op)
		}
	case p.kept, packed:
		c.kept(op, "stored", arg.Pos())
	case e == c.spawning:
		c.kept(op, "spawned", arg.Pos())
		c.spawnArg(arg, op)
	}
}

// genericCall checks the arguments of a call of a generic function or
// method: the type arguments written at the call come first, the rest
// are inferred from the arguments and then from the type the context
// expects of the result, and the arguments are checked against the
// signature with them in place, which it returns, nil after an error.
// The instance is recorded for the backend.
func (c *Checker) genericCall(e *ast.CallExpr, sig *Signature, obj Object, expected Type) *Signature {
	name := exprText(e.Fun)
	in := newInference(sig.tparams)
	if fn, ok := obj.(*Func); ok && fn.origin != nil {
		if decl, ok := fn.Origin().typ.(*Signature); ok {
			in.outer = bindings(decl, sig, nil) // a bound may name the trait's or the type's parameters
		}
	}
	if !c.explicit(in, e.TypeArgs, name, e.Fun) {
		c.exprs(e.Args)
		return nil
	}

	fixed := sig.fixed()
	if !c.argCount(e, sig) {
		c.exprs(e.Args)
		return nil
	}

	kind, each := sig.variadicArg()
	spread := e.Ellipsis.IsValid()
	checked := len(e.Args) // the arguments checked against a parameter: all but those a variadic any or an Args takes
	formatAt, takesFormat := FormatParam(sig)
	switch {
	case kind == VariadicAny:
		checked = fixed
	case takesFormat:
		checked = formatAt
	}

	slots := make([]Type, checked)
	for i := range slots {
		_, slots[i], _, _ = argSlot(sig, i, spread, kind, each)
	}

	ops := c.evaluate(in, e.Args[:checked], slots, func(i int, op operand) {
		p, _, at, packed := argSlot(sig, i, spread, kind, each)
		c.argEffects(e, e.Args[i], op, p, at, packed)
	})
	if takesFormat {
		c.formatArgs(e, sig, formatAt)
	} else {
		c.exprs(e.Args[checked:]) // a variadic any parameter takes anything
	}

	in.unify(sig.results, expected)
	targs, ok := c.complete(in, name, e.Fun)
	if !ok {
		return nil
	}

	inst := in.apply(sig).(*Signature)
	instKind, instEach := inst.variadicArg()
	for i, op := range ops {
		_, want, at, _ := argSlot(inst, i, spread, instKind, instEach)
		if c.keptByTypes(op, want, at, e.Args[i]) {
			op.typ = want
		}

		c.fits(op, want, e.Args[i].Pos(), "argument")
	}

	c.recordCall(sig.tparams, targs, e.Lparen, name)

	if id := calleeName(e.Fun); id != nil {
		c.info.Instances[id] = Instance{targs, inst}
	}

	return inst
}

// calleeName is the name a call's function is written with: f, or the
// method's name in x.f, through any parentheses. A generic function or
// method reaches a call only through one of these, since it cannot be
// a value.
func calleeName(fun ast.Expr) *ast.Ident {
	switch fun := unparen(fun).(type) {
	case *ast.SelectorExpr:
		return fun.Sel
	case *ast.Ident:
		return fun
	}

	return nil
}

// paramHint is the type to check an argument with: the type behind a
// ref or mut parameter, so that the argument's own expression types
// itself, and the borrow is checked by assign.
func paramHint(t Type) Type {
	if r, ok := t.(*Ref); ok {
		return r.elem
	}

	return t
}

// conversion checks T(x): between number types, between a declared
// type and its underlying type, between string and []byte, and from a
// rune or a []rune to a string, its UTF-8. A rune constant converts as
// a rune, not as the string's expected type.
func (c *Checker) conversion(e *ast.CallExpr, t Type) operand {
	if len(e.Args) != 1 {
		c.errorf(e.Lparen, "a conversion takes one argument")
		c.exprs(e.Args)
		return invalidOperand
	}

	hint := t
	if isString(t) {
		hint = nil // string(r): the operand is typed by itself, a character literal as a rune
	}

	x := c.expr(e.Args[0], hint)
	if x.mode == invalid || t == Typ[Invalid] {
		return operand{value, t, nil, nil}
	}

	v := valueType(x)
	r, lent := x.typ.(*Ref)
	lent = lent && !IsCopy(r.elem) // a borrow of a value that is not Copy, which valueType keeps
	if lent {
		v = r.elem
	}

	switch {
	case hasInfo(v, IsNumeric) && hasInfo(t, IsNumeric):
	case conversionTakes(v, t):
		if lent { // a borrow seen as t, the same words, lent as the operand is
			if why := c.viewRefused(v, t, r.mut); why != "" {
				c.errorf(e.Args[0].Pos(), "cannot convert "+x.typ.String()+" to "+t.String()+": "+why)
			}

			return operand{value, NewRef(t, r.mut), nil, nil} // refused or not, a view, so that what uses it is checked as a view
		}

		c.zeroConversion(e, v, t)
	// A conversion between a string and its bytes or runes copies, so it reads a borrowed operand as well.
	case isString(v) && isByteSlice(t), isByteSlice(v) && isString(t):
	case isRune(v) && isString(t), isRuneSlice(v) && isString(t):
	default:
		c.errorf(e.Args[0].Pos(), "cannot convert "+x.typ.String()+" to "+t.String())
	}

	return operand{value, t, nil, nil}
}

func (c *Checker) builtinCall(e *ast.CallExpr, b *Builtin) operand {
	switch b.id {
	case BuiltinLen, BuiltinCap:
		return c.lenCall(e, b)
	case BuiltinMake:
		return c.makeCall(e)
	case BuiltinTake:
		return c.takeCall(e)
	case BuiltinReplace:
		return c.replaceCall(e)
	case BuiltinAttr:
		return c.attrCall(e)
	case BuiltinRefuse:
		return c.refuseCall(e)
	case BuiltinFields, BuiltinVariants:
		c.errorf(e.Pos(), b.name+" gives a type's parts to a loop, for f := range "+b.name+"(T), which the compiler writes out once per part; it is no value")
		return invalidOperand
	case BuiltinPanic:
		return c.panicCall(e)
	case BuiltinClose:
		return c.closeCall(e)
	case BuiltinMin, BuiltinMax:
		return c.minCall(e, b)
	}

	c.exprs(e.Args) // print
	return operand{value, Unit, nil, nil}
}

// convertedType is the type a conversion T(x) converts to: t, or, for a
// generic type written with its type arguments, Pair<int>((1, 2)), the
// instance they make, resolved as the type written in a declaration is.
func (c *Checker) convertedType(e *ast.CallExpr, t Type) Type {
	if len(e.TypeArgs) == 0 {
		return t
	}

	named, ok := t.(*Named)
	if !ok || named.tparams == nil {
		c.errorf(e.Lparen, exprText(e.Fun)+" is not generic and takes no type arguments")
		return Typ[Invalid]
	}

	written := &ast.NamedType{Args: e.TypeArgs}
	switch fun := unparen(e.Fun).(type) {
	case *ast.Ident:
		written.Name = fun
	case *ast.SelectorExpr:
		written.Pkg, _ = fun.X.(*ast.Ident)
		written.Name = fun.Sel
	}

	if written.Name == nil {
		return Typ[Invalid] // reported where the callee is checked
	}

	return c.instance(written, named)
}

// panicCall checks panic(msg) as a call of its declaration,
// func panic(msg ref string): one message, which takes what a ref
// string parameter takes, a string owned or lent, or an owned pointer
// to one, lent for the call. A value of any other type is refused, a
// type declared over string among them, so that a panic prints the
// text the program wrote and never a method's.
func (c *Checker) panicCall(e *ast.CallExpr) operand {
	c.errorf(e.Pos(), "panic is gone: a failure is a value, an Err or a None, for the caller to handle; "+c.failureAdvice())
	c.exprs(e.Args)
	return invalidOperand
}

// minCall checks min(a, b, ...) and max(a, b, ...): two or more numbers
// of one type, which is the result's. A literal among them takes the
// type of the others.
func (c *Checker) minCall(e *ast.CallExpr, b *Builtin) operand {
	if len(e.Args) < 2 {
		c.errorf(e.Lparen, b.name+" takes at least two arguments")
		c.exprs(e.Args)
		return invalidOperand
	}

	// The first argument that types itself gives the type; the literals
	// come last and take it, or the first literal's own when there is
	// nothing else.
	var t Type
	for _, late := range []bool{false, true} {
		for _, a := range e.Args {
			if contextTyped(a) != late {
				continue
			}

			hint := t
			if hint == nil && late && anyFloatLit(e.Args) {
				hint = Typ[Float64] // literals alone: a point among them makes them all f64, as Go has it
			}

			x := c.expr(a, hint)
			if x.mode == invalid {
				return invalidOperand
			}

			if t != nil {
				c.assign(x, t, a.Pos(), "argument")
				continue
			}

			t = readType(x)
			if u, ok := t.Underlying().(*Basic); !ok || u.info&IsNumeric == 0 {
				c.errorf(a.Pos(), b.name+" takes numbers, not "+t.String())
				return invalidOperand
			}
		}
	}

	return operand{value, t, nil, nil}
}

// anyFloatLit reports whether one of the expressions is a float literal,
// through parentheses and a sign.
func anyFloatLit(es []ast.Expr) bool {
	for _, e := range es {
		for {
			switch x := e.(type) {
			case *ast.ParenExpr:
				e = x.X
				continue
			case *ast.UnaryExpr:
				e = x.X
				continue
			case *ast.BasicLit:
				if x.Kind == token.FLOAT {
					return true
				}
			}

			break
		}
	}

	return false
}

// lenCall checks len(x) and cap(x): len on a slice, array, map, string
// or channel, cap on a slice, array or channel.
func (c *Checker) lenCall(e *ast.CallExpr, b *Builtin) operand {
	if len(e.Args) != 1 {
		c.errorf(e.Lparen, b.name+" takes one argument")
		c.exprs(e.Args)
		return invalidOperand
	}

	x := c.expr(e.Args[0], nil)
	if x.mode == invalid {
		return operand{value, Typ[Int], nil, nil}
	}

	base, _ := deref(x)
	ok := false
	switch base.Underlying().(type) {
	case *Slice, *Array, *Chan:
		ok = true
	case *Map, *Basic:
		ok = b.id == BuiltinLen && (isString(base) || isMap(base))
	}

	if !ok {
		c.errorf(e.Args[0].Pos(), b.name+" is not defined on "+x.typ.String())
	}

	return operand{value, Typ[Int], nil, nil}
}

// makeCall checks make(T, n...): T is a slice, map or channel type.
func (c *Checker) makeCall(e *ast.CallExpr) operand {
	if len(e.Args) == 0 {
		c.errorf(e.Lparen, "make needs a type")
		return invalidOperand
	}

	c.wantType = unparen(e.Args[0])
	t := c.expr(e.Args[0], nil)
	if a, ok := t.typ.(*Array); ok && t.mode == typeOperand {
		return c.makeArray(e, t.typ, a)
	}

	for _, arg := range e.Args[1:] {
		c.intIndex(arg)
	}

	if t.mode == invalid {
		return invalidOperand // a type that was refused, reported there
	}

	if t.mode != typeOperand {
		c.errorf(e.Args[0].Pos(), "make needs a type, not a value")
		return invalidOperand
	}

	switch t.typ.Underlying().(type) {
	case *Slice, *Map, *Chan:
		c.zeroMake(e, t.typ)
		return operand{value, t.typ, nil, nil}
	}

	c.errorf(e.Args[0].Pos(), "make builds a slice, map, channel or array, not "+t.typ.String())
	return invalidOperand
}

// makeArray checks make([N]T, v), an array of N copies of v: one value,
// of the element's type, which is Copy, since each slot gets the bits
// of v and an owned value would be cloned N times.
func (c *Checker) makeArray(e *ast.CallExpr, t Type, a *Array) operand {
	if len(e.Args) != 2 {
		c.errorf(e.Lparen, "make("+t.String()+", v) takes one value, the element every slot is given")
		c.exprs(e.Args[1:])
		return invalidOperand
	}

	v := c.expr(e.Args[1], a.elem)
	if v.mode == invalid || !c.fits(v, a.elem, e.Args[1].Pos(), "element") {
		return invalidOperand
	}

	if !IsCopy(a.elem) {
		c.errorf(e.Args[1].Pos(), "make("+t.String()+", v) copies v into every slot, so the element is Copy: "+a.elem.String()+" is not; "+arrayAdvice(a))
		return invalidOperand
	}

	return operand{value, t, nil, nil}
}

// takeCall checks take(mut place): the argument is written mut, the
// place's type has a zero value to leave behind, and the result is the
// place's value.
func (c *Checker) takeCall(e *ast.CallExpr) operand {
	if len(e.Args) != 1 {
		c.errorf(e.Lparen, "take takes one argument: take(mut place)")
		c.exprs(e.Args)
		return invalidOperand
	}

	u, ok := e.Args[0].(*ast.UnaryExpr)
	if !ok || u.Op != token.MUT {
		c.expr(e.Args[0], nil)
		c.errorf(e.Args[0].Pos(), "take moves a value out of a place written mut: take(mut x.f)")
		return invalidOperand
	}

	c.placeFor = true
	x := c.expr(e.Args[0], nil)
	if x.mode == invalid || !c.lentPlace(u, "take") {
		return invalidOperand
	}

	t := x.typ.(*Ref).elem
	if !hasZero(t) {
		c.errorf(e.Args[0].Pos(), "cannot take "+exprText(u.X)+": "+noZero(t)+" to leave behind; replace(mut "+exprText(u.X)+", value) leaves value in its place")
		return invalidOperand
	}

	return operand{value, t, nil, nil}
}

// replaceCall checks replace(mut place, v): the place is written mut,
// v is a value of the place's type, moved in, and the result is the
// value the place held. The place is never empty, so it works for every
// type, where take needs a zero value to leave behind.
func (c *Checker) replaceCall(e *ast.CallExpr) operand {
	if len(e.Args) != 2 {
		c.errorf(e.Lparen, "replace takes a place and a value: replace(mut place, v)")
		c.exprs(e.Args)
		return invalidOperand
	}

	u, ok := e.Args[0].(*ast.UnaryExpr)
	if !ok || u.Op != token.MUT {
		c.exprs(e.Args)
		c.errorf(e.Args[0].Pos(), "replace moves a value out of a place written mut: replace(mut x.f, v)")
		return invalidOperand
	}

	c.placeFor = true
	x := c.expr(e.Args[0], nil)
	if x.mode == invalid || !c.lentPlace(u, "replace") {
		c.expr(e.Args[1], nil)
		return invalidOperand
	}

	t := x.typ.(*Ref).elem
	v := c.expr(e.Args[1], t)
	c.assign(v, t, e.Args[1].Pos(), "replace")
	c.kept(v, "stored", e.Args[1].Pos()) // the place keeps the value
	return operand{value, t, nil, nil}
}

// lentPlace reports whether the mut borrow u, just checked, lends a
// place, a variable or a field, element or *p of one, which take and
// replace move a value out of and leave another in; a call's result, a
// constant or a byte of a string is a value made for the borrow, and a
// value moved out of it would be lost with it.
func (c *Checker) lentPlace(u *ast.UnaryExpr, builtin string) bool {
	if c.lentMode == variable || c.lentMode == mutBorrowed || c.lentMode == borrowed { // a place a ref reaches is a place: the borrow pass refuses the mut borrow of it
		return true
	}

	c.errorf(u.X.Pos(), builtin+" needs a place, a variable or a field, element or *p of one: "+exprText(u.X)+" is not one; copy it into a variable, and use the variable")
	return false
}

// variantCall checks Some(x), Ok(x), Err(e) and a declared variant with
// fields. The built-in three take their type from the context when it
// has one, else from the argument; Ok and Err need the context, since
// the argument says nothing about the other half.
func (c *Checker) variantCall(e *ast.CallExpr, v *Variant, expected Type) operand {
	if v.parent != nil && v.parent.tparams != nil {
		return c.genericVariant(e, v, expected)
	}

	if len(e.TypeArgs) > 0 {
		c.errorf(e.Lparen, v.name+" is not generic and takes no type arguments")
		c.exprs(e.Args)
		return invalidOperand
	}

	if v.parent != nil {
		t := v.parent
		if len(e.Args) != len(v.fields) {
			c.errorf(e.Lparen, v.name+" has "+strconv.Itoa(len(v.fields))+" fields, not "+strconv.Itoa(len(e.Args)))
			c.exprs(e.Args)
			return operand{value, t, nil, nil}
		}

		for i, arg := range e.Args {
			op := c.expr(arg, v.fields[i].typ)
			c.kept(op, "stored", arg.Pos()) // a variant holds what it is given
			c.assign(op, v.fields[i].typ, arg.Pos(), "field "+v.fields[i].name)
		}

		return operand{value, t, nil, nil}
	}

	if len(e.Args) != 1 {
		c.errorf(e.Lparen, v.name+" takes one argument")
		c.exprs(e.Args)
		return invalidOperand
	}

	if expected == Typ[Invalid] {
		c.exprs(e.Args)
		return invalidOperand
	}

	var hint Type
	if expected != nil {
		switch t := expected.Underlying().(type) {
		case *Option:
			if v == SomeVariant {
				hint = t.elem
			}
		case *Result:
			switch v {
			case OkVariant:
				hint = t.val
			case ErrVariant:
				hint = t.err
			}
		}
	}

	x := c.expr(e.Args[0], hint)
	if x.mode == invalid {
		return invalidOperand
	}

	c.kept(x, "stored", e.Args[0].Pos()) // Some(f) holds f

	if hint != nil {
		c.assign(x, hint, e.Args[0].Pos(), "argument")
		return operand{value, expected, nil, nil}
	}

	switch v {
	case SomeVariant:
		return operand{value, NewOption(valueType(x)), nil, nil}
	case NoneVariant:
		c.errorf(e.Lparen, "None takes no argument")
		return invalidOperand
	}

	c.errorf(e.Lparen, "cannot tell the type of "+v.name+"(...) here; the context gives it no Result type")
	return invalidOperand
}
