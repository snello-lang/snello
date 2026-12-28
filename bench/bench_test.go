// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package bench holds the programs behind the performance table of
// _docs/design/01-language-design.md, each written in Snello and in
// Go, and the tests that build and time them, each Snello program built
// as snello build builds it, so that the table is of what a developer
// ships. The timing runs only
// when asked, SNELLO_BENCH=1 go test ./bench -v, since it takes
// minutes and its numbers are for the design document, not for a
// pass or fail; without the variable the tests check that every Snello
// program here builds and prints what its Go version prints, and that
// a program's peak memory is what it keeps alive, however much it
// allocates and frees on the way. With SNELLO_BENCH_OUT naming a file,
// the table is written there too, which is how the CI workflow puts it
// in the job's summary. On Linux, with SNELLO_BENCH_MAPS naming a file,
// TestMemoryMaps writes there what of the smallest programs' memory is
// resident as each exits, mapping by mapping, for the summary too.
package bench

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/llvm"
	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/types"
	"github.com/snello-lang/snello/internal/measure"
	"github.com/snello-lang/snello/internal/testproc"
)

// programs are the benchmarks, by the stem of their files.
var programs = []string{"fib", "tree", "words", "churn", "tasks", "memory", "variadic", "json", "iterators", "maphash", "files", "calls", "crypto"}

// runs is how many times a binary is timed, after a first run that is
// discarded, since the first run of a new binary pays for the system's
// check of it, on macOS most of all. The table reports the median of
// the runs with the least and the most.
const runs = 10

// timed are the programs that time themselves and print the timings on
// their last line, which varies from run to run and is not compared.
var timed = map[string]bool{"tasks": true, "memory": true, "variadic": true, "json": true, "iterators": true, "maphash": true, "files": true, "calls": true, "crypto": true}

