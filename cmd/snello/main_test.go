// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/llvm"
	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/native"
	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/stack"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/toolchain"
	"github.com/snello-lang/snello/compiler/version"
	"github.com/snello-lang/snello/internal/testproc"
)

// asSnello is the environment variable that has the test binary run as
// the command itself, main and all, with the arguments it is given.
const asSnello = "SNELLO_TEST_AS_SNELLO"

func TestMain(m *testing.M) {
	if os.Getenv(asSnello) != "" {
		main()
	}

	os.Setenv(llvm.VerifyEnv, llvm.VerifyOn) // every module the tests build checked by LLVM's verifier, in this process and in the commands it runs
	os.Exit(m.Run())
}

// TestFirstCommandClearsCache checks that the first command a new snello
// runs, one that builds nothing, removes what an earlier version left in
// the cache.
func TestFirstCommandClearsCache(t *testing.T) {
	cache := t.TempDir()
	older := filepath.Join(cache, native.KindRuntime, "entry")
	native.KeepFile(older, []byte("an earlier version's"))
	native.KeepFile(filepath.Join(cache, "CACHEDIR.TAG"), []byte("Signature: 8a477f597d28d172789f06886806bc55\n# This file is a cache directory tag created by Snello.\n"))
	cmd := testproc.Command(os.Args[0], versionCommand)
	cmd.Env = append(os.Environ(), asSnello+"=1", native.CacheEnv+"="+cache)
	if out, err := cmd.CombinedOutput(); err != nil || !strings.HasPrefix(string(out), "snello "+version.Current) {
		t.Fatalf("snello version printed %q, %v", out, err)
	}

	if _, err := os.Stat(older); err == nil {
		t.Error("what an earlier version left is there after the first command of a new one")
	}
}

// crossExample is an example TestCrossBuild builds: by name, for a
// debugger when debug says so, its tasks' bounds checked when it spawns.
type crossExample struct {
	name   string
	debug  bool
	spawns bool
}

// TestProgramName checks the name a build gives its binary: the last
// element of the path, read from the absolute path for . and .., and
// without the .snello extension of a file or of a directory so named.
func TestProgramName(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		path string
		dir  bool
		want string
	}{
		{"hello.snello", false, "hello"},
		{"compiler/internal/backendtest/testdata/fib.snello", false, "fib"},
		{"examples/packaged", true, "packaged"},
		{"examples/packaged/", true, "packaged"},
		{"x.snello", true, "x"},
		{".", true, filepath.Base(cwd)},
		{"..", true, filepath.Base(filepath.Dir(cwd))},
		{"../snello/..", true, filepath.Base(filepath.Dir(cwd))},
	} {
		if got := programName(c.path, c.dir); got != c.want {
			t.Errorf("programName(%q, %v) = %q, want %q", c.path, c.dir, got, c.want)
		}
	}
}

// TestProgramFiles checks what a build reads: the one file named,
// which must end in .snello, or the .snello files of a directory, which
// must hold one.
func TestProgramFiles(t *testing.T) {
	root := t.TempDir()
	for name, src := range map[string]string{"p/b.snello": "package main\n", "p/a.snello": "package main\n", "p/notes.txt": "", "one.snello": "package main\n", "readme.md": ""} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.Mkdir(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		path  string
		names []string
		dir   bool
		ok    bool
	}{
		{"p", []string{"p/a.snello", "p/b.snello"}, true, true},
		{"one.snello", []string{"one.snello"}, false, true},
		{"readme.md", nil, false, false},
		{"empty", nil, true, false},
		{"nosuch", nil, false, false},
	} {
		names, dir, ok := programFiles(filepath.Join(root, c.path), platform.Host(), io.Discard)
		if dir != c.dir || ok != c.ok || len(names) != len(c.names) {
			t.Errorf("programFiles(%q) = %v, %v, %v, want %v, %v, %v", c.path, names, dir, ok, c.names, c.dir, c.ok)
			continue
		}

		for i, name := range c.names {
			if names[i] != filepath.Join(root, name) {
				t.Errorf("programFiles(%q)[%d] = %q, want %q", c.path, i, names[i], filepath.Join(root, name))
			}
		}
	}
}

