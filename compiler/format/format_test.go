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
