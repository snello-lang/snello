// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package explain writes the errors of a program for a person at a
// terminal. Each error has a headline, the lines of the program it is
// about, with each place underlined and described, the reason, and what
// to do: the corrected lines when a fix was proved, or the form to write
// when a part of it is the reader's to choose.
package explain

import (
	"bytes"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/snello-lang/snello/compiler/fix"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

const (
	margin     = "  "   // before every line of the program shown
	inFix      = "    " // before every line of a correction
	tabWidth   = "    " // a tab within a line, as wide as four spaces
	bar        = " | "  // between a line's number and the line
	mainMark   = "^"    // under the place of the error
	otherMark  = "-"    // under each other place it names
	newMark    = "+"    // under what a correction puts in
	skipped    = "..."  // for lines between two that are shown
	newline    = "\n"
	firstFix   = "fix: "
	nextFix    = "or:  "
	writeLabel = "write: "

	fullFirst, fullLast       = 0xFF01, 0xFF60   // the full-width forms of letters
	pictureFirst, pictureLast = 0x1F300, 0x1FAFF // pictures, which take two columns
)

// wide holds the scripts whose letters take two columns of a terminal.
var wide = []*unicode.RangeTable{unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul}

// advice holds the verbs that begin an instruction. A clause of a message
// that begins with one of them says what to do: "write mut xs".
var advice = map[string]bool{
	"assign": true, "bound": true, "build": true, "call": true, "change": true, "choose": true, "clone": true, "compute": true, "convert": true, "copy": true, "declare": true,
	"defer": true, "drop": true, "give": true, "hold": true, "keep": true, "leave": true, "lend": true, "list": true, "make": true, "match": true, "name": true,
	"pass": true, "print": true, "range": true, "read": true, "return": true, "send": true, "spawn": true, "store": true, "take": true, "test": true, "use": true, "write": true,
}

// A mark is a part of one line to underline.
type mark struct {
	line, from, to int    // the line, and the bytes of it to underline
	under          string // the character to underline with, or "" to show the line alone
	text           string // the note after the underline, or ""
}

// Write writes the errors of err to w, with a blank line after each. read
// returns the text of a file that an error names. When a file cannot be
// read, its errors are written in one line each.
func Write(w io.Writer, err error, read func(name string) ([]byte, error)) error {
	list, ok := scanner.Reported(err)
	if !ok {
		_, failed := io.WriteString(w, err.Error()+"\n")
		return failed
	}

	var b strings.Builder
	sources := map[string][]string{} // the lines of each file read
	for _, e := range list {
		write(&b, e, func(name string) []string {
			lines, known := sources[name]
			if !known {
				if src, err := read(name); err == nil {
					lines = strings.Split(string(src), newline)
				}

				sources[name] = lines
			}

			return lines
		}, read)
	}

	_, failed := io.WriteString(w, b.String())
	return failed
}

// Tell returns what a person is shown for e. That is its Detail, with Msg
// as the headline when it has none. When e has no Detail, Tell makes one
// from Msg, which is written as "headline: reason; instruction", where the
// reason and the instruction may be absent.
func Tell(e *scanner.Error) *scanner.Detail {
	if e.Detail != nil && e.Detail.Head != "" {
		return e.Detail
	}

	d := &scanner.Detail{}
	if e.Detail != nil {
		*d = *e.Detail
		d.Head = e.Msg
		return d
	}

	d.Head, d.Advice = advised(e.Msg)
	if i := reasonAt(d.Head); i > 0 && strings.Contains(d.Head[:i], " ") { // a single word before the colon is a name
		d.Head, d.Why = d.Head[:i], d.Head[i+len(": "):]
		if d.Advice == "" && advises(d.Why) {
			d.Why, d.Advice = "", d.Why
		}
	}

	return d
}

// Shown returns where e is shown, the place its Detail names or its own
// position, and the text its Detail says is there, which a mark
// underlines when it is written there. Tell keeps both as they are.
func Shown(e *scanner.Error) (place token.Position, of string) {
	switch {
	case e.Detail == nil:
		return e.Pos, ""
	case e.Detail.At == nil:
		return e.Pos, e.Detail.Of
	}

	return *e.Detail.At, e.Detail.Of
}

// Span returns the bytes of src that a mark at pos underlines, from and
// to: the text of when it is given and written there, the word at pos
// otherwise. ok is false when src has no line pos.
func Span(src []byte, pos token.Position, of string) (from, to int, ok bool) {
	if !pos.IsValid() || pos.Line < 1 {
		return 0, 0, false
	}

	start := pos.Offset - (pos.Column - 1) // the line's start, when the offset is of the line, which its count of lines before it proves
	if start < 0 || start > len(src) || start > 0 && src[start-1] != newline[0] || bytes.Count(src[:start], []byte(newline)) != pos.Line-1 {
		start = 0
		for line := 1; line < pos.Line; line++ {
			i := bytes.IndexByte(src[start:], newline[0])
			if i < 0 {
				return 0, 0, false
			}

			start += i + 1
		}
	}

	end := len(src)
	if i := bytes.IndexByte(src[start:], newline[0]); i >= 0 {
		end = start + i
	}

	from, to = underline(src[start:end], pos.Column-1, of)
	return start + from, start + to, true
}

// write writes one error. lines returns the lines of a file, and read
// returns its text.
func write(b *strings.Builder, e *scanner.Error, lines func(name string) []string, read func(name string) ([]byte, error)) {
	d := Tell(e)
	pos, _ := Shown(e)
	src := lines(e.Pos.Filename)
	if !shows(src, pos) {
		put(b, e.Error(), newline)
		return
	}

	put(b, pos.String(), ": ", d.Head, "\n\n")
	marks := []mark{markAt(src, pos, d.Of, mainMark, d.Label)}
	for _, o := range d.Marks {
		if o.Pos.Filename == e.Pos.Filename && shows(src, o.Pos) {
			marks = append(marks, markAt(src, o.Pos, o.Of, otherMark, o.Text))
		}
	}

	writeLines(b, margin, src, marks)
	for _, o := range d.Marks { // of another file
		if o.Pos.Filename == e.Pos.Filename || !o.Pos.IsValid() {
			continue
		}

		there := lines(o.Pos.Filename)
		if !shows(there, o.Pos) {
			put(b, margin, "in ", o.Pos.String(), ": ", o.Text, newline)
			continue
		}

		put(b, margin, "in ", filepath.Base(o.Pos.Filename), ":\n")
		writeLines(b, margin, there, []mark{markAt(there, o.Pos, o.Of, otherMark, o.Text)})
	}

	if d.Why != "" {
		put(b, newline, margin, "why: ", d.Why, newline)
	}

	label := firstFix
	for i := range d.Fixes {
		if d.Fixes[i].Proved && writeFix(b, &d.Fixes[i], label, e.Pos.Filename, read) {
			label = nextFix
		}
	}

	if d.Write != "" {
		put(b, newline, margin, writeLabel, strings.ReplaceAll(d.Write, newline, newline+margin+strings.Repeat(" ", len(writeLabel))), newline)
	}

	if d.Advice != "" && label == firstFix { // a proved fix says it better
		put(b, newline, margin, d.Advice, newline)
	}

	put(b, newline)
}

// writeFix writes a fix: label and what the fix does, then the lines it
// changes, as they are with the fix applied, with the new text underlined.
// file is the file of the error; lines of other files are written under
// the file's name. It writes nothing and returns false when the fix cannot
// be applied.
func writeFix(b *strings.Builder, f *scanner.Fix, label, file string, read func(name string) ([]byte, error)) bool {
	var names []string
	for _, e := range f.Edits {
		if !slices.Contains(names, e.Pos.Filename) {
			names = append(names, e.Pos.Filename)
		}
	}

	var lines strings.Builder
	for _, name := range names {
		src, err := read(name)
		if err != nil {
			return false
		}

		out, spans, ok := fix.Apply(src, name, f.Edits)
		if !ok {
			return false
		}

		if name != file {
			put(&lines, inFix, "in ", filepath.Base(name), ":\n")
		}

		writeLines(&lines, inFix, strings.Split(string(out), newline), marksOf(out, spans))
	}

	put(b, newline, margin, label, f.Say, newline, lines.String())
	return true
}

// marksOf returns the marks that underline spans in text, one for each
// line of a span, without the indentation.
func marksOf(text []byte, spans []fix.Span) []mark {
	var marks []mark
	for _, s := range spans {
		line := 1 + strings.Count(string(text[:s.From]), newline)
		from := s.From - (strings.LastIndex(string(text[:s.From]), newline) + 1)
		for i, part := range strings.Split(string(text[s.From:s.To]), newline) {
			if i > 0 {
				from = 0
			}

			space := len(part) - len(strings.TrimLeft(part, " \t"))
			from, part = from+space, part[space:]

			switch {
			case part != "":
				marks = append(marks, mark{line: line + i, from: from, to: from + len(part), under: newMark})
			case s.From == s.To: // text was only removed: the line is shown with nothing underlined
				marks = append(marks, mark{line: line + i, from: from, to: from})
			}
		}
	}

	return marks
}

// shows reports whether src contains the line of pos.
func shows(src []string, pos token.Position) bool {
	return pos.IsValid() && pos.Line >= 1 && pos.Line <= len(src)
}

// advised splits a message at its last semicolon when the clause after it
// is an instruction. Otherwise it returns the whole message and "".
func advised(msg string) (head, fix string) {
	i := strings.LastIndex(msg, "; ")
	if i < 0 {
		return msg, ""
	}

	fix = msg[i+len("; "):]
	if !advises(fix) {
		return msg, ""
	}

	return msg[:i], fix
}

// markAt returns the mark at pos. It covers the text of, when the line
// contains it there, and the word at pos otherwise. under is the character
// to underline with, and text is the note.
func markAt(src []string, pos token.Position, of, under, text string) mark {
	from, to := underline([]byte(src[pos.Line-1]), pos.Column-1, of)
	return mark{pos.Line, from, to, under, text}
}

// underline returns the bytes of line a mark at from underlines: the
// text of when it is given and written there, the word at from
// otherwise.
func underline(line []byte, from int, of string) (int, int) {
	from = min(max(from, 0), len(line))
	to := wordEnd(line, from)
	if of != "" {
		if s, ok := fix.Extent(line, from, of); ok {
			to = s.To
		}
	}

	return from, to
}

// wordEnd returns the end of the word that begins at from: a name with the
// fields after it, u.name, or a single character that is not in a name.
// After ref, mut or keep, the name that follows is included.
func wordEnd(line []byte, from int) int {
	end := from
	for end < len(line) {
		r, size := utf8.DecodeRune(line[end:])
		next := end + size
		if r == '.' && end > from && next < len(line) {
			following, _ := utf8.DecodeRune(line[next:])
			if !inWord(following) {
				break
			}
		} else if !inWord(r) {
			break
		}

		end = next
	}

	switch string(line[from:end]) {
	case token.REF.String(), token.MUT.String(), token.KEEP.String():
		if end+1 < len(line) && line[end] == ' ' {
			if after := wordEnd(line, end+1); after > end+2 || inWord(rune(line[end+1])) {
				return after
			}
		}
	case "":
		_, size := utf8.DecodeRune(line[from:])
		return from + size
	}

	return end
}

func inWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// writeLines writes the lines of src that have marks, in order, each with
// its marks under it. The indentation that the lines share is removed, and
// margin is written before each line.
func writeLines(b *strings.Builder, margin string, src []string, marks []mark) {
	slices.SortStableFunc(marks, func(x, y mark) int {
		if x.line != y.line {
			return x.line - y.line
		}

		return y.from - x.from // the last first, so that what is said of one is not written over the next
	})

	for i := len(marks) - 1; i > 0; i-- {
		between := marks[i].line - 1
		if between-1 != marks[i-1].line {
			continue
		}

		if code := strings.TrimLeft(src[between-1], " \t"); code != "" { // the line takes as much room as the dots for it
			at := len(src[between-1]) - len(code)
			marks = slices.Insert(marks, i, mark{line: between, from: at, to: at})
		}
	}

	indent := len(commonIndent(src, marks))
	width := len(strconv.Itoa(marks[len(marks)-1].line))
	for i := 0; i < len(marks); {
		m := marks[i]
		line := src[m.line-1]
		if i == 0 || marks[i-1].line != m.line {
			if i > 0 && m.line > marks[i-1].line+1 {
				put(b, margin)
				fill(b, " ", width)
				put(b, " ", skipped, "\n")
			}

			number := strconv.Itoa(m.line)
			put(b, margin)
			fill(b, " ", width-len(number))
			put(b, number, bar, strings.TrimRight(shown(line[indent:]), " \r"), "\n")
		}

		end := i + 1 // the marks of the line that say what m does
		for end < len(marks) && marks[end].line == m.line && marks[end].under == m.under && marks[end].text == m.text {
			end++
		}

		if m.under == "" {
			i = end
			continue
		}

		put(b, margin)
		fill(b, " ", width)
		put(b, bar)
		column := 0
		for _, n := range slices.Backward(marks[i:end]) {
			from := columns(line[indent:max(n.from, indent)])
			length := max(columns(line[n.from:n.to]), 1)
			fill(b, " ", from-column)
			fill(b, m.under, length)
			column = max(from, column) + length
		}

		if m.text != "" {
			put(b, " ", m.text)
		}

		put(b, "\n")
		i = end
	}
}

// put writes parts to b.
func put(b *strings.Builder, parts ...string) {
	for _, part := range parts {
		b.WriteString(part)
	}
}

// fill writes s to b n times, or not at all when n is less than one.
func fill(b *strings.Builder, s string, n int) {
	for range n {
		b.WriteString(s)
	}
}

// columns returns how many columns of a terminal s takes. A combining mark
// takes none, and a letter of a wide script takes two.
func columns(s string) int {
	n := 0
	for _, r := range shown(s) {
		switch {
		case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		case unicode.In(r, wide...) || r >= fullFirst && r <= fullLast || r >= pictureFirst && r <= pictureLast:
			n += 2
		default:
			n++
		}
	}

	return n
}

// commonIndent returns the indentation that all the marked lines share.
func commonIndent(src []string, marks []mark) string {
	common := ""
	for i, m := range marks {
		line := src[m.line-1]
		space := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		space = space[:min(len(space), m.from)]
		if i == 0 {
			common = space
		}

		for !strings.HasPrefix(space, common) {
			common = common[:len(common)-1]
		}
	}

	return common
}

// shown returns s with each tab replaced by tabWidth, so that it takes the
// same room at any column.
func shown(s string) string { return strings.ReplaceAll(s, "\t", tabWidth) }

// reasonAt returns the index of the colon before the reason in msg, or -1
// when there is none. A colon inside quotes or brackets is part of the
// program's text, and is skipped.
func reasonAt(msg string) int {
	depth := 0
	var quote byte
	for i := 0; i+1 < len(msg); i++ {
		switch c := msg[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '`':
			quote = c
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			depth--
		case c == ':' && msg[i+1] == ' ' && depth == 0:
			return i
		}
	}

	return -1
}

// advises reports whether clause is an instruction: it begins with a word
// of advice. "keep is a word of the language" is not one.
func advises(clause string) bool {
	first, rest, _ := strings.Cut(clause, " ")
	return advice[first] && !strings.HasPrefix(rest, "is ")
}
