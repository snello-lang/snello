// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"errors"
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// literal types a literal by the type its context asks for: an integer
// literal is whatever numeric type is expected, else int; a float is
// f64 unless a float type is expected; a character is any integer type
// expected, else rune; a string is a string type expected, a declared
// one or one a borrow is of, else string. There is no untyped constant arithmetic. An
// integer or a character that the integer type it takes cannot hold is
// refused, as Go refuses a constant that overflows: arithmetic wraps, a
// number written down does not, and one written past its type would be
// another number once compiled. An integer that begins with a zero is
// in base eight, and one with an 8 or a 9 in it is no number of that
// base: it is refused for the digit, which is what is wrong with it,
// and not for its size.
func (c *Checker) literal(lit *ast.BasicLit, expected Type) Type {
	switch lit.Kind {
	case token.INT:
		t := basicExpected(expected, IsNumeric)
		if t == nil {
			t = Typ[Int]
		}

		digits, signed := strings.CutPrefix(lit.Value, "-") // a pattern's negative literal, -1, is one literal
		n, err := strconv.ParseUint(digits, 0, 64)          // base 0 reads 0x, 0b, 0o and _
		if i := strings.IndexAny(digits, "89"); errors.Is(err, strconv.ErrSyntax) && i >= 0 {
			c.errorf(lit.Pos(), "invalid digit '"+digits[i:i+1]+"' in octal literal "+lit.Value)
			return t
		}

		c.holds(lit, n, err != nil, signed, t)
		return t
	case token.FLOAT:
		if t := basicExpected(expected, IsFloat); t != nil {
			return t
		}

		return Typ[Float64]
	case token.CHAR:
		t := basicExpected(expected, IsInteger)
		if t == nil {
			t = aliases[1] // rune
		}

		if len(lit.Value) < len("''") { // a quote alone, in a file that does not parse
			return t
		}

		if r, _, _, err := strconv.UnquoteChar(lit.Value[1:len(lit.Value)-1], '\''); err == nil {
			c.holds(lit, uint64(r), false, false, t)
		}

		return t
	case token.STRING:
		if t := basicExpected(pointee(expected), IsString); t != nil {
			return t // a declared string type, Name, as readily as string: n == "snello", n[1:3] == "ne"
		}

		return Typ[String]
	}

	return Typ[Invalid]
}

// holds reports a literal of magnitude n, or one past 64 bits, that the
// integer type t cannot hold. The literal a minus sign is written
// before, or a pattern's literal signed, is the negative number: -128
// is an i8 and 128 is not, and no unsigned type holds a negative but
// -0. A float type takes any integer.
func (c *Checker) holds(lit *ast.BasicLit, n uint64, huge, signed bool, t Type) {
	b, ok := t.Underlying().(*Basic)
	if !ok || b.info&IsInteger == 0 {
		return
	}

	width := 64
	switch b.kind {
	case Int8, Uint8:
		width = 8
	case Int16, Uint16:
		width = 16
	case Int32, Uint32:
		width = 32
	}

	negative := signed || c.negated == lit
	most := uint64(1)<<(width-1) - 1 // the largest of a signed type
	switch {
	case b.info&IsUnsigned != 0 && negative:
		most = 0
	case b.info&IsUnsigned != 0:
		most = most*2 + 1
	case negative:
		most++ // the smallest's magnitude is one more than the largest
	}

	if !huge && n <= most {
		return
	}

	text := lit.Value
	if negative && !signed {
		text = "-" + text
	}

	c.errorDetail(lit.Pos(), text+" overflows "+t.String(), unfitDetail(text, t))
}

// basicExpected returns expected when its underlying type is a basic
// type with one of the given properties, so a literal takes a declared
// type such as NodeID as readily as int, and Name as readily as string.
func basicExpected(expected Type, info BasicInfo) Type {
	if expected == nil {
		return nil
	}

	if b, ok := expected.Underlying().(*Basic); ok && b.info&info != 0 {
		return expected
	}

	return nil
}

func (c *Checker) tuple(e *ast.TupleExpr, expected Type) operand {
	if len(e.Elts) == 0 {
		return operand{value, Unit, nil, nil}
	}

	var want *Tuple
	if expected != nil {
		want, _ = expected.Underlying().(*Tuple)
	}

	elems := make([]Type, len(e.Elts))
	for i, elt := range e.Elts {
		var hint Type
		if want != nil && i < len(want.elems) {
			hint = want.elems[i]
		}

		op := c.expr(elt, hint)
		c.kept(op, "stored", elt.Pos()) // a tuple holds its elements as a struct holds its fields
		elems[i] = valueType(op)
		switch {
		case isBorrow(op.typ) && (isBorrow(hint) || lends(elt)):
			elems[i] = op.typ // (mut j, 1) holds the borrow, as a name given mut j does, and so does a part a borrow is wanted for
		case hint != nil && op.mode != invalid && !isBorrow(hint) && assignable(op, hint):
			if _, ok := hint.(*Trait); ok {
				c.hide(op.typ, elt.Pos(), "a trait value") // a generic body's value of a type parameter, inside a trait value
			}

			elems[i] = hint // converted to its slot, as a struct field's value is: a chan T to a <-chan T, a value to a trait it implements
		}

	}

	return operand{value, NewTuple(elems...), nil, nil}
}

