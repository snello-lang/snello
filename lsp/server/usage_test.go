// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package server

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/snello-lang/snello/lsp/jsonrpc"
	"github.com/snello-lang/snello/lsp/protocol"
)

// TestLensEdits counts a document as it is typed, without saving it,
// where a declaration moved down keeps the count of another package's
// uses; and what another package refers to from its last save on, when
// the editor is told to ask again.
func TestLensEdits(t *testing.T) {
	lib := "package lib\n\nfunc Used() int { return 1 }\n\nfunc near() int { return Used() }\n"
	dir := writeModule(t, map[string]string{
		"main.snello":    "package main\n\nimport \"lib\"\n\nfunc main() { _ = lib.Used() + lib.Used() }\n",
		"lib/lib.snello": lib,
	})
	n := navigateIn(t, knowsLenses, dir, "main.snello", "lib/lib.snello")
	titles := func(file string) string {
		var all []string
		for _, lens := range n.lenses(file) {
			all = append(all, lens.Data.Name+" "+n.resolve(lens).Title)
		}

		return strings.Join(all, ", ")
	}

	if got, want := titles("lib/lib.snello"), "Used 3 references, near 0 references"; got != want {
		t.Errorf("at first: %q, want %q", got, want)
	}

	n.change(uriOf(n.path("lib/lib.snello")), 2, "package lib\n\n// A line more.\nfunc Used() int { return 1 }\n\nfunc near() int { return Used() + Used() }\n\nfunc far() int { return near() }\n")
	if got, want := titles("lib/lib.snello"), "Used 4 references, near 1 reference, far 0 references"; got != want {
		t.Errorf("as it is typed: %q, want %q", got, want)
	}

	n.change(uriOf(n.path("lib/lib.snello")), 3, "package lib\n\n// A line more.\nfunc Used() int { return 1 }\n\nfunc near() int { return Used() + Used() }\n\nfunc far() int { return near( }\n")
	if got, want := titles("lib/lib.snello"), "Used 4 references, near 1 reference, far 0 references"; got != want {
		t.Errorf("while a line does not parse: %q, want %q", got, want)
	}

	n.change(uriOf(n.path("lib/lib.snello")), 4, "package lib\n\n// A line more.\nfunc Used() int { return 1 }\n\nfunc near() int { return Used() + Used() }\n\nfunc far() int { return near() }\n")
	n.change(uriOf(n.path("main.snello")), 2, "package main\n\nimport \"lib\"\n\nfunc main() { _ = lib.Used() }\n")
	if got, want := titles("lib/lib.snello"), "Used 3 references, near 1 reference, far 0 references"; got != want {
		t.Errorf("after an edit of the package that uses it: %q, want %q", got, want)
	}

	// Renamed in the library and not saved, then saved: the program's use
	// of the old name refers to nothing once the library is read again.
	n.change(uriOf(n.path("lib/lib.snello")), 5, "package lib\n\nfunc Renamed() int { return 1 }\n")
	if got, want := titles("lib/lib.snello"), "Renamed 0 references"; got != want {
		t.Errorf("renamed: %q, want %q", got, want)
	}

	if n.refreshedLenses() {
		t.Error("the editor was told to ask for the lenses again before a save")
	}

	n.change(uriOf(n.path("main.snello")), 3, "package main\n\nimport \"lib\"\n\nfunc main() { _ = lib.Renamed() }\n")
	n.notify(protocol.MethodDidSave, protocol.DidSaveTextDocumentParams{TextDocument: protocol.TextDocumentIdentifier{URI: uriOf(n.path("lib/lib.snello"))}})
	if got, want := titles("lib/lib.snello"), "Renamed 1 reference"; got != want {
		t.Errorf("saved: %q, want %q", got, want)
	}

	if !n.refreshedLenses() {
		t.Error("the editor was not told to ask for the lenses again after a save")
	}
}

// TestLensAcrossTraits finds the implementors of a trait in a package
// that names only a trait refining it, and a method's, whose default one
// of them keeps.
func TestLensAcrossTraits(t *testing.T) {
	dir := writeModule(t, map[string]string{
		"main.snello":    "package main\n\nimport \"far\"\n\nfunc main() { _ = far.One{} }\n",
		"base/b.snello":  "package base\n\ntrait Base {\n\tfunc (s ref Self) Must() int\n\tfunc (s ref Self) May() int { return 1 }\n}\n",
		"mid/m.snello":   "package mid\n\nimport \"base\"\n\ntrait Mid: base.Base {}\n",
		"far/far.snello": "package far\n\nimport \"mid\"\n\nstruct One impl mid.Mid {}\n\nfunc (o ref One) Must() int { return 1 }\n\nstruct Two impl mid.Mid {}\n\nfunc (t ref Two) Must() int { return 2 }\n\nfunc (t ref Two) May() int { return 2 }\n",
	})
	n := navigateIn(t, knowsLenses, dir, "base/b.snello", "far/far.snello")
	for _, tt := range []struct {
		at   place
		want []place
	}{
		{place{"base/b.snello", "trait ", "Base"}, []place{{"far/far.snello", "struct ", "One"}, {"far/far.snello", "struct ", "Two"}}},
		{place{"base/b.snello", "Self) ", "Must"}, []place{{"far/far.snello", "One) ", "Must"}, {"far/far.snello", "Two) ", "Must"}}},
		{place{"base/b.snello", "Self) ", "May"}, []place{{"far/far.snello", "Two) ", "May"}}},
		{place{"far/far.snello", "struct ", "One"}, nil},
	} {
		var got, want []protocol.Location
		n.ask(protocol.MethodImplementation, tt.at, &got)
		for _, p := range tt.want {
			want = append(want, n.location(p))
		}

		slices.SortFunc(got, compareLocations)
		slices.SortFunc(want, compareLocations)
		if !slices.Equal(got, want) {
			t.Errorf("%+v:\n got %+v\nwant %+v", tt.at, got, want)
		}
	}
}

