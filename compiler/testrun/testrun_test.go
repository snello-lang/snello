// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package testrun

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/llvm"
	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/types"
	"github.com/snello-lang/snello/internal/testproc"
	"github.com/snello-lang/snello/std"
)

// writeTree writes a module under a temporary directory and returns
// its root.
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "m")
	for name, src := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	return root
}

const shapesSrc = `package shapes

func Area(w int, h int) int { return w * h }

func Double(xs ref []int) []int {
	out := make([]int, 0, len(xs))
	for _, x := range xs {
		out.Push(x * 2)
	}
	return out
}
`

const shapesTest = `package shapes

import (
	"expect"
	"fmt"
	"testing"
)

struct Case { name string; in []int; want []int }

func TestArea() {
	expect.Equal(ref Area(2, 3), ref 6)
}

func TestDouble() {
	cases := []Case{
		Case{name: "two", in: []int{1, 2}, want: []int{2, 4}},
		Case{name: "wrong", in: []int{1}, want: []int{3}},
	}
	for _, c := range cases {
		testing.Run(ref c.name, func() {
			testing.Log(ref fmt.Sprint("in ", c.in))
			expect.EqualSlice(ref Double(ref c.in), ref c.want)
		})
	}
}

func TestSkipped() {
	testing.Skip("not on this machine")
}

func TestDir() {
	d := testing.TempDir()
	expect.True(d.Join("x").HasSuffix("/x"))
}

func TestPanics() {
	expect.PanicsWith(func() { var o int? = None; o.Expect("nothing") }, "nothing")
}

func TestParts() {
	n := 2
	limit := 3
	testing.Logf("n is %d", n)
	expect.True(n > limit)
}

func TestFailf() {
	expect.Failf("port %d is taken", 8080)
}
`

// The output of the shapes tests with -v: the
// failing subtest fails its test, the skip and the logged line are
// shown, and the verdict is FAIL.
const shapesOut = `=== RUN   TestArea
--- PASS: TestArea (0.00s)
=== RUN   TestDir
--- PASS: TestDir (0.00s)
=== RUN   TestDouble
=== RUN   TestDouble/two
--- PASS: TestDouble/two (0.00s)
    shapes_test.snello:22: in [1 2]
=== RUN   TestDouble/wrong
--- FAIL: TestDouble/wrong (0.00s)
    shapes_test.snello:22: in [1]
    shapes_test.snello:23: expect.EqualSlice(ref Double(ref c.in), ref c.want)
        got:  [2]   ([]int, 1 element)
        want: [3]   (1 element)
        element 0: got 2 where 3 was wanted
--- FAIL: TestDouble (0.00s)
=== RUN   TestFailf
--- FAIL: TestFailf (0.00s)
    shapes_test.snello:49: expect.Failf("port %d is taken", 8080): port 8080 is taken
=== RUN   TestPanics
--- PASS: TestPanics (0.00s)
=== RUN   TestParts
--- FAIL: TestParts (0.00s)
    shapes_test.snello:44: n is 2
    shapes_test.snello:45: expect.True(n > limit) is false
        n is 2, limit is 3
=== RUN   TestSkipped
--- SKIP: TestSkipped (0.00s)
    shapes_test.snello:29: not on this machine
FAIL
`

const moreSrc = `package more

import "io"

func Parse(s ref string) Result<int, io.Error> {
	if s == "1" { return Ok(1) }
	return Err(io.NewError("parse", s.Clone(), "not a number", io.Other))
}

func Report() string { return "line one\nline two\nline three\n" }
`

const moreTest = `package more

import (
	"expect"
	"strings"
	"testing"
	"time"
)

func TestOptions() {
	var o int? = Some(3)
	v := expect.IsSome(o)
	expect.Equal(ref v, ref 3)
	var n int? = None
	expect.IsNone(n)
	one := expect.IsOk(Parse("1"))
	expect.Equal(ref one, ref 1)
	e := expect.IsErr(Parse("x"))
	expect.Contains(ref e.Error(), "not a number")
}

func TestStrings() {
	xs := []int{1, 2, 3}
	expect.Len(ref xs, 3)
	expect.ContainsElem(ref xs, ref 2)
	expect.HasPrefix("snello", "sn")
	expect.HasSuffix("snello", "llo")
	empty := []int{}
	expect.Empty(ref empty)
	expect.EqualText(ref Report(), "line one\nline two\nline three\n")
}

func TestTextDiff() {
	expect.EqualText(ref Report(), "line one\nline 2\nline three\n")
}

func TestGolden() {
	expect.Golden("report", ref Report())
}

func TestOk() {
	v := expect.IsOk(Parse("x"))
	expect.Equal(ref v, ref 1)
}

func TestParallelA() {
	testing.Parallel()
	for i := 0; i < 20000; i++ { // asserting while B fails: the place of a call is the task's own, never A's seen by B
		expect.True(i >= 0)
	}
	time.Sleep(20 * time.Millisecond)
	testing.Log("a done")
}

func TestParallelB() {
	testing.Parallel()
	testing.Log("b done")
	for i := 0; i < 20000; i++ {
		expect.True(i >= 0)
	}
	expect.True(1 > 2)
}

func TestShort() {
	if testing.Short() {
		testing.Skip("short")
	}
}

func BenchmarkRepeat() {
	testing.ReportAllocs()
	for testing.Loop() {
		_ = strings.Repeat("ab", 16)
	}
}

func TestParallelTwice() {
	expect.True(testing.Parallel())
	expect.False(testing.Parallel()) // a second notice changes nothing and says so
}

func TestParallelSub() {
	expect.True(testing.Parallel())
	testing.Run("inner", func() { expect.False(testing.Parallel()) }) // the subtest runs on its parallel parent's state
}

func TestFromTask() {
	got := make(chan bool, 1)
	spawn func(out chan<- bool) { out <- testing.Parallel() }(got.Clone()) // a task that is no test's has no round to tell
	expect.False(<-got ?? true)
}

func TestFromTaskThen() {}

func boom(xs ref []int) int { return xs[3] }

func TestBoom() {
	xs := []int{}
	expect.Equal(ref boom(ref xs), ref 0)
}

func BenchmarkFails() {
	for testing.Loop() {
		expect.True(2 > 3)
	}
}
`

