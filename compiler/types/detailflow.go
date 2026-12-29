// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/scanner"
)

// The details of four errors: a match that does not cover every case, a
// function that may end without a value, a ? whose function cannot return
// the error, and a type that does not implement a trait.

// shownCases is how many missing cases of a match are marked and written
// out. With more, the message suggests one arm for all the others.
const shownCases = 4

// uncoveredDetail returns the detail of e, a match on a value of type t
// whose arms do not cover every case. rows are the patterns of its arms,
// and witness is one uncovered pattern, used when the missing cases cannot
// be listed.
func (c *Checker) uncoveredDetail(e *ast.MatchExpr, t Type, rows [][]pat, witness string) *scanner.Detail {
	cases := absentCases(t, rows)
	if len(cases) == 0 {
		cases = []string{witness}
	}

	d := &scanner.Detail{Head: "this match does not cover " + inSentence(cases)}
	if en, ok := t.Underlying().(*Enum); ok {
		for _, v := range en.variants {
			covers := func(name string) bool { return name == v.name || strings.HasPrefix(name, v.name+"(") }
			if len(d.Marks) < shownCases && slices.ContainsFunc(cases, covers) {
				d.Marks = append(d.Marks, c.markOf(v.pos, "not covered"))
			}
		}
	}

	d.Write = strings.Join(cases, " | ") + " => ..."
	if len(cases) > shownCases {
		d.Write = "_ => ...  for every other case"
	}

	if strings.Contains(d.Write, "(") && len(cases) > 1 { // a case with parts has an arm of its own
		d.Write = strings.Join(cases, " => ...  ") + " => ..."
	}

	d.Holes = c.armsHole(e, cases)
	return d
}

// unreturnedDetail returns the detail of a function or closure, with the
// given body, that can end without returning a value.
func (c *Checker) unreturnedDetail(body *ast.BlockStmt) *scanner.Detail {
	decl, results := c.functionOf(body)
	who := "the closure"
	if decl != nil && decl.Body == body {
		who = decl.Name.Name
	}

	d := &scanner.Detail{Head: who + " ends here without a value", Label: "reached when no return runs before it", Write: "return ..."}
	if len(results) == 1 {
		d.Marks = []scanner.Mark{c.markOn(results[0], who+" returns "+aWritten(results[0]))}
	}

	return d
}

// passOnDetail returns the detail of e, a ? whose function cannot return
// the None or the error that ? would pass on. held is the type of the
// value before the ?. The fix changes the function's result type and wraps
// its returns.
func (c *Checker) passOnDetail(e *ast.TryExpr, held Type) *scanner.Detail {
	decl, results := c.functionOf(e)
	who, closure := "the function", decl == nil || !sameResults(decl.Results, results)
	if !closure {
		who = decl.Name.Name
	}

	given, when := "None", "is None"
	failed, isResult := held.Underlying().(*Result)
	if isResult {
		given, when = aType(failed.err), "fails"
	}

	d := &scanner.Detail{Label: "returns from " + who + " when this " + when}
	if call, ok := unparen(e.X).(*ast.CallExpr); ok {
		name, _ := c.called(call)
		if !isResult {
			when = "gives None"
		}

		d.Label = "returns from " + who + " when " + name + " " + when
	}

	returns := "nothing"
	if len(results) == 1 {
		returns = aWritten(results[0])
	}

	d.Head = "? returns " + given + " to the caller, and " + who + " returns " + returns
	if len(results) == 1 {
		d.Marks = []scanner.Mark{c.markOn(results[0], "no place for "+given)}
	} else if !closure {
		d.Marks = []scanner.Mark{c.markOf(decl.Name.NamePos, "returns nothing")}
	}

	d.Write = "match " + named(e.X) + " { Ok(value) => ...  Err(e) => ... }"
	if !isResult {
		d.Write = named(e.X) + " ?? ...  to give a value in place of None"
	}

	if closure || len(results) != 1 || c.sig.results == nil {
		return d
	}

	switch c.sig.results.Underlying().(type) {
	case *Option, *Result: // it returns the one, and the other is asked of it
		return d
	}

	if !c.callsUseResult(decl) {
		return d
	}

	own := ast.SourceType(results[0])
	if !isResult {
		d.Fixes = []scanner.Fix{{Say: "let " + who + " return None too", Edits: append(c.returnsWrapped(decl, "Some("), c.rewrite(results[0], own+"?"))}}
		return d
	}

	failures := []string{failed.err.String()}
	if general := ErrorTrait.obj.name; general != failures[0] {
		failures = append(failures, general)
	}

	for _, failure := range failures {
		d.Fixes = append(d.Fixes, scanner.Fix{
			Say:   "let " + who + " fail with " + article(failure) + " too, so that its callers get a Result",
			Edits: append(c.returnsWrapped(decl, "Ok("), c.rewrite(results[0], "Result<"+own+", "+failure+">")),
		})
	}

	return d
}

