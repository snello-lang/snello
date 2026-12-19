// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/toolchain"
	"github.com/snello-lang/snello/runtime"
)

// analyzerReport matches a report of clang's static analyzer in its
// text output: the place, the message and the checker.
var analyzerReport = regexp.MustCompile(`^(.+?:\d+):\d+: warning: (.*) \[(.+)\]$`)

// TestRuntimeAnalyzer runs clang's static analyzer over each file of
// the runtime, with the options a debug and a release build compile it
// with for this platform, and fails on any report. A fact of the code
// the analyzer cannot see is stated where it holds, with SN_ASSUME.
func TestRuntimeAnalyzer(t *testing.T) {
	cc := toolchain.Clang()
	if _, err := exec.LookPath(cc); err != nil {
		t.Skip("no clang, whose analyzer this is")
	}

	dir := t.TempDir()
	if err := writeRuntime(dir); err != nil {
		t.Fatal(err)
	}

	for _, debug := range []bool{false, true} {
		args := append(BuildFlags(cc, platform.Host(), debug), "--analyze", "-Xanalyzer", "-analyzer-output=text", "-Xanalyzer", "-analyzer-config", "-Xanalyzer", "report-in-main-source-file=true", "-Wno-unused-command-line-argument") // a report through a header's function at the line of the file that calls it; and the analyzer compiles nothing, so the -c of Objects goes unused
		_, out, err := Objects(cc, args, runtime.Paths(dir))
		if err != nil {
			t.Fatalf("debug=%v: the analyzer: %v\n%s", debug, err, out)
		}

		for _, line := range strings.Split(string(out), "\n") {
			if m := analyzerReport.FindStringSubmatch(line); m != nil {
				t.Errorf("debug=%v: %s: %s [%s]", debug, filepath.Base(m[1]), m[2], m[3])
			}
		}
	}
}

// TestNativeObjects picks, for the final link of a release build, the
// objects the optimizing link's own object does not hold: the runtime's
// file that is compiled to native code whatever the build, and the C
// side of each binding, by the directory its sources were written to;
// and BoundObjects compiles that C side with the optimizing flag left
// out, so that none of it is written into a function of the program.
func TestNativeObjects(t *testing.T) {
	dir := t.TempDir()
	bindings := []lower.Binding{{Prefix: "snm_tally"}, {Prefix: "snm_mathx"}}
	objs := []string{
		filepath.Join(dir, "main.o"),
		filepath.Join(dir, "sched.o"),
		filepath.Join(dir, "tracetable.o"),
		filepath.Join(dir, "snm_tally", "tally.o"),
		filepath.Join(dir, "snm_mathx", "cbrt.o"),
		filepath.Join(dir, "other", "tally.o"),
	}

	want := []string{objs[2], objs[3], objs[4]}
	if got := nativeObjects(dir, objs, bindings); !slices.Equal(got, want) {
		t.Errorf("the native objects are %v, want %v", got, want)
	}

	if got := nativeObjects(dir, objs[:2], nil); len(got) != 0 {
		t.Errorf("a program that binds nothing has native objects %v beside the runtime's, which is not among them", got)
	}

	if _, err := exec.LookPath(Compiler()); err != nil {
		t.Skip("no C compiler")
	}

	src := filepath.Join(dir, "bound.c")
	if err := os.WriteFile(src, []byte("int snm_bound_one(void) { return 1; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	built, out, err := BoundObjects(Compiler(), []string{"-O2", toolchain.ThinLTO}, []string{src})
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	data, err := os.ReadFile(built[0])
	if err != nil {
		t.Fatal(err)
	}

	if bytes.HasPrefix(data, []byte("BC")) || bytes.HasPrefix(data, []byte{0xde, 0xc0, 0x17, 0x0b}) {
		t.Errorf("the C side of a binding was compiled to the optimizer's own form, which a link writes into its callers")
	}
}

// TestBoundDebugFlags holds a debug build's C of a package that binds
// C to no optimization and the full debugging information, after the
// build's own options, so that they win, with a frame pointer in every
// function; and the runtime's to neither, so that a step goes over a
// call of it.
func TestBoundDebugFlags(t *testing.T) {
	debug := BoundDebugFlags("cc", platform.Host())
	if !slices.Equal(debug[len(debug)-len(debugInfo):], debugInfo) {
		t.Errorf("a debug build's bound C is compiled with %v, want %v last", debug, debugInfo)
	}

	if slices.Contains(debug, leafFramePointer) || !slices.Contains(BuildFlags("cc", platform.Host(), false), leafFramePointer) {
		t.Errorf("a debug build's bound C frees a leaf's frame pointer, or a release build keeps it: %v", debug)
	}

	for _, debugging := range []bool{false, true} {
		if rt := BuildFlags("cc", platform.Host(), debugging); slices.Contains(rt, lineTables) || slices.ContainsFunc(rt, func(f string) bool { return slices.Contains(debugInfo, f) }) {
			t.Errorf("the runtime is compiled with %v", rt)
		}
	}

	windows := platform.Target{OS: platform.Windows, Arch: platform.AMD64}
	flags := BoundDebugFlags("clang", windows)
	if !slices.Contains(flags, dwarfFormat) || !slices.Contains(flags, codeView) || !slices.Equal(flags[len(flags)-len(debugInfo):], debugInfo) {
		t.Errorf("a Windows debug build's bound C is compiled with %v, want DWARF, %s, %s, and %v last", flags, dwarfFormat, codeView, debugInfo)
	}

	for _, debugging := range []bool{false, true} {
		if rt := BuildFlags("clang", windows, debugging); slices.Contains(rt, pthreadFlag) || !slices.Contains(rt, noSecureWarnings) {
			t.Errorf("the Windows runtime is compiled with %v, want no %s and %s", rt, pthreadFlag, noSecureWarnings)
		}
	}

	if got := linkLineTables(windows); got != nil {
		t.Errorf("a Windows link writes line tables, %v, which has LLVM's COFF linker write a PDB", got)
	}

	if got := linkLineTables(platform.Host()); platform.Host().OS != platform.Windows && !slices.Equal(got, []string{lineTables}) {
		t.Errorf("the host's link writes %v, want %s", got, lineTables)
	}
}

// TestBundleWindows holds Bundle to copying a Windows debug build's PDB
// from the build's directory beside the binary it was copied to, under
// the name the binary gives it, the build's binary's, and to an error
// where the build wrote none.
func TestBundleWindows(t *testing.T) {
	build, dir := t.TempDir(), t.TempDir()
	bin, out := filepath.Join(build, "prog.exe"), filepath.Join(dir, "renamed.exe")
	windowsTarget := platform.Target{OS: platform.Windows, Arch: platform.AMD64}
	if _, err := Bundle(bin, out, windowsTarget); err == nil {
		t.Error("Bundle found a PDB the build did not write")
	}

	if err := os.WriteFile(filepath.Join(build, "prog"+pdbSuffix), []byte("pdb"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Bundle(bin, out, windowsTarget); err != nil {
		t.Fatal(err)
	}

	if got, err := os.ReadFile(filepath.Join(dir, "prog"+pdbSuffix)); err != nil || string(got) != "pdb" {
		t.Errorf("the PDB beside the binary: %q, %v", got, err)
	}
}

// TestBundle holds Bundle to the platform's place for the debugging
// information: on macOS a bundle beside the binary, gathered from the
// objects it was linked from and made anew over one an earlier build
// left; for Linux nothing, since the information is in the binary.
func TestBundle(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "prog")
	linux := platform.Target{OS: platform.Linux, Arch: platform.AMD64}
	if output, err := Bundle(out, out, linux); err != nil || output != nil {
		t.Errorf("Bundle for Linux: %v, %s", err, output)
	}

	if _, err := os.Stat(out + bundleSuffix); !os.IsNotExist(err) {
		t.Error("Bundle made a bundle for Linux")
	}

	if goruntime.GOOS != platform.Darwin {
		return
	}

	if _, err := exec.LookPath(dsymutil); err != nil {
		t.Skip("no dsymutil")
	}

	src := filepath.Join(dir, "prog.c")
	if err := os.WriteFile(src, []byte("int answer(void) { return 42; }\nint main(void) { return answer() - 42; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	obj := filepath.Join(dir, "prog.o")
	for _, args := range [][]string{{"-g", "-c", "-o", obj, src}, {"-o", out, obj}} { // compiled and linked apart, as a build is: the information stays in the object
		if output, err := exec.Command(Compiler(), args...).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, output)
		}
	}

	stale := filepath.Join(out+bundleSuffix, "stale")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}

	if output, err := Bundle(out, out, platform.Host()); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}

	if _, err := os.Stat(filepath.Join(out+bundleSuffix, "Contents", "Resources", "DWARF", "prog")); err != nil {
		t.Errorf("the bundle holds no debugging information: %v", err)
	}

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("the bundle an earlier build left was not replaced")
	}
}

