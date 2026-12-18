// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package fix

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/scanner"
)

// A rule is an error that the check of a test reports for every program
// that contains text, at the place of text.
type rule struct {
	text  string
	stage scanner.Stage
}

// TestProve keeps a fix that removes its error. It drops one that leaves
// the error, that causes another on its own line, or that causes one of an
// earlier stage. It tries the second fix when the first fails, and keeps
// at most two. With two errors, each fix is judged alone, even when the
// other error's fix would remove both errors.
func TestProve(t *testing.T) {
	const src = "take(b)\nuse(b)\nsum(c)\n"
	check := checkOf(
		rule{"use(b)", scanner.Flow}, rule{"sum(c)", scanner.Flow}, rule{"take(ref b)", scanner.Types}, rule{"sum(ref", scanner.Flow}, rule{"far", scanner.Types},
	)
	say := func(say, text, old, with string) scanner.Fix {
		return scanner.Fix{Say: say, Edits: []scanner.Edit{edit(src, text, old, with)}}
	}

	for _, tt := range []struct {
		name     string
		use, sum []scanner.Fix
		wantUse  string
		wantSum  string
	}{
		{"removes the error", []scanner.Fix{say("drop", "use(b)", "use(b)", "done")}, nil, "drop", ""},
		{"leaves the error", []scanner.Fix{say("nothing", "take", "take", "give")}, nil, "", ""},
		{"an error on its line", []scanner.Fix{say("lend", "b)\nuse", "b", "ref b")}, nil, "", ""},
		{"the second", []scanner.Fix{say("lend", "b)\nuse", "b", "ref b"), say("drop", "use(b)", "use(b)", "done")}, nil, "drop", ""},
		{"both", []scanner.Fix{say("drop", "use(b)", "use(b)", "done"), say("end", "use(b)", "use(b)", "end"), say("more", "use(b)", "use(b)", "more")}, nil, "drop end", ""},
		{"not there", []scanner.Fix{say("gone", "use(b)", "use(c)", "done"), say("drop", "use(b)", "use(b)", "done")}, nil, "drop", ""},
		{"beside a wrong one", []scanner.Fix{say("lend", "b)\nuse", "b", "ref b")}, []scanner.Fix{say("drop", "sum(c)", "sum(c)", "done")}, "", "drop"},
		{"an error nowhere near", []scanner.Fix{{Say: "far", Edits: []scanner.Edit{edit(src, "use(b)", "use(b)", "done"), edit(src, "take", "", "far\n")}}}, nil, "", ""},
		{"one place", []scanner.Fix{say("drop", "use(b)", "use(b)", "done")}, []scanner.Fix{{Say: "both", Edits: []scanner.Edit{edit(src, "sum(c)", "sum(c)", "done"), edit(src, "use(b)", "use(b)", "other")}}}, "drop", "both"},
		{"beside one that removes both", []scanner.Fix{say("nothing", "take", "take", "give")}, []scanner.Fix{{Say: "both", Edits: []scanner.Edit{edit(src, "sum(c)", "sum(c)", "done"), edit(src, "use(b)", "use(b)", "other")}}}, "", "both"},
	} {
		var list scanner.ErrorList
		for text, fixes := range map[string][]scanner.Fix{"use(b)": tt.use, "sum(c)": tt.sum} {
			list.AddDetail(edit(src, text, "", "").Pos, text, &scanner.Detail{Fixes: slices.Clone(fixes)}, scanner.Flow)
		}

		list.Sort()
		Prove(list, func(string) ([]byte, error) { return []byte(src), nil }, func(read func(string) ([]byte, error)) error {
			text, err := read(fileName)
			if err != nil {
				t.Fatal(err)
			}

			return check(string(text))
		})

		if got := said(list[0]); got != tt.wantUse {
			t.Errorf("%s: %q proved, want %q", tt.name, got, tt.wantUse)
		}

		if got := said(list[1]); got != tt.wantSum {
			t.Errorf("%s, the other error: %q proved, want %q", tt.name, got, tt.wantSum)
		}
	}
}

