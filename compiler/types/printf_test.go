// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"slices"
	"strings"
	"testing"
)

// TestPrintf checks the formats of fmt's Printf, Sprintf and Fprintf
// against their arguments: each verb takes the types it prints, the
// arguments are as many as the verbs, the format is a literal, and fmt
// takes only its verbs, the minus flag and the zero flag on a number.
func TestPrintf(t *testing.T) {
	tests := []struct {
		src  string
		want string // a part of the one error, or "" for none
	}{
		{`fmt.Printf("%d %s %v %q %f %t %%", 1, "s", 2.5, "q", 1.5, true)`, ""},
		{`fmt.Printf("%d", "x")`, `fmt.Printf format %d takes an integer, not string`},
		{`fmt.Printf("%s", 42)`, `fmt.Printf format %s takes a string, not int`},
		{`fmt.Printf("%d", 2.5)`, `fmt.Printf format %d takes an integer, not f64`},
		{`fmt.Printf("%f", 1)`, `fmt.Printf format %f takes a float, not int`},
		{`fmt.Printf("%t", 1)`, `fmt.Printf format %t takes a bool, not int`},
		{`fmt.Printf("%q", 2.5)`, `fmt.Printf format %q takes a string or a rune, not f64`},
		{`fmt.Printf("%q %q", 'A', byte(66))`, ""}, // an integer quotes as its rune
		{`fmt.Printf("[%d]", 1, 2, "three")`, `fmt.Printf call has 3 arguments, but its format reads 1`},
		{`fmt.Printf("%d %d", 1)`, `fmt.Printf format %d reads argument 2, but the call has 1`},
		{`fmt.Printf("50%")`, `the format ends in a verb with no letter`},
		{`fmt.Printf("y%5", 3)`, `the format ends in a verb with no letter`},
		{`fmt.Printf("%x %X %o %b %c %e %g", 255, u8(255), -8, 5, 'A', 2.5, f32(2.5))`, ""},
		{`fmt.Printf("%x %X %x", "hi", bs, name)`, ""}, // the bytes of a string, of a []u8 and of a type declared over string
		{`fmt.Printf("%x", 2.5)`, `fmt.Printf format %x takes an integer, a string or a []u8, not f64`},
		{`fmt.Printf("%X %x %x", e, c, lv)`, ""},                                                        // a type that prints as text counts as the string, whatever it is declared over, as in Go
		{`fmt.Printf("%X", p)`, `fmt.Printf format %X takes an integer, a string or a []u8, not Plain`}, // one that does not is no string
		{`fmt.Printf("%x", ns)`, `fmt.Printf format %x takes an integer, a string or a []u8, not []int`},
		{`fmt.Printf("%.4x %.4X %.3o %.8b", 255, 255, 8, 5)`, ""},
		{`fmt.Printf("%.2x", "hi")`, `fmt.Printf format %x takes no precision on string`},
		{`fmt.Printf("%.2X", bs)`, `fmt.Printf format %X takes no precision on []u8`},
		{`fmt.Printf("%o", "x")`, `fmt.Printf format %o takes an integer, not string`},
		{`fmt.Printf("%b", 2.5)`, `fmt.Printf format %b takes an integer, not f64`},
		{`fmt.Printf("%c", "x")`, `fmt.Printf format %c takes an integer, not string`},
		{`fmt.Printf("%.2c", 'A')`, `%c takes no precision`},
		{`fmt.Printf("%e", 1)`, `fmt.Printf format %e takes a float, not int`},
		{`fmt.Printf("%g", "x")`, `fmt.Printf format %g takes a float, not string`},
		{`fmt.Printf("%.3e %.3g %12.3e", 2.5, 2.5, 2.5)`, ""},
		{`fmt.Printf("%E", 2.5)`, `fmt has no verb %E`},
		{`fmt.Printf("%05d %02x %02X %08b %03o %08.3f %012e %08g %05v %05v", 1, 2, 3, 4, 5, 1.5, 2.5, 3.5, 7, 4.5)`, ""},
		{`fmt.Printf("%05s", "x")`, `fmt takes the 0 flag on a number only, not with %s`},
		{`fmt.Printf("%05v", "x")`, `fmt.Printf format %v takes the 0 flag on a number, not on string`},
		{`fmt.Printf("%05v", true)`, `fmt.Printf format %v takes the 0 flag on a number, not on bool`},
		{`fmt.Printf("%04x", "hi")`, `fmt.Printf format %x takes the 0 flag on a number, not on string`},
		{`fmt.Printf("%04X", bs)`, `fmt.Printf format %X takes the 0 flag on a number, not on []u8`},
		{`fmt.Printf("%#x", 1)`, `fmt takes no # flag`},
		{`fmt.Printf("%.99999999999999999999f", 2.5)`, `fmt takes a width and a precision of 1000000 at most`},
		{`fmt.Printf("%05v", c)`, `fmt.Printf format %v takes the 0 flag on a number, not on Color`},
		{`fmt.Printf("%05v", e)`, `fmt.Printf format %v takes the 0 flag on a number, not on E`},
		{`fmt.Printf("%05v", lv)`, `fmt.Printf format %v takes the 0 flag on a number, not on Level, which prints as its text`}, // a number that prints as text
		{`fmt.Printf("%08v", cel)`, `fmt.Printf format %v takes the 0 flag on a number, not on Celsius, which prints as its text`},
		{`fmt.Printf("%05x", lv)`, `fmt.Printf format %x takes the 0 flag on a number, not on Level, which prints as its text`},
		{`fmt.Printf("%.4X", lv)`, `fmt.Printf format %X takes no precision on Level`},
		{`fmt.Printf("%05d %03o %08b %c %08g %08e %08f %g %x", lv, lv, lv, lv, cel, cel, cel, cel, name)`, ""}, // the number itself, whatever its String, with a verb no string takes
		{`fmt.Printf("%+d", 1)`, `fmt takes the + flag on %v of an error only`},
		{`fmt.Printf("%+v", 1)`, `fmt.Printf format %+v takes an error, not int`},
		{`fmt.Printf("%+.3v", e)`, `fmt.Printf format %+v takes no precision`},
		{`fmt.Printf("%+8v|%-+8v", e, ref e)`, ``},
		{`fmt.Printf("%*d", 3, 1)`, `fmt takes no * width or precision`},
		{`fmt.Printf("%.2s %.3d %.1v %.4v %8.3f %-6s|", "abc", 7, 2.5, "text", 1.5, "l")`, ""},
		{`fmt.Printf("%.2v", 7)`, `%.2v takes a precision on a string or a float, not on int`},
		{`fmt.Printf("%.2q", 'A')`, `%q takes no precision on rune`},
		{`s := "%d"; fmt.Printf(s, 1)`, `fmt.Printf takes its format as a string literal or a constant`}, // a variable's text is only known when the program runs
		{`s := fmt.Sprintf("%d", "x"); print(s)`, `fmt.Sprintf format %d takes an integer, not string`},
		{`fmt.Fprintf(mut w, "%s %d", "a", 1)`, ""},
		{`fmt.Fprintf(mut w, "%s", 1)`, `fmt.Fprintf format %s takes a string, not int`},
		{`fmt.Printf("%s %v %q", e, e, e)`, ""}, // an Error type prints as its message
		{`fmt.Printf("%s %q %v", c, c, c)`, ""}, // a Stringer prints as its String
		{`fmt.Printf("%s", p)`, `fmt.Printf format %s takes a string, not Plain`},
		{`fmt.Printf("%v %d %x %s %q %f %t %c %8.2v %05d %-6s %.3q", m, m, m, m, m, m, m, m, m, m, m, m)`, ""}, // a Formatter takes every verb, with any width, precision and flag: its Format is given them
		{`fmt.Printf("%+v", m)`, `fmt.Printf format %+v takes an error, not Money`},                            // but the + flag stays an error's
		{`fmt.Printf("%+v %v %08d", fm, fm, fm)`, ""},                                                          // a Formatter that is an error prints its chain with %+v, its Format otherwise
		{`fmt.Printf("%d %x %05v", pr, pr, pr)`, ""},                                                           // a trait value whose trait refines Formatter
		{`fmt.Printf("%05s", m)`, `fmt takes the 0 flag on a number only, not with %s`},                        // the grammar's rule on the flag holds for every type
		{`fmt.Printf("%d %05v", fp, fp)`, ""},                                                                  // a type parameter bounded by Formatter
		{`fmt.Printf("%s %q %v", t, t, t)`, ""},                                                                // a type parameter bounded by Stringer
		{`fmt.Printf("%s %q %v", u, u, u)`, ""},                                                                // or by Error
		{`fmt.Printf("%v", v)`, ""},                                                                            // any type parameter prints with %v
		{`fmt.Printf("%s", v)`, `fmt.Printf format %s takes a string, not V`},
		{`fmt.Printf("%s %q", sh, fa)`, ""},                                     // a trait value whose trait refines Stringer or Error
		{`fmt.Printf("%s", n)`, `fmt.Printf format %s takes a string, not int`}, // the verb sees through a borrow
		{`fmt.Printf("%s", q)`, `fmt.Printf format %s takes a string, not int`}, // and through a pointer
		{`fmt.Printf("%s", fmt.Sprintf("%d", 1))`, ""},
		{`fmt.Printf("%s", fmt.Sprintf("%d", "x"))`, `fmt.Sprintf format %d takes an integer, not string`},
		{"fmt.Printf(`%d\\n`, 1)", ""}, // a raw string is a literal too
		{`fmt.Fprintf(mut w, "%s %d", "a")`, `fmt.Fprintf format %d reads argument 2, but the call has 1`},
		{`const f = "%d"; fmt.Printf(f, 1)`, ""}, // a constant is read as its literal
		{`const f = "%d"; fmt.Printf(f, "x")`, `fmt.Printf format %d takes an integer, not string`},
		{`const f = "%d %d"; fmt.Printf((f), 1)`, `fmt.Printf format %d reads argument 2, but the call has 1`},
		{`const k = 3; fmt.Printf(k, 1)`, `cannot use k (int) as string in format`}, // one error: the type, not the constant
	}
	for _, tt := range tests {
		src := "package p\nimport (\n\t\"fmt\"\n\t\"io\"\n)\n" +
			"struct W impl io.Writer { n int }\nfunc (w mut W) Write(p ref []byte) Result<int, io.Error> { return Ok(len(p)) }\n" +
			"struct E impl Error { m string }\nfunc (e ref E) Error() string { return e.m.Clone() }\n" +
			"struct Color impl fmt.Stringer { n int }\nfunc (c ref Color) String() string { return \"red\" }\n" +
			"struct Plain { n int }\n" +
			"trait Shape: fmt.Stringer { func (s ref Self) Area() f64 }\ntrait Fault: Error { func (f ref Self) Code() int }\n" +
			"type Name string\n" +
			"type Level int impl fmt.Stringer\nfunc (l ref Level) String() string { return \"low\" }\n" +
			"type Celsius f64 impl fmt.Stringer\nfunc (c ref Celsius) String() string { return \"hot\" }\n" +
			"struct Money impl fmt.Formatter { cents int }\nfunc (m ref Money) Format(f mut fmt.State, verb rune) { f.WriteString(\"$\") }\n" +
			"struct Fail impl Error, fmt.Formatter { code int }\nfunc (e ref Fail) Format(f mut fmt.State, verb rune) { f.WriteString(\"fail\") }\n" +
			"trait Pretty: fmt.Formatter { func (p ref Self) Width() int }\n" +
			"func f<T: fmt.Stringer, U: Error, V, F: fmt.Formatter>(w W, e E, c Color, p Plain, t T, u U, v V, sh ref Shape, fa ref Fault, n ref int, q *int, bs []u8, ns []int, name Name, lv Level, cel Celsius, m Money, fm Fail, pr ref Pretty, fp F) { " + tt.src + " }\n"
		got := checkErrors(t, src)
		switch {
		case tt.want == "" && len(got) > 0:
			t.Errorf("%s: got %q, want no error", tt.src, got)
		case tt.want != "" && (len(got) != 1 || !strings.Contains(got[0], tt.want)):
			t.Errorf("%s: got %q, want one error containing %q", tt.src, got, tt.want)
		}
	}
}

