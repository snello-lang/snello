// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package importer

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/types"
	"github.com/snello-lang/snello/compiler/version"
)

// TestPackages loads every package of the library, so that a package
// that stops compiling fails here and not in the first program that
// imports it.
func TestPackages(t *testing.T) {
	paths := Paths()
	if len(paths) == 0 {
		t.Fatal("no packages embedded")
	}

	for _, path := range paths {
		if path == "builtin" {
			continue // documentation of the predeclared names, never imported: TestBuiltin reads it
		}

		imp := NewImporter(&types.Info{})
		pkg, err := imp.Import(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}

		if pkg.Path() != path || pkg.Name() != path[strings.LastIndex(path, "/")+1:] {
			t.Errorf("%s: loaded as %s %q", path, pkg.Name(), pkg.Path())
		}

		if got := imp.Packages(); len(got) == 0 || got[len(got)-1].Pkg != pkg {
			t.Errorf("%s: not the last package loaded", path)
		}
	}
}

// TestUses records the packages a package asked for while it was
// checked: os/exec imports fmt and io, and its spawn has the checker
// load task, which no import names.
func TestUses(t *testing.T) {
	imp := NewImporter(&types.Info{})
	if _, err := imp.Import("os/exec"); err != nil {
		t.Fatal(err)
	}

	for _, p := range imp.Packages() {
		if p.Path != "os/exec" {
			continue
		}

		for _, want := range []string{"fmt", "io", "task"} {
			if !slices.Contains(p.Uses, want) {
				t.Errorf("os/exec uses %v, without %s", p.Uses, want)
			}
		}

		return
	}

	t.Fatal("os/exec was not loaded")
}

// TestComments holds the importer to keeping comments for the packages
// Comments names and for no other: strings asked for, and io, which it
// imports, not.
func TestComments(t *testing.T) {
	imp := NewImporter(&types.Info{})
	imp.Comments = func(path string) bool { return path == "strings" }
	if _, err := imp.Import("strings"); err != nil {
		t.Fatal(err)
	}

	kept := map[string]bool{}
	for _, p := range imp.Packages() {
		kept[p.Path] = p.Syntax.Docs != nil
	}

	if !kept["strings"] || kept["io"] {
		t.Errorf("comments kept by package %v, want strings alone", kept)
	}
}

