// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/snello-lang/snello/compiler/internal/backendtest"
	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/platform"
)

// TestBindingSources writes the C side of the bound example's bindings:
// tally's directory holds the header Header writes, the stubs
// Announcers writes and a copy of its C,
// the paths returned are the .c files written, and a binding with no C
// of its own writes nothing.
func TestBindingSources(t *testing.T) {
	bindings, tally := boundBindings(t)
	dir := t.TempDir()
	srcs, err := BindingSources(dir, append(bindings, lower.Binding{Prefix: "snm_linked", Links: []string{"m"}}))
	if err != nil {
		t.Fatal(err)
	}

	sub := filepath.Join(dir, tally.Prefix)
	if header, err := os.ReadFile(filepath.Join(sub, tally.Header)); err != nil || !bytes.Equal(header, Header(tally)) {
		t.Errorf("%s is not Header's: %v", tally.Header, err)
	}

	written := filepath.Join(sub, "tally.c")
	if !slices.Contains(srcs, written) {
		t.Errorf("sources %v lack %s", srcs, written)
	}

	stubs := filepath.Join(sub, AnnouncersFile(tally))
	if data, err := os.ReadFile(stubs); err != nil || !bytes.Equal(data, Announcers(tally)) || !slices.Contains(srcs, stubs) {
		t.Errorf("the stubs %s are not Announcers' or not among the sources %v: %v", stubs, srcs, err)
	}

	for _, src := range srcs {
		if filepath.Ext(src) != ".c" {
			t.Errorf("source %s is not a .c file", src)
		}
	}

	if _, err := os.Stat(filepath.Join(dir, "snm_linked")); !os.IsNotExist(err) {
		t.Errorf("a binding with no C wrote a directory: %v", err)
	}
}

// TestLinkFlags names each library the bound example's module links
// once for its two packages, and none on Windows, whose C library holds
// the mathematics.
func TestLinkFlags(t *testing.T) {
	bindings, tally := boundBindings(t)
	if len(tally.Links) != 1 || tally.Links[0] != "m" {
		t.Fatalf("tally links %v, want its module's m", tally.Links)
	}

	linux := platform.Target{OS: platform.Linux, Arch: platform.AMD64}
	if flags := LinkFlags(linux, bindings); len(flags) != 1 || flags[0] != "-lm" {
		t.Errorf("link flags %v, want -lm once for the two packages of one module", flags)
	}

	windows := platform.Target{OS: platform.Windows, Arch: platform.AMD64}
	if flags := LinkFlags(windows, bindings); len(flags) != 0 {
		t.Errorf("link flags for Windows %v, want none: its C library holds the mathematics", flags)
	}
}

// TestSystemLinkFlags checks that every link but Windows' names the
// mathematics, that Linux's names them as a library the program needs
// only when its code calls them, and that Linux's binds every import as
// the program starts, where the system would wait for its first call,
// for every target.
func TestSystemLinkFlags(t *testing.T) {
	for _, target := range platform.Targets() {
		flags := SystemLinkFlags(target)
		if math := slices.Contains(flags, mathLibrary); math != (target.OS != platform.Windows) {
			t.Errorf("%s: flags %v: %s is for every system but Windows", target, flags, mathLibrary)
		}

		at := slices.Index(flags, mathLibrary)
		needed := at > 0 && at+1 < len(flags) && flags[at-1] == ifNeeded && flags[at+1] == asBefore
		if needed != (target.OS == platform.Linux) {
			t.Errorf("%s: flags %v: %s goes between %s and %s on Linux alone", target, flags, mathLibrary, ifNeeded, asBefore)
		}

		if now := slices.Contains(flags, bindNow); now != (target.OS == platform.Linux) {
			t.Errorf("%s: flags %v: %s is for Linux alone", target, flags, bindNow)
		}
	}
}

// boundBindings returns the bindings of the bound example and its tally
// package's among them.
func boundBindings(t *testing.T) ([]lower.Binding, lower.Binding) {
	t.Helper()
	_, info, libs, err := backendtest.LoadDirectory(backendtest.Examples + "/bound")
	if err != nil {
		t.Fatal(err)
	}

	bindings := lower.Bindings(info, libs)
	for _, b := range bindings {
		if b.Path == "tally" {
			if b.Prefix != "snm_tally" || b.Header != "tally.snello.h" {
				t.Fatalf("tally's binding is %+v, want prefix snm_tally and header tally.snello.h", b)
			}

			return bindings, b
		}
	}

	t.Fatalf("bindings %+v lack tally", bindings)
	return nil, lower.Binding{}
}
