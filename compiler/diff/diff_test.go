// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package diff

import (
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
)

// The randomized comparison's size: how many pairs of lists, how long
// each is at most, and how many different lines they are drawn from,
// few so that lines repeat and match in many ways. bigLines is the
// length of the lists the benchmark compares, every line changed.
const (
	randomPairs  = 2000
	randomLength = 30
	randomWords  = 4
	bigLines     = 3000
)

// render writes edits as one string, each edit its mark and its line.
func render(edits []Edit) string {
	var b strings.Builder
	for _, e := range edits {
		b.WriteByte(byte(e.Kind))
		b.WriteString(e.Line)
		b.WriteByte('|')
	}

	return b.String()
}

// TestLines finds the shortest edits between two lists of lines: none
// for the same lines, and the lines taken out and put in otherwise, the
// taken out first in a stretch of changes.
func TestLines(t *testing.T) {
	for _, c := range []struct {
		a, b []string
		want string
	}{
		{[]string{"a", "b"}, []string{"a", "b"}, " a| b|"},
		{[]string{"a", "b", "c"}, []string{"a", "c"}, " a|-b| c|"},
		{[]string{"a"}, []string{"a", "b"}, " a|+b|"},
		{[]string{"a", "b"}, []string{"x", "b"}, "-a|+x| b|"},
		{nil, []string{"x"}, "+x|"},
		{[]string{"x"}, nil, "-x|"},
		{nil, nil, ""},
		{[]string{"a", "b", "c", "d"}, []string{"x", "b", "y", "d"}, "-a|+x| b|-c|+y| d|"},
	} {
		if got := render(Lines(c.a, c.b)); got != c.want {
			t.Errorf("Lines(%q, %q) = %q, want %q", c.a, c.b, got, c.want)
		}
	}
}

// TestLinesShortest compares random lists, of lines that repeat, and
// holds every script to three things: it turns the first list into the
// second, it has as few edits as the longest common subsequence allows,
// and no line put in comes before a line taken out in a stretch of
// changes.
func TestLinesShortest(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	list := func() []string {
		lines := make([]string, random.IntN(randomLength+1))
		for i := range lines {
			lines[i] = strconv.Itoa(random.IntN(randomWords))
		}

		return lines
	}

	for range randomPairs {
		a, b := list(), list()
		edits := Lines(a, b)
		var before, after []string
		changes := 0
		for i, e := range edits {
			if e.Kind != Insert {
				before = append(before, e.Line)
			}

			if e.Kind != Delete {
				after = append(after, e.Line)
			}

			if e.Kind != Keep {
				changes++
			}

			if e.Kind == Delete && i > 0 && edits[i-1].Kind == Insert {
				t.Fatalf("%q to %q: a line put in before one taken out: %s", a, b, render(edits))
			}
		}

		if strings.Join(before, "\n") != strings.Join(a, "\n") || strings.Join(after, "\n") != strings.Join(b, "\n") {
			t.Fatalf("%q to %q: the script %s does not turn one into the other", a, b, render(edits))
		}

		if want := len(a) + len(b) - 2*common(a, b); changes != want {
			t.Fatalf("%q to %q: %d edits, the shortest has %d: %s", a, b, changes, want, render(edits))
		}
	}
}

// common returns the length of the longest common subsequence of
// before and after, by the table of every pair of prefixes.
func common(before, after []string) int {
	table := make([][]int, len(before)+1)
	for i := range table {
		table[i] = make([]int, len(after)+1)
	}

	for i := 1; i <= len(before); i++ {
		for j := 1; j <= len(after); j++ {
			table[i][j] = max(table[i-1][j], table[i][j-1])
			if before[i-1] == after[j-1] {
				table[i][j] = table[i-1][j-1] + 1
			}
		}
	}

	return table[len(before)][len(after)]
}

// BenchmarkLines compares two lists of bigLines lines that share none,
// a file every line of which a formatting changes: the memory it takes
// grows with the lines, not with their square.
func BenchmarkLines(b *testing.B) {
	before := make([]string, bigLines)
	after := make([]string, bigLines)
	for i := range before {
		before[i] = "    x" + strconv.Itoa(i)
		after[i] = "\tx" + strconv.Itoa(i)
	}

	b.ReportAllocs()
	for b.Loop() {
		Lines(before, after)
	}
}
