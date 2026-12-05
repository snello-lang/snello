// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
)

// The shapes of the lowered values. A
// borrow, an owned pointer and a channel handle are a ptr; a string and
// every slice are three words; an option of a pointer or of a borrow
// that is an address, every borrow but a ref of a string or a slice, is
// the pointer itself, null for None, and any other option is a flag and
// the value; a result and an enum are a tag and a payload of
// words large enough for their largest case, read and written through
// a pointer as the case's own struct; a function value is a function
// pointer and a box of words; a trait value is a table pointer and a
// data pointer. A declared struct or enum is a named type of the
// module, which the IR lets refer to itself through a ptr.

// irType writes the IR type of a Snello type. A kind the backend does
// not lower yet is reported and written as void so the output still
// reads.
func (e *Emitter) irType(t types.Type, pos token.Pos) string {
	switch t := e.sub(t).(type) {
	case *types.Basic:
		if s := basicType(t); s != "" {
			return s
		}
	case *types.Named:
		switch t.Underlying().(type) {
		case *types.Struct, *types.Enum:
			return e.defineNamed(t, pos)
		}

		return e.irType(t.Underlying(), pos)
	case *types.Ref:
		if view(t) {
			return e.irType(t.Elem(), pos)
		}

		return "ptr"
	case *types.Pointer, *types.Chan:
		return "ptr"
	case *types.Option:
		if nullable(t) {
			return "ptr"
		}

		return "{ i1, " + e.irType(t.Elem(), pos) + " }"
	case *types.Result:
		return "{ i1, [" + strconv.FormatInt(e.payloadWords(t.Val(), t.Err()), 10) + " x i64] }"
	case *types.Slice:
		return "%sn_slice"
	case *types.Array:
		if t.Len() == 0 {
			return "[0 x i8]" // holds no element, so its element's representation and alignment are nobody's: a marker field pads nothing
		}

		return "[" + strconv.FormatInt(t.Len(), 10) + " x " + e.irType(t.Elem(), pos) + "]"
	case *types.Map:
		return "%sn_map"
	case *types.Tuple:
		if t == types.Unit {
			return "{}"
		}

		parts := make([]string, t.Len())
		for i := range parts {
			parts[i] = e.irType(t.At(i), pos)
		}

		return "{ " + strings.Join(parts, ", ") + " }"
	case *types.Signature:
		return "{ ptr, [" + strconv.Itoa(e.boxWords) + " x i64] }"
	case *types.Trait:
		return "%sn_trait"
	case *types.TypeParam:
		if s := e.sub(t); s != t {
			return e.irType(s, pos)
		}
	}

	e.unsupported(pos, "values of type "+t.String())
	return "void"
}

// view reports whether a borrow is the three words of the string or
// slice it lends rather than the address of a place: a ref borrow of
// a string or a slice, which x[lo:hi] builds with no place behind it.
// A mut borrow is the address, since it is written through.
func view(t *types.Ref) bool {
	return !t.Mut() && viewed(t.Elem())
}

// argsTo returns the arguments that pass the values at addrs, the
// receiver's first, to the method name of n as methodNameOf names it.
// A method the program wrote takes them as a direct call passes them,
// a ref of a string or a slice as the view's words, loaded, and any
// other borrow as the address; a derived method is the backend's
// helper for the type, which takes every value at its address. The
// helpers that call a type's String, Error, Source, Eq, Hash, Cmp or
// Clone hold the values at addresses and pass them through here.
func (e *Emitter) argsTo(n *types.Named, name string, pos token.Pos, addrs ...string) string {
	fn := n.Method(name)
	sig := fn.Type().(*types.Signature)
	args := make([]string, len(addrs))
	for i, p := range addrs {
		want := sig.Recv().Type()
		if i > 0 {
			want = sig.Params()[i-1].Type()
		}

		args[i] = e.passAt(p, want, fn.Derived(), pos)
	}

	return strings.Join(args, ", ")
}

