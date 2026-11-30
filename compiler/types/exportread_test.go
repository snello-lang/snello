// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"encoding/binary"
	"errors"
	"runtime"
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
// memory past it: an index past what an int holds, lists nested each
// claiming every byte left, and a syntax list claiming millions of
// statements. A damaged entry fails its hash first; this holds the
// reader itself to its data.
func TestReadExportCrafted(t *testing.T) {
	u := func(b []byte, xs ...uint64) []byte {
		for _, x := range xs {
			b = binary.AppendUvarint(b, x)
		}

		return b
	}

	header := func() []byte { // the package p, of no file and no default, declaring one object
		b := u([]byte(exportMagic), refNew, 1)
		b = append(b, 'p')
		return u(b, refFirst, 0, 0, 0, 1)
	}

	common := func(b []byte) []byte { return u(b, refFirst, refNone, 0, refNone) } // the name p, no position, of no package, no type

	t.Run("origin index", func(t *testing.T) {
		b := u(header(), refNew, objFunc)
		b = u(common(b), funcOrigin, refNone, refNew, tagTrait, refNew, objTypeName) // flags, no trait inherited from, the owner: a trait
		b = u(common(b), refNew, tagTypeParam, refNew, objTypeName)                  // its Self
		b = u(common(b), 0, 0, 0)                                                    // Self's index, bounds and hiding
		b = u(b, 0, 0, 0, 0, 0, 0)                                                   // the trait's parameters, refinements, order, fields and methods
		b = u(b, originRequired, 1<<63, refNone, 0, 0)                               // the origin, no declaration, no inits, no attributes
		if _, _, err := ReadExport(b, token.NewFileSet(), nil, nil); err == nil {
			t.Error("an origin index past an int was read")
		}
	})

	t.Run("nested lists", func(t *testing.T) {
		inner := u(nil, refNew, tagTuple, 0)
		for range 16000 {
			inner = append(u(nil, refNew, tagTuple, uint64(len(inner))), inner...)
		}

		b := append(common(u(header(), refNew, objVar)), inner...)
		start := time.Now()
		if _, _, err := ReadExport(b, token.NewFileSet(), nil, nil); err == nil {
			t.Error("nested lists claiming every byte were read")
		}

		if d := time.Since(start); d > time.Second {
			t.Errorf("%d bytes took %v", len(b), d)
		}
	})

	t.Run("syntax list", func(t *testing.T) {
		block := &exportWriter{strings: map[string]uint64{}, files: map[*token.File]uint64{}, fset: token.NewFileSet()}
		block.nodes = ast.NewNodeWriter(block)
		block.nodes.Node(&ast.BlockStmt{})
		prefix := block.buf[:3]                                             // a new node, its type, and its brace at no position
		b := u(common(u(header(), refNew, objConst)), uint64(ConstUnknown)) // a struct constant, its literal next
		for range 3 {
			b = u(append(b, prefix...), 1<<24)
		}

		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if _, _, err := ReadExport(b, token.NewFileSet(), nil, nil); err == nil {
			t.Error("a list of millions of statements in a few bytes was read")
		}

		runtime.ReadMemStats(&after)
		if grew := after.TotalAlloc - before.TotalAlloc; grew > 1<<20 {
			t.Errorf("%d bytes allocated %d", len(b), grew)
		}
	})
}
