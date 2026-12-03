# 37. Documenting a package

The design is `../design/13-documentation.md`. The command is `cmd/snello/doc.go`; what it reads and prints is `compiler/doc/`, over the comments the parser keeps when asked, `compiler/parser/comments.go`.

A package documents itself with comments on its declarations, and `snello doc` prints them: a package's overview, a name's page, or a member of a type, for the standard library, the predeclared names and the program's own packages alike. What it prints comes from the package as the checker sees it, so a page is always a package that compiles, and it shows what a signature says that a comment need not repeat: how each argument is passed, `ref`, `mut` or by value, and the traits a type implements.

## Writing a doc comment

A doc comment is the comment immediately above a declaration, with no blank line between: above `package` for the package, above a function, a method, a type, a trait, a constant or a variable, above a trait's method, above a field of a struct and above a variant of an enum. A field, a variant, a constant or a variable may instead carry a comment at the end of its line. A comment anywhere else, inside a body or after a blank line, is not documentation.

```go
// Package geo measures shapes.
package geo

// A Point is a place on the plane.
struct Point {
    // X is the column, counted from the left.
    X int
    Y int // the row, counted from the top
}

// Area returns the area of a square of side s.
func Area(s int) int { return s * s }
```

A comment begins with the name it documents and says what the thing is or does, in full sentences: `// Area returns ...`, `// A Point is ...`. A package has one comment, above `package` in one of its files.

Constants and variables written on consecutive lines are one group, and the comment above the first is the group's: each keeps its own comment at the end of its line, and the page prints the group together.

```go
// The units of length, in millimetres.
const Millimetre = 1   // the unit
const Metre = 1000     // a thousand units
```

The text of a comment is plain, and reads as written in the source:

- **A paragraph** is lines of text; a blank comment line, `//` alone, ends it.
- **A heading** is a line `# Heading` alone, with a blank line before and after.
- **A list** is lines indented past the text that begin with `-`, `*`, `+` or a number and `.` or `)`; an indented line without a marker continues the item above.
- **Code** is any other indented lines, shown as written.
- **A link** is a name in brackets: `[Point]`, `[Point.X]` for a member, `[io.Reader]` for a name of an imported package, `[unicode/utf8.RuneLen]` by a full path, `[strings]` for a package, `[Option]` for a predeclared name. A web address, `https://...`, is a link too.

```go
// Read fills buf, as an [io.Reader] does, and returns how many bytes it
// wrote. Use it in a loop:
//
//	for {
//	    n := r.Read(mut buf)?
//	    if n == 0 { break }
//	}
//
// It fails when:
//   - the connection is closed;
//   - the deadline passes.
```

A link that names nothing is warned of, with the file, line and column of its comment, and the page prints it as written, in its brackets: a link left behind by a rename is found the first time the page is read. Brackets around anything else, `[0, n)` or `v.[f]`, are text.

## Reading the documentation

```
snello doc                      the package in the current directory
snello doc strings              a package: its comment, and a line for each exported name
snello doc json                 a package by the last element of its path, encoding/json, when one package has it
snello doc strings.Builder      a name: its declaration and comment, its methods, the functions that make one
snello doc strings.Builder.Len  a method, a field, a variant, or a function of the type
snello doc Builder              a name looked for in the current package, then in the standard library
snello doc builtin.Option       a predeclared name
snello doc builtin.map          a form the language writes with its own syntax, or a keyword: map, slice, ref, try, spawn, match
snello doc -all strings         every exported name with its comment
snello doc -u strings           the unexported names too
```

A package is named as an import names it, `strings`, `unicode/utf8`, or a package of the program's module or a dependency's, or by its directory, `./geo`. An overview lists the package's constants and variables, its functions, and its types, each type with the functions that make it, its functions of the type and its methods under it:

```
$ snello doc strings
package strings // import "strings"

Package strings builds and transforms text.
...

func Join(parts ref []string, sep ref string) string
func Repeat(s ref string, n int) string?
...

struct Builder { ... }
    func (b ref Builder) Len() int
    func (b mut Builder) WriteString(s ref string)
    ...

struct Reader impl io.Reader { ... }
    func NewReader(s string) Reader
    func (r mut Reader) Read(buf mut []byte) Result<int, io.Error>
```

A name's page prints its declaration, its comment under it, and what belongs to it. A struct shows its exported fields, with their comments, defaults and attributes, and says when it has others; an enum shows its variants; a trait shows its methods and lists the types that implement it, in the standard library and in the program's module, and for a predeclared trait the predeclared types too:

```
$ snello doc strings.Builder
struct Builder {
    // Has unexported fields.
}
    A Builder accumulates text piece by piece and gives it back as one
    string, ...

func (b ref Builder) Len() int
func (b mut Builder) WriteString(s ref string)
...

$ snello doc io.Reader
trait Reader {
    func (r mut Self) Read(buf mut []byte) Result<int, Error>
}
    A Reader is a source of bytes: ...

Implemented by:
    bufio.Reader, bytes.Buffer, net.Conn, os.File, os/exec.Pipe, strings.Reader
```

A function that returns a type, as `T`, `*T`, `T?` or `Result<T, E>`, is listed under that type, as the way to make one. A name with no package is looked for in the current directory's package, then in every standard package; when several have it, the command says which, `snello doc: Reader is in bufio, io and strings`, and a package and a dot settle it. A name or a package that is not found is said so, and the command exits 1.

The files of a package are chosen for the platform the command runs on, as a build for it chooses them.

## Examples

An example is a function of a test file that shows a name in use and says what it prints, which `snello test` checks (chapter 16), so an example on a page always runs:

```go
func ExampleArea() {
    fmt.Println(Area(3))
    // Output: 9
}
```

`snello doc` shows it on the page of the name it documents, its code as written and what it prints; a package's own examples, named `Example`, show with `-all`:

```
$ snello doc geo.Area

func Area(s int) int
    Area returns the area of a square of side s.

Example:
    fmt.Println(Area(3))

    Output:
    9
```

## Pages in a browser

```
$ snello doc -http
Serving the documentation at http://localhost:6060/
```

`snello doc -http` serves the same pages to a browser, for every standard package, `builtin` among them, and every package of the module it runs in. At the left, a tree lists every package under its group, the language's `builtin`, the standard library and the module's own, the current package open with its names, each with a badge of its kind: S for a struct, E an enum, Tr a trait, T another type, F a function, M a method, C a constant, V a variable. A page opens on a banner with the package as its title and its first sentence; then come the package's comment and examples as its **Overview**, its names with their first sentences as its **Topics**, and each declaration as written, with an anchor of its own, its comment with its links to the pages they name, its examples, a type's methods under it and a trait's implementors; at the right, what is on the page, the part being read marked. The filter at the foot of the tree, which `/`, ⌘K or Ctrl-K reach, finds any package or exported name: first the names that are what you typed, then those that begin with it and those that hold it, and last those that hold its letters in order, so that `string` lists the type `string` first and `bld` still finds `strings.Builder`. The code on a page is colored, and every block of it has a copy button; **Copy page** copies the page as the terminal prints it with `-all`. A button switches between the light and the dark theme, which follows the system's until it is pressed. A page is made when it is asked for, from the package as it is on disk then, so an edit shows on the next reload; nothing is written to disk.

The server answers the local machine alone: it listens on `localhost:6060`, or on the address `-http=HOST:PORT` names, warning when that address is not the local machine's, and answers only a browser that asks for it by a local name, so that a page of another site cannot read a private module through it. It runs until it is stopped, with Ctrl-C.
