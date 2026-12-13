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
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// indexPrelude declares the types the cases list the index traits on:
// a grid of rows lent as a place, and a vector lent as an option.
const indexPrelude = `
struct Grid impl Index<int, []f64>, IndexMut<int, []f64> { rows [][]f64 }
func (g ref Grid) Index(i int) ref []f64 { return ref g.rows[i] }
func (g mut Grid) IndexMut(i int) mut []f64 { return mut g.rows[i] }
struct Vec<T> impl Lookup<int, T>, LookupMut<int, T> { xs []T }
func (v ref Vec<T>) Get(i int) ref T? { if i < 0 || i >= len(v.xs) { return None }
return Some(ref v.xs[i]) }
func (v mut Vec<T>) GetMut(i int) mut T? { if i < 0 || i >= len(v.xs) { return None }
return Some(mut v.xs[i]) }
`

// counters declares an iterator, Count, and a container of them, Cs,
// whose elements a loop ranges over in place, Next changing them.
const counters = `struct Count { n int }
func (c mut Count) Next() int? { if c.n == 0 { return None }
c.n -= 1
return Some(c.n) }
struct Cs impl IndexMut<int, Count> { cs []Count }
func (c ref Cs) Index(i int) ref Count { return ref c.cs[i] }
func (c mut Cs) IndexMut(i int) mut Count { return mut c.cs[i] }
`

