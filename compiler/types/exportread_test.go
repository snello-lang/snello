// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// TestReadExportDamaged checks that damaged export data is refused and
// never trusted: data cut short at any byte, of another version, or
// with any one byte changed is read as an error or as some package,
// and never stops the reader.
func TestReadExportDamaged(t *testing.T) {
	src := &fileImporter{loaded: make(map[string]*Package), fset: token.NewFileSet(), info: &Info{}, files: make(map[string][]*token.File)}
	src.std = Config{Importer: src, Standard: true}
	if _, err := src.Import("strings"); err != nil {
		t.Fatal(err)
	}

	data := make(map[string][]byte)
	for path, pkg := range src.loaded {
		d, err := Export(pkg, src.files[path], src.info, src.fset)
		if err != nil {
			t.Fatal(err)
		}

		data[path] = d
	}

	whole := data["strings"]
	read := func(b []byte) error {
		data["strings"] = b
		imp := &exportImporter{data: data, loaded: make(map[string]*Package), fset: token.NewFileSet()}
		_, err := imp.Import("strings")
		return err
	}

	for n := range len(whole) {
		if err := read(whole[:n]); !errors.Is(err, errExportData) {
			t.Fatalf("data cut to %d of %d bytes: got %v, want %v", n, len(whole), err, errExportData)
		}
	}

	other := append([]byte(nil), whole...)
	other[len(exportMagic)-2]++ // the version's digit
	if err := read(other); !errors.Is(err, errExportData) {
		t.Errorf("another version: got %v, want %v", err, errExportData)
	}

	for i := len(exportMagic); i < len(whole); i++ {
		changed := append([]byte(nil), whole...)
		changed[i] ^= 0xff
		_ = read(changed) // an error or a package; what matters is that the reader returns
	}
}

// TestReadExportCrafted refuses data made to look whole that no writer
// wrote, without stopping, without time past its size and without
// memory past it: an index past what an int holds, lists nested deep,
// each naming the next twice, and a syntax list claiming millions of
// statements, each with the checksums a writer would give it, so that
// the reader's own checks are what refuse it.
func TestReadExportCrafted(t *testing.T) {
	u := func(b []byte, xs ...uint64) []byte {
		for _, x := range xs {
			b = binary.AppendUvarint(b, x)
		}

		return b
	}

	crafted := func(elems [elemKinds][][]byte) []byte { // the package p, of no file, declaring p, its first object, of the elements of each kind
		header := u(append(u(nil, 1), 'p'), 1)
		header = u(append(header, 'p'), 0, 0, 1, 1) // not standard, no file, one declaration
		header = u(append(header, 'p'), 1)
		var table, body []byte
		for _, kind := range elems {
			header = u(header, uint64(len(kind)))
			for _, e := range kind {
				table = binary.LittleEndian.AppendUint32(table, uint32(len(body)))
				table = binary.LittleEndian.AppendUint32(table, crc32.Checksum(e, castagnoli))
				body = append(u(body, uint64(len(e))), e...)
			}
		}

		header = u(header, uint64(len(body)))
		data := append(u([]byte(exportMagic), uint64(len(header))), header...)
		data = binary.LittleEndian.AppendUint32(data, crc32.Checksum(header, castagnoli)) // sums the writer's own, so that the reader's checks of the elements are what refuses them
		return append(append(data, table...), body...)
	}

	name := append(u(nil, 1), 'p')
	common := func(kind, typ uint64) []byte { return u(nil, kind, 1, refNone, 0, typ) } // the name p, the first string, no position, of no package, of the type typ

	t.Run("origin index", func(t *testing.T) {
		var elems [elemKinds][][]byte
		elems[elemString] = [][]byte{name}
		elems[elemObject] = [][]byte{
			u(common(objFunc, refNone), funcOrigin, refNone, 1, originRequired, 1<<63, refNone, 0), // flags, no trait inherited from, the owner, the origin, no declaration, no attributes
			u(common(objTypeName, 1), 0), // the trait's name, no attributes
			u(common(objTypeName, 2), 0), // its Self's
		}
		elems[elemType] = [][]byte{
			u(nil, tagTrait, 2, 2, 0, 0, 0, 0, 0, 0), // its name, its Self, its parameters, refinements, order, fields and methods
			u(nil, tagTypeParam, 3, 0, 0, 0),         // Self: its name, index, bounds and hiding
		}

		if _, _, err := readExport(crafted(elems), token.NewFileSet(), nil, nil); err == nil {
			t.Error("an origin index past an int was read")
		}
	})

	t.Run("nested lists", func(t *testing.T) {
		const depth = 16000
		var elems [elemKinds][][]byte
		elems[elemString] = [][]byte{name}
		elems[elemObject] = [][]byte{u(common(objVar, 1), 0, 0, 0, 0)} // of the first list: no flags, no default, no init, no attributes
		for i := range uint64(depth) {
			elems[elemType] = append(elems[elemType], u(nil, tagTuple, 2, i+2, i+2))
		}

		elems[elemType] = append(elems[elemType], u(nil, tagTuple, 1<<40))
		b := crafted(elems)
		start := time.Now()
		if _, _, err := readExport(b, token.NewFileSet(), nil, nil); err == nil {
			t.Error("a list claiming more elements than bytes was read")
		}

		if d := time.Since(start); d > time.Second {
			t.Errorf("%d bytes took %v", len(b), d)
		}
	})

	t.Run("syntax list", func(t *testing.T) {
		block := &exportWriter{strings: map[string]int{}, files: map[*token.File]int{}, fset: token.NewFileSet()}
		block.nodes = ast.NewNodeWriter(block)
		block.nodes.Node(&ast.BlockStmt{})
		prefix := block.buf[:3] // a new node, its type, and its brace at no position
		var unit []byte
		for range 3 {
			unit = u(append(unit, prefix...), 1<<24)
		}

		var elems [elemKinds][][]byte
		elems[elemString] = [][]byte{name}
		elems[elemObject] = [][]byte{u(common(objConst, refNone), uint64(ConstUnknown), 1, 0)} // a struct constant, its literal the unit, no attributes
		elems[elemUnit] = [][]byte{unit}
		b := crafted(elems)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if _, _, err := readExport(b, token.NewFileSet(), nil, nil); err == nil {
			t.Error("a list of millions of statements in a few bytes was read")
		}

		runtime.ReadMemStats(&after)
		if grew := after.TotalAlloc - before.TotalAlloc; grew > 1<<20 {
			t.Errorf("%d bytes allocated %d", len(b), grew)
		}
	})
}

