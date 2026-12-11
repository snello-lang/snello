// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import "github.com/snello-lang/snello/compiler/ast"

// Deferred calls: one holds what it is given from its defer until the
// function returns, and reaches what it borrows there, at every way out
// a path from the defer leads to.

// leave records a way out: the deferred calls run when the body is left,
// then each drop in turn.
func (p *regionPass) leave(in *Instr) {
	if in.why == dropExit {
		p.begin(in.Pos)
		for _, n := range p.deferred {
			p.use(n)
		}

		for i := range p.loans { // a deferred call reaches what it borrows now
			if loan := &p.loans[i]; loan.atExit && p.leads(p.blockOf(loan.step), p.block) {
				kind := accessRead
				if loan.mut {
					kind = accessLent
				}

				p.use(loan.place.node)
				p.access(loan.place, kind, loan.expr, loan.pos)
			}
		}
	}

	for _, o := range in.Args {
		p.begin(in.Pos)
		p.drops(o, in.why, in.Pos)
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
			loan.atExit = loan.place.path == "" || loan.place.path == "*" && loan.place.node < len(p.form.Vars)
			if loan.atExit && loan.place.path == "*" {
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
