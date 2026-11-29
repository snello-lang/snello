// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
	"debug/pe"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"

	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/natvis"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/stack"
	"github.com/snello-lang/snello/compiler/toolchain"
	"github.com/snello-lang/snello/compiler/trace"
	"github.com/snello-lang/snello/runtime"
)

const (
	// lineTables writes line tables and nothing more, which gcc and
	// clang both read, so that the trace of a panic has each frame's file
	// and line from the object the program is linked from: the link of a
	// release build writes it, for the tables of what it optimizes; the
	// runtime's files are compiled without it, since the trace shows no
	// line of the runtime's, and the optimizing link is the shorter for
	// writing none. The tables are data beside the code and shape no
	// instruction.
	lineTables = "-g1"

	// lto asks for link-time optimization; stripDebug asks the final link
	// of a release build on Linux to leave the debugging sections out of
	// the binary, whose trace table has replaced them.
	lto        = "-flto"
	stripDebug = "-Wl,--strip-debug"

	// leafFramePointer frees the frame pointer in a function that calls
	// none, which a debug build's bound C keeps instead: gdb finds where a
	// function gcc compiled for x86-64 starts after its prologue by the
	// frame pointer's setup, and stops a leaf with none before its
	// parameters are in their slots.
	leafFramePointer = "-momit-leaf-frame-pointer"

	// dsymutil gathers the debugging information a macOS link leaves in
	// its objects into a bundle, named for the binary with bundleSuffix,
	// where the platform's debuggers and profilers look for it.
	dsymutil     = "dsymutil"
	bundleSuffix = ".dSYM"

	// outputFlag names the file a compiler, a linker or dsymutil writes.
	outputFlag = "-o"

	// dwarfFormat asks clang for DWARF where its default is CodeView,
	// on Windows, whose line tables the trace's table is read from;
	// keepDwarf and keepSymbols have LLVM's COFF linker keep a linked
	// image's DWARF and symbol table, or its symbol table alone, which
	// the table and its patch read, and keepLTOObject keep the object
	// its link-time optimizer wrote, as the image's name and ltoObject,
	// the one stage of its saved ones that holds it.
	dwarfFormat   = "-gdwarf"
	keepDwarf     = "-Wl,/debug:dwarf"
	noCRTDebug    = "-Wl,/ignore:4099" // the C library's own debugging information, which Microsoft does not ship and the table never reads
	keepSymbols   = "-Wl,/debug:symtab"
	keepLTOObject = "-Wl,/lldsavetemps:prelink"
	ltoObject     = ".lto.obj"
	linkerArg     = "-Xlinker" // passes the next argument to the linker whole, a path with a comma in it too
	writeMap      = "/map:"    // the linker's map, which names the library each function came from, for the stacks' analysis

	// codeView asks clang for CodeView beside DWARF, in a debug build
	// for Windows, whose debuggers read the PDB the final link makes of
	// it, writePDB, with the visualizers of the program's values in it,
	// embedNatvis and natvisFile, and with no DWARF, dropDwarf, which
	// only the first link's image, the trace's, needs.
	codeView    = "-gcodeview"
	writePDB    = "/debug:full"
	dropDwarf   = "/debug:nodwarf"
	embedNatvis = "/natvis:"
	natvisFile  = "snello.natvis"

	// pdbByName has the binary name its PDB by the file's name alone, not
	// the build directory's path, so that a debugger finds it beside the
	// binary wherever the binary is; pdbSuffix ends a PDB's name.
	pdbByName = "/pdbaltpath:%_PDB%"
	pdbSuffix = ".pdb"

	// keptObject, firstLink and tableObject name the files a link writes
	// into the build's directory: the object the link-time optimizer
	// wrote, the first link's binary and the trace's table, each with a
	// dot in its stem, which the name of no runtime file's object has,
	// since the runtime's objects share the directory when the cache is
	// off, and its trace.c is trace.o.
	keptObject  = "linked.lto.o"
	firstLink   = "linked.first"
	tableObject = "trace.table.o"
)

