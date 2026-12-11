// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// Deferred calls: one holds what it is given from its defer until the
// function returns, and reaches what it borrows there, at every way out
// a path from the defer leads to.

// leave records a way out: what the body holds is dropped, the last
// declared first, and each deferred call runs, the last first, before
// the drops of what was declared before its defer statement and after
// those of what was declared after it, as the program runs them.
func (p *regionPass) leave(in *Instr) {
	if in.why != dropExit {
		for _, o := range in.Args {
			p.begin(in.Pos)
			p.drops(o, in.why, in.Pos)
		}

		return
	}

	next := len(p.deferred) - 1 // the deferred calls left to run, the last made first
	for _, o := range in.Args {
		at := len(p.steps) // a temporary is made after every defer statement
		if !o.IsTemp() {
			at = p.declared[o.Var]
		}

		for ; next >= 0 && p.deferAt[next] > at; next-- {
			p.runsDeferred(next, in.Pos)
		}

		p.begin(in.Pos)
		p.drops(o, in.why, in.Pos)
	}

	for ; next >= 0; next-- {
		p.runsDeferred(next, in.Pos)
	}
}

// runsDeferred records the k-th deferred call running at a way out: what
// it holds is used, and it reaches what it borrows now.
func (p *regionPass) runsDeferred(k int, pos token.Pos) {
	p.begin(pos)
	p.use(p.deferred[k])
	call, _ := p.defersSeen[k].Expr.(*ast.CallExpr)
	for i := range p.loans {
		if loan := &p.loans[i]; loan.atExit && loan.deferred == call && p.leads(p.blockOf(loan.step), p.block) {
			kind := accessRead
			if loan.mut {
				kind = accessLent
			}

			p.use(loan.place.node)
			p.access(loan.place, kind, loan.expr, loan.pos)
		}
	}
}

// blockOf is the block of a step recorded.
func (p *regionPass) blockOf(step int) int {
	for _, b := range p.form.order {
		if s := p.blocks[b].steps; s.from <= step && (step < s.to || b == p.block) {
			return b
		}
	}

	return p.block
}

// leads reports whether control may go from the block from to the block
// to, or they are one.
func (p *regionPass) leads(from, to int) bool {
	seen := make([]bool, len(p.form.Blocks))
	work := []int{from}
	for len(work) > 0 {
		b := work[len(work)-1]
		work = work[:len(work)-1]
		if b == to {
			return true
		}

		if !seen[b] {
			seen[b] = true
			work = append(work, p.form.Blocks[b].Succs...)
		}
	}

	return false
}

// defers records a deferred call, which holds its arguments until the
// function returns.
func (p *regionPass) defers(i int, in *Instr) {
	p.defersSeen = append(p.defersSeen, in)
	held := regioned{typ: &Tuple{}}
	for _, a := range in.Args {
		p.useOperand(a)
		if a.IsTemp() && a.Temp == NoTemp {
			continue
		}

		r := p.place(a)
		if !r.known {
			continue
		}

		own := p.withRegions(r.typ.typ, r.typ.env)
		p.give(r.typ, own)
		held.regions = append(held.regions, own.regions...)
		if (!a.IsTemp() || a.Path != "") && !IsCopy(r.typ.typ) && !isBorrow(r.typ.typ) && !p.movedOut(a) { // what a deferred print reads, it views until it runs
			seen := regioned{&Ref{r.typ.typ, false}, append([]region{p.fresh()}, own.regions...), r.typ.env}
			p.borrow(r, seen, false, in.Expr, in.Pos)
			held.regions = append(held.regions, seen.regions[0])
		}

		if a.IsTemp() && a.Path == "" && p.lent[a.Temp] >= 0 {
			loan := &p.loans[p.lent[a.Temp]]
			loan.deferred, _ = in.Expr.(*ast.CallExpr)
			fields, behind := deferredPath(loan.place.path)
			loan.atExit = loan.place.node < len(p.form.Vars) && fields
			if loan.atExit && behind {
				loan.pointed, loan.quiet = true, false
			}
		}
	}

	if x, ok := in.Expr.(*ast.CallExpr); ok { // the closure it runs is evaluated now too, and held
		if k := p.checker.calledBy(x); k.obj == nil || !k.names() {
			if callee, ok := p.calleeOf(i, x); ok {
				p.useOperand(callee)
				if r := p.place(callee); r.known {
					own := p.withRegions(r.typ.typ, r.typ.env)
					p.give(r.typ, own)
					held.regions = append(held.regions, own.regions...)
				}

				p.capturesAtExit(i, callee)
			}
		}
	}

	p.nodes = append(p.nodes, held)
	p.deferred = append(p.deferred, len(p.nodes)-1)
	p.deferAt = append(p.deferAt, p.step())
	if x, ok := in.Expr.(*ast.CallExpr); ok { // it is a call like any other, and what its signature says it may keep is held from here
		p.callExpr(i, x, in, regioned{typ: Unit})
	}
}

// capturesAtExit marks the borrows the closure of a deferred call, the
// i-th instruction, holds of what it captures as the call's: it reaches
// each variable where the function returns.
func (p *regionPass) capturesAtExit(i int, closure Operand) {
	for j := i - 1; j >= 0; j-- {
		in := &p.form.Instrs[j]
		if in.Op != OpMake || in.To != closure {
			continue
		}

		for _, a := range in.Args {
			if a.IsTemp() && a.Temp != NoTemp && p.lent[a.Temp] >= 0 {
				loan := &p.loans[p.lent[a.Temp]]
				loan.atExit, loan.pointed = true, isBorrow(p.form.Vars[loan.place.node].typ)
				loan.deferred, _ = p.form.Instrs[i].Expr.(*ast.CallExpr)
			}
		}

		return
	}
}

// movedOut reports whether the value o was moved out of its place, and
// not read.
func (p *regionPass) movedOut(o Operand) bool {
	return o.Read > 0 && p.form.Instrs[o.Read-1].Op == OpMove
}

// deferredPath reports whether path names a variable, what a borrow
// variable points at, or a field of either, reached through fields
// alone, and whether it is behind the borrow.
func deferredPath(path string) (fields, behind bool) {
	if path == "*" || strings.HasPrefix(path, "*.") {
		behind, path = true, strings.TrimPrefix(strings.TrimPrefix(path, "*"), ".")
	}

	for _, part := range strings.Split(path, ".") {
		if strings.ContainsAny(part, "*[]^?") {
			return false, behind
		}
	}

	return true, behind
}
