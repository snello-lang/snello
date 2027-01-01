// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/snello-lang/snello/compiler/native"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/stack"
	"github.com/snello-lang/snello/compiler/version"
)

// smallestStack is the runtime's smallest stack for a task, in bytes,
// which a task whose bound fits it is given.
const smallestStack = 2 << 10

// targetAttributes keeps, of the attributes clang wrote for a
// function, the ones that name its processor, whichever are there and
// in one order, and nothing of a module that has none.
func TestTargetAttributes(t *testing.T) {
	tests := []struct{ module, want string }{
		{
			"define void @f() #0 {\n  ret void\n}\n\nattributes #0 = { nounwind uwtable \"frame-pointer\"=\"non-leaf\" \"target-cpu\"=\"apple-m1\" \"target-features\"=\"+aes,+neon,+v8a\" }\n",
			`"target-cpu"="apple-m1" "target-features"="+aes,+neon,+v8a"`,
		},
		{
			"attributes #0 = { \"tune-cpu\"=\"generic\" \"target-features\"=\"+cx8,+sse2\" \"target-cpu\"=\"x86-64\" }\nattributes #1 = { \"target-cpu\"=\"other\" }\n",
			`"target-cpu"="x86-64" "target-features"="+cx8,+sse2" "tune-cpu"="generic"`,
		},
		{"attributes #0 = { nounwind }\n", ""},
		{"define void @f() {\n  ret void\n}\n", ""},
		{"attributes #0 = { \"target-cpu\"=\"cut", ""},
		{"", ""},
	}
	for _, tt := range tests {
		if got := targetAttributes([]byte(tt.module)); got != tt.want {
			t.Errorf("targetAttributes(%q) = %q, want %q", tt.module, got, tt.want)
		}
	}
}

// target asks clang for the host's processor and keeps the answer in
// the cache directory: asked again, by a process that has not asked
// before, it reads the file and runs no clang; a file that does not
// hold an answer is passed over and written anew; and it gives the
// answer for another system than the host's.
func TestTarget(t *testing.T) {
	if _, err := exec.LookPath(Compiler()); err != nil {
		t.Skip("no clang")
	}

	host := triple("", "")
	dir := t.TempDir()
	t.Setenv("SNELLO_CACHE", dir)
	targets.Clear()
	got, err := target(host)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(got, `"target-cpu"="`) {
		t.Errorf("the host's target names no processor: %q", got)
	}

	kept, _ := filepath.Glob(filepath.Join(dir, version.Current, native.KindTarget, "*"))
	if len(kept) != 1 {
		t.Fatalf("the cache holds %d answers, want 1: %v", len(kept), kept)
	}

	const marked = `"target-cpu"="read from the file"`
	if err := os.WriteFile(kept[0], []byte(marked), 0o644); err != nil {
		t.Fatal(err)
	}

	then := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(kept[0], then, then); err != nil {
		t.Fatal(err)
	}

	targets.Clear() // another process's, as far as this one knows
	if again, err := target(host); err != nil || again != marked {
		t.Errorf("asked again: %q, %v, want the file's %q", again, err, marked)
	}

	if fi, err := os.Stat(kept[0]); err != nil || time.Since(fi.ModTime()) > time.Hour {
		t.Errorf("a build that read the target's answer left its time as it was: %v", err)
	}

	for _, spoiled := range []string{"garbage \"", "", `"target-cpu"="cut`, "\"target-cpu\"=\"a\"\n\"x\""} {
		if err := os.WriteFile(kept[0], []byte(spoiled), 0o644); err != nil {
			t.Fatal(err)
		}

		targets.Clear()
		if again, err := target(host); err != nil || again != got {
			t.Errorf("with %q in the file: %q, %v, want clang's %q", spoiled, again, err, got)
		}

		if b, _ := os.ReadFile(kept[0]); string(b) != got {
			t.Errorf("with %q in the file: the file is left holding %q, want %q", spoiled, b, got)
		}
	}

	t.Setenv("SNELLO_CACHE", "off")
	targets.Clear()
	if off, err := target(host); err != nil || off != got {
		t.Errorf("with the cache off: %q, %v, want %q", off, err, got)
	}

	targets.Clear()
	other, err := target(triple("amd64", "linux"))
	if err != nil {
		t.Skipf("this clang does not compile for linux on amd64: %v", err)
	}

	if want := `"target-cpu"="` + platform.X86Level + `"`; !strings.Contains(other, want) {
		t.Errorf("for linux on amd64: %q, want the processor level every x86-64 build is compiled for, %s", other, want)
	}
}

