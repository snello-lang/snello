// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// The details of the errors about borrows: a borrow that outlives its
// owner, a value changed while it is borrowed, and a borrow that a
// function keeps or returns without its signature saying so.

const (
	// keepRule is the reason why a signature says what it keeps.
	keepRule = "a caller reads the signature to know how long what it lends must live"

	// ownerName is the variable a fix declares for a value that had none.
	ownerName = "owner"
)

// growing holds the slice methods that may move the slice's elements to a
// larger allocation.
var growing = map[string]bool{"Push": true, "Insert": true, "Append": true, "Reserve": true}

// accessDone gives each kind of access the word that ends the advice "use
// r for the last time before xs is ...".
var accessDone = [...]string{accessRead: "used", accessLent: "changed", accessWrite: "changed", accessMove: "moved", accessDrop: "dropped"}

// accessDo gives each kind of access the word that begins the advice "use
// it after the loop".
var accessDo = [...]string{accessRead: "use", accessLent: "change", accessWrite: "change", accessMove: "move", accessDrop: "drop"}

// initOf returns the expression that v is initialized with where it is
// declared, or nil when there is none.
func (c *Checker) initOf(v *Var) ast.Expr {
	d := c.declarationAt(&ast.Ident{NamePos: v.pos})
	if d == nil {
		return nil
	}

	var value ast.Expr
	ast.Inspect(d, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			for i, lhs := range n.Lhs {
				if id, ok := lhs.(*ast.Ident); ok && id.NamePos == v.pos && len(n.Lhs) == len(n.Rhs) {
					value = n.Rhs[i]
				}
			}
		case *ast.VarDecl:
			for i, name := range n.Names {
				if name.NamePos == v.pos && len(n.Names) == len(n.Values) {
					value = n.Values[i]
				}
			}
		}

		return value == nil
	})

	return value
}

// grows reports whether e is a slice on which a method of growing is being
// called.
func (c *Checker) grows(e ast.Expr) bool {
	if e == nil {
		return false
	}

	t := c.info.Types[e]
	if t == nil {
		return false
	}

	if _, slice := pointee(t).Underlying().(*Slice); !slice {
		return false
	}

	path := c.around(e)
	if len(path) < 2 {
		return false
	}

	sel, ok := path[len(path)-2].(*ast.SelectorExpr)
	return ok && growing[sel.Sel.Name]
}

// unborrow returns the fixes that make v own a copy instead of a borrow. v
// must be declared as v := ref x. When the value is Copy, the fix removes
// the ref and turns each *v into v; otherwise it clones x. It returns nil
// when the value cannot be copied.
func (c *Checker) unborrow(v *Var) []scanner.Fix {
	value, ok := unparenOrNil(c.initOf(v)).(*ast.UnaryExpr)
	if !ok || value.Op != token.REF || !isBorrow(v.typ) {
		return nil
	}

	t := pointee(v.typ)
	if !IsCopy(t) {
		if !offersClone(t) {
			return nil
		}

		return []scanner.Fix{{Say: "give " + v.name + " a copy, which borrows nothing", Edits: []scanner.Edit{c.rewrite(value, writtenAs(value.X)+".Clone()")}}}
	}

	edits := []scanner.Edit{c.rewrite(value, writtenAs(value.X))}
	ast.Inspect(c.declarationAt(value), func(n ast.Node) bool {
		if star, ok := n.(*ast.UnaryExpr); ok && star.Op == token.MUL {
			if id, ok := star.X.(*ast.Ident); ok && c.info.Uses[id] == Object(v) {
				edits = append(edits, c.rewrite(star, id.Name))
			}
		}

		return true
	})

	return []scanner.Fix{{Say: "copy the " + t.String() + " as it is here, which borrows nothing", Edits: edits}}
}