// Flags are the options the C compiler is given. Every warning is an
// error: the C a build compiles must be as clean as the Go of the
// compiler. -fwrapv makes signed overflow wrap, as Snello's integers
// do; without it C leaves overflow undefined and the optimizer may
// assume it away. -fno-strict-aliasing lets the runtime work on every
// slice type through sn_slice, which has the same layout. Arithmetic on
// constants that overflows is no mistake, since the language has it
// wrap: the two warnings of it, gcc's and clang's, are off, each
// compiler passing over the other's name. -ffp-contract=off keeps a
// multiply and an add two operations, each rounded, as the language has
// them and the LLVM backend writes them: a compiler left to join them
// into one instruction rounds once, and the last digits of a*b + c
// would then differ between processors. -fno-stack-protector leaves out
// the check a C compiler may add to a function with an array of its
// own, against a write past it, which some systems' compilers add by
// default: a Snello program checks every index, and the check's failure
// path, deeper than any function the runtime calls, would set the bound
// of nearly every task's stack. -fno-jump-tables writes a switch as
// comparisons, not as a table of addresses jumped through by a
// register, which the analysis of a task's stack cannot follow, so that
// a task reaching a switch keeps its bound: x86-64's compilers made
// tables of the switches over an error's number, and left every task
// that reads a socket unbounded. The optimization level is the build's:
// Release or Debug. -fno-omit-frame-pointer with
// -momit-leaf-frame-pointer keeps the frame pointer in every function
// that calls another, which the trace of a panic walks, and frees it in
// a leaf, which is never below another frame.
var Flags = []string{"-std=c11", "-Wall", "-Wextra", "-Werror", "-Wno-tautological-compare", "-Wno-overflow", "-Wno-integer-overflow", "-fwrapv", "-fno-strict-aliasing", "-ffp-contract=off", "-fno-stack-protector", "-fno-jump-tables", "-pthread", "-fno-omit-frame-pointer", leafFramePointer}

// Release are the options of a release build: the standard
// optimizations, and link-time optimization over the program and the
// runtime together, so that a runtime function a program calls in a
// loop, a push or a hash, is inlined into it as a function of the
// program would be. Debug are a debug build's, which compiles the
// runtime's checks in and the runtime for speed of building; the
// program adds debugInfo.
var (
	Release = []string{"-O2", lto}
	Debug   = []string{"-O1", "-DSN_DEBUG"}
)

// debugInfo are the options a debug build compiles the C a package
// binds with: no optimization and the full debugging information, so
// that a debugger stops at every line, steps from one to the next, and
// finds every variable in its slot for its whole scope. They come after
// the build's own, since the last optimization level and the last -g
// given win: clang marks a function it is told to leave alone, optnone,
// and then joins a multiply and an add into one instruction whatever
// -ffp-contract says, which the language forbids. The runtime is
// compiled with the build's alone, optimized and with none, so that a
// step goes over a call of it as over a call of the C library.
var debugInfo = []string{"-O0", "-g"}

// GCCFlags are gcc's own, beside Flags: every function in one text
// section, which gcc otherwise splits into one for main and one for
// cold code, so that the trace of a panic reads the program's code as
// one section.
var GCCFlags = []string{"-fno-reorder-functions", "-fno-reorder-blocks-and-partition"}

// Compiler returns the C compiler to run: the CC environment variable
// when it is set, as every build tool reads it, else cc.
func Compiler() string {
	return toolchain.CC()
}

