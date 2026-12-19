// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package stack

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/toolchain"
	snelloruntime "github.com/snello-lang/snello/runtime"
)

const (
	// unreadSystem is a system whose binaries the analysis does not read.
	unreadSystem = system("freebsd")

	// runtimePrefix begins the name of every function of the runtime a
	// program can call, and movedPrefix the name of each of the layer's
	// calls of the C library made on the scheduler's stack, which the
	// layer reaches through the move's pointer alone and no program calls.
	runtimePrefix = "sn_"
	movedPrefix   = "sn_moved_c_"

	// runtimeMain is the program the runtime's files are linked whole
	// with, which calls none of them, runtimeMainFile its file and
	// runtimeBinary the binary the link writes.
	runtimeMain     = "int main(void) { return 0; }\n"
	runtimeMainFile = "main.c"
	runtimeBinary   = "whole"

	// mathLibrary is the C library's mathematics, a library of its own
	// on Linux.
	mathLibrary = "-lm"
)

// runtimeFlags are the options a build compiles the runtime's files
// with, as native.Flags lists them, which this package cannot import,
// since native imports it: native's TestRuntimeImports holds the objects
// of the build's own options to the same rule, on every system. And
// runtimeLevels are the two levels a build compiles the runtime at, a
// release build's, by clang, and a debug build's, by the C compiler.
var (
	runtimeFlags = []string{"-std=c11", "-fwrapv", "-fno-strict-aliasing", "-ffp-contract=off", "-fno-stack-protector",
		"-fno-jump-tables", "-pthread", "-fno-omit-frame-pointer", "-U_FORTIFY_SOURCE", "-D_FORTIFY_SOURCE=0",
		"-fno-math-errno", "-c"}
	runtimeLevels = []struct {
		name    string
		release bool
		flags   []string
	}{{"release", true, []string{"-O2"}}, {"debug", false, []string{"-O1", "-DSN_DEBUG"}}}
)

// image builds an Image from a table of functions, for the bound's own
// rules apart from any disassembler.
func image(a arch, fs ...*function) *Image {
	img := &Image{arch: a, os: linux, functions: map[string]*function{}}
	for _, f := range fs {
		img.functions[f.name] = f
	}

	return img
}

func fn(name string, frame int64, calls ...call) *function {
	return &function{name: name, frame: frame, calls: calls}
}

func to(name string) call { return call{kind: direct, target: name} }

// base is the function a task's stack begins in, as the runtime's is:
// its frame and a call through a pointer, the call of the task's entry.
func base(frame int64, name ...string) *function {
	f := fn("base", frame, call{kind: pointer})
	if len(name) > 0 {
		f.name = name[0]
	}

	return f
}

func TestBoundDeepestPath(t *testing.T) {
	img := image(arm64,
		base(32),
		fn("run", 64, to("a"), to("b")),
		fn("a", 100),
		fn("b", 16, to("c")),
		fn("c", 200),
	)
	b := img.Bound("run", "base", 160, Options{})
	if !b.Known() || b.Bytes != 160+32+64+16+200+redZone { // run, then b, then c: deeper than a
		t.Fatalf("got %+v", b)
	}

	if got := strings.Join(b.Path, " "); got != "base run b c" {
		t.Fatalf("path %q, want base run b c", got)
	}
}

// TestExceptionsOnStacks checks which programs' tasks keep a guarded
// stack for the system's exceptions: on Windows a program holding the
// runtime's mapper of a file's view, and none on Linux, nor on Windows
// one that maps no file.
func TestExceptionsOnStacks(t *testing.T) {
	img := image(amd64, fn(viewMapper, 32))
	if why := img.exceptionsOnStacks(); why != "" {
		t.Fatalf("Linux: %q", why)
	}

	img.os = windows
	if why := img.exceptionsOnStacks(); why == "" {
		t.Fatal("Windows, mapping a file: no reason")
	}

	none := image(amd64, fn("run", 16))
	none.os = windows
	if why := none.exceptionsOnStacks(); why != "" {
		t.Fatalf("Windows, no mapping: %q", why)
	}
}

func TestBoundAmd64ReturnAddresses(t *testing.T) {
	img := image(amd64, base(8), fn("run", 16, to("a")), fn("a", 24))
	b := img.Bound("run", "base", 64, Options{})
	if want := int64(64 + 8 + returnAddress + 16 + returnAddress + 24 + redZone); b.Bytes != want {
		t.Fatalf("got %d, want %d", b.Bytes, want)
	}
}

