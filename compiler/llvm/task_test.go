// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"bytes"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/internal/measure"
)

// churn makes a million channels and drops each, waits a million times
// in a select whose other case is ready before its After fires, and
// drops a thousand Ticks unread. Every channel is freed by its last
// handle, and an After or a Tick whose channel no one holds any more
// is taken out of the timers at once rather than at its deadline, so
// its memory stays flat: churnLimit bytes at the peak, where a channel
// kept past its last handle, or an After kept until its second passed,
// would hold a million blocks of about two hundred bytes. It prints
// churnOut, and a debug build of it reports no block left.
const churn = `package main

import (
	"fmt"
	"time"
)

func main() {
	sum := 0
	for i := 0; i < 1000000; i++ {
		ch := make(chan int, 1)
		in := ch.Clone()
		in <- i
		sum += <-ch ?? 0
	}

	work := make(chan int, 1)
	took := 0
	for i := 0; i < 1000000; i++ {
		work <- i
		select {
		case v := <-work:
			took += 1
		case <-time.After(time.Second):
		}
	}

	for i := 0; i < 1000; i++ {
		tick := time.Tick(time.Hour)
		_ = tick
	}

	fired := 0
	for i := 0; i < 100; i++ {
		select {
		case <-time.After(time.Microsecond):
			fired += 1
		}
	}

	fmt.Println(sum, took, fired)
}
`

// churnOut is what churn prints.
const churnOut = "499999500000 1000000 100\n"

// churnLimit is the most memory churn may hold at its peak.
const churnLimit = 64 << 20

// TestChannelsFlat runs churn and checks that its memory
// stays flat and that a debug build of it reports no block left.
func TestChannelsFlat(t *testing.T) {
	if testing.Short() {
		t.Skip("a million channels")
	}

	var printed bytes.Buffer
	res, err := measure.New(t).Run(&printed, &printed, release(t, "churn", churn))
	if err != nil {
		t.Fatalf("%v\n%s", err, printed.Bytes())
	}

	if printed.String() != churnOut {
		t.Fatalf("printed %q, want %q", printed.Bytes(), churnOut)
	}

	if res.Peak > churnLimit {
		t.Errorf("peak memory %d MB, want under %d MB: channels or timers are kept past their last handle", res.Peak>>20, churnLimit>>20)
	}

	if stdout, stderr, code := run(t, "churn", churn, true); code != 0 || stderr != "" {
		t.Errorf("debug build: exit %d\n%s%s", code, stdout, stderr)
	}
}

// tasks ranges over a channel a spawned task fills, joins a task that
// returns, and selects on a ready and an empty channel with a default.
const tasks = `package main

import "fmt"

func produce(n int, out chan<- int) {
	for i := 1; i <= n; i++ {
		out <- i
	}
}

func numbers(n int) <-chan int {
	ch := make(chan int)
	spawn produce(n, ch.Clone())
	return ch
}

func square(n int) int { return n * n }

func main() {
	sum := 0
	for v := range numbers(4) {
		sum += v
	}
	h := spawn square(7)
	got := h.Join() ?? 0
	ready := make(chan int, 1)
	ready <- 5
	select {
	case v := <-ready:
		fmt.Println("ready", v ?? 0)
	default:
		fmt.Println("default")
	}
	select {
	case v := <-ready:
		fmt.Println("again", v ?? 0)
	default:
		fmt.Println("empty")
	}
	fmt.Println(sum, got)
}
`

// TestTasks writes one entry function for each spawn, named after the
// function the spawn is written in. The corpus's tasks program runs
// spawns, sends, receives and selects.
func TestTasks(t *testing.T) {
	ir := emitSource(t, tasks)
	for _, fn := range []string{lower.SpawnEntry("sn__numbers$spawn1"), lower.SpawnEntry("sn_main$spawn1")} {
		if !strings.Contains(ir, " @"+fn+"(ptr %p)") {
			t.Errorf("no entry @%s", fn)
		}
	}
}

// TestSpawnBounds names each spawn's task and bound after the function
// the spawn is written in, and keeps every bound by its name: an
// externally initialized variable of the unbounded value, listed in
// llvm.compiler.used, so that no optimizer merges the bounds one
// function reads, as arm64's code generation does, or assumes their
// value.
func TestSpawnBounds(t *testing.T) {
	out := emitSource(t, `package main
func work(n int) int { return n }
func main() {
	a := spawn work(1)
	b := spawn work(2)
	print(a.Join() ?? 0, b.Join() ?? 0)
}`)
	for _, stem := range []string{"sn_main$spawn1", "sn_main$spawn2"} {
		bound := lower.SpawnBound(stem)
		if !strings.Contains(out, "@"+bound+" = internal externally_initialized global i32 -1") {
			t.Errorf("no externally initialized bound @%s:\n%s", bound, out)
		}

		if !strings.Contains(out, "define internal void @"+lower.SpawnEntry(stem)+"(") || !strings.Contains(out, "load volatile i32, ptr @"+bound) {
			t.Errorf("the spawn of %s does not run its task's entry and read its bound", stem)
		}
	}

	if !strings.Contains(out, "@llvm.compiler.used = appending global [2 x ptr] [ptr @"+lower.SpawnBound("sn_main$spawn1")+", ptr @"+lower.SpawnBound("sn_main$spawn2")+"]") {
		t.Errorf("the bounds are not kept by their names:\n%s", out)
	}
}