// TestProveSyntax judges the fix of a syntax error with the other syntax
// errors fixed too, since a file that does not parse is not typed. It keeps
// no fix that leaves an error of types on its line, none when another syntax
// error has no fix, and none for an error that the other fixes remove.
func TestProveSyntax(t *testing.T) {
	const src = "while a\nb:int\n"
	check := checkOf(rule{"while", scanner.Syntax}, rule{":", scanner.Syntax}, rule{"bint", scanner.Types})
	loop := scanner.Fix{Say: "for", Edits: []scanner.Edit{edit(src, "while", "while", "for")}}
	glued := scanner.Fix{Say: "glued", Edits: []scanner.Edit{edit(src, ":", ":", "")}}
	parted := scanner.Fix{Say: "parted", Edits: []scanner.Edit{edit(src, ":", ":", " ")}}
	both := scanner.Fix{Say: "both", Edits: []scanner.Edit{edit(src, "while", "while", "for"), edit(src, ":", ":", " ")}}
	for _, tt := range []struct {
		name        string
		first, then []scanner.Fix
		want        string
	}{
		{"each works", []scanner.Fix{loop}, []scanner.Fix{parted}, "for, parted"},
		{"one makes an error of types", []scanner.Fix{loop}, []scanner.Fix{glued}, "for, "},
		{"one has no fix", []scanner.Fix{loop}, nil, ", "},
		{"one removes both", []scanner.Fix{both}, []scanner.Fix{parted}, "both, "},
	} {
		var list scanner.ErrorList
		list.AddDetail(edit(src, "while", "", "").Pos, "while", &scanner.Detail{Fixes: slices.Clone(tt.first)}, scanner.Syntax)
		list.AddDetail(edit(src, ":", "", "").Pos, ":", &scanner.Detail{Fixes: slices.Clone(tt.then)}, scanner.Syntax)
		Prove(list, func(string) ([]byte, error) { return []byte(src), nil }, func(read func(string) ([]byte, error)) error {
			text, err := read(fileName)
			if err != nil {
				return err
			}

			return check(string(text))
		})

		if got := said(list[0]) + ", " + said(list[1]); got != tt.want {
			t.Errorf("%s: %q proved, want %q", tt.name, got, tt.want)
		}
	}
}

// TestProveFirst proves the fixes of the first provedMost errors only.
func TestProveFirst(t *testing.T) {
	src := strings.Repeat("a\n", provedMost+2)
	var list scanner.ErrorList
	for i := range provedMost + 2 {
		pos := edit(src, "a", "", "").Pos
		pos.Offset, pos.Line = i*len("a\n"), i+1
		list.AddDetail(pos, "m", &scanner.Detail{Fixes: []scanner.Fix{{Say: "drop", Edits: []scanner.Edit{{Pos: pos, Old: "a", New: "b"}}}}}, scanner.Types)
	}

	Prove(list, func(string) ([]byte, error) { return []byte(src), nil }, func(func(string) ([]byte, error)) error { return nil })
	for i, e := range list {
		if want := i < provedMost; (said(e) == "drop") != want {
			t.Errorf("error %d: proved %t, want %t", i, !want, want)
		}
	}
}

