// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// A value crosses a task boundary when a spawn captures it, a send puts
// it on a channel, or a receive takes it off one. It may cross when its
// type is Send: no other task can reach the memory it owns, so the task
// that receives it owns it alone and frees it alone. Send is computed
// from structure and never declared: numbers, bool, strings and
// channel handles are Send; a struct, enum, tuple, option or result is
// Send when every part is; a slice, array, map or owned pointer when
// its element is; a borrow never, as it points into a frame of the
// task that made it; a trait used as a type only when the trait refines
// Send, since the type behind it is not known; a type parameter only
// when bounded by Send. The standard library's local, a field that
// holds nothing, is the one predeclared type that is not Send: a type
// with such a field stays in its task, which is how rc.Rc, whose count
// is not atomic, says so.
//
// Nothing in Snello changes a value through a shared ref except under a
// lock, so safe to share between tasks and safe to send are one
// property, and there is no second one beside Send.

// staysInTask is the reason a local field gives; the exported declared
// type holding the field, directly or through unexported ones, takes
// it over under its own name, since that is the type the program sees:
// rc.Rc, not the cell inside it.
const staysInTask = "it stays in its task"

// IsSend reports whether a value of type t may cross a task boundary.
func IsSend(t Type) bool {
	return NotSend(t) == ""
}

// NotSend says why a value of type t cannot cross a task boundary, for
// an error message, or "" when it can: the part of t that is a borrow,
// the trait that does not refine Send, the type parameter not bounded
// by it, or the declared type that stays in its task. A type holding
// one of those is answered for by the part, so that the message names
// what the program must change: rc.Rc<Node> stays in its task, not the
// struct holding it.
func NotSend(t Type) string {
	why := new(sendWalk).notSend(t)
	if n, ok := t.(*Named); ok && why == staysInTask {
		return n.String() + " stays in its task" // unexported, asked for directly
	}

	return why
}

// A sendWalk is one asking of whether a type is Send: the declared types
// answered yes in it, in the order they were met.
type sendWalk struct {
	yes []*Named
}

// notSend walks t for the first part that is not Send.
func (w *sendWalk) notSend(t Type) string {
	switch t := t.(type) {
	case *Basic:
		if t.kind == Local {
			return staysInTask
		}
	case *Ref:
		return t.String() + " is a borrow"
	case *Pointer:
		return w.notSend(t.elem)
	case *Slice:
		return w.notSend(t.elem)
	case *Array:
		return w.notSend(t.elem)
	case *Option:
		return w.notSend(t.elem)
	case *Result:
		return w.firstNotSend(t.val, t.err)
	case *Map:
		return w.firstNotSend(t.key, t.value)
	case *Tuple:
		return w.firstNotSend(t.elems...)
	case *Struct:
		return w.firstNotSendField(t.fields)
	case *Enum:
		for _, v := range t.variants {
			if why := w.firstNotSendField(v.fields); why != "" {
				return why
			}
		}
	case *Named:
		return w.declared(t)
	case *TypeParam:
		if !t.HasBound(SendTrait) {
			return t.String() + " is not bounded by Send"
		}
	case *Trait:
		if !t.Refines(SendTrait) {
			return t.String() + " does not refine Send"
		}
	}

	return ""
}

// declared is notSend for a declared type, which keeps its answer, with
// its reason. A declaration that reaches itself through a pointer is
// asked about itself while its answer is being computed; it counts as
// Send there, so the recursion ends and the other fields decide. A type
// answered yes since may have leaned on that, so when the answer is no,
// those are asked again when they are next met. A no leans on nothing
// and stands. A type not yet resolved answers Send and keeps nothing:
// the question is asked once the declarations are resolved, as the
// bound checks ask theirs, and a check at a type's formation waits as
// storable does.
func (w *sendWalk) declared(n *Named) string {
	if n.sendState != copyUnknown || n.Underlying() == nil {
		return n.sendWhy
	}

	at := len(w.yes)
	w.yes = append(w.yes, n)
	n.sendState = copyYes // provisional, so that a cycle back to n ends here
	why := w.notSend(n.underlying)
	if why == "" {
		return ""
	}

	for _, m := range w.yes[at:] {
		m.sendState = copyUnknown
	}

	w.yes = w.yes[:at]
	if why == staysInTask && ast.IsExported(n.obj.name) {
		why = n.String() + " stays in its task"
	}

	n.sendState, n.sendWhy = copyNo, why
	return why
}

func (w *sendWalk) firstNotSend(ts ...Type) string {
	for _, t := range ts {
		if why := w.notSend(t); why != "" {
			return why
		}
	}

	return ""
}

func (w *sendWalk) firstNotSendField(vs []*Var) string {
	for _, v := range vs {
		if why := w.notSend(v.typ); why != "" {
			return why
		}
	}

	return ""
}

// checkHeld refuses a type of the standard library that has a Drop and
// may go to another task when a type parameter of it may not. Such a
// type frees values it reaches by an address, a plain int, so the
// fields Send is computed from say nothing of them: without a word a
// Deque of rc.Rc would go to another task. A field of an array of no
// pointers, elemType [0]*T, says what the address leads to and takes no
// memory. A parameter bounded by Send needs none, since every value of
// it may go; nor does a length, which is no value. A program has no
// value behind an address, so its types are not asked. A type is
// refused once, with every parameter its fields leave out.
func (c *Checker) checkHeld(f *ast.File) {
	for i, d := range f.Decls {
		if _, ok := d.(*ast.TypeDecl); !ok {
			continue
		}

		n, ok := c.objs[i].(*TypeName).typ.(*Named)
		if !ok || !n.Implements(DropTrait) {
			continue
		}

		var params, fields []string
		pos := token.NoPos // the first parameter left out
		for _, p := range n.tparams {
			if p.length || p.HasBound(SendTrait) || n.staysWith(p) {
				continue
			}

			if params == nil {
				pos = p.obj.pos
			}

			params = append(params, p.obj.name)
			fields = append(fields, "a field of type [0]*"+p.obj.name)
		}

		if params == nil {
			continue
		}

		held := strings.Join(params, " or ")
		detail := &scanner.Detail{
			Head:   n.obj.name + " has a Drop, and no field says that it holds " + held,
			Why:    "it could go to another task when " + held + " may not",
			Advice: "add " + strings.Join(fields, " and ") + " beside the int that holds the address",
			Marks:  []scanner.Mark{c.markOf(n.Method("Drop").pos, "frees what "+n.obj.name+" holds")},
		}
		c.errorDetail(pos, detail.Head+": "+detail.Why+"; "+detail.Advice, detail)
	}
}

// staysWith reports whether a value of the generic type n stays in its
// task when a value of its type parameter p must, with its other
// parameters read as int, which may go.
func (n *Named) staysWith(p *TypeParam) bool {
	others := make(map[*TypeParam]Type, len(n.tparams))
	for _, q := range n.tparams {
		if q != p && !q.length {
			others[q] = Typ[Int]
		}
	}

	return !IsSend(subst(n, others))
}
