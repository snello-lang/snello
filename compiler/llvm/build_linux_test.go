// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"debug/elf"
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/internal/testproc"
)

// mathLibraryName begins the name of the system's library of
// mathematics among the libraries a Linux program needs.
const mathLibraryName = "libm.so"

// TestMathLibraryNeeded holds what an optimized Linux program records
// of the system's library of mathematics: one whose code calls none of
// its functions does not name it among the libraries it needs, and so
// starts without loading it, and one that calls one names it, and runs.
func TestMathLibraryNeeded(t *testing.T) {
	for _, c := range []struct {
		name, src, want string
		needs           bool
	}{
		{"plain", "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"no mathematics\")\n}\n", "no mathematics\n", false},
		{"powers", "package main\n\nimport (\n\t\"fmt\"\n\t\"math\"\n\t\"os\"\n)\n\nfunc main() {\n\tfmt.Println(math.Pow(f64(len(os.Args)+1), 10))\n}\n", "1024\n", true},
	} {
		prog := checkProgram(t, c.name, c.src)
		bin, log, err := BuildProgram(t.TempDir(), c.name, prog, platform.Host(), false, lower.Bindings(prog.Info, prog.Libraries)...)
		if err != nil {
			t.Fatalf("%s: %v\n%s", c.name, err, log)
		}

		file, err := elf.Open(bin)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}

		needed, err := file.ImportedLibraries()
		file.Close()
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}

		if got := slices.ContainsFunc(needed, func(library string) bool { return strings.HasPrefix(library, mathLibraryName) }); got != c.needs {
			t.Errorf("%s: the program needs %v, the library of mathematics among them %v, want %v", c.name, needed, got, c.needs)
		}

		out, err := testproc.Command(bin).Output()
		if err != nil || string(out) != c.want {
			t.Errorf("%s: printed %q, %v, want %q", c.name, out, err, c.want)
		}
	}
}
