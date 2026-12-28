// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"math"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
)

// slotWords is the words of a raw block's header, before its slots: the
// runtime's SN_SLOT_WORDS, which a test holds it equal to.
const slotWords = 4

// slotHeaderMost is the most a block of slots carries before them: its
// header, the holder's words and the word before them, rounded to the
// elements' alignment, at most a cache line.
const slotHeaderMost = 128

// The functions the library declares without a body and the compiler
// writes are listed in compiler/lower, with the reason for each; this file
// writes them in IR: fmt's printing as the runtime's printers over the
// text of each argument, os.Exit as the runtime's exit, and the
// primitives of rc and sync as the pointer itself.

// libraryCall writes the call x of the lowered function key.
func (e *Emitter) libraryCall(x *ast.CallExpr, key string) value {
	if op, width, ok := lower.BitOp(key); ok {
		return e.bitOp(x, op, width)
	}

	if op, ok := lower.WideOp(key); ok {
		return e.wideOp(x, op)
	}

	if lower.CRCLoop(key) {
		return e.crcCall(x, key)
	}

	if lower.InstructionOp(key) {
		return e.instructionCall(x, key)
	}

	if lower.SimdOp(key) {
		return e.simdCall(x, strings.TrimPrefix(key, "simd."))
	}

	if op, ok := lower.FloatInstruction(key); ok {
		return e.floatInstruction(x, op)
	}

	if width, toBits, ok := lower.FloatBits(key); ok { // a copy of the bits: a bitcast, which is a move or nothing
		arg := e.operands(x.Args, e.paramTypes(x))[0]
		float, integer := "double", "i64"
		if width == 32 {
			float, integer = "float", "i32"
		}

		if toBits {
			return e.op("bitcast "+arg.typed()+" to "+integer, integer)
		}

		return e.op("bitcast "+arg.typed()+" to "+float, float)
	}

	switch key {
	case "fmt.Println": // the line built whole and written at once, so two tasks' lines do not interleave
		e.print(text{e.sprintln(x.Args, x.Pos()), true})
		return unit
	case "fmt.Sprint":
		return e.sprint(x.Args, x.Pos())
	case "fmt.Sprintf":
		return e.formatLine(x)
	case "fmt.Printf":
		e.print(text{e.formatLine(x), true})
		return unit
	case "fmt.Fprint":
		e.fprint(x, e.sprint(x.Args[1:], x.Pos()))
		return unit
	case "fmt.Fprintln":
		e.fprint(x, e.sprintln(x.Args[1:], x.Pos()))
		return unit
	case "fmt.Fprintf":
		e.fprint(x, e.formatLine(x))
		return unit
	case "fmt.rawFormat", "fmt.rawPiece", "fmt.rawArg":
		return e.argsCall(x, rawName(key))
	case "os.Exit":
		code := e.op("trunc "+e.expr(x.Args[0]).typed()+" to i32", "i32")
		e.rt("sn_exit", "void", code)
		e.inst("unreachable")
		e.fn.terminated = true
		return unit
	case "rc.rawNew", "rc.rawMut", "rc.rawFree", "rc.moveOut", "rc.leak",
		"sync.rawNew", "sync.rawMut", "sync.rawTake":
		return e.cellCall(x, key)
	case "sync.wordLoad", "sync.wordStore", "sync.wordExchange", "sync.wordSwap", "sync.wordAdd",
		"sync.slotLock", "sync.slotUnlock", "sync.inPlace":
		return e.atomicCall(x, rawName(key))
	case "deque.rawFits":
		return e.fitsCall(x, slotHeaderMost, 0) // a block of slots carries its header before them, up to a cache line
	case "slices.rawFits":
		return e.fitsCall(x, 0, 0)
	case "buffer.rawFits":
		return e.fitsCall(x, slotHeaderMost, 1) // a block's header holds a bit a slot as well, counted as a byte to stay below its words
	case "deque.rawAlloc", "deque.rawFree", "deque.rawPut", "deque.rawTake", "deque.rawRef", "deque.rawMut", "deque.rawMove",
		"btree.rawAlloc", "btree.rawFree", "btree.rawPut", "btree.rawTake", "btree.rawRef", "btree.rawMut", "btree.rawMove",
		"btree.rawWord", "btree.rawSetWord",
		"buffer.rawAlloc", "buffer.rawFree", "buffer.rawPut", "buffer.rawTake", "buffer.rawRef", "buffer.rawMut", "buffer.rawMove",
		"buffer.rawWord", "buffer.rawSetWord", "buffer.rawSlice":
		return e.rawCall(x, rawName(key))
	case "buffer.rawBounds", "buffer.rawEmpty": // b[i] past the end, or of an empty slot: the program ends as at xs[i] past a slice's end
		fn := map[string]string{"buffer.rawBounds": "sn_bounds", "buffer.rawEmpty": "sn_slot_empty"}[key]
		args := e.operands(x.Args, []types.Type{types.Typ[types.Int], types.Typ[types.Int]})
		e.declare(fn, "declare void @"+fn+"(i64, i64)")
		e.inst("call void @" + fn + "(" + args[0].typed() + ", " + args[1].typed() + ")")
		e.inst("unreachable")
		e.label(e.block("after." + fn)) // what follows is never reached
		return unit
	case "crypto/subtle.barrier":
		return e.barrierCall(x)
	case "crypto/secret.kept":
		return e.keptCall(x)
	case "crypto/subtle.apart", "crypto/secret.apart":
		return e.apartCall(x)
	case "testing.Logf", "expect.Failf": // the format read at compile time as fmt's are, the line handed to the unformatted function with the place of this call
		fn := e.info.Uses[x.Fun.(*ast.SelectorExpr).Sel].(*types.Func)
		e.locate(x, fn)
		plain, _ := lower.Unformatted(key)
		line := e.formatLine(x)
		target := fn.Pkg().Scope().Lookup(plain).(*types.Func)
		e.inst("call void @" + lower.ObjName(target) + "(" + line.typed() + ")") // a ref string is the three words themselves
		e.dropOf(e.spill(line), types.Typ[types.String], x.Pos())
		return unit
	case "testing.Catch": // the function runs under the runtime's mark, called through an adapter as the sort's less is
		sig := lower.ValueType(e.typeOf(x.Args[0]))
		f := e.spill(e.operands(x.Args, []types.Type{e.typeOf(x.Args[0])})[0])
		str := e.irType(types.Typ[types.String], x.Pos())
		msg := e.slot(str)
		e.store(value{str, "zeroinitializer"}, msg) // the payload of a None, as the C side's {.has = false} leaves it
		has := e.rt("sn_catch", "i1", value{"ptr", "@" + e.catchAdapter(sig, x.Pos())}, value{"ptr", f}, value{"ptr", msg}, value{"i1", "false"})
		out := e.insert(value{e.irType(e.typeOf(x), x.Pos()), "zeroinitializer"}, has, 0)
		return e.insert(out, e.load(str, msg), 1)
	}

	e.unsupported(x.Pos(), key)
	return unit
}

