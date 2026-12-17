// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package server

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/snello-lang/snello/lsp/jsonrpc"
	"github.com/snello-lang/snello/lsp/protocol"
)

// cursor marks the place of a completion in a test's text.
const cursor = "@@"

// TestAutoImport chooses a name of a package the file does not import, the
// package itself or a member after its dot, and holds the document to what
// an editor makes of it: the name written and the import added, in a file
// with no import, with one, and with a block, of the standard library, of
// the module and of a module it requires.
func TestAutoImport(t *testing.T) {
	n := autoImportModule(t)
	tests := []struct {
		name, in, choose, from, want string
	}{
		{"a package, no import yet", "package main\n\nfunc main() { str@@ }\n", "strings", "strings", "package main\n\nimport \"strings\"\n\nfunc main() { strings }\n"},
		{"a member, no import yet", "package main\n\nfunc main() { strings.@@ }\n", "Join", "strings", "package main\n\nimport \"strings\"\n\nfunc main() { strings.Join }\n"},
		{"beside one import", "package main\n\nimport \"fmt\"\n\nfunc main() { os.Ar@@ }\n", "Args", "os", "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc main() { os.Args }\n"},
		{"in a block", "package main\n\nimport (\n\t\"fmt\"\n\t\"time\"\n)\n\nfunc main() { os.@@ }\n", "Args", "os", "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n\t\"time\"\n)\n\nfunc main() { os.Args }\n"},
		{"where a type is written", "package main\n\nfunc f(b strings.B@@) {}\n", "Builder", "strings", "package main\n\nimport \"strings\"\n\nfunc f(b strings.Builder) {}\n"},
		{"the module's own package", "package main\n\nfunc main() { draw.@@ }\n", "Line", "shapes/draw", "package main\n\nimport \"shapes/draw\"\n\nfunc main() { draw.Line }\n"},
		{"a required module's package", "package main\n\nfunc main() { sphere.@@ }\n", "Volume", "geo/sphere", "package main\n\nimport \"geo/sphere\"\n\nfunc main() { sphere.Volume }\n"},
		{"one of two packages of the name", "package main\n\nfunc main() { rand.@@ }\n", "Read", "crypto/rand", "package main\n\nimport \"crypto/rand\"\n\nfunc main() { rand.Read }\n"},
		{"among imports that stand alone", "package main\n\nimport \"fmt\"\nimport \"time\"\n\nfunc main() { os.@@ }\n", "Args", "os", "package main\n\nimport \"fmt\"\nimport \"os\"\nimport \"time\"\n\nfunc main() { os.Args }\n"},
		{"after imports that stand alone", "package main\n\nimport \"fmt\"\nimport \"os\"\n\nfunc main() { tim@@ }\n", "time", "time", "package main\n\nimport \"fmt\"\nimport \"os\"\nimport \"time\"\n\nfunc main() { time }\n"},
		{"a block indented with spaces", "package main\n\nimport (\n        \"fmt\"\n)\n\nfunc main() { tim@@ }\n", "time", "time", "package main\n\nimport (\n        \"fmt\"\n        \"time\"\n)\n\nfunc main() { time }\n"},
		{"a block on one line", "package main\n\nimport (\"fmt\")\n\nfunc main() { tim@@ }\n", "time", "time", "package main\n\nimport (\"fmt\"; \"time\")\n\nfunc main() { time }\n"},
		{"into a block on one line", "package main\n\nimport (\"fmt\"; \"time\")\n\nfunc main() { os.@@ }\n", "Args", "os", "package main\n\nimport (\"fmt\"; \"os\"; \"time\")\n\nfunc main() { os.Args }\n"},
		{"a block with a name", "package main\n\nimport (\n\tf \"fmt\"\n)\n\nfunc main() { os.@@ }\n", "Args", "os", "package main\n\nimport (\n\tf \"fmt\"\n\t\"os\"\n)\n\nfunc main() { os.Args }\n"},
		{"a package named otherwise than its directory", "package main\n\nfunc main() { lines.@@ }\n", "Draw", "my-lines", "package main\n\nimport \"my-lines\"\n\nfunc main() { lines.Draw }\n"},
		{"a comment beside the one import", "package main\n\nimport \"fmt\" // print\n\nfunc main() { os.@@ }\n", "Args", "os", "package main\n\nimport (\n\t\"fmt\" // print\n\t\"os\"\n)\n\nfunc main() { os.Args }\n"},
		{"a comment beside the one import, after the new one", "package main\n\nimport \"time\" // clocks\n\nfunc main() { os.@@ }\n", "Args", "os", "package main\n\nimport (\n\t\"os\"\n\t\"time\" // clocks\n)\n\nfunc main() { os.Args }\n"},
		{"a comment beside the last of a block", "package main\n\nimport (\n\t\"fmt\" // print\n)\n\nfunc main() { os.@@ }\n", "Args", "os", "package main\n\nimport (\n\t\"fmt\" // print\n\t\"os\"\n)\n\nfunc main() { os.Args }\n"},
		{"a comment above the next", "package main\n\nimport (\n\t\"fmt\"\n\t// clocks\n\t\"time\"\n)\n\nfunc main() { os.@@ }\n", "Args", "os", "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n\t// clocks\n\t\"time\"\n)\n\nfunc main() { os.Args }\n"},
		{"a comment above the first", "package main\n\nimport (\n\t// clocks\n\t\"time\"\n)\n\nfunc main() { os.@@ }\n", "Args", "os", "package main\n\nimport (\n\t\"os\"\n\t// clocks\n\t\"time\"\n)\n\nfunc main() { os.Args }\n"},
		{"comments beside imports that stand alone", "package main\n\nimport \"fmt\" // print\nimport \"time\" // clocks\n\nfunc main() { os.@@ }\n", "Args", "os", "package main\n\nimport \"fmt\" // print\nimport \"os\"\nimport \"time\" // clocks\n\nfunc main() { os.Args }\n"},
		{"a declaration beside the one import", "package main\n\nimport \"fmt\"; func main() { os.@@ }\n", "Args", "os", "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n); func main() { os.Args }\n"},
		{"imports that share a line", "package main\n\nimport \"fmt\"; import \"time\"\n\nfunc main() { os.@@ }\n", "Args", "os", "package main\n\nimport \"fmt\"; import \"os\"; import \"time\"\n\nfunc main() { os.Args }\n"},
		{"a block closed beside its last", "package main\n\nimport (\n\t\"fmt\")\n\nfunc main() { os.@@ }\n", "Args", "os", "package main\n\nimport (\n\t\"fmt\"; \"os\")\n\nfunc main() { os.Args }\n"},
		{"beside a path in backquotes", "package main\n\nimport `fmt`\n\nfunc main() { os.@@ }\n", "Args", "os", "package main\n\nimport (\n\t`fmt`\n\t\"os\"\n)\n\nfunc main() { os.Args }\n"},
		{"lines as Windows ends them", "package main\r\n\r\nimport \"fmt\"\r\n\r\nfunc main() { os.@@ }\r\n", "Args", "os", "package main\r\n\r\nimport (\r\n\t\"fmt\"\r\n\t\"os\"\r\n)\r\n\r\nfunc main() { os.Args }\r\n"},
	}

	for i, tt := range tests {
		items := n.items("main.snello", tt.in, int32(i+2))
		at := slices.IndexFunc(items, func(item protocol.CompletionItem) bool {
			return item.Label == tt.choose && item.LabelDetails != nil && item.LabelDetails.Description == tt.from
		})

		if at < 0 {
			t.Errorf("%s: no %s of %s among %d items", tt.name, tt.choose, tt.from, len(items))
			continue
		}

		if got := chosen(strings.Replace(tt.in, cursor, "", 1), strings.Index(tt.in, cursor), items[at]); got != tt.want {
			t.Errorf("%s:\ngot:\n%s\nwant:\n%s", tt.name, got, tt.want)
		}
	}

	n.shutdown()
}