// TestEmitExamples emits every example with an expected output through
// the driver, which must take a program under any package clause: the
// examples name theirs after what they show, and a slice once refused
// them all for not being package main.
func TestEmitExamples(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "..", "examples", "*", "*.snello"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no examples: %v", err)
	}

	for _, path := range paths {
		if _, err := os.Stat(strings.TrimSuffix(path, ".snello") + ".out"); err != nil {
			continue // pending: the examples suite names it
		}

		if _, _, ok := emitSource(path, platform.Host(), false, os.Stderr); !ok {
			t.Errorf("%s: the driver refused it", path)
		}
	}
}

// TestParseExamples prints the tree of every example's file, and finds
// each comment group the parser gives a node in it, a doc comment as
// the node's Doc and a line comment as its Comment, and no table of
// them printed whole.
func TestParseExamples(t *testing.T) {
	var paths []string
	err := filepath.WalkDir(filepath.Join("..", "..", "examples"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, importer.SourceExt) {
			paths = append(paths, path)
		}

		return err
	})
	if err != nil || len(paths) == 0 {
		t.Fatalf("no examples: %v", err)
	}

	groups := 0
	for _, path := range paths {
		var out strings.Builder
		if code := parse(path, &out); code != exitSuccess {
			t.Errorf("%s: parse exited %d", path, code)
			continue
		}

		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}

		f, _ := parser.ParseComments(token.NewFile(path, len(src)), src)
		printed := out.String()
		for field, table := range map[string]map[ast.Node]*ast.CommentGroup{"Doc": f.Docs.Lead, "Comment": f.Docs.Line} {
			for _, g := range table {
				if want := field + ": " + strconv.Quote(g.Text()); !strings.Contains(printed, want) {
					t.Errorf("%s: no %s in the tree", path, want)
				}
			}

			if got := strings.Count(printed, field+": "); got != len(table) {
				t.Errorf("%s: %d of %s in the tree, want one for each of the %d groups", path, got, field, len(table))
			}

			groups += len(table)
		}

		if strings.Contains(printed, "Docs:") || strings.Contains(printed, "Attrs: map") {
			t.Errorf("%s: the tree prints a table of the file's whole", path)
		}
	}

	if groups == 0 {
		t.Error("no comment group in any example")
	}
}

// TestWarnModule holds the warning a command prints before it loads a
// program: for a module whose file has no snello line, the file and the
// line to add; for one with the line, and a program in no module,
// nothing.
func TestWarnModule(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}

		return path
	}

	loose := write("loose/main.snello", "package main\n\nfunc main() {}\n")
	bare := write("bare/main.snello", "package main\n\nfunc main() {}\n")
	write("bare/snello.mod", "// no version\nmodule bare\n")
	versioned := write("versioned/main.snello", "package main\n\nfunc main() {}\n")
	write("versioned/snello.mod", "module versioned\n\nsnello 0.1.0\n")
	for _, tt := range []struct {
		name, want string
	}{
		{loose, ""},
		{bare, "warning: " + filepath.Join(dir, "bare", "snello.mod") + ` has no snello line: it is read as snello 0.1.0, the first release; add the line "snello 0.1.0"` + "\n"},
		{versioned, ""},
	} {
		var b strings.Builder
		warnModule(&b, filepath.Dir(tt.name))
		if b.String() != tt.want {
			t.Errorf("%s: printed %q, want %q", tt.name, b.String(), tt.want)
		}
	}
}

