// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"encoding/binary"
	"errors"
	"math"
	"math/big"
	"slices"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// Export data: what a checked package declares, written once so that a
// build reads it in place of the package's source. It is one stream:
// each string, file, type and object is written in full where it is
// first met and named by its index after, so that a type that mentions
// itself, a struct holding an Option of itself, reads back as one
// value. A type or a trait of another package is named by its package's
// path and its name, and one the universe declares by its name alone.
//
// After the declarations come the syntax another package's program
// writes code from, the bodies of the generic functions, methods and
// trait defaults, the defaults of the structs' fields and the values of
// the attributes, and the checker's records for every node of it, node
// by node in the order the syntax was written, so that a program writes
// the instances of a generic function from them as from the source. An
// object a body names that the package does not declare is named by
// what holds it: the universe, another package and its name, or a type
// and the member's name, which the reader looks up as the checker did.

const (
	// exportMagic begins every export data and says its version: data of
	// another version is read as missing, and made again.
	exportMagic = "snello export 1\n"

	// A reference to a string, a file, a type or an object: none, one
	// written in full after it, or the index of one written before, from
	// refFirst on.
	refNone  = 0
	refNew   = 1
	refFirst = 2
)

// The kinds of a type written in full.
const (
	tagBasic = iota
	tagUnit
	tagPointer
	tagRef
	tagOption
	tagResult
	tagSlice
	tagArray
	tagMap
	tagChan
	tagTuple
	tagSignature
	tagStruct
	tagEnum
	tagNamed     // a declaration of the package
	tagInstance  // an instance of a generic type: its declaration and arguments
	tagTypeParam // a declaration's type parameter
	tagTrait     // a trait the package declares
	tagTraitInstance
	tagOperator // an operator trait with the other operand's type, Mul<f64>
	tagUniverse // a type or trait the universe declares, by its name
	tagImported // a type or trait of another package, by its path and name
	tagTypeOf   // the signature of a function named by what holds it, by the function
	tagParam    // a type parameter another package or the universe declares, by what declares it
)

// What declares a type parameter a tagParam names: a type or a trait,
// itself or a method of it by the method's name, or a function.
const (
	paramOfType = iota
	paramOfFunc
)

// The kinds of an object written in full.
const (
	objTypeName = iota
	objVar
	objConst
	objFunc
	objVariant
	objPart     // a part of a loop over a type's fields or variants, declared in a body
	objUniverse // a name the universe declares
	objImported // a name another package declares at its top level
	objPkgName  // an imported package's name, as a body uses it
	objMember   // a method, field or variant of a type, by the type and the name
)

// The kinds of member an objMember names, each found by the lookup the
// checker makes it with.
const (
	memberMethod = iota
	memberField
	memberVariant
	memberValueMethod // a method of a trait used as a type
	memberValueField  // a field of a trait used as a type
)

// The flags of a variable, one bit each.
const (
	varField = 1 << iota
	varGlobal
	varKept
	varLent
	varKeptBy
)

// The flags of a function, one bit each.
const (
	funcDerived = 1 << iota
	funcStatic
	funcWord
	funcBound
	funcOrigin // a method made from a trait's: its origin is given by the trait, which list and the index in it
)

// The lists of a trait a method's origin is in.
const (
	originRequired = iota
	originDefaults
)

// An exportWriter writes one package's export data, with the index each
// string, file, type and object was given when first written.
type exportWriter struct {
	buf       []byte
	pkg       *Package
	info      *Info
	fset      *token.FileSet
	nodes     *ast.NodeWriter
	strings   map[string]uint64
	files     map[*token.File]uint64
	types     map[Type]uint64
	objects   map[Object]uint64
	order     []Object                            // the objects by index, whose attributes follow the declarations
	members   map[Object]member                   // the methods, fields and variants of the types written, by which a body's use names them
	typeOf    map[Type]Object                     // the signatures of the functions named by what holds them, written as theirs
	params    map[*Package]map[*TypeParam]paramAt // the type parameters each package declares, the universe's under nil (paramsDeclared)
	inherited []*Package                          // the packages whose traits the package's types and traits list (inheritedFrom)
	err       error
}

