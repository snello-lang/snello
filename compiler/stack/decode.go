// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package stack

import (
	"fmt"
	"sort"
	"strings"
)

// A decoder reads one function's instructions into its frame and calls,
// with the rules of the image's architecture.
type decoder struct {
	img    *Image
	f      *function
	insts  []inst
	unread bool              // GNU objdump printed bytes of it that it could not read as an instruction
	unsure bool              // LLVM's objdump did, which may be an instruction or constants after the code
	starts map[uint64]string // the first address of every function
	tlv    [2]uint64         // macOS's thread-local descriptors

	decrements []uint64            // the addresses of the instructions that move the stack pointer down
	probed     []uint64            // the addresses of each stack probe's call and of the decrement after it
	tracking   bool                // arm64: the registers are followed, for a call through one that names what it calls
	backward   bool                // a local branch goes back, so the function may have a cycle
	targets    map[uint64]bool     // the addresses local branches go to
	edges      map[uint64][]uint64 // each local branch's targets, by its address
	stops      map[uint64]bool     // the instructions that never go on to the next: a jump, a return
}

// decode reads the function's frame, its calls and whether it has a way
// back to its caller, all but a decrement on a cycle of its flow, which
// checkLoops reads once every function is decoded.
func (d *decoder) decode() {
	if d.unread {
		d.unknown(unreadWhy + d.img.plain(d.f.name))
	}

	if d.unsure {
		d.leave() // what was not read may be a return
	}

	if len(d.insts) == 0 {
		d.f.returns = true // nothing read of it, so nothing known
		return
	}

	d.targets = map[uint64]bool{}
	d.edges = map[uint64][]uint64{}
	d.stops = map[uint64]bool{}
	switch d.img.arch {
	case arm64:
		d.arm64()
	case amd64:
		d.amd64()
	}

	for _, a := range d.probed {
		if d.targets[a] {
			d.unknown(fmt.Sprintf("a branch to %#x, inside the frame a stack probe checks in %s", a, d.img.plain(d.f.name)))
		}
	}

	if to, stray := d.strayBranch(); stray {
		d.unknown(fmt.Sprintf("a branch to %#x, inside an instruction of %s", to, d.img.plain(d.f.name)))
	}

	if d.runsOn() {
		d.leave()
	}
}

// strayBranch returns the first target of a local branch that no
// instruction of the function starts at, in the order of the branches:
// the flow from there on is not what the listing shows.
func (d *decoder) strayBranch() (uint64, bool) {
	if len(d.edges) == 0 {
		return 0, false
	}

	for _, in := range d.insts {
		for _, to := range d.edges[in.addr] {
			i := sort.Search(len(d.insts), func(i int) bool { return d.insts[i].addr >= to })
			if i == len(d.insts) || d.insts[i].addr != to {
				return to, true
			}
		}
	}

	return 0, false
}

// runsOn reports whether the function's last instruction, the padding
// after it aside, goes on to what follows the function: it is no jump,
// no return and no trap. Such code has no end of its own: a part of
// hand-written assembly that runs on into the next has none, and
// neither has code that ends in a call, which comes back to what
// follows unless the function called never returns, and that only its
// compiler knew. Its way back to its caller is that of what follows.
// Padding a branch of the function goes to is no padding: it runs, and
// on into what follows.
func (d *decoder) runsOn() bool {
	last := len(d.insts) - 1
	for last > 0 && d.img.padding(d.insts[last]) && !d.targets[d.insts[last].addr] {
		last--
	}

	return !d.img.stops(d.insts[last])
}

// loopsToCheck reports whether the function's flow is still to be read
// for a decrement on a cycle: it has a decrement and a branch that goes
// back, and nothing else already makes it unknown.
func (d *decoder) loopsToCheck() bool {
	return d.backward && len(d.decrements) > 0 && d.f.unknown == ""
}

