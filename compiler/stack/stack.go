// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package stack bounds the stack a task can use, from the linked
// program itself: every function's frame and every call it makes, as
// the system's disassembler reads them out of the binary after the C
// compiler and the linker have optimized it, so that no inlining or
// link-time change escapes the count. A task whose deepest path through
// the calls is known gets a stack of that size from the runtime, packed
// with others and touched page by page as they are used, where every
// other task keeps a reservation of its own behind a guard page.
//
// The bound must never be below what the task uses, since a small stack
// has no guard: whatever the analysis does not understand makes the
// task unbounded rather than smaller. A recursion, a call through a
// pointer whose targets are not known, a jump through a register, a
// frame whose size depends on a value, a write to the stack pointer of
// a kind not recognized, a call into a shared library: each is a
// reason, and the task keeps a large stack. No small stack runs the C
// library's code: the runtime makes every call into it through a
// function that moves to the scheduler's stack when its caller is on a
// small one, so a task's bound covers only code the build compiled,
// which the analysis reads, and holds no figure of any library's.
package stack

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

const (
	// libraryRule ends the reason of a task a call into the C library
	// leaves unbounded: the rule the call breaks, and how the runtime
	// makes such a call.
	libraryRule = ": no small stack runs the C library's code, and the runtime makes such a call through its sn_c_ function"

	// threadLocalAccessor names the system's accessor of thread-local
	// variables, which macOS calls through a pointer rather than by a
	// name: in the record of the function a register holds, and in a
	// task's deepest path.
	threadLocalAccessor = "thread_local"

	// threadLocalFrame is the stack the accessor of thread-local
	// variables uses below its caller's: none. Once a thread has its
	// block of them the accessor is a few loads and a return, which
	// keeps no frame, and every thread of the runtime makes its block
	// before its first task, as it writes the running task, so that no
	// task's access is the thread's first, which makes the block. It is
	// a property of the system's interface for thread-locals, as the
	// red zone is, and no figure of a library's.
	threadLocalFrame = 0

	// redZone is the space below the stack pointer a function may use
	// without moving it, which the ABI of macOS on arm64 and of every
	// system on x86-64 allows a leaf: counted once, at the deepest
	// point of every path.
	redZone = 128

	// returnAddress is what a call pushes on x86-64; on arm64 the
	// return address is in a register, saved in the callee's frame.
	returnAddress = 8

	// symbolPrefix is what macOS puts before the name of every C
	// symbol: the function sn_spawn is _sn_spawn in a Mach-O binary.
	symbolPrefix = "_"

	// cloneMark starts what a C compiler adds to the name of a copy it
	// makes of a function, run.isra.0 or run.constprop.0, or the LTO of
	// LLVM to one it promotes, run.llvm.1234: a copy does what the
	// function it was made of does.
	cloneMark = "."
)

// The processors and the systems the analysis reads binaries of.
const (
	arm64 arch = "arm64"
	amd64 arch = "amd64"

	darwin  system = "darwin"
	linux   system = "linux"
	windows system = "windows"
)

// The kinds of call.
const (
	direct      callKind = iota // to a function of the binary, named
	library                     // to a function of a shared library, through its stub
	pointer                     // through a register or memory
	threadLocal                 // the system's accessor of thread-local variables, which macOS calls through a pointer
)

// readable are the systems and processors whose binaries the analysis
// reads to bound their tasks: a task of a program built for another
// keeps a large stack, since a bound too small is a task writing over
// its neighbour's. macOS on x86-64 is not among them, since otool's
// listing of its code loses its place at the zero bytes the linker pads
// between functions, which can take a function's instructions for
// others; nor Windows on arm64, whose CI job does not block a change,
// so that nothing would hold its bounds before a merge.
var readable = map[system][]arch{darwin: {arm64}, linux: {amd64, arm64}, windows: {amd64}}

// stackProbes are the names of the function that checks the pages of a
// frame larger than one before the frame is taken, which a compiler
// calls on Windows: two names of one function, either of which a
// binary's symbols may give it. The C runtime a Windows program links
// supplies it, and its code is walked as the binary's own, never taken
// for the C runtime's (readLinkMap).
var stackProbes = map[string]bool{"__chkstk": true, "_alloca_probe": true}

// A callKind says how a function calls another.
type callKind int

// An arch is a processor's instruction set.
type arch string

// A system is an operating system, which decides the binary's format
// and the disassembler that reads it.
type system string

// A Bound is the result for one entry function: the bytes of stack its
// deepest path can use, or the reason it has none.
type Bound struct {
	Bytes  int64
	Reason string   // empty when the bound is known
	Path   []string // the deepest path, from the base, when the bound is known
}

