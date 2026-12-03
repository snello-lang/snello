// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package spec reads the Snello Programming Language Specification,
// the Markdown files under _docs/spec: its examples, each with the
// marker that says how it is checked, and its grammar, which it holds
// together. Its tests hold the compiler to the specification: every
// example compiles, or is refused where it says, and the grammar names
// nothing it does not define.
package spec

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Start is the production every program is, the start of the grammar.
const Start = "SourceFile"

// The markers of the examples, which say how each is checked.
const (
	MarkerProgram    = "program"
	MarkerDecls      = "declarations"
	MarkerStatements = "statements"
	MarkerFragment   = "fragment"
)

// The languages of the fenced blocks the specification checks.
const (
	LangSnello  = "go"
	LangGrammar = "ebnf"
)

// fence opens and closes a block.
const fence = "```"

// The package a declarations or statements example is checked in, and
// the function a statements example is the body of.
const (
	examplePackage  = "package p\n\n"
	exampleFunction = "func example() {\n"
	exampleEnd      = "}\n"
)

var (
	markerPattern = regexp.MustCompile(`^<!-- spec: ([a-z]+) -->$`)
	errorPattern  = regexp.MustCompile(`// ERROR "(.*)"\s*$`)
)

// A Block is a fenced block of the specification: the file and the line
// its fence is on, its language, the marker on the line before it, ""
// for none, and its text.
type Block struct {
	File   string
	Line   int
	Lang   string
	Marker string
	Text   string
}

// Source returns the file an example is checked as, and the number of
// lines put before the example's first: a program as it is, the
// declarations in the package p, and the statements as the body of a
// function of it. It reports false for a marker that is none of these.
func (b Block) Source() (string, int, bool) {
	switch b.Marker {
	case MarkerProgram:
		return b.Text, 0, true
	case MarkerDecls:
		return examplePackage + b.Text, strings.Count(examplePackage, "\n"), true
	case MarkerStatements:
		return examplePackage + exampleFunction + b.Text + exampleEnd, strings.Count(examplePackage+exampleFunction, "\n"), true
	}

	return "", 0, false
}

// A Production is one production of the grammar: its name, the names
// its right side uses, and where it is defined.
type Production struct {
	Name  string
	Uses  []string
	Where string
}

// Blocks returns the fenced blocks of every file of the specification
// in dir, in the order of the files' names and then of their lines.
func Blocks(dir string) ([]Block, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.md"))
	if err != nil {
		return nil, err
	}

	if len(paths) == 0 {
		return nil, fmt.Errorf("no specification in %s", dir)
	}

	var blocks []Block
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}

		found, err := FileBlocks(filepath.Base(path), string(data))
		if err != nil {
			return nil, err
		}

		blocks = append(blocks, found...)
	}

	return blocks, nil
}

// FileBlocks returns the fenced blocks of one file of the
// specification, each with the marker on the line before its fence. A
// block that is not closed is an error.
func FileBlocks(name, text string) ([]Block, error) {
	var blocks []Block
	lines := strings.Split(text, "\n")
	marker := ""
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if m := markerPattern.FindStringSubmatch(line); m != nil {
			marker = m[1]
			continue
		}

		if !strings.HasPrefix(line, fence) {
			if strings.TrimSpace(line) != "" {
				marker = ""
			}

			continue
		}

		b := Block{File: name, Line: i + 1, Lang: strings.TrimPrefix(line, fence), Marker: marker}
		var body strings.Builder
		for i++; i < len(lines) && lines[i] != fence; i++ {
			body.WriteString(lines[i])
			body.WriteByte('\n')
		}

		if i >= len(lines) {
			return nil, fmt.Errorf("%s:%d: a block that is not closed", name, b.Line)
		}

		b.Text = body.String()
		blocks = append(blocks, b)
		marker = ""
	}

	return blocks, nil
}

// ErrorMarks returns the text each line of src marks with // ERROR, by
// line number from 1.
func ErrorMarks(src string) map[int]string {
	marks := map[int]string{}
	for i, line := range strings.Split(src, "\n") {
		if m := errorPattern.FindStringSubmatch(line); m != nil {
			marks[i+1] = m[1]
		}
	}

	return marks
}

