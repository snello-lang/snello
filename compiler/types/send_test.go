// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"errors"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// TestIsSend covers the type kinds of the table in
// _docs/design/03-ownership-across-tasks.md, over the shared fixtures of
// types_test.go, a declared type with a local field standing for
// rc.Rc, a recursive enum, a trait refining Send and type parameters
// with and without the bound.
func TestIsSend(t *testing.T) {
	// struct Counted { n int; _ local }, a type whose count is not atomic.
	counted := NewNamed(NewTypeName(token.NoPos, "Counted", nil), nil, nil)
	counted.SetUnderlying(NewStruct([]*Var{NewField(token.NoPos, "n", integer), NewField(token.NoPos, "_", Typ[Local])}))

	// struct Holder { c Counted }: not Send through its field.
	holder := NewNamed(NewTypeName(token.NoPos, "Holder", nil), nil, nil)
	holder.SetUnderlying(NewStruct([]*Var{NewField(token.NoPos, "c", counted)}))

	// enum Expr { Lit(f64); Neg(*Expr) } reaches itself through a pointer.
	expr := NewNamed(NewTypeName(token.NoPos, "Expr", nil), nil, nil)
	expr.SetUnderlying(NewEnum([]*Variant{
		NewVariant(token.NoPos, "Lit", expr, 0, []*Var{NewField(token.NoPos, "", f64)}),
		NewVariant(token.NoPos, "Neg", expr, 1, []*Var{NewField(token.NoPos, "", NewPointer(expr))}),
	}))

	// struct Ring { next *Ring?; c Counted }: a cycle, and not Send for another reason.
	ring := NewNamed(NewTypeName(token.NoPos, "Ring", nil), nil, nil)
	ring.SetUnderlying(NewStruct([]*Var{
		NewField(token.NoPos, "next", NewOption(NewPointer(ring))),
		NewField(token.NoPos, "c", counted),
	}))

	// trait Shape {} and trait Job: Send {}
	shape := NewTrait(NewTypeName(token.NoPos, "Shape", nil))
	job := NewTrait(NewTypeName(token.NoPos, "Job", nil))
	job.refines = []*Trait{SendTrait}

	// T, and S: Send
	free := NewTypeParam(NewTypeName(token.NoPos, "T", nil), 0)
	bounded := NewTypeParam(NewTypeName(token.NoPos, "S", nil), 0)
	bounded.setBounds([]*Trait{SendTrait})

	tests := []struct {
		typ  Type
		want bool
		why  string
	}{
		{Typ[Int], true, ""},
		{Typ[Bool], true, ""},
		{Typ[String], true, ""},
		{Typ[Local], false, "it stays in its task"},
		{nodeID, true, ""},
		{point, true, ""},
		{node, true, ""}, // a string and an owned pointer
		{tok, true, ""},
		{state, true, ""},
		{expr, true, ""},
		{counted, false, "Counted stays in its task"},
		{holder, false, "Counted stays in its task"}, // the field's type, not the holder
		{ring, false, "Counted stays in its task"},
		{NewPointer(node), true, ""},
		{NewPointer(counted), false, "Counted stays in its task"},
		{NewRef(node, false), false, "ref Node is a borrow"},
		{NewRef(node, true), false, "mut Node is a borrow"},
		{NewOption(NewRef(integer, false)), false, "ref int is a borrow"},
		{NewSlice(str), true, ""},
		{NewSlice(counted), false, "Counted stays in its task"},
		{NewArray(integer, 3), true, ""},
		{NewMap(str, counted), false, "Counted stays in its task"},
		{NewMap(counted, str), false, "Counted stays in its task"},
		{NewChan(SendRecv, counted), true, ""}, // the handle crosses; the element type is refused where the channel is made
		{NewTuple(integer, str), true, ""},
		{NewTuple(integer, NewRef(str, false)), false, "ref string is a borrow"},
		{NewResult(integer, Typ[String]), true, ""},
		{NewResult(counted, Typ[String]), false, "Counted stays in its task"},
		{Unit, true, ""},
		{NewSignature(nil, nil, nil), true, ""},
		{shape, false, "Shape does not refine Send"},
		{job, true, ""},
		{free, false, "T is not bounded by Send"},
		{bounded, true, ""},
	}
	for _, tt := range tests {
		if got := IsSend(tt.typ); got != tt.want {
			t.Errorf("IsSend(%s) = %v, want %v", tt.typ, got, tt.want)
		}

		if got := NotSend(tt.typ); got != tt.why {
			t.Errorf("NotSend(%s) = %q, want %q", tt.typ, got, tt.why)
		}
	}
}

