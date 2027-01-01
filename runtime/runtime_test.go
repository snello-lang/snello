// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/snello-lang/snello/internal/measure"
	"github.com/snello-lang/snello/internal/testproc"
)

// probeTimeout bounds a probe whose failure is a hang, a lost wake,
// which the deadline turns into a failure; stacksTimeout bounds the
// debugger that reads a hung probe's threads.
const (
	probeTimeout  = 30 * time.Second
	stacksTimeout = time.Minute
)

// footprintRuns is how many times TestAllocFootprint measures each
// form of its probe, the least peak kept, and footprintLimit the most a
// block of each class may add to a program's peak: half of what one
// span whole to each class's first block would, 1,280 KB, and above
// what a batch to each does, 160 KB where a page is 4 KB and 400 KB
// where it is 16; footprintSpan is a span's size, which a system whose
// page is as large gives a class whole whatever is cut of it.
// allocThreads and allocBlocks are the threads of TestAllocThreads and
// the blocks each takes of each size; queuedTasks is how many tasks
// TestQueuedTaskHoldsNoStack spawns past busy workers, fewer than a
// worker's queue holds, so that the spawner never steps aside for them.
const (
	footprintRuns  = 3
	footprintLimit = 640 << 10
	footprintSpan  = 64 << 10
	allocThreads   = 8
	allocBlocks    = 2500
	queuedTasks    = 200
)

// wakeRuns is how many processes TestWakeAfterWaitEnds runs its rounds
// in, each starting its workers anew, so that a race of the wake whose
// window a run seldom meets is met more often.
const wakeRuns = 5

// allocScalesLimit is how many times more four threads allocating may
// grow a processor's time than four threads listing grow theirs. Each
// thread's own allocations grow it as listing does, about once; one
// word every allocation writes, shared by the threads, ten times and
// more. Three lies between the two on a ratio's scale.
const allocScalesLimit = 3.0

// waitLimit is how long, in microseconds, the tests of blocking calls
// let a queued task or a timer wait: half the second they hold their
// calls, so that a task left to wait out its call misses it. A machine
// whose cores all run other programs holds a woken thread back: measured
// at up to 3 ms in the Linux image and 10 ms under macOS on an Apple M1,
// and 200 ms on CI's Windows Server runner, whose time slice is twelve
// ticks of its clock, 187.5 ms.
const waitLimit = 500000

// The debuggers a hung probe's threads are read with: cdb on Windows,
// from Windows' SDK, which installs it under its kit's directory for
// each processor, lldb on macOS and gdb elsewhere, each attached to
// the probe, printing every thread's stack and detaching.
const (
	cdbName         = "cdb"
	cdbStacks       = "~*k 40; qd"
	lldbName        = "lldb"
	lldbStacks      = "thread backtrace all"
	gdbName         = "gdb"
	gdbStacks       = "thread apply all bt 40"
	programFilesX86 = "ProgramFiles(x86)"
	darwinOS        = "darwin"
)

// windowsKitDebuggers is where Windows' SDK installs its debuggers,
// under the program files' directory, in one directory a processor.
var (
	windowsKitDebuggers = []string{"Windows Kits", "10", "Debuggers"}
	kitProcessors       = map[string]string{"amd64": "x64", "arm64": "arm64"}
)

// textConstants are the sections of macOS's __TEXT segment that hold
// constants and no code: a function's static strings and numbers are
// named after it there, as its code would be.
var textConstants = map[string]bool{
	"(__TEXT,__const)":     true,
	"(__TEXT,__cstring)":   true,
	"(__TEXT,__literal4)":  true,
	"(__TEXT,__literal8)":  true,
	"(__TEXT,__literal16)": true,
	"(__TEXT,__ustring)":   true,
}

// probeOpen opens a probe's code to preemption, as a backend opens a
// program's, and spinners is a probe's program after its includes: a
// task computing without a wait on every core, and the main task
// sleeping 100 ms five times and printing how many tasks were
// preempted, how many workers there are and how late its wakes were in
// all; and on a line of its own its wakes' count and the preemptions
// and the workers there were before the first sleep and at each wake.
// Before each sleep every worker is given a spinner, one the monitor
// added since the last among them: hold_workers waits until all but one
// have run, and the last is spawned as the main task is about to sleep,
// for the worker it leaves. Without the wait, a machine that stops the
// process as it starts, the monitor with it, may have the sleep end
// with a spinner still queued and a worker free, which runs the main
// task with no preemption and no new worker.
//
// exiting is a probe's program that ends while its tasks are taken off
// their workers and put back: twice as many spinners as cores, and the
// main task returning once two tasks a core have been preempted;
// exitRuns is how many times a test runs it, since few runs end at the
// moment a task is put back.
const (
	probeOpen = "SN_OPEN_CODE\n"
	spinners  = `static _Atomic int64_t spinning;
static void spin(void *arg) {
    (void)arg;
    atomic_fetch_add(&spinning, 1);
    volatile int64_t x = 0;
    for (;;) {
        x++;
    }
}
static int64_t spun;
static void spawn_to(int64_t count) {
    for (; spun < count; spun++) {
        sn_spawn(spin, NULL, 0, 8, SN_UNBOUNDED);
    }
}
static void hold_workers(void) {
    spawn_to(sn_sched_workers() - 1);
    while (atomic_load(&spinning) < spun) {
        sn_sleep(1000000);
    }
}
enum { wakes = 5 };
int main(int argc, char **argv) {
    sn_init(argc, argv);
    sn_sched_start();
    hold_workers();
    int64_t late = 0;
    int64_t seen[wakes + 1][2] = { { sn_sched_preempted(), sn_sched_workers() } };
    for (int i = 1; i <= wakes; i++) {
        hold_workers();
        spawn_to(sn_sched_workers());
        int64_t start = sn_time_mono();
        sn_sleep(100000000);
        late += (sn_time_mono() - start) / 1000000 - 100;
        seen[i][0] = sn_sched_preempted();
        seen[i][1] = sn_sched_workers();
    }

    printf("preempted %lld, workers %lld of %lld cores, %lld ms late\n", (long long)sn_sched_preempted(),
           (long long)sn_sched_workers(), (long long)sn_cores(), (long long)late);
    printf("wakes %d:", wakes);
    for (int i = 0; i <= wakes; i++) {
        printf(" %lld %lld", (long long)seen[i][0], (long long)seen[i][1]);
    }

    printf("\n");
    return 0;
}
`
	exiting = `static void spin(void *arg) {
    (void)arg;
    volatile int64_t x = 0;
    for (;;) {
        x++;
    }
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    for (int64_t i = 0; i < 2 * sn_cores(); i++) {
        sn_spawn(spin, NULL, 0, 8, SN_UNBOUNDED);
    }

    while (sn_sched_preempted() < 2 * sn_cores()) {
        sn_sleep(1000000);
    }

    printf("preempted\n");
    return 0;
}
`
	exitRuns = 40
)

// What a probe is built with where the system differs: the C compiler
// when CC names none, cc, and clang on Windows, which has no cc; and
// the name of its binary, with Windows' suffix there.
const (
	probeCC        = "cc"
	probeWindowsCC = "clang"
	probeBinary    = "probe"
	windowsSuffix  = ".exe"
	windowsOS      = "windows"
)

// windowsBinary is a source a probe is built with on Windows, where
// the C library opens the standard streams in text mode and writes a
// newline as two bytes: it makes them binary before main, as a Snello
// program's are, so that a probe's output reads as it does elsewhere.
const windowsBinary = `#include <fcntl.h>
#include <io.h>
#include <stdlib.h>
__attribute__((constructor)) static void probe_binary(void) {
    _set_fmode(_O_BINARY);
    for (int fd = 0; fd <= 2; fd++) {
        _setmode(fd, _O_BINARY);
    }
}
`

// probeHeader is probe.h, written beside every probe: what a probe
// needs of the system beyond the runtime, in one form for every system,
// POSIX's calls or Windows' under it: a thread it waits for, a pipe and
// its reads and writes, the processor time the process has used and a
// finer count of the processor's work, in units only a ratio of two
// reads, the cycles Windows counts where its processor time moves in
// ticks of 15.6 ms, an
// alarm that ends the probe, and a client's connection to a port on the
// loopback, its sends and its close. It follows internal.h, which
// includes the system's headers first, so a probe that needs more of
// them than POSIX's threads give, getaddrinfo's, defines the system's
// feature macros, _GNU_SOURCE and _DARWIN_C_SOURCE, before both. It
// asks for them itself too, for a probe that includes it first: musl
// declares POSIX's clock_gettime only to a file that asks.
const probeHeader = `#ifndef PROBE_H
#define PROBE_H
#if !defined(_WIN32) && !defined(_GNU_SOURCE)
#define _GNU_SOURCE
#endif
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#if defined(_WIN32)
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#include <winsock2.h>
#include <ws2tcpip.h>
#include <windows.h>
#include <fcntl.h>
#include <io.h>
#pragma comment(lib, "ws2_32")
typedef HANDLE probe_thread;
typedef struct {
    void *(*main)(void *);
    void *arg;
} probe_start_args;
static DWORD WINAPI probe_entry(void *p) {
    probe_start_args a = *(probe_start_args *)p;
    free(p);
    a.main(a.arg);
    return 0;
}
static inline probe_thread probe_thread_start(void *(*main)(void *), void *arg) {
    probe_start_args *a = malloc(sizeof *a);
    HANDLE t = NULL;
    if (a != NULL) {
        a->main = main;
        a->arg = arg;
        t = CreateThread(NULL, 0, probe_entry, a, 0, NULL);
    }

    if (t == NULL) {
        fputs("probe: cannot start a thread\n", stderr);
        exit(1);
    }

    return t;
}
static inline void probe_thread_join(probe_thread t) {
    WaitForSingleObject(t, INFINITE);
    CloseHandle(t);
}
static inline int probe_pipe(int fds[2]) { return _pipe(fds, 4096, _O_BINARY); }
static inline int probe_read(int fd, void *p, unsigned n) { return _read(fd, p, n); }
static inline int probe_write(int fd, const void *p, unsigned n) { return _write(fd, p, n); }
static inline int64_t probe_cpu_ns(void) {
    FILETIME created, exited, kernel, user;
    GetProcessTimes(GetCurrentProcess(), &created, &exited, &kernel, &user);
    uint64_t k = (uint64_t)kernel.dwHighDateTime << 32 | kernel.dwLowDateTime;
    uint64_t u = (uint64_t)user.dwHighDateTime << 32 | user.dwLowDateTime;
    return (int64_t)(k + u) * 100;
}
static inline int64_t probe_cpu_work(void) {
    ULONG64 cycles = 0;
    QueryProcessCycleTime(GetCurrentProcess(), &cycles);
    return (int64_t)cycles;
}
static DWORD WINAPI probe_alarm_entry(void *p) {
    Sleep((DWORD)(uintptr_t)p * 1000);
    TerminateProcess(GetCurrentProcess(), 14);
    return 0;
}
static inline void probe_alarm(unsigned seconds) { CloseHandle(CreateThread(NULL, 0, probe_alarm_entry, (void *)(uintptr_t)seconds, 0, NULL)); }
typedef SOCKET probe_socket;
#define PROBE_NO_SOCKET INVALID_SOCKET
static inline int probe_close_socket(probe_socket s) { return closesocket(s); }
#else
#include <arpa/inet.h>
#include <netinet/in.h>
#include <pthread.h>
#include <sys/socket.h>
#include <time.h>
#include <unistd.h>
typedef pthread_t probe_thread;
static inline probe_thread probe_thread_start(void *(*main)(void *), void *arg) {
    pthread_t t;
    if (pthread_create(&t, NULL, main, arg) != 0) {
        fputs("probe: cannot start a thread\n", stderr);
        exit(1);
    }

    return t;
}
static inline void probe_thread_join(probe_thread t) { pthread_join(t, NULL); }
static inline int probe_pipe(int fds[2]) { return pipe(fds); }
static inline int probe_read(int fd, void *p, unsigned n) { return (int)read(fd, p, n); }
static inline int probe_write(int fd, const void *p, unsigned n) { return (int)write(fd, p, n); }
static inline int64_t probe_cpu_ns(void) {
    struct timespec t;
    clock_gettime(CLOCK_PROCESS_CPUTIME_ID, &t);
    return (int64_t)t.tv_sec * 1000000000 + t.tv_nsec;
}
static inline int64_t probe_cpu_work(void) { return probe_cpu_ns(); }
static inline void probe_alarm(unsigned seconds) { alarm(seconds); }
typedef int probe_socket;
#define PROBE_NO_SOCKET (-1)
static inline int probe_close_socket(probe_socket s) { return close(s); }
#endif
// probe_connect_loopback connects a client to port on the loopback and
// returns its socket, or PROBE_NO_SOCKET.
static inline probe_socket probe_connect_loopback(int64_t port) {
    probe_socket s = socket(AF_INET, SOCK_STREAM, 0);
    if (s == PROBE_NO_SOCKET) {
        return s;
    }

    struct sockaddr_in to = {.sin_family = AF_INET, .sin_port = htons((uint16_t)port)};
    to.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    if (connect(s, (struct sockaddr *)&to, sizeof to) != 0) {
        probe_close_socket(s);
        return PROBE_NO_SOCKET;
    }

    return s;
}
// probe_listen_loopback opens a socket of the runtime's listening on the
// loopback at a port the system picks, through the natives net.Listen
// opens one with, and stores its descriptor and the port; it reports
// whether it could.
static inline bool probe_listen_loopback(int64_t *fd, int64_t *port) {
    struct sockaddr_in at = {.sin_family = AF_INET};
#if defined(__APPLE__)
    at.sin_len = sizeof at;
#endif
    at.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    if (sn_net_socketOpen(AF_INET, SOCK_STREAM, fd) != 0) {
        return false;
    }

    sn_slice_u8 addr = {(uint8_t *)&at, sizeof at, sizeof at};
    if (sn_net_bindTo(*fd, addr) != 0 || sn_net_listenOn(*fd, 0) != 0) {
        return false;
    }

    struct sockaddr_in got;
    sn_slice_u8 out = {(uint8_t *)&got, sizeof got, sizeof got};
    int64_t n = 0;
    if (sn_net_sockName(*fd, &out, &n) != 0) {
        return false;
    }

    *port = ntohs(got.sin_port);
    return true;
}
static inline int probe_send(probe_socket s, const char *p, int n) { return (int)send(s, p, n, 0); }
static inline int probe_recv(probe_socket s, char *p, int n) { return (int)recv(s, p, n, 0); }
#endif
`

// The options of a probe's compile and link: POSIX's threads, the C
// library's fortified wrappers off, as a build compiles the runtime,
// and the mathematics library, or on Windows the C runtime's define,
// LLVM's linker and CodeView, the debugging information cdb reads a
// hung probe's threads by.
var (
	posixProbeFlags   = []string{"-pthread", "-U_FORTIFY_SOURCE", "-D_FORTIFY_SOURCE=0"}
	posixProbeLibs    = []string{"-lm"}
	windowsProbeFlags = []string{"-D_CRT_SECURE_NO_WARNINGS", "-fuse-ld=lld", "-g", "-gcodeview"}
)

// ucd is the copy of the Unicode Character Database the tables are
// written from, checked in so that the tests read it offline.
var ucd = filepath.Join("..", "resources", "ucd", "18.0.0")

// objectsDir holds the runtime's objects the probes are linked with, and
// compiledRuntimes their paths by the command that compiled them. No test
// here runs beside another, so nothing guards them.
var (
	objectsDir       string
	compiledRuntimes = map[string][]string{}
)

// TestMain gives the runtime's objects a directory for the whole run.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "snello-runtime")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	objectsDir = dir
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// TestTrapFlags gives the sanitizer's options in trap mode when TrapEnv
// says TrapOn, and none when it is unset or says anything else, as a
// user's build leaves it.
func TestTrapFlags(t *testing.T) {
	for value, want := range map[string][]string{"": nil, "0": nil, "yes": nil, TrapOn: {trapCheck, trapMode}} {
		t.Setenv(TrapEnv, value)
		if got := TrapFlags(); !slices.Equal(got, want) {
			t.Errorf("%s=%q: %v, want %v", TrapEnv, value, got, want)
		}
	}
}

// bareMemoryCall matches a call of one of the C library's functions
// over memory by its own name, and memoryForm the line that opens one of
// internal.h's forms of them, whose call is on that line or the next.
var (
	bareMemoryCall = regexp.MustCompile(`\bmem(cpy|move|cmp|set|chr)\(`)
	memoryForm     = regexp.MustCompile(`^static inline .*\bsn_mem(cpy|move|cmp|set|chr)\(`)
)

// TestMemoryThroughForms holds the runtime's files to calling memcpy,
// memmove, memset, memcmp and memchr through internal.h's sn_ forms,
// which do nothing for no bytes: C11 asks the pointers of those calls to
// be valid even for a length of zero, and the pointer of an empty string
// or slice is NULL. Left out are memory.c, which defines the functions,
// the forms themselves, and snello.h, which a package's C includes and
// whose copies are of a fixed size between places that are there.
func TestMemoryThroughForms(t *testing.T) {
	for name, data := range Files() {
		if name == "memory.c" || name == "snello.h" {
			continue
		}

		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			inForm := memoryForm.MatchString(line) || i > 0 && memoryForm.MatchString(lines[i-1])
			if bareMemoryCall.MatchString(line) && !inForm {
				t.Errorf("%s:%d: %s: call it through internal.h's sn_ form", name, i+1, strings.TrimSpace(line))
			}
		}
	}
}

// TestTzdataTables checks that std/time/tzdata_windows.snello, the
// library's copy of the time zone database for Windows, is what
// mktzdata.go writes from the releases under ../resources, so that a
// release resources/update.sh brought in is never left out of the
// library, nor the library changed by hand.
func TestTzdataTables(t *testing.T) {
	out := filepath.Join(t.TempDir(), "tzdata_windows.snello")
	if b, err := exec.Command("go", "run", "mktzdata.go", "-o", out).CombinedOutput(); err != nil {
		t.Fatalf("mktzdata: %v\n%s", err, b)
	}

	want, _ := os.ReadFile(out)
	got, _ := os.ReadFile(filepath.Join("..", "std", "time", "tzdata_windows.snello"))
	if !bytes.Equal(got, want) {
		t.Fatal("std/time/tzdata_windows.snello is stale: run sh resources/update.sh, or go run mktzdata.go in runtime/")
	}
}

// staticFunction matches the line that begins a static function's
// definition or declaration in the runtime's C, attributes and all,
// alloc.c's HELPER among them, and names the function.
var staticFunction = regexp.MustCompile(`(?m)^(?:SN_HELD_STATIC\s+)?(?:static\s+(?:inline\s+)?(?:__attribute__\(\([^)]*\)\)\s+)?(?:inline\s+)?(?:_Noreturn\s+)?|HELPER\s+)[A-Za-z_][\w \*]*?[ \*](\w+)\(`)

// TestPowersOfTen checks that std/strconv/pow10.snello, strconv's table
// of powers of ten, is what mkpow10.go writes, so the table cannot be
// edited by hand.
func TestPowersOfTen(t *testing.T) {
	out := filepath.Join(t.TempDir(), "pow10.snello")
	if b, err := exec.Command("go", "run", "mkpow10.go", "-o", out).CombinedOutput(); err != nil {
		t.Fatalf("mkpow10: %v\n%s", err, b)
	}

	want, _ := os.ReadFile(out)
	got, _ := os.ReadFile(filepath.Join("..", "std", "strconv", "pow10.snello"))
	if len(want) == 0 || !bytes.Equal(got, want) {
		t.Fatal("std/strconv/pow10.snello is stale: run go run mkpow10.go in runtime/")
	}
}

// TestUnicodeTables checks that c/unicode.c and
// ../std/unicode/tables.snello are what mkunicode.go writes from the
// database under ../resources/ucd, so the tables cannot be edited by
// hand, and that unicode.c and unicode.Version name the database's
// version, so a move to the next one cannot leave Version behind.
func TestUnicodeTables(t *testing.T) {
	out, tables := filepath.Join(t.TempDir(), "unicode.c"), filepath.Join(t.TempDir(), "tables.snello")
	if b, err := exec.Command("go", "run", "mkunicode.go", "-ucd", ucd, "-o", out, "-tables", tables).CombinedOutput(); err != nil {
		t.Fatalf("mkunicode: %v\n%s", err, b)
	}

	want, _ := os.ReadFile(out)
	got, _ := os.ReadFile(filepath.Join("c", "unicode.c"))
	if !bytes.Equal(got, want) {
		t.Fatal("c/unicode.c is stale: run go run mkunicode.go in runtime/")
	}

	wantTables, _ := os.ReadFile(tables)
	gotTables, _ := os.ReadFile(filepath.Join("..", "std", "unicode", "tables.snello"))
	if !bytes.Equal(gotTables, wantTables) {
		t.Fatal("std/unicode/tables.snello is stale: run go run mkunicode.go in runtime/")
	}

	src, err := os.ReadFile(filepath.Join("..", "std", "unicode", "unicode.snello"))
	if err != nil {
		t.Fatal(err)
	}

	decl := `const Version string = "` + filepath.Base(ucd) + `"`
	if !bytes.Contains(src, []byte(decl)) || !bytes.Contains(got, []byte("Database\n// "+filepath.Base(ucd)+";")) {
		t.Fatalf("unicode.Version and c/unicode.c must name the tables' version, %s: std/unicode/unicode.snello needs %s", filepath.Base(ucd), decl)
	}
}

// A runeFacts is what the database says of one rune: its general
// category, its simple case mappings, and whether it is white space.
type runeFacts struct {
	category            string
	upper, lower, title rune
	fold                rune
	space               bool
	script              string
	decimal, numeric    string // the decimal digit value and the numeric value, as UnicodeData.txt writes them, else DerivedNumericValues.txt
}

// readUCD reads UnicodeData.txt, PropList.txt, CaseFolding.txt,
// Scripts.txt and DerivedNumericValues.txt apart from the generator, so
// that a mistake in its reading is not repeated here. A rune the data
// does not list has no category, and maps to itself.
func readUCD(t *testing.T) map[rune]*runeFacts {
	t.Helper()
	facts := map[rune]*runeFacts{}
	get := func(r rune) *runeFacts {
		if facts[r] == nil {
			facts[r] = &runeFacts{upper: r, lower: r, title: r, fold: r}
		}

		return facts[r]
	}

	code := func(s string) rune {
		n, err := strconv.ParseUint(strings.TrimSpace(s), 16, 32)
		if err != nil {
			t.Fatalf("bad code point %q", s)
		}

		return rune(n)
	}

	data, err := os.ReadFile(filepath.Join(ucd, "UnicodeData.txt"))
	if err != nil {
		t.Fatal(err)
	}

	first := rune(-1)
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Split(line, ";")
		if len(f) < 15 {
			continue
		}

		r := code(f[0])
		switch {
		case strings.HasSuffix(f[1], ", First>"):
			first = r
		case strings.HasSuffix(f[1], ", Last>"):
			for c := first; c <= r; c++ {
				get(c).category = f[2]
			}
		default:
			get(r).category = f[2]
			get(r).decimal, get(r).numeric = f[6], f[8]
			if f[12] != "" {
				get(r).upper = code(f[12])
				get(r).title = code(f[12]) // a title mapping left empty is the upper case one
			}

			if f[13] != "" {
				get(r).lower = code(f[13])
			}

			if f[14] != "" {
				get(r).title = code(f[14])
			}
		}
	}

	props, err := os.ReadFile(filepath.Join(ucd, "PropList.txt"))
	if err != nil {
		t.Fatal(err)
	}

	for _, line := range strings.Split(string(props), "\n") {
		line, _, _ = strings.Cut(line, "#")
		codes, prop, ok := strings.Cut(line, ";")
		if !ok || strings.TrimSpace(prop) != "White_Space" {
			continue
		}

		lo, hi, isRange := strings.Cut(strings.TrimSpace(codes), "..")
		if !isRange {
			hi = lo
		}

		for c := code(lo); c <= code(hi); c++ {
			get(c).space = true
		}
	}

	scan := func(file string, each func(f []string)) {
		data, err := os.ReadFile(filepath.Join(ucd, file))
		if err != nil {
			t.Fatal(err)
		}

		for _, line := range strings.Split(string(data), "\n") {
			line, _, _ = strings.Cut(line, "#")
			f := strings.Split(line, ";")
			if len(f) < 2 {
				continue
			}

			for i := range f {
				f[i] = strings.TrimSpace(f[i])
			}

			each(f)
		}
	}

	scan("CaseFolding.txt", func(f []string) {
		if f[1] == "C" || f[1] == "S" {
			get(code(f[0])).fold = code(f[2])
		}
	})
	scan("Scripts.txt", func(f []string) {
		lo, hi, isRange := strings.Cut(f[0], "..")
		if !isRange {
			hi = lo
		}

		for c := code(lo); c <= code(hi); c++ {
			get(c).script = f[1]
		}
	})
	scan("DerivedNumericValues.txt", func(f []string) { // the ideographs' values from Unihan, which UnicodeData.txt leaves out
		lo, hi, isRange := strings.Cut(f[0], "..")
		if !isRange {
			hi = lo
		}

		for c := code(lo); c <= code(hi); c++ {
			if get(c).numeric == "" {
				get(c).numeric = f[3]
			}
		}
	})
	return facts
}