// madeAt writes where a channel is made, its file and line, which the
// channel keeps for the deadlock report.
func (e *Emitter) madeAt(pos token.Pos) string {
	p := e.file.Position(pos)
	return filepath.Base(p.Filename) + ":" + strconv.Itoa(p.Line)
}

// locate hands the runtime, before a call of a located function, the
// place of the call for the running task, file:line, with the call's
// text and its parts for an assertion: the type of what Equal
// compares, or the operands of a condition with their values, when
// they are simple enough to read twice.
func (e *Emitter) locate(x *ast.CallExpr, fn *types.Func) {
	mode := lower.Located(fn)
	if mode == "" {
		return
	}

	where := e.callPlace(x)
	if mode != "call" {
		e.rt("sn_testing_line", "void", e.constString(where))
		return
	}

	e.rt("sn_testing_call", "void", e.constString(where+": "+ast.Source(x)), e.parts(x, fn.Name()))
}

// callPlace returns the place of the call x as a test's report names
// it, the file's name and the line, file:line.
func (e *Emitter) callPlace(x *ast.CallExpr) string {
	pos := e.file.Position(x.Pos())
	return filepath.Base(pos.Filename) + ":" + strconv.Itoa(pos.Line)
}

// helped writes the call x of a test's helper with its place held while
// the helper runs, so that a failure inside is reported at x: the place,
// and the place with the call's text, before the call, and the release
// after it, which a panic out of the helper skips and the test's mark
// makes up for.
func (e *Emitter) helped(x *ast.CallExpr, call func() value) value {
	where := e.callPlace(x)
	e.rt("sn_testing_hold", "void", e.constString(where), e.constString(where+": "+ast.Source(x)))
	v := call()
	e.rt("sn_testing_release", "void")
	return v
}

// helperOf returns the function x calls when it is a test's helper
// named where it is called, f(...), pkg.f(...) or v.m(...), and nil
// otherwise: a helper called through a function value is not known at
// the call. A call one of whose arguments may leave the function, by a
// ? or a return in it, is not held either: the place is held before the
// arguments are made, and a leave would skip the release after the
// call, holding the place for every assertion after it.
func (e *Emitter) helperOf(x *ast.CallExpr) *types.Func {
	for _, arg := range x.Args {
		if lower.MayLeave(arg) {
			return nil
		}
	}

	var name *ast.Ident
	switch f := x.Fun.(type) {
	case *ast.Ident:
		name = f
	case *ast.SelectorExpr:
		name = f.Sel
	default:
		return nil
	}

	if fn, ok := e.info.Uses[name].(*types.Func); ok && fn.Helper() {
		return fn
	}

	return nil
}

// parts writes the parts of an assertion as lower.Parts decides them:
// the type compared, or the operands with their values, "n is 2,
// limit is 3", or nothing.
func (e *Emitter) parts(x *ast.CallExpr, name string) value {
	typed, operands := lower.Parts(e.info, x, name)
	if typed {
		return e.constString(lower.ValueType(e.typeOf(x.Args[0])).String())
	}

	if len(operands) == 0 {
		return e.constString("")
	}

	var pieces []piece
	for i, operand := range operands {
		if i > 0 {
			pieces = append(pieces, piece{lit: ", "})
		}

		pieces = append(pieces, piece{lit: ast.Source(operand) + " is "}, piece{text: e.textOf(e.expr(operand), e.typeOf(operand), operand.Pos())})
	}

	return e.concat(pieces, x.Pos())
}

