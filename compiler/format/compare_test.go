// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package format

import (
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/token"
)

// TestSameProgram holds the check that stands between the formatter and
// a file to telling a change of layout from a change of the program:
// the same program laid out otherwise passes, and a literal changed, a
// statement gone, an attribute changed, an import changed, a comment
// lost or a comment moved to another statement is caught, each with
// what changed.
func TestSameProgram(t *testing.T) {
	src := "package p\n\nimport (\"fmt\"; \"os\")\n\n// F is one.\nstruct S {\n\tx int @Key(\"x\")\n}\n\nfunc F() int {\n\ta()\n\t/* then */ return 1\n}\n"
	for _, c := range []struct {
		name, out, wants string
	}{
		{"laid out otherwise", "package p\nimport (\n\t\"os\"\n\t\"fmt\"\n)\n// F is one.\nstruct S { x int @Key(\"x\") }\nfunc F() int { a(); /* then */ return 1 }\n", ""},
		{"a literal", strings.Replace(src, "return 1", "return 2", 1), "became"},
		{"a statement", strings.Replace(src, "\ta()\n", "", 1), "elements became"},
		{"an attribute", strings.Replace(src, "@Key(\"x\")", "@Key(\"y\")", 1), "became"},
		{"an import", strings.Replace(src, "\"os\"", "\"io\"", 1), "the imports changed"},
		{"a comment", strings.Replace(src, "// F is one.\n", "", 1), "comment"},
		{"a comment moved", strings.Replace(src, "\ta()\n\t/* then */ return 1", "\t/* then */ a()\n\treturn 1", 1), "moved"},
		{"text that does not parse", "package p\n\nfunc F( {\n", "does not parse"},
	} {
		file := token.NewFileSet().AddFile("p.snello", len(src))
		tree, err := parser.ParseComments(file, []byte(src))
		if err != nil {
			t.Fatal(err)
		}

		err = sameProgram("p.snello", tree, placeComments(commentsOf(tree), lastImport(tree), scanned([]byte(src))), []byte(c.out))
		switch {
		case c.wants == "" && err != nil:
			t.Errorf("%s: %v, want no difference", c.name, err)
		case c.wants != "" && (err == nil || !strings.Contains(err.Error(), c.wants)):
			t.Errorf("%s: %v, want an error saying %q", c.name, err, c.wants)
		}
	}
}

// TestCommentText trims the spaces at the end of a // comment, and
// leaves a /* */ comment as written.
func TestCommentText(t *testing.T) {
	if got := commentText("// note  \t"); got != "// note" {
		t.Errorf("a // comment: %q", got)
	}

	if got := commentText("/* a \n b */"); got != "/* a \n b */" {
		t.Errorf("a /* */ comment: %q", got)
	}
}

// TestPlaceComments places each comment by the tokens before it: every
// comment among the imports at one place, a parenthesis or a comma not
// counted, and the comments after them in order; the source's own
// tokens, which the printer reads, place them as a scan of it does.
func TestPlaceComments(t *testing.T) {
	src := "package p\n\n// before\nimport (\n\t\"b\" // of b\n\t// above a\n\t\"a\"\n)\n\nfunc F(x, y int) /* inside */ {}\n// last\n"
	file := token.NewFileSet().AddFile("p.snello", len(src))
	tree, err := parser.ParseComments(file, []byte(src))
	if err != nil {
		t.Fatal(err)
	}

	want := []placedComment{{2, "// above a"}, {2, "// before"}, {2, "// of b"}, {7, "/* inside */"}, {9, "// last"}} // package p, then func F x y int, then the braces
	if got := placeComments(commentsOf(tree), lastImport(tree), scanned([]byte(src))); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	p := &printer{buffers: &buffers{tokens: scanTokens([]byte(src), nil)}}
	if got := placeComments(commentsOf(tree), lastImport(tree), p.sourceTokens); !slices.Equal(got, want) {
		t.Errorf("from the printer's tokens: got %v, want %v", got, want)
	}
}
