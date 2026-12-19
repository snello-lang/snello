// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package stack

import (
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/snello-lang/snello/compiler/lower"
)

const (
	// taskBase is the runtime's function a task's stack begins in: the
	// first switch to a task returns into it, and it calls the task's
	// function through a pointer.
	taskBase = "task_entry"

	// switchTask, onStack, onBoundedStack and longJump are the
	// runtime's functions that move to another stack, or back up this
	// one: the switch to another task; the call of a function on a stack
	// of its own, which a panic runs through and a call into the C
	// library from a small stack is moved by, and on Windows its form
	// that sets the stack's bounds in the thread's information block; and
	// the runtime's own long jump, on every system, which a contained
	// panic takes to the mark of the innermost catch still running, an
	// ancestor's frame on the same stack, so no deeper than a path
	// already counted.
	switchTask     = "sn_switch"
	onStack        = "sn_on_stack"
	onBoundedStack = "sn_on_stack_bounded"
	longJump       = "sn_longjmp_regs"

	// inPlace begins the name of each function the runtime calls only
	// where the stack is no small stack, as every call into the C
	// library is made: in place on a guarded stack, a thread's own or
	// the scheduler's, and from a small stack on the scheduler's, after
	// a move. So what such a function runs is counted against no task's
	// bound, as what runs after a move to another stack is not, and a
	// call into the C library anywhere else leaves its task unbounded.
	inPlace = "sn_in_place_"

	// roomRead and mover are the runtime's functions a cold region's
	// function (lower.ColdRun) runs on the task's stack beside the
	// region, counted with its frame once its need is written: its read
	// of the stack's room and the move of the region to the task's
	// guarded stack.
	roomRead = "sn_stack_room_read"
	mover    = "sn_cold_call"

	// lazyMaker is the runtime's function that calls a package
	// variable's initializer, one of those named with
	// lower.LazyInitPrefix.
	lazyMaker = "sn_lazy_make"

	// catcher is the runtime's function that runs a function under a
	// mark, through a pointer to one of those named with
	// lower.CaughtPrefix: the call of a task started for a handle, or
	// the adapter of a testing.Catch.
	catcher = "sn_catch"

	// mapPrefix starts the name of every function of the runtime's maps:
	// every call through a pointer they make, as mapHelpers' do, is of
	// a map type's key hash, key equality or element drop.
	mapPrefix = "sn_map_"

	// boundBytes is the size of the variable of a task's bound, an
	// unsigned 32-bit integer in the processor's order, little-endian
	// on both.
	boundBytes = 4

	// machoZerofill is the type of a Mach-O section the loader fills
	// with zeros, which has no bytes in the file to write over, in the
	// low byte of the section's flags.
	machoZerofill = 0x1
	machoTypeBits = 0xff

	// LinkMapFile is the name the build gives the linker's map of a
	// Windows link, beside the binary in the build's directory, which
	// Patch reads the C runtime's functions from.
	LinkMapFile = "link.map"

	// patched ends the name of the copy of the binary written beside it,
	// which replaces it once complete and, on macOS, signed.
	patched = ".bounds"

	// codesign signs the copy on macOS, which runs no binary whose
	// signature does not match it, when resign cannot hash the linker's
	// signature again: ad hoc, "-s -", as the linker signed the binary,
	// replacing the linker's, "-f".
	codesign      = "codesign"
	codesignForce = "-f"
	codesignSign  = "-s"
	codesignAdHoc = "-"
)

// contextTop is the bytes between where a task's first context is laid,
// the top of its stack or, on a small stack, below the stack's own
// words, and the stack pointer taskBase begins with, by processor: none
// on arm64, whose first switch pops the whole context the runtime lays
// there, and on x86-64 the slot of the return address the switch
// returned through.
var contextTop = map[arch]int64{arm64: 0, amd64: returnAddress}

// A places is where variables the analysis writes are in the program's
// file, by the name of the function each belongs to: the offset of the
// variable's bytes. The bound of a spawn's task is by the function the
// task runs (lower.SpawnEntry, lower.SpawnBound), and the need of a
// cold region by the function that runs it (lower.ColdRun,
// lower.ColdNeed).
type places map[string]uint64

// Patch bounds the stack of each task of the Snello program linked at
// path and writes every bound it proves into the variable of the task's
// bound, lower.SpawnBound, so that the runtime gives the task a small
// stack. It returns the bound of each spawn's task, by the name of the
// function the task runs, for a report. The binary's bytes are given
// when the caller patched them already, the trace's table, and read
// otherwise; the binary is written anew beside itself, signed again on
// macOS, and renamed over itself, once for both patches; on an error of
// the analysis it is left with every task unbounded, which is always
// safe. A program with no spawn is not read past its symbols. linkMap
// is the linker's map of a Windows link, which names the library each
// function of the binary came from: a call of a function of Microsoft's
// C runtime, linked into the program, leaves a task unbounded, as a call
// into a shared library does, and with no map, "", every function's
// code is walked, as it is on Linux and macOS.
func Patch(path string, data []byte, linkMap string) (map[string]Bound, error) {
	given := data != nil
	bounds, data, wrote, err := bound(path, data, linkMap)
	if wrote || given {
		if werr := Replace(path, data); werr != nil {
			return bounds, werr
		}
	}

	return bounds, err
}