// TestBoundLibrary leaves unbounded a task whose path calls into a
// shared library, whatever the library and the function, and names the
// call and the rule it breaks; the same call below a function the
// runtime calls only off a small stack, or below a switch of stacks, is
// on no task's stack, and the task is bounded at that function's frame.
func TestBoundLibrary(t *testing.T) {
	for _, name := range []string{"malloc", "getaddrinfo", "sqlite3_step"} {
		img := image(arm64, base(0), fn("run", 10, to("quiet"), call{kind: library, target: name}), fn("quiet", 8))
		b := img.Bound("run", "base", 0, Options{})
		if b.Known() || !strings.Contains(b.Reason, "a call of "+name+", a function of a shared library") || !strings.Contains(b.Reason, "no small stack runs the C library's code") || !strings.Contains(b.Reason, "sn_c_") {
			t.Errorf("a call of %s: got %+v", name, b)
		}
	}

	img := image(arm64,
		base(0),
		fn("run", 10, to("sn_in_place_malloc"), to("moved")),
		fn("sn_in_place_malloc", 48, call{kind: library, target: "malloc"}),
		fn("moved", 16, to("onstack")),
		fn("onstack", 32, call{kind: library, target: "malloc"}),
	)
	opts := Options{Switches: []string{"onstack"}, InPlace: "sn_in_place_"}
	if b := img.Bound("run", "base", 0, opts); !b.Known() || b.Bytes != 10+16+32+redZone {
		t.Errorf("a call into the C library off the task's stack: got %+v", b)
	}

	if b := img.Bound("run", "base", 0, Options{}); b.Known() || !strings.Contains(b.Reason, "a call of malloc") {
		t.Errorf("the same functions under no trusted name: got %+v", b)
	}
}

// TestBoundThreadLocal counts the accessor of a thread-local variable,
// which macOS calls, as a call of no frame of its own: the task's own
// frames and, on x86-64, the return address the call pushes.
func TestBoundThreadLocal(t *testing.T) {
	img := image(arm64, base(0), fn("run", 10, call{kind: threadLocal}))
	img.os = darwin
	b := img.Bound("run", "base", 0, Options{})
	if !b.Known() || b.Bytes != 10+threadLocalFrame+redZone || strings.Join(b.Path, " ") != "base run "+threadLocalAccessor {
		t.Errorf("a thread-local's accessor on arm64: got %+v", b)
	}

	img = image(amd64, base(0), fn("run", 10, call{kind: threadLocal}))
	if b := img.Bound("run", "base", 0, Options{}); !b.Known() || b.Bytes != 10+threadLocalFrame+2*returnAddress+redZone {
		t.Errorf("a thread-local's accessor on x86-64: got %+v", b)
	}
}

// TestBoundUnreadPlatform leaves unbounded every task of a binary of a
// platform the analysis does not read, FreeBSD, macOS on x86-64 and
// Windows on arm64, a task of no call among them, and bounds the same
// task on each platform it reads.
func TestBoundUnreadPlatform(t *testing.T) {
	for _, c := range []struct {
		os   system
		arch arch
		read bool
	}{{unreadSystem, amd64, false}, {darwin, amd64, false}, {windows, arm64, false}, {darwin, arm64, true}, {linux, amd64, true}, {linux, arm64, true}, {windows, amd64, true}} {
		img := image(c.arch, base(0), fn("run", 10))
		img.os = c.os
		b := img.Bound("run", "base", 0, Options{})
		platform := string(c.os) + "/" + string(c.arch)
		switch {
		case c.read && !b.Known():
			t.Errorf("%s: got %+v, want a bound", platform, b)
		case !c.read && (b.Known() || !strings.Contains(b.Reason, "does not read the binaries of "+platform)):
			t.Errorf("%s: got %+v, want no bound", platform, b)
		}
	}
}

func TestBoundUnbounded(t *testing.T) {
	for _, c := range []struct {
		name string
		img  *Image
		want string
	}{
		{"recursion", image(arm64, base(0), fn("run", 8, to("a")), fn("a", 8, to("run"))), "recursion"},
		{"pointer", image(arm64, base(0), fn("run", 8, call{kind: pointer})), "through a pointer"},
		{"missing", image(arm64, base(0), fn("run", 8, to("gone"))), "not in the binary"},
		{"unknown", image(arm64, base(0), fn("run", 8, to("a")), &function{name: "a", unknown: "a jump through a register in a"}), "jump through a register"},
		{"sets sp", image(arm64, base(0), fn("run", 8, to("a")), &function{name: "a", setsSP: true}), "sets the stack pointer"},
		{"no base", image(arm64, fn("run", 8)), "no function base"},
	} {
		b := c.img.Bound("run", "base", 0, Options{})
		if b.Known() || !strings.Contains(b.Reason, c.want) {
			t.Errorf("%s: got %+v, want a reason with %q", c.name, b, c.want)
		}
	}
}