// TestReadExportDeclarationFirst checks that a declaration read first,
// before any other of its package, reads back as the round trip reads
// it, for every declaration of every standard package: a reader starts
// wherever a program's first look into a package does, and an element
// read alone is read whole.
func TestReadExportDeclarationFirst(t *testing.T) {
	src, data := exported(t)
	for _, path := range stdPaths(t) {
		want := describePackage(src.loaded[path], src.info, src.fset.Position, src.loaded)
		for _, name := range src.loaded[path].scope.Names() {
			read := &exportImporter{data: data, loaded: make(map[string]*Package), fset: token.NewFileSet(), info: &Info{}, lazy: true}
			got, err := read.Import(path)
			if err != nil {
				t.Fatalf("%s: %v", path, err)
			}

			if got.scope.Lookup(name) == nil {
				t.Errorf("%s.%s: not read", path, name)
				continue
			}

			if have := describePackage(got, read.info, read.fset.Position, read.loaded); have != want {
				t.Errorf("%s, %s read first: read back differs\n%s", path, name, firstDifference(want, have))
			}
		}
	}
}

// TestReadExportLazy checks that a package opened reads no declaration
// until one is looked up, that a lookup reads the declaration and what
// it names but not the package's others, and that a generic function's
// body is read when its declaration is asked for, not with the
// function.
func TestReadExportLazy(t *testing.T) {
	_, data := exported(t)
	read := &exportImporter{data: data, loaded: make(map[string]*Package), fset: token.NewFileSet(), info: &Info{}, lazy: true}
	pkg, err := read.Import("slices")
	if err != nil {
		t.Fatal(err)
	}

	scope := pkg.Scope()
	if held := scope.Held(); len(held) != 0 {
		t.Errorf("opening the package read %q", held)
	}

	fn, ok := scope.Lookup("IndexBy").(*Func)
	if !ok {
		t.Fatal("slices.IndexBy is not a function")
	}

	if held := scope.Held(); !slices.Contains(held, "IndexBy") || len(held) >= scope.Len() {
		t.Errorf("a lookup of IndexBy read %q of %d declarations", held, scope.Len())
	}

	if fn.decl == nil || fn.decl.export == nil || fn.decl.syntax != nil {
		t.Error("IndexBy's body was read with the function")
	}

	if d := fn.Decl(); d == nil || d.Body == nil || fn.decl.export != nil {
		t.Error("IndexBy's declaration was not read when asked for")
	}
}

// TestReadExportDamagedLate checks that data whose header, strings and
// files are whole and whose other elements' entries are changed opens,
// and that the first read of a declaration then refuses it: the package is marked damaged and its
// scope gives nothing, not even what a read gave before.
func TestReadExportDamagedLate(t *testing.T) {
	_, data := exported(t)
	whole := data["strings"]
	pkg := &Package{scope: NewScope(Universe)}
	r, _, err := openExport(pkg, whole, token.NewFileSet(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	changed := append([]byte(nil), whole...)
	table := len(whole) - len(r.data) - len(r.table)
	for i := table + r.first[elemType]*entryWidth; i < table+len(r.table); i++ { // the entries of the types, objects, units and records, and not of the strings and files an opening reads
		changed[i] ^= 0x55
	}

	read := &exportImporter{data: map[string][]byte{"strings": changed}, loaded: make(map[string]*Package), fset: token.NewFileSet(), info: &Info{}, lazy: true}
	got, err := read.Import("strings")
	if err != nil {
		t.Fatalf("data with a whole header did not open: %v", err)
	}

	if got.Damaged() {
		t.Fatal("the package was marked damaged before a declaration was read")
	}

	if got.Scope().Lookup("ToUpper") != nil {
		t.Error("a changed element was read")
	}

	if !got.Damaged() {
		t.Error("the package was not marked damaged")
	}

	if held := got.Scope().Held(); len(held) != 0 || got.Scope().Len() != 0 {
		t.Errorf("a damaged package's scope still gives %q", held)
	}
}