// tasksSrc and tasksTest are a package whose benchmark runs eight tasks
// that each allocate, send, receive and allocate again, five thousand
// times: every task parks between its two allocations and may resume on
// another thread.
const tasksSrc = `package tasks

struct Node {
	tag int
	a   int
	b   int
}

func work(id int, rounds int, in <-chan int, out chan<- int, done chan<- int) {
	bad := 0
	for round := 0; round < rounds; round++ {
		p := &Node{tag: id, a: round, b: id + round}
		out <- round
		v := (<-in) ?? -1
		q := &Node{tag: id + v, a: round, b: 7}
		if p.tag != id || q.b != 7 {
			bad++
		}
	}
	done <- bad
}

func echo(in <-chan int, out chan<- int) {
	for v := range in {
		out <- v
	}
}

func Round(n int, rounds int) int {
	done := make(chan int)
	for i := 0; i < n; i++ {
		a := make(chan int)
		b := make(chan int)
		ar, bw := a.Clone(), b.Clone()
		spawn echo(ar, bw)
		d := done.Clone()
		spawn work(i, rounds, b, a, d)
	}
	total := 0
	for i := 0; i < n; i++ { total += (<-done) ?? -1 }
	return total
}
`

const tasksTest = `package tasks

import (
	"expect"
	"testing"
)

func BenchmarkRound() {
	testing.ReportAllocs()
	for testing.Loop() {
		expect.Equal(ref Round(8, 5000), ref 0)
	}
}
`

// TestAllocsAcrossTasks holds the allocator's counts to the blocks a
// benchmark's tasks are given, every one: 80,000 nodes and the 17
// blocks of the channels; a spawn allocates
// nothing, since its arguments go in the task's record. Each thread counts what it gives out, and a task that has
// moved to another thread must count in that thread's counts; one that
// went on counting in the counts of the thread it left would write
// them while that thread did, and blocks would go uncounted, a few
// hundred in each run where a thread's own variables are a register
// away, as on Linux.
func TestAllocsAcrossTasks(t *testing.T) {
	root := writeTree(t, map[string]string{
		"snello.mod":              "snello 0.1.0\nmodule testmod\n",
		"tasks/tasks.snello":      tasksSrc,
		"tasks/tasks_test.snello": tasksTest,
	})
	var out bytes.Buffer
	code, err := Run(filepath.Join(root, "tasks"), []string{"-run", "Nothing", "-bench", "Round"}, &out, &out, nil, testproc.Command)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}

	if code != 0 || !strings.Contains(out.String(), " 80017 allocs/op") {
		t.Errorf("exited %d, want 80017 allocs/op:\n%s", code, out.String())
	}
}