func TestBoundOptions(t *testing.T) {
	img := image(arm64,
		base(0),
		fn("run", 8, to("drop"), to("panic"), to("switch")),
		fn("drop", 40, call{kind: pointer}),
		fn("elem", 500),
		fn("panic", 30, to("onstack")),
		&function{name: "onstack", frame: 16, setsSP: true, calls: []call{{kind: pointer}}, unknown: "a frame that depends on a value in onstack"}, // what it runs is on another stack
		&function{name: "switch", frame: 160, setsSP: true},
	)
	opts := Options{Targets: map[string][]string{"drop": {"elem"}}, Switches: []string{"switch", "onstack"}}
	b := img.Bound("run", "base", 0, opts)
	if !b.Known() || b.Bytes != 8+40+500+redZone {
		t.Fatalf("got %+v", b)
	}

	if opts.Targets["base"] != nil {
		t.Fatalf("Bound changed the caller's targets: %v", opts.Targets)
	}

	opts.Targets["drop"] = []string{"gone"}
	if b := img.Bound("run", "base", 0, opts); b.Known() {
		t.Fatalf("a pointer's target not in the binary: got %+v", b)
	}
}

// TestBoundSharedName leaves unbounded a task that reaches a name the
// analysis trusts to be the runtime's, a switch, a call made only off a
// small stack, or a function with pointer targets it is told,
// when two functions of the binary carry that name: one of them may be
// a function of the program's, which a recursion in it shows, and
// trusting the name would count it at a frame. An untrusted shared name
// is the worst of both, as before.
func TestBoundSharedName(t *testing.T) {
	for _, name := range []string{"switch", "placed", "drop"} {
		img := image(arm64,
			base(0),
			fn("run", 8, to(name)),
			&function{name: name, frame: 16, calls: []call{to(name)}, shared: true},
		)
		opts := Options{Targets: map[string][]string{"drop": nil}, Switches: []string{"switch"}, InPlace: "placed"}
		if b := img.Bound("run", "base", 0, opts); b.Known() || !strings.Contains(b.Reason, "two functions are named "+name) {
			t.Errorf("%s shared: got %+v", name, b)
		}
	}

	img := image(arm64,
		base(0),
		fn("run", 8, to("helper")),
		&function{name: "helper", frame: 16, shared: true},
	)
	if b := img.Bound("run", "base", 0, Options{}); !b.Known() || b.Bytes != 8+16+redZone {
		t.Errorf("an untrusted shared name: got %+v", b)
	}
}

