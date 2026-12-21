# Formatting: `snello fmt`

## The problem

A language whose files each take the shape their author gave them is read slowly and reviewed for spacing: every review of the standard library found a file whose blank lines, imports or order broke a written rule, and every fix was a move. Go settled this with one formatter and no options, gofmt, and its lesson holds: a rule a tool applies is a rule nobody reviews for. Snello has one formatter too, `snello fmt`, with one output for one program and no settings. It lays a file out and changes nothing else: it moves no declaration, as no mainstream formatter does.

## 1. One formatter, three ways in

- **`snello fmt [-l] [-d] FILE|DIR|DIR/... ...`** formats each `.snello` file named, or every one of a directory and those below it, in place. `-l` lists the files that would change and changes none; `-d` prints the change as a unified diff and changes none. A file that does not parse is reported with its errors and left as it is; its exit status is 1, as it is when `-l` lists any file, so that a script can stop on it. `DIR/...` names the packages below DIR, DIR included, as it does for `snello test` (`09-testing.md`): the walk leaves out a hidden directory, one whose name starts with `_`, `testdata` and the root of another module, with everything below them, and a file whose name starts with a dot or `_`, which is no file of a package; a plain DIR leaves out the hidden directories and files alone. It formats the files of every platform, not the host's alone, and fails when it finds no file.
- **The language server** answers `textDocument/formatting` with the same code, so a save in an editor with format on save formats exactly as `snello fmt` does; its answer is edits of the lines that change alone (`15-language-server.md`, section 9b).
- **`make check`** fails on any `.snello` file of the repository that `snello fmt -l` lists, as CI's `gofmt -l` keeps the Go files, and `make fmt` lays them out with the Go, C and Python files. The parser's refused programs, `compiler/parser/testdata/errors/`, do not parse by design and are left out of both.

There are no options of style. One program has one formatted form, so a diff shows what changed and never how an author likes spaces.

## 2. How it formats

The formatter is a printer over the syntax tree, in `compiler/format`. It parses the file with its comments, `parser.ParseComments`, which keeps every comment group with its position, and prints the tree, placing each comment where its position falls among the tokens, as Go's `go/printer` does. Columns, the alignment of struct fields and of trailing comments, are made with the Go standard library's `text/tabwriter`, as `go/printer` makes them, so the compiler gains no dependency.

**It never changes a program.** Before it writes, the formatter parses what it printed and compares the two trees, every node, positions aside, and every comment: its text, and its place, the tokens before it, so that a comment moved to another statement is caught as surely as one lost. The commas, semicolons and parentheses the formatter may write or leave are not counted, and the comments among the imports, which move with them as they are sorted, share one place. A difference is the formatter's bug: the file is left as it was and the difference is reported. A formatter that loses a comment or a line of code is not used twice, so the check is not optional. A formatted text the same as the file, byte for byte, is the same program by construction and is not parsed again, so the check is paid only by a file the formatter changes.

**Formatting a formatted file changes nothing.** The test over every `.snello` file of the repository formats each and holds the result to the file as it is.

## 3. The layout

Where Snello's syntax is Go's, the layout is gofmt's, the precedent every Go developer reads without noticing; where it is Snello's own, the rule follows the same principles and is written here.