// A paramAt is where a package declares a type parameter: the type or
// trait, the method of it by name or "" for its own, or the function;
// and the place, 0 for a trait's Self and 1 + the index for the others.
type paramAt struct {
	owner  Type
	method string
	fn     *Func
	place  uint64
}

// A member is how a reader finds a method, field or variant: the type
// that has it and the kind of lookup.
type member struct {
	owner Type
	kind  int
}

// Export writes the export data of pkg, a package of the files files
// checked without an error into info, whose positions fset resolves:
// its own files' and, for a method it inherited, another package's.
func Export(pkg *Package, files []*token.File, info *Info, fset *token.FileSet) ([]byte, error) {
	w := &exportWriter{
		pkg:     pkg,
		info:    info,
		fset:    fset,
		strings: make(map[string]uint64),
		files:   make(map[*token.File]uint64),
		types:   make(map[Type]uint64),
		objects: make(map[Object]uint64),
		members: make(map[Object]member),
		typeOf:  make(map[Type]Object),
		params:  make(map[*Package]map[*TypeParam]paramAt),
	}

	w.nodes = ast.NewNodeWriter(w)
	w.buf = append(w.buf, exportMagic...)
	w.string(pkg.name)
	w.string(pkg.path)
	w.bool(pkg.std)
	w.uint(uint64(len(files)))
	for _, f := range files {
		w.pos(f.Pos(0))
	}

	w.uint(uint64(len(pkg.defaults)))
	for _, d := range pkg.defaults {
		w.nodes.Node(d)
	}

	names := pkg.scope.Names()
	w.uint(uint64(len(names)))
	for _, name := range names {
		w.object(pkg.scope.elems[name])
	}

	w.inits(names)
	w.attributes()
	seen := make(map[Type]bool)
	for i := range w.nodes.Count() {
		if e, ok := w.nodes.Numbered(i).(ast.Expr); ok {
			w.noteMembers(info.Types[e], seen)
		}
	}

	for i := 0; i < w.nodes.Count() && w.err == nil; i++ { // a part's selectors are nodes, whose records follow in turn
		w.objectRecords(w.nodes.Numbered(i))
	}

	for i := 0; i < w.nodes.Count() && w.err == nil; i++ {
		w.typeRecords(w.nodes.Numbered(i))
	}

	if w.err == nil {
		w.err = w.nodes.Err()
	}

	return w.buf, w.err
}

// inits writes how each package variable with a value gets it, the
// variables by the order of their names.
func (w *exportWriter) inits(names []string) {
	var vars []*Var
	for _, name := range names {
		if v, ok := w.pkg.scope.elems[name].(*Var); ok && w.pkg.inits[v] != InitNone {
			vars = append(vars, v)
		}
	}

	w.uint(uint64(len(vars)))
	for _, v := range vars {
		w.object(v)
		w.uint(uint64(w.pkg.inits[v]))
	}
}

// The Encoder a NodeWriter writes syntax through.

func (w *exportWriter) Uint(x uint64)   { w.uint(x) }
func (w *exportWriter) Int(x int64)     { w.int(x) }
func (w *exportWriter) String(s string) { w.string(s) }
func (w *exportWriter) Pos(p token.Pos) { w.pos(p) }

func (w *exportWriter) uint(x uint64) { w.buf = binary.AppendUvarint(w.buf, x) }

func (w *exportWriter) int(x int64) { w.buf = binary.AppendVarint(w.buf, x) }

func (w *exportWriter) bool(b bool) {
	if b {
		w.buf = append(w.buf, 1)
		return
	}

	w.buf = append(w.buf, 0)
}

// string writes s in full the first time, and its index after.
func (w *exportWriter) string(s string) {
	if i, ok := w.strings[s]; ok {
		w.uint(i + refFirst)
		return
	}

	w.strings[s] = uint64(len(w.strings))
	w.uint(refNew)
	w.uint(uint64(len(s)))
	w.buf = append(w.buf, s...)
}

