// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/toolchain"
)

// The first lines each linker's --version prints, and the kind they
// name.
var linkerLines = map[string]linkerKind{
	"GNU ld (GNU Binutils for Debian) 2.44\nCopyright":   gnuLinker,
	"GNU gold (GNU Binutils 2.42) 1.16":                  gnuLinker,
	"Debian LLD 19.1.7 (compatible with GNU linkers)\n":  elfLLD,
	"Homebrew LLD 23.1.6":                                elfLLD,
	"mold 2.30.0 (compatible with GNU ld)":               unknownLinker,
	"":                                                   unknownLinker,
	"clang: error: unable to execute command: not found": unknownLinker,
}

// linkerSaying reads the kind of linker from the first line of what it
// says its version is, and passes over one it does not know.
func TestLinkerSaying(t *testing.T) {
	for out, want := range linkerLines {
		if got := linkerSaying(out); got != want {
			t.Errorf("linkerSaying(%q) = %d, want %d", out, got, want)
		}
	}
}

// linkerOf answers macOS's linker for macOS without asking, and for
// Windows and a Linux other than the host LLVM's, lld-link and lld, as
// their linkers say when asked, or none known where clang finds none.
func TestLinkerOf(t *testing.T) {
	if got := linkerOf(Compiler(), platform.Target{OS: platform.Darwin, Arch: platform.ARM64}); got != appleLinker {
		t.Errorf("linkerOf(darwin/arm64) = %d, want macOS's", got)
	}

	if got := linkerOf(Compiler(), platform.Target{OS: platform.Windows, Arch: platform.AMD64}); got != coffLLD && got != unknownLinker {
		t.Errorf("linkerOf(windows/amd64) = %d, want lld-link, or none where there is none", got)
	}

	other := platform.Target{OS: platform.Linux, Arch: platform.ARM64}
	if host := platform.Host(); host == other {
		other.Arch = platform.AMD64
	}

	if got := linkerOf(Compiler(), other); got != elfLLD && got != unknownLinker {
		t.Errorf("linkerOf(%v) = %d, want LLVM's linker, which a Linux other than the host links with, or none where there is none", other, got)
	}
}

// ltoCacheFlags names the cache in the cache directory, each option and
// path after -Xlinker, so that a comma in the path splits nothing, and
// names none for Windows, for LLVM's linker for ELF and with the cache
// off.
func TestLTOCacheFlags(t *testing.T) {
	root := filepath.Join(t.TempDir(), "a,b")
	t.Setenv(CacheEnv, root)
	flags := ltoCacheFlags(Compiler(), platform.Target{OS: platform.Darwin, Arch: platform.ARM64})
	dir := filepath.Join(root, ltoCacheDir)
	if i := slices.Index(flags, dir); i < 1 || flags[i-1] != linkerArg || flags[i-2] != "-cache_path_lto" {
		t.Errorf("the macOS link's flags %q do not name the cache %s after -Xlinker", flags, dir)
	}

	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		t.Errorf("the cache %s was not made: %v", dir, err)
	}

	for i := 0; i < len(flags); i += 2 {
		if flags[i] != linkerArg {
			t.Errorf("flag %d of %q is not -Xlinker", i, flags)
		}
	}

	if windows := ltoCacheFlags(Compiler(), platform.Target{OS: platform.Windows, Arch: platform.AMD64}); windows != nil {
		t.Errorf("Windows' link, which optimizes the program and the runtime as one, is given the cache %q", windows)
	}

	other := platform.Target{OS: platform.Linux, Arch: platform.ARM64}
	if host := platform.Host(); host == other {
		other.Arch = platform.AMD64
	}

	if flags := ltoCacheFlags(Compiler(), other); flags != nil {
		t.Errorf("LLVM's linker for ELF, which writes the optimizer's objects empty with its cache on, is given the cache %q", flags)
	}

	t.Setenv(CacheEnv, CacheOff)
	if flags := ltoCacheFlags(Compiler(), platform.Host()); flags != nil {
		t.Errorf("with the cache off, the link is given %q", flags)
	}
}

