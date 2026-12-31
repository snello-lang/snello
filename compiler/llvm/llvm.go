// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package llvm writes a checked Snello program as LLVM IR, which clang
// turns into a native binary over the C runtime, linked unchanged. The
// layouts and the release points are the lowering's, shared through
// compiler/lower, with three layouts the IR alone needs. The emitter reads
// the types, moves and captures the checker recorded and decides
// nothing about ownership. A construct it does not lower yet is an error naming it,
// never silent wrong code.
//
// Every local and parameter lives in a stack slot allocated at the top
// of its function and is read and written through it; the optimizer
// promotes the slots to registers, which is the form LLVM's own
// front ends use. A borrow is the address of the place it lends.
// Expressions compute into registers named in order. A composite value
// is an aggregate register, built with insertvalue and read with
// extractvalue, and a large one the address of memory holding it
// (large.go). A place is a pointer, its parts reached with
// getelementptr. Control flow is blocks and branches: a statement that
// needs a block opens one under a label of its own, and a block
// always ends in a terminator, since the IR allows no instruction
// after one and no block without one.
package llvm

import (
	"bytes"
	"maps"
	"os"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
)

const (
	// maxPasses bounds the writes of a module: the box size grows to the
	// largest closure of copies, which takes one more pass per generic
	// instance nesting another, and a few suffice.
	maxPasses = 8

	// generated is the file name a function of the backend's own is given
	// in the line tables, at no line: the trace of a panic shows no frame
	// of it. entry is the symbol of the module's entry, which calls main,
	// and generatedLine the line its own instructions are at in the
	// generated file: a line, where line zero is the optimizer's mark of
	// code merged from two lines.
	generated     = "<generated>"
	entry         = "main"
	generatedLine = 1

	// localLinkage is a function's, a variable's or a constant's in a
	// module of the whole program, and in a build's where no other module
	// names it; exportLinkage is a function's or variable's in a
	// package's module, which the program's module and the other
	// packages' name: hidden, so that the link internalizes it and the
	// binary exports nothing; sharedLinkage is what more than one module may
	// write, a generic instance, a helper or a trait's table, which the
	// linker keeps one of, each the same by construction. packageFile
	// starts the source file name of a package's module, its path after
	// it, the same for every program.
	localLinkage  = "internal "
	exportLinkage = "hidden "
	sharedLinkage = "linkonce_odr hidden "
	packageFile   = "snello package "

	// methodSpace begins a method's symbol before its type's own
	// (lower.MethodName), which a package's type's begins with the
	// package's prefix: sn_sn_io_Discard_Write is io's.
	methodSpace = "sn_"

	// coldCallAttrs mark a call on a path a program seldom takes: never
	// inlined there, and the path laid out apart from the usual one.
	// coldFunctionAttrs mark the functions of a cold region (cold.go)
	// the same way: never written into their callers, and seldom run.
	coldCallAttrs     = " noinline cold"
	coldFunctionAttrs = " noinline cold"

	// smallNumbers are the integers a printed value's text is a view of a
	// constant for, 0 to 99, in the module's table smallNumbersName, as
	// most numbers printed are small.
	smallNumbers     = 100
	smallNumbersName = "sn_small_numbers"

	// symbolPart joins the symbol of a function to the name of a part
	// of it written as a function of its own, a closure, a defer's thunk
	// or a spawn's task, sn_main$func1: a byte no symbol made of a Snello
	// name holds, and not the dot an optimizer marks its copies with,
	// sn_main.cold, which the stack's analysis passes over.
	symbolPart = "$"

	// staticElemRoom is the bytes an element of a static array is written
	// in at most, its type and a 64-bit integer's twenty digits and sign,
	// what the array's text is grown by for each.
	staticElemRoom = 32

	// memcpyName and memcpyDecl are the intrinsic that copies bytes, which
	// a byte copy, the store of a constant table and the copy of a large
	// value are written with; memsetName and memsetDecl the one that fills
	// bytes, which a large value is zeroed with; and memmoveName and
	// memmoveDecl the one whose ranges may overlap, which a slice's
	// CopyWithin is written with.
	memcpyName = "llvm.memcpy.p0.p0.i64"

	// wordAlign is the alignment of a word, an i64, a double or a
	// pointer, on every target: the largest any type of the module has.
	wordAlign   = 8
	memcpyDecl  = "declare void @llvm.memcpy.p0.p0.i64(ptr, ptr, i64, i1)"
	memsetName  = "llvm.memset.p0.i64"
	memsetDecl  = "declare void @llvm.memset.p0.i64(ptr, i8, i64, i1)"
	memmoveName = "llvm.memmove.p0.p0.i64"
	memmoveDecl = "declare void @llvm.memmove.p0.p0.i64(ptr, ptr, i64, i1)"

	// releaseUnit and debugUnit say what a compile unit describes: a
	// release build's line tables, of optimized code, with every
	// function's subprogram and symbol, which line tables alone leave
	// out and the trace's table names the function by; and a debug
	// build's full information, of the program's own code, unoptimized.
	releaseUnit = "isOptimized: true, runtimeVersion: 0, emissionKind: LineTablesOnly, debugInfoForProfiling: true"
	debugUnit   = "isOptimized: false, runtimeVersion: 0, emissionKind: FullDebug"

	// plainNameChars are the characters beside letters and digits the
	// IR's names hold unquoted.
	plainNameChars = "$._-"
)

// A Config says how the program is built: with the runtime's checks,
// as snello build -debug asks, and for which processor, since a call
// into the C runtime follows the processor's calling convention
// (abi.go).
type Config struct {
	Debug bool
	Arch  string // amd64 or arm64; the host's when empty
	OS    string // darwin, linux or windows; the host's when empty
}

// An Emitter writes one program as one IR module. The named types,
// the constants, the declarations of the runtime functions called and
// the generated helper functions go into sections of their own,
// written out before the program's functions: the IR reads a module
// in any order, a reader does not.
type Emitter struct {
	reach         lower.Reach // the functions and package variables the program can reach, which alone are written
	cfg           Config
	abi           abi
	section       string // after a function's attributes: the code section of the target's system, quoted
	info          *types.Info
	file          *token.File
	types         bytes.Buffer                    // the named types of the module
	consts        bytes.Buffer                    // string literals and tables, as private constants
	decls         map[string]string               // the runtime functions and globals used, by name, each declared once
	helpers       bytes.Buffer                    // generated functions: droppers, printers, comparers, adapters
	funcs         bytes.Buffer                    // the program's function definitions
	globalDefs    bytes.Buffer                    // the program's top-level variables
	globals       map[*types.Var]bool             // the top-level variables, reached as globals
	localConst    map[*types.Const]string         // the constants declared in a function, each a global of its own
	libConsts     map[*types.Const]bool           // the constants of the standard packages compiled apart the module has written, each module's own (constName)
	namedOthers   []string                        // the functions and variables of other modules the module names, which declareNamed declares
	constArrays   map[string]int64                // the array literals of constants alone, by their text, with their size in bytes: a store of one copies it from a constant of the module
	fn            *function                       // the function being written
	strs          int                             // string constants written so far
	meta          bytes.Buffer                    // the metadata nodes of the line tables: the unit, the files, each function and each location
	nmeta         int                             // metadata nodes written so far
	unit          int                             // the compile unit's node
	dfiles        map[*token.File]int             // each source file's node, the generated file's under nil
	mainAt        token.Position                  // where the program declares main, which the entry is written at
	mainFile      *token.File                     // and the file it is in
	mainName      string                          // and the name the program gives it, which the entry's code is named by
	dlocs         map[dloc]int                    // each location's node
	ownFiles      map[*token.File]bool            // the program's own files, whose functions a debug build leaves unoptimized
	stdFiles      map[*token.File]string          // the standard library's files, named under lower.SourceName's directory
	dir           string                          // the directory a debug build runs in, which the line tables' relative names are from
	dtypes        map[string]int                  // each type's node in a debug build, by the type (debug.go)
	cnodes        map[string]int                  // each C type's node, by its C name (debug.go)
	within        string                          // the name the program gives the function being written, for its closures' names
	symbol        string                          // the symbol of the function being written, which names its closures, defers and spawns, so that no module's names meet another's
	nclosure      int                             // closures of the function being written, counted for their names
	nthunk        int                             // defers of the function being written, counted for their thunks' names
	nspawn        int                             // spawns of the function being written, counted for their stems (spawnStem)
	ncold         int                             // cold regions of the function being written, counted for their stems (coldStem)
	bodyAttrs     string                          // the attributes the next body written carries, a cold region's; taken as it is written
	bodyProofs    instructionSet                  // the instructions the next body written is compiled for beside those its parameters prove; taken as it is written (instructions.go)
	keptByName    []string                        // the variables the analysis of the linked program finds by name, which no optimization may merge or remove (keptNames)
	constants     map[string]value                // the constant written for each constant value lent, by its text: its type and its global
	seq           int                             // values and deferred calls registered so far, ordering what a return releases
	boxWords      int                             // the words a function value's box has: the program's largest closure of copies, at least minBoxWords
	boxNeed       int                             // the words a closure of copies written in this pass needed beyond boxWords, which the next pass gives every box
	state         map[string]bool                 // the named types and helpers written so far
	hashing       []*types.Named                  // the declared types whose hash is being written in place, one met again holding itself
	features      map[string]string               // the attribute groups of the functions compiled for more than the target, each with the features it adds (instructions.go)
	walked        []*types.Named                  // the structs the walk under way for a proof has met, kept to be used again (instructions.go)
	members       map[string][]int                // for an aggregate type laid out with padding members, where each of its parts is among them (aggregate)
	bodies        map[string]string               // each named struct type\'s body, for a constant of it written member by member (staticValue)
	namedScalars  map[string]int64                // each named type's scalars, recorded where its body is written, for large (large.go)
	scalarCounts  map[string]int64                // the scalars of each IR type large was asked of, worked out once (large.go)
	namedBytes    map[string]int64                // each named type's size in bytes, recorded where its body is written (large.go)
	aggregates    map[string]string               // the body of an aggregate by its parts\' IR types joined, laid out once (aggregate)
	alignedTypes  map[types.Type]bool             // whether a type carries an Align attribute\'s alignment, per type (anyAligned)
	naturalAligns map[string]int64                // each named type's alignment as the IR gives it, its members' largest, without an Align attribute's
	namedAligns   map[string]int64                // each named type's alignment, its body's, recorded where the body is written
	seen          map[string]bool                 // the unsupported constructs reported so far
	guards        map[*types.Named]bool           // whether dropping a value of a declared type runs a Drop method (drop.go)
	subst         map[*types.TypeParam]types.Type // the type arguments of the instance being written (mono.go)
	partCopy      map[*types.Part]lower.PartCopy  // the copy of each loop over a type's parts being written, its field (stmt.go)
	generics      map[*types.Func]*ast.FuncDecl   // the generic functions and methods, written per instance
	libraries     []lower.Library                 // the libraries, whose files hold the declarations of those of packages compiled apart
	files         map[*ast.FuncDecl]*token.File   // the source file of each generic declaration, for the positions in an instance's errors
	external      map[*types.Var]bool             // the library variables the runtime defines
	runtime       map[string]bool                 // the library functions the runtime defines, by name, called under its convention
	announced     map[string]string               // of those, the C functions a package binds, by name, and the stub each is called through
	statics       []owned                         // the top-level variables the module defines owning something, dropped when main returns or by the package's exit function
	lazy          map[*types.Var]bool             // the top-level variables made on first use, since their initializer is a call; reached through a getter
	lazies        []owned                         // the lazy variables the module defines owning something, dropped as statics are if they were made
	making        []*types.Var                    // the lazy variables whose initializer is being written, which names their cells itself
	part          modulePart                      // which of the program's code the module holds
	pkg           string                          // the path of the standard package a package's module holds
	deps          map[string]bool                 // that package and those it imports, directly or not, the only ones its module reads
	linkage       string                          // the linkage of the next function writeBody writes, which it then resets to localLinkage
	exports       map[string]string               // a library module's: the declaration of each function and variable it defines for the program's module to name, by name
	groups        []string                        // the definitions given a COMDAT group of their own name, which the module declares
	done          map[string]bool                 // the instances asked for, by name
	work          []instance                      // the instances still to write
	registers     []string                        // the register names written so far, %t1 at 1, each made once for every function that numbers that far
	slots         []string                        // the slot names, %s1 at 1, the same way
	spare         []*function                     // the records of functions written, kept for the next ones with their buffers and tables
	errors        []string
}

