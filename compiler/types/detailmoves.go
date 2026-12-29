// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/scanner"
)

// The details of the errors about moves: a value used after it moved, and
// a value that may not be moved.

const (
	// receiver stands for the index of the argument that is a method's
	// receiver.
	receiver = -1

	// copiedName is the variable a fix declares for the copy that a task
	// or a closure uses.
	copiedName = "copied"

	// taskRule is the reason why a task owns what it uses.
	taskRule = "a task may outlive this function, so it borrows nothing from it"

	// What the fixes of lendOrCopy and giveOrCopy do.
	borrowIt   = "borrow it"
	copyIt     = "copy it"
	giveIt     = "give it the value itself"
	lendCaller = "lend it to the caller"
	copyCaller = "give the caller a copy"
	giveCaller = "give the caller the value itself"
)

// A goal is where a moved value went.
type goal struct {
	who     string        // its name in a sentence: "take", "c", "a task"; "" when it has none
	call    *ast.CallExpr // the call that received the value, or nil
	arg     int           // the index of the argument it was given as, or receiver
	fn      *Func         // the function called, or nil when it is not known
	closure *ast.FuncLit  // the closure that captured the value, or nil
	task    bool          // whether the closure runs in a spawned task
}

// into returns the end of a headline that says where the value went, such
// as " into take". It returns "" when the goal has no name.
func (g goal) into() string {
	if g.who == "" {
		return ""
	}

	return " into " + g.who
}

// goalOf returns where the instruction moved took v, or a part of v.
func (c *Checker) goalOf(v *Var, moved *Instr) goal {
	if moved.Capture {
		return c.closureGoal(v, moved)
	}

	if call, i := c.givenTo(moved.Expr); call != nil {
		g := goal{call: call, arg: i}
		g.who, g.fn = c.called(call)
		return g
	}

	path := c.around(moved.Expr)
	if len(path) > 2 { // the receiver of a method that takes it by value
		if call, ok := path[len(path)-3].(*ast.CallExpr); ok && call.Fun == path[len(path)-2] {
			g := goal{call: call, arg: receiver}
			g.who, g.fn = c.called(call)
			return g
		}
	}

	if len(path) > 1 {
		if _, ok := path[len(path)-2].(*ast.RangeStmt); ok {
			return goal{who: "the loop"}
		}

		if s, ok := path[len(path)-2].(*ast.AssignStmt); ok {
			for i, rhs := range s.Rhs {
				if rhs == moved.Expr && i < len(s.Lhs) {
					return goal{who: exprText(s.Lhs[i])}
				}
			}
		}
	}

	return goal{}
}

// called returns the name of what a call calls, and the function it refers
// to. The function is nil for one the language declares, for a conversion,
// and for a function value.
func (c *Checker) called(call *ast.CallExpr) (string, *Func) {
	name := calledName(call)
	if name == nil {
		return exprText(call.Fun) + "(...)", nil // a conversion, []byte(...), or a value called
	}

	if _, ok := c.info.Uses[name].(*TypeName); ok {
		return name.Name + "(...)", nil
	}

	fn, _ := c.info.Uses[name].(*Func)
	return name.Name, fn
}

// closureGoal returns the goal of v when a closure captured it: the
// outermost closure that uses v and that v is declared outside of, and
// whether a task runs it.
func (c *Checker) closureGoal(v *Var, moved *Instr) goal {
	g := goal{who: "a closure"}
	path := c.around(moved.Expr)
	i := slices.IndexFunc(path, func(n ast.Node) bool {
		lit, ok := n.(*ast.FuncLit)
		return ok && v.pos < lit.Pos()
	})

	if i < 0 {
		return g
	}

	g.closure = path[i].(*ast.FuncLit)
	for ; i > 0; i-- {
		switch outer := path[i-1].(type) {
		case *ast.SpawnStmt, *ast.SpawnExpr:
			g.who, g.task = "a task", true
		case *ast.CallExpr:
			if outer.Fun == path[i] {
				continue
			}
		}

		break
	}

	return g
}

// movedDetail returns the detail of a use of a value after it moved. text
// names the value, which is v or a part of v, and moved is the instruction
// that moved it.
func (c *Checker) movedDetail(text string, v *Var, moved *Instr) *scanner.Detail {
	g := c.goalOf(v, moved)
	d := &scanner.Detail{Head: text + " is used after it was moved" + g.into(), Label: "used here"}
	d.Marks = append(d.Marks, c.takenMark(g, v, moved))
	c.tellGoal(d, g, text, v, moved)
	return d
}

