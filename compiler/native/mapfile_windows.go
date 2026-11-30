// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
	"io"
	"os"
)

// mapReadOnly reads the size bytes of f whole: a file mapped on Windows
// cannot be renamed over or removed while the mapping lasts, which a
// mapping never undone would make of every cache entry read.
func mapReadOnly(f *os.File, size int64) ([]byte, error) {
	data := make([]byte, size)
	if _, err := io.ReadFull(f, data); err != nil {
		return nil, err
	}

	return data, nil
}
