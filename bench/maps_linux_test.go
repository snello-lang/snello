// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package bench

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/snello-lang/snello/internal/measure"
	"github.com/snello-lang/snello/internal/testproc"
)

// The memory of the smallest programs is read where the table's peaks
// are taken, on the machine that runs the benchmarks: mapsEnv, when it
// names a file, has TestMemoryMaps write what it reads there, and
// mapped are the programs it reads. A program's resident memory is
// counted mapping by mapping, the largest shownMappings of them
// printed, and the pages present in each blockBytes of a file's code
// counted, since a system makes a file's pages a program's in blocks
// around the one it touched; presentBit marks a page present in an
// entry of a process's page map, entryBytes long. traceExit and
// killWithTracer are the options the test traces a program with: stop
// it as it is about to exit, and end it if the test ends first;
// exitEvent is the cause of the stop the first asks for.
const (
	mapsEnv        = "SNELLO_BENCH_MAPS"
	shownMappings  = 12
	blockBytes     = 64 << 10
	presentBit     = 1 << 63
	entryBytes     = 8
	traceExit      = syscall.PTRACE_O_TRACEEXIT
	killWithTracer = 0x100000
	exitEvent      = syscall.PTRACE_EVENT_EXIT
)

var mapped = []string{"fib", "tasks", "variadic"}

// A mapping is a run of a program's address space under one name and
// one protection, its mappings of that name added up: how much of it is
// resident, and how much of that is the program's own pages and not a
// file's, in kilobytes, and for a file's code where it starts and ends.
type mapping struct {
	name       string
	resident   int64
	anonymous  int64
	start, end uint64
	count      int
}

// A residence is what of a program's address space is resident as it
// is about to exit: the mappings, the most the system counted it
// holding, and the pages present in each block of the code of each file
// it maps.
type residence struct {
	mappings []*mapping
	highest  int64
	blocks   []string
}