// passAt returns the argument that passes the value at address p to a
// parameter of type want: the view's words, loaded, for a ref of a
// string or a slice, unless helper says the callee is the backend's own
// helper, which takes the address; the address for any other borrow.
func (e *Emitter) passAt(p string, want types.Type, helper bool, pos token.Pos) string {
	if r, ok := want.(*types.Ref); ok && view(r) && !helper {
		return e.load(e.irType(r.Elem(), pos), p).typed()
	}

	return "ptr " + p
}

// viewed reports whether a ref borrow of a value of type t is a view:
// whether t is a string or a slice.
func viewed(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return isString(u)
	case *types.Slice:
		return true
	}

	return false
}

// nullable reports whether an option is the pointer itself: an
// option of an owned pointer or of a borrow that is the address of its
// place, which are never null, so null is free to mean None. A ref of a
// string or a slice is the view, three words with no address, and its
// option stays a pair. t is an instance's type with its arguments in
// place, as every caller has it: ref T is a view once T is a string.
func nullable(t *types.Option) bool {
	switch u := t.Elem().(type) {
	case *types.Pointer:
		return true
	case *types.Ref:
		return !view(u)
	}

	return false
}

// defineNamed writes the named type of a declared struct or enum once
// and returns its name. A struct is its fields in order, with a flag
// after them when the type has a Drop method, saying the value is
// live; an enum is a tag and its payload words.
func (e *Emitter) defineNamed(t *types.Named, pos token.Pos) string {
	name := "%" + lower.NamedName(t)
	if e.state[name] {
		return name
	}

	e.state[name] = true
	var body string
	switch u := t.Underlying().(type) {
	case *types.Struct:
		parts := make([]string, 0, u.NumFields()+1)
		for i := 0; i < u.NumFields(); i++ {
			parts = append(parts, e.irType(u.Field(i).Type(), pos))
		}

		if hasDrop(t) {
			parts = append(parts, "i1")
		}

		body = "{ " + strings.Join(parts, ", ") + " }"
	case *types.Enum:
		var fields [][]types.Type
		for i := 0; i < u.NumVariants(); i++ {
			var ts []types.Type
			for _, f := range u.Variant(i).Fields() {
				ts = append(ts, f.Type())
			}

			fields = append(fields, ts)
		}

		body = "{ i32, [" + strconv.FormatInt(e.enumWords(fields), 10) + " x i64] }"
		if hasDrop(t) {
			body = "{ i32, [" + strconv.FormatInt(e.enumWords(fields), 10) + " x i64], i1 }"
		}
	}

	put(&e.types, name, " = type ", body, "\n")
	e.namedAligns[name] = e.irAlign(body)
	return name
}

// variantType writes the struct type of a variant's fields, read and
// written at the payload's address.
func (e *Emitter) variantType(fields []*types.Var, pos token.Pos) string {
	parts := make([]string, len(fields))
	for i, f := range fields {
		parts[i] = e.irType(f.Type(), pos)
	}

	return "{ " + strings.Join(parts, ", ") + " }"
}

// payloadWords is the number of words a result's payload needs for
// its value or its error.
func (e *Emitter) payloadWords(ts ...types.Type) int64 {
	var n int64
	for _, t := range ts {
		n = max(n, (e.size(t)+7)/8)
	}

	return n
}

// enumWords is the number of words an enum's payload needs for the
// fields of its largest variant.
func (e *Emitter) enumWords(variants [][]types.Type) int64 {
	var n int64
	for _, fields := range variants {
		n = max(n, (e.structSize(fields)+7)/8)
	}

	return n
}

