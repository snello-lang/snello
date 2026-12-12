// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package server

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
	"github.com/snello-lang/snello/lsp/jsonrpc"
	"github.com/snello-lang/snello/lsp/protocol"
)

// semanticProgram is the program TestSemanticTokens colours: a name of
// every kind the checker resolves, a keyword and an attribute.
const semanticProgram = `package main

import (
	"cli"
	"fmt"
)

const limit = 3

var greeting = "hi"

trait Shape {
	func (s ref Self) Area(scale int) int
}

struct Square impl Shape {
	side int
}

func (q ref Square) Area(scale int) int { return q.side * scale }

func Square.Unit() Square { return Square{side: 1} }

enum Color {
	Red
	Green
}

struct Options @cli.Help("an example") {
	Port int @cli.Help("the port")
}

type Celsius int

func largest<T: Shape>(a ref T) int { return a.Area(limit) }

func count<N: int>(xs ref [N]int) int { return N }

func grow(xs mut []int) { xs.Push(1) }

func main() {
	list := []int{}
	grow(mut list)
	c := Red
	sq := Square.Unit()
	t := Celsius(4)
	fmt.Println(greeting, len(list), largest(ref sq), count(ref [2]int{1, 2}), c, t, true)
}

type Usage string impl Attribute

struct Range impl Attribute { min int; max int }

struct Limits impl Reflect @(Range{min: 0, max: 9}) {
	Port int = 8080 @Usage("the port") @Range{min: 1, max: 65535}
}

func width<T: Reflect>() int {
	return match T {
		struct => {
			total := 0
			for f := range fields(T) {
				total += size<f.type>() + len(f.name)
			}
			total
		},
		_ => 0,
	}
}

func size<T>() int { return 8 }

func twice(n int) int {
	double := func(x int) int { return x * 2 }
	return double(n) + width<Limits>()
}
`

// A coloured is a token of an answer, decoded: its text and what it is.
type coloured struct {
	line       int
	text, kind string
}

