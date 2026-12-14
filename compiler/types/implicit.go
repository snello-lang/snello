// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// The methods the compiler calls on its own, which the walk follows
// where the program does what calls them, as it follows a call written
// by name: a comparison, a key of a map, a sort, a clone, a drop and a
// print. printName stands for whichever of Format, Error and String a
// value prints through.
const (
	eqName     = "Eq"
	hashName   = "Hash"
	cmpName    = "Cmp"
	cloneName  = "Clone"
	dropName   = "Drop"
	printName  = "print"
	formatName = "Format"
	errorName  = "Error"
	stringName = "String"
)

// The predeclared methods of a slice and of a map that call a method of
// their elements or keys: an element's Eq for a search, its Cmp for a
// sort and its Clone for a copy, and a key's Hash and Eq for every
// lookup.
var (
	sliceEq    = map[string]bool{"Contains": true, "Index": true, "RemoveValue": true}
	sliceCmp   = map[string]bool{"Sort": true}
	sliceClone = map[string]bool{"Clone": true, "Extend": true}
	mapKeyed   = map[string]bool{"Get": true, "GetMut": true, "Insert": true, "Remove": true, "Contains": true, "GetOrInsert": true}
	mapClone   = map[string]bool{"Clone": true}
)

// An implicitKey is a method name and a type the walk has followed it
// for, so that each is followed once a walk.
type implicitKey struct {
	name string
	t    Type
}

// implicit walks, at pos, the methods named name that the compiler
// calls for a value of type t in the instance sub: a method the program
// wrote on a declared type, and for a derived one, a drop, or a type
// that holds others, the methods of what it holds, as the compiler
// writes a derived method, a drop and a print field by field. A trait
// value calls its methods through its table, which no type decides, and
// a borrow is neither cloned nor dropped.
func (w *reachWalk) implicit(pos token.Pos, t Type, name string, sub map[*TypeParam]Type) {
	if t == nil {
		return
	}

	t = Subst(t, sub)
	if _, basic := t.(*Basic); basic { // a number, a bool or a string, whose methods are the compiler's own
		return
	}

	key := implicitKey{name, t}
	if w.implicitDone[key] {
		return
	}

	if w.implicitDone == nil {
		w.implicitDone = make(map[implicitKey]bool)
	}

	w.implicitDone[key] = true
	switch t := t.(type) {
	case *Named:
		w.implicitNamed(pos, t, name)
	case *Struct:
		for _, f := range t.fields {
			w.implicit(pos, f.typ, name, nil)
		}
	case *Enum:
		for _, v := range t.variants {
			for _, f := range v.fields {
				w.implicit(pos, f.typ, name, nil)
			}
		}
	case *Tuple:
		for _, e := range t.elems {
			w.implicit(pos, e, name, nil)
		}
	case *Option:
		w.implicit(pos, t.elem, name, nil)
	case *Result:
		w.implicit(pos, t.val, name, nil)
		w.implicit(pos, t.err, name, nil)
	case *Array:
		w.implicit(pos, t.elem, name, nil)
	case *Slice:
		w.implicit(pos, t.elem, name, nil)
	case *Pointer:
		w.implicit(pos, t.elem, name, nil)
	case *Ref:
		if name != cloneName && name != dropName {
			w.implicit(pos, t.elem, name, nil)
		}
	case *Map:
		if name == cloneName || name == dropName || name == printName {
			w.implicit(pos, t.key, name, nil)
			w.implicit(pos, t.value, name, nil)
		}
	case *Chan:
		if name == dropName { // a channel dropped drops the values it still holds
			w.implicit(pos, t.elem, name, nil)
		}
	}
}

// implicitNamed is implicit for a declared type: the method the program
// wrote, called as a method by name is; for a print, the one fmt
// chooses; and past a derived method, and after a drop, what the type
// holds.
func (w *reachWalk) implicitNamed(pos token.Pos, t *Named, name string) {
	method := name
	if name == printName {
		switch {
		case IsFormatter(t):
			method = formatName
		case t.Implements(ErrorTrait):
			method = errorName
		case IsStringer(t):
			method = stringName
		}
	}

	written := false
	if fn := t.Method(method); fn != nil && !fn.Derived() {
		w.callAt(pos, nil, fn, t, nil)
		written = true
	}

	if !written || name == dropName { // a derived method works through what the type holds, and a drop drops it after the type's own
		w.implicit(pos, t.Underlying(), name, nil)
	}
}

