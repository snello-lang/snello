// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package lower

import (
	"testing"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/types"
)

// TestReached reaches what main calls, through closures, generic bodies
// and package variables, and a method of a type a reached body holds a
// value of when a call may find it by the value's type: through a trait
// value, as Cell's Area, or as the compiler calls a drop, Res's Drop. A
// package function no reached body names, a method of a type no reached
// code makes, and a method no body names and no such call finds, as
// Box's Unused and String, Cell's Spare and Res's Idle, are left out.
func TestReached(t *testing.T) {
	f, info := checkSource(t, `package main
trait Shape {
	func (s ref Self) Area() int
}
struct Box {
	w int
}
func (b ref Box) Grow() int { return b.w + 1 }
func (b ref Box) Unused() int { return 0 }
func (b ref Box) String() string { return "box" }
struct Cell impl Shape {
	n int
}
func (c ref Cell) Area() int { return c.n }
func (c ref Cell) Spare() int { return 0 }
struct Res impl Drop {
	n int
}
func (r mut Res) Drop() { print(r.n) }
func (r ref Res) Idle() int { return 0 }
func helper() int { return 1 }
func viaClosure() int { return 2 }
func viaGeneric() int { return 3 }
func viaVar() int { return 4 }
func orphan() int { return orphanCallee() }
func orphanCallee() int { return 5 }
struct Ghost {
	n int
}
func (g ref Ghost) Haunt() int { return g.n }
func makeGhost() Ghost { return Ghost{n: 1} }
func twice<T>(x T) int { return viaGeneric() }
var start = viaVar()
func main() {
	b := Box{w: 2}
	var s Shape = Cell{n: 3}
	r := Res{n: 1}
	f := func() int { return viaClosure() }
	print(helper(), f(), twice(1), b.Grow(), s.Area(), start, r.n)
}`)
	reached := Reached(info, nil, []*ast.File{f}, false)
	names := map[string]bool{}
	for fn := range reached.funcs {
		names[reachedName(fn)] = true
	}

	for _, want := range []string{"main", "helper", "viaClosure", "twice", "viaGeneric", "viaVar", "Box.Grow", "Cell.Area", "Res.Drop"} {
		if !names[want] {
			t.Errorf("%s is not reached", want)
		}
	}

	for _, unwanted := range []string{"orphan", "orphanCallee", "makeGhost", "Ghost.Haunt", "Box.Unused", "Box.String", "Cell.Spare", "Res.Idle"} {
		if names[unwanted] {
			t.Errorf("%s is reached", unwanted)
		}
	}
}

// TestEverything reaches what Reached leaves out of a program: a
// function nothing calls and a variable nothing reads, as a standard
// package's own module writes them for any program.
func TestEverything(t *testing.T) {
	f, info := checkSource(t, `package main
var unread = 4
func orphan() int { return 5 }
func main() {
	print(1)
}`)
	orphan := info.Defs[f.Decls[1].(*ast.FuncDecl).Name].(*types.Func)
	unread := info.Defs[f.Decls[0].(*ast.VarDecl).Names[0]].(*types.Var)
	if reached := Reached(info, nil, []*ast.File{f}, false); reached.Func(orphan) || reached.Var(unread) {
		t.Fatalf("Reached reaches orphan or unread, which the program never uses")
	}

	if all := Everything(nil); !all.Func(orphan) || !all.Var(unread) {
		t.Errorf("Everything leaves out orphan or unread")
	}
}

// TestReachedTable reaches the methods a trait's table of a type holds
// once a value of the type is made a value of the trait, though no call
// through the trait is made: the table names them all.
func TestReachedTable(t *testing.T) {
	f, info := checkSource(t, `package main
trait Shape {
	func (s ref Self) Area() int
}
struct Tile impl Shape {
	n int
}
func (t ref Tile) Area() int { return t.n }
func stow(s ref Shape) int { return 1 }
func main() {
	var s Shape = Tile{n: 3}
	print(stow(ref s))
}`)
	reached := Reached(info, nil, []*ast.File{f}, false)
	names := map[string]bool{}
	for fn := range reached.funcs {
		names[reachedName(fn)] = true
	}

	if !names["Tile.Area"] {
		t.Errorf("Tile's Area, which its table for Shape holds, is not reached")
	}
}

