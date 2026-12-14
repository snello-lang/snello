// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/parser"
)

// refuseLib is a package whose reflecting function refuses what it
// cannot take: a type that is no enum, and, on an enum that lists Mark,
// a variant with an unnamed field.
const refuseLib = `package refl
struct Mark impl TypeAttribute {}
const why = "an unnamed field"
func Need<T>() int {
	return match T {
		enum => match attr(T, Mark) {
			Some(_) => {
				n := 0
				for c := range variants(T) {
					for f := range fields(c) {
						match f.name {
							"" => refuse("Need wants named fields: " + c.name + " has " + why),
							_ => n += 1,
						}
					}
				}

				n
			}
			None => 0,
		},
		_ => refuse("Need takes an enum"),
	}
}
`

// TestRefuse checks refuse where the compiler reaches it: for each type
// whose instance takes the arm that holds it, a match on an attribute
// and on a part's name decided for each copy, and the message written
// with the copy's names; a type that takes no such arm passes.
func TestRefuse(t *testing.T) {
	tests := []struct {
		src  string
		want string
	}{
		{"enum E @refl.Mark { A; B(int); C(n int) }\nfunc f() int { return refl.Need<E>() }", "refl.Need<E>: Need wants named fields: B has an unnamed field"},
		{"enum E @refl.Mark { A; C(n int) }\nfunc f() int { return refl.Need<E>() }", ""},
		{"enum E { A; B(int) }\nfunc f() int { return refl.Need<E>() }", ""}, // no Mark: the arm that refuses is not taken
		{"struct S { n int }\nfunc f() int { return refl.Need<S>() }", "refl.Need<S>: Need takes an enum"},
		{"func f() int { return 1 }", ""}, // a refuse no instance reaches refuses nothing
	}
	for _, tt := range tests {
		info := &Info{}
		imp := &sourceImporter{srcs: map[string]string{"refl": refuseLib}, loaded: map[string]*Package{}, info: info}
		imp.conf.Importer = imp
		f, file, err := parser.ParseFile("test.snello", []byte("package main\nimport \"refl\"\n"+tt.src))
		if err != nil {
			t.Fatal(err)
		}

		_, err = imp.conf.Check("", file, f, info)
		got := ""
		if err != nil {
			got = err.Error()
		}

		if tt.want == "" && got != "" || tt.want != "" && !strings.Contains(got, tt.want) {
			t.Errorf("%s:\n  got  %q\n  want %q", tt.src, got, tt.want)
		}
	}
}

// TestRefuseThroughOperator reports a refuse an operator reaches, as one
// a call by name reaches: the method a type's own + - * / % and unary -
// call, the one a compound assignment calls, its written Eq behind ==
// and !=, and the method c[k] calls, each directly and through a generic
// function bounded by the operator's trait, with the place of the
// operator; a type the refuse lets through passes.
func TestRefuseThroughOperator(t *testing.T) {
	const decls = `package p

struct Box<T: Copy> impl Copy, Add, Sub, Mul, Div, Rem, Neg, Eq, Index<int, T> {
	v T
}

func only<T: Copy>(v T) T {
	return match T {
		f64 => v,
		_ => refuse("Box works on f64 alone"),
	}
}

func (a Box<T>) Add(b Box<T>) Box<T> { return Box<T>{v: only<T>(a.v)} }
func (a Box<T>) Sub(b Box<T>) Box<T> { return Box<T>{v: only<T>(a.v)} }
func (a Box<T>) Mul(b Box<T>) Box<T> { return Box<T>{v: only<T>(a.v)} }
func (a Box<T>) Div(b Box<T>) Box<T> { return Box<T>{v: only<T>(a.v)} }
func (a Box<T>) Rem(b Box<T>) Box<T> { return Box<T>{v: only<T>(a.v)} }
func (a Box<T>) Neg() Box<T> { return Box<T>{v: only<T>(a.v)} }
func (a ref Box<T>) Eq(b ref Box<T>) bool { _ = only<T>(a.v); return true }
func (a ref Box<T>) Index(i int) ref T { _ = only<T>(a.v); return ref a.v }

func quotient<T: Div>(a T, b T) T { return a / b }
func negated<T: Neg>(a T) T { return -a }
func same<T: Eq>(a ref T, b ref T) bool { return *a == *b }

func f(a Box<int>, b Box<int>, g Box<f64>) {
	`
	for _, tt := range []struct {
		body string
		want string // the chain and the message, or "" for a body that passes
	}{
		{"_ = a + b", "Box.Add<int>, only<int>: Box works on f64 alone"},
		{"_ = a - b", "Box.Sub<int>, only<int>: Box works on f64 alone"},
		{"_ = a * b", "Box.Mul<int>, only<int>: Box works on f64 alone"},
		{"_ = a / b", "Box.Div<int>, only<int>: Box works on f64 alone"},
		{"_ = a % b", "Box.Rem<int>, only<int>: Box works on f64 alone"},
		{"_ = -a", "Box.Neg<int>, only<int>: Box works on f64 alone"},
		{"c := a\n\tc /= b\n\t_ = c", "Box.Div<int>, only<int>: Box works on f64 alone"},
		{"_ = a == b", "Box.Eq<int>, only<int>: Box works on f64 alone"},
		{"_ = a != b", "Box.Eq<int>, only<int>: Box works on f64 alone"},
		{"_ = a[0]", "Box.Index<int>, only<int>: Box works on f64 alone"},
		{"_ = quotient<Box<int>>(a, b)", "quotient<Box<int>>, Box.Div<int>, only<int>: Box works on f64 alone"},
		{"_ = negated<Box<int>>(a)", "negated<Box<int>>, Box.Neg<int>, only<int>: Box works on f64 alone"},
		{"_ = same<Box<int>>(ref a, ref b)", "same<Box<int>>, Box.Eq<int>, only<int>: Box works on f64 alone"},
		{"h := g / g\n\th += g\n\t_ = -h == g\n\t_ = h[0]\n\t_ = quotient<Box<f64>>(g, h)", ""},
		{"_ = 1 + 2 == 3", ""}, // the numbers' own operators call nothing
	} {
		errs := checkErrors(t, decls+strings.ReplaceAll(tt.body, "\\n", "\n")+"\n}\n")
		switch {
		case tt.want == "" && len(errs) > 0:
			t.Errorf("%s: refused, %v", tt.body, errs)
		case tt.want != "" && (len(errs) != 1 || !strings.Contains(errs[0], tt.want)):
			t.Errorf("%s: %v, want %q", tt.body, errs, tt.want)
		case tt.want != "" && !strings.Contains(errs[0], ":28:") && !strings.Contains(errs[0], ":29:"): // the body's first line, or its second for the compound assignment
			t.Errorf("%s: reported at %q, want the line of the operator", tt.body, errs[0])
		}
	}
}