// Bundle gathers the debugging information of the debug build bin, for
// the target t, beside out, the binary the build was copied to, from
// the build's directory, which the build removes: for macOS into a
// bundle, from the objects the linker leaves it in, as clang's driver
// makes one when a run compiles and links, replacing one an earlier
// build left; for Windows the PDB the link wrote, copied beside out
// under the name the binary gives it, its file's name alone, which is
// bin's, where a debugger looks for it. On Linux the information is in the
// binary and nothing is done. The tool's output comes back with any
// error.
func Bundle(bin, out string, t platform.Target) ([]byte, error) {
	if t.OS == platform.Windows {
		pdb, err := os.ReadFile(strings.TrimSuffix(bin, filepath.Ext(bin)) + pdbSuffix)
		if err != nil {
			return nil, err
		}

		name := strings.TrimSuffix(filepath.Base(bin), filepath.Ext(bin)) + pdbSuffix
		return nil, os.WriteFile(filepath.Join(filepath.Dir(out), name), pdb, 0o644)
	}

	if t.OS != platform.Darwin {
		return nil, nil
	}

	bundle := out + bundleSuffix
	if err := os.RemoveAll(bundle); err != nil {
		return nil, err
	}

	return exec.Command(dsymutil, bin, outputFlag, bundle).CombinedOutput()
}

// BoundDebugFlags are the options the compiler cc is given to compile
// the C of a package that binds C in a debug build for the target t:
// the build's, with no frame pointer freed and the debugging
// information a debugger reads, last, so that they win. A release
// build compiles that C as it compiles the runtime.
func BoundDebugFlags(cc string, t platform.Target) []string {
	flags := append(without(BuildFlags(cc, t, true), leafFramePointer), dwarfOf(t)...)
	if t.OS == platform.Windows {
		flags = append(flags, codeView)
	}

	return append(flags, debugInfo...)
}

// lineTableFlags are the options that write line tables and nothing
// more, lineTables, in DWARF on Windows too.
func lineTableFlags(t platform.Target) []string {
	return append(dwarfOf(t), lineTables)
}

// linkLineTables are the options that have a link for t write the line
// tables of what it optimizes: lineTableFlags, but none on Windows,
// where the objects carry them already and clang would turn them into
// LLVM's COFF linker writing a PDB no one reads.
func linkLineTables(t platform.Target) []string {
	if t.OS == platform.Windows {
		return nil
	}

	return lineTableFlags(t)
}

// dwarfOf is the option that makes debugging information DWARF on t,
// where it is not already: Windows, whose own is CodeView.
func dwarfOf(t platform.Target) []string {
	if t.OS == platform.Windows {
		return []string{dwarfFormat}
	}

	return nil
}

// BuildFlags are the options the compiler cc is given to compile the
// runtime's files of a build for the target t and to link it: Flags,
// the build's Release or Debug, gcc's own, which link-time
// optimization reads at the link, and the target's, TargetFlags.
func BuildFlags(cc string, t platform.Target, debug bool) []string {
	return append(linkBaseFlags(cc, t, debug), compileFlags(t)...)
}

// linkBaseFlags are the options a link starts from: BuildFlags without
// the ones a compile alone takes, a Windows build's headers and define.
func linkBaseFlags(cc string, t platform.Target, debug bool) []string {
	args := append([]string{}, Flags...)
	if t.OS == platform.Windows {
		args = without(args, pthreadFlag)
	}

	if debug {
		args = append(args, Debug...)
	} else {
		args = append(args, Release...)
	}

	if IsGCC(cc) {
		args = append(args, GCCFlags...)
	}

	return append(args, TargetFlags(cc, t)...)
}

