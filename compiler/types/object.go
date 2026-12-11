// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// BuiltinID identifies a predeclared function.
type BuiltinID int

const (
	BuiltinLen BuiltinID = iota
	BuiltinCap
	BuiltinMake
	BuiltinTake
	BuiltinPanic
	BuiltinPrint
	BuiltinMin
	BuiltinMax
	BuiltinClose
	BuiltinReplace
	BuiltinFields
	BuiltinVariants
	BuiltinAttr
	BuiltinRefuse
)

// An Object is a named entity of a program: a type name, a variable,
// a constant, a function, a variant, a built-in function, or an
// imported package. Modeled on go/types.Object.
type Object interface {
	// Name returns the object's name as written in the program.
	Name() string

	// Type returns the object's type, or nil for a package name.
	Type() Type

	// Pos returns where the object is declared, or token.NoPos for a
	// predeclared one.
	Pos() token.Pos

	// Pkg returns the package whose top-level scope declares the
	// object, or nil for a local, a field, a method or a predeclared
	// one.
	Pkg() *Package

	isObject()
	setPkg(*Package)
}

// object is the part every Object has.
type object struct {
	name string
	typ  Type
	pos  token.Pos
	pkg  *Package
}

// A TypeName names a type: a struct, enum or type declaration, or a
// predeclared type.
type TypeName struct {
	object
	symbol string // the name a backend writes for the type, kept once the lowering made it
}

// A Var is a variable: a local, a parameter, a receiver, or a field.
type Var struct {
	object
	field  bool
	global bool  // a package variable: reached from every task, so never assigned, lent as mut or moved out of (borrow.go, access)
	kept   bool  // a parameter whose argument the callee keeps: Push stores its element, or a body that stores it (keep.go)
	loan   loan  // how long what is lent to a parameter may be used
	def    int32 // a struct field's default, 1 + its index in its package's defaults, or 0 for none: an index fits beside the flags, so no variable grows
	keptBy *keptBy
}

// A loan says how long what is lent to a parameter may be used, where the
// parameter itself says so.
type loan int8

const (
	loanPlain    loan = iota // as the rule for a result says
	loanVariadic             // a variadic ...ref parameter, whose arguments the caller lays out for the call alone: no borrow of it leaves the function, from its body or a closure's
	loanKeep                 // marked keep: it may still be used after the call returns
)

// lent reports whether v is a variadic ...ref parameter.
func (v *Var) lent() bool { return v.loan == loanVariadic }

// keep reports whether v is a parameter or a receiver marked keep.
func (v *Var) keep() bool { return v.loan == loanKeep }

// A keptBy says how a body keeps a parameter and where, as the
// declaring package's files place it, for a message; nil for a
// predeclared method's parameter, which says so itself.
type keptBy struct {
	how string // "stored", "returned", "given to g"
	at  token.Position
}

// A Const is a named constant; true and false, and const declarations;
// and the length of an arm's shape, [N]E's N, whose value each instance
// gives.
type Const struct {
	object
	val    Constant   // the folded value; unknown for a struct constant, whose fields have theirs, and after an error
	lit    ast.Expr   // a struct constant's literal, which a backend writes the constant from
	length *TypeParam // for a shape's length, the parameter bound to the array the arm matched; nil for any other constant
}

// Literal returns the literal of a struct constant, which has no folded
// value of its own, or nil for any other constant.
func (k *Const) Literal() ast.Expr { return k.lit }

// Length returns, for the length of an arm's shape, [N]E's N, the type
// parameter bound to the array the arm matched, whose length is the
// constant's value in an instance; nil for any other constant.
func (k *Const) Length() *TypeParam { return k.length }

// isLanguageConstant reports whether obj is a constant of the language,
// whose value is known when the program is compiled and lives as long
// as it: any Const but a shape's length, [N]E's N, a value each
// instance gives, which a frame holds.
func isLanguageConstant(obj Object) bool {
	k, ok := obj.(*Const)
	return ok && k.length == nil
}

// A funcDecl is a generic function's declaration: its syntax, or, read
// from export data, the reader and the unit that hold it, until it is
// read: a method a type inherited is written in full by the type's
// package and has no package of its own to find its reader by.
type funcDecl struct {
	syntax *ast.FuncDecl
	export *exportReader
	unit   int
}