// size is the number of bytes a value of t takes in memory, under
// the natural alignment the IR's data layout gives every type.
func (e *Emitter) size(t types.Type) int64 {
	switch t := t.(type) {
	case *types.Basic:
		switch t.Kind() {
		case types.String:
			return 24
		case types.Bool, types.Int8, types.Uint8, types.Local:
			return 1
		case types.Int16, types.Uint16:
			return 2
		case types.Int32, types.Uint32, types.Float32:
			return 4
		}

		return 8
	case *types.Named:
		switch u := t.Underlying().(type) {
		case *types.Struct:
			var fields []types.Type
			for i := 0; i < u.NumFields(); i++ {
				fields = append(fields, u.Field(i).Type())
			}

			if hasDrop(t) {
				fields = append(fields, types.Typ[types.Bool])
			}

			return e.structSize(fields)
		case *types.Enum:
			var variants [][]types.Type
			for i := 0; i < u.NumVariants(); i++ {
				var ts []types.Type
				for _, f := range u.Variant(i).Fields() {
					ts = append(ts, f.Type())
				}

				variants = append(variants, ts)
			}

			n := 8 + 8*e.enumWords(variants)
			if hasDrop(t) {
				n += 8
			}

			return n
		}

		return e.size(t.Underlying())
	case *types.Ref:
		if view(t) {
			return e.size(t.Elem())
		}

		return 8
	case *types.Pointer, *types.Chan:
		return 8
	case *types.Option:
		if nullable(t) {
			return 8
		}

		return e.structSize([]types.Type{types.Typ[types.Bool], t.Elem()})
	case *types.Result:
		return 8 + 8*e.payloadWords(t.Val(), t.Err())
	case *types.Slice:
		return 24
	case *types.Array:
		return t.Len() * e.size(t.Elem())
	case *types.Map:
		return 64
	case *types.Tuple:
		var parts []types.Type
		for i := 0; i < t.Len(); i++ {
			parts = append(parts, t.At(i))
		}

		return e.structSize(parts)
	case *types.Signature:
		return 8 + 8*int64(e.boxWords)
	case *types.Trait:
		return 16
	case *types.TypeParam:
		if s := e.sub(t); s != t {
			return e.size(s)
		}
	}

	return 8
}

// align is the alignment of a value of t: that of its widest part.
func (e *Emitter) align(t types.Type) int64 {
	switch t := t.(type) {
	case *types.Basic:
		return min(e.size(t), 8)
	case *types.Named:
		switch u := t.Underlying().(type) {
		case *types.Struct:
			var a int64 = 1
			for i := 0; i < u.NumFields(); i++ {
				a = max(a, e.align(u.Field(i).Type()))
			}

			return a
		case *types.Enum:
			return 8
		}

		return e.align(t.Underlying())
	case *types.Option:
		if nullable(t) {
			return 8
		}

		return e.align(t.Elem())
	case *types.Array:
		if t.Len() == 0 {
			return 1 // lowered as [0 x i8]
		}

		return e.align(t.Elem())
	case *types.Tuple:
		var a int64 = 1
		for i := 0; i < t.Len(); i++ {
			a = max(a, e.align(t.At(i)))
		}

		return a
	case *types.TypeParam:
		if s := e.sub(t); s != t {
			return e.align(s)
		}
	}

	return 8
}

// structSize lays out fields as the IR does, each at its alignment,
// and rounds the whole to the largest alignment.
func (e *Emitter) structSize(fields []types.Type) int64 {
	var n, a int64 = 0, 1
	for _, f := range fields {
		fa := e.align(f)
		a = max(a, fa)
		n = (n + fa - 1) / fa * fa
		n += e.size(f)
	}

	return (n + a - 1) / a * a
}

// basicType writes the IR type of a basic kind, or nothing for a kind
// the backend does not lower yet. An error is its message for now;
// a bool is i1, which the IR widens in memory.
func basicType(t *types.Basic) string {
	switch t.Kind() {
	case types.Bool:
		return "i1"
	case types.String:
		return "%sn_string"
	case types.Int8, types.Uint8, types.Local:
		return "i8"
	case types.Int16, types.Uint16:
		return "i16"
	case types.Int32, types.Uint32:
		return "i32"
	case types.Int64, types.Uint64, types.Int, types.Uint:
		return "i64"
	case types.Float32:
		return "float"
	case types.Float64:
		return "double"
	}

	return ""
}

