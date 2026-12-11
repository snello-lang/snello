# Appendix A. Keywords and grammar notes

## Keywords

Thirty words are reserved and cannot be used as names.

| | | | | |
|---|---|---|---|---|
| `break` | `case` | `chan` | `const` | `continue` |
| `default` | `defer` | `else` | `enum` | `for` |
| `func` | `if` | `impl` | `import` | `keep` |
| `map` | `match` | `mut` | `package` | `range` |
| `ref` | `return` | `select` | `Self` | `spawn` |
| `struct` | `super` | `switch` | `trait` | `type` |
| `var` |  |  |  |  |

`Self` has meaning only inside a trait, and `super` inside a method, a trait's or a type's own (chapter 11). `switch` has no meaning at all: Snello has no switch statement, `match` does its work on a value and, written with no value, on conditions, and the word is reserved so that a program written with one is told so. `None`, `Some`, `Ok`, `Err`, `true`, `false`, the type names and the built-in functions are predeclared names, not keywords: they are visible in every file and can be shadowed, though nothing good comes of it.

## Lines

A statement ends at the end of its line when the line ends in a name, a literal, `)`, `]`, `}`, `?`, `>` or `>>`, or one of `return`, `break` and `continue`. A keyword selected after a dot is a name, so `d := f.default` ends its line as `d := f.name` does. Otherwise the statement continues on the next line, so a long call breaks after a comma or an opening bracket, and a method chain breaks after the dot:

```go
return strconv.ParseFloat(text).
    Map(func(v f64) Token { return Num(v) })
```

Because a line may end in `>`, a comparison or a shift keeps its right operand on the same line as the operator.

## Where things bind

- `?` applies to the whole pointer or borrow before it and to the element inside a container: `*Node?` is an optional pointer, `ref T?` an optional borrow, `[]int?` a slice of optional ints, `map[K]V?` a map whose values are optional. An optional container is written with parentheses: `([]int)?`.
- Postfix `?` on an expression binds tighter than any prefix operator: `-x?` is `-(x?)`.
- `??` sits below every other operator and groups to the right: `a ?? b == c` is `a ?? (b == c)`, and `a ?? b ?? c` is `a ?? (b ?? c)`. Its right side is an expression, a block, or a `return`, `break` or `continue`.
- In a type, `<` always opens a type argument list: `arena.Index<Node>`. In an expression, `<` is less-than unless the tokens after it form a type list closed by `>` directly followed by `(` or `{`: `arena.New<Node>()`, `Stack<string>{}`. Avoid `a < b > (c)`, which reads as a call with type arguments.
- A `{` directly after a name opens a composite literal, except in the condition of an `if`, `for` or `match`, where it opens the body. To compare against a literal there, parenthesize it: `if x == (T{}) {`. A written-out type is never ambiguous: `for _, k := range []int{5, 3} {`.
- `if x := opt {` is a binding on an optional; `if x := f(); x > 0 {` is an initializer and a condition. The `;` tells them apart.

## Declarations

- `struct Name impl A, B { fields }`, `enum Name { variants }`, `trait Name { ... }`, `type Name T`, `func`, `var`, `const`. The `impl` list comes after the name and its type parameters, or after the type a `type` declaration names, `type Celsius f64 impl fmt.Stringer`. A field is `names Type`, or `names Type = defaults` with one constant per name (chapter 23). Attributes, `@` and a constant, follow a field's type and defaults, a variant, or a struct's or enum's name, type parameters and `impl` list, before its body: `Port int = 80 @json.Name("port")`, `struct Options @Usage("options") { Port int @json.Name("port") }` (chapter 25). A function of a type is `func Type.Name(params) results`, `func Pair<A, B>.Of(...)` on a generic type (chapter 26).
- `var` and `const` declare one name list per keyword: `var x, y int = 1, 2`.
- Parameter names and types: in `func(from, to NodeID, w int)` the names before a type share it; in `func(T, U) V` the identifiers are types. An identifier followed by a comma is decided by what ends its group.
- An array length is a constant expression of an integer type: `[4]int`, `[N]byte`, `[2 * N]int`.
- The last parameter may be variadic, `xs ...T` or `xs ...ref T`, and `...` after a call's last argument passes a slice as it, `f(a, xs...)`.
- A `const` takes a constant expression: literals, constants, the operators and conversions between number types, folded by the compiler.
- A match arm is `pattern [if guard] => body`, ended by a comma or a newline. A `match` with no value, `match {`, has arms `condition => body`, and its last arm is `_ => body`. A `return` gives one value, in an arm as anywhere: several are one tuple, `return (n, right)`, and in an arm a comma after the value ends the arm.
- `spawn` and `defer` take a call. `spawn` at the start of a statement starts a task and gives nothing; written where a value is wanted, `h := spawn f(x)`, it gives a `task.Handle<T>` (chapter 28). `for range ch {` ranges with no variable.
- One name on the left of `:=` or `=` takes one expression on the right; a list takes a list, `a, b := b, a`.
- An `if` used as an expression has an `else`.