// catchAdapter returns the name of the function that lets sn_catch
// call a Snello function value held in the context, written once.
func (e *Emitter) catchAdapter(sig types.Type, pos token.Pos) string {
	name := lower.CatchAdapter(sig)
	if e.state[name] {
		return name
	}

	e.state[name] = true
	pair := e.irType(sig, pos)
	e.helper(name, "void", []string{"ptr %ctx"}, func() {
		fn := e.load("ptr", e.gep(pair, "%ctx", 0))
		e.inst("call void " + fn.s + "(ptr " + e.gep(pair, "%ctx", 1) + ")")
		e.inst("ret void")
		e.fn.terminated = true
	})
	return name
}

// print writes a text to standard output, freed after when built here.
func (e *Emitter) print(s text) {
	if s.owned {
		e.callWords("sn_print_owned", s.v)
	} else {
		e.callWords("sn_print_string", s.v)
	}
}

// sprint joins the arguments as Sprint does: a space between two
// operands when neither is a string. The result is built here; a
// string argument is cloned, so the result is one owned string.
func (e *Emitter) sprint(args []ast.Expr, pos token.Pos) value {
	parts := e.operands(args, nil)
	var pieces []piece
	for i, a := range args {
		if i > 0 && !isString(lower.ValueType(e.typeOf(a))) && !isString(lower.ValueType(e.typeOf(args[i-1]))) {
			pieces = append(pieces, piece{lit: " "})
		}

		pieces = append(pieces, piece{text: e.textOf(parts[i], e.typeOf(a), a.Pos())})
	}

	return e.concat(pieces, pos)
}

// sprintln joins the arguments as Println prints them: a space between
// every two, and a newline at the end.
func (e *Emitter) sprintln(args []ast.Expr, pos token.Pos) value {
	parts := e.operands(args, nil)
	var pieces []piece
	for i, a := range args {
		if i > 0 {
			pieces = append(pieces, piece{lit: " "})
		}

		pieces = append(pieces, piece{text: e.textOf(parts[i], e.typeOf(a), a.Pos())})
	}

	return e.concat(append(pieces, piece{lit: "\n"}), pos)
}

// fprint writes the owned string s to the writer x.Args[0] names, a mut
// borrow of a type implementing io.Writer, through its Write method
// over a view of the string's bytes; the result is dropped, as
// Fprintln has none.
func (e *Emitter) fprint(x *ast.CallExpr, s value) {
	w := x.Args[0]
	named, ok := lower.ValueType(e.typeOf(w)).(*types.Named)
	if !ok {
		e.unsupported(w.Pos(), "a writer of type "+e.typeOf(w).String())
		return
	}

	name, sig := e.methodNameOf(nil, named, "Write", x.Pos())
	if sig == nil {
		return
	}

	recv := e.expr(w)
	tmp := e.spill(s)
	view := e.insert(value{"%sn_slice", "zeroinitializer"}, e.extract(s, 0, "ptr"), 0)
	view = e.insert(view, e.extract(s, 1, "i64"), 1)
	r := e.callValues(name, sig, []types.Type{sig.Recv().Type(), sig.Params()[0].Type()}, []value{recv, view}, x.Pos()) // a ref []byte is the view itself
	e.discard(r, sig.Results(), x.Pos())
	e.dropOf(tmp, types.Typ[types.String], x.Pos())
}

// sprintf reads the format at compile time, with the grammar the
// checker checked it with, and writes the concatenation it stands for,
// each argument's text written by formatPiece.
func (e *Emitter) sprintf(f ast.Expr, args []ast.Expr) value {
	format, ok := types.FormatText(e.info, f)
	pieces, err := types.ParseFormat(format)
	if !ok || err != nil || types.FormatCount(pieces) != len(args) {
		e.unsupported(f.Pos(), "a format the checker refuses") // the checker reported it
		return e.constString("")
	}

	parts := e.operands(args, nil)
	var out []piece
	for _, p := range pieces {
		if p.Verb == 0 {
			out = append(out, piece{lit: p.Text})
			continue
		}

		out = append(out, piece{text: e.formatPiece(p, e.typeOf(args[0]), args[0].Pos(), parts[0], f.Pos())})
		args, parts = args[1:], parts[1:]
	}

	return e.concat(out, f.Pos())
}

// formatPiece writes the text of v, a value of type t written at pos,
// as the verb of p prints it, padded to the verb's width: with spaces
// on the left, %6d, on the right after a minus, %-6s, or with zeros
// after a number's sign, %06d. at is where the format is.
func (e *Emitter) formatPiece(p types.FormatPiece, t types.Type, pos token.Pos, v value, at token.Pos) text {
	part := e.verb(p, t, pos, v)
	own := types.SelfFormatted(p, lower.ValueType(t)) // the type's Format was given the width and honoured it
	width := value{"i64", strconv.Itoa(p.Width)}
	switch {
	case p.Width < 0 || own:
		return part
	case p.ZeroPads():
		return text{e.textCall(types.TextPadZero, "%sn_string", at, e.built(part), width), true}
	case part.owned:
		return text{e.textCall(types.TextPad, "%sn_string", at, part.v, width, value{"i1", strconv.FormatBool(p.Minus)}), true}
	}

	return text{e.textCall(types.TextPadded, "%sn_string", at, part.v, width, value{"i1", strconv.FormatBool(p.Minus)}), true} // a lent text, which the padding borrows, with no copy of its own first
}

