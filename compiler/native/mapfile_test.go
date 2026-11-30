// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMapFile checks that a file maps to its bytes, once while it is the
// same file, again when another file is put in its place as the cache
// puts one, and that an empty file and a missing one are refused.
func TestMapFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "entry")
	if err := os.WriteFile(path, []byte("first"), 0o644); err != nil {
		t.Fatal(err)
	}

	first, err := MapFile(path)
	if err != nil || string(first) != "first" {
		t.Fatalf("MapFile: %q, %v", first, err)
	}

	again, err := MapFile(path)
	if err != nil || &again[0] != &first[0] {
		t.Error("the same file was mapped a second time")
	}

	KeepFile(path, []byte("second, longer"))
	second, err := MapFile(path)
	if err != nil || string(second) != "second, longer" {
		t.Errorf("a file put in place maps to %q, %v", second, err)
	}

	if string(first) != "first" {
		t.Errorf("the first mapping changed to %q once a file was put in its place", first)
	}

	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := MapFile(empty); err == nil {
		t.Error("an empty file was mapped")
	}

	if _, err := MapFile(filepath.Join(dir, "missing")); err == nil {
		t.Error("a missing file was mapped")
	}
}
