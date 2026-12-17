// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strconv"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// fmtArgs is the name of fmt's type a function takes a format and its
// arguments as, last among its parameters.
const fmtArgs = "Args"

// IsFormatArgs reports whether t is fmt.Args, the format and arguments
// the compiler builds where a function that takes one is called.
func IsFormatArgs(t Type) bool {
	n, ok := t.(*Named)
	return ok && n.obj != nil && n.obj.name == fmtArgs && n.obj.pkg != nil && n.obj.pkg.path == fmtPath
}

// FormatParam returns the index of sig's parameter of type fmt.Args,
// its last, which a call gives a format and its arguments in place of.
func FormatParam(sig *Signature) (int, bool) {
	if sig == nil || sig.variadic || len(sig.params) == 0 {
		return 0, false
	}

	at := len(sig.params) - 1
	return at, IsFormatArgs(sig.params[at].typ)
}

// FormatAt returns the index among the call x's arguments of the format
// x gives a parameter of type fmt.Args, when x is written with a format
// and its arguments in the parameter's place rather than passing on an
// Args it has.
func FormatAt(info *Info, x *ast.CallExpr) (int, bool) {
	sig, _ := pointee(info.Types[x.Fun]).(*Signature)
	return FormatForm(sig, x.Args, func(e ast.Expr) Type { return info.Types[e] })
}

// FormatForm is FormatAt of a call of sig with the arguments args, whose
// types typeOf gives.
func FormatForm(sig *Signature, args []ast.Expr, typeOf func(ast.Expr) Type) (int, bool) {
	at, ok := FormatParam(sig)
	if !ok || at >= len(args) {
		return 0, false
	}

	return at, len(args) > at+1 || !IsFormatArgs(pointee(typeOf(args[at])))
}

// formatArgs checks the arguments of the call e from the parameter at
// on, the last of sig's, of type fmt.Args: one Args passed on, or a
// format and the arguments it formats, which the compiler builds an
// Args of. Each argument after the format is taken by its own type and
// lent to the call, and the format is checked against them.
func (c *Checker) formatArgs(e *ast.CallExpr, sig *Signature, at int) {
	f := e.Args[at]
	if len(e.Args) == at+1 && !c.constantFormat(f) {
		op := c.expr(f, nil)
		if op.mode == invalid {
			return
		}

		if isString(op.typ) {
			c.errorDetail(f.Pos(), exprText(e.Fun)+" takes its format as a string literal or a constant", &scanner.Detail{Why: formatRule, Advice: "write the format in the call, or \"%v\" with the value after it"})
			return
		}

		p := sig.params[at]
		if c.fits(op, p.typ, f.Pos(), "argument") {
			c.argEffects(e, f, op, p, at, false)
		}

		return
	}

	if op := c.expr(f, nil); op.mode != invalid {
		c.fits(op, Typ[String], f.Pos(), "format")
	}

	args := make([]operand, 0, len(e.Args)-at-1)
	for _, arg := range e.Args[at+1:] {
		args = append(args, c.expr(arg, nil)) // each argument by its own type, lent to the call
	}

	c.printFormat(e, exprText(e.Fun), at, args)
}

// constantFormat reports whether f is written as a format: a string
// literal, or the name of a constant.
func (c *Checker) constantFormat(f ast.Expr) bool {
	if lit, ok := unparen(f).(*ast.BasicLit); ok {
		return lit.Kind == token.STRING
	}

	_, ok := c.named(f).(*Const)
	return ok
}

// printFormat checks a call of a function that takes a fmt.Args against
// the format written at the call, as errors: the format is a string
// literal or a constant declared as one, each verb is one fmt prints,
// there are as many arguments as verbs, and each argument has a type
// its verb prints. args are the arguments after the format.
func (c *Checker) printFormat(e *ast.CallExpr, name string, at int, args []operand) {
	if at >= len(e.Args) {
		return
	}

	f := e.Args[at]
	obj := c.named(f)
	format, ok := formatText(f, obj)
	if k, isConst := obj.(*Const); !ok && isConst && k.typ != nil && !isString(k.typ) {
		return // not a string at all, which the argument's own check reported
	} else if !ok {
		c.errorDetail(f.Pos(), name+" takes its format as a string literal or a constant", &scanner.Detail{Why: formatRule, Advice: "write the format in the call, or \"%v\" with the value after it"})
		return
	}

	pieces, err := ParseFormat(format)
	if err != nil {
		c.errorf(f.Pos(), name+": "+err.Error())
		return
	}

	n := 0
	for _, p := range pieces {
		if p.Verb == 0 {
			continue
		}

		if n >= len(args) {
			c.errorf(f.Pos(), name+" format %"+string(p.Verb)+" reads argument "+strconv.Itoa(n+1)+", but the call has "+strconv.Itoa(len(args)))
			return
		}

		if msg := verbFits(p, args[n].typ); msg != "" {
			c.errorDetail(e.Args[at+1+n].Pos(), name+" format "+msg, formatDetail(msg))
		}

		n++
	}

	if n < len(args) {
		c.errorf(e.Args[at+1+n].Pos(), name+" call has "+strconv.Itoa(len(args))+" arguments, but its format reads "+strconv.Itoa(n))
	}
}

