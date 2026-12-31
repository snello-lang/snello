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

// dynamicNames are the methods the compiler calls by name on a value,
// whatever traits its type lists: those a range finds on what it ranges
// over, and those a comparison, a hash or a clone of what holds the value
// calls, a type declared over a number or a slice having each unlisted.
var dynamicNames = []string{"Next", "Iter", "IterMut", "Eq", "Cmp", "Hash", "Clone"}

// A Reach is what Reached found: the functions with a body and the
// package variables the program can reach, or, for a package without
// main, everything.
type Reach struct {
	funcs map[*types.Func]bool
	vars  map[*types.Var]bool
	named namedFuncs // the packages of the functions a backend calls by name among the libraries loaded
	all   bool
}

// namedFuncs are the packages of the functions the code a backend writes
// calls by name, by path: the text functions of strconv and fmt, which
// printing calls (types.TextPackage), and builtin's bodies of the
// predeclared methods written in Snello (types.BodyOf). A function is
// looked up in its package by its name when it is asked for, so that a
// package of them nothing calls is not read (types.LazyPackage).
type namedFuncs map[string]*types.Package

// A reachedWalk is one walk of Reached: each function's declaration,
// each type's methods and functions by the type's name, the types seen
// so far, the functions reached and those whose bodies are still to
// walk, the traits' methods, the names a call may find by a value's
// type, and the named types of the values seen.
type reachedWalk struct {
	info         *types.Info
	decls        map[*types.Func]*ast.FuncDecl
	methodsOf    map[*types.TypeName][]*types.Func
	seen         map[types.Type]bool
	reached      map[*types.Func]bool
	work         []*types.Func
	traitMethods map[*types.Func]bool // the methods traits declare, a call of which is found by the value's type
	dynamic      map[string]bool      // the names of the methods a call may find by a value's type
	live         []*types.TypeName    // the named types a reached body holds a value of, whose methods a name made dynamic later reaches
	isLive       map[*types.TypeName]bool
	named        namedFuncs               // the packages of the functions a backend calls by name, a function found in them by its name
	values       map[*types.Var]ast.Expr  // each package variable's value, nil for none, walked when a reached body uses the variable
	vars         map[*types.Var]bool      // the package variables reached
	apart        map[*types.Package]bool  // the standard packages compiled apart, whose declarations are taken as the walk meets them
	apartOrder   []*types.Package         // the same, in the libraries' order
	traits       map[*types.TypeName]bool // the traits of those packages whose default methods are reached
}

