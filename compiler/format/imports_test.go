// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package format

import "testing"

// TestImportGroups formats imports written on one line, out of order,
// into a block of three groups, the standard library's, the module's
// own and the required, each sorted, an alias and a comment kept on
// their lines, and the comment below the imports left to the
// declaration it is above.
func TestImportGroups(t *testing.T) {
	options := stdOptions()
	options.Requires = []string{"geo"}
	in := "package p\n\nimport (\"shapes\"; \"geo/projection\"; j \"encoding/json\"; \"fmt\" // printing\n\"geo\")\n\n// F is one.\nfunc F() {}\n"
	want := "package p\n\nimport (\n\tj \"encoding/json\"\n\t\"fmt\" // printing\n\n\t\"shapes\"\n\n\t\"geo\"\n\t\"geo/projection\"\n)\n\n// F is one.\nfunc F() {}\n"
	got, err := Source("p.snello", []byte(in), options)
	if err != nil {
		t.Fatal(err)
	}

	if string(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestImportAlone keeps one import on the import line, and puts a
// path's own group alone when the others are empty.
func TestImportAlone(t *testing.T) {
	for _, c := range []formCase{
		{"one import", "package p\n\nimport (\"fmt\")\n", "package p\n\nimport \"fmt\"\n"},
		{"standard ones only", "package p\n\nimport (\"os\"; \"io\")\n", "package p\n\nimport (\n\t\"io\"\n\t\"os\"\n)\n"},
		{"no module file", "package p\n\nimport (\"geo\"; \"fmt\")\n", "package p\n\nimport (\n\t\"fmt\"\n\n\t\"geo\"\n)\n"},
	} {
		got, err := Source("p.snello", []byte(c.in), stdOptions())
		if err != nil || string(got) != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}
