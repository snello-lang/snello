# 3. Basics

This chapter is the shape of a Snello program: files, names, values, functions and control flow. Everything later in the book is built from these parts.

## A program

```go
package wordfreq

import (
    "fmt"
    "os"
)

struct Count {
	word string
	n    int
}

func main() {
    text := os.ReadToString("input.txt").Expect("read input")
    counts := map[string]int{}
    for _, w := range text.Fields() {
        counts[w.ToLower()] += 1
    }
    fmt.Println(len(counts))
}
```

A file starts with `package`, then its imports, then declarations in any order. Imports are grouped in parentheses, one per line or separated by `;`, and every imported package is referred to by its name: `fmt.Println`, `os.Exit`. Chapter 14 lists the packages. A program starts at `func main()`, in the package that declares it, whatever its name: `main` takes no parameters and gives no result, since the program calls it with none, `func main must have no type parameters, no parameters and no results`, and reads its arguments from `os.Args`.

Names that start with a capital letter are exported from their package; the others are private to it. Comments run from `//` to the end of the line. A statement ends at the end of its line; a line ends after a name, a literal, a closing bracket, `?` or `>`, so a comparison or a shift keeps its right operand on the same line as the operator. Braces open on the line of the `func`, `if` or `for` they belong to.

## Variables

```go
count := 0
var x, y int = 1, 2
path := []string{}
s := Stack{}            // zero value: every field at its zero value
```

`:=` declares a variable and infers its type from the value. `var` declares with a type written out, and a variable declared without a value starts at its type's zero value: `0`, `false`, `""`, `None`, an empty slice or map, a struct with every field at its zero value. A type whose zero would be empty, a pointer, a channel or a type with a `Drop`, has no zero value, and a variable of it is declared with its value; chapter 18 says which and why. Assignment is `=`, and compound assignment is `+=`, `-=` and the rest. `const` declares a value the compiler computes, as the next section says. A `var` at the top level of a file is a package variable: every task of the program can read it and none can assign it, and a value that must change while shared is held in a `sync.Counter`, a `sync.Atomic` or a lock, as chapter 10 says; its initializer may be a call, which runs once, the first time the variable is used.

Assigning a value to a new name hands the value over. For a number or a `bool` nothing is lost: `y := x` leaves both names usable. For a string, a slice, a struct or anything else that owns memory, `t := s` moves the value to `t`, and `s` cannot be used afterwards. Chapter 5 explains the rule; most code never meets it, because a value usually flows forward from where it is made to where it is needed.

## Constants

```go
const KB = 1 << 10
const Greeting = "hello, " + Name
var buffer [4 * KB]byte
```

`const` names a value the compiler computes from literals, other constants, the operators and conversions between number types, at the top level of a file or inside a function, and an array's length is such a value too. The compiler refuses a constant its type cannot hold, and the constants of a package may be declared in any order. [Chapter 21](21-constants.md) says what a constant may be made of, how it is computed, and what is refused.

## Numbers

| Kind | Types |
|---|---|
| Signed integers | `i8`, `i16`, `i32`, `i64`, `int` |
| Unsigned integers | `u8`, `u16`, `u32`, `u64`, `uint` |
| Floating point | `f32`, `f64` |
| Aliases | `byte` is `u8`, `rune` is `i32` |

`int` and `uint` are the word size of the machine, and `int` is the type of an index and a length. There is no `uintptr`, no `i128` and no complex type.

A literal takes the type its context asks for, and a conversion is a call of the type name:

```go
v := f64(first - '0')               // first is a byte; v is f64
v = v*10 + f64(l.src[l.pos] - '0')  // 10 is f64 because v is
n = n*10 + int(c - '0')
```