// TestMore runs the second fixture: the option, result, containment,
// text and golden assertions, parallel tests whose lines are held,
// a benchmark, and the flags, with the forms of the failures pinned.
func TestMore(t *testing.T) {
	root := writeTree(t, map[string]string{
		"snello.mod":            "snello 0.1.0\nmodule testmod\n",
		"more/more.snello":      moreSrc,
		"more/more_test.snello": moreTest,
		"more/testdata/.keep":   "",
	})
	dir := filepath.Join(root, "more")
	run := func(args ...string) (string, int) {
		var out bytes.Buffer
		code, err := Run(dir, args, &out, &out, nil, testproc.Command)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out.String())
		}

		return timeless(out.String()), code
	}

	// The golden file is missing, then written by -update, then read.
	if out, code := run("-run", "Golden"); code != 1 || !strings.Contains(out, "more_test.snello:"+lineOf("expect.Golden(")+": expect.Golden(\"report\", ref Report()): open testdata/report.golden: no such file or directory; snello test -update writes the file") {
		t.Errorf("golden missing: exited %d\n%s", code, out)
	}

	if out, code := run("-update", "-run", "Golden"); code != 0 {
		t.Errorf("golden -update: exited %d\n%s", code, out)
	}

	if golden, err := os.ReadFile(filepath.Join(dir, "testdata", "report.golden")); err != nil || string(golden) != "line one\nline two\nline three\n" {
		t.Errorf("golden file: %q, %v", golden, err)
	}

	out, code := run("-v")
	if code != 1 {
		t.Errorf("-v exited %d", code)
	}

	for _, want := range []string{
		"--- PASS: TestGolden (0.00s)\n",
		"--- PASS: TestOptions (0.00s)\n",
		"--- PASS: TestStrings (0.00s)\n",
		"--- FAIL: TestOk (0.00s)\n    more_test.snello:" + lineOf("v := expect.IsOk(Parse(\"x\"))") + ": expect.IsOk(Parse(\"x\")): is Err, Ok was wanted\n        error: parse x: not a number\n",
		"--- FAIL: TestTextDiff (0.00s)\n    more_test.snello:" + lineOf("line 2\\nline three") + ": expect.EqualText(ref Report(), \"line one\\nline 2\\nline three\\n\")\n        line 2: got \"line two\" where \"line 2\" was wanted\n",
		"--- FAIL: TestParallelB (0.00s)\n    more_test.snello:" + lineOf("b done") + ": b done\n    more_test.snello:" + lineOf("expect.True(1 > 2)") + ": expect.True(1 > 2) is false\n",
		"--- FAIL: TestBoom (0.00s)\n    index out of range [3] with length 0\n        more.boom at more_test.snello:" + lineOf("return xs[3]") + "\n        more.TestBoom at more_test.snello:" + lineOf("expect.Equal(ref boom(ref xs), ref 0)") + "\n        testing.runAndReport at testing.snello:",
		"--- PASS: TestParallelA (0.00s)\n    more_test.snello:" + lineOf("a done") + ": a done\n",
		"--- PASS: TestParallelTwice (0.00s)\n",
		"--- PASS: TestParallelSub/inner",
		"--- PASS: TestFromTask (0.00s)\n",
		"FAIL\nFAIL\tmore\t",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("-v output lacks %q:\n%s", want, out)
		}
	}

	// A task a test spawned calling Parallel tells no round: the test
	// stays sequential, and the next one starts after it has ended.
	if passed, next := strings.Index(out, "--- PASS: TestFromTask"), strings.Index(out, "=== RUN   TestFromTaskThen"); passed < 0 || next < passed {
		t.Errorf("a helper task's Parallel let the next test start early:\n%s", out)
	}

	// The parallel tests start in order, and their results, held until
	// each ends, come after the last sequential test's, TestTextDiff's.
	a, b := strings.Index(out, "=== RUN   TestParallelA"), strings.Index(out, "=== RUN   TestParallelB")
	last, held := strings.Index(out, "--- FAIL: TestTextDiff"), strings.Index(out, "--- PASS: TestParallelA")
	if a < 0 || b < a || last < 0 || held < last {
		t.Errorf("parallel tests out of order:\n%s", out)
	}

	if out, code := run("-short", "-run", "Short"); code != 0 || !strings.Contains(out, "") {
		t.Errorf("-short: exited %d\n%s", code, out)
	}

	if out, _ := run("-v", "-short", "-run", "Short"); !strings.Contains(out, "--- SKIP: TestShort (0.00s)\n    more_test.snello:"+lineOf("testing.Skip(\"short\")")+": short\n") {
		t.Errorf("-short -v:\n%s", out)
	}

	if out, code := run("-run", "Nothing", "-bench", "Repeat"); code != 0 || !strings.Contains(out, "BenchmarkRepeat") || !strings.Contains(out, "ns/op") || !strings.Contains(out, "32 B/op        1 allocs/op") {
		t.Errorf("-bench: exited %d\n%s", code, out)
	}

	if out, code := run("-count", "2", "-run", "Options", "-v"); code != 0 || strings.Count(out, "--- PASS: TestOptions") != 2 {
		t.Errorf("-count 2: exited %d\n%s", code, out)
	}

	if out, code := run("-failfast", "-run", "T"); code != 1 || strings.Count(out, "--- FAIL") != 1 {
		t.Errorf("-failfast: exited %d, want one failure\n%s", code, out)
	}

	if out, code := run("-shuffle", "-run", "Options"); code != 0 || !strings.HasPrefix(out, "-shuffle ") {
		t.Errorf("-shuffle: exited %d\n%s", code, out)
	}

	if out, code := run("-timeout", "30", "-run", "Options"); code != 0 {
		t.Errorf("-timeout: exited %d\n%s", code, out)
	}

	// A count that is not a number ends the run before any test, as a
	// flag parser does; -run . runs every test, as -bench . does; and
	// a benchmark failing an expectation is reported as a test is.
	if out, code := run("-count", "abc", "-run", "Options"); code != 2 || !strings.Contains(out, "invalid value \"abc\" for -count") || strings.Contains(out, "=== RUN") {
		t.Errorf("-count abc: exited %d\n%s", code, out)
	}

	if out, code := run("-run", ".", "-v"); code != 1 || !strings.Contains(out, "--- PASS: TestOptions") || !strings.Contains(out, "--- PASS: TestParallelA") {
		t.Errorf("-run .: exited %d\n%s", code, out)
	}

	if out, code := run("-run", "Nothing", "-bench", "Fails"); code != 1 || !strings.Contains(out, "--- FAIL: BenchmarkFails\n    more_test.snello:"+lineOf("expect.True(2 > 3)")+": expect.True(2 > 3) is false\n") {
		t.Errorf("-bench Fails: exited %d\n%s", code, out)
	}
}

