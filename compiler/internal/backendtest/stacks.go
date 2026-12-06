// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package backendtest

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/stack"
)

const (
	// functionValue begins the analysis's reason for a task that calls a
	// function value, through a pointer whose targets it does not know,
	// and recursion its reason for a task that runs a recursion.
	functionValue = "a call through a pointer"
	recursion     = "a recursion through"

	// windows names Windows, as runtime.GOOS does.
	windows = "windows"

	// smallestStack is the runtime's smallest class of a task's stack,
	// sched.c's small_least: what a task that holds what its own code
	// uses, and none of the C library's large frames, fits in.
	smallestStack = 2 << 10
)

// FunctionValues are the programs a spawn of which calls a function
// value, by name, with the call: such a task keeps a guarded stack,
// unless a release build's optimizer turned the call into a direct one.
var FunctionValues = map[string]string{
	"sync":                 "Once.Do calls the function it is given",
	"catch-across-threads": "testing.Catch calls the function it is given",
	"map-task":             "Retain calls the function it is given",
	"spawn-values":         "a spawn of a function value calls it",
	"sharded":              "NewSharded calls the function it is given, making a package variable on its first use",
}

// Recursions are the programs a spawn of which drops a value of a type
// that holds itself, by name, with the type: its drop is a recursion as
// deep as the value, which the analysis must go on reporting, since a
// bound would be too small for a deep one.
var Recursions = map[string]string{
	"drop-recursion": "a Tree holds its children's Trees in a map",
}

// Recursing are the programs no spawn of which may be bounded, by name,
// with what they hold: each task runs a recursion, which a bound would
// count as a frame, under a name the analysis takes for the runtime's.
var Recursing = map[string]string{
	"method-names":        "methods of the program's types named as the runtime's functions would be, each a recursion",
	"method-names-shared": "a method of the program's type named as the runtime's own function is, a recursion",
}

// Smallest are the programs every spawn of which must fit the smallest
// stack, by name, with what the task does: a task the analysis bounds
// above it costs every idle one of its kind a larger stack.
var Smallest = map[string]string{
	"net-idle": "a connection's task waits on a read and answers it, as a server's does",
}

// ColdNeeds are the programs whose cold regions' needs the analysis is
// held to, by name: for each, by the function that runs the region
// (lower.ColdRun's stem), whether the region is given a need, since its
// path has a bound, or none, zero.
var ColdNeeds = map[string]map[string]bool{
	"cold-calls": {
		"sn__open$cold1":    true, // Reason.Text, whose making allocates
		"sn__failing$cold1": true, // blow, which panics
		"sn__awaited$cold1": true, // receive, which parks until another task sends: on the guarded stack, the task's own
	},
}

// Cold fails t for each cold region of the program name built at bin,
// one of the ColdNeeds, whose need is not as the table says: a region
// given none that the table gives one, or the reverse; a need given is
// held under the smallest stack in an optimized build, release, as the
// frames of a failure's making are, an unoptimized build's frames being
// larger. A platform whose C library's stacks are not measured is not
// checked, as Bounded does not check it: every region runs in place
// there.
func Cold(t *testing.T, name, bin string, release bool) {
	t.Helper()
	calls, ok := ColdNeeds[name]
	if !ok || !stack.Measured(runtime.GOOS, runtime.GOARCH) {
		return
	}

	needs, err := stack.Needs(bin)
	if err != nil {
		t.Errorf("the needs of %s: %v", bin, err)
		return
	}

	for stem, given := range calls {
		need, ok := needs[lower.ColdRun(stem)]
		switch {
		case !ok:
			t.Errorf("%s has no cold region %s", name, stem)
		case given && (need == 0 || need == lower.Unbounded || release && need > smallestStack):
			t.Errorf("%s's cold region %s needs %d, want a need under the smallest stack of %d", name, stem, need, smallestStack)
		case !given && need != 0:
			t.Errorf("%s's cold region %s needs %d, want none", name, stem, need)
		}
	}
}

