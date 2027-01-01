// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/internal/backendtest"
	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/native"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
	"github.com/snello-lang/snello/compiler/version"
	"github.com/snello-lang/snello/internal/testproc"
)

// A standard package's cache entry names its test files: compiled with
// them, as its own tests compile it, the package keeps an entry apart
// from the one it has compiled without them, so that a test build
// never links an object that lacks the tests it calls; and a package
// keys alike whether a program filled it with its files or not.
func TestPackagesKeyNamesFiles(t *testing.T) {
	t.Setenv("SNELLO_CACHE", t.TempDir())
	files := token.NewFileSet()
	source := files.AddFile("hash/maphash/maphash.snello", 1)
	tests := files.AddFile("hash/maphash/maphash_test.snello", 1)
	plain := Program{Libraries: []lower.Library{{Path: "hash/maphash", File: source, Std: true}}}
	tested := Program{Libraries: []lower.Library{{Path: "hash/maphash", File: source, Std: true}, {Path: "hash/maphash", File: tests, Std: true}}}

	plainRoot, keyed := packagesRoot(nil, 1, plain)
	if !keyed {
		t.Skip("no cache here")
	}

	testedRoot, _ := packagesRoot(nil, 1, tested)
	if plainRoot("hash/maphash") == testedRoot("hash/maphash") {
		t.Errorf("the package with its tests and without them share the entry %s", plainRoot("hash/maphash"))
	}

	if plainRoot("hash/maphash") != plainRoot("hash/maphash") {
		t.Errorf("one package's entry differs between two asks")
	}

	unfilled := Program{Libraries: []lower.Library{{Path: "hash/maphash", Std: true}}} // registered, and filled by no program
	unfilledRoot, _ := packagesRoot(nil, 1, unfilled)
	if unfilledRoot("hash/maphash") != plainRoot("hash/maphash") {
		t.Errorf("the package keys %s unfilled and %s filled", unfilledRoot("hash/maphash"), plainRoot("hash/maphash"))
	}
}

// TestRuntimeCache checks the cache through this backend: two release
// builds compile the runtime once, with clang, and two debug builds
// compile it once more, with the C compiler, into an entry of its own.
func TestRuntimeCache(t *testing.T) {
	clang, clangLog := backendtest.CountingCompiler(t, "clang")
	cc, ccLog := backendtest.CountingCompiler(t, "cc")
	t.Setenv("CLANG", clang)
	t.Setenv("CC", cc)
	cache := t.TempDir()
	t.Setenv("SNELLO_CACHE", cache)
	const src = "package main\nimport \"fmt\"\nfunc main() { fmt.Println(\"cached\") }\n"
	module, err := emit(t, "cached", src, Config{})
	if err != nil {
		t.Fatal(err)
	}

	for i := range 2 {
		bin, out, err := Build(t.TempDir(), "cached", module, platform.Host(), false)
		if err != nil {
			t.Fatalf("release build %d: %v\n%s", i, err, out)
		}

		if printed, err := testproc.Command(bin).Output(); err != nil || string(printed) != "cached\n" {
			t.Fatalf("release build %d printed %q, %v", i, printed, err)
		}
	}

	if got := backendtest.RuntimeCompiles(t, clangLog); got != 1 {
		t.Errorf("two release builds compiled the runtime %d times with clang, want once", got)
	}

	if got := backendtest.RuntimeCompiles(t, ccLog); got != 0 {
		t.Errorf("a release build compiled the runtime %d times with cc, want never", got)
	}

	for i := range 2 {
		if _, out, err := Build(t.TempDir(), "cached", module, platform.Host(), true); err != nil {
			t.Fatalf("debug build %d: %v\n%s", i, err, out)
		}
	}

	if got := backendtest.RuntimeCompiles(t, ccLog); got != 1 {
		t.Errorf("two debug builds compiled the runtime %d times with cc, want once", got)
	}

	entries, _ := os.ReadDir(filepath.Join(cache, version.Current, "runtime"))
	if len(entries) != 2 {
		t.Errorf("the cache holds %d entries, want 2: one release, one debug", len(entries))
	}
}