// partlyMovedDetail returns the detail of a use of a whole variable after
// one of its fields moved out of it. whole and part are their names.
func (c *Checker) partlyMovedDetail(whole, part string, v *Var, moved *Instr) *scanner.Detail {
	g := c.goalOf(v, moved)
	d := &scanner.Detail{Head: whole + " is used whole after " + part + " was moved out of it" + g.into(), Label: "used whole here"}
	d.Marks = append(d.Marks, c.takenMark(g, v, moved))
	c.tellGoal(d, g, part, v, moved)
	return d
}

// loopMovedDetail returns the detail of a value that a loop moves in every
// pass, though it is made once, before the loop. text names the value,
// which is v or a part of v.
func (c *Checker) loopMovedDetail(text string, v *Var, moved *Instr) *scanner.Detail {
	g := c.goalOf(v, moved)
	d := &scanner.Detail{Head: text + " is gone after the first pass of the loop", Label: "moved" + g.into() + " here, in every pass"}
	d.Marks = append(d.Marks, scanner.Mark{Pos: c.position(v.pos), Text: "made once, before the loop"})
	c.tellGoal(d, g, text, v, moved)
	return d
}

// takenMark returns the mark on the place where the value moved, which
// says why it moved. For a captured variable, that place is its first use
// in the closure.
func (c *Checker) takenMark(g goal, v *Var, moved *Instr) scanner.Mark {
	if g.closure != nil {
		said := "moved here, since the closure uses it"
		if g.task {
			said = "moved here, since the task uses it"
		}

		if uses := c.usesIn(g.closure, v); len(uses) > 0 {
			return c.markOn(uses[0], said)
		}

		return c.markOf(moved.Pos, said)
	}

	if moved.Expr == nil {
		return c.markOf(moved.Pos, "moved here")
	}

	if t := c.info.Types[moved.Expr]; t != nil {
		why := " is not copied"
		if n, ok := t.(*Named); ok && n.Implements(NoCopyTrait) {
			why = " is NoCopy"
		}

		return c.markOn(moved.Expr, "moved here, since "+aType(t)+why)
	}

	return c.markOn(moved.Expr, "moved here")
}

// usesIn returns each use of v inside closure, in source order.
func (c *Checker) usesIn(closure *ast.FuncLit, v *Var) []*ast.Ident {
	var uses []*ast.Ident
	ast.Inspect(closure, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && c.info.Uses[id] == Object(v) {
			uses = append(uses, id)
		}

		return true
	})

	return uses
}

// tellGoal adds to d the parameter that took the value and the fixes: to
// make that parameter a borrow, or to give it a copy. text names the
// value. Only a plain value is lent instead: what took any other may be
// there to end it, and would no longer.
func (c *Checker) tellGoal(d *scanner.Detail, g goal, text string, v *Var, moved *Instr) {
	if g.closure != nil {
		c.tellClosure(d, g, v)
		return
	}

	if moved.Expr == nil {
		return
	}

	d.Advice = "use " + text + " before it is moved, or make another"
	t := c.info.Types[moved.Expr]
	if p := c.parameterAt(g.fn, g.arg); p != nil {
		d.Marks = append(d.Marks, c.markParameter(p, g.who+" asks for the "+ast.SourceType(p.Type)+" itself, not a borrow"))
		if t != nil && plainValue(t) {
			d.Fixes = append(d.Fixes, scanner.Fix{
				Say: "let " + g.who + " borrow " + text + ", which it only reads", Edits: []scanner.Edit{c.rewrite(p.Type, "ref "+ast.SourceType(p.Type))},
			})
		}
	} else if g.call == nil && g.who != "" {
		d.Fixes = append(d.Fixes, scanner.Fix{Say: borrowIt, Edits: []scanner.Edit{c.rewrite(moved.Expr, "ref "+writtenAs(moved.Expr))}})
	}

	if t == nil || !offersClone(t) {
		return
	}

	say := copyIt
	if g.call != nil {
		say = "give " + g.who + " a copy"
	}

	d.Fixes = append(d.Fixes, scanner.Fix{Say: say, Edits: []scanner.Edit{c.rewrite(moved.Expr, writtenAs(moved.Expr)+".Clone()")}})
}