// TestFormatArgs checks the rule of calls of a function whose last
// parameter is a fmt.Args: a call writes a constant format and its
// arguments in its place, checked as Printf's, of a function, a method,
// a closure or a generic function alike, or passes on an Args; a
// deferred call so written is a deferred print; the parameter is the
// last and the only one, and takes no slice; and the Args lives in the
// statement that built it. A method's receiver is the receiver whatever
// the arguments after the format, which the Args holds as one operand:
// a result borrowed from it holds it, and an Args kept by the method is
// refused.
func TestFormatArgs(t *testing.T) {
	tests := []struct {
		src  string
		want string // a part of the one error, or "" for none
	}{
		{`info("%d %s", n, s)`, ""},
		{`info("plain")`, ""},
		{`l.Info("%v", n)`, ""},
		{`show(1, "%5.2f", 2.5)`, ""},
		{`g := func(a fmt.Args) { fmt.Printf(a) }; g("%d", n)`, ""},
		{`generic(n, "%s", s)`, ""},
		{`defer info("%d", n)`, ""},
		{`fmt.Printf(pass("%d", n))`, ""}, // an Args kept for the statement it was built in
		{`info("%d", s)`, `info format %d takes an integer, not string`},
		{`l.Info("%d %d", n)`, `l.Info format %d reads argument 2, but the call has 1`},
		{`info("%d", n, n)`, `info call has 2 arguments, but its format reads 1`},
		{`info(s, n)`, `info takes its format as a string literal or a constant`},
		{`info(s)`, `info takes its format as a string literal or a constant`},
		{`info(n)`, `cannot use n (int) as fmt.Args in argument`},
		{`info()`, `wrong number of arguments: have 0, want 1 or more`},
		{`xs := []int{1}; info("%d", xs...)`, `it takes a format and its arguments, not a slice`},
		{`a := pass("%d", n); fmt.Printf(a)`, `the Args pass(...) is called with is dropped when the statement ends`},
		{`var a fmt.Args`, `fmt.Args has no zero value`},
		{`h := hold(s); r := h.Name("%d", n); h.name = s.Clone(); print(r)`, `cannot assign to h.name: h is borrowed by r`}, // a method's receiver, whatever the arguments after the format
		{`h := hold(s); r := h.Name("none"); h.name = s.Clone(); print(r)`, `cannot assign to h.name: h is borrowed by r`},
		{`b := Box<string>{v: s.Clone()}; r := b.Get("%d %s", n, s); b.v = s.Clone(); print(r)`, `cannot assign to b.v: b is borrowed by r`},
		{`h := hold(s); h.Put("%s", fmt.Sprint(n)); fmt.Printf(h.all[0])`, `the Args h.Put(...) is called with is dropped when the statement ends`},
		{`h := hold(s); h.Put("%d", n); fmt.Printf(h.all[0])`, `the Args h.Put(...) is called with is dropped when the statement ends`},
		{`h := hold(s); xs := []fmt.Args{}; h.PutInto(mut xs, "%d", n); fmt.Printf(xs[0])`, `the Args h.PutInto(...) is called with is dropped when the statement ends`},
		{`h := hold(s); r := h.Name("%d", n); print(r)`, ""},
		{`a := 1; spawn func() { info("%d", a) }()`, ""},
	}
	for _, tt := range tests {
		src := "package p\nimport (\n\t\"fmt\"\n)\n" +
			"func info(a fmt.Args) { fmt.Printf(a) }\n" +
			"func show(width int, a fmt.Args) { fmt.Printf(a) }\n" +
			"func pass(a fmt.Args) fmt.Args { return a }\n" +
			"func generic<T>(x T, a fmt.Args) { fmt.Printf(a) }\n" +
			"struct Logger { level int }\nfunc (l ref Logger) Info(a fmt.Args) { fmt.Printf(a) }\n" +
			"struct Holder { name string; all []fmt.Args }\nfunc hold(s ref string) Holder { return Holder{name: s.Clone(), all: []fmt.Args{}} }\n" +
			"func (h ref Holder) Name(a fmt.Args) ref string { return ref h.name }\n" +
			"func (h mut Holder) Put(keep a fmt.Args) { h.all.Push(a) }\n" +
			"func (h ref Holder) PutInto(xs mut []fmt.Args, keep a fmt.Args) { xs.Push(a) }\n" +
			"struct Box<T> { v T }\nfunc (b ref Box<T>) Get(a fmt.Args) ref T { return ref b.v }\n" +
			"func f(n int, s string, l Logger) { " + tt.src + " }\n"
		got := checkErrors(t, src)
		switch {
		case tt.want == "" && len(got) > 0:
			t.Errorf("%s: got %q, want no error", tt.src, got)
		case tt.want != "" && (len(got) != 1 || !strings.Contains(got[0], tt.want)):
			t.Errorf("%s: got %q, want one error containing %q", tt.src, got, tt.want)
		}
	}
}

