// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"math"
	"math/big"
	"reflect"
	"slices"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// Export data: what a checked package declares, written once so that a
// build reads it in place of the package's source. A header, the
// package's name, path and files, an index of its declarations by name,
// the number of elements of each kind and the body's size, by which a
// reader refuses data cut short before reading any, and the header's
// CRC-32C; a table of where each element begins and the CRC-32C of its
// bytes; then the body, the elements, each after its length. Each string, file, type,
// object, unit of syntax and unit's records is an element, written
// whole, and names any other by its index, never holding one inside it,
// so that a reader decodes any element alone, in any order, at the
// offset the table gives: a build decodes the declarations its program
// looks up and what they name, and nothing else. A type that mentions
// itself, a struct holding an Option of itself, names itself by its
// index and reads back as one value. A type or a trait of another
// package is named by its package's path and its name, and one the
// universe declares by its name alone.
//
// The syntax another package's program writes code from, the body of a
// generic function, method or trait default, a field's default, an
// attribute's value or a struct constant's literal, is a unit: its nodes
// numbered from the unit's first, then the checker's records for each,
// so that a program writes the instances of a generic function from
// them as from the source. An object a body names that the package does
// not declare is named by what holds it: the universe, another package
// and its name, or a type and the member's name, which the reader looks
// up as the checker did.

const (
	// exportMagic begins every export data and says its version: data of
	// another version is read as missing, and made again.
	exportMagic = "snello export 5\n"

	// refNone is a reference to nothing; a reference to an element is
	// its index in its kind plus one.
	refNone = 0

	// entryWidth is the width of an element's entry in the table, its
	// offset and the CRC-32C of its bytes, 4 bytes each, so that a reader
	// finds an element by its index alone and refuses one changed since
	// it was written the first time it reads it; sumWidth is the width of
	// the header's CRC-32C, which follows it.
	entryWidth = 8
	sumWidth   = 4
)

// The kinds of element, in the order the table lists them. A unit's
// records are an element of their own, written once every declaration
// is, so that a member they name is written where its type declares
// it, and read once the declarations a reader asked for are whole.
const (
	elemString = iota
	elemFile
	elemType
	elemObject
	elemUnit
	elemRecords
	elemKinds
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
	tagLength   // the length an instance gives a length parameter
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
	varKeep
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

// castagnoli is the table of CRC-32C, the checksum the processors
// compute in hardware.
var castagnoli = crc32.MakeTable(crc32.Castagnoli)

// An exportWriter writes one package's export data: the index of each
// string, file, type, object and unit written, and where each element
// of each kind begins in the body.
type exportWriter struct {
	buf       []byte // the element being written
	body      []byte
	entries   [elemKinds][]tableEntry
	spare     [][]byte // the buffers of elements written, for the next to reuse
	pkg       *Package
	info      *Info
	fset      *token.FileSet
	nodes     *ast.NodeWriter // the unit being written's
	strings   map[string]int
	files     map[*token.File]int
	types     map[Type]int
	objects   map[Object]int
	units     map[ast.Node]int
	members   map[Object]member                   // the methods, fields and variants of the types written, by which a body's use names them
	typeOf    map[Type]Object                     // the signatures of the functions named by what holds them, written as theirs
	params    map[*Package]map[*TypeParam]paramAt // the type parameters each package declares, the universe's under nil (paramsDeclared)
	inherited []*Package                          // the packages whose traits the package's types and traits list (inheritedFrom)
	records   []recordsToWrite                    // the records of the units written, written once the declarations are
	err       error
}

// A tableEntry is where an element begins in the body and the CRC-32C
// of its bytes.
type tableEntry struct {
	offset, sum uint32
}

// recordsToWrite is the records of a unit whose nodes are written: by
// the nodes they are of, the element they are.
type recordsToWrite struct {
	nodes *ast.NodeWriter
	index int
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
		strings: make(map[string]int),
		files:   make(map[*token.File]int),
		types:   make(map[Type]int),
		objects: make(map[Object]int),
		units:   make(map[ast.Node]int),
		members: make(map[Object]member),
		typeOf:  make(map[Type]Object),
		params:  make(map[*Package]map[*TypeParam]paramAt),
	}

	header := binary.AppendUvarint(nil, uint64(len(pkg.name)))
	header = append(header, pkg.name...)
	header = binary.AppendUvarint(header, uint64(len(pkg.path)))
	header = append(header, pkg.path...)
	header = binary.AppendUvarint(header, boolBit(pkg.std))
	header = binary.AppendUvarint(header, uint64(len(files)))
	for _, f := range files {
		header = binary.AppendUvarint(header, w.fileRef(f))
	}

	names := pkg.scope.Names()
	header = binary.AppendUvarint(header, uint64(len(names)))
	for _, name := range names {
		header = binary.AppendUvarint(header, uint64(len(name)))
		header = append(header, name...)
		header = binary.AppendUvarint(header, w.objectRef(pkg.scope.elems[name]))
	}

	w.writeRecords()
	if w.err != nil {
		return nil, w.err
	}

	for _, entries := range w.entries {
		header = binary.AppendUvarint(header, uint64(len(entries)))
	}

	header = binary.AppendUvarint(header, uint64(len(w.body)))

	out := append([]byte(exportMagic), binary.AppendUvarint(nil, uint64(len(header)))...)
	out = append(out, header...)
	out = binary.LittleEndian.AppendUint32(out, crc32.Checksum(header, castagnoli))
	for _, entries := range w.entries {
		for _, e := range entries {
			out = binary.LittleEndian.AppendUint32(out, e.offset)
			out = binary.LittleEndian.AppendUint32(out, e.sum)
		}
	}

	return append(out, w.body...), nil
}