// parameterAt returns the parameter of fn that receives argument i, or the
// receiver of fn when i is receiver. It returns nil when fn is nil or
// declared in another package, or the parameter is variadic or has no name.
func (c *Checker) parameterAt(fn *Func, i int) *ast.Param {
	if fn == nil {
		return nil
	}

	d := c.declarationOf(fn)
	if d != nil && i == receiver {
		if d.Recv != nil && d.Recv.Name != nil {
			return d.Recv
		}

		return nil
	}

	if d == nil || i >= len(d.Params) || d.Params[i].Name == nil || d.Params[i].Dots.IsValid() {
		return nil
	}

	return d.Params[i]
}

// tellClosure adds to d why a task takes v, and the fix that makes a copy
// before the closure and uses it inside.
func (c *Checker) tellClosure(d *scanner.Detail, g goal, v *Var) {
	who := "closure"
	if g.task {
		d.Why, who = taskRule, "task"
	}

	changes := slices.ContainsFunc(c.captured[g.closure], func(cap capture) bool { return cap.v == v && cap.changes })
	if changes { // in a copy, the changes would be lost
		d.Advice = "use what the " + who + " makes of " + v.name + ": have it return the value, send it on a channel, or keep it in a sync.Mutex"
		return
	}

	d.Advice = "use " + v.name + " before the " + who + " takes it, or give the " + who + " a value of its own"
	d.Fixes = c.copyInto(g.closure, v, v.typ, "give the "+who+" a copy")
}

// outOfDetail returns the detail of e, a value taken from an owner that
// has to keep it. head is the headline, and label says what taking it
// would do. The fixes borrow e or copy it.
func (c *Checker) outOfDetail(e ast.Expr, head, label string) *scanner.Detail {
	d := &scanner.Detail{Head: head, Of: writtenAs(e), Label: label}
	if v := c.rootOf(e); v != nil {
		if p, _ := c.parameterOf(v); p != nil {
			owner := v.name + " is the caller's"
			if !isBorrow(v.typ) {
				owner = v.name + " is declared here"
			}

			d.Marks = append(d.Marks, c.markParameter(p, owner))
		}
	}

	d.Fixes, d.Advice = c.lendOrCopy(e), "borrow it, or take a copy of it"
	return d
}

// tellTaker adds to d the method that is called on e and takes its
// receiver by value, and the fix that makes the receiver a borrow.
func (c *Checker) tellTaker(d *scanner.Detail, e ast.Expr) {
	d.Advice = "take it by value, where it is declared, or lend it on"
	path := c.around(e)
	if len(path) < 2 {
		return
	}

	sel, ok := path[len(path)-2].(*ast.SelectorExpr)
	if !ok {
		return
	}

	fn, _ := c.info.Uses[sel.Sel].(*Func)
	if fn == nil {
		fn = c.methodOf(e, sel.Sel.Name)
	}

	if fn == nil {
		return
	}

	decl := c.declarationOf(fn)
	d.Advice = "call " + sel.Sel.Name + " on a value that is yours to give"
	if decl == nil || decl.Recv == nil || decl.Recv.Name == nil {
		return
	}

	d.Marks = append(d.Marks, c.markParameter(decl.Recv, sel.Sel.Name+" takes it by value"))
	if t := c.info.Types[e]; t != nil && plainValue(t) {
		lend := scanner.Fix{Say: "let " + sel.Sel.Name + " borrow it, which it only reads", Edits: []scanner.Edit{c.rewrite(decl.Recv.Type, "ref "+ast.SourceType(decl.Recv.Type))}}
		d.Fixes = append([]scanner.Fix{lend}, d.Fixes...)
	}
}

// methodOf returns the method called name of the type of e, or nil.
func (c *Checker) methodOf(e ast.Expr, name string) *Func {
	t := c.info.Types[e]
	if t == nil {
		return nil
	}

	n, ok := pointee(t).(*Named)
	if !ok {
		return nil
	}

	return n.Method(name)
}

