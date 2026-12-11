// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// mapKey is the part of a path that names a key of a map, which a store
// to an entry gives it.
const mapKey = "[]k"

// Places: what an operand names, its type and the borrows on the way to
// it, and what a borrow of a place and a value given to one relate.

// A throughBorrow is a borrow a place is reached through.
type throughBorrow struct {
	region region
	mut    bool
}

// A reachedPlace is a place with the type of what is there and the
// borrows on the way to it, the outermost first.
type reachedPlace struct {
	place   regionPlace
	typ     regioned
	through []throughBorrow
	known   bool     // the type there is known
	whole   regioned // when it is not, what the place is a part of: a type parameter's value taken as the type an arm says it has
}

// place follows an operand to the place it names, its type, and the
// borrows on the way: a step through a borrow the operand leaves out,
// r.f with r a borrow, is written, so that two names of one place are
// one path.
func (p *regionPass) place(o Operand) reachedPlace {
	n := o.Var
	if o.IsTemp() {
		n = p.temporary(o.Temp)
	}

	r := reachedPlace{place: regionPlace{node: n}, typ: p.nodes[n].resolved(), known: p.nodes[n].typ != nil}
	if o.Path == "" {
		return r
	}

	return p.follow(r, o)
}

// follow takes the place r of a variable or a temporary along the path
// of the operand o.
func (p *regionPass) follow(r reachedPlace, o Operand) reachedPlace {
	first := len(p.throughs)
	var b strings.Builder
	read, whole := 0, true // how much of the operand's path is read, and whether what is written so far is that much of it
	apart := func() {      // a step the operand leaves out comes here: the path is written apart from it
		if whole {
			whole = false
			b.WriteString(strings.TrimSuffix(o.Path[:read], "."))
		}
	}
	add := func(part string) {
		if whole {
			return
		}

		if b.Len() > 0 {
			b.WriteByte('.')
		}

		b.WriteString(part)
	}
	behind := func() { // through the borrow or the pointer what is there is
		if to, lasts, mut, ok := r.typ.target(); ok {
			p.throughs = append(p.throughs, throughBorrow{lasts, mut})
			r.typ = to.resolved()
			add("*")
		} else if ptr, ok := r.typ.typ.(*Pointer); ok {
			r.typ = p.withRegions(ptr.elem, r.typ.env).resolved() // the type is refused when it holds a borrow, which is told of elsewhere
			add("^")
		}
	}
	for path := o.Path; path != ""; {
		read = len(o.Path) - len(path)
		part, rest, _ := strings.Cut(path, ".")
		path = rest
		if part == "*" {
			if !isBorrow(r.typ.typ) {
				apart() // what a pointer reaches is written ^, so that a place it owns is told from one a borrow lends
			}

			behind()
			continue
		}

		for range 2 {
			if t := r.typ.typ; t != nil && (isBorrow(t) || isPointer(t)) {
				apart()
				behind()
			}
		}

		if !r.known {
			add(part)
			continue
		}

		next, ok := regioned{}, false
		switch {
		case part == mapKey:
			next, _, ok = r.typ.entry()
		case part == "[]":
			if next, ok = r.typ.element(); !ok {
				next, ok = r.typ.containerPart()
			}
		case part[0] == '?' && part[1] >= '0' && part[1] <= '9': // a tuple's element
			next, ok = r.typ.tupleElement(partIndex(part))
		case part[0] == '?': // a variant, whose field's index is the next part
			var index string
			index, path, _ = strings.Cut(path, ".")
			next, ok = r.typ.variantPart(part[1:], partIndex(index))
			part += "." + index
		default:
			if next, ok = r.typ.field(part); !ok { // a field after an option is its value's
				if inner, some := r.typ.variantPart(SomeVariant.name, 0); some {
					next, ok = inner.field(part)
				}
			}
		}

		add(part)
		if ok {
			r.typ = next.resolved()
		} else {
			r.whole, r.typ, r.known = r.typ, regioned{}, false
		}
	}

	r.place.path = o.Path
	if !whole {
		r.place.path = b.String()
	}

	r.through = p.throughs[first:len(p.throughs):len(p.throughs)]
	return r
}

func isPointer(t Type) bool {
	_, ok := t.(*Pointer)
	return ok
}

// containerPart is the value of a map's entry, or the byte of a string.
func (r regioned) containerPart() (regioned, bool) {
	if r.typ == nil {
		return regioned{}, false
	}

	switch t := r.typ.Underlying().(type) {
	case *Map:
		_, value, ok := r.entry()
		return value, ok
	case *Basic:
		if t.kind == String {
			return regioned{typ: Typ[Uint8]}, true
		}
	}

	return regioned{}, false
}

// partIndex is the number in the part of a path that names an element of
// a tuple or a field of a variant, ?12.
func partIndex(part string) int {
	i, err := strconv.Atoi(strings.TrimPrefix(part, "?"))
	if err != nil {
		return -1
	}

	return i
}

// tupleElement is the i-th element of a tuple.
func (r regioned) tupleElement(i int) (regioned, bool) {
	r = r.underlying()
	t, ok := r.typ.(*Tuple)
	if !ok || i < 0 || i >= len(t.elems) {
		return regioned{}, false
	}

	skip := 0
	for _, e := range t.elems[:i] {
		skip += regionCount(e, r.env)
	}

	return r.part(t.elems[i], skip), true
}

