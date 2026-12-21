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
	"strings"

	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/testrun"
)

// The ending of an argument that names a directory and every package
// below it, and the line test prints of such a package with no test
// file, as go test prints it.
const (
	packagesSuffix = "/..."
	noTestsLine    = "?   \t%s\t[no test files]\n"
)

// A packageDir is a directory a pattern names: its path, and whether it
// has a test file.
type packageDir struct {
	path     string
	hasTests bool
}

// isPackagesPattern reports whether arg names a directory and every
// package below it, DIR/..., as ./... does.
func isPackagesPattern(arg string) bool {
	return strings.HasSuffix(filepath.ToSlash(arg), packagesSuffix)
}

// packageDirs returns the packages pattern names, DIR/...: DIR and every
// directory below it with a Snello file for target, in the order of
// their paths. A directory leftOutDir names is left out with everything
// below it, and so is the root of another module, a directory below DIR
// with a module file of its own, as go test leaves them out of ./...
// A directory whose source files are all for other platforms holds no
// package for target, whatever its tests.
func packageDirs(pattern string, target platform.Target) ([]packageDir, error) {
	root := filepath.FromSlash(strings.TrimSuffix(filepath.ToSlash(pattern), packagesSuffix))
	if root == "" {
		root = string(filepath.Separator)
	}

	var dirs []packageDir
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return err
		}

		if path != root && (leftOutDir(entry.Name()) || isModuleRoot(path)) {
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
			dirs = append(dirs, packageDir{path: path, hasTests: len(tests) > 0})
		}

		return nil
	})

	return dirs, err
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