// TestLinkFileNames holds the files a link writes into the build's
// directory apart from the runtime's objects, which share it when the
// cache is off: a table written over trace.c's object linked the
// program without the runtime's trace.
func TestLinkFileNames(t *testing.T) {
	for name := range runtime.Files() {
		object := strings.TrimSuffix(name, filepath.Ext(name)) + ".o"
		for _, written := range []string{keptObject, firstLink, firstLink + ltoObject, tableObject} {
			if object == written {
				t.Errorf("the link writes %s, the object of the runtime's %s", written, name)
			}
		}
	}
}

// TestEntryGone checks what a link takes for an object of the cache
// that is gone: a path under the cache's root that is not there, and
// neither one that is there nor a build's own object outside the root.
func TestEntryGone(t *testing.T) {
	root := t.TempDir()
	t.Setenv(CacheEnv, root)
	now := time.Now()
	fillCache(t, root, now, []testEntry{{"runtime/entry/", time.Minute, 10}})
	there := filepath.Join(root, "runtime", "entry", "object.o")
	own := filepath.Join(t.TempDir(), "program.ll.o")
	if entryGone([]string{there, own}) {
		t.Error("an entry that is there, and a build's own object, were taken for an entry gone")
	}

	if err := os.Remove(there); err != nil {
		t.Fatal(err)
	}

	if !entryGone([]string{own, there}) {
		t.Error("an object of the cache that is gone was not seen")
	}

	t.Setenv(CacheEnv, CacheOff)
	if entryGone([]string{there}) {
		t.Error("with the cache off, an object was taken for an entry of it")
	}
}

// TestTableRecordRenewed checks that a link that reads the size kept of
// a program's table renews the record's time, so that the cache's
// trimmer keeps it.
func TestTableRecordRenewed(t *testing.T) {
	t.Setenv(CacheEnv, t.TempDir())
	bin := filepath.Join(t.TempDir(), "program")
	keepTable(bin, platform.Host(), false, 4096)
	path, ok := tablePath(bin, platform.Host(), false)
	if !ok {
		t.Fatal("no record of the table with the cache on")
	}

	aged(t, path)
	if parts, ok := lastTable(bin, platform.Host(), false); !ok || parts != 4096 {
		t.Fatalf("the table kept is %d, %v; want 4096", parts, ok)
	}

	if !renewed(path) {
		t.Error("a link that read the table's record left its time as it was")
	}
}