// Known reports whether the entry has a bound.
func (b Bound) Known() bool {
	return b.Reason == ""
}

// Options say what the analysis cannot read from the code.
type Options struct {
	// Targets names, for a function that calls through a pointer, the
	// functions the pointer can hold: the drops the compiler wrote for
	// the elements of channels, which the runtime's channel calls.
	Targets map[string][]string

	// Switches are functions that move to another stack, counted at
	// the frame they push on this one: the switch to another task, and
	// the call of a function on a stack of its own, as a panic runs.
	// What they run after they set the stack pointer is not counted.
	// A function of InPlace's names is counted the same way.
	Switches []string

	// InPlace begins the names of the functions called only where the
	// stack is no small stack, counted at their own frame as a switch
	// is; empty for none.
	InPlace string

	// Cold begins the names of the functions the compiler wrote for the
	// regions made in building a failure (lower.ColdPrefix), each run in
	// place where the stack has the room its need says, which the
	// analysis writes, and on the task's guarded stack otherwise; empty
	// for none. A cold function whose path has no bound is given no
	// need and is counted whole, as any function is; one given a need is
	// counted at its own frame and the deepest of Dispatch, the
	// runtime's functions a cold function runs on the task's stack
	// beside the region: its read of the room and the move to the
	// guarded stack. Needs receives the need of each cold function a
	// walk reaches, in bytes, zero for one given none.
	Cold     string
	Dispatch []string
	Needs    map[string]int64
}

// A call is one call a function makes.
type call struct {
	kind   callKind
	target string // the function called, for a direct call or a library's function
}

// A function is what the analysis reads of one function of the binary.
type function struct {
	name     string
	frame    int64            // the bytes its instructions move the stack pointer down by, summed
	calls    []call           // the calls it makes, a tail call among them
	unknown  string           // what it does to the stack that the analysis does not understand, empty for nothing
	spCopies map[string]int64 // arm64: registers holding the stack pointer less an immediate, which a realignment masks back into it
	setsSP   bool             // it sets the stack pointer to a value of a register, as a switch to another stack does
	shared   bool             // two functions of the binary have its name, merged into one
	returns  bool             // it has a way back to its caller: a return, a jump out of its code, or what the analysis does not understand
}

// An Image is the functions of one linked binary, by name.
type Image struct {
	arch      arch
	os        system
	functions map[string]*function
	tlvNames  map[string]bool   // macOS's thread-local descriptors, by the name the disassembler gives them, for x86-64's calls through one
	stubs     map[uint64]string // a Mach-O binary's stubs, by address: the imported function each calls, for a call otool left unnamed
	slots     map[uint64]string // a PE binary's slots of its table of imports, by their addresses: the function each holds
	cRuntime  map[string]bool   // a PE binary's functions of Microsoft's C runtime, linked in, as the linker's map names them

	pieces      []piece           // a PE binary's functions, its symbols' code split where no branch reaches, by their first addresses
	symbolStart map[string]uint64 // the first address of each symbol of a PE binary named once
}

// Readable reports whether the analysis reads the binaries of the
// system and processor goos and goarch, named as Go names them, and so
// bounds the stacks of their tasks: every task of a program built for a
// platform that is not is unbounded.
func Readable(goos, goarch string) bool {
	return slices.Contains(readable[system(goos)], arch(goarch))
}

// Bound returns the bound of the stack of a task that runs entry, the
// function the compiler wrote for a spawn: the deepest path from base,
// the runtime's function a task's stack begins in, whose call through
// a pointer is the call of entry, below top, the bytes between the top
// of the stack and the stack pointer base begins with, which the
// runtime's first context holds. A binary of a platform Readable does
// not report gives no task a bound.
func (img *Image) Bound(entry, base string, top int64, opts Options) Bound {
	if !Readable(string(img.os), string(img.arch)) {
		return Bound{Reason: "the analysis does not read the binaries of " + string(img.os) + "/" + string(img.arch)}
	}

	b := img.function(base)
	if b == nil {
		return Bound{Reason: "no function " + base}
	}

	targets := make(map[string][]string, len(opts.Targets)+1)
	for f, ts := range opts.Targets {
		targets[f] = ts
	}

	targets[img.plain(b.name)] = []string{entry}
	if opts.Cold != "" && opts.Needs == nil {
		opts.Needs = map[string]int64{} // the needs decided, which no one asked for
	}
	opts.Targets = targets
	w := walker{img: img, opts: opts, memo: map[string]result{}, active: map[string]bool{}}
	r := w.depth(base)
	if r.reason != "" {
		return Bound{Reason: r.reason}
	}

	return Bound{Bytes: top + r.bytes + redZone, Path: r.path}
}

