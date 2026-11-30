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
import ("fmt"; "net"; "os"; "time")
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
import ("fmt"; "io"; "net"; "os"; "time")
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

// splitPrograms are two programs that reach the same library code and
// differ in their own: a constant and a function of their own.
var splitPrograms = [2]string{
	"package main\nimport (\"fmt\"; \"strconv\"; \"strings\")\nfunc main() {\n\tfmt.Println(strconv.Itoa(42), strings.ToUpper(\"a\"))\n}\n",
	"package main\nimport (\"fmt\"; \"strconv\"; \"strings\")\nfunc twice(n int) int { return n * 2 }\nfunc main() {\n\tfmt.Println(strconv.Itoa(twice(21)+7), strings.ToUpper(\"b\"))\n}\n",
}

// The library's module is the same text for two programs that reach the
// same library code, whatever their own code says, which is what lets a
// build keep its object under the text's hash; the program's modules
// differ, and the program's declares the library's functions it calls.
func TestEmitSplitStable(t *testing.T) {
	var libs, progs [2][]byte
	for i, src := range splitPrograms {
		prog, lib, err := emitSplit(t, "split", src, Config{})
		if err != nil {
			t.Fatal(err)
		}

		progs[i], libs[i] = prog, lib
	}

	if !bytes.Equal(libs[0], libs[1]) {
		t.Errorf("the library's module differs between two programs that reach the same library code")
	}

	if bytes.Equal(progs[0], progs[1]) {
		t.Errorf("the program's modules of two programs are the same")
	}

	if !bytes.Contains(progs[0], []byte("declare hidden %sn_string @sn_strconv_Itoa(")) || !bytes.Contains(libs[0], []byte("define hidden %sn_string @sn_strconv_Itoa(")) {
		t.Errorf("the library's module does not define Itoa for the program's to declare")
	}

	if bytes.Contains(libs[0], []byte("@sn_main")) {
		t.Errorf("the library's module names the program's main")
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

// TestSplitGroups links the two modules of a program split for Windows
// with LLVM's linker: every definition both write, a drop, a map's
// hash and its table, a trait's table, is in a COMDAT group of its own
// name, of which the link keeps one, where Windows' linker refuses a
// second definition outside a group as a duplicate. The modules are
// compiled unoptimized, so that every definition reaches the link; the
// runtime's functions, which the link is not given, are left
// unresolved. A
// module for macOS writes no group, which its objects cannot hold.
func TestSplitGroups(t *testing.T) {
	const src = "package main\nimport \"fmt\"\ntrait Named {\n\tfunc (s ref Self) Name() string\n}\nstruct Cell impl Named {\n\tname string\n}\nfunc (c ref Cell) Name() string { return c.name.Clone() }\nfunc main() {\n\tm := map[int]string{1: \"one\"}\n\tvar n Named = Cell{name: \"cell\"}\n\tfmt.Println(m[1], n.Name(), fmt.Sprint(len(m)))\n}\n"
	for _, system := range []string{platform.Darwin, platform.Windows} {
		program, library, err := emitSplit(t, "groups", src, Config{OS: system, Arch: platform.ARM64})
		if err != nil {
			t.Fatal(err)
		}

		grouped := bytes.Contains(program, []byte(" comdat")) && bytes.Contains(library, []byte(" comdat"))
		if grouped != (system == platform.Windows) {
			t.Fatalf("%s: COMDAT groups in both modules %v, want them on Windows alone", system, grouped)
		}
	}

	linker, err := exec.LookPath("lld-link")
	if err != nil {
		t.Skip("no lld-link")
	}

	program, library, err := emitSplit(t, "groups", src, Config{OS: platform.Windows, Arch: platform.ARM64})
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	triple := platform.Target{OS: platform.Windows, Arch: platform.ARM64}.Triple()
	var objects []string
	for name, module := range map[string][]byte{"program": program, "library": library} {
		ir, object := filepath.Join(dir, name+".ll"), filepath.Join(dir, name+".obj")
		if err := os.WriteFile(ir, module, 0o644); err != nil {
			t.Fatal(err)
		}

		if out, err := exec.Command(Compiler(), "--target="+triple, "-Wno-override-module", "-O0", "-c", "-x", "ir", ir, "-o", object).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}

		objects = append(objects, object)
	}

	out, err := exec.Command(linker, append([]string{"/dll", "/noentry", "/nodefaultlib", "/force:unresolved", "/out:" + filepath.Join(dir, "groups.dll")}, objects...)...).CombinedOutput()
	if err != nil || bytes.Contains(out, []byte("duplicate symbol")) {
		t.Errorf("the two modules do not link as one: %v\n%s", err, out)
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
		if path == "builtin" {
			continue
		}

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

// emitSplit is emit for a build: the program's module and the library's,
// as EmitSplit writes them.
func emitSplit(t *testing.T, name, src string, cfg Config) ([]byte, []byte, error) {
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

	return EmitSplit(cfg, []*token.File{file}, []*ast.File{f}, info, libraries(imp)...)
}

// libraries returns the packages an importer loaded, as Emit takes
// them.
func libraries(imp *importer.Importer) []lower.Library {
	var libs []lower.Library
	for _, p := range imp.Packages() {
		libs = append(libs, lower.Library{Path: p.Path, File: p.File, Syntax: p.Syntax, CFiles: p.CFiles, Links: p.Links, Std: p.Std})
	}

	return libs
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
	module, library, err := emitSplit(t, name, src, Config{Debug: debug})
	if err != nil {
		t.Fatal(err)
	}

	return execute(t, name, module, library, debug, fixtures, interrupts)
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

	module, library, err := EmitSplit(Config{Debug: debug}, prog.Files, prog.Syntax, info, libs...)
	if err != nil {
		t.Fatal(err)
	}

	return execute(t, filepath.Base(dir), module, library, debug, nil, 0, lower.Bindings(info, libs)...)
}

// execute compiles the module as the program name, with the library's
// module beside it, nil for a program written as one, in a directory of
// its own with the fixtures beside it and the C side of the packages
// that bind C, and runs it there; fixtures may be nil.
func execute(t *testing.T, name string, module, library []byte, debug bool, fixtures []string, interrupts int, bindings ...lower.Binding) (string, string, int) {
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

	bin, out, err := BuildSplit(dir, name, module, library, platform.Host(), debug, bindings...)
	if err != nil {
		t.Fatalf("%v\n%s\n--- emitted IR ---\n%s\n--- the library's ---\n%s", err, out, module, library)
	}

	backendtest.Bounded(t, name, bin)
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
