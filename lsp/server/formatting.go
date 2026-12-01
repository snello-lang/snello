// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/snello-lang/snello/compiler/diff"
	"github.com/snello-lang/snello/compiler/format"
	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/lsp/jsonrpc"
	"github.com/snello-lang/snello/lsp/protocol"
)

// formatting answers a formatting with the edits that lay the document
// out as snello fmt lays its file out, the module above it read for
// the groups of its imports. It reads the text alone, and needs no
// check. A document that does not parse has no edits, its errors being
// its diagnostics already; one the formatter would turn into another
// program is the request's error, which says what would change.
func (s *Server) formatting(m *jsonrpc.Message) {
	var p protocol.DocumentFormattingParams
	if err := json.Unmarshal(m.Params, &p); err != nil {
		s.fail(m.ID, jsonrpc.InvalidParams, err.Error())
		return
	}

	d := s.docs[p.TextDocument.URI]
	if d == nil {
		s.fail(m.ID, jsonrpc.RequestFailed, "the document is not open")
		return
	}

	var module *importer.Module
	if d.path != "" {
		module, _ = importer.FindModule(filepath.Dir(d.path)) // a module file that does not read leaves the imports in two groups, as snello fmt does
	}

	name := d.path
	if name == "" {
		name = string(d.uri)
	}

	out, err := format.Source(name, d.text, format.ForModule(module))
	switch {
	case errors.Is(err, format.ErrChangesProgram):
		s.fail(m.ID, jsonrpc.RequestFailed, err.Error())
	case err != nil:
		s.reply(m.ID, nil)
	default:
		s.reply(m.ID, textEdits(d.text, out, s.encoding))
	}
}

// textEdits returns the edits that turn before into after, a stretch of
// whole lines each, found by the shortest edit script between their
// lines, so that an editor keeps its marks and folds on every line the
// formatting leaves as it was.
func textEdits(before, after []byte, enc string) []protocol.TextEdit {
	lines := linesOf(before)
	edits := []protocol.TextEdit{}
	var put strings.Builder
	line := 0 // the line of before the next edit reaches
	script := diff.Lines(lines, linesOf(after))
	for i := 0; i < len(script); {
		if script[i].Kind == diff.Keep {
			line++
			i++
			continue
		}

		start := line
		put.Reset()
		for ; i < len(script) && script[i].Kind != diff.Keep; i++ {
			if script[i].Kind == diff.Delete {
				line++
			} else {
				put.WriteString(script[i].Line)
			}
		}

		edits = append(edits, protocol.TextEdit{
			Range:   protocol.Range{Start: protocol.Position{Line: uint32(start)}, End: lineStart(before, lines, line, enc)},
			NewText: put.String(),
		})
	}

	return edits
}

// lineStart returns the position where line begins in text, whose
// lines are lines: the line's first character, or past the last line,
// the text's end, which is the last line's end when it has no line
// break.
func lineStart(text []byte, lines []string, line int, enc string) protocol.Position {
	if line == len(lines) && len(text) > 0 && text[len(text)-1] != newline {
		return positionOf(text, len(text), enc)
	}

	return protocol.Position{Line: uint32(line)}
}

// linesOf returns the lines of text, each with its line break, the last
// without one when the text ends without one.
func linesOf(text []byte) []string {
	lines := make([]string, 0, bytes.Count(text, []byte{newline})+1)
	for len(text) > 0 {
		end := bytes.IndexByte(text, newline) + 1
		if end == 0 {
			end = len(text)
		}

		lines = append(lines, string(text[:end]))
		text = text[end:]
	}

	return lines
}
