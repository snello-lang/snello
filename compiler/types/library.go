// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import "github.com/snello-lang/snello/compiler/token"

// The methods the language predeclares on slices, maps, strings,
// options and results, each a mapping onto a runtime function of the
// same meaning. The library's packages are written in Snello under
// std/ and loaded through the Config's Importer.

// BuiltinMethod is builtinMethod for the test that keeps the library's
// documentation of the predeclared methods, std/builtin, in step with
// this table.
func BuiltinMethod(recv Type, name string) *Signature { return builtinMethod(recv, name) }

// builtinMethod returns the signature of a predeclared method on a
// slice, map, channel, string, option or result, or nil. The receiver is the
// value the method is called on, its borrows already stripped.
func builtinMethod(recv Type, name string) *Signature {
	switch t := recv.Underlying().(type) {
	case *Slice:
		return sliceMethod(t, name)
	case *Map:
		return mapMethod(t, name)
	case *Chan:
		return chanMethod(t, name)
	case *Basic:
		if sig := standardMethod(recv, t, name); sig != nil {
			return sig
		}

		if t.kind == String {
			return stringMethod(name)
		}

		if t.info&IsInteger != 0 {
			if sig := integerMethod(recv, t, name); sig != nil {
				return sig
			}
		}

		if t.kind == Uint8 {
			return byteMethod(name)
		}
	case *Option:
		return optionMethod(recv, t.elem, name)
	case *Result:
		return resultMethod(recv, t.val, name)
	}

	return nil
}

// standardMethod returns the method of a standard trait a number, a
// string or a bool has, with the receiver's type for Self, which may be
// a type declared over the basic one: Eq and Cmp take the other operand
// as a declared type would, by ref for a string and by value for the
// Copy types; Hash gives a u64, and a float has none, not being Hash;
// Clone gives the type itself. Nil for any other name, or a trait the
// type lacks.
func standardMethod(recv Type, t *Basic, name string) *Signature {
	number, text := t.info&IsNumeric != 0, t.kind == String
	if !number && !text && t.kind != Bool {
		return nil
	}

	other := recv
	if text {
		other = ref(recv)
	}

	switch name {
	case "Eq":
		return reads([]*Var{param("o", other)}, Typ[Bool])
	case "Cmp":
		if !number && !text {
			return nil
		}

		return reads([]*Var{param("o", other)}, Ordering)
	case "Hash":
		if t.info&IsFloat != 0 {
			return nil // a NaN equals nothing: no float is a key
		}

		return reads(nil, Typ[Uint64])
	case "Clone":
		return reads(nil, recv)
	}

	return nil
}

// Each predeclared method says what it does to its receiver, as a
// declared method's receiver does: reads lends it, changes borrows it
// mut, and takes consumes it, as Expect does the option it opens.
func sliceMethod(t *Slice, name string) *Signature {
	elem := t.elem
	switch name {
	case "Push":
		return changes([]*Var{keeps("v", elem)}, Unit)
	case "Pop":
		return changes(nil, NewOption(elem))
	case "Insert":
		return changes([]*Var{param("i", Typ[Int]), keeps("v", elem)}, Unit)
	case "Remove":
		return changes([]*Var{param("i", Typ[Int])}, elem)
	case "RemoveValue":
		return changes([]*Var{param("v", ref(elem))}, Typ[Bool])
	case "Contains":
		return reads([]*Var{param("v", ref(elem))}, Typ[Bool])
	case "Swap":
		return changes([]*Var{param("i", Typ[Int]), param("j", Typ[Int])}, Unit)
	case "Clear", "Reverse", "Sort":
		return changes(nil, Unit)
	case "SortBy":
		less := NewSignature(nil, []*Var{param("a", ref(elem)), param("b", ref(elem))}, Typ[Bool])
		return changes([]*Var{param("less", less)}, Unit)
	case "Clone":
		return reads(nil, t)
	case "Extend":
		return changes([]*Var{param("ys", ref(t))}, Unit)
	case "Index":
		return reads([]*Var{param("v", ref(elem))}, NewOption(Typ[Int]))
	case "First", "Last":
		return reads(nil, NewOption(ref(elem)))
	case "Truncate":
		return changes([]*Var{param("n", Typ[Int])}, Unit)
	case "Copy":
		return changes([]*Var{param("src", ref(t))}, Typ[Int])
	case "CopyWithin":
		return changes([]*Var{param("lo", Typ[Int]), param("hi", Typ[Int])}, Unit)
	case "Grow":
		return changes([]*Var{param("n", Typ[Int])}, Unit)
	}

	if b, ok := elem.(*Basic); ok && b.kind == Uint8 { // a []byte itself, not a slice of a type declared over one, whose Eq may be its own
		return byteSliceMethod(t, name)
	}

	return nil
}