// TestIndexTraits checks the four index traits as lists name them: the
// arguments they take, the methods they ask for, the types that may
// list them, and one form of index for a type.
func TestIndexTraits(t *testing.T) {
	tests := []struct {
		src  string
		want []string
	}{
		// Listed with their methods, on a struct, a generic struct, a bound and a trait.
		{"", nil},
		{"struct R impl IndexMut<int, f64> { v []f64 }\nfunc (r ref R) Index(i int) ref f64 { return ref r.v[i] }\nfunc (r mut R) IndexMut(i int) mut f64 { return mut r.v[i] }", nil}, // IndexMut gives Index
		{"enum E impl Index<int, int> { A(int); B(int) }\nfunc (e ref E) Index(i int) ref int { for {} }", nil},
		{"func at<C: Index<int, []f64>>(c ref C, i int) ref []f64 { return c.Index(i) }\nfunc f(g ref Grid) int { return len(at(g, 0)) }", nil},
		{"func at<T, C: Lookup<int, T>>(c ref C) ref T? { return c.Get(0) }\nfunc f(v ref Vec<string>) ref string? { return at(v) }", nil}, // T read off the instance Vec<string> lists
		{"func set<C: IndexMut<int, []f64>>(c mut C) { c.IndexMut(0)[0] = 1.0 }\nfunc f(g mut Grid) { set(mut g) }", nil},                  // IndexMut's bound gives Index's method too
		{"trait Table: Index<int, []f64> {}\nstruct T impl Table { rows [][]f64 }\nfunc (t ref T) Index(i int) ref []f64 { return ref t.rows[i] }", nil},
		{"func f(t ref Index<int, f64>) ref f64 { return t.Index(0) }", nil}, // a trait value: no method takes Self
		{"struct K impl Lookup<ref string, int> { n int }\nfunc (k ref K) Get(s ref string) ref int? { return Some(ref k.n) }", nil},
		{"struct R impl Index<int, ref int> { v []int }\nfunc (r ref R) Index(i int) ref int { return ref r.v[i] }", nil},                                                                                               // ref of a borrow is the borrow
		{"struct Index<T> { n int }\nstruct A impl Lookup<Index<int>, int> { n int }\nfunc (a ref A) Get(i Index<int>) ref int? { return Some(ref a.n) }\nfunc f(a ref A, i Index<int>) int { return a[i] ?? 0 }", nil}, // arena's: a struct named Index is a key type
		{"func Index(n int) int { return n }\nstruct D impl Index<int, int> { v []int }\nfunc (d ref D) Index(i int) ref int { return ref d.v[i] }\nfunc f(d ref D) int { return d[Index(0)] }", nil},                   // an impl list looks a trait up past a name that is not one
		// The arguments: two, and no mut of a borrow.
		{"struct R impl Index { n int }", []string{"Index takes two type arguments, the key's type and the element's"}},
		{"struct R impl LookupMut<int> { n int }", []string{"LookupMut takes two type arguments, the key's type and the element's"}},
		{"func f<C: Index<int, f64, f64>>(c ref C) {}", []string{"Index takes two type arguments, the key's type and the element's"}},
		{"struct R impl IndexMut<int, ref f64> { n int }", []string{"cannot write mut of a borrow type: IndexMut lends mut ref f64; write the type it borrows"}},
		{"func f<C: LookupMut<int, ref f64>>(c mut C) {}", []string{"cannot write mut of a borrow type: LookupMut lends mut ref f64"}},
		// The methods, as any trait asks for them.
		{"struct R impl Index<int, f64> { v []f64 }", []string{"R does not implement Index<int, f64>: missing method Index(int) ref f64"}},
		{"struct R impl IndexMut<int, f64> { v []f64 }\nfunc (r mut R) IndexMut(i int) mut f64 { return mut r.v[i] }", []string{"R does not implement IndexMut<int, f64>: missing method Index(int) ref f64, required by Index<int, f64>"}},
		{"struct R impl Lookup<int, f64> { v []f64 }\nfunc (r ref R) Get(i int) ref f64 { return ref r.v[i] }", []string{"method R.Get has the wrong signature for Lookup<int, f64>: have (ref R) Get(int) ref f64, want (ref R) Get(int) ref f64?"}},
		{"struct R impl Index<int, f64> { v []f64 }\nfunc (r mut R) Index(i int) mut f64 { return mut r.v[i] }", []string{"method R.Index has the wrong signature for Index<int, f64>: have (mut R) Index(int) mut f64, want (ref R) Index(int) ref f64"}},
		// One instance of each, counting the one IndexMut refines.
		{"struct R impl Index<int, f64>, IndexMut<int, i64> { n int }", []string{"R implements Index<int, f64> and through IndexMut<int, i64>, Index<int, i64>: a type implements a generic trait at one argument"}},
		{"struct R impl Index<int, f64>, Index<int, f64> { n int }\nfunc (r ref R) Index(i int) ref f64 { for {} }", []string{"Index<int, f64> listed twice"}},
		{"struct R impl Index<int, f64>, Index<u8, f64> { n int }\nfunc (r ref R) Index(i int) ref f64 { for {} }", []string{"Index<u8, f64> listed with another instance of Index"}},
		// A struct or an enum alone.
		{"type Rows []f64 impl Index<int, f64>\nfunc (r ref Rows) Index(i int) ref f64 { return ref r[i] }", []string{"Index is listed by a struct or an enum: Rows is declared over []f64"}},
		{"type Name string impl Lookup<int, byte>", []string{"Lookup is listed by a struct or an enum: Name is declared over string"}},
		{"trait Seq: Lookup<int, int> {}\ntype N int impl Seq", []string{"Lookup is listed by a struct or an enum: N is declared over int"}},
		{"type G2 Grid impl Index<int, f64>\nfunc (g ref G2) Index(i int) ref f64 { return ref g.rows[0][i] }", nil}, // declared over a struct
		// One form: a place or an option, not both.
		{"struct R impl Index<int, f64>, Lookup<int, f64> { n int }", []string{"R lists Index and Lookup: a type is indexed as a place or as an option, not both"}},
		{"struct R impl IndexMut<int, f64>, LookupMut<int, f64> { n int }", []string{"R lists Index and Lookup"}},
		{"func f<C: Index<int, f64> + Lookup<int, f64>>(c ref C) {}", []string{"C is bounded by Index and Lookup"}},
		{"trait Both: Index<int, f64>, Lookup<int, f64> {}", []string{"Both refines Index and Lookup"}},
		// The names it meets: a package's own Index shadows the trait, past which an impl list looks.
		{"struct Index { n int }\nstruct R impl Lookup<Index, int> { n int }\nfunc (r ref R) Get(i Index) ref int? { return Some(ref r.n) }", nil},
		{"func Index() {}\nstruct R impl Index<int, int> { n int }\nfunc (r ref R) Index(i int) ref int { return ref r.n }", nil},
	}
	for _, tt := range tests {
		got := checkErrors(t, prelude+indexPrelude+tt.src)
		if len(got) != len(tt.want) {
			t.Errorf("%s:\n  got %d errors %q\n  want %d %q", tt.src, len(got), got, len(tt.want), tt.want)
			continue
		}

		for i := range got {
			if !strings.Contains(got[i], tt.want[i]) {
				t.Errorf("%s:\n  got  %q\n  want %q", tt.src, got[i], tt.want[i])
			}
		}
	}
}

