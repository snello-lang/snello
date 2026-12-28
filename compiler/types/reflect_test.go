// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strings"
	"testing"
)

// reflectDecls are the declarations the reflection tests share: a
// trait for a bound, a struct with defaults, an enum with fields and a
// recursive one.
const reflectDecls = `
trait Sh { func (s ref Self) A() int }
struct P { x int; name string = "p" }
enum En { Dot; Circle(r int); Pair(int, int) }
enum V { Null; Arr([]V) }
func consume<T>(v T) {}
func zero<T>() T? { return None }
`

// TestReflection checks what a reflecting function may write: a match on
// a type parameter, a field's type and a shape's name, with the arms
// reading the parameter as what they matched; a loop over a struct's or
// a variant's fields, its part's name, type and default, and the field
// it reaches; a value and a variant built from their fields; the arm of
// a match written once per variant.
func TestReflection(t *testing.T) {
	tests := []string{
		"func f<T>(v ref T) int { return match T { int => v, i8 | i16 => int(v), string => len(v), E? => 1, []E => len(v), map[K]V => len(v), *E => 2, P => v.x, _ => 0 } }",
		"func f<T>(v ref T) int { return match T { []E => match E { int => 1, _ => 2 }, _ => 0 } }",
		"func f<T>() T? { return match T { int => Some(1), _ => None } }", // the expected type read as the arm reads it
		"func f<T>(v ref T) int { n := 0; match T { struct => { for f := range fields(T) { n += len(f.name); g(ref v.[f]) } }, _ => {} }; return n }\nfunc g<U>(u ref U) {}",
		"func f<T>() T? { return match T { struct => Some(T{ for f := range fields(T) { [f]: zero<f.type>() ?? return None } }), _ => None } }",
		"func f<T>() T? { return match T { struct => Some(T{ for f := range fields(T) { [f]: match f.type { E? => None, _ => f.default ?? return None } } }), _ => None } }",
		"func f<T>(v ref T) int { return match T { enum => match v { for c := range variants(T) => { n := len(c.name); for f := range fields(c) { g(ref v.[f]) }; n } }, _ => 0 } }\nfunc g<U>(u ref U) {}",
		"func f<T>(name ref string) T? { match T { enum => { for c := range variants(T) { if name == c.name { return Some(c(for f := range fields(c) { zero<f.type>() ?? return None })) } } }, _ => {} }; return None }",
		"func f<T>(v ref T) { match T { []E => g(v), _ => {} } }\nfunc g<U>(u ref []U) {}",
		"trait Show { func (s ref Self) Show() string }\nfunc f<T>(v ref T) string { return match T { Show => match T { struct => \"s\" + v.Show(), _ => v.Show() }, _ => \"?\" } }", // a match inside an arm naming a trait is on T bounded by it
		"type Note string impl Attribute\ntrait Show { func (s ref Self) Show() string }\nfunc f<T>(v ref T) int { return match T { Show => match T { struct => { var n int; for f := range fields(T) { n += match f.type { int => v.[f], _ => 0 } }; _ = attr(T, Note); n }, _ => 0 }, _ => 0 } }\nfunc g<T>() T? { return match T { Show => match T { struct => Some(T{ for f := range fields(T) { [f]: match f.type { int => 7, _ => return None } } }), _ => None }, _ => None } }", // a kind's arm inside a trait arm reaches the parts: read, attributes, built
		"trait Show { func (s ref Self) Show() string }\ntrait Loud { func Loud() string }\nfunc f<T>(v ref T) int { return match T { Show => match T { Loud => match T { struct => { var n int; for f := range fields(T) { n += match f.type { int => v.[f], _ => 0 } }; n }, _ => 0 }, _ => 0 }, _ => 0 } }",                                                                                                                                                                          // two trait arms deep
		"trait Show { func (s ref Self) Show() string }\nfunc f<T>(v ref T) int { return match T { struct => match T { Show => { var n int; for f := range fields(T) { n += match f.type { int => v.[f], _ => 0 } }; n }, _ => 0 }, _ => 0 } }",                                                                                                                                                                                                                                         // a trait arm inside a kind's keeps the kind
		"trait Kinds<T> { func (s ref Self) Get() T; func (s ref Self) Kind() string { return match T { int => \"int\", []E => \"slice\", _ => \"other\" } } }\nstruct W impl Kinds<int> { n int }\nfunc (w ref W) Get() int { return w.n }\nfunc g(w ref W) string { return w.Kind() }",                                                                                                                                                                                                // a generic trait's parameter, in a default body
		"func f<T>(v ref T) int { n := 0; match T { struct => { for f := range fields(T) { match f.type { int => { if v.[f] > 0 { n += v.[f] } }, _ => {} } } }, _ => {} }; return n }",
		// An array's arm: N an int, the elements read and written through the borrow lent, nested arrays, and an arm naming one array type before it.
		"func f<T>(v ref T) int { return match T { [4]u8 => 4, [N]E => N + len(v), _ => 0 } }",
		"func f<T>(v mut T) { match T { [N]E => { for i := 0; i < N; i++ { g(mut v[i]) } }, _ => {} } }\nfunc g<U>(u mut U) {}",
		"func f<T>() int { return match T { [N][M]E => N * M, _ => 0 } }",
		"func f<T>(v ref T) int { return match T { [N]E => len(v[1:N]) + len(v[0:2]) + len(v[1:]), _ => 0 } }",                                                                // constant bounds on a shape's array are the instance's, checked as the program runs
		"func f<T>(v ref T) int { return match T { [N]E => { total := 0; for _, e := range v { total += h(e) }; total * N }, _ => 0 } }\nfunc h<U>(u ref U) int { return 1 }", // the field reads as the arm's type
	}
	for _, src := range tests {
		if got := checkErrors(t, "package p\n"+reflectDecls+src); len(got) != 0 {
			t.Errorf("%s:\n  got %q, want no errors", src, got)
		}
	}
}