// named returns the object a name or a package's member names, without
// recording a use or reporting an undefined name: the format was
// checked as an argument already, and this only looks again.
func (c *Checker) named(e ast.Expr) Object {
	switch e := unparen(e).(type) {
	case *ast.Ident:
		return c.refersTo(e)
	case *ast.SelectorExpr:
		if x, ok := e.X.(*ast.Ident); ok {
			if _, obj := c.scope.LookupParent(x.Name); obj != nil {
				if pkg, ok := obj.(*PkgName); ok && ast.IsExported(e.Sel.Name) && pkg.Imported() != nil { // nil for a package whose check failed, reported already
					return pkg.Imported().Scope().Lookup(e.Sel.Name)
				}
			}
		}
	}

	return nil
}

// verbFits returns what is wrong with printing a value of type t with
// the verb p, or "". Each verb prints the types Go's fmt prints with it
// and Snello has: %v any value; %d, %o and %b an integer, in base ten,
// eight and two; %x and %X an integer in base sixteen, or the bytes of
// a string or a []u8, two digits each, a type that prints as its Error
// or String method counting as the string it returns, whatever it is
// declared over, as in Go; %c an integer as the character
// it is; %s a string, an error, or a type printing as its Error or
// String method, which a type parameter bounded by Error or
// fmt.Stringer and a trait value of a trait refining one do too; %q a
// string, such a type, or an integer as the rune it is; %f, %e and %g
// a float; %t a bool. A precision is a float's digits with %f, %e, %g
// and %v, a string's characters with %s, %q and %v, and an integer's
// least digits with %d, %x, %X, %o and %b. The zero flag goes with a
// number, an integer or a float, printed as one: not with %v, %x or %X
// of a number whose type prints as its String or Error method. Those
// three verbs, %s and %q print through the methods, the verbs a string
// takes; every other verb prints the value itself. A type that lists
// fmt.Formatter takes every verb, with any width, precision and flag,
// since its Format is given them and prints the value as it sees fit;
// the + flag stays an error's, read by fmt itself.
func verbFits(p FormatPiece, t Type) string {
	for {
		switch u := t.(type) {
		case *Ref:
			t = u.elem
			continue
		case *Pointer:
			t = u.elem
			continue
		}

		break
	}

	if p.Plus && !isErrorType(t) {
		return "%+v takes an error, not " + t.String()
	}

	if p.Plus && p.Prec >= 0 {
		return "%+v takes no precision"
	}

	if IsFormatter(t) {
		return ""
	}

	b, _ := t.Underlying().(*Basic)
	is := func(info BasicInfo) bool { return b != nil && b.info&info != 0 }
	text := is(IsString) || PrintsAsText(t)
	verb := "%" + string(p.Verb)
	what := ""
	switch p.Verb {
	case 'v':
		if p.Prec >= 0 && !is(IsString) && !is(IsFloat) {
			return "%." + strconv.Itoa(p.Prec) + "v takes a precision on a string or a float, not on " + t.String()
		}
	case 'd', 'o', 'b':
		if !is(IsInteger) {
			what = "an integer"
		}
	case 'x', 'X':
		if !is(IsInteger) && !text && !isByteSlice(t) {
			what = "an integer, a string or a []u8"
		} else if p.Prec >= 0 && (!is(IsInteger) || PrintsAsText(t)) {
			return verb + " takes no precision on " + t.String()
		}
	case 'c':
		if !is(IsInteger) {
			what = "an integer"
		} else if p.Prec >= 0 {
			return "%c takes no precision"
		}
	case 's':
		if !text {
			what = "a string"
		}
	case 'q':
		if !text && !is(IsInteger) {
			what = "a string or a rune"
		} else if p.Prec >= 0 && !text {
			return "%q takes no precision on " + t.String()
		}
	case 'f', 'e', 'g':
		if !is(IsFloat) {
			what = "a float"
		}
	case 't':
		if !is(IsBoolean) {
			what = "a bool"
		} else if p.Prec >= 0 {
			return "%t takes no precision"
		}
	}

	if what != "" {
		return verb + " takes " + what + ", not " + t.String()
	}

	if p.Zero && !is(IsInteger) && !is(IsFloat) {
		return verb + " takes the 0 flag on a number, not on " + t.String()
	}

	if p.Zero && formatHasByte("vxX", p.Verb) && PrintsAsText(t) { // these verbs print its text, which is no number
		return verb + " takes the 0 flag on a number, not on " + t.String() + ", which prints as its text"
	}

	return ""
}