// Link links the objects into the binary bin, in dir, with the trace
// of a panic's table written from them: the first link keeps the native
// object the program is linked from, the one the link-time optimizer
// wrote with its internalizing and inlining, through the linker on
// macOS and through the linker's plugin on Linux, which is asked for
// one text section; the runtime's own empty tables, native, answer that
// link, and the program's, linked after, replace them.
// With gcc, which keeps no such object, a partial link joins the
// objects, at the cost of what it cannot internalize; a debug build's
// objects are native already, each with its line tables, which a
// partial link would not keep on macOS. The table is read from the
// native objects, written as an object of its own, and linked with
// them and the runtime's native objects in a plain final link, which
// strips the debugging sections a release build has no more use for;
// then each anchor's address is written into the binary, and the
// bounds of the tasks' stacks with it, in one write. The compilers'
// output comes back with any error. The link is for the target t, with
// LLVM's linker for a Linux other than the host.
func Link(cc string, t platform.Target, debug bool, dir, bin string, objs []string, bindings []lower.Binding) ([]byte, error) {
	kept := filepath.Join(dir, keptObject)
	first := filepath.Join(dir, firstLink)
	args := append(linkBaseFlags(cc, t, debug), linkLineTables(t)...) // the link writes the line tables of what it optimizes
	args = append(args, linkerFlags(cc, t)...)
	plain := without(args, lto) // for the final link
	var output []byte
	var cmd []string
	var out []byte
	var err error
	native := objs                // what the final link links, and the table is read from: the objects, or the one the optimizer wrote
	whole := !debug && !IsGCC(cc) // the first link makes the binary, over the runtime's own empty tables
	switch {
	case t.OS == platform.Windows:
		// The table is read from a first image, which keeps its DWARF
		// and its symbols, with their final addresses: a COFF object's
		// DWARF is relocated against its sections, which Go's debug/pe
		// does not apply. The second link links what the first
		// optimized, so every function's code is the first image's.
		cmd = append(append(append([]string{}, args...), outputFlag, first), objs...)
		cmd = append(append(append(cmd, LinkFlags(t, bindings)...), SystemLinkFlags(t)...), keepDwarf, noCRTDebug)
		if whole {
			cmd = append(cmd, keepLTOObject)
			native = []string{first + ltoObject}
		}
	case debug:
	case !whole:
		cmd = append(append(append([]string{}, args...), "-r", outputFlag, kept, "-flinker-output=nolto-rel"), objs...)
		native = []string{kept}
	case t.OS == platform.Darwin:
		cmd = append(append(append([]string{}, args...), outputFlag, first), objs...)
		cmd = append(append(cmd, LinkFlags(t, bindings)...), SystemLinkFlags(t)...)
		cmd = append(cmd, "-Wl,-object_path_lto,"+kept)
		native = []string{kept}
	default:
		cmd = append(append(append([]string{}, args...), outputFlag, first), objs...)
		cmd = append(append(cmd, LinkFlags(t, bindings)...), SystemLinkFlags(t)...)
		cmd = append(cmd, "-Wl,-plugin-opt=obj-path="+kept, "-Wl,-plugin-opt=-function-sections=0", "-Wl,-plugin-opt=-data-sections=0")
		native = []string{kept}
	}

	if cmd != nil {
		out, err = exec.Command(cc, cmd...).CombinedOutput()
		output = append(output, out...)
		if err != nil {
			return output, err
		}
	}

	var beside []string // what the optimizer's object does not hold: the objects compiled to native code whatever the build
	if whole {
		beside = nativeObjects(dir, objs, bindings)
	}

	traced := append(append([]string{}, native...), beside...) // a binding's C among them, so that a trace walks through its frames
	var table []byte
	var layout *trace.Layout
	if t.OS == platform.Windows { // the first image's functions that the objects define
		table, layout, err = trace.ImageTable(first, traced...)
	} else {
		table, layout, err = trace.Table(traced...)
	}

	if err != nil {
		return output, err
	}

	object, err := trace.Object(table, t)
	if err != nil {
		return output, err
	}

	tablePath := filepath.Join(dir, tableObject)
	if err := os.WriteFile(tablePath, object, 0o644); err != nil {
		return output, err
	}

	cmd = append(append(append(append([]string{}, plain...), outputFlag, bin), native...), beside...)
	cmd = append(append(append(cmd, tablePath), LinkFlags(t, bindings)...), SystemLinkFlags(t)...)
	if !debug && t.OS == platform.Linux {
		cmd = append(cmd, stripDebug)
	}

	linkMap := ""
	if t.OS == platform.Windows {
		linkMap = filepath.Join(dir, stack.LinkMapFile)
		cmd = append(cmd, keepSymbols, linkerArg, writeMap+linkMap) // the symbols the table's patch and the stacks' analysis find the functions by
		if debug {
			visualizers, err := writeNatvis(first, filepath.Join(dir, natvisFile))
			if err != nil {
				return output, err
			}

			cmd = append(cmd, linkerArg, writePDB, linkerArg, dropDwarf, linkerArg, embedNatvis+visualizers, linkerArg, pdbByName)
		}
	}

	out, err = exec.Command(cc, cmd...).CombinedOutput()
	output = append(output, out...)
	if err != nil {
		return output, err
	}

	patched, err := trace.Patch(bin, layout)
	if err != nil {
		return output, err
	}

	stack.Patch(bin, patched, linkMap) // a program it cannot bound keeps its tasks on guarded stacks, which is always safe
	return output, nil
}

