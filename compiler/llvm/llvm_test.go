// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"bufio"
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/internal/backendtest"
	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
	"github.com/snello-lang/snello/internal/testproc"
	snruntime "github.com/snello-lang/snello/runtime"
)

// TestHello builds the smallest program through the LLVM backend, in
// both builds, and checks what it prints and that it exits cleanly:
// the module, the calling convention of a call into the runtime, the
// link with the runtime and the runtime's own main all work or none
// of them does.
func TestHello(t *testing.T) {
	src := "package main\nimport \"fmt\"\nfunc main() {\n\tfmt.Println(\"hello, Snello\")\n\tfmt.Println(\"two\", \"words\")\n}\n"
	for _, debug := range []bool{false, true} {
		out, stderr, code := run(t, "hello", src, debug)
		if out != "hello, Snello\ntwo words\n" || code != 0 {
			t.Errorf("debug=%v: got output %q, stderr %q and exit code %d, want the two lines and 0", debug, out, stderr, code)
		}
	}
}

// TestRunExamples builds every program of backendtest, and the example
// programs of several packages, through the LLVM backend, in both
// builds, and compares what each prints with the .out file beside it.
func TestRunExamples(t *testing.T) {
	programs, err := filepath.Glob(filepath.Join(backendtest.Shared, "*.snello"))
	if err != nil || len(programs) == 0 {
		t.Fatalf("no programs under %s: %v", backendtest.Shared, err)
	}

	for _, path := range programs {
		name := strings.TrimSuffix(filepath.Base(path), ".snello")
		want, err := os.ReadFile(strings.TrimSuffix(path, ".snello") + ".out")
		if err != nil {
			continue // the C suite names a program without its output
		}

		for _, debug := range []bool{false, true} {
			suffix := ""
			if debug {
				suffix = "-debug"
			}

			t.Run(name+suffix, func(t *testing.T) {
				t.Parallel()
				src, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}

				out, stderr, code := run(t, name, string(src), debug, strings.TrimSuffix(path, ".snello")+".files")
				if out != string(want) || code != 0 {
					t.Errorf("%s printed:\n%s--- stderr ---\n%s--- exit %d, want ---\n%s", path, out, stderr, code, want)
				}
			})
		}
	}

	dirs, err := backendtest.Directories(backendtest.Examples)
	if err != nil {
		t.Fatal(err)
	}

	for _, dir := range dirs {
		want, err := os.ReadFile(filepath.Join(dir, filepath.Base(dir)+".out"))
		if err != nil {
			continue // the C suite names a program without its output
		}

		for _, debug := range []bool{false, true} {
			suffix := ""
			if debug {
				suffix = "-debug"
			}

			t.Run(filepath.Base(dir)+suffix, func(t *testing.T) {
				t.Parallel()
				out, stderr, code := runDir(t, dir, debug)
				if out != string(want) || code != 0 {
					t.Errorf("%s printed:\n%s--- stderr ---\n%s--- exit %d, want ---\n%s", dir, out, stderr, code, want)
				}
			})
		}
	}
}

// TestNoReservation runs the allocator's program, in both builds,
// under a limit on the address space of 2 GB, below which the heap
// makes no reservation: every block is then the system's, through the
// fallback a used-up reservation takes too, and a free must still find
// its way back. Only Linux enforces the limit, so only Linux runs it.
func TestNoReservation(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux enforces a limit on the address space")
	}

	path := filepath.Join(backendtest.Shared, "alloc.snello")
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	want, err := os.ReadFile(strings.TrimSuffix(path, ".snello") + ".out")
	if err != nil {
		t.Fatal(err)
	}

	for _, debug := range []bool{false, true} {
		module, err := emit(t, "alloc", string(src), Config{Debug: debug})
		if err != nil {
			t.Fatal(err)
		}

		bin, out, err := Build(t.TempDir(), "alloc", module, platform.Host(), debug)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}

		got, err := testproc.Command("sh", "-c", `ulimit -v 2097152 && exec "$0"`, bin).CombinedOutput()
		if err != nil || string(got) != string(want) {
			t.Errorf("debug=%v: %v, printed:\n%s--- want ---\n%s", debug, err, got, want)
		}
	}
}

// TestAcceptAfterReset sends a server, before it calls Accept, one
// connection its client resets and then one that stays. Accept never
// fails for the client's reset: Darwin hands the dead connection over
// with socket options it refuses, and Accept skips it, as Go's runtime
// does; Linux hands it over usable, and the server's write to it fails
// instead, so the server writes to each connection until one takes it.
// A Snello program cannot reset a connection, so Go plays the clients.
func TestAcceptAfterReset(t *testing.T) {
	src := `package main
import (
	"fmt"
	"net"
	"os"
	"time"
)
func main() {
	l := net.Listen("127.0.0.1", 0).Expect("listen")
	fmt.Fprintln(mut os.Stderr(), l.Port())
	time.Sleep(300 * time.Millisecond)
	for {
		c := l.Accept().Expect("accept")
		if c.WriteString("hello").IsOk() {
			return
		}
	}
}
`
	module, err := emit(t, "server", src, Config{})
	if err != nil {
		t.Fatal(err)
	}

	bin, out, err := Build(t.TempDir(), "server", module, platform.Host(), false)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := testproc.CommandContext(ctx, bin)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}

	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	lines := bufio.NewScanner(stderr)
	if !lines.Scan() {
		t.Fatal("the server printed no port")
	}

	addr := "127.0.0.1:" + lines.Text()
	reset, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}

	reset.(*net.TCPConn).SetLinger(0) // close sends a reset
	reset.Close()
	kept, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}

	defer kept.Close()
	got := make([]byte, 5)
	if _, err := kept.Read(got); err != nil || string(got) != "hello" {
		for lines.Scan() {
			t.Log(lines.Text())
		}

		t.Fatalf("read %q, %v; want hello", got, err)
	}

	if err := cmd.Wait(); err != nil {
		t.Fatalf("server: %v", err)
	}
}

