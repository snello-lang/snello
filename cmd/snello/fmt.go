// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/snello-lang/snello/compiler/diff"
	"github.com/snello-lang/snello/compiler/format"
	"github.com/snello-lang/snello/compiler/importer"
)

// The lines of context a diff shows around each change, and what it
// heads the formatted side with; and the mode a formatted file is
// written with, were it gone, since one that is there keeps its own.
const (
	diffContext       = 3
	diffAfterMark     = " (formatted)"
	formattedFileMode = 0o644
)

// A formatter is one run of fmt: what it does with a file that would
// change, and the module of each directory it has read, by the
// directory.
type formatter struct {
	list, diff bool
	stdout     io.Writer
	stderr     io.Writer
	modules    map[string]*importer.Module
	differs    bool // a file would change, which -l and -d report in the exit code
}

// declareFmt declares the flags of fmt, which formats each file named,
// every .snello file under each directory named, and every one of the
// packages a pattern, DIR/..., names, in place, or with -l lists those
// that would change and with -d prints how.
func declareFmt(flags *flag.FlagSet, stdout, stderr io.Writer) func(args []string) int {
	list := flags.Bool(listFlag, false, "list the files whose layout differs from the formatter's, and change none")
	diff := flags.Bool(diffFlag, false, "print the changes the formatter would make, as a diff, and change none")
	return func(args []string) int {
		f := &formatter{list: *list, diff: *diff, stdout: stdout, stderr: stderr, modules: map[string]*importer.Module{}}
		code := exitSuccess
		for _, arg := range args {
			if !f.formatPath(arg) {
				code = exitFailure
			}
		}

		if f.differs && (f.list || f.diff) {
			code = exitFailure
		}

		return code
	}
}

// formatPath formats the file at path, every .snello file under the
// directory at path, those left out whose name, or a directory's above
// them, begins with a dot, or those of the packages path names when it
// is a pattern, and reports whether each was read and formatted.
func (f *formatter) formatPath(path string) bool {
	if isPackagesPattern(path) {
		return f.formatPackages(path)
	}

	info, err := os.Stat(path)
	if err != nil {
		fmt.Fprintf(f.stderr, "%s %s: %v\n", program, fmtCommand, err)
		return false
	}

	if !info.IsDir() {
		return f.formatFile(path)
	}

	_, ok := f.formatBelow(path, func(name string, entry fs.DirEntry) bool {
		return name != path && strings.HasPrefix(entry.Name(), dirPrefix)
	})
	return ok
}

// formatPackages formats the packages pattern names, DIR/...: every
// .snello file of DIR and of the directories below it but those
// leftOutBelow leaves out, except the files a package passes over by
// their names. It formats the files of every platform, not the host's
// alone, since a file's layout does not depend on where it builds. It
// reports whether each was read and formatted, and fails when there is
// none.
func (f *formatter) formatPackages(pattern string) bool {
	root := patternRoot(pattern)
	found, ok := f.formatBelow(root, func(name string, entry fs.DirEntry) bool {
		if entry.IsDir() {
			return leftOutBelow(root, name)
		}

		return importer.Ignored(entry.Name())
	})
	if ok && !found {
		fmt.Fprintf(f.stderr, "%s %s: %s names no package\n", program, fmtCommand, pattern)
		return false
	}

	return ok
}

// formatBelow formats every .snello file under the directory at root,
// but each file leftOut reports, and each directory it reports with
// everything below it. It returns whether there was a file to format,
// and whether everything was read and formatted: a file or a directory
// that cannot be read is reported, and the walk goes on to the rest.
func (f *formatter) formatBelow(root string, leftOut func(path string, entry fs.DirEntry) bool) (found, ok bool) {
	ok = true
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			fmt.Fprintf(f.stderr, "%s %s: %v\n", program, fmtCommand, err)
			ok = false
		case entry.IsDir() && leftOut(path, entry):
			return filepath.SkipDir
		case !entry.IsDir() && strings.HasSuffix(path, importer.SourceExt) && !leftOut(path, entry):
			found = true
			ok = f.formatFile(path) && ok
		}

		return nil
	})
	if err != nil {
		fmt.Fprintf(f.stderr, "%s %s: %v\n", program, fmtCommand, err)
		return found, false
	}

	return found, ok
}