// pos writes a position as its file and its offset in it, the file in
// full the first time, its name, size and the offsets its lines begin
// at, so that a reader adds it to its own set.
func (w *exportWriter) pos(p token.Pos) {
	f := w.fset.File(p)
	if !p.IsValid() || f == nil {
		w.uint(refNone)
		return
	}

	if i, ok := w.files[f]; ok {
		w.uint(i + refFirst)
	} else {
		w.files[f] = uint64(len(w.files))
		w.uint(refNew)
		w.string(f.Name())
		w.uint(uint64(f.Size()))
		lines := f.Lines()
		w.uint(uint64(len(lines)))
		last := 0
		for _, l := range lines {
			w.uint(uint64(l - last))
			last = l
		}
	}

	w.uint(uint64(f.Offset(p)))
}

// position writes a resolved position, which a message quotes.
func (w *exportWriter) position(p token.Position) {
	w.string(p.Filename)
	w.uint(uint64(p.Offset))
	w.uint(uint64(p.Line))
	w.uint(uint64(p.Column))
}

// typ writes a type in full the first time and its index after. A type
// gets its index before its parts are written, so that a part that
// mentions it names it by the index.
func (w *exportWriter) typ(t Type) {
	if t == nil {
		w.uint(refNone)
		return
	}

	if i, ok := w.types[t]; ok {
		w.uint(i + refFirst)
		return
	}

	w.types[t] = uint64(len(w.types))
	w.uint(refNew)
	if obj, ok := w.typeOf[t]; ok {
		w.uint(tagTypeOf)
		w.object(obj)
		return
	}

	switch t := t.(type) {
	case *Basic:
		w.uint(tagBasic)
		w.uint(basicCode(t))
	case *Pointer:
		w.uint(tagPointer)
		w.typ(t.elem)
	case *Ref:
		w.uint(tagRef)
		w.bool(t.mut)
		w.typ(t.elem)
	case *Option:
		w.uint(tagOption)
		w.typ(t.elem)
	case *Result:
		w.uint(tagResult)
		w.typ(t.val)
		w.typ(t.err)
	case *Slice:
		w.uint(tagSlice)
		w.typ(t.elem)
	case *Array:
		w.uint(tagArray)
		w.int(t.len)
		w.typ(t.elem)
	case *Map:
		w.uint(tagMap)
		w.typ(t.key)
		w.typ(t.value)
	case *Chan:
		w.uint(tagChan)
		w.uint(uint64(t.dir))
		w.typ(t.elem)
	case *Tuple:
		w.tuple(t)
	case *Signature:
		w.uint(tagSignature)
		w.object(objectOrNil(t.recv))
		w.vars(t.params)
		w.typ(t.results)
		w.bool(t.variadic)
		w.typeParams(t.tparams)
	case *Struct:
		w.uint(tagStruct)
		w.vars(t.fields)
	case *Enum:
		w.uint(tagEnum)
		w.uint(uint64(len(t.variants)))
		for _, v := range t.variants {
			w.object(v)
		}
	case *Named:
		w.named(t)
		w.register(t)
	case *TypeParam:
		if w.declaredParam(t) {
			return
		}

		w.uint(tagTypeParam)
		w.object(t.obj)
		w.uint(uint64(t.index))
		w.traits(t.bounds)
		w.bool(t.hidden != nil)
		if t.hidden != nil {
			w.position(t.hidden.at)
			w.string(t.hidden.how)
		}

		w.register(t)
	case *Trait:
		w.trait(t)
		w.register(t)
	}
}

// declaredParam writes the type parameter t by what declares it, when
// another package or the universe does, and reports whether it did: a
// method the package inherits from another's trait names the trait's
// parameters, which the trait's arguments are put in place of, and a
// copy would be a parameter of its own that no argument reaches. A
// parameter the package declares, or one no declaration holds, which a
// substitution made, is written in full.
func (w *exportWriter) declaredParam(t *TypeParam) bool {
	if w.paramsIn(w.pkg)[t] != (paramAt{}) {
		return false
	}

	if w.inherited == nil {
		w.inherited = inheritedFrom(w.pkg)
	}

	for _, pkg := range w.inherited {
		at, ok := w.paramsIn(pkg)[t]
		if !ok {
			continue
		}

		w.uint(tagParam)
		if at.fn != nil {
			w.uint(paramOfFunc)
			w.object(at.fn)
		} else {
			w.uint(paramOfType)
			w.typ(at.owner)
			w.string(at.method)
		}

		w.uint(at.place)
		return true
	}

	return false
}