// A modulePart is which of the program's code a module holds: all of
// it; one standard package's, every function of it that is not
// generic, reached or not, its variables, and what that code needs,
// with the declarations of what it names of the packages it imports;
// or the program's, the rest, with the declarations of what it names
// of the standard packages. A closure, a defer or a spawn is named
// after the function that writes it, which no other module's code is,
// and a function's name in the trace is in its own line tables.
type modulePart int

const (
	wholeProgram modulePart = iota
	programPart
	packagePart
)

// A function being written: its instructions; the allocas of its
// locals and temporaries, written at the top of the entry block; the
// slot of each variable; the loops open at this point, with the labels
// break and continue jump to; the frames of the scopes open, with the
// variables to drop at their end (drop.go); the temporaries of the
// statement being written; the deferred calls; the expressions a
// defer evaluated early; how a captured variable is reached inside a
// closure; the signature; a counter naming registers and blocks; and
// whether the current block has ended in a terminator.
type function struct {
	body       bytes.Buffer
	allocas    bytes.Buffer
	subprogram int    // the metadata node of its subprogram, 0 for a function of the backend's own
	scope      int    // the node its locations are in when not the subprogram: the entry's, in the generated file
	loc        string // the metadata node of the location its instructions are at, "!n"
	vars       map[*types.Var]string
	loops      []loop
	frames     []frame
	temps      []owned
	defers     []deferred
	pre        map[ast.Expr]string
	captured   map[*types.Var]string
	sig        *types.Signature
	tmp        int
	terminated bool
	result     string // the slot its returns store the result in, once one has, and exit the block that returns it
	into       bool   // its result is large, written into the caller's memory at intoParam (large.go)
	exit       string
	file       int    // the node of its subprogram's file, which its variables and blocks are in
	line       int    // the line of the statement being written
	artificial bool   // a function of the backend's own, all at line zero in a debug build, which a debugger steps through
	self       string // the slot holding the running task for its guards, once one is registered (taskSlot)

	instructions instructionSet // what it is compiled for beside the target's, by the proofs it holds (instructions.go)
}

// A loop open at this point: the label continue jumps to, the one
// break jumps to, and the index of its body's frame.
type loop struct {
	next, end string
	frame     int
}

// A deferred call: the record its defer statement saved into, whose
// first member is the flag saying the statement ran; the function that
// makes the call from the record; and when the statement registered
// it.
type deferred struct {
	rec   string
	thunk string
	seq   int
}

// Exports gives what the standard packages' modules define that a
// program's module written with boxes of words words may name; or, when
// the packages' code needs a larger box, the size it needs, which the
// program's module is written again with, so that every module of a
// build has boxes of one size.
type Exports func(words int) (named *Named, need int, err error)

// Named is what the standard packages' modules define that another
// module may name: the declaration of each function and variable, by
// name, the package that defines it, and the packages each package's
// module names in turn, which a build that links it links too. A Named
// a build makes reads a package's entry only when a module names one of
// its symbols, found by the symbol's prefix (Lazy).
type Named struct {
	Decls  map[string]string
	Owners map[string]string
	Refs   map[string][]string

	prefixes map[string]string      // each package's symbol prefix, lower.StdPrefix, by which a name is found its package
	load     func(path string) bool // reads the entry of the package at path into the Named, false when there is none
	tried    map[string]bool        // the packages load was asked for
	missing  bool                   // a package a module named had no entry
}

// A Package is the module of one standard package, by its import path,
// with the declarations of what it defines that another module may
// name, by name, the packages whose functions and variables it names,
// which a build that links it links too, and the size of a function
// value's box it is written with.
type Package struct {
	Path    string
	Module  []byte
	Exports map[string]string
	Refs    []string
	Words   int
}

// An Error lists the constructs the emitter cannot lower yet, one per
// line with the position of its first use.
type Error struct {
	Unsupported []string
}

// A dloc identifies a location: a line in a scope.
type dloc struct {
	scope int
	line  int
}

// Emit writes the IR module for a checked file, a program of one, and
// the library packages it imports; EmitFiles takes a main package of
// several files.
func Emit(cfg Config, file *token.File, f *ast.File, info *types.Info, libraries ...lower.Library) ([]byte, error) {
	return EmitFiles(cfg, []*token.File{file}, []*ast.File{f}, info, libraries...)
}

// EmitFiles writes the IR module for a checked main package, its files
// parsed into one FileSet, and the library packages it imports, each
// after the ones it imports. info must hold the Defs, Uses and Types
// the checker recorded for all of them; the files resolve the positions
// in error messages.
//
// The box of a function value has one size in the whole module, since
// it is part of every function type, and the size is found before any
// type is written, from the closures the checker recorded. A closure in
// a generic function copies values of its instance's types, which are
// known only as the instance is written; when one needs a larger box
// than the module was written with, the module is written again with
// that size, which settles in a pass or two.
func EmitFiles(cfg Config, files []*token.File, fs []*ast.File, info *types.Info, libraries ...lower.Library) ([]byte, error) {
	target, err := targetABI(cfg.Arch, cfg.OS)
	if err != nil {
		return nil, err
	}

	if err := lower.CheckPrefixes(libraries); err != nil {
		return nil, err
	}

	reach := lower.Reached(info, libraries, fs, false) // once: what a pass writes, whatever its boxes
	words := minBoxWords
	for pass := 0; ; pass++ {
		out, need, _, _, err := emitPass(cfg, target, words, files, fs, info, libraries, reach, wholeProgram, "", nil)
		if err != nil || need == 0 {
			return out, err
		}

		if pass == maxPasses { // a box that must hold more than itself, which no Copy value is
			return nil, &Error{[]string{files[0].Name() + ": the LLVM backend does not support a closure whose copies need a box of " + strconv.Itoa(need) + " words yet"}}
		}

		words = need
	}
}

// NamedOf is the Named of the modules packages.
func NamedOf(packages []Package) *Named {
	n := &Named{Decls: map[string]string{}, Owners: map[string]string{}, Refs: map[string][]string{}}
	for _, p := range packages {
		n.add(p.Path, p.Exports, p.Refs)
	}

	return n
}

// Lazy returns a Named of the standard packages of paths that reads
// nothing until a module names a symbol: then it reads, through load,
// the entry of the package the symbol's prefix names, once.
func Lazy(paths []string, load func(path string) bool) *Named {
	n := NamedOf(nil)
	n.prefixes, n.load, n.tried = make(map[string]string, len(paths)), load, map[string]bool{}
	for _, path := range paths {
		n.prefixes[lower.StdPrefix(path)] = path
	}

	return n
}

// ExitOrder returns the packages of linked in the order their exit
// functions run: each before the packages its code names, whose code
// its variables' drops may call, and in order of path otherwise.
func (n *Named) ExitOrder(linked []string) []string {
	var order []string // each after the packages it names
	done := map[string]bool{}
	var visit func(path string)
	visit = func(path string) {
		if done[path] || !slices.Contains(linked, path) {
			return
		}

		done[path] = true
		for _, ref := range n.Refs[path] {
			visit(ref)
		}

		order = append(order, path)
	}

	for _, path := range linked {
		visit(path)
	}

	slices.Reverse(order)
	return order
}

// Missing reports whether a module named a package that had no entry,
// whose declarations a build then makes by writing the packages' modules.
func (n *Named) Missing() bool { return n.missing }

// Linked returns the packages a module that names the functions and
// variables names links: those that define them, and every package
// those name in turn, in order of path.
func (n *Named) Linked(names []string) []string {
	work := packagesOf(names, n.Owners)
	linked := map[string]bool{}
	for len(work) > 0 {
		path := work[len(work)-1]
		work = work[:len(work)-1]
		if !linked[path] {
			linked[path] = true
			n.read(path)
			work = append(work, n.Refs[path]...)
		}
	}

	return slices.Sorted(maps.Keys(linked))
}

// decl returns the declaration of the function or variable name, reading
// the entry of its package the first time one of its symbols is asked
// for, and whether some package defines it. It takes the name's bytes as
// the module's text holds them, which a lookup reads without a copy.
func (n *Named) decl(name []byte) (string, bool) {
	if decl, ok := n.Decls[string(name)]; ok || n.load == nil {
		return decl, ok
	}

	path := n.packageOf(name)
	if path == "" || n.tried[path] {
		return "", false
	}

	n.read(path)
	decl, ok := n.Decls[string(name)]
	return decl, ok
}

// packageOf returns the package whose symbol prefix name begins with,
// the longest, so that unicode/utf8's names are not unicode's, or "";
// a method's, the prefix its type's symbol begins with.
func (n *Named) packageOf(name []byte) string {
	if k := len(methodSpace); len(name) > 2*k && string(name[:k]) == methodSpace && string(name[k:2*k]) == methodSpace {
		name = name[k:]
	}

	path := ""
	for i := range len(name) {
		if name[i] == '_' {
			if p, ok := n.prefixes[string(name[:i+1])]; ok {
				path = p
			}
		}
	}

	return path
}

// read reads the entry of the package at path, once, noting when there
// is none.
func (n *Named) read(path string) {
	if n.load == nil || n.tried[path] {
		return
	}

	n.tried[path] = true
	if !n.load(path) {
		n.missing = true
	}
}

// add notes the package at path, which defines exports and names refs.
func (n *Named) add(path string, exports map[string]string, refs []string) {
	for name, decl := range exports {
		n.Decls[name], n.Owners[name] = decl, path
	}

	n.Refs[path] = refs
}

