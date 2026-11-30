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
// Expressions compute into registers named in order; a composite
// value is an aggregate register, built with insertvalue and read with
// extractvalue, and a place is a pointer, its parts reached with
// getelementptr. Control flow is blocks and branches: a statement that
// needs a block opens one under a label of its own, and a block
// always ends in a terminator, since the IR allows no instruction
// after one and no block without one.
package llvm

import (
	"bytes"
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
	// module of the whole program, and in a split one where the other
	// module never names it; exportLinkage is a library function's or
	// variable's in the library's module, which the program's module
	// names: hidden, so that the link internalizes it and the binary
	// exports nothing; sharedLinkage is what either module may write, a
	// generic instance, a helper or a trait's table, which the linker
	// keeps one of, the two the same by construction. libraryFile is the
	// source file name of the library's module, the same for every
	// program, since the module's text is its cache's key.
	localLinkage  = "internal "
	exportLinkage = "hidden "
	sharedLinkage = "linkonce_odr hidden "
	libraryFile   = "snello library"

	// coldCallAttrs mark a call on a path a program seldom takes: never
	// inlined there, and the path laid out apart from the usual one.
	coldCallAttrs = " noinline cold"

	// smallNumbers are the integers a printed value's text is a view of a
	// constant for, 0 to 99, in the module's table smallNumbersName, as
	// most numbers printed are small.
	smallNumbers     = 100
	smallNumbersName = "sn_small_numbers"

	// staticElemRoom is the bytes an element of a static array is written
	// in at most, its type and a 64-bit integer's twenty digits and sign,
	// what the array's text is grown by for each.
	staticElemRoom = 32

	// memcpyName and memcpyDecl are the intrinsic that copies bytes, which
	// a byte copy and the store of a constant table are written with, and
	// memmoveName and memmoveDecl the one whose ranges may overlap, which
	// a slice's CopyWithin is written with.
	memcpyName = "llvm.memcpy.p0.p0.i64"

	// wordAlign is the alignment of a word, an i64, a double or a
	// pointer, on every target: the largest any type of the module has.
	wordAlign   = 8
	memcpyDecl  = "declare void @llvm.memcpy.p0.p0.i64(ptr, ptr, i64, i1)"
	memmoveName = "llvm.memmove.p0.p0.i64"
	memmoveDecl = "declare void @llvm.memmove.p0.p0.i64(ptr, ptr, i64, i1)"

	// releaseUnit and debugUnit say what a compile unit describes: a
	// release build's line tables alone, of optimized code, and a debug
	// build's full information, of the program's own code, unoptimized.
	releaseUnit = "isOptimized: true, runtimeVersion: 0, emissionKind: LineTablesOnly"

	// plainNameChars are the characters beside letters and digits the
	// IR's names hold unquoted.
	plainNameChars = "$._-"
	debugUnit      = "isOptimized: false, runtimeVersion: 0, emissionKind: FullDebug"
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
	reach       lower.Reach // the functions and package variables the program can reach, which alone are written
	cfg         Config
	abi         abi
	section     string // after a function's attributes: the code section of the target's system, quoted
	info        *types.Info
	file        *token.File
	types       bytes.Buffer                    // the named types of the module
	consts      bytes.Buffer                    // string literals and tables, as private constants
	decls       map[string]string               // the runtime functions and globals used, by name, each declared once
	helpers     bytes.Buffer                    // generated functions: droppers, printers, comparers, adapters
	funcs       bytes.Buffer                    // the program's function definitions
	globalDefs  bytes.Buffer                    // the program's top-level variables
	globals     map[*types.Var]bool             // the top-level variables, reached as globals
	localConst  map[*types.Const]string         // the constants declared in a function, each a global of its own
	constArrays map[string]int64                // the array literals of constants alone, by their text, with their size in bytes: a store of one copies it from a constant of the module
	fn          *function                       // the function being written
	strs        int                             // string constants written so far
	meta        bytes.Buffer                    // the metadata nodes of the line tables: the unit, the files, each function and each location
	nmeta       int                             // metadata nodes written so far
	unit        int                             // the compile unit's node
	dfiles      map[*token.File]int             // each source file's node, the generated file's under nil
	mainAt      token.Position                  // where the program declares main, which the entry is written at
	mainFile    *token.File                     // and the file it is in
	dlocs       map[dloc]int                    // each location's node
	ownFiles    map[*token.File]bool            // the program's own files, whose functions a debug build leaves unoptimized
	stdFiles    map[*token.File]string          // the standard library's files, named under lower.SourceName's directory
	dir         string                          // the directory a debug build runs in, which the line tables' relative names are from
	dtypes      map[string]int                  // each type's node in a debug build, by the type (debug.go)
	cnodes      map[string]int                  // each C type's node, by its C name (debug.go)
	within      string                          // the name the program gives the function being written, for its closures' names
	nclosure    int                             // closures of the function being written, counted for their names
	traced      []lower.TraceName               // every function written, its symbol and the name the program gives it
	constants   map[string]value                // the constant written for each constant value lent, by its text: its type and its global
	closures    int                             // closures written so far, numbering their functions
	seq         int                             // values and deferred calls registered so far, ordering what a return releases
	tasks       int                             // spawn statements written so far, numbering their trampolines
	boxWords    int                             // the words a function value's box has: the program's largest closure of copies, at least minBoxWords
	boxNeed     int                             // the words a closure of copies written in this pass needed beyond boxWords, which the next pass gives every box
	state       map[string]bool                 // the named types and helpers written so far
	namedAligns map[string]int64                // each named type's alignment, its body's, recorded where the body is written
	seen        map[string]bool                 // the unsupported constructs reported so far
	guards      map[*types.Named]bool           // whether dropping a value of a declared type runs a Drop method (drop.go)
	subst       map[*types.TypeParam]types.Type // the type arguments of the instance being written (mono.go)
	partCopy    map[*types.Part]lower.PartCopy  // the copy of each loop over a type's parts being written, its field (stmt.go)
	generics    map[*types.Func]*ast.FuncDecl   // the generic functions and methods, written per instance
	files       map[*ast.FuncDecl]*token.File   // the source file of each generic declaration, for the positions in an instance's errors
	external    map[*types.Var]bool             // the library variables the runtime defines
	runtime     map[string]bool                 // the library functions the runtime defines, by name, called under its convention
	statics     []owned                         // the top-level variables owning something, dropped when main returns
	lazy        map[*types.Var]bool             // the top-level variables made on first use, since their initializer is a call; reached through a getter
	lazies      []owned                         // the lazy variables owning something, dropped when main returns if they were made
	making      []*types.Var                    // the lazy variables whose initializer is being written, which names their cells itself
	part        modulePart                      // which of the program's code the module holds
	linkage     string                          // the linkage of the next function writeBody writes, which it then resets to localLinkage
	exports     map[string]string               // a library module's: the declaration of each function and variable it defines for the program's module to name, by name
	groups      []string                        // the definitions given a COMDAT group of their own name, which the module declares
	done        map[string]bool                 // the instances asked for, by name
	work        []instance                      // the instances still to write
	registers   []string                        // the register names written so far, %t1 at 1, each made once for every function that numbers that far
	slots       []string                        // the slot names, %s1 at 1, the same way
	spare       []*function                     // the records of functions written, kept for the next ones with their buffers and tables
	errors      []string
}

