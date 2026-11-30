// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
	"errors"
	"os"
	"sync"
)

var (
	// errEmpty is what mapping an empty file gives, which has no bytes
	// to map.
	errEmpty = errors.New("an empty file")

	// mapped holds the files MapFile mapped, by path, each with what it
	// was when mapped, so that a process maps a file once while it is
	// the same.
	mapped = struct {
		sync.Mutex
		files map[string]mapping
	}{files: map[string]mapping{}}
)

// A mapping is a file mapped and what it was when it was mapped.
type mapping struct {
	info os.FileInfo
	data []byte
}

// MapFile returns the bytes of the file at path, never to be written:
// on a Unix system mapped into memory, read-only, so that the system
// reads a page when it is touched and a build copies nothing up front;
// on Windows read whole, since a file mapped there cannot be replaced or
// removed while it is, and the cache replaces and removes its files. A
// file that is still the one mapped, the same file of the same size, is
// not mapped again; one put in its place, as the cache puts a file, is.
// A mapping is never undone, its bytes living as long as the process,
// as what is read from them may.
func MapFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	defer f.Close()
	info, err := f.Stat() // the file opened, which a rename after cannot change
	if err != nil {
		return nil, err
	}

	mapped.Lock()
	defer mapped.Unlock()
	if m, ok := mapped.files[path]; ok && os.SameFile(m.info, info) && m.info.Size() == info.Size() {
		return m.data, nil
	}

	if info.Size() == 0 {
		return nil, errEmpty
	}

	data, err := mapReadOnly(f, info.Size())
	if err != nil {
		return nil, err
	}

	mapped.files[path] = mapping{info, data}
	return data, nil
}