// TestUnicodeLookup compiles the tables with a program that asks them
// about every code point and compares each answer with the database
// under testdata, read by readUCD: the case of every rune either way,
// whether it is white space, printable, a letter, a decimal digit, an
// uppercase or a lowercase letter, its title case and simple folding,
// its general category, its script and the script's code, its decimal
// digit and numeric values, and the derived properties Alphabetic,
// Uppercase, Lowercase, XID_Start, XID_Continue and Emoji. The meaning
// of each is Unicode's.
func TestUnicodeLookup(t *testing.T) {
	cc := probeCompiler()

	if _, err := exec.LookPath(cc); err != nil {
		t.Skip("no C compiler")
	}

	dir := t.TempDir()
	for name, data := range Files() {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	probe := `#include "internal.h"
#include <stdio.h>
int main(void) {
    for (int32_t r = 0; r <= 0x10FFFF; r++) {
        int32_t u = sn_rune_upper(r), l = sn_rune_lower(r), ti = sn_rune_title(r), fo = sn_rune_fold(r);
        bool s = sn_rune_space(r), p = sn_isprint(r);
        bool le = sn_rune_letter(r), d = sn_rune_digit(r), up = sn_rune_is_upper(r), lo = sn_rune_is_lower(r);
        const char *cat = sn_category_name(sn_rune_category(r)), *sc = sn_script_name(sn_rune_script(r)), *code = sn_script_code(sn_rune_script(r));
        int dv = sn_uc_decimal(r), der = sn_uc_derived(r);
        int64_t num = 0;
        int32_t den = 0;
        bool hasNum = sn_uc_numeric(r, &num, &den);
        if (u != r || l != r || ti != r || fo != r || s || !p || le || d || up || lo || cat[0] != 'C' || cat[1] != 'n' || sc[0] != 'U' || dv >= 0 || der != 0 || hasNum) {
            printf("%X %X %X %X %X %d %d %d %d %d %d %s %s %s %d %d", r, u, l, ti, fo, s, p, le, d, up, lo, cat, sc, code, dv, der);
            if (hasNum) {
                printf(" %lld/%d", (long long)num, den);
            }
            printf("\n");
        }
    }
    return 0;
}
`
	if err := os.WriteFile(filepath.Join(dir, "probe.c"), []byte(probe), 0o644); err != nil {
		t.Fatal(err)
	}

	bin := probePath(dir)
	if b, err := exec.Command(cc, append(append(append([]string{"-std=c11"}, systemProbeFlags()...), "-o", bin, filepath.Join(dir, "probe.c"), filepath.Join(dir, "unicode.c")), systemProbeSources(t, dir)...)...).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}

	got, err := testproc.Command(bin).Output()
	if err != nil {
		t.Fatal(err)
	}

	facts := readUCD(t)
	scriptCodes := map[string]string{}
	derived := map[string]map[rune]bool{}
	for _, file := range []string{"PropertyValueAliases.txt", "DerivedCoreProperties.txt", "emoji-data.txt"} {
		data, err := os.ReadFile(filepath.Join(ucd, file))
		if err != nil {
			t.Fatal(err)
		}

		for _, line := range strings.Split(string(data), "\n") {
			line, _, _ = strings.Cut(line, "#")
			f := strings.Split(line, ";")
			for i := range f {
				f[i] = strings.TrimSpace(f[i])
			}

			switch {
			case file == "PropertyValueAliases.txt" && len(f) >= 3 && f[0] == "sc":
				scriptCodes[f[2]] = f[1]
			case file != "PropertyValueAliases.txt" && len(f) == 2:
				if derived[f[1]] == nil {
					derived[f[1]] = map[rune]bool{}
				}

				lo, hi, isRange := strings.Cut(f[0], "..")
				if !isRange {
					hi = lo
				}

				for c := codes(t, lo)[0]; c <= codes(t, hi)[0]; c++ {
					derived[f[1]][c] = true
				}
			}
		}
	}

	var want bytes.Buffer
	for r := rune(0); r <= 0x10FFFF; r++ {
		f := facts[r]
		if f == nil {
			f = &runeFacts{upper: r, lower: r, title: r, fold: r}
		}

		major := ""
		if f.category != "" {
			major = f.category[:1]
		}

		u, l, ti, fo, s := f.upper, f.lower, f.title, f.fold, f.space
		p := r == ' ' || strings.Contains("LMNPS", major) && major != ""
		le, d, up, lo := major == "L", f.category == "Nd", f.category == "Lu", f.category == "Ll"
		cat, sc := f.category, f.script
		if cat == "" {
			cat = "Cn"
		}

		if sc == "" {
			sc = "Unknown"
		}

		code := scriptCodes[sc]
		dv := -1
		if f.decimal != "" {
			dv, _ = strconv.Atoi(f.decimal)
		}

		der := 0
		for i, prop := range []string{"Alphabetic", "Uppercase", "Lowercase", "XID_Start", "XID_Continue", "Emoji"} {
			if derived[prop][r] {
				der |= 1 << i
			}
		}

		if u != r || l != r || ti != r || fo != r || s || !p || le || d || up || lo || cat != "Cn" || sc != "Unknown" || dv >= 0 || der != 0 || f.numeric != "" {
			fmt.Fprintf(&want, "%X %X %X %X %X %d %d %d %d %d %d %s %s %s %d %d", r, u, l, ti, fo, bit(s), bit(p), bit(le), bit(d), bit(up), bit(lo), cat, sc, code, dv, der)
			if f.numeric != "" {
				num, den, frac := strings.Cut(f.numeric, "/")
				if !frac {
					den = "1"
				}

				fmt.Fprintf(&want, " %s/%s", num, den)
			}

			want.WriteString("\n")
		}
	}

	if !bytes.Equal(got, want.Bytes()) {
		g, w := bytes.Split(got, []byte("\n")), bytes.Split(want.Bytes(), []byte("\n"))
		for i := 0; i < len(g) && i < len(w); i++ {
			if !bytes.Equal(g[i], w[i]) {
				t.Fatalf("line %d: the tables say %q, the database %q", i+1, g[i], w[i])
			}
		}

		t.Fatalf("the tables give %d lines, the database %d", len(g), len(w))
	}
}

// TestRemoveAllDeep removes a tree four hundred directories deep
// through sn_os_removeAll, called from a spawned task, whose stack is
// 256 KB: the walk must keep no frame per level, since a tree can be
// deeper than any stack, and must work relative to a directory already
// open, since a path can be longer than the system opens in one call.
// The depth is what a kernel makes and removes in a second or two,
// Darwin's doing work that grows with the depth on every call under
// the tree: a walk with a stat buffer and a few words per level, some
// 220 bytes, would need about twelve hundred levels to run past the
// stack, and Darwin's path limit of 1024 bytes is passed at about five
// hundred, so this depth guards the shape of the walk, not its limits.
// The tree is made a level at a time through os.Root, which works
// relative to an open directory the same way.
// TestAlignedBlocks holds the allocator to its promise: a block is
// aligned to the largest power of two dividing its size, up to a cache
// line, for every size of the classes, for the sizes above them that
// the system serves, and for a block of slots, whose first slot is
// aligned for its elements.
func TestAlignedBlocks(t *testing.T) {
	dir := t.TempDir()
	probe := `#include <stdint.h>
#include <stdio.h>
#include "snello.h"

static int check(size_t n) {
    void *p = sn_alloc(n);
    size_t align = sn_alloc_alignment(n);
    int bad = ((uintptr_t)p & (align - 1)) != 0;
    if (bad) {
        printf("%zu bytes at %p, not aligned to %zu\n", n, p, align);
    }

    sn_free(p);
    return bad;
}

int main(int argc, char **argv) {
    sn_init(argc, argv);
    int bad = 0;
    for (size_t n = 16; n <= 1024; n += 16) {
        bad |= check(n);
    }

    size_t large[] = { 1152, 2048, 4096, 8192, 65536, 100000, 131072 };
    for (int i = 0; i < 7; i++) {
        bad |= check(large[i]);
    }

    for (size_t align = 8; align <= 128; align *= 2) { // slots of elements aligned to align: the first slot is
        for (int64_t words = 0; words <= 40; words += 20) { // whatever the words of the holder's before them, each zero
            void *slots = sn_alloc_slots(5, align, align, words);
            if (((uintptr_t)slots & (align - 1)) != 0) {
                printf("slots of %zu-byte elements at %p, not aligned\n", align, slots);
                bad = 1;
            }

            for (int64_t i = 0; i < words; i++) {
                if (*sn_slot_word(slots, i) != 0) {
                    printf("word %lld of %lld before the slots is not zero\n", (long long)i, (long long)words);
                    bad = 1;
                }

                *sn_slot_word(slots, i) = -1; // written to its last byte, which the debug build's checks of the block see
            }

            sn_free_slots(slots);
        }
    }

    printf("%s\n", bad ? "bad" : "ok");
    return sn_finish();
}
`
	bin := buildProbe(t, filepath.Join(dir, "build"), probe)
	out, err := testproc.Command(bin).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if string(out) != "ok\n" {
		t.Fatalf("the allocator broke its promise:\n%s", out)
	}
}

// TestMemoryFunctions holds the runtime's memcpy, memmove, memset,
// memcmp and bcmp to a byte at a time, for every size up to past the
// largest block and a few large ones, at every offset of the source and
// the destination within a block, and for memmove every overlap either
// way; each check also looks at the bytes on both sides of what was
// written. The functions over a text that ends in a zero byte, strlen,
// strchr, memchr and strcmp, are held to a byte at a time the same way,
// for a byte found first, in the middle, last and not at all, and for
// two texts that differ at each of those places or where one ends; on
// Linux and macOS, also for a text whose zero byte is the last byte of
// a page with no memory after it, which a read past the text's end
// would stop the probe at. On macOS the fill of zeros the compiler
// calls there is held to memset's.
func TestMemoryFunctions(t *testing.T) {
	dir := t.TempDir()
	probe := `#if !defined(_WIN32)
#define _DEFAULT_SOURCE // the flag of a mapping no file backs, under -std=c11
#define _DARWIN_C_SOURCE
#include <sys/mman.h>
#include <unistd.h>
#endif

#include <stdint.h>
#include <stdio.h>
#include <string.h>

int bcmp(const void *a, const void *b, size_t n); // the runtime's, which no header of C11 declares
#if defined(__APPLE__)
void memset_pattern16(void *to, const void *pattern, size_t n); // the runtime's, as macOS declares it
void bzero(void *to, size_t n);
#if defined(__x86_64__)
void __bzero(void *to, size_t n);
#endif
#endif

enum { room = 70000, edge = 16, absent = 0x7f, page_end_sizes = 100 };
static uint8_t source[room + 2 * edge], target[room + 2 * edge], expect[room + 2 * edge];
static int bad;

static void fill(volatile uint8_t *p, size_t n, unsigned seed) {
    for (size_t i = 0; i < n; i++) {
        p[i] = (uint8_t)(seed * 31 + i * 7 + (i >> 8));
    }
}

// span is how many bytes from the start of the buffers a check of n
// bytes can reach: its offsets, as far as a shift of half the size and
// more, with the size itself and the margins either side, so that a
// check fills and compares those alone.
static size_t span(size_t n) {
    size_t reach = 2 * n + 2 * edge + 160;
    return reach < sizeof target ? reach : sizeof target;
}

static void same(const char *what, size_t n, size_t a, size_t b) {
    volatile uint8_t *x = target, *y = expect;
    for (size_t i = 0; i < span(n); i++) {
        if (x[i] != y[i]) {
            if (bad++ < 10) {
                printf("%s of %zu bytes at offsets %zu and %zu: byte %zu differs\n", what, n, a, b, i);
            }

            return;
        }
    }
}

static void check_copy(size_t n, size_t a, size_t b, int moving) {
    volatile uint8_t *e = expect;
    fill(target, span(n), 1);
    fill(expect, span(n), 1);
    if (moving) { // within target: the expectation is made through a copy of the source first
        fill(source, span(n), 2);
        volatile uint8_t *t = target, *s = source;
        for (size_t i = 0; i < n; i++) {
            s[i] = t[edge + b + i];
        }

        for (size_t i = 0; i < n; i++) {
            e[edge + a + i] = s[i];
        }

        if (memmove(target + edge + a, target + edge + b, n) != target + edge + a && bad++ < 10) {
            printf("memmove of %zu bytes did not return its destination\n", n);
        }

        same("memmove", n, a, b);
        return;
    }

    fill(source, span(n), 3);
    volatile uint8_t *s = source;
    for (size_t i = 0; i < n; i++) {
        e[edge + a + i] = s[edge + b + i];
    }

    if (memcpy(target + edge + a, source + edge + b, n) != target + edge + a && bad++ < 10) {
        printf("memcpy of %zu bytes did not return its destination\n", n);
    }

    same("memcpy", n, a, b);
}

static void check_set(size_t n, size_t a, int value) {
    volatile uint8_t *e = expect;
    fill(target, span(n), 4);
    fill(expect, span(n), 4);
    for (size_t i = 0; i < n; i++) {
        e[edge + a + i] = (uint8_t)value;
    }

    if (memset(target + edge + a, value, n) != target + edge + a && bad++ < 10) {
        printf("memset of %zu bytes did not return its destination\n", n);
    }

    same("memset", n, a, (size_t)value);
#if defined(__APPLE__)
    if (value == 0) {
        fill(target, span(n), 4);
        bzero(target + edge + a, n);
        same("bzero", n, a, 0);
#if defined(__x86_64__)
        fill(target, span(n), 4);
        __bzero(target + edge + a, n);
        same("__bzero", n, a, 0);
#endif
    }

    static const uint8_t pattern[16] = { 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16 };
    fill(target, span(n), 4);
    for (size_t i = 0; i < n; i++) {
        e[edge + a + i] = pattern[i % 16];
    }

    memset_pattern16(target + edge + a, pattern, n);
    same("memset_pattern16", n, a, 0);
#endif
}

static int sign(int v) { return (v > 0) - (v < 0); }

static void check_compare(size_t n, size_t a, size_t b) {
    fill(source + edge + b, n, 5);
    fill(target + edge + a, n, 5);
    if (memcmp(target + edge + a, source + edge + b, n) != 0 || bcmp(target + edge + a, source + edge + b, n) != 0) {
        if (bad++ < 10) {
            printf("equal %zu bytes at offsets %zu and %zu compare unequal\n", n, a, b);
        }
    }

    size_t at[] = { 0, n / 2, n - 1 };
    for (int k = 0; k < 3 && n > 0; k++) {
        for (int up = 0; up < 2; up++) {
            fill(source + edge + b, n, 5);
            fill(target + edge + a, n, 5);
            target[edge + a + at[k]] = up ? 0xff : 0x00;
            source[edge + b + at[k]] = 0x80;
            int want = up ? 1 : -1;
            if (sign(memcmp(target + edge + a, source + edge + b, n)) != want || bcmp(target + edge + a, source + edge + b, n) == 0) {
                if (bad++ < 10) {
                    printf("%zu bytes at offsets %zu and %zu differing at %zu compare wrongly\n", n, a, b, at[k]);
                }
            }
        }
    }
}

// The functions over a text, a byte at a time, each byte read through
// a volatile pointer so that the compiler writes the loop as it stands.
static size_t slow_strlen(const char *text) {
    volatile const char *p = text;
    size_t n = 0;
    while (p[n] != 0) {
        n++;
    }

    return n;
}

static const char *slow_strchr(const char *text, int value) {
    volatile const char *p = text;
    for (size_t i = 0;; i++) {
        if (p[i] == (char)value) {
            return text + i;
        }

        if (p[i] == 0) {
            return NULL;
        }
    }
}

static const void *slow_memchr(const void *from, int value, size_t n) {
    volatile const uint8_t *p = from;
    for (size_t i = 0; i < n; i++) {
        if (p[i] == (uint8_t)value) {
            return (const uint8_t *)from + i;
        }
    }

    return NULL;
}

static int slow_strcmp(const char *a, const char *b) {
    volatile const uint8_t *x = (const uint8_t *)a, *y = (const uint8_t *)b;
    size_t i = 0;
    while (x[i] != 0 && x[i] == y[i]) {
        i++;
    }

    return sign((int)x[i] - (int)y[i]);
}

// write_text writes at p a text of n bytes, none of them zero nor the
// byte absent, the zero byte that ends it, and after that a byte that
// is not zero, which a read past the end would take for the text's.
static void write_text(volatile uint8_t *p, size_t n, unsigned seed, int after) {
    for (size_t i = 0; i < n; i++) {
        uint8_t b = (uint8_t)(seed * 31 + i * 7 + (i >> 8));
        p[i] = b == 0 || b == absent ? 1 : b;
    }

    p[n] = 0;
    if (after) {
        p[n + 1] = absent;
    }
}

static void wrong(const char *what, size_t n, size_t a, size_t b) {
    if (bad++ < 10) {
        printf("%s on a text of %zu bytes at offsets %zu and %zu differs from a byte at a time\n", what, n, a, b);
    }
}

// check_search holds strlen, strchr and memchr on the text at t, of n
// bytes, to a byte at a time, for each byte in looked.
static void check_search(const char *what, char *t, size_t n, size_t a, size_t b) {
    if (strlen(t) != slow_strlen(t)) {
        wrong(what, n, a, b);
    }

    int looked[] = { (uint8_t)t[0], (uint8_t)t[n / 2], (uint8_t)t[n > 0 ? n - 1 : 0], absent, 0, 0x100 | absent };
    for (int k = 0; k < 6; k++) {
        if (strchr(t, looked[k]) != slow_strchr(t, looked[k])) {
            wrong(what, n, a, b);
        }

        if (memchr(t, looked[k], n) != slow_memchr(t, looked[k], n) ||
            memchr(t, looked[k], n + 1) != slow_memchr(t, looked[k], n + 1)) {
            wrong(what, n, a, b);
        }
    }
}

// check_order holds strcmp on the texts at t and s to a byte at a time,
// each way round.
static void check_order(const char *what, const char *t, const char *s, size_t n, size_t a, size_t b) {
    if (sign(strcmp(t, s)) != slow_strcmp(t, s) || sign(strcmp(s, t)) != slow_strcmp(s, t)) {
        wrong(what, n, a, b);
    }
}

static void check_text(size_t n, size_t a, size_t b) {
    char *t = (char *)target + edge + a, *s = (char *)source + edge + b;
    write_text((uint8_t *)t, n, 8, 1);
    write_text((uint8_t *)s, n, 8, 1);
    check_search("a search", t, n, a, b);
    check_order("a comparison of equal texts", t, s, n, a, b);
    size_t at[] = { 0, n / 2, n - 1 };
    for (int k = 0; k < 3 && n > 0; k++) {
        uint8_t kept = (uint8_t)s[at[k]];
        s[at[k]] = (char)(kept == 0x80 ? 1 : kept ^ 0x80); // one of the two bytes above the half, so that the order is of unsigned bytes
        check_order("a comparison of texts that differ", t, s, n, a, b);
        s[at[k]] = 0; // one text ends where the other goes on
        check_order("a comparison with a shorter text", t, s, n, a, b);
        s[at[k]] = (char)kept;
    }
}

#if !defined(_WIN32)
// check_page_end holds the functions over a text to one that ends at
// the last byte of a page with no memory after it.
static void check_page_end(void) {
    size_t page = (size_t)sysconf(_SC_PAGESIZE);
    uint8_t *pages = mmap(NULL, 2 * page, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANON, -1, 0);
    if (pages == MAP_FAILED || mprotect(pages + page, page, PROT_NONE) != 0) {
        bad++;
        printf("no pages for the texts at a page's end\n");
        return;
    }

    for (size_t n = 0; n < page_end_sizes; n++) {
        char *t = (char *)pages + page - n - 1, *s = (char *)source + edge;
        write_text((uint8_t *)t, n, 9, 0);
        write_text((uint8_t *)s, n, 9, 1);
        check_search("a search at a page's end", t, n, 0, 0);
        check_order("a comparison at a page's end", t, s, n, 0, 0);
    }

    munmap(pages, 2 * page);
}
#endif

int main(void) {
    size_t large[] = { 255, 256, 257, 1000, 4096, 4097, 65536, 65537 };
    size_t sizes[300 + 8];
    size_t count = 0;
    for (size_t n = 0; n < 300; n++) {
        sizes[count++] = n;
    }

    for (int i = 0; i < 8; i++) {
        sizes[count++] = large[i];
    }

    for (size_t i = 0; i < count; i++) {
        size_t n = sizes[i], offsets = n > 300 ? 3 : 16;
        for (size_t a = 0; a < offsets; a++) {
            for (size_t b = 0; b < offsets; b++) {
                check_copy(n, a, b, 0);
                check_compare(n, a, b);
                check_text(n, a, b);
            }

            check_set(n, a, 0);
            check_set(n, a, 0xa5);
            check_set(n, a, 0x1a5); // a value past a byte, of which the low byte alone is stored
        }

        size_t shifts[] = { 1, 7, 16, 31, 33, 64, 65, n / 2 + 1 };
        for (int k = 0; k < 8; k++) { // the destination after the source, and before it
            size_t d = shifts[k];
            if (n + d + 2 * edge <= sizeof target) {
                check_copy(n, d, 0, 1);
                check_copy(n, 0, d, 1);
            }
        }
    }

#if !defined(_WIN32)
    check_page_end();
#endif
    printf("%s\n", bad ? "bad" : "ok");
    return 0;
}
`
	bin := buildProbe(t, filepath.Join(dir, "build"), probe)
	out, err := runProbe(bin)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if string(out) != "ok\n" {
		t.Fatalf("the memory functions differ from a byte at a time:\n%s", out)
	}
}

func TestRemoveAllDeep(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "tree")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}

	r, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 400; i++ {
		if err := r.Mkdir("a", 0o755); err != nil {
			t.Fatal(err)
		}

		sub, err := r.OpenRoot("a")
		if err != nil {
			t.Fatal(err)
		}

		r.Close()
		r = sub
	}

	r.Close()
	probe := `#include "snello.h"
#include <stdio.h>
#include <string.h>
static sn_chan *done;
static sn_string path;
static void run(void *arg) {
    (void)arg;
    sn_string failed = SN_STR("", 0), op = SN_STR("", 0);
    int64_t code = sn_os_removeAll(path, &failed, &op);
    printf("%lld", (long long)code);
    if (code != 0) {
        printf(" %.*s %.*s", (int)op.len, (const char *)op.ptr, (int)failed.len, (const char *)failed.ptr);
    }

    printf("\n");
    sn_string_drop(&failed);
    sn_string_drop(&op);
    sn_chan_send(done, &code);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    path = SN_STR(argv[1], (int64_t)strlen(argv[1]));
    done = sn_chan_make(sizeof(int64_t), 8, 1, "probe"); // buffered: the sender is done with it once its value is in
    sn_spawn(run, NULL, 0, 8, SN_UNBOUNDED);
    int64_t code;
    sn_chan_recv(done, &code);
    while (sn_tasks_running() > 0) { // a task that has sent its last word may still be ending: the probe's
        sn_sleep(1000000);           // deadline, not the finish's grace, bounds a task that never ends
    }

    sn_chan_drop(&done, SN_CHAN_BOTH); // after the tasks, as a task's own handle would keep it

    return sn_finish();
}
`
	bin := buildProbe(t, filepath.Join(dir, "build"), probe)
	out, err := testproc.Command(bin, root).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if string(out) != "0\n" {
		t.Fatalf("RemoveAll gave %q, want 0", out)
	}

	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Fatalf("the tree is still there: %v", err)
	}
}

// TestStaticNamesUnique holds the runtime to one static function of a
// name across its files. The analysis of a task's stack reads the
// linked binary by function name, and reads two local functions of one
// name as one, the deeper of the two, so that a task calling the
// shallow one is bounded by the other: a lock's spin read as the
// scheduler's, which looks at the sockets' poller, gave every task that
// takes a lock a deeper stack than it uses, and a socket's preparation
// read as the scheduler's start left the net programs unbounded.
func TestStaticNamesUnique(t *testing.T) {
	defined := map[string]string{}
	for name, data := range Files() {
		if filepath.Ext(name) != ".c" {
			continue
		}

		seen := map[string]bool{}
		for _, m := range staticFunction.FindAllSubmatch(data, -1) {
			f := string(m[1])
			if seen[f] {
				continue // a declaration before the definition
			}

			seen[f] = true
			if other, ok := defined[f]; ok {
				t.Errorf("%s and %s both define a static function %s", other, name, f)
			}

			defined[f] = name
		}
	}

	if len(defined) == 0 {
		t.Fatal("no static function found: the pattern no longer reads the runtime")
	}
}

// TestHandoff holds a waker that wakes from no lock to the handoff's
// promise: a task it took out while the task was running, as a task out
// of a park a kept wake ended is, goes on only once the waker is done
// with it. The waker here, a thread of the test's, takes the task out of
// its word and waits 50 ms before it wakes it, as a waker the system
// descheduled would; a task that went on meanwhile would end, and the
// runtime free it, before the wake read it.
// TestSmallStacks spawns tasks of every class of stack, a bound given
// as the analysis of a linked program gives one, twice over, so that
// stacks pass between the workers' caches and the pools; panics on a
// small stack under a mark, twice, with a drop deeper than the stack's
// bound, which a debug build stops for unless the panic runs on a stack
// of its own; and, in a debug build, checks a task that writes deeper
// than its bound stops the program.
func TestSmallStacks(t *testing.T) {
	probe := `#include "snello.h"
#include <stdio.h>
enum { rounds = 2, tasks = 20000 };
static const uint32_t bounds[] = {2000, 4000, 8000, 16000, 32000, 64000, SN_UNBOUNDED};
static sn_chan *done;
static int dropped;
// fill writes every byte of a stack's region, each a volatile store
// that no optimizer leaves out.
static void fill(volatile uint8_t *p, size_t n, uint8_t v) {
    for (size_t i = 0; i < n; i++) {
        p[i] = v;
    }
}
// work writes a quarter of its bound into its stack, the rest left to
// what a task runs besides.
static void work(void *arg) {
    uint32_t b = *(uint32_t *)arg;
    size_t n = b == SN_UNBOUNDED ? 16384 : b / 4;
    volatile uint8_t *buf = __builtin_alloca(n);
    fill(buf, n, 1);
    int64_t one = buf[n - 1];
    sn_chan_send(done, &one);
}
// deep_drop is a drop with a frame deeper than the bound of the task
// that panics.
static void deep_drop(void *p) {
    (void)p;
    volatile uint8_t frame[6000];
    fill(frame, sizeof frame, 2);
    dropped += frame[0] - 1;
}
static void boom(void *ctx) {
    void *self = NULL;
    sn_guard_at(&self, ctx, deep_drop);
    sn_panic(SN_STR("boom", 4));
}
static void catcher(void *arg) {
    (void)arg;
    for (int i = 0; i < 2; i++) {
        sn_string msg = SN_STR("", 0);
        int value;
        bool caught = sn_catch(boom, &value, &msg, false);
        printf("caught %d %.*s dropped %d\n", caught, (int)msg.len, (const char *)msg.ptr, dropped);
        sn_string_drop(&msg);
    }
    int64_t one = 1;
    sn_chan_send(done, &one);
}
static void too_deep(void *arg) {
    (void)arg;
    volatile uint8_t frame[1000];
    fill(frame, sizeof frame, 3);
    int64_t one = frame[0] - 2;
    sn_chan_send(done, &one);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    int n = (int)(sizeof bounds / sizeof bounds[0]);
    done = sn_chan_make(sizeof(int64_t), 8, rounds * tasks + 1, "probe"); // buffered: no task parks to send
    if (argc > 1) {
        sn_spawn(too_deep, NULL, 0, 8, 100);
        int64_t v;
        sn_chan_recv(done, &v);
        while (sn_tasks_running() > 0) { // a task that has sent its last word may still be ending: the probe's
            sn_sleep(1000000);           // deadline, not the finish's grace, bounds a task that never ends
        }

        sn_chan_drop(&done, SN_CHAN_BOTH); // after the tasks, as a task's own handle would keep it

        return sn_finish();
    }
    sn_spawn(catcher, NULL, 0, 8, 4000);
    int64_t v, sum = 0;
    sn_chan_recv(done, &v);
    for (int r = 0; r < rounds; r++) {
        for (int i = 0; i < tasks; i++) {
            sn_spawn(work, &bounds[i % n], sizeof bounds[i % n], 8, bounds[i % n]);
        }
        for (int i = 0; i < tasks; i++) {
            sn_chan_recv(done, &v);
            sum += v;
        }
    }
    printf("%lld\n", (long long)sum);
    while (sn_tasks_running() > 0) { // a task that has sent its last word may still be ending: the probe's
        sn_sleep(1000000);           // deadline, not the finish's grace, bounds a task that never ends
    }

    sn_chan_drop(&done, SN_CHAN_BOTH); // after the tasks, as a task's own handle would keep it

    return sn_finish();
}
`
	want := "caught 1 boom dropped 1\ncaught 1 boom dropped 2\n" + fmt.Sprint(2*20000) + "\n"
	for _, mode := range [][]string{{"-O1", "-DSN_DEBUG"}, {"-O2"}} {
		dir := filepath.Join(t.TempDir(), "build")
		bin := buildProbeAs(t, dir, probe, mode...)
		out, err := testproc.Command(bin).CombinedOutput()
		if err != nil || string(out) != want {
			t.Fatalf("%v: %v\n%s", mode, err, out)
		}
	}

	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	out, err := testproc.Command(bin, "deep").CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.Contains(string(out), "past the bound of 100 bytes") {
		t.Fatalf("a task past its bound in a debug build: %v\n%s", err, out)
	}
}

