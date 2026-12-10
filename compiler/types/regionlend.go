// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"

	"github.com/snello-lang/snello/compiler/token"
)

// A function a generic body is given, f func(ref T) U, may make a U that
// holds what the body lends it. A body that lends it something of its own
// is safe for a U that holds no borrow, an int, and for no other. So the
// flows that let a U hold what f is lent are marked, and a body refused
// for them alone is accepted, with a U that takes no type argument that
// holds a borrow, as one a body hides takes none (hide.go).

// keptPastLent says in a refusal what a body does with a type parameter
// that takes no type argument that holds a borrow, for what a function
// may make of something that is gone before it.
const keptPastLent = "may make of something that ends first,"

// A lending is a flow, by its index, that lets the values of a type
// parameter hold what a function is lent.
type lending struct {
	flow int
	made *TypeParam
	step int
}

// lendFlow is flow, for what a function may make of what it is lent.
func (p *regionPass) lendFlow(from, to region) {
	before := len(p.flows)
	p.flow(from, to)
	if len(p.flows) == before || p.env == nil {
		return
	}

	for _, g := range [...]region{to, from} {
		if q := p.standing(g); q != nil {
			p.lendings = append(p.lendings, lending{before, q, p.step()})
			return
		}
	}
}

// decideLendings decides a body refused with every lending in it again
// without them, and keeps the refusals that are left. A type parameter
// whose own lendings are refused takes no type argument that holds a
// borrow.
func (p *regionPass) decideLendings(first int) {
	if len(p.faults) == first || len(p.lendings) == 0 {
		return
	}

	flows, refused := slices.Clone(p.flows), slices.Clone(p.faults[first:])
	var made []*TypeParam
	for _, l := range p.lendings {
		if !slices.Contains(made, l.made) {
			made = append(made, l.made)
		}
	}

	without := func(dropped []*TypeParam) []regionFault {
		p.flows = p.flows[:0]
		next := 0
		for i, f := range flows {
			if next < len(p.lendings) && p.lendings[next].flow == i {
				next++
				if slices.Contains(dropped, p.lendings[next-1].made) {
					continue
				}
			}

			p.flows = append(p.flows, f)
		}

		p.faults = p.faults[:first]
		p.solve()
		return p.faults[first:]
	}

	p.precision = 0 // once more, and for every answer after this one together: what is asked past it keeps the stricter
	left := len(without(made))
	if left == len(refused) {
		return
	}

	if len(made) > 1 { // those whose own lendings are refused
		alone := slices.Clone(made)
		alone = slices.DeleteFunc(alone, func(q *TypeParam) bool {
			rest := slices.DeleteFunc(slices.Clone(made), func(r *TypeParam) bool { return r == q })
			return len(without(rest)) == left
		})
		if len(without(alone)) == left {
			made = alone
		} else { // refused for two of them together
			without(made)
		}
	}

	for _, q := range made {
		if q.hidden == nil {
			q.hidden = &hiding{at: p.checker.position(p.lentAt(q)), how: keptPastLent}
		}
	}
}

// lentAt is where the body first lends what a value of q may be made of.
func (p *regionPass) lentAt(q *TypeParam) token.Pos {
	for _, l := range p.lendings {
		if l.made == q {
			return p.steps[l.step].at
		}
	}

	return token.NoPos
}
