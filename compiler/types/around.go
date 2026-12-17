// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"
	"sort"
	"strconv"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// Functions that find what surrounds a node of the syntax tree: the call it
// is an argument of, the statement and the function that contain it, and
// the declaration of what it names. The details of errors use them. They
// search the tree each time, since nothing about a node's surroundings is
// kept for a program that has no error.

// explainedMost is how many errors are explained from their surroundings.
// The ones after them get a shorter detail, so that the cost of a program
// with thousands of errors stays in proportion to its size.
const explainedMost = 100

// around returns the syntax nodes that enclose n, from the top-level
// declaration down to n itself, which is the last. It returns nil when n
// is in no file of the package, and once explainedMost errors have been
// reported.
func (c *Checker) around(n ast.Node) []ast.Node {
	d := c.declarationAt(n)
	if d == nil {
		return nil
	}

	return pathTo(d, n)
}

// explains reports whether the error reported next is explained from its
// surroundings: not in a check whose errors no one is shown, nor once
// explainedMost have been.
func (c *Checker) explains() bool { return !c.conf.Plain && len(c.errors) < explainedMost }

// declarationAt returns the top-level declaration that contains n, or nil
// in the same cases as around. It finds the declaration by its position,
// so that the others are not searched.
func (c *Checker) declarationAt(n ast.Node) ast.Decl {
	if n == nil || !c.explains() {
		return nil
	}

	pos := n.Pos()
	for i, f := range c.syntax {
		if !c.files[i].Holds(pos) {
			continue
		}

		after := sort.Search(len(f.Decls), func(i int) bool { return f.Decls[i].Pos() > pos })
		if after == 0 {
			return nil
		}

		return f.Decls[after-1]
	}

	return nil
}

// contains reports whether pos is in the top-level declaration d.
func (c *Checker) contains(d ast.Decl, pos token.Position) bool {
	for i, f := range c.syntax {
		at := slices.Index(f.Decls, d)
		if at < 0 || c.files[i].Name() != pos.Filename {
			continue
		}

		from, to := c.files[i].Offset(d.Pos()), c.files[i].Size()
		if at+1 < len(f.Decls) {
			to = c.files[i].Offset(f.Decls[at+1].Pos())
		}

		return pos.Offset >= from && pos.Offset < to
	}

	return false
}

// nodeAt returns the outermost expression that starts at pos, or nil.
func (c *Checker) nodeAt(pos token.Pos) ast.Node {
	d := c.declarationAt(&ast.Ident{NamePos: pos})
	if d == nil {
		return nil
	}

	var found ast.Node
	ast.Inspect(d, func(n ast.Node) bool {
		if e, ok := n.(ast.Expr); ok && found == nil && e.Pos() == pos {
			found = e
		}

		return found == nil
	})

	return found
}

// namedIn returns every identifier of the declaration that contains n.
func (c *Checker) namedIn(n ast.Node) []*ast.Ident {
	d := c.declarationAt(n)
	if d == nil {
		return nil
	}

	var names []*ast.Ident
	ast.Inspect(d, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			names = append(names, id)
		}

		return true
	})

	return names
}

// unused returns the name base, or base with the first number from 2 that
// makes it a name that neither the declaration containing n nor the scope
// of the package uses. A fix that declares a variable takes its name from
// here, so that it hides and changes no variable of the program.
func (c *Checker) unused(n ast.Node, base string) string {
	names := c.namedIn(n)
	for name, i := base, 2; ; name, i = base+strconv.Itoa(i), i+1 {
		used := slices.ContainsFunc(names, func(id *ast.Ident) bool { return id.Name == name })
		if _, declared := c.scope.LookupParent(name); !used && declared == nil && c.pkg.scope.Lookup(name) == nil {
			return name
		}
	}
}

// callsOf returns the calls that the package makes of decl. It returns
// false when there may be others: a call that names a function the same
// way, in a body that is not checked yet, where the name may be a method of
// another type or a variable.
func (c *Checker) callsOf(decl *ast.FuncDecl) ([]*ast.CallExpr, bool) {
	if !c.explains() {
		return nil, false
	}

	function := decl.Recv == nil && decl.Of == nil
	var calls []*ast.CallExpr
	for _, f := range c.syntax {
		for _, d := range f.Decls {
			of, unknown := c.callsIn(d, decl, function)
			if unknown {
				return nil, false
			}

			calls = append(calls, of...)
		}
	}

	return calls, true
}