// TestImports checks a program against the library: what an import
// gives it, and the messages for a package or a name it cannot have.
func TestImports(t *testing.T) {
	tests := []struct {
		src  string
		want []string // one substring per expected error, in position order
	}{
		{"import \"math\"\nfunc f(x f64) f64 { return math.Sqrt(x) * math.Pi + math.Abs(x) + math.Min(x, 1) + math.Max(x, 1) }", nil},
		{"import m \"math\"\nfunc f(x f64) f64 { return m.Sqrt(x) }", nil},
		{"import \"math\"\nfunc f() f64 { return math.Tau }", []string{"3:28: undefined: math.Tau"}},
		{"import \"math\"\nfunc f() f64 { return math.Sqrt(2, 3) }", []string{"3:32: wrong number of arguments: have 2, want 1"}},
		{"import \"nosuch\"\nfunc f() { nosuch.New() }", []string{"2:8: package nosuch is not in the standard library"}}, // the use is not reported again
		{"import \"builtin\"\nfunc f() int { return len(\"x\") }", []string{"2:8: package builtin is not imported: its names are predeclared"}},
		{"import \"fmt\"\nfunc f() { fmt.Println(1) }", nil}, // the compiler provides fmt
		{"import (\n\t\"io\"\n\t\"os\"\n)\nfunc f(p ref string) Result<i64, io.Error> { in := os.Open(p)?; out := os.Create(p)?; n := io.Copy(mut out, mut in)?; out.Close()?; return Ok(n) }", nil},
		{"import \"os\"\nfunc f() { os.Stdout().WriteString(\"x\").Expect(\"write\"); print(len(os.Args)); os.Exit(1) }", nil}, // Exit is the compiler's, the rest the package's
		{"import \"os\"\nfunc f(p ref string) int { fd := 0; return os.open(p, mut fd) }", []string{"3:47: name open not exported by package os"}},
		{"import \"io\"\nfunc f(e io.Error) io.Kind { return e.Kind() }", nil},
		{"import \"io\"\nfunc f() io.Error { return io.Error{Op: \"open\", Path: \"p\", Msg: \"m\", kind: Other} }", []string{"3:70: kind of io.Error is not exported", "3:76: undefined: Other"}},
		{"import (\n\t\"io\"\n\t\"os\"\n)\nfunc f(p ref string) Result<string, string> { return Ok(os.ReadToString(p)?) }", []string{"? cannot pass on an error of type io.Error from a function returning Result<string, string>"}},
		{"import (\n\t\"strconv\"\n\t\"strings\"\n)\nfunc f(xs ref []string) Result<int, strconv.Error> { var b strings.Builder; b.WriteString(strings.Join(xs, \",\")); b.WriteByte('!'); return strconv.Atoi(b.String()) }", nil},
		{"import \"strings\"\nfunc f(s ref string) int { n := 0; for _, w := range strings.Fields(s) { n += w.Len() }; return n }", nil},                                                                                               // Fields yields borrows into s
		{"import (\n\t\"unicode\"\n\t\"unicode/utf8\"\n)\nfunc f(r rune) bool { p := []byte{}; utf8.AppendRune(mut p, unicode.ToUpper(r)); c, n := utf8.DecodeRune(ref p); return unicode.IsLetter(c) && n == utf8.RuneLen(c) }", nil}, // a package two levels down, named by its last element
		{"import \"unicode/utf8\"\nfunc f(p ref []byte) int { var r rune = 0; return utf8.decode(p, mut r) }", []string{"name decode not exported by package utf8"}},
		{"import \"unicode/nosuch\"\nfunc f() {}", []string{"package unicode/nosuch is not in the standard library"}},
		{"import \"strconv\"\nfunc f(s ref string) int { v := 0.0; return strconv.parseFloat(s, mut v) }", []string{"name parseFloat not exported by package strconv"}},
		{"import \"strconv\"\nfunc f(e strconv.Error) string { return e.Func.Clone() + e.Error() }", nil},
		{"import (\n\t\"fmt\"\n\t\"os\"\n)\nfunc f(n int) { fmt.Fprintln(mut os.Stderr(), \"n\", n); fmt.Fprintf(mut os.Stdout(), \"%d\\n\", n) }", nil},
		{"import (\n\t\"fmt\"\n\t\"os\"\n)\nfunc f() { fmt.Fprintln(os.Stderr(), 1) }", []string{"6:25: cannot use a value of type os.File as mut os.File in argument"}},
		{"import \"fmt\"\nfunc f(n int) { fmt.Fprintln(mut n, 1) }", []string{"3:17: cannot use int as the type parameter W of fmt.Fprintln: int does not implement Writer"}},
		{"import (\n\t\"fmt\"\n\t\"io\"\n)\nfunc f(e mut io.Error) { fmt.Fprintln(mut e, 1) }", []string{"6:26: cannot use io.Error as the type parameter W of fmt.Fprintln: io.Error does not implement Writer"}},
		{"func f(args ...ref any) {}", []string{"2:16: ...ref any is the library's printing functions' alone"}}, // the library's alone
		{"import \"arena\"\nfunc f() { a := arena.New<string>(); i := a.Insert(\"x\"); if s := a.Get(i) { print(s.Len()) }; if s := a.GetMut(i) { *s = \"y\" }; print(a.Remove(i).IsSome(), a.Len()) }", nil},
		{"import \"arena\"\nfunc f(i arena.Index<int>) bool { j := i; m := map[arena.Index<int>]int{}; m[i] = 1; return i == j && len(m) == 1 }", nil}, // Index is Copy, Eq and Hash
		{"import \"arena\"\nfunc f(a ref arena.Arena<string>, i arena.Index<int>) bool { return a.Get(i).IsSome() }", []string{"3:75: cannot use i (arena.Index<int>) as arena.Index<string> in argument"}},
		{"import \"arena\"\nfunc f(a ref arena.Arena<string>, i arena.Index<string>) bool { return a.isLive(i) }", []string{"3:74: isLive of arena.Arena<string> is not exported"}},
		{"import \"arena\"\nfunc f() int { a := arena.New(); return a.Len() }", []string{"3:21: cannot infer the type parameter T of arena.New: give it, arena.New<...>"}},
		{"import \"rc\"\nfunc f() int { a := rc.New(\"x\"); b := a.Clone(); w := a.Downgrade(); if s := a.GetMut() { *s = \"y\" }; n := a.Get().Len() + b.StrongCount() + a.WeakCount(); if up := w.Upgrade() { n += up.Get().Len() }; return n }", nil},
		{"import \"rc\"\nfunc dup<T: Clone>(x ref T) T { return x.Clone() }\nfunc f(r ref rc.Rc<int>) rc.Rc<int> { return dup(r) }", nil},             // Rc<T> is Clone for any T
		{"import \"rc\"\nfunc f() int { a := rc.New(1); b := a; return *a.Get() + *b.Get() }", []string{"3:48: use of moved value a; moved at 3:37"}}, // a handle is moved, not copied
		{"import \"rc\"\nfunc f(r ref rc.Rc<int>) ref int { return r.Get() }", nil},                                                                   // the borrow follows the receiver
		{"import \"rc\"\nfunc f(r ref rc.Rc<int>) rc.Rc<int> { return rc.Rc<int>{cell: r.cell, cellType: rc.rawMut(r.cell, r)} }", []string{"3:57: cell of rc.Rc<int> is not exported", "3:65: cell of rc.Rc<int> is not exported", "3:71: cellType of rc.Rc<int> is not exported", "3:84: name rawMut not exported by package rc", "3:93: cell of rc.Rc<int> is not exported"}}, // a handle's cell is the package's alone
		{"import (\n\t\"bufio\"\n\t\"fmt\"\n\t\"io\"\n\t\"os\"\n)\nfunc f(src mut os.File) Result<i64, io.Error> { out := os.Stdout(); w := bufio.NewWriter(mut out); fmt.Fprintln(mut w, 1); r := bufio.NewReader(mut src); n := io.Copy(mut w, mut r)?; w.Flush()?; return Ok(n) }", nil},                                                                                      // a borrow-holding writer passed to the generic functions that only borrow it
		{"import (\n\t\"bufio\"\n\t\"os\"\n)\nfunc f(src mut os.File) int { sc := bufio.NewScanner(mut src); n := 0; for sc.Scan() { n += len(sc.Bytes()) + sc.Text().Len() }; return n }", nil},
		{"import (\n\t\"bufio\"\n\t\"os\"\n)\nfunc f() { w := bufio.NewWriter(os.Stdout()); w.Flush() }", []string{"6:33: cannot use a value of type os.File as mut os.File in argument"}}, // the borrow of the temporary is not reported beside the typing error: the passes run on a body that typed
		{"import (\n\t\"bufio\"\n\t\"os\"\n)\nfunc f(ws map[string]bufio.Writer<os.File>) {}", []string{"6:11: a map cannot hold bufio.Writer<os.File>: it holds a borrow"}},
		{"import (\n\t\"bufio\"\n\t\"os\"\n)\nfunc f(src mut os.File) int { sc := bufio.NewScanner(mut src); sc.Scan(); line := sc.Bytes(); sc.Scan(); return len(line) }", []string{"cannot borrow sc as mut: sc is borrowed as ref"}},
		{"func f(x any) {}", []string{"2:10: any is only the type of a variadic parameter, ...ref any; a value of any type is a trait value"}},
		{"import \"encoding/json\"\nfunc f() bool { return json.Marshal(ref map[int]bool{1: true}).IsOk() && json.Unmarshal<map[u8]string>(\"{}\").IsOk() }", nil},                                                        // a map of integer keys is an object
		{"import \"encoding/json\"\nfunc f() bool { return json.Marshal(ref map[bool]int{true: 1}).IsOk() }", []string{"json.Marshal<map[bool]int>, json.writeValue<map[bool]int>: no arm of the match on K takes bool"}}, // one error, at the map, not one for each helper
		{"import \"encoding/json\"\nfunc f() bool { return json.Unmarshal<map[bool]int>(\"{}\").IsOk() }", []string{"json.Unmarshal<map[bool]int>, json.readValue<map[bool]int>: no arm of the match on K takes bool"}},
		{"import \"encoding/json\"\nenum E @json.Tag(\"t\") @json.Content(\"c\") { A; B(int) }\nenum U @json.Untagged { X; Y(bool) }\nfunc f() bool { return json.Marshal(ref A).IsOk() && json.Unmarshal<U>(\"true\").IsOk() }", nil}, // the layouts json writes
		{"import \"encoding/json\"\nenum E @json.Content(\"c\") { A; B(int) }\nfunc f() bool { return json.Marshal(ref A).IsOk() }", []string{"json.Marshal<E>, json.writeValue<E>, json.checkLayout<E>: json.Content needs json.Tag, the key a variant's name is written under"}},
		{"import \"encoding/json\"\nenum E @json.Untagged @json.Tag(\"t\") { A }\nfunc f() bool { return json.Unmarshal<E>(\"null\").IsOk() }", []string{"json.Unmarshal<E>, json.readValue<E>, json.checkLayout<E>: json.Untagged writes no variant's name, so it takes no json.Tag"}},
		{"import \"encoding/json\"\nenum E @json.Untagged @json.Content(\"c\") { A }\nfunc f() bool { return json.Marshal(ref A).IsOk() }", []string{"json.Untagged writes no variant's name, so it takes no json.Content"}},
		{"import \"encoding/json\"\nenum E @json.Tag(\"t\") { A; B(n int); C(int) }\nfunc f() bool { return json.Marshal(ref A).IsOk() }", []string{"json.Marshal<E>, json.writeValue<E>, json.checkLayout<E>: json.Tag writes a variant's fields beside its name, and C has an unnamed one: name it, or add json.Content"}},
		// json writes a fixed array and refuses to read one, which it would have to build; binary takes numbers of a stated size, and arrays and structs of them, a blank field among them.
		{"import \"encoding/json\"\nstruct P { RGB [3]u8; _ u16 }\nfunc f() bool { return json.Marshal(ref P{RGB: [3]u8{1, 2, 3}}).IsOk() }", nil},
		{"import \"encoding/json\"\nstruct P { RGB [3]u8 }\nfunc f() bool { return json.Unmarshal<P>(\"{}\").IsOk() }", []string{"json.Unmarshal<P>, json.readValue<P>, json.readValue<[3]u8>: json.Unmarshal builds the values it reads, and a reflecting function builds no array of a length a type parameter gives: read a slice"}},
		{"import \"encoding/json\"\nstruct P { A u8; _ [2]u8 }\nfunc f() bool { return json.Unmarshal<P>(\"{}\").IsOk() }", []string{"json.blankValue<[2]u8>: json reads a blank field of a number or a bool, the zero it holds; one of another type has no zero json can make"}},
		{"import \"encoding/binary\"\nstruct H { Magic [4]u8; _ u16; Grid [2][2]i32 }\nfunc f(p ref []byte) int { var h H; return binary.Decode(p, binary.BigEndian, mut h) ?? 0 }", nil},
		{"import \"encoding/binary\"\nstruct H { N int }\nfunc f() int { return binary.Size<H>() }", []string{"binary.Size<H>, binary.Size<int>: binary lays out numbers of a stated size: int and uint are 64 bits here and 32 elsewhere, so write i64 or u64"}},
		{"import \"encoding/binary\"\nstruct H { Name string }\nfunc f() int { return binary.Size<H>() }", []string{"binary.Size<H>, binary.Size<string>: binary lays out values of a fixed size: numbers of a stated size, floats, bools, and arrays and structs of them"}},
		{"import \"encoding/json\"\nstruct S @json.Untagged { N int }\nfunc f() bool { return json.Marshal(ref S{N: 1}).IsOk() }", []string{"json.Marshal<S>, json.writeValue<S>, json.noLayout<S>: json.Untagged lays out an enum's variants, and a struct has none"}},
		// cli refuses, where the program is compiled and once, a field its
		// command line cannot fill; a match ending in Exit and a return
		// gives the options.
		{"import (\n\t\"cli\"\n\t\"os\"\n)\nstruct O { Port int = 80 @cli.Short('p') }\nfunc f() int { o := match cli.Parse<O>(ref os.Args) { Ok(o) => o, Err(e) => { e.Exit(); return 0 } }; return o.Port }", nil},
		{"import \"cli\"\nstruct O { Name string @cli.Count }\nfunc f(a ref []string) bool { return cli.Parse<O>(a).IsOk() }", []string{"cli.Parse<O>, cli.parseCommand<O>, cli.table<O>, cli.countRole<string>: cli.Count counts a flag's uses into an integer field"}},
		{"import \"cli\"\nstruct O { Env map[string]string }\nfunc f(a ref []string) bool { return cli.Parse<O>(a).IsOk() }", []string{"cli.checkValue<map[string]string>: cli reads strings, bools, numbers, durations, an enum whose variants hold nothing, an option or a slice of these, and a type that implements cli.Value"}},
		{"import \"cli\"\nstruct O { Root string @cli.Positional @cli.Short('r') }\nfunc f(a ref []string) bool { return cli.Parse<O>(a).IsOk() }", []string{"cli.table<O>: cli.Short names a flag, and an operand marked cli.Positional is none"}},
		{"import \"cli\"\nstruct O { Command int @cli.Subcommand }\nfunc f(a ref []string) bool { return cli.Parse<O>(a).IsOk() }", []string{"cli.commandRole<int>: cli.Subcommand marks an enum of subcommands, or an option of one"}},
		{"import \"cli\"\nfunc f(a ref []string) bool { return cli.Parse<int>(a).IsOk() }", []string{"cli.table<int>: cli.Parse reads the command line into a struct"}},
		{"import \"cli\"\nenum Shape { Dot; Box(n int) }\nstruct O { Shape Shape }\nfunc f(a ref []string) bool { return cli.Parse<O>(a).IsOk() }", []string{"cli.checkValue<Shape>: cli reads an enum by its variants' names, so each variant holds nothing"}},
		{"import \"cli\"\nenum Command { Run(n int) }\nstruct O { Command Command @cli.Subcommand }\nfunc f(a ref []string) bool { return cli.Parse<O>(a).IsOk() }", []string{"cli.payloadFault<Command>: a subcommand's variant holds its options as one struct"}},
		{"import \"cli\"\nenum Command { Run(n int) }\nstruct O { Command Command? @cli.Subcommand }\nfunc f(a ref []string) bool { return cli.Parse<O>(a).IsOk() }", []string{"cli.payloadFault<Command>: a subcommand's variant holds its options as one struct"}},
		{"import \"cli\"\nstruct O { N int @cli.Positional @cli.Count }\nfunc f(a ref []string) bool { return cli.Parse<O>(a).IsOk() }", []string{"cli.table<O>: cli.Count counts a flag's uses, and an operand marked cli.Positional is none"}},
		{"import \"cli\"\nenum C { Go }\nstruct O { C C @cli.Positional @cli.Subcommand }\nfunc f(a ref []string) bool { return cli.Parse<O>(a).IsOk() }", []string{"cli.table<O>: a field is an operand, cli.Positional, or the subcommand, cli.Subcommand, not both"}},
		{"import \"cli\"\nenum C { Go }\nstruct O { C C @cli.Subcommand @cli.Short('c') }\nfunc f(a ref []string) bool { return cli.Parse<O>(a).IsOk() }", []string{"cli.table<O>: cli.Short names a flag, and the subcommand, cli.Subcommand, is none"}},
		{"import \"cli\"\nenum C { Go }\nstruct O { C C @cli.Subcommand @cli.Count }\nfunc f(a ref []string) bool { return cli.Parse<O>(a).IsOk() }", []string{"cli.table<O>: cli.Count counts a flag's uses, and the subcommand, cli.Subcommand, is none"}},
		{"import \"cli\"\nenum C { Go }\nstruct O { C C @cli.Subcommand @cli.Help(\"x\") }\nfunc f(a ref []string) bool { return cli.Parse<O>(a).IsOk() }", []string{"cli.table<O>: cli.Help on the subcommand's field is printed nowhere: write it on each variant"}},
		{"import \"cli\"\nstruct O { V int? @cli.Count }\nfunc f(a ref []string) bool { return cli.Parse<O>(a).IsOk() }", []string{"cli.countRole<int?>: cli.Count counts a flag's uses into an integer field"}},
		{"import \"os\"\nfunc f(r Result<int, string>) int { return match r { Ok(n) => n, Err(_) => os.Exit(2) } }", nil}, // Exit never returns, so the arm needs no value
		{"import \"io\"\nfunc f(k io.Kind) int { return match k { NotExist => 1, io.Exists => 3, _ => 0 } }", nil},        // variants of another package's enum, bare and qualified
		{"import \"io\"\nfunc f(k io.Kind) bool { return k == io.NotExist }", nil},
		{"import \"io\"\nfunc f(k io.Kind) int { return match k { Missing => 1, _ => 0 } }", nil}, // a name that is no variant of Kind binds, as any name would
		{"import \"io\"\nfunc f() io.Kind { return io.Kind }", []string{"3:27: io.Kind (type) is not an expression"}},
		{"struct T {}\nfunc f() int { x := T; return T }", []string{"3:21: T (type) is not an expression", "3:31: T (type) is not an expression"}},
		{"import \"sort\"\nfunc f(xs mut []int, ws mut []string) int { sort.Sort(mut xs); sort.Sort(mut ws); return sort.Search(ref xs, 3) }", nil},
		{"import \"sort\"\nstruct P { x int }\nfunc f(ps mut []P) { sort.Sort(mut ps) }", []string{"cannot use P as the type parameter T of sort.Sort: P does not implement Ord"}},
		{"import \"sort\"\nstruct P { x int }\nfunc f(ps mut []P) { sort.SortBy(mut ps, func(a ref P, b ref P) bool { return a.x < b.x }) }", nil},
		{"import \"time\"\nfunc f() time.Duration { time.Sleep(5 * time.Millisecond); return time.Since(time.Now()) + 2*time.Second }", nil},
		{"import \"time\"\nfunc f(t time.Time) bool { return t.Add(time.Minute).After(t) && t.Sub(t) == 0 }", nil},
		{"import \"time\"\nfunc f(t time.Time) i64 { return t.sec }", []string{"sec of time.Time is not exported"}},
		// A layout holds the directives of what it writes or reads, which
		// the compiler checks on each value's Format and Parse.
		{"import \"time\"\nfunc f(d time.PlainDate) string { return d.Format(\"%F %H\") }", []string{"d.Format: a PlainDate has no time of day: %H"}},
		{"import \"time\"\nfunc f() bool { return time.PlainTime.Parse(\"%d %H\", \"1 2\").IsOk() }", []string{"time.PlainTime.Parse: a PlainTime has no day: %d"}},
		{"import \"time\"\nfunc f(d time.PlainDateTime) string { return d.Format(time.RFC3339) }", []string{"d.Format: a PlainDateTime has no zone: %:z"}},
		{"import \"time\"\nfunc f() bool { return time.Parse(\"%F %Q\", \"x\").IsOk() }", []string{"time.Parse: %Q names a zone, which a Time keeps none of: read it with ParseInLocation"}},
		{"import \"time\"\nfunc f(d time.PlainDate, t time.Time) string { return d.Format(time.DateOnly) + t.Format(\"%F %Q\") + time.PlainDate.Parse(time.DateOnly, \"2026-01-31\").Unwrap().String() }", nil},
		{"func Sqrt(x f64) f64\nfunc f() f64 { return Sqrt(2) }", []string{"2:6: missing function body"}},
		// A borrow a function of another package returns is tied to the
		// argument it borrows, as one of the program's own is.
		{"import (\n\t\"bufio\"\n\t\"os\"\n)\nfunc f(file mut os.File) { r := bufio.NewReader(mut file); file.WriteString(\"x\").Expect(\"w\"); print(r.ReadByte()) }", []string{"cannot borrow file as mut: file is already borrowed as mut by r"}},
		{"import (\n\t\"bufio\"\n\t\"os\"\n)\nfunc f(file mut os.File) { r := bufio.NewReader(mut file); r.Get().WriteString(\"x\").Expect(\"w\"); print(r.ReadByte()) }", nil}, // through the Reader that holds it
		{"import (\n\t\"bufio\"\n\t\"os\"\n)\nfunc f(file mut os.File) { w := bufio.NewWriter(mut file); w.Get().WriteString(\"x\").Expect(\"w\"); w.Flush().Expect(\"f\") }", nil},
		{"import (\n\t\"bufio\"\n\t\"os\"\n)\nfunc f(file mut os.File) { r := bufio.NewReader(mut file); print(r.ReadByte()); file.WriteString(\"x\").Expect(\"w\") }", nil},                                              // the Reader's last use ends the borrow
		{"import (\n\t\"rc\"\n\t\"sync\"\n)\nfunc f() { m := sync.NewMutex(rc.New(1)); print(m) }", []string{"6:17: cannot use rc.Rc<int> as the type parameter T of sync.NewMutex: rc.Rc<int> does not implement Send"}}, // a lock holds only what may cross to another task
		{"import (\n\t\"rc\"\n\t\"sync\"\n)\nfunc f() { l := sync.NewRwLock(rc.New(1)); print(l) }", []string{"6:17: cannot use rc.Rc<int> as the type parameter T of sync.NewRwLock: rc.Rc<int> does not implement Send"}},
		{"import \"sync\"\nfunc f() { a := sync.NewArc(sync.NewMutex(make(chan int))); print(a) }", nil}, // a channel handle is Send, and a Mutex of a Send value is
	}
	for _, tt := range tests {
		f, file, err := parser.ParseFile("t.snello", []byte("package p\n"+tt.src+"\n"))
		if err != nil {
			t.Fatalf("%q: parse error: %v", tt.src, err)
		}

		info := &types.Info{}
		conf := types.Config{Importer: NewImporter(info)}
		_, err = conf.Check("", file, f, info)
		var got []string
		if list, ok := err.(scanner.ErrorList); ok {
			for _, e := range list {
				got = append(got, e.Error())
			}
		}

		if len(got) != len(tt.want) {
			t.Errorf("%q: got %d errors %q, want %d %q", tt.src, len(got), got, len(tt.want), tt.want)
			continue
		}

		for i, w := range tt.want {
			if !strings.Contains(got[i], w) {
				t.Errorf("%q: error %d = %q, want it to contain %q", tt.src, i, got[i], w)
			}
		}
	}
}

