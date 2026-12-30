// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// madeSource is a package of variables a call makes, mainSource a main
// that names them, and varsOutput what it prints.
const (
	madeSource = `// Package made declares variables a call makes, each on its first use,
// which another package names.
package made

// Count is a number a call makes.
var Count = three()

// Names is a slice a call makes.
var Names = names()

// Table is a map a call makes.
var Table = table()

// Config is a struct a call makes.
var Config = config()

// Settings is a name and a level.
struct Settings {
	Name  string
	Level int
}

// Scaled is n times Count, a generic function the program's module
// writes, which names the package's variable as its own code does.
func Scaled<T: Copy>(n int, x T) int {
	return n * Count
}

func three() int {
	return 3
}

func names() []string {
	return []string{"a", "b", "c"}
}

func table() map[string]int {
	return map[string]int{"a": 1, "b": 2}
}

func config() Settings {
	return Settings{Name: "made", Level: 7}
}
`

	mainSource = `// Package-vars names another package's variables, each made by a call
// on its first use, in every form a body names one: its value, its
// length, an element, lent to a call, ranged over, a map's entry, a
// struct's field, in a closure, in a task and in a generic function.
// Each read finds the variable made, whichever comes first.
package main

import (
	"fmt"
	"made"
)

func total(xs ref []string) int {
	return len(xs)
}

func main() {
	n := made.Count
	fmt.Println("value", n)
	fmt.Println("length", len(made.Names))
	fmt.Println("element", made.Names[1])
	fmt.Println("lent", total(ref made.Names))
	for i, s := range ref made.Names {
		fmt.Println("range", i, s)
	}

	fmt.Println("map", len(made.Table), made.Table["b"])
	fmt.Println("field", made.Config.Name, made.Config.Level)
	read := func() int { return made.Count + len(made.Names) }
	fmt.Println("closure", read())
	match (spawn func() int { return made.Count * 2 }()).Join() {
		Ok(twice) => fmt.Println("task", twice),
		Err(p) => fmt.Println("task failed:", p.Message()),
	}

	fmt.Println("generic", made.Scaled(5, true))
}
`

	varsOutput = `value 3
length 3
element b
lent 3
range 0 a
range 1 b
range 2 c
map 2 2
field made 7
closure 6
task 6
generic 15
`
)

// try hands the error to passed: wrapped in the variant the checker
// chose, boxed as a trait value, or as it is; its failure is marked
// unlikely, so the path that goes on is laid straight.
func TestTryPasses(t *testing.T) {
	out := emitError(t)
	tests := []struct{ name, want, what string }{
		{"sn__parse", "call i1 @llvm.expect.i1(i1 ", "? marks its failure unlikely"},
		{"sn__parse", "store i32 0, ptr", "? wraps a strconv.Error in Parse, the one variant holding it"},
		{"sn__parseAny", "@sn_sn_strconv_Error_as_Error_tab", "? boxes a strconv.Error into the Error value the function returns"},
	}
	for _, tt := range tests {
		if body := irFunction(t, out, tt.name); !strings.Contains(body, tt.want) {
			t.Errorf("%s: @%s lacks %q:\n%s", tt.what, tt.name, tt.want, body)
		}
	}
}

// An index of a type narrower than a length is widened to the length's
// 64 bits before it is checked, by its sign, and a bound of a slice
// expression the same. A float converted to an integer is the IR's
// saturating conversion, which settles a float out of the type's range,
// from the float's own type to the integer's.
func TestNarrowIndexAndConversion(t *testing.T) {
	body := irFunction(t, emitSource(t, `package main
func main() {
	xs := []int{1, 2, 3}
	var u u8 = 1
	var s i16 = 2
	var f f32 = 1.5
	g := 2.5
	print(xs[u], xs[s], len(xs[u:s]), u8(g), i64(f), u32(f))
}`), "sn_main")
	for _, want := range []string{
		"zext i8 %", " to i64", "sext i16 %", "icmp ult i64 %",
		"call i8 @llvm.fptoui.sat.i8.double(double %", "call i64 @llvm.fptosi.sat.i64.float(float %", "call i32 @llvm.fptoui.sat.i32.float(float %",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("main lacks %q:\n%s", want, body)
		}
	}

	for _, plain := range []string{"fptosi float", "fptoui double", "icmp ult i8", "icmp ult i16"} {
		if strings.Contains(body, plain) {
			t.Errorf("main holds %q, an index compared in its own width or a conversion left undefined out of range:\n%s", plain, body)
		}
	}
}