// TestRefuseInPackageVariable refuses a package variable whose value
// reaches a refuse, as a function's body is refused, at the line of the
// variable: its value is computed when the program starts, and a refuse
// left to then would stop the program before main.
func TestRefuseInPackageVariable(t *testing.T) {
	const decls = `package p

struct Box<T: Copy> impl Copy, Div {
	v T
}

func only<T: Copy>(v T) T {
	return match T {
		f64 => v,
		_ => refuse("Box works on f64 alone"),
	}
}

func (a Box<T>) Div(b Box<T>) Box<T> { return Box<T>{v: only<T>(a.v)} }

`
	for _, tt := range []struct {
		value string
		want  string // the chain and the message, or "" for a value that passes
	}{
		{"var z = only<int>(1)", "only<int>: Box works on f64 alone"},
		{"var q = Box<int>{v: 6} / Box<int>{v: 2}", "Box.Div<int>, only<int>: Box works on f64 alone"},
		{"var later = func() int { return only<int>(1) }", "only<int>: Box works on f64 alone"},
		{"var fine = only<f64>(1.0)", ""},
		{"var none Box<int>", ""},
	} {
		errs := checkErrors(t, decls+tt.value+"\n")
		switch {
		case tt.want == "" && len(errs) > 0:
			t.Errorf("%s: refused, %v", tt.value, errs)
		case tt.want != "" && (len(errs) != 1 || !strings.Contains(errs[0], tt.want)):
			t.Errorf("%s: %v, want %q", tt.value, errs, tt.want)
		case tt.want != "" && !strings.Contains(errs[0], ":16:"):
			t.Errorf("%s: reported at %q, want the variable's line", tt.value, errs[0])
		}
	}
}

// TestRefuseMessage checks what refuse is given: one message of text
// the compiler knows, and outside a generic function a refusal where it
// is written.
func TestRefuseMessage(t *testing.T) {
	tests := []struct {
		src  string
		want []string
	}{
		{"package p\nconst why = \"no\"\nfunc f() int { refuse(\"f: \" + why) }", []string{"3:16: f: no"}},
		{"package p\nfunc f(s string) int { refuse(\"bad \" + s) }", []string{"refuse's message is text the compiler knows: string constants and parts' names, c.name, joined with +; s is not"}},
		{"package p\nfunc f(n int) int { refuse(n) }", []string{"cannot use n (int) as string in argument"}},
		{"package p\nfunc f() int { refuse() }", []string{"refuse takes one message"}},
		{"package p\nfunc f<T>() int { return match T { int => 1, _ => refuse(\"f takes an int\") } }", nil}, // no instance reaches it here
	}
	for _, tt := range tests {
		got := checkErrors(t, tt.src)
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
