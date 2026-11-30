// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"os"
	"runtime"
	gcdebug "runtime/debug"
)

// startHeapGoal is the heap a command grows to before the collector
// first runs: a build of a program of a few packages allocates far less,
// so that the compiler, a process of a fraction of a second, spends
// none of it collecting, and a larger build is collected at the usual
// pace once its heap reaches the goal.
const startHeapGoal = 128 << 20

// startHeap lets the heap grow to goal before the first collection, and
// from that collection on leaves the collector as it was: a command
// that allocates less than goal never collects. GOGC or GOMEMLIMIT set
// by the developer is left to decide.
func startHeap(goal int64) {
	if os.Getenv("GOGC") != "" || os.Getenv("GOMEMLIMIT") != "" {
		return
	}

	percent := gcdebug.SetGCPercent(-1)
	limit := gcdebug.SetMemoryLimit(goal)
	afterCollection(func() {
		gcdebug.SetGCPercent(percent)
		gcdebug.SetMemoryLimit(limit)
	})
}

// afterCollection calls fn once the next collection has run: the
// finalizer of a block nothing else holds runs after the collection
// that finds it unreachable.
func afterCollection(fn func()) {
	runtime.SetFinalizer(new([32]byte), func(*[32]byte) { fn() }) // 32 bytes, past the allocator's packing of tiny blocks, so that the block is alone
}