// TestStdDir runs a standard package's tests from the checkout, as
// snello test std/NAME does, and refuses a
// directory that is not a standard package's: the plan reads the
// library from the checkout, so the sources as edited are what run.
// Which directories are standard packages is importer.StdPackage's,
// tested there.
func TestStdDir(t *testing.T) {
	dir := filepath.Join("..", "..", "std", "strings")
	var out bytes.Buffer
	code, err := Run(dir, nil, &out, &out, nil, testproc.Command)
	if err != nil || code != 0 || !strings.Contains(out.String(), "ok  \tstrings\t") {
		t.Errorf("exited %d, %v\n%s", code, err, out.String())
	}

	nested := filepath.Join("..", "..", "std", "unicode", "utf8") // a package two levels down, unicode/utf8, tested as package utf8_test
	if p, err := PlanStdDir(nested); err != nil || p.Path != "unicode/utf8_test" || filepath.Base(p.StdDir) != "std" {
		t.Errorf("%s: planned as %+v, %v", nested, p, err)
	}

	out.Reset()
	if code, err := Run(nested, nil, &out, &out, nil, testproc.Command); err != nil || code != 0 || !strings.Contains(out.String(), "ok  \tunicode/utf8\t") {
		t.Errorf("%s: exited %d, %v\n%s", nested, code, err, out.String())
	}

	if _, err := PlanStdDir(filepath.Join("..", "..", "std", "nosuch")); err == nil || !strings.Contains(err.Error(), "is not a standard package of the library") {
		t.Errorf("a directory that is no standard package: got %v", err)
	}

	// A project's own std/strings is not the library's: the whole
	// library is not beside it.
	foreign := writeTree(t, map[string]string{
		"snello.mod":                 "snello 0.1.0\nmodule testmod\n",
		"std/strings/strings.snello": "package strings\n\nfunc N() int { return 1 }\n",
		"std/strings/s_test.snello":  "package strings_test\n\nimport (\n\t\"expect\"\n\t\"strings\"\n)\n\nfunc TestN() { expect.Equal(ref strings.N(), ref 1) }\n",
	})
	if _, err := PlanStdDir(filepath.Join(foreign, "std", "strings")); err == nil || !strings.Contains(err.Error(), "is not a standard package of the library") {
		t.Errorf("a project's own std/strings: got %v", err)
	}
}

