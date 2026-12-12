// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// The form is a function's body as the program evaluates it: blocks of
// instructions over places and temporaries, joined by the edges control
// can take, each instruction in the order the program does it. The
// move and borrow passes read it, so that what they check comes in the
// program's order and not the syntax tree's; a backend may read it for
// the same order. Nothing in a program names it.

// NoVar marks an operand that is a temporary, not a variable; NoTemp a
// temporary that was never made, the value of an expression the parser
// could not finish.
const (
	NoVar  = -1
	NoTemp = -1
)

// An InstrOp is what an instruction does.
type InstrOp uint8

const (
	OpRead   InstrOp = iota // the value at Place is read: a Copy out of it, or a use of what it holds
	OpMove                  // the value at Place leaves it; Place and every place within it are moved until a store revives them
	OpBorrow                // a borrow of Place, ref or mut, is made into To, copying the loans Place holds in the parts of To that reach them
	OpMake                  // a literal, tuple, variant or closure is built from Args into To
	OpCall                  // the callee runs with what Args hold, giving back what it lends, into To
	OpStore                 // To's value is given to Place, dropping what Place held; a borrow variable is pointed elsewhere; a temporary stored to is a block's or an arm's value
	OpDrop                  // the value at Place, a variable or a temporary, is dropped; a Drop reads what the value borrows
	OpDefer                 // Args are evaluated now and lent to a holder live to every return; the call runs in each returning leave
	OpReturn                // Args is one value the function returns, taken before the leave that follows; Expr the expression it is the value of
	OpLeave                 // a return, a ? that returns, a break or a continue: the deferred calls when it returns, the drops in Args, then the edge
)

// A dropWhy says where a value dies, for a message.
type dropWhy uint8

const (
	dropBlock     dropWhy = iota // at the end of the block that declares it
	dropPass                     // at the end of a pass of the loop that declares it
	dropLeave                    // where a break or continue leaves its block
	dropExit                     // at the end of the function's body, after the deferred calls that borrow the variable run
	dropStatement                // a temporary a match or if-binding borrows from, where its statement ends
	dropCondition                // a temporary an if's or a for's condition borrows from, once the condition is decided
)

// A Form is a function's body as the program evaluates it.
type Form struct {
	Vars   []*Var      // the body's variables, the parameters first, each once, by the index an Operand names
	Blocks []FormBlock // in the order control reaches them when no edge goes back
	Instrs []Instr     // every block's instructions in one list, a block a range of it
	Temps  []TempInfo  // the body's temporaries, by the number an Operand names

	operands []Operand     // what every instruction's Args slice into, one list for the body
	succs    []int         // what every block's Succs slice into
	closures []closureForm // the closures written in the body, whose passes run under the body's
	kept     []keptUse     // the closure values the body puts where a closure that borrows may not go
	order    []int         // the blocks control can reach from the first, each before the blocks it goes on to unless an edge goes back: what control cannot reach is lowered for the emitter and checked by no pass
	closure  token.Pos     // where the closure whose body this is begins, a variable declared before it captured; NoPos for a function's body
	once     bool          // the closure runs once, where it is written: spawned, deferred or called there
}

// A keptUse is a value of a function type the body puts where a closure
// that borrows may not go: stored into data, sent, spawned, or given to
// a parameter its callee may keep, which param and callee name. The
// borrow pass decides whether the value borrows, from the loans before
// the use.
type keptUse struct {
	expr   ast.Expr
	how    string
	pos    token.Pos
	param  *Var
	callee string
}

// A closureForm is the form of a closure written in a body, with the
// closure's signature and where it begins.
type closureForm struct {
	form *Form
	sig  *Signature
	pos  token.Pos
}