// A Func is a function or a method; its type is a *Signature. A method
// of an instance of a generic type has its declaration's method as its
// origin.
type Func struct {
	object
	origin  *Func
	derived bool      // written by the compiler from the type's fields, for a standard trait the type listed without the method
	static  bool      // a function of a type, func Point.Parse(...): it takes no value of the type
	word    bool      // the implementation keeps its trait's word (word.go): its result holds only what its receiver and parameters hold, never its receiver; in the padding beside the flags
	bound   bool      // declared without a body: the runtime defines it, or the package's C side; in the padding beside the flags
	helper  bool      // its body calls testing.Helper: a failure inside is reported at its caller's line; in the padding beside the flags
	trait   *Trait    // for a default method a type inherited: the trait, or instance of one, it came from
	decl    *funcDecl // a generic function's declaration, whose body the questions a type answers walk (reach.go); nil for any other function
	symbol  string    // the name a backend writes for the function, kept once the lowering made it
}

// FromTrait returns the trait a type inherited the default method from,
// an instance of a generic trait with its arguments, or nil for a
// method the type declared itself.
func (f *Func) FromTrait() *Trait { return f.trait }

// Static reports whether fn is a function of a type, func Point.Parse,
// which takes no value of it, rather than a method.
func (f *Func) Static() bool { return f.static }

// Bound reports whether fn is declared without a body: a standard
// package's function the runtime defines, or one a package's C side
// defines.
func (f *Func) Bound() bool { return f.bound }

// Helper reports whether fn, or the generic function it is an instance
// of, is a test's helper: its own body, not a closure in it, calls
// testing.Helper, so that a failure inside is reported at the line of
// the call of fn.
func (f *Func) Helper() bool {
	for f.origin != nil {
		f = f.origin
	}

	return f.helper
}

// HasDecl reports whether Decl gives a declaration, reading none.
func (f *Func) HasDecl() bool { return f.decl != nil }

// Decl returns the declaration of a generic function, a method of a
// generic type or a trait's default method, whose body a program's
// instances are written from; nil for any other function. One read
// from export data reads it the first time it is asked for, so that a
// build reads the bodies it writes instances of and no other.
func (f *Func) Decl() *ast.FuncDecl {
	d := f.decl
	if d == nil {
		return nil
	}

	if d.export != nil {
		r := d.export
		d.export = nil
		d.syntax, _ = r.body(d.unit).(*ast.FuncDecl)
	}

	return d.syntax
}

// Derived reports whether the method was derived from its type's
// fields rather than declared: Eq, Cmp, Hash or Clone of a type that
// listed the trait and wrote no method.
func (f *Func) Derived() bool { return f.derived }

// A Variant is one case of an enum, as an object so that its name
// resolves: Closed, Some(x). Parent is the enum type, or nil for the
// variants of the built-in Option and Result, whose types depend on
// the context they are used in.
type Variant struct {
	object
	parent *Named
	fields []*Var
	index  int
}

// A Builtin is a predeclared function such as len or take. It has no
// type; the checker types each call by its id.
type Builtin struct {
	object
	id BuiltinID
}

// A Part is a field or a variant that a loop over a type's parts
// gives, for f := range fields(T): known to the compiler alone, named
// in the loop and never a value. A field's type is a type parameter of
// the loop's own, f.type, which a backend binds to the field's type in
// each copy of the loop it writes; a variant has none.
type Part struct {
	object
	of      Type  // the type parameter whose part it is
	in      *Part // the variant a field of a variant belongs to, or nil
	variant bool
}

// Of returns the type parameter whose part, or whose variant's field,
// the part is.
func (p *Part) Of() Type { return p.of }

// In returns the variant a field of a variant belongs to, or nil for a
// struct's field and a variant.
func (p *Part) In() *Part { return p.in }

// IsVariant reports whether the part is a variant, from variants(T).
func (p *Part) IsVariant() bool { return p.variant }

// A PkgName is an imported package, the name before the dot: a
// package written in Snello, loaded by the importer, or one of the
// runtime mappings the core library table holds, which has no Package.
// An import the importer could not find is reported once, at the
// import, and its members are then not reported again.
type PkgName struct {
	object
	path    string
	pkg     *Package
	missing bool
}

// NewTypeName returns a type name; its type is set by NewNamed, or is
// the predeclared type.
func NewTypeName(pos token.Pos, name string, typ Type) *TypeName {
	return &TypeName{object: object{name: name, typ: typ, pos: pos}}
}

