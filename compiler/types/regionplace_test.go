// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strings"
	"testing"
)

// regionPlaceTests are the programs of the places an operand names.
var regionPlaceTests = []regionTest{
	// A part of a tuple or a variant past the tenth is the part it is.
	{"func f() { y := \"y\".Clone(); z := \"z\"; t := (1, ref z, 3, 4, 5, 6, 7, 8, 9, 10, ref y); a, b, c, d, e, g, h, i, j, k, l := t; y = \"n\".Clone(); print(l) }", []string{"y lent, y changed"}},
	{"func f() { y := \"y\".Clone(); z := \"z\"; t := (1, ref z, 3, 4, 5, 6, 7, 8, 9, 10, ref y); a, b, c, d, e, g, h, i, j, k, l := t; y = \"n\".Clone(); print(b) }", nil},
	// What a borrow of a borrow points at is the place; a field beside it is another.
	{"func f(c mut Cursor) { t := mut c.at; c.text = \"z\"; t.text = \"y\" }", nil},
	{"func f(c mut Cursor) { t := mut c.at; c.at.text = \"z\"; t.text = \"y\" }", []string{"c.*.at.* lent, c.*.at.*.text changed"}},
}

// TestRegionPlace checks what the pass refuses by the place named.
func TestRegionPlace(t *testing.T) { runRegionTests(t, regionPlaceTests) }

// TestRegionHeldMut checks what is read out of a value that holds a mut
// borrow, and how long it lasts.
func TestRegionHeldMut(t *testing.T) {
	tests := []struct {
		src  string
		want string // in a message, "" for none
	}{
		// A mut borrow read out from behind a borrow lasts no longer than that borrow.
		{"struct C { at (mut []string)? }\nfunc f() { xs := []string{\"a\".Clone()}; c := C{at: Some(mut xs)}; d := mut c; if m := d.at { r := ref m[0]; if k := c.at { k.Clear() }; print(r) } }", "cannot move c.at: c is borrowed by r"},
		{"enum E { A(at mut []string); B }\nfunc f() { xs := []string{\"a\".Clone()}; e := A(mut xs); match mut e { A(m) => { r := ref m[0]; match mut e { A(k) => k.Clear(), B => {} }; print(r) }, B => {} } }", "cannot borrow e as mut: e is already borrowed as mut by r"},
		// One moved out of a value lasts no longer than the borrows the value holds beside it.
		{"struct K { text ref string; at mut []string }\nstruct H { at (mut []string)? }\nfunc f() { xs := []string{\"x\".Clone()}; h := H{at: None}; { s := \"a\".Clone(); k := K{text: ref s, at: mut xs}; h = H{at: Some(k.at)} }; if m := h.at { m.Push(\"y\".Clone()) } }", "cannot keep a borrow of s in h"},
		{"struct K { text ref string; at mut []string }\nfunc f() { xs := []string{\"x\".Clone()}; { s := \"a\".Clone(); k := K{text: ref s, at: mut xs}; m := k.at; print(k.text); m.Push(\"y\".Clone()) }; print(xs[0]) }", ""},
		// A borrow a loop makes again lends nothing of what it was: a cursor goes down a list.
		{"struct Node { n int; next *Node? }\nstruct List { head *Node? }\nfunc last(t mut List) { cur := mut t.head; for { match mut *cur { Some(n) => cur = mut n.next, None => break } }; *cur = None }", ""},
		{"struct Node { n int; next *Node? }\nstruct List { head *Node? }\nfunc last(t mut List) { cur := mut t.head; for { if n := mut *cur { cur = mut n.next } else { break } } }", ""},
	}
	for _, tt := range tests {
		got := checkErrors(t, "package p\n"+tt.src)
		switch {
		case tt.want == "" && len(got) > 0:
			t.Errorf("%s\n\trefused with %q", tt.src, got)
		case tt.want != "" && !strings.Contains(strings.Join(got, "\n"), tt.want):
			t.Errorf("%s\n\tgot  %q\n\twant %q", tt.src, got, tt.want)
		}
	}
}
