// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"math/big"

	"github.com/snello-lang/snello/compiler/token"
)

// MaxAlign is the largest alignment Align gives a struct, a cache line
// of the largest the targets have, which is what the allocator promises
// a block whose size is a multiple of it; CacheLineBytes is the
// alignment CacheLine gives, the same line, which the runtime keeps its
// own records apart by.
const (
	MaxAlign       = 128
	CacheLineBytes = 128
)

// Universe is the outermost scope: the names every Snello file sees
// without an import: the predeclared types, traits, built-in functions
// and constants, and nothing else: there is no prelude.
var Universe *Scope

// The variants of the built-in enums, so the checker can compare by
// identity: Some, None, Ok and Err.
var (
	SomeVariant *Variant
	NoneVariant *Variant
	OkVariant   *Variant
	ErrVariant  *Variant
)

// Ordering is what Cmp returns, an enum of three cases, predeclared
// with them: the Ord trait's method and the Cmp of every number and
// string return it.
var (
	Ordering *Named
	// Align is the attribute the compiler reads: written on a struct, a
	// power of two up to MaxAlign, it gives the struct an alignment of its
	// own, which the backend lays the struct out by and the runtime
	// allocates it by. CacheLine is the Align that puts a struct on a cache
	// line of its own.
	Align          *Named
	LessVariant    *Variant
	EqualVariant   *Variant
	GreaterVariant *Variant
)

// The standard traits, predeclared so that impl lists and bounds can
// name them: the markers and the operator traits. Each marker asks for
// one method over Self, given in init, but Error, which asks for its
// message and its cause; Copy asks for none, being a property of a
// type's structure, nor does NoCopy, which refuses it. The predeclared types implement them by structure
// (stdtraits.go), and a declared type by listing them, writing the
// method or deriving it from its fields. The operator traits get their
// methods with the operators. Send asks for no method either: a type
// is Send by its structure (send.go), and listing it is refused.
var (
	CopyTrait = standardTrait("Copy")
	// NoCopyTrait keeps a type whose parts are all Copy from being Copy:
	// its values move.
	NoCopyTrait = standardTrait("NoCopy")
	// ReflectTrait opens a type to reflection from every package: a
	// reflecting function reaches all its fields and variants, and builds
	// it from them, which its package says by listing it.
	ReflectTrait = standardTrait("Reflect")
	// OpaqueTrait keeps the making of a struct to its own package: it has
	// no zero value, and no other package writes a literal of it.
	OpaqueTrait = standardTrait("Opaque")
	// AttributeTrait makes a type's constants attributes, written with @
	// on a field, a variant or a type and read at compile time by attr.
	AttributeTrait = standardTrait("Attribute")
	// FieldAttributeTrait, VariantAttributeTrait and TypeAttributeTrait
	// are Attribute limited to where it is written: a type that lists
	// any of them is an attribute of those places alone.
	FieldAttributeTrait   = standardTrait("FieldAttribute")
	VariantAttributeTrait = standardTrait("VariantAttribute")
	TypeAttributeTrait    = standardTrait("TypeAttribute")
	CloneTrait            = standardTrait("Clone")
	EqTrait               = standardTrait("Eq")
	OrdTrait              = standardTrait("Ord")
	HashTrait             = standardTrait("Hash")
	DropTrait             = standardTrait("Drop")
	ErrorTrait            = standardTrait("Error")
	AddTrait              = standardTrait("Add")
	SubTrait              = standardTrait("Sub")
	MulTrait              = standardTrait("Mul")
	DivTrait              = standardTrait("Div")
	RemTrait              = standardTrait("Rem")
	NegTrait              = standardTrait("Neg")
	SendTrait             = standardTrait("Send")
	// WordTrait marks a type one atomic instruction of the processor
	// reads and writes whole: an integer type, bool, or an enum whose
	// variants carry no fields, each Copy and at most eight bytes, and a
	// type declared over one. A type is Word by its structure
	// (predicates.go), as it is Send, and listing it is refused.
	WordTrait = standardTrait("Word")
	// IndexTrait and IndexMutTrait give a struct or an enum the index
	// expression as a place, c[k] the element the method lends; and
	// LookupTrait and LookupMutTrait give it as an option, c[k] what Get
	// lends. Each takes the key's type and the element's; they are the
	// predeclared generic traits, whose instances each check keeps
	// (Checker.traitInstance).
	IndexTrait     = standardTrait("Index")
	IndexMutTrait  = standardTrait("IndexMut")
	LookupTrait    = standardTrait("Lookup")
	LookupMutTrait = standardTrait("LookupMut")
)

