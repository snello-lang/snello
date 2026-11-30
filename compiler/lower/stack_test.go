// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package lower

import (
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/types"
)

// TestSpawnEntry names a spawn's task entry, its bound and its body
// from the spawn's stem, and reads the bound's name back from the
// entry's, and from no other name.
func TestSpawnEntry(t *testing.T) {
	const stem = "sn_main$spawn1"
	if SpawnTask(stem) != "sn_task_sn_main$spawn1" || SpawnEntry(stem) != "sn_task_sn_main$spawn1_run" || SpawnBound(stem) != "sn_task_sn_main$spawn1_bound" || SpawnBody(stem) != CaughtPrefix+stem {
		t.Errorf("SpawnTask, SpawnEntry, SpawnBound and SpawnBody of %q: %q, %q, %q, %q", stem, SpawnTask(stem), SpawnEntry(stem), SpawnBound(stem), SpawnBody(stem))
	}

	for _, stem := range []string{stem, "sn_strconv_parse$spawn2", "sn_a_int$func1$spawn1"} {
		if got, ok := BoundOf(SpawnEntry(stem)); !ok || got != SpawnBound(stem) {
			t.Errorf("BoundOf(%q) = %q, %v, want %q", SpawnEntry(stem), got, ok, SpawnBound(stem))
		}
	}

	for _, name := range []string{"sn_task__run", "sn_task_x", "task_x_run", "sn_task_x_run.cold", "sn_task_x_bound", "sn_main"} {
		if got, ok := BoundOf(name); ok {
			t.Errorf("BoundOf(%q) = %q, want no spawn", name, got)
		}
	}
}

// TestCallbackNames checks each name of a function the runtime calls
// through a pointer carries its prefix and tells the types apart.
func TestCallbackNames(t *testing.T) {
	str, num := types.Typ[types.String], types.Typ[types.Int]
	for _, c := range []struct {
		prefix string
		name   func(types.Type) string
	}{{ElemDropPrefix, ElemDrop}, {KeyHashPrefix, KeyHash}, {KeyEqPrefix, KeyEq}} {
		if a, b := c.name(str), c.name(num); !strings.HasPrefix(a, c.prefix) || !strings.HasPrefix(b, c.prefix) || a == b {
			t.Errorf("%s: %q and %q", c.prefix, a, b)
		}
	}

	if LazyInit("sn__x") != LazyInitPrefix+"sn__x" {
		t.Errorf("LazyInit(sn__x) = %q", LazyInit("sn__x"))
	}
}