// implicitAt walks the methods the compiler calls for the node n of a
// body in the instance sub, beside what n calls by name: a comparison,
// a map's lookup and literal, the predeclared methods of a slice and a
// map that compare, order, hash or clone, a print, a range over an
// iterator, and a value made, which is dropped.
func (w *reachWalk) implicitAt(n ast.Node, sub map[*TypeParam]Type) {
	switch x := n.(type) {
	case *ast.BinaryExpr:
		if x.Op == token.EQL || x.Op == token.NEQ {
			w.implicit(x.OpPos, w.info.Types[x.X], eqName, sub)
		}
	case *ast.IndexExpr:
		if m, ok := underlyingOf(w.typeIn(x.X, sub)).(*Map); ok {
			w.implicit(x.X.Pos(), m.key, hashName, nil)
			w.implicit(x.X.Pos(), m.key, eqName, nil)
		}
	case *ast.CompositeLit:
		t := w.typeIn(x, sub)
		if m, ok := underlyingOf(t).(*Map); ok && len(x.Elts) > 0 {
			w.implicit(x.Pos(), m.key, hashName, nil)
			w.implicit(x.Pos(), m.key, eqName, nil)
		}

		w.implicit(x.Pos(), t, dropName, nil)
	case *ast.VarDecl:
		if len(x.Values) == 0 { // a zero value, made where it is declared
			for _, name := range x.Names {
				if v := w.info.Defs[name]; v != nil {
					w.implicit(name.Pos(), v.Type(), dropName, sub)
				}
			}
		}
	case *ast.RangeStmt:
		t := w.typeIn(x.X, sub)
		if fn := IteratorNext(pointee(t)); t != nil && fn != nil {
			w.callAt(x.X.Pos(), nil, fn, t, nil)
		}
	case *ast.CallExpr:
		w.implicitCall(x, sub)
	}
}

// implicitCall walks what a call x calls on its own: a predeclared
// method's calls of its elements' or keys' methods, a derived method's
// of what its type holds, and a print's, print or a function of fmt
// that takes ...ref any or a format, of its arguments' methods.
func (w *reachWalk) implicitCall(x *ast.CallExpr, sub map[*TypeParam]Type) {
	if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
		switch fn := w.info.Uses[sel.Sel].(type) {
		case nil: // a predeclared method, which no declaration holds
			w.predeclaredCalls(sel, sub)
		case *Func:
			if fn.Derived() {
				w.implicit(sel.Sel.Pos(), w.info.Types[sel.X], fn.name, sub)
			}
		}
	}

	from := len(x.Args)
	if id, ok := x.Fun.(*ast.Ident); ok {
		if b, ok := w.info.Uses[id].(*Builtin); ok && b.id == BuiltinPrint {
			from = 0
		}
	}

	if sig, _ := w.typeIn(x.Fun, sub).(*Signature); sig != nil {
		if kind, _ := sig.variadicArg(); kind == VariadicAny {
			from = sig.fixed()
		} else if at, ok := FormatParam(sig); ok {
			from = at + 1 // the format, then what it prints
		}
	}

	for _, arg := range x.Args[min(from, len(x.Args)):] {
		w.implicit(arg.Pos(), w.info.Types[arg], printName, sub)
	}
}

// predeclaredCalls walks the methods of its elements or keys that a
// predeclared method of a slice or a map, called as sel, calls.
func (w *reachWalk) predeclaredCalls(sel *ast.SelectorExpr, sub map[*TypeParam]Type) {
	name, pos := sel.Sel.Name, sel.Sel.Pos()
	switch u := underlyingOf(w.typeIn(sel.X, sub)).(type) {
	case *Slice:
		switch {
		case sliceEq[name]:
			w.implicit(pos, u.elem, eqName, nil)
		case sliceCmp[name]:
			w.implicit(pos, u.elem, cmpName, nil)
		case sliceClone[name]:
			w.implicit(pos, u.elem, cloneName, nil)
		}
	case *Map:
		switch {
		case mapKeyed[name]:
			w.implicit(pos, u.key, hashName, nil)
			w.implicit(pos, u.key, eqName, nil)
		case mapClone[name]:
			w.implicit(pos, u, cloneName, nil)
		}
	}
}

// typeIn is the type of x in the instance sub, nil where the checker
// recorded none.
func (w *reachWalk) typeIn(x ast.Expr, sub map[*TypeParam]Type) Type {
	t := w.info.Types[x]
	if t == nil {
		return nil
	}

	return Subst(t, sub)
}

// underlyingOf is the underlying type of what t is or borrows, nil for
// nil.
func underlyingOf(t Type) Type {
	if t == nil {
		return nil
	}

	return pointee(t).Underlying()
}
