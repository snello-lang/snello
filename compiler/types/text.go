// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// The functions the code a backend writes for printing calls, written in
// Snello in std/strconv and std/fmt, by the name each has there: a
// number's text, a string quoted, a verb's character, cut and padding,
// and the walk of a fmt.Args passed on. A program loads strconv when a call it makes prints through
// one of strconv's (PrintSite), and the backend writes those its
// reached code needs.
const (
	TextInt      = "intText"      // an integer in base ten
	TextUint     = "uintText"     // a u64 in base ten
	TextIntBase  = "intBaseText"  // an integer in base 2, 8 or 16
	TextUintBase = "uintBaseText" // a u64 in base 2, 8 or 16
	TextFloat    = "shortestText" // a float's shortest text
	TextE        = "eText"        // %e
	TextG        = "gText"        // %g with a precision
	TextFixed    = "fixedText"    // %f
	TextDigits   = "intDigits"    // an integer's digits to a precision, %.3d
	TextPadZero  = "padZero"      // a number widened with zeros, the 0 flag
	TextHex      = "hexText"      // the bytes of a string in hexadecimal, %x
	TextQuote    = "quoteString"  // a string quoted, %q
	TextQuoteR   = "quoteRune"    // an integer quoted as a rune, %q
	TextChar     = "charText"     // %c
	TextCut      = "runeOffset"   // where a string is cut to a precision, %.2s
	TextPad      = "pad"          // a text widened with spaces, a width
	TextPadded   = "padded"       // a lent text widened with spaces, in a string of its own
	TextArgs     = "argsText"     // a fmt.Args passed on, formatted
)

// The packages the text functions are in: fmt has a verb's character,
// cut and padding, and strconv every other.
const (
	StrconvPath = "strconv"
	FmtPath     = fmtPath
)

// The functions of fmt whose arguments the compiler prints, each as %v,
// keyed by its package's path and its name, with the index of its first
// printed argument; and the functions the compiler formats a fmt.Args
// for, fmt's and the other packages' it lowers as fmt's, whose Args
// passed on fmt's argsText walks.
var (
	plainPrints     = map[printFunc]int{{"fmt", "Println"}: 0, {"fmt", "Sprint"}: 0, {"fmt", "Fprint"}: 1, {"fmt", "Fprintln"}: 1}
	formattedPrints = map[printFunc]bool{{"fmt", "Sprintf"}: true, {"fmt", "Printf"}: true, {"fmt", "Fprintf"}: true, {"testing", "Logf"}: true, {"expect", "Failf"}: true}
)

// helperMark is the function whose call makes the function calling it a
// test's helper (Func.Helper).
var helperMark = printFunc{"testing", "Helper"}

// failingMethods are the predeclared methods of a Result whose panic
// prints the error it holds: Unwrap, and Expect after its message.
var failingMethods = map[string]bool{"Unwrap": true, "Expect": true}

// textBase are strconv and the packages it imports, which print no
// number, so that none of them loads strconv while strconv loads.
var textBase = map[string]bool{StrconvPath: true, "math": true, "math/bits": true, "unicode": true, "unicode/utf8": true}

// A printFunc is a printing function by its package's path and its name,
// a key that costs a call of one nothing to make.
type printFunc struct {
	path, name string
}

// A printed is a type as a value of it is printed, quoted when it is
// inside a constructor, which the walk reaches once each way.
type printed struct {
	t      Type
	quoted bool
}

// A textWalk is ValueText's walk of a type: the function it calls with
// each text function, and the types it has walked into, made when it
// first walks into one, so that a number or a string costs no map.
type textWalk struct {
	need func(name string)
	seen map[printed]bool
}

// DerivedMessage is the structure a derived Error method fn prints, its
// type's underlying type, or nil for any other function: the message of
// a type that lists Error and writes no method is its value as %v
// prints it.
func DerivedMessage(fn *Func) Type {
	if fn == nil || !fn.derived || fn.name != "Error" {
		return nil
	}

	sig, ok := fn.typ.(*Signature)
	if !ok || sig.recv == nil {
		return nil
	}

	n, ok := pointee(sig.recv.typ).(*Named)
	if !ok {
		return nil
	}

	return n.Underlying()
}