// checkLoops makes the function unknown when its frame is not the sum
// of its decrements, as looped tells. It runs once every function of
// the image is decoded, since looped asks of each function called
// whether it returns, and it changes no function's own answer to that:
// a decrement on a cycle is no way back to a caller.
func (d *decoder) checkLoops() {
	if why := d.looped(); why != "" {
		d.f.unknown = why // the first reason, since loopsToCheck found none before
	}
}

// looped returns why the function's frame is not a sum of its
// decrements, a decrement on a cycle of its flow, which may move the
// stack pointer down any number of times, or "" when there is none.
// The flow is the local branches and every instruction's way on to the
// next, but a jump's, a return's and that of a call of a function that
// never returns: one with no return, no jump out of its code, an end of
// its own and nothing the analysis does not understand has no way back
// to its caller, so no instruction runs after a call of it. Any other
// call goes on, which only adds a way: a decrement found on no cycle is
// on none. A decrement a backward branch merely spans is no loop: gcc
// makes room for the arguments of a panic's call before it, puts that
// call after the function's end or between two of its paths, and
// branches back from below it to where two paths of the body meet.
func (d *decoder) looped() string {
	index := make(map[uint64]int, len(d.insts))
	for i, in := range d.insts {
		index[in.addr] = i
	}

	next := make([][]int, len(d.insts))
	for i, in := range d.insts {
		if !d.stops[in.addr] && !d.endsAt(in) && i+1 < len(d.insts) {
			next[i] = append(next[i], i+1)
		}

		for _, to := range d.edges[in.addr] {
			next[i] = append(next[i], index[to]) // an instruction's address, since decode found no stray branch
		}
	}

	for _, a := range d.decrements {
		start := index[a]
		seen := make([]bool, len(d.insts))
		work := append([]int(nil), next[start]...)
		for len(work) > 0 {
			i := work[len(work)-1]
			work = work[:len(work)-1]
			if i == start {
				return fmt.Sprintf("a stack decrement in a loop in %s", d.img.plain(d.f.name))
			}

			if !seen[i] {
				seen[i] = true
				work = append(work, next[i]...)
			}
		}
	}

	return ""
}

// endsAt reports whether the instruction in is a call of a function
// that never returns.
func (d *decoder) endsAt(in inst) bool {
	name, called := d.callee(in)
	if !called {
		return false
	}

	callee := d.img.functions[name]
	return callee != nil && !callee.returns
}

// callee returns the function the instruction in calls at its first
// instruction, by a name or by an address a function starts at, and
// false for any other instruction: a call through a register or memory,
// of a library's function, or into the middle of a function, whose way
// on is not that function's.
func (d *decoder) callee(in inst) (string, bool) {
	if d.img.arch == amd64 {
		if !strings.Contains(in.op, amd64OpCall) && !strings.Contains(in.args, amd64OpCall) {
			return "", false // no call, with a prefix or without: nearly every instruction, told before its plain form is made
		}

		in = amd64Plain(in)
		if in.op != amd64OpCall || strings.HasPrefix(in.args, amd64Indirect) {
			return "", false
		}
	} else if in.op != arm64OpCall {
		return "", false
	}

	t := d.img.resolveTarget(parseTarget(in.args, in.note))
	switch {
	case !t.known || t.library:
		return "", false
	case t.name != "":
		return t.name, t.offset == 0
	default:
		name, ok := d.starts[t.addr]
		return name, ok
	}
}

// stop records an instruction that never goes on to the next one.
func (d *decoder) stop(in inst) {
	d.stops[in.addr] = true
}

// leave records a way back to the function's caller: a return, or a
// jump out of the function's code, whose end is its own.
func (d *decoder) leave() {
	d.f.returns = true
}

// within reports whether addr is in the function being decoded.
func (d *decoder) within(addr uint64) bool {
	return addr >= d.insts[0].addr && addr <= d.insts[len(d.insts)-1].addr
}

