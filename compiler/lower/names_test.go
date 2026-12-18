// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package lower

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
	"github.com/snello-lang/snello/runtime"
)

// TestCodeSection holds the section a backend writes a program's code
// into to the one the runtime looks for: the header's mark names it on
// every system, the scheduler reads it by that name on Linux and from
// the loader on macOS, and on Windows its two marks sort before and
// after it. Were the names to part, a program's tasks would no longer
// be preempted, and nothing else would say so.
func TestCodeSection(t *testing.T) {
	files := runtime.Files()
	header, sched := string(files["snello.h"]), string(files["sched.c"])
	for _, system := range []string{platform.Darwin, platform.Linux, platform.Windows} {
		if name := CodeSection(system); !strings.Contains(header, `text=\"`+name+`\"`) {
			t.Errorf("%s: the runtime's header opens no section named %s", system, name)
		}
	}

	if name := CodeSection("freebsd"); name != CodeSection(platform.Linux) {
		t.Errorf("another system's section is %s, want an ELF binary's, %s", name, CodeSection(platform.Linux))
	}

	if elf := CodeSection(platform.Linux); !strings.HasPrefix(elf, ".") || !strings.Contains(sched, `code_section[] = "`+elf+`"`) {
		t.Errorf("the scheduler does not read %s by its name, or the name is one a C program could write, which a link keeps every function of", elf)
	}

	parts := strings.Split(CodeSection(platform.Darwin), ",")
	if len(parts) < 2 || !strings.Contains(sched, `"`+parts[0]+`", "`+parts[1]+`"`) {
		t.Errorf("the scheduler does not ask the loader for %v", parts)
	}

	pe := CodeSection(platform.Windows)
	first, last := pe[:len(pe)-1]+"a", pe[:len(pe)-1]+"z"
	if !(first < pe && pe < last) || !strings.Contains(sched, `"`+first+`"`) || !strings.Contains(sched, `"`+last+`"`) || !strings.Contains(sched, `"`+pe+`"`) {
		t.Errorf("the scheduler's marks do not sort around %s as %s and %s", pe, first, last)
	}
}