var standardTraits = [...]*Trait{
	CopyTrait, NoCopyTrait, CloneTrait, EqTrait, OrdTrait, HashTrait, DropTrait, ErrorTrait,
	AddTrait, SubTrait, MulTrait, DivTrait, RemTrait, NegTrait, SendTrait, WordTrait, ReflectTrait, OpaqueTrait, AttributeTrait,
	FieldAttributeTrait, VariantAttributeTrait, TypeAttributeTrait,
	IndexTrait, IndexMutTrait, LookupTrait, LookupMutTrait,
}

var predeclaredBuiltins = [...]struct {
	name string
	id   BuiltinID
}{
	{"len", BuiltinLen},
	{"cap", BuiltinCap},
	{"make", BuiltinMake},
	{"take", BuiltinTake},
	{"panic", BuiltinPanic},
	{"print", BuiltinPrint},
	{"min", BuiltinMin},
	{"max", BuiltinMax},
	{"close", BuiltinClose},
	{"replace", BuiltinReplace},
	{"fields", BuiltinFields},
	{"variants", BuiltinVariants},
	{"attr", BuiltinAttr},
	{"refuse", BuiltinRefuse},
}

func init() {
	Universe = NewScope(nil)
	for _, t := range Typ[Bool:Any] { // Invalid and Never are not names
		def(NewTypeName(token.NoPos, t.name, t))
	}

	def(NewTypeName(token.NoPos, "any", Typ[Any]))     // the type of a variadic parameter of the library, nowhere else
	def(NewTypeName(token.NoPos, "local", Typ[Local])) // a field of a library type that stays in its task, nowhere else

	for _, t := range aliases {
		def(NewTypeName(token.NoPos, t.name, t))
	}

	def(NewConst(token.NoPos, "true", Typ[Bool], boolConst(true)))
	def(NewConst(token.NoPos, "false", Typ[Bool], boolConst(false)))
	for _, b := range predeclaredBuiltins {
		def(NewBuiltin(b.name, b.id))
	}

	for _, t := range standardTraits {
		def(t.obj)
	}

	Ordering = NewNamed(NewTypeName(token.NoPos, "Ordering", nil), nil, nil)
	LessVariant = NewVariant(token.NoPos, "Less", Ordering, 0, nil)
	EqualVariant = NewVariant(token.NoPos, "Equal", Ordering, 1, nil)
	GreaterVariant = NewVariant(token.NoPos, "Greater", Ordering, 2, nil)
	Ordering.SetUnderlying(NewEnum([]*Variant{LessVariant, EqualVariant, GreaterVariant}))
	Ordering.copyState, Ordering.borrowState, Ordering.sendState = copyYes, heldNone, copyYes // settled here: the type is shared by every check in the process, so no check writes to it
	def(Ordering.obj)
	Align = NewNamed(NewTypeName(token.NoPos, "Align", nil), Typ[Int], []*Trait{TypeAttributeTrait})
	Align.copyState, Align.borrowState, Align.sendState = copyYes, heldNone, copyYes
	def(Align.obj)
	def(NewConst(token.NoPos, "CacheLine", Align, intConst(big.NewInt(CacheLineBytes))))
	def(LessVariant)
	def(EqualVariant)
	def(GreaterVariant)

	requires(DropTrait, "Drop", true, nil, Unit)
	requires(CloneTrait, "Clone", false, nil, CloneTrait.self)
	requires(EqTrait, "Eq", false, []*Var{otherParam(EqTrait)}, Typ[Bool])
	requires(OrdTrait, "Cmp", false, []*Var{otherParam(OrdTrait)}, Ordering)
	requires(HashTrait, "Hash", false, nil, Typ[Uint64])
	requires(ErrorTrait, "Error", false, nil, Typ[String])
	also(ErrorTrait, "Source", NewOption(ErrorTrait)) // the cause, an owned trait value: a borrowed one is not a type
	refines(OrdTrait, EqTrait)                        // what is ordered can be compared
	refines(HashTrait, EqTrait)                       // equal values must hash alike
	refines(FieldAttributeTrait, AttributeTrait)      // an attribute limited to where it is written is one
	refines(VariantAttributeTrait, AttributeTrait)
	refines(TypeAttributeTrait, AttributeTrait)
	for _, o := range operators {
		operator(o.trait, o.name, true)
	}

	operator(NegTrait, "Neg", false)
	indexes(IndexTrait, IndexMutTrait, "Index", "IndexMut", false)
	indexes(LookupTrait, LookupMutTrait, "Get", "GetMut", true)

	SomeVariant = NewVariant(token.NoPos, "Some", nil, 0, nil)
	NoneVariant = NewVariant(token.NoPos, "None", nil, 1, nil)
	OkVariant = NewVariant(token.NoPos, "Ok", nil, 0, nil)
	ErrVariant = NewVariant(token.NoPos, "Err", nil, 1, nil)
	def(SomeVariant)
	def(NoneVariant)
	def(OkVariant)
	def(ErrVariant)
}