// TestReachedListed reaches a method of a trait the type lists after
// impl, which the compiler calls on its own, as == calls Key's Eq, though
// no body names it and its trait has no value; a method no trait of the
// type declares stays out.
func TestReachedListed(t *testing.T) {
	f, info := checkSource(t, `package main
struct Key impl Eq {
	n int
}
func (k ref Key) Eq(other ref Key) bool { return k.n == other.n }
func (k ref Key) Spare() int { return 0 }
func main() {
	a, b := Key{n: 1}, Key{n: 1}
	print(a == b)
}`)
	reached := Reached(info, nil, []*ast.File{f}, false)
	names := map[string]bool{}
	for fn := range reached.funcs {
		names[reachedName(fn)] = true
	}

	if !names["Key.Eq"] {
		t.Errorf("Key's Eq, which == calls, is not reached")
	}

	if names["Key.Spare"] {
		t.Errorf("Key's Spare, which nothing calls, is reached")
	}
}

// TestReachedUnlisted reaches the methods a comparison, a hash or a clone
// of what holds a value calls, on a type that lists no trait: Contains
// calls Code's Eq, though no body names it.
func TestReachedUnlisted(t *testing.T) {
	f, info := checkSource(t, `package main
type Code int
func (c ref Code) Eq(other ref Code) bool { return true }
func (c ref Code) Clone() Code { return Code(1) }
func (c ref Code) Spare() int { return 0 }
func main() {
	codes := []Code{Code(1)}
	print(codes.Contains(ref codes[0]))
}`)
	reached := Reached(info, nil, []*ast.File{f}, false)
	names := map[string]bool{}
	for fn := range reached.funcs {
		names[reachedName(fn)] = true
	}

	for name, want := range map[string]bool{"Code.Eq": true, "Code.Clone": true, "Code.Spare": false} {
		if names[name] != want {
			t.Errorf("%s reached: %v, want %v", name, names[name], want)
		}
	}
}

// TestReachedTypeArgument reaches a function of a type that a generic
// function calls through its bound, T.Put, where the program makes no
// value of the type and names it as a type argument alone.
func TestReachedTypeArgument(t *testing.T) {
	f, info := checkSource(t, `package main
trait Putter {
	func Put(into mut []int, w int) int
}
struct Pusher impl Putter {}
func Pusher.Put(into mut []int, w int) int {
	into.Push(w)
	return len(into)
}
func fill<T: Putter>(into mut []int, w int) int { return T.Put(into, w) }
func main() {
	words := []int{}
	print(fill<Pusher>(mut words, 3))
}`)
	reached := Reached(info, nil, []*ast.File{f}, false)
	found := false
	for fn := range reached.funcs {
		found = found || fn.Name() == "Put" && fn.Static()
	}

	if !found {
		t.Errorf("Pusher.Put, which fill<Pusher> calls through its bound, is not reached")
	}
}

// reachedName is fn's name, after its receiver's type and a dot for a
// method.
func reachedName(fn *types.Func) string {
	sig, ok := fn.Type().(*types.Signature)
	if !ok || sig.Recv() == nil {
		return fn.Name()
	}

	recv := sig.Recv().Type()
	for {
		switch r := recv.(type) {
		case *types.Ref:
			recv = r.Elem()
			continue
		case *types.Named:
			return r.Obj().Name() + "." + fn.Name()
		}

		return fn.Name()
	}
}

// TestReachedWithoutMain prunes nothing for a package with no main.
func TestReachedWithoutMain(t *testing.T) {
	f, info := checkSource(t, `package lib
func Helper() int { return 1 }`)
	reached := Reached(info, nil, []*ast.File{f}, false)
	helper, _ := info.Defs[f.Decls[0].(*ast.FuncDecl).Name].(*types.Func)
	if reached.funcs != nil || !reached.Func(helper) {
		t.Errorf("a package without main reaches %d functions and not all, want everything, which prunes nothing", len(reached.funcs))
	}
}

// TestReachedVars reaches a package variable a reached body uses, and
// one only another reached variable's value names, with the function
// that value calls; a variable no reached code uses is not reached, nor
// what its value calls.
func TestReachedVars(t *testing.T) {
	f, info := checkSource(t, `package main
func made() int { return 2 }
func unmade() int { return 3 }
var base = made()
var used = base + 1
var unused = unmade()
func main() {
	print(used)
}`)
	reached := Reached(info, nil, []*ast.File{f}, false)
	vars := map[string]*types.Var{}
	funcs := map[string]*types.Func{}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.VarDecl:
			vars[d.Names[0].Name] = info.Defs[d.Names[0]].(*types.Var)
		case *ast.FuncDecl:
			funcs[d.Name.Name] = info.Defs[d.Name].(*types.Func)
		}
	}

	for name, want := range map[string]bool{"base": true, "used": true, "unused": false} {
		if got := reached.Var(vars[name]); got != want {
			t.Errorf("the variable %s is reached: %v, want %v", name, got, want)
		}
	}

	for name, want := range map[string]bool{"made": true, "unmade": false} {
		if got := reached.Func(funcs[name]); got != want {
			t.Errorf("the function %s is reached: %v, want %v", name, got, want)
		}
	}
}