// TestBoundCold walks a task through the compiler's functions for cold
// regions: one with a bound is given its path, the red zone and, on
// x86-64, the return address as its need and counted at its own frame
// and the deepest of the dispatch, a path that parks included, since
// the guarded stack is the task's own; one that has no bound or
// recurses is given none and counted whole; a nested one is decided by
// its own path; and a function of the prefix shared by two is left as
// the shared names are.
func TestBoundCold(t *testing.T) {
	cold := "sn_cold$"
	run, nested, parking, lost, looping := cold+"a_run", cold+"b_run", cold+"c_run", cold+"d_run", cold+"e_run"
	for _, a := range []arch{arm64, amd64} {
		img := image(a,
			base(0),
			fn("task", 8, to(run), to(parking)),
			fn("calling", 8, to(run)),
			fn("losing", 8, to(run), to(lost)),
			fn("recursing", 8, to(looping)),
			fn(run, 16, to("deep"), to(nested)),
			fn(nested, 16, to("deeper")),
			fn("deep", 100),
			fn("deeper", 300),
			fn(parking, 16, to("deep"), to("wait")), // parks on its shallower path
			fn("wait", 40, to("switch")),
			fn("switch", 24),
			fn(lost, 16, call{kind: pointer}),
			fn(looping, 16, to("again")),
			fn("again", 8, to(looping)),
			fn("roomread", 8),
			fn("mover", 16, to("onstack")),
			fn("onstack", 16),
		)
		needs := map[string]int64{}
		opts := Options{Switches: []string{"switch", "onstack"}, Cold: cold, Dispatch: []string{"roomread", "mover"}, Needs: needs}
		ret := int64(0)
		if a == amd64 {
			ret = returnAddress
		}

		if b := img.Bound("task", "base", 0, opts); !b.Known() || b.Bytes != 8+16+16+16+redZone+4*ret { // both cold functions at their frame and the dispatch, the parking one too
			t.Errorf("%s: the cold functions counted at their frame and the dispatch: got %+v", a, b)
		}

		if b := img.Bound("calling", "base", 0, opts); !b.Known() || b.Bytes != 8+16+16+16+redZone+4*ret { // the task's frame, run's and the deeper of the dispatch, the mover and the switch it calls, with a return address at each of the four calls from the base
			t.Errorf("%s: a cold function with a need counted at its frame and the dispatch: got %+v", a, b)
		}

		if b := img.Bound("losing", "base", 0, opts); b.Known() || !strings.Contains(b.Reason, "a call through a pointer in "+lost) {
			t.Errorf("%s: a cold function with no bound counted whole: got %+v", a, b)
		}

		if b := img.Bound("recursing", "base", 0, opts); b.Known() || !strings.Contains(b.Reason, "a recursion through "+looping) {
			t.Errorf("%s: a cold function that recurses counted whole: got %+v", a, b)
		}

		want := map[string]int64{
			run:     16 + 100 + redZone + 2*ret, // its frame and deep's: nested, with a need of its own, is counted at its frame, 16, less than deep's
			nested:  16 + 300 + redZone + 2*ret,
			parking: 16 + 100 + redZone + 2*ret, // deep's path, the deeper; the park on the other costs nothing, since the guarded stack is the task's own
			lost:    0,
			looping: 0,
		}
		for name, n := range want {
			if got, ok := needs[name]; !ok || got != n {
				t.Errorf("%s: the need of %s is %d, %v, want %d", a, name, got, ok, n)
			}
		}
	}

	img := image(arm64, base(0), fn("task", 8, to(run)), &function{name: run, frame: 16, calls: []call{to(run)}, shared: true})
	if b := img.Bound("task", "base", 0, Options{Cold: cold, Needs: map[string]int64{}}); b.Known() || !strings.Contains(b.Reason, "two functions are named") {
		t.Errorf("a cold function's name shared: got %+v", b)
	}
}

// TestBoundUnderscore finds a function of a macOS binary by its name in
// C, without the underscore the system adds, and names it so in a path
// and in a reason; a Linux binary's names keep their underscores.
func TestBoundUnderscore(t *testing.T) {
	img := image(arm64, base(16, "_base"), fn("_run", 8, to("_leaf")), fn("_leaf", 24), fn("_calling", 8, call{kind: library, target: "___error"}))
	img.os = darwin
	if b := img.Bound("run", "base", 0, Options{}); !b.Known() || b.Bytes != 16+8+24+redZone || strings.Join(b.Path, " ") != "base run leaf" {
		t.Fatalf("macOS's names: got %+v", b)
	}

	if b := img.Bound("calling", "base", 0, Options{}); b.Known() || !strings.Contains(b.Reason, "a call of __error, ") {
		t.Fatalf("macOS's name of a library's function: got %+v", b)
	}

	img = image(arm64, base(16), fn("run", 8, call{kind: library, target: "__errno_location"}), fn("_only", 8))
	if b := img.Bound("run", "base", 0, Options{}); b.Known() || !strings.Contains(b.Reason, "a call of __errno_location, ") {
		t.Fatalf("Linux's names, which keep their underscores: got %+v", b)
	}

	if b := img.Bound("only", "base", 0, Options{}); b.Known() {
		t.Fatalf("a name found by an underscore only macOS adds: got %+v", b)
	}
}