// lends reports whether e is a ref or a mut of a place, which makes a
// borrow, against a borrow read out of a variable.
func lends(e ast.Expr) bool {
	u, ok := unparen(e).(*ast.UnaryExpr)
	return ok && (u.Op == token.REF || u.Op == token.MUT)
}

// compositeLit checks T{...}. A struct literal names its fields; a
// slice, array or map literal lists its elements, and an element that
// is itself a literal may leave its type out.
func (c *Checker) compositeLit(e *ast.CompositeLit, expected Type) operand {
	if g := c.bareGeneric(e.Type); g != nil {
		return c.genericLit(e, g, expected)
	}

	t := expected
	if e.Type != nil {
		t = c.typ(e.Type)
	}

	if t == nil {
		c.errorf(e.Lbrace, "a composite literal needs a type here")
		c.looseElements(e.Elts)
		return invalidOperand
	}

	if tp, ok := t.(*TypeParam); ok && c.kinds[tp] == "struct" {
		return c.partsLit(e, tp)
	}

	switch u := t.Underlying().(type) {
	case *Struct:
		c.structLit(e, t, u, nil)
	case *Slice:
		c.elements(e.Elts, u.elem)
	case *Array:
		if u.lenParam != nil { // [N]E: a length each instance gives, so no element count is checked here
			return c.lengthArrayLit(e, t, u)
		}

		if int64(len(e.Elts)) > u.len {
			c.errorf(e.Lbrace, "too many elements for "+t.String()+": "+strconv.Itoa(len(e.Elts)))
		}

		c.elements(e.Elts, u.elem) // fewer than the length leaves the rest zero, as in Go, for an element that has one
		c.zeroArray(e, t, u)
	case *Map:
		for _, elt := range e.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				c.errorf(elt.Pos(), "a map literal needs key: value elements")
				c.expr(elt, nil)
				continue
			}

			c.assign(c.expr(kv.Key, u.key), u.key, kv.Key.Pos(), "map key")
			v := c.expr(kv.Value, u.value)
			c.assign(v, u.value, kv.Value.Pos(), "map value")
			c.kept(v, "stored", kv.Value.Pos())
		}
	default:
		if t != Typ[Invalid] {
			c.errorf(e.Lbrace, "cannot build a value of type "+t.String()+" with a composite literal")
		}

		c.looseElements(e.Elts)
		return invalidOperand
	}

	return operand{value, t, nil, nil}
}

// bareGeneric returns the generic struct a composite literal names
// without type arguments, Pair{a: 1, b: 2.0}, whose arguments are
// inferred; or nil.
func (c *Checker) bareGeneric(t ast.Type) *Named {
	n, ok := t.(*ast.NamedType)
	if !ok || n.Pkg != nil || len(n.Args) > 0 {
		return nil
	}

	_, obj := c.scope.LookupParent(n.Name.Name)
	tn, ok := obj.(*TypeName)
	if !ok {
		return nil
	}

	g, ok := tn.typ.(*Named)
	if !ok || g.tparams == nil {
		return nil
	}

	if _, isStruct := g.underlying.(*Struct); !isStruct {
		return nil // namedType reports the missing arguments
	}

	c.recordUse(n.Name, tn)
	return g
}

// genericLit checks a literal of a generic struct written without type
// arguments: they come from the type the context expects, then from
// the field values.
func (c *Checker) genericLit(e *ast.CompositeLit, g *Named, expected Type) operand {
	in := newInference(g.tparams)
	in.unify(g, expected)

	st := g.underlying.(*Struct)
	if !c.keyed(e, g, st) {
		return invalidOperand
	}

	var values []ast.Expr
	var slots []Type
	for _, elt := range e.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if key, ok := kv.Key.(*ast.Ident); ok {
				if f := fieldNamed(st.fields, key.Name); f != nil {
					values = append(values, kv.Value)
					slots = append(slots, f.typ)
				}
			}
		}
	}

	ops := c.evaluate(in, values, slots, func(int, operand) {})
	targs, ok := c.complete(in, g.obj.name, e.Type)
	if !ok {
		return invalidOperand
	}

	t := Instantiate(g, targs)
	c.ownedParts(t, e.Type.Pos())
	done := make(map[ast.Expr]operand, len(values))
	for i, v := range values {
		done[v] = ops[i]
	}

	fields, ok := t.Underlying().(*Struct)
	if !ok { // a declaration refused for growing has no instances, and was reported where it is declared
		return invalidOperand
	}

	c.structLit(e, t, fields, done)
	return operand{value, t, nil, nil}
}