// EmitProgram is EmitFiles for a build whose standard packages are
// compiled apart (EmitPackages): the program's own code, the instances
// of the generic functions it uses, the library's among them, and the
// declarations of what it names of the standard packages, which
// exports gives for the size of box the module is written with. It
// returns the module and the packages it links, those whose functions
// and variables it names and those they name in turn (Named.Linked),
// whose exit functions its main calls.
func EmitProgram(cfg Config, files []*token.File, fs []*ast.File, info *types.Info, exports Exports, libraries ...lower.Library) ([]byte, []string, error) {
	target, err := targetABI(cfg.Arch, cfg.OS)
	if err != nil {
		return nil, nil, err
	}

	if err := lower.CheckPrefixes(libraries); err != nil {
		return nil, nil, err
	}

	reach := lower.Reached(info, libraries, fs, true) // once: what a pass writes, whatever its boxes
	words := minBoxWords
	for pass := 0; ; pass++ {
		out, need, _, linked, err := emitPass(cfg, target, words, files, fs, info, libraries, reach, programPart, "", exports)
		if err != nil || need == 0 {
			return out, linked, err
		}

		if pass == maxPasses {
			return nil, nil, &Error{[]string{files[0].Name() + ": the LLVM backend does not support a closure whose copies need a box of " + strconv.Itoa(need) + " words yet"}}
		}

		words = need
	}
}

// EmitPackages writes each standard package among libraries as a module
// of its own, each after the ones it imports, with boxes of at least
// words words: every function of the package that is not generic,
// reached by the program or not, its variables, and the instances and
// helpers that code needs, with the declarations of what it names of
// the packages it imports. A package's module reads that package and
// those it imports alone, and names what it writes as every module
// does, after the declarations and the functions that write it, so
// that the program shapes its text through the size of a function
// value's box alone, which the program's closures set (EmitFiles): one
// written for a box of that size serves every program.
func EmitPackages(cfg Config, words int, files []*token.File, fs []*ast.File, info *types.Info, libraries ...lower.Library) ([]Package, error) {
	target, err := targetABI(cfg.Arch, cfg.OS)
	if err != nil {
		return nil, err
	}

	if err := lower.CheckPrefixes(libraries); err != nil {
		return nil, err
	}

	var paths []string
	for _, l := range libraries {
		if l.Std && !slices.Contains(paths, l.Path) {
			paths = append(paths, l.Path)
		}
	}

	reach := lower.Everything(libraries)
	words = max(words, minBoxWords)
	for pass := 0; ; pass++ {
		packages, need, err := emitPackages(cfg, target, words, files, fs, info, libraries, reach, paths)
		if err != nil || need == 0 {
			return packages, err
		}

		if pass == maxPasses {
			return nil, &Error{[]string{files[0].Name() + ": the LLVM backend does not support a closure whose copies need a box of " + strconv.Itoa(need) + " words yet"}}
		}

		words = need
	}
}

// emitPackages writes the module of each package of paths, in order,
// once with boxes of at least words words, each given the declarations
// of the ones before it; it returns the larger size a closure needed,
// writing no more, or zero when every closure fit.
func emitPackages(cfg Config, target abi, words int, files []*token.File, fs []*ast.File, info *types.Info, libraries []lower.Library, reach lower.Reach, paths []string) ([]Package, int, error) {
	named := NamedOf(nil)
	before := func(int) (*Named, int, error) { return named, 0, nil }
	packages := make([]Package, 0, len(paths))
	for _, path := range paths {
		module, need, made, others, err := emitPass(cfg, target, words, files, fs, info, libraries, reach, packagePart, path, before)
		if err != nil || need > 0 {
			return nil, need, err
		}

		refs := packagesOf(others, named.Owners)
		named.add(path, made, refs)
		packages = append(packages, Package{Path: path, Module: module, Exports: made, Refs: refs, Words: words})
	}

	return packages, 0, nil
}

// packagesOf returns the packages of the names, by owners, each once,
// in order of path.
func packagesOf(names []string, owners map[string]string) []string {
	var paths []string
	for _, name := range names {
		if path, ok := owners[name]; ok && !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}

	slices.Sort(paths)
	return paths
}

// emitPass writes the module of part once with boxes of at least words
// words, and returns it with the larger size a closure needed, or zero
// when every closure fit; the module of the standard package pkg comes
// back with the declarations of what it defines, which another
// module's named gives it.
func emitPass(cfg Config, target abi, words int, files []*token.File, fs []*ast.File, info *types.Info, libraries []lower.Library, reach lower.Reach, part modulePart, pkg string, named Exports) ([]byte, int, map[string]string, []string, error) {
	e := &Emitter{
		reach:         reach,
		cfg:           cfg,
		abi:           target,
		section:       sectionOf(cfg.OS),
		info:          info,
		file:          files[0],
		dfiles:        make(map[*token.File]int),
		dlocs:         make(map[dloc]int),
		decls:         make(map[string]string),
		state:         make(map[string]bool),
		features:      make(map[string]string),
		namedAligns:   make(map[string]int64),
		members:       make(map[string][]int),
		bodies:        make(map[string]string),
		namedScalars:  make(map[string]int64),
		namedBytes:    make(map[string]int64),
		aggregates:    make(map[string]string),
		alignedTypes:  make(map[types.Type]bool),
		naturalAligns: make(map[string]int64),
		seen:          make(map[string]bool),
		guards:        make(map[*types.Named]bool),
		generics:      make(map[*types.Func]*ast.FuncDecl),
		libraries:     libraries,
		files:         make(map[*ast.FuncDecl]*token.File),
		external:      make(map[*types.Var]bool),
		runtime:       make(map[string]bool),
		announced:     make(map[string]string),
		done:          make(map[string]bool),
		globals:       make(map[*types.Var]bool),
		lazy:          make(map[*types.Var]bool),
		localConst:    make(map[*types.Const]string),
		libConsts:     make(map[*types.Const]bool),
		boxWords:      words,
		part:          part,
		pkg:           pkg,
		deps:          dependencies(libraries, pkg),
		linkage:       localLinkage,
		exports:       make(map[string]string),
	}
	if cfg.Debug { // what a debug build alone describes and marks (debug.go)
		if !e.exported() { // a package's module names its files under StdSources alone, which need no directory, so that its text is the same wherever a program is built
			e.dir, _ = os.Getwd() // the compile directory, as a C compiler records its own, none when it cannot be read: a release build records none, so that the linker writes no map of the objects into its binary
		}
		e.dtypes, e.cnodes = make(map[string]int), make(map[string]int)
		e.ownFiles = make(map[*token.File]bool, len(files)+len(libraries))
		for _, f := range files {
			e.ownFiles[f] = true
		}

		for _, l := range libraries {
			e.ownFiles[l.File] = !l.Std // a package of the program's own is its own code too
		}
	}

	e.stdFiles = lower.StdFiles(libraries)

	kind := releaseUnit
	if cfg.Debug {
		kind = debugUnit
	}

	unitFile, unitName := files[0], e.sourceName(files[0].Name())
	if part == packagePart { // the same unit for every program, whose files the module's text then does not name
		unitFile = nil
	}

	e.unit = e.metaNode("distinct !DICompileUnit(language: DW_LANG_C99, file: !" + strconv.Itoa(e.dfile(unitFile, unitName)) + ", producer: \"snello\", " + kind + ")")
	e.sizeBoxes()
	units := append([]lower.Library(nil), libraries...)
	for i, f := range fs {
		units = append(units, lower.Library{File: files[i], Syntax: f})
	}

	apart := make(map[*types.Package]bool)
	for i, u := range units {
		if part == packagePart && !e.deps[u.Path] { // what the package cannot name, whatever else the program loads
			continue
		}

		if part == programPart && u.Std { // a package compiled apart, read from its declarations, which its export data gives without its syntax
			if !apart[u.Pkg] {
				apart[u.Pkg] = true
				e.packageDecls(u.Pkg)
			}

			continue
		}

		e.file = u.File
		owns := e.owns(u)
		for _, d := range u.Syntax.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				fn := info.Defs[d.Name].(*types.Func)
				if d.Body == nil {
					e.runtime[lower.FuncName(fn)] = true // the runtime's, called as C is called
					if !u.Std {
						e.announced[lower.FuncName(fn)] = lower.AnnouncedName(fn) // a package's C, which may wait, called through the stub that says so
					}
				}

				e.generic(d, fn) // noted before any body can call it
			case *ast.TraitDecl:
				for _, m := range d.Methods {
					if fn, ok := info.Defs[m.Name].(*types.Func); ok && m.Body != nil {
						e.generics[fn], e.files[m] = m, u.File // a default method is written once per implementing type
					}
				}
			case *ast.VarDecl:
				if owns || part == packagePart && u.Std { // a package's module names the variables of those it uses, which their own modules define
					e.varDecl(d, i < len(libraries), owns)
				}
			}
		}
	}

	for _, u := range units {
		if !e.owns(u) {
			continue
		}

		e.file = u.File
		for _, d := range u.Syntax.Decls {
			if d, ok := d.(*ast.FuncDecl); ok {
				fn := info.Defs[d.Name].(*types.Func)
				if !e.isGeneric(fn) && e.reach.Func(fn) {
					e.funcDecl(d)
				}
			}
		}
	}

	e.file = files[0]
	e.instances()
	switch part {
	case wholeProgram, programPart:
		e.mainFunc()
		e.instances() // what main's drops of the variables asked for
	case packagePart:
		e.exitFunc()
		e.instances()
	}

	if len(e.errors) > 0 {
		return nil, 0, nil, nil, &Error{e.errors}
	}

	if e.boxNeed > e.boxWords {
		return nil, e.boxNeed, nil, nil, nil
	}

	var taken []string // what the pass returns with the module: the names it takes from other modules, or for a program's module the packages it links
	if named != nil {  // a declaration of each function and variable of another module's the module names
		defined, need, err := named(e.boxWords)
		if err != nil || need > e.boxWords {
			return nil, need, nil, nil, err
		}

		e.declareNamed(defined)
		taken = e.namedOthers
		if part == programPart {
			taken = defined.Linked(e.namedOthers)
			e.exitsFunc(taken, defined)
		}
	}

	sources := make([]string, len(files))
	for i, f := range files {
		sources[i] = f.Name()
	}

	source := e.sourceName(files[0].Name())
	if part == packagePart {
		sources = []string{source}
	}

	var out bytes.Buffer
	put(&out, "; Emitted by the Snello compiler from ", strings.Join(sources, ", "), ". Do not edit.\n")
	put(&out, "source_filename = ", strconv.Quote(source), "\n")
	put(&out, "target triple = ", strconv.Quote(triple(cfg.Arch, cfg.OS)), "\n\n")
	put(&out, "%sn_string = type { ptr, i64, i64 }\n%sn_slice = type { ptr, i64, i64 }\n%sn_map = type { ptr, ptr, ptr, ptr, i64, i64, i64, i64 }\n%sn_trait = type { ptr, ptr }\n%sn_map_type = type { i64, i64, ptr, ptr, ptr, ptr, i64, i64 }\n%sn_case = type { ptr, ptr, i8, i8 }\n")
	out.Write(e.types.Bytes())
	out.WriteString("\n")
	sort.Strings(e.groups)
	for _, name := range e.groups {
		put(&out, "$", name, " = comdat any\n")
	}

	out.Write(e.consts.Bytes())
	names := make([]string, 0, len(e.decls))
	for name := range e.decls {
		names = append(names, name)
	}

	sort.Strings(names)
	for _, name := range names {
		put(&out, e.decls[name], "\n")
	}

	out.WriteString("\n")

	out.Write(e.globalDefs.Bytes())
	e.keptNames(&out)
	e.mapsFilesMark(&out)
	out.Write(e.helpers.Bytes())
	out.Write(e.funcs.Bytes())
	e.lineTables(&out)
	groups := make([]string, 0, len(e.features))
	for g := range e.features {
		groups = append(groups, g)
	}

	sort.Strings(groups)
	for _, g := range groups { // the target's attributes and the features added, which Targeted fills too
		put(&out, "attributes", g, " = { \"snello-target\"=\"unset\" ", featureMark, "=\"", e.features[g], "\" }\n")
	}

	out.WriteString(emptyGroup) // every function's attributes, which Targeted fills with the target's (target.go): last, as it looks for it
	var made map[string]string
	if e.exported() {
		made = e.exports
	}

	return quoteNames(out.Bytes()), 0, made, taken, nil
}

