// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package server

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/snello-lang/snello/compiler/explain"
	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
	"github.com/snello-lang/snello/lsp/protocol"
)

// examplesDir is where the example programs are, from this package's
// directory, stdCheckoutDir the standard library's sources in the
// checkout, refusedDir the programs the checker refuses, and
// refusedCount how many of them there are at the least.
const (
	examplesDir    = "../../examples"
	stdCheckoutDir = "../../std"
	refusedDir     = "../../compiler/types/testdata/errors"
	refusedCount   = 195
)

// TestExamples opens every source file of every package under
// examples/ and checks it as the editor would: a package the compiler
// accepts, its tests included, has no diagnostic, and the pending
// example has the errors snello check reports, message for message.
func TestExamples(t *testing.T) {
	dirs := sourceDirs(t, examplesDir)
	if len(dirs) < 30 {
		t.Fatalf("only %d packages under %s: the sweep no longer finds them", len(dirs), examplesDir)
	}

	for _, dir := range dirs {
		s := New(strings.NewReader(""), io.Discard, io.Discard)
		for _, name := range sourceNames(t, dir) {
			src, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}

			s.open(protocol.TextDocumentItem{URI: uriOf(name), Text: string(src)})
		}

		s.checkAll()
		if got := messagesOf(s.reports); len(got) > 0 {
			t.Errorf("%s: %d diagnostics, want none:\n%s", dir, len(got), strings.Join(got, "\n"))
		}
	}
}

// TestRefusedPrograms opens each program the checker refuses in a
// server, for a client that shows an error's other places and for one
// that does not, and requires the diagnostics snello check gives: the
// same errors, each at the place the command shows it, its range the
// bytes the command underlines there with its characters counted in
// UTF-16, as the protocol asks, and its message the command's, whole in
// one line for a client that shows no other place, its headline first
// for one that does.
func TestRefusedPrograms(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join(refusedDir, "*.snello"))
	if err != nil || len(paths) < refusedCount {
		t.Fatalf("%d programs under %s, want %d at the least: %v", len(paths), refusedDir, refusedCount, err)
	}

	for _, path := range paths {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}

		dir := t.TempDir()
		name := filepath.Join(dir, filepath.Base(path))
		write(t, name, string(src))

		list, _ := scanner.Reported(importer.CheckDir(dir, &types.Info{}, importer.Options{}))
		for _, related := range []bool{false, true} {
			s := New(strings.NewReader(""), io.Discard, io.Discard)
			s.related = related
			s.open(protocol.TextDocumentItem{URI: uriOf(name), Text: string(src)})
			s.checkAll()
			got, want := shownDiagnostics(union(s.reports)[name], related), commandDiagnostics(t, list, src, related)
			if !slices.Equal(got, want) {
				t.Errorf("%s, related places %v: the server gives\n%s\nsnello check gives\n%s", filepath.Base(path), related, strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		}
	}
}

// TestStdCheckout opens every source file of every standard package of
// the checkout, as a maintainer of the library does, and checks each
// package as the library's, with its tests: none has a diagnostic, an
// error typed into a file is reported on that file and line, and a test
// typed into a test file is planned from the editor's text.
func TestStdCheckout(t *testing.T) {
	for _, path := range importer.Paths() {
		dir := filepath.Join(stdCheckoutDir, filepath.FromSlash(path))
		if _, _, ok := importer.StdPackage(dir); !ok {
			t.Fatalf("%s is not seen as a standard package", dir)
		}

		s := New(strings.NewReader(""), io.Discard, io.Discard)
		for _, name := range sourceNames(t, dir) {
			src, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}

			s.open(protocol.TextDocumentItem{URI: uriOf(name), Text: string(src)})
		}

		s.checkAll()
		if got := messagesOf(s.reports); len(got) > 0 {
			t.Errorf("%s: %d diagnostics, want none:\n%s", dir, len(got), strings.Join(got, "\n"))
		}
	}

	name, err := filepath.Abs(filepath.Join(stdCheckoutDir, "rc", "rc.snello"))
	if err != nil {
		t.Fatal(err)
	}

	src, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}

	s := New(strings.NewReader(""), io.Discard, io.Discard)
	s.open(protocol.TextDocumentItem{URI: uriOf(name), Text: string(src) + "\nfunc broken() int { return \"x\" }\n"})
	s.checkAll()
	diags := union(s.reports)[name]
	line := uint32(strings.Count(string(src), "\n") + 1) // zero-based: the line after the blank one appended
	if len(diags) != 1 || diags[0].Range.Start.Line != line || diags[0].Message != "cannot use a value of type string as int in return" {
		t.Errorf("an error typed into %s: %+v, want one at line %d", name, diags, line+1)
	}

	test := filepath.Join(filepath.Dir(name), "rc_test.snello")
	if src, err = os.ReadFile(test); err != nil {
		t.Fatal(err)
	}

	s = New(strings.NewReader(""), io.Discard, io.Discard)
	s.open(protocol.TextDocumentItem{URI: uriOf(test), Text: string(src) + "\nfunc TestBad(n int) {}\n"})
	s.checkAll()
	if got := union(s.reports)[test]; len(got) != 1 || !strings.Contains(got[0].Message, "TestBad") {
		t.Errorf("a test typed into %s with the wrong signature: %+v, want it reported from the editor's text", test, got)
	}
}

