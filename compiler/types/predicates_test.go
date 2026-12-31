// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/token"
)

// TestHasZero checks which types have a zero value, one type at a
// time, through the one place that asks for it alone: a declaration
// with no value. A type without one is refused with its name.
// TestIsWord covers the word forms, the types one atomic instruction
// reads and writes whole: the integers and bool, an enum whose variants
// carry no fields, a type declared over one without a Drop; and what is
// not one: a float, a string, an enum with a field, a struct, an enum
// with a Drop, a NoCopy type, and a type parameter unless bounded by Word.
func TestIsWord(t *testing.T) {
	state := NewNamed(NewTypeName(token.NoPos, "State", nil), nil, nil)
	state.SetUnderlying(NewEnum([]*Variant{
		NewVariant(token.NoPos, "Idle", state, 0, nil),
		NewVariant(token.NoPos, "Busy", state, 1, nil),
	}))
	carrying := NewNamed(NewTypeName(token.NoPos, "Carrying", nil), nil, nil)
	carrying.SetUnderlying(NewEnum([]*Variant{
		NewVariant(token.NoPos, "None", carrying, 0, nil),
		NewVariant(token.NoPos, "Some", carrying, 1, []*Var{NewField(token.NoPos, "", Typ[Int])}),
	}))
	level := NewNamed(NewTypeName(token.NoPos, "Level", nil), nil, nil)
	level.SetUnderlying(Typ[Uint8])
	degrees := NewNamed(NewTypeName(token.NoPos, "Degrees", nil), nil, nil)
	degrees.SetUnderlying(Typ[Float64])
	point := NewNamed(NewTypeName(token.NoPos, "Point", nil), nil, nil)
	point.SetUnderlying(NewStruct([]*Var{NewField(token.NoPos, "x", Typ[Int32]), NewField(token.NoPos, "y", Typ[Int32])}))
	closing := NewNamed(NewTypeName(token.NoPos, "Closing", nil), nil, nil)
	closing.SetUnderlying(NewEnum([]*Variant{NewVariant(token.NoPos, "Open", closing, 0, nil)}))
	closing.impls = []*Trait{DropTrait}
	single := NewNamed(NewTypeName(token.NoPos, "Single", nil), nil, nil)
	single.SetUnderlying(Typ[Int])
	single.impls = []*Trait{NoCopyTrait}
	bounded := NewTypeParam(NewTypeName(token.NoPos, "W", nil), 0)
	bounded.bounds = []*Trait{WordTrait}
	free := NewTypeParam(NewTypeName(token.NoPos, "T", nil), 0)

	tests := []struct {
		typ  Type
		word bool
	}{
		{Typ[Int], true}, {Typ[Uint], true}, {Typ[Int8], true}, {Typ[Uint64], true}, {Typ[Bool], true},
		{state, true}, {level, true}, {bounded, true},
		{Typ[Float64], false}, {Typ[String], false}, {carrying, false}, {degrees, false}, {point, false},
		{closing, false}, {single, false}, {free, false}, {NewSlice(Typ[Int]), false}, {NewOption(Typ[Int]), false},
	}
	for _, tt := range tests {
		if got := isWord(tt.typ); got != tt.word {
			t.Errorf("isWord(%s) = %v, want %v", tt.typ, got, tt.word)
		}
	}
}

func TestHasZero(t *testing.T) {
	const decls = `
struct Plain { n int; s string }
struct Owner impl Drop { n int }
func (o mut Owner) Drop() {}
struct Holds { o Owner }
struct Points { p *int }
enum FirstPlain { A(n int); B(p *int) }
enum FirstPointer { C(p *int); D(n int) }
trait Shape { func (s ref Self) Area() f64 }
struct Cell<T> impl Drop { v T }
func (c mut Cell<T>) Drop() {}
enum Handle impl Drop { Live(fd int); Shut }
func (h mut Handle) Drop() {}
struct Def { n int = 1; s string }
struct HoldsDef { d Def }
struct Proof impl Opaque {}
`
	tests := []struct {
		typ  string
		zero bool
	}{
		{"int", true}, {"bool", true}, {"string", true}, {"f64", true},
		{"*int?", true}, {"Owner?", true}, // an option is None, whatever it holds
		{"[]*int", true}, {"map[string]Owner", true}, // empty, whatever the element
		{"Plain", true}, {"(int, string)", true}, {"[3]int", true},
		{"FirstPlain", true}, {"Result<int, string>", true},
		{"*int", false}, {"chan int", false}, {"func()", false}, {"Shape", false},
		{"Owner", false},                                                                // implements Drop
		{"Holds", false}, {"Points", false}, {"(int, *int)", false}, {"[2]*int", false}, // a part has none
		{"FirstPointer", false}, {"Result<int, Owner>", false},
		{"Cell<int>", false}, {"Handle", false}, // a generic instance and an enum that implement Drop
		{"Def", false}, {"HoldsDef", false}, {"[1]Def", false}, // a default declared, in the type or a part
		{"Proof", false}, {"[1]Proof", false}, {"Proof?", true}, // only its package makes one
		{"Def?", true}, {"[]Def", true}, {"map[int]Def", true},
	}
	for _, tt := range tests {
		got := checkErrors(t, prelude+decls+"func f() { var x "+tt.typ+"; print(x) }")
		refused := len(got) == 1 && strings.Contains(got[0], "cannot declare x without a value")
		if len(got) > 1 || refused == tt.zero || (len(got) == 1 && !refused) {
			t.Errorf("var x %s: got %q, want a zero value: %v", tt.typ, got, tt.zero)
		}
	}
}

