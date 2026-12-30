// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// The details of the errors about types: a value of one type used where
// another is required. The fixes offered are the conversions that might
// work. fix.Prove keeps the ones that do.

const (
	// shortText is the length up to which a sentence quotes an expression.
	// A longer one is called "this".
	shortText = 32

	// spelledAn holds the letters that are read with "an" when they are a
	// type's whole name: an N, an E.
	spelledAn = "AEFHILMNORSX"

	// The roles of a value, as the one-line message names them: "cannot
	// use n (i64) as int in return".
	roleReturn      = "return"
	roleArgument    = "argument"
	roleDeclaration = "declaration"
	roleCondition   = "condition"
	roleAssignment  = "assignment"
	roleField       = "field "
	roleDefault     = "field default"

	// convertIt is what a fix that converts a value does.
	convertIt = "convert it"
)

// misfitDetail returns the detail of op, a value at pos that cannot be
// used as a value of type t. what is its role, as askerOf takes it.
func (c *Checker) misfitDetail(op operand, t Type, pos token.Pos, what string) *scanner.Detail {
	e := op.expr
	if e == nil {
		e, _ = c.nodeAt(pos).(ast.Expr)
	}

	if e == nil || op.typ == nil {
		return nil
	}

	a := c.askerOf(e, t, what)
	d := &scanner.Detail{Head: a.words + " " + aType(t) + ", and " + named(e) + " is " + aType(op.typ), Marks: a.marks}
	if e.Pos() == pos {
		d.Of, d.Label = writtenAs(e), givenText(op.typ)
	} else {
		d.Marks = append(d.Marks, c.markOn(e, givenText(op.typ)))
	}

	if lent, ok := t.(*Ref); ok && lent.mut && Identical(pointee(op.typ), pointee(lent.elem)) {
		who, _, called := strings.Cut(a.words, " takes")
		if called {
			d.Head = who + " changes " + named(e) + ", and the call does not say so"
			d.Label = "given without mut"
		}

		d.Fixes = []scanner.Fix{{Say: "write mut", Edits: []scanner.Edit{c.rewrite(e, "mut "+writtenAs(withoutRef(e)))}}}
		d.Advice = "borrow it with mut where it is first lent"
		return d
	}

	if tr, ok := pointee(t).(*Trait); ok {
		c.tellTrait(d, op.typ, t, tr)
		return d
	}

	d.Advice = "give it " + aType(t)
	c.tellConversions(d, e, op.typ, t, what)
	return d
}

// tellTrait adds to d the reason why a value of type from is not accepted
// as the trait tr, and the fix that lists tr on from's type. to is the
// required type: tr itself or a borrow of it.
func (c *Checker) tellTrait(d *scanner.Detail, from, to Type, tr *Trait) {
	d.Why = strings.TrimPrefix(traitReason(from, to), ": ")
	n, ok := pointee(from).(*Named)
	if !ok || n.Implements(tr) {
		d.Advice = "give it a value of a type that implements " + tr.String()
		return
	}

	d.Why = n.String() + " lists no " + tr.String()
	d.Advice = "list " + tr.String() + " on " + n.String() + ", and write its methods"
	if at, ok := c.listing(n, tr); ok {
		d.Marks = append(d.Marks, at.mark)
		d.Fixes = []scanner.Fix{{Say: "list " + tr.String(), Edits: []scanner.Edit{at.edit}}}
	}

	if _, names, forms := lackingMethods(n, tr); len(forms) > 0 {
		d.Advice, d.Write = "", strings.Join(forms, "\n")
		d.Why = n.String() + " does not have " + inSentence(names)
	}
}