// returnsWrapped returns the edits that wrap the value of every return in
// decl: with "Ok(", return x becomes return Ok(x). The returns of closures
// inside decl are left alone.
func (c *Checker) returnsWrapped(decl *ast.FuncDecl, with string) []scanner.Edit {
	var edits []scanner.Edit
	ast.Inspect(decl.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt:
			if len(n.Results) == 1 {
				edits = append(edits, c.rewrite(n.Results[0], with+writtenAs(n.Results[0])+")"))
			}
		}

		return true
	})

	return edits
}

// lackingDetail returns the detail of the type n, which lists the trait
// listed and lacks some of its methods. The checker reports one error per
// missing method. The detail names them all; the error of the first, want,
// is shown, and the others are marked Told.
func (c *Checker) lackingDetail(n *Named, listed *Trait, want *Func) *scanner.Detail {
	methods, names, forms := lackingMethods(n, listed)
	d := &scanner.Detail{
		Head: n.obj.name + " says it is " + aType(listed) + ", and lacks " + inSentence(names),
		Told: len(names) > 0 && names[0] != want.name, Write: strings.Join(forms, "\n"),
	}

	for _, m := range methods {
		d.Marks = append(d.Marks, c.markOf(m.pos, "missing"))
	}

	var written string
	for _, form := range forms {
		written += "\n" + strings.TrimSuffix(form, " ... }") + "\n}\n"
	}

	d.Holes = []scanner.Fix{{Say: "add the missing methods", Edits: []scanner.Edit{{Pos: c.position(c.file.Pos(c.file.Size())), New: written}}}}
	return d
}

// unlistedDetail returns the detail of the type t, used where tr is
// required and not implementing it. head is the headline. The fix adds tr
// to the traits t lists.
func (c *Checker) unlistedDetail(t Type, tr *Trait, head string) *scanner.Detail {
	d := &scanner.Detail{Head: head, Advice: "use a type that implements " + tr.String()}
	if n, ok := t.(*Named); ok && tr == CopyTrait { // a type that could be Copy is, so listing it would be refused
		d.Why = notCopy(n)
		return d
	}

	if at, ok := c.listing(t, tr); ok {
		d.Advice = "list " + tr.String() + " on " + t.String()
		d.Marks = []scanner.Mark{at.mark}
		d.Fixes = []scanner.Fix{{Say: "list " + tr.String() + derivedHow(tr), Edits: []scanner.Edit{at.edit}}}
	}

	return d
}

// armsHole returns the edit that writes the missing arms after the last
// arm of the match e, with their values left empty. It returns nil when
// the last arm is not a plain expression.
func (c *Checker) armsHole(e *ast.MatchExpr, arms []string) []scanner.Fix {
	if len(e.Arms) == 0 {
		return nil
	}

	last, ok := e.Arms[len(e.Arms)-1].Body.(ast.Expr)
	if !ok {
		return nil
	}

	text := writtenAs(last)
	for _, arm := range arms {
		text += "\n" + arm + " => "
	}

	return []scanner.Fix{{Say: "add the missing arms", Edits: []scanner.Edit{c.rewrite(last, text)}}}
}

