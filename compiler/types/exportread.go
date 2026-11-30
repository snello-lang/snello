// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"encoding/binary"
	"errors"
	"math"
	"slices"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// maxFileSize bounds the size of a source file export data names, so
// that a damaged size adds no file of a size no source has.
const maxFileSize = 1 << 30

// errExportData is what reading export data that is damaged, or of
// another version, gives: the data is read as missing and made again,
// never trusted.
var errExportData = errors.New("export data damaged")

// An exportReader reads one package's export data. The first mistake
// it meets sets err and empties the data, so that every read after it
// gives nothing and every loop stops, and the reader returns the error.
type exportReader struct {
	data    []byte
	fset    *token.FileSet
	imp     Importer
	info    *Info
	nodes   *ast.NodeReader
	pkg     *Package
	err     error
	strings []string
	files   []*token.File
	types   []Type
	objects []Object

	ownTraits []*Trait // the traits the package declares, resolved once every one is read
	origins   []origin // the methods made from a trait's, whose origins are in place once the traits are filled
}

// An origin is a method made from a trait's, the method at index in
// one of the trait's lists.
type origin struct {
	fn    *Func
	trait *Trait
	list  int
	index int
}

// ReadExport reads a package's export data, adding the files its
// positions are in to fset, loading the packages it names through imp
// and recording what the checker recorded of its syntax into info, and
// returns the package as its check left it, with its own files.
func ReadExport(data []byte, fset *token.FileSet, imp Importer, info *Info) (*Package, []*token.File, error) {
	if len(data) < len(exportMagic) || string(data[:len(exportMagic)]) != exportMagic {
		return nil, nil, errExportData
	}

	if info == nil {
		info = &Info{} // the records read and dropped, for a caller that keeps none
	}

	makeRecords(info)
	r := &exportReader{data: data[len(exportMagic):], fset: fset, imp: imp, info: info}
	r.nodes = ast.NewNodeReader(r)
	pkg := &Package{scope: NewScope(Universe)}
	pkg.name = r.string()
	pkg.path = r.string()
	pkg.std = r.bool()
	r.pkg = pkg
	var files []*token.File
	for n := r.count(); n > 0 && r.err == nil; n-- {
		if f := r.fset.File(r.pos()); f != nil {
			files = append(files, f)
		} else {
			r.fail()
		}
	}

	for n := r.count(); n > 0 && r.err == nil; n-- {
		d, _ := r.nodes.Node().(ast.Expr)
		pkg.defaults = append(pkg.defaults, d)
	}

	for n := r.count(); n > 0 && r.err == nil; n-- {
		if obj := r.object(); obj != nil {
			pkg.scope.Insert(obj)
		}
	}

	r.finish()
	r.inits()
	r.attributes()
	for i := 0; i < r.nodes.Count() && r.err == nil; i++ {
		r.objectRecords(r.nodes.Numbered(uint64(i)))
	}

	for i := 0; i < r.nodes.Count() && r.err == nil; i++ {
		r.typeRecords(r.nodes.Numbered(uint64(i)))
	}

	r.finish()
	if r.err == nil && r.nodes.Err() != nil {
		r.fail()
	}

	if r.err == nil && len(r.data) != 0 {
		r.fail()
	}

	if r.err != nil {
		return nil, nil, r.err
	}

	return pkg, files, nil
}

// The Decoder a NodeReader reads syntax through.

func (r *exportReader) Uint() uint64   { return r.uint() }
func (r *exportReader) Int() int64     { return r.int() }
func (r *exportReader) String() string { return r.string() }
func (r *exportReader) Pos() token.Pos { return r.pos() }

func (r *exportReader) fail() {
	if r.err == nil {
		r.err = errExportData
	}

	r.data = nil
}

func (r *exportReader) uint() uint64 {
	x, n := binary.Uvarint(r.data)
	if n <= 0 {
		r.fail()
		return 0
	}

	r.data = r.data[n:]
	return x
}

func (r *exportReader) int() int64 {
	x, n := binary.Varint(r.data)
	if n <= 0 {
		r.fail()
		return 0
	}

	r.data = r.data[n:]
	return x
}

func (r *exportReader) bool() bool {
	return r.uint() != 0
}

// count reads the length of a list, which cannot exceed the bytes left,
// since every element takes one at least.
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

// Len returns the bytes left to read, none after a mistake: the most
// elements a list read from them can have.
func (r *exportReader) Len() int { return len(r.data) }

func (r *exportReader) count() int {
	n := r.uint()
	if n > uint64(len(r.data)) {
		r.fail()
		return 0
	}

	return int(n)
}

// bytes reads n bytes.
func (r *exportReader) bytes() []byte {
	n := r.count()
	b := r.data[:n]
	r.data = r.data[n:]
	return b
}

// ref reads a reference: none, new, or the index of one read before,
// which it checks against the number read.
func (r *exportReader) ref(read int) (index int, isNew bool) {
	x := r.uint()
	switch {
	case x == refNone:
		return -1, false
	case x == refNew:
		return 0, true
	case x-refFirst >= uint64(read):
		r.fail()
		return -1, false
	}

	return int(x - refFirst), false
}

