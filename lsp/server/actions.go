// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package server

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/snello-lang/snello/compiler/explain"
	"github.com/snello-lang/snello/compiler/fix"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/lsp/jsonrpc"
	"github.com/snello-lang/snello/lsp/protocol"
)

const (
	// The labels that begin the lines under the headline of a diagnostic.
	whyLabel   = "why: "
	fixLabel   = "fix: "
	writeLabel = "write: "
)

// An offer is an error that the editor can act on: it has proved fixes, or
// edits with a part left to fill in.
type offer struct {
	path  string         // the file of its diagnostic
	at    protocol.Range // the range of its diagnostic
	head  string         // the headline its diagnostic begins with
	error *scanner.Error // the error, whose fixes are proved
}

// codeAction answers textDocument/codeAction with the quick fixes for the
// errors at the requested range. Proved fixes come first, and the first one
// is marked as preferred. Fixes for the document that still wait to be
// proved are proved before the answer.
func (s *Server) codeAction(m *jsonrpc.Message) {
	var p protocol.CodeActionParams
	if err := json.Unmarshal(m.Params, &p); err != nil {
		s.fail(m.ID, jsonrpc.InvalidParams, err.Error())
		return
	}

	path := pathOf(p.TextDocument.URI)
	waits := func(v *view) bool { return v.refuses(path) }
	if slices.ContainsFunc(s.unproved, waits) {
		for i := slices.IndexFunc(s.unproved, waits); i >= 0; i = slices.IndexFunc(s.unproved, waits) {
			s.proveAt(i)
		}

		s.publishAll()
	}

	actions := []protocol.CodeAction{}
	for _, o := range s.offers {
		if o.path != path || !overlap(o.at, p.Range) {
			continue
		}

		var about []protocol.Diagnostic
		for _, d := range p.Context.Diagnostics {
			if d.Range == o.at && strings.HasPrefix(d.Message, o.head) {
				about = append(about, d)
			}
		}

		for i, f := range o.error.Detail.Fixes {
			if edit, ok := s.editOf(f); ok {
				actions = append(actions, protocol.CodeAction{Title: titled(f.Say), Kind: protocol.QuickFix, Diagnostics: about, IsPreferred: i == 0, Edit: edit})
			}
		}

		for _, f := range o.error.Detail.Holes {
			if edit, ok := s.editOf(f); ok {
				actions = append(actions, protocol.CodeAction{Title: titled(f.Say), Kind: protocol.QuickFix, Diagnostics: about, Edit: edit})
			}
		}
	}

	s.reply(m.ID, actions)
}

// editOf returns the workspace edit that applies f. It returns false when
// the text to replace is no longer there.
func (s *Server) editOf(f scanner.Fix) (*protocol.WorkspaceEdit, bool) {
	byPath := make(map[string][]protocol.TextEdit)
	var paths []string
	for _, e := range f.Edits {
		path := filepath.Clean(e.Pos.Filename)
		if byPath[path] != nil {
			continue
		}

		src, err := s.read(path)
		if err != nil {
			return nil, false
		}

		changes, ok := fix.Changes(src, e.Pos.Filename, f.Edits)
		if !ok {
			return nil, false
		}

		paths = append(paths, path)
		for _, c := range changes {
			byPath[path] = append(byPath[path], protocol.TextEdit{
				Range:   protocol.Range{Start: positionOf(src, c.At.From, s.encoding), End: positionOf(src, c.At.To, s.encoding)},
				NewText: c.Text,
			})
		}
	}

	edit := s.editsOf(paths, byPath)
	return &edit, true
}

// prove queues the errors of v, so that their fixes are proved when the
// editor is idle. It does nothing for an editor that shows neither quick
// fixes nor related information, or when a check queued before has the same
// errors: a package's tests are checked with its sources.
func (s *Server) prove(v *view) {
	if v.refused == nil || !s.related && !s.fixes {
		return
	}

	for _, queued := range s.unproved {
		if queued.reports(v) {
			return
		}
	}

	s.unproved = append(s.unproved, v)
}

// proveAt proves the fixes of the queued check with the index i, and
// records the errors that have something to offer.
func (s *Server) proveAt(i int) {
	v := s.unproved[i]
	s.unproved = slices.Delete(s.unproved, i, i+1)
	fix.Prove(v.refused, s.read, v.again)

	list, _ := scanner.Reported(v.refused)
	for _, e := range list {
		if e.Detail == nil || len(e.Detail.Fixes)+len(e.Detail.Holes) == 0 {
			continue
		}

		path, at := s.shownAt(e, v.srcs)
		if filepath.IsAbs(path) && !slices.ContainsFunc(s.offers, func(o offer) bool { return o.path == path && o.at == at }) {
			s.offers = append(s.offers, offer{path, at, explain.Tell(e).Head, e})
		}
	}
}

// corrected returns d with a line for each proved fix of its error, in
// place of the advice in words.
func (s *Server) corrected(path string, d protocol.Diagnostic) protocol.Diagnostic {
	for _, o := range s.offers {
		if o.path != path || o.at != d.Range || !strings.Contains(d.Message, o.head) {
			continue
		}

		for _, f := range o.error.Detail.Fixes {
			d.Message += "\n" + fixLabel + f.Say
		}

		if len(o.error.Detail.Fixes) > 0 && o.error.Detail.Advice != "" {
			d.Message = strings.Replace(d.Message, "\n"+o.error.Detail.Advice, "", 1)
		}

		break
	}

	return d
}

// titled returns the description of a fix with a capital letter, as the
// title of a quick fix. Every description begins with a verb.
func titled(say string) string {
	first, size := utf8.DecodeRuneInString(say)
	return string(unicode.ToUpper(first)) + say[size:]
}

// overlap reports whether a and b have a position in common, their ends
// included.
func overlap(a, b protocol.Range) bool {
	return !before(a.End, b.Start) && !before(b.End, a.Start)
}

// before reports whether a comes before b.
func before(a, b protocol.Position) bool {
	return a.Line < b.Line || a.Line == b.Line && a.Character < b.Character
}
