// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"errors"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/scanner"
)

// The directives of a layout of package time, the letters after a
// percent sign, as the strftime of C and POSIX has them: those that
// write a number, which may be written without its zeros, %-d, or with
// spaces for them, %_d; the rest that Format writes; and those that
// say no day or time, which Parse does not read. Each says a part of a
// date, of a time of day or of a zone, which a layout of a value
// without that part may not hold; %c says a date and a time of day.
const (
	layoutNumbers = "YCymdejHIMSuwUWVGgfs"
	layoutOthers  = "BbhAapPzZQFTXRDxrcnt%"
	layoutUnread  = "CGgVUWuws"
	layoutDays    = "YCymdejuwUWVGgBbhAaFDxc"
	layoutClocks  = "HIMSfpPTXRrc"
	layoutZones   = "zZQs"

	// leaveOut is what to do about a directive for a part the value has
	// not, and directiveMeant about one the package has not.
	leaveOut       = "leave it out of the layout"
	directiveMeant = "write the directive meant, as %m for the month and %M for the minute"
)

// A LayoutFor says what a layout writes or reads: an instant, a time in
// a zone, a date, a time of day, or a date and a time of day.
type LayoutFor int

const (
	LayoutInstant LayoutFor = iota
	LayoutZoned
	LayoutDate
	LayoutClock
	LayoutDateTime
)

// valueName names the value a layout is for, in a message.
var valueName = [...]string{LayoutInstant: "a Time", LayoutZoned: "a Zoned", LayoutDate: "a PlainDate", LayoutClock: "a PlainTime", LayoutDateTime: "a PlainDateTime"}

// CheckTimeLayout checks a layout that Time's Format takes, or time's
// Parse when parsed is set, as CheckLayout checks one for an instant.
func CheckTimeLayout(layout string, parsed bool) error {
	return CheckLayout(layout, parsed, LayoutInstant)
}

// CheckLayout checks a layout of a value of time's that a Format takes,
// or a Parse when parsed is set: every percent sign starts a directive
// the package has, so a mistake in a layout is never written as text;
// no directive says a part the value has not, an hour of a PlainDate
// or a zone of a PlainDateTime; a Parse of a Time reads no zone's
// name, which a Time does not keep; and a layout a Parse takes has no
// directive it does not read, and says which half of the day a
// twelve-hour clock is in.
func CheckLayout(layout string, parsed bool, of LayoutFor) error {
	twelve, half := false, false
	for i := 0; i < len(layout); i++ {
		if layout[i] != '%' {
			continue
		}

		start := i
		i++
		flag := i < len(layout) && (layout[i] == '-' || layout[i] == '_')
		if flag {
			i++
		}

		if i < len(layout) && layout[i] == '.' { // %.f, %.3f, %.6f, %.9f
			i++
			if i < len(layout) && strings.IndexByte("369", layout[i]) >= 0 {
				i++
			}

			if flag || i >= len(layout) || layout[i] != 'f' {
				return errors.New("%" + rest(layout, start+1, i) + " is not a directive: the fraction of a second is %.f, %.3f, %.6f or %.9f; write one of them")
			}

			if of == LayoutDate {
				return errors.New(valueName[of] + " has no time of day: %" + layout[start+1:i+1] + "; " + leaveOut)
			}

			continue
		}

		colon := i < len(layout) && layout[i] == ':'
		if colon {
			i++
		}

		if i >= len(layout) {
			return errors.New("a % at the end names no directive; write %% for a percent sign")
		}

		d := layout[i]
		name := "%" + layout[start+1:i+1]
		switch {
		case colon && (d != 'z' && d != 'Q' || flag):
			return errors.New(name + " is not a directive: a colon goes before z or Q alone, %:z; " + withoutColon(d))
		case strings.IndexByte(layoutNumbers, d) < 0 && strings.IndexByte(layoutOthers, d) < 0:
			return errors.New(name + " is not a directive; " + directiveMeant)
		case flag && strings.IndexByte(layoutNumbers, d) < 0:
			return errors.New(name + " is not a directive: " + layout[start+1:start+2] + " goes before a number, and %" + string(d) + " writes none; write %" + string(d))
		case parsed && strings.IndexByte(layoutUnread, d) >= 0:
			return errors.New(name + " does not say which day or time it is, and Parse does not read it; leave it out of a layout that Parse takes")
		case of == LayoutDate && strings.IndexByte(layoutClocks, d) >= 0:
			return errors.New(valueName[of] + " has no time of day: " + name + "; " + leaveOut)
		case of == LayoutClock && strings.IndexByte(layoutDays, d) >= 0:
			return errors.New(valueName[of] + " has no day: " + name + "; " + leaveOut)
		case of >= LayoutDate && strings.IndexByte(layoutZones, d) >= 0:
			return errors.New(valueName[of] + " has no zone: " + name + "; " + leaveOut)
		case of == LayoutInstant && parsed && d == 'Q':
			return errors.New(name + " names a zone, which a Time keeps none of; read it with ParseInLocation")
		}

		twelve = twelve || d == 'I' || d == 'r'
		half = half || d == 'p' || d == 'P' || d == 'r'
	}

	if parsed && twelve && !half {
		return errors.New("%I is an hour of a half day, and the layout has no %p to say which half; write %H in place of %I, or %p beside it")
	}

	if parsed && half && !twelve {
		return errors.New("%p says which half of the day an hour is in, and the layout has no %I for it; write %I for the hour, or leave %p out")
	}

	return nil
}

