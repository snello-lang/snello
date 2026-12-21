// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// The file fmt is tested on, out of shape and formatted.
const (
	unformatted = "package p\n\nfunc F()   int {\n  return 1+2*3\n}\n"
	formatted   = "package p\n\nfunc F() int {\n\treturn 1 + 2*3\n}\n"
)

// TestFmt lists a file out of shape with -l, prints its change with -d,
// each changing nothing and failing, then formats it in place, after
// which -l lists nothing and succeeds; a file that does not parse is
// reported and left as it is.
func TestFmt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "p.snello")
	if err := os.WriteFile(path, []byte(unformatted), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{fmtCommand, "-" + listFlag, dir}, &stdout, &stderr); code != exitFailure || stdout.String() != path+"\n" {
		t.Errorf("-l: exit %d, printed %q", code, stdout.String())
	}

	stdout.Reset()
	if code := run([]string{fmtCommand, "-" + diffFlag, path}, &stdout, &stderr); code != exitFailure || !strings.Contains(stdout.String(), "\n-  return 1+2*3\n") || !strings.Contains(stdout.String(), "\n+\treturn 1 + 2*3\n") {
		t.Errorf("-d: exit %d, printed\n%s", code, stdout.String())
	}

	if src, _ := os.ReadFile(path); string(src) != unformatted {
		t.Error("-l or -d changed the file")
	}

	if code := run([]string{fmtCommand, path}, &stdout, &stderr); code != exitSuccess {
		t.Errorf("formatting in place: exit %d, %s", code, stderr.String())
	}

	if src, _ := os.ReadFile(path); string(src) != formatted {
		t.Errorf("formatted in place:\n%s", src)
	}

	stdout.Reset()
	if code := run([]string{fmtCommand, "-" + listFlag, dir}, &stdout, &stderr); code != exitSuccess || stdout.Len() != 0 {
		t.Errorf("-l after formatting: exit %d, printed %q", code, stdout.String())
	}

	broken := filepath.Join(dir, "broken.snello")
	if err := os.WriteFile(broken, []byte("package p\n\nfunc F( {\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	stderr.Reset()
	if code := run([]string{fmtCommand, broken}, &stdout, &stderr); code != exitFailure || !strings.Contains(stderr.String(), "broken.snello") {
		t.Errorf("a file that does not parse: exit %d, %q", code, stderr.String())
	}
}

// TestFmtListAndDiff lists a file and prints its diff when both -l and
// -d are given, and changes nothing.
func TestFmtListAndDiff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.snello")
	if err := os.WriteFile(path, []byte(unformatted), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{fmtCommand, "-" + listFlag, "-" + diffFlag, path}, &stdout, &stderr)
	if code != exitFailure || !strings.HasPrefix(stdout.String(), path+"\n--- ") || !strings.Contains(stdout.String(), "\n+\treturn 1 + 2*3\n") {
		t.Errorf("-l -d: exit %d, printed\n%s", code, stdout.String())
	}

	if src, _ := os.ReadFile(path); string(src) != unformatted {
		t.Error("-l -d changed the file")
	}
}

// TestFmtInPlace keeps a formatted file's permissions, and formats the
// file a link names, keeping the link.
func TestFmtInPlace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps no Unix permissions, and links need a privilege")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "p.snello")
	if err := os.WriteFile(path, []byte(unformatted), 0o600); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(dir, "link.snello")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{fmtCommand, link}, &stdout, &stderr); code != exitSuccess {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}

	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link is gone: %v, %v", info, err)
	}

	if src, _ := os.ReadFile(path); string(src) != formatted {
		t.Errorf("the file the link names:\n%s", src)
	}

	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the mode: %v, %v, want 0600", info.Mode().Perm(), err)
	}

	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Errorf("a file left behind: %v", entries)
	}
}

// TestFmtUnreadable reports a directory it cannot read, goes on to
// format the files after it, and fails.
func TestFmtUnreadable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a directory's permissions do not stop Windows or root reading it")
	}

	dir := t.TempDir()
	locked := filepath.Join(dir, "a")
	if err := os.Mkdir(locked, 0o755); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, "b.snello")
	if err := os.WriteFile(path, []byte(unformatted), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	var stdout, stderr bytes.Buffer
	if code := run([]string{fmtCommand, dir}, &stdout, &stderr); code != exitFailure || !strings.Contains(stderr.String(), locked) {
		t.Errorf("exit %d, %q", code, stderr.String())
	}

	if src, _ := os.ReadFile(path); string(src) != formatted {
		t.Errorf("the file after the unreadable directory was not formatted:\n%s", src)
	}
}

