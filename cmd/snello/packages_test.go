// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/internal/testproc"
)

// The library and its tests the pattern tests write into packages of a
// module: a test that passes, and one that fails.
const (
	librarySource = "package lib\n\n// Two returns two.\nfunc Two() int {\n\treturn 2\n}\n"
	passingTest   = "package lib\n\nimport \"expect\"\n\nfunc TestTwo() {\n\texpect.Equal(ref Two(), ref 2)\n}\n"
	failingTest   = "package lib\n\nimport \"expect\"\n\nfunc TestTwo() {\n\texpect.Equal(ref Two(), ref 3)\n}\n"
)

// An argument ending in /... names a directory and every package below
// it; any other is a directory.
func TestIsPackagesPattern(t *testing.T) {
	for arg, want := range map[string]bool{
		"./...":      true,
		"std/...":    true,
		"/abs/x/...": true,
		".":          false,
		"./lib":      false,
		"a/.../b":    false,
		"...":        false,
	} {
		if got := isPackagesPattern(arg); got != want {
			t.Errorf("isPackagesPattern(%q) = %t, want %t", arg, got, want)
		}
	}
}

// The directory of a pattern is what stands before /..., the root of
// the file system when nothing does.
func TestPatternRoot(t *testing.T) {
	for pattern, want := range map[string]string{
		"./...":      ".",
		"std/...":    "std",
		"/abs/x/...": filepath.FromSlash("/abs/x"),
		"/...":       string(filepath.Separator),
	} {
		if got := patternRoot(pattern); got != want {
			t.Errorf("patternRoot(%q) = %q, want %q", pattern, got, want)
		}
	}
}

// A walk names every directory with a Snello file, in the order of
// their paths, and whether it has a test file; it leaves out hidden
// directories, those whose name starts with _, test data and another
// module's root, with everything below them, and directories with no
// Snello file, or whose source files are all for other platforms.
func TestPackageDirs(t *testing.T) {
	root := t.TempDir()
	for name, text := range map[string]string{
		"main.snello":                librarySource,
		"b/lib.snello":               librarySource,
		"b/lib_test.snello":          passingTest,
		"a/only_test.snello":         passingTest,
		"a/deep/lib.snello":          librarySource,
		"empty/notes.md":             "",
		"testdata/lib.snello":        librarySource,
		"_examples/lib.snello":       librarySource,
		".git/lib.snello":            librarySource,
		"nested/snello.mod":          "module nested\n",
		"nested/lib.snello":          librarySource,
		"nested/inner/lib_test.go":   "",
		"b/testdata/lib_test.snello": passingTest,
		"c/lib_windows.snello":       librarySource,
		"c/lib_test.snello":          passingTest,
		"c/deep/lib.snello":          librarySource,
	} {
		write(t, filepath.Join(root, name), text)
	}

	everywhere := []packageDir{
		{path: root},
		{path: filepath.Join(root, "a"), hasTests: true},
		{path: filepath.Join(root, "a", "deep")},
		{path: filepath.Join(root, "b"), hasTests: true},
	}
	windowsOnly := packageDir{path: filepath.Join(root, "c"), hasTests: true}
	last := packageDir{path: filepath.Join(root, "c", "deep")}
	for _, c := range []struct {
		target platform.Target
		want   []packageDir
	}{
		{platform.Target{OS: platform.Linux, Arch: platform.ARM64}, append(slices.Clone(everywhere), last)},
		{platform.Target{OS: platform.Windows, Arch: platform.AMD64}, append(slices.Clone(everywhere), windowsOnly, last)},
	} {
		dirs, err := packageDirs(root+"/...", c.target)
		if err != nil {
			t.Fatal(err)
		}

		if !slices.Equal(dirs, c.want) {
			t.Errorf("packageDirs for %s = %+v, want %+v", c.target, dirs, c.want)
		}
	}
}

// test DIR/... runs every package's tests and says which has none; one
// package failing fails the command, the others still run; a package
// for another platform alone is passed over; a pattern
// naming no package fails, and -c refuses a pattern.
func TestTestPackages(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "hello")
	if code := run([]string{newCommand, dir}, io.Discard, io.Discard); code != exitSuccess {
		t.Fatalf("new exited %d", code)
	}

	write(t, filepath.Join(dir, "lib", "lib.snello"), librarySource)
	write(t, filepath.Join(dir, "lib", "lib_test.snello"), passingTest)
	write(t, filepath.Join(dir, "plain", "lib.snello"), librarySource)
	write(t, filepath.Join(dir, "elsewhere", "lib_"+otherSystem()+".snello"), librarySource)
	write(t, filepath.Join(dir, "_skipped", "lib.snello"), librarySource)
	write(t, filepath.Join(dir, "_skipped", "lib_test.snello"), failingTest)

	var out, errs strings.Builder
	if code := runWith([]string{testCommand, dir + "/..."}, &out, &errs, testproc.Command); code != exitSuccess {
		t.Fatalf("test exited %d, printed %q and said %q", code, out.String(), errs.String())
	}

	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "ok  \thello\t") || !strings.HasPrefix(lines[1], "ok  \tlib\t") || lines[2] != "?   \tplain\t[no test files]" {
		t.Errorf("test printed %q", out.String())
	}

	write(t, filepath.Join(dir, "lib", "lib_test.snello"), failingTest)
	out.Reset()
	errs.Reset()
	if code := runWith([]string{testCommand, dir + "/..."}, &out, &errs, testproc.Command); code != exitFailure || !strings.Contains(out.String(), "ok  \thello\t") || !strings.Contains(out.String(), "FAIL\tlib\t") {
		t.Errorf("a failing package: test exited %d and printed %q", code, out.String())
	}

	errs.Reset()
	if code := run([]string{testCommand, filepath.Join(dir, "_skipped", "empty") + "/..."}, io.Discard, &errs); code != exitFailure {
		t.Errorf("a missing directory: test exited %d and said %q", code, errs.String())
	}

	empty := t.TempDir()
	errs.Reset()
	if code := run([]string{testCommand, empty + "/..."}, io.Discard, &errs); code != exitFailure || !strings.Contains(errs.String(), "names no package") {
		t.Errorf("no package: test exited %d and said %q", code, errs.String())
	}

	errs.Reset()
	if code := run([]string{testCommand, "-c", dir + "/..."}, io.Discard, &errs); code != exitUsage || !strings.Contains(errs.String(), "-c builds") {
		t.Errorf("-c with a pattern: test exited %d and said %q", code, errs.String())
	}
}

// write writes text to the file at path, making its directory.
func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// otherSystem returns a system Snello builds for that is not the host's.
func otherSystem() string {
	if platform.Host().OS == platform.Windows {
		return platform.Linux
	}

	return platform.Windows
}
