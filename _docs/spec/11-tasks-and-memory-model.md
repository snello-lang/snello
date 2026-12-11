# Tasks and the memory model

A program runs as tasks, each a sequence of calls that runs concurrently with the others. A value goes from one task to another only by being moved, by a `spawn` or on a channel, or is reached by several tasks only through a type that synchronizes, an atomic or a lock. This section says what may cross between tasks, how channels and `select` behave, how a task's waits are cancelled, and which operations order the steps of one task before the steps of another; from those rules a program that binds no C has no data race ([why](../design/03-ownership-across-tasks.md#the-rule)).

## Tasks

A program starts with one task, the *main task*, which runs `main`. A `spawn` starts another task, which runs the call the `spawn` names ([spawn statements](07-statements.md#spawn-statements)); the spawning task goes on at once. A task ends when its call returns, or when it panics.

Tasks run concurrently, and on several threads of the system at once: the order in which the steps of two tasks run, and how long one runs before another, is the implementation's, and is constrained only by the [happens-before](#happens-before) order. No operation of one task ends another: tasks stop all at once only when the program ends.

The program ends when `main` returns, whatever the other tasks are doing, and they stop with it, without their drops ([program execution](13-program-execution.md)). A panic in a task a `spawn` statement started ends the program as a panic in the main task does; a panic in a task started for a handle ends that task alone ([errors and panics](10-errors-and-panics.md)). A program in which no task can run again, each waiting for an operation no task will make, with no wake to come from outside the tasks, a timer, a socket or another event of the system the runtime waits on, stops with `fatal error: all tasks are asleep - deadlock!`, a line naming what the main task waits for, and the status 2 ([why](../design/06-tasks-and-channels.md#decisions)).

<!-- spec: program -->
```go
package main

import "fmt"

func square(n int) int { return n * n }

func produce(count int, out chan<- int) {
	for i := 1; i <= count; i++ {
		out <- i
	}
}

func main() {
	numbers := make(chan int)
	spawn produce(3, numbers.Clone())
	var received <-chan int = numbers
	total := 0
	for n := range received {
		total += n
	}

	handle := spawn square(total)
	match handle.Join() {
		Ok(v) => fmt.Println("square", v),
		Err(p) => fmt.Println("failed:", p.Message()),
	}
}
```

## What a spawned task takes

A spawned task owns what it starts with: the function value it calls, the receiver of a method, and the arguments, each evaluated in the spawning task and moved into the new one. Each must be `Send` ([Send](#send)), else the spawn is refused, `cannot spawn with r: rc.Rc<int> stays in its task`, naming the value and the part of its type that is not `Send`.

No borrow crosses into a task, since a borrow points into a frame of the task that made it:

- a function whose receiver or a parameter is a borrow, or a type that holds one, is not spawned, `a spawned task cannot hold a borrow`;
- a function value that captures by borrow is not spawned, `closure show captures label by borrow and cannot be spawned`;
- a parameter of a function type that a function spawns makes the function keep it, so a closure that borrows is not passed to it, `cannot be passed to run, which keeps f` ([closures](08-ownership.md#closures)).

A closure written in the `spawn` runs once, in the new task. It copies a variable it mentions whose type is `Copy`, holds no borrow, and is only read in its body; every other variable it mentions moves into the task, a `Copy` one it assigns to included, and is dead in the spawning task after the `spawn`, `use of moved value`. Each variable that moves must be `Send`, `cannot spawn with shared: rc.Rc<int> stays in its task`, and one that is a borrow, or holds one, is refused, `cannot spawn with guard: mut int is a borrow`.

`spawn` written as an expression starts the task in the same way and gives a handle on it, a `task.Handle<T>` for a call that returns `T`, `task.Handle<()>` for one that returns nothing. The handle carries the call's result to the task that joins it, so `T` must be `Send`, `cannot spawn for a handle: rc.Rc<int> stays in its task`. A handle is `Send`, is not `Copy`, and has no zero value. `h.Join()` takes the handle, waits until the task has ended, and gives `Ok` with the call's result or `Err` with the `task.Panic` that ended it; a handle is joined once, and a handle dropped without a `Join` leaves its task running, whose result is dropped when it ends ([why](../design/00-syntax-conventions.md#a-handle-on-a-task)).

<!-- spec: program -->
```go
package main

import (
	"rc"
	"sync"
)

func main() {
	count := 0
	limit := 10
	spawn func() { count += limit }()
	print(limit)
	print(count) // ERROR "use of moved value count"
	name := "worker".Clone()
	spawn func() { print(name) }()
	print(name) // ERROR "use of moved value name"
	shared := rc.New(1)
	spawn func() { print(shared.Get()) }() // ERROR "cannot spawn with shared: rc.Rc<int> stays in its task"
	total := sync.NewMutex(0)
	guard := total.Lock()
	spawn func() { *guard.Get() += 1 }() // ERROR "cannot spawn with guard: mut int is a borrow"
	label := "label".Clone()
	show := func() { print(label) }
	spawn show() // ERROR "closure show captures label by borrow and cannot be spawned"
	report := func(n int) { print(n) }
	spawn report(1)
}
```

<!-- spec: declarations -->
```go
struct Point { x int }

func (p ref Point) Show() {}

func run(f func()) {
	spawn f()
}

func start() {
	p := Point{x: 1}
	spawn p.Show() // ERROR "a spawned task cannot hold a borrow"
}
```

<!-- spec: declarations -->
```go
func run(f func()) {
	spawn f()
}

func start() {
	run(func() { print(1) })
	label := "label".Clone()
	run(func() { print(label) }) // ERROR "closure captures label by borrow and cannot be passed to run, which keeps f"
}
```

## Send

A type is `Send` when a value of it may cross from one task to another: moved into a spawned task, carried by a channel, or reached by every task as a package variable. `Send` is decided from the type's structure, and a program never states it:

| Type | Send |
|---|---|
| A number type, `bool`, `string`, `()` | yes |
| A channel type, a function type | yes |
| A struct or an enum | when the type of every field, of every variant, is |
| A tuple, an option, a result | when every part is |
| An array, a slice, a pointer `*T` | when its element is |
| A map | when its key and its value are |
| A declared type | when its underlying type is |
| A borrow, `ref T` or `mut T` | never |
| A trait used as a type | when the trait refines `Send`, since the type behind it is not known |
| A type parameter | when it is bounded by `Send` |
| An instance of a generic type | as its fields are, with the type arguments put in |

The standard library's `local`, a field it alone may write ([the standard library's privileges](12-packages-and-modules.md#the-standard-librarys-privileges)), is not `Send`, and neither is any type that holds it: `rc.Rc<T>` and `rc.Weak<T>` hold one, since their count is not atomic, and stay in the task that made them. `sync.Arc<T>`, `sync.Mutex<T>`, `sync.RwLock<T>` and `sync.Atomic<T>` are `Send` when `T` is; `sync.Lazy<T>`, `sync.Sharded<T>`, `sync.Counter`, `sync.WaitGroup`, `sync.Cond`, `sync.Barrier`, `sync.Semaphore`, `sync.Once` and `task.Handle<T>` are `Send`; a `sync.Guard<T>` and a `sync.ReadGuard<T>` hold a borrow and are not. A function value that captures by borrow is a borrow ([closures](08-ownership.md#closures)) and goes nowhere a borrow cannot.

`Send` is a predeclared trait that a type cannot list, `Send is not listed: a type is Send when every field is`. A program names it in two places: a trait may refine it, `trait Job: Send`, so that a value of the trait type is `Send`; and a type parameter may be bounded by it, `T: Send`, so that a generic body may spawn or send a `T` ([traits and generics](09-traits-and-generics.md)). Where `Send` is wanted and missing, the message names the part that is not, `rc.Rc<int> stays in its task`, `Shape does not refine Send`, `T is not bounded by Send`, `mut int is a borrow` ([why](../design/03-ownership-across-tasks.md#send-inferred)).

There is no second property for sharing: a `ref` never changes what it borrows, and the only way to a `mut` of a value several tasks reach is a lock, so a type that is safe to send is safe to share.

<!-- spec: program -->
```go
package main

import (
	"rc"
	"sync"
)

trait Shape {
	func (s ref Self) Area() int
}

trait Job: Send {
	func (j ref Self) Run()
}

struct Square impl Shape, Job {
	side int
}

func (s ref Square) Area() int { return s.side * s.side }

func (s ref Square) Run() {}

struct Tally impl Send { count int } // ERROR "Send is not listed: a type is Send when every field is"

func measure(s Shape) {}

func perform(j Job) {}

func consume<T>(v T) {}

func forward<T>(v T) {
	spawn consume(v) // ERROR "cannot spawn with v: T is not bounded by Send"
}

func forwardSend<T: Send>(v T) {
	spawn consume(v)
}

func share() rc.Rc<int> { return rc.New(1) }

func main() {
	var j Job = Square{side: 2}
	spawn perform(j)
	var s Shape = Square{side: 1}
	spawn measure(s) // ERROR "cannot spawn with s: Shape does not refine Send"
	r := rc.New(1)
	spawn consume(r) // ERROR "cannot spawn with r: rc.Rc<int> stays in its task"
	h := spawn share() // ERROR "cannot spawn for a handle: rc.Rc<int> stays in its task"
	jobs := make(chan Job, 1)
	shapes := make(chan Shape, 1) // ERROR "a channel cannot carry Shape: Shape does not refine Send"
	m := sync.NewMutex(rc.New(2)) // ERROR "rc.Rc<int> does not implement Send"
	forwardSend(3)
}
```

## Channels

A channel is an object the runtime keeps, through which tasks hand values of its element type to each other in order; a program holds it through handles ([channel types](04-types.md#channel-types)). `make(chan T)` makes a channel with no buffer, an *unbuffered* channel, and `make(chan T, n)` one that buffers up to `n` values, `make(chan T, 0)` being unbuffered; a negative `n` panics, `makechan: size out of range`. `make` gives the first handle, a `chan T`.

A handle is owned, as any value that is not `Copy` is: it is moved by assignment, by a call, by a capture and by a send, and dropped when its owner ends. `ch.Clone()` gives another handle on the same channel, of the same direction, for another task; the operations on a channel, a send, a receive, `len`, `cap`, `range` and a `select` case, borrow the handle. A `chan T` counts as a sending handle and as a receiving one; a `chan<- T` as a sending handle alone and a `<-chan T` as a receiving one. A `chan T` moved where a `chan<- T` or a `<-chan T` is wanted gives up the other half there, as a drop of that half would. A channel is freed with its last handle, the values its buffer still holds dropped with it ([why](../design/00-syntax-conventions.md#a-channel-ends-by-ownership)).

**A channel ends when its last sending handle is dropped.** There is no other way to end one: `close` is refused, `close is gone: a channel ends when its last sending handle is dropped`. A channel that has ended keeps the values its buffer holds, and gives them before it gives `None`.

- **A send**, `ch <- v`, moves `v` into the channel. On a buffered channel it completes once the buffer has room for `v`, and puts `v` there; on an unbuffered channel it completes once a receiver takes `v`. Until then it waits. When no receiving handle of the channel is left, when the send starts or while it waits, the send drops `v`, in the sending task, and completes. `ch.Open()`, on a handle that sends, says whether a receiving handle is left; a receive-only handle has no `Open`, `Open is not a field or method of <-chan int`.
- **A receive**, `<-ch`, gives `Some(v)` with the oldest value the channel holds, or from a waiting sender, and waits while there is none; once the channel has ended and holds no value, it gives `None`, at once and every time after ([receive operator](06-expressions.md#receive-operator)).
- **A range** over a channel, `for v := range ch`, receives until a receive gives `None` ([range clauses](07-statements.md#range-clauses)).
- **`len(ch)`** is the count of values the buffer holds and `cap(ch)` the count it may hold, `0` and `0` for an unbuffered channel; another task may change the first at any moment, so it is a reading, not a promise.

A channel gives its values in the order it took them: of two sends ordered by [happens-before](#happens-before), the value of the first is received first.

<!-- spec: program -->
```go
package main

import "fmt"

struct Job impl Drop {
	id int
}

func (j mut Job) Drop() { fmt.Println("dropped", j.id) }

func main() {
	jobs := make(chan Job, 2)
	sender := jobs.Clone()
	var receiver <-chan Job = jobs
	sender <- Job{id: 1}
	_ = sender
	first := <-receiver
	fmt.Println(first.IsSome())
	ended := <-receiver
	fmt.Println(ended.IsNone())
	_ = receiver.Open() // ERROR "Open is not a field or method of <-chan Job"

	results := make(chan Job, 1)
	var out chan<- Job = results
	fmt.Println(out.Open())
	out <- Job{id: 2}
	close(out) // ERROR "close is gone: a channel ends when its last sending handle is dropped"

	numbers := make(chan int, 3)
	for i := 0; i < 3; i++ {
		numbers <- i
	}

	var drain <-chan int = numbers
	fmt.Println(len(drain), cap(drain))
	for n := range drain {
		fmt.Println(n)
	}
}
```

In this program `_ = sender` drops the last sending handle of `jobs`, so the second receive gives `None` once the first has taken the one value; `results` has no receiving handle once `out` took it as a `chan<- Job`, so the send drops `Job{id: 2}` at once; and `drain` takes the last handle of `numbers`, which ends the channel, and the range receives the three values its buffer holds and stops.

## Select

A `select` statement ([select statements](07-statements.md#select-statements)) evaluates the channel of every case, and the value of every send case, once, in the order of the cases, and then looks at which can proceed:

- a send case can proceed when its channel's buffer has room, when a receiver waits on its unbuffered channel, or when no receiving handle of the channel is left, in which case it proceeds by dropping its value;
- a receive case can proceed when its channel holds a value, when a sender waits on its unbuffered channel, or when its channel has ended and holds no value, in which case it gives `None`.

If one or more cases can proceed, the `select` takes one of them, chosen at random with every case that can proceed equally likely; the cases have no priority among them. If none can and there is a `default`, the `default` runs. Otherwise the `select` waits on every case's channel at once, and takes the first case that another task's operation, or a channel's end, lets proceed. Only the case taken sends or receives. A `select` is fair only in that sense: a case that can proceed each time the `select` runs is taken with its share of the chances, and nothing more is promised ([why](../design/06-tasks-and-channels.md#channels)).

## Cancellation and deadlines

Every task is in a *scope*, or in none. A scope is a region of work that is cancelled together and may have a deadline; the standard library makes one, with `task.Within`, which runs a function under a deadline, and `task.NewGroup`, whose `Cancel` and whose first member to panic cancel it ([the `task` package](../../std/task/task.snello)). A scope made inside another is under it: a cancel reaches every scope under the one cancelled, and a scope's deadline is never later than the one of the scope around it. A deadline that passes cancels its scope.

**A spawned task is in the scope of the task that spawns it**, a `spawn` statement and a `spawn` expression alike; the main task is in none, and so is a task spawned in none. An interrupt or a terminate signal that the program has neither asked to receive nor to ignore cancels every task of the program, the main task included, and a second one ends the program ([the `os/signal` package](../../std/os/signal/signal.snello)).

A cancel never stops a task. It lands where the task waits, and each operation of the language that waits says so in the form it has for a channel's end:

- a receive that waits, or would wait, gives `None`, and a `range` over a channel stops;
- a send that waits, or would wait, drops its value and completes;
- a `select` without `default` that waits, or would wait, takes one of its cases at random as if every channel had ended: a receive case gives `None`, a send case drops its value. A `select` with `default` does not wait, and is not changed.

An operation that need not wait completes as it would in a task not cancelled: a send into a buffer with room, a receive of a value the channel holds. The waits of `h.Join()` and of a group's `Wait` are not cancelled, since the tasks they wait for are cancelled with the waiting one and end; the waits of `sync` are cancelled as each one's documentation says. `task.Cancelled()` tells a task whether its work has been cancelled, which tells a receive's `None` from a channel's end. A task that never waits and never asks runs to its end ([why](../design/06-tasks-and-channels.md#cancellation-and-deadlines)).

<!-- spec: program -->
```go
package main

import (
	"fmt"
	"task"
	"time"
)

func waiter(in <-chan int, out chan<- bool) {
	v := <-in
	out <- v.IsNone() && task.Cancelled()
}

func main() {
	ch := make(chan int)
	results := make(chan bool, 1)
	got := task.Within(20 * time.Millisecond, func() int {
		spawn waiter(ch.Clone(), results.Clone())
		select {
		case v := <-ch:
			return v ?? -1
		}
	})
	fmt.Println(got, <-results)
}
```

Here no task sends on `ch`: when the deadline passes, the `select` of the main task takes its case with `None`, the receive of the task spawned in the scope gives `None` too, and `Within` gives `None`; the program prints `None Some(true)`.

## Happens before

Within one task, the steps of the program are ordered by its order of evaluation ([order of evaluation](06-expressions.md#order-of-evaluation)): a step that comes first is *sequenced before* one that comes after. Between tasks, the operations listed below *synchronize*: when an operation `A` synchronizes with an operation `B` of another task, the steps of `A`'s task before `A` are ordered before the steps of `B`'s task after `B`.

*Happens before* is the least transitive relation that holds `A` before `B` when `A` is sequenced before `B` or synchronizes with `B`. Two steps neither of which happens before the other are *concurrent*. A read of a value gives what the last write to it that happens before the read wrote; in a program without a data race, every two accesses to one value of which one writes are ordered by happens-before, so there is one such last write. The operations of a `sync.Counter` and of a `sync.Atomic` are the only ones that may be concurrent on one value, and they have an order of their own, below.

The operations that synchronize, each with what it synchronizes with:

- **Spawn.** A `spawn`, once its function value and arguments are evaluated, happens before the spawned call begins.
- **The end of a task.** The end of a task started for a handle, by a return or a panic, happens before the return of the `Join` of its handle, and before the return of the `Wait` of a `task.Group` it is a member of.
- **Send and receive.** A send happens before the completion of the receive that receives its value.
- **An unbuffered channel.** A receive from an unbuffered channel happens before the completion of the send whose value it receives.
- **A buffered channel.** For a channel of capacity `C`, number its values in the order it takes them: the receive of the `k`th value happens before the completion of the send of the `k + C`th.
- **A channel's end.** The drop of every sending handle of a channel, buffered or unbuffered, happens before each receive that gives `None` because the channel has ended, whether the receive waited for the end or found it.
- **A Mutex.** For one `sync.Mutex`, the drop of the `n`th `Guard`, which gives the lock back, happens before the return of the `n + 1`th `Lock`, or `TryLock` that takes the lock.
- **An RwLock.** For one `sync.RwLock`, the drop of the `n`th `Guard` of a `Write` happens before the return of the `n + 1`th `Write`; for each `Read` there is an `n` such that the drop of the `n`th `Guard` of a `Write` happens before the `Read` returns, and the drop of its `ReadGuard` happens before the return of the `n + 1`th `Write`.
- **A WaitGroup.** The count of a `sync.WaitGroup` changes under its lock: every `Add` and `Done` that changed it before it reached zero happens before the return of a `Wait` that returns at that zero.
- **A Cond.** A `Signal` or a `Broadcast` of a `sync.Cond` happens before the return of each `Wait` it wakes, which takes the `Mutex` again, so the drop of the `Guard` before the wake happens before that return as the `Mutex` says.
- **A Once.** The run of the function of the first `Do` of a `sync.Once` happens before the return of every `Do` on it.
- **Made once.** The run of the function of a `sync.Lazy` by its first `Get` happens before the return of every `Get`; the making of a package variable on its first use happens before every use of it, in any task ([package variables](05-declarations.md#package-variables)).
- **An Atomic.** The operations on one `sync.Atomic<T>`, `Load`, `Store`, `Swap` and `CompareAndSwap`, are sequentially consistent when `T` is `Word`, `f32` or `f64`, as a `Counter`'s are: one order of all of them in the program, consistent with happens-before, in which each gives the value the last write before it left. For any other `T` they take place one after another, each under the lock of the slot the `Atomic`'s address selects, and each happens before the next.
- **A Counter.** The operations of every `sync.Counter`, `Add`, `Load`, `Store`, `Swap` and `CompareAndSwap`, are sequentially consistent: there is one order of all of them in the program, consistent with happens-before, in which each gives the value the last write before it left; a write happens before every operation that reads the value it wrote.
- **An Arc.** The drop of every handle of a `sync.Arc` happens before the drop of its value by the last handle.

The other types of `sync`, `Barrier` and `Semaphore`, keep their state under a `Mutex`, and order what they do as its `Lock` and `Guard` do ([why](../design/06-tasks-and-channels.md#locks)).

<!-- spec: program -->
```go
package main

import (
	"fmt"
	"sync"
)

var served = sync.NewCounter(0)

func work(id int, totals sync.Arc<sync.Mutex<[]int>>, group sync.WaitGroup) {
	g := totals.Get().Lock()
	g.Get().Push(id)
	served.Add(1)
	group.Done()
}

func main() {
	totals := sync.NewArc(sync.NewMutex([]int{}))
	group := sync.NewWaitGroup()
	for id := 0; id < 4; id++ {
		group.Add(1)
		spawn work(id, totals.Clone(), group.Clone())
	}

	group.Wait()
	g := totals.Get().Lock()
	fmt.Println(len(g.Get()), served.Load())
	plain := sync.NewArc([]int{})
	plain.Get().Push(1) // ERROR "cannot borrow plain.Get() as mut: plain.Get() is a ref borrow"
}
```

Each `Done` happens before `Wait` returns, so the main task's `Lock` finds the four values and the `Load` the count of four. An `Arc` lends its value as `ref` alone, so a change of a shared value without a lock is refused.

## Data races

A *data race* is two accesses to one place in memory, from two tasks, at least one of which writes, that are concurrent: neither happens before the other. The accesses the operations of `sync.Counter` and `sync.Atomic` make to their own words are not data races.

A program that binds no C has no data race, by the rules of this specification: a value a task owns is reached by no other task, since what crosses to a task is moved and is `Send`; a borrow stays in the task that took it; a value several tasks reach, through a `sync.Arc` or as a package variable, is lent to them as `ref` alone, and is changed only through an atomic or a lock it holds, whose `Guard` is the one way to a `mut` of it and stays in its task ([why](../design/03-ownership-across-tasks.md#what-it-gains)). The compiler checks each of these rules; nothing is checked when the program runs.

The end of the program keeps it too. When `main` returns, the package variables that own something are dropped only if no other task of the program is running then, and every write of the tasks that ended happens before their drops; with a task still running none is dropped, and the program's end frees their memory without their `Drop` ([program execution](13-program-execution.md)).

A program that binds C has no data race in its Snello code while its C side keeps every obligation of [the boundary with C](14-boundary-with-c.md#what-the-c-side-must-keep); the compiler does not see into C, and what C does is past the promise.