// TestSemanticTokens colours a name of every kind from the checker: a
// package, a struct, an enum, a trait, a declared type, a type parameter
// and a length parameter, a function, a function of a type, a method,
// one the language declares, a field, a variant, a local, a parameter, a
// receiver, a mut parameter, a closure's parameter, a constant and a
// package's variable, the language's names, keywords, attributes called,
// written as a literal and in parentheses, and the members of a field's
// part, f.type and f.name; answers ContentModified for a file that does
// not parse and colours it again once it does; answers no tokens for a
// document no check holds; and asks no refresh of an editor that does
// not take one.
func TestSemanticTokens(t *testing.T) {
	dir := writeModule(t, map[string]string{"main.snello": semanticProgram})
	n := navigateIn(t, protocol.ClientCapabilities{}, dir, "main.snello")
	uri := uriOf(n.path("main.snello"))
	got := n.semantic(t, uri, semanticProgram)
	for _, want := range []coloured{
		{1, "package", "keyword"},
		{20, "return", "keyword controlFlow"},
		{3, "import", "keyword"},
		{8, "limit", "variable declaration readonly"},
		{10, "greeting", "variable declaration readonly"},
		{12, "Shape", "interface declaration"},
		{13, "s", "parameter declaration"},
		{13, "Self", "keyword"},
		{13, "Area", "method declaration"},
		{13, "int", "type defaultLibrary"},
		{16, "Square", "struct declaration"},
		{17, "side", "property declaration"},
		{20, "q", "parameter declaration"},
		{20, "side", "property"},
		{20, "scale", "parameter"},
		{22, "Unit", "function declaration"},
		{24, "Color", "enum declaration"},
		{25, "Red", "enumMember declaration"},
		{29, "@", "decorator"},
		{29, "cli", "decorator"},
		{29, "Help", "decorator"},
		{30, "Port", "property declaration"},
		{33, "Celsius", "type declaration"},
		{35, "T", "typeParameter declaration"},
		{35, "a", "parameter declaration"},
		{37, "N", "typeParameter"},
		{39, "xs", "parameter declaration mutable"},
		{39, "Push", "method defaultLibrary"},
		{42, "list", "variable declaration"},
		{43, "grow", "function"},
		{43, "mut", "keyword"},
		{44, "Red", "enumMember"},
		{47, "fmt", "namespace"},
		{47, "Println", "function"},
		{47, "greeting", "variable readonly"},
		{47, "len", "function defaultLibrary"},
		{47, "true", "variable readonly defaultLibrary"},
		{54, "@", "decorator"},
		{54, "Range", "decorator"},
		{55, "Usage", "decorator"},
		{55, "Range", "decorator"},
		{62, "range", "keyword controlFlow"},
		{62, "f", "variable declaration"},
		{63, "type", "property"},
		{63, "name", "property"},
		{74, "x", "parameter declaration"},
		{74, "x", "parameter"},
	} {
		if !slices.Contains(got, want) {
			t.Errorf("no token %+v among %+v", want, onLine(got, want.line))
		}
	}

	params := protocol.SemanticTokensParams{TextDocument: protocol.TextDocumentIdentifier{URI: uri}}
	broken := strings.Replace(semanticProgram, "grow(mut list)", "grow(mut list", 1)
	n.change(uri, 2, broken)
	if m := n.call(protocol.MethodSemanticTokens, params); m.Error == nil || m.Error.Code != jsonrpc.ContentModified {
		t.Errorf("a file that does not parse: %s, %v, want ContentModified", m.Result, m.Error)
	}

	if n.refreshed() {
		t.Error("a refresh asked of an editor that does not take it")
	}

	n.change(uri, 3, semanticProgram)
	if again := n.semantic(t, uri, semanticProgram); !slices.Equal(again, got) {
		t.Errorf("the file fixed: %d tokens, want the %d of before", len(again), len(got))
	}

	none := protocol.SemanticTokensParams{TextDocument: protocol.TextDocumentIdentifier{URI: uriOf(n.path("other.snello"))}}
	var empty protocol.SemanticTokens
	n.decode(n.call(protocol.MethodSemanticTokens, none), &empty)
	if empty.Data == nil || len(empty.Data) != 0 {
		t.Errorf("a document no check holds: %+v, want no tokens", empty.Data)
	}

	n.shutdown()
}

// TestSemanticTokensBeside colours a file from the last check that
// typed it while a file beside it does not parse, answers
// ContentModified once it changes too, and asks an editor that takes it
// for every document's tokens again after each check, so that a name
// another file changes the meaning of is coloured anew.
func TestSemanticTokensBeside(t *testing.T) {
	const (
		helperFunc = "package main\n\nfunc helper() int { return 1 }\n\nfunc main() { use() }\n"
		helperVar  = "package main\n\nvar helper = 1\n\nfunc main() { use() }\n"
		user       = "package main\n\nfunc use() int { return helper() }\n"
		userVar    = "package main\n\nfunc use() int { return helper }\n"
	)

	dir := writeModule(t, map[string]string{"a.snello": helperFunc, "b.snello": user})
	caps := protocol.ClientCapabilities{Workspace: &protocol.WorkspaceClientCapabilities{SemanticTokens: &protocol.SemanticTokensWorkspaceClientCapabilities{RefreshSupport: true}}}
	n := navigateIn(t, caps, dir, "a.snello", "b.snello")
	a, b := uriOf(n.path("a.snello")), uriOf(n.path("b.snello"))
	helper := coloured{3, "helper", "function"}
	if got := n.semantic(t, b, user); !slices.Contains(got, helper) {
		t.Fatalf("b: %+v, want %+v", got, helper)
	}

	n.change(a, 2, strings.Replace(helperFunc, "return 1 }", "return 1", 1))
	if got := n.semantic(t, b, user); !slices.Contains(got, helper) {
		t.Errorf("b beside a file that does not parse: %+v, want its last colours", got)
	}

	if !n.refreshed() {
		t.Error("no refresh asked for after the check")
	}

	for _, uri := range []protocol.DocumentURI{a, b} {
		if uri == b {
			n.change(b, 2, user+"\n")
		}

		params := protocol.SemanticTokensParams{TextDocument: protocol.TextDocumentIdentifier{URI: uri}}
		if m := n.call(protocol.MethodSemanticTokens, params); m.Error == nil || m.Error.Code != jsonrpc.ContentModified {
			t.Errorf("%s while a does not parse: %s, %v, want ContentModified", uri, m.Result, m.Error)
		}
	}

	n.change(a, 3, helperVar)
	n.change(b, 3, userVar)
	if got := n.semantic(t, b, userVar); !slices.Contains(got, coloured{3, "helper", "variable readonly"}) {
		t.Errorf("b once a parses, helper a variable: %+v", got)
	}

	n.shutdown()
}

