// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package backendtest

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestUnexpected(t *testing.T) {
	pointer := functionValue + " in sn_task_sn_main$spawn2_run"
	recursion := "a recursion through walk"
	for _, c := range []struct {
		name    string
		reasons []string
		want    string
	}{
		{"any", []string{pointer}, "task0: " + pointer},
		{"sync", []string{pointer}, ""},
		{"sync", []string{recursion, pointer}, "task0: " + recursion},
	} {
		lost := make([]string, len(c.reasons))
		for i := range lost {
			lost[i] = "task" + strconv.Itoa(i)
		}

		if got := strings.Join(unexpected(c.name, lost, c.reasons), "\n"); got != c.want {
			t.Errorf("%s %q: got %q, want %q", c.name, c.reasons, got, c.want)
		}
	}
}

func TestFunctionValues(t *testing.T) {
	for name, why := range FunctionValues {
		if why == "" {
			t.Errorf("%s: no call named", name)
		}
	}
}

func TestSmallest(t *testing.T) {
	for name, why := range Smallest {
		if why == "" {
			t.Errorf("%s: no task named", name)
		}

		if _, err := os.Stat(filepath.Join("testdata", name+".snello")); err != nil {
			t.Errorf("%s: no program of the name: %v", name, err)
		}
	}
}

func TestColdNeeds(t *testing.T) {
	for name, calls := range ColdNeeds {
		if len(calls) == 0 {
			t.Errorf("%s: no cold call named", name)
		}

		if _, err := os.Stat(filepath.Join("testdata", name+".snello")); err != nil {
			t.Errorf("%s: no program of the name: %v", name, err)
		}
	}
}

func TestRecursing(t *testing.T) {
	for name, why := range Recursing {
		if why == "" {
			t.Errorf("%s: no recursion named", name)
		}

		if _, err := os.Stat(filepath.Join("testdata", name+".snello")); err != nil {
			t.Errorf("%s: no program of the name: %v", name, err)
		}
	}
}
