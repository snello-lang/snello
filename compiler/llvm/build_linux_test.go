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
// of the system's library of mathematics: none, whether its code does
// arithmetic alone or calls the functions of package math, which are
// the library's own code in the program, so that it starts without
// loading the system's. The link names the library only as needed, for
// the C a package binds, which native's TestSystemLinkFlags holds, and
// examples/bound, whose C calls the library, builds and runs with it.
func TestMathLibraryNeeded(t *testing.T) {
	for _, c := range []struct {
		name, src, want string
		needs           bool
	}{
		{"plain", "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"no mathematics\")\n}\n", "no mathematics\n", false},
		{"powers", "package main\n\nimport (\n\t\"fmt\"\n\t\"math\"\n\t\"os\"\n)\n\nfunc main() {\n\tfmt.Println(math.Pow(f64(len(os.Args)+1), 10), math.Sin(f64(len(os.Args))))\n}\n", "1024 0.8414709848078965\n", false},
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

		if got, want := slices.ContainsFunc(needed, func(library string) bool { return strings.HasPrefix(library, mathLibraryName) }), c.needs; got != want {
			t.Errorf("%s: the program needs %v, the library of mathematics among them %v, want %v", c.name, needed, got, want)
		}

		out, err := testproc.Command(bin).Output()
		if err != nil || string(out) != c.want {
			t.Errorf("%s: printed %q, %v, want %q", c.name, out, err, c.want)
		}
	}
}
