// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/snello-lang/snello/compiler/internal/backendtest"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/toolchain"
	"github.com/snello-lang/snello/compiler/version"
)

// layerObject is the object of the runtime's one file that calls the C
// library and the system's libraries, libc.c's.
const layerObject = "libc"

// importsAllowed are the names an object of the runtime other than
// layerObject may import, besides what another of its objects defines:
// the system's thread-local and stack-probe helpers, macOS's probe under
// the name each processor's compiler gives it, the data the C
// library, the compiler and the linker name, Windows' security cookie,
// and the compiler's support routines, none of them the C library's
// functions.
var importsAllowed = regexp.MustCompile(`^(_?tlv_bootstrap|__tls_get_addr|__chkstk|___?chkstk_darwin|_fltused|_tls_index|__security_.*|__guard_.*|environ|__environ|__stdoutp|__stderrp|stdout|stderr|_mh_execute_header|__dso_handle|_GLOBAL_OFFSET_TABLE_|__aarch64_.*|__(ashl|ashr|lshr|u?div|u?mod|mul|neg|u?cmp|fix|fixuns|float|floatun|extend|trunc|popcount|clz|ctz|bswap|powi)[a-z0-9]*)$`)

// TestCacheOff checks that SNELLO_CACHE=off compiles the runtime where
// the program is built, every time.
func TestCacheOff(t *testing.T) {
	cc, log := backendtest.CountingCompiler(t, "cc")
	t.Setenv("SNELLO_CACHE", "off")
	if _, ok := cacheRoot(); ok {
		t.Fatal("SNELLO_CACHE=off left the cache on")
	}

	args := append(append([]string{}, Flags...), Debug...)
	for i := 1; i <= 2; i++ {
		dir := t.TempDir()
		objs, out, err := RuntimeObjects(dir, cc, platform.Host(), args)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}

		if filepath.Dir(objs[0]) != dir {
			t.Errorf("with the cache off, the objects are in %s, want %s", filepath.Dir(objs[0]), dir)
		}

		if got := backendtest.RuntimeCompiles(t, log); got != i {
			t.Errorf("with the cache off, after %d builds the runtime was compiled %d times", i, got)
		}
	}
}

// TestCacheRoot checks where the cache lives: under SNELLO_CACHE when it
// names a directory, else under the user's cache directory.
func TestCacheRoot(t *testing.T) {
	where := filepath.Join(t.TempDir(), "some", "where")
	t.Setenv("SNELLO_CACHE", where)
	if root, ok := cacheRoot(); !ok || root != filepath.Join(where, version.Current, "runtime") {
		t.Errorf("SNELLO_CACHE=%s gave %q, %v", where, root, ok)
	}

	t.Setenv("SNELLO_CACHE", "")
	user, err := os.UserCacheDir()
	if err != nil {
		t.Skip("no user cache directory")
	}

	if root, ok := cacheRoot(); !ok || root != filepath.Join(user, "snello", version.Current, "runtime") {
		t.Errorf("no SNELLO_CACHE gave %q, %v", root, ok)
	}
}

// TestKey checks that the key changes with each thing the objects
// depend on, and with nothing else.
func TestKey(t *testing.T) {
	env := []string{"SDKROOT="}
	base := keyOf([]byte("runtime"), "cc 1", []string{"-O2", "-flto"}, env)
	if keyOf([]byte("runtime"), "cc 1", []string{"-O2", "-flto"}, env) != base {
		t.Error("the same inputs gave two keys")
	}

	for name, key := range map[string]string{
		"a runtime source":    keyOf([]byte("runtime changed"), "cc 1", []string{"-O2", "-flto"}, env),
		"the compiler":        keyOf([]byte("runtime"), "cc 2", []string{"-O2", "-flto"}, env),
		"a flag":              keyOf([]byte("runtime"), "cc 1", []string{"-O1", "-DSN_DEBUG"}, env),
		"the flags' split":    keyOf([]byte("runtime"), "cc 1", []string{"-O2 -flto"}, env),
		"the compiler's SDK":  keyOf([]byte("runtime"), "cc 1", []string{"-O2", "-flto"}, []string{"SDKROOT=/sdk"}),
		"a flag moved to env": keyOf([]byte("runtime"), "cc 1", []string{"-O2"}, []string{"-flto"}),
	} {
		if key == base {
			t.Errorf("a change to %s kept the key", name)
		}
	}
}

