// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/internal/backendtest"
	"github.com/snello-lang/snello/compiler/lower"
)

// boundCallWaitLimit is how long, in microseconds, a task woken before
// a bound C function blocks its worker may wait to run: half the second
// the function sleeps, so that a task left to wait out the call misses
// it. A machine whose cores all run other programs holds a woken thread
// back: measured at up to 3 ms in the Linux image and 10 ms under macOS
// on an Apple M1, and 200 ms on CI's Windows Server runner, whose time
// slice is twelve ticks of its clock, 187.5 ms.
const boundCallWaitLimit = 500000

// conversion writes string(r) and string(rs) as calls of the runtime's
// sn_string_from_rune and sn_string_from_runes.
func TestRuneConversions(t *testing.T) {
	body := irFunction(t, emitSource(t, `package main
func main() { var r rune = 'é'; rs := "añ".Runes(); print(string(r), string(rs)) }`), "sn_main")
	for _, want := range []string{"@sn_string_from_rune(", "@sn_string_from_runes("} {
		if !strings.Contains(body, want) {
			t.Errorf("main lacks a call of %s:\n%s", want, body)
		}
	}
}

// methodNameOf hands a derived Error() to the type's stringer and a
// derived Source() to the function giving None, so the table of a
// type used as an Error reaches both.
func TestDerivedErrorMethods(t *testing.T) {
	out := emitError(t)
	tests := []struct{ name, want string }{
		{"sn__8AppError_as_Error_Error", "call %sn_string @sn_str_AppError(ptr %p)"},
		{"sn__8AppError_as_Error_Source", "call { i1, %sn_trait } @sn_src_AppError(ptr %p)"},
		{"sn__7Wrapped_as_Error_Error", "call %sn_string @sn__7Wrapped_Error(ptr %p)"}, // a written method, as before
		{"sn__7Wrapped_as_Error_Source", "call { i1, %sn_trait } @sn__7Wrapped_Source(ptr %p)"},
	}
	for _, tt := range tests {
		if body := irFunction(t, out, tt.name); !strings.Contains(body, tt.want) {
			t.Errorf("@%s lacks %q:\n%s", tt.name, tt.want, body)
		}
	}

	if !strings.Contains(out, "@sn__7Wrapped_as_Error_tab = internal constant [3 x ptr] [ptr @sn__7Wrapped_as_Error_drop, ptr @sn__7Wrapped_as_Error_Error, ptr @sn__7Wrapped_as_Error_Source]") {
		t.Error("the Error table is not the drop, then Error, then Source")
	}
}

// TestDerivedMethodsTakeValuesAsWrittenOnesDo calls a derived method of
// a type over a string and of one over a number. The first takes the
// string's words, as a method the program wrote would, through a
// function that puts them in memory for the helper; the second takes an
// address, which is what the helper takes, and is the helper itself.
func TestDerivedMethodsTakeValuesAsWrittenOnesDo(t *testing.T) {
	out := emitSource(t, `package main
type Name string impl Clone
type Level int impl Clone
func main() { n := Name("ada".Clone()); l := Level(1); print(string(n.Clone()), int(l.Clone())) }`)
	tests := []struct{ name, want string }{
		{"sn_main", "call %sn_string @sn_clone_Name$view(%sn_string "},
		{"sn_clone_Name$view", "call %sn_string @sn_clone_Name(ptr "},
		{"sn_main", "call i64 @sn_clone_Level(ptr "},
	}
	for _, tt := range tests {
		if body := irFunction(t, out, tt.name); !strings.Contains(body, tt.want) {
			t.Errorf("@%s lacks %q:\n%s", tt.name, tt.want, body)
		}
	}

	if strings.Contains(out, "sn_clone_Level$view") {
		t.Error("a type over a number has a function for its view, which it has none of")
	}
}

// TestDerivedMethodsInGenericBodies calls the derived Clone of a
// generic type from a generic function made for two types: each instance
// calls the Clone written for its own element.
func TestDerivedMethodsInGenericBodies(t *testing.T) {
	out := emitSource(t, `package main
type List<T: Clone> []T impl Clone
func look<T: Clone>(l ref List<T>) List<T> { return l.Clone() }
func main() { print(len(look(List<int>([]int{1}))), len(look(List<string>([]string{"a".Clone()})))) }`)
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`call %sn_slice @(sn_clone_\w+\$view)`).FindAllStringSubmatch(out, -1) {
		seen[m[1]] = true
	}

	if len(seen) != 2 {
		t.Errorf("the two instances call %d Clone, want one each: %v", len(seen), seen)
	}
}

