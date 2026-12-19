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

	for _, name := range []string{"sn_task__run", "sn_task_x", "task_x_run", "sn_task_x_run.cold", "sn_task_x_bound", "sn_main", ColdRun(stem)} {
		if got, ok := BoundOf(name); ok {
			t.Errorf("BoundOf(%q) = %q, want no spawn", name, got)
		}
	}
}

// TestColdNames names a cold region's functions and its need from the
// region's stem, reads the need's name back from the function's, and
// from no other name: not a spawn's, nor the region's other functions,
// nor a function of the program's, whose symbols hold no dollar sign.
func TestColdNames(t *testing.T) {
	const stem = "sn_net_writeSocket$cold2"
	if ColdRun(stem) != "sn_cold$sn_net_writeSocket$cold2_run" || ColdNeed(stem) != "sn_cold$sn_net_writeSocket$cold2_need" {
		t.Errorf("ColdRun and ColdNeed of %q: %q, %q", stem, ColdRun(stem), ColdNeed(stem))
	}

	if got, ok := NeedOf(ColdRun(stem)); !ok || got != ColdNeed(stem) {
		t.Errorf("NeedOf(%q) = %q, %v, want %q", ColdRun(stem), got, ok, ColdNeed(stem))
	}

	if ColdBody(stem) != "sn_body$sn_net_writeSocket$cold2" || ColdMoved(stem) != "sn_moved$sn_net_writeSocket$cold2" || strings.HasPrefix(ColdBody(stem), ColdPrefix) || strings.HasPrefix(ColdMoved(stem), ColdPrefix) {
		t.Errorf("ColdBody and ColdMoved of %q: %q, %q, want names of their own prefixes", stem, ColdBody(stem), ColdMoved(stem))
	}

	for _, name := range []string{"sn_cold$_run", "sn_cold_x_run", "sn_cold$x_need", SpawnEntry("sn_main$spawn1"), "sn_cold$x_run.isra.0", ColdBody(stem), ColdMoved(stem)} {
		if got, ok := NeedOf(name); ok {
			t.Errorf("NeedOf(%q) = %q, want no cold call", name, got)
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

// TestUsesMapFile checks that a program calling os.MapFile, or naming it
// as a value, is seen to map a file, and one that uses os otherwise is
// not.
func TestUsesMapFile(t *testing.T) {
	for _, c := range []struct {
		name, src string
		want      bool
	}{
		{"called", "package main\n\nimport \"os\"\n\nfunc main() {\n\t_ = os.MapFile(\"f\")\n}\n", true},
		{"named", "package main\n\nimport \"os\"\n\nfunc main() {\n\tmapper := os.MapFile\n\t_ = mapper\n}\n", true},
		{"none", "package main\n\nimport \"os\"\n\nfunc main() {\n\t_ = os.ReadFile(\"f\")\n}\n", false},
	} {
		_, info := checkSource(t, c.src)
		if got := UsesMapFile(info); got != c.want {
			t.Errorf("%s: UsesMapFile = %v, want %v", c.name, got, c.want)
		}
	}
}