// byteSliceMethod: what a []byte has beside every slice's methods, the
// comparison, and the searches, splits, trims, cuts and case a string
// has for text, each by the string's algorithm over the bytes; Index
// and Contains stay the slice's, of one byte, Find and FindLast find a
// run, and IndexByte and LastIndexByte have no twin, since Index is the
// one and FindLast of one byte the other.
func byteSliceMethod(t *Slice, name string) *Signature {
	switch name {
	case "Equal":
		return reads([]*Var{param("o", ref(t))}, Typ[Bool])
	case "Find", "FindLast":
		return reads([]*Var{param("t", ref(t))}, NewOption(Typ[Int]))
	case "Count":
		return reads([]*Var{param("t", ref(t))}, Typ[Int])
	case "HasPrefix", "HasSuffix":
		return reads([]*Var{param("t", ref(t))}, Typ[Bool])
	case "Trim", "TrimSpace":
		return reads(nil, ref(t))
	case "TrimPrefix", "TrimSuffix":
		return reads([]*Var{param("p", ref(t))}, ref(t))
	case "ToUpper", "ToLower":
		return reads(nil, t)
	case "Fields", "Lines":
		return reads(nil, NewSlice(ref(t)))
	case "Split":
		return reads([]*Var{param("sep", ref(t))}, NewSlice(ref(t)))
	case "SplitN":
		return reads([]*Var{param("sep", ref(t)), param("n", Typ[Int])}, NewSlice(ref(t)))
	case "SplitOnce":
		return reads([]*Var{param("sep", ref(t))}, NewOption(NewTuple(ref(t), ref(t))))
	case "SplitAfter":
		return reads([]*Var{param("sep", ref(t))}, NewSlice(ref(t)))
	case "SplitAfterN":
		return reads([]*Var{param("sep", ref(t)), param("n", Typ[Int])}, NewSlice(ref(t)))
	case "ContainsAny":
		return reads([]*Var{param("chars", ref(t))}, Typ[Bool])
	case "IndexAny", "LastIndexAny":
		return reads([]*Var{param("chars", ref(t))}, NewOption(Typ[Int]))
	case "TrimLeft", "TrimRight", "TrimAny":
		return reads([]*Var{param("cutset", ref(t))}, ref(t))
	case "CutPrefix", "CutSuffix":
		return reads([]*Var{param("p", ref(t))}, NewOption(ref(t)))
	case "Text":
		return reads(nil, ref(Typ[String]))
	}

	return nil
}

// arrayAdvice says what to write in place of make for the array a, whose
// element is not Copy: its literal, which keeps the type, when the length
// is a number; and when the length is a parameter, which a literal cannot
// list, an array of options, which is another type.
func arrayAdvice(a *Array) string {
	if a.lenParam != nil {
		return "make it an array of options, with ?{} after the type, whose slots start as None"
	}

	return "write the array's literal, with a value for each slot"
}

// elementAdvice says what to do about the slice method called method,
// which needs the trait tr of the element type elem, which has none: a
// type the package declares lists the trait, and a type parameter is
// bounded by it. Bytes are copied only of
// what is Copy, so elements that can be cloned are: each into its place
// for Copy, and for CopyWithin through another slice, since the places
// read and written may overlap.
func (c *Checker) elementAdvice(method string, elem Type, tr *Trait) string {
	switch {
	case tr == CopyTrait && !offersClone(elem):
		return "use it on a slice whose elements are Copy"
	case tr == CopyTrait && method == "CopyWithin":
		return "clone the elements to move into another slice, and assign them from it"
	case tr == CopyTrait:
		return "assign a clone of each element to its place in a loop"
	}

	if give := givenBy(elem, tr, c.pkg); give != "" {
		return give
	}

	return "use it on a slice whose elements are " + tr.obj.name
}

