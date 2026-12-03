// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package server

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/lsp/jsonrpc"
	"github.com/snello-lang/snello/lsp/protocol"
)

// The module the formatting is tested in, which requires geo from a
// directory beside it, and a file of it out of shape: its imports in
// one group, its body indented by spaces, and a line, the comment's,
// already as the formatter writes it.
const (
	formattingModule = "module app\n\nsnello 0.1.0\n\nrequire geo ../geo\n"
	unformatted      = "package main\n\nimport (\n\t\"geo\"\n\t\"strings\"\n\t\"report\"\n)\n\n// main reports.\nfunc main() {\n    report.Print(strings.ToUpper(geo.Name()))\n}\n"
	formatted        = "package main\n\nimport (\n\t\"strings\"\n\n\t\"report\"\n\n\t\"geo\"\n)\n\n// main reports.\nfunc main() {\n\treport.Print(strings.ToUpper(geo.Name()))\n}\n"
)

// TestFormatting answers a formatting of an open document with the edits that lay it out as snello fmt does, its
// imports grouped by the module above it, each edit a stretch of whole
// lines and the lines that stay left alone; a formatted document has no
// edits, one that does not parse none either and no error, and one not
// open is the request's error.
func TestFormatting(t *testing.T) {
	dir := t.TempDir()
	app := filepath.Join(dir, "app")
	for _, d := range []string{app, filepath.Join(dir, "geo")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(app, importer.ModFile), []byte(formattingModule), 0o644); err != nil {
		t.Fatal(err)
	}

	c := navigateIn(t, protocol.ClientCapabilities{}, app)
	uri := uriOf(filepath.Join(app, "main.snello"))
	c.notify(protocol.MethodDidOpen, protocol.DidOpenTextDocumentParams{TextDocument: protocol.TextDocumentItem{URI: uri, Version: 1, Text: unformatted}})
	params := protocol.DocumentFormattingParams{TextDocument: protocol.TextDocumentIdentifier{URI: uri}}
	var edits []protocol.TextEdit
	c.decode(c.call(protocol.MethodFormatting, params), &edits)
	if got := string(applyEdits(t, []byte(unformatted), edits, protocol.PositionEncodingUTF16)); got != formatted {
		t.Errorf("the edits give:\n%s\nwant:\n%s", got, formatted)
	}

	for _, e := range edits {
		if e.Range.Start.Character != 0 || e.Range.End.Character != 0 || e.Range.Start.Line == 8 {
			t.Errorf("an edit not of whole lines, or of the line that stays: %+v", e)
		}
	}

	c.change(uri, 2, formatted)
	edits = nil
	c.decode(c.call(protocol.MethodFormatting, params), &edits)
	if edits == nil || len(edits) != 0 {
		t.Errorf("a formatted document: %+v, want no edits", edits)
	}

	c.change(uri, 3, "package main\n\nfunc main( {\n")
	if m := c.call(protocol.MethodFormatting, params); m.Error != nil || string(m.Result) != "null" {
		t.Errorf("a document that does not parse: %s, %v", m.Result, m.Error)
	}

	closed := protocol.DocumentFormattingParams{TextDocument: protocol.TextDocumentIdentifier{URI: uriOf(filepath.Join(app, "other.snello"))}}
	if m := c.call(protocol.MethodFormatting, closed); m.Error == nil || m.Error.Code != jsonrpc.RequestFailed {
		t.Errorf("a document not open: %s, %v", m.Result, m.Error)
	}

	c.shutdown()
}

// TestTextEdits turns one text into another by edits of whole lines: a
// line changed, a line put in and a line taken out, a last line with no
// line break ended at its last character in the units the encoding
// counts, and none for the same text.
func TestTextEdits(t *testing.T) {
	for _, c := range []struct {
		name, before, after string
	}{
		{"a line changed", "a\n  b\nc\n", "a\n\tb\nc\n"},
		{"lines put in and taken out", "a\nb\nc\n", "x\na\nc\ny\n"},
		{"a last line with no break", "a\né😀", "a\nb\n"},
		{"the same text", "a\nb\n", "a\nb\n"},
		{"from nothing", "", "a\n"},
	} {
		for _, enc := range []string{protocol.PositionEncodingUTF16, protocol.PositionEncodingUTF8} {
			edits := textEdits([]byte(c.before), []byte(c.after), enc)
			if got := string(applyEdits(t, []byte(c.before), edits, enc)); got != c.after {
				t.Errorf("%s in %s: the edits %+v give %q, want %q", c.name, enc, edits, got, c.after)
			}
		}
	}

	end := textEdits([]byte("a\né😀"), []byte("a\n"), protocol.PositionEncodingUTF16)
	if len(end) != 1 || end[0].Range.End != (protocol.Position{Line: 1, Character: 3}) {
		t.Errorf("the end of a last line with no break, in UTF-16: %+v", end)
	}

	if same := textEdits([]byte("a\n"), []byte("a\n"), protocol.PositionEncodingUTF16); same == nil || len(same) != 0 {
		t.Errorf("the same text: %+v, want an empty list", same)
	}
}

// TestLinesOf splits a text into lines with their breaks, the last
// without one when the text ends without one.
func TestLinesOf(t *testing.T) {
	for _, c := range []struct {
		text string
		want []string
	}{
		{"", []string{}},
		{"a\n", []string{"a\n"}},
		{"a\nb", []string{"a\n", "b"}},
		{"\n\n", []string{"\n", "\n"}},
	} {
		if got := linesOf([]byte(c.text)); !slices.Equal(got, c.want) {
			t.Errorf("linesOf(%q) = %q, want %q", c.text, got, c.want)
		}
	}
}