// TestTableReserved builds a program that panics three times in a cache
// of its own and reads its trace each time: the first build, with no
// table's size kept, links twice, the second with its table; the second
// build reserves room for the table in its first link and writes the
// table into that binary, with no second link; with a size kept too
// small for the table, a build links again with it; and so does one with
// a size kept far too large, a larger program's of the same name, which
// would leave the binary that much room in zeros, after which the size
// is the program's own again. Every trace names the frames' lines.
func TestTableReserved(t *testing.T) {
	if platform.Host().OS == platform.Windows {
		t.Skip("a Windows build reads its table from a first image and always links again")
	}

	clang, log := backendtest.CountingCompiler(t, "clang")
	t.Setenv("CLANG", clang)
	cache := t.TempDir()
	t.Setenv("SNELLO_CACHE", cache)
	const src = "package main\nfunc inner(xs []int) int { return xs[len(xs)] }\nfunc main() {\n\tprint(inner([]int{1, 2}))\n}\n"
	tableLinks := func() int {
		data, _ := os.ReadFile(log)
		if strings.Contains(string(data), "thinlto-index-only") {
			t.Skip("the build runs ThinLTO's compiles itself, and links once whatever it reserves")
		}

		return strings.Count(string(data), "trace.table.o")
	}

	build := func(want int) {
		t.Helper()
		_, stderr, code := run(t, "reserved", src, false)
		if code != 2 || !strings.Contains(stderr, "inner at reserved.snello:2") || !strings.Contains(stderr, "main at reserved.snello:4") {
			t.Fatalf("exit %d, stderr %q, want a panic whose trace names both frames", code, stderr)
		}

		if got := tableLinks(); got != want {
			t.Fatalf("%d links with the table so far, want %d", got, want)
		}
	}

	build(1)
	build(1)
	kept, err := filepath.Glob(filepath.Join(cache, version.Current, native.KindTable, "*"))
	if err != nil || len(kept) != 1 {
		t.Fatalf("the cache keeps %v for the table, want one size: %v", kept, err)
	}

	if err := os.WriteFile(kept[0], []byte("0"), 0o644); err != nil {
		t.Fatal(err)
	}

	build(2)
	if err := os.WriteFile(kept[0], []byte("1000000"), 0o644); err != nil {
		t.Fatal(err)
	}

	build(3)
	build(3)
}

// TestModuleTriple reads the triple a module names, and nothing from a
// module that names none or whose line is cut before its closing quote.
func TestModuleTriple(t *testing.T) {
	for module, want := range map[string]string{
		"; a module\ntarget triple = \"arm64-apple-macosx14.0.0\"\ndefine void @f() {\n}\n": "arm64-apple-macosx14.0.0",
		"target datalayout = \"e\"\ntarget triple = \"x86_64-pc-linux-gnu\"\n":              "x86_64-pc-linux-gnu",
		"define void @f() {\n}\n":                  "",
		"target triple = \"x86_64-pc-windows-msvc": "",
	} {
		if got := moduleTriple([]byte(module)); got != want {
			t.Errorf("moduleTriple(%q) = %q, want %q", module, got, want)
		}
	}
}

// TestRequireCompilers holds a build to the compilers it runs: clang
// for every build, missing it is the build's error; the C compiler for
// a debug build alone, so a release build does without one.
func TestRequireCompilers(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "none")
	if err := requireCompilers(false); err != nil {
		t.Fatalf("with this machine's compilers: %v", err)
	}

	t.Setenv("CC", missing)
	if err := requireCompilers(false); err != nil {
		t.Errorf("a release build without the C compiler: %v, want none", err)
	}

	if err := requireCompilers(true); err == nil {
		t.Error("a debug build without the C compiler gave no error")
	}

	t.Setenv("CLANG", missing)
	if err := requireCompilers(false); err == nil {
		t.Error("a build without clang gave no error")
	}
}

// The standard streams as a program's caller sees them: in order, with
// nothing held back, open even when the caller closed one, and failing
// at the write that fails. Each test builds a program and runs it the
// way a shell would, which a program of backendtest cannot.

// release builds src as a release program and returns its binary.
func release(t *testing.T, name, src string) string {
	t.Helper()
	module, err := emit(t, name, src, Config{})
	if err != nil {
		t.Fatal(err)
	}

	bin, out, err := Build(t.TempDir(), name, module, platform.Host(), false)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	return bin
}

