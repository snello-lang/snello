// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strings"

	"github.com/snello-lang/snello/compiler/token"
)

// The borrows a value holds are one region. A struct with a source and
// a token, a tuple of two views, hold borrows in two parts, and code
// that is lent the value may put either where the other was, which no
// signature says: so what is read out of any part holds what the whole
// value holds, and a store into one part adds to the value and lets go
// of nothing, which only giving the variable a new value does. A value
// with one part that holds a borrow is that part.
//
// A mut borrow in a value ties what it points at to the value: whoever
// holds the value may store what the value holds through that borrow.
// So where a value is made or stored into, what each mut borrow in it
// points at takes what the value holds, there and then; no call, no
// Drop and no closure that is later given the value has anything left
// to add.

// An insideOf is a declared type a walk of types is inside of, and those
// around it: a type may hold a slice of itself, and a walk into it ends
// where it meets the type again.
type insideOf struct {
	named *Named
	outer *insideOf
}

// has reports whether the walk is inside n.
func (w *insideOf) has(n *Named) bool {
	for ; w != nil; w = w.outer {
		if w.named == n {
			return true
		}
	}

	return false
}

// regionRoot returns the part of a holder its part path belongs to as
// a value: the holder itself, "", or what the last borrow on the path
// points at, the path up to its last "*".
func regionRoot(path string) string {
	if i := strings.LastIndex(path, "*"); i >= 0 {
		return path[:i+1]
	}

	return ""
}

// regionOf returns where v holds a loan it is given at its part path:
// the root of the value the part is in when that value holds a borrow
// in two parts or more, since they are one region, else the part. A
// holder that stands for a temporary has no type to ask and keeps the
// part.
func regionOf(v *Var, path string) string {
	root := regionRoot(path)
	if root == path {
		return path
	}

	if t := partType(v.typ, root); t != nil && borrowParts(t) > 1 {
		return root
	}

	return path
}

// tiedAt records the tie of the value the part path of v is in, a
// starred path as v holds it, when the value holds a mut borrow of a
// value that holds a borrow (tied).
func (m *formBorrows) tiedAt(v *Var, path string, pos token.Pos) {
	root := regionRoot(path)
	if t := partType(v.typ, root); t != nil && ties(t) {
		m.tied(v, root, t, pos)
	}
}

// ties reports whether a value of type t ties what a mut borrow in it
// points at to itself: it holds a mut borrow of a value that holds a
// borrow, and a borrow beside it to store there. A mut borrow alone,
// bare or in a struct of its own, has nothing beside it.
func ties(t Type) bool {
	return reachesBorrow(t, nil) && borrowsIn(t, nil) > 1
}

// borrowsIn counts the borrows a value of type t holds itself, behind
// no borrow, up to two: a slice or an array of a type that holds one
// holds as many as it has elements.
func borrowsIn(t Type, inside *insideOf) int {
	if !holdsBorrow(t) {
		return 0
	}

	count := 0
	switch t := t.(type) {
	case *Ref:
		return 1
	case *Slice:
		return 2
	case *Array:
		return 2
	case *Option:
		return borrowsIn(t.elem, inside)
	case *Result:
		count = borrowsIn(t.val, inside) + borrowsIn(t.err, inside)
	case *Tuple:
		for _, e := range t.elems {
			count += borrowsIn(e, inside)
		}
	case *Struct:
		for _, fld := range t.fields {
			count += borrowsIn(fld.typ, inside)
		}
	case *Enum:
		for _, v := range t.variants {
			for _, fld := range v.fields {
				count += borrowsIn(fld.typ, inside)
			}
		}
	case *Named:
		if !inside.has(t) {
			count = borrowsIn(t.Underlying(), &insideOf{t, inside})
		}
	}

	return min(count, 2)
}

// tied records that the value of type t at the part root of v was given
// a borrow here: what each mut borrow in it points at takes what the
// value holds, as a store of it through that borrow would give it, and
// passes it on through the mut borrows it holds in turn, which the
// value holds beside its own.
func (m *formBorrows) tied(v *Var, root string, t Type, pos token.Pos) {
	c := m.checker
	borrowPaths(t, "", func(path string, mut bool) {
		if !mut || !reachesBorrow(partType(t, path), nil) {
			return
		}

		at := joinPath(root, path)
		behind := joinPath(at, "*")
		c.flowCopyOf(flowCopy{to: v, from: v, path: root, toPath: behind, flat: true, taken: true, pos: pos})
		c.flowCopyOf(flowCopy{to: v, from: v, path: regionOf(v, behind), toPath: at, through: true, taken: true, pos: pos})
	})
}

// borrowParts counts the parts of a value of type t that hold a borrow,
// as borrowPaths lists them: each struct field on its own, the whole of
// anything else.
func borrowParts(t Type) int {
	switch u := t.(type) {
	case *Named:
		if !holdsBorrow(u) {
			return 0
		}

		return borrowParts(u.Underlying())
	case *Struct:
		parts := 0
		for _, fld := range u.fields {
			parts += borrowParts(fld.typ)
		}

		return parts
	}

	if holdsBorrow(t) {
		return 1
	}

	return 0
}

// reachesBorrow reports whether a value of type t holds a mut borrow of
// a value that holds a borrow, found through the slices, arrays,
// options, results, tuples, structs and enums it is in, and through no
// borrow: through it a store reaches a value this one does not own.
func reachesBorrow(t Type, inside *insideOf) bool {
	if !HoldsMutBorrow(t) {
		return false
	}

	switch t := t.(type) {
	case *Ref:
		return holdsBorrow(t.elem)
	case *Slice:
		return reachesBorrow(t.elem, inside)
	case *Array:
		return reachesBorrow(t.elem, inside)
	case *Option:
		return reachesBorrow(t.elem, inside)
	case *Result:
		return reachesBorrow(t.val, inside) || reachesBorrow(t.err, inside)
	case *Tuple:
		for _, e := range t.elems {
			if reachesBorrow(e, inside) {
				return true
			}
		}
	case *Struct:
		for _, fld := range t.fields {
			if reachesBorrow(fld.typ, inside) {
				return true
			}
		}
	case *Enum:
		for _, v := range t.variants {
			for _, fld := range v.fields {
				if reachesBorrow(fld.typ, inside) {
					return true
				}
			}
		}
	case *Named:
		return !inside.has(t) && reachesBorrow(t.Underlying(), &insideOf{t, inside})
	}

	return false
}