// verb writes the text of v, a value of type t written at pos, as the
// verb of p prints it, with its precision; the checker has made sure
// the verb fits the argument's type.
func (e *Emitter) verb(p types.FormatPiece, t types.Type, pos token.Pos, v value) text {
	vt := lower.ValueType(t)
	prec := value{"i64", strconv.Itoa(p.Prec)}
	float := func() value {
		f := e.derefTo(v, t, vt)
		if f.typ == "float" {
			f = e.op("fpext "+f.typed()+" to double", "double")
		}

		return f
	}

	truncated := func(s text) text {
		if p.Prec < 0 {
			return s
		}

		return e.truncatedText(s, prec, pos)
	}

	// The digits of an integer in a base, never a String method's text,
	// as Go's %d prints the number, at least as many as the precision.
	integer := func(digits text) text {
		if p.Prec >= 0 {
			digits = text{e.textCall(types.TextDigits, "%sn_string", pos, e.built(digits), prec), true}
		}

		return digits
	}

	upper := value{"i1", strconv.FormatBool(p.Verb == 'X')}
	inBase := func(base int) text {
		to, signed := types.TextIntBase, true
		if isUnsigned(vt) {
			to, signed = types.TextUintBase, false
		}

		return integer(text{e.textCall(to, "%sn_string", pos, e.widen(e.derefTo(v, t, vt), signed), value{"i64", strconv.Itoa(base)}, upper), true})
	}

	places := max(p.Prec, 0)
	if p.Prec < 0 {
		places = 6 // as Go prints %f and %e
	}

	switch {
	case types.SelfFormatted(p, vt): // the type's Format, given the verb, its width, precision and flags
		return text{e.formatted(e.addressOf(v, t), vt, p, pos), true}
	case p.Verb == 'v' && p.Plus: // an error's chain
		return text{e.op("call %sn_string @"+e.chainer(vt, pos)+"(ptr "+e.addressOf(v, t)+")", "%sn_string"), true}
	case p.Verb == 'f':
		return text{e.textCall(types.TextFixed, "%sn_string", pos, float(), value{"i64", strconv.Itoa(places)}), true}
	case p.Verb == 'e':
		return text{e.textCall(types.TextE, "%sn_string", pos, float(), value{"i64", strconv.Itoa(places)}), true}
	case (p.Verb == 'v' || p.Verb == 'g') && p.Prec >= 0 && isFloat(vt):
		return text{e.textCall(types.TextG, "%sn_string", pos, float(), prec), true}
	case (p.Verb == 'x' || p.Verb == 'X') && isInteger(vt) && !types.PrintsAsText(vt):
		return inBase(16)
	case (p.Verb == 'x' || p.Verb == 'X') && isByteSlice(vt) && !types.PrintsAsText(vt): // the bytes, lent
		return text{e.textCall(types.TextHex, "%sn_string", pos, e.derefTo(v, t, vt), upper), true}
	case p.Verb == 'g': // the shortest text of the float itself, of its own width, never a String method's
		single := value{"i1", strconv.FormatBool(e.derefTo(v, t, vt).typ == "float")}
		return text{e.textCall(types.TextFloat, "%sn_string", pos, float(), single), true}
	case p.Verb == 'x' || p.Verb == 'X': // the bytes of a string, or of what a type's String or Error returns, as Go's %x prints one
		s := e.textOf(v, t, pos)
		hex := e.textCall(types.TextHex, "%sn_string", pos, e.load("%sn_slice", e.spill(s.v)), upper) // a string's words are a slice's of its bytes
		if s.owned {
			e.dropOf(e.spill(s.v), types.Typ[types.String], pos)
		}

		return text{hex, true}
	case p.Verb == 'o':
		return inBase(8)
	case p.Verb == 'b':
		return inBase(2)
	case p.Verb == 'c':
		return text{e.textCall(types.TextChar, "%sn_string", pos, e.widen(e.derefTo(v, t, vt), !isUnsigned(vt))), true}
	case p.Verb == 'q' && isInteger(vt):
		return text{e.quotedRune(e.widen(e.derefTo(v, t, vt), !isUnsigned(vt)), pos), true}
	case p.Verb == 'q':
		s := truncated(e.textOf(v, t, pos))
		return text{e.quotedString(s.v, s.owned, pos), true}
	case p.Verb == 'd':
		signed := !isUnsigned(vt)
		return integer(e.numberText(e.widen(e.derefTo(v, t, vt), signed), signed, pos))
	}

	return truncated(e.textOf(v, t, pos))
}

// paramTypes lists the types of the parameters of the function x calls,
// which its arguments are made to.
func (e *Emitter) paramTypes(x *ast.CallExpr) []types.Type {
	params := e.typeOf(x.Fun).(*types.Signature).Params()
	wants := make([]types.Type, len(params))
	for i, p := range params {
		wants[i] = p.Type()
	}

	return wants
}

