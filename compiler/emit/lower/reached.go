// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package lower

import (
	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/types"
)

// mainFunc is the name of the function a program starts in, the root of
// the functions it reaches.
const mainFunc = "main"

// Reached returns the functions with a body that the program, its files
// fs among the units with the libraries, can call, so that a backend
// writes those alone: a program importing a package calls a few of its
// functions, and a function no call reaches costs the build its text
// and its compile. The walk starts from main, fmt's quoting functions,
// which the backends call for %q, the traits' default methods, and every
// package variable's value; it follows every function a reached body
// names, and a function the compiler formats for, as expect.Failf,
// reaches the one it hands the line to. A method is reached by its type,
// as Rapid Type Analysis reaches it (Bacon and Sweeney, OOPSLA 1996):
// every method of a type is reached once a reached body holds a value of
// it, in an expression or a variable, and a value holds its fields'
// types and its type arguments too. A call through a trait, a type
// parameter, an operator, an error's chain, a range or a type's table
// for a trait finds a method by the value's type, which no body names,
// and a type no reached code makes a value of has none of its methods
// called. A program without main reaches everything: nil, which prunes
// nothing.
func Reached(info *types.Info, libraries []Library, fs []*ast.File) map[*types.Func]bool {
	main := mainOf(info, fs)
	if main == nil {
		return nil
	}

	w := reachedWalk{info: info, decls: map[*types.Func]*ast.FuncDecl{}, methodsOf: map[*types.TypeName][]*types.Func{}, seen: map[types.Type]bool{}, reached: map[*types.Func]bool{}}
	units := make([]*ast.File, 0, len(libraries)+len(fs))
	for _, l := range libraries {
		units = append(units, l.Syntax)
	}

	units = append(units, fs...)
	var defaults []*types.Func
	for _, f := range units {
		defaults = append(defaults, w.index(f)...)
	}

	quoteString, quoteRune := quoteFuncObjects(info, libraries)
	for _, fn := range append([]*types.Func{main, quoteString, quoteRune}, defaults...) {
		w.reach(fn)
	}

	for _, f := range units {
		for _, d := range f.Decls {
			if vd, ok := d.(*ast.VarDecl); ok {
				w.walk(vd)
			}
		}
	}

	for len(w.work) > 0 {
		fn := w.work[len(w.work)-1]
		w.work = w.work[:len(w.work)-1]
		if d := w.decls[fn]; d != nil && d.Body != nil {
			w.walk(d.Body)
		}
	}

	return w.reached
}

// A reachedWalk is one walk of Reached: each function's declaration,
// each type's methods and functions by the type's name, the types seen
// so far, the functions reached and those whose bodies are still to
// walk.
type reachedWalk struct {
	info      *types.Info
	decls     map[*types.Func]*ast.FuncDecl
	methodsOf map[*types.TypeName][]*types.Func
	seen      map[types.Type]bool
	reached   map[*types.Func]bool
	work      []*types.Func
}

// index notes the functions f declares, each method and function of a
// type under its type, and returns its traits' default methods.
func (w *reachedWalk) index(f *ast.File) []*types.Func {
	var defaults []*types.Func
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			fn, ok := w.info.Defs[d.Name].(*types.Func)
			if !ok {
				continue
			}

			w.decls[fn] = d
			if owner := w.owner(fn, d); owner != nil {
				w.methodsOf[owner] = append(w.methodsOf[owner], fn)
			}
		case *ast.TraitDecl:
			for _, m := range d.Methods {
				if fn, ok := w.info.Defs[m.Name].(*types.Func); ok {
					w.decls[fn] = m
					defaults = append(defaults, fn)
				}
			}
		}
	}

	return defaults
}

// walk reaches every function n names, a generic one's declaration for
// any instance of it, and makes live the type of every expression and
// variable in it.
func (w *reachedWalk) walk(n ast.Node) {
	ast.Inspect(n, func(n ast.Node) bool {
		if x, ok := n.(ast.Expr); ok {
			w.makeLive(w.info.Types[x])
		}

		id, ok := n.(*ast.Ident)
		if !ok {
			return true
		}

		switch obj := w.info.Uses[id].(type) {
		case *types.Func:
			w.reach(obj.Origin())
		case *types.Var:
			w.makeLive(obj.Type())
		}

		if v, ok := w.info.Defs[id].(*types.Var); ok {
			w.makeLive(v.Type())
		}

		return true
	})
}