// TestRequiredVersion checks the snello line of a module a require line
// leads to, read when an import first reaches it: one written for a
// later version than this compiler's is refused by its own file, and
// one without the line, or with no module file at all, is read as
// written for the first release, without a word; a require line no
// import reaches leads to a file never read.
func TestRequiredVersion(t *testing.T) {
	root := writeTree(t, map[string]string{
		"snello.mod":                 "snello 0.1.0\nrequire later ../later\nrequire bare ../bare\nrequire none ../none\nmodule testmod\n",
		"uselater/main.snello":       "package main\n\nimport \"later/pkg\"\n\nfunc main() { pkg.F() }\n",
		"usebare/main.snello":        "package main\n\nimport (\n\t\"bare/pkg\"\n\t\"none/other\"\n)\n\nfunc main() { pkg.F(); other.G() }\n",
		"useneither/main.snello":     "package main\n\nfunc main() {}\n",
		"../later/snello.mod":        "snello 9.0.0\nmodule testmod\n",
		"../later/pkg/pkg.snello":    "package pkg\n\nfunc F() {}\n",
		"../bare/snello.mod":         "// no version\nmodule testmod\n",
		"../bare/pkg/pkg.snello":     "package pkg\n\nfunc F() {}\n",
		"../none/other/other.snello": "package other\n\nfunc G() {}\n",
	})
	load := func(dir string) error {
		names, err := SourceFiles(filepath.Join(root, dir), platform.Host())
		if err != nil {
			t.Fatal(err)
		}

		_, _, err = LoadProgram(names, platform.Host(), &types.Info{})
		return err
	}

	want := filepath.Join(root, "..", "later", ModFile) + ":1: this module needs snello 9.0.0; this is snello " + version.Current + ": upgrade the compiler" // after the position of the import that reached it
	if err := load("uselater"); err == nil || !strings.HasSuffix(err.Error(), want) {
		t.Errorf("a required module of a later version: got %v, want %q", err, want)
	}

	if err := load("usebare"); err != nil {
		t.Errorf("required modules with no line and with no file: %v", err)
	}

	if err := load("useneither"); err != nil {
		t.Errorf("a program importing no required module read one: %v", err)
	}
}