// TestPanicTrace walks the frames of a panic through the table a
// program carries: a function three calls deep in itself under main,
// each frame a line of the trace after the panic's own, innermost
// first, and no frame of the runtime or of what called main. The
// probe's table is written by hand over its own functions, in order of
// address as the compiler writes it, with the slide of zero a program
// not moved by the loader has, so that the runtime's walk and lookup
// are what the test holds, not the compiler's table.
func TestPanicTrace(t *testing.T) {
	probe := `#include "snello.h"
#include <string.h>
// The parts: two anchors, two rows, two frames, two functions, one file, and the strings.
enum { anchors_at = 0, rows_at = 48, frames_at = 64, functions_at = 96, files_at = 112, strings_at = 116, parts_room = 160 };
enum { function_room = 512 };
const sn_trace_table sn_trace = { (uintptr_t)&sn_trace, anchors_at, 2, rows_at, 2, frames_at, 2, functions_at, 2, files_at, 1, strings_at };
_Alignas(8) uint8_t sn_trace_parts[parts_room] = { 0 }; // defined, not tentative, so that it replaces the runtime's own; aligned as the compiler writes it
#if defined(__GNUC__) && !defined(__clang__)
#pragma GCC diagnostic ignored "-Winfinite-recursion" // gcc reads deep's recursion, which ends at zero, as endless
#endif
__attribute__((noinline)) static int deep(int n) {
    if (n > 0) {
        int r = deep(n - 1);
        __asm__ volatile("" ::: "memory");
        return r + 1;
    }

    sn_panic(SN_STR("boom", 4));
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    sn_trace_anchor of_deep = { (uintptr_t)deep, function_room, 0, 1 }, of_main = { (uintptr_t)main, function_room, 1, 1 };
    bool deep_first = of_deep.address < of_main.address;
    sn_trace_anchor anchors[2] = { deep_first ? of_deep : of_main, deep_first ? of_main : of_deep };
    sn_trace_row rows[2] = { { 0, 0 }, { 0, 1 } };
    sn_trace_frame frames[2] = { { 0, 0, 10, SN_TRACE_NONE }, { 1, 0, 20, SN_TRACE_NONE } };
    sn_trace_function functions[2] = { { 0, 0 }, { 5, 5 } };
    int32_t files[1] = { 10 };
    memcpy(sn_trace_parts + anchors_at, anchors, sizeof anchors);
    memcpy(sn_trace_parts + rows_at, rows, sizeof rows);
    memcpy(sn_trace_parts + frames_at, frames, sizeof frames);
    memcpy(sn_trace_parts + functions_at, functions, sizeof functions);
    memcpy(sn_trace_parts + files_at, files, sizeof files);
    memcpy(sn_trace_parts + strings_at, "deep\0main\0probe.snello", 23);
    deep(3); // not returned, which would make the call a jump and leave main no frame
    return 0;
}
`
	bin := buildProbeAs(t, filepath.Join(t.TempDir(), "build"), probe, "-O1", "-DSN_DEBUG", "-fno-omit-frame-pointer")
	out, err := testproc.Command(bin).CombinedOutput()
	want := "panic: boom\n" + strings.Repeat("\tdeep at probe.snello:10\n", 4) + "\tmain at probe.snello:20\n"
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 || string(out) != want {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestCatchReport catches a panic under a mark that reports it, a
// task's handle's: the panic's line is printed once per panic, before
// what the program prints next, and the count of contained panics grows
// by one each; and under one that does not, a test's catch, which
// prints nothing and is counted all the same.
func TestCatchReport(t *testing.T) {
	probe := `#include "snello.h"
#include <stdio.h>
static sn_chan *done;
static void boom(void *ctx) {
    (void)ctx;
    sn_panic(SN_STR("boom", 4));
}
static void catcher(void *arg) {
    (void)arg;
    for (int i = 0; i < 2; i++) {
        sn_string msg = SN_STR("", 0);
        bool caught = sn_catch(boom, NULL, &msg, true);
        printf("caught %d %.*s contained %lld\n", caught, (int)msg.len, (const char *)msg.ptr, (long long)sn_panics_contained());
        sn_string_drop(&msg);
    }
    sn_string quiet = SN_STR("", 0);
    bool caught = sn_catch(boom, NULL, &quiet, false);
    printf("quiet %d %.*s contained %lld\n", caught, (int)quiet.len, (const char *)quiet.ptr, (long long)sn_panics_contained());
    sn_string_drop(&quiet);
    int64_t one = 1;
    sn_chan_send(done, &one);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    done = sn_chan_make(sizeof(int64_t), 8, 1, "probe");
    sn_spawn(catcher, NULL, 0, 8, SN_UNBOUNDED);
    int64_t v;
    sn_chan_recv(done, &v);
    while (sn_tasks_running() > 0) { // a task that has sent its last word may still be ending: the probe's
        sn_sleep(1000000);           // deadline, not the finish's grace, bounds a task that never ends
    }

    sn_chan_drop(&done, SN_CHAN_BOTH); // after the tasks, as a task's own handle would keep it

    return sn_finish();
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	out, err := testproc.Command(bin).CombinedOutput()
	want := "panic: boom\ncaught 1 boom contained 1\npanic: boom\ncaught 1 boom contained 2\nquiet 1 boom contained 3\n"
	if err != nil || string(out) != want {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestHandoff(t *testing.T) {
	probe := `#include "internal.h"
#include "probe.h"
#include <stdio.h>
static _Atomic uintptr_t word;
static sn_handoff woken;
static _Atomic int ended;
static int ended_at_wake = -1;
static sn_chan *done;
static void *waker(void *arg) {
    (void)arg;
    uintptr_t task;
    while ((task = atomic_exchange(&word, 0)) == 0) {
        sn_spin_hint();
    }

    sn_sleep_ns(50000000);
    ended_at_wake = atomic_load(&ended);
    sn_handoff_wake(&woken, (sn_task *)task);
    sn_outside(-1);
    return NULL;
}
static void run(void *arg) {
    (void)arg;
    sn_outside(1);
    atomic_store(&word, (uintptr_t)sn_self());
    while (atomic_load(&word) != 0) { // taken out while running, never parked
        sn_spin_hint();
    }

    sn_handoff_wait(&woken);
    atomic_store(&ended, 1);
    int64_t one = 1;
    sn_chan_send(done, &one);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    done = sn_chan_make(sizeof(int64_t), 8, 1, "probe");
    probe_thread id = probe_thread_start(waker, NULL);
    sn_spawn(run, NULL, 0, 8, SN_UNBOUNDED);
    int64_t got;
    sn_chan_recv(done, &got);
    probe_thread_join(id);
    printf("ended before the wake: %d\n", ended_at_wake);
    while (sn_tasks_running() > 0) { // a task that has sent its last word may still be ending: the probe's
        sn_sleep(1000000);           // deadline, not the finish's grace, bounds a task that never ends
    }

    sn_chan_drop(&done, SN_CHAN_BOTH); // after the tasks, as a task's own handle would keep it

    return sn_finish();
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	out, err := testproc.Command(bin).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if string(out) != "ended before the wake: 0\n" {
		t.Fatalf("got %q: the task went on before its waker was done with it", out)
	}
}

// TestOnce has sixteen threads call one setup at once, a setup slow
// enough that the others sleep on its word, and holds the setup to
// running once and every caller to returning only after it ran; a
// caller after the setup finds it done.
func TestOnce(t *testing.T) {
	probe := `#include "internal.h"
#include "probe.h"
#include <stdio.h>
enum { threads = 16, setup_ns = 20000000 };
static sn_once once = SN_ONCE_INIT;
static _Atomic int runs, early;
static void setup(void) {
    sn_sleep_ns(setup_ns);
    atomic_fetch_add(&runs, 1);
}
static void *call(void *arg) {
    (void)arg;
    sn_once_call(&once, setup);
    if (atomic_load(&runs) != 1) {
        atomic_fetch_add(&early, 1);
    }
    return NULL;
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    probe_thread ids[threads];
    for (int i = 0; i < threads; i++) {
        ids[i] = probe_thread_start(call, NULL);
    }

    for (int i = 0; i < threads; i++) {
        probe_thread_join(ids[i]);
    }

    sn_once_call(&once, setup);
    printf("runs %d, early %d\n", atomic_load(&runs), atomic_load(&early));
    return sn_finish();
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	out, err := runProbe(bin)
	if err != nil || string(out) != "runs 1, early 0\n" {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestQueueLockUnderContention has eight threads take and give one
// queue lock two hundred thousand times each, the holder yielding its
// processor now and then so that the contenders run out of spin and
// sleep on the lock's word, and holds the lock to a count that adds up;
// a sleeper left behind would be a lost wake, a thread that never
// returns, which the deadline on the run turns into a failure. A second
// run has two threads and a holder that sleeps while holding, so that
// every take goes through the sleep.
func TestQueueLockUnderContention(t *testing.T) {
	probe := `#include "internal.h"
#include "probe.h"
#include <stdio.h>
#include <stdlib.h>
static sn_qlock lock;
static int64_t count;
static int threads, rounds, holds;
static void *contend(void *arg) {
    (void)arg;
    for (int i = 0; i < rounds; i++) {
        sn_qlock_take(&lock);
        count++;
        if (i % 64 == 0) {
            if (holds > 0) {
                sn_sleep_ns((int64_t)holds * 1000); // held long enough for every contender to sleep
            } else {
                sn_yield();
            }
        }

        sn_qlock_give(&lock);
    }

    return NULL;
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    sn_sched_start(); // the workers, whose count lets a contender spin
    threads = atoi(argv[1]);
    rounds = atoi(argv[2]);
    holds = atoi(argv[3]);
    sn_qlock_init(&lock);
    probe_thread ids[64];
    for (int i = 0; i < threads; i++) {
        ids[i] = probe_thread_start(contend, NULL);
    }

    for (int i = 0; i < threads; i++) {
        probe_thread_join(ids[i]);
    }

    printf("count %lld\n", (long long)count);
    return sn_finish();
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	for _, c := range []struct {
		threads, rounds, holds int
	}{{8, 200000, 0}, {2, 20000, 1}} {
		out, err := runProbe(bin, strconv.Itoa(c.threads), strconv.Itoa(c.rounds), strconv.Itoa(c.holds))
		want := fmt.Sprintf("count %d\n", c.threads*c.rounds)
		if err != nil || string(out) != want {
			t.Fatalf("%d threads: %v\n%s", c.threads, err, out)
		}
	}
}

// TestLockHandsOff has tasks take and give one sync lock, each holding
// it through a short sleep now and then, so that the others park on it
// and the one an unlock wakes finds it taken again by the unlocker:
// beaten, it marks the word, and the next unlock hands the word to it
// and steps aside. The probe holds the lock to a count that adds up,
// and the scheduler to having settled a step aside, on any number of
// cores; a lost wake leaves a task parked, which the run's deadline
// turns into a failure.
func TestLockHandsOff(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
#include <stdlib.h>
static int64_t lock;
static int64_t count;
static _Atomic int64_t done;
static int rounds;
static void contend(void *arg) {
    (void)arg;
    for (int i = 0; i < rounds; i++) {
        sn_sync_lock(lock);
        count++;
        if (i % 64 == 0) {
            sn_sleep(1000); // held while the task sleeps: the others park, and the one woken finds it taken
        }

        sn_sync_unlock(lock);
    }

    atomic_fetch_add(&done, 1);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    int tasks = atoi(argv[1]);
    rounds = atoi(argv[2]);
    lock = sn_sync_newLock();
    for (int i = 0; i < tasks; i++) {
        sn_spawn(contend, NULL, 0, 8, SN_UNBOUNDED);
    }

    while (atomic_load(&done) < tasks) {
        sn_sleep(1000000);
    }

    printf("count %lld, stepped aside %s\n", (long long)count, sn_sched_stepped() > 0 ? "yes" : "no");
    sn_sync_freeLock(lock);
    return sn_finish();
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	const tasks, rounds = 8, 2000
	out, err := runProbe(bin, strconv.Itoa(tasks), strconv.Itoa(rounds))
	want := fmt.Sprintf("count %d, stepped aside yes\n", tasks*rounds)
	if err != nil || string(out) != want {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestWakeAfterWaitEnds has tasks leave a channel wait and end at once,
// many times over, while their wakers are still finishing the wake, in
// a debug build whose runtime stops the program when a wake reaches a
// task that has ended: each receiver carries a kept wake into its wait,
// so its park returns at once, into the few instructions of the waker's
// claim, and the wait's handoff keeps it there until the claim is done,
// so the stop never comes. The rounds run in wakeRuns processes. A
// receiver not ended ending_ns after the rounds lost its wake: the
// probe writes each task not ended with its state, as the debug
// build's list of its tasks holds them, read with the workers idle. A
// sender that lost its wake never sends its word, and leaves main in
// the rounds, which the probe's deadline ends with the threads' stacks.
func TestWakeAfterWaitEnds(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
#include <string.h>
enum { rounds = 20000 };
static const int64_t ending_ns = 10000000000; // after the rounds, a task not ended within it lost its wake
static sn_chan *ch, *done;
static void receiver(void *arg) {
    (void)arg;
    sn_wake(sn_self()); // a wake kept for its park: the park returns at once, into the waker's claim
    int64_t v;
    sn_chan_recv(ch, &v); // woken by the sender, and gone before the sender has queued it, when it can
}
static void sender(void *arg) {
    (void)arg;
    int64_t v = 1;
    sn_chan_send(ch, &v);
    int64_t one = 1;
    sn_chan_send(done, &one);
}
static uintptr_t word(uintptr_t at) { uintptr_t w; memcpy(&w, (const void *)at, sizeof w); return w; }
static const char *role(uintptr_t run) {
    if (run == (uintptr_t)receiver) {
        return "receiver";
    }

    if (run == (uintptr_t)sender) {
        return "sender";
    }

    return "other";
}
static const char *state_name(const sn_debugger_table *d, int state) {
    if (state == d->running) {
        return "running";
    }

    if (state == d->runnable) {
        return "runnable";
    }

    if (state == d->parking) {
        return "parking";
    }

    if (state == d->parked) {
        return "parked";
    }

    return "unknown";
}
// unended writes each task that has not ended with its state, from the debug build's list of its tasks, read
// with the workers idle: whether the receiver that lost its wake waits for one or was queued
static void unended(void) {
    const sn_debugger_table *d = &sn_debugger;
    for (uintptr_t task = word((uintptr_t)d->tasks); task != 0; task = word(task + (uintptr_t)d->next)) {
        int state;
        memcpy(&state, (const void *)(task + (uintptr_t)d->state), sizeof state);
        int without_wake = state & ~d->woken;
        if (without_wake == d->done || task == (uintptr_t)sn_self()) {
            continue;
        }

        const char *kept = (state & d->woken) != 0 ? ", with a wake kept" : "";
        printf("a task did not end: the %s, %s%s\n", role(word(task + (uintptr_t)d->run)), state_name(d, without_wake), kept);
    }
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    ch = sn_chan_make(sizeof(int64_t), 8, 0, "probe");
    done = sn_chan_make(sizeof(int64_t), 8, 1, "probe");
    for (int r = 0; r < rounds; r++) {
        if (r % 2 == 0) { // the receiver first, so that the sender wakes it, and the other way round
            sn_spawn(receiver, NULL, 0, 8, SN_UNBOUNDED);
            sn_spawn(sender, NULL, 0, 8, SN_UNBOUNDED);
        } else {
            sn_spawn(sender, NULL, 0, 8, SN_UNBOUNDED);
            sn_spawn(receiver, NULL, 0, 8, SN_UNBOUNDED);
        }

        int64_t got;
        sn_chan_recv(done, &got);
    }

    printf("rounds %d\n", rounds);
    int64_t ending_by = sn_time_mono() + ending_ns;
    while (sn_tasks_running() > 0) { // a task that has sent its last word may still be ending
        if (sn_time_mono() > ending_by) {
            unended();
            return 1;
        }

        sn_sleep(1000000);
    }

    sn_chan_drop(&ch, SN_CHAN_BOTH);
    sn_chan_drop(&done, SN_CHAN_BOTH); // after the tasks, as a task's own handle would keep it

    return sn_finish();
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	for run := range wakeRuns {
		out, err := runProbe(bin)
		if err != nil || string(out) != "rounds 20000\n" {
			t.Fatalf("run %d: %v\n%s", run, err, out)
		}
	}
}

// TestCancelRaces holds the scopes of scope.c to their races: a cancel
// of a group against a sender for the one wait of a member receiving,
// with both the member and the sender in the group, so that whichever
// loses the wait is woken by the cancel instead, and a group's Add
// against a member that ends at once, which the handle channel's word
// settles with one compare-and-swap; twenty thousand rounds of each,
// which must neither hang, crash nor leak.
func TestCancelRaces(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
enum { rounds = 20000 };
static sn_chan *quiet;
static int64_t taken, cut;
static void member(void *p) {
    sn_chan *h = *(sn_chan **)p;
    int64_t v;
    int64_t r = sn_chan_recv(quiet, &v) ? 2 : 1; // the value, or the cancel
    sn_chan_offer(h, &r);
    sn_chan_drop(&h, SN_CHAN_BOTH);
}
static void sender(void *p) {
    sn_chan *h = *(sn_chan **)p;
    int64_t v = 7;
    sn_chan_send(quiet, &v); // taken by the member, or dropped once the cancel reaches it
    int64_t r = 0;
    sn_chan_offer(h, &r);
    sn_chan_drop(&h, SN_CHAN_BOTH);
}
static void quick(void *p) {
    sn_chan *h = *(sn_chan **)p;
    int64_t r = 3;
    sn_chan_offer(h, &r);
    sn_chan_drop(&h, SN_CHAN_BOTH);
}
static int64_t join(sn_chan *h) {
    int64_t r;
    sn_chan_recv(h, &r);
    sn_chan_drop(&h, SN_CHAN_BOTH);
    return r;
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    quiet = sn_chan_make(sizeof(int64_t), 8, 0, "probe");
    for (int r = 0; r < rounds; r++) {
        int64_t g = sn_task_newScope();
        sn_chan *m = sn_chan_handle(sizeof(int64_t), 8, "probe");
        sn_chan *s = sn_chan_handle(sizeof(int64_t), 8, "probe");
        sn_spawn_handle(member, &m, sizeof m, 8, SN_UNBOUNDED, m);
        sn_task_adopt(g, m);
        sn_spawn_handle(sender, &s, sizeof s, 8, SN_UNBOUNDED, s);
        sn_task_adopt(g, s);
        sn_task_cancelScope(g);
        if (join(m) == 2) {
            taken++;
        } else {
            cut++;
        }

        join(s);
        sn_task_dropScope(g);
    }

    for (int r = 0; r < rounds; r++) {
        int64_t g = sn_task_newScope();
        sn_chan *q = sn_chan_handle(sizeof(int64_t), 8, "probe");
        sn_spawn_handle(quick, &q, sizeof q, 8, SN_UNBOUNDED, q);
        sn_task_adopt(g, q);
        sn_task_cancelScope(g);
        if (join(q) != 3) {
            printf("a quick member lost its result\n");
        }

        sn_task_dropScope(g);
    }

    printf("rounds %d, %s\n", rounds, taken > 0 && cut > 0 ? "both ways" : "one way");
    while (sn_tasks_running() > 0) {
        sn_sleep(1000000);
    }

    sn_chan_drop(&quiet, SN_CHAN_BOTH);
    return sn_finish();
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	out, err := runProbe(bin)
	if err != nil || !strings.HasPrefix(string(out), "rounds 20000, ") {
		t.Fatalf("%v\n%s", err, out)
	}

	t.Log(strings.TrimSpace(string(out)))
}

// TestScopeDeadlineRaces holds the deadlines of scope.c to their races
// with the scopes' releases: a Within whose body returns as its deadline
// fires, so that the leave and the firing let the scope's holds go at
// once; an inner Within left while the outer's deadline cancels it; and
// a group cancelled from another task while its member enters and
// leaves Withins; thousands of rounds, which must neither hang nor
// crash, and leave no task running; in a debug build, which counts the
// scopes among the program's blocks, nor leave a scope unfreed.
func TestScopeDeadlineRaces(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
enum { rounds = 2000 };
static const int64_t hour = 3600000000000LL;
static sn_chan *done;
static void withins(void *arg) {
    (void)arg;
    for (int i = 0; i < 4; i++) {
        sn_task_enter(20000 + 7000 * i); // the body sleeps for about the deadline: either may come first
        sn_sleep(20000);
        sn_task_leave();
    }

    sn_task_enter(30000);
    sn_task_enter(hour); // the inner, left as the outer's deadline cancels both
    sn_sleep(30000);
    sn_task_leave();
    sn_task_leave();
    int64_t one = 1;
    sn_chan_send(done, &one);
}
static void member(void *p) {
    sn_chan *h = *(sn_chan **)p;
    for (int i = 0; i < 20; i++) {
        sn_task_enter(hour);
        sn_sleep(2000);
        sn_task_leave();
    }

    int64_t r = 0;
    sn_chan_offer(h, &r);
    sn_chan_drop(&h, SN_CHAN_BOTH);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    done = sn_chan_make(sizeof(int64_t), 8, 1, "probe");
    for (int r = 0; r < rounds; r++) {
        sn_spawn(withins, NULL, 0, 8, SN_UNBOUNDED);
        int64_t got;
        sn_chan_recv(done, &got);
    }

    for (int r = 0; r < rounds; r++) {
        int64_t g = sn_task_newScope();
        sn_chan *m = sn_chan_handle(sizeof(int64_t), 8, "probe");
        sn_spawn_handle(member, &m, sizeof m, 8, SN_UNBOUNDED, m);
        sn_task_adopt(g, m);
        sn_sleep(1000 * (r % 40));
        sn_task_cancelScope(g);
        int64_t got;
        sn_chan_recv(m, &got);
        sn_chan_drop(&m, SN_CHAN_BOTH);
        sn_task_dropScope(g);
    }

    printf("rounds %d\n", rounds);
    while (sn_tasks_running() > 0) {
        sn_sleep(1000000);
    }

    sn_chan_drop(&done, SN_CHAN_BOTH);
    return sn_finish();
}
`
	for _, mode := range [][]string{nil, {"-O1", "-DSN_DEBUG", "-fno-omit-frame-pointer"}} {
		bin := buildProbeAs(t, filepath.Join(t.TempDir(), "build"), probe, mode...)
		out, err := runProbe(bin)
		if err != nil || string(out) != "rounds 2000\n" {
			t.Fatalf("%v: %v\n%s", mode, err, out)
		}
	}
}

// TestDebuggerTable holds the table a debug build publishes for a
// debugger's script to the runtime it describes: a task parked on a
// channel is on the list, parked; the switch's caller resumes past the
// saved return address and below its own frame; and the frame pointer
// and return address its saved context holds at the published offsets
// lead, frame by frame, by the walk the script makes, to the task's
// own function.
func TestDebuggerTable(t *testing.T) {
	if runtime.GOOS == windowsOS {
		t.Skip("the walk is the one lldb's and gdb's script makes; on Windows cdb unwinds, since x86-64's frame pointers make no chain there")
	}

	probe := `#include "internal.h"
#include <stdio.h>
#include <string.h>
enum { reach = 256, deepest = 16, frame_align = 16 };
static sn_chan *ch;
static __attribute__((noinline)) void receiver(void *arg) {
    (void)arg;
    int64_t v;
    sn_chan_recv(ch, &v);
}
static uintptr_t word(uintptr_t at) { uintptr_t w; memcpy(&w, (const void *)at, sizeof w); return w; }
int main(int argc, char **argv) {
    sn_init(argc, argv);
    ch = sn_chan_make(sizeof(int64_t), 8, 0, "probe");
    sn_spawn(receiver, NULL, 0, 8, SN_UNBOUNDED);
    const sn_debugger_table *d = &sn_debugger;
    uintptr_t found = 0;
    for (int tries = 0; found == 0 && tries < 1000; tries++) {
        sn_sleep(1000000);
        for (uintptr_t task = word((uintptr_t)d->tasks); task != 0; task = word(task + (uintptr_t)d->next)) {
            int state;
            memcpy(&state, (const void *)(task + (uintptr_t)d->state), sizeof state);
            if (word(task + (uintptr_t)d->run) == (uintptr_t)receiver && (state & ~d->woken) == d->parked) {
                found = task;
            }
        }
    }

    if (found == 0) {
        printf("the receiver is not on the list, parked\n");
        return 1;
    }

    uintptr_t sp = word(found + (uintptr_t)d->sp), fp = word(sp + (uintptr_t)d->saved_fp), last = sp;
    if (d->resumed_sp <= d->saved_pc || fp < sp + (uintptr_t)d->resumed_sp) {
        printf("the switch's caller resumes at %d, not between the saved return address and its frame\n", (int)d->resumed_sp);
        return 1;
    }

    bool reached = false;
    for (int i = 0; i < deepest && fp != 0 && fp % frame_align == 0 && fp > last && fp - sp < (uintptr_t)d->stack_room; i++) {
        uintptr_t ret = word(fp + sizeof(uintptr_t));
        if (ret > (uintptr_t)receiver && ret - (uintptr_t)receiver < reach) {
            reached = true;
        }

        last = fp;
        fp = word(fp);
    }

    printf(reached ? "reached\n" : "not reached\n");
    int64_t one = 1;
    sn_chan_send(ch, &one);
    while (sn_tasks_running() > 0) {
        sn_sleep(1000000);
    }

    sn_chan_drop(&ch, SN_CHAN_BOTH); // after the tasks, as a task's own handle would keep it

    return sn_finish();
}
`
	bin := buildProbeAs(t, filepath.Join(t.TempDir(), "build"), probe, "-O1", "-DSN_DEBUG", "-fno-omit-frame-pointer") // as every build compiles the runtime, which x86-64's compilers otherwise drop the frame pointer from
	out, err := runProbe(bin)
	if err != nil || string(out) != "reached\n" {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestDebuggerListHeld holds a debug build's list of tasks to the
// records still held: once many more tasks have ended than the workers
// keep unfreed, the list a debugger's script walks holds at most the
// records the workers keep and the main task's, and each one listed is
// a task of the probe's that ended, since a record is unlinked before
// it is freed, and a debugger reads no freed record. The list is read
// with every task ended and every worker idle, so nothing changes it.
func TestDebuggerListHeld(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
#include <string.h>
enum { kept_most = 1024, spawned_per_kept = 4 }; // a worker keeps its last ended tasks unfreed: four times as many end
static void ends(void *arg) { (void)arg; }
static uintptr_t word(uintptr_t at) { uintptr_t w; memcpy(&w, (const void *)at, sizeof w); return w; }
// record_held reports whether the record at task is one a task of the probe's left as it ended
static bool record_held(const sn_debugger_table *d, uintptr_t task) {
    int state;
    memcpy(&state, (const void *)(task + (uintptr_t)d->state), sizeof state);
    return word(task + (uintptr_t)d->run) == (uintptr_t)ends && (state & ~d->woken) == d->done;
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    int64_t spawned = 0;
    do { // the first spawn starts the workers, whose count is read as they may grow
        sn_spawn(ends, NULL, 0, 8, SN_UNBOUNDED);
        spawned++;
    } while (spawned < spawned_per_kept * kept_most * sn_sched_workers());

    while (sn_tasks_running() > 0) {
        sn_sleep(1000000);
    }

    atomic_thread_fence(memory_order_acquire); // the counts read, the list's last changes are seen
    const sn_debugger_table *d = &sn_debugger;
    int64_t listed = 0, most = kept_most * sn_sched_workers() + 1; // and the main task's
    for (uintptr_t task = word((uintptr_t)d->tasks); task != 0 && listed <= most; task = word(task + (uintptr_t)d->next)) {
        listed++;
        if (task != (uintptr_t)sn_self() && !record_held(d, task)) {
            printf("record %lld is no ended task's\n", (long long)listed);
            return 1;
        }
    }

    if (listed <= most) {
        printf("held\n");
    } else {
        printf("more than %lld listed\n", (long long)most);
    }

    return sn_finish();
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	out, err := runProbe(bin)
	if err != nil || string(out) != "held\n" {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestSlotTakenOnce has a task wake its partner into its worker's slot
// many times over, sometimes parking at once, so that the worker takes
// the slot itself, and sometimes computing a few microseconds first, so
// that an idle worker takes it: the partner counts its runs, and the
// count holds the slot to one take per wake, neither lost nor doubled,
// in a debug build whose runtime stops the program when a wake reaches
// a task that has ended.
func TestSlotTakenOnce(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
enum { rounds = 20000 };
static sn_chan *go, *go_in, *back, *back_out, *done; // a handle a task, as a program's tasks hold them
static _Atomic int64_t runs;
static void partner(void *arg) {
    (void)arg;
    int64_t v;
    while (sn_chan_recv(go_in, &v)) {
        atomic_fetch_add(&runs, 1);
        sn_chan_send(back_out, &v);
    }

    sn_chan_drop(&go_in, SN_CHAN_RECV);
    sn_chan_drop(&back_out, SN_CHAN_SEND);
    int64_t one = 1;
    sn_chan_send(done, &one);
}
static void waker(void *arg) {
    (void)arg;
    for (int64_t r = 0; r < rounds; r++) {
        sn_chan_send(go, &r); // wakes the partner into this worker's slot
        if (r % 2 == 0) {
            volatile int64_t spin = 0;
            while (spin < 4000) { // a few microseconds without parking: a thief takes the slot
                spin++;
            }
        }

        int64_t v;
        sn_chan_recv(back, &v); // parks: the slot's task runs here, unless a thief took it
    }

    sn_chan_drop(&go, SN_CHAN_SEND); // the partner's receive ends
    sn_chan_drop(&back, SN_CHAN_RECV);
    int64_t one = 1;
    sn_chan_send(done, &one);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    go = sn_chan_make(sizeof(int64_t), 8, 0, "probe");
    go_in = sn_chan_clone(go, SN_CHAN_RECV);
    go = sn_chan_narrow(go, SN_CHAN_SEND);
    back = sn_chan_make(sizeof(int64_t), 8, 0, "probe");
    back_out = sn_chan_clone(back, SN_CHAN_SEND);
    back = sn_chan_narrow(back, SN_CHAN_RECV);
    done = sn_chan_make(sizeof(int64_t), 8, 1, "probe");
    sn_spawn(partner, NULL, 0, 8, SN_UNBOUNDED);
    sn_spawn(waker, NULL, 0, 8, SN_UNBOUNDED);
    int64_t got;
    sn_chan_recv(done, &got); // both tasks have said their last word, and end
    sn_chan_recv(done, &got);
    while (sn_tasks_running() > 0) { // a task that has sent its last word may still be ending: the probe's
        sn_sleep(1000000);           // deadline, not the finish's grace, bounds a task that never ends
    }

    printf("runs %lld\n", (long long)atomic_load(&runs));
    sn_chan_drop(&done, SN_CHAN_BOTH);
    return sn_finish();
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	out, err := runProbe(bin)
	if err != nil || string(out) != "runs 20000\n" {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestWorkerAddedWhenHeld spawns a task that computes without a wait on
// every core and has the main task sleep a hundred milliseconds: with
// every worker held, the monitor starts one more, which runs the main
// task when its sleep ends, within a few milliseconds of the hundred
// on a quiet machine and well within a second on a loaded one. Without
// it the main task never ran again.
func TestWorkerAddedWhenHeld(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
static void spin(void *arg) {
    (void)arg;
    volatile int64_t x = 0;
    for (;;) {
        x++;
    }
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    for (int64_t i = 0; i < sn_cores(); i++) {
        sn_spawn(spin, NULL, 0, 8, SN_UNBOUNDED);
    }

    int64_t start = sn_time_mono();
    sn_sleep(100000000);
    printf("ran again after %lld ms\n", (long long)((sn_time_mono() - start) / 1000000));
    return 0;
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	out, err := runProbe(bin)
	var ms int
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if _, err := fmt.Sscanf(string(out), "ran again after %d ms", &ms); err != nil || ms < 100 || ms > 1000 {
		t.Fatalf("the main task ran again after %d ms, wanted a hundred and a few, a hundred and fifteen on a quiet machine: %s", ms, out)
	}
}

// TestWorkersBlockedInRead has a task on every core block in a read of
// a pipe that nothing writes to, as a bound function that blocks holds
// its worker: the main task's wake from its sleep is what the monitor
// adds a worker for, and the task it then spawns follows it on that
// worker, before the main task writes to the pipe and lets the readers
// go.
func TestWorkersBlockedInRead(t *testing.T) {
	probe := `#include "internal.h"
#include "probe.h"
#include <stdio.h>
static int fds[2];
static _Atomic int64_t ran_at;
static void reader(void *arg) {
    (void)arg;
    char b;
    (void)probe_read(fds[0], &b, 1); // blocks in the system, holding its worker
}
static void flag(void *arg) {
    (void)arg;
    atomic_store(&ran_at, sn_time_mono());
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    if (probe_pipe(fds) != 0) {
        return 1;
    }

    int64_t n = sn_cores();
    for (int64_t i = 0; i < n; i++) {
        sn_spawn(reader, NULL, 0, 8, SN_UNBOUNDED);
    }

    sn_sleep(30000000); // every reader is in its read by now
    int64_t start = sn_time_mono();
    sn_spawn(flag, NULL, 0, 8, SN_UNBOUNDED);
    while (atomic_load(&ran_at) == 0 && sn_time_mono() - start < 5000000000) {
        sn_sleep(1000000);
    }

    int64_t at = atomic_load(&ran_at);
    for (int64_t i = 0; i < n; i++) {
        (void)probe_write(fds[1], "x", 1); // the readers go
    }

    printf("ran after %lld ms\n", at == 0 ? -1LL : (long long)((at - start) / 1000000));
    return 0;
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	out, err := runProbe(bin)
	var ms int
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if _, err := fmt.Sscanf(string(out), "ran after %d ms", &ms); err != nil || ms < 0 || ms > 60 {
		t.Fatalf("the task ran after %d ms with every worker blocked in a read, wanted within a few tens: %s", ms, out)
	}
}

// heldFunction matches a function of the runtime marked SN_HELD or
// SN_HELD_STATIC, which the scheduler never preempts a task inside:
// its name, for TestHeldSection to find in the binary.
var heldFunction = regexp.MustCompile(`(?m)^SN_HELD(?:_STATIC)?\s+(?:static\s+)?(?:_Noreturn\s+)?[A-Za-z_][\w \*]*?[ \*](\w+)\(`)

// TestHeldSection builds a probe as a release build is built, with and
// without link-time optimization, and reads its symbols: every
// function the runtime marks held that the compiler kept as a function
// of its own lies in the held section, and so does the switch, which
// the assembly puts there, so that none is in the code section, the
// only code a task is preempted in (sched.c, preempt_safe); and neither
// is a function of the runtime that is not held, kept a function of its
// own, nor the probe's own main, which opens nothing: the runtime as it
// is compiled is closed, every function of it. A compiler that cloned
// or moved one into the code section would silently break the
// preemption.
func TestHeldSection(t *testing.T) {
	var nm []string
	var held, open string
	switch runtime.GOOS {
	case darwinOS:
		nm, held, open = []string{"nm", "-m"}, "(__TEXT,__sn_held)", "(__TEXT,__sn_code)"
	case "linux":
		nm, held, open = []string{"nm", "-S", "--format=sysv"}, ".sn_held", ".sn_code"
	default:
		t.Skip("no symbol listing with sections here")
	}

	if _, err := exec.LookPath(nm[0]); err != nil {
		t.Skip("no nm")
	}

	marked := map[string]bool{"sn_switch": true}
	for name, data := range Files() {
		if filepath.Ext(name) != ".c" {
			continue
		}

		for _, m := range heldFunction.FindAllSubmatch(data, -1) {
			marked[string(m[1])] = true
		}
	}

	if len(marked) < 100 {
		t.Fatalf("only %d functions marked held: the pattern no longer reads the runtime", len(marked))
	}

	probe := `#include "internal.h"
// A function of the runtime's that is not held, called through a
// pointer so that it stays a function of its own under every
// optimization.
static bool (*volatile prefixed)(sn_string, sn_string) = sn_has_prefix;
int main(int argc, char **argv) {
    sn_init(argc, argv);
    return prefixed(SN_STR("ab", 2), SN_STR("a", 1)) ? 0 : 1;
}
`
	for _, mode := range [][]string{{"-O2"}, {"-O2", "-flto"}} {
		bin := buildProbeAs(t, filepath.Join(t.TempDir(), "build"), probe, mode...)
		out, err := exec.Command(nm[0], append(nm[1:], bin)...).Output()
		if err != nil {
			t.Fatalf("%v: %v", nm, err)
		}

		found, outside, plain := 0, []string{}, ""
		for _, line := range strings.Split(string(out), "\n") {
			name, section := symbolLine(line)
			base := name
			if runtime.GOOS == darwinOS {
				base = strings.TrimPrefix(name, "_") // what macOS puts before every C symbol; Linux's _start and _init are their own
			}

			if i := strings.IndexByte(base, '.'); i > 0 { // a clone the compiler made, name.constprop.0, is the function's
				base = base[:i]
			}

			switch {
			case base == "sn_has_prefix":
				plain = section
			case base == "main" && section == open:
				t.Errorf("%v: the probe's main, which opens nothing, is in the code section", mode)
			}

			if !marked[base] || !codeSection(section) {
				continue
			}

			found++
			if section != held {
				outside = append(outside, name+" in "+section)
			}
		}

		if found < 20 { // a release build keeps the functions the probe reaches, and no other
			t.Fatalf("%v: only %d held functions found among the symbols: the listing changed shape\n%s", mode, found, out)
		}

		if len(outside) > 0 {
			t.Errorf("%v: %d held functions outside the held section:\n%s", mode, len(outside), strings.Join(outside, "\n"))
		}

		if plain == "" || plain == open { // the runtime is closed: a package's C may call it with a lock of its own held
			t.Errorf("%v: sn_has_prefix is in %q, want a section that is not the code section, %s", mode, plain, open)
		}
	}
}

// codeSection reports whether a section of nm's listing holds code:
// macOS's sections of the __TEXT segment but its constants, the C
// strings and the literals a function's static data is put in among
// them, and any section on Linux, where symbolLine names only functions.
func codeSection(section string) bool {
	if strings.HasPrefix(section, "(__TEXT,") {
		return !textConstants[section]
	}

	return section != "" && !strings.HasPrefix(section, "(")
}

// symbolLine reads a function's name and section from a line of nm's
// listing: macOS's "addr (seg,sect) external _name", Linux's sysv
// form "name |addr| T | FUNC|size| |section"; other lines give none.
func symbolLine(line string) (name, section string) {
	if strings.Contains(line, "|") {
		fields := strings.Split(line, "|")
		if len(fields) == 7 && strings.TrimSpace(fields[3]) == "FUNC" {
			return strings.TrimSpace(fields[0]), strings.TrimSpace(fields[6])
		}

		return "", ""
	}

	fields := strings.Fields(line)
	if len(fields) >= 4 && strings.HasPrefix(fields[1], "(") {
		return fields[len(fields)-1], fields[1]
	}

	return "", ""
}

// TestPreempted spawns a task that computes without a wait on every
// core and has the main task sleep 100 ms five times: each wake finds
// every worker held, and the monitor takes a spinner off its worker
// for the main task rather than starting a thread, so the main task
// runs again within a few tens of milliseconds of each sleep's end,
// within a second in all on a loaded machine, with the workers as many
// as the cores; at most one more, where a thread answered three times
// that it was at no point to leave at, or the system left it unrun for
// silent_limit, and the monitor started a thread. The probe gives
// every worker a spinner before the main task sleeps, and has waited for
// all but the last to run, so every wake finds every worker held: each
// must find a task preempted since the wake before, or the one worker
// added since it.
func TestPreempted(t *testing.T) {
	if !opensCode() {
		t.Skip("the probes' compiler cannot open code to preemption")
	}

	probe := `#include "internal.h"
#include <stdio.h>
#include <stdatomic.h>
` + probeOpen + spinners
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	out, err := runProbe(bin)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	var preempted, workers, cores, late int
	summary, wakeLine, _ := strings.Cut(string(out), "\n")
	if _, err := fmt.Sscanf(summary, "preempted %d, workers %d of %d cores, %d ms late", &preempted, &workers, &cores, &late); err != nil {
		t.Fatalf("unexpected output: %s", out)
	}

	if workers > cores+1 || late > 1000 {
		t.Fatalf("with a spinner on every core: %s, want at most one worker added and the main task's wakes within a second of their time in all", out)
	}

	count, rest, _ := strings.Cut(wakeLine, ":")
	var wakes int
	if _, err := fmt.Sscanf(count, "wakes %d", &wakes); err != nil || wakes < 1 {
		t.Fatalf("unexpected wakes: %s", out)
	}

	found := strings.Fields(rest)
	if len(found) != 2*(wakes+1) { // the counts before the first sleep, and each wake's
		t.Fatalf("unexpected wakes: %s", out)
	}

	preemptedBefore, workersBefore := -1, 0
	for wake := 0; wake <= wakes; wake++ {
		var preemptedThen, workersThen int
		if _, err := fmt.Sscanf(found[2*wake]+" "+found[2*wake+1], "%d %d", &preemptedThen, &workersThen); err != nil {
			t.Fatalf("unexpected wakes: %s", out)
		}

		if preemptedThen == preemptedBefore && workersThen == workersBefore {
			t.Fatalf("with a spinner on every worker: wake %d found no task preempted and no worker added since the one before: %s", wake, out)
		}

		preemptedBefore, workersBefore = preemptedThen, workersThen
	}
}

// TestPreemptedUnanswered holds what the monitor makes of a thread that
// does not answer it. On every core a task computes with the signal
// blocked, so that its thread is silent as one the system does not run
// is on a loaded machine. Silent for a short while, no worker is added,
// and the main task runs once a thread answers and leaves its task; a
// machine that itself holds the threads back can lengthen the silence,
// so one run of three is enough. Silent for good, a worker is added.
func TestPreemptedUnanswered(t *testing.T) {
	if !opensCode() || runtime.GOOS == windowsOS {
		t.Skip("the probes' compiler cannot open code to preemption, or the system preempts without a signal")
	}

	probe := `#include "internal.h"
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
static int64_t silent_ms;
static _Atomic int64_t held;
static void mask(int how) {
    sigset_t set;
    sigemptyset(&set);
    sigaddset(&set, SIGURG);
    pthread_sigmask(how, &set, NULL);
}
` + probeOpen + `static void spin(void *arg) {
    (void)arg;
    mask(SIG_BLOCK);
    atomic_fetch_add(&held, 1);
    int64_t start = sn_time_mono();
    while (silent_ms < 0 || sn_time_mono() - start < silent_ms * 1000000) {
    }

    mask(SIG_UNBLOCK);
    volatile int64_t x = 0;
    for (;;) {
        x++;
    }
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    silent_ms = atoi(argv[1]);
    for (int64_t i = 0; i < sn_cores(); i++) {
        sn_spawn(spin, NULL, 0, 8, SN_UNBOUNDED);
    }

    do { // the last worker is held only once the main task has left it
        sn_sleep(1000000);
    } while (atomic_load(&held) < sn_cores());

    printf("%lld\n", (long long)(sn_sched_workers() - sn_cores()));
    return 0;
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	added := func(silent string) string {
		out, err := runProbe(bin, silent)
		if err != nil {
			t.Fatalf("silent for %s ms: %v\n%s", silent, err, out)
		}

		return strings.TrimSpace(string(out))
	}

	const short = "80" // less than silent_limit, and long enough for three looks that ask
	workers := added(short)
	for try := 1; try < 3 && workers != "0"; try++ {
		workers = added(short)
	}

	if workers != "0" {
		t.Errorf("threads silent for %s ms: %s workers added, want none: a thread that has not answered is not blocked", short, workers)
	}

	if added("-1") == "0" {
		t.Error("threads silent for good: no worker added, want one for the main task to run on")
	}
}

// TestPreemptedAtExit has the main task return while tasks are taken
// off their workers and put back, again and again: a process that is
// ending takes no more signals, so a task a worker resumes at that
// moment never has its registers put back, and its thread waits for
// the process's end. Every run ends as the main task ended it, with
// its one line and nothing reported.
func TestPreemptedAtExit(t *testing.T) {
	if !opensCode() {
		t.Skip("the probes' compiler cannot open code to preemption")
	}

	probe := `#include "internal.h"
#include <stdio.h>
` + probeOpen + exiting
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	for run := 1; run <= exitRuns; run++ {
		out, err := runProbe(bin)
		if err != nil {
			t.Fatalf("run %d, ending while tasks are put back: %v\n%s", run, err, out)
		}

		if strings.TrimSpace(string(out)) != "preempted" {
			t.Fatalf("run %d, ending while tasks are put back, printed more than its line:\n%s", run, out)
		}
	}
}

// TestSpawnBacklogBounded has the main task spawn tasks far faster than
// the other workers can take them, since each is held by a task
// computing without a wait: a spawn that overflows its ring into an
// inject queue already holding a full ring per worker has the spawning
// task step aside, so the tasks queued at any moment stay within two
// full rings per worker, the overflow that passed the mark and the
// tasks displaced, and so does the memory their records and stacks
// hold, whatever the machine's load. Every spawned task still runs. It
// spawns four times the most the bound can reach, the workers grown to
// the sixteen a core the monitor may start, so that a spawner left to
// overflow as it likes passes the bound on any machine.
func TestSpawnBacklogBounded(t *testing.T) {
	if !opensCode() {
		t.Skip("the probes' compiler cannot open code to preemption")
	}

	probe := `#include "internal.h"
#include <stdio.h>
#include <stdatomic.h>
` + probeOpen + `enum { ring = 256, workers_per_core = 16 };
static _Atomic int64_t ran, stop;
static void spin(void *arg) {
    (void)arg;
    while (!atomic_load(&stop)) {
    }
}
static void count(void *arg) {
    (void)arg;
    atomic_fetch_add(&ran, 1);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    for (int64_t i = 1; i < sn_cores(); i++) {
        sn_spawn(spin, NULL, 0, 8, SN_UNBOUNDED);
    }

    int64_t spawns = 4 * (2 * workers_per_core * sn_cores() * ring + ring + 2 * workers_per_core * sn_cores() + 1);
    int64_t most = 0;
    for (int64_t i = 0; i < spawns; i++) {
        sn_spawn(count, NULL, 0, 8, SN_UNBOUNDED);
        int64_t queued = sn_sched_queued();
        most = queued > most ? queued : most;
    }

    while (atomic_load(&ran) < spawns) {
        sn_sleep(1000000);
    }

    atomic_store(&stop, 1);
    int64_t workers = sn_sched_workers();
    printf("queued at most %lld, bound %lld, ran %lld of %lld\n", (long long)most,
           (long long)(2 * workers * ring + ring + 2 * workers + 1), (long long)atomic_load(&ran), (long long)spawns);
    return 0;
}
`
	out, err := runProbe(buildProbeAs(t, filepath.Join(t.TempDir(), "build"), probe, "-O2"))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	var most, bound, ran, spawns int
	if _, err := fmt.Sscanf(string(out), "queued at most %d, bound %d, ran %d of %d", &most, &bound, &ran, &spawns); err != nil {
		t.Fatalf("unexpected output: %s", out)
	}

	if most > bound || ran != spawns {
		t.Fatalf("spawning past busy workers: %s, want the queued tasks within two full rings per worker, an overflow, the workers' displaced tasks and the spawner, and every task run", out)
	}
}

// TestBlockedCallHandsOnQueuedTask has a task wake another into its own
// worker's next slot and then block in a read of a pipe it announces, as
// the library's calls do, five times: each call has the monitor look
// every 50 us, which the count of its hurries shows was asked for, and
// the monitor, finding the call at two looks in a row, moves the woken
// task to the inject queue and wakes an idle worker to run it, about
// 100 us after the wake on an Apple M1, where unannounced every round
// waited for the monitor's slower look at stale slots, 3.8 ms. The
// times are logged and held to waitLimit, under the call, since a
// machine with every core busy can keep a woken thread from a core for
// milliseconds.
func TestBlockedCallHandsOnQueuedTask(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
#include "probe.h"
enum { rounds = 5 };
static int fds[2];
static sn_task *_Atomic waiter;
static _Atomic int64_t woken_at, ran_at, round_done;
static void wait_woken(void *arg) {
    (void)arg;
    atomic_store(&waiter, sn_self());
    while (atomic_load(&woken_at) == 0) {
        sn_park();
    }
    atomic_store(&ran_at, sn_time_mono());
}
static void read_blocked(void *arg) {
    (void)arg;
    while (atomic_load(&waiter) == NULL) {
        sn_sleep(1000000);
    }
    sn_sleep(10000000); // the waiter parks
    atomic_store(&woken_at, sn_time_mono());
    sn_wake(atomic_load(&waiter)); // into this worker's next slot
    char byte;
    sn_block_begin();
    int got = probe_read(fds[0], &byte, 1); // held until the main task writes
    sn_block_end();
    (void)got;
    atomic_store(&round_done, 1);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    if (probe_pipe(fds) != 0) {
        return 1;
    }
    printf("waited");
    for (int i = 0; i < rounds; i++) {
        atomic_store(&waiter, NULL);
        atomic_store(&woken_at, 0);
        atomic_store(&ran_at, 0);
        atomic_store(&round_done, 0);
        sn_spawn(wait_woken, NULL, 0, 8, SN_UNBOUNDED);
        sn_spawn(read_blocked, NULL, 0, 8, SN_UNBOUNDED);
        sn_sleep(1000000000);
        (void)!probe_write(fds[1], "x", 1);
        while (atomic_load(&ran_at) == 0 || atomic_load(&round_done) == 0) {
            sn_sleep(1000000);
        }
        printf(" %lld", (long long)((atomic_load(&ran_at) - atomic_load(&woken_at)) / 1000));
    }
    printf(" us %lld\n", (long long)sn_sched_hurried());
    return 0;
}
`
	out, err := runProbe(buildProbeAs(t, filepath.Join(t.TempDir(), "build"), probe, "-O2"))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	fields := strings.Fields(strings.TrimSpace(string(out)))
	if len(fields) != 8 || fields[0] != "waited" || fields[6] != "us" {
		t.Fatalf("unexpected output: %s", out)
	}

	hurried, err := strconv.Atoi(fields[7])
	if err != nil {
		t.Fatalf("unexpected output: %s", out)
	}

	waits := make([]int, 0, 5)
	for _, f := range fields[1:6] {
		w, err := strconv.Atoi(f)
		if err != nil {
			t.Fatalf("unexpected output: %s", out)
		}

		waits = append(waits, w)
	}

	t.Logf("the queued task waited %v us; the calls hurried the monitor %d times", waits, hurried)
	if hurried < len(waits) {
		t.Errorf("the monitor was hurried %d times by %d calls with a task queued behind them, want once for each", hurried, len(waits))
	}

	slices.Sort(waits)
	if longest := waits[len(waits)-1]; longest >= waitLimit {
		t.Errorf("a task queued behind a worker blocked in an announced call waited %d us, want under %d us, well before the call ends", longest, waitLimit)
	}
}

// TestQuickLooksEndWhenIdle has a task wake another into its own
// worker's next slot and then block in an announced read of a pipe, as
// TestBlockedCallHandsOnQueuedTask does, but the main task writes the
// pipe as soon as the woken task has run, eight times, so that every
// worker falls idle between rounds while the monitor is still in its
// quick looks. The quick looks end while every worker waits, and each
// round's call puts the monitor into them again. Where they once stayed
// set, no call after the first hurried the monitor, and its first look
// came a millisecond after its wake, 400 us late on an Apple M1. The
// waits are logged; the count of hurries is held.
func TestQuickLooksEndWhenIdle(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
#include "probe.h"
enum { rounds = 8 };
static int fds[2];
static sn_task *_Atomic waiter;
static _Atomic int64_t woken_at, ran_at, round_done;
static void wait_woken(void *arg) {
    (void)arg;
    atomic_store(&waiter, sn_self());
    while (atomic_load(&woken_at) == 0) {
        sn_park();
    }
    atomic_store(&ran_at, sn_time_mono());
}
static void read_blocked(void *arg) {
    (void)arg;
    while (atomic_load(&waiter) == NULL) {
        sn_sleep(1000000);
    }
    sn_sleep(10000000); // the waiter parks, and every worker waits
    atomic_store(&woken_at, sn_time_mono());
    sn_wake(atomic_load(&waiter)); // into this worker's next slot
    char byte;
    sn_block_begin();
    int got = probe_read(fds[0], &byte, 1); // held until the main task writes
    sn_block_end();
    (void)got;
    atomic_store(&round_done, 1);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    if (probe_pipe(fds) != 0) {
        return 1;
    }
    printf("waited");
    for (int i = 0; i < rounds; i++) {
        atomic_store(&waiter, NULL);
        atomic_store(&woken_at, 0);
        atomic_store(&ran_at, 0);
        atomic_store(&round_done, 0);
        sn_spawn(wait_woken, NULL, 0, 8, SN_UNBOUNDED);
        sn_spawn(read_blocked, NULL, 0, 8, SN_UNBOUNDED);
        while (atomic_load(&ran_at) == 0) {
            sn_sleep(1000000);
        }
        (void)!probe_write(fds[1], "x", 1);
        while (atomic_load(&round_done) == 0) {
            sn_sleep(1000000);
        }
        printf(" %lld", (long long)((atomic_load(&ran_at) - atomic_load(&woken_at)) / 1000));
    }
    printf(" us %lld\n", (long long)sn_sched_hurried());
    return 0;
}
`
	out, err := runProbe(buildProbeAs(t, filepath.Join(t.TempDir(), "build"), probe, "-O2"))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	fields := strings.Fields(strings.TrimSpace(string(out)))
	if len(fields) < 4 || fields[0] != "waited" || fields[len(fields)-2] != "us" {
		t.Fatalf("unexpected output: %s", out)
	}

	hurried, err := strconv.Atoi(fields[len(fields)-1])
	if err != nil {
		t.Fatalf("unexpected output: %s", out)
	}

	waits := make([]int, 0, len(fields)-3)
	for _, f := range fields[1 : len(fields)-2] {
		w, err := strconv.Atoi(f)
		if err != nil {
			t.Fatalf("unexpected output: %s", out)
		}

		waits = append(waits, w)
	}

	t.Logf("the woken tasks waited %v us; the calls hurried the monitor %d times", waits, hurried)
	if hurried < len(waits) {
		t.Errorf("%d calls, each after every worker had waited, hurried the monitor %d times, want once each", len(waits), hurried)
	}
}

// TestBlockedWorkerHandedOn has every worker's task wake another into
// its worker's next slot and then block in an announced read of a pipe,
// all at once, so that no worker is idle to take the woken tasks: the
// monitor hands each blocked worker on to a spare runner once its call
// has lasted, the first call's hurry of the monitor counted, and each
// woken task runs in about 150 us on an Apple M1, and under waitLimit
// wherever a woken thread is slow to run, where the old rule started a
// thread only after held_limit and three tries. Once the
// reads return, the runners left without a worker end after the idle
// time, set short here, and the threads running workers are one a core
// again.
func TestBlockedWorkerHandedOn(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
#include "probe.h"
enum { most = 512 };
static int fds[2];
static int64_t n;
static sn_task *_Atomic waiters[most];
static _Atomic int64_t arrived, done, woken_at[most], ran_at[most];
static void wait_woken(void *arg) {
    int64_t i = *(int64_t *)arg;
    atomic_store(&waiters[i], sn_self());
    while (atomic_load(&woken_at[i]) == 0) {
        sn_park();
    }
    atomic_store(&ran_at[i], sn_time_mono());
}
static void read_blocked(void *arg) {
    int64_t i = *(int64_t *)arg;
    while (atomic_load(&waiters[i]) == NULL) {
        sn_sleep(1000000);
    }
    sn_sleep(10000000); // the waiters park
    atomic_fetch_add(&arrived, 1);
    while (atomic_load(&arrived) < n) { // every worker busy at once, so none is idle
    }
    atomic_store(&woken_at[i], sn_time_mono());
    sn_wake(atomic_load(&waiters[i])); // into this worker's next slot
    char byte;
    sn_block_begin();
    int got = probe_read(fds[0], &byte, 1); // held until the main task writes
    sn_block_end();
    (void)got;
    atomic_fetch_add(&done, 1);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    sn_sched_set_worker_idle(200);
    if (probe_pipe(fds) != 0) {
        return 1;
    }
    n = sn_cores() < most ? sn_cores() : most;
    for (int64_t i = 0; i < n; i++) {
        sn_spawn(wait_woken, &i, sizeof i, 8, SN_UNBOUNDED); // the index, copied into the task's block
    }
    for (int64_t i = 0; i < n; i++) {
        sn_spawn(read_blocked, &i, sizeof i, 8, SN_UNBOUNDED);
    }
    sn_sleep(1000000000);
    int64_t during = sn_sched_runners();
    for (int64_t i = 0; i < n; i++) {
        (void)!probe_write(fds[1], "x", 1);
    }
    while (atomic_load(&done) < n) {
        sn_sleep(1000000);
    }
    int64_t longest = 0;
    for (int64_t i = 0; i < n; i++) {
        int64_t ran = atomic_load(&ran_at[i]);
        int64_t waited = ran == 0 ? INT64_MAX / 2 : ran - atomic_load(&woken_at[i]);
        longest = waited > longest ? waited : longest;
    }
    sn_sleep(800000000); // the idle time four times over
    printf("waited at most %lld us, runners %lld during, %lld after, workers %lld, hurried %lld\n",
           (long long)(longest / 1000), (long long)during, (long long)sn_sched_runners(), (long long)sn_sched_workers(),
           (long long)sn_sched_hurried());
    return 0;
}
`
	out, err := runProbe(buildProbeAs(t, filepath.Join(t.TempDir(), "build"), probe, "-O2"))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	var waited, during, after, workers, hurried int
	if _, err := fmt.Sscanf(string(out), "waited at most %d us, runners %d during, %d after, workers %d, hurried %d", &waited, &during, &after, &workers, &hurried); err != nil {
		t.Fatalf("unexpected output: %s", out)
	}

	t.Logf("%s", strings.TrimSpace(string(out)))
	if waited >= waitLimit {
		t.Errorf("a task queued behind a worker blocked with none idle waited %d us, want under %d us, well before the calls end", waited, waitLimit)
	}

	if hurried < 1 {
		t.Errorf("the calls with tasks woken behind them hurried the monitor %d times, want at least once", hurried)
	}

	if during <= workers {
		t.Errorf("%d runners while every worker was blocked with tasks behind it, want more than its %d workers", during, workers)
	}

	if after != workers {
		t.Errorf("%d runners once the calls returned and the spares were left idle, want one for each of its %d workers", after, workers)
	}
}

// TestBlockedWorkersKeepTime has every worker's task block in an
// announced read of a pipe, all at once, while a task sleeps 50 ms on
// one of their wheels: no worker runs or waits to fire the timer, so the
// last call to block hurries the monitor, which hands that worker on once
// its call has lasted, and the spare runner keeps time, one runner more
// than the workers; the sleeper wakes at its time, as late as the
// system's own timer is, 48 us on an Apple M1 and a few milliseconds in a
// virtual machine whose timers slip, and under waitLimit, where a timer
// left to the calls' end would wake 950 ms late; a probe whose worker
// is never handed on hangs, its main task's timer unfired, which the
// probe's timeout fails.
func TestBlockedWorkersKeepTime(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
#include "probe.h"
static int fds[2];
static int64_t n;
static _Atomic int64_t arrived, done, late = -1;
static void sleep_once(void *arg) {
    (void)arg;
    int64_t before = sn_time_mono();
    sn_sleep(50000000);
    atomic_store(&late, sn_time_mono() - before - 50000000);
}
static void read_blocked(void *arg) {
    (void)arg;
    atomic_fetch_add(&arrived, 1);
    while (atomic_load(&arrived) < n) { // every worker busy at once, so none is idle
    }
    char byte;
    sn_block_begin();
    int got = probe_read(fds[0], &byte, 1); // held until the main task writes
    sn_block_end();
    (void)got;
    atomic_fetch_add(&done, 1);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    if (probe_pipe(fds) != 0) {
        return 1;
    }
    n = sn_cores();
    sn_spawn(sleep_once, NULL, 0, 8, SN_UNBOUNDED);
    sn_sleep(5000000); // the sleeper's timer is on its wheel before the workers block
    for (int64_t i = 0; i < n; i++) {
        sn_spawn(read_blocked, NULL, 0, 8, SN_UNBOUNDED);
    }
    sn_sleep(1000000000);
    int64_t during = sn_sched_runners();
    for (int64_t i = 0; i < n; i++) {
        (void)!probe_write(fds[1], "x", 1);
    }
    while (atomic_load(&done) < n || atomic_load(&late) < 0) {
        sn_sleep(1000000);
    }
    printf("late %lld us, runners %lld, workers %lld, hurried %lld\n", (long long)(atomic_load(&late) / 1000),
           (long long)during, (long long)sn_sched_workers(), (long long)sn_sched_hurried());
    return 0;
}
`
	out, err := runProbe(buildProbeAs(t, filepath.Join(t.TempDir(), "build"), probe, "-O2"))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	var late, during, workers, hurried int
	if _, err := fmt.Sscanf(string(out), "late %d us, runners %d, workers %d, hurried %d", &late, &during, &workers, &hurried); err != nil {
		t.Fatalf("unexpected output: %s", out)
	}

	t.Logf("%s", strings.TrimSpace(string(out)))
	if during <= workers {
		t.Errorf("%d runners while every worker was blocked with a timer to keep, want one more than its %d workers: no worker was handed on", during, workers)
	}

	if hurried < 1 {
		t.Errorf("the calls that left a timer with no worker to keep it hurried the monitor %d times, want at least once", hurried)
	}

	if late >= waitLimit {
		t.Fatalf("a task asleep while every worker was blocked in a call woke %d us late, want under %d us, well before the calls end", late, waitLimit)
	}
}

// TestPipeReadsHoldNoThread has twice as many tasks as cores read a pipe
// each through os's read while nothing is written: each waits in the
// poller, parked, so no thread is added for them, the one runner a
// spare may take for the shared pipe's announced reader aside, and a
// task asleep for 50 ms wakes at its time, under waitLimit; two tasks
// read one pipe, the second with its read announced; and a pipe whose
// writing end is closed reads its end. Once the pipes are written, every
// read has its byte.
func TestPipeReadsHoldNoThread(t *testing.T) {
	if runtime.GOOS == windowsOS {
		t.Skip("Windows reads a pipe announced: its anonymous pipes take no overlapped read")
	}

	probe := `#include "internal.h"
#include <stdio.h>
#include <unistd.h>
enum { most = 1024 };
static int own[most][2];
static int shared[2], ended[2];
static int64_t n;
static _Atomic int64_t done, bytes, at_end = -1, late = -1;
static void read_from(int fd) {
    uint8_t byte;
    sn_slice_u8 buf = { &byte, 1, 1 };
    int64_t got = 0;
    if (sn_os_read(fd, &buf, &got) == 0) {
        atomic_fetch_add(&bytes, got);
    }
    atomic_fetch_add(&done, 1);
}
static void read_own(void *arg) { read_from(own[*(int64_t *)arg][0]); }
static void read_shared(void *arg) {
    (void)arg;
    read_from(shared[0]);
}
static void read_ended(void *arg) {
    (void)arg;
    uint8_t byte;
    sn_slice_u8 buf = { &byte, 1, 1 };
    int64_t got = -1;
    if (sn_os_read(ended[0], &buf, &got) == 0) {
        atomic_store(&at_end, got);
    }
}
static void sleep_once(void *arg) {
    (void)arg;
    int64_t before = sn_time_mono();
    sn_sleep(50000000);
    atomic_store(&late, sn_time_mono() - before - 50000000);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    n = 2 * sn_cores() < most ? 2 * sn_cores() : most;
    if (pipe(shared) != 0 || pipe(ended) != 0) {
        return 1;
    }
    for (int64_t i = 0; i < n; i++) {
        if (pipe(own[i]) != 0) {
            return 1;
        }
        sn_spawn(read_own, &i, sizeof i, 8, SN_UNBOUNDED);
    }
    sn_spawn(read_shared, NULL, 0, 8, SN_UNBOUNDED);
    sn_spawn(read_shared, NULL, 0, 8, SN_UNBOUNDED);
    sn_spawn(read_ended, NULL, 0, 8, SN_UNBOUNDED);
    sn_spawn(sleep_once, NULL, 0, 8, SN_UNBOUNDED);
    sn_sleep(1000000000);
    int64_t during = sn_sched_runners();
    close(ended[1]);
    for (int64_t i = 0; i < n; i++) {
        (void)!write(own[i][1], "x", 1);
    }
    (void)!write(shared[1], "xy", 2);
    while (atomic_load(&done) < n + 2 || atomic_load(&at_end) < 0 || atomic_load(&late) < 0) {
        sn_sleep(1000000);
    }
    printf("runners %lld while %lld reads waited, workers %lld, late %lld us, bytes %lld, at the end %lld\n",
           (long long)during, (long long)(n + 3), (long long)sn_sched_workers(), (long long)(atomic_load(&late) / 1000),
           (long long)atomic_load(&bytes), (long long)atomic_load(&at_end));
    return 0;
}
`
	out, err := runProbe(buildProbeAs(t, filepath.Join(t.TempDir(), "build"), probe, "-O2"))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	var during, reads, workers, late, bytes, atEnd int
	if _, err := fmt.Sscanf(string(out), "runners %d while %d reads waited, workers %d, late %d us, bytes %d, at the end %d", &during, &reads, &workers, &late, &bytes, &atEnd); err != nil {
		t.Fatalf("unexpected output: %s", out)
	}

	t.Logf("%s", strings.TrimSpace(string(out)))
	if during > workers+1 {
		t.Errorf("%d runners while %d tasks read empty pipes, want its %d workers and at most one more, for the shared pipe's second reader, which reads announced: a read waiting in the poller holds no thread", during, reads, workers)
	}

	if late >= waitLimit {
		t.Errorf("a task asleep while the reads waited woke %d us late, want under %d us, well before the reads are written", late, waitLimit)
	}

	if want := reads - 3 + 2; bytes != want || atEnd != 0 {
		t.Errorf("the reads had %d bytes and the ended pipe read %d, want %d and its end, 0", bytes, atEnd, want)
	}
}

// TestPipeSharedByReaders has two tasks read one pipe, a byte at a time,
// until its end, while the main task writes two thousand bytes in small
// bursts and then closes it: one task at a time waits in the poller and
// the other reads announced, so neither hangs on a wake the other took,
// and between them they read every byte.
func TestPipeSharedByReaders(t *testing.T) {
	if runtime.GOOS == windowsOS {
		t.Skip("Windows reads a pipe announced: its anonymous pipes take no overlapped read")
	}

	probe := `#include "internal.h"
#include <stdio.h>
#include <unistd.h>
enum { total = 2000, burst = 7 };
static int fds[2];
static _Atomic int64_t bytes, ended;
static void read_all(void *arg) {
    (void)arg;
    for (;;) {
        uint8_t byte;
        sn_slice_u8 buf = { &byte, 1, 1 };
        int64_t got = 0;
        if (sn_os_read(fds[0], &buf, &got) != 0 || got == 0) {
            break;
        }
        atomic_fetch_add(&bytes, got);
    }
    atomic_fetch_add(&ended, 1);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    if (pipe(fds) != 0) {
        return 1;
    }
    sn_spawn(read_all, NULL, 0, 8, SN_UNBOUNDED);
    sn_spawn(read_all, NULL, 0, 8, SN_UNBOUNDED);
    for (int i = 0; i < total; i += burst) {
        int n = total - i < burst ? total - i : burst;
        (void)!write(fds[1], "xxxxxxx", (size_t)n);
        sn_sleep((i / burst) % 3 == 0 ? 20000 : 0);
    }
    close(fds[1]);
    while (atomic_load(&ended) < 2) {
        sn_sleep(1000000);
    }
    printf("read %lld of %d\n", (long long)atomic_load(&bytes), total);
    return 0;
}
`
	out, err := runProbe(buildProbeAs(t, filepath.Join(t.TempDir(), "build"), probe, "-O2"))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if got := strings.TrimSpace(string(out)); got != "read 2000 of 2000" {
		t.Fatalf("two tasks reading one pipe: %s, want every byte read and both at its end", got)
	}
}

// TestAllocCountsReused starts forty threads one after another, each
// allocating a block and then giving its cache back as a runner that
// ends does: each thread counts on the line of counts the one before it
// left, so the lines stay as many as the threads that ran at once,
// however many come and go, and the blocks they counted are all there.
func TestAllocCountsReused(t *testing.T) {
	probe := `#include "internal.h"
#include "probe.h"
#include <stdio.h>
enum { rounds = 40 };
static void *allocate_and_end(void *arg) {
    (void)arg;
    void *p = sn_alloc(48);
    sn_free(p);
    sn_alloc_thread_end();
    return NULL;
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    int64_t blocks = 0, bytes = 0;
    sn_alloc_counts(&blocks, &bytes);
    int64_t before = blocks;
    for (int i = 0; i < rounds; i++) {
        probe_thread_join(probe_thread_start(allocate_and_end, NULL));
    }
    sn_alloc_counts(&blocks, &bytes);
    printf("lines %lld, blocks counted %lld of %d\n", (long long)sn_alloc_lines(), (long long)(blocks - before), rounds);
    return 0;
}
`
	out, err := runProbe(buildProbe(t, filepath.Join(t.TempDir(), "build"), probe))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	var lines, counted, rounds int
	if _, err := fmt.Sscanf(string(out), "lines %d, blocks counted %d of %d", &lines, &counted, &rounds); err != nil {
		t.Fatalf("unexpected output: %s", out)
	}

	if lines > 2 || counted < rounds {
		t.Fatalf("%s: want the forty threads, one at a time, on the line the one before left, beside the main thread's, and every block counted", strings.TrimSpace(string(out)))
	}
}

// TestQueuedTaskHoldsNoStack has the main task spawn tasks faster than
// any worker runs them, every other worker held by a task that computes
// without a wait: a task of a small stack takes it as a worker first
// runs it, so the tasks spawned and not yet run hold a
// record each and no stack, and no stack has been cut for them when
// the last is spawned; given one at its spawn, each would hold 2 KB,
// and the tasks a spawning loop queues past busy workers a megabyte for
// every five hundred. Once they have run, one after another, they have
// used a few stacks between them, each given back as its task ended.
func TestQueuedTaskHoldsNoStack(t *testing.T) {
	probe := fmt.Sprintf(`#include "internal.h"
#include <stdio.h>
#include <stdatomic.h>
enum { queued = %d, bounded = 512 };
static _Atomic int64_t ran, stop;
static void spin(void *arg) {
    (void)arg;
    while (!atomic_load(&stop)) {
    }
}
static void count(void *arg) {
    (void)arg;
    atomic_fetch_add(&ran, 1);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    for (int64_t i = 1; i < sn_cores(); i++) {
        sn_spawn(spin, NULL, 0, 8, SN_UNBOUNDED);
    }

    sn_sleep(20000000); // the spinners each on a worker
    int64_t before = sn_sched_stacks();
    for (int i = 0; i < queued; i++) {
        sn_spawn(count, NULL, 0, 8, bounded);
    }

    int64_t spawned = sn_sched_stacks() - before;
    while (atomic_load(&ran) < queued) {
        sn_sleep(1000000);
    }

    atomic_store(&stop, 1);
    printf("%%lld %%lld %%lld\n", (long long)spawned, (long long)(sn_sched_stacks() - before), (long long)sn_sched_workers());
    return 0;
}
`, queuedTasks)
	out, err := runProbe(buildProbeAs(t, filepath.Join(t.TempDir(), "build"), probe, "-O2"))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	var spawned, used, workers int
	if _, err := fmt.Sscanf(string(out), "%d %d %d", &spawned, &used, &workers); err != nil {
		t.Fatalf("unexpected output: %s", out)
	}

	if spawned > workers || used > queuedTasks/2 {
		t.Errorf("%d tasks spawned past busy workers: %d stacks cut by the time the last was spawned, %d once all had run, on %d workers; want none cut for a task that has not run, and far fewer stacks than tasks", queuedTasks, spawned, used, workers)
	}
}

// TestPreemptedOnlyInOpenCode has a task on every core compute without
// a wait in code that is not open to preemption, as the C side of a
// package is, and the C library a program links in: none is ever
// interrupted, whatever its thread holds, and the main task still runs
// again, on a thread the monitor starts beside the held workers, as it
// did before a task could be preempted.
func TestPreemptedOnlyInOpenCode(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
#include <stdatomic.h>
` + spinners
	out, err := runProbe(buildProbe(t, filepath.Join(t.TempDir(), "build"), probe))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	var preempted, workers, cores, late int
	if _, err := fmt.Sscanf(string(out), "preempted %d, workers %d of %d cores, %d ms late", &preempted, &workers, &cores, &late); err != nil {
		t.Fatalf("unexpected output: %s", out)
	}

	if preempted != 0 || workers <= cores || late > 1000 {
		t.Fatalf("with a spinner in closed code on every core: %s, want no preemption, a worker added, and the main task's five wakes within a second of their time in all", out)
	}
}

// TestPreemptedKeepsRegisters has a task on every core compute a
// checksum through many live values, integer and floating-point, for
// about a second while the main task wakes every 10 ms, so that each
// is taken off its worker again and again and resumed on another with
// its registers put back: every checksum equals the one the main task
// computes alone afterwards, and the tasks were preempted many times.
func TestPreemptedKeepsRegisters(t *testing.T) {
	if !opensCode() {
		t.Skip("the probes' compiler cannot open code to preemption")
	}

	probe := `#include "internal.h"
#include <stdio.h>
#include <stdatomic.h>
SN_OPEN_CODE
enum { steps = 200000000, most = 64 };
static _Atomic int64_t done;
static uint64_t sums[most];
static double floats[most];
// checksum keeps eight floating-point and four integer accumulators
// live through every step, more than the callee-saved registers of
// either processor, so that a preemption that lost any register, or
// the vector unit's state, changes the result.
__attribute__((noinline)) static void checksum(int64_t seed, uint64_t *sum, double *f) {
    uint64_t a = (uint64_t)seed, b = a * 3 + 1, c = b * 5 + 7, d = c * 7 + 11;
    double f0 = seed, f1 = 1.5, f2 = 2.25, f3 = 3.125, f4 = 0.5, f5 = 0.75, f6 = 1.0625, f7 = 1.03125;
    for (int64_t i = 0; i < steps; i++) {
        a = a * 6364136223846793005ULL + 1442695040888963407ULL;
        b ^= a >> 17;
        c += b | 1;
        d = (d << 3) ^ c;
        f0 = f0 * 1.0000001 + 0.5;
        f1 = f1 + f0 * 1e-9;
        f2 = f2 * 0.9999999 + f1 * 1e-9;
        f3 = f3 + (f2 - f1) * 1e-12;
        f4 = f4 * 1.0000002 - f3 * 1e-9;
        f5 = f5 + f4 * 1e-10;
        f6 = f6 * 0.9999998 + f5 * 1e-11;
        f7 = f7 + f6 * 1e-12;
    }

    *sum = a ^ b ^ c ^ d;
    *f = f0 + f1 + f2 + f3 + f4 + f5 + f6 + f7;
}
static void compute(void *arg) {
    int64_t i = *(int64_t *)arg;
    checksum(i, &sums[i], &floats[i]);
    atomic_fetch_add(&done, 1);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    int64_t n = sn_cores() < most ? sn_cores() : most;
    for (int64_t i = 0; i < n; i++) {
        sn_spawn(compute, &i, sizeof i, 8, SN_UNBOUNDED);
    }

    while (atomic_load(&done) < n) {
        sn_sleep(10000000); // every wake finds the workers held and has one of the tasks moved
    }

    int64_t wrong = 0;
    for (int64_t i = 0; i < n; i++) {
        uint64_t sum;
        double f;
        checksum(i, &sum, &f);
        if (sum != sums[i] || f != floats[i]) {
            wrong++;
        }
    }

    printf("%lld wrong of %lld, preempted %lld\n", (long long)wrong, (long long)n, (long long)sn_sched_preempted());
    return 0;
}
`
	bin := buildProbeAs(t, filepath.Join(t.TempDir(), "build"), probe, "-O2")
	out, err := runProbe(bin)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	var wrong, n, preempted int
	if _, err := fmt.Sscanf(string(out), "%d wrong of %d, preempted %d", &wrong, &n, &preempted); err != nil {
		t.Fatalf("unexpected output: %s", out)
	}

	if wrong != 0 || preempted < 10 {
		t.Fatalf("checksums across preemptions: %s, want none wrong and many preemptions", out)
	}
}

// TestTimingBitFollowsTask has two tasks on every core compute without a
// wait, one of each two with the processor's timing bit asked for, while
// the main task wakes every 10 ms, so that each is taken off its worker
// again and again and resumed on another thread: the bit, read at every
// step, is always what the task asked for. A task that waits finds it
// set when it goes on, one spawned by a task that asked has it, and none
// does once no one asks.
func TestTimingBitFollowsTask(t *testing.T) {
	if runtime.GOARCH != "arm64" || runtime.GOOS == "windows" {
		t.Skip("no timing bit a program may set")
	}

	if !opensCode() {
		t.Skip("the probes' compiler cannot open code to preemption")
	}

	probe := `#include "internal.h"
#include <stdio.h>
#include <stdatomic.h>
SN_OPEN_CODE
enum { steps = 1000000, most = 128, enough = 20 };
static _Atomic int64_t done, wrong;
static _Atomic bool seen; // enough preemptions, or the time for them is up
static inline bool bit(void) {
    uint64_t v;
    __asm__ volatile("mrs %0, s3_3_c4_c2_5" : "=r"(v)); // DIT, by its encoding
    return (v >> 24) & 1;
}
static void expect(bool want) {
    if (bit() != want) {
        atomic_fetch_add(&wrong, 1);
    }
}
__attribute__((noinline)) static void compute(bool want) {
    int64_t bad = 0;
    do {
        for (int64_t i = 0; i < steps; i++) {
            bad += bit() != want;
        }
    } while (!atomic_load(&seen));

    atomic_fetch_add(&wrong, bad);
}
static void inherits(void *arg) {
    (void)arg;
    expect(true);
    atomic_fetch_add(&done, 1);
}
static void run(void *arg) {
    int64_t i = *(int64_t *)arg;
    bool want = i % 2 == 1;
    expect(false);
    if (want) {
        if (sn_crypto__subtle_setTiming(true)) {
            atomic_fetch_add(&wrong, 1); // it had not asked before
        }

        expect(true);
    }

    compute(want);
    sn_sleep(2000000);
    expect(want);
    if (want) {
        sn_spawn(inherits, &i, sizeof i, 8, SN_UNBOUNDED);
        if (!sn_crypto__subtle_setTiming(false)) {
            atomic_fetch_add(&wrong, 1);
        }
    } else {
        atomic_fetch_add(&done, 1);
    }

    expect(false);
    sn_sleep(2000000);
    expect(false);
    atomic_fetch_add(&done, 1);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    if (!sn_cpu_timing_bit) {
        printf("none\n");
        return 0;
    }

    int64_t n = 2 * sn_cores() < most ? 2 * sn_cores() : most;
    for (int64_t i = 0; i < n; i++) {
        sn_spawn(run, &i, sizeof i, 8, SN_UNBOUNDED);
    }

    for (int waits = 0; atomic_load(&done) < 2 * n; waits++) {
        sn_sleep(10000000); // every wake finds the workers held and has one of the tasks moved
        expect(false);
        if (sn_sched_preempted() >= enough || waits > 2000) {
            atomic_store(&seen, true);
        }
    }

    printf("%lld wrong, preempted %lld\n", (long long)atomic_load(&wrong), (long long)sn_sched_preempted());
    return 0;
}
`
	bin := buildProbeAs(t, filepath.Join(t.TempDir(), "build"), probe, "-O2")
	out, err := runProbe(bin)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if string(out) == "none\n" {
		t.Skip("the processor has no timing bit")
	}

	var wrong, preempted int
	if _, err := fmt.Sscanf(string(out), "%d wrong, preempted %d", &wrong, &preempted); err != nil {
		t.Fatalf("unexpected output: %s", out)
	}

	if wrong != 0 || preempted < 10 {
		t.Fatalf("the timing bit across preemptions: %s, want none wrong and many preemptions", out)
	}
}

// TestTimingBitOfNewThreads has the scheduler start its threads while
// the main task asks for the processor's timing bit, which Linux gives
// each thread as its maker has it. Once the main task asks no more, no
// task on any thread has the bit, and one that asks has it still.
func TestTimingBitOfNewThreads(t *testing.T) {
	if runtime.GOARCH != "arm64" || runtime.GOOS == "windows" {
		t.Skip("no timing bit a program may set")
	}

	probe := `#include "internal.h"
#include <stdio.h>
#include <stdatomic.h>
enum { reads = 50, tasks = 32 };
static _Atomic int64_t done, wrong;
static bool bit(void) {
    uint64_t v;
    __asm__ volatile("mrs %0, s3_3_c4_c2_5" : "=r"(v)); // DIT, by its encoding
    return (v >> 24) & 1;
}
static void first(void *arg) {
    (void)arg;
    atomic_fetch_add(&wrong, !bit()); // spawned by a task that asked
    atomic_fetch_add(&done, 1);
}
static void look(void *arg) {
    bool want = *(int64_t *)arg % 4 == 0;
    if (want) {
        (void)sn_crypto__subtle_setTiming(true);
    }

    for (int i = 0; i < reads; i++) {
        atomic_fetch_add(&wrong, bit() != want);
        sn_sleep(1000000);
    }

    atomic_fetch_add(&done, 1);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    if (!sn_cpu_timing_bit) {
        printf("none\n");
        return 0;
    }

    int64_t i = 0;
    (void)sn_crypto__subtle_setTiming(true);
    sn_spawn(first, &i, sizeof i, 8, SN_UNBOUNDED);
    sn_sleep(20000000);
    (void)sn_crypto__subtle_setTiming(false);
    for (i = 0; i < tasks; i++) {
        sn_spawn(look, &i, sizeof i, 8, SN_UNBOUNDED);
    }

    while (atomic_load(&done) < tasks + 1) {
        sn_sleep(1000000);
    }

    printf("%lld wrong\n", (long long)atomic_load(&wrong));
    return 0;
}
`
	out, err := runProbe(buildProbeAs(t, filepath.Join(t.TempDir(), "build"), probe, "-O2"))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if string(out) == "none\n" {
		t.Skip("the processor has no timing bit")
	}

	if string(out) != "0 wrong\n" {
		t.Fatalf("the timing bit on threads made while it was asked for: %s, want 0 wrong", out)
	}
}

// TestSecretSweep fills the registers a call may change and the stack
// below it, ends the work as crypto/secret's Do does, and reads both
// back: every one is zero, the stack up to the stack pointer of the
// call that erases it, the registers a call keeps are as they were, and
// so is the stack above. It is done on the main thread's stack, on a
// small one and on a guarded one, shallow and deeper than the part that
// is written over.
func TestSecretSweep(t *testing.T) {
	probe := `#include "internal.h"
#include <stddef.h>
#include <stdio.h>
#include <stdatomic.h>
#include <string.h>
static _Atomic int64_t done, wrong;
static void expect(bool holds, const char *what) {
    if (!holds) {
        atomic_fetch_add(&wrong, 1);
        fprintf(stderr, "%s\n", what);
    }
}

// The registers a call may change, as ended leaves them: the general
// ones but the one that carries its argument, and the vector ones.
#if defined(__aarch64__)
enum { general = 17, vectors = 32 };
#else
enum { general = 8, vectors = 16 };
#endif
typedef struct { uint64_t of[general]; _Alignas(16) uint64_t wide[vectors][2]; uint64_t swept_to; } registers;
#if defined(__aarch64__)
_Static_assert(offsetof(registers, swept_to) == 656, "ended stores the stack pointer there");
#else
_Static_assert(offsetof(registers, swept_to) == 320, "ended stores the stack pointer there");
#endif

// ended loads every register a call may change with a pattern, and has
// sweep erase from the address it is given, up to the stack pointer of
// the call, which it notes: what is above is this function's own frame,
// as Do's is above its call of sweep, and no part of what sweep erases.
__attribute__((noinline)) static void ended(uint64_t from, registers *after) {
#if defined(__aarch64__)
    register uint64_t x0 __asm__("x0") = from;
    register registers *kept __asm__("x19") = after;
    __asm__ volatile(
        "mov x9, sp\n str x9, [%1, #656]\n"
        "movi v0.16b, #0xa5\n movi v1.16b, #0xa5\n movi v2.16b, #0xa5\n movi v3.16b, #0xa5\n"
        "movi v7.16b, #0xa5\n movi v8.16b, #0xa5\n movi v15.16b, #0xa5\n movi v16.16b, #0xa5\n movi v31.16b, #0xa5\n"
        "mov x1, #0xa5a5\n mov x7, x1\n mov x8, x1\n mov x9, x1\n mov x15, x1\n mov x16, x1\n mov x17, x1\n"
        "bl " SN_SYM(sn_crypto__secret_sweep) "\n"
        "stp x1, x2, [%1, #0]\n stp x3, x4, [%1, #16]\n stp x5, x6, [%1, #32]\n stp x7, x8, [%1, #48]\n"
        "stp x9, x10, [%1, #64]\n stp x11, x12, [%1, #80]\n stp x13, x14, [%1, #96]\n stp x15, x16, [%1, #112]\n str x17, [%1, #128]\n"
        "add x9, %1, #144\n"
        "stp q0, q1, [x9, #0]\n stp q2, q3, [x9, #32]\n stp q4, q5, [x9, #64]\n stp q6, q7, [x9, #96]\n"
        "stp q8, q9, [x9, #128]\n stp q10, q11, [x9, #160]\n stp q12, q13, [x9, #192]\n stp q14, q15, [x9, #224]\n"
        "stp q16, q17, [x9, #256]\n stp q18, q19, [x9, #288]\n stp q20, q21, [x9, #320]\n stp q22, q23, [x9, #352]\n"
        "stp q24, q25, [x9, #384]\n stp q26, q27, [x9, #416]\n stp q28, q29, [x9, #448]\n stp q30, q31, [x9, #480]\n"
        : "+r"(x0)
        : "r"(kept)
        : "x1", "x2", "x3", "x4", "x5", "x6", "x7", "x8", "x9", "x10", "x11", "x12", "x13", "x14", "x15", "x16", "x17",
          "x30", "v0", "v1", "v2", "v3", "v4", "v5", "v6", "v7", "v8", "v9", "v10", "v11", "v12", "v13", "v14", "v15",
          "v16", "v17", "v18", "v19", "v20", "v21", "v22", "v23", "v24", "v25", "v26", "v27", "v28", "v29", "v30", "v31",
          "memory", "cc");
#else
    register registers *kept __asm__("rbx") = after;
#if defined(_WIN32)
    register uint64_t first __asm__("rcx") = from;
#else
    register uint64_t first __asm__("rdi") = from;
#endif
    __asm__ volatile(
        "pcmpeqb %%xmm0, %%xmm0\n movaps %%xmm0, %%xmm1\n movaps %%xmm0, %%xmm2\n movaps %%xmm0, %%xmm3\n"
        "movaps %%xmm0, %%xmm4\n movaps %%xmm0, %%xmm5\n"
#if !defined(_WIN32)
        "movaps %%xmm0, %%xmm6\n movaps %%xmm0, %%xmm7\n movaps %%xmm0, %%xmm8\n movaps %%xmm0, %%xmm15\n"
        "movq $-1, %%rsi\n movq $-1, %%rcx\n"
#endif
        "movq $-1, %%rax\n movq $-1, %%rdx\n movq $-1, %%r8\n movq $-1, %%r9\n movq $-1, %%r10\n movq $-1, %%r11\n"
        "subq $32, %%rsp\n movq %%rsp, 320(%1)\n callq " SN_SYM(sn_crypto__secret_sweep) "\n addq $32, %%rsp\n"
        "movq %%rax, 0(%1)\n movq %%rcx, 8(%1)\n movq %%rdx, 16(%1)\n movq %%r8, 24(%1)\n"
        "movq %%r9, 32(%1)\n movq %%r10, 40(%1)\n movq %%r11, 48(%1)\n"
#if defined(_WIN32)
        "movq $0, 56(%1)\n"
#else
        "movq %%rsi, 56(%1)\n"
#endif
        "movups %%xmm0, 64(%1)\n movups %%xmm1, 80(%1)\n movups %%xmm2, 96(%1)\n movups %%xmm3, 112(%1)\n"
        "movups %%xmm4, 128(%1)\n movups %%xmm5, 144(%1)\n"
#if !defined(_WIN32)
        "movups %%xmm6, 160(%1)\n movups %%xmm7, 176(%1)\n movups %%xmm8, 192(%1)\n movups %%xmm15, 304(%1)\n"
#endif
        : "+r"(first)
        : "r"(kept)
        : "rax", "rdx", "r8", "r9", "r10", "r11", "xmm0", "xmm1", "xmm2", "xmm3", "xmm4", "xmm5",
#if !defined(_WIN32)
          "rsi", "rcx", "xmm6", "xmm7", "xmm8", "xmm9", "xmm10", "xmm11", "xmm12", "xmm13", "xmm14", "xmm15",
#endif
          "memory", "cc");
#endif
}

// fill writes a pattern over bytes of the stack below its caller, and
// notes where, in a place its caller gives and not in the thread's own,
// since a task that waited may go on on another thread.
typedef struct { volatile uint8_t *low, *high; } stretch;
#if defined(__GNUC__) && !defined(__clang__)
#pragma GCC diagnostic ignored "-Wdangling-pointer" // the probe keeps where its frames were, to look there once they are gone
#endif
__attribute__((noinline)) static void fill(int depth, stretch *filled) {
    volatile uint8_t block[4096];
    for (size_t i = 0; i < sizeof block; i++) {
        block[i] = 0xa5;
    }

    if (filled->low == NULL || block < filled->low) {
        filled->low = block;
    }

    if (filled->high == NULL || block + sizeof block > filled->high) {
        filled->high = block + sizeof block;
    }

    if (depth > 0) {
        fill(depth - 1, filled);
    }

    block[0] = 0xa5; // no tail call
}
static void work(void *arg) {
    int depth = (int)*(int64_t *)arg;
    volatile uint64_t above[4] = { 1, 2, 3, 4 };
    registers after;
    memset(&after, 0xff, sizeof after);
    stretch filled = { NULL, NULL };
    sn_crypto__secret_enter();
    fill(depth, &filled);
    ended(sn_crypto__secret_finish(), &after);
    sn_crypto__secret_leave();
    int64_t left = 0; // whole words of the pattern: one byte of it may be an address's, which a frame holds
    uintptr_t swept_to = (uintptr_t)after.swept_to;
#if defined(_WIN32)
    swept_to += 32; // the four words above the return address are the called function's, and sweep erases them
#endif
    uintptr_t swept = (uintptr_t)filled.high < swept_to ? (uintptr_t)filled.high : swept_to;
    expect(swept > (uintptr_t)filled.low && swept - (uintptr_t)filled.low >= 2048, "too little of the stack is looked at");
    for (volatile uint64_t *p = (volatile uint64_t *)(((uintptr_t)filled.low + 7) & ~(uintptr_t)7);
         (uintptr_t)(p + 1) <= swept; p++) { // no frame of this loop's is below work's own
        left += *p == 0xa5a5a5a5a5a5a5a5;
    }

    expect(left == 0, "the stack is not erased");
    expect(above[0] == 1 && above[3] == 4, "the stack above is changed");
    for (int i = 0; i < general; i++) {
        expect(after.of[i] == 0, "a general register is not erased");
    }

    for (int i = 0; i < vectors; i++) {
#if defined(__aarch64__)
        bool kept = i >= 8 && i < 16; // whose low halves a call keeps
#else
        bool kept = false;
        if (i > 8 && i < 15) {
            continue; // not looked at
        }
#if defined(_WIN32)
        if (i >= 6) {
            continue; // a call keeps these whole
        }
#endif
#endif
        expect(after.wide[i][1] == 0 && (kept || after.wide[i][0] == 0), "a vector register is not erased");
    }

#if defined(__aarch64__)

    expect(after.wide[8][0] == 0xa5a5a5a5a5a5a5a5, "a register a call keeps is changed");
#endif
    atomic_fetch_add(&done, 1);
}
static void busy(void *arg) {
    (void)arg;
    for (int i = 0; i < 40; i++) {
        for (volatile int64_t n = 0; n < 200000; n++) {
        }

        sn_sleep(500000);
    }
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    int64_t tasks = 0;
    for (int64_t depth = 0; depth <= 40; depth += 10) {
        work(&depth);
        sn_spawn(work, &depth, sizeof depth, 8, SN_UNBOUNDED);
        tasks += 2;
    }

    for (int64_t i = 0; i < 64; i++) { // enough for the main task to go on on another thread after its sleeps
        sn_spawn(busy, &i, sizeof i, 8, SN_UNBOUNDED);
    }

    for (int64_t depth = 5; depth < 30; depth += 5) {
        sn_sleep(3000000);
        work(&depth);
        tasks++;
    }

    int64_t shallow = 1;
    sn_spawn(work, &shallow, sizeof shallow, 8, 60000); // a small stack
    tasks++;
    while (atomic_load(&done) < tasks) {
        sn_sleep(1000000);
    }

    printf("%lld wrong of %lld\n", (long long)atomic_load(&wrong), (long long)tasks);
    return 0;
}
`
	for _, flag := range []string{"-O0", "-O2"} {
		out, err := runProbe(buildProbeAs(t, filepath.Join(t.TempDir(), "build"), probe, flag))
		if err != nil || !strings.Contains(string(out), "0 wrong of 16") {
			t.Errorf("%s: %v\n%s", flag, err, out)
		}
	}
}

// TestSecretSchedulerStack has tasks of small stacks write a pattern on
// the scheduler's stack, where their calls of the C library run, as they
// work on a secret: it is gone once the work ends, and, where a task
// waits in the middle, once it has left its thread.
func TestSecretSchedulerStack(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
#include <stdatomic.h>
enum { words = 512, tasks = 32 };
static _Atomic int64_t done, left, unwritten;

// A task's pattern is its own, since another task may by then have
// written at the same place, where it left its thread to it.
typedef struct { uint64_t pattern; const volatile uint64_t *at; } written;

// fill is the call: it writes the pattern and notes where.
#if defined(__GNUC__) && !defined(__clang__)
#pragma GCC diagnostic ignored "-Wdangling-pointer" // the probe keeps where its frame was, to look there once it is gone
#endif
static void *fill(void *arg) {
    written *w = arg;
    volatile uint64_t block[words];
    for (int i = 0; i < words; i++) {
        block[i] = w->pattern;
    }

    w->at = (const volatile uint64_t *)(uintptr_t)block;
    return NULL;
}

static int64_t found(const written *w) {
    int64_t n = 0;
    for (int i = 0; i < words; i++) {
        n += w->at[i] == w->pattern;
    }

    return n;
}

static void work(void *arg) {
    int64_t index = *(int64_t *)arg;
    bool waits = index % 2 == 1;
    written w = { .pattern = 0xa5a5a5a5a5a50000 + (uint64_t)index };
    sn_crypto__secret_enter();
    (void)sn_moved_call(fill, &w);
    atomic_fetch_add(&unwritten, w.at == NULL);
    if (waits) {
        for (int i = 0; i < 100 && found(&w) > 0; i++) { // a sleep over before the task parks leaves it on its thread
            sn_sleep(1000000);
        }

        atomic_fetch_add(&left, found(&w));
    }

    sn_crypto__secret_sweep(sn_crypto__secret_finish());
    sn_crypto__secret_leave();
    atomic_fetch_add(&left, found(&w));
    atomic_fetch_add(&done, 1);
}

int main(int argc, char **argv) {
    sn_init(argc, argv);
    for (int64_t i = 0; i < tasks; i++) {
        sn_spawn(work, &i, sizeof i, 8, 8000); // a small stack
    }

    while (atomic_load(&done) < tasks) {
        sn_sleep(1000000);
    }

    printf("%lld left, %lld unwritten\n", (long long)left, (long long)unwritten);
    return 0;
}
`
	for _, flag := range []string{"-O0", "-O2"} {
		out, err := runProbe(buildProbeAs(t, filepath.Join(t.TempDir(), "build"), probe, flag))
		if err != nil || string(out) != "0 left, 0 unwritten\n" {
			t.Errorf("%s: %v\n%s", flag, err, out)
		}
	}
}

// TestSecretErase erases a stretch of memory that begins and ends within
// a page: every byte of it is zero, and those beside it are as they were.
// It is done too on pages locked in memory, which Linux refuses to take
// back, so that the erasing is seen not to rest on their being taken.
func TestSecretErase(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
#include <string.h>
#if !defined(_WIN32)
#include <sys/mman.h>
#endif
static int64_t wrong;
static void erased(uint8_t *room, size_t size, size_t low, size_t high) {
    memset(room, 0xa5, size);
    sn_secret_erase((uintptr_t)room + low, (uintptr_t)room + high);
    for (size_t i = 0; i < size; i++) {
        wrong += room[i] != (i >= low && i < high ? 0 : 0xa5);
    }
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    size_t page = sn_page_size(), size = 80 * page; // more pages than the system is asked of at once
#if defined(_WIN32)
    uint8_t *room = VirtualAlloc(NULL, size, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
#else
    uint8_t *room = mmap(NULL, size, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
#endif
    for (int locked = 0; locked < 2; locked++) {
#if !defined(_WIN32)
        if (locked && mlock(room, 8 * page) != 0) {
            break; // a limit on what a program may lock
        }
#endif
        erased(room, size, 0, size);
        erased(room, size, 24, size - 40);
        erased(room, size, page, 3 * page);
        erased(room, size, page + 8, page + 64);
        erased(room, size, page - 8, 2 * page + 8);
        erased(room, size, 64, 64);
    }

    printf("%lld wrong\n", (long long)wrong);
    return 0;
}
`
	out, err := runProbe(buildProbeAs(t, filepath.Join(t.TempDir(), "build"), probe, "-O2"))
	if err != nil || string(out) != "0 wrong\n" {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestPreemptedKeepsVectorRegisters has a task on every core load
// every vector register with a pattern of its own, at the widest form
// the system keeps, spin without touching one, and store them, while
// the main task wakes every 10 ms so that each is taken off its worker
// in the spin and resumed on another: every register comes back whole.
// Where the widest are the 512-bit registers, every other task holds
// the 256-bit ones, so that on macOS, which gives a thread the 512-bit
// state at its first use of it, a task is saved and resumed on threads
// of both forms. A program built for a processor that has the wide
// registers, or a function written with them, holds values there, and
// a preemption that kept only their low halves would resume the task
// with a stale half in each.
func TestPreemptedKeepsVectorRegisters(t *testing.T) {
	if !opensCode() {
		t.Skip("the probes' compiler cannot open code to preemption")
	}

	probe := `#include "internal.h"
#include <stdio.h>
#include <string.h>
#include <stdatomic.h>
#if defined(__APPLE__)
#include <sys/sysctl.h>
#endif
SN_OPEN_CODE
enum { holds = 20, spins = 100000000, most = 64, room = 32 * 64 + 16 };
static _Atomic int64_t done, wrong;
// hold loads every vector register from want, spins n times, and
// stores them all to got.
static void (*hold)(uint64_t n, const uint8_t *want, uint8_t *got);
static size_t held;       // the bytes the registers hold in all
static const char *width; // of the widest registers the system keeps
// beside, what every other task holds: the registers one size down where
// the widest are the 512-bit ones, the widest elsewhere. On macOS a
// thread that has run only such tasks keeps the AVX form, so tasks move
// between threads of both forms.
static void (*hold_beside)(uint64_t n, const uint8_t *want, uint8_t *got);
static size_t held_beside;
#define ALL16(M) M(0) M(1) M(2) M(3) M(4) M(5) M(6) M(7) M(8) M(9) M(10) M(11) M(12) M(13) M(14) M(15)
#define ALL32(M) ALL16(M) M(16) M(17) M(18) M(19) M(20) M(21) M(22) M(23) M(24) M(25) M(26) M(27) M(28) M(29) M(30) M(31)
#if defined(__x86_64__)
#define SPIN "1:\n subq $1, %[n]\n jnz 1b\n"
#define LOW16 "xmm0", "xmm1", "xmm2", "xmm3", "xmm4", "xmm5", "xmm6", "xmm7", "xmm8", "xmm9", "xmm10", "xmm11", "xmm12", "xmm13", "xmm14", "xmm15"
#define HIGH16 "xmm16", "xmm17", "xmm18", "xmm19", "xmm20", "xmm21", "xmm22", "xmm23", "xmm24", "xmm25", "xmm26", "xmm27", "xmm28", "xmm29", "xmm30", "xmm31"
#define XL(i) "movdqu " #i "*16(%[w]), %%xmm" #i "\n"
#define XS(i) "movdqu %%xmm" #i ", " #i "*16(%[g])\n"
#define YL(i) "vmovdqu " #i "*32(%[w]), %%ymm" #i "\n"
#define YS(i) "vmovdqu %%ymm" #i ", " #i "*32(%[g])\n"
#define ZL(i) "vmovdqu64 " #i "*64(%[w]), %%zmm" #i "\n"
#define ZS(i) "vmovdqu64 %%zmm" #i ", " #i "*64(%[g])\n"
#define KL(i) "kmovw 2046+" #i "*2(%[w]), %%k" #i "\n"
#define KS(i) "kmovw %%k" #i ", 2046+" #i "*2(%[g])\n"
#define MASKS(M) M(1) M(2) M(3) M(4) M(5) M(6) M(7)
__attribute__((noinline)) static void hold_128(uint64_t n, const uint8_t *w, uint8_t *g) {
    __asm__ volatile(ALL16(XL) SPIN ALL16(XS) : [n] "+r"(n) : [w] "r"(w), [g] "r"(g) : "cc", "memory", LOW16);
}
__attribute__((noinline, target("avx"))) static void hold_256(uint64_t n, const uint8_t *w, uint8_t *g) {
    __asm__ volatile(ALL16(YL) SPIN ALL16(YS) "vzeroupper\n"
                     : [n] "+r"(n) : [w] "r"(w), [g] "r"(g) : "cc", "memory", LOW16);
}
// The 512-bit registers, all thirty-two, and the seven mask registers
// an instruction may name, after them in the buffers.
__attribute__((noinline, target("avx512f"))) static void hold_512(uint64_t n, const uint8_t *w, uint8_t *g) {
    __asm__ volatile(ALL32(ZL) MASKS(KL) SPIN ALL32(ZS) MASKS(KS) "vzeroupper\n"
                     : [n] "+r"(n) : [w] "r"(w), [g] "r"(g)
                     : "cc", "memory", LOW16, HIGH16, "k1", "k2", "k3", "k4", "k5", "k6", "k7");
}
static void cpuid(uint32_t leaf, uint32_t sub, uint32_t r[4]) {
    __asm__ volatile("cpuid" : "=a"(r[0]), "=b"(r[1]), "=c"(r[2]), "=d"(r[3]) : "a"(leaf), "c"(sub));
}
// kept is the vector state the system saves for a thread, the
// processor's own word for it.
static uint64_t kept(void) {
    uint32_t low, high;
    __asm__ volatile("xgetbv" : "=a"(low), "=d"(high) : "c"(0));
    return ((uint64_t)high << 32) | low;
}
// wide512 reports whether the processor has the 512-bit registers and
// the system keeps them. macOS gives a thread their state at its first
// use of one, so a thread's own word shows it only after: the system
// says it, hw.optional.avx512f.
static bool wide512(void) {
#if defined(__APPLE__)
    int has = 0;
    size_t size = sizeof has;
    return sysctlbyname("hw.optional.avx512f", &has, &size, NULL, 0) == 0 && has != 0;
#else
    uint32_t r[4];
    cpuid(7, 0, r);
    return (r[1] >> 16 & 1) != 0 && (kept() & 0xe6) == 0xe6;
#endif
}
// choose takes the widest registers the processor has and the system
// keeps.
static void choose(void) {
    uint32_t r[4];
    hold = hold_beside = hold_128, held = held_beside = 16 * 16, width = "128-bit";
    cpuid(1, 0, r);
    if ((r[2] >> 27 & 1) == 0 || (r[2] >> 28 & 1) == 0 || (kept() & 0x6) != 0x6) {
        return;
    }

    hold = hold_beside = hold_256, held = held_beside = 16 * 32, width = "256-bit";
    if (wide512()) {
        hold = hold_512, held = 32 * 64 + 7 * 2, width = "512-bit";
    }
}
#else
#define VL(i) "ldr q" #i ", [%[w], #" #i "*16]\n"
#define VS(i) "str q" #i ", [%[g], #" #i "*16]\n"
__attribute__((noinline)) static void hold_128(uint64_t n, const uint8_t *w, uint8_t *g) {
    __asm__ volatile(ALL32(VL) "1:\n subs %[n], %[n], #1\n b.ne 1b\n" ALL32(VS)
                     : [n] "+r"(n) : [w] "r"(w), [g] "r"(g)
                     : "cc", "memory", "v0", "v1", "v2", "v3", "v4", "v5", "v6", "v7", "v8", "v9", "v10", "v11",
                       "v12", "v13", "v14", "v15", "v16", "v17", "v18", "v19", "v20", "v21", "v22", "v23", "v24",
                       "v25", "v26", "v27", "v28", "v29", "v30", "v31");
}
static void choose(void) { hold = hold_beside = hold_128, held = held_beside = 32 * 16, width = "128-bit"; }
#endif
static void keep(void *arg) {
    int64_t id = *(int64_t *)arg;
    uint8_t want[room], got[room];
    for (size_t i = 0; i < sizeof want; i++) {
        want[i] = (uint8_t)(i * 7 + (size_t)id + 1); // a pattern of its own for each register and each task
    }

    void (*mine)(uint64_t, const uint8_t *, uint8_t *) = id % 2 == 0 ? hold : hold_beside;
    size_t bytes = id % 2 == 0 ? held : held_beside;
    for (int h = 0; h < holds; h++) {
        memset(got, 0, sizeof got);
        mine(spins, want, got);
        if (memcmp(want, got, bytes) != 0) {
            atomic_fetch_add(&wrong, 1);
        }
    }

    atomic_fetch_add(&done, 1);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    choose();
    int64_t n = sn_cores() < most ? sn_cores() : most;
    for (int64_t i = 0; i < n; i++) {
        sn_spawn(keep, &i, sizeof i, 8, SN_UNBOUNDED);
    }

    while (atomic_load(&done) < n) {
        sn_sleep(10000000); // every wake finds the workers held and has one of the tasks moved
    }

    printf("%lld wrong of %lld holds, preempted %lld, %s registers\n", (long long)atomic_load(&wrong),
           (long long)(n * holds), (long long)sn_sched_preempted(), width);
    return 0;
}
`
	bin := buildProbeAs(t, filepath.Join(t.TempDir(), "build"), probe, "-O2")
	out, err := runProbe(bin)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	var wrong, holds, preempted int
	var width string
	if _, err := fmt.Sscanf(string(out), "%d wrong of %d holds, preempted %d, %s registers", &wrong, &holds, &preempted, &width); err != nil {
		t.Fatalf("unexpected output: %s", out)
	}

	if wrong != 0 || preempted < 10 {
		t.Fatalf("vector registers across preemptions: %s, want every hold whole and many preemptions", out)
	}

	t.Logf("held the %s registers through %d preemptions", width, preempted)
}

// TestPreemptedChannels has tasks that compute for a while and then
// send on a channel, beside a task computing without a wait on every
// core, with the main task waking every 10 ms: a sender is taken off
// its worker in its computing and resumed on another, and its sends,
// through the ring and the channel's lock, arrive whole and in order.
func TestPreemptedChannels(t *testing.T) {
	if !opensCode() {
		t.Skip("the probes' compiler cannot open code to preemption")
	}

	probe := `#include "internal.h"
#include <stdio.h>
#include <stdatomic.h>
SN_OPEN_CODE
enum { sends = 20, spin_ns = 15000000 };
static _Atomic int64_t stop;
static void spin(void *arg) {
    (void)arg;
    while (!atomic_load(&stop)) {
    }
}
static void sender(void *arg) {
    sn_chan *c = *(sn_chan **)arg;
    for (int64_t i = 1; i <= sends; i++) {
        int64_t until = sn_time_mono() + spin_ns;
        volatile int64_t x = 0;
        while (sn_time_mono() < until) {
            x++;
        }

        sn_chan_send(c, &i);
    }

    sn_chan_drop(&c, SN_CHAN_SEND);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    int64_t n = sn_cores();
    for (int64_t i = 0; i < n; i++) {
        sn_spawn(spin, NULL, 0, 8, SN_UNBOUNDED);
    }

    sn_chan *c = sn_chan_make(sizeof(int64_t), 8, 4, "probe");
    for (int64_t i = 0; i < n; i++) {
        sn_chan *mine = sn_chan_clone(c, SN_CHAN_SEND);
        sn_spawn(sender, &mine, sizeof mine, 8, SN_UNBOUNDED);
    }

    c = sn_chan_narrow(c, SN_CHAN_RECV); // the senders' handles end the channel
    int64_t sum = 0, got = 0, v;
    while (sn_chan_recv(c, &v)) {
        sum += v;
        got++;
    }

    atomic_store(&stop, 1);
    sn_chan_drop(&c, SN_CHAN_RECV);
    printf("%lld senders, got %lld values summing %lld, preempted %lld\n", (long long)n, (long long)got,
           (long long)sum, (long long)sn_sched_preempted());
    return 0;
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	out, err := runProbe(bin)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	var senders, got, sum, preempted int
	if _, err := fmt.Sscanf(string(out), "%d senders, got %d values summing %d, preempted %d", &senders, &got, &sum, &preempted); err != nil {
		t.Fatalf("unexpected output: %s", out)
	}

	if got != 20*senders || sum != senders*20*21/2 || preempted == 0 {
		t.Fatalf("senders preempted between sends: %s, want %d values summing %d and some preemptions", out, 20*senders, senders*20*21/2)
	}
}

// TestDeadlockWithAddedWorkers has a task on every core compute for a
// while and then wait on a channel no one sends on, with the main task
// sleeping meanwhile, so that the monitor adds a worker for its wake,
// and then waiting on the same channel: every task asleep is still
// reported as the deadlock it is, the added workers idle among the
// others.
func TestDeadlockWithAddedWorkers(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
static sn_chan *never;
static void spin_then_wait(void *arg) {
    sn_chan *c = *(sn_chan **)arg;
    int64_t until = sn_time_mono() + 60000000;
    while (sn_time_mono() < until) {
    }

    int64_t v;
    sn_chan_recv(c, &v);
    sn_chan_drop(&c, SN_CHAN_RECV);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    never = sn_chan_make(sizeof(int64_t), 8, 0, "probe");
    for (int64_t i = 0; i < sn_cores(); i++) {
        sn_chan *h = sn_chan_clone(never, SN_CHAN_RECV);
        sn_spawn(spin_then_wait, &h, sizeof h, 8, SN_UNBOUNDED);
    }

    sn_sleep(20000000); // wakes on a worker the monitor adds: every other is held
    printf("main ran again\n");
    fflush(stdout);
    int64_t v;
    sn_chan_recv(never, &v); // the sending handle is this task's own: no one sends
    return 0;
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	out, err := runProbe(bin)
	var code int
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	}

	if code != 2 || !strings.HasPrefix(string(out), "main ran again\nfatal error: all tasks are asleep - deadlock!") {
		t.Fatalf("exit %d, wanted 2 with the deadlock reported after the main task ran again:\n%s", code, out)
	}
}

// TestMonitorMovesStaleSlot has the main task wake a task into its
// worker's slot and then compute without parking until the task has
// run, while chains of tasks, each spawning the next before it ends,
// keep every other worker's own queue full, so that none runs out of
// tasks and takes the slot as a thief: the task runs only once the
// monitor has moved it to the inject queue, at its first look at which
// the worker has switched to no task since the look before, and a busy
// worker takes it from there at one of its looks. Without the move the
// task would run only once the main task parked, which it never does
// while the task has not run, until two seconds pass, so the move is
// what a run within them shows; how soon is printed, a few
// milliseconds on a quiet machine, and not held to a figure, since a
// shared runner can stall a whole machine for longer than that.
func TestMonitorMovesStaleSlot(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
static sn_chan *go;
static _Atomic int64_t ran_at;
static _Atomic bool stop;
static void chain(void *arg) {
    (void)arg;
    volatile int64_t sum = 0;
    for (int64_t i = 0; i < 20000; i++) {
        sum += i;
    }

    if (!atomic_load(&stop)) {
        sn_spawn(chain, NULL, 0, 8, SN_UNBOUNDED);
    }
}
static void waiter(void *arg) {
    (void)arg;
    int64_t v;
    sn_chan_recv(go, &v);
    atomic_store(&ran_at, sn_time_mono());
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    go = sn_chan_make(sizeof(int64_t), 8, 0, "probe");
    sn_spawn(waiter, NULL, 0, 8, SN_UNBOUNDED);
    sn_sleep(1000000); // the waiter parks on its receive
    int64_t n = 2 * sn_cores();
    for (int64_t i = 0; i < n; i++) {
        sn_spawn(chain, NULL, 0, 8, SN_UNBOUNDED);
    }

    sn_sleep(1000000); // every worker is in a chain by now
    int64_t one = 1;
    int64_t woke = sn_time_mono();
    sn_chan_send(go, &one); // the waiter wakes into this worker's slot
    int64_t at;
    while ((at = atomic_load(&ran_at)) == 0 && sn_time_mono() - woke < 2000000000) { // computing, never parking
    }

    atomic_store(&stop, true);
    printf("ran after %lld ms\n", at == 0 ? -1LL : (long long)((at - woke) / 1000000));
    sn_sleep(5000000); // the chains end
    while (sn_tasks_running() > 0) { // a task that has sent its last word may still be ending: the probe's
        sn_sleep(1000000);           // deadline, not the finish's grace, bounds a task that never ends
    }

    sn_chan_drop(&go, SN_CHAN_BOTH); // after the tasks, as a task's own handle would keep it

    return sn_finish();
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	out, err := runProbe(bin)
	var ms int
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if _, err := fmt.Sscanf(string(out), "ran after %d ms", &ms); err != nil || ms < 0 {
		t.Fatalf("the slot's task did not run while the sender computed: %s", out)
	}

	t.Logf("the slot's task ran after %d ms", ms)
}

// TestRingUnderContention has eight tasks send fifty thousand values
// each into a ring of seven places, a capacity that is no power of two,
// read by four tasks that sum what they take, and the same with values
// of no size, counted: every value sent arrives once, the ring's length
// never reads above its capacity, and the receivers end once the last
// sender has gone and the ring is drained.
func TestRingUnderContention(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
enum { senders = 8, receivers = 4, each = 50000, places = 7 };
static _Atomic int64_t sum, count, over;
static void send_ints(void *arg) {
    sn_chan *c = *(sn_chan **)arg;
    for (int64_t i = 1; i <= each; i++) {
        sn_chan_send(c, &i);
        if (sn_chan_len(c) > places) {
            atomic_fetch_add(&over, 1);
        }
    }

    sn_chan_drop(&c, SN_CHAN_SEND);
}
static void recv_ints(void *arg) {
    sn_chan *c = *(sn_chan **)arg;
    int64_t v, mine = 0;
    while (sn_chan_recv(c, &v)) {
        mine += v;
    }

    atomic_fetch_add(&sum, mine);
    sn_chan_drop(&c, SN_CHAN_RECV);
}
static void send_units(void *arg) {
    sn_chan *c = *(sn_chan **)arg;
    for (int64_t i = 0; i < each; i++) {
        sn_chan_send(c, &i); // a value of no size: the place is real, nothing is copied
    }

    sn_chan_drop(&c, SN_CHAN_SEND);
}
static void recv_units(void *arg) {
    sn_chan *c = *(sn_chan **)arg;
    int64_t mine = 0, none;
    while (sn_chan_recv(c, &none)) {
        mine++;
    }

    atomic_fetch_add(&count, mine);
    sn_chan_drop(&c, SN_CHAN_RECV);
}
static void run(sn_chan *c, void (*send)(void *), void (*recv)(void *)) {
    for (int i = 0; i < senders; i++) {
        sn_chan *h = sn_chan_clone(c, SN_CHAN_SEND);
        sn_spawn(send, &h, sizeof h, 8, SN_UNBOUNDED);
    }

    for (int i = 0; i < receivers; i++) {
        sn_chan *h = sn_chan_clone(c, SN_CHAN_RECV);
        sn_spawn(recv, &h, sizeof h, 8, SN_UNBOUNDED);
    }

    sn_chan_drop(&c, SN_CHAN_BOTH); // the tasks' handles alone remain: the last sender ends it
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    run(sn_chan_make(sizeof(int64_t), 8, places, "probe"), send_ints, recv_ints);
    run(sn_chan_make(0, 8, places, "probe"), send_units, recv_units);
    while (sn_tasks_running() > 0) {
        sn_sleep(1000000);
    }

    printf("sum %lld count %lld over %lld\n", (long long)atomic_load(&sum), (long long)atomic_load(&count),
           (long long)atomic_load(&over));
    return sn_finish();
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	out, err := runProbe(bin)
	want := fmt.Sprintf("sum %d count %d over 0\n", 8*50000*50001/2, 8*50000)
	if err != nil || string(out) != want {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestRingEndsAndFrees has a ring hold three values when its last sender
// goes: a receiver takes the three and then nothing; and senders parked
// on a full ring wake when the last receiver goes, each told its value
// was not delivered and dropping it, as the code the compiler writes
// does, and the last handle's drop is given the channel back to drop
// the values the ring still holds before it frees it: seven drops.
func TestRingEndsAndFrees(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
enum { places = 4, parked = 3 };
static _Atomic int64_t dropped, woke;
static void drop_handle(sn_chan **h, int dir) { // as the code the compiler writes for values that own something
    sn_chan *c = sn_chan_drop_held(h, dir);
    if (c == NULL) {
        return;
    }

    uint64_t pos = sn_chan_first_held(c);
    while (sn_chan_next_held(c, &pos) != NULL) {
        atomic_fetch_add(&dropped, 1);
    }

    sn_chan_free(c);
}
static void send_one(void *arg) {
    sn_chan *c = *(sn_chan **)arg;
    int64_t v = 7;
    if (!sn_chan_send(c, &v)) { // parks: the ring is full; the last receiver's going leaves it undelivered
        atomic_fetch_add(&dropped, 1);
    }

    atomic_fetch_add(&woke, 1);
    drop_handle(&c, SN_CHAN_SEND);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    sn_chan *c = sn_chan_make(sizeof(int64_t), 8, places, "probe");
    sn_chan *r = sn_chan_narrow(sn_chan_clone(c, SN_CHAN_BOTH), SN_CHAN_RECV);
    for (int64_t i = 1; i <= 3; i++) {
        sn_chan_send(c, &i);
    }

    sn_chan_drop(&c, SN_CHAN_BOTH); // the last sender: ended, with three values left
    int64_t v, got = 0;
    while (sn_chan_recv(r, &v)) {
        got += v;
    }

    bool again = sn_chan_recv(r, &v);
    sn_chan_drop(&r, SN_CHAN_RECV);
    sn_chan *d = sn_chan_make(sizeof(int64_t), 8, places, "probe");
    for (int64_t i = 0; i < places; i++) {
        sn_chan_send(d, &i); // full
    }

    for (int i = 0; i < parked; i++) {
        sn_chan *h = sn_chan_clone(d, SN_CHAN_SEND);
        sn_spawn(send_one, &h, sizeof h, 8, SN_UNBOUNDED);
    }

    sn_sleep(20000000); // the senders park
    drop_handle(&d, SN_CHAN_BOTH); // the last receiver: the parked senders wake undelivered, the ring's values go with the last handle
    while (sn_tasks_running() > 0) {
        sn_sleep(1000000);
    }

    printf("got %lld again %d woke %lld dropped %lld\n", (long long)got, again, (long long)atomic_load(&woke),
           (long long)atomic_load(&dropped));
    return sn_finish();
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	out, err := runProbe(bin)
	if err != nil || string(out) != "got 6 again 0 woke 3 dropped 7\n" {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestRingSelectRaces has a task select over two rings, each fed by a
// sender that pushes the moment the selector is about to register,
// twenty thousand rounds: every round completes, so the select's
// registration and its second try leave no push unseen, and each round
// takes exactly one value.
func TestRingSelectRaces(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
enum { rounds = 20000 };
static sn_chan *a, *b;
static _Atomic int64_t taken;
static void feed(void *arg) {
    sn_chan *c = *(sn_chan **)arg;
    for (int64_t i = 0; i < rounds / 2; i++) {
        sn_chan_send(c, &i);
    }

    sn_chan_drop(&c, SN_CHAN_SEND);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    a = sn_chan_make(sizeof(int64_t), 8, 1, "probe");
    b = sn_chan_make(sizeof(int64_t), 8, 2, "probe");
    sn_chan *fa = sn_chan_clone(a, SN_CHAN_SEND), *fb = sn_chan_clone(b, SN_CHAN_SEND);
    sn_spawn(feed, &fa, sizeof fa, 8, SN_UNBOUNDED);
    sn_spawn(feed, &fb, sizeof fb, 8, SN_UNBOUNDED);
    for (int r = 0; r < rounds; r++) {
        int64_t va, vb;
        sn_case cases[2] = { { a, &va, false, false }, { b, &vb, false, false } };
        int i = sn_select(cases, 2, false);
        if (i >= 0 && cases[i].ok) {
            atomic_fetch_add(&taken, 1);
        }
    }

    sn_chan_drop(&a, SN_CHAN_BOTH);
    sn_chan_drop(&b, SN_CHAN_BOTH);
    printf("taken %lld\n", (long long)atomic_load(&taken));
    while (sn_tasks_running() > 0) { // a task that has sent its last word may still be ending: the probe's
        sn_sleep(1000000);           // deadline, not the finish's grace, bounds a task that never ends
    }

    return sn_finish();
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	out, err := runProbe(bin)
	if err != nil || string(out) != "taken 20000\n" {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestChannelEndsAtOnce drops the last sending handle and the last
// receiving handle of a channel in two tasks at the same moment, many
// times over, in a debug build: each last handle has work to do in the
// channel as it goes, and the channel must be freed once, after both,
// never under the other, which the debug allocator's poisoning and its
// leak report hold it to. A handle given up for an end it does not hold
// stops the program, which the second probe shows.
func TestChannelEndsAtOnce(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
enum { rounds = 20000 };
static _Atomic int round_on;
static sn_chan *done;
typedef struct {
    sn_chan *h;
    int dir;
    int round;
} handle;
static void dropper(void *arg) {
    handle *h = arg;
    while (atomic_load(&round_on) != h->round) { // both drop as the round opens
        sn_spin_hint();
    }

    sn_chan_drop(&h->h, h->dir);
    int64_t one = 1;
    sn_chan_send(done, &one);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    done = sn_chan_make(sizeof(int64_t), 8, 2, "probe");
    for (int r = 1; r <= rounds; r++) {
        sn_chan *c = sn_chan_make(sizeof(int64_t), 8, 1, "probe");
        int64_t v = r;
        sn_chan_send(c, &v); // a value left in the ring goes with the channel
        handle sender = { sn_chan_clone(c, SN_CHAN_SEND), SN_CHAN_SEND, r };
        handle receiver = { sn_chan_narrow(c, SN_CHAN_RECV), SN_CHAN_RECV, r };
        sn_spawn(dropper, &sender, sizeof sender, 8, SN_UNBOUNDED);
        sn_spawn(dropper, &receiver, sizeof receiver, 8, SN_UNBOUNDED);
        atomic_store(&round_on, r);
        int64_t got;
        sn_chan_recv(done, &got);
        sn_chan_recv(done, &got);
    }

    while (sn_tasks_running() > 0) { // a task that has sent its last word may still be ending: the exit check of a
        sn_sleep(1000000);           // debug build reports a task still running, which is no leak of the channel's
    }

    printf("rounds %d\n", rounds);
    sn_chan_drop(&done, SN_CHAN_BOTH);
    return sn_finish();
}
`
	dir := t.TempDir()
	bin := buildProbe(t, filepath.Join(dir, "build"), probe)
	out, err := testproc.Command(bin).CombinedOutput()
	if err != nil || string(out) != "rounds 20000\n" {
		t.Fatalf("%v\n%s", err, out)
	}

	twice := `#include "internal.h"
int main(int argc, char **argv) {
    sn_init(argc, argv);
    sn_chan *c = sn_chan_narrow(sn_chan_make(sizeof(int64_t), 8, 1, "probe"), SN_CHAN_SEND);
    sn_chan *s = sn_chan_clone(c, SN_CHAN_SEND);
    sn_chan_drop(&s, SN_CHAN_RECV); // a sending handle given up as a receiving one, of which none is left
    sn_chan_drop(&c, SN_CHAN_SEND);
    return sn_finish();
}
`
	bin = buildProbe(t, filepath.Join(dir, "twice"), twice)
	out, err = testproc.Command(bin).CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.Contains(string(out), "a channel handle was given up twice") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestSocketsWithEveryWorkerBusy holds a socket's task to waking while
// every worker is busy: chains of tasks, each spawning the next before
// it ends, keep every worker's own queue full, so that no worker runs
// out of tasks to look at the sockets' poller and none waits in it,
// and a client outside the scheduler connects once they do. Only the
// monitor's look hears of the connection; without it the accepting task
// would wait for ever, and the test's alarm would end it.
func TestSocketsWithEveryWorkerBusy(t *testing.T) {
	probe := `#include "internal.h"
#include "probe.h"
#include <stdio.h>
static _Atomic bool accepted;
static int64_t listener, port;
static sn_chan *done;
static void chain(void *arg) {
    (void)arg;
    volatile int64_t sum = 0;
    for (int64_t i = 0; i < 20000; i++) {
        sum += i;
    }

    if (!atomic_load(&accepted)) {
        sn_spawn(chain, NULL, 0, 8, SN_UNBOUNDED);
    }
}
static void serve(void *arg) {
    (void)arg;
    int64_t conn = -1;
    int64_t code = sn_net_accept(listener, &conn);
    atomic_store(&accepted, true);
    sn_chan_send(done, &code);
}
static void *client(void *arg) {
    (void)arg;
    sn_sleep_ns(300000000);
    if (probe_connect_loopback(port) == PROBE_NO_SOCKET) {
        puts("connect failed");
    }

    return NULL;
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    probe_alarm(20);
    if (!probe_listen_loopback(&listener, &port)) {
        puts("listen failed");
        return 1;
    }

    done = sn_chan_make(sizeof(int64_t), 8, 1, "probe");
    sn_spawn(serve, NULL, 0, 8, SN_UNBOUNDED);
    int64_t n = 4 * sn_cores();
    for (int64_t i = 0; i < n; i++) {
        sn_spawn(chain, NULL, 0, 8, SN_UNBOUNDED);
    }

    probe_thread id = probe_thread_start(client, NULL);
    int64_t code;
    sn_chan_recv(done, &code);
    probe_thread_join(id);
    printf("accepted: %lld\n", (long long)code);
    while (sn_tasks_running() > 0) { // a task that has sent its last word may still be ending: the probe's
        sn_sleep(1000000);           // deadline, not the finish's grace, bounds a task that never ends
    }

    sn_chan_drop(&done, SN_CHAN_BOTH); // after the tasks, as a task's own handle would keep it

    return sn_finish();
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	out, err := testproc.Command(bin).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if string(out) != "accepted: 0\n" {
		t.Fatalf("got %q, want the connection accepted", out)
	}
}

// TestKeeperRestsOnUnwaitedEvents holds the keeper to resting while
// the sockets' poller holds events no task waits for: a connection
// accepted and left unread, with data in it and room to send, while the
// main task sleeps half a second. The keeper's wait ends on those
// events, and a keeper that left them in the poller would wait again,
// end at once and spin through the sleep, using a second of the
// processor for each second of it.
func TestKeeperRestsOnUnwaitedEvents(t *testing.T) {
	probe := `#include "internal.h"
#include "probe.h"
#include <stdio.h>
static int64_t listener, port;
static sn_chan *done;
static void serve(void *arg) {
    (void)arg;
    int64_t conn = -1;
    int64_t code = sn_net_accept(listener, &conn);
    sn_chan_send(done, &code);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    probe_alarm(20);
    if (!probe_listen_loopback(&listener, &port)) {
        puts("listen failed");
        return 1;
    }

    done = sn_chan_make(sizeof(int64_t), 8, 1, "probe");
    sn_spawn(serve, NULL, 0, 8, SN_UNBOUNDED);
    probe_socket s = probe_connect_loopback(port);
    if (s == PROBE_NO_SOCKET) {
        puts("connect failed");
        return 1;
    }

    int64_t code;
    sn_chan_recv(done, &code);
    if (probe_send(s, "abc", 3) != 3) {
        puts("send failed");
        return 1;
    }

    int64_t before = probe_cpu_ns() / 1000;
    sn_sleep(500000000);
    int64_t used = probe_cpu_ns() / 1000 - before;
    printf("accepted: %lld\n", (long long)code);
    if (used > 150000) {
        printf("the sleep used %lld µs of the processor\n", (long long)used);
    }

    sn_chan_drop(&done, SN_CHAN_BOTH);
    probe_close_socket(s);
    return sn_finish();
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	out, err := testproc.Command(bin).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if string(out) != "accepted: 0\n" {
		t.Fatalf("got %q, want the connection accepted and the keeper at rest", out)
	}
}

// TestFarDeadlineWakesNoKeeper holds a deadline far ahead to waking no
// worker to keep time while a worker runs, and to its keeper all the
// same by the time it is due. A task echoes a connection whose read
// deadline is 75 s away: each byte wakes it out of the keeper's wait,
// and no other worker is woken to keep time for the microseconds it
// runs, where one was for every byte. Then the main task starts a timer
// 1.2 s ahead, further than the lead a keeper is wanted at, and computes
// past it without a wait: no worker is woken at the timer's start, and a
// worker keeps time for it before it is due, the one the monitor woke
// once the timer was near or one that came to wait meanwhile, so that
// the task waiting on the timer runs at its time.
func TestFarDeadlineWakesNoKeeper(t *testing.T) {
	probe := `#include "internal.h"
#include "probe.h"
#include <stdio.h>
enum { pings = 200 };
static int64_t listener, port;
static sn_chan *served, *parked, *fired, *woke;
static void serve(void *arg) {
    (void)arg;
    int64_t conn = -1, code = sn_net_accept(listener, &conn);
    if (code == 0) {
        sn_net_setDeadline(conn, 0, INT64_C(75000000000), 1);
        uint8_t byte;
        for (;;) {
            sn_slice_u8 buf = { &byte, 1, 1 };
            int64_t n = 0;
            if (sn_net_read(conn, &buf, &n) != 0 || n == 0 || sn_net_write(conn, buf, &n) != 0) {
                break;
            }
        }

        sn_net_closeConn(conn);
    }

    sn_chan_send(served, &code);
}
static void wait_timer(void *arg) {
    (void)arg;
    int64_t one = 1;
    sn_chan_send(parked, &one);
    sn_time at;
    sn_chan_recv(fired, &at);
    int64_t now = sn_time_mono();
    sn_chan_send(woke, &now);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    probe_alarm(20);
    if (!probe_listen_loopback(&listener, &port)) {
        puts("listen failed");
        return 1;
    }

    served = sn_chan_make(sizeof(int64_t), 8, 1, "probe");
    parked = sn_chan_make(sizeof(int64_t), 8, 1, "probe");
    woke = sn_chan_make(sizeof(int64_t), 8, 1, "probe");
    fired = sn_chan_make(sizeof(sn_time), 8, 1, "probe");
    sn_spawn(serve, NULL, 0, 8, SN_UNBOUNDED);
    probe_socket s = probe_connect_loopback(port);
    if (s == PROBE_NO_SOCKET) {
        puts("connect failed");
        return 1;
    }

    char byte = 'a';
    probe_send(s, &byte, 1); // the first byte, before the count: the task sets its deadline on its way to it
    probe_recv(s, &byte, 1);
    int64_t before = sn_sched_told();
    for (int i = 0; i < pings; i++) {
        if (probe_send(s, &byte, 1) != 1 || probe_recv(s, &byte, 1) != 1) {
            puts("echo failed");
            return 1;
        }
    }

    int64_t echoing = sn_sched_told() - before;
    if (echoing > pings / 10) {
        printf("%lld workers woken to keep time over %d bytes echoed\n", (long long)echoing, pings);
    }

    sn_spawn(wait_timer, NULL, 0, 8, SN_UNBOUNDED);
    int64_t one;
    sn_chan_recv(parked, &one);
    sn_sleep(10000000); // the task parks on its channel, and its worker waits
    for (int64_t settled = sn_time_mono() + 2000000; sn_time_mono() < settled;) { // and a worker that spun on the main
    }                                                                             // task's wake waits too, keeping no time

    before = sn_sched_told();
    int64_t start = sn_time_mono(), due = start + 1200000000;
    sn_time_startTimer(sn_chan_clone(fired, SN_CHAN_SEND), due - start, 0);
    int64_t starting = sn_sched_told() - before;
    bool kept = false; // a keeper was found sleeping until the timer or sooner, before it was due
    for (int64_t now = start; now < due + 100000000; now = sn_time_mono()) { // computing past the timer, with no wait
        kept = kept || (now < due && sn_sched_kept_until() <= due + 1000000); // the timer's own time, read after due's
    }

    int64_t at;
    sn_chan_recv(woke, &at);
    int64_t for_timer = sn_sched_told() - before;
    kept = kept || for_timer > 0; // or one was woken to keep time for it, which a sample of a busy machine may miss
    printf("at the timer's start: %lld, by its time: %s\n", (long long)starting, kept ? "kept" : "no keeper");
    if (at - due > 500000000) {
        printf("the timer's task ran %lld ms late\n", (long long)((at - due) / 1000000));
    }

    fprintf(stderr, "woken to keep time: %lld echoing, %lld for the timer; its task %lld us after its time\n",
            (long long)echoing, (long long)for_timer, (long long)((at - due) / 1000));
    probe_close_socket(s);
    int64_t code;
    sn_chan_recv(served, &code);
    sn_chan_drop(&served, SN_CHAN_BOTH);
    sn_chan_drop(&parked, SN_CHAN_BOTH);
    sn_chan_drop(&woke, SN_CHAN_BOTH);
    sn_chan_drop(&fired, SN_CHAN_BOTH);
    return sn_finish();
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	command := testproc.Command(bin)
	var logged strings.Builder
	command.Stderr = &logged
	out, err := command.Output()
	t.Log(strings.TrimSpace(logged.String()))
	if err != nil {
		t.Fatalf("%v\n%s%s", err, out, logged.String())
	}

	if string(out) != "at the timer's start: 0, by its time: kept\n" {
		t.Fatalf("got %q, want no worker woken for a deadline far ahead, and a keeper by its time", out)
	}
}

// TestLookupsOffTheWorkers holds lookups to running beside the workers:
// a name server that does not answer, here a getaddrinfo of the test's
// own that blocks until the test lets it go, which the linker takes
// over the system's, holds twice as many lookups as there are workers,
// and a task spawned after them still computes, while a lookup with a
// timeout of 50 ms gives up on time. A lookup that held its worker
// would leave the computation none to run on, and the test's alarm
// would end it.
func TestLookupsOffTheWorkers(t *testing.T) {
	probe := `#define _GNU_SOURCE
#define _DARWIN_C_SOURCE
#define SN_LIBC_OWN // the C library's own names, two of which this probe defines
#include "internal.h"
#include "probe.h"
#include <stdio.h>
#if !defined(_WIN32)
#include <netdb.h>
#endif
static sn_mutex gate_mu = SN_MUTEX_INIT;
static sn_cond gate_cv = SN_COND_INIT;
static bool gate_open;
static void wait_for_gate(void) {
    sn_mutex_lock(&gate_mu);
    while (!gate_open) {
        sn_cond_wait(&gate_cv, &gate_mu);
    }

    sn_mutex_unlock(&gate_mu);
}
#if defined(_WIN32)
// The runtime calls the system's resolver through its slot of the table
// of imports, which this object defines, so that the linker takes it
// over the system library's.
static INT WSAAPI held_lookup(PCWSTR node, PCWSTR service, const ADDRINFOW *hints, PADDRINFOW *res) {
    (void)node, (void)service, (void)hints;
    *res = NULL;
    wait_for_gate();
    return EAI_NONAME;
}
static VOID WSAAPI held_free(PADDRINFOW ai) {
    (void)ai;
}
void *__imp_GetAddrInfoW = (void *)held_lookup;
void *__imp_FreeAddrInfoW = (void *)held_free;
#else
int getaddrinfo(const char *node, const char *service, const struct addrinfo *hints, struct addrinfo **res) {
    (void)node, (void)service, (void)hints;
    *res = NULL;
    wait_for_gate();
    return EAI_NONAME;
}
void freeaddrinfo(struct addrinfo *ai) {
    (void)ai;
}
#endif
static sn_chan *results;
static sn_chan *computed;
static void look(void *arg) {
    int64_t timeout = *(int64_t *)arg;
    sn_slice out = {0};
    sn_string reason = SN_STR("", 0);
    int64_t code = sn_net_lookup(SN_STR("hangs.test", 10), timeout, &out, &reason);
    sn_chan_send(results, &code);
}
static void compute(void *arg) {
    (void)arg;
    volatile int64_t sum = 0;
    for (int64_t i = 0; i < 100000000; i++) {
        sum += i % 7;
    }

    int64_t got = sum;
    sn_chan_send(computed, &got);
}
int main(int argc, char **argv) {
    sn_init(argc, argv);
    probe_alarm(30);
    int64_t n = 2 * sn_cores();
    results = sn_chan_make(sizeof(int64_t), 8, n + 1, "probe");
    computed = sn_chan_make(sizeof(int64_t), 8, 1, "probe");
    for (int64_t i = 0; i < n; i++) {
        int64_t none = 0;
        sn_spawn(look, &none, sizeof none, 8, SN_UNBOUNDED);
    }

    int64_t late = 50000000;
    sn_spawn(look, &late, sizeof late, 8, SN_UNBOUNDED);
    sn_spawn(compute, NULL, 0, 8, SN_UNBOUNDED);
    int64_t sum;
    sn_chan_recv(computed, &sum);
    printf("computed %lld\n", (long long)sum);
    int64_t code;
    sn_chan_recv(results, &code);
    printf("first back: %s\n", code == SN_NET_TIMED_OUT ? "timed out" : "something else");
    sn_mutex_lock(&gate_mu);
    gate_open = true;
    sn_cond_broadcast(&gate_cv);
    sn_mutex_unlock(&gate_mu);
    int64_t none = 0;
    for (int64_t i = 0; i < n; i++) {
        sn_chan_recv(results, &code);
        none += code == SN_NET_NO_SUCH_HOST;
    }

    printf("no such host: %s\n", none == n ? "all" : "not all");
    while (sn_tasks_running() > 0) { // a task that has sent its last word may still be ending: the probe's
        sn_sleep(1000000);           // deadline, not the finish's grace, bounds a task that never ends
    }

    sn_chan_drop(&results, SN_CHAN_BOTH);
    sn_chan_drop(&computed, SN_CHAN_BOTH); // after the tasks, as a task's own handle would keep it

    return sn_finish();
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "build"), probe)
	out, err := testproc.Command(bin).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	if want := "computed 299999995\nfirst back: timed out\nno such host: all\n"; string(out) != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}

func bit(b bool) int {
	if b {
		return 1
	}

	return 0
}

// buildProbe compiles a C program against the whole runtime in dir, as
// a build compiles the runtime and with its flags, as a debug build
// so that the runtime's checks and its leak report run; it skips the
// test without a C compiler.
func buildProbe(t *testing.T, dir, src string) string {
	t.Helper()
	return buildProbeAs(t, dir, src, "-O1", "-DSN_DEBUG")
}

// buildProbeAs is buildProbe with the options of the build named: a
// debug build's, or a release build's for a probe that measures.
func buildProbeAs(t *testing.T, dir, src string, mode ...string) string {
	t.Helper()
	cc := probeCompiler()

	if _, err := exec.LookPath(cc); err != nil {
		t.Skip("no C compiler")
	}

	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	for name, data := range Files() {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for name, text := range map[string]string{"probe.c": src, "probe.h": probeHeader} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	bin := probePath(dir)
	args := []string{"-std=c11", "-Wall", "-Wextra", "-Werror", "-Wno-tautological-compare", "-fwrapv", "-fno-strict-aliasing", "-ffp-contract=off"}
	args = append(append(append(args, systemProbeFlags()...), mode...), TrapFlags()...)
	objects := runtimeObjects(t, cc, args)
	args = append(args, "-o", bin, filepath.Join(dir, "probe.c"))
	args = append(append(args, objects...), systemProbeSources(t, dir)...)
	if runtime.GOOS != windowsOS {
		args = append(args, posixProbeLibs...)
	}
	if b, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}

	return bin
}

// runtimeObjects returns the runtime's objects as cc compiles them with
// args. They are compiled once for each args and linked into every probe
// that asks for the same, since the runtime takes far longer to compile
// than a probe.
func runtimeObjects(t *testing.T, cc string, args []string) []string {
	t.Helper()
	key := strings.Join(append([]string{cc}, args...), " ")
	if objects := compiledRuntimes[key]; objects != nil {
		return objects
	}

	dir := filepath.Join(objectsDir, strconv.Itoa(len(compiledRuntimes)))
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	for name, data := range Files() {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	paths := Paths(dir)
	compile := exec.Command(cc, append(append(slices.Clone(args), "-Wno-unused-command-line-argument", "-c"), paths...)...) // args hold the link's options too
	compile.Dir = dir                                                                                                       // where the objects are written
	if out, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	objects := make([]string, len(paths))
	for i, path := range paths {
		objects[i] = strings.TrimSuffix(path, ".c") + ".o"
	}

	compiledRuntimes[key] = objects
	return objects
}

// runProbe runs the probe bin with args and returns what it wrote, its
// output and its errors together. A probe still running at probeTimeout
// is a hang, a lost wake: it is reported with each of its threads'
// stacks, as the system's debugger reads them, and then ended.
func runProbe(bin string, args ...string) ([]byte, error) {
	var out bytes.Buffer
	cmd := testproc.Command(bin, args...)
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return out.Bytes(), err
	case <-time.After(probeTimeout):
		stacks := threadStacks(cmd.Process.Pid)
		cmd.Process.Kill()
		<-done
		return out.Bytes(), fmt.Errorf("still running after %v, its threads:\n%s", probeTimeout, stacks)
	}
}

// threadStacks returns the stack of each thread of the process pid, as
// the system's debugger prints them, or why it could not read them.
func threadStacks(pid int) string {
	ctx, cancel := context.WithTimeout(context.Background(), stacksTimeout)
	defer cancel()
	p := strconv.Itoa(pid)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case windowsOS:
		cmd = testproc.CommandContext(ctx, windowsDebugger(), "-p", p, "-c", cdbStacks)
	case darwinOS:
		cmd = testproc.CommandContext(ctx, lldbName, "--batch", "-p", p, "-o", lldbStacks)
	default:
		cmd = testproc.CommandContext(ctx, gdbName, "-batch", "-p", p, "-ex", gdbStacks)
	}

	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Sprintf("%s: %v\n%s", cmd.Path, err, out)
	}

	return string(out)
}

// windowsDebugger returns the cdb on the path, else the one Windows'
// SDK installs for the processor the tests run on.
func windowsDebugger() string {
	if path, err := exec.LookPath(cdbName); err == nil {
		return path
	}

	parts := append([]string{os.Getenv(programFilesX86)}, windowsKitDebuggers...)
	return filepath.Join(append(parts, kitProcessors[runtime.GOARCH], cdbName+windowsSuffix)...)
}

// opensCode reports whether the probes' compiler can open a unit's
// code to preemption, which the mark needs clang for (snello.h,
// SN_OPEN_CODE): a probe another compiler built has no open code, and
// a test of its tasks' preemption has nothing to test.
func opensCode() bool {
	cmd := exec.Command(probeCompiler(), "-E", "-x", "c", "-")
	cmd.Stdin = strings.NewReader("__clang__\n")
	out, err := cmd.Output()
	return err != nil || !strings.Contains(string(out), "__clang__") // a compiler that defines the name writes its value
}

// probeCompiler returns the C compiler a probe is built with: the one
// CC names, else the system's.
func probeCompiler() string {
	if cc := os.Getenv("CC"); cc != "" {
		return cc
	}

	if runtime.GOOS == windowsOS {
		return probeWindowsCC
	}

	return probeCC
}

// probePath returns the path of a probe's binary in dir.
func probePath(dir string) string {
	if runtime.GOOS == windowsOS {
		return filepath.Join(dir, probeBinary+windowsSuffix)
	}

	return filepath.Join(dir, probeBinary)
}

// systemProbeFlags returns the options a probe's compile and link take
// on the system the tests run on.
func systemProbeFlags() []string {
	if runtime.GOOS == windowsOS {
		return windowsProbeFlags
	}

	return posixProbeFlags
}

// systemProbeSources writes into dir the sources a probe is built with
// on the system the tests run on, beside its own, and returns their
// paths: windowsBinary's on Windows, none elsewhere.
func systemProbeSources(t *testing.T, dir string) []string {
	t.Helper()
	if runtime.GOOS != windowsOS {
		return nil
	}

	path := filepath.Join(dir, "windows_binary.c")
	if err := os.WriteFile(path, []byte(windowsBinary), 0o644); err != nil {
		t.Fatal(err)
	}

	return []string{path}
}

// probeLines runs a probe built against the whole runtime with input
// on its standard input and returns its output lines.
func probeLines(t *testing.T, name, src, input string) []string {
	t.Helper()
	bin := buildProbe(t, filepath.Join(t.TempDir(), name), src)
	cmd := testproc.Command(bin)
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}

	text := strings.TrimSuffix(string(out), "\n")
	if text == "" {
		return nil
	}

	return strings.Split(text, "\n")
}

// codes reads a sequence of hexadecimal code points.
func codes(t *testing.T, s string) []rune {
	t.Helper()
	var out []rune
	for f := range strings.FieldsSeq(s) {
		n, err := strconv.ParseUint(f, 16, 32)
		if err != nil {
			t.Fatalf("bad code point %q", f)
		}

		out = append(out, rune(n))
	}

	return out
}

func hexText(rs []rune) string {
	parts := make([]string, len(rs))
	for i, r := range rs {
		parts[i] = fmt.Sprintf("%04X", r)
	}

	return strings.Join(parts, " ")
}

// The probe of the case test: each line of its input is a mode and
// code points, and it answers with code points.
const textProbe = `#include "snello.h"
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static sn_string encode(const int32_t *rs, int n) {
    uint8_t *p = sn_alloc((size_t)n * 4 + 1);
    int64_t at = 0;
    for (int i = 0; i < n; i++) {
        at += sn_utf8_encode(rs[i], p + at);
    }

    return (sn_string){p, at, at > 0 ? at : 0};
}

static void print(sn_string s) {
    for (int64_t i = 0; i < s.len;) {
        int32_t r;
        i += sn_utf8_decode(s.ptr + i, s.len - i, &r);
        printf(i == s.len ? "%04X" : "%04X ", r);
    }
}

int main(void) {
    char line[4096];
    while (fgets(line, sizeof line, stdin)) {
        char mode[16];
        int at = 0, used;
        if (sscanf(line, "%15s%n", mode, &used) != 1) {
            continue;
        }

        at += used;
        int32_t rs[256];
        int n = 0;
        unsigned v;
        while (sscanf(line + at, "%x%n", &v, &used) == 1) {
            rs[n++] = (int32_t)v;
            at += used;
        }

        sn_string s = encode(rs, n);
        if (strcmp(mode, "case") == 0) {
            sn_string u = sn_to_upper(s), l = sn_to_lower(s);
            print(u);
            printf(";");
            print(l);
            printf("\n");
            sn_string_drop(&u);
            sn_string_drop(&l);
        }

        sn_string_drop(&s);
    }

    return 0;
}
`

// TestCaseMapping checks the full case mappings of strings against
// SpecialCasing.txt and UnicodeData.txt for every assigned code point:
// a mapping of SpecialCasing.txt that holds in every language, else the
// simple mapping, upper and lower; and the final sigma in context.
// std/std_test.go's TestTitleCase checks title case, which is Snello.
func TestCaseMapping(t *testing.T) {
	facts := readUCD(t)
	special := [3]map[rune][]rune{{}, {}, {}}
	read := func(file string, each func(f []string)) {
		data, err := os.ReadFile(filepath.Join(ucd, file))
		if err != nil {
			t.Fatal(err)
		}

		for _, line := range strings.Split(string(data), "\n") {
			line, _, _ = strings.Cut(line, "#")
			f := strings.Split(line, ";")
			if len(f) < 3 {
				continue
			}

			for i := range f {
				f[i] = strings.TrimSpace(f[i])
			}

			each(f)
		}
	}

	read("SpecialCasing.txt", func(f []string) {
		if len(f) >= 5 && f[4] == "" {
			r := codes(t, f[0])[0]
			special[0][r], special[1][r], special[2][r] = codes(t, f[3]), codes(t, f[1]), codes(t, f[2])
		}
	})

	var input strings.Builder
	var runes []rune
	for r := rune(0); r <= 0x10FFFF; r++ {
		if f := facts[r]; f != nil && f.category != "Cs" && f.category != "" {
			runes = append(runes, r)
			fmt.Fprintf(&input, "case %04X\n", r)
		}
	}

	sigma := [][2]string{ // a capital sigma lowered in context, and what it gives
		{"03A3", "03C3"},                     // alone: no cased letter before
		{"0041 03A3", "0061 03C2"},           // at the end of a word
		{"0041 03A3 0042", "0061 03C3 0062"}, // inside a word
		{"0041 0027 03A3", "0061 0027 03C2"}, // a case-ignorable apostrophe between
		{"0041 03A3 0027 0042", "0061 03C3 0027 0062"},
		{"03A3 0041", "03C3 0061"},
	}
	for _, c := range sigma {
		fmt.Fprintf(&input, "case %s\n", c[0])
	}

	got := probeLines(t, "case", textProbe, input.String())
	if len(got) != len(runes)+len(sigma) {
		t.Fatalf("the probe answered %d lines, want %d", len(got), len(runes)+len(sigma))
	}

	failures := 0
	fail := func(format string, args ...any) {
		failures++
		if failures <= 10 {
			t.Errorf(format, args...)
		}
	}

	for i, r := range runes {
		f := facts[r]
		simple := [2]rune{f.upper, f.lower}
		parts := strings.Split(got[i], ";")
		for k, name := range []string{"upper", "lower"} {
			want := []rune{simple[k]}
			if m, ok := special[k][r]; ok {
				want = m
			}

			if r == 0x03A3 && k == 1 {
				want = []rune{0x03C3} // alone, the sigma is not final
			}

			if parts[k] != hexText(want) {
				fail("%s of %04X: got %s, want %s", name, r, parts[k], hexText(want))
			}
		}
	}

	for i, c := range sigma {
		if parts := strings.Split(got[len(runes)+i], ";"); parts[1] != c[1] {
			fail("lower of %s: got %s, want %s", c[0], parts[1], c[1])
		}
	}

	if failures > 0 {
		t.Fatalf("%d failures", failures)
	}
}

// TestPieces holds the appends, which copy a short piece without
// memcpy, to a byte-by-byte reference: pieces of every length to forty
// appended to a builder and to a string.
func TestPieces(t *testing.T) {
	probe := `#include "internal.h"
#include <stdio.h>
#include <string.h>
static uint64_t seed = 88172645463325252ull;
static uint64_t next(void) { seed ^= seed << 13; seed ^= seed >> 7; seed ^= seed << 17; return seed; }
int main(void) {
    static uint8_t piece[41], want[4000];
    int bad = 0;
    sn_slice_u8 built = {NULL, 0, 0};
    sn_string joined = {(const uint8_t *)"", 0, 0};
    int64_t total = 0;
    for (int64_t n = 0; n <= 40 && bad < 10; n++) {
        for (int64_t i = 0; i < n; i++) piece[i] = (uint8_t)next();
        sn_string p = {piece, n, 0};
        sn_strings_appendString(&built, p);
        sn_string_append(&joined, &p);
        sn_memcpy(want + total, piece, (size_t)n);
        total += n;
        if (built.len != total || sn_memcmp(built.ptr, want, (size_t)total) != 0) { printf("builder after %lld\n", (long long)n); bad++; }
        if (joined.len != total || sn_memcmp(joined.ptr, want, (size_t)total) != 0) { printf("string after %lld\n", (long long)n); bad++; }
    }
    sn_slice_free((sn_slice *)&built);
    sn_string_drop(&joined);
    return bad;
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "pieces"), probe)
	if out, err := testproc.Command(bin).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestRandom holds the runtime's random source against Go's. The
// thread's generator, keyed with Go's own test seed and drawn from as
// the package functions draw, gives the numbers Go's ChaCha8 gives,
// through its refills and past the points where it keys itself again;
// the 128-bit multiply gives Go's two halves. Four threads that key
// themselves each draw numbers of their own, about half of whose bits
// are set, on a system that gives random bytes and on one that gives
// none, where the key is made of the clock.
func TestRandom(t *testing.T) {
	const seed, count = "ABCDEFGHIJKLMNOPQRSTUVWXYZ123456", 3000
	pairs := [][2]uint64{{0, 0}, {1, 1}, {1<<64 - 1, 1<<64 - 1}, {1<<64 - 1, 2}, {0x123456789abcdef0, 0xfedcba9876543210}, {1 << 32, 1 << 32}, {1<<63 + 1, 3}}
	var muls strings.Builder
	for _, p := range pairs {
		fmt.Fprintf(&muls, "{%du, %du},", p[0], p[1])
	}

	// A thread's 4096 numbers hold 262,144 bits, 131,072 of them set give
	// or take 256: a count more than 1,536 away, six times that, is a
	// generator that is not even.
	probe := `#include "internal.h"
#include "probe.h"
#include <stdio.h>
static uint64_t first[4];
static int ones[4];
static void *draw(void *arg) {
    int k = (int)(intptr_t)arg;
    first[k] = sn_math__rand_random();
    for (int i = 0; i < 4096; i++) ones[k] += __builtin_popcountll(sn_math__rand_random());
    return NULL;
}
int main(int argc, char **argv) {
    (void)argv;
    sn_rand_no_system = argc > 1;
    sn_rand_key((const uint8_t *)"` + seed + `");
    for (int i = 0; i < ` + strconv.Itoa(count) + `; i++) printf("%llx\n", (unsigned long long)sn_math__rand_random());
    uint64_t pairs[][2] = {` + muls.String() + `};
    for (size_t i = 0; i < sizeof pairs / sizeof pairs[0]; i++) {
        uint64_t lo, hi = sn_math__bits_mul64(pairs[i][0], pairs[i][1], &lo);
        printf("%llx %llx\n", (unsigned long long)hi, (unsigned long long)lo);
    }
    probe_thread th[4];
    for (intptr_t k = 0; k < 4; k++) th[k] = probe_thread_start(draw, (void *)k);
    for (int k = 0; k < 4; k++) probe_thread_join(th[k]);
    int same = 0, off = 0;
    for (int a = 0; a < 4; a++) {
        for (int b = a + 1; b < 4; b++) same += first[a] == first[b];
        off += ones[a] < 131072 - 1536 || ones[a] > 131072 + 1536;
    }
    printf("%d %d\n", same, off);
}
`
	bin := buildProbe(t, filepath.Join(t.TempDir(), "random"), probe)
	var key [32]byte
	copy(key[:], seed)
	for _, source := range []string{"the system", "the clock"} {
		cmd := testproc.Command(bin)
		if source == "the clock" {
			cmd.Args = append(cmd.Args, "clock")
		}

		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("keyed from %s: %v", source, err)
		}

		lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
		if len(lines) != count+len(pairs)+1 {
			t.Fatalf("keyed from %s: got %d lines, want %d", source, len(lines), count+len(pairs)+1)
		}

		want := rand.NewChaCha8(key)
		for i := range count {
			if w := strconv.FormatUint(want.Uint64(), 16); lines[i] != w {
				t.Fatalf("number %d of the generator: got %s, want %s", i, lines[i], w)
			}
		}

		for i, p := range pairs {
			hi, lo := bits.Mul64(p[0], p[1])
			if w := fmt.Sprintf("%x %x", hi, lo); lines[count+i] != w {
				t.Errorf("%d times %d: got %s, want %s", p[0], p[1], lines[count+i], w)
			}
		}

		if got := lines[len(lines)-1]; got != "0 0" {
			t.Errorf("keyed from %s, threads that drew the same first number, and threads whose bits are not about half set: got %s, want 0 0", source, got)
		}
	}
}

// TestAllocCounts holds the counts of what sn_alloc gives out, which
// each thread keeps for itself: four threads' blocks and bytes are all
// in the sum, while the threads run and after they have ended, and a
// block of no bytes is a block.
func TestAllocCounts(t *testing.T) {
	probe := `#include "internal.h"
#include "probe.h"
#include <stdio.h>
static void *work(void *arg) {
    (void)arg;
    for (int i = 0; i < 10000; i++) sn_free(sn_alloc(48));
    return NULL;
}
int main(void) {
    int64_t b0, n0, b1, n1, b2, n2;
    sn_alloc_counts(&b0, &n0);
    probe_thread th[4];
    for (int k = 0; k < 4; k++) th[k] = probe_thread_start(work, NULL);
    for (int k = 0; k < 4; k++) probe_thread_join(th[k]);
    sn_alloc_counts(&b1, &n1);
    sn_free(sn_alloc(0));
    sn_free(sn_alloc(1000));
    sn_alloc_counts(&b2, &n2);
    printf("%lld %lld %lld %lld\n", (long long)(b1 - b0), (long long)(n1 - n0), (long long)(b2 - b1), (long long)(n2 - n1));
}
`
	for _, mode := range [][]string{{"-O1", "-DSN_DEBUG"}, {"-O2"}} {
		bin := buildProbeAs(t, filepath.Join(t.TempDir(), "counts"), probe, mode...)
		out, err := testproc.Command(bin).Output()
		if err != nil {
			t.Fatalf("%v: %v", mode, err)
		}

		if got, want := string(out), "40000 1920000 2 1000\n"; got != want {
			t.Errorf("%v: blocks and bytes of four threads, then of two blocks more: got %q, want %q", mode, got, want)
		}
	}
}

// TestAllocThreads has several threads grow the same classes at once,
// each taking many blocks of each size without freeing one, so that
// every thread cuts spans the others cut too: every block is one
// thread's alone, as the tag each thread fills its blocks with still
// says once all have run, and no two blocks overlap. The sizes are of
// classes whose span ends on a batch of one block among them, and of
// the smallest and the largest. A second pass frees another thread's
// blocks while it takes more, and the tags hold again. The blocks of a
// span are taken under the class's lock: taken outside it, two threads
// are given the same ones.
func TestAllocThreads(t *testing.T) {
	probe := fmt.Sprintf(`#include "internal.h"
#include "probe.h"
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
enum { threads = %d, blocks = %d, sizes = 8 };
static const size_t size_of[sizes] = {16, 48, 112, 160, 448, 640, 896, 1024};
static unsigned char *held[threads][sizes][blocks];
static unsigned char *more[threads][sizes][blocks];
static void *take(void *arg) {
    int id = (int)(intptr_t)arg;
    for (int i = 0; i < blocks; i++) {
        for (int s = 0; s < sizes; s++) {
            held[id][s][i] = sn_alloc(size_of[s]);
            memset(held[id][s][i], id + 1, size_of[s]);
        }
    }
    return NULL;
}
static void *swap(void *arg) {
    int id = (int)(intptr_t)arg, neighbour = (id + 1) %% threads;
    for (int i = 0; i < blocks; i++) {
        for (int s = 0; s < sizes; s++) {
            sn_free(held[neighbour][s][i]);
            more[id][s][i] = sn_alloc(size_of[s]);
            memset(more[id][s][i], id + 101, size_of[s]);
        }
    }
    return NULL;
}
static int by_address(const void *a, const void *b) {
    const unsigned char *x = *(unsigned char *const *)a, *y = *(unsigned char *const *)b;
    return x < y ? -1 : x > y;
}
static long wrong(unsigned char *(*of)[sizes][blocks], int tag) {
    static unsigned char *sorted[threads * blocks];
    long bad = 0;
    for (int s = 0; s < sizes; s++) {
        for (int id = 0; id < threads; id++) {
            for (int i = 0; i < blocks; i++) {
                unsigned char *p = of[id][s][i];
                sorted[id * blocks + i] = p;
                for (size_t b = 0; b < size_of[s]; b++) {
                    if (p[b] != (unsigned char)(id + tag)) {
                        bad++;
                        break;
                    }
                }
            }
        }
        qsort(sorted, threads * blocks, sizeof sorted[0], by_address);
        for (int i = 1; i < threads * blocks; i++) {
            if ((size_t)(sorted[i] - sorted[i - 1]) < size_of[s]) {
                bad++;
            }
        }
    }
    return bad;
}
static void run(void *(*work)(void *)) {
    probe_thread started[threads];
    for (int id = 0; id < threads; id++) {
        started[id] = probe_thread_start(work, (void *)(intptr_t)id);
    }
    for (int id = 0; id < threads; id++) {
        probe_thread_join(started[id]);
    }
}
int main(void) {
    run(take);
    long first = wrong(held, 1);
    run(swap);
    printf("%%ld %%ld\n", first, wrong(more, 101));
    return 0;
}
`, allocThreads, allocBlocks)
	for _, mode := range [][]string{{"-O1", "-DSN_DEBUG"}, {"-O2"}} {
		bin := buildProbeAs(t, filepath.Join(t.TempDir(), "threads"), probe, mode...)
		out, err := runProbe(bin)
		if err != nil {
			t.Fatalf("%v: %v\n%s", mode, err, out)
		}

		if got, want := string(out), "0 0\n"; got != want {
			t.Errorf("%v: blocks not one thread's alone, growing and then swapping: got %q, want %q", mode, got, want)
		}
	}
}

// TestAllocFootprint holds what a program's first block of a class
// costs it in memory to the batch the block is cut with: a program that
// allocates one block of each class holds little more than one that
// allocates none, since a span is cut a batch at a time and the rest of
// its pages stay the system's. Cut whole for its first block, each
// class's span was 64 KB resident, more than a megabyte for the twenty.
// The probe has Linux give it no huge pages, which a kernel set to give
// them to every mapping makes resident two megabytes at a time, at the
// first block of any size.
func TestAllocFootprint(t *testing.T) {
	if os.Getpagesize() >= footprintSpan {
		t.Skip("a page of this system is as large as a span: the first block of a class makes its span resident whole")
	}

	probe := `#include "internal.h"
#include <stdio.h>
#if defined(__linux__)
#include <sys/prctl.h>
#endif
int main(int argc, char **argv) {
    (void)argv;
#if defined(__linux__)
    prctl(PR_SET_THP_DISABLE, 1, 0, 0, 0);
#endif
    static const size_t sizes[] = {16, 32, 48, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, 448, 512, 640, 768, 896, 1024};
    int classes = argc > 1 ? (int)(sizeof sizes / sizeof sizes[0]) : 0;
    long sum = 0;
    for (int i = 0; i < classes; i++) {
        char *p = sn_alloc(sizes[i]);
        p[0] = (char)i;
        sum += p[0];
    }
    printf("%ld\n", sum);
    return 0;
}
`
	bin := buildProbeAs(t, filepath.Join(t.TempDir(), "footprint"), probe, "-O2")
	measurer := measure.New(t)
	peak := func(args ...string) int64 {
		least := int64(math.MaxInt64)
		for run := 0; run < footprintRuns; run++ {
			var printed bytes.Buffer
			res, err := measurer.Run(&printed, &printed, bin, args...)
			if err != nil {
				t.Fatalf("%v\n%s", err, printed.Bytes())
			}

			least = min(least, res.Peak)
		}

		return least
	}

	none, each := peak(), peak("each")
	if each-none > footprintLimit {
		t.Errorf("a block of each class adds %d KB to the peak of %d KB, want under %d KB: a span is resident whole at its first block", (each-none)>>10, none>>10, footprintLimit>>10)
	}
}

// TestAllocScales holds what allocating costs a processor when four
// threads allocate at once to what it costs one alone, against the same
// ratio for listing: the allocator's own work done on lists of the
// thread's own, the same rounds taking and giving blocks of the same
// sizes, one call each, with counts of the thread's own written as an
// allocation's are. Each thread keeps what it allocates and frees to
// itself, so four threads allocating spend four times one thread's
// processor time and little more, as four threads listing do; a word
// every allocation writes, shared by the threads, has each processor
// wait for the line of memory it is on, and four threads allocating
// then spend many times what four listing do. What the machine adds
// when four threads run, two threads sharing one core or a clock
// lowered for all four, it adds to the same work listed, so the
// comparison holds on a machine of shared cores. Processor time is
// measured, not the clock's, so that a machine busy with other tests
// does not look like a shared word, and of three runs the middle
// ratio is kept, each run's four times compared among themselves, so
// that one time a machine's clock misreports, too small or too large,
// decides nothing: a virtualized runner has reported a thread's time
// at a thousandth of its worth.
func TestAllocScales(t *testing.T) {
	if runtime.NumCPU() < 4 {
		t.Skip("fewer than four processors")
	}

	probe := `#include "snello.h"
#include "probe.h"
#include <stdatomic.h>
#include <stdio.h>
#include <stdlib.h>
enum { rounds = 4000000, kept = 64, classes = 8, step = 16, spare = 16 };
static void *allocating(void *arg) {
    (void)arg;
    void *keep[kept] = {0};
    for (int i = 0; i < rounds; i++) {
        int k = i & (kept - 1);
        sn_free(keep[k]);
        keep[k] = sn_alloc(step + (size_t)(i & (classes - 1)) * step);
    }
    for (int k = 0; k < kept; k++) sn_free(keep[k]);
    return NULL;
}
typedef struct {
    void *head[classes];
    int64_t count[classes];
    _Atomic int64_t blocks, bytes;
} lists;
static _Thread_local lists mine;
static __attribute__((noinline)) void give(void *p, size_t n) {
    if (p == NULL) {
        return;
    }
    int c = (int)((n - 1) / step);
    *(void **)p = mine.head[c];
    mine.head[c] = p;
    if (++mine.count[c] > rounds) {
        abort();
    }
}
static __attribute__((noinline)) void *take(size_t n) {
    int c = (int)((n - 1) / step);
    void *p = mine.head[c];
    mine.head[c] = *(void **)p;
    mine.count[c]--;
    atomic_store_explicit(&mine.blocks, atomic_load_explicit(&mine.blocks, memory_order_relaxed) + 1, memory_order_relaxed);
    atomic_store_explicit(&mine.bytes, atomic_load_explicit(&mine.bytes, memory_order_relaxed) + (int64_t)n, memory_order_relaxed);
    return p;
}
static void *listing(void *arg) {
    (void)arg;
    size_t largest = (size_t)classes * step;
    unsigned char *own = malloc((size_t)classes * spare * largest);
    for (int c = 0; c < classes; c++) {
        for (int j = 0; j < spare; j++) give(own + ((size_t)c * spare + (size_t)j) * largest, (size_t)(c + 1) * step);
    }
    void *keep[kept] = {0};
    for (int i = 0; i < rounds; i++) {
        int k = i & (kept - 1);
        size_t n = step + (size_t)(i & (classes - 1)) * step;
        give(keep[k], n);
        keep[k] = take(n);
    }
    free(own);
    return NULL;
}
static double spent(void *(*work)(void *), int threads) {
    probe_thread th[8];
    int64_t a = probe_cpu_work();
    for (int k = 0; k < threads; k++) th[k] = probe_thread_start(work, NULL);
    for (int k = 0; k < threads; k++) probe_thread_join(th[k]);
    return (double)(probe_cpu_work() - a);
}
int main(void) {
    spent(allocating, 1);
    spent(listing, 1);
    double alloc1 = spent(allocating, 1), alloc4 = spent(allocating, 4);
    double list1 = spent(listing, 1), list4 = spent(listing, 4);
    printf("%.0f %.0f %.0f %.0f\n", alloc1, alloc4, list1, list4);
}
`
	bin := buildProbeAs(t, filepath.Join(t.TempDir(), "scales"), probe, "-O2")
	var ratios []float64 // each run's growth of allocating's time against listing's
	for range 3 {
		out, err := testproc.Command(bin).Output()
		if err != nil {
			t.Fatal(err)
		}

		var times [4]float64 // allocating on one thread and four, listing on one and four
		if _, err := fmt.Sscanf(string(out), "%f %f %f %f", &times[0], &times[1], &times[2], &times[3]); err != nil {
			t.Fatalf("%q: %v", out, err)
		}

		for _, v := range times {
			if !(v > 0) || math.IsInf(v, 0) {
				t.Fatalf("%q: a processor time that is not a positive number", out)
			}
		}

		allocating, listing := times[1]/(4*times[0]), times[3]/(4*times[2])
		t.Logf("four threads against one: allocating %.2f times, listing %.2f times", allocating, listing)
		ratios = append(ratios, allocating/listing)
	}

	slices.Sort(ratios)
	if middle := ratios[len(ratios)/2]; middle > allocScalesLimit {
		t.Errorf("a processor's time to allocate, four threads against one, grows %.2f times what listing's grows in the middle run, want under %.1f", middle, allocScalesLimit)
	}
}
