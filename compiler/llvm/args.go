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

// argPair is the IR type of one pair of an Args, an argument's address
// and the function that formats it; and the members of an Args, fmt's
// struct of three words.
const (
	argPair   = "{ ptr, ptr }"
	argsTable = 0 // the address of the format's constant table
	argsCount = 1 // the number of arguments
	argsPairs = 2 // the address of the pairs, in the frame of the call that built it
)

// An Args is what a call builds where a function whose last parameter
// is fmt.Args is called with a format and its arguments: the format's
// constant table, the format first and then the literal pieces around
// the verbs, one more than there are verbs; the count; and in the
// caller's frame a pair for each argument, its address and the function
// that formats a value of its type as its verb says, with the verb's
// width, precision and flags. Nothing is allocated and nothing is
// parsed when the program runs: a function that only passes the Args
// on, or drops it, formats nothing, and fmt's argsText walks the table
// when a sink formats it.

// argsValue makes the Args of type of, whose format is f, of the
// arguments args, whose values vals are lent as the types wants say.
func (e *Emitter) argsValue(of types.Type, f ast.Expr, args []ast.Expr, wants []types.Type, vals []value) value {
	format, ok := types.FormatText(e.info, f)
	pieces, err := types.ParseFormat(format)
	if !ok || err != nil || types.FormatCount(pieces) != len(vals) {
		e.unsupported(f.Pos(), "a format the checker refuses") // the checker reported it
		return value{e.irType(of, f.Pos()), "zeroinitializer"}
	}

	literals := []string{""}
	var verbs []types.FormatPiece
	for _, p := range pieces {
		if p.Verb == 0 {
			literals[len(literals)-1] += p.Text
			continue
		}

		verbs = append(verbs, p)
		literals = append(literals, "")
	}

	table := e.formatTable(format, literals)
	pairs := table // no argument: an address nothing reads
	if len(vals) > 0 {
		pairs = e.slot("[" + strconv.Itoa(len(vals)) + " x " + argPair + "]")
		for i, v := range vals {
			pair := e.elem(argPair, pairs, strconv.Itoa(i))
			e.store(value{"ptr", e.spill(v)}, e.gep(argPair, pair, 0))
			e.store(value{"ptr", "@" + e.argFormatter(verbs[i], wants[i], args[i].Pos())}, e.gep(argPair, pair, 1))
		}
	}

	out := value{e.irType(of, f.Pos()), "zeroinitializer"}
	out = e.insert(out, e.op("ptrtoint ptr "+table+" to i64", "i64"), argsTable)
	out = e.insert(out, value{"i64", strconv.Itoa(len(vals))}, argsCount)
	return e.insert(out, value{"ptr", pairs}, argsPairs)
}

// formatTable writes the constant table of a format, the format itself
// and then its literal pieces, as a private constant of the module, and
// returns its name.
func (e *Emitter) formatTable(format string, literals []string) string {
	name := "@.args." + strconv.Itoa(e.strs)
	e.strs++
	texts := make([]string, 0, len(literals)+1)
	texts = append(texts, e.constString(format).typed())
	for _, l := range literals {
		texts = append(texts, e.constString(l).typed())
	}

	put(&e.consts, name, " = private unnamed_addr constant [", strconv.Itoa(len(texts)), " x %sn_string] [", strings.Join(texts, ", "), "]\n")
	return name
}

// argFormatter names the function that formats an argument of type t,
// the borrow an Args holds, at the address it is given, as the verb of
// p does, into a new string; written once a module for each type and
// verb.
func (e *Emitter) argFormatter(p types.FormatPiece, t types.Type, pos token.Pos) string {
	name := "sn_format_" + lower.Mangle(t) + "_" + pieceKey(p)
	if e.state[name] {
		return name
	}

	e.state[name] = true
	ir := e.irType(t, pos)
	e.helper(name, "%sn_string", []string{"ptr %arg"}, func() {
		s := e.formatPiece(p, t, pos, e.load(ir, "%arg"), pos)
		e.inst("ret %sn_string " + e.built(s).s)
		e.fn.terminated = true
	})
	return name
}

// pieceKey writes what of the verb p its text depends on, as a part of
// a symbol: the verb, its flags, its width and its precision.
func pieceKey(p types.FormatPiece) string {
	flags := 0
	for i, on := range []bool{p.Minus, p.Zero, p.Plus} {
		if on {
			flags |= 1 << i
		}
	}

	return strconv.Itoa(int(p.Verb)) + "_" + strconv.Itoa(flags) + "_" + strconv.Itoa(p.Width) + "_" + strconv.Itoa(p.Prec)
}

// argsCall writes one of the natives argsText walks an Args with, of
// the lent Args the call's first argument is: rawFormat lends the
// format, rawPiece the i-th literal piece, and rawArg formats the i-th
// argument through its function into a new string.
func (e *Emitter) argsCall(x *ast.CallExpr, name string) value {
	of := lower.ValueType(e.typeOf(x.Args[0]))
	ir := e.irType(of, x.Pos())
	wants := []types.Type{e.typeOf(x.Args[0])}
	if len(x.Args) > 1 {
		wants = append(wants, types.Typ[types.Int])
	}

	vals := e.operands(x.Args, wants)
	a := vals[0].s
	field := func(i int, t string) value { return e.load(t, e.gep(ir, a, i)) }
	if name == "rawArg" {
		pair := e.elem(argPair, field(argsPairs, "ptr").s, vals[1].s)
		arg, fn := e.load("ptr", e.gep(argPair, pair, 0)), e.load("ptr", e.gep(argPair, pair, 1))
		return e.op("call %sn_string "+fn.s+"("+arg.typed()+")", "%sn_string")
	}

	table := e.op("inttoptr i64 "+field(argsTable, "i64").s+" to ptr", "ptr")
	at := "0"
	if name == "rawPiece" {
		at = e.op("add i64 "+vals[1].s+", 1", "i64").s
	}

	return e.load("%sn_string", e.elem("%sn_string", table.s, at)) // a ref string is the three words themselves
}

// formatLine writes the text a call of one of the functions the
// compiler formats for makes, fmt's Printf, Sprintf and Fprintf among
// them: the format written at the call is read here and its text
// written in place, as a call of the function would make it; an Args
// passed on is walked by fmt's argsText.
func (e *Emitter) formatLine(x *ast.CallExpr) value {
	if at, ok := types.FormatAt(e.info, x); ok {
		return e.sprintf(x.Args[at], x.Args[at+1:])
	}

	a := x.Args[len(x.Args)-1]
	lent := e.operands([]ast.Expr{a}, []types.Type{types.NewRef(lower.ValueType(e.typeOf(a)), false)})[0]
	return e.textCall(types.TextArgs, "%sn_string", x.Pos(), lent)
}
