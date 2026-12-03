# Errors and panics

A value that may be missing is an option, and an operation that may fail returns a `Result`: both are values, returned, matched and passed on like any other, and nothing in the language unwinds on a failure the program is meant to handle. A *panic* is for a mistake in the program itself: it ends the task it happens in, and nothing in a program stops it ([why](../design/01-language-design.md#features-the-goals-force)).

## Options

An option, `T?`, holds a value of `T`, `Some(v)`, or nothing, `None` ([option types](04-types.md#option-types)). A function whose answer may be absent, a lookup, a search, the first element of an empty slice, returns an option. An option is read by a `match` on its two variants, by an `if` that binds its value ([if statements](07-statements.md#if-statements)), by `??`, which gives another value or leaves where it holds none ([the coalesce operator](06-expressions.md#the-coalesce-operator)), by `?`, which returns `None` from a function returning an option ([the try operator](06-expressions.md#the-try-operator)), and by its methods ([methods of options and results](#methods-of-options-and-results)).

<!-- spec: declarations -->
```go
func find(names ref []string, wanted ref string) int? {
	for i, name := range names {
		if name == wanted {
			return Some(i)
		}
	}

	return None
}

func second(names ref []string) int? {
	at := find(names, "ada")?
	return Some(at + 1)
}

func position(names ref []string) int {
	if at := find(names, "alan") {
		return at
	}

	return find(names, "grace") ?? -1
}
```

## Results

A `Result<T, E>` holds a value of `T`, `Ok(v)`, or an error of `E`, `Err(e)` ([result types](04-types.md#result-types)). A function that may fail returns a `Result`. `E` is any type; a type made to be an error implements the trait [`Error`](#the-error-trait), and `Result<T, Error>`, whose error is a trait value of `Error`, holds an error of any type that implements it. There is no predeclared `error` type, `undefined: error`. A `Result` is read as an option is: by a `match`, by `??`, by `?`, which returns the error from a function returning a `Result`, converted as [the try operator](06-expressions.md#the-try-operator) gives, and by its methods.

<!-- spec: declarations -->
```go
import "strconv"

enum PortError impl Error {
	Parse(cause strconv.Error)
	OutOfRange(port int)
}

func port(text ref string) Result<int, PortError> {
	n := strconv.Atoi(text)?
	if n < 1 || n > 65535 {
		return Err(OutOfRange(n))
	}

	return Ok(n)
}

func portOr(text ref string, fallback int) int {
	return port(text) ?? fallback
}

func anyError(text ref string) Result<int, Error> {
	return Ok(port(text)?)
}

func old(text ref string) error { // ERROR "undefined: error"
	return port(text)
}
```

## Methods of options and results

An option and a `Result` have these predeclared methods. A method listed as taking the receiver moves it; one listed as lending it reads it in place.

| Method | Of `T?` | Of `Result<T, E>` |
|---|---|---|
| `IsSome() bool`, `IsNone() bool` | lends it: whether it holds a value, or none | |
| `IsOk() bool`, `IsErr() bool` | | lends it: whether it is `Ok`, or `Err` |
| `Expect(msg ref string) T` | takes it: the value, or a panic with `msg` | takes it: the value, or a panic with `msg`, `": "` and the error |
| `Unwrap() T` | takes it: the value, or a panic, `Unwrap on None` | takes it: the value, or a panic, `Unwrap on Err: ` and the error |
| `UnwrapOr(v T) T` | takes it: the value, or `v`, which is dropped when unused | the same, the error dropped |
| `UnwrapOrElse(f func(e E) T) T` | | takes it: the value, or `f` of the error, called only then |
| `Map<U>(f func(v T) U)` | takes it: `Some(f(v))`, or `None`; a `U?` | takes it: `Ok(f(v))`, or the error as it is; a `Result<U, E>` |
| `MapErr<U>(f func(e E) U) Result<T, U>` | | takes it: the value as it is, or `Err(f(e))` |
| `AndThen<U>(f)` | takes it: `f(v)`, `f` giving a `U?`, or `None` | takes it: `f(v)`, `f` giving a `Result<U, E>`, or the error as it is |
| `OrElse(f func() T?) T?` | takes it: itself when it holds a value, else `f()` | |
| `Ok() T?`, `Err() E?` | | takes it: the half it holds as an option, the other dropped |

Each function argument is called only when its method needs it. The error a panic of `Expect` or `Unwrap` prints is the error as `%v` prints it.

<!-- spec: statements -->
```go
var maybe int? = Some(2)
var parsed Result<int, string> = Ok(3)
var failed Result<int, string> = Err("no digits".Clone())
a := maybe.UnwrapOr(0)
b := parsed.Map(func(n int) int { return n * 2 }).UnwrapOrElse(func(e string) int { return len(e) })
c := maybe.AndThen(func(n int) int? { return if n > 0 { Some(n) } else { None } }).Expect("a positive count")
d := failed.Ok().IsSome()
_ = a
_ = b
_ = c
_ = d
```

## The Error trait

`Error` is the predeclared trait of an error type ([the standard traits](09-traits-and-generics.md#the-standard-traits)):

<!-- spec: fragment -->
```go
trait Error {
	func (s ref Self) Error() string
	func (s ref Self) Source() Error?
}
```

`Error()` is the error's message, a new string. `Source()` is the error this one wraps, its cause, as an owned trait value, or `None`. A struct, an enum, or a type declared over a predeclared type, `type Code int impl Error`, implements `Error` only by listing it.

- **A method a type does not write is derived.** The derived `Error()` is the value as the verb `%v` prints it, `Missing("port")` for a variant `Missing` holding the string `"port"`, `42` for `Code(42)`; each field must then be one the `fmt` package prints, and a field that is not, a function value or a trait value of a trait other than `Error` and `fmt.Stringer`, is refused at the declaration, `Job does not implement Error: field run has type func(), which cannot be printed`. The derived `Source()` is `None`. A type that writes its own `Error()` may hold anything.
- **A type that wraps another error writes `Source()`**, returning a clone of the cause, or a new value, as a trait value of `Error`.
- **An error prints as its message** wherever a value is printed, by `%v`, `%s`, `%q`, `fmt.Println`, and inside an `Err(...)`, a struct or a slice; so does a trait value of `Error`, through the method of the value it holds.
- **`%+v` prints the chain**: the message, then the message of each source in turn, each after `": "`, down to an error whose `Source()` is `None`; on an error with no source it prints what `%v` prints. The `+` flag goes with `v` alone and on an error alone, `fmt.Printf format %+v takes an error, not int`.

The standard library's errors are types of this kind: `io.Error`, which every function of `os` and `net` that may fail returns, and `strconv.Error` ([why](../design/05-standard-library.md#the-error-trait-whole-and-no-errors-package)).

<!-- spec: program -->
```go
package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
)

enum ConfigError impl Error, Clone {
	Read(cause io.Error)
	Parse(cause strconv.Error)
	Missing(key string)
}

struct LoadError impl Error, Clone {
	path  string
	cause ConfigError
}

func (e ref LoadError) Error() string { return fmt.Sprintf("load %s", e.path) }

func (e ref LoadError) Source() Error? { return Some(e.cause.Clone()) }

type Code int impl Error

struct Job impl Error { run func() } // ERROR "Job does not implement Error: field run has type func(), which cannot be printed"

func port(path ref string) Result<int, ConfigError> {
	text := os.ReadToString(path)?
	return Ok(strconv.Atoi(ref text)?)
}

func load(path string) Result<int, LoadError> {
	return port(ref path).MapErr(func(e ConfigError) LoadError {
		return LoadError{path: path.Clone(), cause: e}
	})
}

func main() {
	match load("/nonexistent/app.conf") {
		Ok(n) => fmt.Println(n),
		Err(e) => {
			fmt.Printf("%v\n%+v\n", e, e)
			var cause Error = e
			fmt.Println(cause.Source().IsSome(), Code(42), Missing("port"))
		},
	}

	fmt.Printf("%+v\n", 3) // ERROR "fmt.Printf format %+v takes an error, not int"
}
```

Run without the two refused lines, the program prints `load /nonexistent/app.conf`, then `load /nonexistent/app.conf: Read("open /nonexistent/app.conf: no such file or directory")`, then `true 42 Missing("port")`.

## The panic function

`panic(msg)` panics with the message `msg`. It takes one argument, `panic takes one message`, which is what a `ref string` parameter takes, a string owned or lent; any other value is refused, a type declared over `string` among them, `panic takes a string, the message, and a value of type int is not one`. A call of `panic` gives no value and is an expression of every type, so it may end an arm or a branch where a value is wanted ([assignability](04-types.md#assignability)), and it is a terminating statement ([terminating statements](07-statements.md#terminating-statements)).

<!-- spec: declarations -->
```go
type Reason string

func name(state int) string {
	var name string = match state {
		0 => "idle",
		1 => "busy",
		_ => panic("unreachable: a state has no other value"),
	}
	detail := "state ".Clone() + name
	if state > 2 {
		panic(ref detail)
	}
	return detail
}

func refused() {
	panic(42) // ERROR "panic takes a string, the message, and a value of type int is not one"
	panic(Reason("no")) // ERROR "a value of type Reason is not one"
	panic() // ERROR "panic takes one message"
}
```

## Run-time panics

Besides a call of `panic`, these operations panic when the program runs, with the message given:

| Operation | Panics when | Message |
|---|---|---|
| `a[i]` on an array, a slice or a string | `i < 0` or `i >= len(a)` | `index out of range [5] with length 3` |
| `a[lo:hi]` | not `0 <= lo <= hi <= len(a)` | `slice bounds out of range [:9] with length 4`, `slice bounds out of range [3:1]` |
| `x / y`, `x % y` on integers | `y` is zero | `integer divide by zero` |
| `make([]T, n)`, `make([]T, n, c)` | `n < 0`, or `c < n`, or a capacity whose bytes no address reaches | `makeslice: len out of range`, `makeslice: cap out of range` |
| `make(chan T, n)` | `n < 0` | `makechan: size out of range` |
| `o.Expect(msg)`, `r.Expect(msg)` | `None`, `Err(e)` | `msg`, or `msg: e` |
| `o.Unwrap()`, `r.Unwrap()` | `None`, `Err(e)` | `Unwrap on None`, `Unwrap on Err: e` |
| a slice's `Swap`, `Remove` and `Insert` | an index out of range | as an index or a slice expression's |
| a slice's `Push`, `Insert`, `Grow` and the other methods that change its length | the slice is a sub-slice, a view | `Push on a sub-slice: it lends the elements of its slice and cannot change its length`, the method's name first |
| the first use of a package variable | its initial value reads the variable itself | `package variable a is read by its own initializer` ([package variables](05-declarations.md#package-variables)) |
| any allocation | the system gives no memory | `out of memory` |

Nothing else of the language panics. Integer arithmetic wraps, the least value of a signed type divided by `-1` included; floating-point arithmetic gives infinities and NaNs; a conversion never fails, a floating-point value past an integer type's range giving the nearest end of it and a NaN zero ([conversions](04-types.md#conversions)). A literal or a constant expression is folded when the program is compiled, so a constant index out of an array's range, or a constant division by zero, is refused there and not at run time ([folding](03-constants.md#folding)); an expression that is not folded panics as any other.

The statements below compile, and each marked line panics when it runs, with the message beside it:

<!-- spec: statements -->
```go
xs := []int{1, 2, 3}
i := 5
lo, hi := 3, 1
zero := 0
var none int? = None
if len(xs) > 9 {
	_ = xs[i]           // index out of range [5] with length 3
	_ = xs[lo:hi]       // slice bounds out of range [3:1]
	_ = 7 / zero        // integer divide by zero
	_ = make([]int, -i) // makeslice: len out of range
	_ = none.Expect("a value was set") // a value was set
}
```

## What a panic does

A panic, in any task:

1. **Prints.** What the program has written to its standard output is written out, and then the line `panic: ` and the message, on the standard error, followed by the *trace*: the functions of the program and of the standard library on the panicking task's stack, innermost first, one line each, a tab, the function's name, ` at `, the file and the line, `	Grid.At at grid.snello:3`. A function of another package is named with its package's name, `json.Parse`, a method with its type's, `Grid.At`, a function literal after the function it is in, `main.func1`, and an instance of a generic function with its type arguments. The runtime's own functions are not shown. The trace is the stack at the panic, read before anything below runs. A build for a debugger, `snello build -debug`, gives every frame its exact line; an optimized build may print a frame with its file alone, `main at grid.snello`, and may leave out a function the optimizer wrote into another ([why](../design/07-lowering.md#a-panics-trace)). How many frames are shown is [limited](15-implementation-limits.md#panic-traces).
2. **Unwinds the task.** The deferred calls of every function on the panicking task's stack run, each once, and the values the task owns whose type implements `Drop`, or holds a part that does, are dropped, their `Drop` methods running; the channel handles it holds are given up ([drops](08-ownership.md#drops)). They run last first across the whole stack: in each function in the order its return would run them, and the innermost function's first. A deferred call that panics on a return is not run again by its own panic, and the panic runs the calls and drops still to run. Memory the task owns that has no `Drop` to run is not released by the unwinding.
3. **Ends the task.** In the main task, or in a task a `spawn` statement started, the panic then ends the program, with the status 2. The other tasks stop where they are, without their deferred calls or their drops, and no package variable is dropped. In a task started by a `spawn` expression, for a handle, the panic ends that task alone: its handle's `Join` gives `Err` with a `task.Panic`, whose `Message()` lends the message, and the program goes on ([tasks](11-tasks-and-memory-model.md#tasks)). The memory such a task owned that had no `Drop` is not released while the program runs.

A panic while a panic unwinds, in a `Drop` method or a deferred call the unwinding runs, ends the program at once with the status 2: its message and its trace are printed after the first panic's, under a line `	while unwinding from panic: ` and the first message when the first was being unwound for a handle, and nothing more of the unwinding runs.

<!-- spec: program -->
```go
package main

import "fmt"

struct Conn impl Drop { name string }

func (c mut Conn) Drop() { fmt.Println("close", c.name) }

func read(xs ref []int, i int) int {
	c := Conn{name: "inner".Clone()}
	defer fmt.Println("deferred in read")
	return xs[i] + len(c.name)
}

func main() {
	c := Conn{name: "outer".Clone()}
	defer fmt.Println("deferred in main")
	fmt.Println("start", len(c.name))
	fmt.Println(read([]int{1, 2, 3}, 5))
}
```

The program prints `start 5`, then, on the standard error, `panic: index out of range [5] with length 3` and its trace, `read` above `main`; then `deferred in read`, `close inner`, `deferred in main` and `close outer`, and it ends with the status 2.

## A panic is not caught

A program has no way to stop a panic and go on in the task it happened in. The one containment is a task started for a handle, which the panic ends and whose `Join` reports it ([why](../design/00-syntax-conventions.md#a-handle-on-a-task)). `testing.Catch`, which runs a function and gives the message of the panic that ended it, is the test runner's, and is imported by test files alone ([packages](12-packages-and-modules.md#packages)).

## The standard library does not panic

A function or a method of a package of the standard library does not panic on a mistake its caller can make: an index past the end, a count below zero, a value it cannot use, a call in a state that does not allow it. It reports it through its result, an option, a `Result` or a `bool`, and does the nearest thing a count means where one has a meaning. What a function does with each argument is documented with it. It panics only where the program cannot go on otherwise, where the system gives no memory, `out of memory`, and where a task asks again for a lock it holds, which would wait for good, `deadlock: the task waits for a lock it holds`; and the functions of `expect` and `testing` that fail or skip a test panic, which the test runner catches. The predeclared operations and methods above are the language's, and panic as their table gives ([why](../design/00-syntax-conventions.md#zero-values)).
