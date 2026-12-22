// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/token"
)

const (
	// largeScalars is the most scalars an aggregate holds and is still
	// carried in registers, as an IR value; one of more is large. LLVM's
	// code generator takes an aggregate value apart into one value per
	// scalar member (ComputeValueVTs), and its optimizer copies, zeroes
	// and passes it the same way, so the time a value costs to compile
	// grows with its scalars, and past a few hundred of them faster than
	// they do: measured with clang 19 at -O2 on arm64, an array of 64
	// words or bytes passed, returned, copied, zeroed or wrapped in an
	// option costs what one of 16 does, one of 512 bytes passed five
	// times as much, and one of 4,096 words passed or returned more than
	// 30 seconds. LLVM's "Performance Tips for Frontend Authors" says
	// the same: avoid loads and stores of large aggregate types, and
	// keep such a value in memory, copied with memcpy.
	largeScalars = 64

	// intoParam is the parameter through which a function whose result
	// is large is given the memory to write it in, its caller's.
	intoParam = "%into"
)

// scalarsBuiltin and bytesBuiltin are the scalars and the bytes of the
// named types the module's header defines (llvm.go), which no
// declaration of the program writes.
var (
	scalarsBuiltin = map[string]int64{
		"%sn_string": 3, "%sn_slice": 3, "%sn_map": 8, "%sn_trait": 2, "%sn_map_type": 8, "%sn_case": 4,
	}
	bytesBuiltin = map[string]int64{
		"%sn_string": 24, "%sn_slice": 24, "%sn_map": 64, "%sn_trait": 16, "%sn_map_type": 64, "%sn_case": 24,
	}
)

// large reports whether a value of IR type t is large: an aggregate of
// more than largeScalars scalars. A large value is kept in memory: a
// register of a large type holds the address of memory holding the
// value, which nothing writes once the value is made, so that reading
// it later reads what it was. It is copied with memcpy, zeroed with
// memset, passed as that address, which the callee takes for its own, and
// returned into memory its caller gives (intoParam). A large argument
// is a copy the caller makes for the call and never reads again, a
// load's own slot, a call's result or a constant spilled, so the
// callee takes that memory for the parameter's slot, changes it and
// drops it, with no second copy. Every call, direct
// or through a function value or a trait's table, goes through invoke
// and its arguments through operand, and every definition through
// param and definedResult, so that the two sides of a call agree:
// LLVM checks a direct call against the definition it names, but not a
// call through a pointer. A large value that reaches an instruction as
// an aggregate by mistake is a register of type ptr where the IR wants
// the aggregate, which LLVM refuses when it reads the module.
func (e *Emitter) large(t string) bool {
	if t == "" || t[0] != '[' && t[0] != '{' && t[0] != '%' { // a scalar or a vector, which is one register, never large
		return false
	}

	n, ok := e.scalarCounts[t]
	if !ok {
		n = e.scalars(t)
		if e.scalarCounts == nil {
			e.scalarCounts = make(map[string]int64)
		}

		e.scalarCounts[t] = n
	}

	return n > largeScalars
}

// scalars counts the scalar members of the IR type t, through its
// arrays, literal structs and named types; a vector is one register. A
// named type the module did not define is a compiler bug, reported,
// since a function and its callers could then disagree on how a value
// of it is passed.
func (e *Emitter) scalars(t string) int64 {
	switch {
	case strings.HasPrefix(t, "%"):
		if n, ok := e.namedScalars[t]; ok {
			return n
		}

		if n, ok := scalarsBuiltin[t]; ok {
			return n
		}

		e.bug(token.NoPos, "the scalars of "+t+", a type the module did not define")
		return 1
	case strings.HasPrefix(t, "["): // [N x T]
		at := strings.Index(t, " x ")
		n, err := strconv.ParseInt(t[1:at], 10, 64)
		if err != nil {
			return 1
		}

		return n * e.scalars(t[at+3:len(t)-1])
	case strings.HasPrefix(t, "{"): // { A, B }, each member counted where it stands in the text
		var n int64
		body := t[1 : len(t)-1]
		depth, start := 0, 0
		for i := 0; i <= len(body); i++ {
			if i < len(body) {
				switch body[i] {
				case '{', '[', '<':
					depth++
					continue
				case '}', ']', '>':
					depth--
					continue
				case ',':
					if depth > 0 {
						continue
					}
				default:
					continue
				}
			}

			if member := strings.TrimSpace(body[start:i]); member != "" {
				n += e.scalars(member)
			}

			start = i + 1
		}

		return n
	}

	return 1
}

