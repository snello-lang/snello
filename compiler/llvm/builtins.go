// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"strconv"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
)

// The predeclared functions, len, cap, make, take, panic, min, max,
// close and print, and the element access they sit beside: indexing
// with its check, slicing, and the conversions between a string and
// its bytes.

// index writes x[i] on a slice, a string or an array, with the index
// checked, or on a map, and returns the element's address; write says
// whether the element is about to be assigned, and then its collection
// is a place being changed too, m[k][i] = v making the entry m[k] when
// k is new. x is reached after its operands when one of them may change
// what it reaches (operandsFirst).
func (e *Emitter) index(x *ast.IndexExpr, write bool) string {
	defer e.forget(e.operandsFirst(x))
	scrutinee := e.scrutinee
	if write {
		scrutinee = e.changed
	}

	p, t := scrutinee(x.X)
	if m, ok := t.Underlying().(*types.Map); ok {
		return e.mapIndex(x, p, m, write)
	}

	i := e.offset(x.Index)
	switch u := t.Underlying().(type) {
	case *types.Slice:
		base := e.load("ptr", e.gep("%sn_slice", p, 0))
		n := e.load("i64", e.gep("%sn_slice", p, 1))
		return e.elem(e.irType(u.Elem(), x.Pos()), base.s, e.checkIndex(i, n).s)
	case *types.Basic:
		if isString(u) {
			base := e.load("ptr", e.gep("%sn_string", p, 0))
			n := e.load("i64", e.gep("%sn_string", p, 1))
			return e.elem("i8", base.s, e.checkIndex(i, n).s)
		}
	case *types.Array:
		return e.elem(e.irType(u.Elem(), x.Pos()), p, e.checkIndex(i, value{"i64", strconv.FormatInt(u.Len(), 10)}).s)
	}

	e.unsupported(x.Pos(), "indexing a value of type "+t.String())
	return "null"
}

// offset writes an index or a bound of a slice expression as the 64
// bits a length is: an index of a narrower type is widened, by its
// sign, so that a u8 of 200 is 200 and an i8 of -1 is past any length.
func (e *Emitter) offset(x ast.Expr) value {
	v := e.valueTo(x, types.Typ[types.Int])
	if v.typ == "i64" {
		return v
	}

	widen := "sext "
	if isUnsigned(lower.ValueType(e.typeOf(x))) {
		widen = "zext "
	}

	return e.op(widen+v.typed()+" to i64", "i64")
}

// checkIndex writes the check of an index against a length, as
// sn_index does: an index at or past the length, or negative, which is
// past any length as an unsigned number, ends the program.
func (e *Emitter) checkIndex(i, n value) value {
	e.declare("sn_bounds", "declare void @sn_bounds(i64, i64)")
	ok, bad := e.block("index"), e.block("index.bad")
	inRange := e.op("icmp ult "+i.typed()+", "+n.s, "i1")
	e.branch(inRange.s, ok, bad)
	e.label(bad)
	e.inst("call void @sn_bounds(" + i.typed() + ", " + n.typed() + ")")
	e.inst("unreachable")
	e.fn.terminated = true
	e.label(ok)
	return i
}