// bitOp writes a function of math/bits on a value of the width as
// LLVM's intrinsic, which is the processor's instruction: ctlz and
// cttz, told that zero is no poison and gives the width, ctpop,
// bitreverse, bswap, and fshl with the value as both halves, which
// rotates by the count modulo the width, a negative count to the
// right. A count
// widens to the int the function returns, and Len is the width less
// the zeros above.
func (e *Emitter) bitOp(x *ast.CallExpr, op string, width int) value {
	args := e.operands(x.Args, e.paramTypes(x))
	ir := "i" + strconv.Itoa(width)
	call := func(name, params, list string) value {
		fn := "llvm." + name + "." + ir
		e.declare(fn, "declare "+ir+" @"+fn+"("+params+")")
		return e.op("call "+ir+" @"+fn+"("+list+")", ir)
	}

	count := func(v value) value {
		if width == 64 {
			return v
		}

		return e.op("zext "+v.typed()+" to i64", "i64")
	}

	a := args[0]
	switch op {
	case "LeadingZeros":
		return count(call("ctlz", ir+", i1", a.typed()+", i1 false"))
	case "TrailingZeros":
		return count(call("cttz", ir+", i1", a.typed()+", i1 false"))
	case "OnesCount":
		return count(call("ctpop", ir, a.typed()))
	case "Len":
		zeros := count(call("ctlz", ir+", i1", a.typed()+", i1 false"))
		return e.op("sub i64 "+strconv.Itoa(width)+", "+zeros.s, "i64")
	case "Reverse":
		return call("bitreverse", ir, a.typed())
	case "ReverseBytes":
		return call("bswap", ir, a.typed())
	}

	k := args[1] // RotateLeft
	if width != 64 {
		k = e.op("trunc "+k.typed()+" to "+ir, ir)
	}

	return call("fshl", ir+", "+ir+", "+ir, a.typed()+", "+a.typed()+", "+k.typed())
}

// wideOp writes a function of math/bits on two words as LLVM's
// intrinsics: the sum or difference by two additions or subtractions
// with overflow, whose flags make the carry or borrow, and the product
// as a multiplication of the two words widened to 128 bits, split into
// its halves; the pair the function returns is built in place.
func (e *Emitter) wideOp(x *ast.CallExpr, op string) value {
	args := e.operands(x.Args, e.paramTypes(x))
	pair := e.irType(e.typeOf(x), x.Pos())
	var first, second value
	if op == "Mul64" {
		a := e.op("zext "+args[0].typed()+" to i128", "i128")
		b := e.op("zext "+args[1].typed()+" to i128", "i128")
		p := e.op("mul i128 "+a.s+", "+b.s, "i128")
		hi := e.op("lshr i128 "+p.s+", 64", "i128")
		first = e.op("trunc i128 "+hi.s+" to i64", "i64")
		second = e.op("trunc i128 "+p.s+" to i64", "i64")
	} else {
		name := "llvm.uadd.with.overflow.i64"
		if op == "Sub64" {
			name = "llvm.usub.with.overflow.i64"
		}

		e.declare(name, "declare { i64, i1 } @"+name+"(i64, i64)")
		step := func(a, b value) (value, value) {
			r := e.op("call { i64, i1 } @"+name+"("+a.typed()+", "+b.typed()+")", "{ i64, i1 }")
			return e.extract(r, 0, "i64"), e.extract(r, 1, "i1")
		}

		s1, f1 := step(args[0], args[1])
		s2, f2 := step(s1, args[2])
		flag := e.op("or i1 "+f1.s+", "+f2.s, "i1")
		first = s2
		second = e.op("zext i1 "+flag.s+" to i64", "i64")
	}

	out := e.insert(value{pair, "zeroinitializer"}, first, 0)
	return e.insert(out, second, 1)
}

// floatInstruction writes a call of math's square root or of one of its
// roundings to a whole number as LLVM's intrinsic for the operation on
// a double, llvm.sqrt.f64 or llvm.floor.f64, which the code generator
// writes as the processor's one instruction for it.
func (e *Emitter) floatInstruction(x *ast.CallExpr, op string) value {
	arg := e.operands(x.Args, e.paramTypes(x))[0]
	name := "llvm." + op + ".f64"
	e.declare(name, "declare double @"+name+"(double)")
	return e.op("call double @"+name+"("+arg.typed()+")", "double")
}

// barrierCall writes crypto/subtle's barrier: an empty piece of assembly
// that takes the word in a register and gives it back in the same one.
// It is no instruction, and the optimizer, which does not read
// assembly, must take the word for any at all: it no longer knows a
// mask from a secret bit to be all ones or all zeros, and so has
// nothing to make a choice of. It is not marked as having an effect, so
// that it moves out of a loop and goes where its word is not used.
func (e *Emitter) barrierCall(x *ast.CallExpr) value {
	arg := e.operands(x.Args, e.paramTypes(x))[0]
	return e.op("call i64 asm \"\", \"=r,0\"("+arg.typed()+")", "i64")
}