// TestIndexExpressions checks c[k] on a type that implements an index
// trait: a place through Index, IndexMut chosen by a use that changes
// it or lends it mut, an option through Get and GetMut, through a
// bound and a trait value, and what each form refuses.
func TestIndexExpressions(t *testing.T) {
	const readOnly = "struct R impl Index<int, f64> { v []f64 }\nfunc (r ref R) Index(i int) ref f64 { return ref r.v[i] }\n"
	const lookupOnly = "struct L impl Lookup<int, int> { v []int }\nfunc (l ref L) Get(i int) ref int? { return None }\n"
	const constants = `struct P impl IndexMut<int, int> { a int }
func (p ref P) Index(i int) ref int { return ref p.a }
func (p mut P) IndexMut(i int) mut int { return mut p.a }
const origin = P{a: 1}
struct Lo impl LookupMut<int, int> { a int }
func (l ref Lo) Get(i int) ref int? { return Some(ref l.a) }
func (l mut Lo) GetMut(i int) mut int? { return Some(mut l.a) }
const lo = Lo{a: 1}
`
	tests := []struct {
		src  string
		want []string
	}{
		// The place form: read, written, lent, and changed by a method.
		{"func f(g ref Grid) f64 { return g[0][1] }", nil},
		{"func f(g ref Grid) int { return len(g[0]) }", nil},
		{"func f(g mut Grid) { g[0][1] = 2.0 }", nil},
		{"func f(g mut Grid) { g[0][1] += 2.0 }", nil},
		{"func f(g mut Grid) { g[0][1]++ }", nil},
		{"func f(g mut Grid) { g[0].Push(1.0) }", nil},
		{"func f(g mut Grid) { r := mut g[0]\nr.Push(1.0) }", nil},
		{"func f(g mut Grid) { for _, x := range mut g[0] { *x = 0.0 } }", nil},
		{"func f(g ref Grid) f64 { r := ref g[0]\nreturn r[0] }", nil},
		{"func f() f64 { g := Grid{rows: [][]f64{[]f64{1.0}}}\ng[0][0] = 2.0\nreturn g[0][0] }", nil},
		{readOnly + "func f(r ref R) f64 { return r[0] }", nil},
		// Through a bound and a trait value.
		{"func sum<C: Index<int, f64>>(c ref C) f64 { return c[0] + c[1] }", nil},
		{"func set<C: IndexMut<int, f64>>(c mut C) { c[0] = 1.0 }", nil},
		{"func f(t ref Index<int, f64>) f64 { return t[0] }", nil},
		// The option form.
		{"func f(v ref Vec<int>) int { return v[0] ?? 0 }", nil},
		{"func f(v ref Vec<int>) bool { if x := v[0] { return *x > 0 }\nreturn false }", nil},
		{"func f(v mut Vec<int>) { if x := mut v[0] { *x += 1 } }", nil},
		{"func f(v ref Vec<int>) ref int? { return ref v[0] }", nil},
		{"func f(v mut Vec<int>) mut int? { return mut v[0] }", nil},
		{"func first<T, C: Lookup<int, T>>(c ref C) ref T? { return c[0] }", nil},
		// What the place form refuses.
		{"func f(g ref Grid) { g[0] = []f64{} }", []string{"cannot borrow g as mut through a ref"}},
		{"func f(g ref Grid) { g[0].Push(1.0) }", []string{"cannot borrow g as mut through a ref"}},
		{readOnly + "func f(r mut R) { r[0] = 1.0 }", []string{"cannot assign to r[0]: R implements Index and not IndexMut"}},
		{readOnly + "func f(r mut R) { r[0] += 1.0 }", []string{"cannot assign to r[0]: R implements Index and not IndexMut"}},
		{readOnly + "func f(r mut R) { p := mut r[0]\n*p = 1.0 }", []string{"cannot borrow r[0] as mut: R implements Index and not IndexMut"}},
		{counters + "struct Ro impl Index<int, Count> { cs []Count }\nfunc (r ref Ro) Index(i int) ref Count { return ref r.cs[i] }\nfunc f(r mut Ro) { for n := range r[0] { print(n) } }", []string{"cannot range over r[0]: Ro implements Index and not IndexMut"}},
		{counters + "func f(c ref Cs) { for n := range c[0] { print(n) } }", []string{"cannot range over c[0]: Next changes the iterator, which a ref lends for reading"}},
		{"func f(g ref Grid) []f64 { return g[0] }", []string{"cannot move g[0] out of a borrow"}},
		{"func f(g mut Grid) { r := ref g[0]\ng[1] = []f64{}\nprint(len(r)) }", []string{"cannot borrow g as mut: g is borrowed as ref by r"}},
		{"func f(g ref Grid) int { return len(g[\"a\"]) }", []string{"cannot use a value of type string as int in argument"}},
		// What the option form refuses.
		{"func f(v mut Vec<int>) { v[0] = 1 }", []string{"cannot assign to v[0]: Vec<int> lends an option; write if v := mut v[0] { *v = x }"}},
		{"func f(v mut Vec<int>) { v[0] += 1 }", []string{"cannot assign to v[0]: Vec<int> lends an option"}},
		{"func f(v ref Vec<int>) { if x := mut v[0] { *x = 1 } }", []string{"cannot borrow v as mut through a ref"}},
		{lookupOnly + "func f(l mut L) { if x := mut l[0] { *x = 1 } }", []string{"cannot borrow l[0] as mut: L implements Lookup and not LookupMut"}},
		{"func f(v mut Vec<int>) int { return take(mut v[0]) }", []string{"cannot lend v[0] as a place"}},
		{"func f(v ref Vec<int>) ref int? { return ref (v[0]) }", nil},
		{"func f(v mut Vec<int>) mut int? { return mut (v[0]) }", nil},
		// What a constant or a value the expression makes refuses, as a field or a slice's element of one does.
		{constants + "func f() { origin[0] = 5 }", []string{"IndexMut lends its receiver mut, which needs a place, a variable or a field, element or *p of one: origin is not one"}},
		{constants + "func f() { origin[0]++ }", []string{"IndexMut lends its receiver mut"}},
		{constants + "func f() { p := mut origin[0]\n*p = 1 }", []string{"IndexMut lends its receiver mut"}},
		{constants + "func f() { if v := mut lo[0] { *v = 2 } }", []string{"GetMut lends its receiver mut, which needs a place, a variable or a field, element or *p of one: lo is not one"}},
		{constants + "func f() int { return origin[0] + (lo[0] ?? 0) }", nil},
		{"func mk() Grid { return Grid{rows: [][]f64{}} }\nfunc f() { mk()[0] = []f64{} }", []string{"cannot assign to mk()[0]: it is no place, but a value the expression makes"}},
		{"func mk() Grid { return Grid{rows: [][]f64{}} }\nfunc f() []f64 { return mk()[0] }", []string{"cannot move mk()[0] out of a borrow"}},
		{"func f(v ref Vec<int>) { v[1:2] }", []string{"cannot slice a value of type ref Vec<int>"}},
		// A type that lists neither is not indexed.
		{"struct P { x int }\nfunc f(p P) int { return p[0] }", []string{"cannot index a value of type P"}},
	}
	for _, tt := range tests {
		matchErrors(t, tt.src, checkErrors(t, prelude+indexPrelude+tt.src), tt.want)
	}
}

