// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"math"
	"slices"
	"unsafe"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// maxFileSize bounds the size of a source file export data names, so
// that a damaged size adds no file of a size no source has.
const maxFileSize = 1 << 30

var (
	// errExportData is what reading export data that is damaged, or of
	// another version, gives: the data is read as missing and made
	// again, never trusted.
	errExportData = errors.New("export data damaged")

	// What a reader keeps of an element it is reading, which a reference
	// from inside it finds: a type or unit named by a part of its own,
	// which no writer writes, or an object found elsewhere, not yet
	// found.
	typeBeingRead   Type     = &Tuple{}
	objectBeingRead Object   = &Var{}
	unitBeingRead   ast.Node = &ast.BadExpr{}
)

// An exportReader reads one package's export data: the body, from
// which it decodes an element a reference names at the offset the
// table gives, each once, kept by its index. The strings it reads are
// the data's own bytes, never copied, which the data, never written,
// keeps. The first mistake it meets sets err, and every read after it
// gives nothing, so that every loop stops, and the reader returns the
// error.
type exportReader struct {
	data   []byte // the body
	at     int    // where the next read begins
	table  []byte // the entry of each element, entryWidth bytes each, by kind
	first  [elemKinds]int
	counts [elemKinds]int
	fset   *token.FileSet
	imp    Importer
	info   *Info
	nodes  *ast.NodeReader // the unit being read's
	pkg    *Package
	err    error

	strings []string
	files   []*token.File
	types   []Type
	objects []Object
	units   []ast.Node
	names   []string // the names of the declarations of the package's scope, sorted
	decls   []int    // the index of each one's object, beside its name
	depth   int      // the declarations being read, one inside another's, whose records wait for the outermost

	ownTraits []*Trait        // the traits the package declares, resolved once every one is read
	instances []*Trait        // the instances of the predeclared generic traits read, one per argument list, as a check keeps its own (Checker.traitInstance)
	origins   []origin        // the methods made from a trait's, whose origins are in place once the traits are filled
	records   []recordsToRead // the records of the units read, read once the declarations asked for are whole
}

// recordsToRead is the records of a unit whose nodes are read: the
// element they are, by the nodes they are of.
type recordsToRead struct {
	nodes *ast.NodeReader
	index int
}

// An origin is a method made from a trait's, the method at index in
// one of the trait's lists.
type origin struct {
	fn    *Func
	trait *Trait
	list  int
	index int
}

// OpenExportInto opens a package's export data into pkg, a package
// importers hold already (LazyPackage), reading the header alone: the
// package's name, path and files, which it adds to fset and returns, and
// the names it declares, each of whose declarations pkg's scope reads
// the first time it is looked up, with what that declaration holds,
// loading the packages it names through imp and recording what the
// checker recorded of its syntax into info. A program pays for the
// declarations it names, never for the rest of the package. Data that
// names another path is refused; data a later read finds damaged marks
// the package damaged (Package.Damaged), its scope giving nothing more.
func OpenExportInto(pkg *Package, data []byte, fset *token.FileSet, imp Importer, info *Info) ([]*token.File, error) {
	r, files, err := openExport(pkg, data, fset, imp, info)
	if err != nil {
		return nil, err
	}

	pkg.scope.lazy = &lazyScope{names: r.names, find: r.declaration}
	return files, nil
}

// openExport reads the header of a package's export data into pkg, its
// name, path and files and the index of its declarations, and returns
// the reader of its body, which decodes a declaration as it is asked
// for (declaration).
func openExport(pkg *Package, data []byte, fset *token.FileSet, imp Importer, info *Info) (*exportReader, []*token.File, error) {
	if len(data) < len(exportMagic) || string(data[:len(exportMagic)]) != exportMagic {
		return nil, nil, errExportData
	}

	if info == nil {
		info = &Info{} // the records read and dropped, for a caller that keeps none
	}

	makeRecords(info)
	h := &exportReader{data: data[len(exportMagic):]}
	header := h.bytes()
	rest := h.data[h.at:]
	if h.err != nil || len(rest) < sumWidth || binary.LittleEndian.Uint32(rest) != crc32.Checksum(header, castagnoli) {
		return nil, nil, errExportData
	}

	rest = rest[sumWidth:]

	r := &exportReader{fset: fset, imp: imp, info: info, pkg: pkg}
	h = &exportReader{data: header}
	name, path := h.bytes(), h.bytes()
	if pkg.path != "" && string(path) != pkg.path {
		h.fail()
	}

	pkg.name, pkg.path, pkg.std = string(name), string(path), h.bool()
	fileRefs := make([]uint64, h.count())
	for i := range fileRefs {
		fileRefs[i] = h.uint()
	}

	r.names = make([]string, h.count())
	r.decls = make([]int, len(r.names))
	for i := range r.names {
		r.names[i] = h.text()
		r.decls[i] = int(h.index()) - 1
		if i > 0 && r.names[i] <= r.names[i-1] { // sorted, each once
			h.fail()
		}
	}

	elements := 0
	for kind := range elemKinds {
		r.first[kind], r.counts[kind] = elements, h.index() // bounded by the table's size below
		elements += r.counts[kind]
	}

	size := h.uint()
	if h.err != nil || h.at != len(h.data) || elements > len(rest)/entryWidth || size != uint64(len(rest)-elements*entryWidth) || elements > math.MaxInt32 {
		return nil, nil, errExportData
	}

	r.table, r.data = rest[:elements*entryWidth], rest[elements*entryWidth:]
	r.strings = make([]string, r.counts[elemString])
	r.files = make([]*token.File, r.counts[elemFile])
	r.types = make([]Type, r.counts[elemType])
	r.objects = make([]Object, r.counts[elemObject])
	r.units = make([]ast.Node, r.counts[elemUnit])
	for _, i := range r.decls {
		if i < 0 || i >= r.counts[elemObject] {
			return nil, nil, errExportData
		}
	}

	files := make([]*token.File, len(fileRefs))
	for i, ref := range fileRefs {
		if ref == refNone || ref > uint64(r.counts[elemFile]) {
			return nil, nil, errExportData
		}

		files[i] = r.fileAt(int(ref - 1))
	}

	if r.err != nil {
		return nil, nil, errExportData
	}

	return r, files, nil
}