// A TempInfo is what the lowering knows of a temporary: the expression
// whose value it holds, its type, the owned temporary it is or a borrow
// of a part of which it is, and what takes it.
type TempInfo struct {
	Expr    ast.Expr
	Type    Type
	Origin  int    // the owned temporary this one is, or is a borrow of a part of, or a call's result borrows from: itself for a value made here
	Loop    bool   // a borrow a range loop holds of what it ranges over, for every pass
	Bound   bool   // a binding or a loop variable takes a part of it, or of a borrow of it: it is held until its statement drops it
	Given   bool   // a call or a defer takes it, or a statement with several values stores it: what it lends is lent until then
	Carried bool   // made of a value that reads a variable its statement stores: it holds what the value lends before any store
	View    bool   // a borrow a slice expression makes, a view into the place it slices rather than the place's value
	Slot    bool   // a mut view's header, which lives in a slot of the function as the backend stores it: written each time its borrow is made, dropped where the function ends
	Named   string // for a borrow made for a construct that holds it, what a message calls the holder: the arm written for each variant
}

// A FormBlock is a straight run of instructions and the blocks control
// may go to from its end.
type FormBlock struct {
	From, To int       // the block's instructions, Instrs[From:To]
	Succs    []int     // the blocks control may go to next; none for a block that leaves the function
	Head     bool      // a loop's head, where each pass begins, which an edge from a later block comes back to
	Loop     int       // the head of the innermost loop the block is in, or -1
	Pos      token.Pos // for a head, where the loop begins: a variable declared before it is not the loop's own
	Guard    *Guard    // for a match guard's block, what it is and where it stands; nil for any other
}

// A Guard says what a block that evaluates a match guard is, a match
// guard or the condition of a match arm, and where it stands, from the
// guard to the arm's =>, between which a name is the guard's own.
type Guard struct {
	Taken    int // the block the arm goes on in when the guard holds; every other way out of the guard's blocks is its failure
	What     string
	From, To token.Pos
}

// An Instr is one step of a body. Expr is the expression it comes from,
// for the position and the text of a message.
type Instr struct {
	Op      InstrOp
	Place   Operand   // what is read, moved, borrowed, stored to or dropped
	To      Operand   // the temporary made or stored
	Args    []Operand // what a make, call or defer takes; what a leave drops
	Mut     bool      // a borrow as mut
	Capture bool      // a read, borrow or move a closure's making records for a variable it captures; for a mut borrow, no use of the value until the closure runs
	Decl    bool      // a store that declares its variable, giving it its first value
	Send    bool      // a call that sends Args[1] on the channel Args[0]: Expr is the value sent and not the call
	Key     bool      // a range's store of its first variable: a map's key, or the first of a pair when there are two
	Takes   bool      // a read a conversion between a string and its bytes makes of a whole variable it owns: it takes the value, with no copy, unless the move pass finds a later read or the region pass a live loan, either of which clears it
	Expr    ast.Expr
	Pos     token.Pos
	why     dropWhy    // for a drop or a leave, where the value dies, which a message names
	binary  token.Kind // for a make that applies a type's own operator in a compound assignment, the operator: a call of the type's method
}

// An Operand is a place, a variable and a path into it of field names,
// of * for the value a borrow or pointer reaches, of [] for any element
// of a slice, and of ?N for the part a pattern binds, a variant's name or
// a tuple's index after a ?, or a temporary, a value the statement makes.
type Operand struct {
	Var  int    // the index of the variable in the Form's Vars, or NoVar for a temporary
	Temp int    // the temporary's number, when Var is NoVar
	Path string // the parts after the variable, joined by dots
	Read int    // for a value taken out of a place, one more than the index of the read or the move that took it; 0 for a place itself and a temporary
}

// Temp returns the operand naming temporary n.
func Temp(n int) Operand { return Operand{Var: NoVar, Temp: n} }

// IsTemp reports whether o is a temporary.
func (o Operand) IsTemp() bool { return o.Var == NoVar }

// IsValue reports whether o is a temporary that holds a value: not a
// place, and not the mark of no value.
func (o Operand) IsValue() bool { return o.Var == NoVar && o.Temp != NoTemp }

// sub is the place part reached from o: a field by name, * for what a
// borrow or pointer at o reaches, [] for an element.
func (o Operand) sub(part string) Operand {
	return Operand{Var: o.Var, Temp: o.Temp, Path: joinPath(o.Path, part)}
}