// ltoObjects lists the optimizer's objects in the order of their names:
// macOS's in their directory, the others beside the path given, the
// path itself and the path with a module's number after it, and nothing
// else in the build's directory.
func TestLTOObjects(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{keptObjects, keptObjects + "1", keptObjects + "10", keptObjects + "2", keptObjects + ".o", "linked.first", "trace.table.o"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got, err := ltoObjects(dir, platform.Target{OS: platform.Linux, Arch: platform.AMD64})
	if err != nil {
		t.Fatal(err)
	}

	want := []string{keptObjects, keptObjects + "1", keptObjects + "10", keptObjects + "2"}
	for i := range want {
		want[i] = filepath.Join(dir, want[i])
	}

	if !slices.Equal(got, want) {
		t.Errorf("ltoObjects = %q, want %q", got, want)
	}

	mac := t.TempDir()
	if err := os.Mkdir(filepath.Join(mac, keptObjects), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"1.arm64.thinlto.o", "0.arm64.thinlto.o"} {
		if err := os.WriteFile(filepath.Join(mac, keptObjects, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got, err = ltoObjects(mac, platform.Target{OS: platform.Darwin, Arch: platform.ARM64})
	if err != nil || len(got) != 2 || filepath.Base(got[0]) != "0.arm64.thinlto.o" {
		t.Errorf("ltoObjects on macOS = %q, %v", got, err)
	}

	if _, err := ltoObjects(t.TempDir(), platform.Target{OS: platform.Linux, Arch: platform.AMD64}); err == nil {
		t.Error("ltoObjects of a directory the optimizer wrote nothing into gave no error")
	}
}

// withoutLTO leaves out both kinds of link-time optimization and
// nothing else.
func TestWithoutLTO(t *testing.T) {
	args := []string{"-O2", toolchain.ThinLTO, "-g", toolchain.FullLTO}
	if got := withoutLTO(args); !slices.Equal(got, []string{"-O2", "-g"}) {
		t.Errorf("withoutLTO(%q) = %q", args, got)
	}
}

// isDigits holds a module's number: one digit or more, nothing else.
func TestIsDigits(t *testing.T) {
	for s, want := range map[string]bool{"0": true, "12": true, "": false, "1a": false, ".o": false} {
		if got := isDigits(s); got != want {
			t.Errorf("isDigits(%q) = %v, want %v", s, got, want)
		}
	}
}

// LTOFlag is ThinLTO for clang, and gcc's own for gcc, which reads no
// ThinLTO.
func TestLTOFlag(t *testing.T) {
	host := platform.Host()
	if got := LTOFlag(Compiler(), host); host.OS != platform.Windows && got != toolchain.ThinLTO {
		t.Errorf("LTOFlag(clang, %v) = %q", host, got)
	}

	gcc := filepath.Join(t.TempDir(), "gcc")
	if err := os.WriteFile(gcc, []byte("#!/bin/sh\necho 'gcc (GCC) 14.2.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	if got := LTOFlag(gcc, host); got != toolchain.FullLTO {
		t.Errorf("LTOFlag(gcc, %v) = %q, want gcc's full link-time optimization", host, got)
	}
}

// versionMajor reads a major version after its mark, and nothing where
// the mark or the digits are not there.
func TestVersionMajor(t *testing.T) {
	for _, c := range []struct{ s, mark, want string }{
		{"Debian clang version 19.1.7 (3+b1)", clangVersion, "19"},
		{"clang version 21.1.0\nTarget: x86_64-pc-windows-msvc", clangVersion, "21"},
		{"Debian LLD 19.1.7 (compatible with GNU linkers)", lldMark + " ", "19"},
		{"Homebrew LLD 23.1.6", lldMark + " ", "23"},
		{"GNU ld (GNU Binutils for Debian) 2.44", lldMark + " ", ""},
		{"clang version x", clangVersion, ""},
	} {
		if got := versionMajor(c.s, c.mark); got != c.want {
			t.Errorf("versionMajor(%q, %q) = %q, want %q", c.s, c.mark, got, c.want)
		}
	}
}

// commonDir is the deepest directory every path is in, ending in a
// separator, and the root at most.
func TestCommonDir(t *testing.T) {
	sep := string(filepath.Separator)
	for _, c := range []struct {
		paths []string
		want  string
	}{
		{[]string{filepath.Join(sep, "a", "b", "x.o"), filepath.Join(sep, "a", "b", "y.o")}, filepath.Join(sep, "a", "b") + sep},
		{[]string{filepath.Join(sep, "a", "b", "x.o"), filepath.Join(sep, "a", "c", "y.o")}, filepath.Join(sep, "a") + sep},
		{[]string{filepath.Join(sep, "a", "x.o"), filepath.Join(sep, "b", "y.o")}, sep},
		{[]string{filepath.Join(sep, "ab", "x.o"), filepath.Join(sep, "a", "y.o")}, sep},
	} {
		if got := commonDir(c.paths); got != c.want {
			t.Errorf("commonDir(%q) = %q, want %q", c.paths, got, c.want)
		}
	}
}

// thinEntry knows the build's own entries in the cache of ThinLTO's
// objects, a key's object and one being made, and passes over the
// linkers' own and anything else.
func TestThinEntry(t *testing.T) {
	for name, want := range map[string]bool{
		"0123456789abcdef0123456789abcdef.o":                 true,
		thinNew + "12345.o":                                  true,
		"llvmcache-0638E3F50310D0F560C758560ED0DBD33CDC14F5": false,
		trimThinMark:                         false,
		"0123456789abcdef0123456789abcdeg.o": false,
		"0123.o":                             false,
	} {
		if got := thinEntry(name); got != want {
			t.Errorf("thinEntry(%q) = %v, want %v", name, got, want)
		}
	}
}
