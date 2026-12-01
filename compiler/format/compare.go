// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package format

import (
	"cmp"
	"errors"
	"fmt"
	"iter"
	"reflect"
	"slices"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// The types the comparison reads apart from the rest: a position, which
// formatting moves, and the comments and attributes a file keeps beside
// its tree.
var (
	posType   = reflect.TypeFor[token.Pos]()
	docsType  = reflect.TypeFor[*ast.Docs]()
	attrsType = reflect.TypeFor[map[ast.Node][]*ast.Attr]()
	specsType = reflect.TypeFor[[]*ast.ImportSpec]()
)

// sameProgram parses out, the formatted text of tree, whose comments
// have places among the source's tokens, and reports how the two differ
// as programs, or nil when they do not: every node and every literal
// alike, positions aside, the imports as a set, the same attributes on
// the same nodes, and every comment, its text and its place. Formatting changes the commas
// and semicolons a list or an arm may take or leave, which the tree
// does not hold, so the trees are what is compared.
func sameProgram(filename string, tree *ast.File, places []placedComment, out []byte) error {
	file := token.NewFileSet().AddFile(filename, len(out))
	again, err := parser.ParseComments(file, out)
	if err != nil {
		return errors.New("the formatted text does not parse: " + err.Error())
	}

	c := comparison{before: tree.Attrs, after: again.Attrs, attributed: len(tree.Attrs)+len(again.Attrs) > 0}
	if err := c.values(reflect.ValueOf(tree).Elem(), reflect.ValueOf(again).Elem()); err != nil {
		return err
	}

	if !slices.Equal(places, placeComments(commentsOf(again), lastImport(again), scanned(out))) {
		return errors.New("a comment would be lost, changed or moved")
	}

	return nil
}

// A comparison walks two trees side by side, with the attributes each
// file keeps beside its tree, looked up only when either has some.
type comparison struct {
	before, after map[ast.Node][]*ast.Attr
	attributed    bool
}

// values compares before and after, two values of one type in the trees, and
// says where they differ by the types around the difference, built only
// once one is found.
func (c comparison) values(before, after reflect.Value) error {
	valueType := before.Type()
	if valueType != after.Type() {
		return fmt.Errorf("%s became %s", valueType, after.Type())
	}

	switch valueType {
	case posType, docsType, attrsType:
		return nil
	case specsType:
		return importSets(before.Interface().([]*ast.ImportSpec), after.Interface().([]*ast.ImportSpec))
	}

	switch before.Kind() {
	case reflect.Pointer, reflect.Interface:
		if before.IsNil() || after.IsNil() {
			if before.IsNil() != after.IsNil() {
				return fmt.Errorf("a %s is on one side only", valueType)
			}

			return nil
		}

		if before.Kind() == reflect.Pointer && c.attributed {
			if err := c.attrsOf(before, after); err != nil {
				return err
			}
		}

		return c.values(before.Elem(), after.Elem())
	case reflect.Struct:
		for i := range before.NumField() {
			if err := c.values(before.Field(i), after.Field(i)); err != nil {
				return fmt.Errorf("%s.%s: %w", valueType, valueType.Field(i).Name, err)
			}
		}
	case reflect.Slice:
		if before.Len() != after.Len() {
			return fmt.Errorf("%d elements became %d", before.Len(), after.Len())
		}

		for i := range before.Len() {
			if err := c.values(before.Index(i), after.Index(i)); err != nil {
				return fmt.Errorf("[%d] %w", i, err)
			}
		}
	default:
		if !before.Equal(after) {
			return fmt.Errorf("%v became %v", before, after)
		}
	}

	return nil
}

// attrsOf compares the attributes written on before and after, a node of each
// tree.
func (c comparison) attrsOf(before, after reflect.Value) error {
	na, ok := before.Interface().(ast.Node)
	if !ok {
		return nil
	}

	nb := after.Interface().(ast.Node)
	xs, ys := c.before[na], c.after[nb]
	if len(xs) != len(ys) {
		return fmt.Errorf("%d attributes became %d", len(xs), len(ys))
	}

	for i := range xs {
		if err := c.values(reflect.ValueOf(xs[i]).Elem(), reflect.ValueOf(ys[i]).Elem()); err != nil {
			return fmt.Errorf("an attribute: %w", err)
		}
	}

	return nil
}

// importSets compares two lists of imports as sets of their aliases and
// paths: the formatter groups and sorts them.
func importSets(before, after []*ast.ImportSpec) error {
	key := func(specs []*ast.ImportSpec) []string {
		keys := make([]string, len(specs))
		for i, s := range specs {
			if s.Name != nil {
				keys[i] = s.Name.Name + " "
			}

			keys[i] += s.Path.Value
		}

		slices.Sort(keys)
		return keys
	}

	if !slices.Equal(key(before), key(after)) {
		return errors.New("the imports changed")
	}

	return nil
}

// A placedComment is a comment's text as the formatter writes it, and
// its place: how many tokens come before it, those formatting may add
// or take away and those of the imports left out of the count.
type placedComment struct {
	tokens int
	text   string
}

// placeComments returns each of comments, in the order of the text,
// with its place among the text's tokens, sorted, so that a comment that
// stays between the same two tokens has the same place in the formatted
// text. A comma, a semicolon and a parenthesis are not counted, since
// formatting may write or leave one the tree does not hold, nor the
// imports, from the first import to lastImport, the last import's path,
// whose comments move with them as they are grouped and sorted: every
// comment among the imports has one place.
func placeComments(comments []*ast.Comment, lastImport token.Pos, tokens iter.Seq2[token.Pos, token.Kind]) []placedComment {
	placed := make([]placedComment, 0, len(comments))
	counted, importing := 0, false
	placeBefore := func(pos token.Pos, atEnd bool) {
		for len(placed) < len(comments) && (atEnd || comments[len(placed)].Slash < pos) {
			placed = append(placed, placedComment{counted, commentText(comments[len(placed)].Text)})
		}
	}

	for pos, kind := range tokens {
		placeBefore(pos, false)
		switch {
		case kind == token.IMPORT && lastImport.IsValid():
			importing = true
		case importing && pos <= lastImport, uncounted(kind):
		default:
			importing = false
			counted++
		}
	}

	placeBefore(token.NoPos, true)
	slices.SortFunc(placed, func(a, b placedComment) int {
		return cmp.Or(cmp.Compare(a.tokens, b.tokens), strings.Compare(a.text, b.text))
	})

	return placed
}

// scanned yields the position and the kind of each token of source, on
// a file of its own at the base a parse gives a file of its own, so that
// the positions are those of the tree parsed from it.
func scanned(source []byte) iter.Seq2[token.Pos, token.Kind] {
	return func(yield func(token.Pos, token.Kind) bool) {
		file := token.NewFileSet().AddFile("", len(source))
		var s scanner.Scanner
		s.Init(file, source, nil)
		for {
			pos, kind, _ := s.Scan()
			if kind == token.EOF || !yield(pos, kind) {
				return
			}
		}
	}
}

// commentsOf returns the comments of file, in the order of its text.
func commentsOf(file *ast.File) []*ast.Comment {
	if file.Docs == nil {
		return nil
	}

	var comments []*ast.Comment
	for _, g := range file.Docs.Groups {
		comments = append(comments, g.List...)
	}

	return comments
}

// lastImport returns the position of file's last import's path, or no
// position for a file with none.
func lastImport(file *ast.File) token.Pos {
	if len(file.Imports) == 0 {
		return token.NoPos
	}

	return file.Imports[len(file.Imports)-1].Path.Pos()
}

// uncounted reports whether a token of kind is left out of a comment's
// place: a comma, a semicolon or a parenthesis, which formatting may
// write or leave where the tree holds nothing.
func uncounted(kind token.Kind) bool {
	switch kind {
	case token.COMMA, token.SEMICOLON, token.LPAREN, token.RPAREN:
		return true
	}

	return false
}

// commentText returns a comment's text as the formatter writes it: a //
// comment without the spaces at its end.
func commentText(text string) string {
	if strings.HasPrefix(text, "//") {
		return strings.TrimRight(text, " \t")
	}

	return text
}