// TestIndexRewrite checks the calls c[k] becomes once the body is
// checked: the method each use chose, in the order the body names
// them, with the call's type recorded and the element read through it.
func TestIndexRewrite(t *testing.T) {
	tests := []struct {
		src  string
		want []string // the methods called, each "name type", where the type is the call's
	}{
		{"func f(g ref Grid) f64 { return g[0][1] }", []string{"Index ref []f64"}},
		{"func f(g mut Grid) { g[0][1] = 2.0 }", []string{"IndexMut mut []f64"}},
		{"func f(g mut Grid) { g[0][1] += g[1][0] }", []string{"IndexMut mut []f64", "Index ref []f64"}},
		{"func f(g mut Grid) { g[0].Push(1.0) }", []string{"IndexMut mut []f64"}},
		{counters + "func f(c mut Cs) { for n := range c[0] { print(n) } }", []string{"IndexMut mut Count"}},
		{"struct H { m mut Grid }\nstruct O impl Index<int, H> { h H }\nfunc (o ref O) Index(i int) ref H { return ref o.h }\nfunc f(o mut O) int { return len(o[0].m.rows) }", []string{"Index ref H"}}, // a read through the borrow the element holds
		{"func f(g mut Grid) int { return len(g[0]) }", []string{"Index ref []f64"}},
		{"func f(v ref Vec<int>) int { return v[0] ?? 0 }", []string{"Get ref int?"}},
		{"func f(v mut Vec<int>) { if x := mut v[0] { *x += 1 } }", []string{"GetMut mut int?"}},
		{"func set<C: IndexMut<int, f64>>(c mut C) { c[0] = c[1] }", []string{"IndexMut mut f64", "Index ref f64"}},
		{"var g = Grid{rows: [][]f64{}}\nvar n = len(g[0])", []string{"Index ref []f64"}},
	}
	for _, tt := range tests {
		src := prelude + indexPrelude + tt.src
		f, file, err := parser.ParseFile("test.snello", []byte(src))
		if err != nil {
			t.Fatalf("%s: %v", tt.src, err)
		}

		info := &Info{}
		if _, err := libraryConfig().Check("", file, f, info); err != nil {
			t.Errorf("%s: %v", tt.src, err)
			continue
		}

		var got []string
		ast.Inspect(f, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok && call.Indexed {
				sel := call.Fun.(*ast.SelectorExpr)
				if fn, ok := info.Uses[sel.Sel].(*Func); !ok || fn.Name() != sel.Sel.Name {
					t.Errorf("%s: %s: the method is not recorded", tt.src, sel.Sel.Name)
				}

				got = append(got, sel.Sel.Name+" "+info.Types[call].String())
			}

			return true
		})

		if !slices.Equal(got, tt.want) {
			t.Errorf("%s:\n  got  %q\n  want %q", tt.src, got, tt.want)
		}
	}
}

