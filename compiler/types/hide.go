// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// A generic body hides no borrow. A body that puts a value of its type
// parameter in a trait value or a closure makes a value whose type no
// longer shows the parameter, so the borrow a type argument would hold
// could leave unseen: that parameter takes no type argument that holds
// a borrow. Nor does one a body matches on, whose arms read a value of it
// as a type that is written without it. What a body hides passes along
// the generic calls it makes, in an argument or as the receiver, and a
// method reached through a bound is the instance's, so an instance of a
// generic type whose methods hide its parameter is checked where it is
// made.

// matchesOn says in a refusal that a body matches on the type parameter,
// whose arms read a value of it as the type each names.
const matchesOn = "matches on the type of,"

// hidesIn says in a refusal where a body puts a value of the parameter,
// or what it passes the parameter to that takes none that holds a borrow.
const hidesIn = "hides in "

// A hiding says where a body puts a value of a type parameter where its
// type no longer shows it, and how.
type hiding struct {
	at  token.Position
	how string // what a refusal says the body does with it: "hides in a trait value", "hides in the call of f" it passes the parameter to, or keptPastLent
}

// A hideEdge is a generic call made in a generic body, or an instance of
// a generic type it makes: the type parameter p of what is called or made
// stands for t, which mentions the body's own, so that what is hidden of
// p the body hides of those.
type hideEdge struct {
	p    *TypeParam
	t    Type
	pos  token.Pos
	what string
}

// A pendingHide is a use whose type argument for p holds a borrow,
// checked against what p's declaration hides once every body is.
type pendingHide struct {
	p    *TypeParam
	arg  Type
	pos  token.Pos
	what string
}

// hide notes that the body being checked puts a value of type t in a
// trait value or a closure, how says which: every type parameter t
// mentions takes no type argument that holds a borrow, since the value
// made would hide it.
func (c *Checker) hide(t Type, pos token.Pos, how string) {
	if !holdsTypeParam(t) {
		return
	}

	walkTypes(t, func(t Type) {
		if p, ok := t.(*TypeParam); ok && p.hidden == nil {
			p.hidden = &hiding{at: c.position(pos), how: hidesIn + how}
		}
	})
}

// hideMatched notes that the body being checked matches on the type
// parameter p at pos: it takes no type argument that holds a borrow,
// however the body is reached, by a call, an operator, a range or a drop.
func (c *Checker) hideMatched(p *TypeParam, pos token.Pos) {
	if p != nil && p.hidden == nil {
		p.hidden = &hiding{at: c.position(pos), how: matchesOn}
	}
}

// recordHideEdge records the generic call e of fn, whose signature in
// the call is inst, when it passes on a type parameter of the body
// making it, in an argument or the receiver: h.Hide() with h of a type
// parameter H passes H on as the Self of Hide's trait.
//
// A type argument the signature does not mention is passed on as any is.
func (c *Checker) recordHideEdge(e *ast.CallExpr, fn *Func, inst *Signature) {
	if !holdsTypeParam(inst) && (inst.recv == nil || !holdsTypeParam(inst.recv.typ)) && !slices.ContainsFunc(c.typeArgsOf(e), holdsTypeParam) {
		return
	}

	decl := genericSig(fn)
	if decl == nil {
		return
	}

	for _, b := range c.bindingsOf(e, decl, inst) {
		if holdsTypeParam(b.arg) {
			c.hideEdges = append(c.hideEdges, hideEdge{b.p, b.arg, e.Lparen, "the call of " + exprText(e.Fun)})
		}
	}
}

// instanceHides checks the instance t, whose arguments hold a borrow,
// against what its declaration's methods hide, once every body is
// checked: a method called through a bound, which no call in a generic
// body names, may put a value of the type's parameter in a trait value
// or a closure. What the methods hide of an instance a generic body
// makes, the body hides of its own type parameters.
func (c *Checker) instanceHides(t *Named, pos token.Pos) {
	for i, a := range t.targs[:min(len(t.targs), len(t.orig.tparams))] {
		c.givesHidden(t.orig.tparams[i], a, pos, t.orig.obj.name)
	}
}

// implHides checks the type n, which lists the trait listed at pos, against
// what the default methods it inherits hide, once every body is checked:
// a range, a bound of another trait and a method value reach one without
// naming it. The default is checked once, for every type argument of its
// trait and for Self, which n's declaration gives.
func (c *Checker) implHides(n *Named, listed *Trait, pos token.Pos) {
	for t := range listed.lineage() {
		decl := t.origin()
		if !slices.ContainsFunc(decl.defaults, func(m *Func) bool { return inherits(n, m) }) {
			continue
		}

		c.givesHidden(decl.self, n, pos, decl.obj.name)
		if t != decl {
			for i, a := range traitArgs(t) {
				c.givesHidden(decl.tparams[i], a, pos, decl.obj.name)
			}
		}
	}
}

// inherits reports whether the type n takes the trait's default method m
// as it is, and declares none of that name.
func inherits(n *Named, m *Func) bool {
	have := n.Method(m.name)
	return have == nil || have.Origin() == m.Origin()
}

// givesHidden records that what is declared as what gives its type
// parameter p the type a: one that holds a borrow is asked about once
// every body is checked, and one that mentions a type parameter hides of
// it what is hidden of p.
func (c *Checker) givesHidden(p *TypeParam, a Type, pos token.Pos, what string) {
	if holdsBorrow(a) {
		c.pendingHides = append(c.pendingHides, pendingHide{p, a, pos, what})
	}

	if holdsTypeParam(a) {
		c.madeEdges = append(c.madeEdges, hideEdge{p, a, pos, what})
	}
}

// resolveHides passes on, through the generic calls each body makes,
// what the callees hide, to a fixed point, and then refuses each type
// argument that holds a borrow for a parameter its declaration hides.
func (c *Checker) resolveHides() {
	edges := append(c.hideEdges, c.madeEdges...) // a call names more of what hides it, so it is told of first
	for grew := true; grew; {
		grew = false
		for _, e := range edges {
			if e.p.hidden == nil {
				continue
			}

			walkTypes(e.t, func(t Type) {
				if q, ok := t.(*TypeParam); ok && q.hidden == nil {
					q.hidden = &hiding{at: c.position(e.pos), how: hidesIn + e.what}
					grew = true
				}
			})
		}
	}

	for _, h := range c.pendingHides {
		if h.p.hidden != nil {
			c.errorf(h.pos, h.what+"'s "+h.p.obj.name+" cannot hold "+h.arg.String()+": it holds a borrow, which "+h.what+" "+h.p.hidden.how+" at "+c.positionText(h.p.hidden.at)+"; use a type that holds no borrow for "+h.p.obj.name)
		}
	}

	c.hideEdges, c.madeEdges, c.pendingHides = nil, nil, nil
}
