// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package stack

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/types"
	"github.com/snello-lang/snello/internal/testproc"
)

// patchSource is a program laid out as a Snello program is for Patch:
// the runtime's task_entry, which calls a task's function through a
// pointer, and the functions of two spawns' tasks, each with the
// variable of its bound beside it, one with a bound and one recursive.
// It prints its bounds as it runs. mappingSource is the same program
// with the runtime's mapper of a file's view, reached as a program that
// maps a file reaches it.
// windowsLineEnd and unixLineEnd are a line's end as Windows' C library
// writes one to a stream in text mode and as every other system does.
// systemCC is the system's C compiler, windowsCC Windows', which has no
// cc, and windowsSuffix what ends the name of a Windows program.
const (
	windowsLineEnd = "\r\n"
	unixLineEnd    = "\n"
	systemCC       = "cc"
	windowsCC      = "clang"
	windowsSuffix  = ".exe"
	patchSource    = `#include <stdint.h>
#include <stdio.h>
volatile uint32_t sn_task_a_bound = 4294967295u;
volatile uint32_t sn_task_b_bound = 4294967295u;
volatile int ended;
__attribute__((noinline)) void sn_task_a_run(void *p) { volatile char buf[200]; for (int i = 0; i < 200; i++) buf[i] = (char)(intptr_t)p; ended = buf[199]; }
__attribute__((noinline)) void sn_task_b_run(void *p) { volatile char b[16]; b[0] = 1; if (p != NULL) sn_task_b_run((char *)p - 1); ended = b[0]; }
__attribute__((noinline)) void task_entry(void (*run)(void *), void *p) { run(p); ended = 1; }
int main(int argc, char **argv) {
	(void)argv;
	task_entry(argc > 5 ? sn_task_b_run : sn_task_a_run, NULL);
	printf("%u %u\n", (unsigned)sn_task_a_bound, (unsigned)sn_task_b_bound);
	return 0;
}
`
	mappingSource = `#include <stdint.h>
#include <stdio.h>
volatile uint32_t sn_task_a_bound = 4294967295u;
volatile int ended;
__attribute__((noinline)) void sn_task_a_run(void *p) { volatile char buf[200]; for (int i = 0; i < 200; i++) buf[i] = (char)(intptr_t)p; ended = buf[199]; }
__attribute__((noinline)) void task_entry(void (*run)(void *), void *p) { run(p); ended = 1; }
__attribute__((noinline)) int sn_os_mapView(void) { volatile char v[32]; v[0] = 1; return v[0]; }
int main(int argc, char **argv) {
	(void)argv;
	task_entry(sn_task_a_run, NULL);
	if (argc > 5) {
		sn_os_mapView();
	}

	printf("%u\n", (unsigned)sn_task_a_bound);
	return 0;
}
`
)

// patchWindowsFlags link a program on Windows as a Snello program is:
// by LLVM's linker, keeping the symbol table; patchLinuxFlags on Linux,
// binding every import as the program starts.
var (
	patchWindowsFlags = []string{"-D_CRT_SECURE_NO_WARNINGS", "-fuse-ld=lld", "-Wl,/debug:symtab"}
	patchLinuxFlags   = []string{"-Wl,-z,now"}
)

