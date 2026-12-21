// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/testrun"
	"github.com/snello-lang/snello/compiler/types"
)

// The ending of an argument that names a directory and every package
// below it, and the line test prints of such a package with no test
// file, as go test prints it.
const (
	packagesSuffix = "/..."
	noTestsLine    = "?   \t%s\t[no test files]\n"
)

// A packageDir is a directory a pattern names: its path, whether it has
// a source file, and whether it has a test file; it has one or both.
type packageDir struct {
	path       string
	hasSources bool
	hasTests   bool
}

// reportedErrors holds every error a command has printed, by its place
// and message.
type reportedErrors map[string]bool

// isPackagesPattern reports whether arg names a directory and every
// package below it, DIR/..., as ./... does.
func isPackagesPattern(arg string) bool {
	return strings.HasSuffix(filepath.ToSlash(arg), packagesSuffix)
}

// patternRoot returns the directory of pattern, DIR of DIR/...
func patternRoot(pattern string) string {
	root := filepath.FromSlash(strings.TrimSuffix(filepath.ToSlash(pattern), packagesSuffix))
	if root == "" {
		return string(filepath.Separator)
	}

	return root
}

// packageDirs returns the packages pattern names, DIR/...: DIR and every
// directory below it with a Snello file for target, in the order of
// their paths, but those leftOutBelow leaves out. A directory whose
// source files are all for other platforms holds no package for target,
// whatever its tests.
func packageDirs(pattern string, target platform.Target) ([]packageDir, error) {
	root := patternRoot(pattern)
	var dirs []packageDir
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return err
		}

		if leftOutBelow(root, path) {
			return filepath.SkipDir
		}

		files, err := importer.SourceFiles(path, target)
		var other *importer.PlatformError
		if errors.As(err, &other) {
			return nil
		}

		if err != nil {
			return err
		}

		tests, err := importer.TestFiles(path, target)
		if err != nil {
			return err
		}

		if len(files) > 0 || len(tests) > 0 {
			dirs = append(dirs, packageDir{path: path, hasSources: len(files) > 0, hasTests: len(tests) > 0})
		}

		return nil
	})

	return dirs, err
}

// leftOutBelow reports whether the packages below root leave out the
// directory at path and everything below it: one leftOutDir names, or
// the root of another module, with a module file of its own. The root
// itself is never left out.
func leftOutBelow(root, path string) bool {
	return path != root && (leftOutDir(filepath.Base(path)) || isModuleRoot(path))
}

// leftOutDir reports whether a walk over a module's packages leaves out
// the directory named name and everything below it: a hidden one, one
// a build leaves out, whose name starts with _, or test data.
func leftOutDir(name string) bool {
	return strings.HasPrefix(name, dirPrefix) || strings.HasPrefix(name, ignoredPrefix) || name == testdataDir
}

// isModuleRoot reports whether the directory at path is the root of a
// module, holding a module file.
func isModuleRoot(path string) bool {
	_, err := os.Stat(filepath.Join(path, importer.ModFile))
	return err == nil
}

// runPackages tests every package pattern names, one after another in
// the order of their paths, each as runTests tests one, and says of a
// package with no test file that it has none, as go test does. It
// returns the largest exit code of the runs, so that one package's
// failure fails the command, and fails when the pattern names no
// package.
func runPackages(pattern string, pass []string, asJSON bool, stdout, stderr io.Writer, start testrun.Command) int {
	dirs, err := packageDirs(pattern, platform.Host())
	if err != nil {
		fmt.Fprintln(stderr, err)
		return exitFailure
	}

	if len(dirs) == 0 {
		fmt.Fprintln(stderr, program+" "+testCommand+": "+pattern+" names no package")
		return exitFailure
	}

	code := exitSuccess
	for _, dir := range dirs {
		if !dir.hasTests {
			if !asJSON {
				fmt.Fprintf(stdout, noTestsLine, importLabel(dir.path))
			}

			continue
		}

		code = max(code, runTests(dir.path, pass, asJSON, stdout, stderr, start))
	}

	return code
}

// checkPackages checks every package pattern names for target, one after
// another in the order of their paths, each as check checks a directory,
// so that a directory of test files alone is passed over. An error in a
// package that others import is found again with each of them, and is
// printed once. It fails when a package has an error, and when the
// pattern names no package.
func checkPackages(pattern string, target platform.Target, stderr io.Writer) int {
	dirs, err := packageDirs(pattern, target)
	if err != nil {
		fmt.Fprintf(stderr, "%s %s: %v\n", program, checkCommand, err)
		return exitFailure
	}

	dirs = slices.DeleteFunc(dirs, func(dir packageDir) bool { return !dir.hasSources })
	if len(dirs) == 0 {
		fmt.Fprintf(stderr, "%s %s: %s names no package\n", program, checkCommand, pattern)
		return exitFailure
	}

	warnModule(stderr, dirs[0].path) // the module of every one, since no other module's package is among them
	code := exitSuccess
	reported := reportedErrors{}
	for _, dir := range dirs {
		load := func(o importer.Options) error {
			o.Target = target
			return importer.CheckDir(dir.path, &types.Info{}, o)
		}

		err := load(importer.Options{})
		if err == nil {
			continue
		}

		code = exitFailure
		if unreported := reported.add(err); unreported != nil {
			proveFixes(err, load)
			printErrors(stderr, unreported)
		}
	}

	return code
}

// add returns the errors of err not yet reported, which it holds as
// reported from then on, or nil when every one was.
func (r reportedErrors) add(err error) error {
	list, ok := scanner.Reported(err)
	if !ok {
		if r[err.Error()] {
			return nil
		}

		r[err.Error()] = true
		return err
	}

	var unreported scanner.ErrorList
	for _, e := range list {
		if !r[e.Error()] {
			r[e.Error()] = true
			unreported = append(unreported, e)
		}
	}

	if len(unreported) == 0 {
		return nil
	}

	return unreported
}

// importLabel returns the name a package with no test file is reported
// under: its import path in its module, or its directory when no module
// names it.
func importLabel(dir string) string {
	if m, err := importer.FindModule(dir); err == nil && m != nil {
		if path, ok := m.PathOf(dir); ok {
			return path
		}
	}

	return filepath.ToSlash(dir)
}