// mapsFilesMark writes, into the program's module for Windows, the
// variable lower.MapsFilesMark when a package of the program uses
// os.MapFile, listed in llvm.used, which the linker keeps where
// llvm.compiler.used is the optimizer's alone: the analysis of the
// linked program finds it by its name and gives the program's tasks
// guarded stacks.
func (e *Emitter) mapsFilesMark(out *bytes.Buffer) {
	forWindows := e.cfg.OS == windows || e.cfg.OS == "" && runtime.GOOS == windows
	if e.part == packagePart || !forWindows || !lower.UsesMapFile(e.info) {
		return
	}

	put(out, "@", lower.MapsFilesMark, " = global i8 1\n")
	put(out, "@llvm.used = appending global [1 x ptr] [ptr @", lower.MapsFilesMark, "], section \"llvm.metadata\"\n\n")
}

// keptNames writes the module's list of the variables the compiler may
// neither remove nor merge with another, llvm.compiler.used, of the
// variables found by name in the linked program: the linker may still
// leave out one nothing reaches.
func (e *Emitter) keptNames(out *bytes.Buffer) {
	if len(e.keptByName) == 0 {
		return
	}

	put(out, "@llvm.compiler.used = appending global [", strconv.Itoa(len(e.keptByName)), " x ptr] [")
	for i, name := range e.keptByName {
		if i > 0 {
			out.WriteString(", ")
		}

		put(out, "ptr @", name)
	}

	out.WriteString("], section \"llvm.metadata\"\n\n")
}

// dataLinkage returns the linkage of the module's variable or constant
// name, of the type typed, its qualifier first, and in a module another
// names notes its declaration for that one to name: hidden there,
// internal anywhere else.
func (e *Emitter) dataLinkage(name, typed string) string {
	if !e.exported() {
		return localLinkage
	}

	e.exports[name] = "@" + name + " = external hidden " + typed
	return exportLinkage
}

// owns reports whether the module holds the code of the unit u: every
// unit for the whole program, a package's own for its module, and the
// rest, the standard library's aside, for the program's.
func (e *Emitter) owns(u lower.Library) bool {
	switch e.part {
	case packagePart:
		return u.Std && u.Path == e.pkg
	case programPart:
		return !u.Std
	}

	return true
}

// dependencies is the standard package pkg, by its path, and every
// package among libraries it uses, directly or not: those it imports
// and those the checker loaded for it (lower.Library's Uses); none for
// no package.
func dependencies(libraries []lower.Library, pkg string) map[string]bool {
	if pkg == "" {
		return nil
	}

	imports := map[string][]string{}
	for _, l := range libraries {
		imports[l.Path] = l.Uses // each file of the package has the package's
	}

	deps := map[string]bool{}
	work := []string{pkg}
	for len(work) > 0 {
		path := work[len(work)-1]
		work = work[:len(work)-1]
		if !deps[path] {
			deps[path] = true
			work = append(work, imports[path]...)
		}
	}

	return deps
}

// exported reports whether another module names what the module
// defines: a package's, which the program's and the other packages' do.
func (e *Emitter) exported() bool {
	return e.part == packagePart
}

// sourceName is the module's source file name: the program's first
// file's, name, for a module of the program's own, and one the same for
// every program for a package's.
func (e *Emitter) sourceName(name string) string {
	if e.part == packagePart {
		return packageFile + e.pkg
	}

	return name
}

// declareNamed declares each function and variable of exports, the
// standard packages', that the module's text names and does not define,
// so that a module calls into a package's as into the runtime, and
// notes each name in namedOthers, once.
func (e *Emitter) declareNamed(exports *Named) {
	for _, text := range []*bytes.Buffer{&e.consts, &e.globalDefs, &e.helpers, &e.funcs} {
		b := text.Bytes()
		for i := 0; i < len(b); i++ {
			if b[i] != '@' {
				continue
			}

			j := i + 1
			for j < len(b) && nameByte(b[j]) {
				j++
			}

			if decl, ok := exports.decl(b[i+1 : j]); ok {
				name := string(b[i+1 : j])
				e.namedOthers = append(e.namedOthers, name) // whatever else declared it, the package that defines it is linked
				e.declare(name, decl)
			}

			i = j - 1
		}
	}

	slices.Sort(e.namedOthers)
	e.namedOthers = slices.Compact(e.namedOthers)
}

// helperLinkage is the linkage of a function or constant the backend
// writes of its own, which either module of a split program may write.
func (e *Emitter) helperLinkage() string {
	if e.part == wholeProgram {
		return localLinkage
	}

	return sharedLinkage
}

// group returns what puts the definition name, of linkage link, in a
// COMDAT group of its own name when link is sharedLinkage, so that a
// link keeps one of the copies more than one module may write:
// Windows' linker refuses a second definition outside a group as a
// duplicate, and Linux's leaves the other copy out. A package's
// definition another module names, exportLinkage, is in a group of its
// own too, so that a link that does not optimize, a debug build's,
// leaves it out alone where nothing reaches it: every function of the
// program's is in one named section, which a section per function does
// not split. macOS's objects have no groups, and its linker leaves out
// each function apart; a shared definition there is weak alone. data
// says whether name is a variable's or a constant's, whose group is
// written after its value.
func (e *Emitter) group(name, link string, data bool) string {
	if link != sharedLinkage && link != exportLinkage {
		return ""
	}

	if system := e.cfg.OS; system == darwin || system == "" && runtime.GOOS == darwin {
		return ""
	}

	e.groups = append(e.groups, name)
	if data {
		return ", comdat"
	}

	return " comdat"
}

// quoteNames quotes each name of the module, a global's after @, a
// type's after % or a COMDAT group's after $, that holds a byte past
// ASCII, a Snello name of another script's letters: the IR's plain names
// hold letters, digits and plainNameChars alone, and LLVM's own printer
// quotes any other name as it writes it. A string and a comment are left
// as they are. A module all of ASCII, nearly every one, comes back as it
// is.
func quoteNames(module []byte) []byte {
	if !slices.ContainsFunc(module, func(c byte) bool { return c >= utf8.RuneSelf }) {
		return module
	}

	out := make([]byte, 0, len(module)+len(module)/64)
	for i := 0; i < len(module); i++ {
		c := module[i]
		switch {
		case c == '"': // a string or a quoted name, to its end, past each escaped byte
			j := i + 1
			for j < len(module) && module[j] != '"' {
				if module[j] == '\\' {
					j++
				}

				j++
			}

			end := min(j+1, len(module))
			out = append(out, module[i:end]...)
			i = end - 1
		case c == ';': // a comment, to the line's end
			j := i
			for j < len(module) && module[j] != '\n' {
				j++
			}

			out = append(out, module[i:j]...)
			i = j - 1
		case c == '@' || c == '%' || c == '$':
			j, wide := i+1, false
			for j < len(module) && nameByte(module[j]) {
				wide = wide || module[j] >= utf8.RuneSelf
				j++
			}

			out = append(out, c)
			if wide {
				out = append(append(append(out, '"'), module[i+1:j]...), '"')
			} else {
				out = append(out, module[i+1:j]...)
			}

			i = j - 1
		default:
			out = append(out, c)
		}
	}

	return out
}

// nameByte reports whether c may be in a name: a letter, a digit, one
// of plainNameChars, or a byte of a letter past ASCII.
func nameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= utf8.RuneSelf || strings.IndexByte(plainNameChars, c) >= 0
}

// mainFunc writes the module's main: the runtime set up, the program's
// main, the top-level variables dropped, the program's and, in the
// program's module of a build, those of each standard package it links
// (exitsFunc), and the runtime's verdict.
func (e *Emitter) mainFunc() {
	e.declare("sn_init", "declare void @sn_init(i32, ptr)")
	e.declare("sn_finish", "declare i32 @sn_finish()")
	outer := e.begin(nil)
	at := e.mainAt
	if e.mainFile == nil { // a program of no main, which only a test emits: the entry is the generated file's
		at = token.Position{Filename: generated}
	}

	e.fn.subprogram = e.subprogramNode(entry, e.mainName, e.mainFile, at, "") // the entry is main's, at main's position and under its name, its first instruction at main's line: the optimizer writes main into it, and a trace names the entry's code main
	e.fn.loc = e.locationAt(e.mainAt.Line)
	e.inst("call void @sn_init(i32 %argc, ptr %argv)")
	e.fn.scope = e.metaNode("!DILexicalBlockFile(scope: !" + strconv.Itoa(e.fn.subprogram) + ", file: !" + strconv.Itoa(e.dfile(nil, generated)) + ", discriminator: 0)") // the rest is the generated file's
	e.fn.loc = "!" + strconv.Itoa(e.metaNode("!DILocation(line: "+strconv.Itoa(generatedLine)+", column: 0, scope: !"+strconv.Itoa(e.fn.scope)+")"))
	e.inst("call void @sn_main()")
	settled := e.rt("sn_tasks_settled", "i1") // a task still running may use a package variable: then the exit frees them, and no Drop runs
	drops, done := e.block("exit.drops"), e.block("exit.done")
	e.branch(settled.s, drops, done)
	e.label(drops)
	e.dropPackageVars()
	if e.part == programPart {
		e.inst("call void @" + lower.ExitsName + "()") // the packages linked, which exitsFunc writes once they are known
	}

	e.jump(done)
	e.label(done)
	code := e.op("call i32 @sn_finish()", "i32")
	e.inst("ret i32 " + code.s)
	put(&e.funcs, "define i32 @main(i32 %argc, ptr %argv)", funcAttrs, e.section, " !dbg !", strconv.Itoa(e.fn.subprogram), " {\nentry:\n")
	e.end(&e.funcs, outer)
	e.funcs.WriteString("}\n")
}