// callsIn returns the calls of decl in the declaration d, and whether d has
// a call that may be one and that the checker has not typed yet. A call of
// a function, by its bare name, is known all the same when d uses the name
// for nothing else.
func (c *Checker) callsIn(d ast.Decl, decl *ast.FuncDecl, function bool) (calls []*ast.CallExpr, unknown bool) {
	name := decl.Name.Name
	called := make(map[*ast.Ident]bool)
	var untyped []*ast.CallExpr
	ast.Inspect(d, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}

		id := calledName(call)
		if id == nil || id.Name != name {
			return true
		}

		called[id] = true
		_, bare := unparen(call.Fun).(*ast.Ident)
		switch obj := c.info.Uses[id]; {
		case obj != nil && obj.Pos() == decl.Name.NamePos:
			calls = append(calls, call)
		case obj == nil && bare && function:
			untyped = append(untyped, call)
		case obj == nil && (bare || !function):
			unknown = true
		}

		return true
	})

	for _, id := range c.namedIn(d) {
		if len(untyped) > 0 && id.Name == name && !called[id] && id != decl.Name {
			return nil, true
		}
	}

	return append(calls, untyped...), unknown
}

// movableStatement returns the statement that contains e when e may be
// evaluated in a statement of its own before it, with the same effects. It
// returns nil when e is evaluated only on some paths or more than once, in
// an arm, a loop, a closure or the right side of &&, || or ??, and when the
// statement evaluates anything before e that e could change, since it would
// then be read after e. Literals and the names of functions and types are
// always allowed before e. Variables and their fields are allowed only when
// e uses no variable, or is a closure, which does nothing where it is
// written, and then only those that the closure does not name.
func (c *Checker) movableStatement(e ast.Expr) ast.Stmt {
	s := c.statementOf(e)
	if s == nil {
		return nil
	}

	path := c.around(e)
	path = path[slices.Index(path, ast.Node(s)):]
	for i, n := range path[:len(path)-1] {
		inside := path[i+1]
		switch n := n.(type) {
		case *ast.MatchArm, *ast.CommClause, *ast.FuncLit, *ast.ForStmt, *ast.PartsElt:
			return nil
		case *ast.IfStmt:
			if inside != ast.Node(n.Cond) && inside != ast.Node(n.Init) { // an else if
				return nil
			}
		case *ast.IfExpr:
			if inside != ast.Node(n.Cond) {
				return nil
			}
		case *ast.CoalesceExpr:
			if inside != ast.Node(n.X) {
				return nil
			}
		case *ast.BinaryExpr:
			if inside != ast.Node(n.X) && (n.Op == token.LAND || n.Op == token.LOR) {
				return nil
			}
		}
	}

	_, closure := unparen(e).(*ast.FuncLit)
	changes := !closure && c.usesVariable(e) // e may change a variable, under this name or another
	selected := map[*ast.Ident]bool{}        // the names after a dot
	ahead := false                           // something before e runs, may fail, or may be changed by e
	ast.Inspect(s, func(n ast.Node) bool {
		x, ok := n.(ast.Expr)
		if !ok || x.Pos() >= e.Pos() || slices.Contains(path, n) {
			return !ahead
		}

		switch x := x.(type) {
		case *ast.BasicLit, *ast.ParenExpr, *ast.KeyValueExpr:
		case *ast.SelectorExpr:
			selected[x.Sel] = true
		case *ast.Ident:
			ahead = ahead || len(identsOf(e, x.Name)) > 0 || changes && !selected[x] && c.usesVariable(x)
		case *ast.UnaryExpr:
			ahead = ahead || x.Op != token.REF && x.Op != token.MUT
		default:
			ahead = true
		}

		return !ahead
	})

	if ahead {
		return nil
	}

	return s
}