// The Decoder a NodeReader reads syntax through.

func (r *exportReader) Uint() uint64   { return r.uint() }
func (r *exportReader) Int() int64     { return r.int() }
func (r *exportReader) String() string { return r.string() }
func (r *exportReader) Pos() token.Pos { return r.pos() }

// Len returns the bytes left to read, none after a mistake: the most
// elements a list read from them can have.
func (r *exportReader) Len() int {
	if r.err != nil || r.at > len(r.data) {
		return 0
	}

	return len(r.data) - r.at
}

// declaration reads the declaration of the package's scope named name,
// which goes into the scope as it is read, and, once the outermost
// declaration being read is whole, the records of what it holds; it
// returns nil when the index has none or the data is damaged.
func (r *exportReader) declaration(name string) Object {
	i, ok := slices.BinarySearch(r.names, name)
	if !ok || r.err != nil {
		return nil
	}

	off := r.decls[i]
	r.depth++
	obj := r.objectAt(off)
	r.depth--
	if r.depth == 0 {
		r.finish()
	}

	if r.err != nil {
		r.damaged()
		return nil
	}

	return obj
}

func (r *exportReader) fail() {
	if r.err == nil {
		r.err = errExportData
	}
}

func (r *exportReader) uint() uint64 {
	if r.err != nil || r.at > len(r.data) {
		r.fail()
		return 0
	}

	x, n := binary.Uvarint(r.data[r.at:])
	if n <= 0 {
		r.fail()
		return 0
	}

	r.at += n
	return x
}

func (r *exportReader) int() int64 {
	if r.err != nil || r.at > len(r.data) {
		r.fail()
		return 0
	}

	x, n := binary.Varint(r.data[r.at:])
	if n <= 0 {
		r.fail()
		return 0
	}

	r.at += n
	return x
}

func (r *exportReader) bool() bool {
	return r.uint() != 0
}

// index reads a count, an index, a line or an offset, which is never
// past what a source holds, maxFileSize: a damaged number is a mistake,
// never an int that wraps negative.
func (r *exportReader) index() int {
	n := r.uint()
	if n > maxFileSize {
		r.fail()
		return 0
	}

	return int(n)
}

// count reads the length of a list, which cannot exceed the bytes left,
// since every element takes one at least.
func (r *exportReader) count() int {
	n := r.uint()
	if n > uint64(r.Len()) {
		r.fail()
		return 0
	}

	return int(n)
}

// text reads a length and as many bytes, as a string of the data's own
// bytes.
func (r *exportReader) text() string {
	b := r.bytes()
	if len(b) == 0 {
		return ""
	}

	return unsafe.String(&b[0], len(b))
}

// bytes reads a length and as many bytes.
func (r *exportReader) bytes() []byte {
	n := r.count()
	if r.err != nil {
		return nil
	}

	b := r.data[r.at : r.at+n]
	r.at += n
	return b
}

// ref reads a reference to an element of kind: none, as -1, or its
// index.
func (r *exportReader) ref(kind int) int {
	x := r.uint()
	switch {
	case x == refNone || r.err != nil:
		return -1
	case x > uint64(r.counts[kind]):
		r.fail()
		return -1
	}

	return int(x - 1)
}

// seek moves the reader to the element index of kind, refusing one
// whose bytes are not those its CRC-32C was taken of, and returns where
// it was, for the reader to go back to once the element is read. Each
// element is sought once, the first time it is read.
func (r *exportReader) seek(kind, index int) int {
	at := r.at
	entry := r.table[(r.first[kind]+index)*entryWidth:]
	off, sum := uint64(binary.LittleEndian.Uint32(entry)), binary.LittleEndian.Uint32(entry[4:])
	r.at = len(r.data)
	if off >= uint64(len(r.data)) {
		r.fail()
		return at
	}

	size, k := binary.Uvarint(r.data[off:])
	start := off + uint64(k)
	if k <= 0 || size > uint64(len(r.data))-start || crc32.Checksum(r.data[start:start+size], castagnoli) != sum {
		r.fail()
		return at
	}

	r.at = int(start)
	return at
}