// matchErrors reports the errors got for src that are not those wanted,
// in order, each containing its text.
func matchErrors(t *testing.T, src string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s:\n  got %d errors %q\n  want %d %q", src, len(got), got, len(want), want)
		return
	}

	for i := range got {
		if !strings.Contains(got[i], want[i]) {
			t.Errorf("%s:\n  got  %q\n  want %q", src, got[i], want[i])
		}
	}
}

// TestIndexAcrossExport checks that a generic body's c[k], written to
// the package's export data as the call it was rewritten to, reads back
// as that call still marked an index's: the backend orders c[k] op= v
// and c[k] = v by the mark, in the instances another package makes.
func TestIndexAcrossExport(t *testing.T) {
	const src = `package grid
func Bump<C: IndexMut<int, int>>(c mut C, k int, v int) { c[k] += v }
func Put<C: IndexMut<int, int>>(c mut C, k int, v int) { c[k] = v }
func First<C: Lookup<int, int>>(c ref C) int { return c[0] ?? 0 }
`
	fset := token.NewFileSet()
	file := fset.AddFile("grid.snello", len(src))
	f, err := parser.Parse(file, []byte(src))
	if err != nil {
		t.Fatal(err)
	}

	info := &Info{}
	checked, err := (&Config{Standard: true}).Check("grid", file, f, info)
	if err != nil {
		t.Fatal(err)
	}

	data, err := Export(checked, []*token.File{file}, info, fset)
	if err != nil {
		t.Fatal(err)
	}

	read, _, err := readExport(data, token.NewFileSet(), nil, &Info{})
	if err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]string{"Bump": "IndexMut", "Put": "IndexMut", "First": "Get"} {
		var got []string
		ast.Inspect(read.scope.Lookup(name).(*Func).Decl().Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok && call.Indexed {
				got = append(got, call.Fun.(*ast.SelectorExpr).Sel.Name)
			}

			return true
		})
		if !slices.Equal(got, []string{want}) {
			t.Errorf("%s: the index calls read back as %q, want [%s]", name, got, want)
		}
	}
}