// TestResetMessage has a client reset a connection a server is about
// to read: the server's Error is worded as Go words it, naming both
// ends, and its Kind is Reset, so a program tells it from the rest
// without reading the message. Go plays the client, which a Snello
// program cannot, since resetting takes a socket option net does not
// offer.
func TestResetMessage(t *testing.T) {
	src := `package main
import (
	"fmt"
	"io"
	"net"
	"os"
	"time"
)
func main() {
	l := net.Listen("127.0.0.1", 0).Expect("listen")
	fmt.Fprintln(mut os.Stderr(), l.Port())
	c := l.Accept().Expect("accept")
	c.WriteString("hi").Expect("write")
	time.Sleep(300 * time.Millisecond)
	buf := make([]byte, 8)
	match c.Read(mut buf) {
		Ok(n) => fmt.Fprintln(mut os.Stderr(), "read", n),
		Err(e) => fmt.Fprintln(mut os.Stderr(), e, e.Kind() == io.Reset),
	}
}
`
	module, err := emit(t, "server", src, Config{})
	if err != nil {
		t.Fatal(err)
	}

	bin, out, err := Build(t.TempDir(), "server", module, platform.Host(), false)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := testproc.CommandContext(ctx, bin)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}

	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	lines := bufio.NewScanner(stderr)
	if !lines.Scan() {
		t.Fatal("the server printed no port")
	}

	server := "127.0.0.1:" + lines.Text()
	c, err := net.Dial("tcp", server)
	if err != nil {
		t.Fatal(err)
	}

	hi := make([]byte, 2)
	if _, err := c.Read(hi); err != nil { // accepted, so the reset reaches a connection the server holds
		t.Fatal(err)
	}

	client := c.LocalAddr().String()
	c.(*net.TCPConn).SetLinger(0)
	c.Close()
	want := "read tcp " + server + "->" + client + ": read: connection reset by peer true"
	if !lines.Scan() || lines.Text() != want {
		t.Errorf("the server printed %q, want %q", lines.Text(), want)
	}

	cmd.Wait()
}

// TestPrograms builds and runs the shared programs of
// compiler/internal/backendtest, and checks each against what it must give.
func TestPrograms(t *testing.T) {
	for _, p := range backendtest.Programs(testing.Short()) {
		t.Run(p.Name, func(t *testing.T) {
			if why := p.Skip(); why != "" {
				t.Skip(why)
			}

			for _, debug := range p.Builds() {
				out, stderr, code := runInterrupted(t, p.Name, p.Src, debug, p.Interrupts)
				if bad := p.Check(out, stderr, code, debug); bad != "" {
					t.Errorf("debug=%v: %s", debug, bad)
				}
			}
		})
	}
}

// twoPrograms are two programs that call the same library code and
// differ in their own: a constant and a function of their own.
var twoPrograms = [2]string{
	"package main\nimport (\n\t\"fmt\"\n\t\"strconv\"\n\t\"strings\"\n)\nfunc main() {\n\tfmt.Println(strconv.Itoa(42), strings.ToUpper(\"a\"))\n}\n",
	"package main\nimport (\n\t\"fmt\"\n\t\"strconv\"\n\t\"strings\"\n)\nfunc twice(n int) int { return n * 2 }\nfunc main() {\n\tfmt.Println(strconv.Itoa(twice(21)+7), strings.ToUpper(\"b\"))\n}\n",
}

// TestEmitProgram writes a build's modules: the program's modules of two
// programs differ, and each declares the packages' functions it calls,
// which the package's module defines; no package's module names the
// program's main.
func TestEmitProgram(t *testing.T) {
	var progs [2][]byte
	var packages []Package
	for i, src := range twoPrograms {
		progs[i], packages = emitBuild(t, "program", src, Config{})
	}

	if bytes.Equal(progs[0], progs[1]) {
		t.Errorf("the program's modules of two programs are the same")
	}

	var strconv []byte
	for _, p := range packages {
		if p.Path == "strconv" {
			strconv = p.Module
		}

		if bytes.Contains(p.Module, []byte("@sn_main")) {
			t.Errorf("the module of %s names the program's main", p.Path)
		}
	}

	if !bytes.Contains(progs[0], []byte("declare hidden %sn_string @sn_strconv_Itoa(")) || !bytes.Contains(strconv, []byte("define hidden %sn_string @sn_strconv_Itoa(")) {
		t.Errorf("strconv's module does not define Itoa for the program's to declare")
	}
}

// TestLinked links the standard packages a program's module names and
// those their modules name in turn, and no other package the program
// loads: a program that pads and prints a character calls fmt's code,
// which calls unicode/utf8's, and loads io with fmt and calls none of
// it; hello world, which prints a string, calls the runtime alone. Main
// calls the exit function of each package linked and of none other.
func TestLinked(t *testing.T) {
	n := &Named{Owners: map[string]string{"a1": "a", "b1": "b", "c1": "c"}, Refs: map[string][]string{"a": {"b"}, "c": {"a"}}}
	if got := n.Linked([]string{"a1", "a1", "unknown"}); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("a1 links %v, want [a b]", got)
	}

	link := func(src string) ([]byte, []string) {
		prog := checkProgram(t, "linked", src)
		exports := func(words int) (*Named, int, error) {
			packages, err := EmitPackages(Config{}, words, prog.Files, prog.Syntax, prog.Info, prog.Libraries...)
			return NamedOf(packages), 0, err
		}

		module, linked, err := EmitProgram(Config{}, prog.Files, prog.Syntax, prog.Info, exports, prog.Libraries...)
		if err != nil {
			t.Fatal(err)
		}

		return module, linked
	}

	if _, linked := link("package main\nimport \"fmt\"\nfunc main() {\n\tfmt.Println(\"hello\")\n}\n"); len(linked) != 0 {
		t.Errorf("hello world links %v, want none", linked)
	}

	module, linked := link("package main\nimport \"fmt\"\nfunc main() {\n\tfmt.Printf(\"%5s|%c\\n\", \"x\", 233)\n}\n")
	if !slices.Equal(linked, []string{"fmt", "unicode/utf8"}) {
		t.Errorf("padding and a character link %v, want [fmt unicode/utf8]", linked)
	}

	exits := irFunction(t, string(module), lower.ExitsName)
	for path, want := range map[string]bool{"fmt": true, "unicode/utf8": true, "io": false} {
		if got := strings.Contains(exits, "@"+lower.ExitName(path)+"()"); got != want {
			t.Errorf("@%s calls %s's exit function: %v, want %v:\n%s", lower.ExitsName, path, got, want, exits)
		}
	}
}