// exceptionsOnStacks says why no task of a program for the system os
// has a small stack, or nothing when its tasks may; marked says the
// program's module defines lower.MapsFilesMark, a package of the
// program using os.MapFile, which the compiler decides from what the
// checker recorded, whatever code the linker keeps. On Windows such a
// program may take an exception on a task's stack, a read of a page of
// the mapping the device fails to give, and Windows builds the
// exception's frames there before any handler runs, the CONTEXT, which
// holds as much of the processor's state as the machine has, and the
// dispatcher's own frames, a size no binary holds to read: every task of
// such a program keeps a guarded stack, which holds them and faults at
// its guard rather than below it. Only a program that maps a file pays.
func exceptionsOnStacks(os system, marked bool) string {
	if os != windows || !marked {
		return ""
	}

	return "the program maps a file, a read of which may take an exception on Windows, whose frames the system builds on the task's stack"
}

// function returns the named function, by its name in the binary or,
// in one of macOS, by its name in C, without the leading underscore.
func (img *Image) function(name string) *function {
	if f := img.functions[name]; f != nil || img.os != darwin {
		return f
	}

	return img.functions[symbolPrefix+name]
}

type result struct {
	bytes  int64
	reason string
	path   []string // the functions of the deepest path, the first the one walked
}

// walker finds the deepest path from a function, each function's result
// kept once found, and the functions on the path being walked kept to
// tell a recursion.
type walker struct {
	img    *Image
	opts   Options
	memo   map[string]result
	active map[string]bool
}

func (w *walker) depth(name string) result {
	f := w.img.function(name)
	if f == nil {
		return result{reason: "a call of " + name + ", which is not in the binary"}
	}

	if r, ok := w.memo[f.name]; ok {
		return r
	}

	if w.isCold(f.name) { // the copies the optimizer makes of one cold function share its need, and so its count
		if r, ok := w.memo[w.img.origin(f.name)]; ok {
			return r
		}
	}

	if w.active[f.name] {
		return result{reason: "a recursion through " + w.img.plain(f.name)}
	}

	if f.shared && w.trusted(f.name) {
		return result{reason: "two functions are named " + w.img.plain(f.name) + ", which the analysis takes to be the runtime's own"}
	}

	if w.isSwitch(f.name) {
		return result{bytes: f.frame, path: []string{w.img.plain(f.name)}} // what it runs, it runs on another stack
	}

	if f.unknown != "" {
		return result{reason: f.unknown}
	}

	if f.setsSP {
		return result{reason: w.img.plain(f.name) + " sets the stack pointer"}
	}

	w.active[f.name] = true
	r := w.calls(f)
	delete(w.active, f.name)
	if r.reason == "" {
		r.bytes += f.frame
		r.path = append([]string{w.img.plain(f.name)}, r.path...)
	}

	if w.isCold(f.name) {
		r = w.decided(f, r)
		w.memo[w.img.origin(f.name)] = r
	}

	w.memo[f.name] = r
	return r
}

// decided gives the cold function f, whose own walk gave r, its need
// and returns what a call of it is counted at: with a bound, the need
// is what the path uses, the red zone and, on x86-64, the return
// address of the call with it, and the call is counted at f's frame and
// the deepest of Dispatch, since what f runs, it runs where the stack
// has that room or on the task's guarded stack; with none the need is
// zero, so that the region is run in place, and the call is counted
// whole. A second copy of f the optimizer made, under its own name,
// decides the need with the first: none when either has none, else the
// deeper.
func (w *walker) decided(f *function, r result) result {
	name := w.img.origin(f.name)
	earlier, seen := w.opts.Needs[name]
	if r.reason != "" || (seen && earlier == 0) {
		w.opts.Needs[name] = 0
		return r
	}

	need := r.bytes + redZone
	if w.img.arch == amd64 {
		need += returnAddress
	}

	w.opts.Needs[name] = max(need, earlier)
	cut := result{bytes: f.frame, path: []string{w.img.plain(f.name)}}
	for _, d := range w.opts.Dispatch {
		dr := w.depth(d)
		if dr.reason != "" {
			return r // the runtime's own, which a walk bounds; counted whole when it does not
		}

		if w.img.arch == amd64 {
			dr.bytes += returnAddress
		}

		if dr.bytes > cut.bytes-f.frame {
			cut = result{bytes: f.frame + dr.bytes, path: append([]string{w.img.plain(f.name)}, dr.path...)}
		}
	}

	return cut
}