// sliceExpr writes x[lo:hi], a view of part of a slice or string. The
// length and the base are read after both bounds, since a bound may
// call a function that changes x through a mut borrow: the check and the
// view are of the value as it is when the bounds are known. x itself is
// reached after the bounds and its own operands when one of them may
// change what it reaches (operandsFirst).
func (e *Emitter) sliceExpr(x *ast.SliceExpr) value {
	defer e.forget(e.operandsFirst(x.X, x.Low, x.High))
	p, t := e.scrutinee(x.X)
	lo := value{"i64", "0"}
	if x.Low != nil {
		lo = e.offset(x.Low)
	}

	var hi value
	if x.High != nil {
		hi = e.offset(x.High)
	}

	if at, ok := t.Underlying().(*types.Array); ok { // a view of the array's elements where it lies, checked against its constant length in every build
		n := value{"i64", strconv.FormatInt(at.Len(), 10)}
		if x.High == nil {
			hi = n
		}

		e.checkSlice(lo, hi, n, x.High != nil)
		start := e.elem(e.irType(at.Elem(), x.Pos()), p, lo.s)
		view := e.insert(value{"%sn_slice", "undef"}, value{"ptr", start}, 0)
		view = e.insert(view, e.op("sub i64 "+hi.s+", "+lo.s, "i64"), 1)
		return e.insert(view, value{"i64", snView}, 2)
	}

	n := e.load("i64", e.gep("%sn_slice", p, 1)) // a string's length is at the same place
	if x.High == nil {
		hi = n
	}

	st, isSlice := t.Underlying().(*types.Slice)
	if !isString(t) && !isSlice {
		e.unsupported(x.Pos(), "slicing a value of type "+t.String())
		return unit
	}

	switch {
	case e.cfg.Debug && isSlice:
		e.checkLiveSlice(p, lo, hi, n, st.Elem())
	case e.cfg.Debug: // the runtime's checks of a value released, which look for a string's block
		return e.rt("sn_substr", "%sn_string", e.load("%sn_string", p), lo, hi)
	default:
		e.checkSlice(lo, hi, n, x.High != nil)
	}

	base := e.load("ptr", e.gep("%sn_slice", p, 0))
	if isSlice { // a view: it owns nothing, and its capacity says so
		start := e.elem(e.irType(st.Elem(), x.Pos()), base.s, lo.s)
		view := e.insert(value{"%sn_slice", "undef"}, value{"ptr", start}, 0)
		view = e.insert(view, e.op("sub i64 "+hi.s+", "+lo.s, "i64"), 1)
		return e.insert(view, value{"i64", snView}, 2)
	}

	start := e.elem("i8", base.s, lo.s)
	text := e.insert(value{"%sn_string", "undef"}, value{"ptr", start}, 0)
	text = e.insert(text, e.op("sub i64 "+hi.s+", "+lo.s, "i64"), 1)
	return e.insert(text, value{"i64", "0"}, 2) // a capacity of 0: a view, owning nothing
}

// checkSlice writes the check of x[lo:hi] against the length n, as the
// runtime's sn_slice_sub makes it: a lo past hi, or a hi past n, ends the
// program, and so does a negative one, past any length as an unsigned
// number. A hi not written is n itself, and is not tested against it.
func (e *Emitter) checkSlice(lo, hi, n value, written bool) {
	e.declare("sn_slice_bounds", "declare void @sn_slice_bounds(i64, i64, i64)")
	bad := e.op("icmp ugt i64 "+lo.s+", "+hi.s, "i1")
	if written {
		past := e.op("icmp ugt i64 "+hi.s+", "+n.s, "i1")
		bad = e.op("or i1 "+bad.s+", "+past.s, "i1")
	}

	ok, fail := e.block("slice"), e.block("slice.bad")
	e.branch(bad.s, fail, ok)
	e.label(fail)
	e.inst("call void @sn_slice_bounds(i64 " + lo.s + ", i64 " + hi.s + ", i64 " + n.s + ")")
	e.inst("unreachable")
	e.fn.terminated = true
	e.label(ok)
}

// checkLiveSlice writes a debug build's check of p[lo:hi], p a slice of
// n elements of type elem: checkSlice's, and that p was not released,
// whose words are the poison byte, a negative length. They are tested in
// place, so that a loop of the library's that slices at each step is no
// slower for a call; what fails one is sent to the runtime's
// sn_slice_sub, which makes them again and stops the program with the
// message of the one that fails.
func (e *Emitter) checkLiveSlice(p string, lo, hi, n value, elem types.Type) {
	bad := e.op("icmp ugt i64 "+lo.s+", "+hi.s, "i1")
	for _, test := range []string{"icmp ugt i64 " + hi.s + ", " + n.s, "icmp slt i64 " + n.s + ", 0"} {
		bad = e.op("or i1 "+bad.s+", "+e.op(test, "i1").s, "i1")
	}

	ok, fail := e.block("slice"), e.block("slice.bad")
	e.branch(bad.s, fail, ok)
	e.label(fail)
	e.rtCold("sn_slice_sub", "void", value{"ptr", p}, lo, hi, value{"ptr", e.slot("%sn_slice")}, e.sizeOf(elem))
	e.inst("unreachable")
	e.fn.terminated = true
	e.label(ok)
}

// stringToBytes writes []byte(s): a copy of the bytes the string
// holds, as the runtime's inline conversion makes one; no bytes are an
// empty slice, not a view of static data.
func (e *Emitter) stringToBytes(s value) value {
	out := e.slot("%sn_slice")
	e.store(value{"%sn_slice", "zeroinitializer"}, out)
	n := e.extract(s, 1, "i64")
	empty := e.op("icmp eq "+n.typed()+", 0", "i1")
	copy, done := e.block("copy"), e.block("done")
	e.branch(empty.s, done, copy)
	e.label(copy)
	e.store(e.rt("sn_string_clone", "%sn_string", s), out) // the same three words, read back as a slice
	e.jump(done)
	e.label(done)
	return e.load("%sn_slice", out)
}