// buildPatch builds src with the system's compiler as a Snello program
// is linked, and returns the binary: on Windows by clang through LLVM's
// linker, keeping the symbols the analysis finds the functions by.
func buildPatch(t *testing.T, src string) string {
	t.Helper()
	cc := os.Getenv("CC")
	if cc == "" {
		cc = systemCC
		if runtime.GOOS == platform.Windows {
			cc = windowsCC
		}
	}

	tool := objdump
	switch system(runtime.GOOS) {
	case darwin:
		tool = otool
	case windows:
		tool = llvmObjdump
	}

	for _, need := range []string{cc, tool} {
		if _, err := exec.LookPath(need); err != nil {
			t.Skipf("no %s", need)
		}
	}

	dir := t.TempDir()
	c := filepath.Join(dir, "p.c")
	if err := os.WriteFile(c, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	bin := filepath.Join(dir, "p")
	if system(runtime.GOOS) == windows {
		bin += windowsSuffix
	}

	args := []string{"-O1", "-fno-stack-protector", "-o", bin, c}
	switch system(runtime.GOOS) {
	case linux:
		args = append(args, patchLinuxFlags...)
	case windows:
		args = append(args, patchWindowsFlags...)
	}

	if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	return bin
}

// TestPatch patches the bounds of a program of the system the tests run
// on: the bounded task's written, the recursive task's left unbounded,
// the bounds read back as written and the patched program run. On a
// platform whose binaries the analysis does not read, neither task has
// a bound and the program is left as linked.
func TestPatch(t *testing.T) {
	bin := buildPatch(t, patchSource)
	bounds, err := Patch(bin, nil, "")
	if err != nil {
		t.Fatal(err)
	}

	a, b := bounds["sn_task_a_run"], bounds["sn_task_b_run"]
	want, why := uint32(lower.Unbounded), "does not read the binaries"
	if Readable(runtime.GOOS, runtime.GOARCH) {
		want, why = uint32(a.Bytes), "recursion"
	}

	if len(bounds) != 2 || a.Known() != Readable(runtime.GOOS, runtime.GOARCH) || a.Known() && a.Bytes < 200 || b.Known() || !strings.Contains(b.Reason, why) {
		t.Fatalf("bounds %+v, want sn_task_a_run's known where the analysis reads the platform's binaries, and sn_task_b_run's none: %s", bounds, why)
	}

	table, err := Table(bin)
	if err != nil || len(table) != 2 || table["sn_task_a_run"] != want || table["sn_task_b_run"] != lower.Unbounded {
		t.Fatalf("table %v, %v, want %d and unbounded", table, err, want)
	}

	out, err := testproc.Command(bin).CombinedOutput()                  // on macOS, a binary whose signature no longer matched would be killed
	got := strings.ReplaceAll(string(out), windowsLineEnd, unixLineEnd) // Windows' C library writes a line's end as two bytes to a stream in text mode
	if want := fmt.Sprintf("%d %d\n", table["sn_task_a_run"], table["sn_task_b_run"]); err != nil || got != want {
		t.Fatalf("the patched program: %v, %q, want %q", err, got, want)
	}

	if _, err := os.Stat(bin + patched); !os.IsNotExist(err) {
		t.Errorf("the copy written beside the binary is left: %v", err)
	}
}

// TestPatchExceptionsOnStacks checks that a program holding the
// runtime's functions of a mapped file leaves its tasks unbounded on
// Windows, each on a guarded stack, and bounded as the same task of a
// program without them anywhere else.
func TestPatchExceptionsOnStacks(t *testing.T) {
	if !Readable(runtime.GOOS, runtime.GOARCH) {
		t.Skipf("the analysis does not read the binaries of %s/%s", runtime.GOOS, runtime.GOARCH)
	}

	plain, err := Patch(buildPatch(t, patchSource), nil, "")
	if err != nil {
		t.Fatal(err)
	}

	mapping, err := Patch(buildPatch(t, mappingSource), nil, "")
	if err != nil {
		t.Fatal(err)
	}

	without, with := plain["sn_task_a_run"], mapping["sn_task_a_run"]
	if !without.Known() {
		t.Fatalf("the task of a program that maps no file: %+v", without)
	}

	if system(runtime.GOOS) == windows {
		if with.Known() || !strings.Contains(with.Reason, "maps a file") {
			t.Fatalf("the task of a program that maps a file: %+v, want no bound", with)
		}

		return
	}

	if !with.Known() || with.Bytes != without.Bytes {
		t.Fatalf("a task of a program with the mapping's functions has %+v, where it has %+v without", with, without)
	}
}

// TestPatchNoSpawn checks a program with no spawn is left as linked.
func TestPatchNoSpawn(t *testing.T) {
	bin := buildPatch(t, strings.NewReplacer("sn_task_a_run", "task_a", "sn_task_b_run", "task_b").Replace(patchSource))
	before, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}

	if bounds, err := Patch(bin, nil, ""); err != nil || bounds != nil {
		t.Fatalf("got %v, %v", bounds, err)
	}

	if after, err := os.ReadFile(bin); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("the binary changed: %v", err)
	}
}

func TestPatchErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x")
	if err := os.WriteFile(path, []byte("not a binary"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Patch(path, nil, ""); err == nil {
		t.Error("Patch of no binary: no error")
	}

	if _, err := Table(path); err == nil {
		t.Error("Table of no binary: no error")
	}

	bin := buildPatch(t, strings.ReplaceAll(patchSource, "sn_task_a_bound", "other_bound"))
	if _, err := Table(bin); err == nil || !strings.Contains(err.Error(), "the bound of sn_task_a_run") {
		t.Errorf("Table of a program with a spawn and no variable of its bound: %v", err)
	}

	bin = buildPatch(t, strings.NewReplacer("sn_task_a_run", "task_a", "sn_task_b_run", "task_b").Replace(patchSource))
	if table, err := Table(bin); err != nil || len(table) != 0 {
		t.Errorf("Table of a program with no spawn: %v, %v", table, err)
	}
}

func TestRuntimeOptions(t *testing.T) {
	drop, hash, init := lower.ElemDropPrefix+"a", lower.KeyHashPrefix+"k", lower.LazyInitPrefix+"v"
	caught := lower.CatchAdapter(types.Typ[types.Int]) + " " + lower.SpawnBody("sn_main$spawn1") // by name
	img := image(arm64, fn(drop, 8), fn(lower.ElemDropPrefix+"b.isra.0", 8), fn(hash, 8), fn(init, 8), fn(mapPrefix+"find", 8), fn("other", 8), fn(lower.SpawnBody("sn_main$spawn1"), 8), fn(lower.CatchAdapter(types.Typ[types.Int]), 8))
	opts := img.runtimeOptions()
	if got := strings.Join(opts.Targets[lazyMaker], " "); got != init {
		t.Errorf("the initializers %q", got)
	}

	if got := strings.Join(opts.Targets[catcher], " "); got != caught {
		t.Errorf("the functions run under a mark %q, want %q", got, caught)
	}

	for _, f := range []string{mapPrefix + "find", "find_slot"} {
		if got := strings.Join(opts.Targets[f], " "); got != drop+" "+hash {
			t.Errorf("%s's targets %q, want the map's drop, not a copy, and the key hash", f, got)
		}
	}

	if _, ok := opts.Targets["other"]; ok {
		t.Error("a function of no map has targets")
	}

	if strings.Join(opts.Switches, " ") != switchTask+" "+onStack+" "+onBoundedStack+" "+longJump || opts.InPlace != inPlace {
		t.Errorf("switches %v, in place %q", opts.Switches, opts.InPlace)
	}

	if opts.Cold != lower.ColdPrefix || opts.Needs == nil || strings.Join(opts.Dispatch, " ") != roomRead+" "+mover {
		t.Errorf("cold %q, dispatch %v, needs %v: want the compiler's prefix, the room's read and the move, and a map to fill", opts.Cold, opts.Dispatch, opts.Needs)
	}
}
