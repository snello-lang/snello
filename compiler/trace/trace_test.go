// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package trace

import (
	"bytes"
	"encoding/binary"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/toolchain"
	"github.com/snello-lang/snello/runtime"
)

// program is C shaped as a Snello program's, each line of a Snello
// function's body under a line directive naming the program's file and
// the generated lines under the generated name: at is a function of its
// own that render calls, and main is generated.
const program = `#include <stdlib.h>
#line 10 "grid.snello"
__attribute__((noinline)) static int at(const int *xs, int n, int i) { if (i >= n) abort(); return xs[i]; }
#line 1 "<generated>"
#line 20 "grid.snello"
int render(const int *xs, int n) { return at(xs, n, 5); }
#line 1 "<generated>"
int main(void) { int xs[3] = { 0 }; return render(xs, 3); }
`

// between is C with a function of no debugging information, as the
// runtime's are in a release build, between two functions of the
// program in one section, whose line table runs on across it.
const between = `#line 10 "grid.snello"
__attribute__((noinline)) int first(int x) { return x + 1; }
#line 1 "<generated>"
__attribute__((nodebug, noinline)) int helper(int x) { return x * 3; }
#line 30 "grid.snello"
__attribute__((noinline)) int last(int x) { return helper(x) + first(x); }
`

// named is a module as the compiler writes a release build's: each
// function the program names carries that name with its symbol as its
// linkage name, under a unit of line tables that keeps every function's
// subprogram; lone is written into nothing, and strings.Index into
// main, where its check stays a call of its own.
const named = `declare void @abort() noreturn

define internal i64 @sn_strings_Index(i64 %a) !dbg !10 {
  %c = icmp sgt i64 %a, 100, !dbg !13
  br i1 %c, label %bad, label %ok, !dbg !13
bad:
  call void @abort(), !dbg !13
  unreachable
ok:
  %b = mul i64 %a, 3, !dbg !14
  ret i64 %b, !dbg !14
}

define i64 @sn_main(i64 %a) !dbg !20 {
  %r = call i64 @sn_strings_Index(i64 %a), !dbg !23
  %s = add i64 %r, 1, !dbg !24
  ret i64 %s, !dbg !24
}

define i64 @sn_lone(i64 %a) noinline !dbg !30 {
  %s = add i64 %a, 7, !dbg !33
  ret i64 %s, !dbg !33
}

!llvm.dbg.cu = !{!0}
!llvm.module.flags = !{!1, !2}
!0 = distinct !DICompileUnit(language: DW_LANG_C, file: !3, producer: "snello", isOptimized: true, runtimeVersion: 0, emissionKind: LineTablesOnly, debugInfoForProfiling: true)
!1 = !{i32 7, !"Dwarf Version", i32 4}
!2 = !{i32 2, !"Debug Info Version", i32 3}
!3 = !DIFile(filename: "grid.snello", directory: "/src")
!4 = !DISubroutineType(types: !{null})
!10 = distinct !DISubprogram(name: "strings.Index", linkageName: "sn_strings_Index", scope: !3, file: !3, line: 5, type: !4, scopeLine: 5, spFlags: DISPFlagDefinition, unit: !0)
!13 = !DILocation(line: 6, scope: !10)
!14 = !DILocation(line: 7, scope: !10)
!20 = distinct !DISubprogram(name: "main", linkageName: "sn_main", scope: !3, file: !3, line: 9, type: !4, scopeLine: 9, spFlags: DISPFlagDefinition, unit: !0)
!23 = !DILocation(line: 10, scope: !20)
!24 = !DILocation(line: 11, scope: !20)
!30 = distinct !DISubprogram(name: "lone", linkageName: "sn_lone", scope: !3, file: !3, line: 19, type: !4, scopeLine: 19, spFlags: DISPFlagDefinition, unit: !0)
!33 = !DILocation(line: 20, scope: !30)
`

// dropped is C shaped as a Snello program's with a function nothing
// calls, which a link that leaves out what nothing reaches drops.
const dropped = `#include <stdlib.h>
#line 10 "grid.snello"
__attribute__((noinline)) int unreached(int x) { if (x > 9) abort(); return x * 3; }
#line 20 "grid.snello"
__attribute__((noinline)) int reached(int x) { if (x > 9) abort(); return x + 1; }
#line 1 "<generated>"
int main(int argc, char **argv) { (void)argv; return reached(argc); }
`

