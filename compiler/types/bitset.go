// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import "math/bits"

// A bitset is a set of small integers.
type bitset []uint64

func (s bitset) has(i int) bool { return s[i/64]&(1<<(i%64)) != 0 }

func (s bitset) set(i int) { s[i/64] |= 1 << (i % 64) }

func (s bitset) del(i int) { s[i/64] &^= 1 << (i % 64) }

// union adds t to s and reports whether s grew.
func (s bitset) union(t bitset) bool {
	grew := false
	for i, w := range t {
		if s[i]|w != s[i] {
			s[i] |= w
			grew = true
		}
	}

	return grew
}

// intersect leaves in s what is in t too, and reports whether s shrank.
func (s bitset) intersect(t bitset) bool {
	shrank := false
	for i, w := range t {
		if s[i]&w != s[i] {
			s[i] &= w
			shrank = true
		}
	}

	return shrank
}

// each calls f for every member, in order.
func (s bitset) each(f func(int) bool) {
	for i, w := range s {
		for w != 0 {
			j := bits.TrailingZeros64(w)
			if !f(i*64 + j) {
				return
			}

			w &^= 1 << j
		}
	}
}