// A modulePart is which of the program's code a module holds: all of
// it; the library's, every function of a standard package that is not
// generic, its variables, and what that code needs; or the program's,
// the rest, with the declarations of the library's it names.
type modulePart int

const (
	wholeProgram modulePart = iota
	libraryPart
	programPart
)

// A libraryModule is what the library's emitter hands the program's: the
// declarations of what it defines, the functions it names in the trace,
// and its closures and tasks counted, so that the program's own are
// numbered after them and no name is in both modules.
type libraryModule struct {
	exports  map[string]string
	traced   []lower.TraceName
	closures int
	tasks    int
}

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
	exit       string
	file       int  // the node of its subprogram's file, which its variables and blocks are in
	line       int  // the line of the statement being written
	artificial bool // a function of the backend's own, all at line zero in a debug build, which a debugger steps through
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

	reach := lower.Reached(info, libraries, fs) // once: what a pass writes, whatever its boxes
	words := minBoxWords
	for pass := 0; ; pass++ {
		out, need, _, err := emitPass(cfg, target, words, files, fs, info, libraries, reach, wholeProgram, nil)
		if err != nil || need == 0 {
			return out, err
		}

		if pass == maxPasses { // a box that must hold more than itself, which no Copy value is
			return nil, &Error{[]string{files[0].Name() + ": the LLVM backend does not support a closure whose copies need a box of " + strconv.Itoa(need) + " words yet"}}
		}

		words = need
	}
}