// exitFunc writes the function that drops a standard package's
// variables, those of its module holding something, as main drops the
// program's (lower.ExitName): the program's main calls it whichever of
// them the program reached, since the package's own code may have made
// any.
func (e *Emitter) exitFunc() {
	name := lower.ExitName(e.pkg)
	outer := e.begin(nil)
	e.fn.subprogram = e.subprogramNode(name, "", nil, token.Position{Filename: generated}, "")
	e.fn.scope = e.fn.subprogram
	e.fn.loc = "!" + strconv.Itoa(e.metaNode("!DILocation(line: 0, column: 0, scope: !"+strconv.Itoa(e.fn.subprogram)+")"))
	e.dropPackageVars()
	e.inst("ret void")
	e.exports[name] = "declare hidden void @" + name + "()"
	put(&e.funcs, "define ", exportLinkage, "void @", name, "()", funcAttrs, e.section, " !dbg !", strconv.Itoa(e.fn.subprogram), " {\nentry:\n")
	e.end(&e.funcs, outer)
	e.funcs.WriteString("}\n")
}

// exitsFunc writes the function main calls to drop the variables of
// the standard packages linked, by the exit function of each, a package
// before those its code names (Named.ExitOrder): a package not linked
// ran no code, so made no variable.
func (e *Emitter) exitsFunc(linked []string, named *Named) {
	put(&e.funcs, "define internal void @", lower.ExitsName, "()", funcAttrs, e.section, " {\nentry:\n")
	for _, path := range named.ExitOrder(linked) {
		name := lower.ExitName(path)
		e.declare(name, named.Decls[name])
		put(&e.funcs, "  call void @", name, "()\n")
	}

	e.funcs.WriteString("  ret void\n}\n\n")
}

// dropPackageVars drops the module's variables holding something, the
// last declared first, each made on first use only when it was made.
func (e *Emitter) dropPackageVars() {
	for i := len(e.statics) - 1; i >= 0; i-- {
		e.dropOf(e.statics[i].slot, e.statics[i].typ, token.NoPos)
	}

	for i := len(e.lazies) - 1; i >= 0; i-- {
		madeBy := e.lazies[i].slot
		if e.lazies[i].made != "" {
			madeBy = e.lazies[i].made
		}

		state := e.op("load atomic i32, ptr "+madeBy+"_lazy acquire, align 4", "i32")
		made := e.op("icmp eq i32 "+state.s+", 2", "i1")
		drop, skip := e.block("drop"), e.block("skip")
		e.branch(made.s, drop, skip)
		e.label(drop)
		e.dropOf(e.lazies[i].slot, e.lazies[i].typ, token.NoPos)
		e.jump(skip)
		e.label(skip)
	}
}

// begin starts writing a function and returns the one being written
// before, which end takes back. The record comes from the ones kept
// by end when there is one, so that a module of thousands of functions
// grows a function's buffers and tables from nothing a few times, not
// once per function.
func (e *Emitter) begin(sig *types.Signature) *function {
	outer := e.fn
	if n := len(e.spare); n > 0 {
		e.fn = e.spare[n-1]
		e.spare = e.spare[:n-1]
		e.fn.sig = sig
	} else {
		e.fn = &function{vars: make(map[*types.Var]string), pre: make(map[ast.Expr]string), sig: sig}
	}

	return outer
}

// end writes the function being written into section, its allocas
// before its body, keeps its record emptied for the next begin, and
// goes back to writing outer.
func (e *Emitter) end(section *bytes.Buffer, outer *function) {
	f := e.fn
	section.Write(f.allocas.Bytes())
	section.Write(f.body.Bytes())
	f.body.Reset()
	f.allocas.Reset()
	clear(f.vars)
	clear(f.pre)
	f.loops, f.frames, f.temps, f.defers = f.loops[:0], f.frames[:0], f.temps[:0], f.defers[:0]
	f.captured, f.sig, f.tmp, f.terminated, f.subprogram, f.loc = nil, nil, 0, false, 0, ""
	f.scope, f.file, f.line, f.artificial, f.result, f.exit, f.self = 0, 0, 0, false, "", "", ""
	f.into, f.instructions = false, 0
	e.spare = append(e.spare, f)
	e.fn = outer
}

func (e *Error) Error() string {
	return strings.Join(e.Unsupported, "\n")
}

// unsupported records a construct the backend does not handle yet,
// once per construct: the first position is enough to act on.
func (e *Emitter) unsupported(pos token.Pos, what string) {
	if e.seen[what] {
		return
	}

	e.seen[what] = true
	e.errors = append(e.errors, e.file.Position(pos).String()+": the LLVM backend does not support "+what+" yet")
}

// refused records at pos a program the language refuses that only the
// backend sees, an instance of a generic function or type the checker
// did not, once per message, in the words the checker would use.
func (e *Emitter) refused(pos token.Pos, msg string) {
	if e.seen[msg] {
		return
	}

	e.seen[msg] = true
	e.errors = append(e.errors, e.file.Position(pos).String()+": "+msg)
}

// bug reports at pos what the backend found that the compiler's own
// passes should have made impossible, once each: a compiler bug,
// reported where it is found and not as a symbol the link cannot find.
func (e *Emitter) bug(pos token.Pos, what string) {
	if e.seen[what] {
		return
	}

	e.seen[what] = true
	e.errors = append(e.errors, e.file.Position(pos).String()+": a compiler bug: "+what)
}

// declare records the declaration of a runtime function or an
// external global the module uses, once.
func (e *Emitter) declare(name, decl string) {
	e.decls[name] = decl
}

// packageDecls notes the functions the runtime defines of the standard
// package pkg, compiled apart, called as C is called, from its
// declarations alone. It takes the declarations read so far
// (types.Scope.Held), which hold every function the module names: the
// walk of what the program reaches (lower.Reached) read every body the
// module writes instances from before the module is written, and with
// them what they name. The module takes the rest of what it needs of
// such a package as it meets it: a generic function by its having a
// declaration (isGeneric), a variable by its being the package's
// (varSlot), and a constant as it names it (constName).
func (e *Emitter) packageDecls(pkg *types.Package) {
	scope := pkg.Scope()
	for _, name := range scope.Held() {
		switch obj := scope.Lookup(name).(type) {
		case *types.Func:
			e.packageFunc(obj)
		case *types.TypeName:
			if t, ok := obj.Type().(*types.Named); ok && t.Obj() == obj {
				for _, m := range t.OwnMethods() { // as its file declares them
					e.packageFunc(m)
				}
			}
		}
	}
}

// packageFunc notes a function of a standard package compiled apart
// that the runtime defines.
func (e *Emitter) packageFunc(fn *types.Func) {
	if fn.Bound() {
		e.runtime[lower.FuncName(fn)] = true // the runtime's, called as C is called
	}
}

// isGeneric reports whether fn is a generic function or method, written
// once per instance: one the module writes from its syntax, noted before
// any body is written (generic), or, in the program's module, any other
// with a declaration, which is a standard package's compiled apart, a
// trait's default method among them, written once per implementing
// type. A method has no package of its own to tell it by.
func (e *Emitter) isGeneric(fn *types.Func) bool {
	return e.generics[fn] != nil || e.part == programPart && fn.HasDecl()
}

// compiledApart reports whether pkg is a standard package compiled
// apart from the program's module, whose declarations the module takes
// from its export data.
func (e *Emitter) compiledApart(pkg *types.Package) bool {
	return e.part == programPart && pkg != nil && pkg.Standard()
}

// genericDecl returns the declaration the instances of the generic
// function or method fn are written from: one of a package compiled
// apart is read the first time an instance asks for it, so that a build
// reads the bodies it writes instances of and no other.
func (e *Emitter) genericDecl(fn *types.Func) *ast.FuncDecl {
	if e.generics[fn] == nil && e.isGeneric(fn) {
		if d := fn.Decl(); d != nil {
			e.generics[fn], e.files[d] = d, fileOf(e.libraries, d.Pos())
		}
	}

	return e.generics[fn]
}

// packageVar notes a variable of a standard package compiled apart that
// the program reaches: the runtime's, which the module declares, or one
// the package's module defines, named through its getter when it is
// made on first use.
func (e *Emitter) packageVar(v *types.Var) {
	if !e.reach.Var(v) {
		return
	}

	e.globals[v] = true
	switch v.Pkg().Init(v) {
	case types.InitNone:
		e.external[v] = true
		e.declare(lower.ObjName(v), "@"+lower.ObjName(v)+" = external global "+e.irType(v.Type(), v.Pos()))
	case types.InitMade:
		e.lazy[v] = true
	}
}

// constName returns the symbol of the global of the top-level constant
// c: a local constant's own, or the constant's, which the program's
// module of a build writes as its own the first time it names one of a
// standard package compiled apart, from its value or its literal, as
// each module writes the constants it declares.
func (e *Emitter) constName(c *types.Const) string {
	if sym, ok := e.localConst[c]; ok {
		return sym
	}

	sym := lower.ObjName(c)
	if !e.compiledApart(c.Pkg()) || e.libConsts[c] {
		return sym
	}

	e.libConsts[c] = true
	x := c.Literal()
	if x == nil {
		x = lower.Literal(e.info, c.Val(), c.Type(), c.Pos())
	}

	t := e.irType(c.Type(), c.Pos())
	value := e.staticValue(x, c.Type())
	if value == "" {
		e.bug(c.Pos(), "the value of "+c.Name()+", a constant of a package compiled apart, is not one written as it is")
		return sym
	}

	put(&e.globalDefs, "@", sym, " = ", localLinkage, "constant ", t, " ", value, "\n")
	return sym
}

// fileOf returns the file of the libraries that holds pos, or nil.
func fileOf(libraries []lower.Library, pos token.Pos) *token.File {
	for _, l := range libraries {
		if l.File != nil && l.File.Holds(pos) {
			return l.File
		}
	}

	return nil
}

// varDecl writes a top-level variable or constant as a global of the
// module. A constant is written from the value the checker folded; a
// variable's value must be a literal, a number, character, boolean or
// string, a negated number, or a struct or an array of such, or it is
// made the first time the variable is used, since the module runs
// nothing before main. A variable of numbers alone is read-only data. A
// library variable declared without a value is the runtime's, defined in
// it under the variable's name; a program's variable without a value
// starts at zero. A variable that may come to own something, by
// assignment, is dropped when main returns, so that a debug build
// reports what the program itself leaked. A variable the module does not
// define, define false, a standard package's in another module, is
// noted as a global and for main's drops alone, and the package's
// module defines it.
func (e *Emitter) varDecl(d *ast.VarDecl, library, define bool) {
	if len(d.Names) > 1 && len(d.Values) == 1 { // var a, b = pair(): one call gives every name its value
		e.tupleVarDecl(d, define)
		return
	}

	for i, name := range d.Names {
		if d.Const && name.Name == "_" {
			continue // its value was checked, and nothing reads it
		}

		obj := e.info.Defs[name]
		if v, ok := obj.(*types.Var); ok {
			if !e.reach.Var(v) { // no reached code uses it, so it is never made
				continue
			}

			e.globals[v] = true
		}

		t := e.irType(obj.Type(), name.Pos())
		if library && i >= len(d.Values) {
			e.external[obj.(*types.Var)] = true
			e.declare(lower.ObjName(obj), "@"+lower.ObjName(obj)+" = external global "+t)
			continue
		}

		if v, ok := obj.(*types.Var); ok && v.Pkg().Init(v) == types.InitMade { // made on its first use, as every module that names it reads alike
			if define {
				e.lazyVar(v, name, d.Values[i], t)
			} else {
				e.lazy[v] = true
			}

			continue
		}

		value := zero(t)
		if i < len(d.Values) {
			if value = e.staticValue(d.Values[i], obj.Type()); value == "" {
				if d.Const {
					e.unsupported(name.Pos(), "a top-level const whose value is not a literal")
				} else {
					e.bug(name.Pos(), "a package variable's value the checker holds static (types.InitStatic) is not one written as it is")
				}

				return
			}
		}

		qualifier := "global "
		if d.Const || readOnly(obj.Type()) {
			qualifier = "constant "
		} else if define && needsDrop(obj.Type()) { // dropped at the exit by the module that defines it
			e.statics = append(e.statics, owned{slot: "@" + lower.ObjName(obj), typ: obj.Type()})
		}

		switch {
		case d.Const: // a constant is each module's own, local to it, so that no name of the library's meets the runtime's
			put(&e.globalDefs, "@", lower.ObjName(obj), " = ", localLinkage, qualifier, t, " ", value, "\n")
		case define:
			put(&e.globalDefs, "@", lower.ObjName(obj), " = ", e.dataLinkage(lower.ObjName(obj), qualifier+t), qualifier, t, " ", value, "\n")
		}
	}
}

