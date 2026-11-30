// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// An Init is how a package variable gets its value, which every module
// that names the variable reads alike: the module of the package that
// declares it, which defines it, and a program's, which names it as
// its declaration or through the function that makes it.
type Init uint8

// The ways a package variable gets its value.
const (
	// InitNone is a variable declared with no value: in a program's
	// file the zero of its type, and in a package a variable the
	// runtime or the package's C side defines.
	InitNone Init = iota

	// InitStatic is a value the binary holds as it is, which no code
	// makes: a literal number, boolean or string, or an array or a
	// struct of such.
	InitStatic

	// InitMade is a value computed the first time the variable is used.
	InitMade
)

// Init returns how the package variable v of p gets its value.
func (p *Package) Init(v *Var) Init { return p.inits[v] }

// noteInits records how each variable of the package's declaration d
// gets its value, once the values are checked: several names one call
// gives values to make theirs on first use.
func (c *Checker) noteInits(d *ast.VarDecl) {
	for i, name := range d.Names {
		v, ok := c.pkg.scope.Lookup(name.Name).(*Var)
		if !ok {
			continue
		}

		init := InitMade
		if len(d.Values) == len(d.Names) && c.staticInit(d.Values[i], v.typ) {
			init = InitStatic
		}

		if c.pkg.inits == nil {
			c.pkg.inits = make(map[*Var]Init)
		}

		c.pkg.inits[v] = init
	}
}

// staticInit reports whether x, the value of a package variable of
// type t, is one the binary holds as it is (InitStatic): a literal
// number, boolean or string, or an array literal, whose elements are
// given in order, or a struct literal of such values, a field left out
// taking its default, whose value the checker folded. An expression
// that names a constant is made as any other is.
func (c *Checker) staticInit(x ast.Expr, t Type) bool {
	if v, ok := c.info.Values[x]; ok && v.kind != ConstUnknown {
		return true
	}

	switch x := x.(type) {
	case *ast.BasicLit:
		return true
	case *ast.Ident:
		return x.Name == "true" || x.Name == "false"
	case *ast.UnaryExpr:
		_, ok := x.X.(*ast.BasicLit)
		return ok && x.Op == token.SUB
	case *ast.ParenExpr:
		return c.staticInit(x.X, t)
	case *ast.CompositeLit:
		switch u := t.Underlying().(type) {
		case *Array:
			for _, elt := range x.Elts {
				if !c.staticInit(elt, u.elem) {
					return false
				}
			}

			return true
		case *Struct:
			return c.staticFields(x, u)
		}
	}

	return false
}

// staticFields reports whether the struct literal x of type st gives
// every field a static value, itself or by the field's default.
func (c *Checker) staticFields(x *ast.CompositeLit, st *Struct) bool {
	given := make(map[string]bool, len(x.Elts))
	for _, elt := range x.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			return false
		}

		key, ok := kv.Key.(*ast.Ident)
		if !ok {
			return false
		}

		i := slices.IndexFunc(st.fields, func(f *Var) bool { return f.name == key.Name })
		if i < 0 || !c.staticInit(kv.Value, st.fields[i].typ) {
			return false
		}

		given[key.Name] = true
	}

	for _, f := range st.fields {
		if d := f.Default(); d != nil && !given[f.name] && !c.staticInit(d, f.typ) {
			return false
		}
	}

	return true
}
