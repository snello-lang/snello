// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package stack

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/platform"
)

// peSource is a program of no C library that calls the system's
// libraries as a Windows program does: through the thunk the linker
// writes for an import declared plainly, and through the slot itself
// for one declared imported, as the SDK's headers declare every
// function; a tail call through a thunk; a frame larger than a page,
// checked by its own stack probe; and a call into a library that is
// not the system's.
const peSource = `unsigned long __stdcall GetCurrentProcessId(void);
__declspec(dllimport) unsigned long __stdcall GetCurrentThreadId(void);
void __stdcall Other(void);
static volatile char sink;
__attribute__((naked)) void __chkstk(void) { __asm__("ret"); }
__attribute__((noinline)) int big(int n) {
    volatile char b[20000];
    for (int i = 0; i < n; i++) {
        b[i] = (char)i;
    }

    return b[n / 2];
}
__attribute__((noinline)) unsigned long thunked(void) { return GetCurrentProcessId() + 1; }
__attribute__((noinline)) unsigned long slot(void) { return GetCurrentThreadId() + 1; }
__attribute__((noinline)) unsigned long tail(void) { return GetCurrentProcessId(); }
__attribute__((noinline)) void other(void) {
    Other();
    sink = 1;
}
int start(void) {
    other();
    return big(3) + (int)thunked() + (int)slot() + (int)tail();
}
`

// pePatchSource is patchSource as a Windows program of no C library
// lays it out: the table of bounds, task_entry, and the functions of two
// spawns' tasks, one with a bound and one recursive.
const pePatchSource = `#include <stdint.h>
volatile uint32_t sn_task_a_bound = 4294967295u;
volatile uint32_t sn_task_b_bound = 4294967295u;
volatile int ended;
__attribute__((noinline)) void sn_task_a_run(void *p) { volatile char buf[200]; for (int i = 0; i < 200; i++) buf[i] = (char)(intptr_t)p; ended = buf[199]; }
__attribute__((noinline)) void sn_task_b_run(void *p) { volatile char b[16]; b[0] = 1; if (p != 0) sn_task_b_run((char *)p - 1); ended = b[0]; }
__attribute__((noinline)) void task_entry(void (*run)(void *), void *p) { run(p); ended = 1; }
int start(void) {
    task_entry(ended > 5 ? sn_task_b_run : sn_task_a_run, 0);
    return 0;
}
`

// peProbeSource is a Windows program of no C library whose stack probe
// saves two registers in a frame of 16 bytes, as the C runtime's does on
// x86-64; a task with a frame larger than a page, which the probe
// checks; crt_release, which the test's map names a function of the C
// runtime; a task that calls it; and task_entry, which runs a task as
// the runtime's base does.
const peProbeSource = `#include <stdint.h>
volatile int ended;
__attribute__((naked)) void __chkstk(void) {
    __asm__("subq $16, %rsp\n movq %r10, (%rsp)\n movq %r11, 8(%rsp)\n"
            "movq (%rsp), %r10\n movq 8(%rsp), %r11\n addq $16, %rsp\n ret");
}
__attribute__((noinline)) void crt_release(void *p) { ended = (int)(intptr_t)p; }
__attribute__((noinline)) void sn_task_big_run(void *p) {
    volatile char b[20000];
    for (int i = 0; i < 20000; i++) {
        b[i] = (char)(intptr_t)p;
    }

    ended = b[19999];
}
__attribute__((noinline)) void sn_task_release_run(void *p) {
    crt_release(p);
    ended = 2;
}
__attribute__((noinline)) void task_entry(void (*run)(void *), void *p) { run(p); ended = 1; }
int start(void) {
    task_entry(ended > 5 ? sn_task_release_run : sn_task_big_run, 0);
    return 0;
}
`

