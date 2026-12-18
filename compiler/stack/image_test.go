// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package stack

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/platform"
)

func TestParseInst(t *testing.T) {
	for _, c := range []struct {
		line string
		want inst
	}{
		{"0000000100001c70\tstp\tx29, x30, [sp, #-0x10]!", inst{addr: 0x100001c70, op: "stp", args: "x29, x30, [sp, #-0x10]!"}},
		{"0000000100001954\tbl\t0x100004870 ; symbol stub for: _malloc", inst{addr: 0x100001954, op: "bl", args: "0x100004870", note: "symbol stub for: _malloc"}},
		{"0000000100001944\tadrp\tx21, 11 ; 0x10000c000", inst{addr: 0x100001944, op: "adrp", args: "x21, 11", note: "0x10000c000"}},
		{"  4005d4:\tbl\t400480 <malloc@plt>", inst{addr: 0x4005d4, op: "bl", args: "400480 <malloc@plt>"}},
		{"  400600:\tstp\tx29, x30, [sp, #-48]!", inst{addr: 0x400600, op: "stp", args: "x29, x30, [sp, #-48]!"}},
		{"  40113a:\tcall   *0x2eb0(%rip)        # 403ff0 <free@GLIBC_2.2.5>", inst{addr: 0x40113a, op: "call", args: "*0x2eb0(%rip)", note: "403ff0 <free@GLIBC_2.2.5>"}},
		{"  401126:\tpush   %rbp", inst{addr: 0x401126, op: "push", args: "%rbp"}},
	} {
		got, ok := parseInst(c.line)
		if !ok || got != c.want {
			t.Errorf("%q: got %+v, %v; want %+v", c.line, got, ok, c.want)
		}
	}

	for _, line := range []string{"", "(__TEXT,__text) section", "Disassembly of section .text:", "/tmp/a.out:     file format elf64-littleaarch64"} {
		if got, ok := parseInst(line); ok {
			t.Errorf("%q read as an instruction: %+v", line, got)
		}
	}
}

func TestParseTarget(t *testing.T) {
	for _, c := range []struct {
		args, note string
		want       target
	}{
		{"_sn_free", "", target{name: "_sn_free", known: true}},
		{"0x100004870", "symbol stub for: _malloc", target{name: "_malloc", library: true, known: true}},
		{"0x100001978", "", target{addr: 0x100001978, known: true}},
		{"400480 <malloc@plt>", "", target{name: "malloc", library: true, known: true}},
		{"400700 <tail>", "", target{name: "tail", known: true}},
		{"400614 <run+0x14>", "", target{name: "run", offset: 0x14, known: true}},
		{"x8", "", target{}},
	} {
		if got := parseTarget(c.args, c.note); got != c.want {
			t.Errorf("%q %q: got %+v, want %+v", c.args, c.note, got, c.want)
		}
	}
}

// TestRead splits a listing into functions, macOS's and Linux's, and
// keeps the worse of two local functions of one name.
func TestRead(t *testing.T) {
	img := &Image{arch: arm64, functions: map[string]*function{}}
	img.read([]byte(`/tmp/a:
(__TEXT,__text) section
_run:
0000000100000010	sub	sp, sp, #0x20
0000000100000014	bl	_leaf
0000000100000018	ret
_leaf:
0000000100000020	sub	sp, sp, #0x10
0000000100000024	ret
_leaf:
0000000100000030	sub	sp, sp, #0x40
0000000100000034	ret
`), [2]uint64{})
	if f := img.functions["_run"]; f == nil || f.frame != 0x20 || len(f.calls) != 1 || f.calls[0].target != "_leaf" {
		t.Fatalf("_run: %+v", f)
	}

	if f := img.functions["_leaf"]; f == nil || f.frame != 0x40 {
		t.Fatalf("two _leaf, the larger kept: %+v", f)
	}
}