// Small fails t for each spawn of the program name built at bin, one of
// the Smallest, whose task's bound is past the smallest stack, naming
// the bound. It is for an optimized build, whose frames a program's
// stack is sized to; a platform whose C library's stacks are not
// measured is not checked, as Bounded does not check it, nor is
// Windows, whose own calls on a socket, a read and a close, take the
// smallest stack whole by themselves.
func Small(t *testing.T, name, bin string) {
	t.Helper()
	if _, ok := Smallest[name]; !ok || !stack.Measured(runtime.GOOS, runtime.GOARCH) || runtime.GOOS == windows {
		return
	}

	table, err := stack.Table(bin)
	if err != nil {
		t.Errorf("the bounds of %s: %v", bin, err)
		return
	}

	if len(table) == 0 {
		t.Errorf("%s has no spawn to hold to the smallest stack", name)
	}

	for task, b := range table {
		if b != lower.Unbounded && b > smallestStack { // a task with no bound is Bounded's to report
			t.Errorf("%s's task %s is bounded at %d bytes, past the smallest stack of %d", name, task, b, smallestStack)
		}
	}
}

// Bounded fails t for each spawn of the program name built at bin whose
// task the analysis of the linked program left without a bound of its
// stack, naming the analysis's reason: such a task runs on a guarded
// stack, which costs a spawn two system calls and nothing a program
// prints shows, so a change that loses a bound fails here instead. A
// spawn the linker removed has no task to bound, one of the
// FunctionValues programs may call a function value, and one of the
// Recursions programs must keep the recursion its type's drop is. A binary of a
// platform whose C library's stacks are not measured is not checked:
// every task of its programs runs on a guarded stack.
func Bounded(t *testing.T, name, bin string) {
	t.Helper()
	if !stack.Measured(runtime.GOOS, runtime.GOARCH) {
		return
	}

	table, err := stack.Table(bin)
	if err != nil {
		t.Errorf("the bounds of %s: %v", bin, err)
		return
	}

	var lost, bounded []string
	for task, b := range table {
		if b == lower.Unbounded {
			lost = append(lost, task)
		} else {
			bounded = append(bounded, task)
		}
	}

	slices.Sort(lost)
	if _, ok := Recursing[name]; ok {
		slices.Sort(bounded)
		if len(bounded) > 0 {
			t.Errorf("%s's spawns %v are bounded, though each runs a recursion", name, bounded)
		}

		return
	}

	if len(lost) == 0 {
		if why, ok := Recursions[name]; ok {
			t.Errorf("%s's spawns are all bounded, though %s: "+
				"the analysis no longer sees the recursion of its drop", name, why)
		}

		return
	}

	bounds, err := stack.Patch(bin, nil, linkMapOf(bin)) // the analysis again, for its reasons, as the build ran it
	if err != nil || len(bounds) != len(table) {
		t.Errorf("spawns %v of %s have no bound: %v", lost, bin, err)
		return
	}

	var reasons []string
	for _, task := range lost {
		reasons = append(reasons, bounds[task].Reason)
	}

	if why := unexpected(name, lost, reasons); len(why) > 0 {
		t.Errorf("%s has spawns with no bound of their stacks:\n%s", bin, strings.Join(why, "\n"))
	}
}

// linkMapOf returns the linker's map the build of bin wrote beside it,
// on Windows, or "" where there is none.
func linkMapOf(bin string) string {
	path := filepath.Join(filepath.Dir(bin), stack.LinkMapFile)
	if _, err := os.Stat(path); err != nil {
		return ""
	}

	return path
}

// unexpected returns, of the spawns' tasks lost of program name, by the
// names of their functions, with the analysis's reasons, those a change
// lost: not a call of a function value in one of the FunctionValues,
// nor a recursion in one of the Recursions.
func unexpected(name string, lost []string, reasons []string) []string {
	_, calls := FunctionValues[name]
	_, recurs := Recursions[name]
	var why []string
	for i, task := range lost {
		allowed := (calls && strings.HasPrefix(reasons[i], functionValue)) || (recurs && strings.HasPrefix(reasons[i], recursion))
		if !allowed {
			why = append(why, task+": "+reasons[i])
		}
	}

	return why
}
