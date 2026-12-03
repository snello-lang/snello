# Program execution

A program runs from its `main` function to the end of it, or to the call, the panic or the signal that ends it first. Nothing of a package runs before `main`.

## The main function

A program is its main package, the package that declares a function named `main` ([the main package](12-packages-and-modules.md#the-main-package)). `main` takes no type parameters, no parameters and no results, `func main()`; another signature is refused, `func main must have no type parameters, no parameters and no results`. The program's arguments are in `os.Args`, a `[]string`: the path the program was started by, then each argument as the system gave it.

<!-- spec: program -->
```go
package main

func main(args []string) int { // ERROR "func main must have no type parameters, no parameters and no results"
	return len(args)
}
```

<!-- spec: program -->
```go
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("usage:", os.Args[0], "NAME")
		os.Exit(2)
	}

	fmt.Println("hello,", os.Args[1])
}
```

## Initialization

A program starts with one task, the main task, which calls `main` ([tasks](11-tasks-and-memory-model.md#tasks)). Nothing runs before it:

- **A constant** is folded when the program is compiled ([constants](03-constants.md)), and nothing computes it when the program runs.
- **A package variable** whose value is a literal, or an array or struct literal of literals, holds it from the start. Any other is made the first time the program uses it, in the task that uses it first, and once; a task that reaches it while another makes it waits until it is made; a variable no running path uses is never made ([package variables](05-declarations.md#package-variables)).
- **No package has a function that runs before `main`**: a package function named `init` is refused ([package variables](05-declarations.md#package-variables)), and an import runs nothing. So packages and their variables have no order of initialization.

<!-- spec: program -->
```go
package main

import "fmt"

func load() int {
	fmt.Println("making limit")
	return 42
}

var limit int = load()
var plain = 7
var unused int = load()

func main() {
	fmt.Println("main starts", plain)
	fmt.Println(limit)
	fmt.Println(limit)
}
```

The program prints `main starts 7`, then `making limit` once, then `42` twice; `unused` is never made.

## How a program ends

A program ends in one of these ways, each with its [exit status](#the-exit-status):

- **`main` returns.** Its deferred calls run and its variables are dropped as any function's are ([drops](08-ownership.md#drops)). Then, when no other task of the program is running, each package variable that was made and owns something is dropped, those of the program and of the standard packages it links, their `Drop` methods running; when a task is still running, none is dropped, and the end of the process frees their memory without their `Drop` ([why](../design/03-ownership-across-tasks.md#package-variables)). The program then ends with the status 0. A task still running stops where it is, without its deferred calls or its drops: nothing waits for it, and a program that must wait for its tasks says so, with a channel, a `sync.WaitGroup` or a task's handle ([tasks](11-tasks-and-memory-model.md#tasks)).
- **`os.Exit(code)` is called**, in any task. The program ends at once with the status `code`: what the program has written to its standard output is written out, and nothing else runs, no deferred call and no drop of any task, and no package variable is dropped. `os.Exit` never returns, and a call of it may end an arm or a branch where a value is wanted, as a call of `panic` may.
- **A panic** that no handle contains, in the main task or in a task a `spawn` statement started, ends the program with the status 2 ([what a panic does](10-errors-and-panics.md#what-a-panic-does)).
- **No task can run again**: every task waits for an operation no task will make, with no wake to come from outside the tasks. The program stops with `fatal error: all tasks are asleep - deadlock!` and the status 2 ([tasks](11-tasks-and-memory-model.md#tasks)). A `select` with no case, or a receive on a channel no task will send on, in a `main` that no other task will wake, ends the program so.
- **A signal.** An interrupt, Ctrl-C from the terminal, or a terminate signal, which the program has neither asked to receive with `signal.Notify` nor to ignore, cancels every task ([cancellation and deadlines](11-tasks-and-memory-model.md#cancellation-and-deadlines)): each wait returns as a cancel makes it, so `main` returns, with its drops, and then the program ends by the signal itself, the signal's default action, so that the shell sees a program the signal ended, the status 130 for an interrupt and 143 for a terminate in a shell of Linux or macOS; on Windows the status is `STATUS_CONTROL_C_EXIT`. A second such signal ends the program at once, by its default action, with nothing more run. Every other signal keeps its default action: a hangup ends the program at once, with no drop. A write to the standard output or the standard error whose reader has gone ends the program by the broken-pipe signal's default action, with no drop; on any other file or socket it fails with an `io.Error` of kind `io.BrokenPipe` ([why](../design/05-standard-library.md#ossignal)).
- **A task runs past its stack.** The program ends by the system's memory fault, with no message and no drop ([stacks](15-implementation-limits.md#stacks)).

<!-- spec: declarations -->
```go
import (
	"fmt"
	"os"
)

func level(name ref string) int {
	return match name {
		"low" => 1,
		"high" => 2,
		_ => {
			fmt.Println("unknown level", name)
			os.Exit(2)
		},
	}
}
```

## The exit status

| The program ends by | Status |
|---|---|
| `main` returning | 0 |
| `os.Exit(code)` | `code`, as the system keeps it: on Linux and macOS its low eight bits, so `os.Exit(257)` gives 1 and `os.Exit(-1)` gives 255 |
| a panic | 2 |
| a deadlock | 2 |
| an interrupt or a terminate signal | the signal's: 130 and 143 in a shell of Linux or macOS, `STATUS_CONTROL_C_EXIT` on Windows |
| a hangup or a broken pipe on the standard output or error | the signal's: 129 and 141 in a shell of Linux or macOS |
| a task past its stack | the system's memory fault's |

A build for a debugger, `snello build -debug`, checks at the end of a program `main` returned from that every block of memory the program allocated was released. It first waits up to a fifth of a second for tasks that are ending; with a task still running then, it prints `snello: 1 tasks still running at exit; the blocks were not checked`, with the count, checks no block, and ends with the status 0. Otherwise it prints each block not released, under `snello: 1 blocks (8 bytes) not released`, with the counts, and ends with the status 3; a panic a handle contained leaves the memory of the frames it abandoned unreleased, which the report counts. An optimized build checks nothing at the end.