// lazyVar writes a top-level variable whose initializer is a call, or
// anything else that is not a literal: the cell, zero until made; the
// runtime's lazy beside it; the initializer as a function of its own,
// an assignment to the cell written as any statement is; and the
// getter every use of the variable goes through, which makes it on
// the first.
func (e *Emitter) lazyVar(v *types.Var, name *ast.Ident, value ast.Expr, t string) {
	e.lazyVarOf(v, name, value, t, []*ast.Ident{name})
}

// lazyVarOf is lazyVar for v, one of the variables names its initializer
// value gives values to, each the cell of the assignment its
// initializer is: var a, b = pair() makes a and b with one call.
func (e *Emitter) lazyVarOf(v *types.Var, name *ast.Ident, value ast.Expr, t string, names []*ast.Ident) {
	e.lazy[v] = true
	g := "@" + lower.ObjName(v)
	cells := make([]ast.Expr, len(names))
	for i, n := range names {
		cell := &ast.Ident{NamePos: n.NamePos, Name: n.Name}
		if nv, ok := e.info.Defs[n].(*types.Var); ok {
			e.info.Uses[cell] = nv
			e.info.Types[cell] = nv.Type()
		}

		cells[i] = cell
	}

	body := &ast.BlockStmt{List: []ast.Stmt{&ast.AssignStmt{Lhs: cells, TokPos: name.NamePos, Tok: token.ASSIGN, Rhs: []ast.Expr{value}}}}
	e.making = e.making[:0]
	for _, n := range names {
		if nv, ok := e.info.Defs[n].(*types.Var); ok {
			e.making = append(e.making, nv)
		}
	}

	e.writeFunction(lower.LazyInit(lower.ObjName(v)), name.Name+".init", types.NewSignature(nil, nil, nil), body, name.Pos())
	e.making = nil
	e.declare("sn_lazy_make", "declare void @sn_lazy_make(ptr, ptr, ptr)")
	put(&e.globalDefs, g, " = ", e.dataLinkage(g[1:], "global "+t), "global ", t, " zeroinitializer, align ", e.alignOf(t), "\n", g, "_lazy = ", e.dataLinkage(g[1:]+"_lazy", "global { i32, ptr }"), "global { i32, ptr } zeroinitializer\n")
	sp := e.subprogramNode(g+"_get", "", nil, token.Position{Filename: generated}, "")
	loc := e.metaNode("!DILocation(line: 0, column: 0, scope: !" + strconv.Itoa(sp) + ")")
	at := ", !dbg !" + strconv.Itoa(loc)
	getter := localLinkage
	if e.exported() {
		getter = exportLinkage
		e.exports[g[1:]+"_get"] = "declare hidden ptr " + g + "_get()"
	}

	put(&e.funcs, "define ", getter, "ptr ", g, "_get()", funcAttrs, e.section, " !dbg !", strconv.Itoa(sp), " {\nentry:\n  %state = load atomic i32, ptr ", g, "_lazy acquire, align 4", at, "\n  %unmade = icmp ne i32 %state, 2", at, "\n  br i1 %unmade, label %make, label %done", at, "\nmake:\n  call void @sn_lazy_make(ptr ", g, "_lazy, ptr @", lower.LazyInit(lower.ObjName(v)), ", ptr ", e.constBytes(name.Name), ")", at, "\n  br label %done", at, "\ndone:\n  ret ptr ", g, at, "\n}\n\n")
	if needsDrop(v.Type()) {
		e.lazies = append(e.lazies, owned{slot: g, typ: v.Type()})
	}
}

// tupleVarDecl writes the variables of var a, b = pair(), whose one
// call gives every name its value: all of them when the program reaches
// any, since the call stores into each. The first variable is made on
// first use as lazyVar makes one, its initializer the assignment of the
// call's results to every name, and each other's getter makes the
// first before it gives its own global, so that the call runs once.
func (e *Emitter) tupleVarDecl(d *ast.VarDecl, define bool) {
	var first *types.Var
	reached := false
	for _, name := range d.Names {
		if v, ok := e.info.Defs[name].(*types.Var); ok {
			reached = reached || e.reach.Var(v)
			if first == nil {
				first = v
			}
		}
	}

	if !reached {
		return
	}

	for _, name := range d.Names { // each a global before the first's initializer names them
		if v, ok := e.info.Defs[name].(*types.Var); ok {
			e.globals[v] = true
			e.lazy[v] = true
		}
	}

	for _, name := range d.Names {
		v, ok := e.info.Defs[name].(*types.Var)
		if !ok {
			continue
		}

		t := e.irType(v.Type(), name.Pos())
		switch {
		case !define: // a package's variable, which another module names through its getter and its own drops
		case v == first:
			e.lazyVarOf(v, name, d.Values[0], t, d.Names)
		default:
			e.followerVar(v, first, t)
		}
	}
}

// placed writes the constant of the aggregate type t whose parts are the
// constants parts, each typed, in order: as they are when the type has
// no padding member, and else each at its place among the members, the
// padding members zero.
func (e *Emitter) placed(t string, parts []string) string {
	where, ok := e.members[t]
	if !ok {
		return "{ " + strings.Join(parts, ", ") + " }"
	}

	body := e.bodies[t]
	if body == "" {
		body = t // a literal aggregate is its own body
	}

	members := irMembers(body)
	out := make([]string, len(members))
	for i, m := range members {
		out[i] = m + " zeroinitializer"
	}

	for i, part := range parts {
		out[where[i]] = part
	}

	return "{ " + strings.Join(out, ", ") + " }"
}

// followerVar writes the global of v and its getter, which makes first,
// whose initializer gives v its value too, before it gives v's global.
func (e *Emitter) followerVar(v, first *types.Var, t string) {
	g := "@" + lower.ObjName(v)
	put(&e.globalDefs, g, " = ", e.dataLinkage(g[1:], "global "+t), "global ", t, " zeroinitializer, align ", e.alignOf(t), "\n")
	getter := localLinkage
	if e.exported() {
		getter = exportLinkage
		e.exports[g[1:]+"_get"] = "declare hidden ptr " + g + "_get()"
	}

	put(&e.funcs, "define ", getter, "ptr ", g, "_get()", funcAttrs, e.section, " {\nentry:\n  call ptr @", lower.ObjName(first), "_get()\n  ret ptr ", g, "\n}\n\n")
	if needsDrop(v.Type()) {
		e.lazies = append(e.lazies, owned{slot: g, typ: v.Type(), made: "@" + lower.ObjName(first)})
	}
}

// staticArray writes the array literal x, of type at, as a constant a
// global can have, its elements in order and the rest zero, when each
// element written is one; empty otherwise, for a value made as any
// other is.
//
// The text is written in one buffer, and an integer literal of an
// integer array, as a table's every element is, has its digits written
// into it in place, so that a table of a thousand words costs a few
// allocations and not several for each word.
func (e *Emitter) staticArray(x *ast.CompositeLit, at *types.Array) string {
	elem := e.irType(at.Elem(), x.Pos())
	integers := isInteger(at.Elem())
	var b strings.Builder
	b.Grow(int(at.Len()) * staticElemRoom)
	b.WriteByte('[')
	var digits [staticElemRoom]byte
	for i := 0; i < int(at.Len()); i++ {
		if i > 0 {
			b.WriteString(", ")
		}

		b.WriteString(elem)
		b.WriteByte(' ')
		if i >= len(x.Elts) {
			b.WriteString(zero(elem))
			continue
		}

		if lit, ok := x.Elts[i].(*ast.BasicLit); ok && integers && lit.Kind == token.INT {
			if n, err := strconv.ParseUint(lit.Value, 0, 64); err == nil { // base 0 reads 0x, 0b, 0o and _, as literalOf does
				b.Write(strconv.AppendInt(digits[:0], int64(n), 10))
				continue
			}
		}

		v := e.staticValue(x.Elts[i], at.Elem())
		if v == "" {
			return ""
		}

		b.WriteString(v)
	}

	b.WriteByte(']')
	return b.String()
}

// readOnly reports whether a package variable of type t holds nothing
// that changes once it is made, so that its global is a constant of
// the binary's read-only data: a number, a boolean or an array of
// such. A package variable is never assigned; a lock or an atomic,
// which change in place, and a string or a slice, which own a block,
// are not of these.
func readOnly(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return u.Info()&(types.IsNumeric|types.IsBoolean) != 0
	case *types.Array:
		return readOnly(u.Elem())
	}

	return false
}

// staticValue writes x as a constant a global of type t can have: a
// number, character, boolean or string literal, the negation of a
// number, or a struct literal of such, with the live flag of a Drop
// type set. It is empty for anything else.
func (e *Emitter) staticValue(x ast.Expr, t types.Type) string {
	switch x := lower.Folded(e.info, x).(type) {
	case *ast.BasicLit:
		return e.literal(x).s
	case *ast.Ident:
		if x.Name == "true" || x.Name == "false" {
			return x.Name
		}
	case *ast.UnaryExpr:
		if lit, ok := x.X.(*ast.BasicLit); ok && x.Op == token.SUB {
			v := e.literal(lit)
			if isFloat(t) {
				f, _ := strconv.ParseFloat(lit.Value, 64)
				return hexFloat(-f, bits(t))
			}

			n, _ := strconv.ParseInt(v.s, 10, 64)
			return strconv.FormatInt(-n, 10)
		}
	case *ast.ParenExpr:
		return e.staticValue(x.X, t)
	case *ast.CompositeLit:
		if at, ok := t.Underlying().(*types.Array); ok {
			return e.staticArray(x, at)
		}

		st, ok := t.Underlying().(*types.Struct)
		if !ok {
			return ""
		}

		parts := make([]string, st.NumFields())
		for i := range parts {
			parts[i] = e.irType(st.Field(i).Type(), x.Pos()) + " " + zero(e.irType(st.Field(i).Type(), x.Pos()))
		}

		for _, elt := range x.Elts {
			kv := elt.(*ast.KeyValueExpr)
			key := kv.Key.(*ast.Ident)
			i := fieldIndex(st, key.Name)
			v := e.staticValue(kv.Value, st.Field(i).Type())
			if v == "" {
				return ""
			}

			parts[i] = e.irType(st.Field(i).Type(), x.Pos()) + " " + v
		}

		for _, i := range lower.LeftOut(st, x) { // a field left out takes its default
			v := e.staticValue(st.Default(i), st.Field(i).Type())
			if v == "" {
				return ""
			}

			parts[i] = e.irType(st.Field(i).Type(), x.Pos()) + " " + v
		}

		if hasDrop(t) {
			parts = append(parts, "i1 true")
		}

		return e.placed(e.irType(t, x.Pos()), parts)
	}

	return ""
}

