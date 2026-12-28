// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/parser"
)

// opaqueLibrary is a package with an Opaque struct that holds nothing,
// one with a field, a generic one, one that is Opaque by a trait that
// refines it, one whose first function takes the values it adds, and one
// that every function takes.
const opaqueLibrary = `package lib

struct Proof impl Copy, Opaque {}

func Proof.Ask() Proof? { return Some(Proof{}) }

struct Email impl Clone, Opaque { address string }

func NewEmail(address string) Email? { return Some(Email{address: address}) }

func (e ref Email) Address() ref string { return ref e.address }

struct Pieces<T> impl Opaque { all []T }

func NewPieces<T>(first T) Pieces<T> { return Pieces<T>{all: []T{first}} }

trait Token: Opaque {}

struct Pass impl Token {}

func NewPass() Pass { return Pass{} }

struct Sum impl Opaque { n int }

func Add(a ref Sum, b ref Sum) Sum { return Sum{n: a.n + b.n} }

func NewSum(n int) Sum { return Sum{n: n} }

struct Chain impl Opaque { n int }

func Longer(c Chain) Chain { return Chain{n: c.n + 1} }

struct Look { address string }

func See(e ref Email) int { l := Look(ref e); return len(l.address) }

func own<T>() int { return match T { struct => { n := 0; for f := range fields(T) { n += 1 }; n }, _ => 0 } }

func Own() int { return own<Email>() }
`

// TestOpaqueElsewhere checks what a program may do with another
// package's Opaque struct: hold, copy, pass and keep one it was given,
// and make none.
func TestOpaqueElsewhere(t *testing.T) {
	const helpers = `
func pass(p lib.Proof) lib.Proof { return p }
struct Holder { proof lib.Proof; n int }
type Mine lib.Proof
struct Look { address string }
type Letter lib.Email
func build<T>() T { return match T { struct => T{ for f := range fields(T) { [f]: f.default ?? build<f.type>() } }, _ => build<T>() } }
func count<T>(v ref T) int { return match T { struct => { n := 0; for f := range fields(T) { n += 1 }; n }, _ => 0 } }
`
	tests := []struct{ name, src, want string }{
		{"held, copied and passed", "func f() { if p := lib.Proof.Ask() { q := pass(p); h := Holder{proof: q, n: 1}; print(h.n); _ = p } }", ""},
		{"an option and a slice", "func f() { var p lib.Proof?; all := []lib.Proof{}; print(p.IsNone(), len(all)) }", ""},
		{"a clone", "func f() { if e := lib.NewEmail(\"a\") { d := e.Clone(); print(*d.Address()) } }", ""},
		{"an empty literal", "func f() { p := lib.Proof{}; _ = p }", "cannot build lib.Proof with a literal: it is Opaque, so only package lib makes one; use lib.Proof.Ask"},
		{"a literal with a field", "func f() { e := lib.Email{address: \"a\"}; _ = e }", "cannot build lib.Email with a literal: it is Opaque, so only package lib makes one; use lib.NewEmail"},
		{"a literal in order", "func f() { e := lib.Email{\"a\"}; _ = e }", "cannot build lib.Email with a literal: it is Opaque"},
		{"a generic literal", "func f() { p := lib.Pieces<int>{}; _ = p }", "cannot build lib.Pieces<int> with a literal: it is Opaque"},
		{"Opaque by a trait that refines it", "func f() { p := lib.Pass{}; _ = p }", "cannot build lib.Pass with a literal: it is Opaque"},
		{"a literal in a slice", "func f() { p := []lib.Proof{lib.Proof{}}; _ = p }", "cannot build lib.Proof with a literal: it is Opaque"},
		{"a constant", "const p = lib.Proof{}\nfunc f() { _ = p }", "cannot build lib.Proof with a literal: it is Opaque"},
		{"a package variable", "var p lib.Proof\nfunc f() {}", "cannot declare p without a value: lib.Proof is Opaque, made only by package lib, and has no zero value"},
		{"a variable", "func f() { var p lib.Proof; _ = p }", "cannot declare p without a value: lib.Proof is Opaque, made only by package lib, and has no zero value; give it one from lib.Proof.Ask, or declare it lib.Proof?"},
		{"a variable of a type that holds one", "func f() { var h Holder; _ = h }", "cannot declare h without a value: Holder has no zero value"},
		{"a field left out", "func f() { h := Holder{n: 1}; _ = h }", "missing field proof in a Holder literal: lib.Proof is Opaque, made only by package lib, and has no zero value"},
		{"an array left short", "func f() { a := [1]lib.Proof{}; _ = a }", "too few elements for [1]lib.Proof"},
		{"make", "func f() { a := make([]lib.Proof, 1); _ = a }", "make cannot fill a []lib.Proof"},
		{"a missing key", "func f(m map[int]lib.Proof) { p := m[1]; _ = p }", "cannot read m[1]: lib.Proof is Opaque, made only by package lib, and has no zero value"},
		{"take", "func f(h mut Holder) { p := take(mut h.proof); _ = p }", "cannot take h.proof: lib.Proof is Opaque, made only by package lib, and has no zero value"},
		{"a conversion to it", "func f() { p := lib.Proof(Mine{}); _ = p }", "cannot convert Mine to lib.Proof: lib.Proof is Opaque, made only by package lib, and has no zero value"},
		{"a conversion from it", "func f(p lib.Proof) { m := Mine(p); _ = m }", "cannot convert lib.Proof to Mine: lib.Proof is Opaque, made only by package lib, and has no zero value"},
		{"a view of it", "func f(e ref lib.Email) { l := Look(ref e); print(l.address) }", "cannot convert ref lib.Email to Look: lib.Email is Opaque, so only package lib sees one as another type; use what package lib exports for it"},
		{"a view that changes it", "func f(e mut lib.Email) { l := Look(mut e); l.address = \"b\" }", "cannot convert mut lib.Email to Look: lib.Email is Opaque, so only package lib sees one as another type"},
		{"a view as a type declared over it", "func f(e ref lib.Email) { l := Letter(ref e); _ = l }", "cannot convert ref lib.Email to Letter: lib.Email is Opaque"},
		{"a view as it", "func f(l ref Look) { e := lib.Email(ref l); print(*e.Address()) }", "only package lib, which declares Email, may see a value as one"},
		{"its own package's view", "func f(e ref lib.Email) { print(lib.See(e)) }", ""},
		{"a maker before one that takes it", "func f() { s := lib.Sum{}; _ = s }", "use lib.NewSum"},
		{"no maker but one that takes it", "func f() { c := lib.Chain{}; _ = c }", "use lib.Longer"},
		{"built by reflection", "func f() { p := build<lib.Proof>(); _ = p }", "lib.Proof is Opaque, so only package lib builds one or reads its fields; use what package lib exports for it"},
		{"read by reflection", "func f(e ref lib.Email) { print(count(e)) }", "lib.Email is Opaque, so only package lib builds one or reads its fields; use what package lib exports for it"},
		{"its own package's reflection", "func f() { print(lib.Own()) }", ""},
	}
	for _, tt := range tests {
		imp := &sourceImporter{srcs: map[string]string{"lib": opaqueLibrary}, loaded: map[string]*Package{}}
		imp.conf.Importer = imp
		f, file, err := parser.ParseFile("test.snello", []byte("package main\nimport \"lib\"\n"+helpers+tt.src))
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}

		_, err = imp.conf.Check("", file, f, nil)
		got := ""
		if err != nil {
			got = err.Error()
		}

		if tt.want == "" && got != "" || tt.want != "" && (!strings.Contains(got, tt.want) || strings.Contains(got, "\n")) {
			t.Errorf("%s:\n  got  %q\n  want %q alone", tt.name, got, tt.want)
		}
	}
}