// paramsIn returns where pkg, or the universe for nil, declares each
// type parameter it declares, found once.
func (w *exportWriter) paramsIn(pkg *Package) map[*TypeParam]paramAt {
	params, ok := w.params[pkg]
	if !ok {
		params = paramsDeclared(pkg)
		w.params[pkg] = params
	}

	return params
}

// inheritedFrom returns the universe, as nil, and the other packages
// that declare the traits pkg's types and traits list, the traits they
// refine among them: those whose methods pkg's types inherit, whose
// signatures name the traits' type parameters.
func inheritedFrom(pkg *Package) []*Package {
	pkgs := []*Package{nil}
	add := func(traits []*Trait) {
		for _, tr := range traits {
			if tr == nil {
				continue
			}

			if tr.orig != nil {
				tr = tr.orig
			}

			if p := tr.obj.pkg; p != nil && p != pkg && !slices.Contains(pkgs, p) {
				pkgs = append(pkgs, p)
			}
		}
	}

	for _, name := range pkg.scope.Names() {
		if obj, ok := pkg.scope.elems[name].(*TypeName); ok {
			switch t := obj.typ.(type) {
			case *Named:
				add(t.impls)
				add(t.order)
			case *Trait:
				add(t.refines)
				add(t.order)
			}
		}
	}

	return pkgs
}

// paramsDeclared returns where pkg, or the universe for nil, declares
// each type parameter it declares: its types' and traits' own, a
// trait's Self, and those of its functions and of the methods its types
// and traits declare.
func paramsDeclared(pkg *Package) map[*TypeParam]paramAt {
	scope := Universe
	if pkg != nil {
		scope = pkg.scope
	}

	params := make(map[*TypeParam]paramAt)
	add := func(at paramAt, ps []*TypeParam) {
		for i, p := range ps {
			if _, ok := params[p]; !ok {
				at.place = uint64(i + 1)
				params[p] = at
			}
		}
	}

	addMethod := func(owner Type, f *Func) {
		if sig, ok := f.typ.(*Signature); ok {
			add(paramAt{owner: owner, method: f.name}, sig.tparams)
		}
	}

	for _, name := range scope.Names() {
		switch obj := scope.elems[name].(type) {
		case *Func:
			if sig, ok := obj.typ.(*Signature); ok {
				add(paramAt{fn: obj}, sig.tparams)
			}
		case *TypeName:
			switch t := obj.typ.(type) {
			case *Named:
				if t.obj != obj {
					continue
				}

				add(paramAt{owner: t}, t.tparams)
				for _, f := range t.OwnMethods() {
					addMethod(t, f)
				}
			case *Trait:
				if t.self != nil {
					params[t.self] = paramAt{owner: t}
				}

				add(paramAt{owner: t}, t.tparams)
				for _, f := range t.OwnMethods() {
					addMethod(t, f)
				}
			}
		}
	}

	return params
}

// noteMembers registers the members of every named type, type
// parameter and trait t holds, before the records of the bodies name
// any: a body's x.m names m by x's type, which the records of objects
// meet before the records of types write it.
func (w *exportWriter) noteMembers(t Type, seen map[Type]bool) {
	if t == nil || seen[t] {
		return
	}

	seen[t] = true
	switch t := t.(type) {
	case *Named:
		w.register(t)
		for _, a := range t.targs {
			w.noteMembers(a, seen)
		}
	case *TypeParam:
		w.register(t)
	case *Trait:
		w.register(t)
		for _, a := range t.targs {
			w.noteMembers(a, seen)
		}
	case *Pointer:
		w.noteMembers(t.elem, seen)
	case *Ref:
		w.noteMembers(t.elem, seen)
	case *Option:
		w.noteMembers(t.elem, seen)
	case *Slice:
		w.noteMembers(t.elem, seen)
	case *Array:
		w.noteMembers(t.elem, seen)
	case *Chan:
		w.noteMembers(t.elem, seen)
	case *Map:
		w.noteMembers(t.key, seen)
		w.noteMembers(t.value, seen)
	case *Result:
		w.noteMembers(t.val, seen)
		w.noteMembers(t.err, seen)
	case *Tuple:
		for _, e := range t.elems {
			w.noteMembers(e, seen)
		}
	case *Signature:
		for _, p := range t.params {
			w.noteMembers(p.typ, seen)
		}

		w.noteMembers(t.results, seen)
	}
}

