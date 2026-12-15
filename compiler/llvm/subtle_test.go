// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/internal/backendtest"
	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/platform"
)

// subtleProgram keeps or replaces eight words by a secret bit: plain by
// a mask of its own, which the optimizer undoes, and the others through
// crypto/subtle, on words, on bytes and on words of two kinds; joined
// uses every operation on single values, with no loop.
const subtleProgram = `package main
import (
	"crypto/subtle"
	"fmt"
	"os"
)
func plain(bit u64, into mut []u64, from ref []u64) {
	mask := 0 - (bit & 1)
	for i := 0; i < len(into); i++ {
		into[i] = (into[i] & ^mask) | (from[i] & mask)
	}
}
func assign(bit u64, into mut []u64, from ref []u64) {
	_ = subtle.Assign(subtle.FromBit(bit), into, from)
}
func swap(bit u64, a mut []i32, b mut []i32) {
	_ = subtle.Swap(subtle.FromBit(bit), a, b)
}
func sum(secret u64, from ref []u64) u64 {
	var total u64 = 1
	for i := 0; i < len(from); i++ {
		choice := subtle.Equal(secret, from[i]).Or(subtle.Less(secret, u64(i)).Not()).And(subtle.FromBit(secret >> u64(i&63)))
		total = subtle.Select(choice, total*from[i], total+3)
	}
	return total
}
func joined(secret u64, x u64, y u64) u64 {
	less := subtle.Less(i32(secret), i32(x)).Xor(subtle.Equal(secret, y))
	choice := less.And(subtle.FromBit(secret)).Or(subtle.Less(x, secret).Not())
	return subtle.Select(choice, x, y) + u64(subtle.Select(less, u8(y), u8(secret)))
}
func same(a ref []byte, b ref []byte) u64 {
	return subtle.Select<u64>(subtle.EqualBytes(a, b), 5, 9)
}
func told(secret u64, into mut []u64) {
	if subtle.FromBit(secret).Declassify() {
		into.Push(secret)
	}
}
func main() {
	args := ref os.Args
	bit := u64(len(args))
	var a = []u64{1, 2, 3, 4, 5, 6, 7, bit}
	b := []u64{bit, 2, 3, 4, 5, 6, 7, 8}
	plain(bit, mut a, ref b)
	assign(bit, mut a, ref b)
	told(bit, mut a)
	var c = []i32{1, 2, 3, 4, 5, 6, 7, i32(bit)}
	var d = []i32{i32(bit), 2, 3, 4, 5, 6, 7, 8}
	swap(bit, mut c, mut d)
	fmt.Println(a[0], c[0], d[0], sum(bit, ref a), joined(bit, a[1], b[2]), same(args[0].Bytes(), args[len(args)-1].Bytes()))
}
`

// The six platforms a program is built for.
var everyTarget = []platform.Target{
	{OS: platform.Darwin, Arch: platform.ARM64}, {OS: platform.Darwin, Arch: platform.AMD64},
	{OS: platform.Linux, Arch: platform.ARM64}, {OS: platform.Linux, Arch: platform.AMD64},
	{OS: platform.Windows, Arch: platform.ARM64}, {OS: platform.Windows, Arch: platform.AMD64},
}

// A conditional selection of either processor, whose operands are values
// or addresses: what an optimizer makes of a mask it knows.
var selection = regexp.MustCompile(`(?m)^\s+(csel|fcsel|cmov[a-z]+)\s.*$`)

// A conditional branch of either processor: what a program that only
// computes with a secret has none of.
var branch = regexp.MustCompile(`(?m)^\s+(?:b\.?(?:eq|ne|[hl][iost]|cs|cc|mi|pl|vs|vc|g[et]|l[et])|cbn?z|tbn?z|j[a-ln-z][a-z]*)\s.*$`)

// A call of setTiming or through a register, as a function value is
// called, and a multiplication, on either processor.
var (
	timedStep  = regexp.MustCompile(`(?m)^\s+(?:(?:bl|callq?)\s+\S*setTiming|blr\s|callq?\s+\*).*$`)
	multiplied = regexp.MustCompile(`(?m)^\s+(?:mul|madd|imulq?)\s`)
)