// bytesToString writes string(b): a copy of the bytes as an owned
// string.
func (e *Emitter) bytesToString(b value) value {
	view := e.insert(value{"%sn_string", "zeroinitializer"}, e.extract(b, 0, "ptr"), 0)
	view = e.insert(view, e.extract(b, 1, "i64"), 1)
	return e.rt("sn_string_clone", "%sn_string", view)
}

// builtinCall writes a call of a predeclared function.
func (e *Emitter) builtinCall(x *ast.CallExpr, b *types.Builtin) value {
	switch b.ID() {
	case types.BuiltinLen, types.BuiltinCap:
		return e.lenCall(x, b)
	case types.BuiltinMake:
		return e.makeCall(x)
	case types.BuiltinTake:
		target := x.Args[0].(*ast.UnaryExpr).X
		p := e.placeTo(e.lvalue(target), e.typeOf(target), e.typeOf(x)) // the place of the value taken, an owned pointer as any other
		t := e.typeOf(x)
		v := e.load(e.irType(t, x.Pos()), p)
		e.zero(p, t, x.Pos())
		return v
	case types.BuiltinAttr: // a constant in the copy and instance being written
		t := e.typeOf(x)
		a, ok := lower.AttrOf(e.info, x, e.subst, e.partCopy)
		switch {
		case !ok:
			return e.variantValue(t, types.NoneVariant, nil, x.Pos())
		case a.Value == nil: // a struct with no fields, written by its name: its one value
			ir := e.irType(a.Type, x.Pos())
			return e.variantValue(t, types.SomeVariant, []value{{ir, zero(ir)}}, x.Pos())
		}

		return e.variantValue(t, types.SomeVariant, []value{e.valueTo(lower.Folded(e.info, a.Value), a.Type)}, x.Pos())
	case types.BuiltinReplace: // the place's address first, since v may be a call that runs before the place is read
		target := x.Args[0].(*ast.UnaryExpr).X
		p := e.placeTo(e.lvalue(target), e.typeOf(target), e.typeOf(x)) // the place of the value taken, an owned pointer as any other
		t := e.typeOf(x)
		v := e.operands(x.Args[1:], []types.Type{t})[0]
		old := e.load(e.irType(t, x.Pos()), p)
		e.store(v, p)
		return old
	case types.BuiltinRefuse: // a refuse the compiler let pass is on a path no instance takes, and panics as one would. The text as it is, lent or owned: the runtime clones what it keeps, and a clone here was never freed, which a panic caught under a mark turned into a leak
		v := e.operands(x.Args, nil)[0]
		msg := e.textOf(v, e.typeOf(x.Args[0]), x.Pos()).v
		if msg.typ == "" {
			msg = e.constString("")
		}

		e.panic(msg)
		return unit
	case types.BuiltinMin, types.BuiltinMax:
		return e.minCall(x, b)
	case types.BuiltinPrint:
		parts := e.operands(x.Args, nil)
		for i, a := range x.Args {
			s := e.textOf(parts[i], e.typeOf(a), a.Pos())
			if s.owned {
				e.callWords("sn_eprint_owned", s.v)
			} else {
				e.callWords("sn_eprint_string", s.v)
			}
		}

		return unit
	}

	e.unsupported(x.Pos(), b.Name()+" on this type")
	return unit
}

// minCall writes min(a, b, ...) and max(a, b, ...) as selects over the
// arguments.
func (e *Emitter) minCall(x *ast.CallExpr, b *types.Builtin) value {
	t := lower.ValueType(e.typeOf(x))
	parts := e.operands(x.Args, nil)
	for i, a := range x.Args {
		parts[i] = e.derefTo(parts[i], e.typeOf(a), t) // read through a borrow of a number
	}

	if isFloat(t) { // NaN wins, and -0 is below +0, as Go's specification has min and max on floats
		fn := "sn_f64_" + b.Name()
		out := parts[0]
		for _, p := range parts[1:] {
			a, q := out, p
			if out.typ == "float" {
				a, q = e.op("fpext "+a.typed()+" to double", "double"), e.op("fpext "+q.typed()+" to double", "double")
			}

			r := e.rt(fn, "double", a, q)
			if out.typ == "float" {
				r = e.op("fptrunc "+r.typed()+" to float", "float")
			}

			out = r
		}

		return out
	}

	op := token.LSS
	if b.ID() == types.BuiltinMax {
		op = token.GTR
	}

	name, _ := compare(op, isFloat(t), isUnsigned(t))
	cmp := "icmp"
	if isFloat(t) {
		cmp = "fcmp"
	}

	out := parts[0]
	for _, p := range parts[1:] {
		better := e.op(cmp+" "+name+" "+p.typed()+", "+out.s, "i1")
		out = e.op("select i1 "+better.s+", "+p.typed()+", "+out.typed(), out.typ)
	}

	return out
}