// TestStreamOrder sends both streams down one pipe: what fmt prints,
// what is written to os.Stdout() and os.Stderr(), and print's output come
// out in the order the program made them.
func TestStreamOrder(t *testing.T) {
	bin := release(t, "order", `package main
import (
	"fmt"
	"os"
)
func main() {
	fmt.Println("1-out")
	os.Stderr().WriteString("2-err\n").Expect("stderr")
	fmt.Printf("%d-out\n", 3)
	print("4-err\n")
	os.Stdout().WriteString("5-out\n").Expect("stdout")
}
`)
	var both bytes.Buffer
	cmd := testproc.Command(bin)
	cmd.Stdout, cmd.Stderr = &both, &both
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}

	if got, want := both.String(), "1-out\n2-err\n3-out\n4-err\n5-out\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestPrompt reads a prompt that ends without a newline from a pipe
// before answering it: the output reaches the pipe when it is printed,
// not when a buffer fills or the program ends.
func TestPrompt(t *testing.T) {
	bin := release(t, "prompt", `package main
import (
	"bufio"
	"fmt"
	"os"
)
func main() {
	fmt.Printf("Name: ")
	stdin := os.Stdin()
	r := bufio.NewReader(mut stdin)
	line := r.ReadString('\n').Expect("read") ?? "".Clone()
	fmt.Printf("got %d\n", line.Len())
}
`)
	cmd := testproc.Command(bin)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}

	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	defer cmd.Process.Kill()
	prompt := make(chan string, 1)
	go func() {
		buf := make([]byte, 6)
		n, _ := stdout.Read(buf)
		prompt <- string(buf[:n])
	}()

	select {
	case got := <-prompt:
		if got != "Name: " {
			t.Fatalf("prompt %q, want %q", got, "Name: ")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the prompt did not reach the pipe before the answer")
	}

	stdin.Write([]byte("bob\n"))
	stdin.Close()
	rest := make([]byte, 16)
	n, _ := stdout.Read(rest)
	if got := string(rest[:n]); got != "got 4\n" {
		t.Errorf("after the answer %q, want %q", got, "got 4\n")
	}

	cmd.Wait()
}

