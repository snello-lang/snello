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

// textSrc declares a struct of a number, a float and a string, which
// prints its string as it is; an enum, whose payloads are quoted; and a
// list, which holds itself.
const textSrc = `package p

struct Point {
	n int
	f f64
	s string
}

enum Shape {
	Named(label string)
	Sized(side u8)
}

enum List {
	Nil
	Cons(v int, rest *List)
}
`

// needs is the text functions f asks for, in order of name.
func needs(f func(need func(name string))) []string {
	var names []string
	f(func(name string) {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	})

	slices.Sort(names)
	return names
}

// TestValueText asks for a number's text for each number a type holds
// and the quoting of a string inside a constructor, and for nothing for
// a string or a bool; a type that holds itself is walked once.
func TestValueText(t *testing.T) {
	f, file, err := parser.ParseFile("p.snello", []byte(textSrc))
	if err != nil {
		t.Fatal(err)
	}

	pkg, err := libraryConfig().Check("", file, f, &Info{})
	if err != nil {
		t.Fatal(err)
	}

	typeOf := func(name string) Type { return pkg.Scope().Lookup(name).Type() }
	for _, c := range []struct {
		t    Type
		want []string
	}{
		{typeOf("Point"), []string{TextFloat, TextInt}},
		{typeOf("Shape"), []string{TextQuote, TextUint}},
		{typeOf("List"), []string{TextInt}},
		{Typ[String], nil},
		{Typ[Bool], nil},
		{NewSlice(Typ[Float32]), []string{TextFloat}},
	} {
		if got := needs(func(need func(string)) { ValueText(c.t, need) }); !slices.Equal(got, slices.Sorted(slices.Values(c.want))) {
			t.Errorf("printing %s needs %v, want %v", c.t, got, c.want)
		}
	}
}

// TestVerbText asks for what a verb writes, its width's padding, of an
// owned text and of a lent one, and its precision's cut among them.
func TestVerbText(t *testing.T) {
	for _, c := range []struct {
		format string
		t      Type
		want   []string
	}{
		{"%5.2f", Typ[Float64], []string{TextPad, TextPadded, TextFixed}},
		{"%08d", Typ[Int], []string{TextInt, TextPadZero}},
		{"%.3d", Typ[Int], []string{TextDigits, TextInt}},
		{"%x", Typ[Int], []string{TextIntBase}},
		{"%x", NewSlice(Typ[Uint8]), []string{TextHex}},
		{"%c", Typ[Int], []string{TextChar}},
		{"%.2s", Typ[String], []string{TextCut}},
		{"%q", Typ[String], []string{TextQuote}},
		{"%q", Typ[Int], []string{TextQuoteR}},
		{"%e", Typ[Float64], []string{TextE}},
		{"%.3g", Typ[Float64], []string{TextG}},
		{"%v", Typ[Float64], []string{TextFloat}},
		{"%s", Typ[String], nil},
		{"%d", nil, nil}, // an argument with no type, which did not check
	} {
		pieces, err := ParseFormat(c.format)
		if err != nil {
			t.Fatal(err)
		}

		var verb FormatPiece
		for _, p := range pieces {
			if p.Verb != 0 {
				verb = p
			}
		}

		got := needs(func(need func(string)) { VerbText(verb, c.t, need) })
		want := slices.Sorted(slices.Values(c.want))
		if !slices.Equal(got, want) {
			t.Errorf("%s of a %s needs %v, want %v", c.format, c.t, got, want)
		}
	}
}