// usesVariable reports whether n names a variable of a function. Fields and
// package variables do not count: a field is reached through the variable
// before its dot, and a package variable never changes. A name that the
// checker has not resolved counts as a variable.
func (c *Checker) usesVariable(n ast.Node) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			found = found || c.usesVariable(n.X)
			return false
		case *ast.Ident:
			switch obj := c.info.Uses[n].(type) {
			case nil:
				found = found || c.info.Defs[n] == nil
			case *Var:
				found = found || !obj.field && !obj.global
			}
		}

		return !found
	})

	return found
}

// givenTo returns the call that e is an argument of, and the argument's
// index, looking through parentheses and through a ref or mut written
// before e. It returns nil when e is not an argument.
func (c *Checker) givenTo(e ast.Expr) (*ast.CallExpr, int) {
	path := c.around(e)
	for i := len(path) - 1; i > 0; i-- {
		switch outer := path[i-1].(type) {
		case *ast.ParenExpr:
		case *ast.UnaryExpr:
			if outer.Op != token.REF && outer.Op != token.MUT {
				return nil, 0
			}
		case *ast.CallExpr:
			for at, arg := range outer.Args {
				if arg == path[i] {
					return outer, at
				}
			}

			return nil, 0
		default:
			return nil, 0
		}
	}

	return nil, 0
}

// statementOf returns the innermost statement that contains n and stands
// directly in a block, so that another statement may be written before it.
// It returns nil when there is none.
func (c *Checker) statementOf(n ast.Node) ast.Stmt {
	path := c.around(n)
	for i := len(path) - 1; i > 0; i-- {
		if _, ok := path[i-1].(*ast.BlockStmt); !ok {
			continue
		}

		if s, ok := path[i].(ast.Stmt); ok {
			return s
		}
	}

	return nil
}

// functionOf returns the function declaration that contains n, or nil, and
// the result types of the innermost function or closure that contains n.
func (c *Checker) functionOf(n ast.Node) (decl *ast.FuncDecl, results []ast.Type) {
	for _, at := range c.around(n) {
		switch at := at.(type) {
		case *ast.FuncDecl:
			decl, results = at, at.Results
		case *ast.FuncLit:
			results = at.Type.Results
		}
	}

	return decl, results
}

// declarationOf returns the declaration of fn, or of the generic function
// fn is an instance of. It returns nil when fn is declared in another
// package.
func (c *Checker) declarationOf(fn *Func) *ast.FuncDecl {
	if fn.origin != nil {
		fn = fn.origin
	}

	for _, f := range c.syntax {
		for _, d := range f.Decls {
			if d, ok := d.(*ast.FuncDecl); ok && d.Name != nil && d.Name.NamePos == fn.pos {
				return d
			}
		}
	}

	return nil
}

// parameterOf returns the parameter or receiver that declares the variable
// v, and the function it belongs to. It returns nil when v is no
// parameter, or is one of another package's functions.
func (c *Checker) parameterOf(v *Var) (*ast.Param, *ast.FuncDecl) {
	for _, f := range c.syntax {
		for _, d := range f.Decls {
			d, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}

			if d.Recv != nil && d.Recv.Name != nil && d.Recv.Name.NamePos == v.pos {
				return d.Recv, d
			}

			for _, p := range d.Params {
				if p.Name != nil && p.Name.NamePos == v.pos {
					return p, d
				}
			}
		}
	}

	return nil, nil
}

// pathTo returns the nodes from root down to n, both included, or nil when
// root does not contain n. ast.Inspect does not report when it leaves a
// node, so each level is found by asking which child contains n.
func pathTo(root, n ast.Node) []ast.Node {
	var path []ast.Node
	for at := root; at != nil; {
		path = append(path, at)
		if at == n {
			return path
		}

		var next ast.Node
		first := true
		ast.Inspect(at, func(child ast.Node) bool {
			if first { // at itself
				first = false
				return true
			}

			if next == nil && holds(child, n) {
				next = child
			}

			return false
		})

		at = next
	}

	return nil
}

// holds reports whether n is root itself or a node inside it.
func holds(root, n ast.Node) bool {
	found := false
	ast.Inspect(root, func(at ast.Node) bool {
		found = found || at == n
		return !found
	})

	return found
}

// identsOf returns the identifiers in n that have the given name.
func identsOf(n ast.Node, name string) []*ast.Ident {
	var found []*ast.Ident
	ast.Inspect(n, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == name {
			found = append(found, id)
		}

		return true
	})

	return found
}