// TextPackage is the package the text function name is in, or "" for a
// name that is none of them.
func TextPackage(name string) string {
	switch name {
	case TextChar, TextCut, TextPad, TextPadded, TextArgs:
		return FmtPath
	case TextInt, TextUint, TextIntBase, TextUintBase, TextFloat, TextE, TextG, TextFixed, TextDigits, TextPadZero, TextHex, TextQuote, TextQuoteR:
		return StrconvPath
	}

	return ""
}

// PrintSite calls need with each text function the call x makes the
// code a backend writes call, when x prints: a call that writes a
// format and its arguments in the place of a fmt.Args, whosever it is,
// a call of fmt's that prints its arguments as %v, one of fmt's or
// another package's that formats an Args passed on, the predeclared
// print, panic and refuse, a Result's Unwrap and Expect, whose panic prints the error,
// and an assertion of expect's that prints the operands of its
// comparison. A program loads strconv when one of these needs one of
// its functions, so that one that prints no number never loads it.
func PrintSite(info *Info, x *ast.CallExpr, need func(name string)) {
	if at, ok := FormatAt(info, x); ok { // the formatting of each argument the Args the call builds holds
		verbsText(info, x.Args[at], x.Args[at+1:], need)
		return
	}

	switch fun := unparen(x.Fun).(type) {
	case *ast.Ident:
		if b, ok := info.Uses[fun].(*Builtin); ok && (b.id == BuiltinPrint || b.id == BuiltinRefuse) {
			for _, a := range x.Args {
				ValueText(info.Types[a], need)
			}
		}
	case *ast.SelectorExpr:
		fn, ok := info.Uses[fun.Sel].(*Func)
		if !ok || fn.pkg == nil {
			recv := pointee(info.Types[fun.X]) // none for a package's name
			if recv == nil {
				return
			}

			if r, isResult := recv.Underlying().(*Result); isResult && failingMethods[fun.Sel.Name] {
				ValueText(r.Err(), need)
			}

			return
		}

		key := printFunc{fn.pkg.path, fn.name}
		if at, ok := plainPrints[key]; ok {
			for _, a := range argsFrom(x.Args, at) {
				ValueText(info.Types[a], need)
			}

			return
		}

		if formattedPrints[key] { // an Args passed on, walked
			need(TextArgs)
			return
		}

		if fn.pkg.path == "expect" && (fn.name == "True" || fn.name == "False") {
			for _, operand := range AssertionOperands(info, x) {
				ValueText(info.Types[operand], need)
			}
		}
	}
}

// VerbText calls need with each text function the verb of p calls for
// an argument of type t, its width's and its precision's among them, as
// the backend writes the verb.
func VerbText(p FormatPiece, t Type, need func(name string)) {
	vt := pointee(t)
	if vt == nil { // an argument that did not check, in a program that prints nothing until it does
		return
	}

	own := SelfFormatted(p, vt) // the type's Format, given the verb, its width, precision and flags
	switch {
	case p.Width < 0 || own:
	case p.ZeroPads():
		need(TextPadZero)
	default:
		need(TextPad)
		need(TextPadded)
	}

	integer := func(name string) {
		need(name)
		if p.Prec >= 0 {
			need(TextDigits)
		}
	}

	base := func() {
		if hasInfo(vt, IsUnsigned) {
			integer(TextUintBase)
		} else {
			integer(TextIntBase)
		}
	}

	switch {
	case own, p.Verb == 'v' && p.Plus: // the type's Format, or an error's chain of messages
	case p.Verb == 'f':
		need(TextFixed)
	case p.Verb == 'e':
		need(TextE)
	case (p.Verb == 'v' || p.Verb == 'g') && p.Prec >= 0 && hasInfo(vt, IsFloat):
		need(TextG)
	case (p.Verb == 'x' || p.Verb == 'X') && hasInfo(vt, IsInteger) && !PrintsAsText(vt):
		base()
	case (p.Verb == 'x' || p.Verb == 'X') && isByteSlice(vt) && !PrintsAsText(vt):
		need(TextHex)
	case p.Verb == 'g':
		need(TextFloat)
	case p.Verb == 'x' || p.Verb == 'X':
		need(TextHex)
		ValueText(vt, need)
	case p.Verb == 'o' || p.Verb == 'b':
		base()
	case p.Verb == 'c':
		need(TextChar)
	case p.Verb == 'q' && hasInfo(vt, IsInteger):
		need(TextQuoteR)
	case p.Verb == 'q':
		need(TextQuote)
		ValueText(vt, need)
		if p.Prec >= 0 {
			need(TextCut)
		}
	case p.Verb == 'd':
		if hasInfo(vt, IsUnsigned) {
			integer(TextUint)
		} else {
			integer(TextInt)
		}
	default:
		ValueText(vt, need)
		if p.Prec >= 0 {
			need(TextCut)
		}
	}
}

