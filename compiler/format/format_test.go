// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package format

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// repositoryRoot is the repository's root, from this package's
// directory, and refusedPrograms the directory of the parser's refused
// programs, the repository's only files that do not parse.
const (
	repositoryRoot  = "../.."
	refusedPrograms = "compiler/parser/testdata/errors/"
)

// stdOptions are the options a file of the repository is formatted with:
// the standard library's paths, and no module's requirements.
func stdOptions() Options { return ForModule(nil) }

// snelloFiles returns every .snello file of the repository.
func snelloFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(repositoryRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() && strings.HasPrefix(d.Name(), ".") && path != repositoryRoot {
			return filepath.SkipDir
		}

		if !d.IsDir() && strings.HasSuffix(path, ".snello") {
			files = append(files, path)
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return files
}

// TestRepositoryFormatted holds every .snello file of the repository
// to the formatter's layout, as make check does: formatting it changes
// nothing. A file out of shape is laid out by make fmt; a file that
// does not parse is an error, but the parser's refused programs.
func TestRepositoryFormatted(t *testing.T) {
	options := stdOptions()
	for _, path := range snelloFiles(t) {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}

		out, err := Source(path, src, options)
		switch {
		case errors.Is(err, ErrChangesProgram):
			t.Errorf("%v", err)
		case err != nil:
			if !strings.Contains(filepath.ToSlash(path), refusedPrograms) {
				t.Errorf("%v", err)
			}
		case string(out) != string(src):
			t.Errorf("%s is not in the formatter's layout: make fmt lays it out", path)
		}
	}
}

// TestBreaksKept breaks the lines of every .snello file of the repository
// after the tokens that a line may end with, each of them and then every
// third, and formats it: the program is the same, which Source checks, every
// break is still there, no line is indented too far, and formatting
// again changes nothing.
func TestBreaksKept(t *testing.T) {
	options := stdOptions()
	for _, path := range snelloFiles(t) {
		if strings.Contains(filepath.ToSlash(path), refusedPrograms) {
			continue
		}

		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}

		for _, every := range []int{1, 3} {
			broken := breakLines(src, every)
			out, err := Source(path, broken, options)
			if err != nil {
				t.Errorf("%v", err)
				continue
			}

			if lost := joinedLine(broken, out); lost != "" {
				t.Errorf("%s: a line break the author wrote is gone: %s", path, lost)
			}

			if line := misplacedLine(out); line != "" {
				t.Errorf("%s: a line is indented too far: %s", path, line)
			}

			if again, err := Source(path, out, options); err != nil || string(again) != string(out) {
				t.Errorf("%s: formatting the formatted text changes it, %v", path, err)
			}
		}
	}
}

// TestForModule takes the standard library's paths for every file, and
// the names of a module's require lines for a file of the module.
func TestForModule(t *testing.T) {
	alone := ForModule(nil)
	if !alone.IsStd("strings") || !alone.IsStd("encoding/json") || alone.IsStd("geo") || alone.Requires != nil {
		t.Errorf("a file under no module: strings %v, encoding/json %v, geo %v, requires %q", alone.IsStd("strings"), alone.IsStd("encoding/json"), alone.IsStd("geo"), alone.Requires)
	}

	module := &importer.Module{Requires: []importer.Require{{Name: "geo"}, {Name: "shapes", URL: "https://example.com/shapes", Version: "1.0.0"}}}
	if got := ForModule(module).Requires; !slices.Equal(got, []string{"geo", "shapes"}) {
		t.Errorf("a file of a module: requires %q", got)
	}
}

// TestSourceRefusesBroken returns a file that does not parse with its
// errors, and formats nothing.
func TestSourceRefusesBroken(t *testing.T) {
	out, err := Source("p.snello", []byte("package p\n\nfunc F( {\n"), stdOptions())
	if err == nil || out != nil {
		t.Errorf("a file that does not parse: %q, %v", out, err)
	}
}

// BenchmarkSource formats every file of the standard library and the
// examples once an operation: as written, each changed file checked to
// be the same program, and formatted already, which a run over a
// formatted tree meets.
func BenchmarkSource(b *testing.B) {
	options := stdOptions()
	var names []string
	var written, formatted [][]byte
	for _, root := range []string{repositoryRoot + "/std", repositoryRoot + "/examples"} {
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".snello") {
				return nil
			}

			src, _ := os.ReadFile(path)
			out, err := Source(path, src, options)
			if err != nil {
				return nil // a file that does not parse, a refused program's
			}

			names = append(names, path)
			written = append(written, src)
			formatted = append(formatted, out)
			return nil
		})
	}

	for _, c := range []struct {
		name    string
		sources [][]byte
	}{{"written", written}, {"formatted", formatted}} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				for i, src := range c.sources {
					if _, err := Source(names[i], src, options); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}

