// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Command snello is the Snello compiler driver. `snello help` lists its
// commands, each with a line, and `snello help COMMAND` a command's
// flags and arguments, read from the table in commands.go the command
// line is parsed with.
//
// `snello build FILE` compiles a Snello program of one file to a native
// binary in the current directory, through the LLVM backend and clang,
// and `snello build DIR` a program of every .snello file in a
// directory, named after the directory's last element; the packages of
// the program's own are found through the nearest snello.mod above it.
// `snello build -debug FILE` builds it for a debugger, the program's own
// code unoptimized and described in full, with the runtime's checks,
// which stop the program on a value used after its release and report
// values never released; on macOS the debugging information is gathered
// into FILE.dSYM beside the binary. `snello debug FILE [ARGS]` builds it
// so and runs lldb, or gdb on Linux, on it, with Snello's formatters and
// tasks command loaded. `snello test DIR` builds the tests of a package, its
// _test.snello files, with a generated main and runs them, and `snello
// test DIR/...` those of every package below DIR in turn. `snello init
// [DIR]` makes the current directory, or DIR, the root of a module,
// writing its snello.mod with the version of this compiler, and
// `snello version` prints that version, the commit, the channel and
// the platform. Three more commands inspect the compiler by hand:
// `snello lex FILE` prints the token stream, `snello parse FILE` the
// syntax tree with its comments, and `snello emit FILE|DIR` the IR
// module that build would compile;
// `snello check FILE|DIR` prints what the checker finds, and `snello
// check DIR/...` what it finds in every package below DIR. `snello new
// DIR` starts a module in a new directory, with a program and its test,
// and `snello run FILE|DIR [ARGS]` builds a program, runs it with ARGS,
// passes its exit code on and leaves no file behind.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/explain"
	"github.com/snello-lang/snello/compiler/fix"
	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/llvm"
	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/native"
	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/testrun"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/toolchain"
	"github.com/snello-lang/snello/compiler/types"
)

const (
	// currentDir is the directory a command works in when it is given
	// none.
	currentDir = "."

	// buildDirPattern names the directory a build works in, removed
	// when it ends, and binaryMode the permissions of the binary it
	// writes: run and read by all, written by its owner.
	buildDirPattern = "snello-build"
	binaryMode      = 0o755

	// newline is the token the lexer gives for the end of a line, which
	// lex prints quoted so that the listing keeps one token a line.
	newline = "\n"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != lspCommand { // the language server runs for hours, at the collector's own pace
		startHeap(startHeapGoal)
	}

	native.AdoptCache()
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// buildTests builds the tests of the package in dir into a program at
// out, or at the package's name and .test in this directory, which runs
// them with the flags snello test passes it; debug builds it for a
// debugger.
func buildTests(dir, out string, debug bool, stderr io.Writer) int {
	if out == "" {
		out = programName(dir, true) + testProgramSuffix
		if platform.Host().OS == platform.Windows {
			out += executable
		}
	}

	work, err := newWorkDir(buildDirPattern)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return exitFailure
	}

	defer work.remove()
	if err := testrun.BuildTest(dir, out, debug, stderr, work); err != nil {
		fmt.Fprintln(stderr, err)
		return exitFailure
	}

	return exitSuccess
}

// runTests builds the tests of the package in dir into a program and
// runs it, started through start, passing pass, the
// flags meant for the program, whose exit code is the command's; asJSON
// prints the run as events instead, a build's error among them. In a
// checkout of the compiler, std/NAME is a standard package, run from
// its sources as edited with the library's privileges.
func runTests(dir string, pass []string, asJSON bool, stdout, stderr io.Writer, start testrun.Command) int {
	work, err := newWorkDir(buildDirPattern) // a termination of the command ends the test program too, and the build goes
	if err != nil {
		fmt.Fprintln(stderr, err)
		return exitFailure
	}

	defer work.remove()
	if asJSON {
		return testrun.RunJSON(dir, pass, stdout, work, start)
	}

	code, err := testrun.Run(dir, pass, stdout, stderr, work, start)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return exitFailure
	}

	return code
}

