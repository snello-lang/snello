// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package format

import (
	"slices"
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// The groups of the imports, in the order they are printed: the
// standard library, the module's own packages and the dependencies the
// module file requires. Snello's libraries, which are not the standard
// library, take a group of their own between the first two once their
// path is decided.
const (
	groupStd = iota
	groupOwn
	groupRequired
	groups
)

// An importLine is one import as printed: its spec, the comments above
// it and the comment at its line's end.
type importLine struct {
	spec  *ast.ImportSpec
	path  string
	above []*ast.Comment
	end   *ast.Comment
}

// imports prints the file's imports: one alone as import "fmt", several
// as a block, a path a line, in their groups with a blank line between
// two, each group sorted by path, a comment staying with the import it
// was written on or above.
func (p *printer) imports(file *ast.File) {
	end := token.Pos(len(p.source) + 1 - p.file.Offset(0))
	if len(file.Decls) > 0 {
		end = file.Decls[0].Pos()
	}

	p.token(token.IMPORT, "import")
	lines := p.importLines(file.Imports)
	p.skipTo(end)
	if len(lines) == 1 && len(lines[0].above) == 0 {
		p.space()
		p.importSpec(lines[0])
		return
	}

	var grouped [groups][]importLine
	for _, l := range lines {
		g := p.group(l.path)
		grouped[g] = append(grouped[g], l)
	}

	p.space()
	p.output.WriteByte('(')
	p.indent++
	first := true
	for _, g := range grouped {
		slices.SortStableFunc(g, func(a, b importLine) int { return strings.Compare(a.path, b.path) })
		for i, l := range g {
			breaks := 1
			if i == 0 && !first {
				breaks = 2
			}

			first = false
			p.writeBreaks(breaks)
			for _, c := range l.above {
				p.text(c.Text, true)
				p.writeBreaks(1)
			}

			p.importSpec(l)
		}
	}

	p.indent--
	p.writeBreaks(1)
	p.text(")", false)
	if p.nextToken > 0 {
		p.lastLine = int(p.tokens[p.nextToken-1].line)
	}

	p.lastKind = token.RPAREN
}

// importLines returns the file's imports with the comments written
// above each and at each one's line's end: the comments inside the
// import block, or on an import's own line, taken, and those after the
// last import left to the declaration below.
func (p *printer) importLines(specs []*ast.ImportSpec) []importLine {
	lines := make([]importLine, len(specs))
	for i, s := range specs {
		path, err := strconv.Unquote(s.Path.Value)
		if err != nil {
			path = s.Path.Value
		}

		lines[i] = importLine{spec: s, path: path}
	}

	if len(specs) == 0 {
		return lines
	}

	limit := p.importsEnd(specs[len(specs)-1])
	lastLine := p.line(specs[len(specs)-1].Pos())
	for p.nextComment < len(p.comments) {
		comment := p.comments[p.nextComment]
		line := p.line(comment.Slash)
		if comment.Slash >= limit && line != lastLine {
			break
		}

		p.nextComment++
		before := -1 // the last import written before the comment
		for i, s := range specs {
			if s.Pos() < comment.Slash {
				before = i
			}
		}

		switch {
		case before >= 0 && p.line(specs[before].Pos()) == line:
			lines[before].end = comment // at the end of the line of the import before it
		case before+1 < len(specs):
			lines[before+1].above = append(lines[before+1].above, comment) // above the next import
		default:
			lines[before].above = append(lines[before].above, comment) // after the last import: kept, above it
		}
	}

	return lines
}

// importsEnd returns where the imports end: the ) that closes their
// block, or the last import's path when it stands alone.
func (p *printer) importsEnd(last *ast.ImportSpec) token.Pos {
	for i := p.nextToken; i < len(p.tokens); i++ {
		if p.tokens[i].pos < last.Path.Pos() {
			continue
		}

		if i+1 < len(p.tokens) && p.tokens[i+1].kind == token.RPAREN {
			return p.tokens[i+1].pos
		}

		return p.tokens[i].pos
	}

	return last.Path.Pos()
}

// importSpec prints one import line: its alias, its path and the
// comment at its end.
func (p *printer) importSpec(line importLine) {
	if line.spec.Name != nil {
		p.text(line.spec.Name.Name, false)
		p.output.WriteByte(' ')
	}

	p.text(line.spec.Path.Value, true)
	if line.end != nil {
		p.output.WriteByte(' ')
		p.text(line.end.Text, true)
	}
}

// group returns the group of the import path: a standard package, a
// dependency, whose first element is a name a require line gives, or a
// package of the module's own.
func (p *printer) group(path string) int {
	if p.options.IsStd != nil && p.options.IsStd(path) {
		return groupStd
	}

	first, _, _ := strings.Cut(path, "/")
	if slices.Contains(p.options.Requires, first) {
		return groupRequired
	}

	return groupOwn
}