// funcDecl writes a function: its parameters stored into slots of
// their own at the top, its body, and the drops and terminator the
// body's end needs. Snello's main becomes sn_main, which the module's
// main calls after the runtime is set up; a method is a function named
// after its type whose first parameter is the receiver; a function
// declared without a body is the runtime's and needs nothing written.
func (e *Emitter) funcDecl(d *ast.FuncDecl) {
	if d.Body == nil {
		return
	}

	fn := e.info.Defs[d.Name].(*types.Func)
	sig := fn.Type().(*types.Signature)
	name := lower.FuncName(fn)
	if recv := sig.Recv(); recv != nil {
		name = lower.MethodName(recv.Type(), d.Name.Name)
	} else if owner := lower.TypeOwner(e.info, d); owner != nil { // func Point.Parse: named after its type, as a method is
		name = lower.MethodName(owner, d.Name.Name)
	}

	if e.exported() {
		e.linkage = exportLinkage // another module may call it
	}

	e.writeFunction(name, lower.DisplayName(fn, lower.RecvType(sig), nil), sig, d.Body, d.Pos())
}

// paramTypes returns the types of a function's parameters as its
// definition lists them, each a type and its name, for its declaration.
func paramTypes(list []string) []string {
	types := make([]string, len(list))
	for i, p := range list {
		types[i] = p
		if j := strings.LastIndex(p, " %"); j >= 0 {
			types[i] = p[:j]
		}
	}

	return types
}

// writeFunction writes a function or method under the given name, and
// the name the program gives it: its definition with the receiver as
// the first parameter, and its body.
func (e *Emitter) writeFunction(name, display string, sig *types.Signature, body *ast.BlockStmt, pos token.Pos) {
	params := sig.Params()
	if recv := sig.Recv(); recv != nil {
		params = append([]*types.Var{recv}, params...)
	}

	e.writeBody(name, display, sig, params, nil, nil, body, pos)
}

// metaNode writes one metadata node and returns its number.
func (e *Emitter) metaNode(text string) int {
	e.nmeta++
	put(&e.meta, "!", strconv.Itoa(e.nmeta), " = ", text, "\n")
	return e.nmeta
}

// dfile is the node of the source file f, read as name, or of the
// generated file for nil, written once, named from the directory the
// build runs in, as a C compiler names one, the standard library's
// under its directory (lower.SourceName).
func (e *Emitter) dfile(f *token.File, name string) int {
	if n, ok := e.dfiles[f]; ok {
		return n
	}

	n := e.metaNode("!DIFile(filename: " + strconv.Quote(lower.SourceName(name, e.stdFiles[f])) + ", directory: " + strconv.Quote(e.dir) + ")")
	e.dfiles[f] = n
	return n
}

// location is the node of the location at pos in the function being
// written, "!n", written once a line.
func (e *Emitter) location(pos token.Pos) string {
	return e.locationAt(e.lineOf(pos))
}

// locationAt is the node of the location at line in the function being
// written.
func (e *Emitter) locationAt(line int) string {
	scope := e.scopeNow()
	if e.cfg.Debug && e.fn.artificial {
		line = 0 // the backend's own code, which a debugger steps through
	}

	k := dloc{scope, line}
	n, ok := e.dlocs[k]
	if !ok {
		n = e.metaNode("!DILocation(line: " + strconv.Itoa(line) + ", column: 0, scope: !" + strconv.Itoa(scope) + ")")
		e.dlocs[k] = n
	}

	return "!" + strconv.Itoa(n)
}

// subprogram writes the node of the function being written, of the
// symbol name and the program's name display, at the file and line of
// pos, or at no line of the generated file for a function of the
// backend's own, and gives the function its first location. Every
// function of the module has one, since the optimizer drops the
// locations of a function it writes into one that has none, and the
// program's functions are written into the module's main and into the
// helpers.
func (e *Emitter) subprogram(name, display string, pos token.Pos, typ string) {
	p, f := token.Position{Filename: generated}, (*token.File)(nil)
	if pos.IsValid() {
		p, f = e.file.Position(pos), e.file
	}

	e.fn.subprogram = e.subprogramNode(name, display, f, p, typ)
	e.fn.file, e.fn.line = e.dfile(f, p.Filename), p.Line
	e.fn.loc = e.locationAt(p.Line)
}

// subprogramNode writes the node of the function of the symbol name at
// p, a position of the program's file f or of the generated file for
// nil, of the type typ, a function of no type given for none. A
// function the program names, display, is named so, which the trace's
// table, read from the linked code's line tables, prints for its
// frames, with its symbol beside the name as its linkage name, which
// the table names it by wherever the optimizer wrote it. In a debug
// build a function of the program's own has no linkage name, which a
// debugger would show and stop at in place of the name: it is never
// written into another there, and the table finds its symbol at its
// address. A function of the compiler's own is named by its symbol,
// and one of the generated file is marked as the compiler's, which a
// debugger steps through.
func (e *Emitter) subprogramNode(name, display string, f *token.File, p token.Position, typ string) int {
	file := e.dfile(f, p.Filename)
	if typ == "" {
		typ = "!DISubroutineType(types: !{null})"
	}

	flags := ""
	if e.cfg.Debug && p.Filename == generated {
		flags = "flags: DIFlagArtificial, "
	}

	named := "name: " + strconv.Quote(name)
	switch {
	case display == "":
	case e.cfg.Debug && e.ownFiles[f]:
		named = "name: " + strconv.Quote(display)
	default:
		named = "name: " + strconv.Quote(display) + ", linkageName: " + strconv.Quote(name)
	}

	return e.metaNode("distinct !DISubprogram(" + named + ", scope: !" + strconv.Itoa(file) + ", file: !" + strconv.Itoa(file) + ", line: " + strconv.Itoa(p.Line) + ", type: " + typ + ", scopeLine: " + strconv.Itoa(p.Line) + ", " + flags + "spFlags: DISPFlagDefinition, unit: !" + strconv.Itoa(e.unit) + ")")
}

// lineTables writes what the module's line tables need beside the
// nodes: the unit, which every function names, and the module's flags:
// DWARF, which the trace's table is read from on every system, and for
// a debug build of Windows CodeView too, which the PDB Windows'
// debuggers read is made of.
func (e *Emitter) lineTables(out *bytes.Buffer) {
	flags := []int{e.metaNode("!{i32 7, !\"Dwarf Version\", i32 4}"), e.metaNode("!{i32 2, !\"Debug Info Version\", i32 3}")}
	if e.cfg.Debug && (e.cfg.OS == windows || e.cfg.OS == "" && runtime.GOOS == windows) {
		flags = append(flags, e.metaNode("!{i32 2, !\"CodeView\", i32 1}"))
	}

	var named []string
	for _, f := range flags {
		named = append(named, "!"+strconv.Itoa(f))
	}

	put(out, "!llvm.dbg.cu = !{!", strconv.Itoa(e.unit), "}\n!llvm.module.flags = !{", strings.Join(named, ", "), "}\n")
	out.Write(e.meta.Bytes())
}

// writeBody writes a function under name whose Snello parameters are
// params, after any leading IR parameters written as declared, such as
// a closure's environment. prologue, when not nil, writes instructions
// before the parameters are stored and returns how the body reaches
// each captured variable. A function is written whole into its own
// text, so one can be written while another is being written.
func (e *Emitter) writeBody(name, display string, sig *types.Signature, params []*types.Var, leading []string, prologue func() map[*types.Var]string, body *ast.BlockStmt, pos token.Pos) {
	link := e.linkage
	e.linkage = localLinkage // a closure the body writes is local to the module, whatever the function is
	if name == lower.MainName {
		e.mainAt, e.mainFile, e.mainName = e.file.Position(pos), e.file, display // of this file, which the entry is written after
	}
	outerWithin, outerSymbol, outerClosures, outerThunks, outerSpawns, outerColds := e.within, e.symbol, e.nclosure, e.nthunk, e.nspawn, e.ncold
	e.within, e.symbol, e.nclosure, e.nthunk, e.nspawn, e.ncold = display, name, 0, 0, 0, 0
	attrs, instructions := e.bodyAttrs, e.bodyProofs|e.proven(params)
	e.bodyAttrs, e.bodyProofs = "", 0
	outer := e.begin(sig)
	e.fn.instructions = instructions
	typ := ""
	if e.cfg.Debug {
		typ = e.routineType(sig.Results(), params)
	}

	e.subprogram(name, display, pos, typ)
	list := append([]string(nil), leading...)
	for i, p := range params {
		list = append(list, e.param(value{e.irType(p.Type(), pos), "%a" + strconv.Itoa(i)}))
	}

	result := e.resultType(sig.Results(), pos)
	e.fn.into = e.large(result)

	var env map[*types.Var]string
	if prologue != nil {
		env = prologue()
	}

	e.function(sig, params, env, body)
	result, list = e.definedResult(e.fn.into, result, list)
	if link == exportLinkage {
		e.exports[name] = "declare hidden " + result + " @" + name + "(" + strings.Join(paramTypes(list), ", ") + ")"
	}

	put(&e.funcs, "define ", link, result, " @", name, "(", strings.Join(list, ", "), ")", attrs, e.ownAttrs(), e.instructionAttrs(instructions), e.section, e.group(name, link, false), " !dbg !", strconv.Itoa(e.fn.subprogram), " {\nentry:\n")
	e.end(&e.funcs, outer)
	e.funcs.WriteString("}\n\n")
	e.within, e.symbol, e.nclosure, e.nthunk, e.nspawn, e.ncold = outerWithin, outerSymbol, outerClosures, outerThunks, outerSpawns, outerColds
}