// peProbeMap is the linker's map of peProbeSource's binary as a link
// with the C runtime writes it: the probe from libcmt, as every Windows
// program links it, crt_release from the Universal CRT, and the tasks
// from the program's own object.
const peProbeMap = ` p

 Preferred load address is 0000000140000000

 0001:00000000       sn_task_big_run            0000000140001000 f   C:\Users\A B\AppData\Local\Temp\snello-build\main.o
 0001:00000080       sn_task_release_run        0000000140001080 f   C:\Users\A B\AppData\Local\Temp\snello-build\main.o
 0001:00000100       __chkstk                   0000000140001100     libcmt:d:\a01\_work\43\s\Intermediate\vctools\libcmt.nativeproj\objr\amd64\chkstk.obj
 0001:00000200       crt_release                0000000140001200     libucrt:d:\th.obj.amd64fre\minkernel\crts\ucrt\src\appcrt\heap\mt\objfre\amd64\free.obj
`

// peLibraries are the libraries peSource imports from, by the text of
// the definition an import library is made from: other.dll's function
// by its ordinal alone, as a library may export one.
var peLibraries = map[string]string{
	"kernel32": "LIBRARY kernel32.dll\nEXPORTS\n  GetCurrentProcessId\n  GetCurrentThreadId\n",
	"other":    "LIBRARY other.dll\nEXPORTS\n  Other @5 NONAME\n",
}

// peMachines are the linker's names of the processors.
var peMachines = map[string]string{platform.AMD64: "x64", platform.ARM64: "arm64"}

// linkPE links src for Windows on the processor arch, against import
// libraries the linker makes from peLibraries, and returns the binary's
// path; it skips the test without clang, lld-link or a disassembler
// that reads PE.
func linkPE(t *testing.T, arch, src string) string {
	t.Helper()
	for _, tool := range []string{"clang", "lld-link"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no " + tool)
		}
	}

	if _, err := exec.LookPath(llvmObjdump); err != nil && runtime.GOOS != string(darwin) {
		t.Skip("no " + llvmObjdump + ", which reads PE")
	}

	dir := t.TempDir()
	machine := "/machine:" + peMachines[arch]
	link := []string{"--target=" + platform.Target{OS: platform.Windows, Arch: arch}.Triple(), "-O2", "-fuse-ld=lld", "-nostdlib", "-Wl,/entry:start", "-Wl,/subsystem:console", "-Wl,/debug:symtab"}
	for name, def := range peLibraries {
		defPath, lib := filepath.Join(dir, name+".def"), filepath.Join(dir, name+".lib")
		if err := os.WriteFile(defPath, []byte(def), 0o644); err != nil {
			t.Fatal(err)
		}

		if out, err := exec.Command("lld-link", "/lib", "/def:"+defPath, machine, "/out:"+lib).CombinedOutput(); err != nil {
			t.Fatalf("import library: %v\n%s", err, out)
		}

		link = append(link, lib)
	}

	c, bin := filepath.Join(dir, "p.c"), filepath.Join(dir, "p.exe")
	if err := os.WriteFile(c, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	if out, err := exec.Command("clang", append(link, "-o", bin, c)...).CombinedOutput(); err != nil {
		t.Fatalf("link: %v\n%s", err, out)
	}

	return bin
}

// TestLoadPE reads a PE binary of each processor: a call through an
// import's thunk and through its slot each a call of the import, of the
// system's library or of another's, by its name or by its ordinal, a
// tail call through a thunk too, and a frame the stack probe checked
// counted whole.
func TestLoadPE(t *testing.T) {
	for _, arch := range []string{platform.AMD64, platform.ARM64} {
		t.Run(arch, func(t *testing.T) {
			img, err := Load(linkPE(t, arch, peSource))
			if err != nil {
				t.Fatal(err)
			}

			if img.os != windows || string(img.arch) != arch {
				t.Errorf("read as %s/%s", img.os, img.arch)
			}

			frame := int64(20000) // the array, rounded up below by each processor's alignment and saved registers
			if f := img.function("big"); f == nil || f.unknown != "" || f.setsSP || f.frame < frame || f.frame > frame+64 {
				t.Errorf("big: %+v, want a frame of at least %d", f, frame)
			}

			for name, want := range map[string]string{
				"thunked":             "GetCurrentProcessId",
				"slot":                "lib:GetCurrentThreadId",
				"tail":                "GetCurrentProcessId",
				"GetCurrentProcessId": "lib:GetCurrentProcessId",
				"other":               "Other",
				"Other":               "lib:Other",
			} {
				f := img.function(name)
				if f == nil {
					t.Errorf("no function %s in %v", name, img.Functions())
					continue
				}

				if got := kinds(f); !slices.Contains(strings.Fields(got), want) || f.unknown != "" {
					t.Errorf("%s: calls %q (%s), want %s among them", name, got, f.unknown, want)
				}
			}
		})
	}
}