// TestTests checks a package's test files as snello test loads them:
// an error in a test file of the package, and one in a test file of its
// external test package, are reported on their files, and the package's
// sources, which compile, have none.
func TestTests(t *testing.T) {
	dir := writeModule(t, map[string]string{
		"lib/lib.snello":        "package lib\n\n// Double doubles n.\nfunc Double(n int) int {\n\treturn n * 2\n}\n",
		"lib/lib_test.snello":   "package lib\n\nimport \"expect\"\n\nfunc TestDouble() {\n\texpect.Equal(ref Double(2), ref missing)\n}\n",
		"user/user.snello":      "package user\n\n// One is one.\nfunc One() int {\n\treturn 1\n}\n",
		"user/user_test.snello": "package user_test\n\nimport (\n\t\"expect\"\n\t\"user\"\n)\n\nfunc TestOne() {\n\texpect.Equal(ref user.One(), ref absent)\n}\n",
	})

	for _, tt := range []struct{ file, want string }{
		{"lib/lib_test.snello", "undefined: missing"},
		{"user/user_test.snello", "undefined: absent"},
	} {
		s := New(strings.NewReader(""), io.Discard, io.Discard)
		path := filepath.Join(dir, filepath.FromSlash(tt.file))
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}

		s.open(protocol.TextDocumentItem{URI: uriOf(path), Text: string(src)})
		s.checkAll()
		diags := union(s.reports)
		if len(diags[path]) != 1 || diags[path][0].Message != tt.want {
			t.Errorf("%s: %+v, want one diagnostic, %q", tt.file, diags, tt.want)
		}

		source := filepath.Join(filepath.Dir(path), strings.TrimSuffix(filepath.Base(path), importer.TestFileSuffix)+importer.SourceExt)
		if len(diags[source]) > 0 {
			t.Errorf("%s: its package's source has diagnostics: %+v", tt.file, diags[source])
		}
	}
}

// TestPlatforms checks an open file of another platform than the host's
// for its own platform: an error of its build alone is reported with
// the platform before its message, and one every build has, in a file
// every build chooses, once and with none; a package with no open file
// of another platform is checked for the host alone.
func TestPlatforms(t *testing.T) {
	other := "windows"
	if runtime.GOOS == other {
		other = "linux"
	}

	dir := writeModule(t, map[string]string{
		"lib/lib.snello":                      "package lib\n\nfunc Shared() int { return \"every build\" }\n",
		"lib/sys_" + other + ".snello":        "package lib\n\nfunc Own() int { return missing }\n",
		"lib/sys_" + runtime.GOOS + ".snello": "package lib\n\nfunc Own() int { return 1 }\n",
	})

	s := New(nil, io.Discard, io.Discard)
	own := filepath.Join(dir, "lib", "sys_"+other+".snello")
	src, err := os.ReadFile(own)
	if err != nil {
		t.Fatal(err)
	}

	s.open(protocol.TextDocumentItem{URI: uriOf(own), Version: 1, Text: string(src)})
	s.checkAll()
	var first platform.Target
	for _, tgt := range platform.Targets() {
		if tgt.OS == other {
			first = tgt
			break
		}
	}

	all := union(s.reports)
	if got := all[own]; len(got) != 1 || got[0].Message != "on "+first.String()+": undefined: missing" {
		t.Errorf("the file of another platform: %+v, want its error with %s before it", got, first)
	}

	if got := all[filepath.Join(dir, "lib", "lib.snello")]; len(got) != 1 || strings.HasPrefix(got[0].Message, "on ") {
		t.Errorf("an error every build has: %+v, want it once, with no platform", got)
	}

	s.close(uriOf(own))
	if targets := s.platformsOf(filepath.Join(dir, "lib")); len(targets) != 0 {
		t.Errorf("with no file of another platform open: %v, want the host alone", targets)
	}
}