// EmitSplit is EmitFiles for a build: the program written as two
// modules, the program's own code and the library's code it reaches, so
// that a build compiles the library's module once and keeps it under
// the hash of its text.
func EmitSplit(cfg Config, files []*token.File, fs []*ast.File, info *types.Info, libraries ...lower.Library) (program, library []byte, err error) {
	target, err := targetABI(cfg.Arch, cfg.OS)
	if err != nil {
		return nil, nil, err
	}

	if err := lower.CheckPrefixes(libraries); err != nil {
		return nil, nil, err
	}

	reach := lower.Reached(info, libraries, fs) // once: what each module writes, whatever its boxes
	words := minBoxWords
	for pass := 0; ; pass++ {
		lib, libNeed, made, err := emitPass(cfg, target, words, files, fs, info, libraries, reach, libraryPart, nil)
		if err != nil {
			return nil, nil, err
		}

		prog, need, _, err := emitPass(cfg, target, words, files, fs, info, libraries, reach, programPart, made)
		if err != nil {
			return nil, nil, err
		}

		need = max(need, libNeed)
		if need == 0 {
			return prog, lib, nil
		}

		if pass == maxPasses {
			return nil, nil, &Error{[]string{files[0].Name() + ": the LLVM backend does not support a closure whose copies need a box of " + strconv.Itoa(need) + " words yet"}}
		}

		words = need
	}
}