// TestNoAutoImport offers no import of a package the file imports already,
// of one whose name a variable has, of the file's own package, of one that
// imports it, of a program or of a directory of tests, and no package at all
// after a value's dot, on a key of a struct's literal, after the name of no
// package, or where an import cannot be added.
func TestNoAutoImport(t *testing.T) {
	n := autoImportModule(t)
	tests := []struct {
		name, file, in, refuse string // refuse is a path, or "" for none at all
	}{
		{"imported already", "main.snello", "package main\n\nimport \"fmt\"\n\nfunc main() { f@@ }\n", "fmt"},
		{"a variable's name", "main.snello", "package main\n\nfunc main() {\n\tstrings := 1\n\ts@@\n}\n", "strings"},
		{"its own package", "shapes/draw/draw.snello", "package draw\n\nfunc Line() int { return d@@ }\n", "shapes/draw"},
		{"a program", "shapes/draw/draw.snello", "package draw\n\nfunc Line() int { return a@@ }\n", "app"},
		{"one under another name", "main.snello", "package main\n\nimport r \"crypto/rand\"\n\nfunc main() { ran@@ }\n", "crypto/rand"},
		{"one that imports its own", "shapes/draw/draw.snello", "package draw\n\nfunc Line() int { return l@@ }\n", "my-lines"},
		{"one that imports it through another", "shapes/draw/draw.snello", "package draw\n\nfunc Line() int { return f@@ }\n", "far"},
		{"its own package in its tests", "shapes/draw/draw_test.snello", "package draw\n\nfunc line() int { return d@@ }\n", "shapes/draw"},
		{"one with tests alone", "main.snello", "package main\n\nfunc main() { o@@ }\n", "only"},
		{"an import being typed", "main.snello", "package main\n\nimport \n\nfunc main() { t@@ }\n", ""},
		{"a file that ends with its package clause", "main.snello", "package main; func main() { t@@ }", ""},
		{"a comment beside the package clause", "main.snello", "package main /* a\n b */\n\nfunc main() { t@@ }\n", ""},
		{"a declaration beside the package clause", "main.snello", "package main; var q = 1\n\nfunc main() { t@@ }\n", ""},
		{"a comment over lines beside an import", "main.snello", "package main\n\nimport \"fmt\" /* a\n b */\n\nfunc main() { t@@ }\n", ""},
		{"a block not closed yet", "main.snello", "package main\n\nimport (\n\t\"fmt\"\n\nfunc main() { t@@ }\n", ""},
		{"after a value", "main.snello", "package main\n\nfunc main() {\n\tstrings := 1\n\tstrings.@@\n}\n", ""},
		{"a key", "main.snello", "package main\n\nstruct P { x int }\n\nfunc main() { p := P{x@@: 1} }\n", ""},
		{"no package's name", "main.snello", "package main\n\nfunc main() { nosuch.@@ }\n", ""},
	}

	for i, tt := range tests {
		for _, item := range n.items(tt.file, tt.in, int32(i+2)) {
			if len(item.AdditionalTextEdits) > 0 && (tt.refuse == "" || item.LabelDetails.Description == tt.refuse) {
				t.Errorf("%s: %s of %s is offered", tt.name, item.Label, item.LabelDetails.Description)
				break
			}
		}
	}

	n.shutdown()
}