// string reads a reference to a string, whose bytes are the data's.
func (r *exportReader) string() string {
	i := r.ref(elemString)
	if i < 0 {
		r.fail()
		return ""
	}

	if s := r.strings[i]; s != "" {
		return s
	}

	at := r.seek(elemString, i)
	s := r.text()
	r.at = at
	r.strings[i] = s
	return s
}

// pos reads a position: its file, added to the set the first time, and
// its offset in it.
func (r *exportReader) pos() token.Pos {
	i := r.ref(elemFile)
	if i < 0 {
		return token.NoPos
	}

	f := r.fileAt(i)

	offset := r.uint()
	if r.err != nil || f == nil || offset > uint64(f.Size()) {
		r.fail()
		return token.NoPos
	}

	return f.Pos(int(offset))
}

// fileAt returns the file element index, read the first time.
func (r *exportReader) fileAt(index int) *token.File {
	if f := r.files[index]; f != nil {
		return f
	}

	at := r.seek(elemFile, index)
	f := r.readFile()
	r.at = at
	r.files[index] = f
	return f
}

// readFile reads a file: its name, its size and the offsets its lines
// begin at.
func (r *exportReader) readFile() *token.File {
	name := r.string()
	size := r.uint()
	if size > maxFileSize || r.err != nil {
		r.fail()
		return nil
	}

	return r.file(name, int(size))
}

// file returns the set's file of the given name and size, adding it the
// first time with the line starts it reads: a file one package's export
// data names, another's may name too, for a method a type there
// inherited from a trait here.
func (r *exportReader) file(name string, size int) *token.File {
	for _, f := range r.fset.Files() {
		if f.Name() == name && f.Size() == size {
			return f
		}
	}

	n := r.count()
	lines := make([]int, 0, n)
	line := 0
	for ; n > 0 && r.err == nil; n-- {
		line += r.index()
		lines = append(lines, line)
	}

	if r.err != nil {
		return nil
	}

	f := r.fset.AddFileLines(name, size, lines)
	if f == nil {
		r.fail()
	}

	return f
}

func (r *exportReader) position() token.Position {
	return token.Position{Filename: r.string(), Offset: r.index(), Line: r.index(), Column: r.index()}
}

// typ reads a type. One that holds parts is made and given its index
// before its parts are read, so that a part that mentions it finds it;
// one the reader finds elsewhere, a basic type, the universe's or
// another package's, or an instance, gets its index once found.
func (r *exportReader) typ() Type {
	i := r.ref(elemType)
	if i < 0 {
		return nil
	}

	return r.typeAt(i)
}

// typeAt reads the type element index, the first time.
func (r *exportReader) typeAt(index int) Type {
	switch t := r.types[index]; t {
	case typeBeingRead:
		r.fail()
		return nil
	case nil:
	default:
		return t
	}

	r.types[index] = typeBeingRead
	at := r.seek(elemType, index)
	t := r.newType(index)
	r.at = at
	if r.err != nil {
		return nil
	}

	r.types[index] = t
	return t
}

// newType reads the type written in full at index.
func (r *exportReader) newType(index int) Type {
	switch tag := r.uint(); tag {
	case tagBasic:
		return r.basic()
	case tagUnit:
		return Unit
	case tagPointer:
		t := &Pointer{}
		r.types[index] = t
		t.elem = r.typ()
		return t
	case tagRef:
		t := &Ref{}
		r.types[index] = t
		t.mut = r.bool()
		t.elem = r.typ()
		return t
	case tagOption:
		t := &Option{}
		r.types[index] = t
		t.elem = r.typ()
		return t
	case tagResult:
		t := &Result{}
		r.types[index] = t
		t.val = r.typ()
		t.err = r.typ()
		return t
	case tagSlice:
		t := &Slice{}
		r.types[index] = t
		t.elem = r.typ()
		return t
	case tagArray:
		t := &Array{}
		r.types[index] = t
		switch t.len = r.int(); {
		case t.len == unknownLen: // a shape's array, [N]E
			t.lenParam, _ = r.typ().(*TypeParam)
			if t.lenParam == nil {
				r.fail()
			}
		case t.len < 0:
			r.fail()
		}

		t.elem = r.typ()
		return t
	case tagMap:
		t := &Map{}
		r.types[index] = t
		t.key = r.typ()
		t.value = r.typ()
		return t
	case tagChan:
		t := &Chan{}
		r.types[index] = t
		dir := r.uint()
		if dir > uint64(RecvOnly) { // the last direction
			r.fail()
		}

		t.dir = ChanDir(dir)
		t.elem = r.typ()
		return t
	case tagTuple:
		t := &Tuple{}
		r.types[index] = t
		t.elems = r.typeList()
		return t
	case tagSignature:
		return r.signature(index)
	case tagStruct:
		t := &Struct{}
		r.types[index] = t
		t.fields = r.vars()
		return t
	case tagEnum:
		t := &Enum{}
		r.types[index] = t
		for n := r.count(); n > 0 && r.err == nil; n-- {
			v, _ := r.object().(*Variant)
			t.variants = append(t.variants, v)
		}

		return t
	case tagNamed:
		return r.named(index)
	case tagInstance:
		return r.instance(index)
	case tagTypeParam:
		return r.typeParam(index)
	case tagTrait:
		return r.trait(index)
	case tagTraitInstance:
		return r.traitInstance()
	case tagOperator:
		orig, _ := r.typ().(*Trait)
		rhs := r.typ()
		if orig == nil || len(orig.required) == 0 {
			r.fail()
			return nil
		}

		return newOperatorInstance(orig, rhs)
	case tagUniverse:
		return r.declared(Universe.Lookup(r.string()))
	case tagTypeOf:
		if obj := r.object(); obj != nil {
			return obj.Type()
		}

		r.fail()
		return nil
	case tagParam:
		return r.declaredParam()
	case tagLength:
		t := NewLength(r.int())
		r.types[index] = t
		return t
	case tagImported:
		path, name := r.string(), r.string()
		if pkg := r.load(path); pkg != nil {
			return r.declared(pkg.scope.Lookup(name))
		}

		return nil
	}

	r.fail()
	return nil
}

