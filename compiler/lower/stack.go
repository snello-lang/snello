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

	// MapsFilesMark is the variable a program's module for Windows
	// defines when a package of the program uses os.MapFile, UsesMapFile
	// says, which the analysis of the linked program reads. On Windows a
	// read of a page of a mapped file the device fails to give is an
	// exception, whose frames the system builds on the stack the read was
	// on before any handler runs, a size no binary holds to read: every
	// task of such a program keeps a guarded stack.
	MapsFilesMark = "sn_program_maps_files"

	// mapFilePackage and mapFileName name os.MapFile, the one function
	// that maps a file.
	mapFilePackage = "os"
	mapFileName    = "MapFile"

	// ElemDropPrefix starts the name of the function a backend gives
	// the runtime to drop a key or a value of a map with, which a map's
	// remove, clear or overwrite calls, and no other function's. The
	// drop of a whole map, and of a channel's values, is code the
	// backend writes, which calls each element's drop directly.
	ElemDropPrefix = "sn_elemdrop_"

	// KeyHashPrefix and KeyEqPrefix start the names of the hash and the
	// equality of a map's key type a backend gives the runtime, in the
	// map's type.
	KeyHashPrefix = "sn_khash_"
	KeyEqPrefix   = "sn_keq_"

	// LazyInitPrefix starts the name of the initializer of a package
	// variable made on its first use, which the runtime's maker of such
	// variables calls.
	LazyInitPrefix = "sn_lazyinit_"

	// CaughtPrefix starts the name of every function the runtime runs
	// under a mark, through the pointer sn_catch is given, and no
	// other's: the call of a task started for a handle, and the adapter
	// through which testing.Catch calls its function.
	CaughtPrefix = "sn_caught_"

	// ColdPrefix starts the names a backend gives what it writes for a
	// cold region, the argument of an Err, a failure's making, which a
	// program seldom runs: the function that runs the
	// region, ColdRun, in place where the task's stack has the room it
	// needs and on the task's guarded stack otherwise, so that the depth
	// of a failure's making sizes no task's stack, and the variable of
	// what it needs, ColdNeed, which the analysis of the linked program
	// writes as it writes a spawn's bound: what the region's deepest
	// path uses, or zero for one that has no bound, which is then run
	// in place and counted whole. The prefix holds a byte no symbol of
	// the program's does, so that no function of the program's is taken
	// for one. ColdBodyPrefix and ColdMovedPrefix start the names of the
	// region's own function, ColdBody, which reads the variables it
	// uses through a block of their addresses, and of the one the
	// runtime runs on the guarded stack, ColdMoved, which calls the body
	// and puts its result in the block: prefixes of their own, so that
	// the analysis takes neither for the region's function.
	ColdPrefix      = "sn_cold$"
	ColdBodyPrefix  = "sn_body$"
	ColdMovedPrefix = "sn_moved$"

	// spawnPrefix and spawnSuffix bracket the stem of a spawn in the
	// name of the function its task runs, sn_task_sn_main$spawn1_run,
	// and boundSuffix ends the name of the variable of its bound; a
	// cold region's function and its need end the same way.
	spawnPrefix = "sn_task_"
	spawnSuffix = "_run"
	boundSuffix = "_bound"
	needSuffix  = "_need"
)

// ElemDrop returns the name of the function that drops a key or a
// value of type elem of a map, which the runtime is given.
func ElemDrop(elem types.Type) string {
	return ElemDropPrefix + Mangle(elem)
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

// UsesMapFile reports whether a package the checker recorded uses
// os.MapFile: calls it or names it as a value, in code the program
// reaches or not, which errs on the guarded stack's side alone. The
// checker records every package of the program, the standard library's
// among them, so a library that maps a file is seen however it is
// compiled.
func UsesMapFile(info *types.Info) bool {
	for _, obj := range info.Uses {
		if fn, ok := obj.(*types.Func); ok && fn.Name() == mapFileName && fn.Pkg() != nil && fn.Pkg().Path() == mapFilePackage {
			return true
		}
	}

	return false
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
	stem, ok := stemOf(name, spawnPrefix)
	if !ok {
		return "", false
	}

	return SpawnBound(stem), true
}

// ColdRun returns the name of the function that runs the cold region
// of stem, the symbol of the function the region is written in and its
// count there, sn_main$cold1, and ColdNeed the name of the variable of
// what the region needs of the stack, Unbounded until the analysis of
// the linked program writes it.
func ColdRun(stem string) string {
	return ColdPrefix + stem + spawnSuffix
}

// ColdNeed returns the name of the variable of what the cold region of
// stem needs of the stack.
func ColdNeed(stem string) string {
	return ColdPrefix + stem + needSuffix
}

// ColdBody returns the name of the cold region of stem's own function.
func ColdBody(stem string) string {
	return ColdBodyPrefix + stem
}

// ColdMoved returns the name of the function the runtime runs on the
// guarded stack for the cold region of stem.
func ColdMoved(stem string) string {
	return ColdMovedPrefix + stem
}

// NeedOf returns the name of the variable of the need of the cold
// region whose function is name, ColdNeed's, and reports whether name
// is a cold region's function, ColdRun's, at all.
func NeedOf(name string) (string, bool) {
	stem, ok := stemOf(name, ColdPrefix)
	if !ok {
		return "", false
	}

	return ColdNeed(stem), true
}

// stemOf returns the stem of the function name, between prefix and
// spawnSuffix, and whether name has that shape at all.
func stemOf(name, prefix string) (string, bool) {
	stem, ok := strings.CutPrefix(name, prefix)
	if !ok {
		return "", false
	}

	stem, ok = strings.CutSuffix(stem, spawnSuffix)
	if !ok || stem == "" {
		return "", false
	}

	return stem, true
}