// TestBenchmarks builds every program here in Snello and in Go, checks
// that they print the same, and when SNELLO_BENCH is set times them
// all, runs times each after a discarded first, with the peak memory of
// each binary and the timings a timed program reports, printing the
// table the design document records: the median, the least and the most
// of each.
func TestBenchmarks(t *testing.T) {
	timing := os.Getenv("SNELLO_BENCH") != ""
	dir := t.TempDir()
	var m *measure.Measurer
	if timing {
		m = measure.New(t)
	}

	var rows []string
	for _, name := range programs {
		bins := map[string]string{
			"snello": buildSnello(t, dir, name),
			"go":     buildGo(t, dir, name),
		}

		outputs := make(map[string]string)
		for tool, bin := range bins {
			outputs[tool] = output(t, bin)
			if timed[name] {
				outputs[tool] = result(outputs[tool])
			}
		}

		for tool, out := range outputs {
			if out != outputs["go"] {
				t.Errorf("%s: %s printed %q, go printed %q", name, tool, out, outputs["go"])
			}
		}

		if !timing {
			continue
		}

		tools := make([]string, 0, len(bins))
		for tool := range bins {
			tools = append(tools, tool)
		}

		sort.Strings(tools)
		for _, tool := range tools {
			s := measureRuns(t, m, bins[tool])
			rows = append(rows, "| "+name+" | "+tool+" | "+ms(s.median)+" | "+ms(s.least)+" | "+ms(s.most)+" | "+megabytes(s.peak)+" | "+s.reported+" |")
		}
	}

	if !timing {
		return
	}

	table := "| program | tool | median | least | most | peak memory | reported |\n|---|---|---|---|---|---|---|\n" + strings.Join(rows, "\n") + "\n"
	heading := runtime.GOOS + "/" + runtime.GOARCH + ", " + strconv.Itoa(runtime.NumCPU()) + " processors, " + strconv.Itoa(runs) + " runs after a discarded first\n\n"
	t.Logf("\n%s%s", heading, table)
	if out := os.Getenv("SNELLO_BENCH_OUT"); out != "" {
		if err := os.WriteFile(out, []byte(heading+table), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestNoCollector builds the memory benchmark three times, with one
// round, with its own two thousand, and with five times as many, and
// checks that the peak memory of the three is the same: the small
// trees, sixteen and then eighty million blocks, cost nothing beyond
// the live tree, since each is freed where its owner dies and its
// memory is the next one's. A collector that lets garbage pile up to
// a multiple of the live heap before a cycle fails this test; Go's,
// at its default setting, peaks at about twice the live heap.
func TestNoCollector(t *testing.T) {
	m := measure.New(t)

	src, err := os.ReadFile("memory.snello")
	if err != nil {
		t.Fatal(err)
	}

	peaks := make(map[int]int64)
	for _, n := range []int{1, 2000, 10000} {
		variant := strings.Replace(string(src), "const rounds = 2000", "const rounds = "+strconv.Itoa(n), 1)
		bin := buildSnelloSource(t, t.TempDir(), "memory", []string{"memory.snello"}, [][]byte{[]byte(variant)})
		peaks[n] = run(t, m, bin).peak
	}

	live := peaks[1]
	for _, n := range []int{2000, 10000} {
		if peaks[n] > live+live/10 {
			t.Errorf("%d rounds peaked at %s, the live tree alone at %s: freed memory is not reused", n, megabytes(peaks[n]), megabytes(live))
		}
	}

	t.Logf("peak %s with one round, %s with 2000, %s with 10000", megabytes(live), megabytes(peaks[2000]), megabytes(peaks[10000]))
}

// A measurement is one run of a binary: how long it took, its peak
// resident memory in bytes, and the timings it printed itself, if it
// is timed.
type measurement struct {
	took     time.Duration
	peak     int64
	reported string
}

// A summary is what the table says of a binary: the median, least
// and most of its runs' times, the median of their peaks, and the
// timings a timed program reported, each number summarized the same
// way, "997 (980–1020)".
type summary struct {
	median, least, most time.Duration
	peak                int64
	reported            string
}

// measureRuns runs a binary once for nothing, then runs times, and
// summarizes the runs.
func measureRuns(t *testing.T, m *measure.Measurer, bin string) summary {
	t.Helper()
	run(t, m, bin)
	ms := make([]measurement, runs)
	for i := range ms {
		ms[i] = run(t, m, bin)
	}

	tooks := make([]int64, runs)
	peaks := make([]int64, runs)
	for i, m := range ms {
		tooks[i] = int64(m.took)
		peaks[i] = m.peak
	}

	median, least, most := stats(tooks)
	s := summary{median: time.Duration(median), least: time.Duration(least), most: time.Duration(most)}
	s.peak, _, _ = stats(peaks)
	if ms[0].reported != "" {
		s.reported = summarize(ms)
	}

	return s
}

// summarize writes the line a timed program printed with each of its
// numbers replaced by the median of the runs and the least and the
// most in parentheses; a word that is not a number in every run, or
// a line whose shape varies, is left as the first run printed it.
func summarize(ms []measurement) string {
	words := strings.Fields(ms[0].reported)
	lines := make([][]string, len(ms))
	for i, m := range ms {
		if lines[i] = strings.Fields(m.reported); len(lines[i]) != len(words) {
			return ms[0].reported
		}
	}

	for i := range words {
		values := make([]int64, 0, len(ms))
		for _, fields := range lines {
			v, err := strconv.ParseInt(fields[i], 10, 64)
			if err != nil {
				break
			}

			values = append(values, v)
		}

		if len(values) != len(ms) {
			continue
		}

		median, least, most := stats(values)
		words[i] = strconv.FormatInt(median, 10) + " (" + strconv.FormatInt(least, 10) + "–" + strconv.FormatInt(most, 10) + ")"
	}

	return strings.Join(words, " ")
}

// TestSummary checks the arithmetic of the table: the median of an
// even count is the mean of its two middle values, and a timed
// program's numbers are summarized word by word while its words that
// are not numbers, and a line whose shape differs, are left alone.
func TestSummary(t *testing.T) {
	if median, least, most := stats([]int64{4, 1, 3, 2}); median != 2 || least != 1 || most != 4 {
		t.Errorf("stats of 4 1 3 2: %d %d %d, want 2 1 4", median, least, most)
	}

	if median, _, _ := stats([]int64{5, 1, 3}); median != 3 {
		t.Errorf("stats of 5 1 3: median %d, want 3", median)
	}

	runs := []measurement{{reported: "spawn 10 ns/op switch 7 ns/op"}, {reported: "spawn 30 ns/op switch 5 ns/op"}, {reported: "spawn 20 ns/op switch 6 ns/op"}}
	if got, want := summarize(runs), "spawn 20 (10–30) ns/op switch 6 (5–7) ns/op"; got != want {
		t.Errorf("summarize: %q, want %q", got, want)
	}

	odd := []measurement{{reported: "a 1"}, {reported: "a 1 b"}}
	if got := summarize(odd); got != "a 1" {
		t.Errorf("summarize of lines of two shapes: %q, want the first line", got)
	}
}

// stats returns the median, the least and the most of the values.
func stats(values []int64) (median, least, most int64) {
	sorted := append([]int64(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	n := len(sorted)
	median = sorted[n/2]
	if n%2 == 0 {
		median = (sorted[n/2-1] + sorted[n/2]) / 2
	}

	return median, sorted[0], sorted[n-1]
}

// ms writes a duration in whole milliseconds.
func ms(d time.Duration) string {
	return d.Round(time.Millisecond).String()
}

// run runs a binary once and measures it.
func run(t *testing.T, m *measure.Measurer, bin string) measurement {
	t.Helper()
	var stdout, stderr bytes.Buffer
	res, err := m.Run(&stdout, &stderr, bin)
	if err != nil {
		t.Fatalf("%s: %v\n%s", bin, err, stderr.Bytes())
	}

	got := measurement{took: res.Took, peak: res.Peak}
	if timed[strings.TrimSuffix(strings.TrimSuffix(filepath.Base(bin), filepath.Ext(bin)), "-go")] {
		lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
		got.reported = lines[len(lines)-1]
	}

	return got
}

// result returns what a timed program printed before its timings.
func result(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return strings.Join(lines[:len(lines)-1], "\n")
}

// megabytes writes a count of bytes in whole megabytes.
func megabytes(n int64) string {
	return strconv.FormatInt(n>>20, 10) + " MB"
}

// buildSnello builds name.snello into dir, with the program's file for
// this machine's processor, name_arm64.snello, where it has one.
func buildSnello(t *testing.T, dir, name string) string {
	t.Helper()
	files := []string{name + ".snello"}
	own := name + "_" + platform.Host().Arch + ".snello"
	if _, err := os.Stat(own); err == nil {
		files = append(files, own)
	}

	srcs := make([][]byte, len(files))
	for i, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}

		srcs[i] = src
	}

	return buildSnelloSource(t, dir, name, files, srcs)
}

// buildSnelloSource builds srcs, the files of the program name, into dir, as
// snello build builds a program: its own module, linked with the
// objects of the standard packages its code calls, read from the cache
// a build keeps them in. The suite times what a developer ships.
func buildSnelloSource(t *testing.T, dir, name string, files []string, srcs [][]byte) string {
	t.Helper()
	info := &types.Info{}
	load := importer.Load{Names: files, Srcs: srcs, Standalone: true, Exports: llvm.StdExports(platform.Host())}
	imp, prog, err := importer.LoadProgramFrom(load, info)
	if err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(dir, "snello")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}

	program := llvm.Program{Files: prog.Files, Syntax: prog.Syntax, Info: info, Libraries: lower.Libraries(imp.Packages())}
	bin, log, err := llvm.BuildProgram(out, name, program, platform.Host(), false)
	if err != nil {
		t.Fatalf("%s: %v\n%s", name, err, log)
	}

	return bin
}

// buildGo builds name.go into dir.
func buildGo(t *testing.T, dir, name string) string {
	t.Helper()
	bin := filepath.Join(dir, platform.Host().Executable(name+"-go"))
	if out, err := exec.Command("go", "build", "-o", bin, name+".go").CombinedOutput(); err != nil {
		t.Fatalf("go build %s: %v\n%s", name, err, out)
	}

	return bin
}

// output runs a binary and returns what it printed.
func output(t *testing.T, bin string) string {
	t.Helper()
	out, err := testproc.Command(bin).Output()
	if err != nil {
		t.Fatalf("%s: %v", bin, err)
	}

	return string(out)
}

func TestMain(m *testing.M) {
	if _, err := exec.LookPath("cc"); err != nil {
		os.Stderr.WriteString("skipping bench tests: no C compiler on the PATH\n")
		os.Exit(0)
	}

	os.Exit(m.Run())
}