// temporaryDetail returns the detail of a borrow of e, a value that no
// variable holds, that is still used after e is dropped. pos is the
// error's position, kept says what keeps the borrow ("r keeps"), and when
// says when e is dropped. The fix gives e a name in a statement of its
// own, unless the borrow is returned: no variable of the function lives
// as long as the caller needs.
func (c *Checker) temporaryDetail(e ast.Expr, pos token.Pos, kept, when string, returned bool) *scanner.Detail {
	what := named(e)
	if strings.Contains(ast.Source(e), "...") { // a choice, whose text is long: the if's value
		what = temporaryText(e)
	}

	d := &scanner.Detail{
		Head: kept + " a borrow of " + what + ", which is dropped " + when, Label: "borrowed here",
		Marks: []scanner.Mark{c.markOn(e, "a value that no variable holds")},
	}

	if e.Pos() == pos {
		d.Of, d.Label, d.Marks = writtenAs(e), "a value that no variable holds", nil
	}

	if returned {
		d.Advice = "return the value itself, or a borrow of what the function is given"
		return d
	}

	if s := c.movableStatement(e); s != nil {
		name := c.unused(e, ownerName)
		d.Fixes = []scanner.Fix{{Say: "keep it in a variable", Edits: []scanner.Edit{
			{Pos: c.position(s.Pos()), New: name + " := " + writtenAs(e) + "\n"}, c.rewrite(e, name),
		}}}
	}

	d.Advice = "keep it in a variable that lives as long as what borrows it"
	return d
}

// localReturnDetail returns the detail of a return, at pos, of a borrow of
// the local variable v. The fixes return the value itself, or a copy of
// it. It returns nil when no return statement contains pos.
func (c *Checker) localReturnDetail(v *Var, pos token.Pos) *scanner.Detail {
	returned := c.returnedAt(pos)
	if returned == nil {
		return nil
	}

	decl, results := c.functionOf(returned)
	who := "the function"
	if decl != nil && len(results) > 0 && len(decl.Results) > 0 && results[0] == decl.Results[0] {
		who = decl.Name.Name
	} else if decl != nil {
		who = "the closure"
	}

	d := &scanner.Detail{Head: v.name + " ends with " + who + ", so a borrow of it cannot be returned", Label: "borrows " + v.name}
	if returned.Pos() == pos {
		d.Of = writtenAs(returned)
	}

	d.Advice = "return the value itself, or a borrow of what " + who + " is given"
	d.Marks = []scanner.Mark{c.markOf(v.pos, v.name+" lives until "+who+" returns")}
	if len(results) != 1 {
		return d
	}

	d.Marks = append(d.Marks, c.markOn(results[0], "the result is a borrow"))
	lent, ok := results[0].(*ast.RefType)
	if !ok {
		return d
	}

	own := c.rewrite(results[0], ast.SourceType(lent.Elem))
	if u, ok := unparen(returned).(*ast.UnaryExpr); ok && (u.Op == token.REF || u.Op == token.MUT) {
		d.Fixes = append(d.Fixes, scanner.Fix{Say: "return the " + ast.SourceType(lent.Elem) + " itself", Edits: []scanner.Edit{own, c.rewrite(returned, writtenAs(u.X))}})
		returned = u.X
	} else {
		d.Fixes = append(d.Fixes, scanner.Fix{Say: "return the " + ast.SourceType(lent.Elem) + " itself", Edits: []scanner.Edit{own}})
	}

	d.Fixes = append(d.Fixes, scanner.Fix{Say: "return a copy", Edits: []scanner.Edit{own, {Pos: c.position(returned.Pos()), Old: writtenAs(returned), New: writtenAs(returned) + ".Clone()"}}})
	return d
}

// returnedAt returns the expression of the return statement that contains
// pos, or nil.
func (c *Checker) returnedAt(pos token.Pos) ast.Expr {
	var returned ast.Expr
	path := c.around(c.nodeAt(pos))
	for _, n := range path {
		if s, ok := n.(*ast.ReturnStmt); ok && len(s.Results) == 1 {
			returned = s.Results[0]
		}
	}

	return returned
}

// unkeptDetail returns the detail of a function that keeps or returns a
// borrow of its parameter v without declaring it keep. head is the
// headline, and label says what happens at the error's position. The fix
// adds keep.
func (c *Checker) unkeptDetail(v *Var, head, label string) *scanner.Detail {
	d := &scanner.Detail{Head: head, Label: label, Why: keepRule}
	p, _ := c.parameterOf(v)
	if p == nil {
		d.Marks, d.Write = []scanner.Mark{c.markOf(v.pos, "lent for the call alone")}, marked(v)
		return d
	}

	d.Marks = []scanner.Mark{c.markParameter(p, "lent for the call alone")}
	d.Fixes = []scanner.Fix{{Say: "say that it is kept", Edits: []scanner.Edit{{Pos: c.position(p.Name.Pos()), New: token.KEEP.String() + " "}}}}
	d.Advice = keepFix(v)
	return d
}