// refreshed reports whether the server asked for the tokens again among
// the messages kept while waiting for answers, and lets those requests
// go.
func (n *navigation) refreshed() bool {
	found := false
	n.pending = slices.DeleteFunc(n.pending, func(m *jsonrpc.Message) bool {
		asked := m.Method == protocol.MethodSemanticRefresh && m.ID != nil
		found = found || asked
		return asked
	})

	return found
}

// TestSemanticLegend announces the legend at the handshake, every type
// and modifier the tokens use named in it.
func TestSemanticLegend(t *testing.T) {
	c := startSession(t)
	got := c.initialize(protocol.ClientCapabilities{}).Capabilities.SemanticTokensProvider
	if got == nil || !got.Full || len(got.Legend.TokenTypes) != int(tokenNone) || len(got.Legend.TokenModifiers) != len(tokenModifierNames) {
		t.Fatalf("the legend: %+v", got)
	}

	c.shutdown()
}

// TestUniverseTokens gives every name the language declares a token, of
// the default library.
func TestUniverseTokens(t *testing.T) {
	for _, name := range types.Universe.Names() {
		obj := types.Universe.Lookup(name)
		kind, mods := objectToken(obj, false)
		if kind == tokenNone || mods&modifierDefaultLibrary == 0 {
			t.Errorf("%s, a %T: %s", name, obj, describe(kind, mods))
		}
	}
}

// TestKeywordTokens gives every keyword the scanner knows a keyword
// token, of control flow for one that directs it, read where no check
// has typed a name.
func TestKeywordTokens(t *testing.T) {
	words := token.Keywords()
	src := []byte(strings.Join(words, " "))
	file := token.NewFileSet().AddFile("keywords.snello", len(src))
	v := newView(nil)
	v.info = &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}, Types: map[ast.Expr]types.Type{}}
	v.syntax[file] = &ast.File{}
	got := decodeTokens(src, v.tokens(file, src, protocol.PositionEncodingUTF8), protocol.PositionEncodingUTF8)
	if len(got) != len(words) {
		t.Fatalf("%d tokens for %d keywords: %+v", len(got), len(words), got)
	}

	for i, c := range got {
		want := "keyword"
		if controlFlow[token.Lookup(words[i])] {
			want = "keyword controlFlow"
		}

		if c.text != words[i] || c.kind != want {
			t.Errorf("%q: %+v, want %s", words[i], c, want)
		}
	}
}

// TestTokenWriter counts a token's line and start from the one before
// it, in each encoding, past a character of two UTF-16 units.
func TestTokenWriter(t *testing.T) {
	src := []byte("a 𝄞 b\n\n  c")
	for _, tt := range []struct {
		enc  string
		want []uint32
	}{
		{protocol.PositionEncodingUTF8, []uint32{0, 0, 1, 10, 0, 0, 7, 1, 10, 0, 2, 2, 1, 10, 0}},
		{protocol.PositionEncodingUTF16, []uint32{0, 0, 1, 10, 0, 0, 5, 1, 10, 0, 2, 2, 1, 10, 0}},
	} {
		w := tokenWriter{src: src, enc: tt.enc}
		for _, offset := range []int{0, 7, 12} {
			w.add(offset, 1, tokenVariable, 0)
		}

		if !slices.Equal(w.data, tt.want) {
			t.Errorf("%s: %v, want %v", tt.enc, w.data, tt.want)
		}
	}
}

