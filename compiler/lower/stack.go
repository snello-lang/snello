// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package lower

import (
	"strings"

	"github.com/snello-lang/snello/compiler/types"
)

// The names below are those the analysis of a linked program reads to
// bound the stack of each task: the function each spawn's task runs and
// the variable beside it its bound is written into, and the functions
// the runtime calls through the pointers the program gives it, which
// the analysis takes, by their names, for the targets of those calls.

const (
	// Unbounded is the bound of a spawn's task, SpawnBound's, that has
	// none: the runtime gives it a large stack behind a guard page. The
	// backend writes every bound Unbounded, and the analysis of the
	// linked binary writes over it the bound it proves, in bytes, since
	// only the linked code says what a task calls. It is not zero, so
	// that the bound is data the binary's file holds for the analysis to
	// write over, not a zero the loader makes.
	Unbounded = 0xFFFFFFFF

	// ElemDropPrefix starts the name of the function a backend gives
	// the runtime to drop a key or a value of a map with, and
	// ChanDropPrefix the name of the one it gives to drop an element of a
	// channel with, and no other function's: two names, so that the
	// analysis of the linked program takes a call of the channels' drops
	// for a call of the channels' element types' alone, and not of every
	// type a map holds, which a type holding a channel would otherwise
	// make a recursion of.
	ElemDropPrefix = "sn_elemdrop_"
	ChanDropPrefix = "sn_chandrop_"

	// KeyHashPrefix and KeyEqPrefix start the names of the hash and the
	// equality of a map's key type a backend gives the runtime, in the
	// map's type.
	KeyHashPrefix = "sn_khash_"
	KeyEqPrefix   = "sn_keq_"

	// LazyInitPrefix starts the name of the initializer of a package
	// variable made on its first use, which the runtime's maker of such
	// variables calls.
	LazyInitPrefix = "sn_lazyinit_"

	// spawnPrefix and spawnSuffix bracket the stem of a spawn in the
	// name of the function its task runs, sn_task_sn_main$spawn1_run,
	// and boundSuffix ends the name of the variable of its bound.
	spawnPrefix = "sn_task_"
	spawnSuffix = "_run"
	boundSuffix = "_bound"

	// CaughtPrefix starts the name of every function the runtime runs
	// under a mark, through the pointer sn_catch is given, and no
	// other's: the call of a task started for a handle, and the adapter
	// through which testing.Catch calls its function.
	CaughtPrefix = "sn_caught_"
)

// ElemDrop returns the name of the function that drops a key or a
// value of type elem of a map, and ChanDrop that of the one that drops
// an element of type elem of a channel, which the runtime is given.
func ElemDrop(elem types.Type) string {
	return ElemDropPrefix + Mangle(elem)
}

func ChanDrop(elem types.Type) string {
	return ChanDropPrefix + Mangle(elem)
}

// KeyHash and KeyEq return the names of the hash and the equality of a
// map's key type.
func KeyHash(key types.Type) string {
	return KeyHashPrefix + Mangle(key)
}

func KeyEq(key types.Type) string {
	return KeyEqPrefix + Mangle(key)
}

// LazyInit returns the name of the initializer of the package variable
// whose symbol is name.
func LazyInit(name string) string {
	return LazyInitPrefix + name
}

// SpawnTask returns the stem of the names a backend gives what it
// writes for a spawn whose stem is stem, the symbol of the function the
// spawn is written in and its count there, sn_main$spawn1, which no
// other module's code can name: the block of the task's values, a
// spawned closure lifted to a function, and the entry.
func SpawnTask(stem string) string {
	return spawnPrefix + stem
}

// SpawnEntry returns the name of the function the task of the spawn of
// stem runs: the analysis finds the function of each bound by it.
func SpawnEntry(stem string) string {
	return SpawnTask(stem) + spawnSuffix
}

// SpawnBound returns the name of the variable holding the bound of the
// stack of the spawn of stem's task, Unbounded until the analysis of the
// linked program writes the bound it proves, which the spawn reads and
// passes to the runtime.
func SpawnBound(stem string) string {
	return SpawnTask(stem) + boundSuffix
}

// SpawnBody returns the name of the function that makes the call of
// the task of the spawn of stem under a mark, when the spawn gives a
// handle: the one the task's entry hands sn_catch.
func SpawnBody(stem string) string {
	return CaughtPrefix + stem
}

// CatchAdapter returns the name of the function through which
// testing.Catch calls a function value of signature sig under a mark.
func CatchAdapter(sig types.Type) string {
	return CaughtPrefix + "fn_" + Mangle(sig)
}

// BoundOf returns the name of the variable of the bound of the task
// whose entry is name, SpawnBound's, and reports whether name is a
// spawn's entry, SpawnEntry's, at all.
func BoundOf(name string) (string, bool) {
	stem, ok := strings.CutPrefix(name, spawnPrefix)
	if !ok {
		return "", false
	}

	stem, ok = strings.CutSuffix(stem, spawnSuffix)
	if !ok || stem == "" {
		return "", false
	}

	return SpawnBound(stem), true
}