// TestLazyNamed reads a package's entry only when the program's module
// names one of its symbols, or links a package that names it: hello
// world, which prints a string through the runtime, reads none; a
// program that pads and prints a character reads fmt's and
// unicode/utf8's, and not io's, which fmt imports. And every symbol a
// standard package exports is found its package by its prefix, the
// longest, so that no symbol a module names goes undeclared.
func TestLazyNamed(t *testing.T) {
	for src, want := range map[string][]string{
		"package main\nimport \"fmt\"\nfunc main() {\n\tfmt.Println(\"hello\")\n}\n":                nil,
		"package main\nimport \"fmt\"\nfunc main() {\n\tfmt.Printf(\"%5s|%c\\n\", \"x\", 233)\n}\n": {"fmt", "unicode/utf8"},
	} {
		prog := checkProgram(t, "lazy", src)
		packages, err := EmitPackages(Config{}, minBoxWords, prog.Files, prog.Syntax, prog.Info, prog.Libraries...)
		if err != nil {
			t.Fatal(err)
		}

		all := NamedOf(packages)
		var paths, read []string
		for _, p := range packages {
			paths = append(paths, p.Path)
		}

		var named *Named
		named = Lazy(paths, func(path string) bool { // the entry of path, as the cache gives it
			read = append(read, path)
			for name, owner := range all.Owners {
				if owner == path {
					named.Decls[name], named.Owners[name] = all.Decls[name], path
				}
			}

			named.Refs[path] = all.Refs[path]
			return true
		})

		exports := func(int) (*Named, int, error) { return named, 0, nil }
		if _, _, err := EmitProgram(Config{}, prog.Files, prog.Syntax, prog.Info, exports, prog.Libraries...); err != nil {
			t.Fatal(err)
		}

		if slices.Sort(read); !slices.Equal(read, want) {
			t.Errorf("%q read the entries of %v, want %v", src, read, want)
		}
	}
}

// TestPackageSymbolsByPrefix finds every symbol every standard package
// exports its package by its prefix (Named.packageOf), so that a build
// that reads a package's entry as a module names its symbols reads the
// right one for each, and no symbol goes undeclared.
func TestPackageSymbolsByPrefix(t *testing.T) {
	paths := importer.Paths()
	info, libs, err := checkStd(Config{}, paths)
	if err != nil {
		t.Fatal(err)
	}

	files := []*token.File{token.NewFile("all.snello", 0)}
	packages, err := EmitPackages(Config{}, minBoxWords, files, nil, info, libs...)
	if err != nil {
		t.Fatal(err)
	}

	byPrefix := Lazy(paths, nil)
	n := 0
	for _, p := range packages {
		for name := range p.Exports {
			n++
			if found := byPrefix.packageOf([]byte(name)); found != p.Path {
				t.Errorf("%s, of %s, is found by its prefix in %q", name, p.Path, found)
			}
		}
	}

	if n == 0 {
		t.Fatal("no package exports a symbol")
	}
}

// TestEmitProgramFromExports writes every program of the shared ones
// and every example of one file twice, in both builds: its standard
// packages checked from their files, and read from the export data a
// load kept of them. The program's module, and the packages it links,
// are the same bytes either way: the export data gives the emitter
// what the files give it.
func TestEmitProgramFromExports(t *testing.T) {
	names, err := filepath.Glob(filepath.Join(backendtest.Shared, "*.snello"))
	if err != nil {
		t.Fatal(err)
	}

	examples, err := filepath.Glob(filepath.Join(backendtest.Examples, "*", "*.snello"))
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range examples {
		if others, _ := filepath.Glob(filepath.Join(filepath.Dir(name), "*.snello")); len(others) == 1 {
			names = append(names, name)
		}
	}

	cache := exportsInMemory{}
	load := func(name string, cache importer.ExportCache) (*importer.Program, *types.Info, []lower.Library, error) {
		info := &types.Info{}
		imp, prog, err := importer.LoadProgramFrom(importer.Load{Names: []string{name}, Standalone: true, Exports: cache}, info)
		if err != nil {
			return nil, nil, nil, err
		}

		return prog, info, lower.Libraries(imp.Packages()), nil
	}

	for _, name := range names {
		files, info, libs, err := load(name, nil)
		if err != nil {
			continue // a program the checker refuses, which the suite names
		}

		if _, _, _, err := load(name, cache); err != nil { // the load that keeps the export data
			t.Fatalf("%s: %v", name, err)
		}

		read, readInfo, readLibs, err := load(name, cache)
		if err != nil {
			t.Fatalf("%s, read from export data: %v", name, err)
		}

		for _, l := range readLibs {
			if l.Std && l.Syntax != nil {
				t.Errorf("%s: %s checked from its files on the load from export data", name, l.Path)
			}
		}

		for _, debug := range []bool{false, true} {
			cfg := Config{Debug: debug}
			exports := func(words int) (*Named, int, error) {
				packages, err := EmitPackages(cfg, words, files.Files, files.Syntax, info, libs...)
				if err != nil {
					return nil, 0, err
				}

				if len(packages) > 0 && packages[0].Words > words {
					return nil, packages[0].Words, nil
				}

				return NamedOf(packages), 0, nil
			}

			want, wantLinked, err := EmitProgram(cfg, files.Files, files.Syntax, info, exports, libs...)
			if err != nil {
				continue // a program the backend refuses either way
			}

			got, gotLinked, err := EmitProgram(cfg, read.Files, read.Syntax, readInfo, exports, readLibs...)
			if err != nil {
				t.Errorf("%s debug=%v: from export data: %v", name, debug, err)
				continue
			}

			if !slices.Equal(gotLinked, wantLinked) {
				t.Errorf("%s debug=%v: links %v from export data, %v from files", name, debug, gotLinked, wantLinked)
			}

			if !bytes.Equal(got, want) {
				t.Errorf("%s debug=%v: the module from export data differs from the files' at line %d", name, debug, firstDifferentLine(got, want))
			}
		}
	}
}

