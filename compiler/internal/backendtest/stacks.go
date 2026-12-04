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
)

// FunctionValues are the programs a spawn of which calls a function
// value, by name, with the call: such a task keeps a guarded stack,
// unless a release build's optimizer turned the call into a direct one.
var FunctionValues = map[string]string{
	"sync":                 "Once.Do calls the function it is given",
	"catch-across-threads": "testing.Catch calls the function it is given",
	"map-task":             "Retain calls the function it is given",
	"spawn-values":         "a spawn of a function value calls it",
}

// Recursions are the programs a spawn of which drops a value of a type
// that holds itself, by name, with the type: its drop is a recursion as
// deep as the value, which the analysis must go on reporting, since a
// bound would be too small for a deep one.
var Recursions = map[string]string{
	"drop-recursion": "a Tree holds its children's Trees in a map",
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

	var lost []string
	for task, b := range table {
		if b == lower.Unbounded {
			lost = append(lost, task)
		}
	}

	slices.Sort(lost)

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