A literal never carries a type of its own into an expression: `10` is an `f64` in the second line because `v` is, and an `int` in the third because `n` is. Mixing two number types in one expression needs a conversion. Integer arithmetic wraps on overflow, at the width of its type: a `u8` holding 255 plus one is 0 wherever the sum is read. A number written down does not wrap: a literal its type cannot hold is refused, `256 does not fit in a u8, which holds 0 to 255`, and a minus sign before a literal makes it the negative number, so `-128` is an `i8` and `128` is not. An integer is written in base ten, or after `0x`, `0o` or `0b` in base sixteen, eight or two; one that begins with a zero and no letter is in base eight too, as in Go, so `0755` is 493, and `08` is refused for its digit, `invalid digit '8' in octal literal 08`. A float converted to an integer type drops its fraction; a float past the type's range gives the nearest end of it, `u8(300.7)` is 255 and `u8(-5.5)` is 0, and a float that is not a number gives 0. A shift by the width of the type or more gives 0, or -1 for a negative number shifted right, and the count has the type of the number shifted. Float arithmetic rounds each operation on its own, so a program prints the same digits on every processor. Checked arithmetic is a method that returns `T?`, `None` where the operator would wrap: `big.CheckedAdd(1)`, `CheckedSub` and `CheckedMul`, on every integer type (chapter 8). Every integer type also has `Clamp(lo, hi)`, and the signed ones `Abs()`, whose minimum stays itself, as the arithmetic wraps.

## Booleans and strings

`bool` has `true` and `false`, with `&&`, `||` and `!`.

A `string` is a sequence of UTF-8 bytes that owns its memory and never changes. `len(s)` is its length in bytes and `s[i]` is a byte; `for i, r := range s` walks its runes, the code points, each of type `rune`, as chapter 19 describes. Character literals such as `'+'` and `'0'` take the type the context asks for, usually `byte`.

```go
for l.pos < len(l.src) && l.src[l.pos] == ' ' { l.pos += 1 }
c := l.src[l.pos]
text := l.src[start:l.pos]
target := tmp.path + "/copy.txt"
```

`s[a:b]` lends a piece of the string, as a `ref string`, for as long as the original is around; it copies nothing (chapter 6). `+` reads both sides and builds a new string. The operations on strings are methods on the value: `s.Fields()`, `s.Split("\n")`, `s.SplitOnce("=")`, `s.Trim()`, `s.HasPrefix(p)`, `s.Contains(t)`, `s.ToLower()`, and `s.Clone()` makes an owned copy. Chapter 9 lists them.

## Functions

```go
func Copy(src ref string, dst ref string) Result<i64, error> { ... }

func popMin(n *Node) (*Node, *Node?) {
    match take(mut n.left) {
        None    => { right := take(mut n.right); return (n, right) },
        Some(l) => { min, rest := popMin(l); n.left = rest; return (min, Some(n)) },
    }
}
```

A function is declared with `func`, its parameters are named before their types, and names that share a type are grouped: `func(from, to NodeID, w int)`. Several results are written as a tuple type, `(*Node, *Node?)`, returned as a tuple, `return (n, right)`, and taken apart at the call, `min, rest := popMin(l)`. A return gives one value, so the statement `return n, right`, without the parentheses, is refused with the form to write: `return gives one value, and several are one tuple: write return (a, b)`. In a match arm and after `??`, a comma after the return's value ends the arm or the element it stands in, so several values are a tuple there too.

A parameter says how the function takes its argument. `src ref string` reads it; `out mut File` changes it in place; a plain `n *Node` takes ownership of it. Chapter 6 covers the three modes. Until then, read `ref` as "borrowed to read" and `mut` as "borrowed to change".

The last parameter may take any number of arguments, `func Sum(xs ...int) int`, called `Sum(1, 2, 3)` or `Sum(nums...)`; `...ref T` borrows them instead of taking them. [Chapter 22](22-variadic-functions.md) covers both forms.

Function literals are closures. A closure that only reads a variable borrows it; one that assigns to it borrows it mutably; one that consumes it takes it, which only a closure that runs once where it is written may do, called there, deferred or spawned (chapter 6):

```go
count := 0
t.Walk(0, func(n ref Node) { count += 1 })
fmt.Println(count)                 // 3
```

## Control flow