// BenchmarkSemanticTokens answers the tokens of the largest file of
// the standard library, encoding/json's, from the checkout, as an
// editor asks for them after each change, beside the check of its
// package that the change costs first: the answer is measured against
// the check every keystroke already pays.
func BenchmarkSemanticTokens(b *testing.B) {
	path, err := filepath.Abs(filepath.Join("..", "..", "std", "encoding", "json", "json.snello"))
	if err != nil {
		b.Fatal(err)
	}

	src, err := os.ReadFile(path)
	if err != nil {
		b.Fatal(err)
	}

	s := New(strings.NewReader(""), io.Discard, io.Discard)
	s.open(protocol.TextDocumentItem{URI: uriOf(path), Text: string(src)})
	b.Run("check", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			s.checkAll()
		}
	})

	params, err := json.Marshal(protocol.SemanticTokensParams{TextDocument: protocol.TextDocumentIdentifier{URI: uriOf(path)}})
	if err != nil {
		b.Fatal(err)
	}

	m := &jsonrpc.Message{ID: json.RawMessage("1"), Method: protocol.MethodSemanticTokens, Params: params}
	v := s.views[path]
	if v == nil || !v.typed(v.byPath[path]) {
		b.Fatal("the file is not checked")
	}

	b.Run("tokens", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			s.semanticTokens(m)
		}

		b.ReportMetric(float64(len(v.tokens(v.byPath[path], src, s.encoding))/5), "tokens")
	})
}

// semantic asks for the tokens of the document uri, whose text is src,
// and decodes them.
func (n *navigation) semantic(t *testing.T, uri protocol.DocumentURI, src string) []coloured {
	t.Helper()
	var tokens protocol.SemanticTokens
	n.decode(n.call(protocol.MethodSemanticTokens, protocol.SemanticTokensParams{TextDocument: protocol.TextDocumentIdentifier{URI: uri}}), &tokens)
	return decodeTokens([]byte(src), tokens.Data, protocol.PositionEncodingUTF16)
}

// decodeTokens reads the protocol's numbers back into tokens of src,
// each with its line, counted from 1, its text and its type and
// modifiers.
func decodeTokens(src []byte, data []uint32, enc string) []coloured {
	lines := strings.Split(string(src), "\n")
	var got []coloured
	line, char := uint32(0), uint32(0)
	for i := 0; i+5 <= len(data); i += 5 {
		if data[i] > 0 {
			char = 0
		}

		line += data[i]
		char += data[i+1]
		text := []byte(lines[line])
		start := byteOffset(text, char, enc)
		end := start + byteOffset(text[start:], data[i+2], enc)
		got = append(got, coloured{int(line) + 1, string(text[start:end]), describe(tokenKind(data[i+3]), tokenModifiers(data[i+4]))})
	}

	return got
}

// describe names a token's type and modifiers, as the legend does.
func describe(kind tokenKind, mods tokenModifiers) string {
	if kind >= tokenNone {
		return fmt.Sprintf("none(%d)", kind)
	}

	words := []string{tokenTypes[kind]}
	for i, name := range tokenModifierNames {
		if mods&(1<<i) != 0 {
			words = append(words, name)
		}
	}

	return strings.Join(words, " ")
}

// onLine returns the tokens of got on line.
func onLine(got []coloured, line int) []coloured {
	var on []coloured
	for _, c := range got {
		if c.line == line {
			on = append(on, c)
		}
	}

	return on
}