// functionNamed returns the name of the function that declares the
// parameter v, or "the function" when v is no parameter of the package.
func (c *Checker) functionNamed(v *Var) string {
	if _, d := c.parameterOf(v); d != nil && d.Name != nil {
		return d.Name.Name
	}

	return "the function"
}

// unchangedDetail returns the detail of a change to e, which is only
// reachable through a ref. verb ends the headline ("Push changes it"), and
// label says what happens to e. The fix turns the ref into a mut, where
// e's variable is declared and in every call that gives it.
func (c *Checker) unchangedDetail(e ast.Expr, verb, label string) *scanner.Detail {
	text := exprText(e)
	d := &scanner.Detail{Head: text + " is lent for reading, and " + verb, Of: writtenAs(e), Label: label}
	v := c.rootOf(e)
	if v == nil { // a call lends it, and no variable of the function
		d.Advice = "get it from a call that lends it with mut, as the guard of a sync.Mutex does"
		return d
	}

	p, decl := c.parameterOf(v)
	if p == nil {
		if value, ok := unparenOrNil(c.initOf(v)).(*ast.UnaryExpr); ok && value.Op == token.REF {
			d.Marks = []scanner.Mark{c.markOn(value, "borrowed for reading")}
			d.Fixes = []scanner.Fix{{Say: "borrow it to change it", Edits: []scanner.Edit{c.rewrite(value, "mut "+writtenAs(value.X))}}}
		}

		d.Advice = "lend it with mut where it is borrowed"
		return d
	}

	d.Marks = []scanner.Mark{c.markOn(p.Type, "lent for reading")}
	lent, ok := p.Type.(*ast.RefType)
	if !ok || lent.Mut {
		return d
	}

	if calls, known := c.lentToCalls(decl, p); known {
		say := "lend " + v.name + " to be changed"
		if len(calls) > 0 {
			say += ", here and where " + decl.Name.Name + " is called"
		}

		lend := c.rewrite(p.Type, "mut "+ast.SourceType(lent.Elem))
		d.Fixes = []scanner.Fix{{Say: say, Edits: append([]scanner.Edit{lend}, calls...)}}
	}

	d.Advice = "take " + v.name + " as mut " + ast.SourceType(lent.Elem) + ", in every declaration of " + decl.Name.Name
	return d
}

// lentToCalls returns the edits that add mut to the argument given for the
// parameter p in each call of decl. A receiver needs no mark at a call. It
// returns false when the calls of decl cannot all be told.
func (c *Checker) lentToCalls(decl *ast.FuncDecl, p *ast.Param) ([]scanner.Edit, bool) {
	at := slices.Index(decl.Params, p)
	if at < 0 { // the receiver
		return nil, true
	}

	calls, known := c.callsOf(decl)
	if !known {
		return nil, false
	}

	var edits []scanner.Edit
	for _, call := range calls {
		if at >= len(call.Args) {
			return nil, false
		}

		arg := call.Args[at]
		if u, ok := unparen(arg).(*ast.UnaryExpr); !ok || u.Op != token.MUT {
			edits = append(edits, c.rewrite(arg, "mut "+writtenAs(withoutRef(arg))))
		}
	}

	return edits, true
}

// taskBorrowDetail returns the detail of a spawned closure that uses v, a
// borrow. The fixes give the task a copy.
func (c *Checker) taskBorrowDetail(v *Var, closure *ast.FuncLit) *scanner.Detail {
	d := &scanner.Detail{Head: "a task cannot use " + v.name + ", which is a borrow", Why: taskRule, Advice: "give the task a copy, or what it needs by value"}
	if uses := c.usesIn(closure, v); len(uses) > 0 {
		d.Marks = append(d.Marks, c.markOn(uses[0], "used in the task"))
	}

	if value := c.initOf(v); value != nil {
		d.Marks = append(d.Marks, c.markOn(value, v.name+" borrows here"))
	} else {
		d.Marks = append(d.Marks, c.markOf(v.pos, "a borrow"))
	}

	d.Fixes = c.unborrow(v)
	if !isMut(v.typ) { // a task that changes a copy would change nothing
		d.Fixes = append(d.Fixes, c.copyInto(closure, v, pointee(v.typ), "give the task a copy")...)
	}

	return d
}