// String writes the form, block by block, each instruction on a line,
// for a test and for reading: t1 = call(t0, xs); store b.n <- t1;
// move s; drop r; leave(r, s); and after each block the blocks it goes
// to.
func (f *Form) String() string {
	var b strings.Builder
	var num [20]byte // a block's number, written into b in place
	for i, blk := range f.Blocks {
		b.WriteByte('b')
		b.Write(strconv.AppendInt(num[:0], int64(i), 10))
		if blk.Head {
			b.WriteString(" (head)")
		}

		b.WriteString(":\n")
		for _, in := range f.Instrs[blk.From:blk.To] {
			b.WriteString("  ")
			b.WriteString(f.instrString(in))
			b.WriteByte('\n')
		}

		b.WriteString("  ->")
		for _, s := range blk.Succs {
			b.WriteString(" b")
			b.Write(strconv.AppendInt(num[:0], int64(s), 10))
		}

		b.WriteByte('\n')
	}

	return b.String()
}

// OperandString writes an operand: the variable's name with its path,
// or tN for a temporary.
func (f *Form) OperandString(o Operand) string {
	name := "t" + strconv.Itoa(o.Temp)
	if !o.IsTemp() {
		name = f.Vars[o.Var].name
	} else if o.Temp == NoTemp {
		name = "none" // an expression the parser could not finish
	}

	if o.Path == "" {
		return name
	}

	return name + "." + o.Path
}

func (f *Form) instrString(in Instr) string {
	switch in.Op {
	case OpRead:
		if in.Mut {
			return "read mut " + f.OperandString(in.Place)
		}

		return "read " + f.OperandString(in.Place)
	case OpMove:
		return "move " + f.OperandString(in.Place)
	case OpBorrow:
		kind := "ref"
		if in.Mut {
			kind = "mut"
		}

		return f.OperandString(in.To) + " = borrow " + kind + " " + f.OperandString(in.Place)
	case OpMake:
		return f.OperandString(in.To) + " = make" + f.argsString(in.Args)
	case OpCall:
		return f.OperandString(in.To) + " = call" + f.argsString(in.Args)
	case OpStore:
		return "store " + f.OperandString(in.Place) + " <- " + f.OperandString(in.To)
	case OpDrop:
		return "drop " + f.OperandString(in.Place)
	case OpDefer:
		return "defer" + f.argsString(in.Args)
	case OpReturn:
		return "return" + f.argsString(in.Args)
	case OpLeave:
		return "leave" + f.argsString(in.Args)
	}

	return "?"
}

func (f *Form) argsString(args []Operand) string {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = f.OperandString(a)
	}

	return "(" + strings.Join(parts, ", ") + ")"
}

// reach orders the blocks control can reach from the first so that each
// comes before the blocks it goes on to, an edge back to a loop's head
// aside: a temporary is then made before it is used, whatever order the
// lowering made the blocks in. work is scratch, returned grown.
func (f *Form) reach(work []int, seen []bool) ([]int, []bool) {
	n := len(f.Blocks)
	f.order = slices.Grow(f.order[:0], n)
	work, seen = slices.Grow(work[:0], 2*n), slices.Grow(seen[:0], n)[:n]
	clear(seen)
	seen[0] = true
	work = append(work, 0, 0) // a block and the successor to go on to next, as the search goes down
	for len(work) > 0 {
		b, next := work[len(work)-2], work[len(work)-1]
		succs := f.Blocks[b].Succs
		if next == len(succs) {
			f.order = append(f.order, b) // every block it goes on to is ordered: the block comes before them once the order is reversed
			work = work[:len(work)-2]
			continue
		}

		work[len(work)-1]++
		if s := succs[next]; !seen[s] {
			seen[s] = true
			work = append(work, s, 0)
		}
	}

	slices.Reverse(f.order)
	return work, seen
}

// joinPath writes the part q of the part p of a variable.
func joinPath(p, q string) string {
	switch {
	case p == "":
		return q
	case q == "":
		return p
	}

	return p + "." + q
}

// pathWithin reports whether the part p of a variable is the part q or
// inside it; every part is inside the whole, "".
func pathWithin(p, q string) bool {
	return q == "" || p == q || len(p) > len(q) && p[:len(q)] == q && p[len(q)] == '.'
}