// A conversion of a []byte to a string copies the bytes of a variable
// code reads after it, which keeps them, and moves into the string the
// bytes of a temporary, a call's result or a literal, and of a variable
// no code reads after it; the other way, a string variable no code reads
// after gives its block to the slice.
func TestBytesIntoString(t *testing.T) {
	out := emitSource(t, `package main
func built() []byte { return []byte("built") }
func main() {
	b := []byte("abc")
	s := string(take(mut b))
	u := string(b)
	v := string(built())
	print(s, u, v, len(b))
}`)
	body := irFunction(t, out, "sn_main")
	if strings.Count(body, "@sn_bytes_into_string(") != 2 || strings.Count(body, "@sn_string_clone(") < 1 {
		t.Errorf("the temporaries do not move and the variable read after does not copy:\n%s", body)
	}

	out = emitSource(t, `package main
func main() {
	b := []byte("abc")
	b.Push('d')
	u := string(b)
	r := "xyz".Clone()
	back := []byte(r)
	print(u, len(back))
}`)
	body = irFunction(t, out, "sn_main")
	if strings.Count(body, "@sn_bytes_into_string(") != 1 || strings.Count(body, "@sn_string_into_bytes(") != 1 {
		t.Errorf("the variables no code reads after do not give their bytes over:\n%s", body)
	}
}

func TestConstantTableIsCopiedFromTheModule(t *testing.T) {
	out := emitSource(t, `package main
func pick(n int) f64 {
	tab := [4]f64{1, 10, 100, 1000}
	return tab[n&3]
}
func built(n int) int {
	xs := [2]int{n, 1}
	return xs[n&1]
}
func zeros(n int) u8 {
	buf := [4096]u8{}
	return buf[n&4095]
}
func main() {
	print(pick(2), built(1), zeros(3))
}`)
	if !strings.Contains(out, "private unnamed_addr constant [4 x double]") || !strings.Contains(irFunction(t, out, "sn__pick"), "@llvm.memcpy") {
		t.Errorf("the table of constants is not copied from a constant of the module:\n%s", out)
	}

	if strings.Contains(irFunction(t, out, "sn__zeros"), "@llvm.memcpy") || !strings.Contains(irFunction(t, out, "sn__zeros"), "@llvm.memset") {
		t.Errorf("an array of zeros, large, is not zeroed with memset:\n%s", irFunction(t, out, "sn__zeros"))
	}

	if strings.Contains(irFunction(t, out, "sn__built"), "@llvm.memcpy") {
		t.Errorf("an array with a computed element is copied from a constant:\n%s", irFunction(t, out, "sn__built"))
	}
}

// TestPackageVariables builds a program whose main names another
// package's variables, each made by a call on its first use, in every
// form a body names one, in both builds: each read goes through the
// variable's getter and finds it made, where a read of its cell would
// find the zero it holds before, a slice of no length or a map of no
// table.
func TestPackageVariables(t *testing.T) {
	files := map[string]string{
		"snello.mod":       "snello 0.1.0\nmodule testmod\n",
		"made/made.snello": madeSource,
		"main.snello":      mainSource,
	}

	dir := filepath.Join(t.TempDir(), "vars")
	for name, src := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for _, debug := range []bool{false, true} {
		out, stderr, code := runDir(t, dir, debug)
		if out != varsOutput || code != 0 {
			t.Errorf("debug=%v printed:\n%s--- stderr ---\n%s--- exit %d, want ---\n%s", debug, out, stderr, code, varsOutput)
		}
	}
}

// TestDeclaredPointersConvertAsTheirWord converts between *string and a
// type declared over it, by value and lent: a value goes as the pointer
// it is, with no read through it, and one lent goes as the address of
// the slot that holds the pointer.
func TestDeclaredPointersConvertAsTheirWord(t *testing.T) {
	out := emitSource(t, `package main
type Name *string
func take(n Name) {}
func give(p *string) {}
func look(n ref Name) {}
func read(p ref *string) {}
func byValue(p *string, n Name) { take(p); give(n) }
func lent(p *string, n Name) { look(p); read(n); read(ref n) }
func main() { byValue(&"a".Clone(), &"b".Clone()); lent(&"c".Clone(), &"d".Clone()) }`)
	for _, name := range []string{"byValue", "lent"} {
		body := irFunction(t, out, "sn__"+name)
		if strings.Contains(body, "load %sn_string") {
			t.Errorf("@sn__%s reads through a pointer it only passes on:\n%s", name, body)
		}
	}

	lent := irFunction(t, out, "sn__lent")
	for _, callee := range []string{"look", "read"} {
		if !strings.Contains(lent, "@sn__"+callee+"(ptr %s") {
			t.Errorf("@sn__lent does not lend %s the slot of the pointer:\n%s", callee, lent)
		}
	}
}
