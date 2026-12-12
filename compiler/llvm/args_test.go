// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/types"
)

// argsProgram is a program whose calls build a fmt.Args for a function
// that drops it and for one that passes it on to Printf.
const argsProgram = "package main\nimport (\n\t\"fmt\"\n)\n" +
	"func dropped(a fmt.Args) {}\n" +
	"func passed(a fmt.Args) { fmt.Printf(a) }\n" +
	"func main() {\n\tn := 3\n\ts := \"box\"\n\tdropped(\"%d items in %s|%5.2f\\n\", n, s, 2.5)\n\tpassed(\"%d\\n\", n)\n}\n"

// TestArgsValue reads the IR of a call that builds a fmt.Args: the
// format is a constant table of the module, the format first and the
// literal pieces after it, and the call lays out the pairs in its frame
// and calls the function, with no allocation and nothing of the format
// read when it runs; each argument's formatting function is written
// once, for its type and verb.
func TestArgsValue(t *testing.T) {
	out := emitSource(t, argsProgram)
	table := `[5 x %sn_string]`
	if !strings.Contains(out, "@.args.") || !strings.Contains(out, table) {
		t.Errorf("no constant table %s of the format and its pieces in the module", table)
	}

	for _, piece := range []string{`c"%d items in %s|%5.2f\0A\00"`, `c" items in \00"`, `c"|\00"`, `c"\0A\00"`} {
		if !strings.Contains(out, piece) {
			t.Errorf("no constant %s among the format's pieces", piece)
		}
	}

	main := irFunction(t, out, "sn_main")
	for _, absent := range []string{"@sn_alloc", "intText", "shortestText", "fixedText", "argsText"} {
		if strings.Contains(main, absent) {
			t.Errorf("main calls %s: a call that builds an Args allocates and formats nothing", absent)
		}
	}

	if got := strings.Count(out, "define internal %sn_string @sn_format_"); got != 3 {
		t.Errorf("%d formatting functions written, want 3: an int's %%d, a string's %%s and a float's %%5.2f, the int's once", got)
	}
}

// TestFormatLine checks a sink called with its format written at the
// call, whose text is written in place as Printf's always was, against
// one given an Args passed on, which fmt's argsText walks.
func TestFormatLine(t *testing.T) {
	out := emitSource(t, strings.Replace(argsProgram, "\tpassed(", "\tfmt.Printf(\"%d\\n\", n)\n\tpassed(", 1))
	if main := irFunction(t, out, "sn_main"); !strings.Contains(main, "intText") || strings.Contains(main, "argsText") {
		t.Error("main's Printf with its format is not written in place")
	}

	if passed := irFunction(t, out, "sn__passed"); !strings.Contains(passed, "argsText") {
		t.Error("passed's Printf of an Args passed on does not walk it with argsText")
	}
}

// TestPieceKey names the formatting functions by what of the verb the
// text depends on: two verbs that differ in their letter, a flag, the
// width or the precision get two functions.
func TestPieceKey(t *testing.T) {
	base := types.FormatPiece{Verb: 'd', Width: -1, Prec: -1}
	seen := map[string]bool{pieceKey(base): true}
	for _, p := range []types.FormatPiece{
		{Verb: 'x', Width: -1, Prec: -1},
		{Verb: 'd', Minus: true, Width: 5, Prec: -1},
		{Verb: 'd', Zero: true, Width: 5, Prec: -1},
		{Verb: 'd', Width: 5, Prec: -1},
		{Verb: 'd', Width: -1, Prec: 2},
		{Verb: 'v', Plus: true, Width: -1, Prec: -1},
	} {
		key := pieceKey(p)
		if seen[key] {
			t.Errorf("%+v has the key %s of another verb", p, key)
		}

		seen[key] = true
	}
}