- **Indentation** is one tab per level; a line has no trailing space; the file ends with one newline.
- **One statement per line.** The block of an `if`, `for`, `range` or `select` is always laid out over lines, as gofmt lays out every statement's block. What an author wrote on one line stays on one line where gofmt keeps it so, and where Snello's own forms are expressions: a function's body, declared or literal, a struct's, enum's or trait's body, a composite literal, an `if` used as an expression and a `match`. There is no line width and no wrapping, as gofmt has none.
- **An author's line break stays.** Where a line ends and the next begins is a choice made to be read, so the formatter never joins two lines of a statement or a declaration, wherever the break is: between the members of a list, after `=`, after an operator or `??`, after the `.` of a chain of methods, between the clauses of a `for`, after `=>`, in an `impl` list. It adds no break of its own there either. The lines a statement goes on to are one tab deeper than its first, however many they are, and so are those of a member of a list. The exception is empty brackets, `f()` or `[]T`, with nothing to set apart. The printer holds to this in one place, where it prints a token: a token that began a line in the source begins one in the output. A test breaks every line of the repository's files after each token the syntax allows and finds every break in the result, and no line indented too far.
- **Binary operators** are spaced by gofmt's rule: spaces around every operator, except that in an expression mixing precedences the tighter operators lose theirs, `a*b + c`, `x[i+1]`, `(n+1) / 2`. The repository writes both forms, almost exactly as often each, and one rule settles it.
- **Alignment.** A run of struct fields, or of enum variants with fields, aligns its types in columns; a run of lines with trailing comments aligns the comments. A field's comment takes the column after the field's last part, as gofmt puts the comment of a field with no tag in the tags' column, and a part a field leaves out is an empty cell only when another part follows it. A blank line or a line longer than its neighbours breaks the run, as in gofmt. Declarations of their own, a `const` or `var` a line, are not aligned with each other, as gofmt aligns only inside a `const (...)` block, which Snello does not have.
- **Blank lines** follow `CODING_STANDARDS.md`. At most one in a row; none after an opening brace or before a closing one; one between top-level declarations. A blank line after a block that spans several lines is added when the block is followed by a statement. The blank line before such a block is kept as the author wrote it, since the standard lets a statement that sets up the block go without one, and only its author knows which do.
- **Snello's own syntax** is printed as the syntax conventions write it: `ref` and `mut` before a type or an operand with one space, `?` against its operand, `??` spaced as a binary operator, `=>` spaced in a match arm, each arm on its own line with a trailing comma, a type's `impl` list after its name, `<T: Bound>` with no spaces inside the brackets but after each comma, a tuple with a space after each comma.

## 4. The form of each construct

Each form below is what the formatter writes, whatever spacing it was given; the line breaks an author chose inside a statement or a declaration are kept, as section 3 says, and nothing else of the layout is the author's.

**The file's head.** The license header, a blank line, the package comment directly above the clause, a blank line, the imports (section 5), a blank line before the first declaration.

```go
// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package shapes measures plane figures.
package shapes

import "math"
```

**Constants and variables.** One declaration a line, `const name type = value`, the type written when the author wrote it, single spaces, no columns. Inside a function, `x := v`, `var x T = v` and `const n = 3` keep the form written.

```go
const maxDepth int = 64
const separator string = "/"

var registry = sync.NewMutex(Registry{states: map[int]State{}})
```

**Functions.** The whole signature on one line when its author wrote it so, the brace on its last line: the receiver in its parentheses with its mode, `(t mut Tree<K>)`, the name, the type parameters with no space inside `<` and `>` and one after each comma and bound colon, `<K: Hash + Eq, V>`, the parameters, then the results, one bare or several in parentheses. A function of a type is `func Point.Parse(...)`. A function without a body, one the runtime provides, ends at its signature. An empty body is `{}` on the signature's line.

```go
func (t mut Tree<K, V>) Insert(key K, value V) Result<(), Error> {
	...
}

func Point.Parse(text ref string) Result<Point, Error> {
	...
}

func Getenv(key ref string) string

func (d mut Dir) Drop() {}
```

**Structs.** `struct Name<T> impl A, B {`, the fields one a line, names, types, defaults and attributes in columns, a line comment after them aligned with its run; an attribute of the whole struct after its name and `impl` list, before the brace. An empty struct is `struct Name {}`.

```go
struct Config impl Eq, Clone @json.Untagged {
	Host  string   = "localhost" @json.Name("host")
	Port  int      = 8080        @json.Name("port")
	Tags  []string               @json.OmitEmpty
	debug bool     // never written out
}
```

**Enums.** `enum Name<T> impl A {`, one variant a line, its fields written as a parameter list, `Bin(op Token, lhs *Expr, rhs *Expr)`, attributes and line comments in columns as a struct's.

```go
enum Value impl Clone {
	Null
	Bool(bool)
	Number(f64)
	Pair(key string, value *Value) // a key and what it maps to
}
```