// TestPatchPE patches the bounds of a PE binary of each processor: each
// task's bound found by its symbol, the bounded task's written and the
// recursive task's left unbounded, and the bounds read back as written;
// on a processor whose Windows binaries the analysis does not read, the
// tasks' code is read all the same and both are left unbounded.
func TestPatchPE(t *testing.T) {
	for _, arch := range []string{platform.AMD64, platform.ARM64} {
		t.Run(arch, func(t *testing.T) {
			bin := linkPE(t, arch, pePatchSource)
			bounds, err := Patch(bin, nil, "")
			if err != nil {
				t.Fatal(err)
			}

			a, b := bounds["sn_task_a_run"], bounds["sn_task_b_run"]
			table, err := Table(bin)
			if !Readable(platform.Windows, arch) {
				img, lerr := Load(bin)
				if lerr != nil {
					t.Fatal(lerr)
				}

				if f := img.function("sn_task_a_run"); f == nil || f.frame < 200 || f.unknown != "" {
					t.Errorf("sn_task_a_run: %+v, want a frame of at least 200", f)
				}

				if len(bounds) != 2 || a.Known() || b.Known() || !strings.Contains(a.Reason, "does not read the binaries of "+platform.Windows+"/"+arch) {
					t.Fatalf("bounds %+v, want none on a platform the analysis does not read", bounds)
				}

				if err != nil || len(table) != 2 || table["sn_task_a_run"] != lower.Unbounded || table["sn_task_b_run"] != lower.Unbounded {
					t.Fatalf("table %v, %v, want both unbounded", table, err)
				}

				return
			}

			if len(bounds) != 2 || !a.Known() || a.Bytes < 200 || b.Known() || !strings.Contains(b.Reason, "recursion") {
				t.Fatalf("bounds %+v, want sn_task_a_run's known and sn_task_b_run's a recursion", bounds)
			}

			if err != nil || len(table) != 2 || int64(table["sn_task_a_run"]) != a.Bytes || table["sn_task_b_run"] != lower.Unbounded {
				t.Fatalf("table %v, %v, want %d and unbounded", table, err, a.Bytes)
			}
		})
	}
}

