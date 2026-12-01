// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package importer

import (
	"encoding/binary"
	"fmt"
	"slices"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
)

// maxUses bounds the number of packages an entry names as its package's
// uses, so that a damaged count makes no list larger than the library.
const maxUses = 1 << 10

// An ExportCache keeps the export data of the standard packages, each
// under its import path, for a build: Load returns what Store was given
// for the path, whole, or nothing, and Remove takes it away. The bytes
// Load returns are never written and live as long as the process, since
// what is read from them, its strings, points into them.
type ExportCache interface {
	Load(path string) ([]byte, bool)
	Store(path string, data []byte)
	Remove(path string)
}

// RemoveDamaged returns an error naming the standard packages among pkgs
// whose export data a read found damaged once their entries were opened,
// and removes their entries from cache, when there is one, so that the
// next build checks them from their files and makes the entries again;
// nil when there are none.
func RemoveDamaged(cache ExportCache, pkgs []*types.Package) error {
	var paths []string
	for _, p := range pkgs {
		if p != nil && p.Damaged() && !slices.Contains(paths, p.Path()) {
			paths = append(paths, p.Path())
			if cache != nil {
				cache.Remove(p.Path())
			}
		}
	}

	if len(paths) == 0 {
		return nil
	}

	return fmt.Errorf("the cache's export data of %s was damaged, and is removed: build again", strings.Join(paths, ", "))
}

// exportable reports whether the standard package at path is read from
// the importer's Exports: a build's, which reads no syntax of the
// library, and not a check that reads it, the language server's, snello
// doc's or a test of the package itself, nor one of a library read from
// StdDir, whose sources the compiler's build does not describe.
func (imp *Importer) exportable(path string) bool {
	return imp.Exports != nil && imp.StdDir == "" && imp.Tests != path && imp.Comments == nil && imp.Parsed == nil && !imp.Recovered && imp.At.File == ""
}

// lazyStd returns the standard package at path, loaded and read from
// nothing yet: a package registered as the program's, whose objects are
// read the first time it is looked into (types.LazyPackage), from the
// importer's Exports or, when they hold no entry of it, by checking its
// files, the entry then kept. A package the program loads and never
// looks into, one only another package's code calls, costs the build
// no read.
func (imp *Importer) lazyStd(path string) *types.Package {
	imp.use(path)
	if p := imp.loaded[path]; p != nil {
		return p.Pkg
	}

	entry := &Package{Path: path, Std: true}
	entry.Pkg = types.LazyPackage(path, true, func(pkg *types.Package) { imp.fill(entry, pkg) })
	imp.loaded[path] = entry
	imp.order = append(imp.order, entry)
	return entry.Pkg
}

// fill reads the objects of the standard package of entry into pkg, the
// package lazyStd made: from its export data, the packages its check
// used registered beside it, or from its files, its entry then kept; and
// gives entry the package's first file, each other file an entry after
// it. A package whose files do not check is left empty, its errors
// recorded as an import's are.
func (imp *Importer) fill(entry *Package, pkg *types.Package) {
	path := entry.Path
	imp.loading = append(imp.loading, loading{path, true})
	defer func() {
		imp.loading = imp.loading[:len(imp.loading)-1]
		imp.after(path, pkg)
	}()

	if files, uses, ok := imp.readExport(path, pkg); ok {
		imp.place(entry, files, nil)
		for _, used := range uses {
			imp.lazyStd(used)
		}

		return
	}

	names, srcs, err := imp.stdFiles(path, isSource)
	if err == nil {
		conf := imp.std
		conf.Into = pkg
		var entries []*Package
		if _, entries, err = imp.load(path, names, srcs, nil, nil, &conf); err == nil {
			files := make([]*token.File, len(entries))
			syntax := make([]*ast.File, len(entries))
			for i, e := range entries {
				files[i], syntax[i] = e.File, e.Syntax
			}

			imp.keepExport(path, pkg, files)
			imp.place(entry, files, syntax)
			return
		}
	}

	imp.failed[path] = err
}

