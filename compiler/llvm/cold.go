// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
)

// A cold region is the argument of an Err, a failure's making, which a
// program seldom runs: the error's text, its formatting
// and the allocations of both are the deepest path of many a function
// whose usual path is a few frames, and a task's stack is sized for its
// deepest path. So the argument is written into a function of its own,
// lower.ColdBody, which reads the variables the argument uses through a
// block of their addresses the caller fills, as a closure that borrows
// reads what it captures, and returns the value; the caller is left one
// call, so that the optimizer writes a small function that can fail
// into its callers as it did, its failure's making being what moved and
// not its usual path. The call goes through a function that reads the
// room the stack has below the stack pointer and what the region needs,
// lower.ColdNeed, a variable the analysis of the linked program writes,
// and runs the body in place where the stack has the room; otherwise it
// hands the runtime a third function, lower.ColdMoved, which runs the
// body on the task's own guarded stack and puts the result where the
// first function waits for it, the stack a panic on the small stack
// runs on, where a task may park, be preempted or panic as on its small
// stack. The analysis counts a call of a function it has written the
// need of at the function's own frame and the runtime's it calls; one
// whose path has no bound it writes zero for, so that the region runs
// in place, and counts it whole. An argument that may leave the
// statement, through ? or a match, is written in place, since the
// leaving is the statement's; so is one without a call, whose depth is
// its own, and one wanted as a borrow, which could be of a value of the
// region's own.

// coldStem returns the stem of the names of a cold region of the
// function being written: its symbol and the region's count there,
// sn_main$cold1.
func (e *Emitter) coldStem() string {
	e.ncold++
	return e.symbol + symbolPart + "cold" + strconv.Itoa(e.ncold)
}

// coldRegion writes the argument x of an Err, wanted as a value of type
// want, as a cold region, and returns its value; or reports that x is
// to be written in place.
func (e *Emitter) coldRegion(x ast.Expr, want types.Type, pos token.Pos) (value, bool) {
	if want == types.Unit || isRef(want) || lower.MayLeave(x) || !e.callsFunction(x) {
		return unit, false
	}

	used := e.freeVariables(x)
	parts := make([]string, len(used))
	for i := range used {
		parts[i] = "ptr"
	}

	result := e.irType(want, pos)
	env := "{ " + strings.Join(parts, ", ") + " }"
	moving := "{ ptr, " + result + " }" // what the move is given: the block's address and room for the result
	stem := e.coldStem()
	body, moved, run, need := lower.ColdBody(stem), lower.ColdMoved(stem), lower.ColdRun(stem), e.coldNeed(stem)
	e.bodyAttrs = coldFunctionAttrs
	e.bodyProofs = e.fn.instructions // a part of the function, which only it runs
	e.writeBody(body, e.within+".cold"+strconv.Itoa(e.ncold), types.NewSignature(nil, nil, want), nil, []string{"ptr " + envParam}, func() map[*types.Var]string {
		reach := make(map[*types.Var]string, len(used))
		for i, v := range used {
			reach[v] = e.load("ptr", e.gep(env, envParam, i)).s // the variable's own place
		}

		return reach
	}, &ast.BlockStmt{Lbrace: x.Pos(), List: []ast.Stmt{&ast.ReturnStmt{Return: x.Pos(), Results: []ast.Expr{x}}}, Rbrace: x.Pos()}, x.Pos())

	e.helperAttrs(e.helperLinkage(), moved, "ptr", []string{"ptr %p"}, coldFunctionAttrs, func() {
		block := e.load("ptr", e.gep(moving, "%p", 0))
		r := e.invoke(result, "@"+body, []string{block.typed()}, coldCallAttrs)
		e.store(r, e.gep(moving, "%p", 1))
		e.inst("ret ptr null")
		e.fn.terminated = true
	})

	e.helperAttrs(e.helperLinkage(), run, result, []string{"ptr %p"}, coldFunctionAttrs, func() {
		wanted := e.op("load volatile i32, ptr @"+need, "i32") // what the analysis of the linked program writes, read as it stands
		wide := e.op("zext i32 "+wanted.s+" to i64", "i64")
		room := e.rt("sn_stack_room_read", "i64")
		roomy := e.op("icmp uge i64 "+room.s+", "+wide.s, "i1")
		place, elsewhere := e.block("cold.place"), e.block("cold.moved")
		e.branch(roomy.s, place, elsewhere)
		e.label(place)
		e.retValue(e.invoke(result, "@"+body, []string{"ptr %p"}, coldCallAttrs))
		e.fn.terminated = true
		e.label(elsewhere)
		given := e.slot(moving) // in this function's frame, counted with it, not the caller's
		e.store(value{"ptr", "%p"}, e.gep(moving, given, 0))
		e.rt("sn_cold_call", "ptr", value{"ptr", "@" + moved}, value{"ptr", given})
		e.retValue(e.load(result, e.gep(moving, given, 1)))
		e.fn.terminated = true
	})

	block := e.slot(env) // in this function's frame: the addresses of the variables
	for i, v := range used {
		e.store(value{"ptr", e.varSlot(v, pos)}, e.gep(env, block, i))
	}

	return e.invoke(result, "@"+run, []string{"ptr " + block}, coldCallAttrs), true // cold: the optimizer lays the failure's path apart from the usual one
}

// callsFunction reports whether x calls a function or a method of the
// program's: an argument of nothing but operators and conversions has
// no depth of its own to move.
func (e *Emitter) callsFunction(x ast.Expr) bool {
	calls := false
	ast.Inspect(x, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok && !calls {
			switch f := c.Fun.(type) {
			case *ast.Ident:
				_, calls = e.info.Uses[f].(*types.Func)
			case *ast.SelectorExpr:
				_, calls = e.info.Uses[f.Sel].(*types.Func)
			}
		}

		return !calls
	})

	return calls
}

// freeVariables lists the variables of the function being written that
// x uses, in order of their first use: the ones the region's function
// reaches through the block of their addresses.
func (e *Emitter) freeVariables(x ast.Expr) []*types.Var {
	var used []*types.Var
	seen := map[*types.Var]bool{}
	ast.Inspect(x, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			if v, ok := e.info.Uses[id].(*types.Var); ok && !seen[v] {
				_, local := e.fn.vars[v]
				_, captured := e.fn.captured[v]
				if local || captured {
					seen[v] = true
					used = append(used, v)
				}
			}
		}

		return true
	})

	return used
}

// coldNeed returns the name of the variable of the need of the cold
// region of stem, written once as a spawn's bound is (spawnBound):
// lower.Unbounded until the analysis of the linked program writes what
// the region needs, externally initialized and kept by its name.
func (e *Emitter) coldNeed(stem string) string {
	name := lower.ColdNeed(stem)
	link := e.helperLinkage()
	unbounded := uint32(lower.Unbounded)
	put(&e.globalDefs, "@", name, " = ", link, "externally_initialized global i32 ", strconv.Itoa(int(int32(unbounded))), e.group(name, link, true), "\n") // the IR writes an i32 signed
	e.keptByName = append(e.keptByName, name)
	return name
}