// TestReportOf reports an error that names no file on each open
// document given, and an error of the checker's panic in place of the
// panic.
func TestReportOf(t *testing.T) {
	s := New(strings.NewReader(""), io.Discard, io.Discard)
	r := s.reportOf(errors.New("no module file"), nil, []string{"/a.snello", "/b.snello"})
	if len(r) != 2 || r["/a.snello"][0].Message != "no module file" || r["/b.snello"][0].Range != (protocol.Range{}) {
		t.Errorf("an error with no file: %+v", r)
	}

	err := s.guard(func() error { panic("an index out of range") })
	if err == nil || !strings.Contains(err.Error(), "an index out of range") {
		t.Errorf("a panic in the check: %v", err)
	}

	file := filepath.Join(t.TempDir(), "a.snello") // absolute on every system
	src := []byte("xs := f()\nxs.Push(1)\n")
	refused := scanner.ErrorList{{Pos: token.Position{Filename: file, Offset: 10, Line: 2, Column: 1}, Msg: "cannot borrow xs at 1:1", Detail: &scanner.Detail{
		Head: "cannot borrow xs", Label: "lent mut here", Advice: "write it twice", Marks: []scanner.Mark{{Pos: token.Position{Filename: file, Line: 1, Column: 1}, Text: "borrowed here"}},
	}}}
	r = s.reportOf(refused, map[string][]byte{file: src}, nil)
	if d := r[file]; len(d) != 1 || d[0].Message != "cannot borrow xs at 1:1" || len(d[0].Related) != 0 {
		t.Errorf("an error with its detail, to a client that shows no other place: %+v", d)
	}

	s.related = true
	r = s.reportOf(refused, map[string][]byte{file: src}, nil)
	if d := r[file]; len(d) != 1 || d[0].Message != "cannot borrow xs\nwrite it twice" || len(d[0].Related) != 2 || d[0].Related[0].Message != "lent mut here" || d[0].Related[1].Message != "borrowed here" ||
		d[0].Related[1].Location.URI != uriOf(file) || d[0].Related[1].Location.Range.End.Character != 2 {
		t.Errorf("an error with its detail: %+v", d)
	}

	list := scanner.ErrorList{{Msg: "no position"}}
	r = s.reportOf(list, nil, []string{"/a.snello"})
	if len(r["/a.snello"]) != 1 || r["/a.snello"][0].Message != "no position" {
		t.Errorf("an error of the list with no position: %+v", r)
	}
}

// BenchmarkCheck checks every package under examples/ as the server
// checks the packages with an open document after a change, each with
// its tests: its time per operation is a keystroke's with all of them
// open, its ns/package a keystroke's with one, and -benchmem gives
// their allocations.
func BenchmarkCheck(b *testing.B) {
	s := New(strings.NewReader(""), io.Discard, io.Discard)
	dirs := sourceDirs(b, examplesDir)
	for _, dir := range dirs {
		for _, name := range sourceNames(b, dir) {
			src, err := os.ReadFile(name)
			if err != nil {
				b.Fatal(err)
			}

			s.open(protocol.TextDocumentItem{URI: uriOf(name), Text: string(src)})
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		s.checkAll()
	}

	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*len(dirs)), "ns/package")
}

