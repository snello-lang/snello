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
	{"a value on the line after =", "package p\n\nfunc f() {\n\tx :=\n\t\tg() + 1\n\ty = // why\n\t\th()\n}\n", "package p\n\nfunc f() {\n\tx :=\n\t\tg() + 1\n\ty = // why\n\t\th()\n}\n"},
	{"a chain of methods over lines", "package p\n\nfunc f() {\n\tnames := people.\n\t\tFilter(func(p ref Person) bool {\n\t\t\treturn p.adult\n\t\t}).\n\t\tSorted(). // by name\n\t\tCollect()\n}\n", "package p\n\nfunc f() {\n\tnames := people.\n\t\tFilter(func(p ref Person) bool {\n\t\t\treturn p.adult\n\t\t}).\n\t\tSorted(). // by name\n\t\tCollect()\n}\n"},
	{"a chain of ?? over lines", "package p\n\nfunc f() int {\n  return a() ??\n  b() ??\n      0\n}\n", "package p\n\nfunc f() int {\n\treturn a() ??\n\t\tb() ??\n\t\t0\n}\n"},
	{"a condition over lines", "package p\n\nfunc f() {\n\tif a && // set\n\t\tb ||\n\t\tc {\n\t\tg()\n\t}\n}\n", "package p\n\nfunc f() {\n\tif a && // set\n\t\tb ||\n\t\tc {\n\t\tg()\n\t}\n}\n"},
	{"the clauses of a for over lines", "package p\n\nfunc f() {\n\tfor i := 0;\n\ti < 10;\n\ti++ {\n\t\tg(i)\n\t}\n}\n", "package p\n\nfunc f() {\n\tfor i := 0;\n\t\ti < 10;\n\t\ti++ {\n\t\tg(i)\n\t}\n}\n"},
	{"results over lines", "package p\n\nfunc f(k K) (\n\tint,\n\tstring,\n) {\n\treturn g(k)\n}\n", "package p\n\nfunc f(k K) (\n\tint,\n\tstring,\n) {\n\treturn g(k)\n}\n"},
	{"type parameters over lines", "package p\n\nfunc f<K: Hash,\n\tV: Eq>(k K) V {\n\treturn g(k)\n}\n", "package p\n\nfunc f<K: Hash,\n\tV: Eq>(k K) V {\n\treturn g(k)\n}\n"},
	{"impl over lines", "package p\n\nstruct S impl Copy,\n\tEq {\n\tx int\n}\n", "package p\n\nstruct S impl Copy,\n\tEq {\n\tx int\n}\n"},
	{"the pattern and the body of an arm over lines", "package p\n\nfunc f(v V) {\n\tmatch v {\n\t\tA |\n\t\t\tB => g(),\n\t\tC(n) =>\n\t\t\th(n),\n\t}\n}\n", "package p\n\nfunc f(v V) {\n\tmatch v {\n\t\tA |\n\t\t\tB => g(),\n\t\tC(n) =>\n\t\t\th(n),\n\t}\n}\n"},
	{"literals inside a literal over lines", "package p\n\nfunc f() S {\n\treturn S{\n\t\tin: In{\n\t\t\ta: 1,\n\t\t\tb: 2,\n\t\t},\n\t\tall: []In{\n\t\t\t{a: 1, b: 2},\n\t\t\t{\n\t\t\t\ta: 3,\n\t\t\t\tb: 4,\n\t\t\t},\n\t\t},\n\t}\n}\n", "package p\n\nfunc f() S {\n\treturn S{\n\t\tin: In{\n\t\t\ta: 1,\n\t\t\tb: 2,\n\t\t},\n\t\tall: []In{\n\t\t\t{a: 1, b: 2},\n\t\t\t{\n\t\t\t\ta: 3,\n\t\t\t\tb: 4,\n\t\t\t},\n\t\t},\n\t}\n}\n"},
	{"parentheses and an index over lines", "package p\n\nfunc f() int {\n\treturn xs[\n\t\ti] * (\n\t\ta + b)\n}\n", "package p\n\nfunc f() int {\n\treturn xs[\n\t\ti] * (\n\t\ta + b)\n}\n"},
	{"empty brackets over lines", "package p\n\nfunc f() {\n\tg(\n\t)\n\th( /* none */ )\n}\n", "package p\n\nfunc f() {\n\tg()\n\th( /* none */ )\n}\n"},
	{"a type over lines, and what follows", "package p\n\ntype Key string impl Attribute,\n\tEq\n\nfunc f() {\n\tg()\n}\n", "package p\n\ntype Key string impl Attribute,\n\tEq\n\nfunc f() {\n\tg()\n}\n"},
	{"an if on the line after an operator", "package p\n\nfunc f() {\n\tok := ready &&\n\t\tif fast {\n\t\t\ttrue\n\t\t} else {\n\t\t\tslow()\n\t\t}\n}\n", "package p\n\nfunc f() {\n\tok := ready &&\n\t\tif fast {\n\t\t\ttrue\n\t\t} else {\n\t\t\tslow()\n\t\t}\n}\n"},
	{"a match on the line after ??", "package p\n\nfunc f() int {\n\treturn a() ??\n\t\tmatch kind {\n\t\t\t1 => 10,\n\t\t\t_ => 20,\n\t\t}\n}\n", "package p\n\nfunc f() int {\n\treturn a() ??\n\t\tmatch kind {\n\t\t\t1 => 10,\n\t\t\t_ => 20,\n\t\t}\n}\n"},
	{"a match on the line after =>", "package p\n\nfunc f() int {\n\treturn match a {\n\t\t1 =>\n\t\t\tmatch b {\n\t\t\t\t2 => 3,\n\t\t\t\t_ => 4,\n\t\t\t},\n\t\t_ => 5,\n\t}\n}\n", "package p\n\nfunc f() int {\n\treturn match a {\n\t\t1 =>\n\t\t\tmatch b {\n\t\t\t\t2 => 3,\n\t\t\t\t_ => 4,\n\t\t\t},\n\t\t_ => 5,\n\t}\n}\n"},
	{"a closure on the line after :=", "package p\n\nfunc f() {\n\tg :=\n\t\tfunc(x int) int {\n\t\t\treturn x\n\t\t}\n}\n", "package p\n\nfunc f() {\n\tg :=\n\t\tfunc(x int) int {\n\t\t\treturn x\n\t\t}\n}\n"},
	{"a literal with only a comment", "package p\n\nconst names []string = []string{\n// none yet\n}\n", "package p\n\nconst names []string = []string{\n\t// none yet\n}\n"},
	{"a call with only a comment", "package p\n\nfunc f() {\n\tg(\n\t\t// nothing yet\n\t)\n}\n", "package p\n\nfunc f() {\n\tg(\n\t\t// nothing yet\n\t)\n}\n"},
	{"a member of a loop over parts over lines", "package p\n\nfunc f<T>() T? {\n\treturn Some(T{ for f := range fields(T) {\n\t\t[f]: decode(f) ??\n\t\t\treturn None\n\t} })\n}\n", "package p\n\nfunc f<T>() T? {\n\treturn Some(T{ for f := range fields(T) {\n\t\t[f]: decode(f) ??\n\t\t\treturn None\n\t} })\n}\n"},
	{"a comment over lines is no break", "package p\n\nfunc f() {\n\tx = /* a\n\tb */ y\n}\n", "package p\n\nfunc f() {\n\tx = /* a\n\tb */ y\n}\n"},
	{"a comment over lines between arguments is no break", "package p\n\nfunc f() {\n\tk(a, /* x\n\ty */ b)\n}\n", "package p\n\nfunc f() {\n\tk(a, /* x\n\ty */ b)\n}\n"},
	{"a slice over lines", "package p\n\nfunc f() {\n\tg(text[4:\n\t])\n}\n", "package p\n\nfunc f() {\n\tg(text[4:\n\t])\n}\n"},
	{"a negative pattern", "package p\n\nfunc f(n int) int {\n\treturn match n {\n\t\t-1 => 0,\n\t\t-9..=-2 => 1,\n\t\t_ => 2,\n\t}\n}\n", "package p\n\nfunc f(n int) int {\n\treturn match n {\n\t\t-1 => 0,\n\t\t-9..=-2 => 1,\n\t\t_ => 2,\n\t}\n}\n"},
	{"a package's variant without fields", "package p\n\nfunc f<P>(k io.Kind) int {\n\treturn match k {\n\t\tio.NotExist=>1,\n\t\tio.Exists|io.Permission => 2,\n\t\t_ => 0,\n\t}\n}\n", "package p\n\nfunc f<P>(k io.Kind) int {\n\treturn match k {\n\t\tio.NotExist => 1,\n\t\tio.Exists | io.Permission => 2,\n\t\t_ => 0,\n\t}\n}\n"},
	{"a package's variant before a generic call", "package p\n\nfunc f<P>(k io.Kind) int {\n\treturn match k {\n\t\tio.NotExist => g<P>(a, b),\n\t\tio.Exists => (1),\n\t\t_ => 0,\n\t}\n}\n", "package p\n\nfunc f<P>(k io.Kind) int {\n\treturn match k {\n\t\tio.NotExist => g<P>(a, b),\n\t\tio.Exists => (1),\n\t\t_ => 0,\n\t}\n}\n"},
	{"a variant's empty brackets stay as written", "package p\n\nfunc f<P>(k io.Kind) int {\n\treturn match k {\n\t\tio.NotExist() => 1,\n\t\tNone() => 2,\n\t\t_ => 0,\n\t}\n}\n", "package p\n\nfunc f<P>(k io.Kind) int {\n\treturn match k {\n\t\tio.NotExist() => 1,\n\t\tNone() => 2,\n\t\t_ => 0,\n\t}\n}\n"},
	{"a package's variant in an if binding", "package p\n\nfunc f(k io.Kind) {\n\tif io.NotExist() := k {\n\t\tg()\n\t}\n}\n", "package p\n\nfunc f(k io.Kind) {\n\tif io.NotExist() := k {\n\t\tg()\n\t}\n}\n"},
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