func (r *exportReader) basic() Type {
	code := r.uint()
	switch {
	case code < uint64(len(Typ)):
		return Typ[code]
	case code < uint64(len(Typ)+len(aliases)):
		return aliases[code-uint64(len(Typ))]
	}

	r.fail()
	return nil
}

// declared returns the type obj, a type name the universe or another
// package declares, names.
func (r *exportReader) declared(obj Object) Type {
	tn, ok := obj.(*TypeName)
	if !ok {
		r.fail()
		return nil
	}

	return tn.typ
}

func (r *exportReader) signature(index int) Type {
	t := &Signature{}
	r.types[index] = t
	if obj := r.object(); obj != nil {
		t.recv, _ = obj.(*Var)
	}

	t.params = r.vars()
	t.results = r.typ()
	t.variadic = r.bool()
	t.tparams = r.typeParams()
	return t
}

// named reads a declaration of the package: its parameters, then its
// underlying type, its traits and its methods, and what its check found.
func (r *exportReader) named(index int) Type {
	n := &Named{}
	r.types[index] = n
	n.obj, _ = r.object().(*TypeName)
	n.tparams = r.typeParams()
	n.underlying = r.typ()
	n.impls = r.traits()
	n.order = r.traits()
	for c := r.count(); c > 0; c-- {
		m, _ := r.object().(*Func)
		n.methods = append(n.methods, m)
	}

	n.copyState = copyState(r.uint())
	n.borrowState = borrowHeld(r.uint())
	n.sendState = copyState(r.uint())
	n.sendWhy = r.string()
	n.refused = r.bool()
	n.ready = r.bool()
	if n.obj == nil {
		r.fail()
	}

	return n
}

// instance reads an instance of a generic type. It is the type of its
// element from the first, so that a method of the declaration whose
// signature holds the instance, read while the declaration is read
// because the instance was read first, reads it as itself. A
// declaration still being read, which a bound of its own parameters may
// name an instance of, gets the instance on its list as Instantiate
// would add it; the writer wrote each instance once, so the list holds
// no two alike.
func (r *exportReader) instance(index int) Type {
	inst := &Named{}
	r.types[index] = inst // named again while its declaration is read, through a method's signature that holds it, it reads as itself, as named's declaration does
	orig, _ := r.typ().(*Named)
	targs := r.typeList()
	if r.err != nil || orig == nil || orig.obj == nil {
		r.fail()
		return nil
	}

	// An instance already kept is returned in place of the one made
	// above, which nothing holds then: the writer wrote one element for
	// each instance, so a declaration read just now, whose methods may
	// hold the one above, keeps no other of the same arguments.
	if len(orig.tparams) == len(targs) && orig.ready {
		if isOwnParams(orig, targs) {
			return orig
		}

		for _, other := range orig.instances { // one instance for one list of arguments, as Instantiate keeps them
			if identicalLists(other.targs, targs) {
				return other
			}
		}
	}

	inst.obj, inst.orig, inst.targs = orig.obj, orig, targs
	orig.instances = append(orig.instances, inst)
	return inst
}

func (r *exportReader) typeParam(index int) Type {
	t := &TypeParam{}
	r.types[index] = t
	t.obj, _ = r.object().(*TypeName)
	t.index = r.index()
	t.bounds = r.traits()
	if r.bool() {
		t.hidden = &hiding{at: r.position(), how: r.string()}
	}

	t.length = r.bool()
	if t.obj == nil {
		r.fail()
	}

	return t
}

