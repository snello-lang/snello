// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/parser"
)

// checkedCalls checks src, a file of the package p, with the standard
// library read from the checkout, and returns its syntax, the checker's
// records and the importer, which says what the check loaded.
func checkedCalls(t *testing.T, src string) (*ast.File, *Info, *fileImporter) {
	t.Helper()
	f, file, err := parser.ParseFile("p.snello", []byte(src))
	if err != nil {
		t.Fatal(err)
	}

	imp := &fileImporter{loaded: make(map[string]*Package)}
	imp.conf.Importer = imp
	imp.std = Config{Importer: imp, Standard: true}
	info := &Info{}
	if _, err := imp.conf.Check("", file, f, info); err != nil {
		t.Fatalf("%s: %v", src, err)
	}

	return f, info, imp
}

// TestBodyOf holds each predeclared method of a string and of a byte
// slice written in Snello to its function of builtin, and every other
// method and receiver to none.
func TestBodyOf(t *testing.T) {
	text := Typ[String]
	bytes := NewSlice(Typ[Uint8])
	signed := NewSlice(Typ[Int8])
	ints := NewSlice(Typ[Int])
	for _, c := range []struct {
		recv Type
		name string
		want string
	}{
		{text, "IndexByte", BodyStringIndexByte},
		{text, "LastIndexByte", BodyStringLastIndexByte},
		{text, "Index", BodyStringIndex},
		{text, "LastIndex", BodyStringLastIndex},
		{text, "Contains", BodyStringContains},
		{text, "Count", BodyStringCount},
		{text, "Replace", BodyStringReplace},
		{text, "ReplaceAll", BodyStringReplace},
		{text, "Split", BodyStringSplit},
		{text, "SplitN", BodyStringSplitN},
		{text, "SplitAfter", BodyStringSplitN},
		{text, "SplitAfterN", BodyStringSplitN},
		{text, "SplitOnce", BodyStringIndex},
		{&Ref{elem: text}, "Index", BodyStringIndex}, // through a borrow
		{text, "Fields", ""},                         // the runtime's still
		{text, "HasPrefix", ""},
		{bytes, "Index", BodyIndexByte},
		{bytes, "Find", BodyFind},
		{bytes, "FindLast", BodyFindLast},
		{bytes, "Count", BodyCount},
		{bytes, "Split", BodySplit},
		{bytes, "SplitN", BodySplitN},
		{bytes, "SplitAfter", BodySplitN},
		{bytes, "SplitAfterN", BodySplitN},
		{bytes, "SplitOnce", BodyFind},
		{signed, "Index", BodyIndexByte}, // an i8 is equal as its byte is
		{bytes, "Contains", ""},          // the slice's own, of one element
		{bytes, "Push", ""},
		{ints, "Index", ""},                             // an element of eight bytes
		{NewSlice(&Ref{elem: Typ[Uint8]}), "Index", ""}, // a borrow of a byte is an address
		{Typ[Int], "Index", ""},
		{nil, "Count", ""}, // what a package's name or a type's stands before: no value
	} {
		if got := BodyOf(c.recv, c.name); got != c.want {
			t.Errorf("BodyOf(%s, %s) = %q, want %q", c.recv, c.name, got, c.want)
		}
	}
}

// TestBodyFunctions holds every body BodyOf names to a function builtin
// declares, so that no method is lowered onto a name the package lacks.
func TestBodyFunctions(t *testing.T) {
	_, _, imp := checkedCalls(t, "package p\n\nfunc f(s ref string) int? { return s.IndexByte('a') }\n")
	pkg := imp.loaded[BuiltinPath]
	if pkg == nil {
		t.Fatal("a call of IndexByte did not load builtin")
	}

	for _, bodies := range []map[string]string{stringBodies, byteBodies} {
		for method, body := range bodies {
			if _, ok := pkg.Scope().Lookup(body).(*Func); !ok {
				t.Errorf("%s is lowered onto builtin's %s, which builtin does not declare", method, body)
			}
		}
	}
}

// TestByteEqual holds the types compared as their one byte: u8 and i8, a
// type declared over one, and not one that writes its own Eq, nor a
// wider element.
func TestByteEqual(t *testing.T) {
	_, info, _ := checkedCalls(t, `package p

type Plain u8

type Loose u8 impl Eq

func (a ref Loose) Eq(b ref Loose) bool { return true }

func f(a []u8, b []i8, c []Plain, d []Loose, e []u16) {}
`)
	want := map[string]bool{"a": true, "b": true, "c": true, "d": false, "e": false}
	for id, obj := range info.Defs {
		v, ok := obj.(*Var)
		if !ok || len(id.Name) != 1 {
			continue
		}

		if sl, ok := v.typ.Underlying().(*Slice); ok {
			if got := ByteEqual(sl.elem); got != want[id.Name] {
				t.Errorf("ByteEqual of %s's element %s = %v, want %v", id.Name, sl.elem, got, want[id.Name])
			}

			delete(want, id.Name)
		}
	}

	if len(want) > 0 {
		t.Errorf("parameters not found: %v", want)
	}
}

