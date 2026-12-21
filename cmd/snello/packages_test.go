// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/scanner"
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
// their paths, and whether it has a source file and a test file; it
// leaves out hidden directories, those whose name starts with _, test
// data and another module's root, with everything below them, and
// directories with no Snello file, or whose source files are all for
// other platforms.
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
		{path: root, hasSources: true},
		{path: filepath.Join(root, "a"), hasTests: true},
		{path: filepath.Join(root, "a", "deep"), hasSources: true},
		{path: filepath.Join(root, "b"), hasSources: true, hasTests: true},
	}
	windowsOnly := packageDir{path: filepath.Join(root, "c"), hasSources: true, hasTests: true}
	last := packageDir{path: filepath.Join(root, "c", "deep"), hasSources: true}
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

// check DIR/... checks every package below DIR and says nothing of
// correct ones; it prints an error once however many packages import
// the one it is in, and the errors of the rest; it checks the files of
// the platform -target names, and leaves out a package with none; and
// it fails on an error, a missing directory and a pattern naming no
// package.
func TestCheckPackages(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "snello.mod"), "module checked\n\nsnello 0.1.0\n")
	write(t, filepath.Join(dir, "lib", "lib.snello"), librarySource)
	write(t, filepath.Join(dir, "a", "a.snello"), "package a\n\nimport \"lib\"\n\nfunc A() int {\n\treturn lib.Two()\n}\n")
	write(t, filepath.Join(dir, "main", "main.snello"), "package main\n\nimport \"a\"\n\nfunc main() {\n\tprint(a.A())\n}\n")
	write(t, filepath.Join(dir, "only", "only_test.snello"), "package only\n")
	write(t, filepath.Join(dir, "system", "system_windows.snello"), "package system\n\nfunc Name() string {\n\treturn 1\n}\n")

	checkAll := func(target, pattern string) (int, string) {
		var out, errs strings.Builder
		code := run([]string{checkCommand, "-" + targetFlag, target, pattern}, &out, &errs)
		if out.Len() != 0 {
			t.Errorf("check %s printed %q on standard output", pattern, out.String())
		}

		return code, errs.String()
	}

	if code, said := checkAll("linux/arm64", dir+"/..."); code != exitSuccess || said != "" {
		t.Errorf("correct packages: exit %d, %q", code, said)
	}

	if code, said := checkAll("windows/amd64", dir+"/..."); code != exitFailure || !strings.Contains(said, "system_windows.snello:4:") {
		t.Errorf("an error in a file for Windows: exit %d, %q", code, said)
	}

	write(t, filepath.Join(dir, "lib", "lib.snello"), "package lib\n\nfunc Two() int {\n\treturn \"x\"\n}\n")
	write(t, filepath.Join(dir, "main", "main.snello"), "package main\n\nimport \"a\"\n\nfunc main() {\n\tvar s string = 3\n\tprint(s, a.A())\n}\n")
	code, said := checkAll("linux/arm64", dir+"/...")
	if code != exitFailure || strings.Count(said, "lib.snello:4:") != 1 || strings.Count(said, "main.snello:6:") != 1 {
		t.Errorf("two errors, one in a package two others reach: exit %d, %q", code, said)
	}

	if code, said := checkAll("linux/arm64", filepath.Join(dir, "missing")+"/..."); code != exitFailure || !strings.Contains(said, "missing") {
		t.Errorf("a missing directory: exit %d, %q", code, said)
	}

	for _, name := range []string{"only", "system"} {
		if code, said := checkAll("linux/arm64", filepath.Join(dir, name)+"/..."); code != exitFailure || !strings.Contains(said, "names no package") {
			t.Errorf("%s, no package for Linux: exit %d, %q", name, code, said)
		}
	}
}

// check DIR/... warns once of a module file with no snello line,
// however many packages it has, and prints a fix it has proved with the
// error it corrects.
func TestCheckPackagesSays(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "snello.mod"), "module checked\n")
	write(t, filepath.Join(dir, "a", "a.snello"), "package a\n\nfunc A(count int) int {\n\treturn cuont\n}\n")
	write(t, filepath.Join(dir, "b", "b.snello"), "package b\n")

	var out, errs strings.Builder
	code := run([]string{checkCommand, dir + "/..."}, &out, &errs)
	said := errs.String()
	if code != exitFailure || strings.Count(said, "has no snello line") != 1 {
		t.Errorf("a module file with no snello line: exit %d, %q, want one warning", code, said)
	}

	if !strings.Contains(said, "fix: write count") {
		t.Errorf("a misspelt name: %q, want the fix", said)
	}
}

// add returns each error once, whether it comes in a list or alone, and
// nil when every one was returned before.
func TestReportedErrors(t *testing.T) {
	first, second := &scanner.Error{Msg: "first"}, &scanner.Error{Msg: "second"}
	reported := reportedErrors{}
	if err := reported.add(scanner.ErrorList{first}); err == nil || err.Error() != "first" {
		t.Errorf("the first list: %v", err)
	}

	if err := reported.add(scanner.ErrorList{{Msg: "first"}, second}); err == nil || err.Error() != "second" {
		t.Errorf("a list with one new error: %v", err)
	}

	if err := reported.add(scanner.ErrorList{first, second}); err != nil {
		t.Errorf("a list with none: %v", err)
	}

	alone := errors.New("alone")
	if err := reported.add(alone); err != alone {
		t.Errorf("an error alone: %v", err)
	}

	if err := reported.add(errors.New("alone")); err != nil {
		t.Errorf("the same error again: %v", err)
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
