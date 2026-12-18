// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package stack

import (
	"bufio"
	"debug/pe"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

// importSlotPrefix starts the name of the slot of the table of imports
// a PE binary calls an imported function through, the linker's
// __imp_HeapAlloc for HeapAlloc.
const importSlotPrefix = "__imp_"

// cRuntimeLibraries are the libraries of Microsoft's C runtime, as the
// linker's map names the library a symbol came from: the Universal CRT,
// the static C runtime's start and vcruntime, which every program links.
var cRuntimeLibraries = []string{"libucrt", "libcmt", "libvcruntime"}

// mapSymbol is a symbol's line of the linker's map: its section and
// offset, its name, its address, the map's flags for a function or an
// inline one, and where it came from, a library and its object,
// "libucrt:...\\free.obj", or an object of the program's own.
var mapSymbol = regexp.MustCompile(`^\s*[0-9a-fA-F]{4}:[0-9a-fA-F]{8}\s+(\S+)\s+[0-9a-fA-F]{16}\s+(?:[fi]\s+)*(.+)$`)

// loadPE reads what Load needs of a PE binary: its processor, and the
// slots of its table of imports, by their addresses, each with the
// function it holds.
func loadPE(path string, f *pe.File, img *Image) error {
	img.os = windows
	switch f.Machine {
	case pe.IMAGE_FILE_MACHINE_AMD64:
		img.arch = amd64
	case pe.IMAGE_FILE_MACHINE_ARM64:
		img.arch = arm64
	default:
		return fmt.Errorf("%s: unsupported processor %#x", path, f.Machine)
	}

	h, ok := f.OptionalHeader.(*pe.OptionalHeader64)
	if !ok {
		return fmt.Errorf("%s: not a 64-bit PE binary", path)
	}

	img.slots = map[uint64]string{}
	for _, s := range f.Symbols {
		name, ok := strings.CutPrefix(s.Name, importSlotPrefix)
		if !ok || s.SectionNumber <= 0 || int(s.SectionNumber) > len(f.Sections) {
			continue
		}

		img.slots[h.ImageBase+uint64(f.Sections[s.SectionNumber-1].VirtualAddress)+uint64(s.Value)] = name
	}

	return nil
}

// readLinkMap reads the linker's map of the binary at path, which names
// the library and the object each symbol came from, and marks the
// functions that came from Microsoft's C runtime and from nothing else:
// those a call of leaves a task unbounded, and no other, so that a
// function of the program's own named as one of the runtime's, one the
// link takes over the runtime's or a static one beside it, which the
// map lists too, is walked as the program's code. The stack probe is
// not marked: the compiler calls it for every frame larger than a page,
// the runtime's own and the program's, and its code, a few instructions
// over the stack pointer, is in the binary, so the analysis reads it as
// it reads the program's and a task with a large frame keeps its bound.
func (img *Image) readLinkMap(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	ofRuntime, ofOther := map[string]bool{}, map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<16), 1<<20)
	for sc.Scan() {
		m := mapSymbol.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}

		if lib, _, ok := strings.Cut(m[2], ":"); ok && slices.Contains(cRuntimeLibraries, strings.ToLower(lib)) {
			ofRuntime[m[1]] = true
		} else {
			ofOther[m[1]] = true
		}
	}

	img.cRuntime = map[string]bool{}
	for name := range ofRuntime {
		if !ofOther[name] && !stackProbes[name] {
			img.cRuntime[name] = true
		}
	}

	return sc.Err()
}

// pePlaces finds the bounds in a PE binary, whose symbols' values are
// offsets in their sections.
func pePlaces(f *pe.File) (found, error) {
	var functions []string
	data := map[string]*pe.Symbol{}
	for _, s := range f.Symbols {
		if s.SectionNumber <= 0 {
			continue
		}

		if written(s.Name) {
			functions = append(functions, s.Name)
		} else {
			data[s.Name] = s
		}
	}

	return placesOf(functions, func(name string) (uint64, bool) {
		s, ok := data[name]
		if !ok || int(s.SectionNumber) > len(f.Sections) {
			return 0, false
		}

		sec := f.Sections[s.SectionNumber-1]
		if s.Value >= sec.Size { // past the bytes the file holds, which the loader fills with zeros
			return 0, false
		}

		return uint64(sec.Offset) + uint64(s.Value), true
	})
}