// givenBy says how a declaration of the package pkg gives the type t the
// trait tr, a type parameter by a bound and a declared type by listing it,
// or "" when none does.
func givenBy(t Type, tr *Trait, pkg *Package) string {
	switch t := t.(type) {
	case *TypeParam:
		return "bound " + t.String() + " by " + tr.obj.name
	case *Named:
		if t.obj.pkg == pkg {
			return "list " + tr.obj.name + " on " + t.obj.name
		}
	}

	return ""
}

// elementBound names the trait a slice method needs of the element,
// which the checker asks as it asks a generic function's bound: the
// search needs Eq, the sort Ord, Extend and Clone the Clone they copy
// with, and Copy and CopyWithin elements that are Copy, which they
// move as bytes: an element that owns something would leave two owners
// of it, or one overwritten and never dropped.
func elementBound(name string) *Trait {
	switch name {
	case "Contains", "RemoveValue", "Index":
		return EqTrait
	case "Sort":
		return OrdTrait
	case "Extend", "Clone":
		return CloneTrait
	case "Copy", "CopyWithin":
		return CopyTrait
	}

	return nil
}

// elementHas reports whether a slice's element t meets the bound tr a
// method asks of it.
func elementHas(t Type, tr *Trait) bool { return firstNotMeeting(t, tr, nil) == nil }

// firstNotMeeting returns the first type in t that does not meet the bound
// tr, t itself or one it holds, or nil when t meets it: as a generic
// function's bound is met, and more widely for Eq and Clone, which the
// compiler writes for a value from its parts. A slice, an array, an
// option, a tuple, a result and an owned pointer compare and clone as what
// they hold does, though == is refused on some of them, and a map clones
// so; a borrow compares as what it views, and copies, for Clone and Copy,
// as the address it is; and any Copy value clones as its bytes. A trait
// value meets no bound whose method names Self. seen cuts a type that
// holds itself.
func firstNotMeeting(t Type, tr *Trait, seen map[*Named]bool) Type {
	switch u := t.(type) {
	case *Ref:
		switch {
		case tr == EqTrait:
			return firstNotMeeting(u.elem, tr, seen)
		case (tr == CloneTrait || tr == CopyTrait) && !u.mut: // a mut borrow is one of a kind, and a copy would be a second
			return nil
		}

		return t // a borrow has no order the backend sorts by
	case *Trait:
		return t
	}

	if implements(t, tr) || (tr == CloneTrait || tr == CopyTrait) && IsCopy(t) {
		return nil
	}

	if tr != EqTrait && tr != CloneTrait {
		return t
	}

	if n, ok := t.(*Named); ok {
		if composite(n) {
			return t
		}

		if seen[n] {
			return nil
		}

		seen = walked(seen, n)
	}

	var parts []Type
	switch u := t.Underlying().(type) {
	case *Slice:
		parts = []Type{u.elem}
	case *Array:
		parts = []Type{u.elem}
	case *Option:
		parts = []Type{u.elem}
	case *Pointer:
		parts = []Type{u.elem}
	case *Result:
		parts = []Type{u.val, u.err}
	case *Tuple:
		parts = u.elems
	case *Map:
		if tr == EqTrait {
			return t
		}

		parts = []Type{u.key, u.value}
	default:
		return t
	}

	for _, part := range parts {
		if missing := firstNotMeeting(part, tr, seen); missing != nil {
			return missing
		}
	}

	return nil
}

func mapMethod(t *Map, name string) *Signature {
	switch name {
	case "Get":
		return reads([]*Var{param("k", ref(t.key))}, NewOption(ref(t.value)))
	case "GetMut":
		return changes([]*Var{param("k", ref(t.key))}, NewOption(NewRef(t.value, true)))
	case "Insert":
		return changes([]*Var{keeps("k", t.key), keeps("v", t.value)}, Unit)
	case "Remove":
		return changes([]*Var{param("k", ref(t.key))}, NewOption(t.value))
	case "Contains":
		return reads([]*Var{param("k", ref(t.key))}, Typ[Bool])
	case "Clone":
		return reads(nil, t)
	case "GetOrInsert":
		return changes([]*Var{keeps("k", t.key), keeps("v", t.value)}, NewRef(t.value, true))
	case "Entry":
		return reads([]*Var{param("i", Typ[Int])}, NewOption(NewTuple(Typ[Int], ref(t.key), ref(t.value))))
	case "Retain":
		value := t.value
		if !isBorrow(value) { // one that is a borrow is given as it is: mut of a borrow is no type a program writes
			value = NewRef(value, true)
		}

		keep := NewSignature(nil, []*Var{param("k", ref(t.key)), param("v", value)}, Typ[Bool])
		return changes([]*Var{param("keep", keep)}, Unit)
	}

	return nil
}