// keptCall writes crypto/secret's kept: an empty piece of assembly given
// the address of the slice, which says it may read any memory it
// reaches, so that the optimizer leaves the writes to the slice's
// elements made.
func (e *Emitter) keptCall(x *ast.CallExpr) value {
	arg := e.operands(x.Args, e.paramTypes(x))[0]
	e.inst("call void asm sideeffect \"\", \"r,~{memory}\"(" + arg.typed() + ")")
	return unit
}

// apartCall writes a call of a function kept apart: the
// call of the function value itself, never replaced by the function's
// body, whose arithmetic the optimizer could then do before or after the
// calls around it. An empty piece of assembly is given the value's
// address first, and says it may write any memory it reaches, so that
// the optimizer must take the calls around this one to write what the
// function reads, and leaves the function between them.
func (e *Emitter) apartCall(x *ast.CallExpr) value {
	sig := lower.ValueType(e.typeOf(x.Args[0])).(*types.Signature)
	f := e.spill(e.operands(x.Args, []types.Type{e.typeOf(x.Args[0])})[0])
	e.inst("call void asm sideeffect \"\", \"r,~{memory}\"(ptr " + f + ")")
	return e.callPair(f, sig, nil, " noinline", x.Pos())
}

// fitsCall writes whether n elements of the call's type argument, after
// header bytes, fit the address space, which the runtime's allocations
// hold every block to: n not below zero and n times the element's size
// not past the largest signed size less the header, compared with the
// quotient the compiler computes from the size it knows, so that no
// product wraps. A package asks it before it allocates for a count its
// caller gave, and returns None where the runtime would refuse.
func (e *Emitter) fitsCall(x *ast.CallExpr, header, perSlot int64) value {
	t, ok := e.primitiveType(x)
	if !ok {
		return unit
	}

	limit := int64(math.MaxInt64) - header
	if size := e.size(t) + perSlot; size > 0 {
		limit /= size
	}

	n := e.operands(x.Args, []types.Type{types.Typ[types.Int]})[0]
	above := e.op("icmp sge i64 "+n.s+", 0", "i1")
	within := e.op("icmp sle i64 "+n.s+", "+strconv.FormatInt(limit, 10), "i1")
	return e.op("and i1 "+above.s+", "+within.s, "i1")
}

// rawCall writes a primitive of a block of slots of the element type,
// held by a deque as its buffer, by a btree as a node or by a
// buffer.Buffer, as its address, each slot holding an element or
// nothing. The package knows which: the deque's head and count, a
// node's count and a buffer's bits name the slots that hold one, so a
// slot is written only when it holds nothing, read only when it holds
// one, and the elements are moved, not copied. The key is the
// primitive's name, the same in each package. A block carries words of
// its holder's before its slots, slotWords of them for a deque's and a
// btree's and as many as buffer asks for its count and bits, which
// rawWord reads and rawSetWord writes. rawAlloc makes a block of n
// slots, and rawFree
// frees one; rawPut moves an element into a slot and rawTake moves one
// out; rawRef and rawMut lend the element in a slot, as a map's Get and
// GetMut lend an entry, the borrow tied to the owner; rawMove moves n
// elements from one run of slots to another as one block; rawSlice
// lends a run of slots as a slice, a view of them. The element type is
// the call's type argument.
func (e *Emitter) rawCall(x *ast.CallExpr, key string) value {
	ints := func(n int) []types.Type {
		out := make([]types.Type, n)
		for i := range out {
			out[i] = types.Typ[types.Int]
		}

		return out
	}

	at := func(p value) value { return e.op("inttoptr i64 "+p.s+" to ptr", "ptr") }
	if key == "rawFree" {
		e.rt("sn_free_slots", "void", at(e.operands(x.Args, ints(1))[0]))
		return unit
	}

	word := func(p, i value) string { // the i-th word of the block's header, counted back from the one just before its slots
		before := e.op("sub i64 -2, "+i.s, "i64")
		return e.elem("i64", at(p).s, before.s)
	}

	if key == "rawWord" {
		args := e.operands(x.Args, ints(2))
		return e.load("i64", word(args[0], args[1]))
	}

	if key == "rawSetWord" {
		args := e.operands(x.Args, ints(3))
		e.store(args[2], word(args[0], args[1]))
		return unit
	}

	t, ok := e.primitiveType(x)
	if !ok {
		return unit
	}
	ir := e.irType(t, x.Pos())
	size := e.sizeOf(t)
	switch key {
	case "rawAlloc":
		args := e.operands(x.Args, ints(len(x.Args)))
		words := value{"i64", strconv.Itoa(slotWords)} // a deque's and a btree's, or as many as slots asks
		if len(args) > 1 {
			words = args[1]
		}

		p := e.rt("sn_alloc_slots", "ptr", args[0], size, value{"i64", strconv.FormatInt(e.align(t), 10)}, words) // the count checked against the address space before the product; the header's words before the slots, at the elements' alignment
		return e.op("ptrtoint ptr "+p.s+" to i64", "i64")
	case "rawPut":
		args := e.operands(x.Args, []types.Type{types.Typ[types.Int], types.Typ[types.Int], t})
		e.store(args[2], e.elem(ir, at(args[0]).s, args[1].s))
		return unit
	case "rawTake":
		args := e.operands(x.Args, ints(2))
		return e.load(ir, e.elem(ir, at(args[0]).s, args[1].s)) // the slot holds nothing from here on, which the deque's count says
	case "rawSlice": // a view of the run of n slots from i, lent as a slice of them, the borrow the owner's
		args := e.operands(x.Args[:3], ints(3))
		run := e.elem(ir, at(args[0]).s, args[1].s)
		view := e.insert(value{"%sn_slice", "zeroinitializer"}, value{"ptr", run}, 0)
		view = e.insert(view, args[2], 1)
		return e.insert(view, value{"i64", snView}, 2) // a view owns nothing, as one of an array or a slice
	case "rawRef", "rawMut":
		args := e.operands(x.Args[:2], ints(2))
		slot := e.elem(ir, at(args[0]).s, args[1].s)
		if key == "rawRef" && depth(types.NewRef(t, false)) == 0 {
			return e.load(ir, slot) // a ref of a view, or of a value lent by value, is the value, as a map's Get lends it
		}

		return value{"ptr", slot}
	default: // rawMove
		args := e.operands(x.Args, ints(5))
		e.declare("llvm.memmove.p0.p0.i64", "declare void @llvm.memmove.p0.p0.i64(ptr, ptr, i64, i1)")
		dst := e.elem(ir, at(args[0]).s, args[1].s)
		src := e.elem(ir, at(args[2]).s, args[3].s)
		e.inst("call void @llvm.memmove.p0.p0.i64(ptr " + dst + ", ptr " + src + ", i64 " + e.op("mul i64 "+args[4].s+", "+size.s, "i64").s + ", i1 false)")
		return unit
	}
}

