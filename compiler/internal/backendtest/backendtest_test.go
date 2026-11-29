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
	"syscall"
	"testing"
)

// trace is a panic's message with two frames, as a debug build prints it.
const trace = "panic: boom\n\tmain.inner\tmain.snello:4\n\tmain.main\tmain.snello:8\n"

// TestTraced holds a release build's trace to Trace: the frames in
// order, one may be left out or lose its line, and none may be added.
func TestTraced(t *testing.T) {
	for stderr, want := range map[string]bool{
		trace: true,
		"panic: boom\n\tmain.inner\tmain.snello\n\tmain.main\tmain.snello:8\n": true,
		"panic: boom\n\tmain.main\tmain.snello:8\n":                            true,
		"noise\n" + trace: true,
		"panic: boom\n\tmain.main\tmain.snello:8\n\tmain.inner\tmain.snello:4\n": false,
		trace + "\tmain.extra\tmain.snello:9\n":                                  false,
		"panic: other\n":                                                         false,
	} {
		if got := traced(stderr, trace); got != want {
			t.Errorf("traced(%q) = %v, want %v", stderr, got, want)
		}
	}
}

// TestBuilds runs a program in both builds, or in the one its flag
// names.
func TestBuilds(t *testing.T) {
	for p, want := range map[Program][]bool{
		{}:                  {false, true},
		{ReleaseOnly: true}: {false},
		{DebugOnly: true}:   {true},
	} {
		if got := p.Builds(); !slices.Equal(got, want) {
			t.Errorf("%+v: builds %v, want %v", p, got, want)
		}
	}
}

// TestCheck names what is wrong with a run, the exit code before the
// output, the output before the standard error, and the trace last, and
// nothing for a run that is what the program must give.
func TestCheck(t *testing.T) {
	p := Program{Out: "ok\n", Stderr: "warn", Trace: trace, Code: 2}
	for _, c := range []struct {
		out, stderr string
		code        int
		debug       bool
		want        string
	}{
		{"ok\n", "warn\n" + trace, 2, true, ""},
		{"ok\n", "warn\n" + trace, 2, false, ""},
		{"ok\n", "warn\n" + trace, 0, true, "exit code 0, want 2"},
		{"no\n", "warn\n" + trace, 2, true, "output \"no\\n\""},
		{"ok\n", trace, 2, true, "want it to contain \"warn\""},
		{"ok\n", "warn\npanic: boom\n", 2, true, "want its trace to show"},
	} {
		got := p.Check(c.out, c.stderr, c.code, c.debug)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("Check(%q, %q, %d, %v) = %q, want %q", c.out, c.stderr, c.code, c.debug, got, c.want)
		}
	}

	if got := (Program{AnyOut: true}).Check("anything", "", 0, false); got != "" {
		t.Errorf("a program whose output varies: %q", got)
	}
}

// TestSkip skips a program on a machine with fewer cores than it needs,
// and one sent interrupts on Windows.
func TestSkip(t *testing.T) {
	if got := (Program{}).Skip(); got != "" {
		t.Errorf("a plain program skips: %q", got)
	}

	if got := (Program{MinCPUs: runtime.NumCPU() + 1}).Skip(); !strings.Contains(got, "cores") {
		t.Errorf("a program needing more cores than here: %q", got)
	}

	if got := (Program{Interrupts: 1}).Skip(); (got != "") != (runtime.GOOS == "windows") {
		t.Errorf("a program sent an interrupt on %s: %q", runtime.GOOS, got)
	}
}

// TestRun runs a binary for what it writes on each stream and its exit
// code, in the directory given, and one a signal ends for 128 and the
// signal's number, as a shell reports it.
func TestRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no sh to run a script with")
	}

	dir := t.TempDir()
	writes := filepath.Join(dir, "writes")
	if err := os.WriteFile(writes, []byte("#!/bin/sh\necho out\necho err >&2\npwd\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	out, stderr, code, err := Run(writes, dir, 0)
	if here, _ := filepath.EvalSymlinks(dir); err != nil || code != 3 || stderr != "err\n" || (out != "out\n"+dir+"\n" && out != "out\n"+here+"\n") {
		t.Errorf("a script writing both streams: %q, %q, %d, %v", out, stderr, code, err)
	}

	killed := filepath.Join(dir, "killed")
	if err := os.WriteFile(killed, []byte("#!/bin/sh\nkill -TERM $$\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, _, code, err := Run(killed, dir, 0); err != nil || code != signalExitBase+int(syscall.SIGTERM) {
		t.Errorf("a script a signal ended: exit %d, %v, want %d", code, err, signalExitBase+int(syscall.SIGTERM))
	}
}