// structLit checks the fields of a struct literal. done holds the
// values already evaluated, and moved, while the struct's type
// arguments were inferred; they are only checked against their field.
func (c *Checker) structLit(e *ast.CompositeLit, t Type, st *Struct, done map[ast.Expr]operand) {
	if c.opaqueLiteral(e, t) || !c.keyed(e, t, st) {
		return
	}

	for i, elt := range e.Elts {
		kv := elt.(*ast.KeyValueExpr)

		key, ok := kv.Key.(*ast.Ident)
		if !ok {
			c.errorf(kv.Key.Pos(), "a struct literal key is a field name")
			c.expr(kv.Value, nil)
			continue
		}

		f := fieldNamed(st.fields, key.Name)
		if f == nil {
			c.errorDetail(key.Pos(), "unknown field "+key.Name, c.unknownFieldDetail(key, t))
			c.expr(kv.Value, nil)
			continue
		}

		if keyedBefore(e.Elts[:i], key.Name) {
			c.errorf(key.Pos(), "duplicate field "+key.Name+" in a "+t.String()+" literal")
			if _, evaluated := done[kv.Value]; !evaluated {
				c.expr(kv.Value, nil)
			}

			continue
		}

		if !c.visible(t, key) {
			c.expr(kv.Value, nil)
			continue
		}

		c.recordUse(key, f)
		v, evaluated := done[kv.Value]
		if evaluated {
			c.fits(v, f.typ, kv.Value.Pos(), "field "+f.name)
		} else {
			v = c.expr(kv.Value, f.typ)
			c.assign(v, f.typ, kv.Value.Pos(), "field "+f.name)
		}

		c.kept(v, "stored", kv.Value.Pos())
	}

	c.zeroFields(e, t, st)
}

// keyedBefore reports whether one of elts, the pairs of a struct
// literal before a key, names the field name. A literal names few
// fields, so a scan costs less than a set.
func keyedBefore(elts []ast.Expr, name string) bool {
	for _, elt := range elts {
		if key, ok := elt.(*ast.KeyValueExpr).Key.(*ast.Ident); ok && key.Name == name {
			return true
		}
	}

	return false
}

// keyed makes every element of a struct literal a key: value pair, and
// reports whether it could. A literal names its fields, Vec3{x: 1, y:
// 2, z: 3}, or gives every field in order, Vec3{1, 2, 3}, as Go
// allows; the positional form is rewritten to the named one, each
// value under the name of its field, so that everything after the
// check sees one shape. Mixing the two, or giving the wrong number of
// values, is reported.
func (c *Checker) keyed(e *ast.CompositeLit, t Type, st *Struct) bool {
	positional := 0
	for _, elt := range e.Elts {
		if _, ok := elt.(*ast.KeyValueExpr); !ok {
			positional++
		}
	}

	if positional == 0 {
		return true
	}

	if positional < len(e.Elts) {
		c.errorf(e.Lbrace, "a struct literal names its fields or gives them all in order, not both")
		c.looseElements(e.Elts)
		return false
	}

	if positional > len(st.fields) || positional < len(st.fields) && !st.defaultsFrom(positional) {
		advice := "give every field, or name the ones it gives"
		if positional > len(st.fields) {
			advice = "give one value for each field"
		}

		rule := "a positional struct literal gives every field: "
		if st.hasDefaults() {
			rule = "a positional struct literal gives every field but the last ones that declare a default: "
		}

		c.errorf(e.Lbrace, rule+t.String()+" has "+plural(len(st.fields), "field")+", not "+strconv.Itoa(positional)+"; "+advice)
		c.looseElements(e.Elts)
		return false
	}

	for i, elt := range e.Elts {
		e.Elts[i] = &ast.KeyValueExpr{Key: &ast.Ident{NamePos: elt.Pos(), Name: st.fields[i].name}, Value: elt}
	}

	return true
}

// looseElements checks the elements of a literal whose type is unknown,
// so their own errors are reported; a bare key is a field name and is
// left alone. The literal's error is reported already, so each element
// is given the invalid type as its context: None, which takes its type
// from the context, is not reported again.
func (c *Checker) looseElements(elts []ast.Expr) {
	for _, elt := range elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if _, isName := kv.Key.(*ast.Ident); !isName {
				c.expr(kv.Key, Typ[Invalid])
			}

			c.expr(kv.Value, Typ[Invalid])
			continue
		}

		c.expr(elt, Typ[Invalid])
	}
}

func (c *Checker) elements(elts []ast.Expr, elem Type) {
	for _, elt := range elts {
		if _, ok := elt.(*ast.KeyValueExpr); ok {
			c.errorf(elt.Pos(), "a slice literal lists its elements without keys")
			continue
		}

		v := c.expr(elt, elem)
		c.assign(v, elem, elt.Pos(), "element")
		c.kept(v, "stored", elt.Pos())
	}
}
