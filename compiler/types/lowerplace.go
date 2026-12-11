// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// The places of the form: an assignment's place reached where the
// store is made, the path of a place through its fields, elements and
// borrows, and the types the lowering asks about.

// place evaluates the place e an assignment writes, reaching it where
// the store is made: its indexes were evaluated before the values when
// indexed says so, and a call it is reached through runs once.
func (l *lowering) place(e ast.Expr, indexed bool) Operand {
	if p, ok := l.placeOf(e); ok {
		if !indexed {
			l.indexes(e)
		}

		return p
	}

	switch x := e.(type) { // a part of a value made here is reached on from the value, which is made once and never moved out of
	case *ast.ParenExpr:
		return l.place(x.X, indexed)
	case *ast.SelectorExpr:
		return l.root(x.X).sub(x.Sel.Name)
	case *ast.UnaryExpr:
		if x.Op == token.MUL {
			return l.sub(l.root(x.X), []byte("*"))
		}
	case *ast.IndexExpr:
		base := l.root(x.X) // what is indexed before the index, as the program evaluates them
		if !indexed {
			l.value(x.Index, nil)
		}

		return l.sub(base, []byte("[]"))
	}

	return l.baseValue(e)
}

// indexes evaluates the indexes and keys inside the place e, the inner
// first, as the program evaluates them before an assignment's values;
// the variables the place is reached through are not read, only
// written to. A key is taken: the map keeps it with the value stored.
func (l *lowering) indexes(e ast.Expr) {
	l.eachIndex(e, func(x *ast.IndexExpr) {
		if m := l.borrowsKeys(x); m != nil {
			l.keepKey(x, l.value(x.Index, m.key))
		} else {
			l.value(x.Index, nil)
		}
	})
}

// keys evaluates the indexes and keys inside the place e that is read,
// the inner first; a key is read, never taken: the lookup compares it
// and leaves it where it is. One that holds a borrow is remembered, for
// keepKeys.
func (l *lowering) keys(e ast.Expr) {
	l.eachIndex(e, func(x *ast.IndexExpr) {
		key := l.read(x.Index)
		if l.borrowsKeys(x) != nil {
			l.bases = append(l.bases, reached{x.Index, key})
		}
	})
}

// keepKeys stores the keys inside the place e, lent mut once keys
// evaluated them, in the maps they are of: an entry lent mut is made
// when the map has none, and keeps its key.
func (l *lowering) keepKeys(e ast.Expr) {
	l.eachIndex(e, func(x *ast.IndexExpr) {
		if l.borrowsKeys(x) == nil {
			return
		}

		if key, ok := l.reachedValue(x.Index); ok {
			l.keepKey(x, key)
		}
	})
}

// keepKey stores key, the key of the entry x, in x's map.
func (l *lowering) keepKey(x *ast.IndexExpr, key Operand) {
	if p, ok := l.placeOf(x.X); ok {
		l.store(l.through(p, x.X, mapKey), key, x.Index)
	}
}

// borrowsKeys is the map x is an entry of when its keys hold a borrow,
// which an entry made for x keeps; nil otherwise.
func (l *lowering) borrowsKeys(x *ast.IndexExpr) *Map {
	t := pointee(l.typeOf(x.X))
	if t == nil {
		return nil
	}

	if m, ok := t.Underlying().(*Map); ok && holdsBorrow(m.key) {
		return m
	}

	return nil
}

// eachIndex calls f with each index expression inside the place e, the
// inner first; the key of an index trait's call, which only an
// assignment's place holds, is passed as the call passes it, once, and
// held until the call is made, where the store reaches the place.
func (l *lowering) eachIndex(e ast.Expr, f func(*ast.IndexExpr)) {
	switch x := e.(type) {
	case *ast.ParenExpr:
		l.eachIndex(x.X, f)
	case *ast.SelectorExpr:
		l.eachIndex(x.X, f)
	case *ast.UnaryExpr:
		l.eachIndex(x.X, f)
	case *ast.SliceExpr:
		l.eachIndex(x.X, f)
	case *ast.IndexExpr:
		l.eachIndex(x.X, f)
		f(x)
	case *ast.CallExpr:
		if !x.Indexed {
			return
		}

		l.eachIndex(x.Fun.(*ast.SelectorExpr).X, f)
		if _, passed := l.reachedValue(x.Args[0]); !passed {
			l.bases = append(l.bases, reached{x.Args[0], l.passArg(x, l.c.calledBy(x), 0, x.Args[0], 0, nil)})
		}
	}
}