// loadSource is the program TestLoad builds: a frame of a known size, a
// call into the C library, write, which no compiler may drop, and a
// chain of calls.
const loadSource = `#include <unistd.h>
__attribute__((noinline)) int leaf(int n) { volatile char buf[512]; for (int i = 0; i < 512; i++) buf[i] = (char)n; return buf[n & 511]; }
__attribute__((noinline)) int quiet(int n) { return leaf(n) + 1; }
__attribute__((noinline)) int middle(int n) { write(1, "middle\n", 7); return quiet(n); }
__attribute__((noinline)) int base(int n) { return middle(n) + 1; }
int main(int argc, char **argv) { (void)argv; return base(argc); }
`

// loadC builds loadSource with the system's compiler, optimized and, as
// a build compiles C, with no check of a function's own arrays, whose
// failure is a call into the C library, and loads the binary.
func loadC(t *testing.T) *Image {
	t.Helper()
	if runtime.GOOS == platform.Windows {
		t.Skip("loadSource is POSIX C, its write; TestLoadPE reads Windows' binaries")
	}

	if !Readable(runtime.GOOS, runtime.GOARCH) {
		t.Skipf("the analysis does not read the binaries of %s/%s", runtime.GOOS, runtime.GOARCH)
	}

	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}

	tool := objdump
	if system(runtime.GOOS) == darwin {
		tool = otool
	}

	for _, need := range []string{cc, tool} {
		if _, err := exec.LookPath(need); err != nil {
			t.Skipf("no %s", need)
		}
	}

	dir := t.TempDir()
	src := filepath.Join(dir, "p.c")
	if err := os.WriteFile(src, []byte(loadSource), 0o644); err != nil {
		t.Fatal(err)
	}

	bin := filepath.Join(dir, "p")
	if out, err := exec.Command(cc, "-O2", "-fno-stack-protector", "-o", bin, src).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	img, err := Load(bin)
	if err != nil {
		t.Fatal(err)
	}

	return img
}

// TestLoad reads loadSource's functions from the binary the system's
// compiler and linker make of it: the chain of its own code is bounded
// at its frames, and the path that calls into the C library has no
// bound, which names the call.
func TestLoad(t *testing.T) {
	img := loadC(t)
	leaf := img.function("leaf")
	if leaf == nil || leaf.frame+redZone < 512 { // a function that calls nothing may keep the end of its array below the stack pointer, in the red zone
		t.Fatalf("leaf's frame and the red zone hold its 512 bytes: %+v\n%s", leaf, img)
	}

	b := img.Bound("leaf", "quiet", 0, Options{})
	if deepest := img.function("quiet").frame + leaf.frame; !b.Known() || b.Bytes < deepest {
		t.Fatalf("quiet calls leaf: got %+v, want at least %d\n%s", b, deepest, img)
	}

	if b := img.Bound("leaf", "base", 0, Options{}); b.Known() || !strings.Contains(b.Reason, "a call of write, a function of a shared library") {
		t.Fatalf("middle calls write: got %+v\n%s", b, img)
	}
}

func TestLoadNotABinary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x")
	if err := os.WriteFile(path, []byte("not a binary"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "neither Mach-O, ELF nor PE") {
		t.Fatalf("got %v", err)
	}
}

// TestDisassembler picks the objdump that reads a processor's ELF code:
// the system's own for the host's processor on Linux, else GNU's built
// for the processor, else LLVM's, else the one on the path.
func TestDisassembler(t *testing.T) {
	if runtime.GOOS == string(linux) {
		if got := disassembler(arch(runtime.GOARCH)); got != objdump {
			t.Errorf("the host's processor: %s, want %s", got, objdump)
		}
	}

	other := amd64
	if runtime.GOARCH == string(amd64) {
		other = arm64
	}

	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if got := disassembler(other); got != objdump {
		t.Errorf("no objdump for %s: %s, want the path's %s", other, got, objdump)
	}

	if runtime.GOOS == platform.Windows {
		t.Skip("the fake disassemblers are shell scripts, which Windows does not find on the path")
	}

	for _, name := range []string{llvmObjdump, elfMachines[other] + objdumpFor} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}

		if got := disassembler(other); got != name {
			t.Errorf("with %s on the path: %s", name, got)
		}
	}
}