// atomicCall writes a primitive of sync.Atomic<T>, whose first argument
// is the atomic, lent, its value the first field at the atomic's own
// address, and whose type argument is T. The word primitives read and
// write the value by one atomic instruction on its representation,
// sequentially consistent: an integer as it is, a bool as a byte, an
// enum as its tag, the i32 its aggregate begins with, a float as its
// bits; any other representation is refused, since the library's arms
// never ask for one. The lock form's primitives take and give back the
// runtime's lock at the slot the address selects, and inPlace lends the
// value where it is.
func (e *Emitter) atomicCall(x *ast.CallExpr, name string) value {
	t, ok := e.primitiveType(x)
	if !ok {
		return unit
	}

	a := e.operands(x.Args[:1], []types.Type{e.typeOf(x.Args[0])})[0]
	switch name {
	case "slotLock":
		e.rt("sn_sync_lockAt", "void", a)
		return unit
	case "slotUnlock":
		e.rt("sn_sync_unlockAt", "void", a)
		return unit
	case "inPlace":
		return value{"ptr", a.s}
	}

	ir := e.irType(t, x.Pos())
	word := ir
	toWord := func(v value) value { return v }
	fromWord := func(v value) value { return v }
	switch {
	case ir == "i1":
		word = "i8"
		toWord = func(v value) value { return e.op("zext i1 "+v.s+" to i8", "i8") }
		fromWord = func(v value) value { return e.op("trunc i8 "+v.s+" to i1", "i1") }
	case ir == "float", ir == "double": // a float, as its bits
		word = "i32"
		if ir == "double" {
			word = "i64"
		}

		toWord = func(v value) value { return e.op("bitcast "+ir+" "+v.s+" to "+word, word) }
		fromWord = func(v value) value { return e.op("bitcast "+word+" "+v.s+" to "+ir, ir) }
	case strings.HasPrefix(ir, "%"): // an enum whose variants carry no fields: its tag
		word = "i32"
		toWord = func(v value) value { return e.op("extractvalue "+ir+" "+v.s+", 0", "i32") }
		fromWord = func(v value) value { return e.op("insertvalue "+ir+" poison, i32 "+v.s+", 0", ir) }
	case ir != "i8" && ir != "i16" && ir != "i32" && ir != "i64":
		e.unsupported(x.Pos(), "an atomic instruction on a value of type "+t.String())
		return unit
	}

	var wants []types.Type
	for _, arg := range x.Args[1:] {
		wants = append(wants, e.typeOf(arg))
	}

	vals := e.operands(x.Args[1:], wants)
	for i, v := range vals {
		if v.typ == "ptr" && ir != "ptr" { // old, a ref of the value, held as its address: the word compared is the value
			vals[i] = e.load(ir, v.s)
		}
	}

	at := "ptr " + a.s
	align := ", align " + e.alignOf(word)
	switch name {
	case "wordLoad":
		return fromWord(e.op("load atomic "+word+", "+at+" seq_cst"+align, word))
	case "wordStore":
		e.inst("store atomic " + word + " " + toWord(vals[0]).s + ", " + at + " seq_cst" + align)
		return unit
	case "wordExchange":
		return fromWord(e.op("atomicrmw xchg "+at+", "+word+" "+toWord(vals[0]).s+" seq_cst"+align, word))
	case "wordAdd":
		d := toWord(vals[0])
		before := e.op("atomicrmw add "+at+", "+word+" "+d.s+" seq_cst"+align, word)
		return fromWord(e.op("add "+word+" "+before.s+", "+d.s, word))
	default: // wordSwap
		pair := "{ " + word + ", i1 }"
		r := e.op("cmpxchg "+at+", "+word+" "+toWord(vals[0]).s+", "+word+" "+toWord(vals[1]).s+" seq_cst seq_cst"+align, pair)
		return e.op("extractvalue "+pair+" "+r.s+", 1", "i1")
	}
}