// basic returns the basic type under t, or nil.
func basic(t types.Type) *types.Basic {
	b, _ := t.Underlying().(*types.Basic)
	return b
}

// isFloat reports whether t is a floating-point number.
func isFloat(t types.Type) bool {
	b := basic(t)
	return b != nil && b.Info()&types.IsFloat != 0
}

// isUnsigned reports whether t is an unsigned integer.
func isUnsigned(t types.Type) bool {
	b := basic(t)
	return b != nil && b.Info()&types.IsUnsigned != 0
}

// isInteger reports whether t is an integer of either sign.
func isInteger(t types.Type) bool {
	b := basic(t)
	return b != nil && b.Info()&types.IsInteger != 0
}

// isBool reports whether t is bool.
func isBool(t types.Type) bool {
	b := basic(t)
	return b != nil && b.Kind() == types.Bool
}

// isString reports whether t is a string.
func isString(t types.Type) bool {
	b := basic(t)
	return b != nil && b.Kind() == types.String
}

// isNever reports whether t is the type of a branch that leaves.
func isNever(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && b.Kind() == types.Never
}

// bits is the width of a number type.
func bits(t types.Type) int {
	switch basic(t).Kind() {
	case types.Int8, types.Uint8:
		return 8
	case types.Int16, types.Uint16:
		return 16
	case types.Int32, types.Uint32, types.Float32:
		return 32
	}

	return 64
}

// irAlign is the alignment, in bytes, a load or a store of the IR type
// t may claim, the natural alignment the module's data layout gives it
// on every target: a scalar's size, an array's its element's, a
// struct's its largest member's, and a named type's that of the body
// it was defined with. A claim above the true alignment would let the
// optimizer take an index into a table of bytes for a multiple of
// eight, and a struct of three bytes is laid out three bytes apart.
func (e *Emitter) irAlign(t string) int64 {
	switch {
	case t == "i1" || t == "i8":
		return 1
	case t == "i16":
		return 2
	case t == "i32" || t == "float":
		return 4
	case t == "i64" || t == "double" || t == "ptr":
		return wordAlign
	case strings.HasPrefix(t, "["): // [N x T]: the element's
		return e.irAlign(t[strings.Index(t, " x ")+3 : len(t)-1])
	case strings.HasPrefix(t, "{"): // { A, B }: the largest member's
		var a int64 = 1
		for _, member := range irMembers(t) {
			a = max(a, e.irAlign(member))
		}

		return a
	case strings.HasPrefix(t, "%"):
		if a, ok := e.namedAligns[t]; ok {
			return a
		}
	}

	return wordAlign // a type of the runtime's header, each of words
}

// alignOf is irAlign as the text a load or a store writes after align.
func (e *Emitter) alignOf(t string) string {
	return strconv.FormatInt(e.irAlign(t), 10)
}

// irMembers splits a literal struct type, { A, B }, into its members,
// at the commas outside any nested struct or array.
func irMembers(t string) []string {
	body := strings.TrimSpace(t[1 : len(t)-1])
	if body == "" {
		return nil
	}

	var members []string
	depth := 0
	start := 0
	for i := 0; i < len(body); i++ {
		switch body[i] {
		case '{', '[':
			depth++
		case '}', ']':
			depth--
		case ',':
			if depth == 0 {
				members = append(members, strings.TrimSpace(body[start:i]))
				start = i + 1
			}
		}
	}

	return append(members, strings.TrimSpace(body[start:]))
}

// zero writes the zero constant of an IR type: what a place holds
// once its value moved away, and what var x T starts as.
func zero(t string) string {
	switch {
	case t == "i1":
		return "false"
	case t == "float" || t == "double":
		return "0x0000000000000000"
	case t == "ptr":
		return "null"
	case strings.HasPrefix(t, "i"):
		return "0"
	}

	return "zeroinitializer"
}
