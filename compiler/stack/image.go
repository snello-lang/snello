// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package stack

import (
	"bufio"
	"bytes"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"fmt"
	"os/exec"
	"regexp"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
)

const (
	// otool is macOS's disassembler, and otoolText the option that has
	// it print the code with symbols for the calls' targets.
	otool     = "otool"
	otoolText = "-tV"

	// otoolSection has otool print a section it is named, and ownSegment
	// names the segment of the two the runtime's header names, which
	// -tV, the __text section alone, leaves out: codeSection, the
	// program's own code and what of the runtime only computes, where a
	// task may be preempted (runtime/c/snello.h, SN_OPEN_CODE), and
	// heldSection, the runtime's functions it never is inside
	// (runtime/c/internal.h, SN_HELD).
	otoolSection = "-s"
	otoolVerbose = "-v"
	ownSegment   = "__TEXT"
	codeSection  = "__sn_code"
	heldSection  = "__sn_held"

	// objdump is the disassembler on Linux, and objdumpText and
	// objdumpNoBytes the options that have it print the code without
	// each instruction's bytes; llvmObjdump is LLVM's, which reads every
	// processor's code, and objdumpFor ends the name of GNU's for one
	// processor, x86_64-linux-gnu-objdump, which a system's cross
	// binutils install.
	objdump        = "objdump"
	objdumpText    = "-d"
	objdumpNoBytes = "--no-show-raw-insn"
	llvmObjdump    = "llvm-objdump"
	objdumpFor     = "-linux-gnu-objdump"

	// threadVars is the section of a Mach-O binary that holds the
	// descriptors of its thread-local variables.
	threadVars = "__thread_vars"

	// machoSegment64 is the size of a 64-bit segment command's own
	// fields, machoSection64 of each section header after them, and
	// machoStubsName, machoStubsType and machoStubsTypeMask the section of
	// the stubs the code calls imported functions through and the type
	// that marks it; machoIndirectSpecial marks an indirect symbol that
	// names no symbol.
	machoSegment64        = 72
	machoSection64        = 80
	machoStubsName        = "__stubs"
	machoStubsType        = 0x8
	machoStubsTypeMask    = 0xff
	machoIndirectSpecial  = 0xc0000000
	machoSectionAddr      = 32 // the offsets of a section header's fields, after its two names
	machoSectionSize      = 40
	machoSectionFlags     = 64
	machoSectionReserved1 = 68
	machoSectionReserved2 = 72

	// stubNote is how otool names the imported function a call goes to
	// through its stub, "symbol stub for: _malloc".
	stubNote = "symbol stub for: "

	// pltSuffix ends objdump's name of a call into a shared library,
	// "malloc@plt", through its entry in the procedure linkage table.
	pltSuffix = "@plt"

	// offsetMark comes between a function's name and the offset into
	// it in objdump's target "run+0x14".
	offsetMark = "+0x"

	// hexPrefix starts an address otool prints alone.
	hexPrefix = "0x"

	// symbolOpen and symbolClose bracket objdump's symbol after an
	// address, "400480 <malloc@plt>".
	symbolOpen  = "<"
	symbolClose = ">"
)

// elfMachines are the processors as GNU's tools name them, which begins
// the name of the objdump built for one.
var elfMachines = map[arch]string{amd64: "x86_64", arm64: "aarch64"}

// noteSeparators are what the disassemblers put between an
// instruction's operands and their note: otool's ";" on arm64 and "##"
// on x86-64, objdump's "//" on arm64 and "#" on x86-64, after a space
// or a tab; "##" before "#", which begins it.
var noteSeparators = []string{" ; ", "\t; ", " // ", "\t// ", " ## ", "\t## ", " # ", "\t# "}

// headings are the first words of the lines of a listing that are not
// instructions: otool's section line, objdump's file and section lines.
var headings = []string{"(", "file", "Disassembly"}

// What the disassemblers print in an instruction's place for bytes they
// could not read as one. GNU objdump's is for bytes in a function's
// code, which may be an instruction that moves the stack pointer: the
// function has no bound. LLVM's objdump, which reads a PE binary, prints
// its own also for the constants a function keeps after its code, which
// no path runs and a PE binary does not mark as data: there it tells
// only that the function may hold a way back to its caller that was not
// read.
const (
	unreadOp  = "(bad)"
	unsureOp  = "<unknown>"
	unreadWhy = "an instruction the disassembler could not read in "
)

