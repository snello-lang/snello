// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package server

import (
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/lsp/protocol"
)

// takesActions is an editor that shows related information and accepts
// quick fixes as edits.
var takesActions = protocol.ClientCapabilities{TextDocument: &protocol.TextDocumentClientCapabilities{
	Diagnostics: &protocol.DiagnosticClientCapabilities{RelatedInformation: true},
	CodeAction:  &protocol.CodeActionClientCapabilities{CodeActionLiteralSupport: &struct{}{}},
}}

// TestCodeAction asks for the quick fixes at a place and applies the
// first. A proved fix is preferred, and leaves nothing to fix. The edit
// that adds missing arms leaves their values empty, and is not preferred.
// A place without an error has none.
func TestCodeAction(t *testing.T) {
	const enum = "package main\n\nenum Way {\n\tUp\n\tDown\n}\n\nfunc main() {\n\tmatch Up {\n\t\tUp => print(1)\n\t}\n}\n"
	for _, tt := range []struct {
		name, src, at string
		titles        []string
		preferred     bool
		want          string
	}{
		{
			"a correction", "package main\n\nfunc take(xs []int) int { return len(xs) }\n\nfunc main() {\n\txs := []int{1}\n\tprint(take(xs))\n\tprint(len(xs))\n}\n", "xs))\n}",
			[]string{"Let take borrow xs, which it only reads", "Give take a copy"}, true,
			"package main\n\nfunc take(xs ref []int) int { return len(xs) }\n\nfunc main() {\n\txs := []int{1}\n\tprint(take(xs))\n\tprint(len(xs))\n}\n",
		},
		{"a part to fill in", enum, "match", []string{"Add the missing arms"}, false, strings.Replace(enum, "print(1)\n", "print(1)\n\t\tDown => \n", 1)},
		{"a place with no error", enum, "enum", nil, false, ""},
	} {
		dir := writeModule(t, map[string]string{"main.snello": tt.src})
		n := navigateIn(t, takesActions, dir, "main.snello")
		uri := uriOf(n.path("main.snello"))
		at := positionOf([]byte(tt.src), strings.Index(tt.src, tt.at), protocol.PositionEncodingUTF16)
		actions := n.actions(uri, at)
		var titles []string
		for _, a := range actions {
			titles = append(titles, a.Title)
		}

		if strings.Join(titles, "; ") != strings.Join(tt.titles, "; ") {
			t.Errorf("%s: %q, want %q", tt.name, titles, tt.titles)
			continue
		}

		if len(actions) == 0 {
			continue
		}

		a := actions[0]
		if a.Kind != protocol.QuickFix || a.IsPreferred != tt.preferred || a.Edit == nil {
			t.Errorf("%s: %+v", tt.name, a)
			continue
		}

		src := []byte(tt.src)
		edits := a.Edit.Changes[uri]
		for i := len(edits) - 1; i >= 0; i-- {
			from, to := offsetOf(src, edits[i].Range.Start, protocol.PositionEncodingUTF16), offsetOf(src, edits[i].Range.End, protocol.PositionEncodingUTF16)
			src = []byte(string(src[:from]) + edits[i].NewText + string(src[to:]))
		}

		if string(src) != tt.want {
			t.Errorf("%s:\n got %q\nwant %q", tt.name, src, tt.want)
		}

		if !tt.preferred {
			continue
		}

		n.change(uri, 2, string(src))
		if left := n.actions(uri, at); len(left) != 0 {
			t.Errorf("%s: %+v left once it is mended", tt.name, left)
		}
	}
}

// TestCorrectedDiagnostic receives an error twice: at once, with advice in
// words, and again when the editor is idle, with what the proved fix does.
func TestCorrectedDiagnostic(t *testing.T) {
	dir := writeModule(t, map[string]string{"main.snello": "package main\n\nfunc main() {\n\tcount := 1\n\tprint(coutn, count)\n}\n"})
	n := navigateIn(t, takesActions, dir, "main.snello")
	uri := uriOf(n.path("main.snello"))
	var said []string
	for range 2 {
		for _, d := range n.diagnostics(uri) {
			said = append(said, d.Message)
		}
	}

	if want := []string{"coutn is not defined here\ndid you mean count?", "coutn is not defined here\nfix: write count"}; !slices.Equal(said, want) {
		t.Errorf("said %q, want %q", said, want)
	}
}

// actions returns the quick fixes at a place.
func (n *navigation) actions(uri protocol.DocumentURI, at protocol.Position) []protocol.CodeAction {
	n.t.Helper()
	var actions []protocol.CodeAction
	n.decode(n.call(protocol.MethodCodeAction, protocol.CodeActionParams{TextDocument: protocol.TextDocumentIdentifier{URI: uri}, Range: protocol.Range{Start: at, End: at}}), &actions)
	return actions
}