// declaredParam reads a type parameter another package or the universe
// declares, by what declares it, as the writer's declaredParam wrote it.
func (r *exportReader) declaredParam() Type {
	var self *TypeParam
	var params []*TypeParam
	switch r.uint() {
	case paramOfFunc:
		if f, ok := r.object().(*Func); ok {
			params = signatureParams(f)
		}
	case paramOfType:
		owner, method := r.typ(), r.string()
		switch o := owner.(type) {
		case *Named:
			params = o.tparams
			if method != "" {
				params = methodParams(o.OwnMethods(), method)
			}
		case *Trait:
			self, params = o.self, o.tparams
			if method != "" {
				self, params = nil, methodParams(o.OwnMethods(), method)
			}
		}
	default:
		r.fail()
		return nil
	}

	switch place := r.uint(); {
	case place == 0 && self != nil:
		return self
	case place >= 1 && place <= uint64(len(params)):
		return params[place-1]
	}

	r.fail()
	return nil
}

// signatureParams returns the type parameters of f's signature.
func signatureParams(f *Func) []*TypeParam {
	if sig, ok := f.typ.(*Signature); ok {
		return sig.tparams
	}

	return nil
}

// methodParams returns the type parameters of the method named name
// among fs, or none.
func methodParams(fs []*Func, name string) []*TypeParam {
	if i := slices.IndexFunc(fs, func(f *Func) bool { return f.name == name }); i >= 0 {
		return signatureParams(fs[i])
	}

	return nil
}

// trait reads a trait the package declares. It is marked resolved, and
// the instances made of it filled, once the whole package is read.
func (r *exportReader) trait(index int) Type {
	t := &Trait{}
	r.types[index] = t
	t.obj, _ = r.object().(*TypeName)
	t.self, _ = r.typ().(*TypeParam)
	t.tparams = r.typeParams()
	t.refines = r.traits()
	t.order = r.traits()
	t.fields = r.vars()
	t.required = r.funcs()
	t.defaults = r.funcs()
	if t.obj == nil || t.self == nil {
		r.fail()
	}

	r.ownTraits = append(r.ownTraits, t)
	return t
}

// traitInstance reads an instance of a generic trait: of another
// package's, made as the checker makes it; of one of the package's
// own, added to its list, to be filled once the package is read.
func (r *exportReader) traitInstance() Type {
	orig, _ := r.typ().(*Trait)
	targs := r.typeList()
	if r.err != nil || orig == nil || orig.obj == nil {
		r.fail()
		return nil
	}

	if orig.standard {
		return r.standardInstance(orig, targs)
	}

	if orig.resolved {
		return instantiateTrait(orig, targs, substInstance)
	}

	inst := &Trait{obj: orig.obj, self: orig.self, orig: orig, targs: targs}
	orig.instances = append(orig.instances, inst)
	return inst
}

// standardInstance returns the predeclared generic trait orig with the
// arguments targs, one instance per argument list in the read, the
// instances its refinements are among them: a type's order lists the
// very Lookup<int, T> its LookupMut<int, T> refines, as the check made
// it.
func (r *exportReader) standardInstance(orig *Trait, targs []Type) *Trait {
	return keptInstance(&r.instances, orig, targs, r.substTrait)
}

// substTrait is substInstance, an instance of a predeclared generic
// trait taken from the read's own (standardInstance).
func (r *exportReader) substTrait(t *Trait, m map[*TypeParam]Type) *Trait {
	if t == nil || !t.standard || t.targs == nil {
		return substInstance(t, m)
	}

	if targs := substList(t.targs, m); !identicalTypes(targs, t.targs) {
		return r.standardInstance(t.orig, targs)
	}

	return t
}

// finish reads the records of the units read, once the declarations
// that hold them are whole, so that a record naming a member finds it
// among every member of its type, and resolves the traits, before the
// records and after each round of them, which can read declarations of
// their own.
func (r *exportReader) finish() {
	r.resolve()
	for len(r.records) > 0 && r.err == nil {
		rest := r.records
		r.records = nil
		for _, u := range rest {
			r.unitRecords(u)
		}

		r.resolve()
	}
}

// unitRecords reads the records of a unit, those that name objects
// before those that hold types.
func (r *exportReader) unitRecords(u recordsToRead) {
	outer := r.nodes
	r.nodes = u.nodes
	at := r.seek(elemRecords, u.index)
	for i := 0; i < r.nodes.Count() && r.err == nil; i++ { // a part's selectors are nodes, whose records follow in turn
		r.objectRecords(r.nodes.Numbered(uint64(i)))
	}

	for i := 0; i < r.nodes.Count() && r.err == nil; i++ {
		r.typeRecords(r.nodes.Numbered(uint64(i)))
	}

	if r.nodes.Err() != nil {
		r.fail()
	}

	r.at, r.nodes = at, outer
}