// NewVar returns a local, parameter or receiver.
func NewVar(pos token.Pos, name string, typ Type) *Var {
	return &Var{object: object{name: name, typ: typ, pos: pos}}
}

// NewField returns a struct or variant field.
func NewField(pos token.Pos, name string, typ Type) *Var {
	return &Var{object: object{name: name, typ: typ, pos: pos}, field: true}
}

// NewConst returns a named constant of the given value, which its
// declaration's check gives a constant the program declares.
func NewConst(pos token.Pos, name string, typ Type, val Constant) *Const {
	return &Const{object: object{name: name, typ: typ, pos: pos}, val: val}
}

// NewFunc returns a function or method.
func NewFunc(pos token.Pos, name string, sig *Signature) *Func {
	return &Func{object: object{name: name, typ: sig, pos: pos}}
}

// Origin returns the declared method this one was made from by
// substitution, through any number of steps: the generic declaration's
// method behind an instance's, the trait's default behind an inherited
// method; or fn itself.
func (fn *Func) Origin() *Func {
	for fn.origin != nil {
		fn = fn.origin
	}

	return fn
}

// NewVariant returns the index'th variant of parent with the given fields.
func NewVariant(pos token.Pos, name string, parent *Named, index int, fields []*Var) *Variant {
	v := &Variant{object{name: name, pos: pos}, parent, fields, index}
	if parent != nil { // a nil *Named must not become a non-nil Type
		v.typ = parent
	}

	return v
}

// NewBuiltin returns a predeclared function.
func NewBuiltin(name string, id BuiltinID) *Builtin {
	return &Builtin{object{name: name, pos: token.NoPos}, id}
}

// NewPkgName returns an imported package name.
func NewPkgName(pos token.Pos, name, path string) *PkgName {
	return &PkgName{object: object{name: name, pos: pos}, path: path}
}

func (o *object) Name() string   { return o.name }
func (o *object) Type() Type     { return o.typ }
func (o *object) Pos() token.Pos { return o.pos }
func (o *object) isObject()      {}

// Symbol returns the name a backend writes for the type, or "" before
// the lowering made it. A backend writes the symbol at every value of
// the type, so it is made once; a variable has none, since the checker
// makes one for every name and keeps it small.
func (t *TypeName) Symbol() string { return t.symbol }

// SetSymbol keeps the name a backend writes for the type.
func (t *TypeName) SetSymbol(s string) { t.symbol = s }

// Symbol returns the name a backend writes for the function, or ""
// before the lowering made it, as a TypeName's does for its calls.
func (f *Func) Symbol() string { return f.symbol }

// SetSymbol keeps the name a backend writes for the function.
func (f *Func) SetSymbol(s string) { f.symbol = s }

// setDecl gives f the declaration d, checked from its file.
func (f *Func) setDecl(d *ast.FuncDecl) { f.decl = &funcDecl{syntax: d} }

// IsField reports whether the variable is a struct or variant field.
func (v *Var) IsField() bool { return v.field }

// IsGlobal reports whether the variable is a package variable.
func (v *Var) IsGlobal() bool { return v.global }

// Default returns the default a struct field declares, a constant
// expression a literal that leaves the field out gives it, or nil.
func (v *Var) Default() ast.Expr {
	if v.def == 0 {
		return nil
	}

	return v.pkg.defaults[v.def-1]
}

// Val returns the constant's folded value.
func (c *Const) Val() Constant { return c.val }

// Parent returns the enum the variant belongs to, or nil for Some,
// None, Ok and Err.
func (v *Variant) Parent() *Named { return v.parent }

// Fields returns the variant's fields.
func (v *Variant) Fields() []*Var { return v.fields }

// Index returns the variant's position in its enum.
func (v *Variant) Index() int { return v.index }

// ID returns which built-in function this is.
func (b *Builtin) ID() BuiltinID { return b.id }

// Path returns the import path.
func (p *PkgName) Path() string { return p.path }

// Imported returns the package written in Snello the name stands for,
// or nil for a package of the core library table.
func (p *PkgName) Imported() *Package { return p.pkg }

func (o *object) Pkg() *Package     { return o.pkg }
func (o *object) setPkg(p *Package) { o.pkg = p }