// TestTableAndPatch reads the table of a compiled object and writes its
// anchors into the linked binary: the table has an anchor for each
// function, a frame of at at its line and of render at its own, and
// none of the generated main; once patched, the anchors hold the
// functions' addresses in the binary, in order of address, and the
// reference word holds its own address.
func TestTableAndPatch(t *testing.T) {
	cc, dir := compilerAndHeaders(t)
	compile := func(name, src string, flags ...string) string {
		return compileC(t, cc, dir, name, src, flags...)
	}

	// A debug build's object: unoptimized, with every variable, type and
	// block described, and its file named by its path, which the table
	// holds by its base name.
	debugObj := compile("debug", strings.ReplaceAll(program, `"grid.snello"`, `"src/grid.snello"`), "-O0", "-g")
	debugTable, debugLayout, err := Table("", debugObj)
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"\x00grid.snello\x00", "\x00at\x00", "\x00render\x00"} {
		if !strings.Contains(string(debugTable[headerBytes:]), want) {
			t.Errorf("the debug object's table lacks %q", want)
		}
	}

	if !slices.Contains(debugLayout.Anchors, "at") || !slices.Contains(debugLayout.Anchors, "render") {
		t.Errorf("the debug object's anchors %v lack at or render", debugLayout.Anchors)
	}

	obj := compile("program", program)
	table, layout, err := Table("", obj)
	if err != nil {
		t.Fatal(err)
	}

	text := string(table[headerBytes:]) // the parts: the names are among them

	for _, name := range []string{"at", "render", "main"} {
		found := false
		for _, a := range layout.Anchors {
			found = found || a == name
		}

		if !found {
			t.Errorf("no anchor of %s among %v", name, layout.Anchors)
		}
	}

	for _, want := range []string{"grid.snello\x00", "\x00at\x00", "\x00render\x00"} {
		if !strings.Contains(text, want) {
			t.Errorf("the table lacks %q:\n%q", want, text)
		}
	}

	var h header
	if err := binary.Read(bytes.NewReader(table), binary.LittleEndian, &h); err != nil {
		t.Fatal(err)
	}

	lines := map[uint32]bool{}
	for i := int64(0); i < h.NFrames; i++ {
		lines[binary.LittleEndian.Uint32(table[headerBytes+uint64(h.Frames)+uint64(i)*frameBytes+2*offsetBytes:])] = true
	}

	for _, line := range []uint32{10, 20} {
		if !lines[line] {
			t.Errorf("no frame at line %d among %v", line, lines)
		}
	}

	if strings.Contains(text, "\x00main\x00") {
		t.Errorf("the generated main has a frame:\n%q", text)
	}

	object, err := Object(table, platform.Host())
	if err != nil {
		t.Fatal(err)
	}

	tableObject := filepath.Join(dir, "table.o")
	if err := os.WriteFile(tableObject, object, 0o644); err != nil {
		t.Fatal(err)
	}

	bin := filepath.Join(dir, "program")
	if out, err := exec.Command(cc, "-o", bin, obj, tableObject).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	data, err := Patch(bin, layout)
	if err != nil {
		t.Fatal(err)
	}

	addresses, place, err := symbols(bin)
	if err != nil {
		t.Fatal(err)
	}

	header, ok := place(tableSymbol)
	parts, found := place(partsSymbol)
	if !ok || !found {
		t.Fatal("no table in the binary")
	}

	at := parts + binary.LittleEndian.Uint64(data[header+anchorsField:])

	held := map[uint64]bool{}
	last := uint64(0)
	for i := range layout.Anchors {
		got := binary.LittleEndian.Uint64(data[at+uint64(i)*anchorBytes:])
		if got < last {
			t.Errorf("anchor %d holds %#x, below the one before it, %#x", i, got, last)
		}

		held[got], last = true, got
	}

	for _, name := range layout.Anchors {
		if !held[addresses[name]] {
			t.Errorf("no anchor holds the address of %s, %#x", name, addresses[name])
		}
	}

	if got := binary.LittleEndian.Uint64(data[header:]); got != addresses[tableSymbol] {
		t.Errorf("the reference holds %#x, the table's address is %#x", got, addresses[tableSymbol])
	}
}