// validTarget takes an answer as targetAttributes writes one and
// nothing else.
func TestValidTarget(t *testing.T) {
	tests := []struct {
		attrs string
		want  bool
	}{
		{`"target-cpu"="apple-m1" "target-features"="+aes,+neon"`, true},
		{`"target-cpu"="x86-64" "target-features"="+cx8" "tune-cpu"="generic"`, true},
		{`"target-features"="+neon"`, true},
		{``, false},
		{`garbage "`, false},
		{`"target-cpu"="cut`, false},
		{`"target-cpu"="a" nounwind`, false},
		{`"target-features"="+neon" "target-cpu"="a"`, false},
		{"\"target-cpu\"=\"a\"\n", false},
	}
	for _, tt := range tests {
		if got := validTarget(tt.attrs); got != tt.want {
			t.Errorf("validTarget(%q) = %t, want %t", tt.attrs, got, tt.want)
		}
	}
}

// Every function the emitter writes refers to the module's attribute
// group, which is the module's last line and holds a mark; Targeted fills it
// with the target's processor, once, and leaves alone a module whose
// group is filled or that has none.
func TestTargeted(t *testing.T) {
	const src = "package main\nimport \"fmt\"\nvar table = []int{1, 2}\nfunc twice(n int) int { return n * 2 }\nfunc main() {\n\tfmt.Println(twice(len(table)), \"a\".Clone())\n}\n"
	module, err := emit(t, "target", src, Config{})
	if err != nil {
		t.Fatal(err)
	}

	defines := 0
	for line := range bytes.Lines(module) {
		if bytes.HasPrefix(line, []byte("define ")) {
			defines++
			if !bytes.Contains(line, []byte(" #0"+sectionOf("")+" ")) {
				t.Errorf("a function names no attributes, or no code section after them: %s", line)
			}
		}
	}

	if defines < 4 {
		t.Errorf("the module defines %d functions, want main, twice, the variable's and a helper at least", defines)
	}

	if !bytes.HasSuffix(module, []byte("\n"+emptyGroup)) {
		t.Fatalf("the module does not end with its unfilled attributes:\n%s", module[max(0, len(module)-200):])
	}

	plain := []byte("define void @f() {\n  ret void\n}\n")
	if same, err := Targeted(plain); err != nil || !bytes.Equal(same, plain) {
		t.Errorf("a module with no group was changed, or refused: %v", err)
	}

	if _, err := exec.LookPath(Compiler()); err != nil {
		t.Skip("no clang")
	}

	filled, err := Targeted(module)
	if err != nil {
		t.Fatal(err)
	}

	body, group, _ := bytes.Cut(filled, []byte("\nattributes #0 = { "))
	if !bytes.Contains(group, []byte(noJumpTables)) {
		t.Errorf("the group does not keep switches out of jump tables: %s", group)
	}

	if !bytes.Equal(body, module[:len(module)-len("\n"+emptyGroup)]) || !bytes.HasPrefix(group, []byte(`"target-cpu"="`)) || !bytes.HasSuffix(group, []byte(" }\n")) {
		t.Errorf("the filled module is not the module with its group naming a processor:\n%s", filled[max(0, len(filled)-300):])
	}

	for _, target := range []platform.Target{{OS: platform.Windows, Arch: platform.AMD64}, {OS: platform.Linux, Arch: platform.AMD64}} {
		other, err := emit(t, "target", src, Config{OS: target.OS, Arch: target.Arch})
		if err != nil {
			t.Fatal(err)
		}

		filledOther, err := Targeted(other)
		if err != nil {
			t.Fatal(err)
		}

		_, otherGroup, _ := bytes.Cut(filledOther, []byte("\nattributes #0 = { "))
		if got, want := bytes.Contains(otherGroup, []byte(unwindTables)), target.OS == platform.Windows; got != want {
			t.Errorf("%s: unwind tables %v, want them on Windows alone: %s", target, got, otherGroup)
		}
	}

	if again, err := Targeted(filled); err != nil || !bytes.Equal(again, filled) {
		t.Errorf("a filled module was filled again, or refused: %v", err)
	}

	t.Setenv("CLANG", filepath.Join(t.TempDir(), "no-such-clang"))
	if _, err := Targeted(module); err == nil || !strings.Contains(err.Error(), "what processor") {
		t.Errorf("with no clang to ask: %v, want an error that says what was asked", err)
	}
}