// TestReflectionErrors checks the mistakes a reflecting function can
// make, each with its message.
func TestReflectionErrors(t *testing.T) {
	tests := []struct {
		src  string
		want string
	}{
		{"func f<T: Sh>(v ref T) { match T { int => {}, _ => {} } }", "T is never int: int does not implement Sh"},
		{"func f<T>() { match T { []E => match E { E? => {}, _ => {} }, _ => {} } }", "no type is E?: it holds E, the type the match is on"},
		{"func f<T>() string { return match T { int => \"i\", Shw => \"s\", _ => \"?\" } }", "Shw names no type or trait: an arm for any type is _"}, // a misspelled name would take every type
		{"func f<T>() string { return match T { int | Shw => \"i\", _ => \"?\" } }", "Shw names no type or trait"},
		{"func f<T>(v ref T) { T := 1; match T { int => {}, _ => {} } }", "T is a value here, which hides the type parameter"},
		{"trait Conv<U> { func (s ref Self) To() U }\nfunc f<T>(v ref T) int { return match T { Conv<int> => v.To(), _ => 0 } }", "an arm names a trait, not an instance of a generic one: Conv<int> names its type arguments"},
		{"func f<T>(v ref T) { match T { int => match T { int => {}, _ => {} }, _ => {} } }", "T is known here to be int: a match on it would take one arm"},
		{"func f<T>(g int) { match g.type { int => {}, _ => {} } }", "g.type is no field's type"},
		{"func f<T>() { x := fields(T) }", "fields gives a type's parts to a loop"},
		{"func f<T>() { for f := range fields(T) {} }", "fields takes a type parameter that an arm struct of a match on it matched"},
		{"func f<T>() { match T { enum => { for f := range fields(T) {} }, _ => {} } }", "fields takes a type parameter that an arm struct of a match on it matched"},
		{"func f<T>() { match T { struct => { for i, f := range fields(T) {} }, _ => {} } }", "a loop over a type's parts names one part"},
		{"func f<T>() { match T { struct => { for f := range fields(T) { print(f) } }, _ => {} } }", "f is a field of a type, known to the compiler alone"},
		{"func f<T>() { match T { struct => { for f := range fields(T) { x := f.size } }, _ => {} } }", "f is a field of a type, which gives f.name, f.type and f.default, not size"},
		{"func f<T>() { match T { struct => { for f := range fields(T) { x := f.type } }, _ => {} } }", "f.type is a type, written where a type is"},
		{"func f<T>(n int) { match T { struct => { for f := range fields(T) { g(ref n.[f]) } }, _ => {} } }\nfunc g<U>(u ref U) {}", "v.[f] reaches a field of a value of the type whose fields f is one of, T, not of int"},
		{"func f<T>(v T) { match T { struct => { for f := range fields(T) { consume(v.[f]) } }, _ => {} } }", "cannot move v.[f] out of v: a field a loop over a type's parts reaches is lent"},
		{"func f<T>(v mut T) { match T { struct => { for f := range fields(T) { consume(take(mut v.[f])) } }, _ => {} } }", "cannot take v.[f]: f.type has no zero value to leave behind; replace(mut v.[f], value) leaves value in its place"},
		{"func f<T>() { match T { struct => { for f := range fields(T) { break } }, _ => {} } }", "break cannot leave a loop over a type's parts"},
		{"func f<T>() { match T { struct => { for f := range fields(T) { defer print(1) } }, _ => {} } }", "defer cannot be inside a loop over a type's parts"},
		{"func f<T>() T? { return match T { struct => Some(T{}), _ => None } }", "a value of T is built from its fields, T{ for f := range fields(T) { [f]: value } }"},
		{"func f<T>() T? { match T { enum => { for c := range variants(T) { return Some(c()) } }, _ => {} }; return None }", "the variant c is built from its fields"},
		{"func f<T>() T? { return match T { struct => Some(T{x: 1}), _ => None } }", "a value of T is built from its fields, T{ for f := range fields(T) { [f]: value } }"},
		{"func f<T>() T? { return match T { struct => Some(T{ for f := range fields(T) { zero<f.type>() ?? return None } }), _ => None } }", "a value of T is built from its fields"},
		{"func f<T>(v ref T) { match T { enum => match v { for c := range variants(T) => {}, _ => {} }, _ => {} } }", "a match written once for each variant has that arm alone"},
		{"func f<T>() T? { match T { enum => { for c := range variants(T) { return Some(c(1)) } }, _ => {} }; return None }", "the variant c is built from its fields"},
		{"func f<T>(v ref T, w ref T) { match T { enum => match v { for c := range variants(T) => { for f := range fields(c) { g(ref w.[f]) } } }, _ => {} } }\nfunc g<U>(u ref U) {}", "v.[f] reaches a field of the variant c in the arm of a match written for it, of the value the match is on"},
		// The arm reads the variant v holds, so nothing changes v while it runs.
		{"func f<T>(v ref T, w ref T) { match T { enum => match v { for c := range variants(T) => { v = w } }, _ => {} } }", "cannot assign to v: the arm written for each variant holds it"},
		{"func f<T>(v mut T, w T) { match T { enum => match v { for c := range variants(T) => { *v = w } }, _ => {} } }", "v is borrowed by the arm written for each variant"},
		{"func f<T>(v T) { match T { enum => match v { for c := range variants(T) => { change(mut v) } }, _ => {} } }\nfunc change<U>(u mut U) {}", "cannot borrow v as mut: v is borrowed as ref by the arm written for each variant"},
		{"func f<T>(v T) { match T { enum => match v { for c := range variants(T) => { consume(v) } }, _ => {} } }", "is borrowed by the arm written for each variant"},
		// N is a value each instance gives: no array's length, no constant, no place.
		{"func f<T>() { match T { [N]E => { var b [N]E; _ = b }, _ => {} } }", "no zero value"}, // [N]byte is an array of the instance's length; [N]E has no zero value, E being a parameter
		{"func f<T>() { match T { [N]E => { const k = N }, _ => {} } }", "N is a length each instance gives, not a constant"},
		{"func f<T>() { match T { [N]E => { N = 3 }, _ => {} } }", "cannot assign to N"},
		{"func f<T>() { match T { [N]E => { m := mut N; _ = m }, _ => {} } }", "mut needs a place"},
		{"func f<T>() int { match T { [N]E => {}, _ => {} }; return N }", "undefined: N"},
		{"func f<T>() T? { return match T { [N]E => Some(T{}), _ => None } }", "[N]E has no zero value: E has none"}, // a shape's array has its element's zero value, and E has none
		// N lives in the frame of the instance, so no borrow of it leaves: returned, kept in a struct, stored through a mut, captured.
		{"func f<T>() ref int { match T { [N]E => { return ref N }, _ => {} }; return ref limit }\nconst limit int = 1", "cannot return a borrow of a temporary: N is dropped when the statement ends"},
		{"struct Box { r ref int }\nfunc f<T>() Box { match T { [N]E => { return Box{r: ref N} }, _ => {} }; return Box{r: ref limit} }\nconst limit int = 1", "cannot return a borrow of a temporary: N"},
		{"struct Box { r ref int }\nfunc f<T>(b mut Box) { match T { [N]E => { b.r = ref N }, _ => {} } }", "cannot keep a borrow of a temporary: N"},
		{"func f<T>() func() int { match T { [N]E => { r := ref N; return func() int { return *r } }, _ => {} }; return func() int { return 0 } }", "cannot keep a borrow of a temporary: N"},
	}
	for _, tt := range tests {
		got := checkErrors(t, "package p\n"+reflectDecls+tt.src)
		if len(got) == 0 || !strings.Contains(strings.Join(got, "\n"), tt.want) {
			t.Errorf("%s:\n  got %q\n  want an error containing %q", tt.src, got, tt.want)
		}
	}

	// One fault, one error: an arm whose type is reported reads T as
	// invalid, and its body says nothing more of it.
	for _, src := range []string{
		"func f<T>(v ref T) int { return match T { Nope<int> => v.Size() + T.Make(), _ => 0 } }",
		"func f<T>(v ref T) int { return match T { Shw => v.Size() + T.Make(), _ => 0 } }",
	} {
		if got := checkErrors(t, "package p\n"+reflectDecls+src); len(got) != 1 {
			t.Errorf("%s:\n  got %d errors %q, want 1", src, len(got), got)
		}
	}
}

