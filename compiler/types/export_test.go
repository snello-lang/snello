// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/token"
)

// TestExportRoundTrip checks that every standard package's export data
// read back gives the declarations its check made: every object of
// its scope, the types, traits, methods and fields they hold, the facts
// the check found about them and their positions, and the syntax of
// the bodies, field defaults and attributes with every record of it,
// described alike.
func TestExportRoundTrip(t *testing.T) {
	src, data := exported(t)
	read := &exportImporter{data: data, loaded: make(map[string]*Package), fset: token.NewFileSet(), info: &Info{}, files: make(map[string][]*token.File)}
	for _, path := range stdPaths(t) {
		got, err := read.Import(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}

		want := describePackage(src.loaded[path], src.info, src.fset.Position, src.loaded)
		if have := describePackage(got, read.info, read.fset.Position, read.loaded); have != want {
			t.Errorf("%s: read back differs\n%s", path, firstDifference(want, have))
		}

		if want, have := fileNames(src.files[path]), fileNames(read.files[path]); have != want {
			t.Errorf("%s: the package's files read back as %s, want %s", path, have, want)
		}
	}
}

// TestExportFacts checks that the facts a program's module reads of a
// package it has no syntax of read back as the check left them: how each
// variable gets its value, a struct constant's literal and a function
// declared without a body. No standard package declares a struct
// constant, which the round trip would meet.
func TestExportFacts(t *testing.T) {
	const src = `package facts
struct Point { x int; y int = 2 }
const Origin = Point{x: 0}
const Count = 3
var none int
var zero = 0
var table = [3]int{1, -2, 3}
var at = Point{x: 1}
var names = []string{"a"}
var made = count()
func count() int { return Count }
func Bound(n int) int
`
	fset := token.NewFileSet()
	file := fset.AddFile("facts.snello", len(src))
	f, err := parser.Parse(file, []byte(src))
	if err != nil {
		t.Fatal(err)
	}

	info := &Info{}
	checked, err := (&Config{Standard: true}).Check("facts", file, f, info)
	if err != nil {
		t.Fatal(err)
	}

	data, err := Export(checked, []*token.File{file}, info, fset)
	if err != nil {
		t.Fatal(err)
	}

	read, files, err := readExport(data, token.NewFileSet(), nil, &Info{})
	if err != nil {
		t.Fatal(err)
	}

	if len(files) != 1 || files[0].Name() != file.Name() || files[0].Size() != file.Size() {
		t.Errorf("the package's files read back as %v, want %s alone", files, file.Name())
	}

	inits := map[string]Init{"none": InitNone, "zero": InitStatic, "table": InitStatic, "at": InitStatic, "names": InitMade, "made": InitMade}
	for _, pkg := range []*Package{checked, read} {
		for name, want := range inits {
			if got := pkg.Init(pkg.scope.Lookup(name).(*Var)); got != want {
				t.Errorf("%s: %s's init = %d, want %d", pkg.path, name, got, want)
			}
		}

		if pkg.scope.Lookup("Origin").(*Const).Literal() == nil || pkg.scope.Lookup("Count").(*Const).Literal() != nil {
			t.Error("a struct constant has no literal, or a number has one")
		}

		if !pkg.scope.Lookup("Bound").(*Func).Bound() || pkg.scope.Lookup("count").(*Func).Bound() {
			t.Error("a function without a body is not bound, or one with a body is")
		}
	}
}

