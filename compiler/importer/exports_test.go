// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package importer

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/types"
)

const (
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
// package from the export data its first load kept, and loads the
// packages the first one did, in its order, each using the same
// packages: the objects a build links are those of the packages it
// loads.
func TestExports(t *testing.T) {
	for _, src := range []string{fourPackages, inheritedMethods} {
		cache := memoryCache{}
		first := loadWith(t, src, cache)
		if len(cache) == 0 {
			t.Fatal("the first load kept no export data")
		}

		for _, p := range first {
			if p.Std && p.Syntax == nil {
				t.Errorf("%s read from export data on the first load", p.Path)
			}
		}

		second := loadWith(t, src, cache)
		for _, p := range second {
			if p.Std && p.Syntax != nil {
				t.Errorf("%s checked from its files on the second load", p.Path)
			}
		}

		if want, got := describeLoad(first), describeLoad(second); got != want {
			t.Errorf("the second load loaded\n%s\nthe first\n%s", got, want)
		}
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

// BenchmarkLoadExports loads and checks a program of the four packages,
// its standard packages read from export data, and from their files.
func BenchmarkLoadExports(b *testing.B) {
	cache := memoryCache{}
	loadWith(b, fourPackages, cache)
	for _, bench := range []struct {
		name  string
		cache ExportCache
	}{{"exports", cache}, {"sources", nil}} {
		b.Run(bench.name, func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				loadWith(b, fourPackages, bench.cache)
			}
		})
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

// describeLoad writes the packages loaded, each with the packages it
// used.
func describeLoad(pkgs []*Package) string {
	var b strings.Builder
	for _, p := range pkgs {
		fmt.Fprintf(&b, "%s %s %v\n", p.Path, p.File.Name(), p.Uses)
	}

	return b.String()
}

// A memoryCache is an ExportCache in memory, for the tests.
type memoryCache map[string][]byte

func (c memoryCache) Load(path string) ([]byte, bool) {
	data, ok := c[path]
	return data, ok
}

func (c memoryCache) Store(path string, data []byte) { c[path] = data }
