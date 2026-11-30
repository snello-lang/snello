// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build unix

package native

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMapReadOnly checks that a file's mapping holds the file's bytes,
// all of them, and stays when the file is closed.
func TestMapReadOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	want := make([]byte, 3*4096+17) // past a page, ending inside one
	for i := range want {
		want[i] = byte(i)
	}

	if err := os.WriteFile(path, want, 0o644); err != nil {
		t.Fatal(err)
	}

	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}

	got, err := mapReadOnly(f, int64(len(want)))
	f.Close()
	if err != nil {
		t.Fatal(err)
	}

	if string(got) != string(want) {
		t.Errorf("the mapping holds %d bytes unlike the file's %d", len(got), len(want))
	}
}