// TestTableOfLinked reads the table of an object against the binary a
// link made of it, which left out a function nothing calls: the
// function has no anchor and the table no frame or name of it, as it
// has read from the object alone.
func TestTableOfLinked(t *testing.T) {
	cc, dir := compilerAndHeaders(t)
	obj := compileC(t, cc, dir, "dropped", dropped, "-ffunction-sections")
	strip := "-Wl,--gc-sections"
	if platform.Host().OS == platform.Darwin {
		strip = "-Wl,-dead_strip"
	}

	bin := filepath.Join(dir, "dropped")
	if out, err := exec.Command(cc, "-o", bin, obj, strip).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	for _, linked := range []string{"", bin} {
		table, layout, err := Table(linked, obj)
		if err != nil {
			t.Fatal(err)
		}

		names := functionNames(t, table)
		_, named := names["unreached"]
		if kept := slices.Contains(layout.Anchors, "unreached"); kept != (linked == "") || named != (linked == "") {
			t.Errorf("linked %q: unreached has an anchor %v and a name %v, want both only without the binary", linked, kept, named)
		}

		if _, ok := names["reached"]; !ok || !slices.Contains(layout.Anchors, "reached") {
			t.Errorf("linked %q: reached has no anchor or name: %v", linked, names)
		}
	}
}

// TestFunctionWithoutLines holds a function the debugging information
// says nothing of to no frame, beside two functions of the program, in
// one text section, where the line rows of the function before it reach
// over its code, and in a section of each function's own, every one at
// address zero in the object, as LLVM's linker leaves the link-time
// optimizer's object: its anchor has no rows, so that a walk passing
// through a frame of it shows nothing for it, while the functions on
// either side keep theirs.
func TestFunctionWithoutLines(t *testing.T) {
	cc, dir := compilerAndHeaders(t)
	var elf []string // an ELF object, which a Mac's clang writes for Linux
	if platform.Host().OS == platform.Darwin {
		elf = []string{"--target=" + platform.Target{OS: platform.Linux, Arch: platform.Host().Arch}.Triple()}
	}

	for _, sections := range []string{"-fno-function-sections", "-ffunction-sections"} {
		obj := compileC(t, cc, dir, "between", between, append([]string{"-O0", "-g", sections}, elf...)...)
		checkWithoutLines(t, sections, obj)
	}
}

// checkWithoutLines checks the table of obj, the between program
// compiled with the flag named: helper has no rows, first and last some.
func checkWithoutLines(t *testing.T, flag, obj string) {
	t.Helper()
	table, layout, err := Table("", obj)
	if err != nil {
		t.Fatal(err)
	}

	var h header
	if err := binary.Read(bytes.NewReader(table), binary.LittleEndian, &h); err != nil {
		t.Fatal(err)
	}

	rows := map[string]uint32{}
	for i, name := range layout.Anchors {
		record := table[headerBytes+uint64(h.Anchors)+uint64(i)*anchorBytes:]
		rows[name] = binary.LittleEndian.Uint32(record[anchorsField+2*offsetBytes:])
	}

	if rows["helper"] != 0 {
		t.Errorf("%s: helper, with no debugging information, has %d rows: another function's reached over it", flag, rows["helper"])
	}

	if rows["first"] == 0 || rows["last"] == 0 {
		t.Errorf("%s: first and last have %d and %d rows, want some each", flag, rows["first"], rows["last"])
	}
}