**Traits.** `trait Name<T>: Refined, Other {`, the fields, then the methods: a required one is its signature alone, a default one its signature and body. A short trait an author wrote on one line stays on one line, `trait Hash: Eq { func (s ref Self) Hash() u64 }`.

```go
trait DoubleEnded<T>: Iterator<T> {
	func (it mut Self) NextBack() T?

	func (it mut Self) Rev() Rev<Self, T> {
		return Rev<Self, T>{inner: it}
	}
}
```

**A declared type.** `type NodeID int`, one line.

**Statements.**
- `if`, `for` and `range` are Go's forms with no parentheses around the condition, the brace on the same line, `} else {` and `} else if c {` on the closing brace's line.
- `if v := opt {` binds a pattern, `if Some((k, v)) := next {`.
- `select` and `case` are Go's: each `case` at the `select`'s indentation, its body one deeper.
- `spawn f(x)`, `defer f()`, `return`, `break`, `continue`, `x++`, `ch <- v`: a space after the keyword.

```go
for i := 0; i < len(xs); i++ {
	if xs[i] < 0 {
		continue
	} else if xs[i] == 0 {
		break
	}
}

if Some((key, value)) := it.Next() {
	consume(key, value)
}

select {
case v := <-in:
	out <- v
case <-time.After(limit):
}
```

**Expressions.**
- **Borrows and modes**, `ref x`, `mut x`, `ref T`, `mut T`: one space after the word. `&x` and `*p` have none.
- **`?`** goes against its operand, `parse(s)?`; **`??`** is spaced as a binary operator, `next() ?? return None`.
- **Calls** have no space before `(`, a space after each comma, and type arguments against the name, `arena.New<Node>()`. A call whose arguments the author broke over lines keeps the breaks as written and adds none; a `)` on a line of its own follows a comma after the last argument, which the syntax asks for, and a `)` that ends the last argument's line has none before it, `g(a, b,` then `c)`.
- **Composite literals**, `Point{x: 1, y: 2}`: no spaces inside the braces on one line; broken over lines, the author's breaks kept as a call's are, a comma after the last element when the `}` is alone on its line. A literal built by a loop over parts keeps its spaces, `T{ for f := range fields(T) { [f]: value } }`.
- **Closures** are `func(x int) int { return x * 2 }` on one line when written so, and a block otherwise.
- **An `if` expression** is `if c { a } else { b }`, on one line when written so.

**`match`.** `match x {`, one arm a line, each arm `pattern => body,` with a space on each side of `=>` and a trailing comma, a guard after the pattern, `n if n > 0 =>`, an arm whose body is a block written `pattern => {` with the block's `}` followed by a comma. A match written on one line stays on it, its last arm without a comma, `match v { 0 => a, _ => b }`. Patterns are spaced as expressions: `Some(n)`, `(a, b)`, `1..=9`, `A | B`. A match with no value, `match {`, takes a condition before each `=>`, and a match on a type its types and kinds, `[]E | map[K]V =>`, `struct =>`.

```go
match v {
	Null => out.Push('n'),
	Number(n) if n < 0 => {
		out.Push('-')
		writeDigits(-n, mut out)
	},
	Pair(key, value) => write(ref key, value),
	_ => {},
}
```

## 5. Imports

Imports are one block, a path a line, in groups with a blank line between them, each group sorted by path:

```go
import (
	"fmt"
	"io"
	"strings"

	"shapes"
	"shapes/area"

	"geo"
	"geo/projection"
)
```

with `geo` a dependency the module file requires, `require geo https://github.com/acme/geo v1.2.0`.

1. **The standard library**, every path the compiler's library holds.
2. **Snello's libraries**, the project's packages that are not part of the standard library. They are imported under `x`, `"x/http"`; their place among the imports is reserved, and the group joins the formatter with the first `x` library.
3. **The module's own packages**, every other path.
4. **Third-party modules**, every path whose first element is a name a `require` line of the module file gives.

A lone import stays `import "fmt"`. An alias stays on its path's line, and a comment on an import's line stays with it.