// TestClosedStdin starts a program with its standard input closed. The
// runtime opens /dev/null on it first, so the file the program opens
// does not take descriptor 0 and stdin reads nothing, where it would
// otherwise read the file, and the file's drop closes it.
func TestClosedStdin(t *testing.T) {
	if runtime.GOOS == platform.Windows {
		t.Skip("Windows has no shell that starts a program with its standard input closed")
	}

	bin := release(t, "closed", `package main
import (
	"fmt"
	"os"
)
func main() {
	{
		f := os.Open(ref os.Args[1]).Expect("open")
		_ = f
	}

	buf := make([]byte, 64)
	fmt.Println("stdin", os.Stdin().Read(mut buf).Expect("read"))
}
`)
	file := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(file, []byte("secret contents\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := testproc.Command("sh", "-c", `exec "$0" "$1" <&-`, bin, file).CombinedOutput()
	if err != nil || string(out) != "stdin 0\n" {
		t.Errorf("%v: %q, want %q", err, out, "stdin 0\n")
	}
}

// TestWriteLimit writes blocks of 1000 bytes to standard output under a
// limit on the size of the file it goes to, until a write fails: the
// file holds every block reported written, and of the one that failed
// at most a part, where a buffer would have reported blocks written
// that never reached the file. The shells count the limit in different
// units, so the test asks only that a write fail and that the reports
// agree with the file.
func TestWriteLimit(t *testing.T) {
	if runtime.GOOS == platform.Windows {
		t.Skip("Windows has no limit on the size of a file a process writes")
	}

	bin := release(t, "limit", `package main
import (
	"fmt"
	"os"
)
func main() {
	block := make([]byte, 1000)
	written := 0
	for i := 0; i < 256; i++ {
		if os.Stdout().Write(ref block).IsErr() {
			fmt.Fprintln(mut os.Stderr(), written, "failed")
			return
		}

		written++
	}

	fmt.Fprintln(mut os.Stderr(), written, "never failed")
}
`)
	file := filepath.Join(t.TempDir(), "out")
	cmd := testproc.Command("sh", "-c", `trap '' XFSZ; ulimit -f 32; exec "$0" > "$1"`, bin, file)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}

	var blocks int
	var how string
	fmt.Sscan(stderr.String(), &blocks, &how)
	if size := info.Size(); how != "failed" || size < int64(blocks)*1000 || size >= int64(blocks+1)*1000 {
		t.Errorf("reported %q with %d bytes in the file, want a failure after the blocks the file holds", stderr.String(), info.Size())
	}
}

// TestRemoveAllNamesEntry removes a tree holding a file in a directory
// that may not be changed: the error names that file and the call that
// failed, not the path asked for, so that the caller sees which entry
// stopped the removal.
func TestRemoveAllNamesEntry(t *testing.T) {
	if runtime.GOOS == platform.Windows {
		t.Skip("Windows does not lock a directory's entries through its permission bits")
	}

	if os.Geteuid() == 0 {
		t.Skip("the system lets root remove what the test locks")
	}

	bin := release(t, "removeall", `package main
import (
	"fmt"
	"os"
)
func main() {
	fmt.Println(os.RemoveAll(ref os.Args[1]))
}
`)
	dir := filepath.Join(t.TempDir(), "tree")
	locked := filepath.Join(dir, "locked")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(locked, "f"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}

	defer os.Chmod(locked, 0o755) // so that the test's own cleanup can remove it

	out, err := testproc.Command(bin, dir).CombinedOutput()
	want := `Err("unlinkat ` + filepath.Join(locked, "f") + `: permission denied")`
	if err != nil || strings.TrimSpace(string(out)) != want {
		t.Errorf("%v: %s, want %s", err, out, want)
	}
}

// TestPackageSetLinked gives a link the objects of the packages it
// links, in their order, and refuses a package it has no object of,
// named by another's object and not loaded, where an empty path would
// reach the linker.
func TestPackageSetLinked(t *testing.T) {
	set := &packageSet{objects: map[string]string{"fmt": "fmt.o", "io": "io.o", "unicode/utf8": "utf8.o"}, links: []string{"fmt", "unicode/utf8"}}
	got, err := set.linked()
	if err != nil || len(got) != 2 || got[0] != "fmt.o" || got[1] != "utf8.o" {
		t.Errorf("linked() = %q, %v, want fmt.o and utf8.o", got, err)
	}

	set.links = append(set.links, "strconv")
	if got, err := set.linked(); err == nil {
		t.Errorf("linked() with no object of strconv = %q, want an error", got)
	}
}

// TestPackageEntryRepaired reads an entry that lost a file as missing,
// sets it aside, and puts the package's entry made again in its place,
// whichever file it lost, so that no build links an object that is not
// there and none keeps compiling a package whose entry stays broken.
func TestPackageEntryRepaired(t *testing.T) {
	src := filepath.Join(t.TempDir(), "p.ll")
	if err := os.WriteFile(src, []byte("define i32 @p_answer() {\n  ret i32 42\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, lost := range []string{packageObject, packageExports, packageRefs} {
		cache := t.TempDir()
		entry := filepath.Join(cache, "entry")
		if err := os.Mkdir(entry, 0o755); err != nil {
			t.Fatal(err)
		}

		for _, name := range []string{packageObject, packageExports, packageRefs} {
			if name != lost {
				if err := os.WriteFile(filepath.Join(entry, name), []byte("p_answer\tdeclare i32 @p_answer()\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}

		set := &packageSet{objects: map[string]string{}, named: NamedOf(nil)}
		if set.cached(entry, "p") {
			t.Fatalf("an entry without %s was read", lost)
		}

		p := pendingPackage{path: "p", src: src, obj: src + ".o", entry: entry, exports: []byte("p_answer\tdeclare i32 @p_answer()\n"), refs: nil}
		obj, out, err := p.compile(Flags)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}

		if obj != filepath.Join(entry, packageObject) || !entryWhole(entry) {
			t.Errorf("without %s: the package's object is %s, and the entry whole: %v", lost, obj, entryWhole(entry))
		}

		if !set.cached(entry, "p") {
			t.Errorf("without %s: the entry made again is not read", lost)
		}

		then := time.Now().Add(-2 * time.Hour)
		if err := os.Chtimes(entry, then, then); err != nil {
			t.Fatal(err)
		}

		if !set.cached(entry, "p") {
			t.Fatalf("without %s: the entry two hours old is not read", lost)
		}

		if fi, err := os.Stat(entry); err != nil || time.Since(fi.ModTime()) > time.Hour {
			t.Errorf("a build that read the package's entry left its time as it was: %v", err)
		}
	}
}

// TestPackageCompileCacheGone removes the cache beside a package's
// compile, as the look of the compiler that replaced this one does: the
// package is compiled into the build's own directory.
func TestPackageCompileCacheGone(t *testing.T) {
	if platform.Host().OS == platform.Windows {
		t.Skip("the compiler is a shell script")
	}

	root, dir := filepath.Join(t.TempDir(), "cache"), t.TempDir()
	clang := filepath.Join(dir, "clang")
	script := "#!/bin/sh\nrm -rf '" + root + "'\nwhile [ \"$1\" != -o ]; do shift; done\necho made > \"$2\"\n"
	if err := os.WriteFile(clang, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CLANG", clang)
	p := pendingPackage{path: "fmt", src: filepath.Join(dir, "fmt.ll"), obj: filepath.Join(dir, "fmt.o"), entry: filepath.Join(root, "packages", "0123")}
	got, output, err := p.compile(nil)
	if err != nil || got != p.obj {
		t.Fatalf("compile gave %q, %v, want %q\n%s", got, err, p.obj, output)
	}

	if _, err := os.Stat(p.obj); err != nil {
		t.Errorf("the object is not there: %v", err)
	}
}

// TestExportCacheEntry checks the frame of a kept entry of export data:
// what Store keeps Load gives back, and an entry one byte longer or
// shorter than its size says, or empty, is read as missing; Remove takes
// it away.
func TestExportCacheEntry(t *testing.T) {
	c := exportCache{dir: t.TempDir(), target: platform.Host()}
	data := []byte("the export data of a package")
	c.Store("fmt", data)
	if got, ok := c.Load("fmt"); !ok || string(got) != string(data) {
		t.Fatalf("Load gave %q, %v; want what Store kept", got, ok)
	}

	whole, err := os.ReadFile(c.entry("fmt"))
	if err != nil {
		t.Fatal(err)
	}

	for name, damaged := range map[string][]byte{
		"longer":  append(append([]byte(nil), whole...), 0),
		"shorter": whole[:len(whole)-1],
		"empty":   nil,
	} {
		c := exportCache{dir: t.TempDir(), target: platform.Host()}
		if err := os.WriteFile(c.entry("fmt"), damaged, 0o644); err != nil {
			t.Fatal(err)
		}

		if _, ok := c.Load("fmt"); ok {
			t.Errorf("an entry %s than its size says was read", name)
		}
	}

	then := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(c.entry("fmt"), then, then); err != nil {
		t.Fatal(err)
	}

	if _, ok := c.Load("fmt"); !ok {
		t.Fatal("an entry two hours old was not read")
	}

	if fi, err := os.Stat(c.entry("fmt")); err != nil || time.Since(fi.ModTime()) > time.Hour {
		t.Errorf("a build that read the export data left its entry's time as it was: %v", err)
	}

	c.Remove("fmt")
	if _, ok := c.Load("fmt"); ok {
		t.Error("a removed entry was read")
	}
}

// TestBuildColdCache builds, with the cache empty, programs whose
// standard packages' modules call each other's functions, as the first
// build after an install writes every package's module: each package's
// module is written after those of the packages it calls, whatever
// order a program's imports name them in, and whenever a package it
// calls was read: time's printing calls strconv, which the check of
// time loads, and net's program had time's module written first, with
// no declaration of strconv's intDigits.
func TestBuildColdCache(t *testing.T) {
	for _, c := range []struct {
		name string
		src  string
		want string
	}{
		{"imports", "package main\n\nimport (\n\t\"fmt\"\n\t\"strconv\"\n\t\"strings\"\n)\n\nfunc main() {\n\tfmt.Println(strings.ToUpper(\"snello\"), strconv.Itoa(42))\n}\n", "SNELLO 42\n"},
		{"used", "package main\n\nimport (\n\t\"fmt\"\n\t\"net\"\n\t\"time\"\n)\n\nfunc main() {\n\tfmt.Println(net.JoinHostPort(\"::1\", \"80\"), time.Duration(1500) * time.Millisecond)\n}\n", "[::1]:80 1.5s\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("SNELLO_CACHE", t.TempDir())
			info := &types.Info{}
			load := importer.Load{Names: []string{"main.snello"}, Srcs: [][]byte{[]byte(c.src)}, Standalone: true, Exports: StdExports(platform.Host())}
			imp, prog, err := importer.LoadProgramFrom(load, info)
			if err != nil {
				t.Fatal(err)
			}

			program := Program{Files: prog.Files, Syntax: prog.Syntax, Info: info, Libraries: libraries(imp)}
			if stdout, _, code := execute(t, "cold", program, false, nil, 0); stdout != c.want || code != 0 {
				t.Errorf("printed %q and exited %d, want %q and 0", stdout, code, c.want)
			}
		})
	}
}

// TestEntryTrimmedBeforeLink removes from the cache, after a build has
// looked its entries up and before it links, the directories of a kind
// whose objects the link is given, as the cache's trimmer of another
// build would: the runtime's, the standard packages', then all this
// compiler made, as once it is replaced. The build finds the objects gone
// at its link, makes the entries again and links once more, and its
// program runs.
func TestEntryTrimmedBeforeLink(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("SNELLO_CACHE", cache)
	const src = "package main\n\nimport (\n\t\"fmt\"\n\t\"strconv\"\n)\n\nfunc main() {\n\tfmt.Println(\"kept \" + strconv.Itoa(42))\n}\n"
	build := func() (string, []byte, error) {
		info := &types.Info{}
		load := importer.Load{Names: []string{"main.snello"}, Srcs: [][]byte{[]byte(src)}, Standalone: true, Exports: StdExports(platform.Host())}
		imp, prog, err := importer.LoadProgramFrom(load, info)
		if err != nil {
			t.Fatal(err)
		}

		program := Program{Files: prog.Files, Syntax: prog.Syntax, Info: info, Libraries: libraries(imp)}
		return BuildProgram(t.TempDir(), "trimmed", program, platform.Host(), false)
	}

	if _, out, err := build(); err != nil {
		t.Fatalf("the first build: %v\n%s", err, out)
	}

	defer func() { testHookBeforeLink = nil }()
	own, _ := native.BuildDir()
	for _, kind := range []string{filepath.Join(cache, version.Current, native.KindRuntime), filepath.Join(own, native.PackagesDir), filepath.Dir(own)} {
		links, removed := 0, 0
		testHookBeforeLink = func() {
			links++
			if links > 1 {
				return
			}

			entries, _ := os.ReadDir(kind)
			for _, e := range entries {
				if e.IsDir() && os.RemoveAll(filepath.Join(kind, e.Name())) == nil {
					removed++
				}
			}
		}

		bin, out, err := build()
		if err != nil {
			t.Fatalf("with the entries of %s removed before the link: %v\n%s", kind, err, out)
		}

		if removed == 0 || links != 2 {
			t.Errorf("%s: %d entries were removed and the build linked %d times, want some and 2", kind, removed, links)
		}

		if printed, err := testproc.Command(bin).Output(); err != nil || string(printed) != "kept 42\n" {
			t.Errorf("%s: the program printed %q, %v", kind, printed, err)
		}
	}
}

// TestCompileArgsInterleaved gives the module's compile, release and
// debug, the vectorizer's interleaved accesses turned off, which clang
// 19 miscompiles for an index that wraps (native.InterleavedOff).
func TestCompileArgsInterleaved(t *testing.T) {
	for _, debug := range []bool{false, true} {
		args := compileArgs(platform.Host(), debug)
		found := false
		for i := 1; i < len(args); i++ {
			found = found || args[i] == native.InterleavedOff && args[i-1] == "-mllvm"
		}

		if !found {
			t.Errorf("debug=%v: the module's compile is given %q, without -mllvm %s", debug, args, native.InterleavedOff)
		}
	}
}