// sourceDirs returns every directory under root that holds a source
// file, sorted.
func sourceDirs(t testing.TB, root string) []string {
	t.Helper()
	var dirs []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, importer.SourceExt) {
			dirs = append(dirs, filepath.Dir(path))
		}

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	slices.Sort(dirs)
	return slices.Compact(dirs)
}

// sourceNames returns the absolute paths of the source and test files
// of dir built for this machine.
func sourceNames(t testing.TB, dir string) []string {
	t.Helper()
	abs, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}

	files, err := importer.SourceFiles(abs, platform.Host())
	if err != nil {
		t.Fatal(err)
	}

	tests, err := importer.TestFiles(abs, platform.Host())
	if err != nil {
		t.Fatal(err)
	}

	return append(files, tests...)
}

// writeModule writes a module of files, by their slashed paths under
// its root, into a new directory, and returns the directory.
func writeModule(t testing.TB, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files[importer.ModFile] = "module testmod\n\nsnello 0.1.0\n"
	for name, src := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	return dir
}

// union returns every report's diagnostics, by path.
func union(reports map[string][]report) map[string][]protocol.Diagnostic {
	all := make(map[string][]protocol.Diagnostic)
	for _, rs := range reports {
		for _, r := range rs {
			for path, diags := range r {
				all[path] = append(all[path], diags...)
			}
		}
	}

	return all
}

// messagesOf returns the messages of every report's diagnostics,
// sorted.
func messagesOf(reports map[string][]report) []string {
	var messages []string
	for _, diags := range union(reports) {
		for _, d := range diags {
			messages = append(messages, d.Message)
		}
	}

	slices.Sort(messages)
	return messages
}

// shownDiagnostics returns each diagnostic as its range and message,
// sorted: the message's headline alone when related says the client
// shows other places, whose message goes on below it.
func shownDiagnostics(diags []protocol.Diagnostic, related bool) []string {
	var shown []string
	for _, d := range diags {
		message := d.Message
		if related {
			message, _, _ = strings.Cut(message, "\n")
		}

		shown = append(shown, rangeText(d.Range)+" "+message)
	}

	slices.Sort(shown)
	return shown
}

// commandDiagnostics returns the errors of list as shownDiagnostics
// returns a server's: each at the place snello check shows it in src,
// the bytes it underlines there counted in UTF-16, with its message
// whole, or its headline when related.
func commandDiagnostics(t *testing.T, list scanner.ErrorList, src []byte, related bool) []string {
	t.Helper()
	var shown []string
	for _, e := range list {
		place, of := explain.Shown(e)
		from, to, ok := explain.Span(src, place, of)
		if !ok {
			t.Fatalf("%v: snello check shows no line of the file", e)
		}

		message := e.Msg
		if related {
			message = explain.Tell(e).Head
		}

		shown = append(shown, rangeText(protocol.Range{Start: utf16At(src, from), End: utf16At(src, to)})+" "+message)
	}

	slices.Sort(shown)
	return shown
}

// utf16At returns the position of the byte offset in src with its
// character counted in UTF-16 code units, the protocol's own count,
// worked out apart from the server's.
func utf16At(src []byte, offset int) protocol.Position {
	start := bytes.LastIndexByte(src[:offset], '\n') + 1
	units := utf16.Encode([]rune(string(src[start:offset])))
	return protocol.Position{Line: uint32(bytes.Count(src[:start], []byte{'\n'})), Character: uint32(len(units))}
}

// rangeText writes a range as line:character-line:character, its lines
// counted from 1 as a person reads them.
func rangeText(r protocol.Range) string {
	return strconv.Itoa(int(r.Start.Line)+1) + ":" + strconv.Itoa(int(r.Start.Character)) + "-" + strconv.Itoa(int(r.End.Line)+1) + ":" + strconv.Itoa(int(r.End.Character))
}

// compilerErrors returns the errors snello check DIR reports.
func compilerErrors(t *testing.T, dir string) scanner.ErrorList {
	t.Helper()
	abs, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}

	err = importer.CheckDir(abs, &types.Info{}, importer.Options{})
	var list scanner.ErrorList
	if err != nil && !errors.As(err, &list) {
		t.Fatalf("%s: %v, want a list of errors", dir, err)
	}

	return list
}