func lex(path string) int {
	src, ok := readSource(path)
	if !ok {
		return exitFailure
	}

	file := token.NewFile(path, len(src))
	var s scanner.Scanner
	s.Init(file, src, func(pos token.Position, msg string) {
		fmt.Fprintf(os.Stderr, "%s: %s\n", pos, msg)
	})

	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}

		if lit == newline {
			lit = strconv.Quote(newline)
		}

		fmt.Printf("%s\t%s\t%s\n", file.Position(pos), tok, lit)
	}

	if s.ErrorCount > 0 {
		return exitFailure
	}

	return exitSuccess
}

// parse writes the syntax tree of the file at path to out, each node
// with its doc comment and its line comment, and prints the errors.
func parse(path string, out io.Writer) int {
	src, ok := readSource(path)
	if !ok {
		return exitFailure
	}

	file := token.NewFile(path, len(src))
	f, err := parser.ParseComments(file, src)
	ast.Fprint(out, f, file)
	if err != nil {
		printErrors(os.Stderr, err)
		return exitFailure
	}

	return exitSuccess
}

// check parses and checks a program, a file or a directory, and prints
// the errors; it prints nothing on standard output and exits 0 when the
// program is correct, and warns on standard error of a module file with
// no snello line.
// A directory whose package is not main is checked as the library it
// is, so that its binding to C is not refused as a program's would be;
// a file of a standard package in a checkout of the compiler is checked
// with the rest of its package, checkStdFile, since a file of the
// library is never a program of its own.
func check(path string, target platform.Target) int {
	names, dir, ok := programFiles(path, target, os.Stderr)
	if !ok {
		return exitFailure
	}

	warnModule(os.Stderr, filepath.Dir(names[0]))
	load := func(o importer.Options) error {
		o.Target = target
		switch _, _, std := importer.StdPackage(filepath.Dir(path)); {
		case dir:
			return importer.CheckDir(path, &types.Info{}, o)
		case std:
			return checkStdFile(path, o)
		}

		_, _, err := importer.LoadProgramFrom(o.Load(names), &types.Info{})
		return err
	}

	if err := load(importer.Options{}); err != nil {
		explainErrors(os.Stderr, err, load)
		return exitFailure
	}

	return exitSuccess
}

// checkStdFile checks name, a file of a standard package in a checkout
// of the compiler, with the rest of its package: a test file with the
// package's tests, as snello test builds them, and a file the build for
// the target of o leaves out for the first platform, in the order snello
// lists them, whose build has it, so that the file named is always the
// one checked. o says how the package is read.
func checkStdFile(name string, o importer.Options) error {
	dir, base := filepath.Dir(name), filepath.Base(name)
	if !importer.Chosen(base, o.Target) {
		for _, t := range platform.Targets() {
			if importer.Chosen(base, t) {
				o.Target = t
				break
			}
		}
	}

	info := &types.Info{}
	if !importer.IsTestFile(base) {
		return importer.CheckDir(dir, info, o)
	}

	plan, err := testrun.PlanDir(dir)
	if err != nil {
		return err
	}

	return importer.CheckTests(dir, plan.Path, info, o)
}

// initModule writes a module file into dir through
// importer.WriteModFile, the module named name, or after the directory
// when name is empty, and says on w, standard error, which file it
// wrote; a module file already there is refused, and the command exits
// 1. It creates and writes one file.
func initModule(dir, moduleName string, w io.Writer) int {
	name, err := importer.WriteModFile(dir, moduleName)
	if err != nil {
		fmt.Fprintln(w, program+" "+initCommand+": "+err.Error())
		return exitFailure
	}

	fmt.Fprintln(w, program+" "+initCommand+": wrote "+name)
	return exitSuccess
}

