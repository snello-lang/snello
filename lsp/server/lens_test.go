// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package server

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"testing"

	"github.com/snello-lang/snello/lsp/jsonrpc"
	"github.com/snello-lang/snello/lsp/protocol"
)

// knowsLenses is an editor that has the commands a lens runs and asks
// for the lenses again when told.
var knowsLenses = protocol.ClientCapabilities{
	Workspace:    &protocol.WorkspaceClientCapabilities{CodeLens: &protocol.CodeLensWorkspaceClientCapabilities{RefreshSupport: true}},
	Experimental: &protocol.ExperimentalClientCapabilities{Commands: []string{showReferences, showImplementations}},
}

// TestLensCounts holds the count over every declaration of
// examples/packaged to the references the server lists for it, its
// declaration left out, and over a trait and its methods to where they
// are implemented; and the place each command is given to the name.
func TestLensCounts(t *testing.T) {
	n := navigate(t, knowsLenses)
	seen := map[string]bool{}
	for _, file := range packagedFiles {
		for _, lens := range n.lenses(file) {
			at := protocol.TextDocumentPositionParams{TextDocument: protocol.TextDocumentIdentifier{URI: lens.Data.URI}, Position: lens.Range.Start}
			var listed []protocol.Location
			show, one, many := showReferences, oneReference, " references"
			if lens.Data.Kind == lensReferences {
				n.decode(n.call(protocol.MethodReferences, protocol.ReferenceParams{TextDocumentPositionParams: at}), &listed)
			} else {
				n.decode(n.call(protocol.MethodImplementation, at), &listed)
				show, one, many = showImplementations, oneImplementation, " implementations"
			}

			want := strconv.Itoa(len(listed)) + many
			if len(listed) == 1 {
				want = one
			}

			got := n.resolve(lens)
			if got.Title != want {
				t.Errorf("%s, %s: %q, want %q", file, lens.Data.Name, got.Title, want)
			}

			if len(listed) == 0 {
				show = ""
			}

			if got.Command != show || show != "" && fmt.Sprint(got.Arguments) != fmt.Sprint([]any{string(lens.Data.URI), map[string]any{"line": float64(at.Position.Line), "character": float64(at.Position.Character)}}) {
				t.Errorf("%s, %s: the command %q with %v", file, lens.Data.Name, got.Command, got.Arguments)
			}

			seen[file+" "+lens.Data.Name+" "+lens.Data.Kind+" "+strconv.Itoa(len(listed))] = true
		}
	}

	for _, want := range []string{ // written by hand, so that the two searches are not wrong together
		"shapes/shape.snello Shape references 8",
		"shapes/shape.snello Shape implementations 2",
		"shapes/shape.snello Shape.Area implementations 2",
		"shapes/shape.snello Rect.Area references 0",
		"main.snello Shape implementations 1",
		"main.snello Shape.Corners implementations 1",
		"main.snello Shape.Sides implementations 0",
		"main.snello Score implementations 1",
		"report.snello Pointed implementations 1",
		"report.snello report references 2",
		"report.snello reports references 2",
	} {
		if !seen[want] {
			t.Errorf("no lens %q among %v", want, slices.Sorted(maps.Keys(seen)))
		}
	}
}

// TestLensPlaces gives a lens to each function, type, trait, method,
// constant and variable of the package, in order, and none to main, a
// test, a field, a local or the blank name; the titles alone to an
// editor with no command of its own.
func TestLensPlaces(t *testing.T) {
	dir := writeModule(t, map[string]string{
		"main.snello":      "package main\n\nconst most = 3\n\nvar low, high = 1, most\n\nvar _ = low\n\nstruct box { n int }\n\nfunc (b ref box) size() int { return b.n }\n\nfunc box.of(n int) box { return box{n: n} }\n\nenum way {\n\tUp(by int)\n\tDown\n}\n\ntrait named { func (s ref Self) name() string }\n\nfunc main() {\n\tconst near = most\n\t_ = box.of(near).size()\n}\n",
		"main_test.snello": "package main\n\nimport \"expect\"\n\nfunc TestSize() { expect.Equal(helper(), 1) }\n\nfunc helper() int { return 1 }\n",
	})
	n := navigateIn(t, protocol.ClientCapabilities{}, dir, "main.snello", "main_test.snello")
	for file, want := range map[string][]string{
		"main.snello":      {"most 2 references", "low 1 reference", "high 0 references", "box 5 references", "box.size 1 reference", "box.of 1 reference", "way 0 references", "named 0 implementations", "named 0 references", "named.name 0 implementations", "named.name 0 references"},
		"main_test.snello": {"helper 1 reference"},
	} {
		var got []string
		for _, lens := range n.lenses(file) {
			c := n.resolve(lens)
			if c.Command != "" || c.Arguments != nil {
				t.Errorf("a command for an editor with none: %+v", c)
			}

			got = append(got, lens.Data.Name+" "+c.Title)
		}

		if !slices.Equal(got, want) {
			t.Errorf("%s:\n got %q\nwant %q", file, got, want)
		}
	}
}

// TestLensCancelled answers a lens the editor cancels as cancelled, and
// one that is no lens of the server's as an error.
func TestLensCancelled(t *testing.T) {
	s := New(nil, io.Discard, io.Discard)
	s.lenses = []lensRequest{{id: json.RawMessage("1")}, {id: json.RawMessage("2")}}
	s.cancelLens(&jsonrpc.Message{Method: protocol.MethodCancelRequest, Params: json.RawMessage(`{"id":1}`)})
	s.cancelLens(&jsonrpc.Message{Method: protocol.MethodCancelRequest, Params: json.RawMessage(`{"id":7}`)})
	if len(s.lenses) != 1 || string(s.lenses[0].id) != "2" {
		t.Errorf("the lenses left: %+v", s.lenses)
	}

	c := startSession(t)
	c.initialize(protocol.ClientCapabilities{})
	if m := c.call(protocol.MethodCodeLensResolve, protocol.CodeLens{}); m.Error == nil || m.Error.Code != jsonrpc.InvalidParams {
		t.Errorf("a lens with no data: %+v", m)
	}

	c.shutdown()
}

// lenses asks for the lenses of a file.
func (n *navigation) lenses(file string) []protocol.CodeLens {
	n.t.Helper()
	var lenses []protocol.CodeLens
	n.decode(n.call(protocol.MethodCodeLens, protocol.CodeLensParams{TextDocument: protocol.TextDocumentIdentifier{URI: uriOf(n.path(file))}}), &lenses)
	return lenses
}

// resolve asks for a lens's command.
func (n *navigation) resolve(lens protocol.CodeLens) protocol.Command {
	n.t.Helper()
	var got protocol.CodeLens
	n.decode(n.call(protocol.MethodCodeLensResolve, lens), &got)
	if got.Command == nil {
		n.t.Fatalf("no command for %+v", lens.Data)
	}

	return *got.Command
}

// refreshedLenses reports whether the server asked for the lenses again
// among the messages kept while waiting for answers, and lets those
// requests go.
func (n *navigation) refreshedLenses() bool {
	found := false
	n.pending = slices.DeleteFunc(n.pending, func(m *jsonrpc.Message) bool {
		asked := m.Method == protocol.MethodCodeLensRefresh && m.ID != nil
		found = found || asked
		return asked
	})

	return found
}