// The Encoder a NodeWriter writes syntax through.

func (w *exportWriter) Uint(x uint64)   { w.uint(x) }
func (w *exportWriter) Int(x int64)     { w.int(x) }
func (w *exportWriter) String(s string) { w.string(s) }
func (w *exportWriter) Pos(p token.Pos) { w.pos(p) }

// element gives the next index of an element of kind, its offset in
// the table to be set once it is written.
func (w *exportWriter) element(kind int) int {
	w.entries[kind] = append(w.entries[kind], tableEntry{})
	return len(w.entries[kind]) - 1
}

// begin starts an element, written in a buffer of its own so that an
// element it names is written whole before it, and returns the buffer
// of the element it was writing.
func (w *exportWriter) begin() []byte {
	outer := w.buf
	w.buf = nil
	if n := len(w.spare); n > 0 {
		w.buf, w.spare = w.spare[n-1][:0], w.spare[:n-1]
	}

	return outer
}

// end puts the element written into the body as the element index of
// kind, after its length, and goes back to writing outer.
func (w *exportWriter) end(kind, index int, outer []byte) {
	if len(w.body) > math.MaxUint32 {
		w.fail("a body past the offsets the table holds")
	}

	w.entries[kind][index] = tableEntry{uint32(len(w.body)), crc32.Checksum(w.buf, castagnoli)}
	w.body = binary.AppendUvarint(w.body, uint64(len(w.buf)))
	w.body = append(w.body, w.buf...)
	w.spare = append(w.spare, w.buf)
	w.buf = outer
}

// boolBit is 1 for true and 0 for false.
func boolBit(b bool) uint64 {
	if b {
		return 1
	}

	return 0
}

func (w *exportWriter) uint(x uint64) { w.buf = binary.AppendUvarint(w.buf, x) }

func (w *exportWriter) int(x int64) { w.buf = binary.AppendVarint(w.buf, x) }

func (w *exportWriter) bool(b bool) {
	if b {
		w.buf = append(w.buf, 1)
		return
	}

	w.buf = append(w.buf, 0)
}

// string writes a reference to s, an element of its length and bytes.
func (w *exportWriter) string(s string) { w.uint(w.stringRef(s)) }

