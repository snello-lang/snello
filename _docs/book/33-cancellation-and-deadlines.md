# 33. Cancellation and deadlines

The design is "Cancellation and deadlines" in `../design/06-tasks-and-channels.md`, and the library's side the `task` package of `../design/05-standard-library.md`. The code is `std/task/task.snello`, `runtime/c/scope.c` and the waits of `chan.c`, `timer.c`, `net.c` and `lookup.c`.

A program that talks to the world waits: for a connection, for bytes, for a value on a channel, for a timer. Sooner or later it wants a wait to end for a reason of its own, the request has taken too long, the server is shutting down, another task has failed, and the question is how that reason reaches the wait. Go answers it with `context.Context`, a value handed by hand to every function that may block, and the chapter's last section maps it. Snello attaches the answer to the task: a deadline or a cancel reaches every call the task makes that waits, and every task it starts, with nothing passed and no signature changed.

## A deadline for a function's work

`task.Within(d, body)` runs `body` with a deadline `d` from now. Every call `body` makes that waits, and every task it starts, is under that deadline, whoever wrote the function being called; when the deadline passes, each wait that is open ends, and each call that would wait after it stops at once. `Within` returns `Some` with what `body` returned, or `None` when the body was cut short:

```go
page := task.Within(2 * time.Second, func() Result<Page, io.Error> {
	c := net.Dial(host, 443)?       // the dial, the write and the read share the two seconds
	c.WriteString(request)?
	return readPage(mut c)          // readPage was written with no word of deadlines
}) ?? Err(io.NewError("get", host, "timed out", io.TimedOut))
```

A value the body returns after it was cut short is dropped, and `None` comes back instead: a total summed from a channel the deadline ended early is never taken for the whole one. A body that wants the partial value anyway keeps it where it can reach it, in a variable outside the closure.

A deadline only narrows. `task.Within(10 * time.Second, ...)` inside a body with one second left still has one second, and no call widens a deadline it inherited. A `d` of zero or less has passed already: the body runs, every wait in it stops at once, and its value is dropped.

## A group cancelled

`task.Group`, chapter 28's, is a scope: the tasks added to it are cancelled together, by `g.Cancel()`, or by the first member to panic, so that the others stop. A member added to a cancelled group starts cancelled, and a task a member starts is in the group too, whenever it was started: a cancel reaches the whole tree of work under the group.

```go
g := task.NewGroup()
g.Add(spawn serve(listener))
g.Add(spawn flush(queue.Clone()))
_ = <-shutdown
g.Cancel()                              // every wait in serve and flush ends
match g.Wait() {
	Ok(_)  => {},
	Err(p) => fmt.Println("a task failed:", p.Message()),
}
```

A function's work is under the scope it runs in: a group made inside a `Within` is under its deadline, and a `Within` inside a member of a group is cancelled with the group. The main task is in no scope, and nothing cancels it.

## What a cancelled call does

A cancel lands where a task waits, and each call says it in the form it already has for "nothing more will come", so that no call gains a parameter or a second result type:

| The call | Cancelled while it waits, or called once cancelled |
|---|---|
| A library call returning `Result`: `Read`, `Write`, `Accept`, `Dial`, `LookupHost`, a child's `Wait` and its pipes' `Read` and `Write`, and what is built on them, `io.Copy`, `bufio` | `Err` of an `io.Error` of Kind `io.Cancelled`, or of Kind `io.TimedOut` when a deadline passed, the Kind a socket's own deadline gives; a `Write` reports the bytes it had written; a child runs on until its handle is dropped, which kills it, or `Detach` lets it go (chapter 36) |
| A receive, `<-ch`, `for range ch` | `None`, as from a channel that has ended: the loop ends |
| A send, `ch <- v` | drops the value and goes on, as a send with no receiver left does |
| `select` | one case is taken as if its channel had ended: a receive case with `None`, a send case dropping its value; a `select` with `default` does not wait and is not affected |
| `time.Sleep` | returns at once |
| `sync`'s `Cond.Wait` and `WaitWhile`, `Barrier.Wait`, `Semaphore.Acquire` | `false` from the first two, with the lock taken again; `None` from the others, an arrival at a barrier withdrawn and nothing acquired |
| `h.Join()`, `g.Wait()`, `wg.Wait()`, a lock's `Lock`, `Lazy.Get` | not affected, below |

