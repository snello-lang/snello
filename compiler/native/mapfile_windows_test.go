// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMapReadOnly checks that a file is read whole, and that once read
// it can be renamed over and removed, as the cache does to its files.
func TestMapReadOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	want := []byte("the bytes of the file")
	if err := os.WriteFile(path, want, 0o644); err != nil {
		t.Fatal(err)
	}

	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}

	got, err := mapReadOnly(f, int64(len(want)))
	f.Close()
	if err != nil || string(got) != string(want) {
		t.Fatalf("read %q, %v; want %q", got, err, want)
	}

	other := filepath.Join(dir, "other")
	if err := os.WriteFile(other, []byte("another"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.Rename(other, path); err != nil {
		t.Errorf("a file read could not be renamed over: %v", err)
	}

	if err := os.Remove(path); err != nil {
		t.Errorf("a file read could not be removed: %v", err)
	}
}
