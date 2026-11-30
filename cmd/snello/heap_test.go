// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"math"
	"runtime"
	gcdebug "runtime/debug"
	"testing"
	"time"
)

// TestStartHeap turns the collector off below the goal, the goal the
// memory limit, and leaves it as it was once a collection has run.
func TestStartHeap(t *testing.T) {
	t.Setenv("GOGC", "")
	t.Setenv("GOMEMLIMIT", "")
	percent := gcdebug.SetGCPercent(100)
	limit := gcdebug.SetMemoryLimit(math.MaxInt64)
	defer func() {
		gcdebug.SetGCPercent(percent)
		gcdebug.SetMemoryLimit(limit)
	}()

	startHeap(startHeapGoal)
	if got := gcdebug.SetGCPercent(-1); got != -1 {
		t.Errorf("the collector runs below the goal: GOGC %d", got)
	}

	if got := gcdebug.SetMemoryLimit(-1); got != startHeapGoal {
		t.Errorf("the memory limit is %d, want the goal, %d", got, startHeapGoal)
	}

	for start := time.Now(); time.Since(start) < 5*time.Second; time.Sleep(time.Millisecond) {
		runtime.GC()
		if gcdebug.SetGCPercent(-1) == 100 {
			gcdebug.SetGCPercent(100)
			if got := gcdebug.SetMemoryLimit(-1); got != math.MaxInt64 {
				t.Errorf("after a collection the memory limit is %d, want none", got)
			}

			return
		}

		gcdebug.SetGCPercent(-1) // the reading wrote -1; the finalizer has not run yet
	}

	t.Error("the collector was not given back its own pace after a collection")
}

// TestStartHeapLeavesSettings leaves GOGC set by the developer to decide.
func TestStartHeapLeavesSettings(t *testing.T) {
	t.Setenv("GOGC", "50")
	percent := gcdebug.SetGCPercent(50)
	defer gcdebug.SetGCPercent(percent)

	startHeap(startHeapGoal)
	if got := gcdebug.SetGCPercent(50); got != 50 {
		t.Errorf("GOGC=50 was changed to %d", got)
	}
}