// ValueText calls need with each text function printing a value of type
// t calls, as %v prints it: a number's text for each number it holds,
// and the quoting of a string inside a constructor, Some("x"). A type
// that prints through a method of its own, its Format, String or Error,
// needs nothing here, its method's code printing as any code does,
// unless its Error is derived, which prints its structure; a type
// parameter, which any type may be, needs what a number and a string
// need.
func ValueText(t Type, need func(name string)) {
	w := textWalk{need: need}
	w.value(t, false)
}

// Simple reports whether an expression may be evaluated twice without
// anyone noticing: a name, a literal, a field or an element of one, or
// the predeclared len of one. The parts of a condition are shown for
// such operands alone, since showing them evaluates them again.
func Simple(info *Info, e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.Ident, *ast.BasicLit:
		return true
	case *ast.ParenExpr:
		return Simple(info, x.X)
	case *ast.SelectorExpr:
		return Simple(info, x.X)
	case *ast.IndexExpr:
		return Simple(info, x.X) && Simple(info, x.Index)
	case *ast.CallExpr:
		id, ok := x.Fun.(*ast.Ident)
		if !ok || id.Name != "len" || len(x.Args) != 1 {
			return false
		}

		_, builtin := info.Uses[id].(*Builtin) // not a function of the program's named len
		return builtin && Simple(info, x.Args[0])
	}

	return false
}

// Comparison reports whether a condition is a comparison of two
// operands worth showing: both simple, and not both literals.
func Comparison(info *Info, e ast.Expr) (x, y ast.Expr, ok bool) {
	b, isBinary := e.(*ast.BinaryExpr)
	if !isBinary {
		return nil, nil, false
	}

	switch b.Op {
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
	default:
		return nil, nil, false
	}

	if !Simple(info, b.X) || !Simple(info, b.Y) {
		return nil, nil, false
	}

	_, xlit := b.X.(*ast.BasicLit)
	_, ylit := b.Y.(*ast.BasicLit)
	if xlit && ylit {
		return nil, nil, false
	}

	return b.X, b.Y, true
}

// SelfFormatted reports whether the verb p prints a value of type t
// through the type's own Format: t lists fmt.Formatter, or is a trait
// value of it, and the verb is not %+v, an error's chain, which fmt
// prints itself through Error and Source. The Format is given the
// verb, its width, precision and flags, and the backend pads nothing
// it writes.
func SelfFormatted(p FormatPiece, t Type) bool {
	return IsFormatter(t) && !(p.Verb == 'v' && p.Plus)
}

// AssertionOperands are the operands expect.True and expect.False, the
// call x, show the values of when the assertion fails: those of a
// condition that is a comparison of simple operands (Comparison), the
// literals among them left out. The checker loads strconv for the
// numbers among them and the backend writes them by this one rule.
func AssertionOperands(info *Info, x *ast.CallExpr) []ast.Expr {
	if len(x.Args) != 1 {
		return nil
	}

	l, r, ok := Comparison(info, x.Args[0])
	if !ok {
		return nil
	}

	var operands []ast.Expr
	for _, operand := range []ast.Expr{l, r} {
		if _, lit := operand.(*ast.BasicLit); !lit {
			operands = append(operands, operand)
		}
	}

	return operands
}