// resolve resolves the traits the package declares and fills their
// instances, as the checker does once a trait's methods are attached,
// and gives each method made from a trait's its origin.
func (r *exportReader) resolve() {
	if r.err != nil {
		return
	}

	for _, t := range r.ownTraits {
		t.resolved = true
		for _, inst := range t.instances {
			if !inst.resolved {
				inst.fill(substInstance)
			}
		}
	}

	r.ownTraits = r.ownTraits[:0]

	for _, o := range r.origins {
		fns := o.trait.required
		if o.list == originDefaults {
			fns = o.trait.defaults
		}

		if o.index >= len(fns) {
			r.fail()
			return
		}

		o.fn.origin = fns[o.index]
	}

	r.origins = r.origins[:0]
}

func (r *exportReader) typeList() []Type {
	var ts []Type
	for n := r.count(); n > 0 && r.err == nil; n-- {
		ts = append(ts, r.typ())
	}

	return ts
}

func (r *exportReader) traits() []*Trait {
	var ts []*Trait
	for n := r.count(); n > 0 && r.err == nil; n-- {
		t, _ := r.typ().(*Trait)
		ts = append(ts, t)
	}

	return ts
}

func (r *exportReader) typeParams() []*TypeParam {
	var ps []*TypeParam
	for n := r.count(); n > 0 && r.err == nil; n-- {
		p, _ := r.typ().(*TypeParam)
		ps = append(ps, p)
	}

	return ps
}

func (r *exportReader) vars() []*Var {
	var vs []*Var
	for n := r.count(); n > 0 && r.err == nil; n-- {
		v, _ := r.object().(*Var)
		vs = append(vs, v)
	}

	return vs
}

func (r *exportReader) funcs() []*Func {
	var fs []*Func
	for n := r.count(); n > 0 && r.err == nil; n-- {
		f, _ := r.object().(*Func)
		fs = append(fs, f)
	}

	return fs
}

// object reads an object. Like a type, it is made and given its index
// before its parts are read.
func (r *exportReader) object() Object {
	i := r.ref(elemObject)
	if i < 0 {
		return nil
	}

	return r.objectAt(i)
}

// objectAt reads the object element index, the first time.
func (r *exportReader) objectAt(index int) Object {
	switch obj := r.objects[index]; obj {
	case objectBeingRead: // found elsewhere, and named while being found, which no writer writes
		r.fail()
		return nil
	case nil:
	default:
		return obj
	}

	r.objects[index] = objectBeingRead
	at := r.seek(elemObject, index)
	obj := r.readObject(index)
	r.at = at
	return obj
}

// readObject reads the object of the element index, where the reader
// is, with the attributes written on it.
func (r *exportReader) readObject(index int) Object {
	var obj Object
	var common *object
	switch kind := r.uint(); kind {
	case objUniverse:
		return r.found(index, Universe.Lookup(r.string()))
	case objImported:
		path, name := r.string(), r.string()
		if pkg := r.load(path); pkg != nil {
			return r.found(index, pkg.scope.Lookup(name))
		}

		return nil
	case objPkgName:
		pn := &PkgName{object: object{name: r.string(), pos: r.pos()}, path: r.string()}
		pn.pkg = r.load(pn.path)
		return r.found(index, pn)
	case objMember:
		return r.found(index, r.member())
	case objPart:
		o := &Part{}
		obj, common = o, &o.object
	case objTypeName:
		o := &TypeName{}
		obj, common = o, &o.object
	case objVar:
		o := &Var{}
		obj, common = o, &o.object
	case objConst:
		o := &Const{}
		obj, common = o, &o.object
	case objFunc:
		o := &Func{}
		obj, common = o, &o.object
	case objVariant:
		o := &Variant{}
		obj, common = o, &o.object
	default:
		r.fail()
		return nil
	}

	r.objects[index] = obj
	r.common(common)
	if i, ok := slices.BinarySearch(r.names, common.name); ok && r.decls[i] == index && common.pkg == r.pkg { // a declaration of the scope, however it was reached
		r.pkg.scope.set(obj)
	}

	switch o := obj.(type) {
	case *Var:
		r.variable(o)
	case *Const:
		o.val = r.constant()
		o.lit, _ = r.unit().(ast.Expr)
		o.length, _ = r.typ().(*TypeParam)
	case *Func:
		r.function(o)
	case *Variant:
		o.parent, _ = r.typ().(*Named)
		o.fields = r.vars()
		o.index = r.index()
	case *Part:
		o.of = r.typ()
		o.in, _ = r.object().(*Part)
		o.variant = r.bool()
	}

	r.attributes(obj)
	return obj
}

// found gives the object at index, one found elsewhere, or records a
// mistake when nothing was found.
func (r *exportReader) found(index int, obj Object) Object {
	if obj == nil || r.err != nil {
		r.fail()
		return nil
	}

	r.objects[index] = obj
	return obj
}

// load returns the package at path, through the importer.
func (r *exportReader) load(path string) *Package {
	if r.err != nil {
		return nil
	}

	pkg, err := r.imp.Import(path)
	if err != nil {
		r.err = err
		return nil
	}

	return pkg
}