// TestDeclarationKeywords offers the keywords that begin a declaration at
// the start of a line outside every bracket, an import before the first
// declaration alone, and nothing further on in the line.
func TestDeclarationKeywords(t *testing.T) {
	const all = "const enum func struct trait type var"
	for _, tt := range []struct{ name, in, want string }{
		{"before the first declaration", "package p\n\n@@\n", all + " import"},
		{"after a declaration", "package p\n\nfunc f() {}\n\n@@\n", all},
		{"inside a block", "package p\n\nfunc f() {\n\t@@\n}\n", ""},
		{"after a keyword", "package p\n\nfunc @@\n", ""},
	} {
		at := strings.Index(tt.in, cursor)
		var got []string
		for _, item := range declarationKeywords(typing{path: "p.snello", text: []byte(strings.Replace(tt.in, cursor, completionName, 1)), start: at}) {
			got = append(got, item.Label)
		}

		if strings.Join(got, " ") != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

// TestCompletionFirst types an error and asks for a completion, and is
// answered before the error is published, which it is all the same.
func TestCompletionFirst(t *testing.T) {
	n := autoImportModule(t)
	n.pending = nil
	const text = "package main\n\nfunc main() { var n int = \"a\"; str@@ }\n"
	if items := n.items("main.snello", text, 2); len(items) == 0 {
		t.Fatal("nothing is offered")
	}

	for _, m := range n.pending {
		if m.Method == protocol.MethodPublishDiagnostics && bytes.Contains(m.Params, []byte("drawing/main.snello")) && bytes.Contains(m.Params, []byte("string")) {
			t.Error("the error is published before the completion is answered")
		}
	}

	if got := n.diagnostics(uriOf(n.path("main.snello"))); len(got) == 0 {
		t.Error("the error is never published")
	}

	n.shutdown()
}

// TestCancelWaiting answers a request that the editor cancels while it waits
// as cancelled, and the others once each.
func TestCancelWaiting(t *testing.T) {
	var out bytes.Buffer
	s := New(strings.NewReader(""), &out, io.Discard)
	for id, method := range []string{protocol.MethodHover, protocol.MethodCompletion, protocol.MethodCompletion} {
		s.queries = append(s.queries, &jsonrpc.Message{ID: json.RawMessage(strconv.Itoa(id)), Method: method})
	}

	s.cancel(&jsonrpc.Message{Params: json.RawMessage(`{"id":2}`)})
	if !s.complete() || s.complete() {
		t.Error("the completion that waits is not answered once")
	}

	if len(s.queries) != 1 || s.queries[0].Method != protocol.MethodHover {
		t.Errorf("%d requests wait for the check, want the hover alone", len(s.queries))
	}

	if got := out.String(); strings.Count(got, `"id":2`) != 1 || strings.Count(got, `"id":1`) != 1 || !strings.Contains(got, strconv.Itoa(jsonrpc.RequestCancelled)) {
		t.Errorf("the answers: %s", got)
	}
}

// TestSettleLimit starts the check of what changed while an editor still
// types, once the first change has waited for typingLimit.
func TestSettleLimit(t *testing.T) {
	s := New(strings.NewReader(""), io.Discard, io.Discard)
	s.changed = true
	messages, over := make(chan incoming), make(chan struct{})
	defer close(over)
	go func() {
		for {
			select {
			case messages <- incoming{m: &jsonrpc.Message{Method: "$/typed"}}:
				time.Sleep(typingQuiet / 3)
			case <-over:
				return
			}
		}
	}()

	began := time.Now()
	if done := s.settle(messages); done {
		t.Error("the session is over")
	}

	if waited := time.Since(began); waited < typingLimit || waited > 4*typingLimit {
		t.Errorf("the check waited %v, want about %v", waited, typingLimit)
	}
}

// autoImportModule starts a session on a module with a program at its root,
// a package two directories down, a program of its own in app, and a module
// beside it that it requires.
func autoImportModule(t *testing.T) *navigation {
	t.Helper()
	dir := writeModule(t, map[string]string{
		"drawing/snello.mod":                   "module drawing\n\nrequire geo ../geo\n",
		"drawing/main.snello":                  "package main\n\nfunc main() {}\n",
		"drawing/shapes/draw/draw.snello":      "package draw\n\nfunc Line() int { return 1 }\n",
		"drawing/app/app.snello":               "package main\n\nfunc main() {}\n",
		"drawing/my-lines/my-lines.snello":     "package lines\n\nimport \"shapes/draw\"\n\nfunc Draw() int { return draw.Line() }\n",
		"drawing/far/far.snello":               "package far\n\nimport \"my-lines\"\n\nfunc Far() int { return lines.Draw() }\n",
		"drawing/only/only_test.snello":        "package only\n",
		"drawing/shapes/draw/draw_test.snello": "package draw\n",
		"geo/snello.mod":                       "module geo\n",
		"geo/sphere/sphere.snello":             "package sphere\n\nfunc Volume() int { return 1 }\n",
	})
	return navigateIn(t, protocol.ClientCapabilities{}, filepath.Join(dir, "drawing"), "main.snello", "shapes/draw/draw.snello", "shapes/draw/draw_test.snello")
}

// items writes text as the document file's, at version, and returns the
// items of the completion at its cursor.
func (n *navigation) items(file, text string, version int32) []protocol.CompletionItem {
	n.t.Helper()
	at := strings.Index(text, cursor)
	text = strings.Replace(text, cursor, "", 1)
	n.change(uriOf(n.path(file)), version, text)
	var list protocol.CompletionList
	n.decode(n.call(protocol.MethodCompletion, protocol.CompletionParams{TextDocumentPositionParams: protocol.TextDocumentPositionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uriOf(n.path(file))},
		Position:     positionOf([]byte(text), at, protocol.PositionEncodingUTF16),
	}}), &list)
	return list.Items
}

// chosen returns text as an editor leaves it when item is chosen at the
// offset at: its label in place of the name there, and its other edits.
func chosen(text string, at int, item protocol.CompletionItem) string {
	start, end := wordAround([]byte(text), at)
	out := text[:start] + item.Label + text[end:]
	for _, e := range slices.Backward(item.AdditionalTextEdits) { // each is above the name
		from := offsetOf([]byte(text), e.Range.Start, protocol.PositionEncodingUTF16)
		to := offsetOf([]byte(text), e.Range.End, protocol.PositionEncodingUTF16)
		out = out[:from] + e.NewText + out[to:]
	}

	return out
}
