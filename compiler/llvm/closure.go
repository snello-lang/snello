// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"sort"
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
)

// A function value is a pair: a function taking an environment pointer
// before its parameters, and a box of a few words. A closure is lifted
// to a function of its own with an environment struct; the function
// receives the address of the pair's box. A closure that borrows what
// it captures keeps pointers to the variables in an environment that
// lives in the frame of the function that wrote it, and the box holds
// the environment's address: such a closure is a borrow, which the
// checker keeps from outliving the frame, so nothing is allocated and
// nothing is freed. A closure that captures Copy values it only reads
// holds their copies in the environment, and the environment lives in
// the box itself, so the closure is a value that goes anywhere,
// returned included, with nothing to drop. A named function used as a
// value gets an adapter that ignores the environment.

// minBoxWords is the least size of the box in words. The box grows to
// the largest closure of copies in the program, which sizeBoxes finds
// before any type is written, since the IR type of every function
// value names the count; a closure in a generic instance that needs
// more makes Emit write the module again with room for it.
// adapterPrefix begins the name of the adapter that makes a named
// function a function value, the function's symbol after it.
const (
	minBoxWords   = 4
	adapterPrefix = "sn_fnval_"
)

// sizeBoxes sets the box size from the closures the checker recorded:
// the words of the environment of each closure holding only copies.
// A closure capturing a function value depends on the size being
// found, so the pass repeats until it settles.
func (e *Emitter) sizeBoxes() {
	for grown := true; grown; {
		grown = false
		for _, caps := range e.info.Captures {
			var fields []types.Type
			inline := true
			for _, c := range caps {
				inline = inline && c.Copied
				fields = append(fields, c.Var.Type())
			}

			if n := int((e.structSize(fields) + 7) / 8); inline && n > e.boxWords {
				e.boxWords, grown = n, true
			}
		}
	}
}

// alignedCopy returns the address of a copy, in a slot of the body's
// own, of the value of IR type t a closure's box holds at the address
// at: a value aligned past a word, a vector of 128 bits or a struct of
// an Align attribute, is in the box at a word's alignment, since a
// function value is kept wherever words are, and the body reads it
// where it is aligned as its type says. A captured copy is never
// assigned to, a closure that assigns to a variable capturing it by
// borrow, so that the copy is all the body needs.
func (e *Emitter) alignedCopy(t, at string) string {
	slot := e.slot(t)
	if e.large(t) {
		e.inst(e.copyText(t, slot, e.alignOf(t), at, strconv.Itoa(wordAlign)))
		return slot
	}

	e.store(e.compute(t, "load ", t, ", ptr ", at, ", align ", strconv.Itoa(wordAlign)), slot)
	return slot
}

// funcLit writes a closure: the lifted function into the module, the
// environment's construction here, and returns the pair.
func (e *Emitter) funcLit(x *ast.FuncLit) value {
	sig := e.typeOf(x).(*types.Signature)
	params := e.info.Types[x].(*types.Signature).Params() // the declaration's own objects, which the body names
	pair := e.irType(sig, x.Pos())
	name := e.symbol + symbolPart + "func" + strconv.Itoa(e.nclosure+1) // under the symbol of the function that writes it, as the trace's name, main.func1, is under the function's
	captured := e.captures(x)
	inline := true // every capture a copy: the environment is the box
	parts := make([]string, len(captured))
	for i, cap := range captured {
		if cap.Copied {
			parts[i] = e.irType(e.sub(cap.Var.Type()), cap.Var.Pos())
		} else {
			parts[i] = "ptr"
			inline = false
		}
	}

	env := "{ " + strings.Join(parts, ", ") + " }"
	if inline {
		var fields []types.Type
		for _, cap := range captured {
			fields = append(fields, e.sub(cap.Var.Type()))
		}

		at := token.NoPos
		if len(captured) > 0 {
			at = captured[0].Var.Pos()
		}

		env = e.aggregate(fields, 0, at)                            // laid out at the captures' alignments, an aligned struct's among them
		e.boxNeed = max(e.boxNeed, int((e.structSize(fields)+7)/8)) // the copies as this instance has them, which the next pass makes room for
	}

	e.nclosure++
	e.bodyProofs = e.provenBy(captured)
	e.writeBody(name, e.within+".func"+strconv.Itoa(e.nclosure), sig, params, []string{"ptr %env"}, func() map[*types.Var]string {
		base := "%env"
		if !inline {
			base = e.load("ptr", "%env").s // the box's first word holds the environment's address
		}

		reach := make(map[*types.Var]string, len(captured))
		for i, cap := range captured {
			at := e.gep(env, base, i)
			if !cap.Copied {
				at = e.load("ptr", at).s // the variable's own place
			} else if t := e.sub(cap.Var.Type()); inline && e.align(t) > wordAlign {
				at = e.alignedCopy(e.irType(t, cap.Var.Pos()), at)
			}

			reach[cap.Var] = at
		}

		e.declareCaptures(captured, inline, x.Pos())
		return reach
	}, x.Body, x.Pos())

	out := e.insert(value{pair, "zeroinitializer"}, value{"ptr", "@" + name}, 0)
	if inline {
		slot := e.spill(out)
		box := e.gep(pair, slot, 1)
		for i, cap := range captured {
			t := e.sub(cap.Var.Type())
			copied := e.load(e.irType(t, cap.Var.Pos()), e.varSlot(cap.Var, x.Pos()))
			if e.align(t) > wordAlign { // the box is words, wherever the function value is kept: the copy is written as words are
				if e.inMemory(copied) {
					e.inst(e.copyText(copied.typ, e.gep(env, box, i), strconv.Itoa(wordAlign), copied.s, e.alignOf(copied.typ)))
				} else {
					e.inst("store ", copied.typ, " ", copied.s, ", ptr ", e.gep(env, box, i), ", align ", strconv.Itoa(wordAlign))
				}

				continue
			}

			e.store(copied, e.gep(env, box, i))
		}

		return e.load(pair, slot)
	}

	frame := e.slot(env) // the environment, in this function's frame
	for i, cap := range captured {
		at := e.varSlot(cap.Var, x.Pos())
		if cap.Copied {
			t := e.sub(cap.Var.Type())
			e.store(e.load(e.irType(t, cap.Var.Pos()), at), e.gep(env, frame, i))
		} else {
			e.store(value{"ptr", at}, e.gep(env, frame, i))
		}
	}

	addr := e.op("ptrtoint ptr "+frame+" to i64", "i64")
	if e.large(pair) { // a box of many words: the pair in a slot of its own, the frame's address its box's first word
		slot := e.slot(pair)
		e.store(out, slot)
		e.store(addr, e.elem("i64", e.gep(pair, slot, 1), "0"))
		return value{pair, slot}
	}

	return e.op("insertvalue "+out.typed()+", "+addr.typed()+", 1, 0", pair)
}