// inMemory reports whether v is a large value held in memory: a
// register, which for a large type is the memory's address, and not a
// constant written out.
func (e *Emitter) inMemory(v value) bool {
	return strings.HasPrefix(v.s, "%") && e.large(v.typ)
}

// irBytes is the size in bytes of a value of the IR type t, as the data
// layout lays it out: a scalar its own, an array its count of its
// element's, a struct its members each at its alignment and the whole
// rounded to the largest, a named type its body's. A copy and a fill
// are written with it as a number, which LLVM's first pass that takes
// a value in a slot apart into its members, SROA, needs to see from
// the start: a constant expression of the size is folded only later,
// and the copy stays whole.
func (e *Emitter) irBytes(t string) int64 {
	switch {
	case t == "i1" || t == "i8":
		return 1
	case t == "i16":
		return 2
	case t == "i32" || t == "float":
		return 4
	case t == "i64" || t == "double" || t == "ptr":
		return 8
	case strings.HasPrefix(t, "["), strings.HasPrefix(t, "<"): // [N x T] and <N x T>
		at := strings.Index(t, " x ")
		n, _ := strconv.ParseInt(t[1:at], 10, 64)
		elem := t[at+3 : len(t)-1]
		if t[0] == '<' {
			return n * e.irBytes(elem)
		}

		return n * roundUp(e.irBytes(elem), e.naturalAlign(elem))
	case strings.HasPrefix(t, "{"): // { A, B }
		var size, most int64 = 0, 1
		for _, member := range irMembers(t) {
			a := e.naturalAlign(member)
			size = roundUp(size, a) + roundUp(e.irBytes(member), a)
			most = max(most, a)
		}

		return roundUp(size, most)
	case strings.HasPrefix(t, "%"):
		if n, ok := e.namedBytes[t]; ok {
			return n
		}

		if n, ok := bytesBuiltin[t]; ok {
			return n
		}
	}

	e.bug(token.NoPos, "the size of "+t+", a type the module did not define")
	return 0
}

// roundUp is n rounded up to a multiple of align.
func roundUp(n, align int64) int64 {
	return (n + align - 1) / align * align
}

// copyLarge writes the copy of the large value of IR type t at the
// address from to the address to, which never overlap, both aligned as
// t is.
func (e *Emitter) copyLarge(t, to, from string) {
	align := e.alignOf(t)
	e.inst(e.copyText(t, to, align, from, align))
}

// copyText is the instruction of a copy of the large value of IR type t
// from the address from to the address to, each aligned to the bytes
// given, declaring memcpy: a closure's box holds a value at a word's
// alignment, whatever its type's.
func (e *Emitter) copyText(t, to, toAlign, from, fromAlign string) string {
	e.declare(memcpyName, memcpyDecl)
	return "call void @" + memcpyName + "(ptr align " + toAlign + " " + to + ", ptr align " + fromAlign + " " + from + ", i64 " + strconv.FormatInt(e.irBytes(t), 10) + ", i1 false)"
}

// zeroLarge writes the zero value of the large IR type t at the address
// p.
func (e *Emitter) zeroLarge(t, p string) {
	e.declare(memsetName, memsetDecl)
	e.inst("call void @", memsetName, "(ptr align ", e.alignOf(t), " ", p, ", i8 0, i64 ", strconv.FormatInt(e.irBytes(t), 10), ", i1 false)")
}