// TestIndexInstancesAcrossPackages checks that an index trait's
// instance made by one check is the one another check made with the
// same arguments, the universe's traits keeping none of their own: a
// program's bound is met by a library's type, and a library's bound by
// a program's type.
func TestIndexInstancesAcrossPackages(t *testing.T) {
	lib := "package box\nstruct Box impl LookupMut<int, string> { v []string }\nfunc (b ref Box) Get(i int) ref string? { return None }\nfunc (b mut Box) GetMut(i int) mut string? { return None }\nfunc First<C: Lookup<int, string>>(c ref C) ref string? { return c.Get(0) }\n"
	tests := []struct {
		src  string
		want []string
	}{
		{"func at<C: Lookup<int, string>>(c ref C) ref string? { return c.Get(0) }\nfunc f(b ref box.Box) ref string? { return at(b) }", nil},
		{"func at<T, C: LookupMut<int, T>>(c mut C) mut T? { return c.GetMut(0) }\nfunc f(b mut box.Box) mut string? { return at(mut b) }", nil},
		{"struct Mine impl Lookup<int, string> { v []string }\nfunc (m ref Mine) Get(i int) ref string? { return None }\nfunc f(m ref Mine) ref string? { return box.First(m) }", nil},
		{"func at<C: Lookup<int, int>>(c ref C) {}\nfunc f(b ref box.Box) { at(b) }", []string{"cannot use box.Box as the type parameter C of at: box.Box does not implement Lookup<int, int>"}},
	}
	for _, tt := range tests {
		imp := &sourceImporter{srcs: map[string]string{"box": lib}, loaded: map[string]*Package{}}
		imp.conf.Importer = imp
		f, file, err := parser.ParseFile("test.snello", []byte("package main\nimport \"box\"\n"+tt.src))
		if err != nil {
			t.Fatal(err)
		}

		var got []string
		if _, err := imp.conf.Check("", file, f, nil); err != nil {
			for _, e := range err.(scanner.ErrorList) {
				got = append(got, e.Error())
			}
		}
		if len(got) != len(tt.want) {
			t.Errorf("%s:\n  got %d errors %q\n  want %d %q", tt.src, len(got), got, len(tt.want), tt.want)
			continue
		}

		for i := range got {
			if !strings.Contains(got[i], tt.want[i]) {
				t.Errorf("%s:\n  got  %q\n  want %q", tt.src, got[i], tt.want[i])
			}
		}
	}
}