// TestMangle writes types as fragments of symbols: a signature with no
// parameter and with several, a tuple, a type made of others, and a
// prefixed symbol, which is the prefix and the fragment; a declared
// type's and a function's symbols are kept on them once made, an
// instance's own, and the predeclared Ordering, shared by every check
// in the process, keeps none.
func TestMangle(t *testing.T) {
	f, file, err := parser.ParseFile("t.snello", []byte(`package main
struct Pair<T> { a T; b T }
func f() {}
func main() {}`))
	if err != nil {
		t.Fatal(err)
	}

	pkg, err := (&types.Config{}).Check("", file, f, nil)
	if err != nil {
		t.Fatal(err)
	}

	pair := pkg.Scope().Lookup("Pair").(*types.TypeName)
	fn := pkg.Scope().Lookup("f").(*types.Func)
	intT := types.Typ[types.Int]
	named := func(name string) types.Type {
		return types.NewNamed(types.NewTypeName(token.NoPos, name, nil), types.NewStruct(nil), nil)
	}
	param := func(typ types.Type) *types.Var { return types.NewVar(token.NoPos, "p", typ) }
	tests := []struct {
		t    types.Type
		want string
	}{
		{types.NewSignature(nil, nil, types.Unit), "fn0_unit"},
		{types.NewSignature(nil, nil, intT), "fn0_int"},
		{types.NewSignature(nil, []*types.Var{param(intT), param(types.Typ[types.String])}, types.Unit), "fn2_int_string_unit"},
		{types.NewTuple(intT, types.Typ[types.String]), "tup2_int_string"},
		{types.NewOption(types.NewSlice(types.NewRef(intT, false))), "opt_slice_ref_int"},
		{types.NewMap(types.Typ[types.String], types.NewRef(intT, true)), "map_string_mut_int"},
		{types.NewArray(intT, 3), "array_3_int"},
		{types.NewLength(1024), "len1024"}, // a length an instance gives, among its arguments
		{types.NewChan(types.SendRecv, intT), "chan_int"},
		{types.NewChan(types.SendOnly, intT), "sendchan_int"},
		{types.NewChan(types.RecvOnly, intT), "recvchan_int"},
		{types.NewResult(intT, types.Typ[types.String]), "res_int_string"},
		{types.Ordering, "Ordering"},
		{types.Instantiate(pair.Type().(*types.Named), []types.Type{intT}), "sn_g4Pair_int"},
		{types.NewSlice(types.Ordering), "slice_8Ordering"},        // a name inside after its length
		{types.NewTuple(named("A_x"), named("B")), "tup2_3A_x_1B"}, // one with an underscore after its length, so that
		{types.NewTuple(named("A"), named("x_B")), "tup2_1A_3x_B"}, // these two are two
	}
	for _, tt := range tests {
		if got := Mangle(tt.t); got != tt.want {
			t.Errorf("Mangle(%s) = %q, want %q", tt.t, got, tt.want)
		}

		if got, want := Symbol("sn_drop_", tt.t), "sn_drop_"+tt.want; got != want {
			t.Errorf("Symbol(sn_drop_, %s) = %q, want %q", tt.t, got, want)
		}
	}

	inst := types.Instantiate(pair.Type().(*types.Named), []types.Type{intT})
	if inst.Symbol() != "sn_g4Pair_int" {
		t.Errorf("the instance's symbol is %q after NamedName, want it kept", inst.Symbol())
	}

	if got := NamedName(inst); got != "sn_g4Pair_int" {
		t.Errorf("NamedName again = %q, want sn_g4Pair_int", got)
	}

	if got := FuncName(fn); got != "sn__f" || fn.Symbol() != "sn__f" {
		t.Errorf("FuncName(f) = %q with %q kept, want sn__f both", got, fn.Symbol())
	}

	if types.Ordering.Symbol() != "" || types.Ordering.Obj().Symbol() != "" {
		t.Errorf("Ordering keeps a symbol, %q and %q, and is shared by every check", types.Ordering.Symbol(), types.Ordering.Obj().Symbol())
	}
}

// TestMethodName writes the symbols of methods. One of a type the
// program's own package declares is in the program's space, its type
// after its length, so that no name the program chooses for a type and
// a method makes one of the runtime's, sn_on_stack from on.stack, nor
// one of the program's functions, with_room_deep from with.room_deep;
// two types and methods that join into one string stay two. A
// predeclared type's method keeps the runtime's name, which the runtime
// defines, and an instance's its own space.
func TestMethodName(t *testing.T) {
	f, file, err := parser.ParseFile("t.snello", []byte(`package main
struct on { n int }
struct with { n int }
struct with_room { n int }
struct in_place { n int }
struct Pair<T> { a T; b T }
func with_room_deep() {}
func main() {}`))
	if err != nil {
		t.Fatal(err)
	}

	pkg, err := (&types.Config{}).Check("", file, f, nil)
	if err != nil {
		t.Fatal(err)
	}

	named := func(name string) types.Type { return pkg.Scope().Lookup(name).(*types.TypeName).Type() }
	pair := named("Pair").(*types.Named)
	function := FuncName(pkg.Scope().Lookup("with_room_deep").(*types.Func))
	tests := []struct {
		recv types.Type
		name string
		want string
	}{
		{named("on"), "stack", "sn__2on_stack"},
		{types.NewRef(named("on"), false), "stack", "sn__2on_stack"}, // the receiver's value type
		{named("with"), "room_deep", "sn__4with_room_deep"},
		{named("with_room"), "deep", "sn__9with_room_deep"},
		{named("on"), "stack_bounded", "sn__2on_stack_bounded"}, // a trait's default method, its trait's name before its own
		{types.Typ[types.String], "Contains", "sn_string_Contains"},
		{types.Instantiate(pair, []types.Type{types.Typ[types.Int]}), "swap", "sn_sn_g4Pair_int_swap"},
	}
	seen := map[string]bool{function: true}
	for _, tt := range tests {
		got := MethodName(tt.recv, tt.name)
		if got != tt.want {
			t.Errorf("MethodName(%s, %s) = %q, want %q", tt.recv, tt.name, got, tt.want)
		}

		if tt.recv != types.Typ[types.String] && strings.HasPrefix(got, "sn_") && !strings.HasPrefix(got, programSpace) && !strings.HasPrefix(got, "sn_sn_") {
			t.Errorf("MethodName(%s, %s) = %q, in the runtime's space", tt.recv, tt.name, got)
		}

		if _, ref := tt.recv.(*types.Ref); !ref && seen[got] {
			t.Errorf("MethodName(%s, %s) = %q, a symbol already written", tt.recv, tt.name, got)
		}

		seen[got] = true
	}

	if got := TypeSymbol(named("in_place")) + "_as_Shape"; got != "sn__8in_place_as_Shape" {
		t.Errorf("a trait table's symbol is %q, want sn__8in_place_as_Shape, out of the runtime's sn_in_place_", got)
	}
}