// TestInitModule starts a module in a directory, named after it or by
// -name, and says which file it wrote; a second init there is refused
// with the command's exit code, so is a directory whose name is no
// module's unless -name gives one, and two directories are a usage
// error.
func TestInitModule(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	if code := run([]string{initCommand, dir}, io.Discard, &b); code != exitSuccess || b.String() != "snello init: wrote "+filepath.Join(dir, "snello.mod")+"\n" {
		t.Errorf("init exited %d and said %q", code, b.String())
	}

	src, err := os.ReadFile(filepath.Join(dir, "snello.mod"))
	if err != nil || string(src) != "module "+filepath.Base(dir)+"\n\nsnello "+version.Current+"\n" {
		t.Errorf("the module file holds %q, %v", src, err)
	}

	b.Reset()
	spaced := filepath.Join(t.TempDir(), "my app")
	if err := os.Mkdir(spaced, 0o755); err != nil {
		t.Fatal(err)
	}

	if code := run([]string{initCommand, spaced}, io.Discard, &b); code != exitFailure || !strings.Contains(b.String(), "the directory's name is the module's, and malformed import path \"my app\": invalid character ' ': give the module another name with -name, or rename the directory") {
		t.Errorf("init in a directory named with a space exited %d and said %q", code, b.String())
	}

	b.Reset()
	if code := run([]string{initCommand, "-" + nameFlag, "app", spaced}, io.Discard, &b); code != exitSuccess {
		t.Errorf("init -name app in a directory named with a space exited %d and said %q", code, b.String())
	}

	if src, _ := os.ReadFile(filepath.Join(spaced, "snello.mod")); string(src) != "module app\n\nsnello "+version.Current+"\n" {
		t.Errorf("init -name app wrote %q", src)
	}

	b.Reset()
	if code := run([]string{initCommand, dir}, io.Discard, &b); code != exitFailure || !strings.Contains(b.String(), "already exists") {
		t.Errorf("a second init exited %d and said %q", code, b.String())
	}

	here := t.TempDir()
	t.Chdir(here)
	b.Reset()
	if code := run([]string{initCommand}, io.Discard, &b); code != exitSuccess || b.String() != "snello init: wrote "+filepath.Join(here, "snello.mod")+"\n" {
		t.Errorf("init in the current directory exited %d and said %q", code, b.String())
	}

	b.Reset()
	if code := run([]string{initCommand, "a", "b"}, io.Discard, &b); code != exitUsage || !strings.HasPrefix(b.String(), "usage: snello init [flags] [DIR]") {
		t.Errorf("init with two directories exited %d and said %q", code, b.String())
	}
}

// TestCommandsWarn runs check and the emit that build and debug share
// on a program whose module file has no snello line: each says so on
// standard error before anything else, a program that does not compile
// included.
func TestCommandsWarn(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"snello.mod":         "// no version\nmodule testmod\n",
		"good/main.snello":   "package main\n\nfunc main() {}\n",
		"broken/main.snello": "package main\n\nfunc main() { x }\n",
	}
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	want := "warning: " + filepath.Join(dir, "snello.mod") + " has no snello line"
	for program, compiles := range map[string]bool{"good": true, "broken": false} {
		path := filepath.Join(dir, program)
		code := -1
		if got := stderrOf(t, func() { code = check(path, platform.Host()) }); !strings.HasPrefix(got, want) || (code == 0) != compiles {
			t.Errorf("check %s exited %d and said %q, want it to begin %q", program, code, got, want)
		}

		ok := !compiles
		if got := stderrOf(t, func() { _, _, ok = emitSource(path, platform.Host(), false, os.Stderr) }); !strings.HasPrefix(got, want) || ok != compiles {
			t.Errorf("emit %s gave %v and said %q, want it to begin %q", program, ok, got, want)
		}
	}
}

// TestCheckStdCheckout checks a file and a directory of a standard
// package in the checkout as the library's: neither reports anything,
// where checked as a program's the file's functions the runtime
// provides would be refused. In a copy of the checkout, an error in a
// test file and in a file for another platform is reported, each file
// checked with its package, its tests or its platform's build.
func TestCheckStdCheckout(t *testing.T) {
	dir := filepath.Join("..", "..", "std", "rc")
	for _, path := range []string{dir, filepath.Join(dir, "rc.snello")} {
		code := -1
		if got := stderrOf(t, func() { code = check(path, platform.Host()) }); code != 0 || got != "" {
			t.Errorf("check %s exited %d and said %q, want it silent", path, code, got)
		}
	}

	checkout := filepath.Join(t.TempDir(), "std")
	if err := os.CopyFS(checkout, os.DirFS(filepath.Join("..", "..", "std"))); err != nil {
		t.Fatal(err)
	}

	broken := "\nfunc brokenHere() int { return \"x\" }\n"
	for _, name := range []string{filepath.Join("rc", "rc_test.snello"), filepath.Join("os", "exec", "exec_windows.snello"), filepath.Join("os", "exec", "exec_unix.snello")} {
		path := filepath.Join(checkout, name)
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}

		_, err = f.WriteString(broken)
		if cerr := f.Close(); err == nil {
			err = cerr
		}

		if err != nil {
			t.Fatal(err)
		}

		code := -1
		if got := stderrOf(t, func() { code = check(path, platform.Host()) }); code == 0 || !strings.Contains(got, filepath.Base(name)) || !strings.Contains(got, "brokenHere returns an int, and \"x\" is a string") {
			t.Errorf("check %s exited %d and said %q, want the error in it", name, code, got)
		}
	}
}

