// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import "slices"

// Where a variable is empty: its value was moved out of it, on every way
// there, and it was given no other. Nothing is dropped where the scope
// of an empty variable ends, so no Drop reads there what the variable
// borrowed, and the borrow ends with the move.
//
// A value moved is on its way until what takes it runs, a call, a store
// or the blank name: the arguments after it are evaluated first, and a
// way out among them drops it. The variable counts as holding it until
// then.
//
// A variable moved in parts, by its fields or by the names of a pattern,
// is not counted as empty. Neither is one a closure moves: the closure
// may do so on some of its ways alone, and what it leaves is dropped
// where the variable's scope ends.

// An emptyVars is the variables empty at each point of a body, found
// forwards over the blocks of its form: where ways meet, a variable is
// empty when it is on each. A set has a bit for each variable, by its
// index in the form.
type emptyVars struct {
	form    *Form
	words   int    // of one set
	tracked bitset // the variables moved whole somewhere, whose Drop reads what they borrow: no other is asked about
	any     bool   // there is one
	in      bitset // where each block begins, two sets: the variables moved, and those empty
	out     bitset // where each block ends, the variables empty
	state   bitset // the two sets where the pass has come to
}

// reset empties e for the form f, keeping its memory.
func (e *emptyVars) reset(f *Form) {
	e.form, e.any = f, false
	e.words = (len(f.Vars) + 63) / 64
	e.tracked = growZero(e.tracked, e.words)
}

// movesWhole reports whether the instruction moves a whole variable, and
// not by a closure that captures it.
func movesWhole(in *Instr) bool {
	return in.Op == OpMove && !in.Capture && !in.Place.IsTemp() && in.Place.Path == ""
}

// track notes the instruction, a move, when it is of a whole variable
// whose Drop reads what it borrows.
func (e *emptyVars) track(in *Instr) {
	if !movesWhole(in) || e.tracked.has(in.Place.Var) {
		return
	}

	if t := e.form.Vars[in.Place.Var].typ; t != nil && dropRuns(t) {
		e.tracked.set(in.Place.Var)
		e.any = true
	}
}

// find works out what is empty where each block begins. Every block but
// the first starts with every variable in its sets, and loses those that
// some way to it leaves with a value, until none is lost.
func (e *emptyVars) find() {
	if !e.any {
		return
	}

	blocks := len(e.form.Blocks)
	e.out = growZero(e.out, blocks*e.words)
	e.state = growZero(e.state, 2*e.words)
	e.in = growZero(e.in, 2*blocks*e.words)
	for i := 2 * e.words; i < len(e.in); i++ {
		e.in[i] = ^uint64(0)
	}

	for again := true; again; {
		again = false
		for _, b := range e.form.order {
			e.begin(b)
			for i := e.form.Blocks[b].From; i < e.form.Blocks[b].To; i++ {
				e.step(&e.form.Instrs[i])
			}

			for _, next := range e.form.Blocks[b].Succs {
				again = e.blockIn(next).intersect(e.state) || again
			}
		}
	}
}

func (e *emptyVars) blockIn(b int) bitset { return e.in[2*b*e.words : 2*(b+1)*e.words] }

// moved and empty are the two sets of the state.
func (e *emptyVars) moved() bitset { return e.state[:e.words] }
func (e *emptyVars) empty() bitset { return e.state[e.words:] }

// begin takes the state to where the block b begins.
func (e *emptyVars) begin(b int) {
	if e.any {
		copy(e.state, e.blockIn(b))
	}
}

// end keeps what is empty where the block b ends, the state being there.
func (e *emptyVars) end(b int) {
	if e.any {
		copy(e.out[b*e.words:(b+1)*e.words], e.empty())
	}
}

// step takes the state past the instruction: a move sends the value on
// its way, what takes it or drops it leaves the variable empty, and a
// store gives the variable another. It is asked only where a variable is
// tracked.
func (e *emptyVars) step(in *Instr) {
	switch in.Op {
	case OpMove:
		if movesWhole(in) && e.tracked.has(in.Place.Var) {
			e.moved().set(in.Place.Var)
		}

		return
	case OpDrop:
		e.take(in.Place)
	}

	e.take(in.To)
	for _, o := range in.Args {
		e.take(o)
	}

	if in.Op == OpStore && !in.Place.IsTemp() && in.Place.Path == "" {
		e.moved().del(in.Place.Var)
		e.empty().del(in.Place.Var)
	}
}

// take leaves the variable o names empty when its value is on its way: a
// value read and not moved, or a part of one, leaves it as it was.
func (e *emptyVars) take(o Operand) {
	if o.IsTemp() || o.Path != "" || o.Read > 0 && e.form.Instrs[o.Read-1].Op != OpMove {
		return
	}

	if e.moved().has(o.Var) {
		e.empty().set(o.Var)
	}
}

// has reports whether the place o is a variable empty at the state.
func (e *emptyVars) has(o Operand) bool {
	return e.any && !o.IsTemp() && o.Path == "" && e.empty().has(o.Var)
}

// atEnd returns the variables empty where the block b ends.
func (e *emptyVars) atEnd(b int) bitset {
	if !e.any {
		return nil
	}

	return e.out[b*e.words : (b+1)*e.words]
}

// leaves reports whether a variable is empty where the block b ends, and
// another block follows it.
func (e *emptyVars) leaves(b int) bool {
	return len(e.form.Blocks[b].Succs) > 0 && slices.ContainsFunc(e.atEnd(b), func(w uint64) bool { return w != 0 })
}

// endedAt takes out of live, the regions live past the end of the block
// b, those of the variables empty there: another way to what follows
// leaves them a value, and this one does not.
func (p *regionPass) endedAt(b int, live bitset) {
	p.empties.atEnd(b).each(func(v int) bool {
		for _, g := range p.nodes[v].regions {
			live.del(int(g))
		}

		return true
	})
}
