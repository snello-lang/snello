// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package format lays a Snello file out in the one form the language
// has: a printer over the syntax tree that keeps every comment where it
// was written. It changes spaces, line breaks and the order of the
// import paths, and nothing else, and it holds its own output to that:
// a file whose formatted text does not parse back to the same tree and
// comments is left as it was.
package format

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/token"
)

// ErrChangesProgram is the error of a file whose formatted text would
// not be the same program, which is the formatter's mistake: the file
// is left as it is, and the error says what would have changed. And
// standard holds the path of every package of the standard library.
var (
	ErrChangesProgram = errors.New("the formatter would change the program, and leaves the file as it is")
	standard          = func() map[string]bool {
		paths := make(map[string]bool)
		for _, path := range importer.Paths() {
			paths[path] = true
		}

		return paths
	}()
)

// Options says what the formatter needs to know of the program a file
// belongs to: which import paths are standard packages, and which
// names the module file's require lines give, so that the imports can
// be grouped. Neither is read from the disk here: ForModule makes them
// from the module snello fmt or the language server found.
type Options struct {
	IsStd    func(path string) bool // whether path is a package of the standard library
	Requires []string               // the names the module file's require lines give, none outside a module
}

// ForModule returns the options of a file of module, or of a file under
// no module file for nil: the standard library's paths, and the names
// the module's require lines give.
func ForModule(module *importer.Module) Options {
	options := Options{IsStd: func(path string) bool { return standard[path] }}
	if module != nil {
		options.Requires = make([]string, len(module.Requires))
		for i, r := range module.Requires {
			options.Requires[i] = r.Name
		}
	}

	return options
}

// Source returns source, the file named filename, formatted. A file
// that does not parse is returned with its errors and not formatted; a
// formatted text that would not parse back to the same program, the
// same tree and every comment, is the formatter's mistake, returned as
// an error with source left as it was. A formatted text the same as
// source, byte for byte, is the same program and needs no check.
func Source(filename string, source []byte, options Options) ([]byte, error) {
	file := token.NewFileSet().AddFile(filename, len(source))
	tree, err := parser.ParseComments(file, source)
	if err != nil {
		return nil, err
	}

	out, places, err := printFile(tree, file, source, options)
	if err != nil {
		return nil, err
	}

	if bytes.Equal(out, source) {
		return out, nil
	}

	if err := sameProgram(filename, tree, places, out); err != nil {
		return nil, fmt.Errorf("%s: %w: %w", filename, ErrChangesProgram, err)
	}

	return out, nil
}