// breakLines returns source with a line break after one in every tokens of
// its declarations, those left out that end a statement when a line ends
// with them.
func breakLines(source []byte, every int) []byte {
	base := -token.NewFileSet().AddFile("", len(source)).Offset(0)
	tokens := scanTokens(source, nil)
	at := func(i int) int {
		if i == len(tokens) {
			return len(source)
		}

		return int(tokens[i].pos) - base
	}

	apart := slices.Clone(source[:at(0)])
	for i := range tokens {
		apart = append(append(apart, source[at(i):at(i+1)]...), '\n')
	}

	out := slices.Clone(source[:at(0)])
	first, ends := declarations(tokens), statementEnds(apart)
	for i := range tokens {
		out = append(out, source[at(i):at(i+1)]...)
		if i >= first && i%every == 0 && !ends[i] {
			out = append(out, '\n')
		}
	}

	return out
}

// statementEnds reports, for each token of source, whether the end of the
// line after it ends a statement: the scanner puts a semicolon there.
func statementEnds(source []byte) []bool {
	var ends []bool
	var s scanner.Scanner
	s.Init(token.NewFileSet().AddFile("", len(source)), source, nil)
	for {
		_, kind, text := s.Scan()
		switch {
		case kind == token.EOF:
			return ends
		case kind == token.SEMICOLON && text == "\n":
			ends[len(ends)-1] = true
		default:
			ends = append(ends, false)
		}
	}
}

// declarations returns the index of the first token after the package
// clause and the imports, whose lines the formatter writes its own way.
func declarations(tokens []srcToken) int {
	i := 2 // package and its name
	for i < len(tokens) && tokens[i].kind == token.IMPORT {
		last := token.STRING
		if tokens[i+1].kind == token.LPAREN {
			last = token.RPAREN
		}

		for tokens[i].kind != last {
			i++
		}

		i++
	}

	return i
}

// joinedLine returns the line of after that joins two tokens on two lines in
// before, or "" when there is none. The commas and semicolons a list may
// take or leave do not count, nor does the inside of empty brackets.
func joinedLine(before, after []byte) string {
	was, is := counted(before), counted(after)
	for i := 1; i < len(was) && i < len(is); i++ {
		if was[i].line > was[i-1].line && is[i].line == is[i-1].line && !empty(was[i-1].kind, was[i].kind) {
			return strings.Split(string(after), "\n")[is[i].line-1]
		}
	}

	return ""
}

// empty reports whether open and close, two tokens in a row, are brackets
// with nothing between them.
func empty(open, close token.Kind) bool {
	switch open {
	case token.LPAREN:
		return close == token.RPAREN
	case token.LBRACE:
		return close == token.RBRACE
	case token.LBRACK:
		return close == token.RBRACK
	}

	return false
}

// misplacedLine returns the first line of source that is indented too far,
// or "" when there is none: one that begins the declaration of a type or a
// trait and is indented at all, or that begins with a closing bracket and
// is deeper than the line of its opening one.
func misplacedLine(source []byte) string {
	lines := strings.Split(string(source), "\n")
	indentation := func(line int32) int {
		return len(lines[line-1]) - len(strings.TrimLeft(lines[line-1], "\t"))
	}

	var open []int32 // the line of each bracket not yet closed
	last := int32(0)
	for _, t := range scanTokens(source, nil) {
		begins := t.line != last
		last = t.line
		deepest := indentation(t.line)
		switch t.kind {
		case token.LBRACE, token.LPAREN, token.LBRACK:
			open = append(open, t.line)
		case token.RBRACE, token.RPAREN, token.RBRACK:
			deepest = indentation(open[len(open)-1])
			open = open[:len(open)-1]
		case token.STRUCT, token.ENUM, token.TRAIT, token.TYPE:
			if len(open) == 0 {
				deepest = 0
			}
		}

		if begins && indentation(t.line) > deepest {
			return lines[t.line-1]
		}
	}

	return ""
}

// counted returns the tokens of source's declarations without its commas
// and semicolons.
func counted(source []byte) []srcToken {
	tokens := scanTokens(source, nil)
	return slices.DeleteFunc(tokens[declarations(tokens):], func(t srcToken) bool { return t.kind == token.COMMA || t.kind == token.SEMICOLON })
}