// Reached returns the functions with a body and the package variables
// that the program, its files fs among the units with the libraries, can
// reach, so that a backend writes those alone: a program importing a
// package uses a few of its functions and variables, and one no reached
// code uses costs the build its text and its compile. The walk starts
// from main and the traits' default methods; it follows every function a
// reached body names, the value of every package variable a reached body
// uses, made the first time it is used, the text functions each reached
// call that prints calls (types.PrintSite), and those the derived Error
// of a type a reached body holds a value of calls for its message, and a
// function the compiler formats for, as expect.Failf, reaches the one it
// hands the line to. A method is reached when a body names it, or, as
// Rapid Type Analysis reaches it (Bacon and Sweeney, OOPSLA 1996), by
// its type and its name: a type a reached body holds a value of, in an
// expression or a variable, with its fields' types and its type
// arguments, has each of its methods reached that a call may find by the
// value's type, which no body names: the methods of the traits it lists
// after impl, which the compiler calls on its own, a drop, an operator,
// a format or a comparison, and a table of them holds; and those of a
// name a call through a trait may find, the methods of every trait a
// reached body holds a value of or bounds a type parameter by, every
// trait method a reached body calls, and the names a range finds,
// dynamicNames. So a method no trait of its type declares, only its own
// type's code would call, is written only when some reached body calls
// it. A program without main reaches everything, which prunes nothing.
// The Reach holds the text functions too, which a backend calls by name.
//
// With apart, the standard packages are compiled apart from the
// program, each into an object of its own that holds all of its code:
// the walk takes of each its declarations, and walks the bodies of its
// generic functions and of its traits' default methods alone, which the
// program's instances are written from, and not its others, which the
// package's object holds whether the program reaches them or not. Its
// declarations are read as something names them, a body the walk reads
// among them, so that the walk takes each as it meets it: a type's
// methods, a package variable, a trait's method, and, once the work is
// done, the default methods of the traits read since, until no more are
// read.
func Reached(info *types.Info, libraries []Library, fs []*ast.File, apart bool) Reach {
	main := mainOf(info, fs)
	if main == nil {
		return Everything(libraries)
	}

	named := namedFuncObjects(libraries)

	w := reachedWalk{info: info, decls: map[*types.Func]*ast.FuncDecl{}, methodsOf: map[*types.TypeName][]*types.Func{}, seen: map[types.Type]bool{}, reached: map[*types.Func]bool{}, traitMethods: map[*types.Func]bool{}, dynamic: map[string]bool{}, isLive: map[*types.TypeName]bool{}, values: map[*types.Var]ast.Expr{}, vars: map[*types.Var]bool{}, apart: map[*types.Package]bool{}, traits: map[*types.TypeName]bool{}}
	for _, name := range dynamicNames {
		w.dynamic[name] = true
	}

	units := make([]*ast.File, 0, len(libraries)+len(fs))
	var defaults []*types.Func
	for _, l := range libraries {
		switch {
		case !apart || !l.Std:
			units = append(units, l.Syntax)
		case !w.apart[l.Pkg]: // a package of several files is one package
			w.apart[l.Pkg] = true
			w.apartOrder = append(w.apartOrder, l.Pkg)
		}
	}

	defaults = append(defaults, w.newDefaults()...)

	units = append(units, fs...)
	for _, f := range units {
		defaults = append(defaults, w.index(f)...)
	}

	w.named = named
	for _, fn := range append([]*types.Func{main}, defaults...) {
		w.reach(fn)
	}

	for {
		for len(w.work) > 0 {
			fn := w.work[len(w.work)-1]
			w.work = w.work[:len(w.work)-1]
			d, ok := w.decls[fn]
			if !ok {
				d = fn.Decl() // a generic function of a package compiled apart, its body read once reached
			}

			if d != nil && d.Body != nil {
				w.walk(d.Body)
			}
		}

		more := w.newDefaults() // of the traits the bodies walked read
		if len(more) == 0 {
			break
		}

		for _, fn := range more {
			w.reach(fn)
		}
	}

	return Reach{funcs: w.reached, vars: w.vars, named: named}
}

// Everything is the reach that prunes nothing: every function and
// variable of the libraries and of the program, as a program without
// main and a standard package's own module, which any program may
// call, have them; with the functions a backend calls by name of the
// libraries loaded.
func Everything(libraries []Library) Reach {
	return Reach{named: namedFuncObjects(libraries), all: true}
}

// Func reports whether the program can call fn.
func (r Reach) Func(fn *types.Func) bool {
	return r.all || r.funcs[fn]
}

// Var reports whether the program can use the package variable v, which
// a backend writes only then: a variable is made the first time it is
// used, so that one no reached code uses is never made.
func (r Reach) Var(v *types.Var) bool {
	return r.all || r.vars[v]
}

// Text is the text function name, strconv's or fmt's, which the code a
// backend writes for printing calls (types.PrintSite), or nil when the
// program did not load its package.
func (r Reach) Text(name string) *types.Func {
	return r.named.lookup(types.TextPackage(name), name)
}