// TestHasOwnZero checks the zero value a type would have but for the
// defaults its fields declare, in it or in a part: a struct with a
// default has one when its fields have, and no other type gains one.
func TestHasOwnZero(t *testing.T) {
	src := `package p
struct Def { n int = 1; s string }
struct HoldsDef { d Def; m int }
struct PtrDef { n int = 1; p *int }
struct DropDef impl Drop { n int = 1 }
func (d mut DropDef) Drop() {}
`
	f, file, err := parser.ParseFile("test.snello", []byte(src))
	if err != nil {
		t.Fatal(err)
	}

	pkg, err := libraryConfig().Check("", file, f, nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name      string
		zero, own bool
	}{
		{"Def", false, true},
		{"HoldsDef", false, true},
		{"PtrDef", false, false}, // a pointer has none, default or not
		{"DropDef", false, false},
	} {
		typ := pkg.Scope().Lookup(tt.name).Type()
		if hasZero(typ) != tt.zero || hasOwnZero(typ) != tt.own {
			t.Errorf("%s: hasZero %v, hasOwnZero %v; want %v, %v", tt.name, hasZero(typ), hasOwnZero(typ), tt.zero, tt.own)
		}
	}
}

// TestDropReads checks which types may run a Drop that reads what the
// value borrows when a value of them is dropped: one that implements
// Drop, or holds a part by value that does.
func TestDropReads(t *testing.T) {
	const src = `package p
struct Plain { n int; s string }
struct Owner impl Drop { n int }
func (o mut Owner) Drop() {}
struct Holds { o Owner; n int }
struct Pointed { o *Owner }
enum Either { A(o Owner); B(n int) }
struct Peek impl Drop { src ref string }
func (p mut Peek) Drop() {}
struct Lexer { src ref string }
`
	f, file, err := parser.ParseFile("t.snello", []byte(src))
	if err != nil {
		t.Fatal(err)
	}

	pkg, err := libraryConfig().Check("", file, f, nil)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		want bool
	}{
		{"Plain", false}, {"Lexer", false}, // nothing in it has a Drop
		{"Owner", true}, {"Peek", true}, // it implements Drop
		{"Holds", true}, {"Either", true}, // a part held by value does
		{"Pointed", false}, // what a pointer holds cannot hold a borrow, so its Drop reads none
	}
	for _, tt := range tests {
		typ := pkg.Scope().Lookup(tt.name).Type()
		if got := dropReads(typ); got != tt.want {
			t.Errorf("dropReads(%s) = %v, want %v", tt.name, got, tt.want)
		}
	}

	for _, typ := range []Type{&Option{elem: pkg.Scope().Lookup("Owner").Type()}, &Tuple{elems: []Type{Typ[Int], pkg.Scope().Lookup("Peek").Type()}}, &Slice{elem: pkg.Scope().Lookup("Peek").Type()}} {
		if !dropReads(typ) {
			t.Errorf("dropReads(%s) = false, want true: a part held by value, or an element of a slice, runs one", typ)
		}
	}
}

// TestWrites tells the method a type writes of a standard trait from one
// that only shares its name: Eq, Cmp, Hash and Clone count with the
// trait's signature, listed or not, any other method by its name, and a
// derived one never.
func TestWrites(t *testing.T) {
	f, file, err := parser.ParseFile("p.snello", []byte(`package p

type Own int

func (a ref Own) Eq(b ref Own) bool { return true }

func (a ref Own) Cmp(b ref Own) Ordering { return Equal }

func (a ref Own) Hash() u64 { return 0 }

func (a ref Own) Clone() Own { return *a }

func (a ref Own) Text() string { return "own".Clone() }

type Other int

func (a Other) Eq(n int) bool { return true }

func (a ref Other) Cmp(b ref Other) int { return 0 }

func (a ref Other) Hash() string { return "other".Clone() }

func (a ref Other) Clone(n int) Other { return *a }

struct Derived impl Eq, Clone { n int }

struct Box<T: Clone> impl Clone { value T }

func (b ref Box<T>) Clone() Box<T> { return Box<T>{value: b.value.Clone()} }

func boxed(b Box<string>) {}
`))
	if err != nil {
		t.Fatal(err)
	}

	pkg, err := libraryConfig().Check("", file, f, nil)
	if err != nil {
		t.Fatal(err)
	}

	names := []string{"Eq", "Cmp", "Hash", "Clone", "Text"}
	for typ, want := range map[string][]string{"Own": names, "Other": nil, "Derived": nil, "Box": {"Clone"}} {
		n := pkg.Scope().Lookup(typ).Type().(*Named)
		for _, name := range names {
			if got := n.Writes(name); got != slices.Contains(want, name) {
				t.Errorf("%s writes %s: %v, want %v", typ, name, got, !got)
			}
		}
	}

	instance := pkg.Scope().Lookup("boxed").(*Func).typ.(*Signature).params[0].typ.(*Named)
	if !instance.Writes("Clone") {
		t.Errorf("%s does not write the Clone of its declaration", instance)
	}
}