// emitPass writes the module of part once with boxes of at least words
// words, and returns it with the larger size a closure needed, or zero
// when every closure fit; the library's module comes back with what the
// program's needs of it, lib, which the program's is given.
func emitPass(cfg Config, target abi, words int, files []*token.File, fs []*ast.File, info *types.Info, libraries []lower.Library, reach lower.Reach, part modulePart, lib *libraryModule) ([]byte, int, *libraryModule, error) {
	e := &Emitter{
		reach:       reach,
		cfg:         cfg,
		abi:         target,
		section:     sectionOf(cfg.OS),
		info:        info,
		file:        files[0],
		dfiles:      make(map[*token.File]int),
		dlocs:       make(map[dloc]int),
		decls:       make(map[string]string),
		state:       make(map[string]bool),
		namedAligns: make(map[string]int64),
		seen:        make(map[string]bool),
		guards:      make(map[*types.Named]bool),
		generics:    make(map[*types.Func]*ast.FuncDecl),
		files:       make(map[*ast.FuncDecl]*token.File),
		external:    make(map[*types.Var]bool),
		runtime:     make(map[string]bool),
		done:        make(map[string]bool),
		globals:     make(map[*types.Var]bool),
		lazy:        make(map[*types.Var]bool),
		localConst:  make(map[*types.Const]string),
		boxWords:    words,
		part:        part,
		linkage:     localLinkage,
		exports:     make(map[string]string),
	}
	if lib != nil { // the program's module, numbered after the library's, its trace naming the library's functions too
		e.closures, e.tasks = lib.closures, lib.tasks
		e.traced = append(e.traced, lib.traced...)
	}

	if cfg.Debug { // what a debug build alone describes and marks (debug.go)
		e.dir, _ = os.Getwd() // the compile directory, as a C compiler records its own, none when it cannot be read: a release build records none, so that the linker writes no map of the objects into its binary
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

	unitFile, unitName := files[0], files[0].Name()
	if part == libraryPart { // the same unit for every program, whose files the module's text then does not name
		unitFile, unitName = nil, libraryFile
	}

	e.unit = e.metaNode("distinct !DICompileUnit(language: DW_LANG_C99, file: !" + strconv.Itoa(e.dfile(unitFile, unitName)) + ", producer: \"snello\", " + kind + ")")
	e.sizeBoxes()
	units := append([]lower.Library(nil), libraries...)
	for i, f := range fs {
		units = append(units, lower.Library{File: files[i], Syntax: f})
	}

	for i, u := range units {
		e.file = u.File
		owns := e.owns(u)
		for _, d := range u.Syntax.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				fn := info.Defs[d.Name].(*types.Func)
				if d.Body == nil {
					e.runtime[lower.FuncName(fn)] = true // the runtime's, called as C is called
				}

				e.generic(d, fn) // noted before any body can call it
			case *ast.TraitDecl:
				for _, m := range d.Methods {
					if fn, ok := info.Defs[m.Name].(*types.Func); ok && m.Body != nil {
						e.generics[fn], e.files[m] = m, u.File // a default method is written once per implementing type
					}
				}
			case *ast.VarDecl:
				if owns || part == programPart && u.Std { // the program's module names the library's variables, which the library's defines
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
				if e.generics[fn] == nil && e.reach.Func(fn) {
					e.funcDecl(d)
				}
			}
		}
	}

	e.file = files[0]
	e.instances()
	if part != libraryPart {
		e.mainFunc()
		e.instances() // what main's drops of the library's variables asked for, which the library's code wrote in a module of its own
	}

	if len(e.errors) > 0 {
		return nil, 0, nil, &Error{e.errors}
	}

	if e.boxNeed > e.boxWords {
		return nil, e.boxNeed, nil, nil
	}

	if lib != nil { // a declaration of each function and variable of the library's the module names
		e.declareNamed(lib.exports)
	}

	sources := make([]string, len(files))
	for i, f := range files {
		sources[i] = f.Name()
	}

	source := files[0].Name()
	if part == libraryPart {
		sources, source = []string{libraryFile}, libraryFile
	}

	var out bytes.Buffer
	put(&out, "; Emitted by the Snello compiler from ", strings.Join(sources, ", "), ". Do not edit.\n")
	put(&out, "source_filename = ", strconv.Quote(source), "\n")
	put(&out, "target triple = ", strconv.Quote(triple(cfg.Arch, cfg.OS)), "\n\n")
	put(&out, "%sn_string = type { ptr, i64, i64 }\n%sn_slice = type { ptr, i64, i64 }\n%sn_map = type { ptr, ptr, ptr, ptr, i64, i64, i64, i64 }\n%sn_trait = type { ptr, ptr }\n%sn_map_type = type { i64, i64, ptr, ptr, ptr, ptr }\n%sn_case = type { ptr, ptr, i8, i8 }\n")
	var traced bytes.Buffer
	if part != libraryPart {
		e.traceNames(&traced) // before the constants are written: the names are constants of the module
	}

	out.Write(e.types.Bytes())
	out.WriteString("\n")
	sort.Strings(e.groups)
	for _, name := range e.groups {
		put(&out, "$", name, " = comdat any\n")
	}

	out.Write(e.consts.Bytes())
	out.Write(traced.Bytes())
	names := make([]string, 0, len(e.decls))
	for name := range e.decls {
		names = append(names, name)
	}

	sort.Strings(names)
	for _, name := range names {
		put(&out, e.decls[name], "\n")
	}

	out.WriteString("\n")
	switch {
	case part != libraryPart:
		e.stackBounds(&out)
	case e.tasks > 0: // the library's spawns read their bounds from the table the program's module defines
		put(&out, "@", lower.StackBounds, " = external global i32\n\n")
	}

	out.Write(e.globalDefs.Bytes())
	out.Write(e.helpers.Bytes())
	out.Write(e.funcs.Bytes())
	e.lineTables(&out)
	out.WriteString(emptyGroup) // every function's attributes, which Targeted fills with the target's (target.go): last, as it looks for it
	var made *libraryModule
	if part == libraryPart {
		made = &libraryModule{exports: e.exports, traced: e.traced, closures: e.closures, tasks: e.tasks}
	}

	return quoteNames(out.Bytes()), 0, made, nil
}

// dataLinkage returns the linkage of the module's variable or constant
// name, of the type typed, its qualifier first, and in the library's
// module notes its declaration for the program's to name: hidden there,
// internal anywhere else.
func (e *Emitter) dataLinkage(name, typed string) string {
	if e.part != libraryPart {
		return localLinkage
	}

	e.exports[name] = "@" + name + " = external hidden " + typed
	return exportLinkage
}

// owns reports whether the module holds the code of the unit u: every
// unit for the whole program, the standard library's for the library's
// module, and the rest for the program's.
func (e *Emitter) owns(u lower.Library) bool {
	switch e.part {
	case libraryPart:
		return u.Std
	case programPart:
		return !u.Std
	}

	return true
}