// TestProveMoves drops a fix that moves a value when the check then finds
// a new error, even one of a later stage on another line: a use of the
// value after the move. It drops it too when another error of types is
// left, which keeps the check from the moves and so from that use. It
// keeps the fix when nothing new is refused, and judges a fix that moves
// nothing as before.
func TestProveMoves(t *testing.T) {
	const used = "take(ref b)\nuse(b)\n"
	const last = "take(ref b)\nend\n"
	const beside = "take(ref b)\nuse(b)\nmistyped\n"
	check := checkOf(rule{"take(ref b)", scanner.Types}, rule{"mistyped", scanner.Types}, rule{"use(b)", scanner.Flow})
	give := func(src string, moves bool) scanner.Fix {
		return scanner.Fix{Say: "give", Edits: []scanner.Edit{edit(src, "ref b", "ref b", "b")}, Moves: moves}
	}

	duplicate := func(src string) scanner.Fix {
		return scanner.Fix{Say: "copy", Edits: []scanner.Edit{edit(src, "ref b", "ref b", "b.Clone()")}}
	}

	for _, tt := range []struct {
		name  string
		src   string
		fixes []scanner.Fix
		want  string
	}{
		{"used after the move", used, []scanner.Fix{give(used, true), duplicate(used)}, "copy"},
		{"not used after the move", last, []scanner.Fix{give(last, true), duplicate(last)}, "give copy"},
		{"a fix that moves nothing", used, []scanner.Fix{give(used, false)}, "give"},
		{"beside another error of types", beside, []scanner.Fix{give(beside, true), duplicate(beside)}, "copy"},
	} {
		var list scanner.ErrorList
		list.AddDetail(edit(tt.src, "take", "", "").Pos, "take", &scanner.Detail{Fixes: tt.fixes}, scanner.Types)
		if strings.Contains(tt.src, "mistyped") {
			list.AddDetail(edit(tt.src, "mistyped", "", "").Pos, "mistyped", &scanner.Detail{}, scanner.Types)
		}

		Prove(list, func(string) ([]byte, error) { return []byte(tt.src), nil }, func(read func(string) ([]byte, error)) error {
			text, err := read(fileName)
			if err != nil {
				return err
			}

			return check(string(text))
		})

		if got := said(list[0]); got != tt.want {
			t.Errorf("%s: %q proved, want %q", tt.name, got, tt.want)
		}
	}
}

// TestProveNothing keeps no fix when a file cannot be read, or when the
// check fails with something other than a list of errors. It runs no check
// for errors without fixes.
func TestProveNothing(t *testing.T) {
	const src = "use(b)\n"
	offer := func() scanner.ErrorList {
		var list scanner.ErrorList
		list.AddDetail(edit(src, "use(b)", "", "").Pos, "m", &scanner.Detail{Fixes: []scanner.Fix{{Say: "drop", Edits: []scanner.Edit{edit(src, "use(b)", "use(b)", "done")}}}}, scanner.Types)
		return list
	}

	read := func(string) ([]byte, error) { return []byte(src), nil }
	gone := errors.New("gone")
	for _, tt := range []struct {
		name  string
		read  func(string) ([]byte, error)
		check error
	}{{"a file that does not read", func(string) ([]byte, error) { return nil, gone }, nil}, {"another refusal", read, gone}} {
		list := offer()
		Prove(list, tt.read, func(func(string) ([]byte, error)) error { return tt.check })
		if got := said(list[0]); got != "" {
			t.Errorf("%s: %q proved", tt.name, got)
		}
	}

	checked := func(func(string) ([]byte, error)) error { t.Error("checked for nothing"); return nil }
	Prove(gone, read, checked)
	Prove(scanner.ErrorList{{Msg: "m"}}, read, checked)
}

// checkOf returns a check that reports the errors of rules. Like the real
// one, it stops at the first stage that reports any.
func checkOf(rules ...rule) func(src string) error {
	return func(src string) error {
		var list scanner.ErrorList
		for stage := scanner.Syntax; stage <= scanner.Flow && len(list) == 0; stage++ {
			for _, r := range rules {
				if r.stage == stage && strings.Contains(src, r.text) {
					list.AddDetail(edit(src, r.text, "", "").Pos, r.text, &scanner.Detail{}, stage)
				}
			}
		}

		return list.Err()
	}
}

// said returns what the remaining fixes of e do, separated by spaces.
func said(e *scanner.Error) string {
	var all []string
	for _, f := range e.Detail.Fixes {
		all = append(all, f.Say)
	}

	return strings.Join(all, " ")
}