// requires gives a standard trait its one method: name, on a ref or
// mut receiver of Self, with the given parameters and result.
func requires(t *Trait, name string, mut bool, params []*Var, result Type) {
	t.required = []*Func{NewFunc(token.NoPos, name, NewSignature(self(t, mut), params, result))}
}

// self is the receiver of a standard trait's method, s ref Self or s
// mut Self.
func self(t *Trait, mut bool) *Var {
	return NewVar(token.NoPos, "s", NewRef(t.self, mut))
}

// also adds a second required method to a standard trait, on ref Self
// with no parameters: Error's Source, which a type that writes none
// has derived to give None (stdtraits.go).
func also(t *Trait, name string, result Type) {
	t.required = append(t.required, NewFunc(token.NoPos, name, NewSignature(self(t, false), nil, result)))
}

// refines makes the standard trait t refine base, with the resolution
// order a declared trait would get from resolveTraitLists.
func refines(t, base *Trait) {
	t.refines = []*Trait{base}
	t.order = linearize(t.refines)
}

// operator gives an operator trait its method: name, taking Self by
// value and, for a binary operator, the other operand, of type Self
// until an argument says otherwise, and returning Self.
func operator(t *Trait, name string, binary bool) {
	var params []*Var
	if binary {
		params = []*Var{NewVar(token.NoPos, "o", t.self)}
	}

	recv := NewVar(token.NoPos, "a", t.self)
	t.required = []*Func{NewFunc(token.NoPos, name, NewSignature(recv, params, t.self))}
}

// indexes gives a pair of index traits their parameters, K the key's
// type and V the element's, and their one method each: read on c ref
// Self, lending ref V, and write on c mut Self, lending mut V, each an
// option when optional. The write trait refines the read one at its own
// parameters, as IndexMut<K, V> refines Index<K, V>.
func indexes(read, write *Trait, readName, writeName string, optional bool) {
	method := func(t *Trait, name string, mut bool) *Func {
		var elem Type = NewRef(t.tparams[1], mut)
		if optional {
			elem = NewOption(elem)
		}

		recv := NewVar(token.NoPos, "c", NewRef(t.self, mut))
		key := NewVar(token.NoPos, "k", t.tparams[0])
		return NewFunc(token.NoPos, name, NewSignature(recv, []*Var{key}, elem))
	}

	for _, t := range []*Trait{read, write} {
		t.tparams = []*TypeParam{NewTypeParam(NewTypeName(token.NoPos, "K", nil), 0), NewTypeParam(NewTypeName(token.NoPos, "V", nil), 1)}
		t.resolved = true
	}

	read.required = []*Func{method(read, readName, false)}
	write.required = []*Func{method(write, writeName, true)}
	refines(write, instantiateTrait(read, []Type{write.tparams[0], write.tparams[1]}, substInstance))
}

// otherParam is the parameter of a method comparing a value with
// another of its type: o ref Self.
func otherParam(t *Trait) *Var {
	return NewVar(token.NoPos, "o", NewRef(t.self, false))
}

// def declares a predeclared object; a duplicate is a bug in this file.
func def(obj Object) {
	if Universe.Insert(obj) != nil {
		panic("types: " + obj.Name() + " predeclared twice")
	}
}
