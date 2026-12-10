// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import "testing"

// TestBitset checks the sets the two passes work in.
func TestBitset(t *testing.T) {
	s, u := make(bitset, 2), make(bitset, 2)
	s.set(3)
	s.set(70)
	if !s.has(3) || !s.has(70) || s.has(4) {
		t.Fatalf("set: got %v", s)
	}

	s.del(3)
	if s.has(3) {
		t.Fatalf("del: 3 still in %v", s)
	}

	u.set(5)
	if !u.union(s) || u.union(s) {
		t.Fatalf("union: should grow once, got %v", u)
	}

	var got []int
	u.each(func(i int) bool { got = append(got, i); return true })
	if len(got) != 2 || got[0] != 5 || got[1] != 70 {
		t.Fatalf("each: got %v, want [5 70]", got)
	}

	got = got[:0]
	u.each(func(i int) bool { got = append(got, i); return false })
	if len(got) != 1 {
		t.Fatalf("each stops when told: got %v", got)
	}
}
