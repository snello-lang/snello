// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// regionParams returns the types of the parameters of the function f that
// src declares beside regionDecls.
func regionParams(t *testing.T, src string) []Type {
	t.Helper()
	var params []Type
	saved := checkedRegions
	checkedRegions = func(p *regionPass) {
		if p.checker.file.Name() != "test.snello" || p.sig == nil || p.sig.recv != nil {
			return
		}

		params = params[:0]
		for _, v := range p.sig.params {
			params = append(params, v.typ)
		}
	}
	defer func() { checkedRegions = saved }()

	if msgs := checkErrors(t, regionDecls+src); len(msgs) > 0 {
		t.Fatalf("%s: %v", src, msgs)
	}

	return params
}

// TestRegionCount checks how many regions each type has: one a borrow
// written, and two a declared type that holds one.
func TestRegionCount(t *testing.T) {
	tests := []struct {
		typ  string
		want int
	}{
		{"int", 0},
		{"Node", 0},
		{"ref Node", 1},
		{"ref []ref string", 2},
		{"[]mut []ref string", 2},
		{"(ref string, int, ref string)", 2},
		{"Result<ref string, Line>", 3},
		{"Line", 2},
		{"Link", 2}, // a type that reaches itself
		{"mut Link", 3},
		{"Out<int>", 0},
		{"Out<ref string>", 1},
		{"Both<ref string, mut Line>", 4},
		{"func(ref string) int", 0},
		{"map[string]int", 0},
		{"map[ref string]int", 1},
		{"map[ref string][]mut Line", 4},
		{"Out<map[int]ref string>", 1},
	}
	for _, tt := range tests {
		typ := regionParams(t, "func f(a "+tt.typ+") { print(1) }")[0]
		if got := regionCount(typ, nil); got != tt.want {
			t.Errorf("%s has %d regions, want %d", tt.typ, got, tt.want)
		}
	}
}

// TestRelate checks what a value given where a type is wanted relates:
// the regions of the first type are numbered from 0, those of the second
// after them.
func TestRelate(t *testing.T) {
	tests := []struct{ from, to, want string }{
		{"ref string", "ref string", "0>1"},
		{"mut string", "ref string", "0>1"},
		{"ref []ref string", "ref []ref string", "0>2 1>3"},           // read through: one way
		{"mut []ref string", "mut []ref string", "0>2 1>3 3>1"},       // written through: both
		{"Line", "Line", "0>2 1>3"},                                   // hold to hold, data to data
		{"Cursor", "Cursor", "0>2 1>3 3>1"},                           // its data is behind its mut borrow too
		{"mut Line", "mut Line", "0>3 1>4 2>5 4>1 5>2"},               // the whole target both ways
		{"Out<ref string>", "Out<ref string>", "0>1"},                 // an argument read
		{"mut Out<ref string>", "mut Out<ref string>", "0>2 1>3 3>1"}, // and written
		{"ref ref string", "ref string", "0>1"},                       // a ref of a ref is one borrow, of what it points at
		{"(ref string, int, ref string)", "(ref string, int, ref string)", "0>2 1>3"},
		{"map[ref string]ref string", "map[ref string]ref string", "0>2 1>3"}, // key to key, value to value
		{"mut map[ref string]int", "mut map[ref string]int", "0>2 1>3 3>1"},   // written through: both
	}
	for _, tt := range tests {
		params := regionParams(t, "func f(a "+tt.from+", b "+tt.to+") { print(1) }")
		next := region(0)
		numbered := func(typ Type) regioned {
			regions := make([]region, regionCount(typ, nil))
			for i := range regions {
				regions[i] = next
				next++
			}

			return regioned{typ: typ, regions: regions}
		}

		from, to := numbered(params[0]), numbered(params[1])
		var flows []string
		relate(from, to, func(a, b region) { flows = append(flows, fmt.Sprintf("%d>%d", a, b)) })
		slices.Sort(flows)
		if got := strings.Join(slices.Compact(flows), " "); got != tt.want {
			t.Errorf("%s given where %s is wanted relates %s, want %s", tt.from, tt.to, got, tt.want)
		}
	}
}