func (w *exportWriter) stringRef(s string) uint64 {
	if i, ok := w.strings[s]; ok {
		return uint64(i) + 1
	}

	i := w.element(elemString)
	w.strings[s] = i
	outer := w.begin()
	w.uint(uint64(len(s)))
	w.buf = append(w.buf, s...)
	w.end(elemString, i, outer)
	return uint64(i) + 1
}

// pos writes a position as its file and its offset in it.
func (w *exportWriter) pos(p token.Pos) {
	f := w.fset.File(p)
	if !p.IsValid() || f == nil {
		w.uint(refNone)
		return
	}

	w.uint(w.fileRef(f))
	w.uint(uint64(f.Offset(p)))
}

// fileRef returns a reference to f, an element of its name, size and
// the offsets its lines begin at, so that a reader adds it to its own
// set.
func (w *exportWriter) fileRef(f *token.File) uint64 {
	if i, ok := w.files[f]; ok {
		return uint64(i) + 1
	}

	i := w.element(elemFile)
	w.files[f] = i
	outer := w.begin()
	w.string(f.Name())
	w.uint(uint64(f.Size()))
	lines := f.Lines()
	w.uint(uint64(len(lines)))
	last := 0
	for _, l := range lines {
		w.uint(uint64(l - last))
		last = l
	}

	w.end(elemFile, i, outer)
	return uint64(i) + 1
}

// position writes a resolved position, which a message quotes.
func (w *exportWriter) position(p token.Position) {
	w.string(p.Filename)
	w.uint(uint64(p.Offset))
	w.uint(uint64(p.Line))
	w.uint(uint64(p.Column))
}

// typ writes a reference to a type. A type gets its index before its
// parts are written, so that a part that mentions it names it by the
// index.
func (w *exportWriter) typ(t Type) {
	if t == nil {
		w.uint(refNone)
		return
	}

	if i, ok := w.types[t]; ok {
		w.uint(uint64(i) + 1)
		return
	}

	i := w.element(elemType)
	w.types[t] = i
	w.uint(uint64(i) + 1)
	outer := w.begin()
	w.typeElement(t)
	w.end(elemType, i, outer)
}