func (r *exportReader) string() string {
	i, isNew := r.ref(len(r.strings))
	switch {
	case isNew:
		s := string(r.bytes())
		r.strings = append(r.strings, s)
		return s
	case i < 0:
		r.fail()
		return ""
	}

	return r.strings[i]
}

// pos reads a position, adding its file to the set the first time.
func (r *exportReader) pos() token.Pos {
	i, isNew := r.ref(len(r.files))
	switch {
	case isNew:
		name := r.string()
		size := r.uint()
		if size > maxFileSize {
			r.fail()
			return token.NoPos
		}

		r.files = append(r.files, r.file(name, int(size)))
		i = len(r.files) - 1
	case i < 0:
		return token.NoPos
	}

	offset := r.uint()
	if r.err != nil || offset > uint64(r.files[i].Size()) {
		r.fail()
		return token.NoPos
	}

	return r.files[i].Pos(int(offset))
}

// file reads the line starts of a file of the given name and size, and
// returns the set's file of that name and size, adding it the first
// time: a file one package's export data names, another's may name
// too, for a method a type there inherited from a trait here.
func (r *exportReader) file(name string, size int) *token.File {
	var lines []int
	line := 0
	for n := r.count(); n > 0 && r.err == nil; n-- {
		line += r.index()
		lines = append(lines, line)
	}

	for _, f := range r.fset.Files() {
		if f.Name() == name && f.Size() == size {
			return f
		}
	}

	f := r.fset.AddFile(name, size)
	for _, l := range lines {
		f.AddLine(l)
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
	i, isNew := r.ref(len(r.types))
	switch {
	case i < 0 && !isNew:
		return nil
	case !isNew:
		if r.types[i] == nil { // being found, and named by a part of its own, which no writer writes
			r.fail()
		}

		return r.types[i]
	}

	index := len(r.types)
	r.types = append(r.types, nil)
	t := r.newType(index)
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
		if t.len = r.int(); t.len < 0 {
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
		return r.instance()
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
	n.borrowState = copyState(r.uint())
	n.sendState = copyState(r.uint())
	n.sendWhy = r.string()
	n.refused = r.bool()
	n.ready = r.bool()
	if n.obj == nil {
		r.fail()
	}

	return n
}

// instance reads an instance of a generic type. A declaration still
// being read, which a bound of its own parameters may name an instance
// of, gets the instance on its list as Instantiate would add it; the
// writer wrote each instance once, so the list holds no two alike.
func (r *exportReader) instance() Type {
	orig, _ := r.typ().(*Named)
	targs := r.typeList()
	if r.err != nil || orig == nil || orig.obj == nil {
		r.fail()
		return nil
	}

	if len(orig.tparams) == len(targs) && orig.ready {
		return Instantiate(orig, targs)
	}

	inst := &Named{obj: orig.obj, orig: orig, targs: targs}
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

	if orig.resolved {
		return instantiateTrait(orig, targs, substInstance)
	}

	inst := &Trait{obj: orig.obj, self: orig.self, standard: orig.standard, orig: orig, targs: targs}
	orig.instances = append(orig.instances, inst)
	return inst
}

// finish resolves the traits the package declares and fills their
// instances, as the checker does once a trait's methods are attached,
// and gives each method made from a trait's its origin: once the
// declarations are read, before a body's records make an instance of
// one, and again after them.
func (r *exportReader) finish() {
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
	i, isNew := r.ref(len(r.objects))
	switch {
	case i < 0 && !isNew:
		return nil
	case !isNew:
		return r.objects[i]
	}

	index := len(r.objects)
	r.objects = append(r.objects, nil)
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
	switch o := obj.(type) {
	case *Var:
		r.variable(o)
	case *Const:
		o.val = r.constant()
		o.lit, _ = r.nodes.Node().(ast.Expr)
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
		r.data = nil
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

// inits reads how the package's variables get their values: a
// variable of the package each, and a way the checker gives.
func (r *exportReader) inits() {
	for n := r.count(); n > 0 && r.err == nil; n-- {
		v, ok := r.object().(*Var)
		init := r.uint()
		if !ok || v.pkg != r.pkg || init == uint64(InitNone) || init > uint64(InitMade) {
			r.fail()
			return
		}

		if r.pkg.inits == nil {
			r.pkg.inits = make(map[*Var]Init)
		}

		r.pkg.inits[v] = Init(init)
	}
}

// attributes reads the attributes written on the package's objects.
func (r *exportReader) attributes() {
	for n := r.count(); n > 0 && r.err == nil; n-- {
		obj := r.object()
		var attrs []Attribute
		for m := r.count(); m > 0; m-- {
			t, _ := r.typ().(*Named)
			v, _ := r.nodes.Node().(ast.Expr)
			attrs = append(attrs, Attribute{Type: t, Value: v})
		}

		if obj != nil {
			r.info.Attrs[obj] = attrs
		}
	}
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
	v.lent = flags&varLent != 0
	v.def = int32(r.uint())
	if flags&varKeptBy != 0 {
		v.keptBy = &keptBy{how: r.string(), at: r.position()}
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

	f.decl, _ = r.nodes.Node().(*ast.FuncDecl)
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