// TestFmtPackages formats the packages DIR/... names: DIR's files and
// those below it, for every platform, and none of a hidden directory,
// one whose name starts with _, test data or another module, nor a file
// whose name starts with a dot or _; of those, DIR alone leaves out the
// hidden ones. A pattern that names no file, or whose directory is
// missing, fails.
func TestFmtPackages(t *testing.T) {
	dir := t.TempDir()
	formattedFiles := []string{"a/deep/p.snello", "b/p_windows.snello", "c/p_linux.snello", "p.snello"}
	leftOutFiles := []string{"_skipped/p.snello", "a/_draft.snello", "a/testdata/p.snello", "nested/inner/p.snello", "nested/p.snello"}
	hiddenFiles := []string{".hidden/p.snello", "a/.p.snello"}
	for _, name := range slices.Concat(formattedFiles, leftOutFiles, hiddenFiles) {
		write(t, filepath.Join(dir, name), unformatted)
	}

	write(t, filepath.Join(dir, "snello.mod"), "module outer\n")
	write(t, filepath.Join(dir, "nested", "snello.mod"), "module nested\n")

	var stdout, stderr bytes.Buffer
	var want strings.Builder
	for _, name := range formattedFiles {
		want.WriteString(filepath.Join(dir, name) + "\n")
	}

	if code := run([]string{fmtCommand, "-" + listFlag, dir + "/..."}, &stdout, &stderr); code != exitFailure || stdout.String() != want.String() {
		t.Errorf("-l: exit %d, printed %q, want %q; said %q", code, stdout.String(), want.String(), stderr.String())
	}

	if code := run([]string{fmtCommand, dir + "/..."}, &stdout, &stderr); code != exitSuccess {
		t.Errorf("formatting in place: exit %d, %s", code, stderr.String())
	}

	for _, name := range formattedFiles {
		if src, _ := os.ReadFile(filepath.Join(dir, name)); string(src) != formatted {
			t.Errorf("%s was not formatted:\n%s", name, src)
		}
	}

	for _, name := range slices.Concat(leftOutFiles, hiddenFiles) {
		if src, _ := os.ReadFile(filepath.Join(dir, name)); string(src) != unformatted {
			t.Errorf("%s was formatted", name)
		}
	}

	if code := run([]string{fmtCommand, dir}, &stdout, &stderr); code != exitSuccess {
		t.Errorf("formatting the directory: exit %d, %s", code, stderr.String())
	}

	for _, name := range leftOutFiles {
		if src, _ := os.ReadFile(filepath.Join(dir, name)); string(src) != formatted {
			t.Errorf("%s was not formatted with its directory named", name)
		}
	}

	for _, name := range hiddenFiles {
		if src, _ := os.ReadFile(filepath.Join(dir, name)); string(src) != unformatted {
			t.Errorf("%s was formatted with its directory named", name)
		}
	}

	stderr.Reset()
	if code := run([]string{fmtCommand, t.TempDir() + "/..."}, &stdout, &stderr); code != exitFailure || !strings.Contains(stderr.String(), "names no package") {
		t.Errorf("no file: exit %d, %q", code, stderr.String())
	}

	stderr.Reset()
	if code := run([]string{fmtCommand, filepath.Join(dir, "missing") + "/..."}, &stdout, &stderr); code != exitFailure || strings.Count(stderr.String(), "\n") != 1 || !strings.Contains(stderr.String(), "missing") {
		t.Errorf("a missing directory: exit %d, %q", code, stderr.String())
	}
}

// TestFmtHere formats the current directory, named as ., the directory
// above, as .., and one whose own name begins with a dot: the directory
// named is formatted whatever its name.
func TestFmtHere(t *testing.T) {
	dir := t.TempDir()
	below := filepath.Join(dir, ".config")
	write(t, filepath.Join(below, "p.snello"), unformatted)
	write(t, filepath.Join(dir, "deep", "q.snello"), unformatted)
	for _, c := range []struct {
		from, arg, want string
	}{
		{below, ".", "p.snello"},
		{below, "./...", "p.snello"},
		{filepath.Join(dir, "deep"), "..", filepath.Join("..", "deep", "q.snello")},
		{dir, ".config", filepath.Join(".config", "p.snello")},
	} {
		t.Chdir(c.from)
		var stdout, stderr bytes.Buffer
		if code := run([]string{fmtCommand, "-" + listFlag, c.arg}, &stdout, &stderr); code != exitFailure || stdout.String() != c.want+"\n" {
			t.Errorf("fmt -l %s: exit %d, printed %q, want %s; said %q", c.arg, code, stdout.String(), c.want, stderr.String())
		}
	}
}

// TestFmtLockFile passes over an editor's lock file, a link that names
// no file, whether the directory or its packages are named.
func TestFmtLockFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a link needs a privilege on Windows")
	}

	dir := t.TempDir()
	write(t, filepath.Join(dir, "p.snello"), formatted)
	if err := os.Symlink("user@host.1", filepath.Join(dir, ".#p.snello")); err != nil {
		t.Fatal(err)
	}

	for _, arg := range []string{dir, dir + "/..."} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{fmtCommand, arg}, &stdout, &stderr); code != exitSuccess || stderr.Len() != 0 {
			t.Errorf("fmt %s: exit %d, %q", arg, code, stderr.String())
		}
	}
}