// member reads a method, field or variant by the type that has it and
// its name, and finds it with the lookup the checker made it with.
func (r *exportReader) member() Object {
	owner := r.typ()
	kind := r.uint()
	name := r.string()
	if r.err != nil {
		return nil
	}

	switch o := owner.(type) {
	case *Named:
		switch kind {
		case memberMethod:
			return funcObject(o.Method(name))
		case memberField:
			if st, ok := o.Underlying().(*Struct); ok {
				return varObject(fieldNamed(st.fields, name))
			}
		case memberVariant:
			if en, ok := o.Underlying().(*Enum); ok {
				for _, v := range en.variants {
					if v.name == name {
						return v
					}
				}
			}
		}
	case *TypeParam:
		switch kind {
		case memberMethod:
			return funcObject(o.boundMethod(name))
		case memberField:
			return varObject(o.boundField(name))
		}
	case *Trait:
		switch kind {
		case memberMethod:
			return funcObject(o.Method(name))
		case memberField:
			return varObject(fieldNamed(o.fields, name))
		case memberValueMethod:
			fn, _ := o.valueMethod(name)
			return funcObject(fn)
		case memberValueField:
			v, _ := o.valueField(name)
			return varObject(v)
		}
	}

	return nil
}

// funcObject and varObject turn a lookup's nil into no object.

func funcObject(f *Func) Object {
	if f == nil {
		return nil
	}

	return f
}

func varObject(v *Var) Object {
	if v == nil {
		return nil
	}

	return v
}

// attributes reads the attributes written on obj.
func (r *exportReader) attributes(obj Object) {
	var attrs []Attribute
	for n := r.count(); n > 0 && r.err == nil; n-- {
		t, _ := r.typ().(*Named)
		v, _ := r.unit().(ast.Expr)
		attrs = append(attrs, Attribute{Type: t, Value: v})
	}

	if attrs != nil && obj != nil {
		r.info.Attrs[obj] = attrs
	}
}

// unit reads the syntax a unit holds, its nodes, each unit once, and
// keeps their records for finish.
func (r *exportReader) unit() ast.Node {
	i := r.ref(elemUnit)
	if i < 0 {
		return nil
	}

	return r.unitAt(i)
}

// unitAt reads the unit element index, the first time: its nodes,
// numbered from its first, and the index of their records, which
// finish reads.
func (r *exportReader) unitAt(index int) ast.Node {
	switch n := r.units[index]; n {
	case unitBeingRead: // named from inside itself, which no writer writes
		r.fail()
		return nil
	case nil:
	default:
		return n
	}

	r.units[index] = unitBeingRead
	at := r.seek(elemUnit, index)
	nodes := ast.NewNodeReader(r)
	root := nodes.Node()
	records := r.uint()
	r.at = at
	if nodes.Err() != nil || root == nil || records >= uint64(r.counts[elemRecords]) {
		r.fail()
		return nil
	}

	r.records = append(r.records, recordsToRead{nodes: nodes, index: int(records)})
	r.units[index] = root
	return root
}

// objectRecords reads the records of the node n that name objects, as
// the writer's objectRecords wrote them.
func (r *exportReader) objectRecords(n ast.Node) {
	mask := r.uint()
	info := r.info
	id, isIdent := n.(*ast.Ident)
	lit, isLit := n.(*ast.FuncLit)
	try, isTry := n.(*ast.TryExpr)
	if mask&(1<<0|1<<1) != 0 && !isIdent || mask&(1<<2) != 0 && !isLit || mask&(1<<3) != 0 && !isTry || mask>>4 != 0 {
		r.fail()
		return
	}

	if mask&(1<<0) != 0 {
		def := r.object()
		info.Defs[id] = def
		if p, ok := def.(*Part); ok {
			var sels []*ast.SelectorExpr
			for c := r.count(); c > 0; c-- {
				sel, _ := r.nodes.Node().(*ast.SelectorExpr)
				sels = append(sels, sel)
			}

			info.Parts[p] = sels
		}
	}

	if mask&(1<<1) != 0 {
		info.Uses[id] = r.object()
	}

	if mask&(1<<2) != 0 {
		var caps []Capture
		for c := r.count(); c > 0; c-- {
			v, _ := r.object().(*Var)
			caps = append(caps, Capture{Var: v, Copied: r.bool()})
		}

		info.Captures[lit] = caps
	}

	if mask&(1<<3) != 0 {
		info.Wraps[try], _ = r.object().(*Variant)
	}
}

// typeRecords reads the records of the node n that hold types and
// values, as the writer's typeRecords wrote them.
func (r *exportReader) typeRecords(n ast.Node) {
	mask := r.uint()
	info := r.info
	e, isExpr := n.(ast.Expr)
	id, isIdent := n.(*ast.Ident)
	arm, isArm := n.(*ast.MatchArm)
	if mask&(1<<0|1<<1|1<<2) != 0 && !isExpr || mask&(1<<3) != 0 && !isIdent || mask&(1<<4) != 0 && !isArm || mask>>5 != 0 {
		r.fail()
		return
	}

	if mask&(1<<0) != 0 {
		info.Types[e] = r.typ()
	}

	if mask&(1<<1) != 0 {
		info.Moves[e] = true
	}

	if mask&(1<<2) != 0 {
		info.Values[e] = r.constant()
	}

	if mask&(1<<3) != 0 {
		targs := r.typeList()
		sig, _ := r.typ().(*Signature)
		info.Instances[id] = Instance{TypeArgs: targs, Type: sig}
	}

	if mask&(1<<4) != 0 {
		info.Arms[arm] = TypeArm{Type: r.typ(), Binds: r.typeParams(), Kind: r.string()}
	}
}