// TestCompileError reads the errors of a package that does not compile
// through the importer's read function, the editor's buffer in place of
// the disk: they keep their file and line for errors.As, while the
// message is the one a terminal shows.
func TestCompileError(t *testing.T) {
	root := writeTree(t, map[string]string{
		ModFile:          "snello 0.1.0\nmodule testmod\n",
		"lib/lib.snello": "package lib\n\n// F does nothing.\nfunc F() {}\n",
	})
	libPath := filepath.Join(root, "lib", "lib.snello")
	m, err := FindModule(root)
	if err != nil {
		t.Fatal(err)
	}

	imp := NewImporter(&types.Info{})
	imp.Module = m
	imp.Read = func(name string) ([]byte, error) {
		if name == libPath {
			return []byte("package lib\n\n// F does nothing.\nfunc F() int {}\n"), nil
		}

		return os.ReadFile(name)
	}

	_, err = imp.ImportFrom("lib", root)
	var list scanner.ErrorList
	if !errors.As(err, &list) || len(list) != 1 || list[0].Pos.Filename != libPath || list[0].Pos.Line != 4 {
		t.Fatalf("the buffer's error: %v, want it at line 4 of %s", err, libPath)
	}

	if want := "package lib does not compile:\n" + list.Error(); err.Error() != want {
		t.Errorf("the message: %q, want %q", err.Error(), want)
	}
}

