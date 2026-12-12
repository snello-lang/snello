// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package format

import (
	"strings"
	"testing"
)

// A formCase is a file as an author wrote it and as the formatter
// writes it.
type formCase struct {
	name, in, want string
}

// formCases are the forms of each construct, written out of shape and
// as they are formatted.
var formCases = []formCase{
	{"indentation and spaces", "package p\n\nfunc f()   int {\n  x:=1\n      return x\n}\n", "package p\n\nfunc f() int {\n\tx := 1\n\treturn x\n}\n"},
	{"binary operators by precedence", "package p\n\nfunc f(a int, b int) int {\n\treturn a*b+a\n}\n", "package p\n\nfunc f(a int, b int) int {\n\treturn a*b + a\n}\n"},
	{"operators in arguments", "package p\n\nfunc f(a int) int {\n\treturn g(a + 1, a)\n}\n", "package p\n\nfunc f(a int) int {\n\treturn g(a+1, a)\n}\n"},
	{"a slice with binary bounds", "package p\n\nfunc f(s ref string, i int) ref string {\n\treturn s[i+1:i+2]\n}\n", "package p\n\nfunc f(s ref string, i int) ref string {\n\treturn s[i+1 : i+2]\n}\n"},
	{"a for with no condition", "package p\n\nfunc f() {\n\tfor i := 0;; i++ {\n\t\tbreak\n\t}\n}\n", "package p\n\nfunc f() {\n\tfor i := 0; ; i++ {\n\t\tbreak\n\t}\n}\n"},
	{"an if over lines", "package p\n\nfunc f(c bool) int {\n\tif c { return 1 }\n\treturn 0\n}\n", "package p\n\nfunc f(c bool) int {\n\tif c {\n\t\treturn 1\n\t}\n\n\treturn 0\n}\n"},
	{"a short body on one line", "package p\n\nfunc f() int { return 1 }\n", "package p\n\nfunc f() int { return 1 }\n"},
	{"blank lines kept and capped", "package p\n\nfunc f() {\n\n\ta()\n\n\n\tb()\n\n}\n", "package p\n\nfunc f() {\n\ta()\n\n\tb()\n}\n"},
	{"a run of constants stays together", "package p\n\nconst a = 1\nconst b = 2\n\nfunc f() {}\n", "package p\n\nconst a = 1\nconst b = 2\n\nfunc f() {}\n"},
	{"struct fields in columns", "package p\n\nstruct Config {\n\tHost string = \"localhost\" // where\n\tPort int = 8080\n\tdebug bool\n}\n", "package p\n\nstruct Config {\n\tHost  string = \"localhost\" // where\n\tPort  int    = 8080\n\tdebug bool\n}\n"},
	{"struct attributes and comments in columns", "package p\n\nstruct Config {\n\tHost string = \"localhost\" @Name(\"host\")\n\tTags []string @OmitEmpty\n\tdebug bool // never written out\n}\n", "package p\n\nstruct Config {\n\tHost  string   = \"localhost\" @Name(\"host\")\n\tTags  []string               @OmitEmpty\n\tdebug bool     // never written out\n}\n"},
	{"a struct on one line", "package p\n\nstruct Case { name string; in []int }\n", "package p\n\nstruct Case { name string; in []int }\n"},
	{"enum variants", "package p\n\nenum Value {\n  Null\n  Pair(key string, value int) // a pair\n}\n", "package p\n\nenum Value {\n\tNull\n\tPair(key string, value int) // a pair\n}\n"},
	{"enum attributes and comments in columns", "package p\n\nenum Value {\n\tNull @Name(\"null\")\n\tPair(key string, value int) @Name(\"pair\") // a pair\n\tB(b bool) // b\n}\n", "package p\n\nenum Value {\n\tNull                        @Name(\"null\")\n\tPair(key string, value int) @Name(\"pair\") // a pair\n\tB(b bool)                   // b\n}\n"},
	{"a trait with fields and methods", "package p\n\ntrait Named: Shape {\n  var name string\n  func (s ref Self) Name() ref string\n}\n", "package p\n\ntrait Named: Shape {\n\tvar name string\n\tfunc (s ref Self) Name() ref string\n}\n"},
	{"type parameters and bounds", "package p\n\nfunc Max<T:Ord , U>(a T, b U) T {\n\treturn a\n}\n", "package p\n\nfunc Max<T: Ord, U>(a T, b U) T {\n\treturn a\n}\n"},
	{"parameters of one type", "package p\n\nfunc f(i, j int) {}\n", "package p\n\nfunc f(i, j int) {}\n"},
	{"an option of a borrow of a slice", "package p\n\nfunc f(b ref []byte) (ref []byte)? {\n\treturn None\n}\n", "package p\n\nfunc f(b ref []byte) (ref []byte)? {\n\treturn None\n}\n"},
	{"a borrow of an option", "package p\n\nfunc f(x ref (int?)) {}\n", "package p\n\nfunc f(x ref (int?)) {}\n"},
	{"ref and mut operands", "package p\n\nfunc f(xs mut []int) {\n\tg(ref  xs, mut xs)\n}\n", "package p\n\nfunc f(xs mut []int) {\n\tg(ref xs, mut xs)\n}\n"},
	{"try and coalesce", "package p\n\nfunc f() int? {\n\tx := g()?\n\ty := h()??0\n\treturn Some(x + y)\n}\n", "package p\n\nfunc f() int? {\n\tx := g()?\n\ty := h() ?? 0\n\treturn Some(x + y)\n}\n"},
	{"a match with block arms", "package p\n\nfunc f(v int) int {\n\treturn match v {\n\t\t0=>1,\n\t\tn if n>0 => {\n\t\t\tn\n\t\t}\n\t\t_ => 2\n\t}\n}\n", "package p\n\nfunc f(v int) int {\n\treturn match v {\n\t\t0 => 1,\n\t\tn if n > 0 => {\n\t\t\tn\n\t\t},\n\t\t_ => 2,\n\t}\n}\n"},
	{"a match on one line", "package p\n\nfunc f(v int) int {\n\treturn match v { 0 => 1, _ => 2, }\n}\n", "package p\n\nfunc f(v int) int {\n\treturn match v { 0 => 1, _ => 2 }\n}\n"},
	{"a match with no value", "package p\n\nfunc f(v int) int {\n\treturn match {\n\t\tv > 0 => 1,\n\t\t_ => 0,\n\t}\n}\n", "package p\n\nfunc f(v int) int {\n\treturn match {\n\t\tv > 0 => 1,\n\t\t_ => 0,\n\t}\n}\n"},
	{"if binding a pattern", "package p\n\nfunc f(o int?) {\n\tif Some(n):=o {\n\t\tg(n)\n\t} else {\n\t\th()\n\t}\n}\n", "package p\n\nfunc f(o int?) {\n\tif Some(n) := o {\n\t\tg(n)\n\t} else {\n\t\th()\n\t}\n}\n"},
	{"select", "package p\n\nfunc f(c chan int) {\n\tselect {\n\t\tcase v := <-c:\n\t\t\tg(v)\n\t\tdefault:\n\t}\n}\n", "package p\n\nfunc f(c chan int) {\n\tselect {\n\tcase v := <-c:\n\t\tg(v)\n\tdefault:\n\t}\n}\n"},
	{"a composite literal over lines", "package p\n\nfunc f() []int {\n\treturn []int{\n\t\t1,\n\t\t2}\n}\n", "package p\n\nfunc f() []int {\n\treturn []int{\n\t\t1,\n\t\t2}\n}\n"},
	{"a literal closed on its own line", "package p\n\nfunc f() []int {\n\treturn []int{\n\t\t1,\n\t\t2,\n\t}\n}\n", "package p\n\nfunc f() []int {\n\treturn []int{\n\t\t1,\n\t\t2,\n\t}\n}\n"},
	{"a call over lines", "package p\n\nfunc f() {\n\tg(1,\n\t\t2)\n}\n", "package p\n\nfunc f() {\n\tg(1,\n\t\t2)\n}\n"},
	{"an if expression on one line", "package p\n\nfunc f(c bool) int {\n\treturn if c { 1 } else { 2 }\n}\n", "package p\n\nfunc f(c bool) int {\n\treturn if c { 1 } else { 2 }\n}\n"},
	{"a closure with a loop goes over lines", "package p\n\nfunc f() {\n\tspawn func() { for { g() } }()\n}\n", "package p\n\nfunc f() {\n\tspawn func() {\n\t\tfor {\n\t\t\tg()\n\t\t}\n\t}()\n}\n"},
	{"a type with impl", "package p\n\ntype Key string impl Attribute\n", "package p\n\ntype Key string impl Attribute\n"},
	{"length arguments", "package p\n\nvar r Ring<byte,1024>\nvar w Ring<byte, (1<<10)>\n", "package p\n\nvar r Ring<byte, 1024>\nvar w Ring<byte, (1 << 10)>\n"},
	{"generic closing brackets", "package p\n\nfunc f() List<Option<int>> {\n\treturn New<List<int>>()\n}\n", "package p\n\nfunc f() List<Option<int>> {\n\treturn New<List<int>>()\n}\n"},
}