// TestLinkMap reads which functions came from Microsoft's C runtime from
// a linker's map, and leaves unbounded a task that calls one, the call
// named, a function of the runtime's the program never names among
// them, never walked; a call of the program's own function named as one
// of the runtime's, which the link took over the runtime's, is counted
// at its own code's; and a name both the runtime and the program define,
// a static function of the program's beside the runtime's, is not the
// runtime's.
func TestLinkMap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "link.map")
	text := ` m

 Preferred load address is 0000000140000000

 Start         Length     Name                   Class
 0001:00000000 0000003eH .text                   CODE
 0001:00000000       round                      0000000140001000     m-d730b5.o
 0001:00000020       floor                      0000000140001020     m-d730b5.o
 0001:00002700       floor                      0000000140003700     libucrt:d:\th.obj.amd64fre\minkernel\crts\ucrt\src\appcrt\tran\amd64\floor.obj
 0001:00000010       run                        0000000140001010 f   C:\Users\A B\AppData\Local\Temp\snello-build\main.o
 0001:00002730       free                       0000000140003730     libucrt:d:\th.obj.amd64fre\minkernel\crts\ucrt\src\appcrt\heap\mt\objfre\amd64\free.obj
 0001:0000b500       memset                     000000014000c500     libvcruntime:D:\a\_work\1\s\objr\amd64\memset.obj
 0001:0004913c       MovUpTo128WithXMM          000000014004a13c     libvcruntime:D:\a\_work\1\s\objr\amd64\memcpy.obj
 0002:000079d8       __imp_HeapAlloc            00000001400159d8     kernel32:KERNEL32.dll
`
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}

	img := image(amd64, base(0), fn("run", 16, to("free"), to("round")), fn("free", 8), fn("round", 4000))
	img.os = windows
	if err := img.readLinkMap(path); err != nil {
		t.Fatal(err)
	}

	if !img.cRuntime["free"] || !img.cRuntime["memset"] || img.cRuntime["round"] || img.cRuntime["floor"] || img.cRuntime["run"] || img.cRuntime["__imp_HeapAlloc"] {
		t.Fatalf("the C runtime's functions: %v", img.cRuntime)
	}

	b := img.Bound("run", "base", 0, Options{})
	if b.Known() || !strings.Contains(b.Reason, "a call of free, a function of the C runtime linked into the program") || !strings.Contains(b.Reason, "sn_c_") {
		t.Fatalf("a call of the C runtime's free: got %+v", b)
	}

	img.functions["run"] = fn("run", 16, to("round")) // the program's own, under a name of the runtime's
	b = img.Bound("run", "base", 0, Options{})
	if want := int64(16 + 4000 + 2*returnAddress + redZone); !b.Known() || b.Bytes != want || !slices.Contains(b.Path, "round") {
		t.Fatalf("got %+v, want %d bytes through round's own code", b, want)
	}

	img.cRuntime["round"] = true // as if the runtime's: never walked
	if b := img.Bound("run", "base", 0, Options{}); b.Known() || !strings.Contains(b.Reason, "a call of round, a function of the C runtime") {
		t.Fatalf("round as the runtime's: got %+v", b)
	}

	img.functions["run"] = fn("run", 16, to("MovUpTo128WithXMM")) // the C runtime's, which no program names
	img.functions["MovUpTo128WithXMM"] = fn("MovUpTo128WithXMM", 8)
	if b := img.Bound("run", "base", 0, Options{}); b.Known() || !strings.Contains(b.Reason, "a call of MovUpTo128WithXMM, a function of the C runtime") {
		t.Fatalf("a function of the C runtime's own: got %+v", b)
	}
}

// TestLinkMapProbe walks the stack probe, which the C runtime supplies,
// as the binary's own code: in a program linked for x86-64 whose map
// names the probe libcmt's and crt_release the Universal CRT's, the
// probe is not taken for the C runtime's, its frame of 16 bytes is read
// from its code, and a task whose frame it checks is bounded, its path
// through the probe; a task that calls crt_release is unbounded, the
// call named.
func TestLinkMapProbe(t *testing.T) {
	bin := linkPE(t, platform.AMD64, peProbeSource)
	img, err := Load(bin)
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), LinkMapFile)
	if err := os.WriteFile(path, []byte(peProbeMap), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := img.readLinkMap(path); err != nil {
		t.Fatal(err)
	}

	if img.cRuntime["__chkstk"] || !img.cRuntime["crt_release"] {
		t.Fatalf("the C runtime's functions: %v, want crt_release and not the probe", img.cRuntime)
	}

	if f := img.function("__chkstk"); f == nil || f.frame != 16 || f.unknown != "" {
		t.Fatalf("__chkstk: %+v, want a frame of 16 bytes read from its code", f)
	}

	frame := int64(20000) // the array, below which the probe's frame and two return addresses go
	if b := img.Bound("sn_task_big_run", "task_entry", 0, Options{}); !b.Known() || !slices.Contains(b.Path, "__chkstk") || b.Bytes < frame+16+2*returnAddress+redZone {
		t.Fatalf("a task whose frame the probe checks: got %+v, want a bound of at least %d through __chkstk", b, frame+16+2*returnAddress+redZone)
	}

	if b := img.Bound("sn_task_release_run", "task_entry", 0, Options{}); b.Known() || !strings.Contains(b.Reason, "a call of crt_release, a function of the C runtime linked into the program") {
		t.Fatalf("a task that calls the C runtime's crt_release: got %+v, want no bound", b)
	}
}