// firstDifferentLine returns the number of the first line a and b do not
// share.
func firstDifferentLine(a, b []byte) int {
	la, lb := bytes.Split(a, []byte("\n")), bytes.Split(b, []byte("\n"))
	for i := range min(len(la), len(lb)) {
		if !bytes.Equal(la[i], lb[i]) {
			return i + 1
		}
	}

	return min(len(la), len(lb)) + 1
}

// exportsInMemory is an importer.ExportCache in memory, for the tests.
type exportsInMemory map[string][]byte

func (c exportsInMemory) Load(path string) ([]byte, bool) {
	data, ok := c[path]
	return data, ok
}

func (c exportsInMemory) Store(path string, data []byte) { c[path] = data }

func (c exportsInMemory) Remove(path string) { delete(c, path) }

// packagePrograms are two programs that share some standard packages
// and differ in the rest: their own code, the packages they load beside
// those, and what of the shared ones they call.
var packagePrograms = [2]string{
	"package main\nimport (\n\t\"fmt\"\n\t\"strings\"\n)\nfunc main() {\n\tfmt.Println(strings.ToUpper(\"a\"), 42)\n}\n",
	"package main\nimport (\n\t\"fmt\"\n\t\"os\"\n\t\"slices\"\n\t\"strconv\"\n\t\"strings\"\n)\nfunc twice(n int) int { return n * 2 }\nfunc main() {\n\txs := []int{3, 1, 2}\n\tslices.Retain(mut xs, func(x ref int) bool { return x > 1 })\n\tfmt.Println(strconv.Itoa(twice(xs[0])), strings.Repeat(\"b\", 2), len(os.Args))\n}\n",
}

// TestEmitPackagesIndependent writes the standard packages two programs
// load as a module each, each program built in a directory of its own:
// a package both load is the same text for both, in a release build and
// in a debug build, whatever else each program says or loads, so that
// its object serves every program; and each module compiles alone,
// declaring what it names of the packages it imports.
func TestEmitPackagesIndependent(t *testing.T) {
	for _, debug := range []bool{false, true} {
		checkPackagesIndependent(t, Config{Debug: debug})
	}
}

// checkPackagesIndependent is TestEmitPackagesIndependent for the build
// cfg describes.
func checkPackagesIndependent(t *testing.T, cfg Config) {
	t.Helper()
	var written [2]map[string][]byte
	for i, src := range packagePrograms {
		t.Chdir(t.TempDir())
		f, file, err := parser.ParseFile("packages.snello", []byte(src))
		if err != nil {
			t.Fatal(err)
		}

		info := &types.Info{}
		imp := importer.NewImporter(info)
		if _, err := (&types.Config{Importer: imp}).Check("", file, f, info); err != nil {
			t.Fatal(err)
		}

		packages, err := EmitPackages(cfg, minBoxWords, []*token.File{file}, []*ast.File{f}, info, libraries(imp)...)
		if err != nil {
			t.Fatal(err)
		}

		written[i] = map[string][]byte{}
		for _, p := range packages {
			written[i][p.Path] = p.Module
		}
	}

	shared := 0
	for path, module := range written[0] {
		other, ok := written[1][path]
		if !ok {
			continue
		}

		shared++
		if !bytes.Equal(module, other) {
			t.Errorf("debug %v: the module of %s differs between two programs", cfg.Debug, path)
		}
	}

	if shared < 2 || len(written[1]) <= len(written[0]) {
		t.Fatalf("the programs share %d packages, and the second loads %d against %d: the test needs some shared and some not", shared, len(written[1]), len(written[0]))
	}

	dir := t.TempDir()
	for path, module := range written[1] {
		module, err := Targeted(module) // the processor its functions are compiled for, as a build fills it in before it compiles a package's module
		if err != nil {
			t.Fatal(err)
		}

		ir := filepath.Join(dir, strings.ReplaceAll(path, "/", "_")+".ll")
		if err := os.WriteFile(ir, module, 0o644); err != nil {
			t.Fatal(err)
		}

		if out, err := exec.Command(Compiler(), "-Wno-override-module", "-O0", "-c", "-x", "ir", ir, "-o", ir+".o").CombinedOutput(); err != nil {
			t.Errorf("debug %v: the module of %s does not compile alone: %v\n%s", cfg.Debug, path, err, out)
		}
	}
}

// TestUnusedVarsUnwritten writes a package variable a reached body uses,
// and one only its value names, and leaves out one no reached code uses,
// whether a constant table or one made on first use, with the function
// its value calls.
func TestUnusedVarsUnwritten(t *testing.T) {
	out := emitSource(t, `package main
func made() int { return 2 }
func unmade() int { return 3 }
var base = made()
var used = [2]int{base, 1}
var table = [3]u64{1, 2, 3}
var lazyUnused = unmade()
func main() {
	print(used[0])
}`)
	for _, want := range []string{"@sn__used", "@sn__base", "@sn__made("} {
		if !strings.Contains(out, want) {
			t.Errorf("the module lacks %s, which main reaches:\n%s", want, out)
		}
	}

	for _, unwanted := range []string{"@sn__table", "@sn__lazyUnused", "@sn__unmade("} {
		if strings.Contains(out, unwanted) {
			t.Errorf("the module writes %s, which nothing reached uses", unwanted)
		}
	}
}