// formatFile formats the file at path when its layout differs from the
// formatter's: it lists it with -l, prints its diff with -d, both with
// both, and otherwise writes it in place, through a file renamed over
// it, so that a write stopped part way leaves the file as it was.
func (f *formatter) formatFile(path string) bool {
	src, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(f.stderr, "%s %s: %v\n", program, fmtCommand, err)
		return false
	}

	out, err := format.Source(path, src, f.options(filepath.Dir(path)))
	if err != nil {
		fmt.Fprintln(f.stderr, err)
		return false
	}

	if bytes.Equal(src, out) {
		return true
	}

	f.differs = true
	if f.list {
		fmt.Fprintln(f.stdout, path)
	}

	if f.diff {
		writeDiff(f.stdout, path, src, out)
	}

	if f.list || f.diff {
		return true
	}

	if err := importer.ReplaceFile(path, string(out), formattedFileMode); err != nil {
		fmt.Fprintf(f.stderr, "%s %s: %v\n", program, fmtCommand, err)
		return false
	}

	return true
}

// options returns what the formatter needs to group the imports of a
// file in dir: the standard library's paths, and the names the require
// lines of the module above dir give, read once for each directory.
func (f *formatter) options(dir string) format.Options {
	m, seen := f.modules[dir]
	if !seen {
		m, _ = importer.FindModule(dir) // a module file that does not read leaves the imports in two groups
		f.modules[dir] = m
	}

	return format.ForModule(m)
}

// writeDiff writes how after differs from before, the file at path, as
// a unified diff with diffContext lines around each change.
func writeDiff(writer io.Writer, path string, before, after []byte) {
	edits := diff.Lines(splitLines(before), splitLines(after))
	fmt.Fprintf(writer, "--- %s\n+++ %s%s\n", path, path, diffAfterMark)
	for start := 0; start < len(edits); {
		if edits[start].Kind == diff.Keep {
			start++
			continue
		}

		first := max(start-diffContext, 0)
		end := start
		for end < len(edits) {
			next := end
			for next < len(edits) && edits[next].Kind == diff.Keep {
				next++
			}

			if next == len(edits) || next-end > 2*diffContext {
				end = min(end+diffContext, len(edits))
				break
			}

			for next < len(edits) && edits[next].Kind != diff.Keep {
				next++
			}

			end = next
		}

		writeHunk(writer, edits, first, end)
		start = end
	}
}

// writeHunk writes edits[first:end] as one hunk, headed by where it
// begins in each file and how many lines it covers.
func writeHunk(writer io.Writer, edits []diff.Edit, first, end int) {
	beforeLine, afterLine := 1, 1
	for _, e := range edits[:first] {
		if e.Kind != diff.Insert {
			beforeLine++
		}

		if e.Kind != diff.Delete {
			afterLine++
		}
	}

	beforeCount, afterCount := 0, 0
	for _, e := range edits[first:end] {
		if e.Kind != diff.Insert {
			beforeCount++
		}

		if e.Kind != diff.Delete {
			afterCount++
		}
	}

	fmt.Fprintf(writer, "@@ -%d,%d +%d,%d @@\n", beforeLine, beforeCount, afterLine, afterCount)
	for _, e := range edits[first:end] {
		fmt.Fprintf(writer, "%c%s\n", e.Kind, e.Line)
	}
}

// splitLines returns the lines of text, without their line breaks.
func splitLines(text []byte) []string {
	return strings.Split(strings.TrimSuffix(string(text), "\n"), "\n")
}
