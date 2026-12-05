// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"strings"
	"testing"
)

// atomicSrc holds the four forms of sync.Atomic<T>: a bool and a
// fieldless enum, word forms; a string, a lock form; and a Counter.
const atomicSrc = `package main

import "sync"

enum State impl Eq, Clone {
	Idle
	Busy
}

var flag = sync.NewAtomic(false)
var hits = sync.NewCounter(0)
var state = sync.NewAtomic(Idle)
var name = sync.NewAtomic("idle".Clone())
var ratio = sync.NewAtomic(0.5)

func main() {
	flag.Store(true)
	hits.Add(1)
	_ = state.CompareAndSwap(ref Idle, Busy)
	_ = state.Swap(Idle)
	name.Store("busy".Clone())
	_ = ratio.CompareAndSwap(ref 0.5, 1.5)
	print(flag.Load(), hits.Load(), name.Load(), ratio.Load())
}
`

// TestAtomicWord checks that an atomic is exactly its value, that a
// word form is one atomic instruction on its representation with no
// lock, and that a lock form takes the slot's lock and no instruction.
func TestAtomicWord(t *testing.T) {
	out := emitSource(t, atomicSrc)
	for _, want := range []string{
		"%sn_g14sn_sync_Atomic_bool = type { i1, [0 x i8] }", // one byte: the marker field pads nothing
		"%sn_g14sn_sync_Atomic_int = type { i64, [0 x i8] }",
		"%sn_sync_Counter = type { %sn_g14sn_sync_Atomic_int }",
		"load atomic i8, ptr ", "store atomic i8 ", // a bool as a byte
		"atomicrmw add ptr ",                  // Counter.Add
		"cmpxchg ptr ", "atomicrmw xchg ptr ", // the enum's compare-and-swap and swap, on its tag
		"seq_cst", "@sn_sync_lockAt(ptr ", "@sn_sync_unlockAt(ptr ",
		"bitcast double ", "bitcast i64 ", // a float as its bits
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the IR lacks %q", want)
		}
	}

	for _, word := range []string{"sn_sn_g14sn_sync_Atomic_bool_Load", "sn_sn_g14sn_sync_Atomic_5State_CompareAndSwap", "sn_sn_g14sn_sync_Atomic_5State_Swap", "sn_sn_g14sn_sync_Atomic_f64_Load", "sn_sn_g14sn_sync_Atomic_f64_CompareAndSwap"} {
		body := irFunction(t, out, word)
		instruction := strings.Contains(body, "load atomic") || strings.Contains(body, "store atomic") || strings.Contains(body, "atomicrmw") || strings.Contains(body, "cmpxchg")
		if strings.Contains(body, "sn_sync_lockAt") || !instruction {
			t.Errorf("%s is not one atomic instruction without a lock:\n%s", word, body)
		}
	}

	locked := irFunction(t, out, "sn_sn_g14sn_sync_Atomic_string_Load")
	if !strings.Contains(locked, "sn_sync_lockAt") || !strings.Contains(locked, "sn_sync_unlockAt") || strings.Contains(locked, "load atomic") {
		t.Errorf("the string's Load does not take and give back the slot's lock around a plain read:\n%s", locked)
	}

	if strings.Contains(out, "sn_alloc") && strings.Contains(irFunction(t, out, "sn_sync_NewAtomic_string"), "sn_alloc") {
		t.Error("NewAtomic allocates")
	}
}