// TestBodySite holds each call to the bodies the code written for it
// calls, and a check to loading builtin only for a program that makes
// such a call: Index on a slice whose element holds a type parameter
// needs the byte search, which an instance of a byte calls, and a
// method of a trait on a type parameter needs none.
func TestBodySite(t *testing.T) {
	for _, c := range []struct {
		body   string
		decls  string // what the case declares beside the others
		want   []string
		loaded bool
	}{
		{`_ = s.Index("a")`, "", []string{BodyStringIndex}, true},
		{`_ = s.Contains("a")`, "", []string{BodyStringContains}, true},
		{`_ = s.SplitN(",", 2)`, "", []string{BodyStringSplitN}, true},
		{`_ = s.ReplaceAll("a", "b")`, "", []string{BodyStringReplace}, true},
		{`_ = s.SplitOnce("=")`, "", []string{BodyStringIndex}, true},
		{`_ = b.Find(ref b)`, "", []string{BodyFind}, true},
		{`_ = b.Index(ref 0)`, "", []string{BodyIndexByte}, true},
		{`_ = b.Count(ref b)`, "", []string{BodyCount}, true},
		{`_ = place<u8>(b, ref 0)`, "func place<T: Eq>(xs ref []T, v ref T) int? { return xs.Index(v) }\n\n", []string{BodyIndexByte}, true}, // Index on a slice of a type parameter, which a byte stands for in an instance
		{`_ = wrapped<u8>(ref []Wrap<u8>{1}, ref 1)`, "type Wrap<T> T\n\nfunc wrapped<T: Eq>(xs ref []Wrap<T>, v ref Wrap<T>) int? { return xs.Index(v) }\n\n", []string{BodyIndexByte}, true}, // a type declared over the parameter, which an instance makes a byte
		{`_ = n.Index(ref 0)`, "", nil, false},   // an element of eight bytes
		{`_ = s.HasPrefix("a")`, "", nil, false}, // the runtime's
		{`_ = s.Len()`, "", nil, false},
		{`_ = own.Index("a")`, "", nil, false},         // a method the program declares
		{`_ = counted<Own>(own)`, "", nil, false},      // a trait's method of a body method's name, on a type parameter
		{`_ = cli.Count(cli.Count{})`, "", nil, false}, // a package's type of a body method's name, which no value is before
		{`_ = holder.Find(1)`, "", nil, false},         // a field that holds a function
	} {
		imports := ""
		if strings.Contains(c.body, "cli.") { // a package that searches strings itself, and so loads builtin whatever the case calls
			imports = "import \"cli\"\n\n"
		}

		src := "package p\n\n" + imports +
			"trait Counter { func (c ref Self) Count() int }\n\nstruct Own impl Counter {}\n\nfunc (o ref Own) Count() int { return 1 }\n\n" +
			"func (o ref Own) Index(t ref string) int? { return None }\n\nstruct Holder { Find func(int) int }\n\n" +
			"func counted<T: Counter>(v ref T) int { return v.Count() }\n\n" + c.decls +
			"func f(s ref string, b ref []byte, n ref []int, own ref Own, holder ref Holder) {\n\t" + c.body + "\n}\n"
		f, info, imp := checkedCalls(t, src)
		got := needs(func(need func(string)) {
			ast.Inspect(f, func(n ast.Node) bool {
				if x, ok := n.(*ast.CallExpr); ok {
					BodySite(info, x, need)
				}

				return true
			})
		})
		if !slices.Equal(got, slices.Sorted(slices.Values(c.want))) {
			t.Errorf("%s needs %v, want %v", c.body, got, c.want)
		}

		if loaded := imp.loaded[BuiltinPath] != nil; loaded != c.loaded && imports == "" {
			t.Errorf("%s loads builtin: %v, want %v", c.body, loaded, c.loaded)
		}
	}
}

// TestBuiltinImportRefused holds a program's import of builtin to its
// refusal, whose names are in scope everywhere.
func TestBuiltinImportRefused(t *testing.T) {
	errs := checkErrors(t, "package p\n\nimport \"builtin\"\n\nfunc f() {}\n")
	if len(errs) != 1 || !strings.Contains(errs[0], "package builtin is not imported: its names are predeclared") {
		t.Errorf("import \"builtin\": %v, want its refusal", errs)
	}
}