// TestStdPackage finds a standard package's directory in the checkout,
// one level down and two, with the std/ above it named as the
// directory is, relative or absolute; and refuses an example's package
// and a project's own std/strings, which has the whole library beside
// it nowhere.
func TestStdPackage(t *testing.T) {
	checkout := filepath.Join("..", "..", "std")
	for _, tc := range []struct{ dir, path string }{
		{filepath.Join(checkout, "strings"), "strings"},
		{filepath.Join(checkout, "unicode", "utf8"), "unicode/utf8"},
	} {
		stdDir, path, ok := StdPackage(tc.dir)
		if !ok || path != tc.path || stdDir != checkout {
			t.Errorf("%s: got %q, %q, %v, want %q, %q", tc.dir, stdDir, path, ok, checkout, tc.path)
		}

		abs, err := filepath.Abs(tc.dir)
		if err != nil {
			t.Fatal(err)
		}

		if stdDir, _, ok := StdPackage(abs); !ok || !filepath.IsAbs(stdDir) || filepath.Base(stdDir) != stdCheckout {
			t.Errorf("%s: got %q, %v, want the absolute std/", abs, stdDir, ok)
		}
	}

	if _, _, ok := StdPackage(filepath.Join("..", "..", "examples", "packaged", "shapes")); ok {
		t.Error("an example package is seen as a standard one")
	}

	foreign := writeTree(t, map[string]string{
		ModFile:                      "snello 0.1.0\nmodule testmod\n",
		"std/strings/strings.snello": "package strings\n\nfunc N() int { return 1 }\n",
	})
	if _, _, ok := StdPackage(filepath.Join(foreign, "std", "strings")); ok {
		t.Error("a project's own std/strings is seen as the library's")
	}
}