// TestExportForeignMembers checks that a body naming a field, a method
// and a variant of another package's type reads back as it was checked:
// a member is written by its type and its name, never as a name of its
// package's scope, which strconv.Error's Msg, read in a generic body of
// cli, is not.
func TestExportForeignMembers(t *testing.T) {
	sources := map[string]string{
		"owner": `package owner
struct Box { Size int }
func (b ref Box) Twice() int { return b.Size * 2 }
enum Shape { Dot; Line(n int) }
`,
		"user": `package user
import "owner"
func Measure<T>(box ref owner.Box, shape ref owner.Shape) int { return match shape { owner.Dot => box.Size, _ => box.Twice() } }
`,
	}

	fset := token.NewFileSet()
	info := &Info{}
	checked := checkedPackages{}
	files := make(map[string][]*token.File)
	for _, path := range []string{"owner", "user"} {
		file := fset.AddFile(path+".snello", len(sources[path]))
		f, err := parser.Parse(file, []byte(sources[path]))
		if err != nil {
			t.Fatal(err)
		}

		pkg, err := (&Config{Importer: checked, Standard: true}).Check(path, file, f, info)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}

		checked[path], files[path] = pkg, []*token.File{file}
	}

	data := make(map[string][]byte)
	for path, pkg := range checked {
		d, err := Export(pkg, files[path], info, fset)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}

		data[path] = d
	}

	read := &exportImporter{data: data, loaded: make(map[string]*Package), fset: token.NewFileSet(), info: &Info{}}
	got, err := read.Import("user")
	if err != nil {
		t.Fatal(err)
	}

	want := describePackage(checked["user"], info, fset.Position, checked)
	if have := describePackage(got, read.info, read.fset.Position, read.loaded); have != want {
		t.Errorf("user: read back differs\n%s", firstDifference(want, have))
	}
}

// checkedPackages imports the packages a test checked, by path.
type checkedPackages map[string]*Package

func (imp checkedPackages) Import(path string) (*Package, error) {
	if pkg, ok := imp[path]; ok {
		return pkg, nil
	}

	return nil, ErrNoPackage
}

// fileNames lists the files' names and sizes.
func fileNames(files []*token.File) string {
	var b strings.Builder
	for _, f := range files {
		fmt.Fprintf(&b, "%s:%d ", f.Name(), f.Size())
	}

	return b.String()
}

// An exportImporter reads the packages a test wrote the export data of,
// each once, into one set of files.
type exportImporter struct {
	data   map[string][]byte
	loaded map[string]*Package
	fset   *token.FileSet
	info   *Info
	files  map[string][]*token.File // each package's own files by its path, when set
	lazy   bool                     // a package's declarations read as they are looked up (OpenExportInto)
}

func (imp *exportImporter) Import(path string) (*Package, error) {
	if pkg := imp.loaded[path]; pkg != nil {
		return pkg, nil
	}

	data, ok := imp.data[path]
	if !ok {
		return nil, ErrNoPackage
	}

	pkg := &Package{scope: NewScope(Universe)}
	read := readExportInto
	if imp.lazy {
		read = OpenExportInto
	}

	files, err := read(pkg, data, imp.fset, imp, imp.info)
	if err != nil {
		return nil, err
	}

	imp.loaded[path] = pkg
	if imp.files != nil {
		imp.files[path] = files
	}
	return pkg, nil
}

// readExport reads a package's export data whole, as the tests compare
// it, and returns the package as its check left it, with its own files.
func readExport(data []byte, fset *token.FileSet, imp Importer, info *Info) (*Package, []*token.File, error) {
	pkg := &Package{scope: NewScope(Universe)}
	files, err := readExportInto(pkg, data, fset, imp, info)
	if err != nil {
		return nil, nil, err
	}

	return pkg, files, nil
}

// readExportInto is readExport into pkg: it opens the data and reads
// every declaration, and returns the error of the first read that fails.
func readExportInto(pkg *Package, data []byte, fset *token.FileSet, imp Importer, info *Info) ([]*token.File, error) {
	r, files, err := openExport(pkg, data, fset, imp, info)
	if err != nil {
		return nil, err
	}

	for _, name := range r.names {
		r.declaration(name)
	}

	if r.err != nil {
		return nil, r.err
	}

	return files, nil
}