// TestStaticArrays writes a package variable of numbers as read-only
// data: an array of constants, an array of arrays with an element left
// to zero, a number and an array of booleans are constants of the
// module, made by nothing before they are read, and an array with an
// element a call makes is made on its first use; each reads back its
// values in both builds.
func TestStaticArrays(t *testing.T) {
	const src = "package main\nimport \"fmt\"\nvar table = [4]u64{1, 2, 3, 0xffffffffffffffff}\nvar grid = [2][2]i32{[2]i32{1, -2}, [2]i32{3}}\nvar made = [2]int{two(), 1}\nvar scalar = 5\nvar flags = [2]bool{true, false}\nfunc two() int { return 2 }\nfunc main() {\n\tfmt.Println(table[len(grid)+1], grid[1][0], grid[0][1], grid[1][1], made[0], scalar, flags[0])\n}\n"
	out := emitSource(t, src)
	for _, want := range []string{
		"@sn__table = internal constant [4 x i64] [i64 1, i64 2, i64 3, i64 -1]",
		"@sn__grid = internal constant [2 x [2 x i32]] [[2 x i32] [i32 1, i32 -2], [2 x i32] [i32 3, i32 0]]",
		"@sn__scalar = internal constant i64 5",
		"@sn__flags = internal constant [2 x i1] [i1 true, i1 false]",
		"@sn__made_lazy = ",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the module lacks %q", want)
		}
	}

	for _, name := range []string{"table", "grid", "scalar", "flags"} {
		if strings.Contains(out, "@sn__"+name+"_lazy") {
			t.Errorf("%s is made at its first use, not written as a constant", name)
		}
	}

	runBuilds(t, "statics", src, "18446744073709551615 3 -2 0 2 5 true\n")
}

// TestBuildGroups links the modules of a build for Windows, the
// program's and each package's, with LLVM's linker: every definition
// more than one writes, a drop, a map's hash and its table, a trait's
// table, is in a COMDAT group of its own name, of which the link keeps
// one, where Windows' linker refuses a second definition outside a
// group as a duplicate. The modules are compiled unoptimized, so that
// every definition reaches the link; the runtime's functions, which
// the link is not given, are left unresolved. A module for macOS
// writes no group, which its objects cannot hold.
func TestBuildGroups(t *testing.T) {
	const src = "package main\nimport \"fmt\"\ntrait Named {\n\tfunc (s ref Self) Name() string\n}\nstruct Cell impl Named {\n\tname string\n}\nfunc (c ref Cell) Name() string { return c.name.Clone() }\nfunc main() {\n\tm := map[int]string{1: \"one\"}\n\tvar n Named = Cell{name: \"cell\"}\n\tfmt.Println(m[1], n.Name(), fmt.Sprint(len(m)))\n}\n"
	for _, system := range []string{platform.Darwin, platform.Windows} {
		program, packages := emitBuild(t, "groups", src, Config{OS: system, Arch: platform.ARM64})
		grouped, fmtGrouped := bytes.Contains(program, []byte(" comdat")), false
		for _, p := range packages {
			fmtGrouped = fmtGrouped || p.Path == "fmt" && bytes.Contains(p.Module, []byte(" comdat"))
		}

		if grouped != (system == platform.Windows) || fmtGrouped != grouped {
			t.Fatalf("%s: COMDAT groups in the program's module %v and fmt's %v, want them on Windows alone", system, grouped, fmtGrouped)
		}
	}

	linker, err := exec.LookPath("lld-link")
	if err != nil {
		t.Skip("no lld-link")
	}

	program, packages := emitBuild(t, "groups", src, Config{OS: platform.Windows, Arch: platform.ARM64})
	modules := map[string][]byte{"program": program}
	for _, p := range packages {
		modules[strings.ReplaceAll(p.Path, "/", ".")] = p.Module
	}

	dir := t.TempDir()
	triple := platform.Target{OS: platform.Windows, Arch: platform.ARM64}.Triple()
	var objects []string
	for name, module := range modules {
		filled, err := Targeted(module) // as a build fills it, or a function compiled for more than the target would be refused
		if err != nil {
			t.Fatal(err)
		}

		ir, object := filepath.Join(dir, name+".ll"), filepath.Join(dir, name+".obj")
		if err := os.WriteFile(ir, filled, 0o644); err != nil {
			t.Fatal(err)
		}

		if out, err := exec.Command(Compiler(), "--target="+triple, "-Wno-override-module", "-O0", "-c", "-x", "ir", ir, "-o", object).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}

		objects = append(objects, object)
	}

	out, err := exec.Command(linker, append([]string{"/dll", "/noentry", "/nodefaultlib", "/force:unresolved", "/out:" + filepath.Join(dir, "groups.dll")}, objects...)...).CombinedOutput()
	if err != nil || bytes.Contains(out, []byte("duplicate symbol")) {
		t.Errorf("the modules do not link as one: %v\n%s", err, out)
	}
}