// ownSlot reports whether p names one of the function's own slots, as
// slot names them, %s and a number: not a parameter, nor the memory a
// result is written into, nor the running task's slot.
func ownSlot(p string) bool {
	if len(p) < 3 || !strings.HasPrefix(p, "%s") {
		return false
	}

	for _, c := range p[2:] {
		if c < '0' || c > '9' {
			return false
		}
	}

	return true
}

// held returns the large value v in memory: itself when it is, else a
// slot of the function's holding it, for a constant written out.
func (e *Emitter) held(v value) value {
	if e.inMemory(v) {
		return v
	}

	return value{v.typ, e.spill(v)}
}

// operand writes v as an argument of a call: type first, and a large
// value as the address of memory holding it.
func (e *Emitter) operand(v value) string {
	if e.large(v.typ) {
		return "ptr " + e.held(v).s
	}

	return v.typed()
}

// param writes a function's parameter v, a register named for it, as
// its definition lists it: a large one is the address operand passes.
func (e *Emitter) param(v value) string {
	if e.large(v.typ) {
		return "ptr " + v.s
	}

	return v.typed()
}

// invoke writes the call of callee, a function's name or a register
// holding its address, with the arguments args, each written by
// operand or by hand, and attrs, the call's attributes, after them;
// result is the IR type of what it returns, or void. A large result is
// written by the callee into a slot of the caller's, given first.
func (e *Emitter) invoke(result, callee string, args []string, attrs string) value {
	into, intoType := "", ""
	if e.large(result) {
		into, intoType = e.slot(result), e.intoType(result)
	}

	written := result
	if into != "" {
		written = "void"
	}

	size := len("call  ()") + len(written) + len(callee) + len(attrs) // the text exactly, so that it is one allocation and no more
	if into != "" {
		size += len(intoType) + len(" ") + len(into)
	}

	for i, a := range args {
		size += len(a)
		if i > 0 || into != "" {
			size += len(", ")
		}
	}

	var call strings.Builder // the call's text in one piece, written once
	call.Grow(size)
	call.WriteString("call ")
	call.WriteString(written)
	call.WriteByte(' ')
	call.WriteString(callee)
	call.WriteByte('(')
	if into != "" {
		call.WriteString(intoType)
		call.WriteByte(' ')
		call.WriteString(into)
	}

	for i, a := range args {
		if i > 0 || into != "" {
			call.WriteString(", ")
		}

		call.WriteString(a)
	}

	call.WriteByte(')')
	call.WriteString(attrs)
	switch {
	case into != "":
		e.inst(call.String())
		return value{result, into}
	case result == "void":
		e.inst(call.String())
		return unit
	}

	return e.op(call.String(), result)
}

// definedResult returns what a function of result, its IR result type,
// is defined to return, and params with the parameter its result is
// written through first when result is large.
func (e *Emitter) definedResult(large bool, result string, params []string) (string, []string) {
	if !large {
		return result, params
	}

	return "void", append([]string{e.intoType(result) + " " + intoParam}, params...)
}

// intoType is the type of the parameter a large result of IR type
// result is written through, at a call and in the definition alike:
// sret, so that the result's address goes where the C convention puts
// a returned struct's, x8 on arm64 and the first argument's register on
// x86-64, which is where a debugger looks for it.
func (e *Emitter) intoType(result string) string {
	return "ptr sret(" + result + ") align " + e.alignOf(result)
}

// retValue writes the return of v from a function the emitter writes
// whole, a helper: a large v copied into the caller's memory.
func (e *Emitter) retValue(v value) {
	if e.fn.into {
		e.store(v, intoParam)
		e.inst("ret void")
		return
	}

	e.inst("ret " + v.typed())
}
