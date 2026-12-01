// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package importer

import (
	"bytes"
	"encoding/binary"
	"io/fs"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/snello-lang/snello/compiler/types"
	"github.com/snello-lang/snello/std"
)

const (
	// helloWorld prints a string, as every first program does.
	helloWorld = "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hello\")\n}\n"

	// fourPackages is a program that loads fmt, strings, slices and
	// strconv, the packages the bar for reading export data names.
	fourPackages = `package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

func main() {
	xs := []int{3, 1, 2}
	fmt.Println(strings.ToUpper("snello"), strconv.Itoa(*(slices.Min(ref xs) ?? ref xs[0])))
}
`

	// inheritedMethods chains two deques' iterators, a method deque.Iter
	// inherits from iter.Iterator, whose bound names the trait's parameter:
	// read from deque's export data, the parameter is the trait's, which
	// the instance's argument is put in place of.
	inheritedMethods = `package main

import (
	"deque"
	"fmt"
)

func main() {
	d := deque.New<int>()
	e := deque.New<int>()
	fmt.Println(d.Iter().Chain(e.Iter()).Count())
}
`
)

// TestExports checks that a build's second load reads every standard
// package it loads from the export data its first load kept, and loads
// only packages the first one loaded, each file of each: those the
// program and the packages' declarations and bodies name, and none a
// package's object alone calls, which the link takes by what the code
// names.
func TestExports(t *testing.T) {
	for _, src := range []string{fourPackages, inheritedMethods} {
		cache := memoryCache{}
		first := loadWith(t, src, cache)
		if len(cache) == 0 {
			t.Fatal("the first load kept no export data")
		}

		first = slices.DeleteFunc(first, unread)
		for _, p := range first {
			if p.Std && p.Syntax == nil {
				t.Errorf("%s read from export data on the first load", p.Path)
			}
		}

		second := slices.DeleteFunc(loadWith(t, src, cache), unread)
		for _, p := range second {
			if p.Std && p.Syntax != nil {
				t.Errorf("%s checked from its files on the second load", p.Path)
			}
		}

		files := map[string]bool{}
		for _, p := range first {
			files[p.Path+" "+p.File.Name()] = true
		}

		for _, p := range second {
			if !files[p.Path+" "+p.File.Name()] {
				t.Errorf("the second load read %s's %s, which the first did not load", p.Path, p.File.Name())
			}
		}
	}
}

// TestExportsReadNamed reads the cache's entry of a package only when
// the program or a declaration read names it: hello world reads fmt,
// which every program has, and of it Println, which it names, and not
// the declarations it does not; and so not io, which only fmt's other
// declarations name, nor unicode/utf8, which only fmt's code calls, nor
// any other.
func TestExportsReadNamed(t *testing.T) {
	cache := memoryCache{}
	loadWith(t, helloWorld, cache)
	read := &readsOf{cache: cache}
	for _, p := range loadWith(t, helloWorld, read) {
		if held := p.Pkg.Scope().Held(); p.Path == "fmt" && (!slices.Contains(held, "Println") || slices.Contains(held, "Printf")) {
			t.Errorf("hello world read %q of fmt, want Println and not the declarations it does not name", held)
		}
	}

	if !slices.Equal(read.paths, []string{"fmt"}) {
		t.Errorf("hello world read the entries of %v, want [fmt]", read.paths)
	}
}

// TestExportsDamagedLate checks that an entry whose header, strings and
// files are whole and whose declarations' entries are changed fails the
// build that reads it, with
// a message naming the package, and is removed, so that the next build
// checks the package from its files and makes the entry again.
func TestExportsDamagedLate(t *testing.T) {
	cache := memoryCache{}
	loadWith(t, fourPackages, cache)
	uses, export, ok := splitEntry(cache["strings"])
	if !ok {
		t.Fatal("no entry of strings")
	}

	changed := append([]byte(nil), export...)
	from, to := laterEntries(t, export)
	for i := from; i < to; i++ {
		changed[i] ^= 0x55
	}

	cache["strings"] = joinEntry(uses, changed)
	_, _, err := LoadProgramFrom(Load{Names: []string{"main.snello"}, Srcs: [][]byte{[]byte(fourPackages)}, Standalone: true, Exports: cache}, &types.Info{})
	if err == nil || !strings.Contains(err.Error(), "export data of strings was damaged") {
		t.Errorf("a build that read a damaged entry: %v", err)
	}

	if _, kept := cache["strings"]; kept {
		t.Error("the damaged entry was kept")
	}

	for _, p := range loadWith(t, fourPackages, cache) {
		if p.Path == "strings" && p.Syntax == nil {
			t.Error("the next build read strings from an entry, not from its files")
		}
	}
}