// register notes the members a type written has, the methods, fields
// and variants made so far, by which a use in a body names one; the
// first type a member is found on names it.
func (w *exportWriter) register(t Type) {
	note := func(obj Object, kind int) {
		if _, ok := w.members[obj]; !ok && obj != nil {
			w.members[obj] = member{t, kind}
		}
	}

	switch t := t.(type) {
	case *Named:
		for _, m := range t.methods {
			note(m, memberMethod)
		}

		switch u := t.underlying.(type) {
		case *Struct:
			for _, f := range u.fields {
				note(f, memberField)
			}
		case *Enum:
			for _, v := range u.variants {
				note(v, memberVariant)
			}
		}
	case *TypeParam:
		for _, m := range t.methods {
			note(m, memberMethod)
		}

		for _, f := range t.fields {
			note(f, memberField)
		}
	case *Trait:
		for _, name := range t.MethodNames() {
			note(t.Method(name), memberMethod)
		}

		for _, f := range t.fields {
			note(f, memberField)
		}

		for _, m := range t.valueMethods {
			note(m, memberValueMethod)
		}

		for _, f := range t.valueFields {
			note(f, memberValueField)
		}
	}
}

// tuple writes a tuple; the empty one is Unit, which a reader takes as
// the one Unit.
func (w *exportWriter) tuple(t *Tuple) {
	if len(t.elems) == 0 {
		w.uint(tagUnit)
		return
	}

	w.uint(tagTuple)
	w.uint(uint64(len(t.elems)))
	for _, e := range t.elems {
		w.typ(e)
	}
}

// named writes a named type: one the universe or another package
// declares by its name, an instance by its declaration and arguments,
// and a declaration of the package in full, its parameters before its
// underlying type, which may name an instance of it.
func (w *exportWriter) named(n *Named) {
	switch {
	case n.orig != nil:
		w.uint(tagInstance)
		w.typ(n.orig)
		w.typeList(n.targs)
	case w.foreign(n.obj):
		return
	default:
		w.uint(tagNamed)
		w.object(n.obj)
		w.typeParams(n.tparams)
		w.typ(n.underlying)
		w.traits(n.impls)
		w.traits(n.order)
		w.uint(uint64(len(n.methods)))
		for _, m := range n.methods {
			w.object(m)
		}

		w.uint(uint64(n.copyState))
		w.uint(uint64(n.borrowState))
		w.uint(uint64(n.sendState))
		w.string(n.sendWhy)
		w.bool(n.refused)
		w.bool(n.ready)
	}
}

// trait writes a trait: one the universe or another package declares by
// its name, an instance by its declaration and arguments, and a
// declaration of the package in full.
func (w *exportWriter) trait(t *Trait) {
	switch {
	case t.orig != nil && t.targs == nil:
		w.uint(tagOperator)
		w.typ(t.orig)
		w.typ(t.rhs)
	case t.orig != nil:
		w.uint(tagTraitInstance)
		w.typ(t.orig)
		w.typeList(t.targs)
	case w.foreign(t.obj):
		return
	default:
		w.uint(tagTrait)
		w.object(t.obj)
		w.typ(t.self)
		w.typeParams(t.tparams)
		w.traits(t.refines)
		w.traits(t.order)
		w.vars(t.fields)
		w.funcs(t.required)
		w.funcs(t.defaults)
	}
}