// borrow makes a loan of the place r, mut when mut says so, into the
// borrow to. A place reached through borrows is lent again: what it
// gives lasts no longer than they do, back to the first ref, whose
// target nothing on the way may change.
func (p *regionPass) borrow(r reachedPlace, to regioned, mut bool, e ast.Expr, pos token.Pos) int {
	into, lasts, _, ok := to.target()
	if !ok {
		return -1
	}

	g := p.fresh()
	loan := regionLoan{place: r.place, region: g, step: p.step(), mut: mut, expr: e, pos: pos}
	loan.quiet = p.lentAgain(r.through, g)
	if n := r.place.node - len(p.form.Vars); n >= 0 && n < len(p.form.Temps) && !strings.Contains(r.place.path, "*") && p.static(n) {
		loan.quiet = true // data of the program, which no statement drops
	}

	p.flow(g, lasts)
	if r.known {
		relateWays(r.typ, into, mut, p.relates)
	} else {
		pour(r.whole, into, p.relates)
	}

	to.outlives(p.relates, p.lends)
	p.loans = append(p.loans, loan)
	return len(p.loans) - 1
}

// lentAgain relates the borrows a place is reached through, the innermost
// last, to the region g of a borrow of it, which lasts no longer than
// they do, back to the first ref; and reports whether there is one,
// whose target nothing on the way may change.
func (p *regionPass) lentAgain(through []throughBorrow, g region) bool {
	for _, b := range slices.Backward(through) {
		p.flow(b.region, g)
		if !b.mut {
			return true
		}
	}

	return false
}

// through steps to what the borrow at r points at, when r is one: a
// borrow of a borrow is a borrow of its target.
func (p *regionPass) throughTo(r reachedPlace) reachedPlace {
	for {
		to, lasts, mut, ok := r.typ.target()
		if !ok {
			return r
		}

		r.through = append(slices.Clone(r.through), throughBorrow{lasts, mut})
		r.typ = to.resolved()
		if r.place.path == "" {
			r.place.path = "*"
		} else {
			r.place.path += ".*"
		}
	}
}

// given relates the operand o where a value of type to is wanted: a
// value of its type, or the place lent where a borrow of it is wanted,
// as a pattern binds a part of a value matched through a borrow. A mut
// borrow read out from behind a borrow lasts no longer than that borrow.
func (p *regionPass) given(o Operand, to regioned, e ast.Expr, pos token.Pos) {
	if o.IsTemp() && o.Temp == NoTemp {
		return
	}

	r := p.place(o)
	if !r.known {
		if into, lasts, _, lent := to.target(); lent { // a part of it, lent
			for i := range r.through {
				p.flow(r.through[i].region, lasts)
			}

			to = into
		}

		pour(r.whole, to, p.relates)
		return
	}

	wanted := to.resolved()
	if b, ok := wanted.typ.(*Ref); ok && !isBorrow(r.typ.typ) {
		if o.IsTemp() && o.Path == "" && regionCount(b.elem, wanted.env) == 0 && p.form.Temps[o.Temp].Type == nil {
			return
		}

		kind := accessRead
		if b.mut {
			kind = accessLent
		}

		p.access(r.place, kind, e, pos)
		p.borrow(r, wanted, b.mut, e, pos)
		return
	}

	p.give(r.typ, to)
	if IsCopy(r.typ.typ) || !r.typ.holdsMut() {
		return // a copy, which no mut borrow has
	}

	for i := len(r.through) - 1; i >= 0; i-- {
		to.everyHeldMut(func(g region) { p.flow(r.through[i].region, g) })
		if !r.through[i].mut {
			break
		}
	}
}

// definedBy returns the regions a value given to the place r gives anew:
// all of its variable's when it is the whole of it, and else those no
// other part of the variable has. None for a place reached through a
// borrow or an element, which the variable holds beside others.
func (p *regionPass) definedBy(o Operand, r reachedPlace) []region {
	whole := p.nodes[r.place.node]
	if r.place.path == "" {
		return whole.regions
	}

	if !r.known || strings.Contains(r.place.path, "*") || strings.Contains(r.place.path, "[]") {
		return nil
	}

	if len(r.typ.regions) == 0 && r.typ.env == nil {
		return nil
	}

	other := map[region]bool{}
	p.beside(whole, o.Path, other)
	return slices.DeleteFunc(slices.Clone(whole.regions), func(g region) bool { return other[g] })
}

// beside adds to other the regions of every part of r but the one at
// path.
func (p *regionPass) beside(r regioned, path string, other map[region]bool) {
	if path == "" {
		return
	}

	add := func(q regioned) { q.every(func(g region) { other[g] = true }) }
	part, rest, _ := strings.Cut(path, ".")
	r = r.resolved()
	if u := r.underlying(); u.typ != nil {
		switch t := u.typ.(type) {
		case *Struct:
			for _, f := range t.fields {
				q, ok := r.field(f.name)
				if !ok {
					continue
				}

				if f.name == part {
					p.beside(q, rest, other)
				} else {
					add(q)
				}
			}

			return
		case *Tuple:
			for i := range t.elems {
				q, _ := u.tupleElement(i)
				if i == partIndex(part) {
					p.beside(q, rest, other)
				} else {
					add(q)
				}
			}

			return
		}
	}

	add(r)
}