// TestForms formats each case and holds it to its form, and the form to
// itself.
func TestForms(t *testing.T) {
	for _, c := range formCases {
		got, err := Source("f.snello", []byte(c.in), stdOptions())
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}

		if string(got) != c.want {
			t.Errorf("%s:\ngot:\n%s\nwant:\n%s", c.name, got, c.want)
			continue
		}

		again, err := Source("f.snello", got, stdOptions())
		if err != nil || string(again) != c.want {
			t.Errorf("%s: formatting the form again gave %q, %v", c.name, again, err)
		}
	}
}

// TestComments formats a file whose comments sit everywhere a comment
// may and holds each to its place: above a declaration, at a line's
// end, alone between statements, and before a closing brace, each at
// the indentation of what it follows.
func TestComments(t *testing.T) {
	in := "// head\n\n// Package p does one thing.\npackage p\n\n// F is one.\nfunc F() int { // opens\n  x := 1 // one\n\n    // between\n  y := 2\n      // before the brace\n  return x + y\n  // at the end\n}\n"
	want := "// head\n\n// Package p does one thing.\npackage p\n\n// F is one.\nfunc F() int { // opens\n\tx := 1 // one\n\n\t// between\n\ty := 2\n\t// before the brace\n\treturn x + y\n\t// at the end\n}\n"
	got, err := Source("f.snello", []byte(in), stdOptions())
	if err != nil {
		t.Fatal(err)
	}

	if string(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}

	if strings.Count(string(got), "//") != strings.Count(in, "//") {
		t.Error("a comment was lost")
	}
}