// exported checks every standard package from its files and returns
// the importer that checked them and their export data, by path, each
// written once every package is checked, so that what a later check
// worked out about a type is in the data too.
func exported(t *testing.T) (*fileImporter, map[string][]byte) {
	t.Helper()
	src := &fileImporter{loaded: make(map[string]*Package), fset: token.NewFileSet(), info: &Info{}, files: make(map[string][]*token.File)}
	src.std = Config{Importer: src, Standard: true}
	paths := stdPaths(t)
	for _, path := range paths {
		if _, err := src.Import(path); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}

	data := make(map[string][]byte)
	for _, path := range paths {
		d, err := Export(src.loaded[path], src.files[path], src.info, src.fset)
		if err != nil {
			t.Fatal(err)
		}

		data[path] = d
	}

	return src, data
}

// stdPaths returns the import path of every package of the std
// directory beside this package: each directory holding the file named
// after it, but builtin, whose file documents the predeclared names and
// is never imported.
func stdPaths(t *testing.T) []string {
	t.Helper()
	root := filepath.Join("..", "..", "std")
	var paths []string
	err := filepath.WalkDir(root, func(dir string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}

		if _, err := os.Stat(filepath.Join(dir, d.Name()+".snello")); err == nil && dir != root && d.Name() != "builtin" {
			rel, _ := filepath.Rel(root, dir)
			paths = append(paths, filepath.ToSlash(rel))
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return paths
}

// context is how many lines before a difference a failure shows.
const context = 12

// firstDifference returns the first line where two descriptions part.
func firstDifference(want, have string) string {
	w, h := strings.Split(want, "\n"), strings.Split(have, "\n")
	for i := range min(len(w), len(h)) {
		if w[i] != h[i] {
			return "line " + strconv.Itoa(i+1) + ", after\n  " + strings.Join(w[max(0, i-context):i], "\n  ") + "\n  want " + w[i] + "\n  have " + h[i]
		}
	}

	return "lengths " + strconv.Itoa(len(w)) + " and " + strconv.Itoa(len(h))
}

// A describer writes everything the check left on a package's
// declarations, one line per object and type, each type or object
// written once and named by its number after.
type describer struct {
	b        strings.Builder
	pkg      *Package
	info     *Info
	position func(token.Pos) token.Position
	seen     map[any]int
	bodies   []ast.Node          // the syntax met, described after the declarations
	declared map[*Var]bool       // the parameters of the functions the package declares
	loaded   map[string]*Package // the packages loaded, read again at each type parameter: a lazy read loads more as the walk looks into them
	params   map[*Package]map[*TypeParam]paramAt
}

// describePackage describes pkg, whose syntax info records and whose
// positions position resolves, among the packages loaded with it.
func describePackage(pkg *Package, info *Info, position func(token.Pos) token.Position, loaded map[string]*Package) string {
	d := &describer{pkg: pkg, info: info, position: position, seen: make(map[any]int), declared: declaredParams(pkg), loaded: loaded, params: make(map[*Package]map[*TypeParam]paramAt)}

	d.line("package", pkg.name, pkg.path, strconv.FormatBool(pkg.std))
	for _, x := range pkg.defaults {
		d.bodies = append(d.bodies, x)
	}

	for _, name := range pkg.scope.Names() {
		obj := pkg.scope.Lookup(name)
		d.object(obj)
		if v, ok := obj.(*Var); ok {
			d.line("init", strconv.Itoa(int(pkg.Init(v))))
		}
	}

	for i := 0; i < len(d.bodies); i++ { // a body's records may meet another's syntax
		d.syntax(d.bodies[i])
	}

	return d.b.String()
}

// declaredParams returns the parameters of the functions and methods
// the package declares, whose facts the checker reads, where a copy's
// are left as they were when it was made.
func declaredParams(pkg *Package) map[*Var]bool {
	params := make(map[*Var]bool)
	add := func(fns ...*Func) {
		for _, f := range fns {
			if sig, ok := f.typ.(*Signature); ok && f.origin == nil {
				for _, p := range sig.params {
					params[p] = true
				}
			}
		}
	}

	for _, name := range pkg.scope.Names() {
		switch obj := pkg.scope.Lookup(name).(type) {
		case *Func:
			add(obj)
		case *TypeName:
			switch t := obj.typ.(type) {
			case *Named:
				add(t.methods...)
			case *Trait:
				add(t.required...)
				add(t.defaults...)
			}
		}
	}

	return params
}

// at writes a position as its file, line and column.
func (d *describer) at(p token.Pos) string {
	pos := d.position(p)
	return pos.Filename + ":" + strconv.Itoa(pos.Line) + ":" + strconv.Itoa(pos.Column)
}

// syntax writes every node under n, in the order written, with what it
// says and every record the checker made of it.
func (d *describer) syntax(n ast.Node) {
	ast.Inspect(n, func(n ast.Node) bool {
		words := []string{reflect.TypeOf(n).Elem().Name(), d.at(n.Pos())}
		switch n := n.(type) {
		case *ast.Ident:
			words = append(words, n.Name)
		case *ast.BasicLit:
			words = append(words, n.Value)
		}

		d.line(words...)
		d.records(n)
		return true
	})
}

func (d *describer) records(n ast.Node) {
	info := d.info
	if e, ok := n.(ast.Expr); ok {
		if t, ok := info.Types[e]; ok {
			d.line("type of")
			d.typ(t)
		}

		if info.Moves[e] {
			d.line("moves")
		}

		if v, ok := info.Values[e]; ok {
			d.line("value", constantText(v))
		}
	}

	if id, ok := n.(*ast.Ident); ok {
		if obj, ok := info.Defs[id]; ok {
			d.line("defines")
			d.object(obj)
			if p, ok := obj.(*Part); ok {
				d.line("selectors", strconv.Itoa(len(info.Parts[p])))
			}
		}

		if obj, ok := info.Uses[id]; ok {
			d.line("uses")
			d.object(obj)
		}

		if inst, ok := info.Instances[id]; ok {
			d.line("instance")
			d.types(inst.TypeArgs)
			d.typ(signatureOrNil(inst.Type))
		}
	}

	if lit, ok := n.(*ast.FuncLit); ok {
		for _, c := range info.Captures[lit] {
			d.line("captures", strconv.FormatBool(c.Copied))
			d.object(c.Var)
		}
	}

	if try, ok := n.(*ast.TryExpr); ok && info.Wraps[try] != nil {
		d.line("wraps")
		d.object(info.Wraps[try])
	}

	if arm, ok := n.(*ast.MatchArm); ok {
		if ta, ok := info.Arms[arm]; ok {
			d.line("arm", ta.Kind)
			d.typ(ta.Type)
			d.typeParams(ta.Binds)
		}
	}
}

func (d *describer) line(words ...string) {
	d.b.WriteString(strings.Join(words, " "))
	d.b.WriteByte('\n')
}

// first reports whether x is met for the first time, and writes its
// number when it is not.
func (d *describer) first(x any) bool {
	if n, ok := d.seen[x]; ok {
		d.line("#" + strconv.Itoa(n))
		return false
	}

	d.seen[x] = len(d.seen)
	return true
}

func (d *describer) object(obj Object) {
	if obj == nil {
		d.line("no object")
		return
	}

	if !d.first(obj) {
		return
	}

	d.line("object", obj.Name(), d.at(obj.Pos()), strconv.FormatBool(obj.Pkg() == d.pkg && d.pkg != nil))
	for _, a := range d.info.Attrs[obj] {
		d.line("attribute", a.Type.String())
		d.bodies = append(d.bodies, a.Value)
	}

	switch o := obj.(type) {
	case *TypeName:
		d.line("type name")
	case *Var:
		d.line("var", strconv.FormatBool(o.field), strconv.FormatBool(o.global), strconv.Itoa(int(o.loan)), strconv.Itoa(int(o.def)))
		if d.declared[o] { // a copy's is the declaration's when the copy was made, which the checker never reads (declared, keep.go)
			d.line("kept", strconv.FormatBool(o.kept))
			if o.keptBy != nil {
				d.line("kept by", o.keptBy.how, o.keptBy.at.String())
			}
		}
	case *Const:
		d.line("const", constantText(o.val), strconv.FormatBool(o.lit != nil))
		if o.lit != nil {
			d.bodies = append(d.bodies, o.lit)
		}
	case *Part:
		d.line("part", strconv.FormatBool(o.variant))
		d.typ(o.of)
		if o.in != nil {
			d.object(o.in)
		}
	case *PkgName:
		d.line("package name", o.path)
	case *Builtin:
		d.line("builtin")
	case *Func:
		d.line("func", strconv.FormatBool(o.derived), strconv.FormatBool(o.static), strconv.FormatBool(o.word), strconv.FormatBool(o.bound), strconv.FormatBool(o.origin != nil), strconv.FormatBool(o.HasDecl()))
		if decl := o.Decl(); decl != nil {
			d.bodies = append(d.bodies, decl)
		}
		if owner, list, index := originOf(o); owner != nil {
			d.line("origin", owner.String(), strconv.Itoa(list), strconv.Itoa(index))
		}

		d.typ(traitOrNil(o.trait))
	case *Variant:
		d.line("variant", strconv.Itoa(o.index))
		d.typ(namedOrNil(o.parent))
		d.vars(o.fields)
	}

	d.typ(obj.Type())
}

func (d *describer) vars(vs []*Var) {
	d.line("vars", strconv.Itoa(len(vs)))
	for _, v := range vs {
		d.object(v)
	}
}

func (d *describer) funcs(fs []*Func) {
	d.line("funcs", strconv.Itoa(len(fs)))
	for _, f := range fs {
		d.object(f)
	}
}

func (d *describer) traits(ts []*Trait) {
	d.line("traits", strconv.Itoa(len(ts)))
	for _, t := range ts {
		d.typ(traitOrNil(t))
	}
}

func (d *describer) types(ts []Type) {
	d.line("types", strconv.Itoa(len(ts)))
	for _, t := range ts {
		d.typ(t)
	}
}

// typ writes a type: its string, and for a declaration of the package
// everything the check gave it. A named type, a trait and a type
// parameter are numbered, being compared by identity; any other type is
// compared by what it holds, and described in full each time.
func (d *describer) typ(t Type) {
	if t == nil {
		d.line("no type")
		return
	}

	switch t.(type) {
	case *Named, *Trait, *TypeParam:
		if !d.first(t) {
			return
		}
	}

	d.line("type", t.String())
	switch t := t.(type) {
	case *Signature:
		if t.recv != nil {
			d.object(t.recv)
		}

		d.vars(t.params)
		d.typ(t.results)
		d.line("variadic", strconv.FormatBool(t.variadic))
		d.typeParams(t.tparams)
	case *Struct:
		d.vars(t.fields)
	case *Enum:
		d.line("variants", strconv.Itoa(len(t.variants)))
		for _, v := range t.variants {
			d.object(v)
		}
	case *Named:
		d.named(t)
	case *TypeParam:
		d.declaredParam(t)
		d.object(t.obj)
		d.line("index", strconv.Itoa(t.index))
		d.traits(t.bounds)
		if t.hidden != nil {
			d.line("hidden", t.hidden.how, t.hidden.at.String())
		}

		if t.length {
			d.line("length parameter")
		}
	case *Length:
		d.line("length", t.String())
	case *Trait:
		d.trait(t)
	}
}

// declaredParam describes where another package or the universe
// declares the type parameter t, which is that declaration's own and not
// a copy of it; one no declaration of theirs holds says nothing.
func (d *describer) declaredParam(t *TypeParam) {
	for _, pkg := range d.others() {
		if d.params[pkg] == nil {
			d.params[pkg] = paramsDeclared(pkg)
		}

		at, ok := d.params[pkg][t]
		switch {
		case !ok:
			continue
		case at.fn != nil:
			d.line("type parameter of", at.fn.pkg.path, at.fn.name, strconv.FormatUint(at.place, 10))
		default:
			d.line("type parameter of", at.owner.String(), at.method, strconv.FormatUint(at.place, 10))
		}

		return
	}
}

// others returns the universe, as nil, and the other packages loaded
// now, in the order of their paths, where a type parameter is declared
// (paramsDeclared). A package a lazy read loads while the walk looks
// into it is among them from then on, so that a parameter it declares
// is described as the whole read describes it.
func (d *describer) others() []*Package {
	others := []*Package{nil}
	for _, path := range slices.Sorted(maps.Keys(d.loaded)) {
		if p := d.loaded[path]; p != d.pkg {
			others = append(others, p)
		}
	}

	return others
}

func (d *describer) typeParams(ps []*TypeParam) {
	d.line("type params", strconv.Itoa(len(ps)))
	for _, p := range ps {
		d.typ(p)
	}
}

func (d *describer) named(n *Named) {
	switch {
	case n.orig != nil:
		d.line("instance")
		d.typ(n.orig)
		d.types(n.targs)
	case n.obj.pkg != d.pkg:
		d.line("declared elsewhere")
	default:
		d.object(n.obj)
		d.typeParams(n.tparams)
		d.typ(n.underlying)
		d.traits(n.impls)
		d.traits(n.order)
		d.funcs(n.methods)
		d.line("states", strconv.Itoa(int(n.copyState)), strconv.Itoa(int(n.borrowState)), strconv.Itoa(int(n.sendState)), n.sendWhy, strconv.FormatBool(n.refused), strconv.FormatBool(n.ready))
	}
}

// members writes the methods of a trait's instance by name and
// signature: they are copies of the declaration's, whose parameters'
// facts the checker reads from the declaration (declared, keep.go).
func (d *describer) members(fs []*Func) {
	d.line("members", strconv.Itoa(len(fs)))
	for _, f := range fs {
		d.line(f.name, f.typ.String())
	}
}

func (d *describer) trait(t *Trait) {
	switch {
	case t.orig != nil:
		d.line("trait instance", strconv.FormatBool(t.resolved))
		d.typ(t.orig)
		d.types(t.targs)
		d.typ(t.rhs)
		d.traits(t.refines)
		d.members(t.required)
		d.members(t.defaults)
	case t.obj.pkg != d.pkg:
		d.line("declared elsewhere")
	default:
		d.object(t.obj)
		d.typ(t.self)
		d.typeParams(t.tparams)
		d.traits(t.refines)
		d.traits(t.order)
		d.vars(t.fields)
		d.funcs(t.required)
		d.funcs(t.defaults)
		d.line("resolved", strconv.FormatBool(t.resolved))
	}
}

// constantText writes a folded value with its kind.
func constantText(c Constant) string {
	switch c.kind {
	case ConstInt:
		return "int " + c.i.String()
	case ConstFloat:
		return "float " + strconv.FormatFloat(c.f, 'g', -1, 64)
	case ConstBool:
		return "bool " + strconv.FormatBool(c.b)
	case ConstString:
		return "string " + strconv.Quote(c.s)
	}

	return "unknown"
}

// BenchmarkReadExport reads the export data of fmt, strings, slices
// and strconv and the packages they import, as a build that loads the
// four would.
func BenchmarkReadExport(b *testing.B) {
	src := &fileImporter{loaded: make(map[string]*Package), fset: token.NewFileSet(), info: &Info{}, files: make(map[string][]*token.File)}
	src.std = Config{Importer: src, Standard: true}
	for _, path := range []string{"fmt", "strings", "slices", "strconv"} {
		if _, err := src.Import(path); err != nil {
			b.Fatal(err)
		}
	}

	data := make(map[string][]byte)
	size := 0
	for path, pkg := range src.loaded {
		d, err := Export(pkg, src.files[path], src.info, src.fset)
		if err != nil {
			b.Fatal(err)
		}

		data[path] = d
		size += len(d)
	}

	b.ReportMetric(float64(size), "bytes")
	b.ResetTimer()
	for range b.N {
		read := &exportImporter{data: data, loaded: make(map[string]*Package), fset: token.NewFileSet(), info: &Info{}}
		for _, path := range []string{"fmt", "strings", "slices", "strconv"} {
			if _, err := read.Import(path); err != nil {
				b.Fatal(err)
			}
		}
	}
}