// stderrOf returns what run writes to standard error, gathered in a
// file, which takes output of any length, and with standard error put
// back however run ends.
func stderrOf(t *testing.T, run func()) string {
	f, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}

	defer f.Close()
	saved := os.Stderr
	os.Stderr = f
	func() {
		defer func() { os.Stderr = saved }()
		run()
	}()

	out, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}

	return string(out)
}

// TestBuildWithoutCompiler builds, runs and tests with no compiler on
// the path, and builds for a debugger with clang there and the C
// compiler a debug build needs missing: each says what to install, as
// doctor does, in place of the system's error.
func TestBuildWithoutCompiler(t *testing.T) {
	root := writePrograms(t, map[string]string{
		"a/main.snello":      "package main\n\nfunc main() {}\n",
		"a/main_test.snello": "package main\n\nfunc TestA() {}\n",
	})
	t.Setenv(toolchain.ClangEnv, "")
	t.Setenv(toolchain.CCEnv, "")
	path := os.Getenv("PATH")
	t.Setenv("PATH", "")
	t.Chdir(t.TempDir())
	line := toolchain.Clang() + " not found: " + toolchain.InstallFix(toolchain.EnvOf(toolchain.Clang()))
	for _, command := range []string{buildCommand, runCommand, testCommand} {
		code := -1
		said := stderrOf(t, func() {
			code = run([]string{command, filepath.Join(root, "a")}, os.Stdout, os.Stderr)
		})
		if code != exitFailure || !strings.HasPrefix(said, line) {
			t.Errorf("%s exited %d and said %q, want %q", command, code, said, line)
		}
	}

	t.Setenv("PATH", path)
	if _, err := exec.LookPath(toolchain.Clang()); err != nil {
		t.Skip("no clang here for a debug build without cc")
	}

	missing := filepath.Join(t.TempDir(), "cc")
	t.Setenv(toolchain.CCEnv, missing)
	code := -1
	said := stderrOf(t, func() { code = run([]string{buildCommand, "-debug", filepath.Join(root, "a")}, os.Stdout, os.Stderr) })
	if want := "CC names " + missing + ", not found: "; code != exitFailure || !strings.HasPrefix(said, want) {
		t.Errorf("a debug build without cc exited %d and said %q, want %q", code, said, want)
	}
}

// TestCheckTarget checks a directory for the platform -target names:
// the files of that platform are checked and no other's, so a fault in
// the file of one system is found by a check for it, from any machine.
func TestCheckTarget(t *testing.T) {
	dir := t.TempDir()
	for name, src := range map[string]string{
		"main.snello":         "package main\n\nfunc main() { _ = name() }\n",
		"name_linux.snello":   "package main\n\nfunc name() string { return \"linux\" }\n",
		"name_darwin.snello":  "package main\n\nfunc name() string { return 1 }\n",
		"name_windows.snello": "package main\n\nfunc name() string { return \"windows\" }\n",
		"width_arm64.snello":  "package main\n\nconst width = 64\n",
		"width_amd64.snello":  "package main\n\nconst width = 64\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for _, c := range []struct {
		target string
		code   int
	}{
		{"linux/amd64", exitSuccess},
		{"linux/arm64", exitSuccess},
		{"windows/amd64", exitSuccess},
		{"windows/arm64", exitSuccess},
		{"darwin/arm64", exitFailure}, // name_darwin.snello returns an int as a string
	} {
		var out, errs strings.Builder
		var code int
		stderrOf(t, func() { code = run([]string{checkCommand, "-target", c.target, dir}, &out, &errs) })
		if code != c.code {
			t.Errorf("check -target %s exited %d, want %d: %s", c.target, code, c.code, errs.String())
		}
	}
}

// TestCrossBuild builds three examples for every target but the host
// that this machine has the tools for: bound, whose packages bind C and
// choose files by platform; pipeline, whose tasks the stacks' analysis
// bounds, which it must for every target whose binaries the analysis
// reads, read by the objdump for the target's processor; and group,
// in a release build and in a debug build, whose tasks run functions of
// the same code, which its link must keep apart for the analysis to
// find each by its symbol.
// It runs each where the machine can run the target's programs: under
// Rosetta for macOS on the other processor, under qemu for the other
// Linux. A target this machine cannot build for is named in the log and
// passed over; one it builds for but cannot run is checked for its
// format.
func TestCrossBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program for each target")
	}

	examples, err := filepath.Abs(filepath.Join("..", "..", "examples"))
	if err != nil {
		t.Fatal(err)
	}

	t.Chdir(t.TempDir())
	for _, target := range platform.Targets() {
		if target == platform.Host() {
			continue
		}

		if err := native.CheckTarget(llvm.Compiler(), target); err != nil {
			t.Logf("%s: not built here: %v", target, err)
			continue
		}

		for _, example := range []crossExample{
			{name: "bound"},
			{name: "pipeline", spawns: true},
			{name: "group", spawns: true},
			{name: "group", debug: true, spawns: true},
		} {
			crossBuild(t, filepath.Join(examples, example.name), example, target)
		}
	}
}