// TestLensReopened counts a file again that changed on the disk while it
// was closed, though the editor gives it the version it had.
func TestLensReopened(t *testing.T) {
	const before, after = "package main\n\nfunc main() { near() }\n\nfunc near() {}\n", "package main\n\nfunc far() {}\n\nfunc main() { far(); far() }\n"
	dir := writeModule(t, map[string]string{"main.snello": before})
	path := filepath.Join(dir, "main.snello")
	s := New(nil, io.Discard, io.Discard)
	for _, tt := range []struct {
		text, name string
		want       int
	}{{before, "near", 1}, {after, "far", 2}} {
		if err := os.WriteFile(path, []byte(tt.text), 0o644); err != nil {
			t.Fatal(err)
		}

		s.open(protocol.TextDocumentItem{URI: uriOf(path), Version: 1, Text: tt.text})
		clear(s.stamps)
		if got := countAll(s, symbolKey{path, tt.name}); got != tt.want {
			t.Errorf("%s: %d references, want %d", tt.name, got, tt.want)
		}

		if f := s.factsOf(path); f.declared[0].name != map[string]string{before: "main", after: "far"}[tt.text] {
			t.Errorf("declared first: %q", f.declared[0].name)
		}

		s.close(uriOf(path))
	}
}

// TestLensClosed keeps the counts of the packages that import a file
// when it is closed as it was saved, and forgets them when what was
// typed in it is thrown away.
func TestLensClosed(t *testing.T) {
	const lib = "package lib\n\nfunc Used() int { return 1 }\n"
	dir := writeModule(t, map[string]string{
		"main.snello":    "package main\n\nimport \"lib\"\n\nfunc main() { _ = lib.Used() }\n",
		"lib/lib.snello": lib,
	})
	path := filepath.Join(dir, "lib", "lib.snello")
	uri := protocol.TextDocumentIdentifier{URI: uriOf(path)}
	for _, saved := range []bool{true, false} {
		s := New(nil, io.Discard, io.Discard)
		s.initialized = true
		s.open(protocol.TextDocumentItem{URI: uri.URI, Version: 1, Text: lib})
		change := protocol.DidChangeTextDocumentParams{ContentChanges: []protocol.TextDocumentContentChangeEvent{{Text: lib + "\n"}}}
		change.TextDocument.URI, change.TextDocument.Version = uri.URI, 2
		if err := s.change(change); err != nil {
			t.Fatal(err)
		}

		if saved {
			params, err := json.Marshal(protocol.DidSaveTextDocumentParams{TextDocument: uri})
			if err != nil {
				t.Fatal(err)
			}

			s.notification(&jsonrpc.Message{Method: protocol.MethodDidSave, Params: params})
		}

		countAll(s, symbolKey{path, "Used"})
		s.close(uri.URI)
		if kept := s.usages[dir] != nil; kept != saved {
			t.Errorf("saved %t: the count of the package that imports it kept %t", saved, kept)
		}
	}
}

// BenchmarkLens resolves the lenses of a file a chain of ten packages
// uses: the first time, when each package is checked once, and again
// after an edit of the file, when its own is.
func BenchmarkLens(b *testing.B) {
	const packages, funcs = 10, 40
	files := map[string]string{"main.snello": "package main\n\nfunc main() {}\n"}
	var base strings.Builder
	base.WriteString("package p0\n\n")
	for g := range funcs {
		fmt.Fprintf(&base, "func F%d(x int) int { return x }\n\n", g)
	}

	files["p0/f.snello"] = base.String()
	for p := 1; p < packages; p++ {
		var src strings.Builder
		fmt.Fprintf(&src, "package p%d\n\nimport \"p0\"\n\n", p)
		for g := range funcs {
			fmt.Fprintf(&src, "func G%d(x int) int { return p0.F%d(x) }\n\n", g, g)
		}

		files[fmt.Sprintf("p%d/f.snello", p)] = src.String()
	}

	dir := writeModule(b, files)
	path := filepath.Join(dir, "p0", "f.snello")
	text, err := os.ReadFile(path)
	if err != nil {
		b.Fatal(err)
	}

	s := New(nil, io.Discard, io.Discard)
	s.open(protocol.TextDocumentItem{URI: uriOf(path), Version: 1, Text: string(text)})
	resolve := func() {
		for g := range funcs {
			s.lenses = append(s.lenses, lensRequest{json.RawMessage("1"), protocol.CodeLens{Data: &protocol.CodeLensData{Kind: lensReferences, URI: uriOf(path), Name: "F" + strconv.Itoa(g)}}})
		}

		for len(s.lenses) > 0 {
			s.stepLens()
		}
	}

	b.Run("first", func(b *testing.B) {
		for b.Loop() {
			clear(s.usages)
			resolve()
		}
	})

	b.Run("edited", func(b *testing.B) {
		for b.Loop() {
			s.byPath[path].version++
			clear(s.stamps)
			resolve()
		}
	})
}

// countAll returns how many names refer to the declaration of key, with
// every package that has to be checked to know.
func countAll(s *Server, key symbolKey) int {
	for {
		count, unchecked := s.referencesTo(key)
		if unchecked == "" {
			return count
		}

		s.countUsage(unchecked)
	}
}