// bound writes the bounds into data, the binary's bytes, read from
// path when none are given, with Patch's linkMap, and reports the
// bounds, the bytes, and whether any bound was written; on an error the
// bytes are as given.
func bound(path string, data []byte, linkMap string) (map[string]Bound, []byte, bool, error) {
	at, read, err := read(path, data)
	if err != nil || len(at.bounds) == 0 {
		return nil, data, false, err
	}

	data = read
	img, err := Load(path)
	if err != nil {
		return nil, data, false, err
	}

	if linkMap != "" {
		if err := img.readLinkMap(linkMap); err != nil {
			return nil, data, false, err
		}
	}

	opts := img.runtimeOptions()
	exceptions := exceptionsOnStacks(img.os, at.mapsFiles)
	bounds := make(map[string]Bound, len(at.bounds))
	wrote := false
	for entry, offset := range at.bounds {
		b := img.Bound(entry, taskBase, contextTop[img.arch], opts)
		if b.Known() && exceptions != "" {
			b = Bound{Reason: exceptions}
		}

		bounds[entry] = b
		if b.Known() && b.Bytes < lower.Unbounded {
			binary.LittleEndian.PutUint32(data[offset:], uint32(b.Bytes))
			wrote = true
		}
	}

	for run, offset := range at.needs { // a cold function no task's walk reached keeps lower.Unbounded: its calls are made in place off a small stack, on a guarded one or the main thread's
		if need, ok := opts.Needs[run]; ok && need < lower.Unbounded {
			binary.LittleEndian.PutUint32(data[offset:], uint32(need))
			wrote = true
		}
	}

	return bounds, data, wrote, nil
}

// Table returns the bound of the stack of each spawn's task of the
// program linked at path, by the name of the function the task runs,
// from the variables of the bounds as Patch left them: lower.Unbounded
// for a task with no bound. It reads no more than the binary's symbols
// and the bounds.
func Table(path string) (map[string]uint32, error) {
	at, data, err := read(path, nil)
	if err != nil {
		return nil, err
	}

	out := make(map[string]uint32, len(at.bounds))
	for entry, offset := range at.bounds {
		out[entry] = binary.LittleEndian.Uint32(data[offset:])
	}

	return out, nil
}

// Needs returns the need of each cold region of the program linked at
// path, by the name of the function that makes the call, from the
// variables of the needs as Patch left them: lower.Unbounded for a call
// no task's walk reached. It is for a test.
func Needs(path string) (map[string]uint32, error) {
	at, data, err := read(path, nil)
	if err != nil {
		return nil, err
	}

	out := make(map[string]uint32, len(at.needs))
	for run, offset := range at.needs {
		out[run] = binary.LittleEndian.Uint32(data[offset:])
	}

	return out, nil
}

// read locates the variable of each spawn's bound and of each cold
// call's need and reads the binary, whose bytes hold each, unless they
// are given.
func read(path string, data []byte) (found, []byte, error) {
	at, err := locate(path)
	if err != nil {
		return found{}, nil, err
	}

	if data == nil {
		data, err = os.ReadFile(path)
		if err != nil {
			return found{}, nil, err
		}
	}

	for _, p := range []places{at.bounds, at.needs} {
		for name, offset := range p {
			if offset+boundBytes > uint64(len(data)) {
				return found{}, nil, fmt.Errorf("%s: the variable of %s is past the end of the file", path, name)
			}
		}
	}

	return at, data, nil
}

// mapHelpers are the functions of the runtime's maps not named with
// mapPrefix that make a call through a map type's pointers.
var mapHelpers = []string{"key_hash", "find_slot"}

// runtimeOptions are what the analysis of a Snello program cannot read
// from its code: the runtime's switches of stacks, and the targets of
// the runtime's calls through the pointers the program gives it, every
// function of the binary named for each.
func (img *Image) runtimeOptions() Options {
	named := func(prefixes ...string) []string {
		var out []string
		for _, name := range img.Functions() {
			for _, p := range prefixes {
				if strings.HasPrefix(name, p) && !strings.Contains(name, cloneMark) { // a copy is called directly, never through a pointer
					out = append(out, name)
				}
			}
		}

		return out
	}

	targets := map[string][]string{lazyMaker: named(lower.LazyInitPrefix), catcher: named(lower.CaughtPrefix)}
	keys := named(lower.KeyHashPrefix, lower.KeyEqPrefix, lower.ElemDropPrefix)
	for _, name := range append(named(mapPrefix), mapHelpers...) {
		targets[img.origin(name)] = keys
	}

	return Options{Targets: targets, Switches: []string{switchTask, onStack, onBoundedStack, longJump}, InPlace: inPlace, Cold: lower.ColdPrefix, Dispatch: []string{roomRead, mover}, Needs: map[string]int64{}}
}

// A found is where the variables the analysis writes are in the
// program's file: the bounds of the spawns' tasks, by the functions
// their tasks run, and the needs of the cold regions, by the functions
// that make them (lower.ColdRun).
type found struct {
	bounds, needs places
	mapsFiles     bool // the program's module defines lower.MapsFilesMark
}