// branch records a branch at in to t, the instruction's target: a
// local branch, a tail call to another function or to a library's, or
// a branch to a place the analysis cannot name. A branch to the
// function's own entry is local too: a loop that is the whole function,
// which a compiler writes for a task that computes without end, or a
// tail call to itself; one that runs the prologue again is a decrement
// on a cycle, which looped reports.
func (d *decoder) branch(in inst, t target) {
	t = d.img.resolveTarget(t)
	switch {
	case !t.known:
		d.unknown("a branch to a place not named in " + d.img.plain(d.f.name))
	case t.library:
		d.leave()
		d.f.calls = append(d.f.calls, call{kind: library, target: t.name})
	case t.name != "":
		if t.name == d.f.name {
			d.local(in, d.insts[0].addr+t.offset)
			return
		}

		d.leave()
		d.f.calls = append(d.f.calls, call{kind: direct, target: t.name}) // into its middle too: see call
	default:
		if d.within(t.addr) {
			d.local(in, t.addr)
			return
		}

		d.leave()
		if name, ok := d.starts[t.addr]; ok {
			d.f.calls = append(d.f.calls, call{kind: direct, target: name})
			return
		}

		if name, ok := d.pieceInto(t.addr); ok {
			d.f.calls = append(d.f.calls, call{kind: direct, target: name}) // into the middle of a piece: see call
			return
		}

		d.unknown(fmt.Sprintf("a branch to %#x, the start of no function", t.addr))
	}
}

// local records a branch inside the function, and whether it goes back.
func (d *decoder) local(in inst, to uint64) {
	d.targets[to] = true
	d.edges[in.addr] = append(d.edges[in.addr], to)
	d.backward = d.backward || to <= in.addr
}

// call records a call to t, which is never local.
func (d *decoder) call(t target) {
	t = d.img.resolveTarget(t)
	switch {
	case !t.known:
		d.unknown("a call of a function not named in " + d.img.plain(d.f.name))
	case t.library:
		d.f.calls = append(d.f.calls, call{kind: library, target: t.name})
	case t.name != "":
		// A call or a branch into the middle of another function, as gcc
		// shares the tail two functions end in alike, a message and an
		// exit, runs code of that function on the caller's frame: the
		// stack pointer moves down there only by that function's own
		// decrements, its frame, each once, since a decrement in a loop
		// is no frame, and up by its restores, and the calls it makes
		// are its calls. It is counted as a call of the whole function,
		// which is never less.
		d.f.calls = append(d.f.calls, call{kind: direct, target: t.name})
	default:
		if name, ok := d.starts[t.addr]; ok {
			d.f.calls = append(d.f.calls, call{kind: direct, target: name})
			return
		}

		if name, ok := d.pieceInto(t.addr); ok {
			d.f.calls = append(d.f.calls, call{kind: direct, target: name}) // into the middle of a piece, counted as a call of the whole piece
			return
		}

		d.unknown(fmt.Sprintf("a call of %#x, the start of no function", t.addr))
	}
}

// probe records a frame a stack probe checked: the probe's call at call
// and the decrement after it at in, which takes size bytes. The size is
// what the instruction before the call put in its register, so a branch
// to the call or to the decrement, from a path that put another size
// there, makes the function unknown once its branches are all read.
func (d *decoder) probe(call uint64, in inst, size int64) {
	d.grow(in, size)
	d.probed = append(d.probed, call, in.addr)
}

// pieceInto returns the piece of a PE binary's code that holds addr, a
// call or a branch into the middle of it, and false for a binary not
// split into pieces.
func (d *decoder) pieceInto(addr uint64) (string, bool) {
	if d.img.pieces == nil {
		return "", false
	}

	return d.img.pieceAt(addr)
}

// grow records an instruction that moves the stack pointer down by n.
func (d *decoder) grow(in inst, n int64) {
	d.f.frame += n
	d.decrements = append(d.decrements, in.addr)
}

// unknown records the first thing about the function the analysis does
// not understand, which may be a way back to its caller.
func (d *decoder) unknown(why string) {
	d.f.returns = true
	if d.f.unknown == "" {
		d.f.unknown = why
	}
}