// TestMemoryMaps reads, when SNELLO_BENCH_MAPS names a file, what of
// each of the smallest programs' memory is resident as the program is
// about to exit, built in Snello and in Go: the mappings that hold it,
// a file's pages apart from the program's own, and which blocks of the
// C library's code and of the program's are present, with the kernel,
// its settings for huge pages and for the pages it maps around a fault,
// and the processor. The table's peaks of these programs are within a
// megabyte of each other, most of a small program's memory is code of
// the C library the system maps in blocks, and how much it maps is the
// kernel's and the processor's to decide: the reading says where a
// machine's megabyte is.
func TestMemoryMaps(t *testing.T) {
	out := os.Getenv(mapsEnv)
	if out == "" {
		t.Skip(mapsEnv + " names no file to write the reading to")
	}

	dir := t.TempDir()
	measurer := measure.New(t)
	var text strings.Builder
	text.WriteString(systemFacts())
	for _, name := range mapped {
		bins := []struct{ tool, bin string }{{"snello", buildSnello(t, dir, name)}, {"go", buildGo(t, dir, name)}}
		for _, built := range bins {
			held, err := residentAtExit(built.bin)
			if err != nil {
				t.Fatalf("%s, %s: %v", name, built.tool, err)
			}

			peak := run(t, measurer, built.bin).peak // as the table takes it, the program run apart from the reading
			fmt.Fprintf(&text, "\n%s, %s: the table's peak %d KB; %s", name, built.tool, peak>>10, held)
		}
	}

	t.Logf("\n%s", text.String())
	if err := os.WriteFile(out, []byte(text.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// String writes the residence: the totals, the largest mappings, and
// the blocks of each file's code.
func (held residence) String() string {
	var total, anonymous int64
	for _, part := range held.mappings {
		total += part.resident
		anonymous += part.anonymous
	}

	var text strings.Builder
	fmt.Fprintf(&text, "traced, the most it held %d KB; resident at exit %d KB = a file's %d KB + its own %d KB\n", held.highest, total, total-anonymous, anonymous)
	fmt.Fprintf(&text, "%8s %8s %8s  %s\n", "resident", "own", "file's", "mapping")
	for i, part := range held.mappings {
		if i == shownMappings || part.resident == 0 {
			break
		}

		fmt.Fprintf(&text, "%8d %8d %8d  %s\n", part.resident, part.anonymous, part.resident-part.anonymous, part.name)
	}

	for _, line := range held.blocks {
		fmt.Fprintln(&text, line)
	}

	return text.String()
}

// residentAtExit runs the program at bin, its output discarded, traced
// so that it stops as it is about to exit with its address space whole,
// and reads its residence there. The thread that starts a traced
// program is the one that may trace it, so the calling goroutine keeps
// its thread until the program has ended. A program the reading fails
// on is ended and waited for, not left stopped.
func residentAtExit(bin string) (residence, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cmd := testproc.Command(bin)
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}

	cmd.SysProcAttr.Ptrace = true
	if err := cmd.Start(); err != nil {
		return residence{}, err
	}

	defer cmd.Process.Release()
	pid := cmd.Process.Pid
	held, err := traceToExit(pid)
	if err != nil {
		var status syscall.WaitStatus
		cmd.Process.Kill()
		syscall.Wait4(pid, &status, 0, nil)
		return residence{}, fmt.Errorf("%s: %w", bin, err)
	}

	return held, nil
}

// traceToExit lets the traced program pid run until it has ended, and
// returns its residence as it was about to: every signal of the
// program's own is passed on to it, a trap of its own among them.
func traceToExit(pid int) (residence, error) {
	var status syscall.WaitStatus
	if _, err := syscall.Wait4(pid, &status, 0, nil); err != nil { // stopped at its exec
		return residence{}, err
	}

	if err := syscall.PtraceSetOptions(pid, traceExit|killWithTracer); err != nil {
		return residence{}, err
	}

	var held residence
	read := false
	signal := 0
	for {
		if err := syscall.PtraceCont(pid, signal); err != nil {
			return residence{}, err
		}

		if _, err := syscall.Wait4(pid, &status, 0, nil); err != nil {
			return residence{}, err
		}

		if status.Exited() || status.Signaled() {
			break
		}

		signal = 0
		switch {
		case !status.Stopped():
		case status.StopSignal() != syscall.SIGTRAP || status.TrapCause() == 0:
			signal = int(status.StopSignal()) // a signal of the program's own, passed on to it
		case status.TrapCause() == exitEvent:
			var err error
			if held, err = readResidence(pid); err != nil {
				return residence{}, err
			}

			read = true
		}
	}

	if !read {
		return residence{}, errors.New("the program ended without stopping at its exit")
	}

	return held, nil
}

// readResidence reads the residence of the stopped process pid from the
// kernel's account of its mappings and from its page map.
func readResidence(pid int) (residence, error) {
	proc := "/proc/" + strconv.Itoa(pid)
	file, err := os.Open(proc + "/smaps")
	if err != nil {
		return residence{}, err
	}

	defer file.Close()
	byName := map[string]*mapping{}
	var held residence
	var current *mapping
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		fields := strings.Fields(lines.Text())
		if len(fields) >= 5 && strings.Contains(fields[0], "-") && !strings.HasSuffix(fields[0], ":") {
			name := "[the program's own]"
			if len(fields) >= 6 {
				name = strings.Join(fields[5:], " ")
			}

			name += " " + fields[1]
			current = byName[name]
			if current == nil {
				current = &mapping{name: name}
				byName[name] = current
				held.mappings = append(held.mappings, current)
			}

			from, to, _ := strings.Cut(fields[0], "-")
			start, _ := strconv.ParseUint(from, 16, 64)
			end, _ := strconv.ParseUint(to, 16, 64)
			if current.count == 0 {
				current.start, current.end = start, end
			}

			current.count++
			continue
		}

		if current == nil || len(fields) < 2 {
			continue
		}

		size, _ := strconv.ParseInt(fields[1], 10, 64)
		switch fields[0] {
		case "Rss:":
			current.resident += size
		case "Anonymous:":
			current.anonymous += size
		}
	}

	if err := lines.Err(); err != nil {
		return residence{}, err
	}

	sort.SliceStable(held.mappings, func(i, j int) bool { return held.mappings[i].resident > held.mappings[j].resident })
	if status, err := os.ReadFile(proc + "/status"); err == nil {
		for _, line := range strings.Split(string(status), "\n") {
			if fields := strings.Fields(line); len(fields) >= 2 && fields[0] == "VmHWM:" {
				held.highest, _ = strconv.ParseInt(fields[1], 10, 64)
			}
		}
	}

	pages, err := os.Open(proc + "/pagemap")
	if err != nil {
		held.blocks = append(held.blocks, fmt.Sprintf("the page map cannot be read: %v", err))
		return held, nil
	}

	defer pages.Close()
	for _, part := range held.mappings {
		if part.count == 1 && strings.HasPrefix(part.name, "/") && strings.HasSuffix(part.name, " r-xp") {
			held.blocks = append(held.blocks, fmt.Sprintf("pages present in each %d KB of %s:%s", blockBytes>>10, part.name, presentByBlock(pages, part)))
		}
	}

	return held, nil
}

// presentByBlock counts the pages of the mapping present in each
// blockBytes of the address space it lies in, from the page map: the
// blocks are counted from addresses that are multiples of blockBytes,
// as a system maps around a fault, so the first and the last may hold
// fewer of the mapping's pages than a block has.
func presentByBlock(pages *os.File, part *mapping) string {
	page := uint64(os.Getpagesize())
	entries := make([]byte, blockBytes/page*entryBytes)
	var text strings.Builder
	for block := part.start &^ (blockBytes - 1); block < part.end; block += blockBytes {
		from, to := max(block, part.start), min(block+blockBytes, part.end)
		want := entries[:(to-from)/page*entryBytes]
		n, _ := pages.ReadAt(want, int64(from/page*entryBytes))
		present := 0
		for i := 0; i+entryBytes <= n; i += entryBytes {
			if binary.LittleEndian.Uint64(want[i:])&presentBit != 0 {
				present++
			}
		}

		fmt.Fprintf(&text, " %d", present)
	}

	return text.String()
}

// systemFacts says what of the machine decides how much of a file a
// program's touch of a page makes resident: the kernel, its page size,
// its settings for huge pages and for the pages mapped around a fault,
// the C library, and the processor with the features it has.
func systemFacts() string {
	var text strings.Builder
	fmt.Fprintf(&text, "%s/%s, %d processors, pages of %d bytes\n", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), os.Getpagesize())
	for _, fact := range []struct{ name, path string }{
		{"kernel", "/proc/sys/kernel/osrelease"},
		{"huge pages", "/sys/kernel/mm/transparent_hugepage/enabled"},
		{"huge pages of shared memory", "/sys/kernel/mm/transparent_hugepage/shmem_enabled"},
		{"bytes mapped around a fault", "/sys/kernel/debug/fault_around_bytes"},
	} {
		value := "not readable"
		if data, err := os.ReadFile(fact.path); err == nil {
			value = strings.TrimSpace(string(data))
		}

		fmt.Fprintf(&text, "%s: %s\n", fact.name, value)
	}

	if library, err := testproc.Command("getconf", "GNU_LIBC_VERSION").Output(); err == nil {
		fmt.Fprintf(&text, "C library: %s\n", strings.TrimSpace(string(library)))
	}

	if processor, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		seen := map[string]bool{}
		for _, line := range strings.Split(string(processor), "\n") {
			key, value, found := strings.Cut(line, ":")
			key = strings.TrimSpace(key)
			switch key {
			case "model name", "CPU implementer", "CPU part", "flags", "Features":
				if found && !seen[key] {
					seen[key] = true
					fmt.Fprintf(&text, "processor, %s:%s\n", key, value)
				}
			}
		}
	}

	return text.String()
}