// Grammar returns the productions of every grammar block, in order.
func Grammar(blocks []Block) ([]Production, error) {
	var productions []Production
	for _, b := range blocks {
		if b.Lang != LangGrammar {
			continue
		}

		found, err := ParseGrammar(b.Text)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %v", b.File, b.Line, err)
		}

		for i := range found {
			found[i].Where = fmt.Sprintf("%s:%d", b.File, b.Line)
		}

		productions = append(productions, found...)
	}

	return productions, nil
}

// GrammarProblems returns what keeps the productions from being one
// grammar: a name defined twice, a name used and not defined, and,
// once Start is defined, a production not reached from it.
func GrammarProblems(productions []Production) []string {
	var problems []string
	defined := map[string]Production{}
	for _, p := range productions {
		if before, ok := defined[p.Name]; ok {
			problems = append(problems, fmt.Sprintf("%s: %s is defined again; first at %s", p.Where, p.Name, before.Where))
			continue
		}

		defined[p.Name] = p
	}

	for _, p := range productions {
		for _, u := range p.Uses {
			if _, ok := defined[u]; !ok {
				problems = append(problems, fmt.Sprintf("%s: %s uses %s, which is not defined", p.Where, p.Name, u))
			}
		}
	}

	if _, ok := defined[Start]; !ok {
		return problems
	}

	reached := map[string]bool{}
	pending := []string{Start}
	for len(pending) > 0 {
		name := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if reached[name] {
			continue
		}

		reached[name] = true
		pending = append(pending, defined[name].Uses...)
	}

	var unreached []string
	for name, p := range defined {
		if !reached[name] {
			unreached = append(unreached, fmt.Sprintf("%s: %s is not reached from %s", p.Where, name, Start))
		}
	}

	slices.Sort(unreached)
	return append(problems, unreached...)
}

// ParseGrammar reads the productions of a grammar block, in the
// notation of the specification's first section, and returns each with
// the names it uses.
func ParseGrammar(text string) ([]Production, error) {
	tokens, err := grammarTokens(text)
	if err != nil {
		return nil, err
	}

	var productions []Production
	for i := 0; i < len(tokens); {
		if !isName(tokens[i]) || i+1 >= len(tokens) || tokens[i+1] != "=" {
			return nil, fmt.Errorf("a production starts with a name and =, not %q", tokens[i])
		}

		p := Production{Name: tokens[i]}
		depth := 0
		for i += 2; i < len(tokens) && (tokens[i] != "." || depth > 0); i++ {
			switch tok := tokens[i]; {
			case tok == "(" || tok == "[" || tok == "{":
				depth++
			case tok == ")" || tok == "]" || tok == "}":
				depth--
				if depth < 0 {
					return nil, fmt.Errorf("%s: %q closes nothing", p.Name, tok)
				}
			case isName(tok):
				p.Uses = append(p.Uses, tok)
			}
		}

		if i >= len(tokens) || depth != 0 {
			return nil, fmt.Errorf("%s does not end with . or leaves a group open", p.Name)
		}

		productions = append(productions, p)
		i++
	}

	return productions, nil
}

// grammarTokens splits a grammar block into names, quoted tokens, the
// notation's operators and the range's ellipsis, comments left out.
func grammarTokens(text string) ([]string, error) {
	var tokens []string
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n':
			i++
		case strings.HasPrefix(text[i:], "/*"):
			end := strings.Index(text[i+2:], "*/")
			if end < 0 {
				return nil, fmt.Errorf("a comment is not closed")
			}

			i += end + 4
		case c == '"' || c == '`':
			end := strings.IndexByte(text[i+1:], c)
			if end < 0 {
				return nil, fmt.Errorf("a token is not closed")
			}

			tokens = append(tokens, text[i:i+end+2])
			i += end + 2
		case strings.HasPrefix(text[i:], "…"):
			tokens = append(tokens, "…")
			i += len("…")
		case strings.IndexByte("=|()[]{}.", c) >= 0:
			tokens = append(tokens, string(c))
			i++
		case isNameByte(c):
			start := i
			for i < len(text) && isNameByte(text[i]) {
				i++
			}

			tokens = append(tokens, text[start:i])
		default:
			return nil, fmt.Errorf("%q is not in the notation", c)
		}
	}

	return tokens, nil
}

// isName reports whether a token is a production's name.
func isName(token string) bool {
	return token != "" && isNameByte(token[0])
}

// isNameByte reports whether c may be in a production's name.
func isNameByte(c byte) bool {
	return c == '_' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}
