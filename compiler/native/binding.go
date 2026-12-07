// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
	"os"
	"path/filepath"

	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/platform"
)

const (
	mathLibrary = "-lm"        // the C library's mathematics, a library of its own on Linux
	bindNow     = "-Wl,-z,now" // binds every import as the program starts

	// ifNeeded and asBefore go around a library a Linux link names: the
	// program is recorded as needing the library only when its code
	// names a symbol of it, and the libraries after are linked as they
	// were.
	ifNeeded = "-Wl,--push-state,--as-needed"
	asBefore = "-Wl,--pop-state"
)

// windowsCLibrary are the libraries a link line may name that are
// parts of the C library on Windows, whose Universal CRT holds the C
// library and its mathematics in one, which every program links: a
// link of either asks for nothing more there.
var windowsCLibrary = map[string]bool{"c": true, "m": true}

// BindingSources writes the C side of every binding under dir, each
// in a directory of its own named by its symbol prefix, with the header
// Header writes beside its files, and returns the paths of the .c files
// to compile, in order. The .h files a package brings are copied too,
// for its .c files to include.
func BindingSources(dir string, bindings []lower.Binding) ([]string, error) {
	var srcs []string
	for _, b := range bindings {
		if len(b.Files) == 0 {
			continue // a package with a link line and no C of its own
		}

		sub := filepath.Join(dir, b.Prefix)
		if err := os.MkdirAll(sub, 0o755); err != nil {
			return nil, err
		}

		if err := os.WriteFile(filepath.Join(sub, b.Header), Header(b), 0o644); err != nil {
			return nil, err
		}

		announcers := filepath.Join(sub, AnnouncersFile(b))
		if err := os.WriteFile(announcers, Announcers(b), 0o644); err != nil {
			return nil, err
		}

		srcs = append(srcs, announcers)

		for _, file := range b.Files {
			data, err := os.ReadFile(file)
			if err != nil {
				return nil, err
			}

			dst := filepath.Join(sub, filepath.Base(file))
			if err := os.WriteFile(dst, data, 0o644); err != nil {
				return nil, err
			}

			if filepath.Ext(dst) == ".c" {
				srcs = append(srcs, dst)
			}
		}
	}

	return srcs, nil
}

// SystemLinkFlags returns what the link of every program ends with: the
// C library's mathematics, and on Linux the binding of every function
// the program imports as it starts, not at its first call, so that no
// call runs the dynamic linker's resolver on a task's stack, which the
// bound of the stack a task can use does not count. macOS and Windows
// bind every import as the program starts already, and Windows has the
// mathematics in the C library itself, so a Windows link ends with
// nothing. On Linux the mathematics are a library of their own, which a
// program is recorded as needing only when what is linked into it
// names one of its symbols: an optimized build, which leaves out the
// runtime's code nothing reaches, then needs it when the program's
// code calls it, and a debug build, which links the runtime's own
// mathematics whole, needs it always. A library a program loads
// without calling costs it the pages the dynamic linker reads to find
// that it holds none of the program's symbols, 128 KB of a small
// program's resident memory, and the time to map and search it as the
// program starts. t is the target linked for.
func SystemLinkFlags(t platform.Target) []string {
	if t.OS == platform.Windows {
		return nil // the C library's mathematics are in the Universal CRT, which every program links
	}

	if t.OS == platform.Linux {
		return []string{ifNeeded, mathLibrary, asBefore, bindNow}
	}

	return []string{mathLibrary}
}

// LinkFlags returns the -l flags of the system libraries the bindings
// name, for the link of the program for t: none for a part of the C
// library on a system where it is no library of its own, so that a
// module's link m links on every system.
func LinkFlags(t platform.Target, bindings []lower.Binding) []string {
	var flags []string
	for _, l := range lower.Links(bindings) {
		if t.OS == platform.Windows && windowsCLibrary[l] {
			continue
		}

		flags = append(flags, "-l"+l)
	}

	return flags
}