// A release build writes a function of the runtime into the program
// in place of a call of it: the minimum of two floats, a few lines of
// the runtime's called from the program alone, is in a debug build's
// binary, which links the runtime as it was compiled, and gone from a
// release build's, where every call of it was written into its caller.
func TestRuntimeInlined(t *testing.T) {
	const src = "package main\nimport (\n\t\"fmt\"\n\t\"os\"\n)\nfunc main() {\n\tfmt.Println(min(f64(len(os.Args)), 27.0))\n}\n"
	for _, debug := range []bool{true, false} {
		module, err := emit(t, "inlined", src, Config{Debug: debug})
		if err != nil {
			t.Fatal(err)
		}

		bin, out, err := Build(t.TempDir(), "inlined", module, platform.Host(), debug)
		if err != nil {
			if _, missing := exec.LookPath(Compiler()); missing != nil {
				t.Skip("no clang")
			}

			t.Fatalf("%v\n%s", err, out)
		}

		data, err := os.ReadFile(bin)
		if err != nil {
			t.Fatal(err)
		}

		if has := bytes.Contains(data, []byte("sn_f64_min")); has != debug {
			t.Errorf("debug=%t: the binary holds the runtime's sn_f64_min: %t, want %t; a release build that holds it was linked with a module whose functions do not name the runtime's processor", debug, has, debug)
		}
	}
}

// TestSenderFitsSmallestStack holds the bound of a task that only sends
// on a channel under the runtime's smallest stack on Linux and macOS.
// Such a task's deepest path wakes the receiver and pushes it onto the
// worker's ring, and a frame there is a frame of every task that sends
// or wakes another: a kilobyte kept on it for a full ring's half gave
// each such task a stack of twice the size. Windows' own calls take
// more, and its bound is not held to this.
func TestSenderFitsSmallestStack(t *testing.T) {
	if goruntime.GOOS == platform.Windows || !stack.Readable(goruntime.GOOS, goruntime.GOARCH) {
		t.Skip("the stacks of this system's tasks are not held to the smallest")
	}

	const src = "package main\nfunc send(done chan ()) {\n\tdone <- ()\n}\nfunc main() {\n\tdone := make(chan (), 1)\n\tspawn send(done.Clone())\n\t<-done\n}\n"
	module, err := emit(t, "sender", src, Config{})
	if err != nil {
		t.Fatal(err)
	}

	bin, out, err := Build(t.TempDir(), "sender", module, platform.Host(), false)
	if err != nil {
		if _, missing := exec.LookPath(Compiler()); missing != nil {
			t.Skip("no clang")
		}

		t.Fatalf("%v\n%s", err, out)
	}

	table, err := stack.Table(bin)
	if err != nil || len(table) == 0 {
		t.Fatalf("the bounds of %s: %v, %v", bin, table, err)
	}

	for task, bound := range table {
		if bound > smallestStack {
			t.Errorf("%s: a task that sends on a channel is bounded at %d bytes, past the smallest stack, %d", task, bound, smallestStack)
		}
	}
}

// addFeature puts a feature first in the target's features, or makes
// them the list where the target names none.
func TestAddFeature(t *testing.T) {
	for _, c := range []struct{ attrs, feature, want string }{
		{`"target-cpu"="x" "target-features"="+a,+b"`, "+crc", `"target-cpu"="x" "target-features"="+crc,+a,+b"`},
		{`"target-cpu"="x"`, "+pclmul,+sse4.1", `"target-cpu"="x" "target-features"="+pclmul,+sse4.1"`},
	} {
		if got := addFeature(c.attrs, c.feature); got != c.want {
			t.Errorf("addFeature(%q, %q) = %q, want %q", c.attrs, c.feature, got, c.want)
		}
	}
}

// withFeatures fills every group that holds a feature's mark with the
// target's attributes and the feature, the attributes every group
// holds after them, and leaves every other line as it was.
func TestWithFeatures(t *testing.T) {
	module := "define void @f() #1 {\n  ret void\n}\n" +
		"attributes #1 = { \"snello-target\"=\"unset\" " + featureMark + "=\"+crc\" }\n" +
		"attributes #2 = { \"snello-target\"=\"unset\" " + featureMark + "=\"+sse4.2,+crc32\" }\n"
	want := "define void @f() #1 {\n  ret void\n}\n" +
		"attributes #1 = { \"target-cpu\"=\"c\" \"target-features\"=\"+crc,+a\" \"no-jump-tables\"=\"true\" }\n" +
		"attributes #2 = { \"target-cpu\"=\"c\" \"target-features\"=\"+sse4.2,+crc32,+a\" \"no-jump-tables\"=\"true\" }\n"
	got := withFeatures([]byte(module), `"target-cpu"="c" "target-features"="+a"`, ` "no-jump-tables"="true"`)
	if string(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