// baseValue evaluates a value a place is reached through, a call's
// result, once within the statement.
func (l *lowering) baseValue(e ast.Expr) Operand {
	if o, ok := l.reachedValue(e); ok {
		return o
	}

	o := l.value(e, nil)
	l.bases = append(l.bases, reached{e, o})
	return o
}

// reachedValue returns the operand e was evaluated into earlier in the
// statement, by baseValue or as an index call's key.
func (l *lowering) reachedValue(e ast.Expr) (Operand, bool) {
	for _, r := range l.bases {
		if r.e == e {
			return r.o, true
		}
	}

	return Operand{}, false
}

// placeRead is placeOf for a place that is read or lent: the indexes and
// keys inside it are evaluated here, once, as the program evaluates
// them before it reaches the place; an assignment's place evaluates its
// own (indexes).
func (l *lowering) placeRead(e ast.Expr) (Operand, bool) {
	p, ok := l.placeOf(e)
	if ok {
		l.keys(e)
	}

	return p, ok
}

// placeOf returns the operand of a place expression: a variable, with
// the path of fields, derefs and elements reached from it; false for a
// value made here.
func (l *lowering) placeOf(e ast.Expr) (Operand, bool) {
	switch x := e.(type) {
	case *ast.Ident:
		if v, ok := l.c.info.Uses[x].(*Var); ok && !v.field {
			return Operand{Var: l.index(v)}, true
		}

		if x.Name == "super" && l.c.recv != nil { // the receiver of the method being lowered, through any closures
			return Operand{Var: l.index(l.c.recv)}, true
		}
	case *ast.ParenExpr:
		return l.placeOf(x.X)
	case *ast.SelectorExpr:
		if l.isPkgSelector(x) {
			if v, ok := l.c.info.Uses[x.Sel].(*Var); ok && v.global {
				return Operand{Var: l.index(v)}, true
			}

			return Operand{}, false
		}

		if v, isField := l.c.info.Uses[x.Sel].(*Var); !isField || !v.field {
			return Operand{}, false // a method, not a part of the place
		}

		if p, ok := l.placeOf(x.X); ok {
			return l.through(p, x.X, x.Sel.Name), true
		}
	case *ast.UnaryExpr:
		if x.Op == token.MUL {
			if p, ok := l.placeOf(x.X); ok {
				return l.sub(p, []byte("*")), true
			}
		}
	case *ast.IndexExpr:
		if p, ok := l.placeOf(x.X); ok {
			return l.through(p, x.X, "[]"), true
		}
	case *ast.PartExpr:
		if p, ok := l.placeOf(x.X); ok {
			return p.sub(x.Part.Name), true
		}
	}

	return Operand{}, false
}

// through is the field or element part of the place p, which base
// names, reached through the deref a borrow or a pointer goes through
// when base is one; the path is written in one piece.
func (l *lowering) through(p Operand, base ast.Expr, part string) Operand {
	b := l.partBuf[:0]
	switch l.typeOf(base).(type) {
	case *Ref, *Pointer:
		b = append(b, "*."...)
	}

	l.partBuf = append(b, part...)
	return l.sub(p, l.partBuf)
}

// isPkgSelector reports whether a selector names a package's member.
func (l *lowering) isPkgSelector(sel *ast.SelectorExpr) bool {
	_, isPkg := l.c.info.Uses[selectorBase(sel)].(*PkgName)
	return isPkg
}

// kindOf says how the place p is reached from its variable: owned,
// through a borrow or through an element; a temporary is owned.
func (l *lowering) kindOf(p Operand) placeKind {
	if p.IsTemp() {
		if p.Temp == NoTemp {
			return placeOwned
		}

		kind, _ := placeKindOf(l.f.Temps[p.Temp].Type, p.Path) // a part of a value made here, reached through a borrow it is or holds, or an element
		return kind
	}

	kind, _ := placeKindOf(l.f.Vars[p.Var].typ, p.Path)
	return kind
}