// rawName returns the primitive's name out of its key, package.name:
// the deque and the btree declare the same primitives.
func rawName(key string) string {
	return key[strings.IndexByte(key, '.')+1:]
}

// dropTaken writes _ = rawTake(...) as the drop of the value where it
// is, in its slot, or in its cell, which is freed after: a value taken
// out only to be dropped is copied whole first, which for a large value
// (large.go) is a memcpy of every byte of it, when its drop reads a few.
// It reports whether x is such a call. Only the statement is written so:
// within an expression, the slot could be written by an operand after
// the take, so the value is copied out as rawTake's own case does.
func (e *Emitter) dropTaken(x ast.Expr) bool {
	call, ok := x.(*ast.CallExpr)
	if !ok {
		return false
	}

	id, ok := call.Fun.(*ast.Ident)
	if !ok {
		return false
	}

	fn, ok := e.info.Uses[id].(*types.Func)
	if !ok {
		return false
	}

	key := lower.Key(fn)
	switch key {
	case "sync.rawTake", "deque.rawTake", "btree.rawTake", "buffer.rawTake":
	default:
		return false
	}

	t, ok := e.primitiveType(call)
	if !ok {
		return true // reported
	}

	at := func(p value) value { return e.op("inttoptr i64 "+p.s+" to ptr", "ptr") }
	if key == "sync.rawTake" {
		cell := at(e.operands(call.Args, []types.Type{types.Typ[types.Int]})[0])
		e.dropIfNeeded(cell.s, t, call.Pos())
		e.rt("sn_free", "void", cell)
		return true
	}

	args := e.operands(call.Args, []types.Type{types.Typ[types.Int], types.Typ[types.Int]})
	e.dropIfNeeded(e.elem(e.irType(t, call.Pos()), at(args[0]).s, args[1].s), t, call.Pos())
	return true
}

// cellCall writes a primitive of the cells rc and sync share among
// handles: a cell is a block the handles hold as its address, which no
// handle owns alone, so none drops it, and whichever handle the counts
// say is last frees it. rawNew moves a value into a new cell; rawMut
// lends the cell, the borrow tied to the handle, a mut through a ref,
// which the count or the lock makes safe, its fields read in place and
// never the whole cell copied; rawTake moves
// the value out and frees the cell; rawFree frees a cell whose value is
// gone; moveOut moves a value out of its place and leaves the place to
// nothing, which the counts say is not read again; and leak gives a
// handle up without its Drop. The cell's type is the first type
// argument.
func (e *Emitter) cellCall(x *ast.CallExpr, key string) value {
	name := key[strings.IndexByte(key, '.')+1:]
	word := []types.Type{types.Typ[types.Int]}
	at := func(p value) value { return e.op("inttoptr i64 "+p.s+" to ptr", "ptr") }
	switch name {
	case "rawFree":
		e.rt("sn_free", "void", at(e.operands(x.Args, word)[0]))
		return unit
	case "leak": // the handle moves in and its Drop does not run
		e.operands(x.Args, []types.Type{e.typeOf(x.Args[0])})
		return unit
	}

	t, ok := e.primitiveType(x)
	if !ok {
		return unit
	}
	ir := e.irType(t, x.Pos())
	switch name {
	case "rawNew":
		v := e.operands(x.Args, []types.Type{t})[0]
		b := e.rt("sn_alloc", "ptr", e.sizeOf(t))
		e.store(v, b.s)
		return e.op("ptrtoint ptr "+b.s+" to i64", "i64")
	case "rawMut":
		return at(e.operands(x.Args[:1], word)[0])
	case "rawTake":
		addr := at(e.operands(x.Args, word)[0])
		v := e.load(ir, addr.s)
		e.rt("sn_free", "void", addr)
		return v
	default: // moveOut: the place is left to nothing, which the counts say is not read again
		place := e.operands(x.Args, []types.Type{types.NewRef(t, true)})[0]
		return e.load(ir, place.s)
	}
}

// primitiveType is the type a primitive the compiler writes for the
// library works on, its call's first type argument: the element of the
// deque's buffer or of a btree's node, or the cell or box a handle
// holds. A call without one, which the library never writes, is
// reported.
func (e *Emitter) primitiveType(x *ast.CallExpr) (types.Type, bool) {
	id, ok := x.Fun.(*ast.Ident) // the library calls its own function by name
	if sel, isSel := x.Fun.(*ast.SelectorExpr); isSel {
		id, ok = sel.Sel, true
	}

	inst, found := e.info.Instances[id]
	if !ok || !found || len(inst.TypeArgs) == 0 {
		e.unsupported(x.Pos(), "a primitive of the library's without its type")
		return nil, false
	}

	return e.sub(inst.TypeArgs[0]), true
}
