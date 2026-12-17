// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package format

import (
	"bytes"
	"slices"
	"strings"
	"sync"
	"text/tabwriter"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// The printer's constants.
const (
	// The bytes the printer writes for the tab writer: a level of
	// indentation, which the writer writes as a tab; a cell's end, which
	// aligns what follows in a column with the lines around it and is
	// dropped where every line leaves its cell empty, a vertical tab
	// being the writer's soft end of a cell; and the escape that
	// brackets a literal's or a comment's text, whose tabs and trailing
	// spaces are its own.
	indentCell = '\t'
	cell       = '\v'
	escape     = tabwriter.Escape

	// The tab writer's settings: tabs for the indentation, a space
	// between columns, and a column every line of which is empty
	// dropped.
	tabWidth   = 8
	cellGap    = 1
	padding    = ' '
	writerMode = tabwriter.DiscardEmptyColumns | tabwriter.TabIndent

	// lookahead is how many source tokens the printer passes over to
	// find the one it prints: the tokens the tree keeps no node for, a
	// comma or a semicolon, lie between.
	lookahead = 8

	// bytesPerToken is about how many bytes of source a token takes,
	// which the list of a file's tokens is made for, and outputGrowth
	// how much more than its source a file's output is made room for.
	bytesPerToken = 4
	outputGrowth  = 8
)

// newline is a line break, which the lines of the tokens are counted by,
// and pool the printers' buffers, each a formatted file left.
var (
	newline = []byte{'\n'}
	pool    = sync.Pool{New: func() any { return new(buffers) }}
)

// A srcToken is one token of the source as the scanner read it, with
// its line, the semicolons the scanner put at a line's end left out. A
// name's or a literal's text, which the printer matches as well as the
// kind, is the size bytes of the source at the token's offset, as the
// scanner reads every literal.
type srcToken struct {
	pos  token.Pos
	kind token.Kind
	line int32
	size int32
}

// The buffers a printer fills as it writes a file: the source's tokens,
// the file's comments and the text written, before the tab writer
// aligns it. A file formatted leaves them to the next, through a pool,
// so that formatting many files makes them about once.
type buffers struct {
	tokens   []srcToken
	comments []*ast.Comment
	output   bytes.Buffer
}

// A printer writes a tree as text, the source's tokens walked beside it
// so that every token printed has the position it was read at: a
// comment is placed by it, and the line breaks and blank lines an
// author wrote are read from it.
type printer struct {
	*buffers
	file        *token.File
	source      []byte
	base        int // the position of the source's first byte
	nextToken   int // the first source token not yet printed
	nextComment int // the first comment not yet printed
	attrs       map[ast.Node][]*ast.Attr
	options     Options

	indent    int
	lastLine  int // the source line of the last token or comment printed
	lastKind  token.Kind
	lineStart bool // nothing written on the line yet
	minBreaks int  // the line breaks asked for before the next token: at least
	maxBreaks int  // and at most, as the source has them between
	halfShift bool // the first > of a >> the source has as one token is printed
	blank     bool // a space asked for before the next token, if it goes on the line
	continued bool // the part being printed went on to another line, a step deeper
	lineDepth int  // the indentation of the line being written
}

// A part is what a printer keeps of the code around a part it begins: its
// indentation, and whether it had gone on to another line.
type part struct {
	indent    int
	continued bool
}

// printFile writes tree, read from source, formatted, and, when that
// changes the text, returns the places of its comments among the
// source's tokens, which the check of the program holds the formatted
// text's to.
func printFile(tree *ast.File, file *token.File, source []byte, options Options) ([]byte, []placedComment, error) {
	reused := pool.Get().(*buffers)
	defer release(reused)
	p := &printer{buffers: reused, file: file, source: source, base: -file.Offset(0), attrs: tree.Attrs, options: options, lineStart: true}
	p.tokens = scanTokens(source, p.tokens[:0])
	p.output.Grow(len(source) + len(source)/outputGrowth)
	if tree.Docs != nil {
		for _, g := range tree.Docs.Groups {
			p.comments = append(p.comments, g.List...)
		}
	}

	p.fileNode(tree)
	p.flushComments(token.Pos(len(source) + 1 - file.Offset(0))) // past the last byte: the file's base, Offset(0) negated, and its length
	p.lines(1, 1)
	p.writeBreaks(1)
	out, err := layout(p.output.Bytes())
	if err != nil || bytes.Equal(out, source) {
		return out, nil, err
	}

	return out, placeComments(p.comments, lastImport(tree), p.sourceTokens), nil
}

// sourceTokens yields the position and the kind of each of the source's
// tokens, the semicolons a line's end puts in left out.
func (p *printer) sourceTokens(yield func(token.Pos, token.Kind) bool) {
	for _, t := range p.tokens {
		if !yield(t.pos, t.kind) {
			return
		}
	}
}

// release gives reused back to the pool, emptied, without the comments it
// held, so that it keeps no tree alive.
func release(reused *buffers) {
	clear(reused.comments)
	reused.comments = reused.comments[:0]
	reused.output.Reset()
	pool.Put(reused)
}

// scanTokens appends source's tokens with their lines to tokens, on a
// file of its own at the base a parse gives a file of its own, so that
// the positions are the tree's. Each token's line is counted from the
// last one's, the source read once, and tokens is grown once for about
// the tokens a source of its length holds.
func scanTokens(source []byte, tokens []srcToken) []srcToken {
	file := token.NewFileSet().AddFile("", len(source))
	base := -file.Offset(0)
	var s scanner.Scanner
	s.Init(file, source, nil)
	tokens = slices.Grow(tokens, len(source)/bytesPerToken)
	line, counted := 1, 0 // the line of the byte counted up to
	for {
		pos, kind, lit := s.Scan()
		if kind == token.EOF {
			break
		}

		if kind == token.SEMICOLON && lit == "\n" {
			continue
		}

		size := 0
		if hasText(kind) {
			size = len(lit)
		}

		offset := int(pos) - base
		line += bytes.Count(source[counted:offset], newline)
		counted = offset
		tokens = append(tokens, srcToken{pos: pos, kind: kind, line: int32(line), size: int32(size)})
	}

	return tokens
}

// hasText reports whether a token of kind is matched by its text too:
// a name or a literal, one of which may lie a few tokens ahead of
// another the printer looks for.
func hasText(kind token.Kind) bool {
	switch kind {
	case token.IDENT, token.INT, token.FLOAT, token.CHAR, token.STRING:
		return true
	}

	return false
}

// line returns the source line of pos.
func (p *printer) line(pos token.Pos) int { return p.file.Position(pos).Line }

// find returns the index of the next source token of kind, and of text
// for a name or a literal, within the lookahead, or -1 when it is not
// there: a token the printer adds, a trailing comma, has none. A > is
// found in the >> that closes two lists of type arguments.
func (p *printer) find(kind token.Kind, text string) int {
	for i := p.nextToken; i < len(p.tokens) && i < p.nextToken+lookahead; i++ {
		t := p.tokens[i]
		if t.kind == kind && (!hasText(kind) || p.written(t, text)) || kind == token.GTR && t.kind == token.SHR {
			return i
		}
	}

	return -1
}

// written reports whether t, a name or a literal, is text in the source,
// compared where it lies without a copy.
func (p *printer) written(sourceToken srcToken, text string) bool {
	offset := int(sourceToken.pos) - p.base
	return string(p.source[offset:offset+int(sourceToken.size)]) == text
}

// peekLine returns the source line of the next source token of kind,
// or 0 when there is none within the lookahead.
func (p *printer) peekLine(kind token.Kind) int {
	if i := p.find(kind, ""); i >= 0 {
		return int(p.tokens[i].line)
	}

	return 0
}

// skipTo moves the walk of the source's tokens to the first at or
// after pos, for a part of the file the printer writes in an order of
// its own, the imports.
func (p *printer) skipTo(pos token.Pos) {
	for p.nextToken < len(p.tokens) && p.tokens[p.nextToken].pos < pos {
		p.nextToken++
	}
}

// lines asks for at least min and at most max line breaks before the
// next token, as many as the source has between it and the last token
// printed within those bounds.
func (p *printer) lines(atLeast, atMost int) {
	p.minBreaks, p.maxBreaks = atLeast, atMost
}

// begin begins a part of the code that goes on to another line on its own:
// a statement, the head of one that has a block, a member of a list. The
// lines it goes on to are one step deeper than where it begins, however
// many they are. The caller gives the result to end.
func (p *printer) begin() part {
	outer := part{indent: p.indent, continued: p.continued}
	p.continued = false
	return outer
}

// end ends the part begun when begin returned outer.
func (p *printer) end(outer part) {
	p.indent, p.continued = outer.indent, outer.continued
}

// keepBreak asks for a line break before the next token, at pos on line,
// when its author wrote one and the layout has none of its own there: the
// part being printed goes on to another line, a step deeper.
func (p *printer) keepBreak(pos token.Pos, line int) {
	if p.maxBreaks > 0 || p.lastLine == 0 || !p.breaksBefore(pos, line) {
		return
	}

	if !p.continued {
		p.continued = true
		p.indent++
	}

	p.lines(1, 1)
}

// breaksBefore reports whether there is a line break between the last token
// printed and pos, on line. The lines inside a comment are no break.
func (p *printer) breaksBefore(pos token.Pos, line int) bool {
	last := p.lastLine
	for _, c := range p.comments[p.nextComment:] {
		if c.Slash > pos || p.line(c.Slash) != last {
			break
		}

		last += strings.Count(c.Text, "\n")
	}

	return line > last
}

// token prints the token kind as text, at the position of the source
// token it is: the comments before it are printed first, then the line
// breaks asked for, or the one its author wrote. A token the source does
// not have, which the printer adds, is printed where the printer is.
func (p *printer) token(kind token.Kind, text string) {
	pos := token.NoPos
	line := 0
	if i := p.find(kind, text); i >= 0 {
		pos, line = p.tokens[i].pos, int(p.tokens[i].line)
		switch {
		case p.tokens[i].kind == token.SHR && !p.halfShift:
			p.halfShift = true // the second > takes the token
		default:
			p.halfShift = false
			p.nextToken = i + 1
		}
	}

	if pos.IsValid() {
		p.keepBreak(pos, line)
		p.flushComments(pos)
	}

	n := p.minBreaks
	if line > 0 && p.lastLine > 0 {
		n = clamp(line-p.lastLine, p.minBreaks, p.maxBreaks)
	}

	p.writeBreaks(n)
	p.minBreaks, p.maxBreaks = 0, 0
	p.text(text, kind == token.STRING || kind == token.CHAR)
	if line > 0 {
		p.lastLine = line + strings.Count(text, "\n")
	}

	p.lastKind = kind
}

// synthetic prints a token the source does not have, a trailing comma
// a list broken over lines needs.
func (p *printer) synthetic(text string) {
	p.writeBreaks(p.minBreaks)
	p.minBreaks, p.maxBreaks = 0, 0
	p.text(text, false)
}

// space asks for one space between two tokens on one line. None is printed
// when the second begins a line, nor after a cell's end, which the tab
// writer pads.
func (p *printer) space() { p.blank = true }

// cellEnded reports whether the last byte written ends a cell, after
// which the tab writer pads the column and a space would add to it.
func (p *printer) cellEnded() bool {
	written := p.output.Bytes()
	return len(written) > 0 && written[len(written)-1] == cell
}

// sep ends a cell: what follows aligns in a column with the lines
// around it that end a cell in the same place.
func (p *printer) sep() {
	p.blank = false
	p.output.WriteByte(cell)
}

// text writes s at the printer's place; a literal's or a comment's
// text is escaped, so that its tabs and spaces are its own.
func (p *printer) text(text string, literal bool) {
	switch {
	case p.lineStart:
		p.writeIndent()
	case p.blank && !p.cellEnded():
		p.output.WriteByte(' ')
	}

	p.blank = false
	if literal || strings.ContainsAny(text, "\t\n") {
		p.output.WriteByte(escape)
		p.output.WriteString(text)
		p.output.WriteByte(escape)
	} else {
		p.output.WriteString(text)
	}

	p.lineStart = false
}

// writeIndent writes the indentation of a new line, a cell per level,
// which the tab writer writes as a tab.
func (p *printer) writeIndent() {
	p.lineDepth = p.indent
	for range p.indent {
		p.output.WriteByte(indentCell)
	}
}

// writeBreaks ends the line n times, one blank line at most and none
// at the start of the file. A line whose indentation differs from the
// next one's ends with a form feed, which closes the columns, so that a
// comment at the end of a line does not push the deeper line after it
// out to its column.
func (p *printer) writeBreaks(count int) {
	if p.output.Len() == 0 {
		return
	}

	count = min(count, 2)
	for i := range count {
		if i == 0 && p.indent != p.lineDepth {
			p.output.WriteByte('\f')
			continue
		}

		p.output.WriteByte('\n')
	}

	if count > 0 {
		p.lineStart = true
	}
}

// flushComments prints every comment written before pos: one on the
// line of the last token printed stays at the end of that line, after
// a cell so that the comments of lines that follow align; any other
// takes a line of its own, a blank line before it kept, none kept after
// an opening bracket. A // comment ends its line, so the token after it
// goes on the next.
func (p *printer) flushComments(pos token.Pos) {
	for p.nextComment < len(p.comments) && p.comments[p.nextComment].Slash < pos {
		c := p.comments[p.nextComment]
		p.nextComment++
		line := p.line(c.Slash)
		lineComment := strings.HasPrefix(c.Text, "//")
		if line == p.lastLine && !p.lineStart {
			if lineComment {
				if !p.cellEnded() {
					p.sep()
				}
			} else {
				p.space()
			}
		} else {
			n := clamp(line-p.lastLine, max(p.minBreaks, 1), 2)
			if opens(p.lastKind) {
				n = 1
			}

			p.writeBreaks(n)
			p.minBreaks = 0
		}

		p.text(commentText(c.Text), true)
		p.lastLine = line + strings.Count(c.Text, "\n")
		p.lastKind = token.COMMENT
		if lineComment {
			if p.maxBreaks == 0 {
				p.maxBreaks = 2 // after the comments at the head of the file, a blank line is kept
			}

			p.minBreaks = max(p.minBreaks, 1)
		} else {
			p.space()
		}
	}
}

// opens reports whether kind opens a bracket, after which no blank
// line is printed.
func opens(kind token.Kind) bool {
	return kind == token.LBRACE || kind == token.LPAREN || kind == token.LBRACK
}

// clamp returns value within [low, high].
func clamp(count, low, high int) int {
	return max(low, min(count, high))
}

// layout aligns the printer's cells in columns and writes the result as
// the formatted file: the escapes taken out, the spaces at a line's end
// trimmed outside a literal or a comment.
func layout(raw []byte) ([]byte, error) {
	var aligned bytes.Buffer
	aligned.Grow(len(raw) + len(raw)/outputGrowth)
	w := tabwriter.NewWriter(&aligned, 0, tabWidth, cellGap, padding, writerMode)
	if _, err := w.Write(raw); err != nil {
		return nil, err
	}

	if err := w.Flush(); err != nil {
		return nil, err
	}

	return trim(aligned.Bytes()), nil
}

// trim takes the escapes out of text and the spaces and tabs at the end of
// each line, keeping those inside escaped text, a raw string's lines or
// a comment's.
func trim(text []byte) []byte {
	out := text[:0] // written over in place: what is kept never runs ahead of what is read
	escaped := false
	blanks := 0 // spaces and tabs written outside escaped text, held until the line goes on
	for _, c := range text {
		switch {
		case c == escape:
			escaped = !escaped
			blanks = 0
			continue
		case escaped:
			out = append(out, c)
			blanks = 0
			continue
		case c == ' ' || c == '\t':
			blanks++
			out = append(out, c)
			continue
		case c == '\n':
			out = out[:len(out)-blanks]
		}

		blanks = 0
		out = append(out, c)
	}

	return out[:len(out)-blanks]
}
