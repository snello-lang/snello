# Declarations and scope

A declaration binds an identifier to a constant, a variable, a type, a trait, a function, a method or a package, the entity it names. Every identifier a program uses must be declared, by the program, by an import or by the language, and is used where its declaration's scope reaches. The blank identifier, `_`, may stand where a declaration names something, and declares nothing.

## Source files

A source file is a package clause, then the file's imports, then its top-level declarations. This is the start of the grammar.

```ebnf
SourceFile   = PackageClause ";" { ImportDecl ";" } { TopLevelDecl ";" } .
TopLevelDecl = Declaration | TypeDecl | StructDecl | EnumDecl | TraitDecl | FunctionDecl | MethodDecl .
Declaration  = ConstDecl | VarDecl .
```

`Declaration` is the part that may also stand in a block as a statement ([statements](07-statements.md)); types, traits, functions and methods are declared at the top level alone. Every import comes before the first other declaration, and one after it is refused, `imports must appear before other declarations`.

<!-- spec: declarations -->
```go
func Area() int { return 0 }

import "fmt" // ERROR "imports must appear before other declarations"
```

## Package clause

A file begins with a package clause, which names the package the file belongs to.

```ebnf
PackageClause = "package" identifier .
```

Every file of one package names the same package, and the files of a package and how a package is built are as [packages and modules](12-packages-and-modules.md#packages) says. The name in the clause declares nothing in any block: a file of the package `shapes` may declare a function `shapes`, and a file that imports the package names it by the name its import declares.

## Import declarations

An import declaration makes a package's exported names available to the file it is written in. It imports one package, or a group of them in parentheses, one to a line.

```ebnf
ImportDecl = "import" ( ImportSpec | "(" { ImportSpec ";" } ")" ) .
ImportSpec = [ identifier ] ImportPath .
ImportPath = string_lit .
```

The import path is a string literal, whose value names a package; which package it names, and the paths that are refused, are as [import paths](12-packages-and-modules.md#import-paths) says. An import declares one name in the file's block:

- with no identifier before the path, the name of the imported package, the name its package clause gives: `import "encoding/json"` declares `json`;
- with an identifier, that identifier, under which the package is named in this file alone: `import str "strings"` declares `str`;
- with `_`, no name: the package is imported and checked, and the file names nothing of it.

A file may import one package under several names, and may import with `_` any number of times. Two imports that declare one name in one file are refused, `strings redeclared in this block`. An import that the file never uses is not refused. A package's name is no value and no type: it is written only before a `.` and a name it exports, `strings.ToUpper`, and alone is refused, `use of package strings without a selector`. No other form is an import: a `.` in place of the identifier is refused, `expected import path, found '.'`.

<!-- spec: program -->
```go
package main

import (
	"fmt"
	str "strings"
	_ "math"
)

func main() {
	fmt.Println(str.ToUpper("snello"))
}
```

<!-- spec: declarations -->
```go
import (
	"strings"
	"strings" // ERROR "strings redeclared in this block"
)

func Name() int {
	return strings // ERROR "use of package strings without a selector"
}
```

([why](../design/08-packages.md#1-a-directory-is-a-package))

## Blocks

A block is a sequence of declarations and statements, possibly empty, within matching braces. Besides the blocks written with braces, there are blocks no brace marks:

1. The **universe block** holds all Snello source text, and the [predeclared identifiers](#predeclared-identifiers).
2. Each package has a **package block** holding all the source text of the package, every file of it, and its top-level declarations.
3. Each file has a **file block** holding all the source text of the file, inside its package block, and its imports.
4. Each function and method has a block that holds its receiver, its parameters and the statements of its body: the braces of the body do not open a second block inside it.
5. Each `if`, `for` and `select` clause and each arm of a `match` is a block of its own, inside the block it is written in, as [statements](07-statements.md) and [expressions](06-expressions.md) say.

Blocks nest, and they decide scope.

## Scope

The scope of a declared identifier is the source text in which it names what its declaration declares.

1. A predeclared identifier's scope is the universe block.
2. A top-level constant, variable, type, trait or function's scope is the package block: it is named from every file of the package, before its declaration as well as after it, but for the one order a [package variable](#package-variables) whose type its value gives keeps. An enum's variants are declared in the package block too, beside the enum, so a variant is named by its name alone, `Leaf`, and the variants of another package's enum through the package, `io.NotExist`.
3. An import's name's scope is the file block of the file that holds the import, and no other file of the package.
4. A receiver's and a parameter's scope is the block of the function or method.
5. A type parameter's scope is its declaration from the type parameter list to its end: the bounds in the list, the `impl` list, a struct's or an enum's fields and variants, a function's signature and body, a trait's members. A type parameter a method's receiver names, `T` of `(l ref List<T>)`, is in scope in the method's signature and body, as is one a function of a type names, `T` of `func List<T>.New()`.
6. A constant or variable declared in a function's block, or in a block inside it, is in scope from the end of its declaration to the end of the innermost block that holds it. Its own declaration is outside it, so `var total = total + 1` reads a `total` declared outside the block.

An identifier declared in a block may be declared again in a block inside it, where the inner declaration hides the outer: a local hides a top-level name or a predeclared one, and an import hides, in its file, a top-level name of the package spelled the same. A field and a method are not in any block: they are named after a `.`, through a value or a type ([expressions](06-expressions.md)).

<!-- spec: statements -->
```go
count := 1
{
	count := "one"
	_ = count
}
var int = count + 1
_ = int
_ = later // ERROR "undefined: later"
later := 2
_ = later
```

## Predeclared identifiers

These identifiers are declared in the universe block, and every file sees them without an import:

| Kind | Identifiers |
|---|---|
| Types | `bool`, `string`, `int`, `i8`, `i16`, `i32`, `i64`, `uint`, `u8`, `u16`, `u32`, `u64`, `byte`, `rune`, `f32`, `f64`, `Ordering` |
| Constants | `true`, `false` |
| Variants | `Some`, `None`, `Ok`, `Err`, `Less`, `Equal`, `Greater` |
| Functions | `len`, `cap`, `make`, `take`, `replace`, `panic`, `print`, `min`, `max`, `fields`, `variants`, `attr`, `refuse`, `close` |
| Traits | `Copy`, `NoCopy`, `Clone`, `Eq`, `Ord`, `Hash`, `Drop`, `Error`, `Add`, `Sub`, `Mul`, `Div`, `Rem`, `Neg`, `Index`, `IndexMut`, `Lookup`, `LookupMut`, `Send`, `Word`, `Reflect`, `Opaque`, `Attribute`, `FieldAttribute`, `VariantAttribute`, `TypeAttribute` |
| Attributes | `Align`, the type, and `CacheLine`, a constant of it |

`byte` is `u8` and `rune` is `i32`, one type under two names each. `Ordering` is the enum of `Less`, `Equal` and `Greater`; `Some` and `None` are the variants of an option, `T?`, and `Ok` and `Err` those of a result. `Result` is the name of the result type, written with its two type arguments, `Result<T, E>`, in a package that declares no `Result` of its own, which then hides it; the option type is written `T?` alone and has no name. What each predeclared type, function and trait does is in [types](04-types.md), [expressions](06-expressions.md), [errors and panics](10-errors-and-panics.md) and [traits and generics](09-traits-and-generics.md). `close` is declared so that a call of it is refused with what to do instead, `close is gone: a channel ends when its last sending handle is dropped`.

Two more names are the standard library's alone: `any`, the type of a variadic parameter `...ref any`, and `local`, a field of a type that stays in its task; a package of the program's own that writes either is refused ([the standard library's privileges](12-packages-and-modules.md#the-standard-librarys-privileges)).

A program may declare a predeclared identifier again, in its package or in a block, and its declaration hides the predeclared one where its scope reaches. Two of the functions are predeclared to be refused, each with what to write instead: `close`, since a channel ends when its last sending handle is dropped ([Channels](11-tasks-and-memory-model.md#channels)), and `panic`, since a failure is a value ([Errors and panics](10-errors-and-panics.md#there-is-no-panic-function)).

<!-- spec: statements -->
```go
close(1) // ERROR "close is gone"
panic("x") // ERROR "panic is gone"
```

## Uniqueness of identifiers

No identifier is declared twice in one block. A second declaration is refused, `redeclared in this block`, with the place of the first; the package block holds every file of the package, so a name declared in two files is refused as one declared twice in one file is ([packages](12-packages-and-modules.md#packages)). A function's receiver, its parameters and the declarations at the top of its body are in one block, and an enum's variants are in the package block, so two enums of one package do not share a variant's name, and a variant does not share a type's.

<!-- spec: declarations -->
```go
enum Light { Red; Green }

enum Paint { Red } // ERROR "Red redeclared in this block"

func Mix(level int, level int) {} // ERROR "level redeclared in this block"

func Fade(level int) {
	var level = 2 // ERROR "level redeclared in this block"
}
```

Within one declaration, too, names are unique: the fields of a struct, `duplicate field`; the type parameters of a declaration, `duplicate type parameter`; and the members of a type, its methods and its functions together, `redeclared; first declared at`. A method's own type parameter does not repeat one its receiver names, `is already a type parameter of`.

<!-- spec: declarations -->
```go
struct Size { w int; w int } // ERROR "duplicate field w"

func Swap<T, T>() {} // ERROR "duplicate type parameter T"

func (s ref Size) Area() int { return 0 }

func Size.Area() int { return 0 } // ERROR "Size.Area redeclared; first declared at"
```

## Exported identifiers

An identifier is exported when its first character is an upper-case letter, a code point of Unicode's category Lu, `Area`, `Ölçü`; any other identifier is not, `area`, `_area`. Another package reaches a package's exported top-level names, written after the package's name, `strings.ToUpper`, and the exported fields, methods and functions of its types; a name that is not exported is the package's own, and is refused elsewhere: a top-level name, `name repeat not exported by package strings`, and a field or a method, `buf of strings.Builder is not exported`. Every file of a package reaches every name the package declares, its test files among them, while its external tests are another package ([packages](12-packages-and-modules.md#packages)) ([why](../design/00-syntax-conventions.md#carried-over-from-go-unchanged)).

<!-- spec: program -->
```go
package main

import "strings"

func main() {
	var b strings.Builder
	b.WriteString("a")
	_ = b.buf // ERROR "buf of strings.Builder is not exported"
	_ = strings.repeat("a", 2) // ERROR "name repeat not exported by package strings"
}
```

## The blank identifier

`_`, the blank identifier, declares nothing where a declaration names it, and so is never redeclared: a local constant or variable named `_` is checked and its value dropped, a top-level constant named `_` is checked and written nowhere, a parameter or a receiver named `_` is passed and not named, and what it owns is dropped when the function returns, as a named one's is, and an import named `_` declares no name. A package variable is not named `_`, `a package variable cannot be named _: nothing could ever use it`. `_` is no value, and a use of it as one is refused, `cannot use _ as a value`; as the target of an assignment it drops what is assigned ([statements](07-statements.md)).

<!-- spec: declarations -->
```go
const _ = 1 << 4

var _ = 3 // ERROR "a package variable cannot be named _"

func Ignore(_ int, _ string) {
	var _ = 4
	const _ = 5
	x := _ // ERROR "cannot use _ as a value"
}
```

## Identifier lists

Several names declared together are written as a list.

```ebnf
IdentifierList = identifier { "," identifier } .
```

## Constant declarations

A constant declaration binds each identifier of its list to the value of a constant expression of the list after `=`, one for each.

```ebnf
ConstDecl = "const" IdentifierList ( Type [ "=" ExpressionList ] | "=" ExpressionList ) .
```

The grammar takes a type with no value, and the checker refuses it: a constant needs a value. A constant is declared at the top level or in a block; one keyword declares one list, and there is no group of declarations in parentheses. What a declaration gives each name, what a constant expression is, how it is folded and the order in which top-level constants are computed are as [constants](03-constants.md#constant-declarations) says ([why](../design/00-syntax-conventions.md#constants)).

## Variable declarations

A variable declaration creates one variable for each identifier of its list, gives each a type and an initial value, and binds the identifier to it.

```ebnf
VarDecl = "var" IdentifierList ( Type [ "=" ExpressionList ] | "=" ExpressionList ) .
```

With a list of values, each variable takes the value at its place, and the numbers of names and of values must match, else the declaration is refused, `assignment mismatch: 3 names but 2 values`; several names may also take one value that is a tuple of as many, a call returning several results, each name taking its part. With a type, each value is of that type; without one, each variable takes the type of its value. With no value, each variable is the zero value of its type, and a type that has no zero value is refused ([zero values](04-types.md#zero-values)). A variable is declared at the top level, a package variable, or in a block, a local variable, which [statements](07-statements.md) also declare with `:=`. A local variable that is never used is not refused. What an initial value moves or lends is as [ownership](08-ownership.md) says ([why](../design/00-syntax-conventions.md#grammar-rules-decided-by-the-parser)).

<!-- spec: statements -->
```go
var count int
var width, height = 640, 480
var low, high i64 = 1, 9
var name, size = ("snello", 6)
var a, b, c = 1, 2 // ERROR "assignment mismatch: 3 names but 2 values"
_ = count + width + height + int(low + high) + size
_ = name
```

## Package variables

A package variable is reached from every function of its package, and from other packages when it is exported, so from every task:

- **Its type must be one every task may share**, one that is `Send` ([tasks and the memory model](11-tasks-and-memory-model.md)); another is refused, `cannot be a package variable`, naming why: `shared cannot be a package variable: rc.Rc<int> stays in its task`.
- **It is never changed in place.** A package variable is read, and lent `ref`, from any task, and is never assigned, lent `mut` or moved out of: each is refused, `is a package variable, shared by every task; change it through a sync.Mutex, a sync.Atomic or a sync.Counter it holds`. A change goes through a lock or an atomic value the variable holds.
- **It is made once, when it is first used.** A variable whose value is a literal number, boolean or string, or an array or struct literal of such values, a field left out taking its default, holds that value from the start of the program, and nothing runs to make it. Any other initial value is computed the first time the program uses the variable, in the task that uses it first, and never again; a task that reaches it while another computes it waits until it is made. A variable no running path uses is never made. So package variables have no order of initialization, within a package or across packages, and nothing of a package runs before `main` ([program execution](13-program-execution.md)).
- **No function `init`.** A package function named `init` is refused, `a package function cannot be named init`; work to be done once goes into a package variable's initial value.
- **An initial value does not read its own variable.** One that does, directly, `var a int = a + 1`, or through other variables or the functions it calls, is not refused, and panics when it runs, `package variable a is read by its own initializer`.
- **A type, from its declaration or before it.** A package variable whose type is given by its value alone, `var limit = base * 2`, takes the type of each variable its value names from a declaration before it, in the order of the files' names and of the declarations in each; one that names itself, or a later variable whose type is given by its value, is refused, `y is used before its type is known: declare y before this, or with its type`. A variable declared with its type may be named from anywhere in the package.

<!-- spec: program -->
```go
package main

import (
	"fmt"
	"rc"
)

var limit = 10
var shared = rc.New(1) // ERROR "shared cannot be a package variable: rc.Rc<int> stays in its task"
var doubled = half * 4 // ERROR "half is used before its type is known"
var half = limit / 2

func init() {} // ERROR "a package function cannot be named init"

func main() {
	fmt.Println(limit, doubled)
	limit = 11 // ERROR "limit is a package variable, shared by every task"
}
```

([why](../design/03-ownership-across-tasks.md#package-variables))

## Type declarations

A type declaration declares a new named type over a type that exists, whose underlying type becomes the new type's. The new type is a type of its own, distinct from every other, the type it is declared over among them; what it keeps of that type and how a value is converted between them are as [declared types](04-types.md#declared-types) says. A generic one declares type parameters, `type Pair<T> (T, T)`.

```ebnf
TypeDecl = "type" identifier [ TypeParameters ] Type [ ImplList ] .
ImplList = "impl" Bound { "," Bound } .
```

The list after `impl` names the traits the type implements, which [traits and generics](09-traits-and-generics.md) defines. A struct, an enum and a trait are declared by their own keyword, never by `type`: `type Circle struct` is refused, `a struct or enum declaration is spelled 'struct Circle {' or 'enum Circle {'`, and so is `type Shape interface`, `an interface is a trait, spelled 'trait Shape { ... }'`. There is no declaration that gives a type a second name, and `type Old = int` is refused, `expected type, found '='` ([why](../design/00-syntax-conventions.md#types)).

<!-- spec: declarations -->
```go
import "fmt"

type Celsius f64 impl fmt.Stringer

func (c ref Celsius) String() string { return "celsius" }

type Pair<T> (T, T)

type Handler func(ref string) int
```

<!-- spec: declarations -->
```go
type Circle struct { r f64 } // ERROR "a struct or enum declaration is spelled 'struct Circle {'"
```

## Struct declarations

A struct declaration declares a struct type: a sequence of named fields, each with a type.

```ebnf
StructDecl   = "struct" identifier [ TypeParameters ] [ ImplList ] { Attribute } "{" { FieldDecl ";" } "}" .
FieldDecl    = IdentifierList Type [ FieldDefault ] { Attribute } .
FieldDefault = "=" ExpressionList .
```

A field declaration of several names declares a field of its type for each, `w, h f64`. A field's name is unique in its struct, and a field is exported by its name, as [exported identifiers](#exported-identifiers) says. A struct may hold none, `struct Done {}`; a struct exists only by its declaration, and the keyword `struct` written in a type is refused ([struct types](04-types.md#struct-types)). The fields of the traits a struct lists are stored in it beside its own ([traits and generics](09-traits-and-generics.md)).

A field may declare a default, written after its type and before its attributes: a list of constant expressions, one for each name, `w, h f64 = 1.0, 2.0`, which a literal that leaves the field out takes. What a default may be, and what is refused, are as [default field values](04-types.md#default-field-values) says ([why](../design/00-syntax-conventions.md#default-field-values)).

Every field has a name. A type written alone is refused, `a field needs a name before its type`: no type is embedded in another, and a type shares code through a trait's default methods ([why](../design/01-language-design.md)).

<!-- spec: declarations -->
```go
struct Point { x int }

struct Line {
	Point // ERROR "a field needs a name before its type"
	label string
}
```

<!-- spec: declarations -->
```go
struct Options {
	port int = 8080
	host string = "localhost"
	w, h f64 = 1.0, 2.0
	verbose bool
}

struct Cell<T> {
	value T
	next *Cell<T>?
}

struct Labeled {
	cell  Cell<int>
	label string
}

func Label() Labeled {
	return Labeled{cell: Cell<int>{value: 1, next: None}, label: "one"}
}
```

## Enum declarations

An enum declaration declares a sum type: a value of it is one of its variants, each a name with fields or without.

```ebnf
EnumDecl      = "enum" identifier [ TypeParameters ] [ ImplList ] { Attribute } "{" { VariantDecl ";" } "}" .
VariantDecl   = identifier [ VariantFields ] { Attribute } .
VariantFields = "(" [ VariantField { "," VariantField } [ "," ] ] ")" .
VariantField  = [ IdentifierList ] [ "..." ] Type { Attribute } .
```

A variant's fields are written as a function's parameters are, named, `Rect(w, h f64)`, or by their types alone, `Pair(int, string)`. A variant with none is written by its name alone. A variant is declared in the package block beside its enum ([scope](#scope)). A variant's field holds one value, and is not variadic, `a variant's field is not variadic: it holds one value, a slice for many, []T`. A variant's name followed by a type, as a field is written, is refused, `expected '(' or newline`. What a value of an enum is and how `match` takes it apart is in [types](04-types.md) and [expressions](06-expressions.md).

<!-- spec: declarations -->
```go
enum Shape {
	Circle(r f64)
	Rect(w, h f64)
	Pair(int, string)
	Empty
}

enum Tree<T: Ord + Clone> impl Clone {
	Leaf
	Node(left *Tree<T>, value T, right *Tree<T>)
}

enum List {
	Items(xs ...int) // ERROR "a variant's field is not variadic"
}
```

## Trait declarations

A trait declaration declares a trait: the methods, functions and fields a type that implements it has.

```ebnf
TraitDecl   = "trait" identifier [ TypeParameters ] [ ":" Bound { "," Bound } ] "{" { TraitMember ";" } "}" .
TraitMember = "var" FieldDecl | FunctionDecl | MethodDecl .
```

The list after `:` names the traits the trait refines. A member is a field, written after `var`, which takes no default, `a trait field takes no default`; a method, its receiver written with `Self`, the implementing type, with a body, a default, or without one, a method each implementing type writes; or a function written with no receiver, which each implementing type declares as a function of the type. What a trait means, what implementing one requires and how a call reaches a method are as [traits and generics](09-traits-and-generics.md) says ([why](../design/00-syntax-conventions.md#traits)).

<!-- spec: declarations -->
```go
trait Shape {
	func (s ref Self) Area() f64
	func (s ref Self) Describe() string { return "a shape" }
}

trait Named {
	var name string
	func Make(text ref string) Self
}

trait Solid: Shape, Clone {
	func (s ref Self) Volume() f64
}

trait Tagged {
	var tag string = "none" // ERROR "a trait field takes no default"
}
```

## Function declarations

A function declaration binds an identifier to a function.

```ebnf
FunctionDecl   = "func" [ FunctionOwner "." ] identifier [ TypeParameters ] Signature [ FunctionBody ] .
FunctionOwner  = identifier [ "<" identifier { "," identifier } ">" ] .
FunctionBody   = Block .
Signature      = Parameters [ Result ] .
Parameters     = "(" [ ParameterDecl { "," ParameterDecl } [ "," ] ] ")" .
ParameterDecl  = [ "keep" ] [ IdentifierList ] [ "..." ] Type .
Result         = Type .
```

A parameter declaration of names declares a parameter of its type for each, `(from, to int)`; one of a type alone declares a parameter with no name, `func(int, string)`. Identifiers separated by commas are names when a type follows the last of them and types otherwise: `(a, b int)` is two `int` parameters, and `(a, b)` two parameters of the types `a` and `b`. A parameter is taken by value, or borrowed when its type is a `ref` or a `mut` one ([ownership](08-ownership.md)). `keep` before a parameter says that what is lent there may still be used after the call returns ([kept borrows](08-ownership.md#kept-borrows)): it marks every name that shares the type, `(keep a, b ref string)`, or in a function type the one type it is before, `func(mut []ref string, keep ref string)`. The last parameter may be variadic, written with `...` before its type, `...T` or `...ref T`, and another is refused, `can only use ... with the final parameter` ([expressions](06-expressions.md)). A parameter takes no attribute, `a parameter takes none`.

A function has one result or none: a function with no result type returns the unit `()`, and one whose results are written as a parenthesized list of types, `(int, string)`, returns one tuple of them. A result has no name.

A function without a body is declared by a package that binds C, as [the boundary with C](14-boundary-with-c.md) says, and by the standard library; in the main package it is refused, `missing function body`. A function's block holds its parameters and its body's statements ([blocks](#blocks)).

A function declared as `func T.Name`, with a type's name before its own, is a **function of the type** `T`: it takes no value of `T`, is called through the type, `Point.Parse("1,2")`, and is a member of the type, beside its methods, with which it shares its names. A generic type writes its type parameters' names, `func Pair<A, B>.Of(a A, b B) Pair<A, B>`, without their bounds, which the type declares, `a function of a type names its type's parameters, whose bounds the type declares: A takes none here`, and may name them otherwise than its declaration does. The type is a type the same package declares: another package's is refused, `cannot define new functions on non-local type`, and so is a trait, whose functions each implementing type declares, `is a trait: it lists the functions it requires` ([why](../design/00-syntax-conventions.md#functions-of-a-type)).

<!-- spec: declarations -->
```go
struct Point { x, y int }

func Distance(from, to Point) int { return to.x - from.x }

func Sum(xs ...int) int { return len(xs) }

func Split(text ref string) (int, string) { return (len(text), "") }

func Point.Origin() Point { return Point{x: 0, y: 0} }

struct Pair<A, B> { a A; b B }

func Pair<First, Second>.Of(a First, b Second) Pair<First, Second> { return Pair<First, Second>{a: a, b: b} }

func Join(parts ...string, sep string) {} // ERROR "can only use ... with the final parameter"
```

## Method declarations

A method is a function with a receiver: a value of a type, named before the method's name, through which the method is called.

```ebnf
MethodDecl = "func" Receiver identifier [ TypeParameters ] Signature [ FunctionBody ] .
Receiver   = "(" [ "keep" ] identifier Type ")" .
```

The receiver has a name and a type, and its type is a type the same package declares, `T`, or a borrow of one, `ref T` or `mut T`: a method with a receiver `T` takes the value, moving it unless it is `Copy`; one with `ref T` borrows it shared; one with `mut T` borrows it exclusively, and may change it ([ownership](08-ownership.md)). A receiver of any other type is refused, `a receiver must be a declared type, a ref or mut of one`; one of another package's type, `cannot define new methods on non-local type` ([packages and modules](12-packages-and-modules.md#packages)); and one with no name, `receiver needs a name and a type: (t ref Tree)`. The method belongs to the receiver's type, whatever the receiver's form, and the type's methods and functions have distinct names, `method Size.Area redeclared`.

A method of a generic type names the type's parameters in its receiver, one plain name for each, `(l mut List<T>)`, and may name them otherwise than the type's declaration does; a name that is already a type is refused, `a method's receiver names the type's parameters: List<T>`. A method may declare type parameters of its own after its name, `func (l ref List<T>) Map<U>(f func(ref T) U) List<U>`, whose names differ from those its receiver names ([traits and generics](09-traits-and-generics.md)).

<!-- spec: declarations -->
```go
struct Counter { n int }

func (c Counter) Done() Counter { return c }

func (c ref Counter) Value() int { return c.n }

func (c mut Counter) Add(by int) { c.n += by }

struct List<T> { xs []T }

func (l ref List<E>) Len() int { return len(l.xs) }

func (l ref List<T>) Map<U>(f func(ref T) U) List<U> { return List<U>{xs: []U{}} }

func (l ref List<int>) Sum() int { return 0 } // ERROR "a method's receiver names the type's parameters"

func (n int) Twice() int { return n * 2 } // ERROR "a receiver must be a declared type, a ref or mut of one"
```

<!-- spec: declarations -->
```go
struct Tree {}

func (Tree) Size() int { return 0 } // ERROR "receiver needs a name and a type"
```

## Type parameters

A struct, an enum, a trait, a type declared with `type`, a function and a method may declare type parameters, in angle brackets after the declared name.

```ebnf
TypeParameters = "<" TypeParamDecl { "," TypeParamDecl } ">" .
TypeParamDecl  = identifier [ ":" Bound { "+" Bound } ] .
Bound          = TypeName [ TypeArgs ] .
```

A type parameter may have bounds after a `:`, joined with `+`, each a trait, with its type arguments when it takes some, `<K: Hash + Clone, V>`, `<I: Iterator<T>>`. One bound alone may be the type `int`, which makes the parameter a length, `<T, N: int>` ([length parameters](09-traits-and-generics.md#length-parameters)); any other bound that is not a trait is refused, `a length parameter is bounded by int alone` for another integer type, and `a type parameter is bounded by traits, or by int for a length` for any other type. A declaration's type parameters have distinct names. What a bound requires, how a type argument is given or inferred and how a generic declaration is compiled for its type arguments are as [traits and generics](09-traits-and-generics.md) says ([why](../design/00-syntax-conventions.md#types)).

<!-- spec: declarations -->
```go
struct Cache<K: Hash + Clone, V> {
	entries map[K]V
}

func Largest<T: Ord + Copy>(xs ref []T) T? { return None }

func Window<N: int>() {}

func Bounded<T: i32>() {} // ERROR "a length parameter is bounded by int alone"

func Named<T: string>() {} // ERROR "string is not a trait: a type parameter is bounded by traits, or by int for a length"
```

## Attributes

An attribute is a constant written on a field, a variant or a struct or enum type, which a function that reflects on the declaration reads when the program is compiled.

```ebnf
Attribute = "@" PrimaryExpr .
```

An attribute is written after what it is about: after a field's type and its default, `port int = 8080 @Doc("the port")`; after a variant and its fields, `Circle(r f64) @Doc("round")`, and after the type of a variant's field; and on a struct or an enum after its name, its type parameters and its `impl` list, before its body. Several are written one after another. Before a body, a composite literal is written in parentheses, `struct Digit @(Range{min: 0, max: 9}) {`, since the `{` there opens the body. A function, a method, a parameter, a trait and a type declared with `type` take no attribute; one written on a parameter is refused, `an attribute is written on a field, a variant or a struct or enum: a parameter takes none`.

The expression is a constant of a type that lists the predeclared trait `Attribute`, written as a constant expression or, for a struct with no fields, as the struct's name alone, `@Skip`. One of a type that does not list `Attribute` is refused, `a value of type int is not an attribute`, and so is one type given twice on one declaration, `is given twice`. A type that lists `FieldAttribute`, `VariantAttribute` or `TypeAttribute` is written on fields, variants or types alone, and is refused elsewhere, `Skip is not written on a type: it lists FieldAttribute`. How a function reads an attribute is as [traits and generics](09-traits-and-generics.md) says ([why](../design/11-reflection-at-compile-time.md#8-attributes)).

<!-- spec: declarations -->
```go
type Doc string impl Attribute

struct Skip impl FieldAttribute {}

struct Range impl TypeAttribute { min int; max int }

struct Digit @(Range{min: 0, max: 9}) @Doc("one decimal digit") {
	value int = 0 @Doc("the digit")
	cache int @Skip
}

enum Shape @Doc("a plane figure") {
	Circle(r f64 @Doc("the radius")) @Doc("round")
	Square(side f64)
}

struct Port @Skip { // ERROR "Skip is not written on a type: it lists FieldAttribute"
	n int @Doc("a") @Doc("b") // ERROR "Doc is given twice"
	host string @5 // ERROR "a value of type int is not an attribute"
}
```

### The attribute the compiler reads

`Align` is a predeclared attribute, `type Align int impl TypeAttribute`, and the one attribute the compiler reads for itself: written on a struct, it gives the struct the alignment its value says ([Struct types](04-types.md#struct-types)). Its value is a constant power of two from 1 to 128, a cache line, `Align takes a power of two up to 128`; on an enum it is refused, `Align is written on a struct: an enum's payload is words`. `CacheLine` is a predeclared constant of type `Align`, 128, the alignment that puts a struct on a cache line of its own on every platform Snello builds for, so a struct that must not share a line with another writes `@CacheLine` and no number. A program reads `Align` as any attribute, `attr(T, Align)`, in a generic function.

<!-- spec: declarations -->
```go
struct Shard @CacheLine { hits int }
struct Lane @Align(16) { x f32; y f32 }
struct Odd @Align(48) { n int } // ERROR "Align takes a power of two up to 128"
enum State @Align(64) { Idle; Busy } // ERROR "Align is written on a struct: an enum's payload is words"
enum Holder { One(s Shard); None } // ERROR "an aligned struct is not a variant's field: hold it in a struct, an option or a tuple"
```