// TestDependencyIDs keeps a dependency's packages apart from the
// program's own when the dependency is required under a name the
// program's module answers already: the module's name, which names its
// root, or a directory at its root. The program's geo returns an int
// and the dependency's a string, so that one package standing for the
// other is a type error, whichever of the two is imported first.
func TestDependencyIDs(t *testing.T) {
	for trigger, files := range map[string]map[string]string{
		"the module's name": {
			"snello.mod": "module geo\n\nsnello 0.1.0\n\nrequire lib ../lib\n",
			"geo.snello": "package geo\n\nfunc Two() int { return 99 }\n",
		},
		"a directory at the root": {
			"snello.mod":     "module app\n\nsnello 0.1.0\n\nrequire lib ../lib\n",
			"geo/geo.snello": "package geo\n\nfunc Two() int { return 99 }\n",
		},
	} {
		files["../lib/snello.mod"] = "module lib\n\nsnello 0.1.0\n\nrequire geo ../geo2\n"
		files["../lib/lib.snello"] = "package lib\n\nimport \"geo\"\n\nfunc L() string { return geo.Two() }\n"
		files["../geo2/snello.mod"] = "module geo\n\nsnello 0.1.0\n"
		files["../geo2/geo.snello"] = "package geo\n\nfunc Two() string { return \"two\" }\n"
		root := writeTree(t, files)
		for _, imports := range []string{"import \"geo\"\nimport \"lib\"", "import \"lib\"\nimport \"geo\""} {
			src := "package main\n" + imports + "\nfunc f() (int, string) { return (geo.Two(), lib.L()) }\n"
			f, file, err := parser.ParseFile(filepath.Join(root, "main.snello"), []byte(src))
			if err != nil {
				t.Fatal(err)
			}

			info := &types.Info{}
			imp := NewImporter(info)
			if imp.Module, err = FindModule(root); err != nil {
				t.Fatal(err)
			}

			if _, err := (&types.Config{Importer: imp}).Check("", file, f, info); err != nil {
				t.Errorf("%s, %q: %v", trigger, imports, err)
			}
		}
	}
}
