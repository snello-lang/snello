// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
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
// gives the linker the trimmer's rules, five days unused and a look a
// day, and GNU's the bound too; it names none for Windows, for LLVM's
// linker for ELF and with the cache off.
func TestLTOCacheFlags(t *testing.T) {
	root := filepath.Join(t.TempDir(), "a,b")
	t.Setenv(CacheEnv, root)
	flags := ltoCacheFlags(Compiler(), platform.Target{OS: platform.Darwin, Arch: platform.ARM64})
	dir := filepath.Join(root, ltoCacheDir, ltoCacheName(ltoLLVMOptions))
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

	for option, want := range map[string]string{"-prune_after_lto": "432000", "-prune_interval_lto": "86400"} {
		if i := slices.Index(flags, option); i < 0 || i+2 >= len(flags) || flags[i+2] != want {
			t.Errorf("the macOS link's flags %q do not give %s as %s", flags, option, want)
		}
	}

	if host := platform.Host(); linkerOf(Compiler(), host) == gnuLinker {
		const policy = "-plugin-opt=cache-policy=prune_after=432000s:prune_interval=86400s:cache_size_bytes=5368709120"
		if flags := ltoCacheFlags(Compiler(), host); !slices.Contains(flags, policy) {
			t.Errorf("GNU's link's flags %q do not give the policy %s", flags, policy)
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

// ltoObjects lists the optimizer's objects, every file of the directory
// a link made for them, in the order of their names, and says so when
// the optimizer wrote none.
func TestLTOObjects(t *testing.T) {
	dir := t.TempDir()
	names := []string{keptObjects + "1", keptObjects, keptObjects + "10", keptObjects + "2"}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got, err := ltoObjects(dir)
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

	if _, err := ltoObjects(t.TempDir()); err == nil {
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

// LTOFlag is ThinLTO for clang, and gcc's own for gcc, which reads no
// ThinLTO.
func TestLTOFlag(t *testing.T) {
	host := platform.Host()
	clang := filepath.Join(t.TempDir(), "clang") // named, since the system's cc is gcc on some, Alpine's among them
	if err := os.WriteFile(clang, []byte("#!/bin/sh\necho 'clang version 19.1.7'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	if got := LTOFlag(clang, host); host.OS != platform.Windows && got != toolchain.ThinLTO {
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

// TestLTOCacheName holds the link-time optimizer's cache to a name of
// the LLVM options the link gives, one the trimmer looks into, the same
// for the same options and another under other options, since LLVM's
// key for an object leaves them out.
func TestLTOCacheName(t *testing.T) {
	name := ltoCacheName(ltoLLVMOptions)
	if !strings.HasPrefix(name, ltoOptionsPrefix) {
		t.Errorf("the cache %s is not named as the trimmer looks into", name)
	}

	if again := ltoCacheName(slices.Clone(ltoLLVMOptions)); again != name {
		t.Errorf("the cache under the same options is named %s and %s", name, again)
	}

	if other := ltoCacheName([]string{importLimit}); other == name {
		t.Errorf("the cache under other options is named %s, as under these", other)
	}
}

// TestLinkOptionsFor writes each LLVM option in the words of each kind
// of linker, after -Xlinker, and gives a linker not recognised the form
// the link already gives it on its system.
func TestLinkOptionsFor(t *testing.T) {
	options := []string{importLimit, InterleavedOff}
	for _, c := range []struct {
		kind   linkerKind
		system string
		want   []string
	}{
		{appleLinker, platform.Darwin, []string{linkerArg, "-mllvm", linkerArg, importLimit, linkerArg, "-mllvm", linkerArg, InterleavedOff}},
		{gnuLinker, platform.Linux, []string{linkerArg, "-plugin-opt=" + importLimit, linkerArg, "-plugin-opt=" + InterleavedOff}},
		{elfLLD, platform.Linux, []string{linkerArg, "-plugin-opt=" + importLimit, linkerArg, "-plugin-opt=" + InterleavedOff}},
		{coffLLD, platform.Windows, []string{linkerArg, "/mllvm:" + importLimit, linkerArg, "/mllvm:" + InterleavedOff}},
		{unknownLinker, platform.Linux, []string{linkerArg, "-plugin-opt=" + importLimit, linkerArg, "-plugin-opt=" + InterleavedOff}},
		{unknownLinker, platform.Darwin, []string{linkerArg, "-mllvm", linkerArg, importLimit, linkerArg, "-mllvm", linkerArg, InterleavedOff}},
		{unknownLinker, platform.Windows, []string{linkerArg, "/mllvm:" + importLimit, linkerArg, "/mllvm:" + InterleavedOff}},
	} {
		if got := linkOptionsFor(c.kind, c.system, options); !slices.Equal(got, c.want) {
			t.Errorf("linker %d on %s: %q, want %q", c.kind, c.system, got, c.want)
		}
	}
}

// TestBuildFlagsInterleaved gives clang the vectorizer's interleaved
// accesses turned off and gcc, which has no such option, nothing.
func TestBuildFlagsInterleaved(t *testing.T) {
	host := platform.Host()
	has := func(flags []string) bool {
		i := slices.Index(flags, InterleavedOff)
		return i > 0 && flags[i-1] == "-mllvm"
	}

	for _, cc := range []string{"clang", "gcc"} {
		if _, err := CompilerID(cc); err != nil {
			continue // not on this machine
		}

		if got, want := has(BuildFlags(cc, host, false)), !IsGCC(cc); got != want {
			t.Errorf("%s's release flags give the option: %v, want %v", cc, got, want)
		}
	}
}

// TestLTOOptions gives the host's link-time optimizer the import limit
// and the vectorizer's interleaved accesses turned off, each in the
// linker's words, after -Xlinker.
func TestLTOOptions(t *testing.T) {
	host := platform.Host()
	kind := linkerOf(Compiler(), host)
	if kind == unknownLinker {
		t.Skip("no linker this test knows the words of")
	}

	flags := strings.Join(ltoOptions(Compiler(), host), " ")
	for _, option := range []string{importLimit, InterleavedOff} {
		if !strings.Contains(flags, option) {
			t.Errorf("the link's options %q do not give %s", flags, option)
		}
	}
}

// TestBackendFlags gives ThinLTO's compile of a module, where the module
// is optimized, the vectorizer's interleaved accesses turned off.
func TestBackendFlags(t *testing.T) {
	flags := backendFlags(Compiler(), platform.Host())
	if i := slices.Index(flags, InterleavedOff); i < 1 || flags[i-1] != "-mllvm" {
		t.Errorf("the module's compile is given %q, without -mllvm %s", flags, InterleavedOff)
	}
}