// TestCompilerID checks that a compiler is told apart by its path, by a
// rebuild in place, which changes its size or time, and by its version.
func TestCompilerID(t *testing.T) {
	if goruntime.GOOS == platform.Windows {
		t.Skip("the fake compilers are shell scripts, which Windows does not run")
	}

	dir := t.TempDir()
	write := func(name, version string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho '"+version+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}

		return path
	}

	id := func(cc string) string {
		s, err := CompilerID(cc)
		if err != nil {
			t.Fatal(err)
		}

		return s
	}

	a := write("a", "fake 1.0")
	first := id(a)
	if !strings.Contains(first, "fake 1.0") || !strings.HasPrefix(first, a+" ") {
		t.Errorf("the identity %q names neither the path nor the version", first)
	}

	if id(write("b", "fake 1.0")) == first {
		t.Error("two compilers at two paths have one identity")
	}

	write("a", "fake 1.0 rebuilt") // the same path, another size
	if id(a) == first {
		t.Error("a compiler rebuilt in place kept its identity")
	}

	if _, err := CompilerID(filepath.Join(dir, "missing")); err == nil {
		t.Error("a missing compiler has an identity")
	}
}

// TestCompilerIDKept keeps the version of a compiler whose -### names
// itself in the cache and reads it from there in a later build, here the
// same process with its own answers forgotten: the version in the cache,
// changed to a marker, is the one given back, so no compiler ran; a
// compiler rewritten in place is asked again, its stamp no longer the
// kept one's. A launcher, whose -### names another compiler, has its
// version asked each build, which a launcher that picks its compiler by
// an environment variable needs, every file staying the same.
func TestCompilerIDKept(t *testing.T) {
	if goruntime.GOOS == platform.Windows {
		t.Skip("the fake compilers are shell scripts, which Windows does not run")
	}

	root := t.TempDir()
	t.Setenv(CacheEnv, root)
	dir := t.TempDir()
	driver := func(runs, version string) []byte { // a driver whose -### names runs as the compiler it starts
		return []byte("#!/bin/sh\nif [ \"$1\" = '-###' ]; then echo ' \"" + runs + "\" \"-cc1\" \"-triple\"' >&2; exit 0; fi\necho \"" + version + "\"\n")
	}

	forget := func() {
		compilerIDs.Range(func(k, _ any) bool {
			compilerIDs.Delete(k)
			return true
		})
	}

	cc := filepath.Join(dir, "cc")
	if err := os.WriteFile(cc, driver(cc, "fake 2.0"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := CompilerID(cc); err != nil {
		t.Fatal(err)
	}

	kept, err := filepath.Glob(filepath.Join(root, version.Current, compilerDir, "*"))
	if err != nil || len(kept) != 1 {
		t.Fatalf("the cache keeps %v for the compiler, want one file: %v", kept, err)
	}

	if err := os.WriteFile(kept[0], []byte("marker"), 0o644); err != nil {
		t.Fatal(err)
	}

	forget()
	if id, err := CompilerID(cc); err != nil || !strings.HasSuffix(id, "\nmarker") {
		t.Errorf("a later build's identity is %q, %v, want the kept version", id, err)
	}

	if err := os.WriteFile(cc, driver(cc, "fake 2.1, rebuilt"), 0o755); err != nil {
		t.Fatal(err)
	}

	forget()
	if id, err := CompilerID(cc); err != nil || !strings.Contains(id, "fake 2.1, rebuilt") {
		t.Errorf("a compiler rewritten in place has the identity %q, %v, want its new version", id, err)
	}

	launcher := filepath.Join(dir, "launcher")
	if err := os.WriteFile(launcher, driver(filepath.Join(dir, "clang-real"), "fake $FAKE_CLANG"), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, version := range []string{"18", "19"} { // the launcher picks another compiler, no file changing
		t.Setenv("FAKE_CLANG", version)
		forget()
		if id, err := CompilerID(launcher); err != nil || !strings.Contains(id, "fake "+version) {
			t.Errorf("a launcher picking clang %s has the identity %q, %v, want its version asked", version, id, err)
		}
	}

	records, _ := filepath.Glob(filepath.Join(root, version.Current, compilerDir, "*"))
	launchers := 0
	for _, record := range records {
		if data, _ := os.ReadFile(record); string(data) == launcherRecord {
			launchers++
		}
	}

	if launchers != 1 {
		t.Errorf("the cache keeps %d launcher records, want one, which says to ask the version each build", launchers)
	}
}

// TestParseDriven reads the compiler from the -### lines of clang, of
// gcc and of clang on Windows, whose program is quoted with its
// backslashes escaped, and finds none where no line names one.
func TestParseDriven(t *testing.T) {
	for _, c := range []struct {
		out, want string
		ok        bool
	}{
		{"clang version 21\n \"/usr/bin/clang\" \"-cc1\" \"-triple\" \"arm64-apple-macosx\"\n", "/usr/bin/clang", true},
		{"Using built-in specs.\n /usr/libexec/gcc/aarch64-linux-gnu/14/cc1 -quiet -imultiarch aarch64-linux-gnu /dev/null\n", "/usr/libexec/gcc/aarch64-linux-gnu/14/cc1", true},
		{` "C:\\Program Files\\LLVM\\bin\\clang.exe" "-cc1" "-triple" "x86_64-pc-windows-msvc"` + "\n", `C:\Program Files\LLVM\bin\clang.exe`, true},
		{"fake 2.0\n", "", false},
	} {
		if got, ok := parseDriven(c.out); got != c.want || ok != c.ok {
			t.Errorf("parseDriven(%q) = %q, %v, want %q, %v", c.out, got, ok, c.want, c.ok)
		}
	}
}

// TestHeadersUnchanged checks that an entry is used only while every
// system header it lists has the size and time it had when made.
func TestHeadersUnchanged(t *testing.T) {
	dir := t.TempDir()
	header := filepath.Join(dir, "stdio.h")
	if err := os.WriteFile(header, []byte("int printf();\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	manifest, err := manifestOf(header)
	if err != nil {
		t.Fatal(err)
	}

	if !headersUnchanged(manifest) {
		t.Fatal("an unchanged header reads as changed")
	}

	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(header, later, later); err != nil {
		t.Fatal(err)
	}

	if headersUnchanged(manifest) {
		t.Error("a header given a new time reads as unchanged")
	}

	manifest, _ = manifestOf(header)
	if err := os.WriteFile(header, []byte("int printf(const char *, ...);\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	os.Chtimes(header, later, later)
	if headersUnchanged(manifest) {
		t.Error("a header of another size reads as unchanged")
	}

	os.Remove(header)
	if headersUnchanged(manifest) {
		t.Error("a removed header reads as unchanged")
	}
}

// manifestOf writes the manifest line of one header, as a made entry's
// holds it.
func manifestOf(path string) ([]byte, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}

	return []byte(cacheVersion + "\n" + strconv.FormatInt(fi.Size(), 10) + " " + strconv.FormatInt(fi.ModTime().UnixNano(), 10) + " " + path + "\n"), nil
}

// TestDepfilePaths checks the reading of a compiler's dependency file:
// the target left out, lines continued by a backslash, a space escaped
// in a path.
func TestDepfilePaths(t *testing.T) {
	for _, tt := range []struct {
		name, data string
		want       []string
	}{
		{"continued lines and an escaped space", "/tmp/w/sched.o: /tmp/w/sched.c /tmp/w/snello.h \\\n  /usr/include/stdio.h /Library/My\\ SDK/sys/types.h\n",
			[]string{"/tmp/w/sched.c", "/tmp/w/snello.h", "/usr/include/stdio.h", "/Library/My SDK/sys/types.h"}},
		{"carriage returns and tabs", "sched.o:\tsched.c \\\r\n\tstdio.h\r\n", []string{"sched.c", "stdio.h"}},
		{"a target with an escaped space", "/tmp/my\\ dir/sched.o: /tmp/my\\ dir/sched.c\n", []string{"/tmp/my dir/sched.c"}},
		{"a dollar and a hash", "sched.o: /tmp/a$$b/sched.c /tmp/c\\#d/x.h\n", []string{"/tmp/a$b/sched.c", "/tmp/c#d/x.h"}},
		{"no trailing newline", "sched.o: sched.c stdio.h", []string{"sched.c", "stdio.h"}},
		{"the target line ends in a backslash", "sched.o: \\\n sched.c\n", []string{"sched.c"}},
		{"a drive-like path keeps its colon", "sched.o: /tmp/a:b/sched.c\n", []string{"/tmp/a:b/sched.c"}},
	} {
		if got := depfilePaths([]byte(tt.data)); !slices.Equal(got, tt.want) {
			t.Errorf("%s: depfilePaths = %q, want %q", tt.name, got, tt.want)
		}
	}
}

// TestOldGlibc refuses to compile the runtime for Linux against a glibc
// older than the oldest Snello supports, with the cache off and on,
// in one line and before any file of it is compiled: a compiler that
// says its version, which the cache's key holds, lists glibc 2.31's
// macros and compiles nothing.
func TestOldGlibc(t *testing.T) {
	if goruntime.GOOS == platform.Windows {
		t.Skip("the fake compiler is a shell script, which Windows does not run")
	}

	dir := t.TempDir()
	log, cc := filepath.Join(dir, "runs"), filepath.Join(dir, "cc")
	script := "#!/bin/sh\necho \"$@\" >> '" + log + "'\n[ \"$1\" = --version ] && { echo 'clang version 19.1.0'; exit 0; }\nfor a; do [ \"$a\" = -dM ] && { cat >/dev/null; printf '#define __GLIBC__ 2\\n#define __GLIBC_MINOR__ 31\\n'; exit 0; }; done\nexit 1\n"
	if err := os.WriteFile(cc, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	linux := platform.Target{OS: platform.Linux, Arch: platform.Host().Arch}
	args := append(append([]string{}, Flags...), Debug...)
	for _, cache := range []string{CacheOff, t.TempDir()} {
		t.Setenv(CacheEnv, cache)
		_, _, err := RuntimeObjects(t.TempDir(), cc, linux, args)
		var old *toolchain.OldGlibcError
		if !errors.As(err, &old) || err.Error() != "glibc 2.31 is older than 2.34, the oldest Snello supports" {
			t.Errorf("SNELLO_CACHE=%s: %v", cache, err)
		}
	}

	if got := backendtest.RuntimeCompiles(t, log); got != 0 {
		t.Errorf("the runtime was compiled %d times against glibc 2.31", got)
	}
}

// TestFillOnce checks that builds of one process that miss the same
// entry at once compile the runtime once, and leave the entry whole
// with nothing being made beside it.
func TestFillOnce(t *testing.T) {
	cc, log := backendtest.CountingCompiler(t, "cc")
	cache := t.TempDir()
	t.Setenv("SNELLO_CACHE", cache)
	args := append(append([]string{}, Flags...), Debug...)
	var wg sync.WaitGroup
	results := make([][]string, 4)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			objs, out, err := RuntimeObjects(t.TempDir(), cc, platform.Host(), args)
			if err != nil {
				t.Errorf("%v\n%s", err, out)
			}

			results[i] = objs
		}(i)
	}

	wg.Wait()
	if got := backendtest.RuntimeCompiles(t, log); got != 1 {
		t.Errorf("four builds at once compiled the runtime %d times, want once", got)
	}

	for _, objs := range results[1:] {
		if !slices.Equal(objs, results[0]) {
			t.Errorf("the builds linked different objects: %v and %v", objs, results[0])
		}
	}

	entries, _ := os.ReadDir(filepath.Join(cache, version.Current, "runtime"))
	if len(entries) != 1 || strings.HasPrefix(entries[0].Name(), "tmp-") {
		t.Errorf("the cache holds %v, want one entry", entries)
	}

	if _, err := os.Stat(filepath.Join(filepath.Dir(results[0][0]), manifestName)); err != nil {
		t.Errorf("the entry has no manifest: %v", err)
	}
}

// TestFillRace checks a build that finds, when it renames its entry
// into place, that another process made it first: it keeps the other's
// and removes its own.
func TestFillRace(t *testing.T) {
	cc, _ := backendtest.CountingCompiler(t, "cc")
	cache := t.TempDir()
	t.Setenv("SNELLO_CACHE", cache)
	t.Cleanup(func() { testHookBeforeRename = nil })
	var made string
	testHookBeforeRename = func(work, entry string) { // the other build: a whole entry, put in place first
		if err := os.CopyFS(entry, os.DirFS(work)); err != nil {
			t.Fatal(err)
		}

		made = work
	}

	objs, out, err := RuntimeObjects(t.TempDir(), cc, platform.Host(), append(append([]string{}, Flags...), Debug...))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if _, err := os.Stat(made); err == nil {
		t.Errorf("the losing build left its own entry at %s", made)
	}

	if strings.Contains(objs[0], "tmp-") {
		t.Errorf("the build links its own objects, %s, not the entry's", objs[0])
	}
}

// TestRuntimeRemovedWhileMade checks that a build whose entry is removed
// while the compiler makes it compiles the runtime beside the program.
func TestRuntimeRemovedWhileMade(t *testing.T) {
	t.Setenv(CacheEnv, t.TempDir())
	t.Cleanup(func() { testHookBeforeCompile = nil })
	testHookBeforeCompile = func(work string) {
		if err := os.RemoveAll(work); err != nil {
			t.Fatal(err)
		}
	}

	cc, _ := backendtest.CountingCompiler(t, "cc")
	dir := t.TempDir()
	objs, out, err := RuntimeObjects(dir, cc, platform.Host(), append(append([]string{}, Flags...), Debug...))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if len(objs) == 0 || filepath.Dir(objs[0]) != dir {
		t.Errorf("the build links %v, want objects of %s", objs, dir)
	}
}

// TestStaleEntry checks that an entry whose objects are gone is set
// aside and made anew.
func TestStaleEntry(t *testing.T) {
	cc, log := backendtest.CountingCompiler(t, "cc")
	t.Setenv("SNELLO_CACHE", t.TempDir())
	args := append(append([]string{}, Flags...), Debug...)
	objs, out, err := RuntimeObjects(t.TempDir(), cc, platform.Host(), args)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	os.Remove(objs[3])
	if _, out, err := RuntimeObjects(t.TempDir(), cc, platform.Host(), args); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if got := backendtest.RuntimeCompiles(t, log); got != 2 {
		t.Errorf("an entry missing an object was used: the runtime was compiled %d times, want 2", got)
	}

	if _, err := os.Stat(objs[3]); err != nil {
		t.Errorf("the entry was not made anew: %v", err)
	}
}

// TestCompilerInKey checks, end to end, that two compilers get two
// entries: the runtime compiled by each, with nothing shared.
func TestCompilerInKey(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("SNELLO_CACHE", cache)
	args := append(append([]string{}, Flags...), Debug...)
	ccA, log := backendtest.CountingCompiler(t, "cc")
	ccB, _ := backendtest.CountingCompiler(t, "cc") // the same compiler at another path
	for _, cc := range []string{ccA, ccB} {
		if _, out, err := RuntimeObjects(t.TempDir(), cc, platform.Host(), args); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}

	entries, _ := os.ReadDir(filepath.Join(cache, version.Current, "runtime"))
	if got := backendtest.RuntimeCompiles(t, log); got != 1 || len(entries) != 2 {
		t.Errorf("two compilers: the first compiled the runtime %d times (want 1) and the cache holds %d entries (want 2)", got, len(entries))
	}
}

// TestHeaderChangeRebuilds checks that an entry made from headers that
// have since changed is set aside and made anew: the manifest is given
// another time for one header, as an update of the system gives it.
func TestHeaderChangeRebuilds(t *testing.T) {
	cc, log := backendtest.CountingCompiler(t, "cc")
	cache := t.TempDir()
	t.Setenv("SNELLO_CACHE", cache)
	args := append(append([]string{}, Flags...), Debug...)
	objs, out, err := RuntimeObjects(t.TempDir(), cc, platform.Host(), args)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	manifest := filepath.Join(filepath.Dir(objs[0]), manifestName)
	data, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(string(data), "\n")
	if len(lines) < 3 {
		t.Fatalf("the manifest lists no system header:\n%s", data)
	}

	size, rest, _ := strings.Cut(lines[1], " ")
	mtime, path, _ := strings.Cut(rest, " ")
	lines[1] = size + " " + strconv.FormatInt(mustInt(t, mtime)+1, 10) + " " + path
	if err := os.WriteFile(manifest, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, out, err := RuntimeObjects(t.TempDir(), cc, platform.Host(), args); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if got := backendtest.RuntimeCompiles(t, log); got != 2 {
		t.Errorf("a changed header left the entry in use: the runtime was compiled %d times, want 2", got)
	}

	entries, _ := os.ReadDir(filepath.Join(cache, version.Current, "runtime"))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}

	if len(names) != 2 || !strings.Contains(strings.Join(names, " "), ".stale-") {
		t.Errorf("the cache holds %v, want the new entry and the old set aside", names)
	}
}

func mustInt(t *testing.T, s string) int64 {
	t.Helper()
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		t.Fatal(err)
	}

	return n
}

// TestDeadEntry checks that an entry without a manifest is made anew,
// once, and leaves nothing behind.
func TestDeadEntry(t *testing.T) {
	cc, log := backendtest.CountingCompiler(t, "cc")
	cache := t.TempDir()
	t.Setenv("SNELLO_CACHE", cache)
	args := append(append([]string{}, Flags...), Debug...)
	objs, out, err := RuntimeObjects(t.TempDir(), cc, platform.Host(), args)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	entry := filepath.Dir(objs[0])
	os.Remove(filepath.Join(entry, manifestName))
	for i := 0; i < 2; i++ {
		if _, out, err := RuntimeObjects(t.TempDir(), cc, platform.Host(), args); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}

	if got := backendtest.RuntimeCompiles(t, log); got != 2 {
		t.Errorf("after its manifest was removed, the runtime was compiled %d times, want 2", got)
	}

	if _, err := os.Stat(filepath.Join(entry, manifestName)); err != nil {
		t.Errorf("the entry was not made anew: %v", err)
	}

	entries, _ := os.ReadDir(filepath.Join(cache, version.Current, "runtime"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "tmp-") {
			t.Errorf("a build left %s behind", e.Name())
		}
	}
}

// TestCacheFallback checks that a cache that cannot be used does not
// fail the build: the runtime is compiled beside the program, as with
// the cache off. A cache directory that cannot be made, and one whose
// path the compiler's dependency files escape.
func TestCacheFallback(t *testing.T) {
	cc, _ := backendtest.CountingCompiler(t, "cc")
	args := append(append([]string{}, Flags...), Debug...)
	for name, cache := range map[string]string{
		"an unwritable directory": filepath.Join(t.TempDir(), "file", "below"),
		"a dollar in the path":    filepath.Join(t.TempDir(), "a$b"),
	} {
		if name == "an unwritable directory" {
			os.WriteFile(filepath.Dir(cache), nil, 0o644) // a file where the directory would be
		}

		t.Setenv("SNELLO_CACHE", cache)
		dir := t.TempDir()
		objs, out, err := RuntimeObjects(dir, cc, platform.Host(), args)
		if err != nil {
			t.Errorf("%s: the build failed: %v\n%s", name, err, out)
			continue
		}

		if name == "an unwritable directory" && filepath.Dir(objs[0]) != dir {
			t.Errorf("%s: the objects are in %s, want beside the program in %s", name, filepath.Dir(objs[0]), dir)
		}
	}
}

// TestCompilerIDUnusable reports a compiler that is found and does not
// run, as the launcher of one not installed, in its own words and with
// how to install one, and one that is not found as not found.
func TestCompilerIDUnusable(t *testing.T) {
	var missing *toolchain.MissingError
	_, err := CompilerID(filepath.Join(t.TempDir(), "none"))
	if !errors.As(err, &missing) || !strings.Contains(err.Error(), "not found") {
		t.Errorf("no compiler: %v", err)
	}

	if goruntime.GOOS == platform.Windows {
		t.Skip("the launcher is a shell script, which Windows does not run")
	}

	launcher := filepath.Join(t.TempDir(), "cc")
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\necho 'xcode-select: note: No developer tools were found' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	_, err = CompilerID(launcher)
	if !errors.As(err, &missing) || !strings.Contains(err.Error(), "cannot run (xcode-select: note: No developer tools were found)") {
		t.Errorf("a launcher: %v", err)
	}
}

// aged sets the time of the cache's entry at path two hours back, as an
// entry no build has used since, and renewed reports whether a use has
// since given it a time within the hour.
func aged(t *testing.T, path string) {
	t.Helper()
	then := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(path, then, then); err != nil {
		t.Fatal(err)
	}
}

func renewed(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && time.Since(fi.ModTime()) < renewAfter
}

// TestRuntimeEntryRenewed checks that a build that takes the runtime's
// objects from the cache renews their entry's time, and one that reads
// a compiler's version from its record the record's, so that the
// cache's trimmer keeps both.
func TestRuntimeEntryRenewed(t *testing.T) {
	cc, _ := backendtest.CountingCompiler(t, "cc")
	root := t.TempDir()
	t.Setenv(CacheEnv, root)
	args := append(append([]string{}, Flags...), Debug...)
	objs, out, err := RuntimeObjects(t.TempDir(), cc, platform.Host(), args)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	entry := filepath.Dir(objs[0])
	aged(t, entry)
	if _, out, err := RuntimeObjects(t.TempDir(), cc, platform.Host(), args); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if !renewed(entry) {
		t.Error("a build that used the runtime's entry left its time as it was")
	}

	records, _ := filepath.Glob(filepath.Join(root, version.Current, KindCompiler, "*"))
	if len(records) == 0 {
		t.Skip("this compiler's version is asked each build, and no record of it is kept")
	}

	for _, record := range records {
		aged(t, record)
	}

	compilerIDs.Clear() // another process's, as far as this one knows
	if _, err := CompilerID(cc); err != nil {
		t.Fatal(err)
	}

	if !slices.ContainsFunc(records, renewed) {
		t.Error("a build that read the compiler's record left its time as it was")
	}
}

// TestRuntimeImports holds the runtime to its one way into the C library
// and the system's libraries, as a build compiles it: a release build's
// files with clang and a debug build's with the C compiler, each with
// the build's own options, for the host and, where a sysroot for it is
// named, for each Windows target. No object but the layer's imports a
// function no object of the runtime defines, beyond importsAllowed, so
// that no code of those libraries runs on a task's small stack. It reads
// the objects themselves, so it holds on every system, Windows's among
// them, whatever the analysis of a binary reads there.
func TestRuntimeImports(t *testing.T) {
	t.Setenv("SNELLO_CACHE", "off")
	targets := []platform.Target{platform.Host()}
	for _, arch := range []string{platform.AMD64, platform.ARM64} {
		target := platform.Target{OS: platform.Windows, Arch: arch}
		if target != platform.Host() && os.Getenv(target.SysrootVariable()) != "" {
			targets = append(targets, target)
		}
	}

	for _, target := range targets {
		for _, debug := range []bool{false, true} {
			cc := toolchain.Clang()
			if debug {
				cc = Compiler()
			}

			if _, err := CompilerID(cc); err != nil {
				t.Skipf("no %s", cc)
			}

			t.Run(fmt.Sprintf("%v debug=%t", target, debug), func(t *testing.T) {
				objs, out, err := RuntimeObjects(t.TempDir(), cc, target, withoutLTO(BuildFlags(cc, target, debug)))
				if err != nil {
					t.Fatalf("%v\n%s", err, out)
				}

				defined := map[string]bool{}
				imports := map[string][]string{}
				for _, obj := range objs {
					own, needed, err := objectSymbols(obj)
					if err != nil {
						t.Fatal(err)
					}

					for _, name := range own {
						defined[name] = true
					}

					imports[obj] = needed
				}

				for _, obj := range objs {
					name := strings.TrimSuffix(filepath.Base(obj), filepath.Ext(obj))
					if name == layerObject {
						continue
					}

					var bad []string
					for _, symbol := range imports[obj] {
						if !defined[symbol] && !strings.HasPrefix(symbol, "sn_") && !importsAllowed.MatchString(symbol) {
							bad = append(bad, symbol)
						}
					}

					if len(bad) > 0 {
						slices.Sort(bad)
						t.Errorf("%s imports %s, which only the layer, libc.c, may call", filepath.Base(obj), strings.Join(slices.Compact(bad), ", "))
					}
				}
			})
		}
	}
}

// objectSymbols returns the external names an object defines and those
// it imports, read as its format has them: ELF, Mach-O, whose names the
// underscore before every C name is taken from, or COFF, whose imports
// through a slot of the table of imports are named after the function.
func objectSymbols(path string) (defined, imported []string, err error) {
	if f, err := elf.Open(path); err == nil {
		defer f.Close()
		syms, err := f.Symbols()
		if err != nil {
			return nil, nil, err
		}

		for _, s := range syms {
			switch {
			case s.Name == "" || elf.ST_BIND(s.Info) == elf.STB_LOCAL:
			case s.Section == elf.SHN_UNDEF:
				imported = append(imported, s.Name)
			default:
				defined = append(defined, s.Name)
			}
		}

		return defined, imported, nil
	}

	if f, err := macho.Open(path); err == nil {
		defer f.Close()
		if f.Symtab == nil {
			return nil, nil, nil
		}

		for _, s := range f.Symtab.Syms {
			const external, typeMask, undefined = 0x01, 0x0e, 0x00
			if s.Type&external == 0 {
				continue
			}

			name := strings.TrimPrefix(s.Name, "_")
			if s.Type&typeMask == undefined && s.Sect == 0 {
				imported = append(imported, name)
			} else {
				defined = append(defined, name)
			}
		}

		return defined, imported, nil
	}

	f, err := pe.Open(path)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: neither ELF, Mach-O nor COFF", path)
	}

	defer f.Close()
	for _, s := range f.Symbols {
		const externalClass = 2
		if s.StorageClass != externalClass {
			continue
		}

		name := strings.TrimPrefix(s.Name, "__imp_")
		if s.SectionNumber == 0 && s.Value == 0 {
			imported = append(imported, name)
		} else if s.SectionNumber > 0 {
			defined = append(defined, name)
		}
	}

	return defined, imported, nil
}