// No name the library's module may define for the program's to call, a
// function with a body, a method of a type that is not generic or a
// variable of a standard package, is a name the runtime's C defines:
// the two are one name space once the library's are not local.
func TestLibraryNamesDistinct(t *testing.T) {
	defined := map[string]bool{}
	for name, data := range snruntime.Files() {
		if !strings.HasSuffix(name, ".c") {
			continue
		}

		for _, line := range strings.Split(string(data), "\n") {
			if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '/' || line[0] == '#' || line[0] == '}' {
				continue
			}

			if i := strings.Index(line, "sn_"); i >= 0 {
				j := i
				for j < len(line) && (line[j] == '_' || line[j] >= 'a' && line[j] <= 'z' || line[j] >= 'A' && line[j] <= 'Z' || line[j] >= '0' && line[j] <= '9') {
					j++
				}

				defined[line[i:j]] = true
			}
		}
	}

	info := &types.Info{}
	imp := importer.NewImporter(info)
	for _, path := range importer.Paths() {
		if _, err := imp.Import(path); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}

	var clashes []string
	for _, p := range imp.Packages() {
		for _, d := range p.Syntax.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				fn, _ := info.Defs[d.Name].(*types.Func)
				if fn == nil || d.Body == nil {
					continue // a native, the runtime's by design
				}

				name := lower.FuncName(fn)
				if recv := fn.Type().(*types.Signature).Recv(); recv != nil {
					name = lower.MethodName(recv.Type(), d.Name.Name)
				}

				if defined[name] {
					clashes = append(clashes, name)
				}
			case *ast.VarDecl:
				if d.Const {
					continue // each module's own
				}

				for i, n := range d.Names {
					if obj := info.Defs[n]; obj != nil && i < len(d.Values) {
						for _, name := range []string{lower.ObjName(obj), lower.ObjName(obj) + "_get", lower.ObjName(obj) + "_lazy"} {
							if defined[name] {
								clashes = append(clashes, name)
							}
						}
					}
				}
			}
		}
	}

	if len(clashes) > 0 {
		t.Errorf("names of the library's the runtime's C defines too: %v", clashes)
	}
}

// TestUnsupported checks that a construct the backend does not lower
// is an error that names it, never silent wrong code.
func TestUnsupported(t *testing.T) {
	for _, r := range backendtest.Refusals {
		_, err := emit(t, "unsupported", "package main\n"+r.Src+"\n", Config{})
		if err == nil || !strings.Contains(err.Error(), "the LLVM backend does not support") || !strings.Contains(err.Error(), r.Want) {
			t.Errorf("%s: got %v, want an error naming %q", r.Src, err, r.Want)
		}
	}
}

// TestABIMatchesClang holds the backend's convention for every target
// to clang's for what the runtime passes: a C struct of three words,
// its string and slice, whose argument is a pointer marked byval
// exactly where clang marks it and whose result comes back through a
// pointer the caller passes; and its narrow scalars, a bool and a
// uint8, extended with zeros, as an argument and as a result, exactly
// where clang extends them.
func TestABIMatchesClang(t *testing.T) {
	if _, err := exec.LookPath(Compiler()); err != nil {
		t.Skip("no clang")
	}

	const src = "typedef struct { void *p; long long a, b; } s3;\n" +
		"void f(s3 x);\ns3 g(void);\n" +
		"_Bool b(void);\nunsigned char u(void);\nvoid n(_Bool x, unsigned char y);\n" +
		"void use(void) { s3 v = { 0 }; f(v); (void)g(); n(b(), u()); }\n"
	for _, target := range platform.Targets() {
		cmd := exec.Command(Compiler(), "--target="+target.Triple(), "-S", "-emit-llvm", "-o", "-", "-x", "c", "-")
		cmd.Stdin = strings.NewReader(src)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", target, err, out)
		}

		declared := map[string]string{} // each function's declaration, by name
		for _, line := range strings.Split(string(out), "\n") {
			for _, name := range []string{"f", "g", "b", "u", "n"} {
				if strings.HasPrefix(line, "declare") && strings.Contains(line, "@"+name+"(") {
					declared[name] = line
				}
			}
		}

		abi, err := targetABI(target.Arch, target.OS)
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}

		if got, want := strings.Contains(abi.words("%sn_string"), "byval"), strings.Contains(declared["f"], "byval"); got != want {
			t.Errorf("%s: the backend marks byval %v, clang %v: %s", target, got, want, declared["f"])
		}

		if !strings.Contains(declared["g"], "sret") {
			t.Errorf("%s: clang does not return the struct through sret: %s", target, declared["g"])
		}

		for _, c := range []struct{ typ, clang string }{
			{"i1", "zeroext i1 @b("}, {"i8", "zeroext i8 @u("}, {"i1", "i1 noundef zeroext"}, {"i8", "i8 noundef zeroext"},
		} {
			line := declared["b"] + declared["u"] + declared["n"]
			if got, want := abi.small(c.typ) != "", strings.Contains(line, c.clang); got != want {
				t.Errorf("%s: the backend extends %s %v, clang %v (%s): %s", target, c.typ, got, want, c.clang, line)
			}
		}
	}
}

// TestABI pins the calling convention of a three-word struct per
// processor and system, which clang decides for C and the backend must
// match, and the target triple written for each processor and system.
func TestABI(t *testing.T) {
	amd64, err := targetABI("amd64", "linux")
	if err != nil || amd64.words("%sn_string") != "ptr byval(%sn_string) align 8" {
		t.Errorf("amd64: %q, %v", amd64.words("%sn_string"), err)
	}

	arm64, err := targetABI("arm64", "linux")
	if err != nil || arm64.words("%sn_string") != "ptr" {
		t.Errorf("arm64: %q, %v", arm64.words("%sn_string"), err)
	}

	windows, err := targetABI("amd64", "windows")
	if err != nil || windows.words("%sn_string") != "ptr" {
		t.Errorf("windows/amd64: %q, %v", windows.words("%sn_string"), err)
	}

	if _, err := targetABI("riscv64", "linux"); err == nil {
		t.Error("riscv64: want an error, the convention is not known")
	}

	for _, tt := range []struct{ arch, os, want string }{
		{"arm64", "darwin", "arm64-apple-macosx14.4"}, // the oldest macOS a program runs on
		{"amd64", "darwin", "x86_64-apple-macosx14.4"},
		{"arm64", "linux", "aarch64-unknown-linux-gnu"},
		{"amd64", "linux", "x86_64-unknown-linux-gnu"},
	} {
		if got := triple(tt.arch, tt.os); got != tt.want {
			t.Errorf("triple(%s, %s) = %q, want %q", tt.arch, tt.os, got, tt.want)
		}
	}
}