// TestShardedBounds checks what a sync.Sharded holds: pieces that are
// Send, changed only through what they hold, an atomic or a lock, so a
// piece of a plain value can only be read.
func TestShardedBounds(t *testing.T) {
	const prelude = "package main\nimport (\n\t\"rc\"\n\t\"sync\"\n)\n" +
		"struct Stats { hits sync.Counter; bytes sync.Counter }\n" +
		"func newStats() Stats { return Stats{hits: sync.NewCounter(0), bytes: sync.NewCounter(0)} }\n"
	tests := []struct {
		src  string
		want []string
	}{
		{"func f() { s := sync.NewSharded(func() sync.Counter { return sync.NewCounter(0) }); s.Shard().Add(1) }", nil},
		{"func f() { s := sync.NewSharded(newStats); s.Shard().bytes.Add(512); for p := range ref s { print(p.hits.Load()) } }", nil},
		{"func f() { s := sync.NewSharded(func() sync.Mutex<[]int> { return sync.NewMutex([]int{}) }); g := s.Shard().Lock(); g.Get().Push(1) }", nil},
		{"func f() { s := sync.NewSharded(func() int { return 0 }); *s.Shard() += 1 }", []string{"cannot assign to *s.Shard() through a ref borrow"}},
		{"func f() { s := sync.NewSharded(func() int { return 0 }); for p := range ref s { *p = 1 } }", []string{"cannot assign to *p through a ref borrow"}},
		{"func f() { s := sync.NewSharded(func() rc.Rc<int> { return rc.New(0) }); print(s.Shard()) }", []string{"rc.Rc<int> does not implement Send"}},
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

// TestSendInPrograms checks what a program may write: Send as a bound
// and a refinement, never in an impl list; local only in the library;
// and rc's handles not Send, named by their package.
func TestSendInPrograms(t *testing.T) {
	tests := []struct {
		src  string
		want []string
	}{
		{"trait Job: Send { func (j ref Self) Run() }", nil},
		{"func Go<T: Send>(v T) {}", nil},
		{"struct Task impl Send { n int }", []string{"Send is not listed: a type is Send when every field is"}},
		{"struct Task impl Word { n int }", []string{"Word is not listed: a type is Word when one instruction reads and writes it whole"}},
		{"func Load<T: Word>(v T) T { return v }", nil},
		{"func Kind<T>(v T) int { return match T { Word => 1, _ => 0 } }", nil},
		{"func Load<T: Word>(v T) T { return v }\nfunc f() f64 { return Load(1.5) }", []string{"f64 does not implement Word"}},
		{"type Odd int impl Eq\nfunc (o ref Odd) Eq(p ref Odd) bool { return true }\nfunc Load<T: Word>(v T) T { return v }\nfunc f() Odd { return Load(Odd(1)) }", []string{"Odd does not implement Word"}},
		{"type Level u8\nfunc Load<T: Word>(v T) T { return v }\nfunc f() Level { return Load(Level(1)) }", nil},
		{"struct Task { pin local }", []string{"local is a field of the standard library's types that stay in their task; a program does not write it"}},
		{"func f(v local) {}", []string{"local is a field of the standard library's types that stay in their task; a program does not write it"}},
	}
	for _, tt := range tests {
		got := checkErrors(t, "package main\n"+tt.src)
		if len(got) != len(tt.want) {
			t.Errorf("%q: got %d errors %q, want %q", tt.src, len(got), got, tt.want)
			continue
		}

		for i := range got {
			if !strings.Contains(got[i], tt.want[i]) {
				t.Errorf("%q: error %q does not contain %q", tt.src, got[i], tt.want[i])
			}
		}
	}

	// rc.Rc<int> and rc.Weak<int>, as the program's check sees them.
	f, file, err := parser.ParseFile("test.snello", []byte("package main\nimport \"rc\"\nstruct Box<T> { v T }\nstruct Both { r rc.Rc<int>; w rc.Weak<int>; xs []rc.Rc<string>; b Box<rc.Rc<int>>; ok Box<int> }\nfunc main() {}"))
	if err != nil {
		t.Fatal(err)
	}

	pkg, err := libraryConfig().Check("", file, f, nil)
	if err != nil {
		t.Fatal(err)
	}

	both := pkg.Scope().Lookup("Both").Type().(*Named)
	want := map[string]string{ // the handle the program sees, never rc's cell
		"r":  "rc.Rc<int> stays in its task",
		"w":  "rc.Weak<int> stays in its task",
		"xs": "rc.Rc<string> stays in its task",
		"b":  "rc.Rc<int> stays in its task",
		"ok": "",
	}
	st := both.Underlying().(*Struct)
	for i := 0; i < st.NumFields(); i++ {
		f := st.Field(i)
		if why := NotSend(f.typ); why != want[f.name] {
			t.Errorf("NotSend(%s) = %q, want %q", f.typ, why, want[f.name])
		}

		if IsSend(f.typ) != (want[f.name] == "") {
			t.Errorf("IsSend(%s) = %v", f.typ, IsSend(f.typ))
		}
	}

	if IsSend(both) {
		t.Error("Both is Send")
	}
}

// TestHeld asks a library type with a Drop to stay in its task when a
// value of a type parameter of it must, unless the parameter is a length
// or is bounded by Send, and asks nothing of a type without a Drop or of
// a program's own. That a field names the parameter is not enough: a
// type that holds none of its values, a function and the type itself say
// nothing. A type that leaves out two is refused once, the error shows
// the Drop, and a declaration with another mistake is told of that alone.
func TestHeld(t *testing.T) {
	message := func(params, fields string) string {
		return "D has a Drop, and no field says that it holds " + params + ": it could go to another task when " + params + " may not; add " + fields + " beside the int that holds the address"
	}

	onlyT := message("T", "a field of type [0]*T")
	onlyK := message("K", "a field of type [0]*K")
	onlyV := message("V", "a field of type [0]*V")
	both := message("K or V", "a field of type [0]*K and a field of type [0]*V")
	for _, test := range []struct {
		decl string
		drop string // the Drop's receiver, or "" for a type without one
		want string // the message, or "" for a type that is accepted
	}{
		{"struct D<T> impl Drop { buf int }", "D<T>", onlyT},
		{"struct D<T> impl Drop { elemType [0]*T; buf int }", "D<T>", ""},
		{"struct D<K: Ord, V> impl Drop { root int }", "D<K, V>", both},
		{"struct D<K: Ord, V> impl Drop { keyType [0]*K; root int }", "D<K, V>", onlyV},
		{"struct D<K: Ord, V> impl Drop { valType [0]*V; root int }", "D<K, V>", onlyK},
		{"struct cell<T> { value T }\nstruct D<T> impl Drop { cellType [0]*cell<T>; cell int }", "D<T>", ""},
		{"trait Closer: Drop {}\nstruct D<T> impl Closer { buf int }", "D<T>", onlyT},
		{"enum D<T> impl Drop { Empty; Full(int) }", "D<T>", onlyT},
		{"enum D<T> impl Drop { Empty; Full(T) }", "D<T>", ""},
		{"enum D<K, V> impl Drop { Empty; Full(k K, buf int) }", "D<K, V>", onlyV},
		{"enum D<K, V> impl Drop { Empty; Full(k K, v V) }", "D<K, V>", ""},
		{"struct D<T: Send> impl Drop { box int }", "D<T>", ""},
		{"trait Job: Send {}\nstruct D<T: Job> impl Drop { box int }", "D<T>", ""},
		{"struct D<T, N: int> impl Drop { elemType [0]*T; buf int }", "D<T, N>", ""},
		{"struct D<T> impl Drop { inner mut []T }", "D<T>", ""},
		{"struct D<T> { number int }", "", ""},
		{"struct D<T> impl Drop { _ local; buf int }", "D<T>", ""},
		{"struct H<T> { buf int }\nstruct D<T> impl Drop { h H<T> }", "D<T>", onlyT},
		{"struct H<T> { elemType [0]*T; buf int }\nstruct D<T> impl Drop { h H<T> }", "D<T>", ""},
		{"struct D<T> impl Drop { next *D<T>?; buf int }", "D<T>", onlyT},
		{"struct D<T> impl Drop { kids []D<T>; buf int }", "D<T>", onlyT},
		{"struct D<T> impl Drop { next *D<T>?; elemType [0]*T; buf int }", "D<T>", ""},
		{"struct D<T> impl Drop { f func(v T); buf int }", "D<T>", onlyT},
	} {
		src := "package p\n" + test.decl + "\n"
		if test.drop != "" {
			src += "func (d mut " + test.drop + ") Drop() {}\n"
		}

		f, file, err := parser.ParseFile("p.snello", []byte(src))
		if err != nil {
			t.Fatalf("%s: %v", test.decl, err)
		}

		if _, err := (&Config{}).Check("p", file, f, &Info{}); err != nil && strings.Contains(err.Error(), "has a Drop") { // one with a local field is refused for that
			t.Errorf("%s: a program's type is asked what it holds: %v", test.decl, err)
		}

		_, err = (&Config{Standard: true}).Check("p", file, f, &Info{})
		if test.want == "" {
			if err != nil {
				t.Errorf("%s: %v, want it accepted", test.decl, err)
			}

			continue
		}

		var list scanner.ErrorList
		if !errors.As(err, &list) || len(list) != 1 || list[0].Msg != test.want {
			t.Errorf("%s: %v, want the one error %q", test.decl, err, test.want)
			continue
		}

		dropLine := strings.Count(src, "\n") // the last line, where the Drop is declared
		if marks := list[0].Detail.Marks; len(marks) != 1 || marks[0].Pos.Line != dropLine || marks[0].Text != "frees what D holds" {
			t.Errorf("%s: marks %v, want the Drop on line %d", test.decl, marks, dropLine)
		}
	}
}

// TestHeldAfterMistakes holds a library type with another mistake to
// the errors a program's own type has: the question of what it holds is
// put once the declarations are right.
func TestHeldAfterMistakes(t *testing.T) {
	for _, src := range []string{
		"type D<T> int impl Drop",
		"struct D<T> impl Drop { v Missing<T>; buf int }\nfunc (d mut D<T>) Drop() {}",
		"struct D<T: Missing> impl Drop { buf int }\nfunc (d mut D<T>) Drop() {}",
		"struct D<T> impl Drop { next D<T>; buf int }\nfunc (d mut D<T>) Drop() {}",
		"struct D<T> impl Drop { buf int }",
	} {
		f, file, err := parser.ParseFile("p.snello", []byte("package p\n"+src+"\n"))
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}

		_, own := (&Config{}).Check("p", file, f, &Info{})
		_, library := (&Config{Standard: true}).Check("p", file, f, &Info{})
		if own == nil || library == nil || own.Error() != library.Error() {
			t.Errorf("%s: the library is told %v, a program %v", src, library, own)
		}
	}
}

// TestSendCycle asks declared types that reach each other through
// pointers whether they are Send, in every order: an answer does not
// depend on which was asked before it.
func TestSendCycle(t *testing.T) {
	const src = `package p
struct A { b *B?; _ local }
struct B { a *A? }
struct C { b *B?; d *D? }
struct D { c *C? }
struct E { f *F? }
struct F { e *E?; n int }
`
	names := []string{"A", "B", "C", "D", "E", "F"}
	want := map[string]bool{"E": true, "F": true} // the others reach A
	f, file, err := parser.ParseFile("p.snello", []byte(src))
	if err != nil {
		t.Fatal(err)
	}

	for first := range names {
		for _, step := range []int{1, len(names) - 1} { // forward and back from the first
			pkg, err := (&Config{Standard: true}).Check("p", file, f, &Info{})
			if err != nil {
				t.Fatal(err)
			}

			var asked []string
			for i := range names {
				name := names[(first+i*step)%len(names)]
				asked = append(asked, name)
				if got := IsSend(pkg.Scope().Lookup(name).Type()); got != want[name] {
					t.Errorf("asked in the order %v: %s is Send: %v, want %v", asked, name, got, want[name])
				}
			}
		}
	}
}