// TestStdDirPlatform plans a standard package's tests from a copy of
// the library, as a checkout holds it, with a test file for the host's
// system and one for another: the plan names the host's test and not
// the other's, and its sources are the package's for the host.
func TestStdDirPlatform(t *testing.T) {
	root := filepath.Join(t.TempDir(), "std")
	if err := os.CopyFS(root, std.Sources); err != nil {
		t.Fatal(err)
	}

	other := platform.Linux
	if platform.Host().OS == platform.Linux {
		other = platform.Darwin
	}

	dir := filepath.Join(root, "strings")
	for system, test := range map[string]string{platform.Host().OS: "TestOnHost", other: "TestElsewhere"} {
		src := "package strings_test\n\nfunc " + test + "() {}\n"
		if err := os.WriteFile(filepath.Join(dir, "zz_"+system+"_test.snello"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	p, err := PlanStdDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Contains(p.Names, "TestOnHost") || slices.Contains(p.Names, "TestElsewhere") {
		t.Errorf("planned the tests %v, want TestOnHost and not TestElsewhere", p.Names)
	}

	if len(p.Files) != 1 || filepath.Base(p.Files[0]) != "strings.snello" {
		t.Errorf("planned the sources %v, want strings.snello", p.Files)
	}
}

// TestRun runs the tests of a library package and of a main package,
// as snello test does, and checks what they
// print and how they exit; then the refusals: a test with the wrong
// signature, a library under no module, and a directory with no test
// file.
// settingsTest is a package's tests of testing.Setenv and
// testing.Chdir: a variable set, set again and put back in the order
// the values are dropped, then unset; a working directory changed and
// changed back; a test that did either kept sequential; and both
// refused in a parallel test and on a task that is no test's own.
const settingsTest = `package settings

import (
	"expect"
	"os"
	"testing"
)

const name = "SNELLO_TESTRUN_SETTING"

func TestChdir() {
	d := testing.TempDir()
	expect.IsOk(os.WriteFile(d.Join("here"), ref "x".Bytes(), 0o644))
	before := expect.IsOk(os.Getwd())
	{
		wd := expect.IsOk(testing.Chdir(d.Path()))
		expect.EqualSlice(ref expect.IsOk(os.ReadFile("here")), ref "x".Bytes())
	}
	expect.Equal(ref expect.IsOk(os.Getwd()), ref before)
	expect.False(testing.Parallel())
}

func TestFromTask() {
	got := make(chan bool, 1)
	spawn func(out chan<- bool) { out <- testing.Setenv(name, "x").IsErr() && testing.Chdir(".").IsErr() }(got.Clone())
	expect.True(<-got ?? false)
	expect.IsNone(os.LookupEnv(name))
}

func TestInParallel() {
	expect.True(testing.Parallel())
	expect.IsErr(testing.Setenv(name, "x"))
	expect.IsErr(testing.Chdir("."))
	expect.IsNone(os.LookupEnv(name))
}

func TestSetenv() {
	expect.IsNone(os.LookupEnv(name))
	{
		env := expect.IsOk(testing.Setenv(name, "one"))
		expect.Equal(ref os.Getenv(name), "one")
		{
			again := expect.IsOk(testing.Setenv(name, "two"))
			expect.Equal(ref os.Getenv(name), "two")
		}
		expect.Equal(ref os.Getenv(name), "one")
	}
	expect.IsNone(os.LookupEnv(name))
	expect.False(testing.Parallel())
}
`

// TestProcessSettings runs settingsTest, whose tests check Setenv and
// Chdir from the inside, and holds every one of them to passing.
func TestProcessSettings(t *testing.T) {
	root := writeTree(t, map[string]string{
		"snello.mod":                    "snello 0.1.0\nmodule testmod\n",
		"settings/settings.snello":      "package settings\n",
		"settings/settings_test.snello": settingsTest,
	})
	var out bytes.Buffer
	code, err := Run(filepath.Join(root, "settings"), []string{"-v"}, &out, &out, nil, testproc.Command)
	if err != nil || code != 0 || strings.Contains(out.String(), "--- FAIL") {
		t.Fatalf("settings exited %d, %v, and printed\n%s", code, err, out.String())
	}
}

// helpersTest is a package's tests of testing.Helper, each line of
// which helpersWant names: a helper's failure and its logged line at
// the test's line, nested helpers at the outermost call, a closure that
// calls Helper unmarked, the place a test's own again after a helper's
// assertion failed inside a subtest, and a helper call whose argument
// left the function with ? holding no place.
const helpersTest = `package helpers

import (
	"expect"
	"testing"
)

func check(got int, want int) {
	testing.Helper()
	testing.Log("checking")
	expect.Equal(ref got, ref want)
}

func twice(n int) {
	testing.Helper()
	check(n, n)
	check(n * 2, n)
}

func TestClosure() {
	f := func() {
		testing.Helper()
		expect.True(1 > 2)
	}
	f()
}

func TestHelped() {
	check(1, 1)
	check(1, 2)
}

func TestNested() {
	twice(3)
}

func TestReleased() {
	testing.Run("in", func() { check(4, 5) })
	expect.True(2 > 3)
}

func parsed(s ref string) Result<int, string> {
	if s.Len() == 0 {
		return Err("empty".Clone())
	}

	return Ok(1)
}

func checkParsed(s ref string) Result<(), string> {
	check(parsed(s)?, 1)
	return Ok(())
}

func TestLeft() {
	_ = checkParsed("")
	expect.True(3 > 4)
}
`

// helpersWant are the lines helpersTest's report holds: each failure
// placed by the rules above, the package clause being line 1.
var helpersWant = []string{
	"helpers_test.snello:23: expect.True(1 > 2) is false", // the closure is no helper: its own line
	"helpers_test.snello:29: checking",                    // a helper's logged line at the passing call
	"helpers_test.snello:30: check(1, 2)\n        got:  1\n        want: 2",
	"helpers_test.snello:34: twice(3)\n        got:  6\n        want: 3", // the outermost helper's call
	"helpers_test.snello:38: check(4, 5)\n        got:  4\n        want: 5",
	"helpers_test.snello:39: expect.True(2 > 3) is false", // the test's own place after the subtest's helper failed
	"helpers_test.snello:57: expect.True(3 > 4) is false", // a helper call whose argument left with ? held nothing
}

// TestHelpers runs helpersTest and holds its report to helpersWant.
func TestHelpers(t *testing.T) {
	root := writeTree(t, map[string]string{
		"snello.mod":                  "snello 0.1.0\nmodule testmod\n",
		"helpers/helpers.snello":      "package helpers\n",
		"helpers/helpers_test.snello": helpersTest,
	})
	var out bytes.Buffer
	code, err := Run(filepath.Join(root, "helpers"), []string{"-v"}, &out, &out, nil, testproc.Command)
	if err != nil || code != 1 {
		t.Fatalf("helpers exited %d, %v, and printed\n%s", code, err, out.String())
	}

	for _, want := range helpersWant {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the report has no %q; it printed\n%s", want, out.String())
		}
	}
}

func TestRun(t *testing.T) {
	root := writeTree(t, map[string]string{
		"snello.mod":                "snello 0.1.0\nmodule testmod\n",
		"shapes/shapes.snello":      shapesSrc,
		"shapes/shapes_test.snello": shapesTest,
		"app/main.snello":           "package main\n\nimport \"fmt\"\n\nfunc greet(name ref string) string { return \"hello \" + name }\n\nfunc main() { fmt.Println(greet(\"world\")) }\n",
		"app/main_test.snello":      "package main\n\nimport \"expect\"\n\nfunc TestGreet() { expect.Equal(ref greet(\"x\"), \"hello x\") }\n",
		"badsig/b.snello":           "package badsig\n",
		"badsig/b_test.snello":      "package badsig\n\nfunc TestWrong(n int) {}\n",
		"notests/n.snello":          "package notests\n",
		"ext/ext.snello":            "package ext\n\nfunc N() int { return 1 }\n\nfunc hidden() int { return 2 }\n",
		"ext/ext_test.snello":       "package ext_test\n\nimport (\n\t\"expect\"\n\t\"ext\"\n)\n\nfunc TestN() { expect.Equal(ref ext.N(), ref 1) }\n",
		"mixed/m.snello":            "package mixed\n",
		"mixed/a_test.snello":       "package mixed\n\nfunc TestA() {}\n",
		"mixed/b_test.snello":       "package mixed_test\n\nfunc TestB() {}\n",
		"mixedext/m.snello":         "package mixedext\n",
		"mixedext/a_test.snello":    "package mixedext_test\n\nfunc TestA() {}\n",
		"mixedext/b_test.snello":    "package mixedext\n\nfunc TestB() {}\n",
		"mixedtypo/m.snello":        "package mixedtypo\n",
		"mixedtypo/a_test.snello":   "package mixedtpo_test\n\nfunc TestA() {}\n",
		"mixedtypo/b_test.snello":   "package mixedtypo\n\nfunc TestB() {}\n",
		"extmain/main.snello":       "package main\n\nfunc main() {}\n",
		"extmain/main_test.snello":  "package main_test\n\nfunc TestM() {}\n",
		"../loose/l.snello":         "package loose\n",
		"../loose/l_test.snello":    "package loose\n\nfunc TestL() {}\n",
	})
	var out bytes.Buffer
	code, err := Run(filepath.Join(root, "shapes"), []string{"-v"}, &out, &out, nil, testproc.Command)
	if err != nil {
		t.Fatalf("shapes: %v", err)
	}

	got := timeless(out.String())
	if code != 1 || !strings.HasPrefix(got, shapesOut) || !strings.HasPrefix(got[len(shapesOut):], "FAIL\tshapes\t") {
		t.Errorf("shapes exited %d and printed\n%s\nwant exit 1 and\n%s", code, got, shapesOut)
	}

	out.Reset()
	code, err = Run(filepath.Join(root, "app"), nil, &out, &out, nil, testproc.Command)
	if err != nil || code != 0 || !strings.HasPrefix(out.String(), "ok  \tapp\t") {
		t.Errorf("app exited %d, %v, printed %q", code, err, out.String())
	}

	out.Reset()
	code, err = Run(filepath.Join(root, "app"), []string{"-v", "-run", "Nothing"}, &out, &out, nil, testproc.Command)
	if err != nil || code != 0 || strings.Contains(out.String(), "=== RUN") {
		t.Errorf("app -run Nothing exited %d, %v, printed %q", code, err, out.String())
	}

	// The program built beside its tests carries nothing of them: no
	// test file, and no symbol of testing or expect.
	names, err := importer.SourceFiles(filepath.Join(root, "app"), platform.Host())
	if err != nil {
		t.Fatal(err)
	}

	info := &types.Info{}
	imp, prog, err := importer.LoadProgram(names, platform.Host(), info)
	if err != nil {
		t.Fatal(err)
	}

	libs := lower.Libraries(imp.Packages())

	src, err := llvm.EmitFiles(llvm.Config{}, prog.Files, prog.Syntax, info, libs...)
	if err != nil {
		t.Fatal(err)
	}

	if bytes.Contains(src, []byte("sn_testing_")) || bytes.Contains(src, []byte("sn_expect_")) || bytes.Contains(src, []byte("TestGreet")) {
		t.Errorf("the program built beside its tests carries a symbol of them")
	}

	// The example the book cuts its tests from.
	out.Reset()
	code, err = Run(filepath.Join("..", "..", "examples", "packaged", "shapes"), nil, &out, &out, nil, testproc.Command)
	if err != nil || code != 0 || !strings.HasPrefix(out.String(), "ok  \tshapes\t") {
		t.Errorf("the packaged example's tests exited %d, %v, printed %q", code, err, out.String())
	}

	// An external test package, ext_test, imports ext as its users do:
	// the form for a package the harness itself depends on, and for
	// testing a package through its exported names alone.
	out.Reset()
	code, err = Run(filepath.Join(root, "ext"), nil, &out, &out, nil, testproc.Command)
	if err != nil || code != 0 || !strings.HasPrefix(out.String(), "ok  \text\t") {
		t.Errorf("the external test package exited %d, %v, printed %q", code, err, out.String())
	}

	for _, c := range []struct{ dir, want string }{
		{"badsig", "TestWrong has the wrong signature: want func()"},
		{"notests", "no _test.snello files"},
		{"mixed", "the test files are of two packages, mixed and mixed_test (b_test.snello): a package's tests are all inside it or all in its mixed_test package"},
		{"mixedext", "the test files are of two packages, mixedext_test and mixedext (b_test.snello): a package's tests are all inside it or all in its mixedext_test package"},
		{"mixedtypo", "the test files are of two packages, mixedtpo_test and mixedtypo (b_test.snello): a package's tests are all inside it or all in its mixedtypo_test package"},
		{"extmain", "the tests of a main package are inside it, package main, since main cannot be imported; main_test cannot be"},
		{"../loose", "no snello.mod above the package; snello test needs the module to name it"},
	} {
		out.Reset()
		_, err := Run(filepath.Join(root, c.dir), nil, &out, &out, nil, testproc.Command)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", c.dir, err, c.want)
		}
	}
}

// lineOf is the number of the first line of the fixture moreTest
// holding needle, for the expected messages, which name its lines.
func lineOf(needle string) string {
	for i, line := range strings.Split(moreTest, "\n") {
		if strings.Contains(line, needle) {
			return strconv.Itoa(i + 1)
		}
	}

	return "?"
}

// timeless replaces every (0.01s) by (0.00s), since a test's time is
// not what is compared.
func timeless(s string) string {
	var b strings.Builder
	for _, line := range strings.SplitAfter(s, "\n") {
		if i := strings.LastIndex(line, " (0."); i >= 0 && strings.HasSuffix(line, "s)\n") {
			line = line[:i] + " (0.00s)\n"
		}

		b.WriteString(line)
	}

	return b.String()
}

func TestMain(m *testing.M) {
	if _, err := exec.LookPath("cc"); err != nil {
		os.Stderr.WriteString("skipping testrun tests: no C compiler on the PATH\n")
		os.Exit(0)
	}

	os.Setenv(llvm.VerifyEnv, llvm.VerifyOn) // every module the tests build checked by LLVM's verifier, in this process and in the commands it runs
	os.Exit(m.Run())
}

// TestRunVersion runs the tests of a package whose module file has no
// snello line, which says so on standard error before anything else,
// and the tests of a standard package from inside a module whose file
// does not read, which they are not part of, wherever they run from.
func TestRunVersion(t *testing.T) {
	bare := writeTree(t, map[string]string{
		"snello.mod":           "// no version\nmodule testmod\n",
		"app/main.snello":      "package main\n\nfunc main() {}\n",
		"app/main_test.snello": "package main\n\nimport \"expect\"\n\nfunc TestA() { expect.True(true) }\n",
	})
	var stdout, stderr bytes.Buffer
	code, err := Run(filepath.Join(bare, "app"), nil, &stdout, &stderr, nil, testproc.Command)
	want := "warning: " + filepath.Join(bare, importer.ModFile) + " has no snello line"
	if err != nil || code != 0 || !strings.HasPrefix(stderr.String(), want) || !strings.HasPrefix(stdout.String(), "ok  \tapp\t") {
		t.Errorf("a module with no line: exit %d, %v, stdout %q, stderr %q", code, err, stdout.String(), stderr.String())
	}

	sort, err := filepath.Abs(filepath.Join("..", "..", "std", "sort"))
	if err != nil {
		t.Fatal(err)
	}

	t.Chdir(writeTree(t, map[string]string{"snello.mod": "exclude x\nmodule testmod\n"}))
	stdout.Reset()
	stderr.Reset()
	code, err = Run(sort, nil, &stdout, &stderr, nil, testproc.Command)
	if err != nil || code != 0 || stderr.Len() != 0 || !strings.HasPrefix(stdout.String(), "ok  \tsort\t") {
		t.Errorf("a standard package from inside another module: exit %d, %v, stdout %q, stderr %q", code, err, stdout.String(), stderr.String())
	}
}

// TestRunModuleRoot runs the tests of the package at a module's root,
// named by the module's name: its external tests, which import it by
// that name, and the tests of a package under it that imports it; and
// refuses a module whose file names it nowhere, saying how to name it.
func TestRunModuleRoot(t *testing.T) {
	named := writeTree(t, map[string]string{
		"snello.mod":        "module geo\nsnello 0.1.0\n",
		"geo.snello":        "package geo\n\nfunc Double(n int) int { return n * 2 }\n",
		"geo_test.snello":   "package geo_test\n\nimport (\n\t\"expect\"\n\t\"geo\"\n)\n\nfunc TestDouble() { expect.Equal(ref geo.Double(2), ref 4) }\n\nfunc TestFromOutside() { expect.Equal(ref geo.Double(3), ref 6) }\n",
		"sub/sub.snello":    "package sub\n\nimport \"geo\"\n\nfunc Quad(n int) int { return geo.Double(geo.Double(n)) }\n",
		"sub/s_test.snello": "package sub\n\nimport \"expect\"\n\nfunc TestQuad() { expect.Equal(ref Quad(1), ref 4) }\n",
	})
	for dir, want := range map[string]string{named: "ok  \tgeo\t", filepath.Join(named, "sub"): "ok  \tsub\t"} {
		var stdout, stderr bytes.Buffer
		code, err := Run(dir, []string{"-v"}, &stdout, &stderr, nil, testproc.Command)
		if err != nil || code != 0 || !strings.Contains(stdout.String(), want) {
			t.Errorf("%s: exit %d, %v, stdout %q, stderr %q", dir, code, err, stdout.String(), stderr.String())
		}

		if dir == named && (!strings.Contains(stdout.String(), "TestDouble") || !strings.Contains(stdout.String(), "TestFromOutside")) {
			t.Errorf("the root's tests ran without one of its two tests: %q", stdout.String())
		}
	}

	unnamed := writeTree(t, map[string]string{
		"snello.mod":      "snello 0.1.0\n",
		"geo.snello":      "package geo\n\nfunc Double(n int) int { return n * 2 }\n",
		"geo_test.snello": "package geo\n\nfunc TestDouble() {}\n",
	})
	if _, err := PlanDirFrom(unnamed, nil); err == nil || !strings.Contains(err.Error(), "snello.mod: no module line: name the module, module NAME") {
		t.Errorf("a module with no name: %v", err)
	}
}

// TestMainLabel names a main package's tests by their directory's own
// name, for a directory given as . too, in the main generated for them.
func TestMainLabel(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "hello")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	if got := mainLabel(dir); got != "hello" {
		t.Errorf("mainLabel(%q) = %q, want hello", dir, got)
	}

	t.Chdir(dir)
	if got := mainLabel("."); got != "hello" {
		t.Errorf("mainLabel(\".\") = %q, want hello", got)
	}

	p := &Plan{Dir: ".", Main: true}
	if src := string(p.Source()); !strings.Contains(src, `testing.Main("hello",`) {
		t.Errorf("the generated main of the tests of . names them otherwise:\n%s", src)
	}
}

