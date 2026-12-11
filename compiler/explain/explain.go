// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package explain writes the errors of a program for a person at a
// terminal: what is wrong in one sentence, the lines of the program it is
// about with each place marked, and what to write instead where the
// compiler knows it.
package explain

import (
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

const (
	margin    = "  "   // before every line of the program shown
	tabWidth  = "    " // a tab within a line, as wide as four spaces
	bar       = " | "  // between a line's number and the line
	mainMark  = "^"    // under the place of the error
	otherMark = "-"    // under each other place it names
	skipped   = "..."  // for lines between two that are shown

	fullFirst, fullLast       = 0xFF01, 0xFF60   // the full-width forms of letters
	pictureFirst, pictureLast = 0x1F300, 0x1FAFF // pictures, which take two columns
)

// wide are the scripts whose letters take two columns.
var wide = []*unicode.RangeTable{unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul}

// advice holds the English words that begin what an error says to write,
// its last clause: "xs is a ref []int; write mut xs". A last clause that
// begins otherwise says more of what is wrong.
var advice = map[string]bool{
	"build": true, "change": true, "clone": true, "convert": true, "defer": true, "give": true, "hold": true, "lend": true, "match": true,
	"name": true, "pass": true, "range": true, "spawn": true, "take": true, "test": true, "use": true, "write": true,
}

// A mark is a place of one line to show: where it begins and ends in the
// line, in bytes, and what is said of it.
type mark struct {
	line, from, to int
	main           bool
	text           string
}

// Write writes each error of err to w, with a blank line between two. read
// returns the source of a file an error names; an error whose source is
// not to be had is written as its sentence alone.
func Write(w io.Writer, err error, read func(name string) ([]byte, error)) error {
	list, ok := err.(scanner.ErrorList)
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
					lines = strings.Split(string(src), "\n")
				}

				sources[name] = lines
			}

			return lines
		})
	}

	_, failed := io.WriteString(w, b.String())
	return failed
}

// write writes one error, with lines giving those of a file.
func write(b *strings.Builder, e *scanner.Error, lines func(name string) []string) {
	head, fix := Say(e)
	label := ""
	var others []scanner.Mark
	if e.Detail != nil {
		label, others = e.Detail.Label, e.Detail.Marks
	}

	src := lines(e.Pos.Filename)
	if !shows(src, e.Pos) {
		put(b, e.Error(), "\n")
		return
	}

	put(b, e.Pos.String(), ": ", head, "\n\n")
	marks := []mark{markAt(src, e.Pos, true, label)}
	for _, o := range others {
		if o.Pos.Filename == e.Pos.Filename && shows(src, o.Pos) {
			marks = append(marks, markAt(src, o.Pos, false, o.Text))
		}
	}

	writeLines(b, src, marks)
	for _, o := range others { // of another file
		if o.Pos.Filename == e.Pos.Filename || !o.Pos.IsValid() {
			continue
		}

		there := lines(o.Pos.Filename)
		if !shows(there, o.Pos) {
			put(b, margin, "in ", o.Pos.String(), ": ", o.Text, "\n")
			continue
		}

		put(b, margin, "in ", filepath.Base(o.Pos.Filename), ":\n")
		writeLines(b, there, []mark{markAt(there, o.Pos, false, o.Text)})
	}

	switch {
	case strings.HasSuffix(fix, "?"): // a guess
		put(b, "\n", margin, fix, "\n")
	case fix != "":
		put(b, "\n", margin, "fix: ", fix, "\n")
	}

	put(b, "\n")
}

// shows reports whether src has the line of pos.
func shows(src []string, pos token.Position) bool {
	return pos.IsValid() && pos.Line >= 1 && pos.Line <= len(src)
}

// Say returns what is wrong in one sentence, for a reader who is shown the
// places, and what to write instead, or "".
func Say(e *scanner.Error) (head, fix string) {
	if e.Detail == nil {
		return advised(e.Msg)
	}

	if e.Detail.Head == "" {
		return e.Msg, e.Detail.Fix
	}

	return e.Detail.Head, e.Detail.Fix
}

// advised parts a message from what it says to write, its last clause when
// that begins as advice does.
func advised(msg string) (head, fix string) {
	i := strings.LastIndex(msg, "; ")
	if i < 0 {
		return msg, ""
	}

	fix = msg[i+len("; "):]
	first, _, _ := strings.Cut(fix, " ")
	if !advice[first] {
		return msg, ""
	}

	return msg[:i], fix
}

// markAt is the mark of the word at pos.
func markAt(src []string, pos token.Position, main bool, text string) mark {
	line := src[pos.Line-1]
	from := min(max(pos.Column-1, 0), len(line))
	return mark{pos.Line, from, wordEnd(line, from), main, text}
}

// wordEnd is where the word of line that begins at from ends: a name, with
// the fields after it, and after ref, mut and keep the name they are
// before; or the one character there.
func wordEnd(line string, from int) int {
	end := from
	for end < len(line) {
		r, size := utf8.DecodeRuneInString(line[end:])
		next := end + size
		if r == '.' && end > from && next < len(line) {
			following, _ := utf8.DecodeRuneInString(line[next:])
			if !inWord(following) {
				break
			}
		} else if !inWord(r) {
			break
		}

		end = next
	}

	switch line[from:end] {
	case token.REF.String(), token.MUT.String(), token.KEEP.String():
		if end+1 < len(line) && line[end] == ' ' {
			if after := wordEnd(line, end+1); after > end+2 || inWord(rune(line[end+1])) {
				return after
			}
		}
	case "":
		_, size := utf8.DecodeRuneInString(line[from:])
		return from + size
	}

	return end
}

func inWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// writeLines writes the lines the marks are on, in order, each with its
// marks under it, without the space they all begin with.
func writeLines(b *strings.Builder, src []string, marks []mark) {
	slices.SortStableFunc(marks, func(x, y mark) int {
		if x.line != y.line {
			return x.line - y.line
		}

		return y.from - x.from // the last first, so that what is said of one is not written over the next
	})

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
		for end < len(marks) && marks[end].line == m.line && marks[end].main == m.main && marks[end].text == m.text {
			end++
		}

		char := otherMark
		if m.main {
			char = mainMark
		}

		put(b, margin)
		fill(b, " ", width)
		put(b, bar)
		column := 0
		for _, n := range slices.Backward(marks[i:end]) {
			from := columns(line[indent:max(n.from, indent)])
			length := max(columns(line[n.from:n.to]), 1)
			fill(b, " ", from-column)
			fill(b, char, length)
			column = max(from, column) + length
		}

		if m.text != "" {
			put(b, " ", m.text)
		}

		put(b, "\n")
		i = end
	}
}

// put writes each of parts to b.
func put(b *strings.Builder, parts ...string) {
	for _, part := range parts {
		b.WriteString(part)
	}
}

// fill writes s to b n times, none for an n below one.
func fill(b *strings.Builder, s string, n int) {
	for range n {
		b.WriteString(s)
	}
}

// columns is how many columns of a terminal a part of a line takes: none
// for a mark written over the letter before it, two for a letter of the
// wide scripts, and one for any other.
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

// commonIndent is the space every line marked begins with.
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

// shown is a part of a line as a terminal shows it at any column.
func shown(s string) string { return strings.ReplaceAll(s, "\t", tabWidth) }
