// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package diff finds the shortest list of edits that turns one list of
// lines into another, for snello fmt -d's unified diff and for the
// edits the language server answers a formatting with. It is Myers'
// algorithm in linear space (E. W. Myers, An O(ND) Difference
// Algorithm and Its Variations, 1986, section 4b): the middle of an
// optimal path is found from both ends at once, and the halves on
// either side of it are solved the same way, so that a file of n lines
// is compared in memory of the order of n, whatever its edits.
package diff

// The kinds of an edit: a line kept, taken out of the first list, or
// put in from the second.
const (
	Keep   Kind = ' '
	Delete Kind = '-'
	Insert Kind = '+'
)

// A Kind is what an edit does to its line; its value is the mark a
// unified diff writes before the line.
type Kind byte

// An Edit is one line of the script: kept, taken out or put in.
type Edit struct {
	Kind Kind
	Line string
}

// Lines returns the shortest list of edits that turns before into
// after, in the order of the lines.
func Lines(before, after []string) []Edit {
	reach := len(before) + len(after) + 1
	s := &script{before: before, after: after, edits: make([]Edit, 0, max(len(before), len(after))), forward: make([]int, 2*reach+1), backward: make([]int, 2*reach+1), offset: reach}
	s.compare(0, len(before), 0, len(after))
	return deletesFirst(s.edits)
}

// deletesFirst orders each stretch of edits that keeps no line so that
// the lines taken out come before the lines put in, each in its order,
// so that a change reads as what went and then what came. Edits of a
// stretch touch no kept line between them, so any order of them is the
// same script.
func deletesFirst(edits []Edit) []Edit {
	var inserts []Edit
	for start := 0; start < len(edits); {
		if edits[start].Kind == Keep {
			start++
			continue
		}

		end := start
		for end < len(edits) && edits[end].Kind != Keep {
			end++
		}

		inserts = inserts[:0]
		next := start
		for _, e := range edits[start:end] {
			if e.Kind == Delete {
				edits[next] = e
				next++
			} else {
				inserts = append(inserts, e)
			}
		}

		copy(edits[next:end], inserts)
		start = end
	}

	return edits
}

// A script is the comparison of before with after under way: the edits
// found, in order, and the furthest point reached on each diagonal from
// the start and from the end of the stretch being compared, offset so
// that a diagonal below zero has an index.
type script struct {
	before   []string
	after    []string
	edits    []Edit
	forward  []int
	backward []int
	offset   int
}

// compare appends the edits that turn before[beforeStart:beforeEnd]
// into after[afterStart:afterEnd]: the lines both begin and end with
// are kept, and what lies between is split at the middle of an optimal
// path.
func (s *script) compare(beforeStart, beforeEnd, afterStart, afterEnd int) {
	for beforeStart < beforeEnd && afterStart < afterEnd && s.before[beforeStart] == s.after[afterStart] {
		s.add(Keep, s.before[beforeStart])
		beforeStart++
		afterStart++
	}

	common := 0
	for beforeEnd > beforeStart && afterEnd > afterStart && s.before[beforeEnd-1] == s.after[afterEnd-1] {
		beforeEnd--
		afterEnd--
		common++
	}

	switch {
	case beforeStart == beforeEnd:
		for _, line := range s.after[afterStart:afterEnd] {
			s.add(Insert, line)
		}
	case afterStart == afterEnd:
		for _, line := range s.before[beforeStart:beforeEnd] {
			s.add(Delete, line)
		}
	default:
		x, y, u, v := s.middle(beforeStart, beforeEnd, afterStart, afterEnd)
		s.compare(beforeStart, x, afterStart, y)
		for _, line := range s.before[x:u] {
			s.add(Keep, line)
		}

		s.compare(u, beforeEnd, v, afterEnd)
	}

	for _, line := range s.before[beforeEnd : beforeEnd+common] {
		s.add(Keep, line)
	}
}

// add appends an edit.
func (s *script) add(kind Kind, line string) {
	s.edits = append(s.edits, Edit{kind, line})
}

// middle returns the middle snake of an optimal path from the start of
// before[beforeStart:beforeEnd] and after[afterStart:afterEnd] to their
// end: the stretch of lines both share, from beforeFrom and afterFrom
// to beforeTo and afterTo, on which a path found from the start meets
// one found from the end. Inside, n and m are the stretches' lengths, d
// a path's edits and k its diagonal, x less y, as the paper names them. The stretches begin and end with
// lines that differ, so the path has two edits at least, and each side
// of the snake has fewer than the whole.
func (s *script) middle(beforeStart, beforeEnd, afterStart, afterEnd int) (beforeFrom, afterFrom, beforeTo, afterTo int) {
	n, m := beforeEnd-beforeStart, afterEnd-afterStart
	delta := n - m
	odd := delta%2 != 0
	forward, backward, offset := s.forward, s.backward, s.offset
	forward[offset+1], backward[offset+1] = 0, 0
	for d := 0; d <= (n+m+1)/2; d++ {
		for k := -d; k <= d; k += 2 {
			x := furthest(forward, offset, k, d)
			startX := x
			for x < n && x-k < m && s.before[beforeStart+x] == s.after[afterStart+x-k] {
				x++
			}

			forward[offset+k] = x
			if back := delta - k; odd && back >= -(d-1) && back <= d-1 && x+backward[offset+back] >= n {
				return beforeStart + startX, afterStart + startX - k, beforeStart + x, afterStart + x - k
			}
		}

		for k := -d; k <= d; k += 2 {
			c := furthest(backward, offset, k, d) // lines from the end
			startC := c
			for c < n && c-k < m && s.before[beforeEnd-1-c] == s.after[afterEnd-1-(c-k)] {
				c++
			}

			backward[offset+k] = c
			if ahead := delta - k; !odd && ahead >= -d && ahead <= d && c+forward[offset+ahead] >= n {
				return beforeEnd - c, afterEnd - (c - k), beforeEnd - startC, afterEnd - (startC - k)
			}
		}
	}

	return beforeEnd, afterStart, beforeEnd, afterStart // not reached, the paths meeting by round (n+m+1)/2: a script that takes before out and puts after in
}

// furthest returns where a path of the edits given begins on diagonal,
// from the furthest points of paths of one edit fewer: one step down from the diagonal
// above, a line put in, or one step along from the diagonal below, a
// line taken out, whichever reaches further.
func furthest(reached []int, offset, diagonal, edits int) int {
	if diagonal == -edits || diagonal != edits && reached[offset+diagonal-1] < reached[offset+diagonal+1] {
		return reached[offset+diagonal+1]
	}

	return reached[offset+diagonal-1] + 1
}