// rootOf returns the variable that e starts from, u for u.name[0], or nil
// when e does not start from a variable.
func (c *Checker) rootOf(e ast.Expr) *Var {
	id, ok := unparen(baseExpr(e)).(*ast.Ident)
	if !ok {
		return nil
	}

	v, _ := c.refersTo(id).(*Var)
	return v
}

// markParameter returns a mark that covers the parameter p, its name and
// type, and says text.
func (c *Checker) markParameter(p *ast.Param, text string) scanner.Mark {
	return scanner.Mark{Pos: c.position(p.Name.Pos()), Of: p.Name.Name + " " + ast.SourceType(p.Type), Text: text}
}

// lendOrCopy returns two fixes for e, a value that may not be moved: to
// borrow it and to clone it. When e is returned, the first also makes the
// function's result a borrow.
func (c *Checker) lendOrCopy(e ast.Expr) []scanner.Fix {
	lend := scanner.Fix{Say: borrowIt, Edits: []scanner.Edit{c.rewrite(e, "ref "+writtenAs(e))}}
	duplicate := copyIt
	if result, returned := c.returnedAs(e); returned {
		duplicate = copyCaller
		if result != nil {
			lend.Say = lendCaller
			lend.Edits = append(lend.Edits, c.rewrite(result, "ref "+ast.SourceType(result)))
		}
	}

	fixes := []scanner.Fix{lend}
	if t := c.info.Types[e]; t != nil && offersClone(pointee(t)) {
		fixes = append(fixes, scanner.Fix{Say: duplicate, Edits: []scanner.Edit{c.rewrite(e, writtenAs(e)+".Clone()")}})
	}

	return fixes
}

// giveOrCopy returns the fixes for e, which is written as the borrow lent
// where a value of type t is required: to give the value itself, and to
// clone it. When e is returned, the function's result may be made a borrow
// instead. Giving the value moves it, which is right only when nothing
// uses it afterwards, so that fix is marked Moves.
func (c *Checker) giveOrCopy(e ast.Expr, lent *ast.UnaryExpr, t Type) []scanner.Fix {
	place := writtenAs(lent.X)
	fixes := []scanner.Fix{{Say: giveIt, Edits: []scanner.Edit{c.rewrite(e, place)}, Moves: true}}
	duplicate := copyIt
	if result, returned := c.returnedAs(e); returned {
		fixes[0].Say, duplicate = giveCaller, copyCaller
		if result != nil {
			fixes = append(fixes, scanner.Fix{Say: lendCaller, Edits: []scanner.Edit{c.rewrite(result, lent.Op.String()+" "+ast.SourceType(result))}})
		}
	}

	if offersClone(t) {
		fixes = append(fixes, scanner.Fix{Say: duplicate, Edits: []scanner.Edit{c.rewrite(e, place+".Clone()")}})
	}

	return fixes
}

// returnedAs reports whether e is the value of a return statement. It
// also returns the result type of the function, when the function has one
// result and not several.
func (c *Checker) returnedAs(e ast.Expr) (result ast.Type, returned bool) {
	path := c.around(e)
	if len(path) < 2 {
		return nil, false
	}

	if _, ok := path[len(path)-2].(*ast.ReturnStmt); !ok {
		return nil, false
	}

	if _, results := c.functionOf(e); len(results) == 1 {
		result = results[0]
	}

	return result, true
}

// outOfBorrowDetail returns the detail of a move of e, which is only
// borrowed.
func (c *Checker) outOfBorrowDetail(e ast.Expr) *scanner.Detail {
	text := exprText(e)
	root := c.rootOf(e)
	if root == nil || root.name == text {
		d := c.outOfDetail(e, text+" is borrowed, so it cannot be given away", "would take it from its owner")
		c.tellTaker(d, e)
		return d
	}

	label := "would take it out of what " + root.name + " borrows"
	if t := c.info.Types[e]; t != nil {
		label = "would take the " + pointee(t).String() + " out of what " + root.name + " borrows"
	}

	return c.outOfDetail(e, text+" cannot leave "+root.name+", which is borrowed", label)
}

// outOfContainerDetail returns the detail of a move of the element e out
// of its container: a slice, an array or a map.
func (c *Checker) outOfContainerDetail(e ast.Expr, container string) *scanner.Detail {
	return c.outOfDetail(e, exprText(e)+" cannot leave the "+container+" it is in", "would leave a hole in the "+container)
}