// TestIndexReads holds a match, an if that binds, ?? and ? to reading an
// element an index trait lends, or a part of one, through the read
// method, ref, whatever the container is reached through: a change
// through what they give is refused, and is written mut, through the
// write method.
func TestIndexReads(t *testing.T) {
	const decls = "package p\nimport \"buffer\"\nfunc show(s ref string) {}\n" +
		"struct Row { name string?; tags []string? }\n"
	tests := []struct {
		name, src, want string
	}{
		{"a match reads", "func f(b mut buffer.Buffer<string?>) { match b[0] { Some(s) => show(s), None => {} } }", ""},
		{"an if reads", "func f(b mut buffer.Buffer<string?>) { if s := b[0] { show(s) } }", ""},
		{"?? reads", "func f(b mut buffer.Buffer<string?>) { show(b[0] ?? \"-\") }", ""},
		{"? reads", "func f(b mut buffer.Buffer<string?>) int? { s := b[0]?; return Some(len(s)) }", ""},
		{"a match changes through a read", "func f(b mut buffer.Buffer<string?>) { match b[0] { Some(s) => *s = \"x\".Clone(), None => {} } }", "cannot assign to *s through a ref borrow"},
		{"an if changes through a read", "func f(b mut buffer.Buffer<string?>) { if s := b[0] { *s = \"x\".Clone() } }", "cannot assign to *s through a ref borrow"},
		{"?? changes through a read", "func f(b mut buffer.Buffer<string?>) { s := b[0] ?? return; *s = \"x\".Clone() }", "cannot assign to *s through a ref borrow"},
		{"? changes through a read", "func f(b mut buffer.Buffer<string?>) int? { s := b[0]?; *s = \"x\".Clone(); return Some(len(s)) }", "cannot assign to *s through a ref borrow"},
		{"a parenthesized element read", "func f(b mut buffer.Buffer<string?>) { show((b[0]) ?? \"-\") }", ""},
		{"a parenthesized element changed", "func f(b mut buffer.Buffer<string?>) { s := (b[0]) ?? return; *s = \"x\".Clone() }", "cannot assign to *s through a ref borrow"},
		{"a field of an element read", "func f(b mut buffer.Buffer<Row>) { show(b[0].name ?? \"-\") }", ""},
		{"a field of an element changed", "func f(b mut buffer.Buffer<Row>) { s := b[0].name ?? return; *s = \"x\".Clone() }", "cannot assign to *s through a ref borrow"},
		{"a slice in an element read", "func f(b mut buffer.Buffer<Row>) { show(b[0].tags[1] ?? \"-\") }", ""},
		{"a slice in an element changed", "func f(b mut buffer.Buffer<Row>) int? { s := b[0].tags[1]?; *s = \"x\".Clone(); return Some(len(s)) }", "cannot assign to *s through a ref borrow"},
		{"a change written mut", "func f(b mut buffer.Buffer<string?>) { match mut b[0] { Some(s) => *s = \"x\".Clone(), None => {} } }", ""},
		{"an element taken by value", "func f(b buffer.Buffer<string?>) string { return b[0] ?? \"-\".Clone() }", "cannot use a value of type ref string as string"},
	}
	for _, tt := range tests {
		got := checkErrors(t, decls+tt.src)
		switch {
		case tt.want == "" && len(got) > 0:
			t.Errorf("%s: %s\n  refused: %q", tt.name, tt.src, got)
		case tt.want != "" && (len(got) != 1 || !strings.Contains(got[0], tt.want)):
			t.Errorf("%s: %s\n  got %q\n  want one error containing %q", tt.name, tt.src, got, tt.want)
		}
	}
}