// chanMethod: Clone gives another handle on the same channel, of the
// same direction; Open, on a handle that sends, reports whether a
// receiving handle remains.
func chanMethod(t *Chan, name string) *Signature {
	switch name {
	case "Clone":
		return reads(nil, t)
	case "Open":
		if t.dir != RecvOnly {
			return reads(nil, Typ[Bool])
		}
	}

	return nil
}

// stringMethod: Fields and Split yield borrows into the string, as a
// slice of borrows, which holds the string's borrow while it is used.
func stringMethod(name string) *Signature {
	s := Typ[String]
	switch name {
	case "Len":
		return reads(nil, Typ[Int])
	case "ToUpper", "ToLower":
		return reads(nil, s)
	case "Fields", "Lines":
		return reads(nil, NewSlice(ref(s)))
	case "Runes":
		return reads(nil, NewSlice(aliases[1]))
	case "Split":
		return reads([]*Var{param("sep", ref(s))}, NewSlice(ref(s)))
	case "SplitOnce":
		return reads([]*Var{param("sep", ref(s))}, NewOption(NewTuple(ref(s), ref(s))))
	case "Trim", "TrimSpace":
		return reads(nil, ref(s))
	case "HasPrefix", "HasSuffix", "Contains":
		return reads([]*Var{param("t", ref(s))}, Typ[Bool])
	case "Index", "LastIndex":
		return reads([]*Var{param("t", ref(s))}, NewOption(Typ[Int]))
	case "Count":
		return reads([]*Var{param("t", ref(s))}, Typ[Int])
	case "TrimPrefix", "TrimSuffix":
		return reads([]*Var{param("p", ref(s))}, ref(s))
	case "Replace":
		return reads([]*Var{param("old", ref(s)), param("new", ref(s)), param("n", Typ[Int])}, s)
	case "ReplaceAll":
		return reads([]*Var{param("old", ref(s)), param("new", ref(s))}, s)
	case "SplitN":
		return reads([]*Var{param("sep", ref(s)), param("n", Typ[Int])}, NewSlice(ref(s)))
	case "SplitAfter":
		return reads([]*Var{param("sep", ref(s))}, NewSlice(ref(s)))
	case "SplitAfterN":
		return reads([]*Var{param("sep", ref(s)), param("n", Typ[Int])}, NewSlice(ref(s)))
	case "ContainsAny":
		return reads([]*Var{param("chars", ref(s))}, Typ[Bool])
	case "IndexAny", "LastIndexAny":
		return reads([]*Var{param("chars", ref(s))}, NewOption(Typ[Int]))
	case "IndexByte", "LastIndexByte":
		return reads([]*Var{param("c", aliases[0])}, NewOption(Typ[Int]))
	case "TrimLeft", "TrimRight", "TrimAny":
		return reads([]*Var{param("cutset", ref(s))}, ref(s))
	case "CutPrefix", "CutSuffix":
		return reads([]*Var{param("p", ref(s))}, NewOption(ref(s)))
	case "Bytes":
		return reads(nil, ref(NewSlice(aliases[0])))
	}

	return nil
}

func optionMethod(t, elem Type, name string) *Signature {
	switch name {
	case "Expect":
		return takes(t, []*Var{param("msg", ref(Typ[String]))}, elem)
	case "Unwrap":
		return takes(t, nil, elem)
	case "UnwrapOr":
		return takes(t, []*Var{param("v", elem)}, elem)
	case "IsSome", "IsNone":
		return reads(nil, Typ[Bool])
	case "Map":
		return mapping(t, elem, mapU, NewOption(mapU))
	case "AndThen":
		return chaining(t, elem, NewOption(mapU))
	case "OrElse":
		return takes(t, []*Var{param("f", NewSignature(nil, nil, t))}, t)
	}

	return nil
}