// callsUseResult reports whether every use of the name of decl in the
// package is a call whose result goes somewhere. A call that is a statement
// of its own or an arm of one, or is deferred or spawned, would go on
// without a word when the function came to fail, and so might one through a
// variable that holds the function.
func (c *Checker) callsUseResult(decl *ast.FuncDecl) bool {
	if !c.explains() {
		return false
	}

	name := decl.Name.Name
	used := map[*ast.Ident]bool{decl.Name: true}
	ok := true
	for _, f := range c.syntax {
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.ExprStmt:
				ok = ok && !dropsResult(n.X, name)
			case *ast.DeferStmt:
				ok = ok && !dropsResult(n.Call, name)
			case *ast.SpawnStmt:
				ok = ok && !dropsResult(n.Call, name)
			case *ast.CallExpr: // met before the name it calls
				if id := calledName(n); id != nil {
					used[id] = true
				}
			case *ast.Ident:
				ok = ok && (n.Name != name || used[n])
			}

			return ok
		})
	}

	return ok
}

// dropsResult reports whether e, whose value nothing uses, calls the
// function name: e is the call, or a match with an arm that is one. The
// blocks inside e are not searched, since a call there is a statement too.
func dropsResult(e ast.Expr, name string) bool {
	switch e := unparen(e).(type) {
	case *ast.CallExpr:
		id := calledName(e)
		return id != nil && id.Name == name
	case *ast.MatchExpr:
		return slices.ContainsFunc(e.Arms, func(arm *ast.MatchArm) bool {
			body, ok := arm.Body.(ast.Expr)
			return ok && dropsResult(body, name)
		})
	}

	return false
}

// inSentence joins names the way a sentence does: a, b and c.
func inSentence(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}

	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// absentCases returns the cases of t that no arm names, written as
// patterns. rows are the arms' patterns. It returns nil when t has no list
// of cases, when every case is named, or when an arm accepts any value.
func absentCases(t Type, rows [][]pat) []string {
	n := numCtors(t)
	if n <= 0 {
		return nil
	}

	named := make([]bool, n)
	for _, row := range rows {
		switch at := row[0].ctor; {
		case at == wildcard:
			return nil
		case at >= 0 && at < n:
			named[at] = true
		}
	}

	var absent []string
	for ctor, ok := range named {
		if !ok {
			absent = append(absent, ctorString(t, ctor, wildStrings(len(ctorArgs(t, ctor)))))
		}
	}

	return absent
}

// aWritten returns a type's source text with its article: an int, a
// []string.
func aWritten(t ast.Type) string {
	text := ast.SourceType(t)
	if strings.HasPrefix(text, "f") && !strings.HasPrefix(text, "func") {
		return "an " + text
	}

	if strings.HasPrefix(text, "u") {
		return "a " + text
	}

	return article(text)
}

// sameResults reports whether a and b are the same result list of one
// declaration.
func sameResults(a, b []ast.Type) bool {
	return len(a) == len(b) && (len(a) == 0 || a[0] == b[0])
}

// lackingMethods returns the methods that tr, and the traits it refines,
// require and that n does not have: the methods themselves, their names,
// and the declarations to write for n.
func lackingMethods(n *Named, tr *Trait) (methods []*Func, names, forms []string) {
	for _, t := range append([]*Trait{tr}, tr.Refined()...) {
		for _, m := range t.required {
			if n.Method(m.name) != nil || slices.Contains(names, m.name) {
				continue
			}

			methods, names = append(methods, m), append(names, m.name)
			sig, ok := subst(m.typ, map[*TypeParam]Type{t.self: n}).(*Signature)
			switch {
			case !ok:
			case m.static:
				forms = append(forms, "func "+n.obj.name+"."+methodText(m.name, sig)+" { ... }")
			default:
				receiver := n.obj.name
				if sig.recv != nil {
					receiver = sig.recv.typ.String()
				}

				first, _ := utf8.DecodeRuneInString(n.obj.name)
				forms = append(forms, "func ("+string(unicode.ToLower(first))+" "+receiver+") "+methodText(m.name, sig)+" { ... }")
			}
		}
	}

	return methods, names, forms
}

// derivedHow returns what the compiler writes for a type that lists tr and
// declares no method of it, to end the description of a fix that lists tr.
func derivedHow(tr *Trait) string {
	switch tr {
	case OrdTrait:
		return ", which orders by the fields, the first one first"
	case EqTrait, HashTrait:
		return ", which takes every field into account"
	}

	return ""
}
