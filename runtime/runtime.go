// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package runtime holds, under c/, the C runtime every Snello program
// links against, embedded in the compiler so that a build needs nothing
// but the compiler and a C compiler. snello.c is its core, the start
// and the end of a program, panics, and what more than one file uses,
// which internal.h declares; each part of the language and the library
// has a file of its own: slice.c and sort.c, driftsort, for slices,
// string.c for strings, map.c for maps, chan.c and sync.c for channels
// and locks, rune.c for the unicode packages, and os.c, print.c, math.c,
// rand.c, time.c and testing.c for theirs, with os_windows.c in place
// of os.c on Windows. alloc.c is the allocator, unicode.c the tables of
// Unicode's properties that mkunicode.go writes, sched.c the scheduler
// that runs the tasks, libc.c every call the runtime makes into the C
// library and, on Windows, the system's libraries, none of them on a
// task's small stack, which libc.h names for the other files, memory.c
// the functions over memory and text the compiler and the runtime call,
// scope.c the scopes their cancellation and deadlines belong to,
// timer.c the timers, net.c the sockets over its poller, lookup.c the
// addresses and the names they look up,
// process.c the signals and the programs a program runs, with the
// Windows child in process_windows.c, and trace.c and tracetable.c the
// trace a panic prints and its tables. The build compiles these files
// once and keeps the objects every program links with; debug.c is the
// checking build's tracker of every block.
package runtime

//go:generate go run mkunicode.go
//go:generate go run mkpow10.go

import (
	"embed"
	"os"
	"path/filepath"
)

// TrapEnv names the variable that, set to TrapOn, has the runtime's C,
// and a package's C beside it, compiled with the undefined-behaviour
// sanitizer in trap mode: an operation C leaves undefined, a copy from
// a null pointer, a read out of alignment, a shift past a word's width,
// stops the program at a trap instruction, where a debugger finds it.
// The mode needs no library of the sanitizer's. A run of the tests by
// hand sets it; a user's build never does. trapCheck and trapMode are
// the options it adds.
const (
	TrapEnv   = "SNELLO_TRAP_UB"
	TrapOn    = "1"
	trapCheck = "-fsanitize=undefined"
	trapMode  = "-fsanitize-trap=undefined"
)

//go:embed c/snello.h c/internal.h c/system.h c/libc.h c/libc.c c/snello.c c/slice.c c/sort.c c/string.c c/map.c c/os.c c/os_windows.c c/print.c c/math.c c/rand.c c/time.c c/chan.c c/sync.c c/alloc.c c/unicode.c c/rune.c c/sched.c c/scope.c c/timer.c c/net.c c/lookup.c c/process.c c/process_windows.c c/debug.c c/testing.c c/trace.c c/tracetable.c c/cpu.c c/secret.c c/memory.c
var files embed.FS

// sources are the runtime's files a build compiles.
var sources = []string{
	"snello.c", "slice.c", "sort.c", "string.c", "map.c",
	"os.c", "os_windows.c", "print.c", "math.c", "rand.c", "time.c", "chan.c", "sync.c", "alloc.c", "unicode.c", "rune.c",
	"sched.c", "scope.c", "timer.c", "net.c", "lookup.c", "process.c", "process_windows.c", "debug.c", "testing.c", "trace.c", "tracetable.c", "cpu.c", "secret.c", "memory.c", "libc.c",
}

// TrapFlags returns the options that compile C with the sanitizer in
// trap mode when TrapEnv asks for it, and none otherwise.
func TrapFlags() []string {
	if os.Getenv(TrapEnv) != TrapOn {
		return nil
	}

	return []string{trapCheck, trapMode}
}

// Native names the runtime's files a build compiles to native code
// whatever its optimization: the tables of a panic's trace as a program
// without one has them, which the link binds and the optimizer must
// not; and the memory functions, which the code generator calls after
// link-time optimization has run, so their definitions must be native
// code the link finds, not bitcode the optimizer may drop.
var Native = map[string]bool{"tracetable.c": true, "memory.c": true}

// headers are the runtime's headers: snello.h, which a package's C
// includes too, and internal.h, which only the runtime's files do, with
// system.h and libc.h, which it includes.
var headers = []string{"snello.h", "internal.h", "system.h", "libc.h"}

// Files returns the runtime's files by name.
func Files() map[string][]byte {
	out := make(map[string][]byte)
	for _, name := range append(append([]string{}, headers...), sources...) {
		out[name], _ = files.ReadFile("c/" + name)
	}

	return out
}

// Paths returns the paths of the runtime's files a build compiles, once
// Files has been written into dir.
func Paths(dir string) []string {
	out := make([]string, len(sources))
	for i, name := range sources {
		out[i] = filepath.Join(dir, name)
	}

	return out
}