`if`, `for`, `break`, `continue`, `return` and `defer` take braces and no parentheses around their conditions. Snello has no `switch`: `match`, chapter 4, does its work, on a value, `match x { 1 | 2 => ... }`, checking that every case is covered, and with no value on conditions, `match { x > 0 => ... }`, the first that holds; the word is reserved, and the compiler says so when it meets one. `break` ends the innermost loop and `continue` goes to its next iteration, wherever they stand inside it: a `match` or a `select` is not a loop and does not catch them, and outside a loop both are errors. An `if` may start with a statement: `if x := f(); x > 0 {`. `for` has three forms, an endless `for {`, a condition `for cond {`, and a counter `for i := 0; i < n; i += 1 {`, and a range form: `for i := range xs` yields indexes, `for i, x := range xs` indexes and elements, `for k, v := range m` keys and values, `for x := range ch` the values received from a channel, and `for range ch` receives and discards them. A range also runs over an iterator, any value with a `Next` method that returns the next item or `None`, and over a collection lent, through the method that gives its iterator: `for i, v := range ref a` walks an arena, chapter 13, and `for v := range ref s` a set, chapter 9, each calling the collection's `Iter`, or `IterMut` for one lent with `mut`.

```go
for i := 0; i < len(s); i += 1 {
    c := s[i]
    if c < '0' || c > '9' { return None }
    n = n*10 + int(c - '0')
}

for _, k := range []int{5, 3, 8, 1, 4} { t.Insert(k, fmt.Sprint(k)) }
```

`if` is also an expression when every branch yields a value, and then the `else` is required:

```go
pat := if ci { "(?i)" + p } else { p.Clone() }
```

`if x := opt {`, a short declaration followed directly by `{`, is a binding, not an init statement. It binds `x` when the optional `opt` holds a value and skips the block when it does not; the `;` tells the two forms apart. Chapter 8 covers optionals, and chapter 4 covers `match`, which handles enums and replaces most uses of `switch`.

`defer` runs a call when the enclosing function ends, by a return, after the return value is computed, or by a panic. The arguments are evaluated where the `defer` stands, but for a variable lent to a `ref` parameter, which the call reads as it is when the call runs, chapter 6 says why; several deferred calls run last first, as in Go; chapter 5 says how they run beside the drops of values. `spawn f(x)` starts a task running the call; chapter 10 covers it. Both take a call and nothing else.

## Order of evaluation

Everything is evaluated left to right: a call's arguments, a literal's elements, the two sides of an operator. An assignment evaluates, left to right, the indexes and keys of the places it writes, then the values it writes, and only then stores them:

```go
xs[i], i = 5, 2          // writes xs at the old i, then sets i
m[next()] = next()       // the first call gives the key, the second the value
n["a"] = len(n)          // len counts no entry for "a": the entry is made by the store
```

The rest of a place, the borrow it is written through, `*r`, the struct a field is in, a call that gives it, is reached at the store, after every value is made, and the compiler checks the assignment in that order: `*r = drained(v)` is refused when `r` borrows from `v`, since `drained` takes `v` before the store writes through `r`.

A compound assignment reads its place first, as the left operand of the operator it stands for, then evaluates its value, and only then reaches the place again to store. `c += tick(mut c)` adds to `c` as it was before `tick` ran; `s += f(mut s)` appends to the old text, and `m["a"] += f(mut m)` adds to the entry as it was, the zero value when there was none, the entry made by the store. A value that grows the slice the place is in, `xs[0] += grow(mut xs)`, has the sum written into the slice as it is after the growth.

`&&` and `||` evaluate their right side only when the left one leaves the answer open, as in Go.

## Built-in functions

`len` gives the length of a slice, map or string and `cap` the capacity of a slice; `make` builds a slice, map or channel of a given size; `panic` stops the program with a message; `min` and `max` give the least and the greatest of two or more numbers of one type; `print` is a debugging aid, and `fmt.Println` is the one to use for output. `take(mut place)` moves a value out of a field or element and leaves the zero value behind; it belongs to chapter 5. `fields`, `variants`, `attr` and `refuse` belong to reflection, chapter 24: `refuse` refuses a program where it is compiled, with a message.

Slices and maps have methods rather than functions: `xs.Push(v)`, `m.Remove(k)` (chapter 9). `&expr` allocates a value on the heap (chapter 7). There is no `nil`: a value that may be absent has type `T?` (chapter 8).
