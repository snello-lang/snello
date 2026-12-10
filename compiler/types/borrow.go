// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// The rules of borrowing, which the pass over regions (regionform.go)
// decides. A borrow is created by ref or mut on a place, by a method on
// its receiver, by a parameter that lends, by a pattern matched through a
// borrow, and by ?? on a borrowed option; it is held by the variable it
// is bound to, or by a field or element of it, and lives while some path
// from where it is reaches a use of its holder. Any number of ref borrows
// of a place may be live together, or one mut; while a place is lent the
// owner may not assign to it, move it or drop it, and while it is lent
// mut nothing else may read it.

// static reports whether e is a literal or a constant of the language,
// this package's or another's, time.TimeOnly, whose value outlives
// every statement; a shape's length, [N]E's N, lives in its frame.
func (c *Checker) static(e ast.Expr) bool {
	switch e := unparen(e).(type) {
	case *ast.BasicLit:
		return true
	case *ast.Ident:
		return isLanguageConstant(c.refersTo(e))
	case *ast.SelectorExpr:
		return isLanguageConstant(c.named(e))
	}

	return false
}

// temporaryText names the temporary e for a message: an if's or a
// match's value by the construct, since its text is its branches, and
// any other by its text.
func temporaryText(e ast.Expr) string {
	switch unparen(e).(type) {
	case *ast.IfExpr:
		return "the if's value"
	case *ast.MatchExpr:
		return "the match's value"
	case *ast.CoalesceExpr:
		return "the ??'s value"
	}

	return exprText(e)
}

// accessPos is the position an access to the place e is reported at:
// the place behind any * and parentheses, where the operand was read,
// so that the read and the write of *p = v are seen as one access.
func accessPos(e ast.Expr) token.Pos {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.UnaryExpr:
			if x.Op != token.MUL {
				return e.Pos()
			}

			e = x.X
		default:
			return e.Pos()
		}
	}
}

func unparen(e ast.Expr) ast.Expr {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			return e
		}

		e = p.X
	}
}

// eachBranch calls f with each expression the value of e is chosen
// from at run time, and reports whether e is such a choice: both sides
// of x ?? y, and the value of each branch of an if or match expression,
// the expression a branch's block ends with. A side that leaves, ??
// return, gives none. It allocates nothing.
func eachBranch(e ast.Expr, f func(ast.Expr)) bool {
	yield := func(n ast.Node) {
		if v := valueOf(n); v != nil {
			f(v)
		}
	}

	switch x := unparen(e).(type) {
	case *ast.CoalesceExpr:
		f(x.X)
		yield(x.Else)
	case *ast.IfExpr:
		for x != nil {
			yield(x.Then)
			els, chained := x.Else.(*ast.IfExpr)
			if !chained {
				yield(x.Else)
			}

			x = els
		}
	case *ast.MatchExpr:
		for _, arm := range x.Arms {
			yield(arm.Body)
		}
	default:
		return false
	}

	return true
}

// valueOf returns the expression a branch yields: the branch itself
// when it is one, or the expression its block ends with; nil for none.
func valueOf(n ast.Node) ast.Expr {
	switch n := n.(type) {
	case *ast.BlockStmt:
		if len(n.List) > 0 {
			if s, ok := n.List[len(n.List)-1].(*ast.ExprStmt); ok {
				return s.X
			}
		}
	case ast.Expr:
		return n
	}

	return nil
}

// borrowIn reports whether a value of type t is or carries a borrow,
// and whether any borrow it carries is mut: a ref or mut, an option,
// result, array or slice of one, a tuple holding one, or a struct or
// enum with such a field, which is a borrow itself; the kinds
// holdsBorrow looks into. A value with a ref in one part and a mut in
// another carries a mut borrow, whichever is written first.
func borrowIn(t Type) (mut, ok bool) {
	held := heldBy(t, nil)
	return held == heldMut, held >= heldRef
}

// throughWhat names what a ref borrow was reached through, for a
// message: the method's receiver, or a borrow.
func (c *Checker) throughWhat(e ast.Expr) string {
	if p, kind := c.placeOf(e); kind != notPlace && c.recv != nil && c.recv == p.v {
		return "receiver"
	}

	return "borrow"
}