// The label the function after one begins with.
var nextFunction = regexp.MustCompile(`(?m)^(_?sn_\w+|_?main):`)

// assembly compiles the module for target as a release build does and
// returns the text of the function the program names name.
func assembly(t *testing.T, module []byte, target platform.Target, name string) string {
	t.Helper()
	filled, err := Targeted(module)
	if err != nil {
		t.Fatal(err)
	}

	// each function is kept out of its caller, so that its code is found by its name
	filled = regexp.MustCompile(`(?m)^(define .*@sn__(?:plain|assign|swap|sum|joined|told|same|timed|wiped)\([^)]*\))`).ReplaceAll(filled, []byte("$1 noinline"))

	dir := t.TempDir()
	ir := filepath.Join(dir, "subtle.ll")
	if err := os.WriteFile(ir, filled, 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command(Compiler(), "--target="+target.Triple(), "-Wno-override-module", "-O2", "-S", "-x", "ir", ir, "-o", "-").CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", target, err, out)
	}

	label := regexp.MustCompile(`(?m)^_?sn__` + name + `:`)
	at := label.FindIndex(out)
	if at == nil {
		t.Fatalf("%s: no function %s in the assembly", target, name)
	}

	body := string(out[at[1]:])
	if end := nextFunction.FindStringIndex(body); end != nil {
		body = body[:end[0]]
	}

	return body
}

// What crypto/subtle does by a secret, the optimizer leaves as masks on
// every target: no selection, which would be of an address as well as
// of a value, and no branch in the function that has no loop, whose own
// branches a loop's would be told from by no pattern. The same loop with
// a mask of its own becomes selections of addresses, and a function that
// declassifies has a branch or a selection, which shows that the checks
// see what they are for.
func TestSubtleKeepsMasks(t *testing.T) {
	for _, target := range everyTarget {
		module := emitFor(t, subtleProgram, target)
		if body := assembly(t, module, target, "plain"); len(selection.FindAllString(body, -1)) == 0 {
			t.Errorf("%s: the plain mask is kept, so the check shows nothing:\n%s", target, body)
		}

		for _, fn := range []string{"assign", "swap", "sum", "joined", "same"} {
			body := assembly(t, module, target, fn)
			if found := selection.FindAllString(body, -1); len(found) > 0 {
				t.Errorf("%s: %s selects:\n%s\nin\n%s", target, fn, strings.Join(found, "\n"), body)
			}
		}

		if body := assembly(t, module, target, "joined"); branch.MatchString(body) {
			t.Errorf("%s: joined branches: %q in\n%s", target, branch.FindAllString(body, -1), body)
		}

		if body := assembly(t, module, target, "told"); !branch.MatchString(body) {
			t.Errorf("%s: no branch is found where a secret is declassified, so the check shows nothing:\n%s", target, body)
		}
	}
}

// timingProgram multiplies by a secret where the processor is asked for
// the same time for every value.
const timingProgram = `package main
import (
	"crypto/subtle"
	"fmt"
	"os"
)
func timed(secret int) int {
	return subtle.WithDataIndependentTiming(func() int { return secret * secret })
}
func main() {
	fmt.Println(timed(len(os.Args)))
}
`

// The function given to WithDataIndependentTiming stays between the two
// calls that set the processor's timing and put it back: a call of its
// own, with no multiplication of its moved beside them.
func TestTimedBodyStaysApart(t *testing.T) {
	for _, target := range everyTarget {
		body := assembly(t, emitFor(t, timingProgram, target), target, "timed")
		steps := timedStep.FindAllString(body, -1)
		if len(steps) != 3 || !strings.Contains(steps[0], "setTiming") || strings.Contains(steps[1], "setTiming") || !strings.Contains(steps[2], "setTiming") {
			t.Errorf("%s: want the body's call between two of setTiming, got %q in\n%s", target, steps, body)
		}

		if multiplied.MatchString(body) {
			t.Errorf("%s: the body's multiplication is beside its call:\n%s", target, body)
		}
	}
}

