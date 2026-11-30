// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package importer

import (
	"encoding/binary"

	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
)

// maxUses bounds the number of packages an entry names as its package's
// uses, so that a damaged count makes no list larger than the library.
const maxUses = 1 << 10

// An ExportCache keeps the export data of the standard packages, each
// under its import path, for a build: Load returns what Store was given
// for the path, whole, or nothing.
type ExportCache interface {
	Load(path string) ([]byte, bool)
	Store(path string, data []byte)
}

// exportable reports whether the standard package at path is read from
// the importer's Exports: a build's, which reads no syntax of the
// library, and not a check that reads it, the language server's, snello
// doc's or a test of the package itself, nor one of a library read from
// StdDir, whose sources the compiler's build does not describe.
func (imp *Importer) exportable(path string) bool {
	return imp.Exports != nil && imp.StdDir == "" && imp.Tests != path && imp.Comments == nil && imp.Parsed == nil && !imp.Recovered && imp.At.File == ""
}

// readExport reads the standard package at path from the importer's
// Exports, after the packages its code uses, so that every package a
// package's object calls into is loaded and linked; it returns one entry
// for each of the package's files, with no syntax, and false for a
// package the cache does not hold or holds an entry of no use here.
func (imp *Importer) readExport(path string) (*types.Package, []*Package, bool) {
	data, ok := imp.Exports.Load(path)
	if !ok {
		return nil, nil, false
	}

	uses, export, ok := splitEntry(data)
	if !ok {
		return nil, nil, false
	}

	for _, used := range uses {
		if _, err := imp.Import(used); err != nil {
			return nil, nil, false
		}
	}

	pkg, files, err := types.ReadExport(export, imp.fset, imp, imp.info)
	if err != nil || len(files) == 0 {
		return nil, nil, false
	}

	entries := make([]*Package, len(files))
	for i, f := range files {
		entries[i] = &Package{Path: path, File: f, Pkg: pkg, Std: true}
	}

	return pkg, entries, true
}

// keepExport writes the export data of the standard package at path,
// just checked from its files, into the importer's Exports, with the
// packages its check used, before anything else can make instances of
// its types. A package whose data cannot be written is checked from its
// sources by every build.
func (imp *Importer) keepExport(path string, pkg *types.Package, entries []*Package) {
	files := make([]*token.File, len(entries))
	for i, e := range entries {
		files[i] = e.File
	}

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
