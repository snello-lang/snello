// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package parser

import (
	"slices"

	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// The details of the syntax errors. The parser reports the first token
// that cannot follow the ones before it, which is often the one after the
// mistake. Once a file has failed to parse, the functions here read the
// line of each error again and look for mistakes they know: a word that is
// not part of the language, a bracket that is not closed, or another way
// of writing a declaration, a loop or a choice.

// miswords maps a word that begins no statement or declaration in Snello
// to what a person is told about it.
var miswords = map[string]misword{
	"while":    {"there is no while: every loop is a for", "write for", "for"},
	"loop":     {"there is no loop: every loop is a for", "write for", "for"},
	"let":      {"there is no let: a variable is made with :=", "write :=", ""},
	"fn":       {"a function begins with func", "write func", "func"},
	"fun":      {"a function begins with func", "write func", "func"},
	"def":      {"a function begins with func", "write func", "func"},
	"function": {"a function begins with func", "write func", "func"},
	"class":    {"there is no class: a struct holds the fields, and its methods are written after it", "write struct", "struct"},
	"elif":     {"another condition is written else if", "write else if", "else if"},
	"elsif":    {"another condition is written else if", "write else if", "else if"},
	"elseif":   {"another condition is written else if", "write else if", "else if"},
	"try":      {"there is no try: a function that may fail returns a Result, and ? passes its error on", "", ""},
	"throw":    {"there is no throw: a failure is a value, returned", "", ""},
	"raise":    {"there is no raise: a failure is a value, returned", "", ""},
}

// misjoined maps a word used between two conditions to the operator that
// joins them.
var misjoined = map[string]string{"and": token.LAND.String(), "or": token.LOR.String()}

// closers maps each opening bracket to the bracket that closes it.
var closers = [...]token.Kind{token.LPAREN: token.RPAREN, token.LBRACK: token.RBRACK, token.LBRACE: token.RBRACE}

// A misword is what a person is told about a word that is not part of the
// language.
type misword struct {
	head string // the headline
	say  string // what the fix does
	with string // the word to write instead, or "" when no single word replaces it
}

// A word is one token of a line.
type word struct {
	pos  token.Pos
	tok  token.Kind
	text string // its source text
}

// tell adds a Detail to each error whose line shows a mistake the parser
// knows. src is the text of the file.
func (p *Parser) tell(src []byte) {
	for _, e := range p.errors {
		if e.Detail != nil || !e.Pos.IsValid() {
			continue
		}

		line := p.lineOf(src, e.Pos)
		at := len(line) // the word the error is at, or past the last for one at the line's end
		for i, w := range line {
			if p.file.Offset(w.pos) >= e.Pos.Offset {
				at = i
				break
			}
		}

		for _, reads := range []func([]word, int) *scanner.Detail{p.misbegun, p.misranged, p.mischosen, p.misjoinedWords, p.missigned, p.unclosed} {
			if d := reads(line, at); d != nil {
				e.Detail = d
				break
			}
		}
	}
}

// lineOf returns the tokens of the line that contains pos.
func (p *Parser) lineOf(src []byte, pos token.Position) []word {
	from := pos.Offset - (pos.Column - 1)
	if from < 0 || from > len(src) {
		return nil
	}

	end := from
	for end < len(src) && src[end] != '\n' {
		end++
	}

	var s scanner.Scanner
	file := token.NewFile("", end-from)
	s.Init(file, src[from:end], func(token.Position, string) {})
	var line []word
	for {
		at, tok, lit := s.Scan()
		if tok == token.EOF || tok == token.SEMICOLON && lit == "\n" {
			return line
		}

		if lit == "" {
			lit = tok.String()
		}

		line = append(line, word{p.file.Pos(from + file.Offset(at)), tok, lit})
	}
}

// replace returns an edit that replaces the token w with the text with.
func (p *Parser) replace(w word, with string) scanner.Edit {
	return scanner.Edit{Pos: p.file.Position(w.pos), Old: w.text, New: with}
}

// insert returns an edit that writes text at pos.
func (p *Parser) insert(pos token.Pos, text string) scanner.Edit {
	return scanner.Edit{Pos: p.file.Position(pos), New: text}
}

// misbegun recognizes a line that begins with a word of miswords, possibly
// after a closing brace. Like the functions after it, it takes the tokens
// of the line and the index of the token the error is at, and returns nil
// when it does not recognize the mistake.
func (p *Parser) misbegun(line []word, at int) *scanner.Detail {
	first := 0
	if len(line) > 1 && line[0].tok == token.RBRACE { // } elif x {
		first = 1
	}

	if first >= len(line) || at > first+1 || line[first].tok != token.IDENT {
		return nil
	}

	w := line[first]
	m, ok := miswords[w.text]
	if !ok {
		return nil
	}

	d := &scanner.Detail{Head: m.head, Of: w.text, Advice: m.say}
	place := p.file.Position(w.pos)
	d.At = &place
	switch {
	case m.with != "":
		d.Fixes = []scanner.Fix{{Say: m.say, Edits: []scanner.Edit{p.replace(w, m.with)}}}
	case w.text == "let":
		d.Fixes = p.declared(line)
		d.Advice = "write name := value"
	default:
		d.Write = "return Err(...)"
		if w.text == "try" {
			d.Write = "value := mayFail()?"
		}
	}

	return d
}

// declared returns the fix for a line that declares a variable with let,
// such as let x = 1 or let mut x = 1. It returns nil for any other form.
func (p *Parser) declared(line []word) []scanner.Fix {
	name := 1
	if name < len(line) && line[name].tok == token.MUT {
		name++
	}

	if name+1 >= len(line) || line[name].tok != token.IDENT || line[name+1].tok != token.ASSIGN {
		return nil
	}

	var old string
	for _, w := range line[:name+2] {
		old += w.text + " "
	}

	return []scanner.Fix{{Say: "write :=", Edits: []scanner.Edit{{Pos: p.file.Position(line[0].pos), Old: old[:len(old)-1], New: line[name].text + " :="}}}}
}

// misranged recognizes for x in xs.
func (p *Parser) misranged(line []word, at int) *scanner.Detail {
	if at >= len(line) || line[at].text != "in" || len(line) == 0 || line[0].tok != token.FOR {
		return nil
	}

	return &scanner.Detail{
		Head: "a for goes over the values of something with := range", Of: "in", Advice: "write := range",
		Fixes: []scanner.Fix{{Say: "write := range", Edits: []scanner.Edit{p.replace(line[at], ":= range")}}},
	}
}

// mischosen recognizes a choice between two values written test ? a : b.
func (p *Parser) mischosen(line []word, at int) *scanner.Detail {
	mark, colon := -1, -1
	for i, w := range line {
		switch {
		case w.tok == token.QUESTION && mark < 0 && i < at+1:
			mark = i
		case w.tok == token.COLON && mark >= 0:
			colon = i
		}
	}

	if mark < 1 || colon < 0 || at != mark+1 {
		return nil
	}

	from := 0
	for i, w := range line[:mark] {
		switch w.tok {
		case token.DEFINE, token.ASSIGN, token.RETURN, token.COMMA, token.LPAREN:
			from = i + 1
		}
	}

	last := len(line) - 1
	for depth, i := 0, colon+1; i < len(line); i++ {
		switch line[i].tok {
		case token.LPAREN, token.LBRACK:
			depth++
		case token.RPAREN, token.RBRACK:
			depth--
		}

		if depth < 0 || depth == 0 && line[i].tok == token.COMMA {
			last = i - 1
			break
		}
	}

	place := p.file.Position(line[mark].pos)
	return &scanner.Detail{
		Head: "? does not choose between two values: if does", At: &place,
		Fixes: []scanner.Fix{{Say: "write if, which gives a value", Edits: []scanner.Edit{
			p.insert(line[from].pos, "if "), p.replace(line[mark], "{"), p.replace(line[colon], "} else {"),
			p.insert(line[last].pos+token.Pos(len(line[last].text)), " }"),
		}}},
		Advice: "write if test { ... } else { ... }",
	}
}

// misjoinedWords recognizes two conditions joined with a word of
// misjoined.
func (p *Parser) misjoinedWords(line []word, at int) *scanner.Detail {
	if at >= len(line) {
		return nil
	}

	with, ok := misjoined[line[at].text]
	if !ok {
		return nil
	}

	return &scanner.Detail{
		Head: "two conditions are joined with " + with, Of: line[at].text, Advice: "write " + with,
		Fixes: []scanner.Fix{{Say: "write " + with, Edits: []scanner.Edit{p.replace(line[at], with)}}},
	}
}

// missigned recognizes a function declaration with a colon between a
// parameter and its type, or an arrow before the result.
func (p *Parser) missigned(line []word, at int) *scanner.Detail {
	if at >= len(line) || len(line) == 0 || line[0].tok != token.FUNC || line[at].tok != token.COLON && line[at].tok != token.SUB {
		return nil
	}

	var edits []scanner.Edit
	depth := 0 // of the type parameters, whose bounds do follow a colon
	for i, w := range line[:len(line)-1] {
		next := line[i+1]
		arrow := w.tok == token.SUB && next.tok == token.GTR && i+2 < len(line)
		switch {
		case w.tok == token.LBRACE:
			return signed(edits)
		case arrow: // the space before it parts the result from the parameters
			result := line[i+2]
			edits = append(edits, scanner.Edit{Pos: p.file.Position(w.pos), Old: "->" + result.text, New: result.text})
		case w.tok == token.LSS:
			depth++
		case w.tok == token.GTR && (i == 0 || line[i-1].tok != token.SUB):
			depth--
		case w.tok == token.COLON && depth == 0:
			edits = append(edits, scanner.Edit{Pos: p.file.Position(w.pos), Old: ":" + next.text, New: " " + next.text})
		}
	}

	return signed(edits)
}

// unclosed recognizes a line on which a parenthesis or a bracket is opened
// and not closed.
func (p *Parser) unclosed(line []word, at int) *scanner.Detail {
	var open []word
	for _, w := range line[:at] {
		switch w.tok {
		case token.LPAREN, token.LBRACK, token.LBRACE:
			open = append(open, w)
		case token.RPAREN, token.RBRACK, token.RBRACE:
			if len(open) > 0 {
				open = open[:len(open)-1]
			}
		}
	}

	if len(open) == 0 {
		return nil
	}

	if at < len(line) {
		switch line[at].tok {
		case token.LBRACE, token.SEMICOLON, token.RPAREN, token.RBRACK, token.RBRACE:
		default:
			return nil // the line goes on inside the bracket, with another mistake
		}
	}

	w := open[len(open)-1]
	if w.tok == token.LBRACE { // a block goes on past its line
		return nil
	}

	end := line[len(line)-1].pos + token.Pos(len(line[len(line)-1].text))
	if at < len(line) {
		end = line[at-1].pos + token.Pos(len(line[at-1].text))
	}

	place := p.file.Position(w.pos)
	d := &scanner.Detail{Head: "this " + w.text + " is not closed", Label: "opened here", At: &place, Advice: "close it with " + closers[w.tok].String()}
	if !p.calculates(line[:at], w.pos) { // else it may close before an operator, for another result
		d.Fixes = []scanner.Fix{{Say: "close it", Edits: []scanner.Edit{p.insert(end, closers[w.tok].String())}}}
	}

	return d
}

// calculates reports whether an operator of two values follows from in
// line.
func (p *Parser) calculates(line []word, from token.Pos) bool {
	return slices.ContainsFunc(line, func(w word) bool { return w.pos > from && w.tok.Precedence() > token.LowestPrec })
}

// signed returns the detail of a function declaration that missigned
// recognized. edits remove the colons and the arrow.
func signed(edits []scanner.Edit) *scanner.Detail {
	return &scanner.Detail{
		Head:   "a parameter is its name and its type, and a result follows the parameters, with nothing between",
		Fixes:  []scanner.Fix{{Say: "write them side by side", Edits: edits}},
		Advice: "write func name(a int) int { ... }",
	}
}