// TestPrintSite asks, for each way a call prints, for the text functions
// the code written for it calls, and for nothing for a call that prints
// no number; the checker loads strconv for a package with a call that
// needs one of its functions and for no other. A writer's argument is
// not printed, nor an option's Unwrap, whose panic has no error to
// print.
func TestPrintSite(t *testing.T) {
	for _, c := range []struct {
		call    string
		want    []string
		strconv bool
	}{
		{`print(1)`, []string{TextInt}, true},
		{`print("a", true)`, nil, false},
		{`panic("a")`, nil, false},
		{`fmt.Println(1.5)`, []string{TextFloat}, true},
		{`fmt.Fprint(mut os.Stdout(), u8(1))`, []string{TextUint}, true}, // strconv loaded by os as well
		{`fmt.Printf("%5d", 1)`, []string{TextInt, TextPad, TextPadded}, true},
		{`_ = fmt.Sprintf("%s|%c", "x", 65)`, []string{TextChar}, false},
		{`_ = fmt.Sprintf("%q", "x")`, []string{TextQuote}, true},
		{`_ = r.Unwrap()`, []string{TextInt}, true},
		{`_ = q.Expect("m")`, []string{TextQuote}, true},
		{`_ = o.Unwrap()`, nil, false},
		{`expect.True(n > 2)`, []string{TextInt}, true}, // a name is shown; strconv loaded by expect as well
		{`expect.True(n+1 > 2)`, nil, true},             // an expression is not shown
		{`_ = time.Duration(5)`, nil, true},             // a package's name, which has no type, before a type's; strconv loaded by time, which prints numbers
	} {
		imports := `"fmt"`
		for _, pkg := range []string{"os", "time", "expect"} { // each prints numbers itself, so loads strconv
			if strings.Contains(c.call, pkg+".") {
				imports += `; "` + pkg + `"`
			}
		}

		src := "package p\n\nimport (" + imports + ")\n\nfunc f(r Result<string, int>, q Result<string, string?>, o string?, n int) {\n\t" + c.call + "\n\tfmt.Println(\"\")\n}\n"
		f, file, err := parser.ParseFile("p.snello", []byte(src))
		if err != nil {
			t.Fatal(err)
		}

		imp := &fileImporter{loaded: make(map[string]*Package)}
		imp.conf.Importer = imp
		imp.std = Config{Importer: imp, Standard: true}
		info := &Info{}
		if _, err := imp.conf.Check("", file, f, info); err != nil {
			t.Fatalf("%s: %v", c.call, err)
		}

		got := needs(func(need func(string)) {
			ast.Inspect(f, func(n ast.Node) bool {
				if x, ok := n.(*ast.CallExpr); ok {
					PrintSite(info, x, need)
				}

				return true
			})
		})
		if !slices.Equal(got, slices.Sorted(slices.Values(c.want))) {
			t.Errorf("%s needs %v, want %v", c.call, got, c.want)
		}

		if loaded := imp.loaded[StrconvPath] != nil; loaded != c.strconv {
			t.Errorf("%s loads strconv: %v, want %v", c.call, loaded, c.strconv)
		}
	}
}

// TestSelfFormatted sends a verb to a type's own Format when the type
// lists fmt.Formatter, or is a trait value of it, for every verb but
// %+v, an error's chain, which fmt prints itself; a type that lists
// Stringer or Error alone, or nothing, is printed by the backend.
func TestSelfFormatted(t *testing.T) {
	f, file, err := parser.ParseFile("p.snello", []byte(`package main
import "fmt"
struct Money impl fmt.Formatter { cents int }
func (m ref Money) Format(f mut fmt.State, verb rune) { f.Pad("$") }
struct Fail impl Error, fmt.Formatter { code int }
func (e ref Fail) Format(f mut fmt.State, verb rune) { f.WriteString("fail") }
struct Point impl fmt.Stringer { x int }
func (p ref Point) String() string { return "p" }
func main() {
	var tv fmt.Formatter = Money{cents: 2}
	m, e, p, n := Money{cents: 1}, Fail{code: 3}, Point{x: 1}, 7
	_ = m
	_ = e
	_ = p
	_ = n
	_ = tv
}`))
	if err != nil {
		t.Fatal(err)
	}

	info := &Info{}
	if _, err := libraryConfig().Check("", file, f, info); err != nil {
		t.Fatal(err)
	}

	body := f.Decls[len(f.Decls)-1].(*ast.FuncDecl).Body.List
	plain := FormatPiece{Verb: 'v', Width: -1, Prec: -1}
	chain := FormatPiece{Verb: 'v', Plus: true, Width: -1, Prec: -1}
	hex := FormatPiece{Verb: 'x', Width: 8, Prec: -1}
	tests := []struct {
		at    int
		piece FormatPiece
		want  bool
	}{
		{2, plain, true},  // a Formatter, %v
		{2, hex, true},    // and every other verb, with a width
		{3, plain, true},  // a Formatter that is an error, %v
		{3, chain, false}, // but %+v is the chain
		{4, plain, false}, // a Stringer
		{4, hex, false},
		{5, plain, false}, // an int
		{6, plain, true},  // a trait value of Formatter
		{6, hex, true},
	}
	for _, tt := range tests {
		x := body[tt.at].(*ast.AssignStmt).Rhs[0]
		if got := SelfFormatted(tt.piece, info.Types[x]); got != tt.want {
			t.Errorf("SelfFormatted(%%%c, %s) = %v, want %v", tt.piece.Verb, info.Types[x], got, tt.want)
		}
	}
}