// declareNamed declares each function and variable of exports, the
// library's, that the module's text names and does not define, so that
// the program's module calls into the library's as into the runtime.
func (e *Emitter) declareNamed(exports map[string]string) {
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

			if decl, ok := exports[string(b[i+1:j])]; ok {
				e.declare(string(b[i+1:j]), decl)
			}

			i = j - 1
		}
	}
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
// link keeps one of the copies the two modules of a split program may
// each write: Windows' linker refuses a second definition outside a
// group as a duplicate, and Linux's leaves the other copy out. macOS's
// objects have no groups, and a shared definition there is weak alone.
// data says whether name is a variable's or a constant's, whose group
// is written after its value.
func (e *Emitter) group(name, link string, data bool) string {
	if link != sharedLinkage {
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
// main, the top-level variables dropped, and the runtime's verdict.
func (e *Emitter) mainFunc() {
	e.declare("sn_init", "declare void @sn_init(i32, ptr)")
	e.declare("sn_finish", "declare i32 @sn_finish()")
	outer := e.begin(nil)
	at := e.mainAt
	if e.mainFile == nil { // a program of no main, which only a test emits: the entry is the generated file's
		at = token.Position{Filename: generated}
	}

	e.fn.subprogram = e.subprogramNode(entry, "", e.mainFile, at, "") // the entry is main's, at main's position and under its name, its first instruction at main's line: the optimizer writes main into it, and a trace names the entry's code main
	e.fn.loc = e.locationAt(e.mainAt.Line)
	e.inst("call void @sn_init(i32 %argc, ptr %argv)")
	e.fn.scope = e.metaNode("!DILexicalBlockFile(scope: !" + strconv.Itoa(e.fn.subprogram) + ", file: !" + strconv.Itoa(e.dfile(nil, generated)) + ", discriminator: 0)") // the rest is the generated file's
	e.fn.loc = "!" + strconv.Itoa(e.metaNode("!DILocation(line: "+strconv.Itoa(generatedLine)+", column: 0, scope: !"+strconv.Itoa(e.fn.scope)+")"))
	e.inst("call void @sn_main()")
	for i := len(e.statics) - 1; i >= 0; i-- {
		e.dropOf(e.statics[i].slot, e.statics[i].typ, token.NoPos)
	}

	for i := len(e.lazies) - 1; i >= 0; i-- { // a lazy variable is dropped when it was made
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

	code := e.op("call i32 @sn_finish()", "i32")
	e.inst("ret i32 " + code.s)
	put(&e.funcs, "define i32 @main(i32 %argc, ptr %argv)", funcAttrs, e.section, " !dbg !", strconv.Itoa(e.fn.subprogram), " {\nentry:\n")
	e.end(&e.funcs, outer)
	e.funcs.WriteString("}\n")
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
	f.scope, f.file, f.line, f.artificial, f.result, f.exit = 0, 0, 0, false, "", ""
	e.spare = append(e.spare, f)
	e.fn = outer
}

// An Error lists the constructs the emitter cannot lower yet, one per
// line with the position of its first use.
type Error struct {
	Unsupported []string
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
// define, define false, the library's in the program's module, is noted
// as a global and for main's drops alone, and the library's module
// declares it.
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

		value := zero(t)
		if i < len(d.Values) {
			if value = e.staticValue(d.Values[i], obj.Type()); value == "" {
				if d.Const {
					e.unsupported(name.Pos(), "a top-level const whose value is not a literal")
					return
				}

				if define {
					e.lazyVar(obj.(*types.Var), name, d.Values[i], t)
				} else {
					e.lazy[obj.(*types.Var)] = true
					if needsDrop(obj.Type()) {
						e.lazies = append(e.lazies, owned{slot: "@" + lower.ObjName(obj), typ: obj.Type()})
					}
				}

				continue
			}
		}

		qualifier := "global "
		if d.Const || readOnly(obj.Type()) {
			qualifier = "constant "
		} else if needsDrop(obj.Type()) {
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
	put(&e.globalDefs, g, " = ", e.dataLinkage(g[1:], "global "+t), "global ", t, " zeroinitializer\n", g, "_lazy = ", e.dataLinkage(g[1:]+"_lazy", "global { i32, ptr }"), "global { i32, ptr } zeroinitializer\n")
	sp := e.subprogramNode(g+"_get", "", nil, token.Position{Filename: generated}, "")
	loc := e.metaNode("!DILocation(line: 0, column: 0, scope: !" + strconv.Itoa(sp) + ")")
	at := ", !dbg !" + strconv.Itoa(loc)
	getter := localLinkage
	if e.part == libraryPart {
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
		case !define: // the library's variable, which the program's module names through its getter
			if needsDrop(v.Type()) {
				e.lazies = append(e.lazies, owned{slot: "@" + lower.ObjName(v), typ: v.Type(), made: "@" + lower.ObjName(first)})
			}
		case v == first:
			e.lazyVarOf(v, name, d.Values[0], t, d.Names)
		default:
			e.followerVar(v, first, t)
		}
	}
}

// followerVar writes the global of v and its getter, which makes first,
// whose initializer gives v its value too, before it gives v's global.
func (e *Emitter) followerVar(v, first *types.Var, t string) {
	g := "@" + lower.ObjName(v)
	put(&e.globalDefs, g, " = ", e.dataLinkage(g[1:], "global "+t), "global ", t, " zeroinitializer\n")
	getter := localLinkage
	if e.part == libraryPart {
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

		return "{ " + strings.Join(parts, ", ") + " }"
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

	if e.part == libraryPart {
		e.linkage = exportLinkage // the program's module may call it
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

// A dloc identifies a location: a line in a scope.
type dloc struct {
	scope int
	line  int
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
// nil, of the type typ, a function of no type given for none. In a
// debug build a function of the program's own is named as the program
// names it, display, so that a debugger shows and stops at the
// program's names: the symbol is the binary's, at the function's
// address, which a debugger and the trace's table read it from; a
// function of the standard library, which the optimizer may write into
// another, where it has no address of its own, keeps its symbol for a
// name. A function of the generated file is marked as the compiler's,
// which a debugger steps through.
func (e *Emitter) subprogramNode(name, display string, f *token.File, p token.Position, typ string) int {
	file := e.dfile(f, p.Filename)
	if typ == "" {
		typ = "!DISubroutineType(types: !{null})"
	}

	flags := ""
	if e.cfg.Debug && p.Filename == generated {
		flags = "flags: DIFlagArtificial, "
	}

	shown := name
	if e.cfg.Debug && display != "" && e.ownFiles[f] { // the program's own, never written into another in a debug build: named as the program names it, which a debugger shows and stops at
		shown = display
	}

	return e.metaNode("distinct !DISubprogram(name: " + strconv.Quote(shown) + ", scope: !" + strconv.Itoa(file) + ", file: !" + strconv.Itoa(file) + ", line: " + strconv.Itoa(p.Line) + ", type: " + typ + ", scopeLine: " + strconv.Itoa(p.Line) + ", " + flags + "spFlags: DISPFlagDefinition, unit: !" + strconv.Itoa(e.unit) + ")")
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

// traceNames writes the table of names: every function written, in
// order of symbol, and the count, as snello.h declares them.
func (e *Emitter) traceNames(out *bytes.Buffer) {
	sort.Slice(e.traced, func(i, j int) bool { return e.traced[i].Symbol < e.traced[j].Symbol })
	n := len(e.traced)
	var entries []string
	for _, t := range e.traced {
		entries = append(entries, "{ ptr, ptr } { ptr "+e.constBytes(t.Symbol)+", ptr "+e.constBytes(t.Name)+" }")
	}

	if n == 0 {
		entries = append(entries, "{ ptr, ptr } { ptr null, ptr null }")
	}

	put(out, "@sn_trace_names = constant [", strconv.Itoa(max(n, 1)), " x { ptr, ptr }] [", strings.Join(entries, ", "), "]\n")
	put(out, "@sn_trace_names_count = constant i64 ", strconv.Itoa(n), "\n\n")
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
	e.traced = append(e.traced, lower.TraceName{Symbol: name, Name: display})
	if name == lower.MainName {
		e.mainAt, e.mainFile = e.file.Position(pos), e.file // of this file, which the entry is written after
		e.traced = append(e.traced, lower.TraceName{Symbol: entry, Name: display})
	}
	outerWithin, outerClosures := e.within, e.nclosure
	e.within, e.nclosure = display, 0
	outer := e.begin(sig)
	typ := ""
	if e.cfg.Debug {
		typ = e.routineType(sig.Results(), params)
	}

	e.subprogram(name, display, pos, typ)
	list := append([]string(nil), leading...)
	for i, p := range params {
		list = append(list, e.irType(p.Type(), pos)+" %a"+strconv.Itoa(i))
	}

	var env map[*types.Var]string
	if prologue != nil {
		env = prologue()
	}

	e.function(sig, params, env, body)
	result := e.resultType(sig.Results(), pos)
	if link == exportLinkage {
		e.exports[name] = "declare hidden " + result + " @" + name + "(" + strings.Join(paramTypes(list), ", ") + ")"
	}

	put(&e.funcs, "define ", link, result, " @", name, "(", strings.Join(list, ", "), ")", e.ownAttrs(), funcAttrs, e.section, e.group(name, link, false), " !dbg !", strconv.Itoa(e.fn.subprogram), " {\nentry:\n")
	e.end(&e.funcs, outer)
	e.funcs.WriteString("}\n\n")
	e.within, e.nclosure = outerWithin, outerClosures
}

// function writes the body of a function or closure into the function
// being written: the parameters moved into slots of their own, the
// statements, and for a body that falls off its end the drops of its
// parameters and locals and the deferred calls, last registered first,
// or the mark of code the checker proved unreachable. env, when not
// nil, is the closure's environment, reached as closure.go says.
func (e *Emitter) function(sig *types.Signature, params []*types.Var, env map[*types.Var]string, body *ast.BlockStmt) {
	e.fn.captured = env
	e.push(false)
	framed, stays := lower.FramedVariadic(e.info, sig, body)
	for i, p := range params {
		if p.Name() == "" || p.Name() == "_" {
			continue
		}

		slot := e.parameter(p, i+1)
		t := e.irType(p.Type(), p.Pos())
		store := "store " + t + " %a" + strconv.Itoa(i) + ", ptr " + slot + ", align " + e.alignOf(t)
		if e.debugging() {
			put(&e.fn.body, "  ", store, "\n") // of the prologue, at no line, as clang writes it, so that a breakpoint on the function stops after it, with the parameter in its slot
		} else {
			e.inst(store)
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
		e.fn.result = e.slot(e.resultType(e.fn.sig.Results(), token.NoPos))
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
	t := e.resultType(e.fn.sig.Results(), rbrace)
	e.inst("ret " + e.load(t, e.fn.result).typed())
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
	put(&e.fn.allocas, "  ", name, " = alloca ", t, ", align 8\n")
	return name
}

// spill stores v into a fresh slot and returns the slot's address.
func (e *Emitter) spill(v value) string {
	slot := e.slot(v.typ)
	e.store(v, slot)
	return slot
}

// load reads the value of IR type t at the address p.
func (e *Emitter) load(t, p string) value {
	return e.compute(t, "load ", t, ", ptr ", p, ", align ", e.alignOf(t))
}

// store writes v at the address p. An array literal of constants alone
// is copied from a constant of the module, so that a table read by a
// changing index is read from the constant itself, where a store of the
// aggregate would have it written element by element at each use.
func (e *Emitter) store(v value, p string) {
	if size, ok := e.constArrays[v.s]; ok && size > 0 {
		e.declare(memcpyName, memcpyDecl)
		e.inst("call void @", memcpyName, "(ptr ", p, ", ptr ", e.constGlobal(v), ", i64 ", strconv.FormatInt(size, 10), ", i1 false)")
		return
	}

	e.inst("store ", v.typ, " ", v.s, ", ptr ", p, ", align ", e.alignOf(v.typ))
}

// gep returns the address of member i of the aggregate of IR type t
// at the address p.
func (e *Emitter) gep(t, p string, i int) string {
	return e.compute("ptr", "getelementptr inbounds ", t, ", ptr ", p, ", i32 0, i32 ", strconv.Itoa(i)).s
}

// elem returns the address of element i, an i64, of the array of
// elements of IR type t starting at the address p.
func (e *Emitter) elem(t, p, i string) string {
	return e.compute("ptr", "getelementptr inbounds ", t, ", ptr ", p, ", i64 ", i).s
}

// extract reads member i of the aggregate value v, of IR type t.
func (e *Emitter) extract(v value, i int, t string) value {
	return e.op("extractvalue "+v.typed()+", "+strconv.Itoa(i), t)
}

// insert returns the aggregate value agg with member i set to v.
func (e *Emitter) insert(agg, v value, i int) value {
	return e.op("insertvalue "+agg.typed()+", "+v.typed()+", "+strconv.Itoa(i), agg.typ)
}

// put writes its pieces to b.
func put(b *bytes.Buffer, pieces ...string) {
	for _, p := range pieces {
		b.WriteString(p)
	}
}