// TestPlanDirFrom plans a package's tests from sources read through a
// function, as the language server reads the editor's buffers: a test
// added to the buffer of a test file is in the plan, and the plan of the
// same package read from the disk has only the test the file there has.
func TestPlanDirFrom(t *testing.T) {
	root := writeTree(t, map[string]string{
		"snello.mod":          "snello 0.1.0\nmodule testmod\n",
		"lib/lib.snello":      "package lib\n\n// F is one.\nfunc F() int {\n\treturn 1\n}\n",
		"lib/lib_test.snello": "package lib\n\nfunc TestA() {}\n",
	})
	dir := filepath.Join(root, "lib")
	test := filepath.Join(dir, "lib_test.snello")
	read := func(name string) ([]byte, error) {
		if name == test {
			return []byte("package lib\n\nfunc TestA() {}\n\nfunc TestB() {}\n"), nil
		}

		return os.ReadFile(name)
	}

	for _, tt := range []struct {
		read func(string) ([]byte, error)
		want []string
	}{
		{nil, []string{"TestA"}},
		{read, []string{"TestA", "TestB"}},
	} {
		p, err := PlanDirFrom(dir, tt.read)
		if err != nil {
			t.Fatal(err)
		}

		if !slices.Equal(p.Names, tt.want) || p.Path != "lib" || p.Main {
			t.Errorf("the plan: tests %v, path %q, main %t; want %v of lib", p.Names, p.Path, p.Main, tt.want)
		}
	}
}