// withoutColon says what to write in place of a directive whose colon is
// refused: the letter d after it with the colon alone when d takes one,
// d without the colon when it is a directive, and otherwise the directive
// that was meant.
func withoutColon(d byte) string {
	switch {
	case d == 'z' || d == 'Q':
		return "write %:" + string(d)
	case strings.IndexByte(layoutNumbers, d) >= 0 || strings.IndexByte(layoutOthers, d) >= 0:
		return "write %" + string(d)
	}

	return directiveMeant
}

// rest returns the text of layout from lo up to and including hi, or
// to its end.
func rest(layout string, lo, hi int) string {
	if hi >= len(layout) {
		return layout[lo:]
	}

	return layout[lo : hi+1]
}

// timeLayout reports whether a call is one of package time's that take
// a layout, its first argument: a Parse, the functions Parse and
// ParseInLocation and the function Parse of a PlainDate, a PlainTime
// and a PlainDateTime; or the method Format of a Time, a Zoned or one
// of those; whether it reads a text; and what the layout is for.
func (c *Checker) timeLayout(e *ast.CallExpr, f Object, sig *Signature) (parsed bool, of LayoutFor, ok bool) {
	fn, isFunc := f.(*Func)
	if !isFunc {
		return false, 0, false
	}

	sel, isSel := unparen(e.Fun).(*ast.SelectorExpr)
	if fn.static { // a function of a type: time.PlainDate.Parse
		if !isSel || fn.name != "Parse" {
			return false, 0, false
		}

		tn, isType := c.named(sel.X).(*TypeName)
		if !isType || tn.pkg == nil || tn.pkg.path != "time" {
			return false, 0, false
		}

		of, known := layoutOf(tn.name)
		return true, of, known && of >= LayoutDate
	}

	if sig.recv == nil {
		if fn.pkg == nil || fn.pkg.path != "time" {
			return false, 0, false
		}

		switch fn.name {
		case "Parse":
			return true, LayoutInstant, true
		case "ParseInLocation":
			return true, LayoutZoned, true
		}

		return false, 0, false
	}

	if !isSel || sel.Sel.Name != "Format" {
		return false, 0, false
	}

	n, isNamed := receiverBase(sig.recv.typ).(*Named)
	if !isNamed || n.obj == nil || n.obj.pkg == nil || n.obj.pkg.path != "time" {
		return false, 0, false
	}

	of, known := layoutOf(n.obj.name)
	return false, of, known
}

// layoutOf returns what a layout of the type of time's named name is
// for, and whether the type takes one.
func layoutOf(name string) (LayoutFor, bool) {
	switch name {
	case "Time":
		return LayoutInstant, true
	case "Zoned":
		return LayoutZoned, true
	case "PlainDate":
		return LayoutDate, true
	case "PlainTime":
		return LayoutClock, true
	case "PlainDateTime":
		return LayoutDateTime, true
	}

	return 0, false
}

// checkTimeLayout checks a call of time's Format or Parse against its
// layout, as printFormat checks a format of fmt's: the layout is a
// string literal or a constant declared as one, read when the program
// is built, and every directive in it is one the package has.
func (c *Checker) checkTimeLayout(e *ast.CallExpr, name string, parsed bool, of LayoutFor) {
	if len(e.Args) == 0 {
		return
	}

	arg := e.Args[0]
	obj := c.named(arg)
	layout, ok := formatText(arg, obj)
	if k, isConst := obj.(*Const); !ok && isConst && k.typ != nil && !isString(k.typ) {
		return // not a string at all, which the argument's own check reported
	} else if !ok {
		c.errorDetail(arg.Pos(), name+" takes its layout as a string literal or a constant", &scanner.Detail{Why: formatRule, Advice: "write the layout in the call, or name a constant that holds it"})
		return
	}

	if err := CheckLayout(layout, parsed, of); err != nil {
		c.errorf(arg.Pos(), name+": "+err.Error())
	}
}