// The program TestSubtleUnderMemcheck runs, which does with secrets what
// its argument names, and its package secret, whose C side tells
// valgrind's memcheck that a word is one, memory no one has written as
// far as memcheck knows, or is one no longer.
var memcheckFiles = map[string]string{
	"snello.mod": "module memcheck\n\nsnello 0.1.0\n",
	"secret/secret.snello": `package secret

// Hide returns word as a secret.
func Hide(word u64) u64

// Show returns word as one that is known.
func Show(word u64) u64
`,
	"secret/secret.c": `#include "secret.snello.h"
#include <valgrind/memcheck.h>
uint64_t snm_secret_Hide(uint64_t word) { VALGRIND_MAKE_MEM_UNDEFINED(&word, sizeof word); return word; }
uint64_t snm_secret_Show(uint64_t word) { VALGRIND_MAKE_MEM_DEFINED(&word, sizeof word); return word; }
`,
	"main.snello": `package main

import (
	"crypto/subtle"
	"fmt"
	"os"

	"secret"
)

// hidden returns the words as secrets.
func hidden(words ref []u64) []u64 {
	out := []u64{}
	for i := 0; i < len(words); i++ {
		out.Push(secret.Hide(words[i]))
	}

	return out
}

// hiddenBytes returns length bytes as secrets.
func hiddenBytes(length int, last byte) []byte {
	out := []byte{}
	for i := 0; i < length; i++ {
		out.Push(byte(secret.Hide(u64(if i == length-1 { last } else { byte(i) }))))
	}

	return out
}

// tell prints words that are secrets still, shown first.
func tell(words ref []u64) {
	for i := 0; i < len(words); i++ {
		fmt.Println(secret.Show(words[i]))
	}
}

func main() {
	which := if len(os.Args) > 1 { os.Args[1].Clone() } else { "" }
	bit := secret.Hide(u64(len(os.Args) - 1))
	var a = hidden(ref []u64{1, 2, 3, 4, 5, 6, 7, 8})
	var b = hidden(ref []u64{8, 7, 6, 5, 4, 3, 2, 1})
	match {
		which == "plain" => { // a mask of the program's own
			mask := 0 - (bit & 1)
			for i := 0; i < len(a); i++ {
				a[i] = (a[i] & ^mask) | (b[i] & mask)
			}
		},
		which == "branch" => {
			if subtle.EqualBytes(ref hiddenBytes(20, 1), ref hiddenBytes(20, 2)).Declassify() { // a secret not shown
				a[0] = b[0]
			}
		},
		which == "assign" => _ = subtle.Assign(subtle.FromBit(bit), mut a, ref b),
		which == "swap" => _ = subtle.Swap(subtle.FromBit(bit), mut a, mut b),
		which == "select" => {
			for i := 0; i < len(a); i++ {
				first := subtle.Less(a[i], b[i]).Or(subtle.Equal(a[i], 3))
				second := subtle.Less(i32(b[i]), i32(a[i])).Xor(subtle.FromBit(bit)).Not()
				a[i] = subtle.Select(first.And(second), a[i], b[i])
			}
		},
		which == "bytes" => {
			for _, length := range []int{0, 1, 7, 8, 15, 16, 17, 40, 64, 100} {
				for last := 0; last < 2; last++ {
					same := subtle.EqualBytes(ref hiddenBytes(length, 0), ref hiddenBytes(length, byte(last)))
					a[0] = subtle.Select(same, a[0]+1, a[0])
				}
			}
		},
		which == "timing" => {
			a[0] = subtle.WithDataIndependentTiming(func() u64 { return bit*a[0] + b[1] })
		},
		_ => {},
	}

	tell(ref a)
	tell(ref b)
}
`,
}

// What memcheck says of an address and of a branch that depend on a
// secret, the status it is asked to exit with when it says anything, and
// the shell's command it is run by, with two gigabytes of addresses at
// most: the program's allocator reserves the most the system gives it,
// 32 gigabytes there, and memcheck marks each page, half a minute a run.
const (
	memcheckAddress = "Use of uninitialised value"
	memcheckBranch  = "Conditional jump or move depends on uninitialised value"
	memcheckStatus  = "9"
	memcheckCommand = `ulimit -v 2097152 && exec valgrind --quiet --error-exitcode=` + memcheckStatus + ` "$0" "$1"`
)