// TestCrossCompile compiles the module emitted for each processor on
// Linux to an object, so that both calling conventions are checked by
// clang on every machine the suite runs on; running it is the other
// runner's job.
func TestCrossCompile(t *testing.T) {
	src := "package main\nimport \"fmt\"\nfunc main() {\n\tfmt.Println(\"hello, Snello\")\n}\n"
	for _, arch := range []string{"amd64", "arm64"} {
		module, err := emit(t, "hello", src, Config{Arch: arch, OS: "linux"})
		if err != nil {
			t.Fatal(err)
		}

		dir := t.TempDir()
		path := filepath.Join(dir, "hello.ll")
		if err := os.WriteFile(path, module, 0o644); err != nil {
			t.Fatal(err)
		}

		out, err := exec.Command(Compiler(), "-target", moduleTriple(module), "-O2", "-c", "-o", filepath.Join(dir, "hello.o"), path).CombinedOutput()
		if err != nil {
			t.Errorf("%s: %v\n%s", arch, err, out)
		}
	}
}

// BenchmarkEmit emits every program of backendtest once per
// iteration, parsed and checked ahead of time, and reports
// allocations, the number the coding standards track.
func BenchmarkEmit(b *testing.B) {
	type checked struct {
		f    *ast.File
		file *token.File
		info *types.Info
		libs []lower.Library
	}

	paths, _ := filepath.Glob(filepath.Join(backendtest.Shared, "*.snello"))
	var programs []checked
	for _, path := range paths {
		src, err := os.ReadFile(path)
		if err != nil {
			b.Fatal(err)
		}

		f, file, err := parser.ParseFile(path, src)
		if err != nil {
			b.Fatal(err)
		}

		info := &types.Info{}
		imp := importer.NewImporter(info)
		if _, err := (&types.Config{Importer: imp}).Check("", file, f, info); err != nil {
			b.Fatal(err)
		}

		programs = append(programs, checked{f, file, info, libraries(imp)})
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for _, p := range programs {
			if _, err := Emit(Config{}, p.file, p.f, p.info, p.libs...); err != nil {
				b.Fatal(err)
			}
		}
	}
}

// TestMapsFilesMark checks that the program's module defines the
// variable that gives its tasks guarded stacks, kept by llvm.used, on
// Windows alone and only when the program uses os.MapFile.
func TestMapsFilesMark(t *testing.T) {
	const mapping = "package main\n\nimport \"os\"\n\nfunc main() {\n\t_ = os.MapFile(\"f\")\n}\n"
	const reading = "package main\n\nimport \"os\"\n\nfunc main() {\n\t_ = os.ReadFile(\"f\")\n}\n"
	mark := "@" + lower.MapsFilesMark + " = global i8 1"
	for _, c := range []struct {
		name, src string
		os        string
		want      bool
	}{
		{"mapping on Windows", mapping, windows, true},
		{"reading on Windows", reading, windows, false},
		{"mapping on Linux", mapping, "linux", false},
	} {
		ir, err := emit(t, "marked", c.src, Config{Arch: "amd64", OS: c.os})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}

		got := strings.Contains(string(ir), mark) && strings.Contains(string(ir), "@llvm.used = appending global [1 x ptr] [ptr @"+lower.MapsFilesMark+"]")
		if got != c.want {
			t.Errorf("%s: the mark is there: %v, want %v", c.name, got, c.want)
		}
	}
}

// emit parses, checks and emits src as the program name.
func emit(t *testing.T, name, src string, cfg Config) ([]byte, error) {
	t.Helper()
	f, file, err := parser.ParseFile(name+".snello", []byte(src))
	if err != nil {
		t.Fatal(err)
	}

	info := &types.Info{}
	imp := importer.NewImporter(info)
	if _, err := (&types.Config{Importer: imp}).Check("", file, f, info); err != nil {
		t.Fatal(err)
	}

	return Emit(cfg, file, f, info, libraries(imp)...)
}

// checkProgram parses and checks src, a program of one file, with the
// standard library, as a build takes it.
func checkProgram(t *testing.T, name, src string) Program {
	t.Helper()
	f, file, err := parser.ParseFile(name+".snello", []byte(src))
	if err != nil {
		t.Fatal(err)
	}

	info := &types.Info{}
	imp := importer.NewImporter(info)
	if _, err := (&types.Config{Importer: imp}).Check("", file, f, info); err != nil {
		t.Fatal(err)
	}

	return Program{Files: []*token.File{file}, Syntax: []*ast.File{f}, Info: info, Libraries: libraries(imp)}
}

// emitBuild writes src's modules as a build does: the program's, and
// the module of each standard package it loads.
func emitBuild(t *testing.T, name, src string, cfg Config) ([]byte, []Package) {
	t.Helper()
	prog := checkProgram(t, name, src)
	var packages []Package
	exports := func(words int) (*Named, int, error) {
		var err error
		packages, err = EmitPackages(cfg, words, prog.Files, prog.Syntax, prog.Info, prog.Libraries...)
		if err != nil {
			return nil, 0, err
		}

		if len(packages) > 0 && packages[0].Words > words {
			return nil, packages[0].Words, nil
		}

		return NamedOf(packages), 0, nil
	}

	module, _, err := EmitProgram(cfg, prog.Files, prog.Syntax, prog.Info, exports, prog.Libraries...)
	if err != nil {
		t.Fatal(err)
	}

	return module, packages
}

// libraries returns the packages an importer loaded, as Emit takes
// them.
func libraries(imp *importer.Importer) []lower.Library {
	return lower.Libraries(imp.Packages())
}