func TestImageString(t *testing.T) {
	img := image(arm64, fn("run", 8, to("a"), call{kind: library, target: "malloc"}, call{kind: pointer}, call{kind: threadLocal}), &function{name: "a", setsSP: true, unknown: "x"})
	s := img.String()
	for _, want := range []string{"run 8 a lib:malloc * tlv", "a 0 (x) (sets sp)"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
}

// TestReadable reports the platforms whose binaries the analysis reads,
// and no other.
func TestReadable(t *testing.T) {
	for _, c := range []struct {
		goos, goarch string
		want         bool
	}{{platform.Linux, platform.AMD64, true}, {platform.Linux, platform.ARM64, true}, {platform.Darwin, platform.ARM64, true}, {platform.Darwin, platform.AMD64, false}, {platform.Windows, platform.AMD64, true}, {platform.Windows, platform.ARM64, false}, {"plan9", platform.AMD64, false}} {
		if got := Readable(c.goos, c.goarch); got != c.want {
			t.Errorf("%s/%s: %v, want %v", c.goos, c.goarch, got, c.want)
		}
	}
}

// TestRuntimeCallsMoved holds the runtime to the rule a task's bound
// rests on, that no code of the C library runs on a small stack: it
// compiles the runtime's files as a release build and as a debug build
// do, links them whole, and walks from every function a program can
// call, through the calls the analysis reads, to no call into a shared
// library. A function the runtime calls only off a small stack, and a
// switch of stacks, are not walked into: what they run is on another
// stack. Each call found is listed with the functions that make it.
func TestRuntimeCallsMoved(t *testing.T) {
	if runtime.GOOS == platform.Windows {
		t.Skip("the runtime's files are compiled here by the POSIX systems' compiler")
	}

	if !Readable(runtime.GOOS, runtime.GOARCH) {
		t.Skipf("the analysis does not read the binaries of %s/%s", runtime.GOOS, runtime.GOARCH)
	}

	cc := os.Getenv("CC")
	if cc == "" {
		cc = systemCC
	}

	clang := toolchain.Clang()
	tool := objdump
	if system(runtime.GOOS) == darwin {
		tool = otool
	}

	for _, need := range []string{cc, clang, tool} {
		if _, err := exec.LookPath(need); err != nil {
			t.Skipf("no %s", need)
		}
	}

	for _, level := range runtimeLevels {
		t.Run(level.name, func(t *testing.T) {
			compiler, flags := cc, level.flags
			if level.release {
				compiler = clang
			}

			if runtime.GOARCH == platform.AMD64 {
				flags = append(slices.Clone(flags), platform.LevelFlag+platform.X86Level)
			}

			img, err := Load(linkRuntime(t, compiler, flags))
			if err != nil {
				t.Fatal(err)
			}

			callers := libraryCalls(img, img.runtimeOptions())
			if len(callers) == 0 {
				return
			}

			var lines []string
			for function, by := range callers {
				lines = append(lines, fmt.Sprintf("%s, called by %s", function, strings.Join(by, ", ")))
			}

			slices.Sort(lines)
			t.Errorf("%d functions of a shared library are called on a stack that may be a small one:\n%s", len(lines), strings.Join(lines, "\n"))
		})
	}
}

// linkRuntime writes the runtime's files, compiles each with cc at the
// level's options, and links them whole with a program that calls none
// of them, so that every function of the runtime is in the binary,
// whose path it returns.
func linkRuntime(t *testing.T, cc string, level []string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range snelloruntime.Files() {
		if err := os.WriteFile(filepath.Join(dir, name), text, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	program := filepath.Join(dir, runtimeMainFile)
	if err := os.WriteFile(program, []byte(runtimeMain), 0o644); err != nil {
		t.Fatal(err)
	}

	bin := filepath.Join(dir, runtimeBinary)
	link := []string{"-pthread", "-o", bin}
	for _, source := range append(snelloruntime.Paths(dir), program) {
		object := strings.TrimSuffix(source, filepath.Ext(source)) + ".o"
		if out, err := exec.Command(cc, slices.Concat(runtimeFlags, level, []string{"-o", object, source})...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", filepath.Base(source), err, out)
		}

		link = append(link, object)
	}

	if system(runtime.GOOS) == linux {
		link = append(link, mathLibrary)
	}

	if out, err := exec.Command(cc, link...).CombinedOutput(); err != nil {
		t.Fatalf("link: %v\n%s", err, out)
	}

	return bin
}

// libraryCalls returns the functions of a shared library the runtime's
// functions of img reach on their callers' stack, each with the
// functions that call it, sorted: those a walk from every function
// named with runtimePrefix finds through the direct calls, never into a
// function opts has the analysis count at its own frame.
func libraryCalls(img *Image, opts Options) map[string][]string {
	w := walker{img: img, opts: opts}
	var work []*function
	seen := map[string]bool{}
	visit := func(f *function) {
		if f != nil && !seen[f.name] && !w.isSwitch(f.name) {
			seen[f.name] = true
			work = append(work, f)
		}
	}

	for _, name := range img.Functions() {
		if strings.HasPrefix(name, runtimePrefix) && !strings.HasPrefix(name, movedPrefix) {
			visit(img.function(name))
		}
	}

	callers := map[string][]string{}
	for len(work) > 0 {
		f := work[len(work)-1]
		work = work[:len(work)-1]
		for _, c := range f.calls {
			switch c.kind {
			case direct:
				visit(img.function(c.target))
			case library:
				function, by := img.plain(c.target), img.plain(f.name)
				if !slices.Contains(callers[function], by) {
					callers[function] = append(callers[function], by)
				}
			}
		}
	}

	for _, by := range callers {
		slices.Sort(by)
	}

	return callers
}