// laterEntries returns where, in export data, the table's entries of
// the types, objects, units and records begin and end: after those of
// the strings and the files, which a package's opening reads. It reads
// the header as the format lays it out: the magic, a line, its length,
// the name, the path, whether standard, the files, the declarations, the
// count of each kind of element and the body's size, and its sum.
func laterEntries(t *testing.T, export []byte) (from, to int) {
	t.Helper()
	at := bytes.IndexByte(export, '\n') + 1
	next := func() uint64 {
		x, k := binary.Uvarint(export[at:])
		if k <= 0 {
			t.Fatal("export data whose header does not read")
		}

		at += k
		return x
	}

	next()
	at += int(next()) // the name
	at += int(next()) // the path
	next()            // standard
	for n := next(); n > 0; n-- {
		next()
	}

	for n := next(); n > 0; n-- {
		at += int(next()) // the name
		next()            // its object
	}

	var counts [6]int
	for i := range counts {
		counts[i] = int(next())
	}

	next()  // the body's size
	at += 4 // the header's sum
	const entry = 8
	entries := counts[0] + counts[1] + counts[2] + counts[3] + counts[4] + counts[5]
	return at + (counts[0]+counts[1])*entry, at + entries*entry
}

// overlay is the embedded standard library with the files of extra
// added, each read before the library's.
type overlay struct {
	extra fstest.MapFS
}

// Open opens name from the added files, or from the library.
func (o overlay) Open(name string) (fs.File, error) {
	if f, err := o.extra.Open(name); err == nil {
		return f, nil
	}

	return std.Sources.Open(name)
}

// TestFailedStdReported checks that a standard package read on first
// use and found not to compile fails the program that called into it,
// with the package's own errors: the check of the program sees the
// function whose result type did not check and reports nothing of it,
// and a build that went on handed the backend a call with no type.
func TestFailedStdReported(t *testing.T) {
	stdSources = overlay{fstest.MapFS{
		"broken/broken.snello": {Data: []byte("package broken\n\nstruct Result { n int }\n\nfunc F() Result<int, string> { return Ok(1) }\n")},
	}}
	defer func() { stdSources = std.Sources }()

	src := "package main\n\nimport \"broken\"\n\nfunc main() { _ = broken.F().IsErr() }\n"
	_, _, err := LoadProgramFrom(Load{Names: []string{"main.snello"}, Srcs: [][]byte{[]byte(src)}, Standalone: true, Exports: memoryCache{}}, &types.Info{})
	if err == nil || !strings.Contains(err.Error(), "package broken does not compile") || !strings.Contains(err.Error(), "Result is not generic") {
		t.Errorf("a program calling into a standard package that does not compile: %v", err)
	}
}

// TestExportsDamaged checks that an entry of no use, damaged or of
// another version, is read as missing: the package is checked from its
// files and its entry made again.
func TestExportsDamaged(t *testing.T) {
	cache := memoryCache{}
	loadWith(t, fourPackages, cache)
	for _, damage := range []func([]byte) []byte{
		func(b []byte) []byte { return b[:len(b)/2] },
		func(b []byte) []byte { return append([]byte{0xff}, b...) },
		func(b []byte) []byte { return nil },
	} {
		cache["strings"] = damage(cache["strings"])
		for _, p := range loadWith(t, fourPackages, cache) {
			if p.Path == "strings" && p.Syntax == nil {
				t.Error("a damaged entry was read")
			}
		}

		if _, _, ok := splitEntry(cache["strings"]); !ok {
			t.Error("the damaged entry was not made again")
		}
	}
}