// Body is the function of builtin name, the body of a predeclared method
// written in Snello (types.BodyOf), or nil when the program did not load
// builtin.
func (r Reach) Body(name string) *types.Func {
	return r.named.lookup(types.BuiltinPath, name)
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
					w.traitMethods[fn] = true
					defaults = append(defaults, fn)
				}
			}
		case *ast.VarDecl:
			for i, name := range d.Names {
				if v, ok := w.info.Defs[name].(*types.Var); ok {
					var value ast.Expr // none for the runtime's variable, which a backend declares
					switch {
					case len(d.Names) > 1 && len(d.Values) == 1: // var a, b = pair(): the one call is each name's value
						value = d.Values[0]
					case i < len(d.Values):
						value = d.Values[i]
					}

					w.values[v] = value
				}
			}
		}
	}

	return defaults
}

// newDefaults returns the methods of the traits of the packages compiled
// apart read since it last looked, whose defaults a program's types may
// inherit, each trait once: the walk reaches them as it reaches main.
func (w *reachedWalk) newDefaults() []*types.Func {
	var defaults []*types.Func
	for _, pkg := range w.apartOrder {
		scope := pkg.Scope()
		for _, name := range scope.Held() {
			tn, ok := scope.Lookup(name).(*types.TypeName)
			if !ok || w.traits[tn] {
				continue
			}

			if t, ok := tn.Type().(*types.Trait); ok {
				w.traits[tn] = true
				defaults = append(defaults, t.OwnMethods()...)
			}
		}
	}

	return defaults
}

// methods returns the methods of the named type tn as its declaration
// lists them: one of a package compiled apart taken the first time.
func (w *reachedWalk) methods(tn *types.TypeName) []*types.Func {
	ms, ok := w.methodsOf[tn]
	if ok || !w.apart[tn.Pkg()] {
		return ms
	}

	if n, ok := tn.Type().(*types.Named); ok && n.Obj() == tn {
		ms = n.OwnMethods()
	}

	w.methodsOf[tn] = ms
	return ms
}

// traitMethod reports whether fn is a method a trait declares, a call
// of which the value's type answers: one of a package compiled apart by
// its receiver, Self.
func (w *reachedWalk) traitMethod(fn *types.Func) bool {
	if w.traitMethods[fn] || !SelfMethod(fn) {
		return w.traitMethods[fn]
	}

	bounds := ValueType(fn.Type().(*types.Signature).Recv().Type()).(*types.TypeParam).Bounds() // Self, bound by the trait that declares fn, which has a package where a method has none
	return len(bounds) > 0 && bounds[0].Obj() != nil && w.apart[bounds[0].Obj().Pkg()]
}

// reachVar notes the variable v as used, and for a package variable
// walks its value the first time: what the value names is reached when
// the variable is, as a function's body is when the function is.
func (w *reachedWalk) reachVar(v *types.Var) {
	value, global := w.values[v]
	if !global && v.IsGlobal() && w.apart[v.Pkg()] { // a package's own code gives its value
		global = true
	}

	if !global || w.vars[v] {
		return
	}

	w.vars[v] = true
	if value != nil {
		w.walk(value)
	}
}

// walk reaches every function n names, a generic one's declaration for
// any instance of it, and makes live the type of every expression and
// variable in it.
func (w *reachedWalk) walk(n ast.Node) {
	ast.Inspect(n, func(n ast.Node) bool {
		if x, ok := n.(ast.Expr); ok {
			w.makeLive(w.info.Types[x])
		}

		if x, ok := n.(*ast.CompositeLit); ok && literalsOnly(x) { // a table, whose elements reach nothing
			return false
		}

		if x, ok := n.(*ast.CallExpr); ok { // a call that prints reaches the text functions its printing calls, and a predeclared method its body
			types.PrintSite(w.info, x, w.reachText)
			types.BodySite(w.info, x, w.reachBody)
		}

		id, ok := n.(*ast.Ident)
		if !ok {
			return true
		}

		if inst, ok := w.info.Instances[id]; ok { // a type given to a generic function is one its body may call by, T.Parse, with no value of it made
			for _, t := range inst.TypeArgs {
				w.makeLive(t)
			}
		}

		switch obj := w.info.Uses[id].(type) {
		case *types.Func:
			if w.traitMethod(obj.Origin()) { // a call through a trait or a type parameter, which the value's type answers
				w.callable(obj.Name())
			}

			w.reach(obj.Origin())
		case *types.Var:
			w.makeLive(obj.Type())
			w.reachVar(obj)
		}

		if v, ok := w.info.Defs[id].(*types.Var); ok {
			w.makeLive(v.Type())
		}

		return true
	})
}

