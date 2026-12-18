// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/scanner"
)

// Functions that find what requires a value to be of a type: the parameter
// it is given to, the result of the function that returns it, or the
// declaration of the variable or the field it is stored in.

// An asker is the part of the program that requires a value of some type.
type asker struct {
	words string         // the beginning of a sentence that a type completes: "take takes", "n is"
	marks []scanner.Mark // where the type is written
}

// askerOf returns what requires the value e to be of type t. what is the
// role of e as the one-line message names it: an argument, a return, a
// declaration.
func (c *Checker) askerOf(e ast.Expr, t Type, what string) asker {
	path := c.around(e)
	var outer ast.Node
	if len(path) > 1 {
		outer = path[len(path)-2]
	}

	switch {
	case what == roleReturn:
		decl, results := c.functionOf(e)
		a := asker{words: "the function returns"}
		if decl != nil && decl.Name != nil && len(results) > 0 && len(decl.Results) > 0 && results[0] == decl.Results[0] {
			a.words = decl.Name.Name + " returns"
		}

		if len(results) == 1 {
			a.marks = []scanner.Mark{c.markOn(results[0], a.words+" "+aType(t))}
		}

		return a
	case what == roleArgument:
		call, i := c.givenTo(e)
		if call == nil {
			break
		}

		who, fn := c.called(call)
		a := asker{words: who + " takes"}
		if p := c.parameterAt(fn, i); p != nil {
			a.marks = []scanner.Mark{c.markParameter(p, p.Name.Name+" is "+aType(t))}
		}

		return a
	case what == roleDeclaration:
		for _, n := range path {
			if d, ok := n.(*ast.VarDecl); ok && d.Type != nil && len(d.Names) > 0 {
				name := d.Names[0].Name
				return asker{words: name + " is", marks: []scanner.Mark{c.markOn(d.Type, name+" is declared "+aType(t))}}
			}
		}
	case what == roleCondition:
		if _, loop := outer.(*ast.ForStmt); loop {
			return asker{words: "for needs"}
		}

		return asker{words: "if needs"}
	case what == roleAssignment:
		if s, ok := outer.(*ast.AssignStmt); ok && len(s.Lhs) == len(s.Rhs) {
			return c.assigned(s, e, t)
		}
	case what == roleDefault:
		if name, declared := defaulted(path, e); name != nil {
			return asker{words: "the default of " + name.Name + " is", marks: []scanner.Mark{c.markOn(declared, name.Name+" is declared "+aType(t))}}
		}

		return asker{words: "a field's default is"}
	case strings.HasPrefix(what, roleField):
		return asker{words: what + " is", marks: c.fieldMarks(path, what[len(roleField):], t)}
	}

	return asker{words: "the " + strings.TrimPrefix(what, "the ") + " is"}
}

// assigned returns the asker for e, a value that the assignment s gives to
// a variable or place of type t.
func (c *Checker) assigned(s *ast.AssignStmt, e ast.Expr, t Type) asker {
	for i, rhs := range s.Rhs {
		if rhs != e {
			continue
		}

		a := asker{words: named(s.Lhs[i]) + " is"}
		if id, ok := s.Lhs[i].(*ast.Ident); ok {
			if v, ok := c.refersTo(id).(*Var); ok && c.position(v.pos).IsValid() {
				a.marks = []scanner.Mark{c.markOf(v.pos, id.Name+" is "+aType(t)+" since here")}
			}
		}

		return a
	}

	return asker{words: "the place is"}
}

// defaulted returns the name of the field that e is the default of, and
// the type the field is declared with. path leads to e from the
// declaration of the field's struct. It returns nil when e is no default
// of a field of that struct.
func defaulted(path []ast.Node, e ast.Expr) (*ast.Ident, ast.Type) {
	if len(path) == 0 {
		return nil, nil
	}

	d, ok := path[0].(*ast.TypeDecl)
	if !ok {
		return nil, nil
	}

	st, ok := d.Def.(*ast.StructType)
	if !ok {
		return nil, nil
	}

	for _, field := range st.Fields {
		if field.Defaults == nil {
			continue
		}

		if i := slices.Index(field.Defaults.Values, e); i >= 0 && i < len(field.Names) {
			return field.Names[i], field.Type
		}
	}

	return nil, nil
}

// fieldMarks returns a mark on the declaration of the field called name,
// in the struct that the innermost literal in path builds. It returns nil
// when the struct is not declared in the package.
func (c *Checker) fieldMarks(path []ast.Node, name string, t Type) []scanner.Mark {
	for i := len(path) - 1; i >= 0; i-- {
		lit, ok := path[i].(*ast.CompositeLit)
		if !ok {
			continue
		}

		nt, ok := lit.Type.(*ast.NamedType)
		if !ok || nt.Pkg != nil {
			return nil
		}

		if f := c.fieldDeclared(nt.Name.Name, name); f != nil {
			return []scanner.Mark{c.markOf(f.NamePos, name+" is "+aType(t))}
		}

		return nil
	}

	return nil
}

// fieldDeclared returns the identifier that declares the field name in the
// struct owner, or nil when the package declares no such field.
func (c *Checker) fieldDeclared(owner, name string) *ast.Ident {
	for _, f := range c.syntax {
		for _, d := range f.Decls {
			d, ok := d.(*ast.TypeDecl)
			if !ok || d.Name == nil || d.Name.Name != owner {
				continue
			}

			st, ok := d.Def.(*ast.StructType)
			if !ok {
				return nil
			}

			for _, field := range st.Fields {
				for _, id := range field.Names {
					if id.Name == name {
						return id
					}
				}
			}
		}
	}

	return nil
}