// tellConversions adds to d the fixes that might turn e, of type from,
// into a value of type to, the likeliest first. They are guesses:
// fix.Prove keeps the ones that work. When only the programmer can
// complete the conversion, it adds the form to write instead.
func (c *Checker) tellConversions(d *scanner.Detail, e ast.Expr, from, to Type, what string) {
	text := writtenAs(e)
	become := func(say, with string) {
		d.Fixes = append(d.Fixes, scanner.Fix{Say: say, Edits: []scanner.Edit{c.rewrite(e, with)}})
	}

	read := pointee(from)
	switch held := from.(type) {
	case *Option:
		if Identical(held.elem, to) {
			d.Advice = ""
			d.Fixes = append(d.Fixes, c.whenPresent(e)...)
			d.Write = text + " ?? ...  to give a value in place of None"
			return
		}
	case *Result:
		if Identical(held.val, to) {
			d.Advice = ""
			become("pass the error on to the caller", text+"?")
			d.Write = "match " + text + " { Ok(value) => ...  Err(e) => ... }"
			return
		}
	case *Signature:
		if len(held.params) == 0 && held.results != nil && Identical(held.results, to) {
			become("call it", text+"()")
			return
		}
	}

	switch want := to.(type) {
	case *Result:
		if Identical(read, want.val) {
			become("say that it succeeded", "Ok("+text+")")
			return
		}

		if Identical(read, want.err) {
			become("say that it failed", "Err("+text+")")
			return
		}
	case *Option:
		if Identical(read, want.elem) {
			become("say that there is a value", "Some("+text+")")
			return
		}
	}

	if isBorrow(from) && Identical(read, to) {
		lent := lentPlace(e)
		switch {
		case IsCopy(to):
			become("read what it borrows", "*"+text)
		case lent != nil:
			d.Fixes = append(d.Fixes, c.giveOrCopy(e, lent, to)...)
		case offersClone(to):
			d.Fixes = append(d.Fixes, c.lendOrCopy(e)...)
		}

		return
	}

	if what == roleCondition {
		c.tellCondition(d, e, from)
		return
	}

	if s, ok := read.Underlying().(*Slice); ok && what == roleArgument && Identical(s.elem, to) { // works when the parameter is variadic, which takes the slice
		d.Fixes = append(d.Fixes, scanner.Fix{Say: "pass its elements", Edits: []scanner.Edit{c.rewrite(e, text+"...")}, Moves: true})
		if offersClone(read) {
			become("pass a copy of its elements", text+".Clone()...")
		}

		return
	}

	switch from.(type) { // a conversion would hide the None or the error
	case *Option:
		d.Advice = "take the value out first, with if value := ... { }, match or ??"
		return
	case *Result:
		d.Advice = "take the value out first, with ? or match"
		return
	}

	c.tellBasic(d, e, read, to)
}

// tellCondition adds to d the fix that turns e, of type from, into a bool
// for an if or a for.
func (c *Checker) tellCondition(d *scanner.Detail, e ast.Expr, from Type) {
	text := writtenAs(e)
	test := ""
	switch u := pointee(from).Underlying().(type) {
	case *Option:
		test = text + ".IsSome()"
	case *Result: // a test alone would lose the error
		d.Advice, d.Write = "", "match "+text+" { Ok(value) => ...  Err(e) => ... }"
	case *Slice, *Map:
		test = "len(" + text + ") > 0"
	case *Basic:
		switch {
		case u.info&IsNumeric != 0:
			test = text + " != 0"
		case u.info&IsString != 0:
			test = "len(" + text + ") > 0"
		}
	}

	if test != "" {
		d.Fixes = append(d.Fixes, scanner.Fix{Say: "test it", Edits: []scanner.Edit{c.rewrite(e, test)}})
	}
}