// captures lists the variables a closure refers to that are declared
// outside it, in order of declaration, as the checker recorded them,
// each saying whether the closure holds a copy. A variable an inner
// closure captures is captured by the outer one too.
func (e *Emitter) captures(x *ast.FuncLit) []types.Capture {
	caps := append([]types.Capture(nil), e.info.Captures[x]...)
	sort.Slice(caps, func(i, j int) bool { return caps[i].Var.Pos() < caps[j].Var.Pos() })
	return caps
}

// funcValue writes a named function as a function value: an adapter
// that drops the environment, written once, paired with no
// environment.
func (e *Emitter) funcValue(sig *types.Signature, symbol string, pos token.Pos) value {
	pair := e.irType(sig, pos)
	name := e.adapterName(symbol)
	if !e.state[name] {
		e.state[name] = true
		params := []string{"ptr %env"}
		args := make([]value, len(sig.Params()))
		for i, p := range sig.Params() {
			args[i] = value{e.irType(p.Type(), pos), "%a" + strconv.Itoa(i)}
			params = append(params, e.param(args[i]))
		}

		e.helperLinked(e.adapterLinkage(), name, e.resultType(sig.Results(), pos), params, func() {
			wants := make([]types.Type, len(sig.Params()))
			for i, p := range sig.Params() {
				wants[i] = p.Type()
			}

			r := e.callValues(symbol, sig, wants, args, pos)
			if sig.Results() == types.Unit {
				e.inst("ret void")
			} else {
				e.retValue(r)
			}

			e.fn.terminated = true
		})
	}

	return e.insert(value{pair, "zeroinitializer"}, value{"ptr", "@" + name}, 0)
}

// adapterLinkage is the linkage of the adapter funcValue writes: the
// module's own in an optimized build, and a helper's in a debug build.
// A function value passed to a generic function, an iterator's adapter
// or a sort's order, is called through its pair until the optimizer
// has written the instance into its caller and sees which function the
// pair names. With the adapter the module's own, the optimizer writes
// it in at that call before its loop passes run on the caller, and the
// loop is optimized with the function's body in it; with an adapter
// other modules may share, it writes it in after them, and the loop
// keeps the shape of a loop around a call. The cost is a copy of the
// adapter, one call, in each module that makes a value of the same
// function. A debug build optimizes nothing, and shares it.
func (e *Emitter) adapterLinkage() string {
	if e.cfg.Debug {
		return e.helperLinkage()
	}

	return localLinkage
}

// adapterName is the name of the adapter funcValue writes for the
// function symbol: one name in every module where the modules share
// the adapter, and in an optimized build, where each module has its
// own, a package's module writes the package's prefix after it. No two
// functions of a binary then have one name, the program's adapter and a
// package's of the same function among them: a name the binary holds
// twice has no place in the table a panic's trace is read from, and a
// trace would end at the adapter.
func (e *Emitter) adapterName(symbol string) string {
	name := adapterPrefix + symbol
	if e.part == packagePart && !e.cfg.Debug {
		return name + "$" + lower.StdPrefix(e.pkg)
	}

	return name
}

// callValue writes a call of a function value: its function with the
// address of its box first.
func (e *Emitter) callValue(x *ast.CallExpr, sig *types.Signature) value {
	f := e.spill(e.valueTo(x.Fun, sig))
	_, values := e.callOperands(nil, x.Args, x.Ellipsis.IsValid(), sig)
	return e.callPair(f, sig, values, "", x.Pos())
}

// callPair writes a call of the function value at the address f with
// the arguments' values: its function with the address of its box
// first, and attribute, an attribute of the call or nothing, after them.
func (e *Emitter) callPair(f string, sig *types.Signature, values []value, attribute string, pos token.Pos) value {
	pair := e.irType(sig, pos)
	fn := e.load("ptr", e.gep(pair, f, 0))
	parts := []string{"ptr " + e.gep(pair, f, 1)}
	for _, v := range values {
		parts = append(parts, e.operand(v))
	}

	return e.invoke(e.resultType(sig.Results(), pos), fn.s, parts, attribute)
}