// typeElement writes the element of a type: its kind and its parts.
func (w *exportWriter) typeElement(t Type) {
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
		if t.len == unknownLen { // a shape's array, [N]E: the parameter its length is
			w.typ(t.lenParam)
		}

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

		w.bool(t.length)
		w.register(t)
	case *Length:
		w.uint(tagLength)
		w.int(t.n)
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
		switch obj := scope.Lookup(name).(type) {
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
		if t.lenParam != nil {
			w.noteMembers(t.lenParam, seen)
		}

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

// object writes a reference to an object, which, like a type, gets its
// index before its parts are written.
func (w *exportWriter) object(obj Object) { w.uint(w.objectRef(obj)) }

func (w *exportWriter) objectRef(obj Object) uint64 {
	if obj == nil {
		return refNone
	}

	if i, ok := w.objects[obj]; ok {
		return uint64(i) + 1
	}

	i := w.element(elemObject)
	w.objects[obj] = i
	outer := w.begin()
	w.objectElement(obj)
	w.end(elemObject, i, outer)
	return uint64(i) + 1
}

// objectElement writes the element of an object: one the package does
// not declare named by what holds it, one it does in full, followed by
// the attributes written on it.
func (w *exportWriter) objectElement(obj Object) {
	if w.reference(obj) {
		return
	}

	defer w.attributes(obj)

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
		w.unit(obj.lit)
		w.typ(paramOrNil(obj.length))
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
// names it, and reports whether it did. A method, field or variant is
// named by its type and its name whatever package declares the type,
// before another package's object is taken for one of its top-level
// names: a field of another package's struct, strconv.Error's Msg,
// is no name of strconv's scope, and a body that reads it would read
// back as damaged.
func (w *exportWriter) reference(obj Object) bool {
	switch m, isMember := w.members[obj]; {
	case obj.Pkg() == nil && Universe.Lookup(obj.Name()) == obj:
		w.uint(objUniverse)
		w.string(obj.Name())
	case isMember:
		w.uint(objMember)
		w.typ(m.owner)
		w.uint(uint64(m.kind))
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
// parameter or a shape's length, [N]E's N, which a match arm binds
// where the records of types say so; any other could only be written
// as a copy of itself, and is a mistake of the writer's.
func (w *exportWriter) used(obj Object) {
	_, known := w.objects[obj]
	_, isMember := w.members[obj]
	if !known && !isMember && obj.Pkg() == nil && Universe.Lookup(obj.Name()) != obj && !isPkgName(obj) && !isTypeParamName(obj) && !isShapeLength(obj) {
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

// isShapeLength reports whether obj is the length of an arm's shape,
// [N]E's N, which the arm declares and its records of types bind.
func isShapeLength(obj Object) bool {
	k, ok := obj.(*Const)
	return ok && k.length != nil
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

// attributes writes the attributes written on obj, their types and the
// syntax of their values.
func (w *exportWriter) attributes(obj Object) {
	attrs := w.info.Attrs[obj]
	w.uint(uint64(len(attrs)))
	for _, a := range attrs {
		w.typ(namedOrNil(a.Type))
		w.unit(a.Value)
	}
}

// unit writes a reference to the syntax root holds, a body, a default,
// an attribute's value or a literal: an element of its nodes, numbered
// from the unit's first, and the index of their records, which
// writeRecords writes.
func (w *exportWriter) unit(root ast.Node) {
	if root == nil || reflect.ValueOf(root).IsNil() {
		w.uint(refNone)
		return
	}

	if i, ok := w.units[root]; ok {
		w.uint(uint64(i) + 1)
		return
	}

	i := w.element(elemUnit)
	w.units[root] = i
	w.uint(uint64(i) + 1)
	outer := w.begin()
	nodes := ast.NewNodeWriter(w)
	nodes.Node(root)
	if err := nodes.Err(); err != nil && w.err == nil {
		w.err = err
	}

	records := w.element(elemRecords)
	w.records = append(w.records, recordsToWrite{nodes: nodes, index: records})
	w.uint(uint64(records))
	w.end(elemUnit, i, outer)
}

// writeRecords writes the records of every unit written, after the
// declarations, and of the units they write in turn: first the members
// of the types the unit's nodes have, by which a use names them, then
// the checker's records of each node, those that name objects before
// those that hold types.
func (w *exportWriter) writeRecords() {
	for len(w.records) > 0 && w.err == nil {
		u := w.records[0]
		w.records = w.records[1:]
		outer := w.begin()
		w.nodes = u.nodes
		seen := make(map[Type]bool)
		for i := range w.nodes.Count() {
			if e, ok := w.nodes.Numbered(i).(ast.Expr); ok {
				w.noteMembers(w.info.Types[e], seen)
			}
		}

		for i := 0; i < w.nodes.Count() && w.err == nil; i++ { // a part's selectors are nodes, whose records follow in turn
			w.objectRecords(w.nodes.Numbered(i))
		}

		for i := 0; i < w.nodes.Count() && w.err == nil; i++ {
			w.typeRecords(w.nodes.Numbered(i))
		}

		if err := w.nodes.Err(); err != nil && w.err == nil {
			w.err = err
		}

		w.end(elemRecords, u.index, outer)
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
	}{{v.field, varField}, {v.global, varGlobal}, {v.kept, varKept}, {v.keep(), varKeep}, {v.lent(), varLent}, {v.keptBy != nil, varKeptBy}} {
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

	if v.def != 0 {
		w.unit(v.Default())
	}

	w.uint(uint64(w.pkg.inits[v])) // none for a variable that is no package's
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

	w.unit(f.Decl())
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

func paramOrNil(param *TypeParam) Type {
	if param == nil {
		return nil
	}

	return param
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