// tellBasic adds to d the conversions of e between numbers, strings and
// byte slices.
func (c *Checker) tellBasic(d *scanner.Detail, e ast.Expr, from, to Type) {
	text := writtenAs(e)
	become := func(say, with string) {
		d.Fixes = append(d.Fixes, scanner.Fix{Say: say, Edits: []scanner.Edit{c.rewrite(e, with)}})
	}

	lit, _ := unparen(e).(*ast.BasicLit)
	switch {
	case lit != nil && lit.Kind == token.STRING && hasInfo(to, IsNumeric):
		if bare, err := strconv.Unquote(lit.Value); err == nil && isNumber(bare) {
			become("write it as a number", bare)
		}
	case hasInfo(from, IsNumeric) && hasInfo(to, IsNumeric):
		divided, ok := unparen(e).(*ast.BinaryExpr)
		if hasInfo(from, IsInteger) && !hasInfo(to, IsInteger) && divides(e) && !(ok && divided.Op == token.QUO && !divides(divided.X) && !divides(divided.Y)) {
			d.Advice = "convert the numbers before they are divided, which keeps the fraction"
			return
		}

		if ok && divided.Op == token.QUO && hasInfo(from, IsInteger) && !hasInfo(to, IsInteger) {
			d.Fixes = append(d.Fixes, scanner.Fix{Say: "convert before dividing, which keeps the fraction", Edits: []scanner.Edit{
				c.rewrite(divided.X, to.String()+"("+writtenAs(unparen(divided.X))+")"), c.convertedSide(divided.Y, to),
			}})
			return
		}

		say := convertIt
		switch {
		case !hasInfo(from, IsInteger) && hasInfo(to, IsInteger):
			say = "convert it, which drops its fraction"
		case !holdsEvery(from, to):
			say = "convert it, if it is sure to fit"
		case hasInfo(from, IsInteger) && isFloat32(to):
			say = "convert it, which rounds a large number"
		}

		become(say, to.String()+"("+text+")")
	case hasInfo(to, IsString) && isBytes(from):
		become("read the bytes as text", "string("+text+")")
	case isBytes(to) && hasInfo(from, IsString):
		become("take the text's bytes", to.String()+"("+text+")")
	case hasInfo(to, IsString) && (hasInfo(from, IsNumeric) || hasInfo(from, IsBoolean)):
		become("write it as text", "fmt.Sprint("+text+")")
	case to.Underlying() != nil && Identical(from.Underlying(), to.Underlying()):
		become(convertIt, to.String()+"("+text+")")
	}
}

// convertedSide returns the edit that converts e, the divisor of a
// division whose dividend is converted to the type to. A literal is left
// as it is, since it takes the type of the other side.
func (c *Checker) convertedSide(e ast.Expr, to Type) scanner.Edit {
	if isLiteral(e) {
		return c.rewrite(e, writtenAs(e))
	}

	return c.rewrite(e, to.String()+"("+writtenAs(unparen(e))+")")
}

// whenPresent returns the fix that uses e, a variable holding an option,
// only when it has a value: x := f() followed by a statement that uses x
// becomes if x := f() { ... }. It returns nil when the program does not
// have that shape.
func (c *Checker) whenPresent(e ast.Expr) []scanner.Fix {
	id, ok := unparenOrNil(e).(*ast.Ident)
	if !ok {
		return nil
	}

	v, ok := c.refersTo(id).(*Var)
	if !ok {
		return nil
	}

	value := c.initOf(v)
	if value == nil {
		return nil
	}

	made, user := c.statementOf(value), c.statementOf(e)
	used, ok := user.(*ast.ExprStmt)
	if !ok || made == nil || !c.adjacent(made, used) || !plainValue(v.typ) { // anything else may be held for the statements after
		return nil
	}

	return []scanner.Fix{{Say: "use it only when there is a value", Edits: []scanner.Edit{
		{Pos: c.position(made.Pos()), New: "if "},
		c.rewrite(value, writtenAs(value)+" {"),
		c.rewrite(used.X, "\t"+writtenAs(used.X)+"\n}"),
	}}}
}