// writeNatvis writes the visualizers of a Windows debug build's values
// at path, from the debugging information of the first link's image at
// image, and returns path.
func writeNatvis(image, path string) (string, error) {
	f, err := pe.Open(image)
	if err != nil {
		return "", err
	}
	defer f.Close()

	d, err := f.DWARF()
	if err != nil {
		return "", err
	}

	file, err := natvis.FromDWARF(d)
	if err != nil {
		return "", err
	}

	return path, os.WriteFile(path, file, 0o644)
}

// nativeObjects is the objects among objs compiled to native code
// whatever the build's optimization, which the optimizing link leaves
// out of the object it writes: the runtime's own that it names, and
// the C side of every binding, each under dir in the directory
// BindingSources gave it.
func nativeObjects(dir string, objs []string, bindings []lower.Binding) []string {
	bound := make(map[string]bool, len(bindings))
	for _, b := range bindings {
		bound[filepath.Join(dir, b.Prefix)] = true
	}

	var out []string
	for _, o := range objs {
		if runtime.Native[strings.TrimSuffix(filepath.Base(o), filepath.Ext(o))+".c"] || bound[filepath.Dir(o)] {
			out = append(out, o)
		}
	}

	return out
}

// without is args with flag left out.
func without(args []string, flag string) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		if a != flag {
			out = append(out, a)
		}
	}

	return out
}

// BoundObjects compiles the C side of the packages a program binds,
// srcs, as Objects does, to native code whatever the arguments say:
// under -flto the optimizer would write a C function into the function
// of the program that calls it, which is code a task may be preempted
// in, and a package's C may keep what it likes by its thread.
func BoundObjects(cc string, args, srcs []string) (objs []string, output []byte, err error) {
	return Objects(cc, without(args, lto), srcs)
}

// Objects compiles each of the C files srcs to an object beside it with
// cc and args, as many at once as there are processors, and returns
// the objects in the order of srcs, with the compilers' output in that
// order too. A build's time is then its longest file's, not the sum of
// the runtime's files; under -flto an object is the file's IR, and the
// link optimizes the program and the runtime together as one, but for
// a file the runtime names native, compiled to code whatever the
// arguments say.
func Objects(cc string, args, srcs []string) (objs []string, output []byte, err error) {
	objs = make([]string, len(srcs))
	outs := make([][]byte, len(srcs))
	errs := make([]error, len(srcs))
	slots := make(chan struct{}, goruntime.NumCPU())
	var wg sync.WaitGroup
	for i, src := range srcs {
		objs[i] = strings.TrimSuffix(src, filepath.Ext(src)) + ".o"
		wg.Add(1)
		go func(i int, src string) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			own := args
			if runtime.Native[filepath.Base(src)] {
				own = without(args, lto)
			}

			outs[i], errs[i] = exec.Command(cc, append(append([]string{}, own...), "-c", outputFlag, objs[i], src)...).CombinedOutput()
		}(i, src)
	}

	wg.Wait()
	for i := range srcs {
		output = append(output, outs[i]...)
		if err == nil {
			err = errs[i]
		}
	}

	return objs, output, err
}