var (
	otoolLabel   = regexp.MustCompile(`^(_\S+):$`)
	objdumpLabel = regexp.MustCompile(`^([0-9a-f]+) <(\S+)>:$`)
	instLine     = regexp.MustCompile(`^\s*([0-9a-f]+):?\s+(\S+)\s*(.*)$`)
)

// An inst is one instruction as the disassembler printed it: its
// address, its operation and its operands, and the disassembler's note
// after them, a stub's symbol or a page's address.
type inst struct {
	addr uint64
	op   string
	args string
	note string
}

// A target is where a branch or a call goes, as the disassembler named
// it: a function of the binary by name, with the offset into it, a
// library's function through its stub, or an address alone.
type target struct {
	name    string
	offset  uint64
	library bool
	addr    uint64
	known   bool // a name or an address was read
}

// Load reads the linked binary at path: its format and its
// architecture, then every function's frame and calls from the system's
// disassembler, otool on macOS, objdump on Linux and LLVM's on Windows.
func Load(path string) (*Image, error) {
	img := &Image{functions: map[string]*function{}}
	var tlv [2]uint64 // macOS's section of thread-local descriptors
	if m, err := macho.Open(path); err == nil {
		defer m.Close()
		img.os = darwin
		switch m.Cpu {
		case macho.CpuArm64:
			img.arch = arm64
		case macho.CpuAmd64:
			img.arch = amd64
		default:
			return nil, fmt.Errorf("%s: unsupported processor %v", path, m.Cpu)
		}

		if s := m.Section(threadVars); s != nil {
			tlv = [2]uint64{s.Addr, s.Addr + s.Size}
			img.tlvNames = descriptors(m, tlv)
		}

		img.stubs = machoStubs(m)
	} else if e, err := elf.Open(path); err == nil {
		defer e.Close()
		img.os = linux
		switch e.Machine {
		case elf.EM_AARCH64:
			img.arch = arm64
		case elf.EM_X86_64:
			img.arch = amd64
		default:
			return nil, fmt.Errorf("%s: unsupported processor %v", path, e.Machine)
		}
	} else if p, err := pe.Open(path); err == nil {
		defer p.Close()
		if err := loadPE(path, p, img); err != nil {
			return nil, err
		}
	} else {
		return nil, fmt.Errorf("%s: neither Mach-O, ELF nor PE", path)
	}

	out, err := disassemble(img.os, img.arch, path)
	if err != nil {
		return nil, err
	}

	img.read(out, tlv)
	return img, nil
}

// descriptors returns the names of the symbols of m inside tlv, the
// section of thread-local descriptors, as otool writes them: a load of
// one's address is how x86-64 code on macOS reaches a thread-local
// variable, through the function the descriptor's first word holds.
func descriptors(m *macho.File, tlv [2]uint64) map[string]bool {
	names := map[string]bool{}
	if m.Symtab == nil {
		return names
	}

	for _, s := range m.Symtab.Syms {
		if s.Value >= tlv[0] && s.Value < tlv[1] {
			names[s.Name] = true
		}
	}

	return names
}

// machoStubs returns the imported function each stub of the binary
// calls, by the stub's address: otool names the stub's function after a
// call in the __text section and after no call in another, such as the
// runtime's held section. The stubs are in the section header's order,
// each of the size the header's second reserved word gives, and the
// first reserved word is where their indirect symbols begin.
func machoStubs(m *macho.File) map[uint64]string {
	stubs := map[uint64]string{}
	if m.Symtab == nil || m.Dysymtab == nil {
		return stubs
	}

	for _, l := range m.Loads {
		seg, ok := l.(*macho.Segment)
		if !ok || seg.Cmd != macho.LoadCmdSegment64 {
			continue
		}

		raw := seg.Raw()
		for i := uint32(0); i < seg.Nsect; i++ {
			h := raw[machoSegment64+int(i)*machoSection64:]
			if len(h) < machoSection64 {
				break
			}

			name := strings.TrimRight(string(h[:16]), "\x00")
			flags := m.ByteOrder.Uint32(h[machoSectionFlags:])
			if name != machoStubsName || flags&machoStubsTypeMask != machoStubsType {
				continue
			}

			addr := m.ByteOrder.Uint64(h[machoSectionAddr:])
			size := m.ByteOrder.Uint64(h[machoSectionSize:])
			first := m.ByteOrder.Uint32(h[machoSectionReserved1:])
			each := uint64(m.ByteOrder.Uint32(h[machoSectionReserved2:]))
			for k := uint64(0); each > 0 && k < size/each; k++ {
				idx := int(first) + int(k)
				if idx >= len(m.Dysymtab.IndirectSyms) {
					break
				}

				sym := m.Dysymtab.IndirectSyms[idx]
				if sym&machoIndirectSpecial != 0 || int(sym) >= len(m.Symtab.Syms) {
					continue
				}

				stubs[addr+k*each] = m.Symtab.Syms[sym].Name
			}
		}
	}

	return stubs
}