// copyInto returns the fix that clones v, whose value is of type t, in a
// statement before closure and uses the copy inside. say is what the fix
// does. It returns nil when t cannot be cloned, or the closure is not
// written where a statement can go before it.
func (c *Checker) copyInto(closure *ast.FuncLit, v *Var, t Type, say string) []scanner.Fix {
	s := c.movableStatement(closure)
	if s == nil || !offersClone(t) {
		return nil
	}

	name := c.unused(closure, copiedName)
	edits := []scanner.Edit{{Pos: c.position(s.Pos()), New: name + " := " + v.name + ".Clone()\n"}}
	for _, id := range c.usesIn(closure, v) {
		edits = append(edits, c.rewrite(id, name))
	}

	return []scanner.Fix{{Say: say, Edits: edits}}
}

// collisionDetail returns the detail of the access f, which conflicts with
// loan. h is what holds the borrow, holder is its name ("" for a call that
// holds it only while it runs), and taken is where the borrow was made.
func (p *regionPass) collisionDetail(f *regionFault, loan *regionLoan, h regionHolder, holder string, taken token.Pos) *scanner.Detail {
	c := p.checker
	lent := p.placeText(loan.place)
	accessed := p.placeText(f.access.place)
	who, changes, held := holder+" borrows it", holder+" may change it", holder+" borrows "+lent+" here"
	if holder == "" {
		who, changes, held = "it is borrowed", "it is lent to be changed", "borrowed here"
	}

	d := &scanner.Detail{Label: accessLabels[f.access.kind]}
	switch f.access.kind {
	case accessRead:
		d.Head = accessed + " cannot be used while " + changes
		held += ", to change it"
	case accessMove:
		d.Head = accessed + " cannot be moved while " + who
	default:
		d.Head = accessed + " cannot change while " + who
		if c.grows(f.access.expr) {
			d.Label = "may move every element to a larger place"
		}
	}

	d.Marks = []scanner.Mark{c.markOf(taken, held)}
	if h.node >= 0 && h.node < len(p.form.Vars) {
		d.Fixes = c.unborrow(p.form.Vars[h.node])
	}

	switch n := h.node - len(p.form.Vars); {
	case n >= 0 && n < len(p.form.Temps) && p.form.Temps[n].Loop:
		d.Advice = accessDo[f.access.kind] + " " + accessed + " after the loop"
		if f.access.kind == accessWrite || f.access.kind == accessLent {
			d.Advice += ", from what the loop collects"
		}
	case n >= len(p.form.Temps): // the call runs when the function returns
		d.Advice = "do it before the defer, or defer a call that takes a copy"
	case h.node == loan.place.node:
		d.Head, d.Advice = selfBorrowText(accessed, lent, holder, f.access.kind)
	case holder == "":
		d.Advice = "do it in a statement of its own, before or after this one"
	case !h.again:
		d.Advice = "use " + holder + " for the last time before " + accessed + " is " + accessDone[f.access.kind]
	}

	return d
}

// selfBorrowText returns the headline and the advice for an access of kind
// to accessed, a variable that borrows its own data or a part of one.
// holder is the variable and lent is the part it borrows. The headline
// names the variable as what holds the borrow. A move is answered by
// lending the value where it stands. Any other access is answered by
// taking the borrow out of the value, since a borrow kept in the value
// lasts as long as the value is used.
func selfBorrowText(accessed, lent, holder string, kind accessKind) (head, advice string) {
	who, of := "it", "itself"
	switch {
	case accessed == holder:
	case accessed == lent:
		who, of = holder, "it"
	default:
		who, of = holder, lent
	}

	head = accessed + " cannot be " + accessDone[kind] + ": " + who + " holds a borrow of " + of
	if kind == accessMove {
		return head, "lend " + accessed + " where it is needed, and leave it in place"
	}

	return head, "keep an index instead, or keep the borrow in a value of its own beside " + holder
}

// unparenOrNil returns e without the parentheses around it, or nil when e
// is nil.
func unparenOrNil(e ast.Expr) ast.Expr {
	if e == nil {
		return nil
	}

	return unparen(e)
}

// calledName returns the identifier that a call names the function with,
// Push for xs.Push(1), or nil when the function has no name.
func calledName(call *ast.CallExpr) *ast.Ident {
	switch fun := unparen(call.Fun).(type) {
	case *ast.Ident:
		return fun
	case *ast.SelectorExpr:
		return fun.Sel
	}

	return nil
}