// derivedPrintsNumbers reports whether a derived Error of a type the
// files fs declare writes its message through one of strconv's text
// functions; a call that prints through one the checker notes as it
// checks the call.
func derivedPrintsNumbers(info *Info, fs []*ast.File) bool {
	found := false
	need := func(name string) { found = found || TextPackage(name) == StrconvPath }
	for _, f := range fs {
		for _, d := range f.Decls {
			td, ok := d.(*ast.TypeDecl)
			if !ok {
				continue
			}

			if tn, ok := info.Defs[td.Name].(*TypeName); ok {
				if n, ok := tn.typ.(*Named); ok {
					if t := DerivedMessage(n.Method("Error")); t != nil {
						ValueText(t, need)
					}
				}
			}
		}
	}

	return found
}

// verbsText calls need with the text functions the verbs of the format
// f call for the arguments args.
func verbsText(info *Info, f ast.Expr, args []ast.Expr, need func(name string)) {
	format, ok := FormatText(info, f)
	if !ok {
		return
	}

	pieces, err := ParseFormat(format)
	if err != nil {
		return
	}

	for _, p := range pieces {
		if p.Verb == 0 || len(args) == 0 {
			continue
		}

		VerbText(p, info.Types[args[0]], need)
		args = args[1:]
	}
}

// value calls the walk's need with each text function printing a value
// of type t calls, quoted when quoted says so, as ValueText describes.
func (w *textWalk) value(t Type, quoted bool) {
	t = pointee(t)
	if t == nil {
		return
	}

	_, isTrait := t.(*Trait)
	if IsFormatter(t) || isTrait || PrintsAsText(t) { // its own text, which a constructor quotes
		if quoted {
			w.need(TextQuote)
		}
	}

	if IsFormatter(t) {
		return
	}

	if n, ok := t.(*Named); ok && (n.Implements(ErrorTrait) || IsStringer(n)) {
		if fn := n.Method("Error"); fn != nil && fn.Derived() && n.Implements(ErrorTrait) {
			w.into(n.Underlying(), false)
		}

		return
	}

	switch u := t.Underlying().(type) {
	case *Basic:
		switch {
		case u.kind == String && quoted:
			w.need(TextQuote)
		case u.info&IsFloat != 0:
			w.need(TextFloat)
		case u.info&IsUnsigned != 0:
			w.need(TextUint)
		case u.info&IsInteger != 0:
			w.need(TextInt)
		}
	case *Struct:
		for i := 0; i < u.NumFields(); i++ {
			w.into(u.Field(i).Type(), false)
		}
	case *Enum:
		for i := 0; i < u.NumVariants(); i++ {
			for _, f := range u.Variant(i).Fields() {
				w.into(f.Type(), true)
			}
		}
	case *Option:
		w.into(u.Elem(), true)
	case *Result:
		w.into(u.Val(), true)
		w.into(u.Err(), true)
	case *Tuple:
		for i := 0; i < u.Len(); i++ {
			w.into(u.At(i), false)
		}
	case *Map:
		w.into(u.Key(), false)
		w.into(u.Value(), false)
	case *Slice:
		w.into(u.Elem(), false)
	case *Array:
		w.into(u.Elem(), false)
	case *TypeParam:
		for _, name := range []string{TextInt, TextUint, TextFloat, TextQuote} {
			w.need(name)
		}
	}
}

// into walks into t, a part of a type being walked, quoted when quoted
// says so, once for each way.
func (w *textWalk) into(t Type, quoted bool) {
	key := printed{pointee(t), quoted}
	if w.seen[key] {
		return
	}

	if w.seen == nil {
		w.seen = map[printed]bool{}
	}

	w.seen[key] = true
	w.value(t, quoted)
}

// argsFrom is args from the at-th on, or none.
func argsFrom(args []ast.Expr, at int) []ast.Expr {
	if at > len(args) {
		return nil
	}

	return args[at:]
}