// TestProgramNames reads the names of a module written as the
// compiler writes one: the table pairs each function's symbol with the
// name the program gives it, a function written into another and one
// written into none alike, on Mach-O and on ELF.
func TestProgramNames(t *testing.T) {
	_, dir := compilerAndHeaders(t)
	clang := toolchain.Clang()
	if _, err := exec.LookPath(clang); err != nil {
		t.Skip("no clang")
	}

	module := filepath.Join(dir, "named.ll")
	if err := os.WriteFile(module, []byte(named), 0o644); err != nil {
		t.Fatal(err)
	}

	want := map[string]string{"sn_main": "main", "sn_lone": "lone", "sn_strings_Index": "strings.Index"}
	for _, system := range []string{platform.Darwin, platform.Linux} {
		target := platform.Target{OS: system, Arch: platform.Host().Arch}
		obj := filepath.Join(dir, "named-"+system+".o")
		if out, err := exec.Command(clang, "--target="+target.Triple(), "-O2", "-Wno-override-module", "-c", "-o", obj, module).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}

		table, _, err := Table("", obj)
		if err != nil {
			t.Fatal(err)
		}

		if got := functionNames(t, table); !maps.Equal(got, want) {
			t.Errorf("%s: the table names %v, want %v", system, got, want)
		}
	}
}

// functionNames reads the functions of a table: each symbol's name.
func functionNames(t *testing.T, table []byte) map[string]string {
	t.Helper()
	var h header
	if err := binary.Read(bytes.NewReader(table), binary.LittleEndian, &h); err != nil {
		t.Fatal(err)
	}

	parts := table[headerBytes:]
	text := func(at []byte) string {
		s := parts[h.Strings+int64(binary.LittleEndian.Uint32(at)):]
		return string(s[:bytes.IndexByte(s, 0)])
	}

	names := map[string]string{}
	for i := range h.NFunctions {
		entry := parts[h.Functions+i*2*offsetBytes:]
		names[text(entry)] = text(entry[offsetBytes:])
	}

	return names
}

// compilerAndHeaders returns the C compiler, CC or cc, and a directory
// holding the runtime's headers, or skips the test without a compiler,
// and on Windows, whose objects are COFF and whose table is read from
// a first link's image by ImageTable, which TestImageTable covers.
func compilerAndHeaders(t *testing.T) (string, string) {
	t.Helper()
	if goruntime.GOOS == platform.Windows {
		t.Skip("the test reads Mach-O and ELF objects, and Windows reads its table from an image")
	}

	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}

	if _, err := exec.LookPath(cc); err != nil {
		t.Skip("no C compiler")
	}

	dir := t.TempDir()
	for name, data := range runtime.Files() {
		if strings.HasSuffix(name, ".h") {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	return cc, dir
}

// compileC compiles the C src, as name.c in dir, to an object with cc,
// optimized a little and with line tables unless flags say otherwise,
// and returns the object's path.
func compileC(t *testing.T, cc, dir, name, src string, flags ...string) string {
	t.Helper()
	file := filepath.Join(dir, name+".c")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	obj := filepath.Join(dir, name+".o")
	args := append(append([]string{"-std=c11", "-O1", "-g1", "-fno-omit-frame-pointer", "-I", dir}, flags...), "-c", "-o", obj, file)
	if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	return obj
}

// TestReserveAndFill reserves a table of zeros whose parts are the room
// asked for, reads that room back from it, and fills a binary's reserved
// table only when the table fits: one larger than the room is refused
// with nothing read, and a file that is no binary is an error.
func TestReserveAndFill(t *testing.T) {
	for _, parts := range []int{0, 1, 4096} {
		room := Reserve(parts)
		if got := Parts(room); got != parts || len(room) != int(headerBytes)+parts || slices.ContainsFunc(room, func(b byte) bool { return b != 0 }) {
			t.Errorf("Reserve(%d) is %d bytes with %d of parts, want zeros with %d of parts", parts, len(room), got, parts)
		}
	}

	if got := Parts(nil); got != 0 {
		t.Errorf("Parts of no table is %d, want 0", got)
	}

	notBinary := filepath.Join(t.TempDir(), "plain")
	if err := os.WriteFile(notBinary, []byte("no binary"), 0o644); err != nil {
		t.Fatal(err)
	}

	if data, fits, err := Fill(notBinary, Reserve(8), nil, len(Reserve(4))); data != nil || fits || err != nil {
		t.Errorf("a table past its room fills %d bytes, %v, %v; want nothing, not fitting, no error", len(data), fits, err)
	}

	if _, fits, err := Fill(notBinary, Reserve(4), nil, len(Reserve(4))); fits || err == nil {
		t.Errorf("filling a file that is no binary fits: %v, %v; want an error", fits, err)
	}
}