// lenCall writes len(x) and cap(x) on a slice, a string, an array, a
// map or a channel.
func (e *Emitter) lenCall(x *ast.CallExpr, b *types.Builtin) value {
	p, t := e.scrutinee(x.Args[0])
	switch u := t.Underlying().(type) {
	case *types.Map:
		if b.ID() == types.BuiltinLen {
			return e.load("i64", e.gep("%sn_map", p, 5)) // count: the live entries
		}
	case *types.Slice:
		if b.ID() == types.BuiltinLen {
			return e.load("i64", e.gep("%sn_slice", p, 1))
		}

		return e.rt("sn_slice_cap", "i64", value{"ptr", p}) // a sub-slice's room is its length
	case *types.Basic:
		if isString(u) && b.ID() == types.BuiltinLen {
			return e.load("i64", e.gep("%sn_string", p, 1))
		}
	case *types.Array:
		return value{"i64", strconv.FormatInt(u.Len(), 10)} // len and cap alike
	case *types.Chan:
		return e.rt("sn_chan_"+b.Name(), "i64", e.load("ptr", p))
	}

	e.unsupported(x.Pos(), b.Name()+" on "+t.String())
	return value{"i64", "0"}
}

// makeCall writes make([]T, n), make([]T, n, cap), make(map[K]V),
// make(chan T, n) and make([N]T, v).
func (e *Emitter) makeCall(x *ast.CallExpr) value {
	t := e.typeOf(x)
	switch u := t.Underlying().(type) {
	case *types.Array: // make([N]T, v): v stored in each slot by a loop, which the optimizer makes a fill
		v := e.operands(x.Args[1:], []types.Type{u.Elem()})[0]
		ir := e.irType(u, x.Pos())
		out, at := e.slot(ir), e.slot("i64")
		e.store(value{"i64", "0"}, at)
		cond, body, done := e.block("fill.cond"), e.block("fill"), e.block("fill.done")
		e.jump(cond)
		e.label(cond)
		i := e.load("i64", at)
		e.branch(e.op("icmp slt i64 "+i.s+", "+strconv.FormatInt(u.Len(), 10), "i1").s, body, done)
		e.label(body)
		e.store(v, e.elem(e.irType(u.Elem(), x.Pos()), out, i.s))
		e.store(e.op("add i64 "+i.s+", 1", "i64"), at)
		e.jump(cond)
		e.label(done)
		return e.load(ir, out)
	case *types.Map:
		if len(x.Args) == 1 {
			return value{"%sn_map", "zeroinitializer"}
		}

		out := e.slot("%sn_map") // room for the size hint's entries, as Go makes it
		e.store(value{"%sn_map", "zeroinitializer"}, out)
		e.rt("sn_map_reserve", "void", value{"ptr", out}, value{"ptr", e.mapType(u, x.Pos())}, e.valueTo(x.Args[1], types.Typ[types.Int]))
		return e.load("%sn_map", out)
	case *types.Chan:
		n := value{"i64", "0"}
		if len(x.Args) > 1 {
			n = e.valueTo(x.Args[1], types.Typ[types.Int])
		}

		return e.rt("sn_chan_make", "ptr", e.sizeOf(u.Elem()), value{"i64", strconv.FormatInt(e.align(u.Elem()), 10)}, n, value{"ptr", e.constBytes(e.madeAt(x.Pos()))})
	case *types.Slice:
		wants := []types.Type{types.Typ[types.Int], types.Typ[types.Int]}[:len(x.Args)-1]
		sizes := e.operands(x.Args[1:], wants)
		n, c := value{"i64", "0"}, value{"i64", "0"}
		if len(sizes) > 0 {
			n, c = sizes[0], sizes[0]
		}

		if len(sizes) > 1 {
			c = sizes[1]
		}

		out := e.slot("%sn_slice")
		e.sliceMake(out, n, c, u.Elem())
		return e.load("%sn_slice", out)
	}

	e.unsupported(x.Pos(), "make of "+t.String())
	return unit
}