// owner is the name of the type a method or a function of a type
// belongs to, the receiver's type through any ref or pointer, or nil
// for a package function.
func (w *reachedWalk) owner(fn *types.Func, d *ast.FuncDecl) *types.TypeName {
	if n := TypeOwner(w.info, d); n != nil {
		return n.Obj()
	}

	sig, ok := fn.Type().(*types.Signature)
	if !ok || sig.Recv() == nil {
		return nil
	}

	t := sig.Recv().Type()
	for {
		switch u := t.(type) {
		case *types.Ref:
			t = u.Elem()
		case *types.Pointer:
			t = u.Elem()
		case *types.Named:
			return u.Obj()
		default:
			return nil
		}
	}
}

// makeLive notes that a value of t exists, and with it values of every
// type it holds: each method of a named type among them is reached.
func (w *reachedWalk) makeLive(t types.Type) {
	if t == nil || w.seen[t] {
		return
	}

	w.seen[t] = true
	switch t := t.(type) {
	case *types.Named:
		for _, fn := range w.methodsOf[t.Obj()] {
			w.reach(fn)
		}

		for _, a := range t.TypeArgs() {
			w.makeLive(a)
		}

		w.makeLive(t.Underlying())
	case *types.Struct:
		for i := 0; i < t.NumFields(); i++ {
			w.makeLive(t.Field(i).Type())
		}
	case *types.Enum:
		for i := 0; i < t.NumVariants(); i++ {
			for _, f := range t.Variant(i).Fields() {
				w.makeLive(f.Type())
			}
		}
	case *types.Pointer:
		w.makeLive(t.Elem())
	case *types.Ref:
		w.makeLive(t.Elem())
	case *types.Option:
		w.makeLive(t.Elem())
	case *types.Slice:
		w.makeLive(t.Elem())
	case *types.Array:
		w.makeLive(t.Elem())
	case *types.Chan:
		w.makeLive(t.Elem())
	case *types.Map:
		w.makeLive(t.Key())
		w.makeLive(t.Value())
	case *types.Result:
		w.makeLive(t.Val())
		w.makeLive(t.Err())
	case *types.Tuple:
		for i := 0; i < t.Len(); i++ {
			w.makeLive(t.At(i))
		}
	}
}

// reach notes fn as reached and its body as one to read, makes live what
// it is given and gives back, which a caller the walk does not see may
// make, and for a function the compiler formats for, reaches the
// function it calls with the formatted line.
func (w *reachedWalk) reach(fn *types.Func) {
	if fn == nil || w.reached[fn] {
		return
	}

	w.reached[fn] = true
	w.work = append(w.work, fn)
	if sig, ok := fn.Type().(*types.Signature); ok {
		for _, p := range sig.Params() {
			w.makeLive(p.Type())
		}

		w.makeLive(sig.Results())
	}

	if fn.Pkg() == nil {
		return
	}

	if plain, ok := Unformatted(fn.Pkg().Path() + "." + fn.Name()); ok {
		if target, ok := fn.Pkg().Scope().Lookup(plain).(*types.Func); ok {
			w.reach(target)
		}
	}
}

// mainOf is the main function among the program's files fs, or nil.
func mainOf(info *types.Info, fs []*ast.File) *types.Func {
	for _, f := range fs {
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil && fd.Of == nil && fd.Name.Name == mainFunc {
				fn, _ := info.Defs[fd.Name].(*types.Func)
				return fn
			}
		}
	}

	return nil
}

// quoteFuncObjects is fmt's quoteString and quoteRune, which the
// backends call for %q and a quoted value, or nil for a program without
// fmt.
func quoteFuncObjects(info *types.Info, libraries []Library) (quoteString, quoteRune *types.Func) {
	for _, lib := range libraries {
		if lib.Path != fmtPackage {
			continue
		}

		for _, d := range lib.Syntax.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Recv != nil {
				continue
			}

			switch fd.Name.Name {
			case quoteStringFunc:
				quoteString, _ = info.Defs[fd.Name].(*types.Func)
			case quoteRuneFunc:
				quoteRune, _ = info.Defs[fd.Name].(*types.Func)
			}
		}
	}

	return quoteString, quoteRune
}