// crossBuild builds the example in dir for target, checks its format
// and, for one that spawns, its tasks' bounds, and runs it where this
// machine can, against its output.
func crossBuild(t *testing.T, dir string, example crossExample, target platform.Target) {
	t.Helper()
	what := example.name + " for " + target.String()
	if example.debug {
		what += ", a debug build"
	}

	bin := target.Executable(example.name)
	var code int
	msgs := stderrOf(t, func() { code = build(dir, target, example.debug, "") })
	if code != exitSuccess {
		t.Errorf("%s: the build failed:\n%s", what, msgs)
		return
	}

	if err := checkFormat(bin, target); err != nil {
		t.Errorf("%s: %v", what, err)
		return
	}

	if example.spawns && stacksBounded(target) {
		table, err := stack.Table(bin) // the bounds the build wrote, from the link's map on Windows
		if err != nil || len(table) == 0 {
			t.Errorf("%s: the build bounded %d tasks, %v", what, len(table), err)
		}

		for task, b := range table {
			if b == lower.Unbounded {
				bounds, _ := stack.Patch(bin, nil, filepath.Join(filepath.Dir(bin), stack.LinkMapFile)) // the analysis again, for its reason, with the build's map where it wrote one
				reason := "no reason read"
				if got, ok := bounds[task]; ok {
					reason = got.Reason
				}

				t.Errorf("%s: %s unbounded: %s", what, task, reason)
			}
		}
	}

	runner := testproc.Runner(target)
	if runner == nil {
		t.Logf("%s: built; this machine cannot run it", what)
		return
	}

	want, err := os.ReadFile(filepath.Join(dir, example.name+".out"))
	if err != nil {
		t.Fatal(err)
	}

	got, err := testproc.Command(runner[0], append(runner[1:], "./"+bin)...).Output()
	if err != nil || string(got) != string(want) {
		t.Errorf("%s: ran %v and printed\n%s\nwant\n%s", what, err, got, want)
		return
	}

	t.Logf("%s: built and ran under %s", what, filepath.Base(runner[0]))
}

// stacksBounded reports whether the stacks' analysis bounds the tasks
// of a program for target: where it reads the target's binaries.
func stacksBounded(target platform.Target) bool {
	return stack.Readable(target.OS, target.Arch)
}

// checkFormat says whether the binary at path is an executable for the
// target: Mach-O for macOS, ELF for Linux, PE for Windows, of its
// processor.
func checkFormat(path string, target platform.Target) error {
	if target.OS == platform.Windows {
		f, err := pe.Open(path)
		if err != nil {
			return err
		}

		defer f.Close()
		if want := map[string]uint16{platform.AMD64: pe.IMAGE_FILE_MACHINE_AMD64, platform.ARM64: pe.IMAGE_FILE_MACHINE_ARM64}[target.Arch]; f.Machine != want {
			return fmt.Errorf("a PE binary for %#x, want %#x", f.Machine, want)
		}

		return nil
	}

	if target.OS == platform.Darwin {
		f, err := macho.Open(path)
		if err != nil {
			return err
		}

		defer f.Close()
		if want := map[string]macho.Cpu{platform.AMD64: macho.CpuAmd64, platform.ARM64: macho.CpuArm64}[target.Arch]; f.Cpu != want {
			return fmt.Errorf("a Mach-O binary for %v, want %v", f.Cpu, want)
		}

		return nil
	}

	f, err := elf.Open(path)
	if err != nil {
		return err
	}

	defer f.Close()
	if want := map[string]elf.Machine{platform.AMD64: elf.EM_X86_64, platform.ARM64: elf.EM_AARCH64}[target.Arch]; f.Machine != want {
		return fmt.Errorf("an ELF binary for %v, want %v", f.Machine, want)
	}

	return nil
}
