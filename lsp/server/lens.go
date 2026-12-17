// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/snello-lang/snello/compiler/types"
	"github.com/snello-lang/snello/lsp/jsonrpc"
	"github.com/snello-lang/snello/lsp/protocol"
)

const (
	// What a lens counts, as its data says, and the titles of one and of
	// any other number.
	lensReferences      = "references"
	lensImplementations = "implementations"
	oneReference        = "1 reference"
	oneImplementation   = "1 implementation"

	// The commands an editor that knows Snello has, which show what a lens
	// counted: each is given the document and the place of the name. One
	// that does not say it has them is given the titles alone.
	showReferences      = "snello.showReferences"
	showImplementations = "snello.showImplementations"

	// lensQuiet is how long the editor has sent nothing before a package is
	// checked for a lens, so that a check the developer does not wait for
	// is never begun as they type.
	lensQuiet = 100 * time.Millisecond
)

// A lensRequest is a lens an editor shows, waiting for the packages that
// use its declaration to be checked.
type lensRequest struct {
	id   json.RawMessage
	lens protocol.CodeLens
}

// codeLens answers the lenses of a document: over each function, type,
// trait and method and each constant and variable of the package, how
// many names refer to it, and over a trait and its methods how many
// implement them. They are read from its
// syntax alone, and their titles are found as the editor shows them. A
// program's main and what snello test calls have none, since nothing
// names them, and neither has a copy of the standard library's.
func (s *Server) codeLens(m *jsonrpc.Message) {
	var p protocol.CodeLensParams
	if err := json.Unmarshal(m.Params, &p); err != nil {
		s.fail(m.ID, jsonrpc.InvalidParams, err.Error())
		return
	}

	lenses := []protocol.CodeLens{}
	d := s.docs[p.TextDocument.URI]
	if d == nil || d.path == "" {
		s.reply(m.ID, lenses)
		return
	}

	if _, copied := stdCopyOf(filepath.Dir(d.path)); copied {
		s.reply(m.ID, lenses)
		return
	}

	f := s.factsOf(d.path)
	if f == nil {
		s.reply(m.ID, lenses)
		return
	}

	run := s.calledBySnello(d.path)
	for _, decl := range f.declared {
		if decl.kind == declaredFunction && run[decl.name] {
			continue
		}

		place := protocol.Range{Start: positionOf(d.text, decl.start, s.encoding), End: positionOf(d.text, decl.end, s.encoding)}
		kinds := []string{lensReferences}
		if decl.kind == declaredTrait || decl.kind == declaredTraitMethod {
			kinds = []string{lensImplementations, lensReferences}
		}

		for _, kind := range kinds {
			lenses = append(lenses, protocol.CodeLens{Range: place, Data: &protocol.CodeLensData{Kind: kind, URI: d.uri, Name: decl.name}})
		}
	}

	s.reply(m.ID, lenses)
}

// calledBySnello returns the functions of a file that the snello command
// calls: a program's main, and the tests, benchmarks and examples of a
// test file.
func (s *Server) calledBySnello(path string) map[string]bool {
	called := map[string]bool{mainFunc: true}
	for _, r := range s.runnablesOf(path) {
		called[r.Name] = true
	}

	return called
}

// resolveLens keeps a lens to be resolved once the editor is quiet.
func (s *Server) resolveLens(m *jsonrpc.Message) {
	var lens protocol.CodeLens
	if err := json.Unmarshal(m.Params, &lens); err != nil {
		s.fail(m.ID, jsonrpc.InvalidParams, err.Error())
		return
	}

	if lens.Data == nil || lens.Data.Kind != lensReferences && lens.Data.Kind != lensImplementations {
		s.fail(m.ID, jsonrpc.InvalidParams, "the lens is not one of this server's")
		return
	}

	s.lenses = append(s.lenses, lensRequest{m.ID, lens})
}

// cancelLens drops a waiting lens the editor no longer wants, as it does
// when its document changes or it is scrolled out of sight, and answers
// that it was. Any other request is answered all the same.
func (s *Server) cancelLens(m *jsonrpc.Message) {
	var p protocol.CancelParams
	if err := json.Unmarshal(m.Params, &p); err != nil {
		s.logf("%s: %v", m.Method, err)
		return
	}

	i := slices.IndexFunc(s.lenses, func(r lensRequest) bool { return bytes.Equal(r.id, p.ID) })
	if i >= 0 {
		s.lenses = slices.Delete(s.lenses, i, i+1)
		s.fail(p.ID, jsonrpc.RequestCancelled, "cancelled")
	}
}