// locate finds where the variable of each spawn's bound and of each
// cold region's need is in the program's file, by the name of the
// function each belongs to.
func locate(path string) (found, error) {
	if m, err := macho.Open(path); err == nil {
		defer m.Close()
		return machoPlaces(m)
	}

	if p, err := pe.Open(path); err == nil {
		defer p.Close()
		return pePlaces(p)
	}

	e, err := elf.Open(path)
	if err != nil {
		return found{}, fmt.Errorf("%s: neither Mach-O, ELF nor PE", path)
	}

	defer e.Close()
	return elfPlaces(e)
}

// written reports whether the function name has a variable the analysis
// writes, a spawn's task its bound or a cold region's function its need.
func written(name string) bool {
	_, bound := lower.BoundOf(name)
	_, need := lower.NeedOf(name)
	return bound || need
}

// placesOf pairs each function with the variable the analysis writes
// for it, both found among a binary's symbols: functions are those of
// spawns' tasks and of cold regions the symbols name, and offset gives
// the offset in the file of a variable's bytes by its name, or reports
// that it has none.
func placesOf(functions []string, offset func(name string) (uint64, bool)) (found, error) {
	_, marked := offset(lower.MapsFilesMark)
	at := found{bounds: places{}, needs: places{}, mapsFiles: marked}
	for _, f := range functions {
		variable, ok := lower.BoundOf(f)
		into, what := at.bounds, "bound"
		if !ok {
			variable, _ = lower.NeedOf(f)
			into, what = at.needs, "need"
		}

		off, ok := offset(variable)
		if !ok {
			return found{}, fmt.Errorf("the %s of %s has no bytes in the file", what, f)
		}

		into[f] = off
	}

	return at, nil
}

func elfPlaces(e *elf.File) (found, error) {
	syms, err := e.Symbols()
	if err != nil {
		return found{}, err
	}

	var functions []string
	data := map[string]elf.Symbol{}
	for _, s := range syms {
		if written(s.Name) && elf.ST_TYPE(s.Info) == elf.STT_FUNC {
			functions = append(functions, s.Name)
		} else if elf.ST_TYPE(s.Info) == elf.STT_OBJECT {
			data[s.Name] = s
		}
	}

	return placesOf(functions, func(name string) (uint64, bool) {
		s, ok := data[name]
		if !ok || int(s.Section) >= len(e.Sections) {
			return 0, false
		}

		sec := e.Sections[s.Section]
		if sec.Type == elf.SHT_NOBITS || s.Value < sec.Addr {
			return 0, false
		}

		return sec.Offset + s.Value - sec.Addr, true
	})
}

// machoPlaces finds the bounds in a Mach-O binary, whose symbols carry
// the platform's prefix.
func machoPlaces(m *macho.File) (found, error) {
	if m.Symtab == nil {
		return found{}, errors.New("no symbols")
	}

	var functions []string
	data := map[string]macho.Symbol{}
	for _, s := range m.Symtab.Syms {
		name := strings.TrimPrefix(s.Name, symbolPrefix)
		if s.Sect == 0 {
			continue
		}

		if written(name) {
			functions = append(functions, name)
		} else {
			data[name] = s
		}
	}

	return placesOf(functions, func(name string) (uint64, bool) {
		s, ok := data[name]
		if !ok || int(s.Sect) > len(m.Sections) {
			return 0, false
		}

		sec := m.Sections[s.Sect-1]
		if sec.Flags&machoTypeBits == machoZerofill || s.Value < sec.Addr {
			return 0, false
		}

		return uint64(sec.Offset) + s.Value - sec.Addr, true
	})
}

// Replace writes data over the binary at path as replace does, for the
// trace's table, which the panic's trace package writes before the
// bounds: signed when it is a macOS binary, a Mach-O file, so that the
// program runs, whatever system it was built on.
func Replace(path string, data []byte) error {
	os_ := linux
	if len(data) >= 4 && binary.LittleEndian.Uint32(data) == macho.Magic64 {
		os_ = darwin
	}

	return replace(path, data, os_)
}

// replace writes data beside path, signs it on macOS, and renames it
// over path, so that a program never runs half written, nor, on macOS,
// from a file the system has seen with another signature.
func replace(path string, data []byte, os_ system) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}

	signed := os_ == darwin && resign(data) // its linker's signature, its pages hashed again, with no program run
	tmp := path + patched
	syscall.ForkLock.Lock() // no fork while the binary is open for writing: a child would hold it open until it execs, and an exec of the binary meanwhile fails, text file busy
	err = os.WriteFile(tmp, data, info.Mode().Perm())
	syscall.ForkLock.Unlock()
	if err != nil {
		return err
	}

	if os_ == darwin && !signed {
		if out, err := exec.Command(codesign, codesignForce, codesignSign, codesignAdHoc, tmp).CombinedOutput(); err != nil {
			os.Remove(tmp)
			return fmt.Errorf("%s: %v\n%s", codesign, err, out)
		}
	}

	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}

	return nil
}