// A program that works on secrets is followed by valgrind's
// memcheck through its machine code, as a release build: no operation of crypto/subtle
// branches on a secret or makes an address of one. Two runs that do are
// reported, which shows that memcheck sees it: a mask of the program's
// own, which the optimizer makes an address of, and a branch on a Choice
// declassified while it is a secret. A debug build is followed too, and
// keeps a plain mask, since it is not optimized.
func TestSubtleUnderMemcheck(t *testing.T) {
	if _, err := exec.LookPath("valgrind"); err != nil {
		t.Skip("no valgrind, which runs on Linux")
	}

	dir := t.TempDir()
	writeFiles(t, dir, memcheckFiles)
	for _, debug := range []bool{false, true} {
		bin := buildDir(t, dir, debug)

		plain := memcheckAddress
		if debug {
			plain = ""
		}

		for _, run := range []struct {
			work     string
			reported string // what memcheck says of it, or nothing
		}{
			{work: "assign"}, {work: "swap"}, {work: "select"}, {work: "bytes"}, {work: "timing"},
			{work: "plain", reported: plain},
			{work: "branch", reported: memcheckBranch},
		} {
			out, err := exec.Command("sh", "-c", memcheckCommand, bin, run.work).CombinedOutput()
			if run.reported == "" && err != nil {
				t.Errorf("%s, debug %t: %v\n%s", run.work, debug, err, out)
			}

			if run.reported != "" && (err == nil || !strings.Contains(string(out), run.reported)) {
				t.Errorf("%s, debug %t: memcheck does not say %q: %v\n%s", run.work, debug, run.reported, err, out)
			}
		}
	}
}

// The program TestTimingAfterPanic runs, whose package bit reads the
// processor's timing bit: before a task panics in a timed function, in
// it, and once its maker has the panic as a value.
var panicFiles = map[string]string{
	"snello.mod":     "module timed\n\nsnello 0.1.0\n",
	"bit/bit.snello": "package bit\n\n// Read returns the processor's timing bit.\nfunc Read() int\n",
	"bit/bit.c": `#include "bit.snello.h"
int64_t snm_bit_Read(void) {
    uint64_t v;
    __asm__ volatile("mrs %0, s3_3_c4_c2_5" : "=r"(v));
    return (int64_t)((v >> 24) & 1);
}
`,
	"main.snello": `package main

import (
	"crypto/subtle"
	"fmt"

	"bit"
)

func fails(missing int?) int {
	return subtle.WithDataIndependentTiming(func() int {
		fmt.Println("inside", bit.Read())
		return missing.Expect("a panic inside")
	})
}

func main() {
	before := bit.Read()
	handle := spawn fails(None)
	outcome := handle.Join()
	fmt.Println("before", before, "after", bit.Read(), outcome.IsErr())
}
`,
}

// A task that panics in a timed function leaves the processor's timing
// bit to no other task.
func TestTimingAfterPanic(t *testing.T) {
	host := platform.Host()
	if host.Arch != platform.ARM64 || host.OS == platform.Windows {
		t.Skip("no timing bit a program may set")
	}

	dir := t.TempDir()
	writeFiles(t, dir, panicFiles)
	bin := buildDir(t, dir, false) // and not runDir, which asks for a bound of each task's stack: a timed one has none
	out, stderr, code, err := backendtest.Run(bin, dir, 0)
	if err != nil {
		t.Fatal(err)
	}

	switch want := "before 0 after 0 true\n"; {
	case out == "inside 0\n"+want:
		t.Skip("the processor has no timing bit")
	case out != "inside 1\n"+want || code != 0:
		t.Errorf("exit %d, %q, %s", code, out, stderr)
	}
}

// buildDir builds the program in dir for this machine and returns its
// binary.
func buildDir(t *testing.T, dir string, debug bool) string {
	t.Helper()
	prog, info, libs, err := backendtest.LoadDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}

	program := Program{Files: prog.Files, Syntax: prog.Syntax, Info: info, Libraries: libs}
	bin, out, err := BuildProgram(t.TempDir(), "program", program, platform.Host(), debug, lower.Bindings(info, libs)...)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	return bin
}

// writeFiles writes the files of a program, by their paths in it, below
// dir.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