// stepLens does one step for the first waiting lens: it checks one
// package that uses the lens's declaration, or answers the lens when
// none is left to check. A step is one check, so that a message that
// arrives waits no longer than one; and each package is checked once for
// every lens, since what is kept of it answers all. A panic in a step is
// that lens's error.
func (s *Server) stepLens() {
	r := s.lenses[0]
	defer func() {
		if p := recover(); p != nil {
			s.logf("%s panicked: %v", protocol.MethodCodeLensResolve, p)
			s.lenses = s.lenses[1:]
			s.fail(r.id, jsonrpc.InternalError, fmt.Sprintf("the server failed on this lens: %v", p))
		}
	}()

	key := symbolKey{pathOf(r.lens.Data.URI), r.lens.Data.Name}
	var count int
	var unchecked string
	if r.lens.Data.Kind == lensReferences {
		count, unchecked = s.referencesTo(key)
	} else {
		var found []symbolKey
		found, unchecked = s.implementorsOf(key)
		count = len(found)
	}

	if unchecked != "" {
		s.countUsage(unchecked)
		return
	}

	s.lenses = s.lenses[1:]
	r.lens.Command = s.commandOf(r.lens, count)
	s.reply(r.id, r.lens)
}

// commandOf returns the command of a lens that counted count: its title,
// and, for an editor that has it and a count that is not zero, the
// command that shows what was counted.
func (s *Server) commandOf(lens protocol.CodeLens, count int) *protocol.Command {
	title, show, one := lensReferences, showReferences, oneReference
	if lens.Data.Kind == lensImplementations {
		title, show, one = lensImplementations, showImplementations, oneImplementation
	}

	c := &protocol.Command{Title: strconv.Itoa(count) + " " + title}
	if count == 1 {
		c.Title = one
	}

	if count > 0 && slices.Contains(s.commands, show) {
		c.Command = show
		c.Arguments = []any{lens.Data.URI, lens.Range.Start}
	}

	return c
}

// refreshLenses asks an editor that takes it for the lenses of every
// document it shows again, once a file is saved or closed unsaved, since
// a name in one may refer to a declaration of another.
func (s *Server) refreshLenses() {
	if !s.refreshesLenses {
		return
	}

	s.requests++
	m, err := jsonrpc.Request(json.RawMessage(strconv.Itoa(s.requests)), protocol.MethodCodeLensRefresh, nil)
	if err != nil {
		s.logf("%s: %v", protocol.MethodCodeLensRefresh, err)
		return
	}

	s.write(m)
}

// implementation answers where the trait under the cursor, or the
// trait's method, is implemented: the names of the types, or of their
// methods, in the packages that can name the trait; nothing for any
// other name.
func (s *Server) implementation(m *jsonrpc.Message) {
	v, _, t, ok := s.targetOf(m)
	if !ok {
		return
	}

	locations := []protocol.Location{}
	if v == nil || t == nil || t.obj == nil {
		s.reply(m.ID, locations)
		return
	}

	key, decl, ok := s.objectSymbol(v, t.obj)
	if _, isType := t.obj.(*types.TypeName); !ok || isType != (decl.kind == declaredTrait) || decl.kind != declaredTrait && decl.kind != declaredTraitMethod {
		s.reply(m.ID, locations)
		return
	}

	found, unchecked := s.implementorsOf(key)
	for unchecked != "" {
		s.countUsage(unchecked)
		found, unchecked = s.implementorsOf(key)
	}

	for _, by := range found {
		at, ok := s.declaredAs(by)
		if !ok {
			continue
		}

		path := stdPathOf(by.file)
		src, err := s.read(path)
		if err != nil {
			continue
		}

		locations = append(locations, protocol.Location{URI: s.uriOfPath(path), Range: protocol.Range{
			Start: positionOf(src, at.start, s.encoding),
			End:   positionOf(src, at.end, s.encoding),
		}})
	}

	s.reply(m.ID, locations)
}