func resultMethod(t, val Type, name string) *Signature {
	switch name {
	case "Expect":
		return takes(t, []*Var{param("msg", ref(Typ[String]))}, val)
	case "Unwrap":
		return takes(t, nil, val)
	case "UnwrapOr":
		return takes(t, []*Var{param("v", val)}, val)
	case "IsOk", "IsErr":
		return reads(nil, Typ[Bool])
	case "Map":
		return mapping(t, val, mapU, NewResult(mapU, t.Underlying().(*Result).err))
	case "MapErr":
		return mapping(t, t.Underlying().(*Result).err, mapU, NewResult(val, mapU))
	case "Ok":
		return takes(t, nil, NewOption(val))
	case "Err":
		return takes(t, nil, NewOption(t.Underlying().(*Result).err))
	case "AndThen":
		return chaining(t, val, NewResult(mapU, t.Underlying().(*Result).err))
	case "UnwrapOrElse":
		f := NewSignature(nil, []*Var{param("e", t.Underlying().(*Result).err)}, val)
		return takes(t, []*Var{param("f", f)}, val)
	}

	return nil
}

// mapU is the type parameter of Map and MapErr, the type their function
// gives back, which each call infers from its argument. One parameter
// serves every signature: an inference is keyed by it, and nothing is
// called from inside the methods, so no call cycle runs through it.
var mapU = NewTypeParam(NewTypeName(token.NoPos, "U", nil), 0)

// mapping returns the signature of Map or MapErr on a receiver of type
// t: it takes the receiver and a function from the part of type from to
// a value of the type parameter u, and gives back result, which names
// u. The function's own parameter is taken by value, as the method
// takes its receiver.
func mapping(t, from Type, u *TypeParam, result Type) *Signature {
	f := NewSignature(nil, []*Var{param("v", from)}, u)
	sig := takes(t, []*Var{param("f", f)}, result)
	sig.tparams = []*TypeParam{u}
	return sig
}

// chaining returns the signature of AndThen on a receiver of type t:
// it takes the receiver and a function from the value, of type from, to
// out, an option or a result over mapU, and gives back out.
func chaining(t, from, out Type) *Signature {
	f := NewSignature(nil, []*Var{param("v", from)}, out)
	sig := takes(t, []*Var{param("f", f)}, out)
	sig.tparams = []*TypeParam{mapU}
	return sig
}

// integerMethod: the arithmetic every integer type has beside its
// operators, on recv, the integer type or a type declared over it:
// the checked operations give None where the operator would wrap, Abs
// is the signed types' alone, and Clamp holds the value between two.
func integerMethod(recv Type, t *Basic, name string) *Signature {
	switch name {
	case "CheckedAdd", "CheckedSub", "CheckedMul":
		return reads([]*Var{param("o", recv)}, NewOption(recv))
	case "Abs":
		if t.info&IsUnsigned == 0 {
			return reads(nil, recv)
		}
	case "Clamp":
		return reads([]*Var{param("lo", recv), param("hi", recv)}, recv)
	}

	return nil
}

// byteMethod: the character classes a parser asks of a byte, ASCII
// only, as a byte is one.
func byteMethod(name string) *Signature {
	switch name {
	case "IsDigit", "IsSpace", "IsLetter", "IsUpper", "IsLower":
		return reads(nil, Typ[Bool])
	}

	return nil
}

// The receivers of the methods that lend are shared: the checker reads
// only whether the borrow is mut, and the emitter lowers these methods
// by name. A method that takes its receiver names the type, which the
// move pass needs.
var (
	refReceiver = param("", NewRef(Typ[Any], false))
	mutReceiver = param("", NewRef(Typ[Any], true))
)

func reads(params []*Var, results Type) *Signature {
	return NewSignature(refReceiver, params, results)
}

func changes(params []*Var, results Type) *Signature {
	return NewSignature(mutReceiver, params, results)
}

func takes(recv Type, params []*Var, results Type) *Signature {
	return NewSignature(param("", recv), params, results)
}

func param(name string, t Type) *Var {
	return NewVar(token.NoPos, name, t)
}

// keeps is a parameter whose argument the method stores, which a
// closure capturing a local cannot be.
func keeps(name string, t Type) *Var {
	v := NewVar(token.NoPos, name, t)
	v.kept = true
	return v
}

func ref(t Type) *Ref {
	return NewRef(t, false)
}