// disassemble runs the system's disassembler over the binary's code:
// otool for macOS's, for Linux's the objdump that reads the binary's
// processor, as disassembler picks it, and for Windows' LLVM's, which
// reads PE, or else the one on the path, which on macOS is LLVM's.
func disassemble(os system, a arch, path string) ([]byte, error) {
	var cmd *exec.Cmd
	switch os {
	case darwin:
		return disassembleMachO(path)
	case windows:
		cmd = exec.Command(peDisassembler(), objdumpText, objdumpNoBytes, path)
	default:
		cmd = exec.Command(disassembler(a), objdumpText, objdumpNoBytes, path)
	}

	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %v: %s", cmd.Path, err, strings.TrimSpace(stderr.String()))
	}

	return out, nil
}

// disassembleMachO runs otool over a Mach-O binary's __text section and
// over the code and the held sections, which are code too, the three at
// once, and returns the three listings as one, in that order.
func disassembleMachO(path string) ([]byte, error) {
	runs := [][]string{{otoolText, path}, {otoolVerbose, otoolSection, ownSegment, codeSection, path}, {otoolVerbose, otoolSection, ownSegment, heldSection, path}}
	listings := make([][]byte, len(runs))
	errs := make([]error, len(runs))
	var wg sync.WaitGroup
	for i, args := range runs {
		wg.Add(1)
		go func(i int, args []string) {
			defer wg.Done()
			cmd := exec.Command(otool, args...)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			listings[i], errs[i] = cmd.Output()
			if errs[i] != nil {
				errs[i] = fmt.Errorf("%s: %v: %s", cmd.Path, errs[i], strings.TrimSpace(stderr.String()))
			}
		}(i, args)
	}

	wg.Wait()
	var out []byte
	for i := range runs {
		if errs[i] != nil {
			return nil, errs[i]
		}

		out = append(out, listings[i]...)
	}

	return out, nil
}

// disassembler returns the objdump that reads ELF code of the processor
// a: the system's own on a Linux of that processor; elsewhere GNU's
// built for a, which a system's cross binutils install, LLVM's, which
// reads every processor's, or else the one on the path, which on macOS
// is LLVM's.
func disassembler(a arch) string {
	if goruntime.GOOS == string(linux) && goruntime.GOARCH == string(a) {
		return objdump
	}

	for _, name := range []string{elfMachines[a] + objdumpFor, llvmObjdump} {
		if _, err := exec.LookPath(name); err == nil {
			return name
		}
	}

	return objdump
}

// peDisassembler returns the objdump that reads a PE binary: LLVM's, by
// its name, or the one on the path.
func peDisassembler() string {
	if _, err := exec.LookPath(llvmObjdump); err == nil {
		return llvmObjdump
	}

	return objdump
}