// outOfClosureDetail returns the detail of a closure that gives away a
// variable it captured, though it may run more than once. text names the
// variable.
func (c *Checker) outOfClosureDetail(e ast.Expr, text string) *scanner.Detail {
	d := &scanner.Detail{
		Head: text + " cannot leave the closure, which may run more than once", Of: writtenAs(e), Label: "the first run would take it, and leave none for the next",
		Advice: "clone it, or spawn, defer or call the closure where it is written",
	}

	if t := c.info.Types[e]; t != nil && offersClone(t) {
		d.Fixes = []scanner.Fix{{Say: "give away a copy", Edits: []scanner.Edit{c.rewrite(e, writtenAs(e)+".Clone()")}}}
	}

	return d
}

// outOfDropDetail returns the detail of a move of the field e out of
// holder, a value of type t whose Drop method reads its fields.
func (c *Checker) outOfDropDetail(e ast.Expr, holder string, t Type) *scanner.Detail {
	d := &scanner.Detail{
		Head: exprText(e) + " cannot leave " + holder + ", whose Drop reads it", Of: writtenAs(e), Label: "would be gone when " + holder + " is dropped",
		Why: t.String() + " implements Drop, which runs on the whole value when it goes", Fixes: c.lendOrCopy(e),
		Write: "replace(mut " + exprText(e) + ", ...)  to take it and leave another value in its place",
	}

	if n, ok := pointee(t).(*Named); ok && n.obj.pos.IsValid() && n.obj.pkg == c.pkg {
		d.Marks = []scanner.Mark{c.markOf(n.obj.pos, "declared here")}
	}

	return d
}

// outOfPartsDetail returns the detail of a move of e, a field reached by a
// loop over a type's fields.
func (c *Checker) outOfPartsDetail(e ast.Expr, part *ast.PartExpr) *scanner.Detail {
	return &scanner.Detail{
		Head: exprText(e) + " cannot leave " + exprText(part.X), Of: writtenAs(e), Label: "a field of any type, which may have a Drop that reads it",
		Fixes: c.lendOrCopy(e), Advice: "borrow it, or take a copy of it",
	}
}

// outOfTemporaryDetail returns the detail of a move of e, a part of a
// value that no variable holds.
func outOfTemporaryDetail(e ast.Expr) *scanner.Detail {
	made := baseExpr(e)
	return &scanner.Detail{
		Head: exprText(e) + " cannot leave a value that has no name", Of: writtenAs(e), Label: "the rest of it is dropped here",
		Write: "whole := " + exprText(made) + "  and take the part from whole",
	}
}

// plainValue reports whether a value of type t is only data: numbers, text
// and collections of them, so that it makes no difference when it is
// dropped. It is false for a type with a Drop in any part of it, and for
// one that may hold anything: a type parameter, a trait value, a function
// or a channel.
func plainValue(t Type) bool { return plainPart(t, map[*Named]bool{}) }

// plainPart is plainValue for a part of a value. inside holds the declared
// types around it, which may hold themselves.
func plainPart(t Type, inside map[*Named]bool) bool {
	plain := func(v *Var) bool { return plainPart(v.typ, inside) }
	all := func(vars []*Var) bool { return !slices.ContainsFunc(vars, func(v *Var) bool { return !plain(v) }) }
	switch t := t.(type) {
	case *Basic:
		return true
	case *Named:
		if inside[t] {
			return true // decided where it was met first
		}

		inside[t] = true
		return !t.alwaysMoves() && t.Underlying() != nil && plainPart(t.Underlying(), inside)
	case *Struct:
		return all(t.fields)
	case *Enum:
		return !slices.ContainsFunc(t.variants, func(v *Variant) bool { return !all(v.fields) })
	case *Tuple:
		return !slices.ContainsFunc(t.elems, func(e Type) bool { return !plainPart(e, inside) })
	case *Pointer:
		return plainPart(t.elem, inside)
	case *Ref:
		return plainPart(t.elem, inside)
	case *Slice:
		return plainPart(t.elem, inside)
	case *Array:
		return plainPart(t.elem, inside)
	case *Option:
		return plainPart(t.elem, inside)
	case *Result:
		return plainPart(t.val, inside) && plainPart(t.err, inside)
	case *Map:
		return plainPart(t.key, inside) && plainPart(t.value, inside)
	}

	return false
}