// makeRecords makes the tables of info a package's records go in that
// the caller has not made.
func makeRecords(info *Info) {
	if info.Types == nil {
		info.Types = make(map[ast.Expr]Type)
	}

	if info.Moves == nil {
		info.Moves = make(map[ast.Expr]bool)
	}

	if info.Values == nil {
		info.Values = make(map[ast.Expr]Constant)
	}

	if info.Defs == nil {
		info.Defs = make(map[*ast.Ident]Object)
	}

	if info.Uses == nil {
		info.Uses = make(map[*ast.Ident]Object)
	}

	if info.Instances == nil {
		info.Instances = make(map[*ast.Ident]Instance)
	}

	if info.Captures == nil {
		info.Captures = make(map[*ast.FuncLit][]Capture)
	}

	if info.Wraps == nil {
		info.Wraps = make(map[*ast.TryExpr]*Variant)
	}

	if info.Arms == nil {
		info.Arms = make(map[*ast.MatchArm]TypeArm)
	}

	if info.Parts == nil {
		info.Parts = make(map[*Part][]*ast.SelectorExpr)
	}

	if info.Attrs == nil {
		info.Attrs = make(map[Object][]Attribute)
	}
}

func (r *exportReader) common(o *object) {
	o.name = r.string()
	o.pos = r.pos()
	if r.bool() {
		o.pkg = r.pkg
	}

	o.typ = r.typ()
}

func (r *exportReader) variable(v *Var) {
	flags := r.uint()
	v.field = flags&varField != 0
	v.global = flags&varGlobal != 0
	v.kept = flags&varKept != 0
	switch {
	case flags&varKeep != 0:
		v.loan = loanKeep
	case flags&varLent != 0:
		v.loan = loanVariadic
	}
	def := r.count() // an index into the defaults, each of a byte at least
	v.def = int32(def)
	if flags&varKeptBy != 0 {
		v.keptBy = &keptBy{how: r.string(), at: r.position()}
	}

	if def != 0 {
		d, _ := r.unit().(ast.Expr)
		if v.pkg != r.pkg || d == nil {
			r.fail()
			return
		}

		for len(r.pkg.defaults) < def {
			r.pkg.defaults = append(r.pkg.defaults, nil)
		}

		r.pkg.defaults[def-1] = d
	}

	switch init := r.uint(); {
	case init == uint64(InitNone):
	case init > uint64(InitMade) || !v.global || v.pkg != r.pkg:
		r.fail()
	default:
		if r.pkg.inits == nil {
			r.pkg.inits = make(map[*Var]Init)
		}

		r.pkg.inits[v] = Init(init)
	}
}

func (r *exportReader) function(f *Func) {
	flags := r.uint()
	f.derived = flags&funcDerived != 0
	f.static = flags&funcStatic != 0
	f.word = flags&funcWord != 0
	f.bound = flags&funcBound != 0
	f.trait, _ = r.typ().(*Trait)
	if flags&funcOrigin != 0 {
		owner, _ := r.typ().(*Trait)
		list, index := r.index(), r.index()
		if owner == nil || list != originRequired && list != originDefaults {
			r.fail()
			return
		}

		r.origins = append(r.origins, origin{f, owner, list, index})
	}

	if i := r.ref(elemUnit); i >= 0 { // read on Decl
		f.decl = &funcDecl{export: r, unit: i}
	}
}

// body reads the unit index, a function's declaration, and the records
// of what it holds, once it is whole; nil for damaged data.
func (r *exportReader) body(index int) ast.Node {
	r.depth++
	n := r.unitAt(index)
	r.depth--
	if r.depth == 0 {
		r.finish()
	}

	if r.err != nil {
		r.damaged()
		return nil
	}

	return n
}

// damaged marks the package damaged, once a read of its data failed:
// its scope gives no declaration from then on, not even one read before,
// so that no object of data that is not trusted reaches a check.
func (r *exportReader) damaged() {
	r.pkg.damaged = true
	r.pkg.scope.elems, r.pkg.scope.lazy = nil, nil
}

func (r *exportReader) constant() Constant {
	c := Constant{kind: ConstKind(r.uint())}
	switch c.kind {
	case ConstUnknown:
	case ConstInt:
		sign := r.int()
		c.i = intOf(sign, r.bytes())
	case ConstFloat:
		c.f = math.Float64frombits(r.uint())
	case ConstBool:
		c.b = r.bool()
	case ConstString:
		c.s = r.string()
	default:
		r.fail()
	}

	return c
}