// read splits the disassembler's text into functions and decodes each
// one's instructions with the architecture's rules.
func (img *Image) read(text []byte, tlv [2]uint64) {
	var bodies []*body
	var cur *body
	sc := bufio.NewScanner(bytes.NewReader(text))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if m := otoolLabel.FindStringSubmatch(line); m != nil {
			cur = &body{name: m[1]}
			bodies = append(bodies, cur)
			continue
		}

		if m := objdumpLabel.FindStringSubmatch(line); m != nil {
			addr, _ := strconv.ParseUint(m[1], 16, 64)
			cur = &body{name: m[2], addr: addr}
			bodies = append(bodies, cur)
			continue
		}

		if cur == nil {
			continue
		}

		if in, ok := parseInst(line); ok {
			if in.op == unsureOp {
				cur.unsure = true
			}

			cur.insts = append(cur.insts, in) // what was not read keeps its place among the instructions, whose addresses a branch may name
		} else if unreadInst(line) {
			cur.unread = true
		}
	}

	if img.os == windows {
		bodies = img.splitPieces(bodies)
	}

	starts := map[uint64]string{} // a function's first address, for a branch the disassembler printed as an address alone
	for _, b := range bodies {
		if len(b.insts) > 0 {
			starts[b.insts[0].addr] = b.name
		}
	}

	decoded := make([]*function, 0, len(bodies))
	var loops []decoder                           // the functions whose flow is still to be read for a decrement on a cycle
	returns := make(map[string]bool, len(bodies)) // whether a function of each name returns: any of them, where two share the name
	for _, b := range bodies {
		d := decoder{img: img, f: &function{name: b.name}, insts: b.insts, unread: b.unread, unsure: b.unsure, starts: starts, tlv: tlv}
		d.decode()
		decoded = append(decoded, d.f)
		returns[d.f.name] = returns[d.f.name] || d.f.returns
		if d.loopsToCheck() {
			loops = append(loops, d)
		}
	}

	for _, f := range decoded {
		f.returns = returns[f.name]
		if img.functions[f.name] == nil {
			img.functions[f.name] = f
		}
	}

	for i := range loops {
		loops[i].checkLoops() // once every function a call may name says whether it returns
	}

	for _, f := range decoded {
		if old := img.functions[f.name]; old != f {
			merge(old, f) // two local functions of one name: the worst of both, and noted, since the name may be one the analysis trusts
			old.shared = true
		}
	}
}

// merge keeps in a the worst of a and b: the larger frame, both calls,
// and either's unknown. Whether they return is already one answer for
// the name, the worse, before any caller asks.
func merge(a, b *function) {
	a.frame = max(a.frame, b.frame)
	a.calls = append(a.calls, b.calls...)
	if a.unknown == "" {
		a.unknown = b.unknown
	}

	a.setsSP = a.setsSP || b.setsSP
}

// unreadInst reports whether a line of a listing is of bytes GNU
// objdump could not read as an instruction.
func unreadInst(line string) bool {
	if !strings.Contains(line, unreadOp) { // looked for first, since nearly no line has one
		return false
	}

	m := instLine.FindStringSubmatch(line)
	return m != nil && m[2] == unreadOp
}

// parseInst reads one instruction line of otool's or objdump's: the
// address, with a colon after it in objdump's, the operation, the
// operands, and the note after one of noteSeparators.
func parseInst(line string) (inst, bool) {
	m := instLine.FindStringSubmatch(line)
	if m == nil {
		return inst{}, false
	}

	for _, h := range headings {
		if strings.HasPrefix(m[2], h) {
			return inst{}, false
		}
	}

	addr, err := strconv.ParseUint(m[1], 16, 64)
	if err != nil {
		return inst{}, false
	}

	in := inst{addr: addr, op: m[2], args: strings.TrimSpace(m[3])}
	for _, sep := range noteSeparators {
		if i := strings.Index(in.args, sep); i >= 0 {
			in.note = strings.TrimSpace(in.args[i+len(sep):])
			in.args = strings.TrimSpace(in.args[:i])
			break
		}
	}

	return in, true
}

// parseTarget reads the target of a branch or a call: otool's "_name",
// or an address with a stub's note, objdump's "400480 <malloc@plt>" or
// "400600 <foo+0x1c>", or an address alone.
func parseTarget(args, note string) target {
	if i := strings.Index(note, stubNote); i >= 0 {
		return target{name: strings.TrimSpace(note[i+len(stubNote):]), library: true, known: true}
	}

	if i := strings.Index(args, symbolOpen); i >= 0 && strings.HasSuffix(args, symbolClose) {
		sym := args[i+len(symbolOpen) : len(args)-len(symbolClose)]
		if name, ok := strings.CutSuffix(sym, pltSuffix); ok {
			return target{name: name, library: true, known: true}
		}

		t := target{name: sym, known: true}
		if j := strings.LastIndex(sym, offsetMark); j > 0 {
			off, err := strconv.ParseUint(sym[j+len(offsetMark):], 16, 64)
			if err == nil {
				t.name, t.offset = sym[:j], off
			}
		}

		return t
	}

	if strings.HasPrefix(args, symbolPrefix) {
		return target{name: args, known: true}
	}

	if a, err := strconv.ParseUint(strings.TrimPrefix(args, hexPrefix), 16, 64); err == nil {
		return target{addr: a, known: true}
	}

	return target{}
}