// foreign writes the name of a type or trait the package does not
// declare, the universe's or another package's, and reports whether it
// did.
func (w *exportWriter) foreign(obj *TypeName) bool {
	switch {
	case obj.pkg == nil && Universe.Lookup(obj.name) == obj:
		w.uint(tagUniverse)
		w.string(obj.name)
	case obj.pkg != nil && obj.pkg != w.pkg:
		w.uint(tagImported)
		w.string(obj.pkg.path)
		w.string(obj.name)
	default:
		return false
	}

	return true
}

func (w *exportWriter) typeList(ts []Type) {
	w.uint(uint64(len(ts)))
	for _, t := range ts {
		w.typ(t)
	}
}

func (w *exportWriter) traits(ts []*Trait) {
	w.uint(uint64(len(ts)))
	for _, t := range ts {
		w.typ(traitOrNil(t))
	}
}

func (w *exportWriter) typeParams(ps []*TypeParam) {
	w.uint(uint64(len(ps)))
	for _, p := range ps {
		w.typ(p)
	}
}

func (w *exportWriter) vars(vs []*Var) {
	w.uint(uint64(len(vs)))
	for _, v := range vs {
		w.object(v)
	}
}

func (w *exportWriter) funcs(fs []*Func) {
	w.uint(uint64(len(fs)))
	for _, f := range fs {
		w.object(f)
	}
}

// object writes an object in full the first time and its index after;
// like a type, it gets its index before its parts are written. One the
// package does not declare is named by what holds it.
func (w *exportWriter) object(obj Object) {
	if obj == nil {
		w.uint(refNone)
		return
	}

	if i, ok := w.objects[obj]; ok {
		w.uint(i + refFirst)
		return
	}

	w.objects[obj] = uint64(len(w.objects))
	w.order = append(w.order, obj)
	w.uint(refNew)
	if w.reference(obj) {
		return
	}

	switch obj := obj.(type) {
	case *TypeName:
		w.uint(objTypeName)
		w.common(&obj.object)
	case *Var:
		w.uint(objVar)
		w.common(&obj.object)
		w.variable(obj)
	case *Const:
		w.uint(objConst)
		w.common(&obj.object)
		w.constant(obj.val)
		w.nodes.Node(obj.lit)
	case *Func:
		w.uint(objFunc)
		w.common(&obj.object)
		w.function(obj)
	case *Variant:
		w.uint(objVariant)
		w.common(&obj.object)
		w.typ(namedOrNil(obj.parent))
		w.vars(obj.fields)
		w.uint(uint64(obj.index))
	case *Part:
		w.uint(objPart)
		w.common(&obj.object)
		w.typ(obj.of)
		w.object(partOrNil(obj.in))
		w.bool(obj.variant)
	default:
		w.fail("a " + obj.Name() + " of a kind export data does not hold")
	}
}

// reference writes, for an object the package does not declare, what
// names it, and reports whether it did.
func (w *exportWriter) reference(obj Object) bool {
	switch m, isMember := w.members[obj]; {
	case obj.Pkg() == nil && Universe.Lookup(obj.Name()) == obj:
		w.uint(objUniverse)
		w.string(obj.Name())
	case obj.Pkg() != nil && obj.Pkg() != w.pkg:
		w.uint(objImported)
		w.string(obj.Pkg().path)
		w.string(obj.Name())
	case isPkgName(obj):
		pn := obj.(*PkgName)
		w.uint(objPkgName)
		w.string(pn.name)
		w.pos(pn.pos)
		w.string(pn.path)
	case isMember:
		w.uint(objMember)
		w.typ(m.owner)
		w.uint(uint64(m.kind))
		w.string(obj.Name())
	default:
		return false
	}

	if sig, ok := obj.Type().(*Signature); ok {
		if _, written := w.types[sig]; !written {
			w.typeOf[sig] = obj
		}
	}

	return true
}

// used writes an object a body uses, which is one written before, one
// something else names, one a body declared, or the name of a type
// parameter, which a match arm binds where the records of types say
// so; any other could only be written as a copy of itself, and is a
// mistake of the writer's.
func (w *exportWriter) used(obj Object) {
	_, known := w.objects[obj]
	_, isMember := w.members[obj]
	if !known && !isMember && obj.Pkg() == nil && Universe.Lookup(obj.Name()) != obj && !isPkgName(obj) && !isTypeParamName(obj) {
		w.fail("a body uses " + obj.Name() + ", which nothing names")
	}

	w.object(obj)
}

