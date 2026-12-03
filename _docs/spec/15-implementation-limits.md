# Implementation limits

The compiler and the runtime hold a program to the limits below. A program within them has the behavior the rest of this specification gives it; one past a limit is refused by the compiler, panics, or ends, as each limit says. The forms the checker accepts and the backend does not compile yet are listed at the end.

## Integers and lengths

`int` and `uint` are 64 bits wide on every platform the language supports, as `i64` and `u64` are ([number types](04-types.md#number-types)), and every supported platform has 64-bit addresses. A length, a capacity and an index are `int`s, so no array, slice, string or map holds more than 9223372036854775807 elements, bytes or entries, and the memory below bounds them first.

- **An array's length** is a constant of `int`, from 0 to 9223372036854775807; a larger one is refused, `constant 9223372036854775808 overflows int`, and a negative one, `array length must be a non-negative integer constant`.
- **A slice's capacity** is at most the number of its elements whose bytes an address reaches, 9223372036854775807 bytes in all: `make` of a larger one panics, `makeslice: cap out of range`, and a slice grown past it, `growslice: cap out of range`.
- **A map** holds at most 2147483648 entries; an insertion past that panics, `map: too many entries`.
- **A channel's buffer** is at most what an address reaches; `make(chan T, n)` of a larger `n` panics, `makechan: size out of range`.
- **An enum's variant** is recorded in 32 bits: an enum has fewer than 2147483648 variants. A struct's fields, an enum's variants' fields and a function's parameters have no limit of their own.

<!-- spec: declarations -->
```go
var most [0]int
var tooLong [1 << 63]int // ERROR "constant 9223372036854775808 overflows int"
var negative [-1]int // ERROR "array length must be a non-negative integer constant"
```

## Memory

Every value a program makes on the heap, the elements of a slice, a map's entries, a string built at run time, a value behind a pointer, a channel and a task, is memory the system gives. When the system gives none, the allocation panics, `out of memory` ([run-time panics](10-errors-and-panics.md#run-time-panics)). On Windows, a task that needs a guarded stack ([stacks](#stacks)) charges the whole of it to the system's commit limit, and a spawn past that limit panics, `cannot reserve a task's stack: the system's commit limit is reached`.

## Stacks

- **The main task** runs on the stack of the process's main thread, of the size the system gives it.
- **Every other task** has a stack the build bounds, from the deepest chain of calls the task's function can make in the linked program: a task whose chain it bounds gets a stack of the smallest of six sizes that holds it, 2, 4, 8, 16, 32 or 64 KB, and never runs past it; a task whose chain it cannot bound, through a recursion, a call through a function value whose targets it does not know, or a call into a shared library other than the system's C library, and a task whose chain needs more than 64 KB, gets a stack of 256 KB behind a page of no access ([why](../design/06-tasks-and-channels.md#what-it-costs)). A task whose stack is bounded is given it when it first runs, and one of 256 KB when it is spawned: a system with no memory left for a bounded task's stack ends the program with `fatal error: cannot reserve a task's stack` and the status 2.
- **A task that runs past its stack**, the main task's or a 256 KB one, reaches a page of no access and ends the program by the system's memory fault: no message is printed, no deferred call runs and nothing is dropped. On Linux and macOS the program ends by the signal of the fault; on Windows the system reports a stack overflow and ends the process ([why](../design/12-platforms.md#task-stacks)).

## Compile-time reflection

The compiler follows a chain of calls of generic functions, each with types not asked about before, to a depth of 256; a deeper chain is refused, `the calls of generic functions go deeper than 256, more than the compiler follows` ([the checks of an instance](09-traits-and-generics.md#the-checks-of-an-instance)).

## Formats

A width or a precision in a format of the `fmt` package is at most 1000000; a larger one is refused, `fmt takes a width and a precision of 1000000 at most`.

<!-- spec: declarations -->
```go
import "fmt"

func show() {
	fmt.Printf("%8.3f\n", 2.5)
	fmt.Printf("%2000000d\n", 1) // ERROR "fmt takes a width and a precision of 1000000 at most"
}
```

## Panic traces

The trace a panic prints ([what a panic does](10-errors-and-panics.md#what-a-panic-does)) shows at most 128 frames, the innermost; a deeper stack is shown to that depth. A line of a trace is at most 512 bytes, and a longer one is cut.

## The exit status

The status `os.Exit(code)` ends a program with is the `int` `code` as the system keeps it: on Linux and macOS its low eight bits, from 0 to 255 ([the exit status](13-program-execution.md#the-exit-status)).

## Forms the backend does not compile yet

The checker accepts these forms, `snello check` passes them, and a build of a program that holds one is refused with the message, at the position of the form:

| Form | Message |
|---|---|
| a `defer` statement inside a `for` loop of the function it is written in ([defer statements](07-statements.md#defer-statements)) | `the LLVM backend does not support defer inside a loop yet` |
| a method value, a method selected and not called, `read := n.Value` ([selectors](06-expressions.md#selectors)) | `the LLVM backend does not support methods as values yet` |
| a function of a standard package that the compiler provides, used as a value, `f := os.Exit` | `the LLVM backend does not support a function the compiler provides, os.Exit, as a value yet` |

Each is written in a form the backend compiles: a deferred call in a function literal called in the loop, a function literal that calls the method, `func() int { return n.Value() }`, and one that calls the function.

<!-- spec: declarations -->
```go
import (
	"fmt"
	"os"
)

struct Counter { n int }

func (c ref Counter) Value() int { return c.n }

func refusedWhenBuilt(c Counter) {
	for i := 0; i < 2; i++ {
		defer fmt.Println("pass", i)
	}

	read := c.Value
	exit := os.Exit
	_ = read
	_ = exit
}

func compiled(c Counter) {
	for i := 0; i < 2; i++ {
		func() {
			defer fmt.Println("pass", i)
		}()
	}

	read := func() int { return c.Value() }
	exit := func(code int) { os.Exit(code) }
	_ = read
	_ = exit
}
```