// TestOpaqueDeclared checks which types may implement Opaque, and that a
// type's own package writes its literal and leaves none without a value.
func TestOpaqueDeclared(t *testing.T) {
	tests := []struct {
		src  string
		want []string
	}{
		{"struct Proof impl Copy, Opaque {}\nfunc f() Proof { return Proof{} }", nil},
		{"struct Email impl Opaque { address string }\nfunc f() Email { return Email{} }", nil}, // the package chooses what its value holds
		{"struct Port impl Opaque { n int = 80 }\nfunc f() Port { return Port{} }", nil},
		{"struct Proof impl Opaque {}\nfunc f() { var p Proof; _ = p }", []string{"cannot declare p without a value: Proof is Opaque, made only by package p, and has no zero value"}},
		{"struct Email impl Opaque { address string; Domain string }", []string{"Email cannot be Opaque: its field Domain is exported, so any package could change it; give it a name that begins with a lower-case letter, and export a method that reads it"}},
		{"trait Titled { var Title string }\nstruct Book impl Titled, Opaque { pages int }", []string{"Book cannot be Opaque: its field Title is exported"}},
		{"enum Phase impl Opaque { Idle; Busy }", []string{"Phase cannot be Opaque: only a struct can be; hold its value in a struct, in a field that is not exported"}},
		{"type Name string impl Opaque", []string{"Name cannot be Opaque: only a struct can be"}},
		{"struct Email impl Opaque, Reflect { address string }", []string{"Email cannot be Opaque and Reflect: Reflect lets every package build one, and Opaque lets none; keep one of the two"}},
		{"trait Pass: Opaque {}\nstruct Email impl Pass, Opaque { Address string }", []string{"Email cannot be Opaque: its field Address is exported"}},
		{"trait Pass: Opaque {}\nenum Phase impl Pass { Idle; Busy }", []string{"Phase cannot be Opaque: only a struct can be"}},
	}
	for _, tt := range tests {
		got := checkErrors(t, prelude+tt.src)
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