// TestChooseArm checks which arm a type takes: its own and no other, a
// shape's with its names bound, a kind's, the first that fits.
func TestChooseArm(t *testing.T) {
	e := NewTypeParam(NewTypeName(0, "E", nil), 0)
	celsius := NewNamed(NewTypeName(0, "Celsius", nil), Typ[Float64], nil)
	arms := []TypeArm{{Type: Typ[Int]}, {Type: Typ[Float64]}, {Type: NewSlice(e), Binds: []*TypeParam{e}}, {Kind: "struct"}, {}}
	for _, tt := range []struct {
		t     Type
		arm   int
		bound Type
	}{
		{Typ[Int], 0, nil},
		{celsius, 4, nil}, // a type declared over f64 takes no f64 arm
		{NewSlice(Typ[String]), 2, Typ[String]},
		{NewNamed(NewTypeName(0, "S", nil), NewStruct(nil), nil), 3, nil},
		{Typ[Bool], 4, nil},
	} {
		i, binds := ChooseArm(arms, tt.t)
		if i != tt.arm || tt.bound != nil && !Identical(binds[e], tt.bound) {
			t.Errorf("%s: arm %d with E = %v, want arm %d with %v", tt.t, i, binds[e], tt.arm, tt.bound)
		}
	}

	// An array's shape binds its element and its length, the length of
	// the array it matched; a length met twice must be one length.
	n := NewTypeParam(NewTypeName(0, "N", nil), 1)
	shape := []TypeArm{{Type: NewShapeArray(e, n), Binds: []*TypeParam{n, e}}}
	matched := NewArray(Typ[String], 4)
	if i, binds := ChooseArm(shape, matched); i != 0 || !Identical(binds[e], Typ[String]) || !Identical(binds[n], NewLength(4)) {
		t.Errorf("[4]string took arm %d with E = %v, N = %v, want the shape with string and 4", i, binds[e], binds[n])
	}

	if got := Subst(NewShapeArray(e, n), map[*TypeParam]Type{e: Typ[Int], n: NewLength(4)}); !Identical(got, NewArray(Typ[Int], 4)) {
		t.Errorf("[N]E with E = int and N given 4 is %v, want [4]int", got)
	}

	square := []TypeArm{{Type: NewShapeArray(NewShapeArray(e, n), n), Binds: []*TypeParam{n, e}}}
	if i, _ := ChooseArm(square, NewArray(NewArray(Typ[Int], 3), 2)); i != -1 {
		t.Errorf("[2][3]int took the shape [N][N]E, arm %d, want none", i)
	}

	if i, _ := ChooseArm(square, NewArray(NewArray(Typ[Int], 2), 2)); i != 0 {
		t.Errorf("[2][2]int took arm %d, want the shape [N][N]E", i)
	}

	if i, _ := ChooseArm(arms[:3], Typ[Bool]); i != -1 {
		t.Errorf("bool took arm %d of arms with no wildcard, want none", i)
	}

	// A trait arm takes a type that implements the trait, binding the
	// arm's parameter to it, ahead of the kind arm after it.
	shown := NewTrait(NewTypeName(0, "Shown", nil))
	sp := NewTypeParam(NewTypeName(0, "T", nil), 0)
	impl := NewNamed(NewTypeName(0, "Impl", nil), NewStruct(nil), nil)
	impl.impls = []*Trait{shown}
	traitArms := []TypeArm{{Type: shown, Binds: []*TypeParam{sp}}, {Kind: "struct"}}
	if i, binds := ChooseArm(traitArms, impl); i != 0 || binds[sp] != Type(impl) {
		t.Errorf("Impl took arm %d with T = %v, want the trait arm with T = Impl", i, binds[sp])
	}

	if i, _ := ChooseArm(traitArms, NewNamed(NewTypeName(0, "Other", nil), NewStruct(nil), nil)); i != 1 {
		t.Errorf("a struct not implementing the trait took arm %d, want the struct arm", i)
	}
}
