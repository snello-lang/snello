# 47. Format arguments: `fmt.Args`

`fmt.Printf("%s has %d items\n", name, n)` takes a format and its arguments, and the compiler checks the format against them where the call is written. A function of your own can be called the same way: give it a last parameter of type `fmt.Args`.

```go
struct Logger {
	verbose bool
}

func (l ref Logger) Debug(a fmt.Args) {
	if l.verbose {
		fmt.Printf(a)
	}
}

l.Debug("%s has %d items\n", name, n)    // checked here, as Printf is
l.Debug("%s has %d items\n", n, name)    // l.Debug format %s takes a string, not int
```

`examples/logging/` is a logger with levels written this way, and `compiler/internal/backendtest/testdata/format-args.snello` runs every form of call this chapter shows, in release and debug builds.

## Why it is there

A logger is called with a message made of values: a count, a path, a duration. Without `fmt.Args` it takes a finished string, `log.Info(fmt.Sprintf("served %d in %v", n, d))`, and that costs twice:

- **The string is made whether the line is written or not.** A logger whose level is off still pays for every `Sprintf` its callers made, an allocation and the formatting of every value, and a program that logs in a loop pays it at every pass.
- **The check is at `Sprintf`, not at the logger.** It holds, but the caller writes the formatting by hand at every call, and the logger can do nothing with the format itself, such as keying on it.

With a `fmt.Args` parameter, the call is `log.Info("served %d in %v", n, d)`. The format is checked against `n` and `d` at that line, nothing is formatted until the logger asks for it, and a level that is off formats nothing.

## The rule of calls

A function whose last parameter is of type `fmt.Args` is called in one of two ways:

- **With a format and its arguments** in that parameter's place, `info("%d items", n)`. The format is a string literal or a constant, as `Printf`'s is, and is checked against the arguments with `Printf`'s messages: each verb takes the types it prints, and there are as many arguments as verbs. The compiler builds the `Args` there.
- **With an `Args` it was given**, passed on, `info(a)`. A function that takes one hands it to another, as `Debug` hands it to `fmt.Printf`.

The parameters before it are passed as usual, `show(width, "%5.2f", x)`, and the method, closure and generic function forms are the same:

```go
func show(width int, a fmt.Args) { ... }

show(8, "%5.2f\n", 2.5)
log.Info("%v served", r)                       // a method
each := func(a fmt.Args) { fmt.Printf(a) }
each("closure %d\n", n)                        // a closure
```

What the compiler refuses:

```go
func info(a fmt.Args) {}

info(format, n)             // info takes its format as a string literal or a constant
info("%d", "x")             // info format %d takes an integer, not string
info("%d %d", 1)            // info format %d reads argument 2, but the call has 1
info("%d", xs...)           // cannot use ... in a call of info: it takes a format and its arguments, not a slice

func log(a fmt.Args, level int) {}   // fmt.Args is the last parameter of a function, once
```

A format the program builds when it runs cannot be checked, so it is not a format: format it first, `fmt.Sprintf`, and pass the string as a value, `info("%s", text)`.

## What a function can do with one

`fmt.Args` is a value with three things in it, none of which a function can take apart:

- **Format it.** `fmt.Printf(a)` prints it, `fmt.Sprintf(a)` returns it as a new string, and `fmt.Fprintf(mut w, a)` writes it to any `io.Writer`. So do `testing.Logf(a)` and `expect.Failf(a)` in a test. An `Args` is a `fmt.Stringer`, so `fmt.Println(a)` and a verb, `fmt.Printf("[%v]", a)`, print its text too.
- **Pass it on**, to another function that takes one.
- **Read its format**, `a.Format()`, the format as it was written, for a logger that counts or groups its lines by it.

It cannot read one argument out, count them or ask their types: that would be reflection when the program runs, which Snello does not have. A program cannot build one either: `fmt.Args{}` is refused, and `var a fmt.Args` has no zero value. The one way to make one is a call.

## It lives in its statement

An `Args` lends the arguments of the call that built it, so it is a value that holds borrows, under the rules of [chapter 6](06-borrows.md). It also borrows what the call lays out for it in the caller's frame, which lasts until the statement that built it ends. So an `Args` is passed on, formatted or dropped within that statement, and kept past it is refused:

```go
func pass(a fmt.Args) fmt.Args { return a }

fmt.Printf(pass("%d\n", n))      // formatted within the statement
a := pass("%d\n", n)             // cannot keep a borrow of a temporary: the Args pass(...) is called with is dropped when the statement ends
```

While it lives, what it lends is lent: an argument cannot be moved or changed during the call. A temporary given as an argument, `info("%s", fmt.Sprint(n))`, is dropped when the call returns, as a temporary lent to any call is.

No task is spawned with one, since a task holds no borrow: `spawn info("%d", n)` is refused, `a spawned task cannot hold a borrow`. A logger that writes from a task of its own formats the line first, `fmt.Sprintf(a)`, and sends the string.

A deferred call, `defer info("%d\n", n)`, reads its arguments as a deferred `Printf` does: a value that is `Copy` is saved when the `defer` runs, another argument is viewed until the call runs, a variable written `ref n` is read then, and the `Args` is built when the call runs. A function cannot defer the formatting of an `Args` it was given, `defer fmt.Printf(a)`, since the deferred call would run after the statement that built `a`: format it first, `line := fmt.Sprintf(a)`, and defer the print of the string.

## What it costs

Nothing is allocated where the call is, and nothing of the format is read when the program runs:

- **The format is a constant.** The compiler reads it once, when the program is compiled, and keeps the format and the text between its verbs in a table in the program's read-only data.
- **Each argument is lent**, its address laid out in the caller's frame beside a function the compiler chose for its type and its verb, the same formatting `Printf` would write for it, width, precision and flags included.
- **A function that drops the `Args` formats nothing.** A logger whose level is off pays for the call and for laying out the addresses, and nothing more.

Formatting walks the table: each piece of text and each argument's text, the latter through its function, appended to one buffer that becomes the string. A call of `fmt.Printf`, `Sprintf` or `Fprintf` with its format written at the call does not walk anything: the compiler writes the formatting in place, as it always did, so `Printf` costs what it cost.

## `fmt.Args` and `...ref any`

`fmt.Println(args ...ref any)` prints values with no format, each by `%v`; `fmt.Printf(a fmt.Args)` takes a format and its arguments. `any` is no type a value has: the compiler writes each call of `Println` by its arguments' own types, which is possible only because `Println` has no body. A function with a body runs for every caller, so it needs a value that says how to format each argument, and `fmt.Args` is that value. That is why `...ref any` stays `fmt`'s, and why any function that takes a format takes a `fmt.Args`.