// TestBuildTest builds a package's tests into a program at the path
// given, which runs the tests -run picks when it
// is run in the package's directory, as snello test runs it.
func TestBuildTest(t *testing.T) {
	root := writeTree(t, map[string]string{
		"snello.mod":      "snello 0.1.0\nmodule testmod\n",
		"p/p.snello":      onlySrc,
		"p/p_test.snello": onlyTest,
	})

	dir := filepath.Join(root, "p")
	out := filepath.Join(t.TempDir(), "p.test")
	if platform.Host().OS == platform.Windows {
		out += ".exe" // a program Windows runs ends with .exe
	}

	if err := BuildTest(dir, out, false, io.Discard, nil); err != nil {
		t.Fatalf("%v", err)
	}

	cmd := testproc.Command(out, "-v", "-run", Only("TestAreaBig"))
	cmd.Dir = dir
	printed, err := cmd.Output()
	if err != nil || !strings.Contains(string(printed), "--- PASS: TestAreaBig") || strings.Contains(string(printed), "TestArea ") {
		t.Errorf("the program printed %q, %v", printed, err)
	}

	if err := BuildTest(filepath.Join(root, "none"), filepath.Join(t.TempDir(), "x"), false, io.Discard, nil); err == nil {
		t.Error("a directory with no tests built a program")
	}
}