// TestDeferredArgs checks the fix a deferred print of an Args built in
// its statement is given: the Args is in no variable, so it is
// formatted into a string first.
func TestDeferredArgs(t *testing.T) {
	src := "package p\nimport (\n\t\"fmt\"\n)\nfunc pass(a fmt.Args) fmt.Args { return a }\nfunc f(n int) { defer fmt.Printf(pass(\"%d\", n)) }\n"
	got := checkErrors(t, src)
	if !slices.ContainsFunc(got, func(e string) bool {
		return strings.Contains(e, "format it into a string first, with fmt.Sprintf, and print the string")
	}) {
		t.Errorf("got %q, want the fix of an Args", got)
	}
}

// TestFormatParams checks where a function takes a fmt.Args: last, and
// once, and not as a variadic parameter's element.
func TestFormatParams(t *testing.T) {
	tests := []struct {
		src  string
		want string // a part of the one error, or "" for none
	}{
		{`func f(n int, a fmt.Args) {}`, ""},
		{`func f(a fmt.Args, n int) {}`, `fmt.Args is the last parameter of a function, once`},
		{`func f(a fmt.Args, b fmt.Args) {}`, `fmt.Args is the last parameter of a function, once`},
		{`type F func(a fmt.Args, n int)`, `fmt.Args is the last parameter of a function, once`},
		{`func f(a ...fmt.Args) {}`, `a variadic parameter cannot hold Args`},
	}
	for _, tt := range tests {
		src := "package p\nimport (\n\t\"fmt\"\n)\n" + tt.src + "\n"
		got := checkErrors(t, src)
		switch {
		case tt.want == "" && len(got) > 0:
			t.Errorf("%s: got %q, want no error", tt.src, got)
		case tt.want != "" && (len(got) != 1 || !strings.Contains(got[0], tt.want)):
			t.Errorf("%s: got %q, want one error containing %q", tt.src, got, tt.want)
		}
	}
}