// warnModule prints to w, standard error, before the program is
// loaded, the warning for the module of the program in dir when its
// file has no snello line, so that a build that fails still says it.
func warnModule(w io.Writer, dir string) {
	if msg := importer.ModuleWarning(dir); msg != "" {
		fmt.Fprintln(w, msg)
	}
}

// emit prints what build would compile, the IR module, for reading.
func emit(path string, target platform.Target, debug bool, _ string) int {
	src, _, ok := emitSource(path, target, debug, os.Stderr)
	if !ok {
		return exitFailure
	}

	os.Stdout.Write(src)
	return exitSuccess
}

// build compiles a program, a file or a directory, to a native binary
// at out, or named after it in the current directory; debug asks for
// the runtime's checks.
func build(path string, target platform.Target, debug bool, out string) int {
	bin, name, work, ok := compile(path, target, debug, os.Stderr)
	if !ok {
		return exitFailure
	}

	if out != "" {
		name = out
	}

	defer work.remove()
	var log []byte
	built, err := os.ReadFile(bin)
	if err == nil {
		err = os.WriteFile(name, built, binaryMode)
	}

	if err == nil && debug {
		log, err = native.Bundle(bin, name, target) // before the build's directory, which holds the objects the bundle is gathered from, is removed
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n%s", err, log)
		return exitFailure
	}

	return exitSuccess
}

// compile builds the program at path, a file or a directory, and
// returns the binary's path, in the build's work directory, which its
// remove removes, and the name a build gives it, printing to stderr the
// errors of whichever step fails; debug asks for the runtime's checks.
// The directory is made once the program has loaded, and is guarded as
// workDir says, so that a build leaves nothing behind however it ends.
func compile(path string, target platform.Target, debug bool, stderr io.Writer) (bin, name string, work *workDir, ok bool) {
	_, isDir, ok := programFiles(path, target, stderr)
	if !ok {
		return "", "", nil, false
	}

	prog, bindings, ok := loadSource(path, target, llvm.StdExports(target), stderr)
	if !ok {
		return "", "", nil, false
	}

	work, err := newWorkDir(buildDirPattern)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return "", "", nil, false
	}

	bin, out, err := llvm.BuildProgram(work.path, programName(path, isDir), prog, target, debug, bindings...)
	if err != nil {
		work.remove()
		var missing *toolchain.MissingError
		var emitted *llvm.Error
		if errors.As(err, &emitted) {
			printErrors(stderr, err) // the backend's, about a program that checked: they offer no fix
		} else if errors.As(err, &missing) {
			fmt.Fprintln(stderr, missing) // what to do, said as the doctor says it
		} else {
			fmt.Fprintf(stderr, "%v\n%s", err, out)
		}

		return "", "", nil, false
	}

	return bin, filepath.Base(bin), work, true // the target's name for it, name.exe for Windows
}

// emitSource loads a program, a file or a directory, and emits its
// module, printing the errors of whichever step fails, with the C side
// of every package that binds C, for the build. A package that is not a
// program is refused as CheckMain says, since only check takes one. A
// debug build's checks are emitted into the module, so the backend is
// told. The errors and the module's warning go to stderr.
func emitSource(path string, target platform.Target, debug bool, stderr io.Writer) ([]byte, []lower.Binding, bool) {
	prog, bindings, ok := loadSource(path, target, nil, stderr) // the whole module, the library's code with the program's, from the library's syntax
	if !ok {
		return nil, nil, false
	}

	out, err := llvm.EmitFiles(llvm.Config{Debug: debug, Arch: target.Arch, OS: target.OS}, prog.Files, prog.Syntax, prog.Info, prog.Libraries...)
	if err != nil {
		printErrors(stderr, err)
		return nil, nil, false
	}

	out, _ = llvm.Targeted(out) // as build compiles it, so that emit prints the same module; without clang, the module as emitted
	return out, bindings, true
}