// calls returns the deepest of f's calls, without f's own frame. A call
// into a shared library, or of a function of the C runtime linked into
// a Windows program, leaves the task unbounded, whatever the function:
// its code is the C library's, which no small stack runs.
func (w *walker) calls(f *function) result {
	var deepest result
	for _, c := range f.calls {
		var r result
		switch c.kind {
		case direct:
			if w.linkedCLibrary(c.target) {
				return result{reason: "a call of " + c.target + ", a function of the C runtime linked into the program" + libraryRule}
			}

			r = w.depth(c.target)
		case library:
			return result{reason: "a call of " + w.img.plain(c.target) + ", a function of a shared library" + libraryRule}
		case threadLocal:
			r = result{bytes: threadLocalFrame, path: []string{threadLocalAccessor}}
		case pointer:
			targets, ok := w.opts.Targets[w.img.origin(f.name)]
			if !ok {
				return result{reason: "a call through a pointer in " + w.img.plain(f.name)}
			}

			for _, t := range targets {
				tr := w.depth(t)
				if tr.reason != "" {
					return tr
				}

				if tr.bytes >= r.bytes {
					r = tr
				}
			}
		}

		if r.reason != "" {
			return r
		}

		if w.img.arch == amd64 {
			r.bytes += returnAddress
		}

		if r.bytes > deepest.bytes || deepest.path == nil {
			deepest = r
		}
	}

	return deepest
}

// linkedCLibrary reports whether the binary's function name is the C
// library's, linked into the program as it is on Windows, which the
// linker's map says: its code is in the binary, and is the C library's
// all the same, never walked. A piece of such a function's code is the
// function's. A function of the program is not the library's, whatever
// its name.
func (w *walker) linkedCLibrary(name string) bool {
	return w.img.os == windows && w.img.cRuntime[baseSymbol(name)]
}

// trusted reports whether the analysis takes the function of name for
// the runtime's own, which it counts by what the runtime's does rather
// than by what it reads of it: a switch, a call made only where the
// stack is no small stack, or a function whose calls through a pointer
// reach targets it is told. A function of the program's that shares
// such a name would be counted as the runtime's.
func (w *walker) trusted(name string) bool {
	_, targets := w.opts.Targets[w.img.origin(name)]
	return targets || w.isSwitch(name) || w.isCold(name)
}

// isCold reports whether name is a function the compiler wrote for a
// cold region, by Cold, the prefix of their names.
func (w *walker) isCold(name string) bool {
	return w.opts.Cold != "" && strings.HasPrefix(w.img.origin(name), w.opts.Cold)
}

func (w *walker) isSwitch(name string) bool {
	if w.opts.InPlace != "" && strings.HasPrefix(w.img.origin(name), w.opts.InPlace) {
		return true
	}

	for _, s := range w.opts.Switches {
		if w.img.origin(name) == s {
			return true
		}
	}

	return false
}

// plain is a symbol's name in C: without the underscore macOS adds to
// every name, and as it is on any other system, whose names may start
// with one of their own.
func (img *Image) plain(name string) string {
	if img.os != darwin {
		return name
	}

	return strings.TrimPrefix(name, symbolPrefix)
}

// origin is the name in C of the function name is, or of the function
// a compiler's copy named name was made of: run for run.isra.0.
func (img *Image) origin(name string) string {
	n, _, _ := strings.Cut(img.plain(name), cloneMark)
	return n
}

// Functions lists the names of the image's functions, sorted, for a
// report or a test.
func (img *Image) Functions() []string {
	var out []string
	for n := range img.functions {
		out = append(out, img.plain(n))
	}

	sort.Strings(out)
	return out
}

// String reports the image as a table of every function, its frame and
// its calls, for a reader of a bound that came out unknown.
func (img *Image) String() string {
	var b strings.Builder
	for _, n := range img.Functions() {
		f := img.function(n)
		fmt.Fprintf(&b, "%s %d", n, f.frame)
		if f.unknown != "" {
			fmt.Fprintf(&b, " (%s)", f.unknown)
		}

		if f.setsSP {
			b.WriteString(" (sets sp)")
		}

		for _, c := range f.calls {
			switch c.kind {
			case direct:
				fmt.Fprintf(&b, " %s", img.plain(c.target))
			case library:
				fmt.Fprintf(&b, " lib:%s", img.plain(c.target))
			case pointer:
				b.WriteString(" *")
			case threadLocal:
				b.WriteString(" tlv")
			}
		}

		b.WriteString("\n")
	}

	return b.String()
}