// TestBoundCallsAnnounced writes the bound example's program and finds
// every call of a C function its packages bind made through the stub
// that announces it, sn_announced_ and the function's symbol, and none
// made to the function itself.
func TestBoundCallsAnnounced(t *testing.T) {
	prog, info, libs, err := backendtest.LoadDirectory(backendtest.Examples + "/bound")
	if err != nil {
		t.Fatal(err)
	}

	exports := func(words int) (*Named, int, error) {
		packages, err := EmitPackages(Config{}, words, prog.Files, prog.Syntax, info, libs...)
		return NamedOf(packages), 0, err
	}

	module, _, err := EmitProgram(Config{}, prog.Files, prog.Syntax, info, exports, libs...)
	if err != nil {
		t.Fatal(err)
	}

	ir := string(module)
	if !strings.Contains(ir, "@sn_announced_snm_tally_open(") {
		t.Errorf("the program does not call tally's open through its stub")
	}

	for _, b := range lower.Bindings(info, libs) {
		for _, fn := range b.Funcs {
			if direct := regexp.MustCompile(`call [^\n]*@` + regexp.QuoteMeta(lower.FuncName(fn)) + `\(`).FindString(ir); direct != "" {
				t.Errorf("%s called directly, not through its stub: %s", fn.Name(), direct)
			}
		}
	}
}

// TestBoundCallHandsOnQueuedTask builds a module whose package binds a
// C function that sleeps, and has a task on every worker wake another,
// waiting on a channel, and then call it, all at once, so that no worker
// is idle: each call goes through the stub that announces it, so the
// monitor hands each worker on to a spare runner and the woken tasks run
// in microseconds on an Apple M1, and under boundCallWaitLimit on a
// machine with every core busy, where called directly they waited for
// the monitor to start a thread, after held_limit and three tries. The
// runtime's count of the calls that hurried its monitor shows the stub
// was called.
func TestBoundCallHandsOnQueuedTask(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"snello.mod": "module blocked\n\nsnello 0.1.0\n",
		"main.snello": `package main

import (
	"fmt"
	"nap"
	"os"
	"sync"
	"time"
)

func main() {
	n := os.Cores()
	arrived := sync.NewArc(sync.NewCounter(0))
	waited := make(chan i64)
	for i := 0; i < n; i++ {
		wake := make(chan time.Time)
		rx := wake.Clone()
		tx := waited.Clone()
		spawn func() {
			for t := range rx {
				tx <- time.Since(t).Microseconds()
			}
		}()

		a := arrived.Clone()
		w := wake.Clone()
		spawn func() {
			time.Sleep(20 * time.Millisecond)
			a.Get().Add(1)
			for a.Get().Load() < n {
			}

			w <- time.Now()
			nap.Sleep(1000)
		}()
	}

	longest := i64(0)
	for i := 0; i < n; i++ {
		longest = max(longest, <-waited ?? -1)
	}

	fmt.Println(longest, nap.Hurried())
}
`,
		"nap/nap.snello": "package nap\n\n// Sleep holds its thread in C for ms milliseconds.\nfunc Sleep(ms int)\n\n// Hurried returns how many times a call put the runtime's monitor into its quick looks.\nfunc Hurried() int\n",
		"nap/nap.c": `#define _POSIX_C_SOURCE 200809L // nanosleep, which a C library declares to a file that asks for POSIX's calls
#include "nap.snello.h"

#if defined(_WIN32)
#include <windows.h>
#else
#include <errno.h>
#include <time.h>
#endif

int64_t sn_sched_hurried(void); // as internal.h declares it: the runtime's count, for a test

sn_int snm_nap_Hurried(void) { return (sn_int)sn_sched_hurried(); }

void snm_nap_Sleep(sn_int ms) {
#if defined(_WIN32)
    Sleep((DWORD)ms);
#else
    struct timespec span = { (time_t)(ms / 1000), (long)(ms % 1000) * 1000000L };
    while (nanosleep(&span, &span) != 0 && errno == EINTR) { // a preemption's signal ends the sleep early
    }
#endif
}
`,
	}
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	out, _, code := runDir(t, dir, false)
	var longest, hurried int
	if _, err := fmt.Sscanf(out, "%d %d", &longest, &hurried); code != 0 || err != nil {
		t.Fatalf("the tasks woken before bound calls that sleep, on every worker: %q, exit %d; want the longest wait and the monitor's hurries", out, code)
	}

	t.Logf("the longest a woken task waited: %d us; the calls hurried the monitor %d times", longest, hurried)
	if hurried < 1 {
		t.Errorf("the bound calls hurried the monitor %d times, want at least once: they were not announced", hurried)
	}

	if longest < 0 || longest >= boundCallWaitLimit {
		t.Errorf("a task woken before a bound call that sleeps waited %d us, want under %d us, well before the call ends", longest, boundCallWaitLimit)
	}
}