// TestSplitEntry checks that an entry reads back as written, and that a
// cut or a count past the library is refused.
func TestSplitEntry(t *testing.T) {
	uses := []string{"fmt", "unicode/utf8"}
	data := joinEntry(uses, []byte("export"))
	got, export, ok := splitEntry(data)
	if !ok || !reflect.DeepEqual(got, uses) || string(export) != "export" {
		t.Fatalf("read back %v %q %v", got, export, ok)
	}

	for _, bad := range [][]byte{nil, data[:3], {0xff, 0xff, 0x01}, joinEntry(nil, nil)[:0]} {
		if _, _, ok := splitEntry(bad); ok {
			t.Errorf("%q read as an entry", bad)
		}
	}
}

// BenchmarkLoadExports loads and checks hello world and a program of
// the four packages, their standard packages read from export data, and
// from their files.
func BenchmarkLoadExports(b *testing.B) {
	for name, src := range map[string]string{"hello": helloWorld, "four": fourPackages} {
		cache := memoryCache{}
		loadWith(b, src, cache)
		for _, bench := range []struct {
			name  string
			cache ExportCache
		}{{"exports", cache}, {"sources", nil}} {
			b.Run(name+"/"+bench.name, func(b *testing.B) {
				b.ReportAllocs()
				for range b.N {
					loadWith(b, src, bench.cache)
				}
			})
		}
	}
}

// TestPackagesAfterUses orders every package after each package it
// uses, with the cache empty and then full: a standard package read on
// first use joins the order when it is read, and strconv, which time's
// check loads for the numbers it prints, is read after time was, so the
// order is settled when the packages are handed out. A backend writes
// each package's module with the declarations of those before it.
func TestPackagesAfterUses(t *testing.T) {
	src := "package main\n\nimport (\n\t\"fmt\"\n\t\"net\"\n\t\"time\"\n)\n\nfunc main() { fmt.Println(net.JoinHostPort(\"::1\", \"80\"), time.Duration(1)) }\n"
	cache := memoryCache{}
	for _, run := range []string{"empty", "full"} {
		at := make(map[string]int)
		pkgs := loadWith(t, src, cache)
		for i, p := range pkgs {
			if _, ok := at[p.Path]; !ok {
				at[p.Path] = i
			}
		}

		for _, p := range pkgs {
			for _, use := range p.Uses {
				if u, ok := at[use]; ok && u > at[p.Path] {
					t.Errorf("cache %s: %s comes before %s, which it uses", run, p.Path, use)
				}
			}
		}
	}
}

// loadWith loads the program src through cache and returns the packages
// loaded.
func loadWith(tb testing.TB, src string, cache ExportCache) []*Package {
	tb.Helper()
	load := Load{Names: []string{"main.snello"}, Srcs: [][]byte{[]byte(src)}, Standalone: true, Exports: cache}
	imp, _, err := LoadProgramFrom(load, &types.Info{})
	if err != nil {
		tb.Fatal(err)
	}

	return imp.Packages()
}

// A memoryCache is an ExportCache in memory, for the tests.
type memoryCache map[string][]byte

func (c memoryCache) Load(path string) ([]byte, bool) {
	data, ok := c[path]
	return data, ok
}

func (c memoryCache) Store(path string, data []byte) { c[path] = data }

func (c memoryCache) Remove(path string) { delete(c, path) }

// A readsOf is an ExportCache that notes each path it is asked to load.
type readsOf struct {
	cache ExportCache
	paths []string
}

func (r *readsOf) Load(path string) ([]byte, bool) {
	r.paths = append(r.paths, path)
	return r.cache.Load(path)
}

func (r *readsOf) Store(path string, data []byte) { r.cache.Store(path, data) }

func (r *readsOf) Remove(path string) { r.cache.Remove(path) }

// unread reports whether p is a package the load registered and nothing
// looked into, which has no file.
func unread(p *Package) bool { return p.File == nil }