// run builds src, a Snello program, through the backend and runs it,
// returning its standard output, its standard error and its exit code.
// The files under fixtures, if the directory exists, are copied beside
// the binary first, for a program that reads them.
func run(t *testing.T, name, src string, debug bool, fixtures ...string) (string, string, int) {
	t.Helper()
	return runInterrupted(t, name, src, debug, 0, fixtures...)
}

// runInterrupted is run for a program sent interrupts once it has
// printed its first line.
func runInterrupted(t *testing.T, name, src string, debug bool, interrupts int, fixtures ...string) (string, string, int) {
	t.Helper()
	prog := checkProgram(t, name, src)
	return execute(t, name, prog, debug, fixtures, interrupts, lower.Bindings(prog.Info, prog.Libraries)...)
}

// runDir builds the program in dir, a main package of one or several
// files with the packages of its own found through the module file
// above it, as snello build DIR does, and runs it.
func runDir(t *testing.T, dir string, debug bool) (string, string, int) {
	t.Helper()
	prog, info, libs, err := backendtest.LoadDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}

	program := Program{Files: prog.Files, Syntax: prog.Syntax, Info: info, Libraries: libs}
	return execute(t, filepath.Base(dir), program, debug, nil, 0, lower.Bindings(info, libs)...)
}

// execute builds prog as the program name, as a build does, in a
// directory of its own with the fixtures beside it and the C side of
// the packages that bind C, and runs it there; fixtures may be nil.
func execute(t *testing.T, name string, prog Program, debug bool, fixtures []string, interrupts int, bindings ...lower.Binding) (string, string, int) {
	t.Helper()
	dir := t.TempDir()
	for _, fixture := range fixtures {
		entries, err := os.ReadDir(fixture)
		if err != nil {
			continue // no files to place
		}

		for _, entry := range entries {
			data, err := os.ReadFile(filepath.Join(fixture, entry.Name()))
			if err != nil {
				t.Fatal(err)
			}

			if err := os.WriteFile(filepath.Join(dir, entry.Name()), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	bin, out, err := BuildProgram(dir, name, prog, platform.Host(), debug, bindings...)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	backendtest.Bounded(t, name, bin)
	backendtest.Cold(t, name, bin, !debug)
	if !debug { // an unoptimized build's frames are larger, and its tasks' stacks with them
		backendtest.Small(t, name, bin)
	}
	backendtest.Open(t, name, bin)
	stdout, stderr, code, err := backendtest.Run(bin, dir, interrupts)
	if err != nil {
		t.Fatalf("running %s: %v", name, err)
	}

	return stdout, stderr, code
}

func TestMain(m *testing.M) {
	if _, err := exec.LookPath(Compiler()); err != nil {
		os.Stderr.WriteString("skipping compiler/llvm tests: no clang on the PATH\n")
		os.Exit(0)
	}

	os.Setenv(VerifyEnv, VerifyOn) // every module the tests build checked by LLVM's verifier, in this process and in the commands it runs
	os.Exit(m.Run())
}

// emitSource parses, checks and emits the program src with the
// standard library, and returns what the backend writes, failing the
// test on any error. The tests beside each file of the backend read
// the output by the function that wrote it.
func emitSource(t *testing.T, src string) string {
	t.Helper()
	f, file, err := parser.ParseFile("t.snello", []byte(src))
	if err != nil {
		t.Fatal(err)
	}

	info := &types.Info{}
	imp := importer.NewImporter(info)
	if _, err := (&types.Config{Importer: imp}).Check("", file, f, info); err != nil {
		t.Fatal(err)
	}

	out, err := Emit(Config{}, file, f, info, libraries(imp)...)
	if err != nil {
		t.Fatal(err)
	}

	return string(out)
}

// irFunction returns the body of the IR function named name, up to its
// closing brace, or fails the test.
func irFunction(t *testing.T, out, name string) string {
	t.Helper()
	i := strings.Index(out, "define internal ")
	for i >= 0 {
		line := out[i:]
		line = line[:strings.Index(line, "\n")]
		if strings.Contains(line, " @"+name+"(") {
			body := out[i:]
			return body[:strings.Index(body, "\n}\n")]
		}

		next := strings.Index(out[i+1:], "define internal ")
		if next < 0 {
			break
		}

		i += 1 + next
	}

	t.Fatalf("no function written as @%s", name)
	return ""
}

// TestQuoteNames holds the module's names past ASCII to the IR's quoted
// form, and leaves the ASCII names, a string and a comment as they are.
func TestQuoteNames(t *testing.T) {
	module := "; from größe.snello\n%Größe = type { i32 }\ndefine i64 @sn__größe(%Größe %a0) {\n  %t1 = load i64, ptr @sn_x\n}\n!1 = !DIFile(filename: \"größe @ä.snello\")\n"
	want := "; from größe.snello\n%\"Größe\" = type { i32 }\ndefine i64 @\"sn__größe\"(%\"Größe\" %a0) {\n  %t1 = load i64, ptr @sn_x\n}\n!1 = !DIFile(filename: \"größe @ä.snello\")\n"
	if got := string(quoteNames([]byte(module))); got != want {
		t.Errorf("quoteNames =\n%s\nwant\n%s", got, want)
	}

	ascii := []byte("define void @sn_main() {\n}\n")
	if got := quoteNames(ascii); &got[0] != &ascii[0] {
		t.Error("a module of ASCII alone was copied")
	}
}

// runBuilds runs src as a release and as a debug build and fails the
// test unless each prints want, exits 0 and writes nothing to its
// standard error, where a debug build reports a block left unfreed.
func runBuilds(t *testing.T, name, src, want string) {
	t.Helper()
	for _, debug := range []bool{false, true} {
		if out, stderr, code := run(t, name, src, debug); code != 0 || out != want || stderr != "" {
			t.Errorf("debug %v: exit %d, printed %q, want %q; stderr %q", debug, code, out, want, stderr)
		}
	}
}
