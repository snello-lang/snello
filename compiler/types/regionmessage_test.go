// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strings"
	"testing"
)

// TestRegionStoredNames checks that a refusal of a store between two of
// the caller's variables names the value stored and then what it is
// stored in, whichever the function takes first.
func TestRegionStoredNames(t *testing.T) {
	const decls = "package p\nstruct Line { text ref string }\nstruct Cursor { at mut Line }\nstruct Keep { at (mut Line)? }\nfunc put<T>(dst mut T, v T) { *dst = v }\n"
	tests := []struct {
		src  string
		want string // what the message begins with
	}{
		{"func f(c mut Cursor, l mut Line) { c.at = l }", "cannot store a borrow of l in c: c is the caller's"},
		{"func f(l mut Line, c mut Cursor) { c.at = l }", "cannot store a borrow of l in c: c is the caller's"},
		{"func f(c mut Cursor, l mut Line) { *c = Cursor{at: l} }", "cannot store a borrow of l in c: c is the caller's"},
		{"func f(xs mut []mut Line, l mut Line) { xs.Push(l) }", "cannot store a borrow of l in xs: xs is the caller's"},
		{"func f(l mut Line, xs mut []mut Line) { xs.Push(l) }", "cannot store a borrow of l in xs: xs is the caller's"},
		{"func f(xs mut []mut Line, l mut Line) { xs[0] = l }", "cannot store a borrow of l in xs: xs is the caller's"},
		{"func (k mut Keep) Take(l mut Line) { k.at = Some(l) }", "cannot store a borrow of l in k: k is the caller's"},
		{"func f(l mut Line, s ref string) { l.text = s }", "cannot store a borrow of s in l: l is the caller's"},
		{"func f(d mut Line, v Line) { put(d, v) }", "cannot store a borrow of v in d: d is the caller's"},
	}
	for _, tt := range tests {
		if got := checkErrors(t, decls+tt.src); len(got) != 1 || !strings.Contains(got[0], tt.want) {
			t.Errorf("%s\n\tgot  %q\n\twant %q", tt.src, got, tt.want)
		}
	}
}