// TestAnnouncedName writes the stub of a bound function, sn_announced_
// and the function's symbol, which no package's symbol begins with.
func TestAnnouncedName(t *testing.T) {
	f, file, err := parser.ParseFile("t.snello", []byte("package tally\nfunc open() {}\n"))
	if err != nil {
		t.Fatal(err)
	}

	pkg, err := (&types.Config{}).Check("tally", file, f, nil)
	if err != nil {
		t.Fatal(err)
	}

	fn := pkg.Scope().Lookup("open").(*types.Func)
	if got, want := AnnouncedName(fn), "sn_announced_snm_tally_open"; got != want {
		t.Errorf("AnnouncedName = %q, want %q", got, want)
	}

	if !strings.HasPrefix(FuncName(fn), PathPrefix("tally")) || strings.HasPrefix(FuncName(fn), "sn_") {
		t.Errorf("a package's function %s begins as a stub's might, sn_", FuncName(fn))
	}
}

// TestPathPrefix writes the symbol prefix of import paths, a package of
// the program's own and a standard one, and refuses two paths that
// would share one.
func TestPathPrefix(t *testing.T) {
	tests := []struct{ path, prefix, std string }{
		{"shapes", "snm_shapes_", "sn_shapes_"},
		{"fmt", "snm_fmt_", "sn_fmt_"},
		{"net/http", "snm_net__http_", "sn_net__http_"},
		{"app/shapes", "snm_app__shapes_", "sn_app__shapes_"},
		{"my-app", "snm_my_app_", "sn_my_app_"},
	}
	for _, tt := range tests {
		if got := PathPrefix(tt.path); got != tt.prefix {
			t.Errorf("PathPrefix(%q) = %q, want %q", tt.path, got, tt.prefix)
		}

		if got := StdPrefix(tt.path); got != tt.std {
			t.Errorf("StdPrefix(%q) = %q, want %q", tt.path, got, tt.std)
		}
	}

	if err := CheckPrefixes([]Library{{Path: "fmt"}, {Path: "app/a.b"}, {Path: "app/a_c"}}); err != nil {
		t.Errorf("distinct prefixes: %v", err)
	}

	err := CheckPrefixes([]Library{{Path: "app/a.b"}, {Path: "app/a_b"}})
	if want := "import paths app/a.b and app/a_b would share one symbol prefix"; err == nil || err.Error() != want {
		t.Errorf("shared prefix: got %v, want %q", err, want)
	}
}