// failedStd returns why a standard package a check read on first use
// does not compile, or nil when every one it read does. A package
// filled on first use records its failure beside it (fill), and the
// check that looked into it saw its objects as far as they were checked,
// one with a type that did not check among them, which it reports
// nothing of, since that type's error is the package's: unless the
// failure is returned after the check, a program that uses such an
// object is passed on to the backend with no type for it.
func (imp *Importer) failedStd() error {
	for _, e := range imp.order {
		if err := imp.failed[e.Path]; e.Std && err != nil {
			return err
		}
	}

	return nil
}

// after gives each entry of pkg, the package at path, every file's, the
// packages its check or read used, which Packages orders it after.
func (imp *Importer) after(path string, pkg *types.Package) {
	for _, e := range imp.order {
		if e.Pkg == pkg {
			e.Uses = imp.uses[path]
		}
	}
}

// place gives entry, a package's, the first of its files and their
// syntax, none for a package read from its export data, and each other
// file an entry of its own.
func (imp *Importer) place(entry *Package, files []*token.File, syntax []*ast.File) {
	for i, f := range files {
		e := entry
		if i > 0 {
			e = &Package{Path: entry.Path, Pkg: entry.Pkg, Std: true}
			imp.order = append(imp.order, e)
		}

		e.File = f
		if syntax != nil {
			e.Syntax = syntax[i]
		}
	}
}

// readExport reads the standard package at path from the importer's
// Exports into pkg, and the packages its declarations and bodies name as
// it reads them, no other: the packages its object calls into are linked
// by what the code names, whether a build loads them or not. It returns
// the package's files and the packages its check used, and false for a
// package the cache does not hold or holds an entry of no use here.
func (imp *Importer) readExport(path string, pkg *types.Package) ([]*token.File, []string, bool) {
	data, ok := imp.Exports.Load(path)
	if !ok {
		return nil, nil, false
	}

	uses, export, ok := splitEntry(data)
	if !ok {
		return nil, nil, false
	}

	files, err := types.OpenExportInto(pkg, export, imp.fset, imp, imp.info)
	if err != nil || len(files) == 0 {
		return nil, nil, false
	}

	return files, uses, true
}

// keepExport writes the export data of the standard package at path,
// just checked from its files, into the importer's Exports, with the
// packages its check used, before anything else can make instances of
// its types. A package whose data cannot be written is checked from its
// sources by every build.
func (imp *Importer) keepExport(path string, pkg *types.Package, files []*token.File) {
	data, err := types.Export(pkg, files, imp.info, imp.fset)
	if err != nil {
		return
	}

	imp.Exports.Store(path, joinEntry(imp.uses[path], data))
}

// joinEntry writes an entry of the cache: the number of the packages
// used, each path by its length, then the export data.
func joinEntry(uses []string, export []byte) []byte {
	out := binary.AppendUvarint(nil, uint64(len(uses)))
	for _, u := range uses {
		out = binary.AppendUvarint(out, uint64(len(u)))
		out = append(out, u...)
	}

	return append(out, export...)
}

// splitEntry reads what joinEntry wrote, and false for anything else.
func splitEntry(data []byte) (uses []string, export []byte, ok bool) {
	n, k := binary.Uvarint(data)
	if k <= 0 || n > maxUses {
		return nil, nil, false
	}

	data = data[k:]
	for range n {
		size, k := binary.Uvarint(data)
		if k <= 0 || size > uint64(len(data)-k) {
			return nil, nil, false
		}

		uses = append(uses, string(data[k:k+int(size)]))
		data = data[k+int(size):]
	}

	return uses, data, true
}

// damaged returns an error naming the standard packages the program
// loaded whose export data a read found damaged, and removes their
// entries (RemoveDamaged). What the check of a damaged package's users
// reported follows from the damage, and is not the program's.
func (imp *Importer) damaged() error {
	pkgs := make([]*types.Package, 0, len(imp.order))
	for _, p := range imp.order {
		pkgs = append(pkgs, p.Pkg)
	}

	return RemoveDamaged(imp.Exports, pkgs)
}