// literalsOnly reports whether every element of x is a number, string
// or character written as it is: a table, which names no function and
// makes no type live past its own, so that the walk need not visit each
// of its elements.
func literalsOnly(x *ast.CompositeLit) bool {
	for _, elt := range x.Elts {
		if _, ok := elt.(*ast.BasicLit); !ok {
			return false
		}
	}

	return true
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
// type it holds: each method of a named type among them a call may find
// by the value's type is reached, and a trait's methods, or a type
// parameter's bounds', become names such a call may find.
func (w *reachedWalk) makeLive(t types.Type) {
	if t == nil || w.seen[t] {
		return
	}

	w.seen[t] = true
	switch t := t.(type) {
	case *types.Named:
		if !w.isLive[t.Obj()] { // an instance of a generic type shares its declaration's methods, reached once; a name made dynamic later, callable reaches
			w.isLive[t.Obj()] = true
			w.live = append(w.live, t.Obj())
			listed := listedNames(t)
			for _, fn := range w.methods(t.Obj()) {
				if w.dynamic[fn.Name()] || listed[fn.Name()] {
					w.reach(fn)
				}
			}
		}

		if msg := types.DerivedMessage(t.Method("Error")); msg != nil { // a derived Error, which no declaration holds and any call may find, prints the type's structure
			types.ValueText(msg, w.reachText)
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
	case *types.Trait:
		for _, fn := range t.ValueMethods() { // a value of the trait, or a table of it, calls these by the value's type
			w.callable(fn.Name())
		}

		for _, a := range t.TypeArgs() {
			w.makeLive(a)
		}
	case *types.TypeParam:
		for _, bound := range t.Bounds() {
			w.makeLive(bound)
		}
	}
}

// listedNames are the methods of the traits n lists after impl, which
// the compiler calls on its own, a drop, an operator, a format or a
// comparison, and a table of one of them holds.
func listedNames(n *types.Named) map[string]bool {
	names := map[string]bool{}
	for _, tr := range n.Impls() {
		for _, name := range tr.MethodNames() {
			names[name] = true
		}
	}

	return names
}

// reachText reaches the text function name, when the program loaded
// its package.
func (w *reachedWalk) reachText(name string) {
	w.reach(w.named.lookup(types.TextPackage(name), name))
}

// reachBody reaches the function of builtin name, the body of a
// predeclared method, when the program loaded builtin.
func (w *reachedWalk) reachBody(name string) {
	w.reach(w.named.lookup(types.BuiltinPath, name))
}

// callable notes name as one a call may find by a value's type, and
// reaches each method of that name of the named types already live.
func (w *reachedWalk) callable(name string) {
	if w.dynamic[name] {
		return
	}

	w.dynamic[name] = true
	for _, obj := range w.live {
		for _, fn := range w.methods(obj) {
			if fn.Name() == name {
				w.reach(fn)
			}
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

// namedFuncObjects is the packages among the libraries whose functions
// the code a backend writes calls by name: a function of a package the
// program did not load is missing.
func namedFuncObjects(libraries []Library) namedFuncs {
	pkgs := namedFuncs{}
	for _, lib := range libraries {
		if lib.Path == types.StrconvPath || lib.Path == types.FmtPath || lib.Path == types.BuiltinPath {
			pkgs[lib.Path] = lib.Pkg
		}
	}

	return pkgs
}

// lookup returns the function name of the package at path, or nil when
// the program did not load the package.
func (n namedFuncs) lookup(path, name string) *types.Func {
	pkg := n[path]
	if pkg == nil {
		return nil
	}

	fn, _ := pkg.Scope().Lookup(name).(*types.Func)
	return fn
}