// loadSource loads and checks the program at path, a file or a
// directory, as a build takes it, with the C side of every package that
// binds C. A package that is not a program is refused as CheckMain
// says, since only check takes one. The standard packages are read from
// exports, their export data, when it is set (importer.Load). The
// errors and the module's warning go to stderr.
func loadSource(path string, target platform.Target, exports importer.ExportCache, stderr io.Writer) (llvm.Program, []lower.Binding, bool) {
	names, _, ok := programFiles(path, target, stderr)
	if !ok {
		return llvm.Program{}, nil, false
	}

	warnModule(stderr, filepath.Dir(names[0]))
	info := &types.Info{}
	imp, prog, err := importer.LoadProgramFrom(importer.Load{Names: names, Target: target, Exports: exports}, info)
	if err != nil {
		explainErrors(stderr, err, func(o importer.Options) error {
			o.Target = target
			_, _, err := importer.LoadProgramFrom(o.Load(names), &types.Info{})
			return err
		})

		return llvm.Program{}, nil, false
	}

	if err := prog.CheckMain(); err != nil {
		fmt.Fprintln(stderr, path+": "+err.Error())
		return llvm.Program{}, nil, false
	}

	libs := libraries(imp)
	return llvm.Program{Files: prog.Files, Syntax: prog.Syntax, Info: info, Libraries: libs}, lower.Bindings(info, libs), true
}

// programFiles returns the source files of the program at path, as go
// build takes a file or a directory: the one file named, which must
// end in .snello, or every .snello file of the directory, which must
// hold one; and whether path is a directory. A failure is reported to
// stderr.
func programFiles(path string, target platform.Target, stderr io.Writer) (names []string, dir, ok bool) {
	info, err := os.Stat(path)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return nil, false, false
	}

	if !info.IsDir() {
		if !isSource(path, stderr) {
			return nil, false, false
		}

		return []string{path}, false, true
	}

	names, err = importer.SourceFiles(path, target)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return nil, true, false
	}

	if len(names) == 0 {
		fmt.Fprintf(stderr, "%s: no %s files in the directory\n", path, importer.SourceExt)
		return nil, true, false
	}

	return names, true, true
}

// programName names the binary of a build: the last element of path,
// which for a directory given as . or .. comes
// from its absolute path, without the .snello extension of a file, or
// of a directory so named, so that the binary is never taken for a
// source file by the next build.
func programName(path string, dir bool) string {
	if dir {
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
	}

	return strings.TrimSuffix(filepath.Base(path), importer.SourceExt)
}

// libraries returns the packages the importer loaded, as the backend
// takes them.
func libraries(imp *importer.Importer) []lower.Library {
	return lower.Libraries(imp.Packages())
}

// explainErrors writes each error of a program as printErrors does, with
// the corrections proveFixes leaves it.
func explainErrors(w io.Writer, err error, check func(o importer.Options) error) {
	proveFixes(err, check)
	printErrors(w, err)
}

// proveFixes leaves each error of a program the corrections that a
// check of the program proves. check checks it again, read as it is
// told, and with its modules from the cache alone, which the check that
// found the errors filled.
func proveFixes(err error, check func(o importer.Options) error) {
	fix.Prove(err, os.ReadFile, func(read func(name string) ([]byte, error)) error {
		return check(importer.Options{Read: read, Cached: true, Plain: true})
	})
}

// printErrors writes each error of a list with the lines of the program it
// is about.
func printErrors(w io.Writer, err error) { explain.Write(w, err, os.ReadFile) }

// readSource reads a Snello source file, reporting a failure to stderr.
// The name must end in .snello: it keeps a stray file from being
// compiled as Snello, and it keeps build from writing the binary over a
// source file with no extension to strip.
func readSource(path string) ([]byte, bool) {
	if !isSource(path, os.Stderr) {
		return nil, false
	}

	src, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return nil, false
	}

	return src, true
}

// isSource reports whether path names a Snello source file, and says
// so to stderr when it does not.
func isSource(path string, stderr io.Writer) bool {
	if !strings.HasSuffix(path, importer.SourceExt) {
		fmt.Fprintf(stderr, "%s: Snello source files end in %s\n", path, importer.SourceExt)
		return false
	}

	return true
}