// Types.

func (l *lowering) typeOf(e ast.Expr) Type { return l.c.info.Types[e] }

// channel evaluates the channel an operation is on, read and never
// moved: every operation on a channel goes through a borrow of it.
func (l *lowering) channel(e ast.Expr) Operand {
	if p, ok := l.placeOf(e); ok {
		l.keys(e)
		l.emit(Instr{Op: OpRead, Place: p, Expr: e, Pos: e.Pos()})
		return p
	}

	return l.value(e, nil)
}

// sendType is the element type of the channel a send writes to, nil
// for a send the checker refused.
func (l *lowering) sendType(ch ast.Expr) Type {
	if c := chanOf(l.typeOf(ch)); c != nil {
		return c.elem
	}

	return nil
}

func selectorBase(sel *ast.SelectorExpr) *ast.Ident {
	id, _ := unparen(sel.X).(*ast.Ident)
	return id
}

// reachedThrough walks path from a value of type t and reports whether
// it steps into what a ref points at: a place a ref reaches is read
// only, all the way down.
func reachedThrough(t Type, path string) bool {
	for path != "" && t != nil {
		var step string
		step, path = cutStep(path)
		if r, ok := t.(*Ref); ok && !r.mut {
			return true // a field, an element or a pattern's part of what a ref reaches, or the value itself
		}

		t = partType(t, step)
	}

	return false
}

// cutStep cuts the first step off path: a part, or a variant's name and
// its field's index together, "?Some.?0", which partType reads as one
// step.
func cutStep(path string) (step, rest string) {
	step, rest, _ = strings.Cut(path, ".")
	if rest != "" && len(step) > 1 && step[0] == '?' && (step[1] < '0' || step[1] > '9') {
		index, after, _ := strings.Cut(rest, ".")
		return path[:len(step)+1+len(index)], after
	}

	return step, rest
}

// partType is the type of the part path of a value of type t: through
// a borrow or a pointer, an element, a field, a tuple's element or a
// variant's field, as a pattern names them, a part of a borrow being
// the part of what it points at; nil when it is not known.
func partType(t Type, path string) Type {
	for path != "" && t != nil {
		part, rest, _ := strings.Cut(path, ".")
		path = rest
		if r, ok := t.(*Ref); ok && part != "*" {
			t = r.elem // a part of what a borrow points at, as a pattern or an element through it reaches
		}

		if part[0] != '?' {
			next := stepType(t, part)
			if next == t && part != "*" {
				return nil // a part stepType does not know, which it answers with t
			}

			t = next
			continue
		}

		if len(part) < 2 {
			return nil
		}

		if part[1] >= '0' && part[1] <= '9' { // a tuple's element
			i, err := strconv.Atoi(part[1:])
			if err != nil {
				return nil
			}

			tu, ok := t.Underlying().(*Tuple)
			if !ok || i >= len(tu.elems) {
				return nil
			}

			t = tu.elems[i]
			continue
		}

		index, after, _ := strings.Cut(path, ".") // a variant's name, then its field's index
		path = after
		i, err := strconv.Atoi(strings.TrimPrefix(index, "?"))
		if err != nil {
			return nil
		}

		t = variantField(t, part[1:], i)
	}

	return t
}

// variantField is the type of the i-th field of the variant named name
// of a value of type t, an option's Some, a result's Ok or Err, or an
// enum's, nil when it has none.
func variantField(t Type, name string, i int) Type {
	switch u := t.Underlying().(type) {
	case *Option:
		if name == "Some" && i == 0 {
			return u.elem
		}
	case *Result:
		switch {
		case name == "Ok" && i == 0:
			return u.val
		case name == "Err" && i == 0:
			return u.err
		}
	case *Enum:
		for _, v := range u.variants {
			if v.name == name && i < len(v.fields) {
				return v.fields[i].typ
			}
		}
	}

	return nil
}