A call that need not wait does not look: a send to a channel with room, a receive of a value already there, a `Read` of bytes the system has buffered. A loop that drains a full channel drains it. A file's `Read` is cancelled where it waits for another program: on Linux and macOS a pipe's, a terminal's and standard input's, so that an interrupt ends a program waiting for its input at once. A read of a regular file waits for the disk, which answers, and runs to its end, as every file's read does on Windows.

**`task.Cancelled()`** reports whether the running task's work is cancelled, by a `Cancel`, a panic in its group, or a deadline passed. A task whose receive gave `None` asks it to tell a cancel from the end of its channel, and a task that computes without waiting asks it between rounds, since a cancel lands only where a task waits:

```go
for r := range requests {           // None once cancelled: the loop ends
	serve(r)
}

if task.Cancelled() {
	fmt.Println("server stopping")
}
```

There is no channel to select on for the cancel: every wait already wakes, so a `select` needs no case for it.

**An interrupt is a cancel.** A program that asks for no signal is cancelled by the terminal's Ctrl-C or a `kill` exactly as this chapter says, every wait of every task returning and `main`'s drops running, and then ends by the signal; chapter 36 has it, with `signal.Notify` for a program that answers the signal itself.

## What is waited for, and what is never forced

`Join`, a group's `Wait` and a `WaitGroup`'s `Wait` are not cancelled. They wait for tasks that are cancelled with the waiter, since a task inherits its scope, and return once those tasks have stopped, with their results: returning sooner would leave tasks running with no one to wait for them. A lock is held for a few instructions and is not a place to stop, and a `Lazy`'s first `Get` is a lock held while its value is made.

A cancel is asked for and never forced. There is no kill, as a handle has none: a task stopped at an arbitrary instruction would leave a lock's value half changed and its owned values undropped. A task that never waits and never asks `task.Cancelled()` runs to its end, and what waits for it waits that long; `Within` returns `None` when its body returns, and the deadlock report still names a task that waits on nothing that can come.

A task that must outlive its scope is not started in it: the work is sent on a channel to a task started outside, as a server sends a log line to its writer.

## Go's `context`, mapped

| In Go | In Snello |
|---|---|
| `ctx context.Context` as the first parameter | nothing: the task carries it |
| `context.WithTimeout(ctx, d)`, `defer cancel()` | `task.Within(d, func() T { ... })` |
| `context.WithDeadline(ctx, t)` | `task.Within(t.Sub(time.Now()), ...)` |
| `context.WithCancel(ctx)` and `cancel()` | a `task.Group` and `g.Cancel()` |
| `errgroup.WithContext` | a `task.Group`: the first panic cancels the others |
| `select { case v := <-ch: ...; case <-ctx.Done(): ... }` | `<-ch`, which gives `None` once cancelled |
| `ctx.Err()`, `context.Canceled`, `context.DeadlineExceeded` | `task.Cancelled()`, `io.Cancelled`, `io.TimedOut` |
| `DialContext`, `QueryContext`, `CommandContext` | `Dial`, and every call as it is |
| `context.AfterFunc(ctx, func() { conn.Close() })` | nothing: the `Read` wakes |
| `ctx.Value(key)` | a parameter |
| `context.WithoutCancel(ctx)` | a task started outside the scope, given the work on a channel |

What a port loses is the one thing the token does well: a signature that says a function can be cancelled. In Snello the rule says it instead, every call that waits, and the port gains what the token loses silently, the helper that was never handed the context and sleeps its full second under a 200 ms deadline.