func isTypeParamName(obj Object) bool {
	tn, ok := obj.(*TypeName)
	if !ok {
		return false
	}

	_, ok = tn.typ.(*TypeParam)
	return ok
}

func isPkgName(obj Object) bool {
	_, ok := obj.(*PkgName)
	return ok
}

// fail records the first mistake of the writer's, which Export returns.
func (w *exportWriter) fail(msg string) {
	if w.err == nil {
		w.err = errors.New("export data of " + w.pkg.path + ": " + msg)
	}
}

// attributes writes the attributes written on the objects declared so
// far, their types and the syntax of their values.
func (w *exportWriter) attributes() {
	var objs []Object
	for _, obj := range w.order {
		if len(w.info.Attrs[obj]) > 0 {
			objs = append(objs, obj)
		}
	}

	w.uint(uint64(len(objs)))
	for _, obj := range objs {
		w.object(obj)
		attrs := w.info.Attrs[obj]
		w.uint(uint64(len(attrs)))
		for _, a := range attrs {
			w.typ(namedOrNil(a.Type))
			w.nodes.Node(a.Value)
		}
	}
}

// objectRecords writes the records of the node n that name objects:
// the objects it defines and uses, the variables a closure captures and
// the variant an x? wraps in. They come before the records of types, so
// that a function named by what holds it is written before its
// signature is, which is then written as the function's.
func (w *exportWriter) objectRecords(n ast.Node) {
	info := w.info
	id, isIdent := n.(*ast.Ident)
	lit, isLit := n.(*ast.FuncLit)
	try, isTry := n.(*ast.TryExpr)
	def, hasDef := info.Defs[id]
	use, hasUse := info.Uses[id]
	caps, hasCaps := info.Captures[lit]
	wrap, hasWrap := info.Wraps[try]
	w.mask(isIdent && hasDef, isIdent && hasUse, isLit && hasCaps, isTry && hasWrap)
	if isIdent && hasDef {
		w.object(def)
		if p, ok := def.(*Part); ok {
			sels := info.Parts[p]
			w.uint(uint64(len(sels)))
			for _, sel := range sels {
				w.nodes.Node(sel)
			}
		}
	}

	if isIdent && hasUse {
		w.used(use)
	}

	if isLit && hasCaps {
		w.uint(uint64(len(caps)))
		for _, c := range caps {
			w.used(c.Var)
			w.bool(c.Copied)
		}
	}

	if isTry && hasWrap {
		w.used(wrap)
	}
}

// typeRecords writes the records of the node n that hold types and
// values: an expression's type, whether it moves and its constant
// value, a generic call's instance and what a match arm on a type
// matches.
func (w *exportWriter) typeRecords(n ast.Node) {
	info := w.info
	e, isExpr := n.(ast.Expr)
	id, isIdent := n.(*ast.Ident)
	arm, isArm := n.(*ast.MatchArm)
	typ, hasType := info.Types[e]
	val, hasValue := info.Values[e]
	inst, hasInst := info.Instances[id]
	tarm, hasArm := info.Arms[arm]
	moves := isExpr && info.Moves[e]
	w.mask(isExpr && hasType, moves, isExpr && hasValue, isIdent && hasInst, isArm && hasArm)
	if isExpr && hasType {
		w.typ(typ)
	}

	if isExpr && hasValue {
		w.constant(val)
	}

	if isIdent && hasInst {
		w.typeList(inst.TypeArgs)
		w.typ(signatureOrNil(inst.Type))
	}

	if isArm && hasArm {
		w.typ(tarm.Type)
		w.typeParams(tarm.Binds)
		w.string(tarm.Kind)
	}
}

// mask writes which of a node's records follow, one bit each, in the
// order given.
func (w *exportWriter) mask(has ...bool) {
	var m uint64
	for i, h := range has {
		if h {
			m |= 1 << i
		}
	}

	w.uint(m)
}

