// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package examples holds the twenty example programs and the test that
// builds and runs them: the acceptance suite of the language, each
// program compared with the output recorded under expected/.
package examples

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/llvm"
	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
	"github.com/snello-lang/snello/internal/testproc"
)

func TestMain(m *testing.M) {
	os.Setenv(llvm.VerifyEnv, llvm.VerifyOn) // every module the tests build checked by LLVM's verifier, in this process and in the commands it runs
	os.Exit(m.Run())
}

// programs returns the paths of the example programs of one file: the
// Snello files in each example's folder, one in most, two in tree. A
// folder with a snello.mod holds a module: one program of several
// packages, packaged and bound, which the backend's tests build as
// snello build DIR takes it, or a library, geometry, which its tests
// run.
func programs(t testing.TB) []string {
	matches, err := filepath.Glob(filepath.Join("*", "*.snello"))
	if err != nil {
		t.Fatal(err)
	}

	var paths []string
	for _, path := range matches {
		if _, err := os.Stat(filepath.Join(filepath.Dir(path), "snello.mod")); err == nil {
			continue
		}

		paths = append(paths, path)
	}

	sort.Strings(paths)
	return paths
}

// compile parses and checks a program with the library packages it
// imports, returning it as a build takes it or the first error.
func compile(path string) (llvm.Program, []lower.Binding, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return llvm.Program{}, nil, err
	}

	f, file, err := parser.ParseFile(path, src)
	if err != nil {
		return llvm.Program{}, nil, err
	}

	info := &types.Info{}
	imp := importer.NewImporter(info)
	if _, err := (&types.Config{Importer: imp}).Check("", file, f, info); err != nil {
		return llvm.Program{}, nil, err
	}

	libs := lower.Libraries(imp.Packages())

	return llvm.Program{Files: []*token.File{file}, Syntax: []*ast.File{f}, Info: info, Libraries: libs}, lower.Bindings(info, libs), nil
}

// pendingExamples are the programs without an expected output yet, and
// what each waits for. A program that gains its output comes off the
// list; one that loses it, by a misnamed fixture, is noticed.
var pendingExamples = map[string]string{}

// beside returns the path of the file of a program with another
// extension, which lies beside it: tree/tree-arena.out for
// tree/tree-arena.snello.
func beside(path, ext string) string {
	return strings.TrimSuffix(path, ".snello") + ext
}

// TestExamples builds every example program that has its expected
// output beside it, name.out, as a release build and as a debug build,
// runs it with the files its fixture folder, name.files, holds, or
// drives it over a socket when a script, name.script, lies beside it,
// and compares what it prints with the output recorded. A program
// without an expected output must be
// on the pending list, with its reason; the time each step takes is
// logged, which is how the compile time of the suite is recorded.
func TestExamples(t *testing.T) {
	var pending []string
	green := 0
	var front, back time.Duration
	for _, path := range programs(t) {
		name := strings.TrimSuffix(filepath.Base(path), ".snello")
		want, err := os.ReadFile(beside(path, ".out"))
		if err != nil {
			if _, known := pendingExamples[name]; !known {
				t.Errorf("%s has no expected output and is not on the pending list", name)
			}

			pending = append(pending, name)
			continue
		}

		if reason, listed := pendingExamples[name]; listed {
			t.Errorf("%s has an expected output but is still listed as pending for %s", name, reason)
		}

		script, err := os.ReadFile(beside(path, ".script"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}

		green++
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			prog, bindings, err := compile(path)
			if err != nil {
				t.Fatalf("%s does not compile: %v", path, err)
			}

			front += time.Since(start)
			for _, debug := range []bool{false, true} {
				start = time.Now()
				dir := t.TempDir()
				bin, out, err := llvm.BuildProgram(dir, name, prog, platform.Host(), debug, bindings...)
				if err != nil {
					t.Fatalf("debug %v: %v\n%s", debug, err, out)
				}

				back += time.Since(start)
				placeFixtures(t, beside(path, ".files"), dir)
				stdout, err := run(bin, dir, script)
				if err != nil {
					t.Fatalf("debug %v: %v", debug, err)
				}

				if string(stdout) != string(want) {
					t.Errorf("debug %v: printed\n%s--- expected ---\n%s", debug, stdout, want)
				}
			}
		})
	}

	t.Logf("%d examples green, %d pending: %s", green, len(pending), strings.Join(pending, ", "))
	t.Logf("compile time: %v loading and checking, %v emitting and building, two builds of each", front.Round(time.Millisecond), back.Round(time.Millisecond))
}

// run runs the binary bin in dir and returns what it printed on
// standard output: on its own for a program that prints, or driven by
// the script for one that serves. An exit that is not 0 is an error
// carrying the code and the standard error.
func run(bin, dir string, script []byte) ([]byte, error) {
	if script != nil {
		return play(bin, dir, script)
	}

	cmd := testproc.Command(bin)
	cmd.Dir = dir
	stdout, err := cmd.Output()
	if exit, ok := err.(*exec.ExitError); ok {
		return nil, fmt.Errorf("exited with %d\n%s%s", exit.ExitCode(), stdout, exit.Stderr)
	}

	return stdout, err
}

// placeFixtures copies the files of the folder fixtures, name.files
// beside a program, when it exists, into dir, where the program runs.
func placeFixtures(t *testing.T, fixtures, dir string) {
	t.Helper()
	entries, err := os.ReadDir(fixtures)
	if err != nil {
		return
	}

	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(fixtures, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(dir, entry.Name()), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// BenchmarkExamples measures the compiler on the examples that run:
// parsing, checking and emitting each, without clang.
func BenchmarkExamples(b *testing.B) {
	var paths []string
	for _, path := range programs(b) {
		if _, err := os.Stat(beside(path, ".out")); err == nil {
			paths = append(paths, path)
		}
	}

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		for _, path := range paths {
			prog, _, err := compile(path)
			if err == nil {
				_, err = llvm.EmitFiles(llvm.Config{}, prog.Files, prog.Syntax, prog.Info, prog.Libraries...)
			}

			if err != nil {
				b.Fatal(err)
			}
		}
	}
}
