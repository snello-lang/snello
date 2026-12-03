# 36. Running programs and catching signals

The design is the `os/exec` and `os/signal` packages of `../design/05-standard-library.md`. The packages are `std/os/exec/` and `std/os/signal/`; the runtime's side is `runtime/c/process.c`, with Windows' child in `process_windows.c`, and the poller's part in `net.c`.

A program runs another with `os/exec`, and is asked to stop, by the terminal's Ctrl-C or a `kill`, through `os/signal`. Both are built on what every other wait of a Snello program is built on: a child's end and a signal come through the runtime's poller and its channels, so a task waits on a child as it waits on a socket, no thread blocks for it, and no signal handler runs any code of the program's.

## Running a program

`exec.Command` names a program and its arguments; `Output` runs it, collects what it printed on both streams, and waits for it to end:

```go
out := exec.Command("git", "rev-parse", "HEAD").Output()?
fmt.Print(string(out.Stdout))
if !out.Status.Success() {
    fmt.Println("git:", out.Status, string(out.Stderr))
}
```

The program is looked up on `PATH` when its name holds no path separator, as a shell looks it up, and taken as written otherwise. `Run` runs it without collecting anything, the child sharing this program's terminal, and gives how it ended. A child that ends with another code than 0 is not a failure: `Status` says what happened, and the program decides. The failure is a program that cannot be started, an `io.Error` of Kind `io.NotExist` when nothing runs by that name: `exec nosuch: executable file not found in $PATH`.

A `Cmd` is a struct of settings with defaults, set before `Start`:

```go
cmd := exec.Command("make", "test")
cmd.Dir = "/src/app".Clone()                  // where the child starts; this program's directory by default
cmd.Env = Some([]string{"CI=1".Clone()})      // the whole environment; None, the default, is this program's
cmd.Stdout = exec.Piped                       // where each stream goes: Inherit, Piped or Null
```

Each standard stream of the child goes where its field says: `Inherit`, the default, shares this program's, so the child writes to the same terminal or file; `Null` connects it to the null device; `Piped` connects it to this program, as a `Pipe` the `Child` holds.

## Talking to a child

`Start` runs the command and returns at once with a `Child`, the handle on the running program. A stream the `Cmd` piped is a `Pipe` in the `Child`'s `Stdin`, `Stdout` or `Stderr`, which the program takes out to use: an `io.Writer` for the child's input, an `io.Reader` for its output, so `bufio` and `io.Copy` work over them as over a file:

```go
cmd := exec.Command("sort")
cmd.Stdin = exec.Piped
cmd.Stdout = exec.Piped
child := cmd.Start()?
input := take(mut child.Stdin)?             // the Pipe, moved out of the Child
input.WriteString("pear\napple\nfig\n")?
_ = input                                    // dropped: the end of the child's input
output := take(mut child.Stdout)?
lines := bufio.NewScanner(mut output)
for lines.Scan() {
    fmt.Println(lines.Text())                // apple, fig, pear
}

status := child.Wait()?
```

A read with nothing to read parks the task until the child writes, and a write the child is slow to take parks it until there is room: the rest of the program runs meanwhile. Dropping the input `Pipe` closes it, which is how the child learns its input has ended. A `Pipe` moved into a task reads or writes there, which is how a child that writes much to both streams is read: one task for each, so that a full pipe on one never holds the other. `Output` does exactly that.

`Wait` parks the task until the child has ended and gives its `Status`; asked again, it gives the same. It closes the child's input first when the `Child` still holds that `Pipe`, so that a child reading its input cannot wait for a program that waits for it. `Wait` reads nothing: a stream the command piped is the program's to read, and a child blocked on a full pipe no one reads is waited for for ever.

A `Status` is how the child ended: `Success()`, `Code()`, the exit code or `None` for a child a signal ended, `Signal()`, the signal's number or `None` for one that exited, and `String()`, `exit status 3` or `signal: killed`. A write to a child that has closed its input, or ended, fails with an `io.Error` of Kind `io.BrokenPipe`, whose `Written()` says how much the child took.

## Stopping a child

`Terminate` asks the child to end, with `SIGTERM`, which a program may catch and answer; `Kill` ends it at once, with `SIGKILL`, which none can. Both are nothing once the child has ended, and `Wait` then collects its end:

```go
child := exec.Command("server").Start()?
...
child.Terminate()?
fmt.Println(child.Wait()?)                   // signal: terminated
```

On Windows, which has no signal to send, `Terminate` is `Kill`: the child ends with the exit code 1.

**A dropped child is killed.** A `Child` owns the program it started. Dropping one that has not been waited for kills the child and collects its end, so no child is ever forgotten and no zombie is ever left; a child meant to run on after its handle goes is let go on purpose:

```go
child := exec.Command("daemon").Start()?
child.Detach()                               // the child runs on; the runtime collects its end when it comes
```

This is also what a deadline on a child means. `task.Within` ends a `Wait` as it ends any wait, with an `io.Error` of Kind `io.TimedOut`, the child still running; what to do with it is then written in the open:

```go
if task.Within(5 * time.Second, func() { child.Wait() }).IsNone() {
    child.Kill()?                            // or Terminate, or Detach
    child.Wait()?
}
```