// common writes what every object has: its name, position, whether the
// package's scope holds it, and its type.
func (w *exportWriter) common(o *object) {
	w.string(o.name)
	w.pos(o.pos)
	w.bool(o.pkg == w.pkg)
	w.typ(o.typ)
}

func (w *exportWriter) variable(v *Var) {
	var flags uint64
	for _, f := range [...]struct {
		set  bool
		flag uint64
	}{{v.field, varField}, {v.global, varGlobal}, {v.kept, varKept}, {v.lent, varLent}, {v.keptBy != nil, varKeptBy}} {
		if f.set {
			flags |= f.flag
		}
	}

	w.uint(flags)
	w.uint(uint64(v.def))
	if v.keptBy != nil {
		w.string(v.keptBy.how)
		w.position(v.keptBy.at)
	}
}

// function writes a function's flags, the trait a default method came
// from, and the origin of a method made from a trait's: a default a
// type inherited, or a standard trait's method derived from its
// fields.
func (w *exportWriter) function(f *Func) {
	owner, list, index := originOf(f)
	var flags uint64
	for _, b := range [...]struct {
		set  bool
		flag uint64
	}{{f.derived, funcDerived}, {f.static, funcStatic}, {f.word, funcWord}, {f.bound, funcBound}, {owner != nil, funcOrigin}} {
		if b.set {
			flags |= b.flag
		}
	}

	w.uint(flags)
	w.typ(traitOrNil(f.trait))
	if owner != nil {
		w.typ(owner)
		w.uint(uint64(list))
		w.uint(uint64(index))
	}

	w.nodes.Node(funcDeclOrNil(f.decl))
}

// constant writes a folded value: its kind, then the part that holds it.
func (w *exportWriter) constant(c Constant) {
	w.uint(uint64(c.kind))
	switch c.kind {
	case ConstInt:
		w.int(int64(c.i.Sign()))
		b := c.i.Bytes()
		w.uint(uint64(len(b)))
		w.buf = append(w.buf, b...)
	case ConstFloat:
		w.uint(math.Float64bits(c.f))
	case ConstBool:
		w.bool(c.b)
	case ConstString:
		w.string(c.s)
	}
}

// basicCode is a basic type's kind, or for an alias, byte or rune, a
// code past the kinds, so that the alias reads back under its name.
func basicCode(b *Basic) uint64 {
	if Typ[b.kind] == b {
		return uint64(b.kind)
	}

	for i, a := range aliases {
		if a == b {
			return uint64(len(Typ) + i)
		}
	}

	return uint64(b.kind)
}

// originOf returns where a declaration's method came from, when it
// was made from a trait's: the trait, which of its lists and the index
// in it; a default a type inherited is in the trait it came from, and a
// derived method in the standard trait's required ones.
func originOf(f *Func) (owner *Trait, list, index int) {
	if f.origin == nil {
		return nil, 0, 0
	}

	if f.trait != nil {
		if i := slices.Index(f.trait.defaults, f.origin); i >= 0 {
			return f.trait, originDefaults, i
		}
	}

	for _, t := range standardTraits {
		if i := slices.Index(t.required, f.origin); i >= 0 {
			return t, originRequired, i
		}
	}

	return nil, 0, 0
}

// The typed nils a writer writes as no type or no object: a nil
// pointer of a concrete type is not a nil interface.

func objectOrNil(v *Var) Object {
	if v == nil {
		return nil
	}

	return v
}

func traitOrNil(t *Trait) Type {
	if t == nil {
		return nil
	}

	return t
}

func partOrNil(p *Part) Object {
	if p == nil {
		return nil
	}

	return p
}

func signatureOrNil(s *Signature) Type {
	if s == nil {
		return nil
	}

	return s
}

func funcDeclOrNil(d *ast.FuncDecl) ast.Node {
	if d == nil {
		return nil
	}

	return d
}

func namedOrNil(n *Named) Type {
	if n == nil {
		return nil
	}

	return n
}

// intOf returns the integer a ConstInt holds, from its sign and bytes.
func intOf(sign int64, b []byte) *big.Int {
	i := new(big.Int).SetBytes(b)
	if sign < 0 {
		i.Neg(i)
	}

	return i
}