// TestDisplayName holds the name a trace gives a function: a method
// with its type, a function of a package with the package, main's
// functions bare, and a generic instance with its arguments.
func TestDisplayName(t *testing.T) {
	f, file, err := parser.ParseFile("t.snello", []byte(`package main
struct Grid { n int }
func (g ref Grid) At(i int) int { return g.n + i }
func render() {}
func stow<T>(v T) T { return v }
func main() {}`))
	if err != nil {
		t.Fatal(err)
	}

	pkg, err := (&types.Config{}).Check("", file, f, nil)
	if err != nil {
		t.Fatal(err)
	}

	grid := pkg.Scope().Lookup("Grid").(*types.TypeName)
	at := grid.Type().(*types.Named).Method("At")
	if got := DisplayName(at, RecvType(at.Type().(*types.Signature)), nil); got != "Grid.At" {
		t.Errorf("a method is named %q, want Grid.At", got)
	}

	if got := DisplayName(pkg.Scope().Lookup("render").(*types.Func), nil, nil); got != "render" {
		t.Errorf("a function of main is named %q, want render", got)
	}

	if got := DisplayName(pkg.Scope().Lookup("stow").(*types.Func), nil, []types.Type{types.Typ[types.Int]}); got != "stow[int]" {
		t.Errorf("an instance is named %q, want stow[int]", got)
	}

	if got := RecvType(pkg.Scope().Lookup("render").(*types.Func).Type().(*types.Signature)); got != nil {
		t.Errorf("a function has a receiver type %v", got)
	}
}

// TestSourceName holds a file's name in the line tables to the path the
// compiler read it from, and a file of the standard library's to its
// name under StdSources, which no file of the user's has: its package's
// path and its base name, the same whether it was read from the
// compiler's copy or from a checkout's std/, an external test package's
// file named in its package's directory.
func TestSourceName(t *testing.T) {
	if got := SourceName("src/prog/main.snello", ""); got != "src/prog/main.snello" {
		t.Errorf("a program's file is named %q", got)
	}

	if got := SourceName("json/json.snello", "encoding/json/json.snello"); got != StdSources+"encoding/json/json.snello" {
		t.Errorf("a file of the standard library's is named %q", got)
	}

	files := token.NewFileSet()
	fmtFile, ownFmt := files.AddFile("fmt/fmt.snello", 1), token.NewFileSet().AddFile("fmt/fmt.snello", 1)
	checkout := files.AddFile(filepath.Join(string(filepath.Separator)+"src", "std", "rc", "rc.snello"), 1)
	external := files.AddFile(filepath.Join("..", "std", "unicode", "utf8", "utf8_test.snello"), 1)
	std := StdFiles([]Library{{Path: "fmt", File: fmtFile, Std: true}, {Path: "fmt", File: ownFmt}, {Path: "rc", File: checkout, Std: true}, {Path: "unicode/utf8_test", File: external, Std: true}})
	for file, want := range map[*token.File]string{fmtFile: "fmt/fmt.snello", ownFmt: "", checkout: "rc/rc.snello", external: "unicode/utf8/utf8_test.snello"} {
		if std[file] != want {
			t.Errorf("%s is named %q under the library, want %q", file.Name(), std[file], want)
		}
	}
}

// TestBasicAndCaseNames holds the C names the backend describes a value
// by: a basic type's, and an enum's tag and cases'.
func TestBasicAndCaseNames(t *testing.T) {
	for kind, want := range map[types.BasicKind]string{types.Int: "sn_int", types.Bool: "bool", types.String: "sn_string", types.Uint8: "uint8_t", types.Float64: "double"} {
		if got := BasicName(types.Typ[kind]); got != want {
			t.Errorf("BasicName(%v) = %q, want %q", kind, got, want)
		}
	}

	shape := types.NewNamed(types.NewTypeName(token.NoPos, "Shape", nil), nil, nil)
	if got := TagName(shape); got != "sn_tag_Shape" {
		t.Errorf("TagName = %q", got)
	}

	if got := CaseName(shape, types.NewVariant(token.NoPos, "Rect", shape, 1, nil)); got != "sn_case_5_Shape_Rect" {
		t.Errorf("CaseName = %q", got)
	}
}