// function writes the body of a function or closure into the function
// being written: the parameters moved into slots of their own, one
// named _ too when it has something to drop, since the caller has given
// it up; the statements, and for a body that falls off its end the drops
// of its parameters and locals and the deferred calls, last registered
// first, or the mark of code the checker proved unreachable. env, when
// not nil, is the closure's environment, reached as closure.go says.
func (e *Emitter) function(sig *types.Signature, params []*types.Var, env map[*types.Var]string, body *ast.BlockStmt) {
	e.fn.captured = env
	e.push(false)
	framed, stays := lower.FramedVariadic(e.info, sig, body)
	for i, p := range params {
		if (p.Name() == "" || p.Name() == "_") && !needsDrop(e.sub(p.Type())) {
			continue // nothing reads it, and there is nothing to drop
		}

		t := e.irType(p.Type(), p.Pos())
		var slot string
		if e.large(t) { // the caller's copy, made for this call alone, is the parameter's slot: the function owns it, changes it and drops it
			slot = "%a" + strconv.Itoa(i)
			e.fn.vars[p] = slot
			e.declareVar(p, slot, i+1)
		} else {
			slot = e.parameter(p, i+1)
			store := "store " + t + " %a" + strconv.Itoa(i) + ", ptr " + slot + ", align " + e.alignOf(t)
			if e.debugging() {
				put(&e.fn.body, "  ", store, "\n") // of the prologue, at no line, as clang writes it, so that a breakpoint on the function stops after it, with the parameter in its slot
			} else {
				e.inst(store)
			}
		}

		if p == framed && !stays { // the body may keep the slice past the call: a buffer of its own, before anything else
			e.unframe(slot, e.sub(p.Type()).(*types.Slice).Elem())
		}

		e.own(slot, e.sub(p.Type()))
	}

	e.stmts(body.List)
	if e.fn.terminated {
		e.popLeft() // the body ended with a statement that left, which dropped everything
	} else if sig.Results() == types.Unit {
		e.leaveFunction(body.Rbrace)
		e.popLeft()
		e.inst("ret void")
	} else {
		e.inst("unreachable")
	}

	e.fn.terminated = true
	e.exitBlock(body.Rbrace)
}

// returnValue writes a return of v: a store into the function's result
// slot and a branch to its one exit block, which exitBlock writes with
// the load and the ret, as clang shapes a function. A result of several
// members returned from several places, an option's flag and value,
// then reaches the optimizer as a slot it takes apart into scalars, one
// phi each, where a ret in each place had it merge them into one phi
// of the whole, which it cannot take apart: the flag of an option stayed
// a value read and tested on every item of a loop over an iterator's
// Next, half again the cost of the loop by hand.
func (e *Emitter) returnValue(v value) {
	if e.fn.result == "" {
		if e.fn.into {
			e.fn.result = intoParam // a large result straight into the caller's memory
		} else {
			e.fn.result = e.slot(e.resultType(e.fn.sig.Results(), token.NoPos))
		}

		e.fn.exit = e.block("return")
	}

	e.store(v, e.fn.result)
	e.jump(e.fn.exit)
}

// exitBlock writes the exit block of a function whose returns stored
// their result, at the line of its closing brace, as clang places an
// epilogue; a function that never returned a value has none.
func (e *Emitter) exitBlock(rbrace token.Pos) {
	if e.fn.exit == "" {
		return
	}

	if e.fn.subprogram != 0 && rbrace.IsValid() {
		e.fn.line = e.lineOf(rbrace)
		e.fn.loc = e.locationAt(e.fn.line)
	}

	e.label(e.fn.exit)
	if e.fn.into {
		e.inst("ret void")
	} else {
		t := e.resultType(e.fn.sig.Results(), rbrace)
		e.inst("ret " + e.load(t, e.fn.result).typed())
	}

	e.fn.terminated = true
}

// resultType writes the IR type a function returns: void for a Snello
// function of no result.
func (e *Emitter) resultType(t types.Type, pos token.Pos) string {
	if t == types.Unit {
		return "void"
	}

	return e.irType(t, pos)
}

// local gives the variable v a stack slot and returns its address;
// parameter gives the arg-th parameter of the function one, which a
// debugger is told is a parameter.
func (e *Emitter) local(v *types.Var) string {
	return e.parameter(v, 0)
}

func (e *Emitter) parameter(v *types.Var, arg int) string {
	slot := e.slot(e.irType(v.Type(), v.Pos()))
	e.fn.vars[v] = slot
	e.declareVar(v, slot, arg)
	return slot
}

// inst writes one instruction of the function being written, given in
// pieces, so that a line is built in the body and not as a string
// first. An instruction after a terminator, which the checker allows
// as code after a return, opens a block of its own.
func (e *Emitter) inst(pieces ...string) {
	e.open()
	e.fn.body.WriteString("  ")
	put(&e.fn.body, pieces...)
	e.located()
	e.fn.body.WriteByte('\n')
}

// located ends an instruction of a function with a subprogram with its
// location, so that the line tables place it and every call carries
// one, which the optimizer asks of a call it may write into its caller.
func (e *Emitter) located() {
	if e.fn.subprogram != 0 {
		put(&e.fn.body, ", !dbg ", e.fn.loc)
	}
}

// open makes sure an instruction can be written: after a terminator,
// which the checker allows as code after a return, a block of its own
// is opened.
func (e *Emitter) open() {
	if e.fn.terminated {
		e.label(e.block("unreachable"))
	}
}

// block returns a fresh block label with the given stem.
func (e *Emitter) block(stem string) string {
	e.fn.tmp++
	return stem + "." + strconv.Itoa(e.fn.tmp)
}

// label opens the block named by a label returned by block.
func (e *Emitter) label(name string) {
	put(&e.fn.body, name, ":\n")
	e.fn.terminated = false
}

// jump ends the current block with an unconditional branch.
func (e *Emitter) jump(to string) {
	e.inst("br label %" + to)
	e.fn.terminated = true
}

// branch ends the current block with a conditional branch on the i1 c.
func (e *Emitter) branch(c, then, els string) {
	e.inst("br i1 " + c + ", label %" + then + ", label %" + els)
	e.fn.terminated = true
}

// branchLikely writes a branch on c that goes to then nearly always:
// the optimizer lays that path straight and keeps the calls on it
// inline, as for x?, whose failure is seldom taken.
func (e *Emitter) branchLikely(c, then, els string) {
	e.declare("llvm.expect.i1", "declare i1 @llvm.expect.i1(i1, i1)")
	expected := e.op("call i1 @llvm.expect.i1(i1 "+c+", i1 true)", "i1")
	e.branch(expected.s, then, els)
}

// temp returns a fresh register name.
func (e *Emitter) temp() string {
	e.fn.tmp++
	return numbered(&e.registers, "%t", e.fn.tmp)
}

// numbered returns the name prefix followed by n, from the names made
// so far, which every function numbers from one: the name is made the
// first time any function counts to n, and read after.
func numbered(names *[]string, prefix string, n int) string {
	for len(*names) <= n {
		*names = append(*names, "")
	}

	if (*names)[n] == "" {
		(*names)[n] = prefix + strconv.Itoa(n)
	}

	return (*names)[n]
}

// op writes an instruction computing into a fresh register of the IR
// type t.
func (e *Emitter) op(s, t string) value {
	return e.compute(t, s)
}

// compute writes the instruction given in pieces, computing into a
// fresh register of the IR type t.
func (e *Emitter) compute(t string, pieces ...string) value {
	r := e.temp()
	e.open()
	put(&e.fn.body, "  ", r, " = ")
	put(&e.fn.body, pieces...)
	e.located()
	e.fn.body.WriteByte('\n')
	return value{t, r}
}

// slot returns the address of a fresh stack slot of the IR type t,
// allocated at the top of the function.
func (e *Emitter) slot(t string) string {
	e.fn.tmp++
	name := numbered(&e.slots, "%s", e.fn.tmp)
	put(&e.fn.allocas, "  ", name, " = alloca ", t, ", align ", e.alignOf(t), "\n")
	return name
}

// spill stores v into a fresh slot and returns the slot's address.
func (e *Emitter) spill(v value) string {
	slot := e.slot(v.typ)
	e.store(v, slot)
	return slot
}

// load reads the value of IR type t at the address p. A large value is
// copied into a slot of its own, which is the value from then on, so
// that a later write at p leaves it as it was read.
func (e *Emitter) load(t, p string) value {
	if e.large(t) {
		slot := e.slot(t)
		e.copyLarge(t, slot, p)
		return value{t, slot}
	}

	return e.compute(t, "load ", t, ", ptr ", p, ", align ", e.alignOf(t))
}

// store writes v at the address p. An array literal of constants alone
// is copied from a constant of the module, so that a table read by a
// changing index is read from the constant itself, where a store of the
// aggregate would have it written element by element at each use. A
// large value is copied from its memory, and its zero written with
// memset.
func (e *Emitter) store(v value, p string) {
	if size, ok := e.constArrays[v.s]; ok && size > 0 {
		e.declare(memcpyName, memcpyDecl)
		e.inst("call void @", memcpyName, "(ptr ", p, ", ptr ", e.constGlobal(v), ", i64 ", strconv.FormatInt(size, 10), ", i1 false)")
		return
	}

	switch {
	case e.inMemory(v):
		e.copyLarge(v.typ, p, v.s)
		return
	case v.s == "zeroinitializer" && e.large(v.typ):
		e.zeroLarge(v.typ, p)
		return
	}

	e.inst("store ", v.typ, " ", v.s, ", ptr ", p, ", align ", e.alignOf(v.typ))
}

// gep returns the address of member i of the aggregate of IR type t
// at the address p.
func (e *Emitter) gep(t, p string, i int) string {
	return e.compute("ptr", "getelementptr inbounds ", t, ", ptr ", p, ", i32 0, i32 ", strconv.Itoa(e.member(t, i))).s
}

// member is where part i of the aggregate type t is among the type's
// members: i itself, unless the type was laid out with padding members
// before an aligned part.
func (e *Emitter) member(t string, i int) int {
	if where, ok := e.members[t]; ok && i < len(where) {
		return where[i]
	}

	return i
}

// elem returns the address of element i, an i64, of the array of
// elements of IR type t starting at the address p.
func (e *Emitter) elem(t, p, i string) string {
	return e.compute("ptr", "getelementptr inbounds ", t, ", ptr ", p, ", i64 ", i).s
}

// extract reads member i of the aggregate value v, of IR type t: of a
// large value, from its memory.
func (e *Emitter) extract(v value, i int, t string) value {
	if e.large(v.typ) {
		if v.s == "zeroinitializer" {
			return value{t, zero(t)}
		}

		return e.load(t, e.gep(v.typ, e.held(v).s, i))
	}

	return e.op("extractvalue "+v.typed()+", "+strconv.Itoa(e.member(v.typ, i)), t)
}

// insert returns the aggregate value agg with member i set to v: a
// large one in a slot of its own, agg copied into it and v written
// over its member, since agg's memory is never written once made. An
// aggregate holding a large member is large itself.
func (e *Emitter) insert(agg, v value, i int) value {
	if e.large(agg.typ) {
		slot := e.slot(agg.typ)
		e.store(agg, slot)
		e.store(v, e.gep(agg.typ, slot, i))
		return value{agg.typ, slot}
	}

	return e.op("insertvalue "+agg.typed()+", "+v.typed()+", "+strconv.Itoa(e.member(agg.typ, i)), agg.typ)
}

// put writes its pieces to b.
func put(b *bytes.Buffer, pieces ...string) {
	for _, p := range pieces {
		b.WriteString(p)
	}
}