**How a group is told.** An import names a dependency by the name its `require` line gives it, never by its repository (`08-packages.md`, decision 1), so `"geo"` and `"shapes"` read alike and only the module file tells them apart. The formatter reads the `snello.mod` above the file, as a build finds it, for the names its `require` lines give, and the compiler's own list for the standard packages. A file under no module file has no dependencies, and every path the standard library does not hold is the program's own. The editor's server formats with the module it already holds, so a save and `snello fmt` agree.

## 6. Comments

Every comment stays with the line it was written for: a comment above a declaration stays above it, a comment at the end of a line stays on the line, and a comment on its own line inside a function stays between the statements it was between. Nothing is moved, renamed, removed or added but spaces and blank lines.

## 7. The repository in the style

The examples, the standard library, the compiler's test programs on disk and every other `.snello` file of the repository are formatted once, in a commit of their own with nothing else in it, so that history stays readable; the owner reviews it. From then on `TestRepositoryFormatted`, which `go test` runs, and `make check` keep them formatted, and the formatter's style is the repository's by construction.

## 8. What it costs

The formatter is part of the compiler, written in Go, and ships nothing into a Snello program. Beside the tree, it keeps a list of the source's tokens, the positions of the commas and semicolons the tree holds no node for, and the raw text before the tab writer aligns it; both are reused from one file to the next, and a token is 24 bytes, its text read from the source where it lies. The check of the program parses the output again and compares the trees, and a file left byte for byte as it was is not checked, so a run over a formatted tree, `-l` in a pipeline or a save in the editor, costs the formatting alone.

`BenchmarkSource` formats the standard library and the examples, 152 files and 1.6 MB, once as written and once formatted. Go's `go/format.Source` over 1.6 MB of the compiler's own Go source, gofmt-formatted, is the reference; it has no check of the program. On an Apple M1 (8 cores, 16 GB), macOS 27.2.1, Go 1.27.4, a run of each:

| Formatter and input | Time | Memory | Allocations |
|---|---|---|---|
| `snello fmt`, formatted files | 55.6 ms | 25 MB | 337,000 |
| `snello fmt`, files as written, every changed file checked | 100 ms | 43 MB | 611,000 |
| Go's formatter, formatted files, no check | 73 ms | 31 MB | 566,000 |

On formatted files it is a quarter faster than Go's formatter, with a fifth less memory. Files it changes cost the check, the output parsed again, its tree compared and its comments placed, most of the 45 ms between the two rows, which Go's formatter does not make.

## What it does not do

- **No line width.** Lines are neither wrapped nor joined; gofmt has no width either, and a width would rewrite lines a diff never touched.
- **No rewriting of code.** It does not simplify expressions, remove parentheses that change nothing, or rename; Go's `gofmt -s` is a separate decision.
- **No moving of declarations.** The order of a file is its author's; the library's rule of an order, constants first and exported before unexported, stays a rule reviewers check. No mainstream formatter moves declarations, gofmt, rustfmt, Black, Prettier or `zig fmt`; the tools that check an order are linters, which report and move nothing.
- **No sorting** but the import paths.
- **No options.**

## Decisions

**Decided 1: `snello fmt`.** The command is `fmt`, the name developers type for every formatter they use, `go fmt`, `cargo fmt`, `zig fmt`, `deno fmt`; `snello format` was the other name considered.

**Decided 2: layout alone, as the industry's formatters do.** Putting a file's declarations in order, its constants hoisted and its exported declarations first, was planned as a second half of the formatter, and dropped: no mainstream formatter moves declarations, and a formatter is trusted because it changes nothing but layout. Aligning a run of separate constant declarations was dropped with it, since gofmt aligns only inside a grouped block.

**Decided 3: imports in groups.** One block, a path a line, grouped as section 5 says; `import ("fmt"; "net")` on one line, which the first plan kept, was replaced by the block form, and Snello's libraries keep a reserved group until their path is decided.

**Decided 4: gofmt's spacing of binary operators.** The repository wrote spaced and tight operators about equally often; gofmt's rule, which shows precedence by spacing, is the one a Go developer already reads.

**Decided 5: the blank line before a block is the author's.** The standard asks for it except where a statement sets up the block, which a formatter cannot tell; the blank line after a block it can always add.