Dropping the `Child` instead kills it the same. Go's `CommandContext` kills a child when its context ends; here the kill is the drop, and nothing more is written. A `Child` dropped inside the cancelled scope, where no wait can be made, is killed and left to the runtime to collect, as a detached child is.

A child's end belongs to the `Child`. A bound C library that waits for any child of the process, `wait` or `waitpid(-1, ...)`, can take it first: the `Wait` then fails with an `io.Error` of Kind `io.Other`, since how the child ended is lost, and the child is no zombie either way.

## Catching a signal

`os/signal` delivers the signals that ask a program to stop as values on a channel: `Interrupt`, the terminal's Ctrl-C, and `Terminate`, what `kill`, a service manager and a container's stop send:

```go
stop := signal.Notify(signal.Interrupt, signal.Terminate)
for {
    select {
    case s := <-stop:
        fmt.Println("stopping:", s)          // stopping: interrupt
        return
    case r := <-requests:
        serve(r)
    }
}
```

`signal.Ignore(signal.Interrupt)` has the program drop the interrupt from then on: it cancels nothing and reaches no channel, those `Notify` gave it before included, for the time a program must not be interrupted. `signal.Reset` gives a signal back its first meaning, neither ignored nor any channel's, so one that arrives stops the program as before `Notify`. `signal.Stop(ref stop)` ends the delivery to one channel, which the program keeps: the runtime lets its sending end go, so a receive gives the one signal the channel may still hold and `None` after, as from any channel whose senders are gone; dropping the channel ends the delivery too.

The channel holds one signal: one that arrives while the last is still unread is dropped, so a program slow to read sees that a signal came and not how many. Dropping the channel stops the delivery; the next of those signals is one the program did not ask for, and does what the next section says. A program that asked for a signal is not cancelled by it: the signal is its to answer.

## An interrupt is a cancel

A program that asks for no signal is stopped by `Interrupt` or `Terminate` the way `task.Within` stops a function's work: every wait of every task returns as chapter 33's table says, a receive with `None`, a read with an `io.Error` of Kind `io.Cancelled`, a sleep at once; `task.Cancelled()` answers `true`; `main` returns, and its drops run, with those of every task that ended before it; and the program then ends by the signal itself, so that a shell sees what it sees of any program the signal ended, the status `130` after Ctrl-C and `143` after a `kill`:

```go
func main() {
    log := os.Create("run.log")?             // closed by its drop as main returns, interrupted or not
    for job := range jobs {                  // None once interrupted: the loop ends
        work(ref log, job)
    }

    if task.Cancelled() {
        fmt.Println("interrupted")
    }
}
```

Go exits at once on either signal with nothing deferred run, and a C program dies where it stands; here a program that was written to stop on its deadline stops on Ctrl-C the same way, with nothing added.

A cancel reaches a wait and nothing else, as chapter 33 says: a task computing, a read of a file or the terminal, a lock, and `Join` or a group's `Wait` on a task that computes are not ended by it, and a `main` in one of them does not return. The second interrupt ends the program at once, which is what a user who presses Ctrl-C twice means; a program that must stop a computing task on an interrupt asks `task.Cancelled()` between rounds, as it does under a deadline.

On Windows, `Interrupt` is Ctrl-C or Ctrl-Break, and `Terminate` the console's close, the logoff or the shutdown, after which the system ends the program within the seconds it allows; a program cancelled by an interrupt ends with the exit code Windows gives a program Ctrl-C ended.

## Broken pipes

A write to a pipe or a connection whose reader is gone fails with an `io.Error` of Kind `io.BrokenPipe`; the program is not ended by it, as `SIGPIPE` ends a C program. The one exception is Unix's own rule: a write to standard output or standard error whose reader is gone ends the program by `SIGPIPE`, so that `prog | head` ends `prog` as every program in a pipeline is ended.

## What a child inherits

A child starts with its three standard streams and nothing else of this program's: every file, socket and pipe the runtime opens is closed at the exec. It starts with the default signal dispositions and an empty signal mask, whatever this program blocks or ignores for its own catching, so a child never finds Ctrl-C ignored because its parent catches it, the mistake a parent that ignores `SIGINT` makes in every language whose runtime forgets it.

## Errors

| The message | What it means, and what to do |
|---|---|
| `exec NAME: executable file not found in $PATH` | Nothing runs by that name; `%PATH%` on Windows |
| `exec NAME: cannot run executable found relative to current directory` | `PATH` holds `.` or an empty entry, and the program was found through it; run it as `./NAME` |
| `exec NAME: permission denied`, `exec NAME: no such file or directory` | The system refused to start it: not executable, or a path that names nothing |
| `exec NAME.bat: a batch file runs through cmd.exe: run it as cmd /c` | Windows runs a `.bat` or `.cmd` file through `cmd.exe`, which reads the arguments its own way; name `cmd` and quote them for it |
| `wait: no child processes` | Something else in this program, a bound library, collected the child's end; how it ended is lost |
| `wait: operation cancelled`, `read stdout: operation cancelled` | The task's scope was cancelled while it waited; the child runs on |
| `wait: i/o timeout` | The task's deadline passed while it waited; the child runs on |
| `write stdin: broken pipe` | The child closed its input, or ended; `Written()` has what it took |