// adjacent reports whether second is the statement right after first in
// the same block.
func (c *Checker) adjacent(first, second ast.Stmt) bool {
	path := c.around(first)
	if len(path) < 2 {
		return false
	}

	block, ok := path[len(path)-2].(*ast.BlockStmt)
	if !ok {
		return false
	}

	for i, s := range block.List[:max(len(block.List)-1, 0)] {
		if s == first {
			return block.List[i+1] == second
		}
	}

	return false
}

// aType returns the name of t with the article it is read with: an int, a
// string, an f64, a u8.
func aType(t Type) string {
	name := t.String()
	switch {
	case len(name) == 1 && strings.Contains(spelledAn, name):
		return "an " + name
	case strings.HasPrefix(name, "f64"), strings.HasPrefix(name, "f32"):
		return "an " + name
	case strings.HasPrefix(name, "u"), strings.HasPrefix(name, "Us"), strings.HasPrefix(name, "Uni"), strings.HasPrefix(name, "Ut"): // read as you
		return "a " + name
	case name == "()":
		return "nothing"
	}

	return article(name)
}

// named returns the text of e for use in a sentence, or "this" when the
// text is long or incomplete.
func named(e ast.Expr) string {
	if text := ast.Source(e); len(text) <= shortText && !strings.Contains(text, "...") {
		return text
	}

	return "this"
}

// givenText returns the label under a value of type t. For an option or a
// Result, it also says what the value may be.
func givenText(t Type) string {
	switch u := t.(type) {
	case *Option:
		return aType(t) + ", which is " + aType(u.elem) + " or None"
	case *Result:
		return "a Result, which is Ok(" + u.val.String() + ") or Err(" + u.err.String() + ")"
	}

	return aType(t)
}

// withoutRef returns x when e is ref x, and e otherwise.
func withoutRef(e ast.Expr) ast.Expr {
	if u, ok := unparen(e).(*ast.UnaryExpr); ok && u.Op == token.REF {
		return u.X
	}

	return e
}

// lentPlace returns the borrow that e is when it is written ref x or mut
// x, in parentheses or not, and nil otherwise.
func lentPlace(e ast.Expr) *ast.UnaryExpr {
	if u, ok := unparen(e).(*ast.UnaryExpr); ok && (u.Op == token.REF || u.Op == token.MUT) {
		return u
	}

	return nil
}

// isBytes reports whether t is a []u8.
func isBytes(t Type) bool {
	s, ok := t.Underlying().(*Slice)
	return ok && Identical(s.elem, Typ[Uint8])
}

// holdsEvery reports whether the number type to can represent every value
// of the number type from.
func holdsEvery(from, to Type) bool {
	have, want := from.Underlying().(*Basic), to.Underlying().(*Basic)
	if want.info&IsInteger == 0 {
		return have.info&IsInteger != 0 || widthOf(have) <= widthOf(want)
	}

	haveUnsigned, wantUnsigned := strings.HasPrefix(have.name, "u"), strings.HasPrefix(want.name, "u")
	switch {
	case haveUnsigned == wantUnsigned:
		return widthOf(have) <= widthOf(want)
	case haveUnsigned:
		return widthOf(have) < widthOf(want)
	}

	return false
}

// isNumber reports whether text is one number as a person writes it, with
// no sign, no prefix and no zero before it: 042 is written in base eight.
func isNumber(text string) bool {
	whole, fraction, has := strings.Cut(text, ".")
	digits := func(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }
	return digits(whole) && (whole == "0" || whole[0] != '0') && (!has || digits(fraction))
}

// divides reports whether e divides one number by another.
func divides(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		x, ok := n.(*ast.BinaryExpr)
		found = found || ok && x.Op == token.QUO
		return !found
	})

	return found
}

// widthOf returns the size in bits that a number type's name gives, 32 for
// i32, or 64 when the name gives none.
func widthOf(b *Basic) int {
	for _, width := range []int{8, 16, 32} {
		if strings.HasSuffix(b.name, strconv.Itoa(width)) {
			return width
		}
	}

	return 64
}
