# 10. Concurrency: `spawn`, channels, `select`

Tasks run on one worker thread per core, and a task that waits on a channel, a lock or a socket parks instead of holding a thread. `compiler/internal/backendtest/testdata/tasks.snello`, `select.snello` and `sync.snello` and the pipeline, worker-pool, actor and iterators examples run what this chapter describes, and the race programs under `compiler/types/testdata/errors/` are rejected. The samples are cut from `examples/pipeline/pipeline.snello`, `examples/actor/actor.snello`, `examples/iterators/iterators.snello` and `compiler/internal/backendtest/testdata/sync.snello`.

A task is a function running on its own, started with `spawn`. Tasks talk through channels. That much is familiar. What Snello adds is one rule about the values that pass between tasks, and the compiler enforces it, so that two tasks can never reach one value at the same time: the bug that a race detector hunts at run time cannot be written.

## The rule

A value crossing from one task to another is **moved, immutable, or atomically shared**. Nothing else crosses. There are three crossings:

- `spawn f(x)`, or `spawn func() { ... }()`, for the arguments and the variables the closure mentions;
- `ch <- v`, for the value sent;
- `<-ch`, for the value received.

Each is a move, as chapter 5 describes a move. After `ch <- job`, `job` is gone from the sender; the receiver that does `j := <-ch` owns `j` and drops it when it goes out of scope, there and then. A closure given to `spawn` owns every variable it mentions, so the function that spawned it cannot use them afterwards. And a borrow, `ref T` or `mut T`, never crosses: it points into a frame of the task that made it, and the new task has frames of its own.

A channel handle is owned too. The channel is one shared object that synchronizes itself; a handle on it is a small value, moved like any other, and `ch.Clone()` gives another handle on the same channel. Each task that sends or receives takes a handle of its own, which is what makes a pipeline a matter of handing a clone of `out` to each worker.

```go
func produce(n int) <-chan Job {
    out := make(chan Job)
    w := out.Clone()                            // rule 3: a handle for the task
    spawn func() {                              // rule 4: `w` is moved into the task, and dropped when the task ends: the channel ends with it
        for i := 0; i < n; i++ {
            job := Job{id: i, text: "..."}
            w <- job                         // rule 1: job is moved into the channel
        }
    }()
    return out                                  // moved where a <-chan Job is wanted: a receiving handle from here on
}
```

## `Send`: what may cross

A value may cross a task boundary when its type is `Send`. Nobody writes `Send` on a type; the compiler reads it off the type's structure, the way it reads `Copy`:

| Type | `Send` | Because |
|---|---|---|
| Numbers, `bool`, `string`, a channel handle | yes | nothing inside is shared |
| A struct, enum, tuple, option or result | when every field is | what it holds is what crosses |
| A slice, array, map or owned pointer `*T` | when `T` is | an owned container moves with its contents |
| `ref T`, `mut T` | never | tied to a frame of the task that made it |
| A trait used as a type, `Shape` | only if the trait refines `Send`: `trait Job: Send` | the type behind it is not known at the crossing |
| A type parameter `T` | only when bounded by it: `T: Send` | the body is checked once for every `T` |
| `rc.Rc<T>`, `rc.Weak<T>` | never | their count of handles is not atomic |

The last row is the one place structure is not the whole story, and it is settled inside the library rather than by a rule of the compiler: the cell that `rc`'s handles share holds a field of the predeclared type `local`, which holds nothing and is not `Send`, so any type holding it stays in its task. A program cannot write `local`, and cannot list `Send` on a type either; both are read from the fields.

```go
spawn run(Account{balance: initial}, ch.Clone())      // Account is Send: an int and a slice of ints
```

When a value cannot cross, the message names the part that stops it, not the type around it: an `rc.Rc<Node>` inside a struct is reported as `rc.Rc<Node> stays in its task`, a borrow as `ref Node is a borrow`, a trait value as `Shape does not refine Send`. The fix is to say what was meant: clone the value, send a piece of it to each task, or share it through `sync.Arc`, which chapter 10 covers once the library is written.

There is no second property beside `Send`. Nothing in Snello changes a value through a shared `ref` except under a lock, so a value that is safe to send is safe to share, and one word covers both.

## What the compiler checks

A `spawn` runs a call of a function, a method or a function value: a named function, a closure written there, or one held in a variable, a field or a parameter, which must borrow nothing. A built-in, a conversion or a variant is no function, `cannot spawn print, a built-in: spawn runs a function, a method or a function value; spawn a closure that calls it`, so the call goes in a closure: `spawn func() { print(n) }()`.

A closure written in a `spawn` statement takes every variable it mentions with it. The move happens at the `spawn`, whatever the closure does with the variable inside, so the function cannot use the variable afterwards; a `Copy` value is copied in, as it is for any closure. A channel the closure sends on is a handle like any other, so the task is given a clone of its own, `d` above, and `main` keeps `done`.

```go
names := []string{"a", "b"}
done := make(chan ())
d := done.Clone()
spawn func() { fmt.Println(names); d <- () }()
// fmt.Println(names)             // error: names was moved into the task
<-done
```

Each variable the closure takes, each argument of a spawned call, and a receiver taken by value must be `Send`. The message names the part that is not, as the table above reads it: `cannot spawn with r.Clone(): rc.Rc<int> stays in its task`. A borrow cannot be passed to a spawned function at all: `a task cannot be given a borrow`.

A channel carries only `Send` values, and the compiler says so where the channel type is written rather than at each send: `make(chan rc.Rc<int>)` is refused with `a channel cannot carry rc.Rc<int>: rc.Rc<int> stays in its task`, and `make(chan ref string)` with `a channel cannot carry a borrow`. A send then needs no check beyond the move it is, and a receive yields a `T?` the task owns.

A channel ends when its last sending handle is dropped, which is chapter 29's subject: a receive then yields `None` once the values already sent are taken, and a range over the channel ends. There is no `close`, and nothing for it to do: `w` above goes with the task, and the channel ends when the task does. A `chan T` handle sends and receives, so a producer that keeps one keeps its channel open; `produce` hands the receiving end away, since `out` is moved where a `<-chan Job` is wanted, and the task's `w` is the one sender left. `for v := range ch` receives until the end, and each `v` is owned by the loop body; `for range ch` with no variable drops each value as it arrives. The other way round, a send on a channel whose last receiving handle is gone drops its value and goes on, where a Go goroutine would block forever; a producer that wants to stop asks `w.Open()`, which says whether a receiver remains. The five ways a Go program goes wrong with a channel, a send on a closed one, a close of a closed one, a close by a receiver or by one of several senders, a receive no one will send to and a send no one will receive, have no way to be written, but for a receive on a channel whose sending handle is kept and never used, and a send on one whose receiving handle is kept and never used, `ch := make(chan int); ch <- 1`, which wait and which the deadlock report names (chapter 29).

```go
for r := range merge(workers) {          // `workers` is moved into merge; the range borrows the channel merge returns
    total += r.words
}
```

## `select`: whichever is ready

`select` waits for the first of several channel operations that can proceed and runs that case; with a `default` it does not wait. A receive case binds the `T?` the receive yields, a send case sends, and a bare `<-ch` discards what it receives. When several cases are ready at once, one is chosen at random, so a busy channel cannot starve the others.

```go
select {
case got := <-tasks:                        // got is Task?; the task is moved out of the channel
    t := got ?? return                      // None: the channel has ended, no more work
    out <- Done{id: t.id, size: len(t.payload)}
case <-cancel.Done():
    return
}
```

A send case goes only when the send would not wait: when the channel has room, or, for an unbuffered channel, when a receiver is already waiting on it. The values of send cases are evaluated on entry, and the value of a case that was not chosen is dropped.

A task's waits can also be ended from outside, by a deadline on the function's work or a cancel of the group it runs in, with no case written for it in any `select`: chapter 33.

## How it runs

A task is not a thread. The runtime keeps one worker thread per core and runs the tasks on them: `spawn` gives the task a small stack of its own and puts it on a worker's queue, and a task runs until it waits, on a channel, a lock, a timer or a socket, when the worker switches to the next task and whoever the first was waiting for puts it back. Starting a task costs about a third of a microsecond and switching between two about a tenth, so a program may have a hundred thousand of them waiting at once. A task that computes without waiting while others are queued is taken off its worker after ten milliseconds and put back in the queue behind them, as Go's runtime has done since Go 1.14, so no task keeps a core from the rest. It is taken off only in the program's own code: a task in a call that waits on the system, a read of a file, a write of its output or a C function its package binds, holds its thread until the call returns. Every such call tells the scheduler before it is made, so the tasks queued behind it go to another worker once it has lasted fifty microseconds, and other threads run them meanwhile; the program writes nothing for it. A read of a pipe, of a terminal or of standard input with nothing to read holds no thread at all: the task waits as a socket's reader does, and its worker runs the others. A value sent on a channel is copied into the channel and the sender's variable is empty from then on; a value received is copied out into memory the receiving task owns, so each value is owned by exactly one task at any moment, which is what the rules above promise. An unbuffered channel hands a value over directly, and the sender continues only once a receiver has taken it; a buffered one holds up to its capacity. Three things to know:

- **The program ends when `main` returns**, whatever the other tasks are doing. A program that needs its tasks to finish waits for them, on a channel as `compiler/internal/backendtest/testdata/tasks.snello` does.
- **A channel is freed by its last handle.** A handle is an owned value: assigning it, passing it or capturing it in a `spawn` moves it, and `ch.Clone()` makes another handle on the same channel, so each task that sends or receives gets its own, `spawn produce(jobs.Clone())`. Sending, receiving, `len`, `for range` and `select` only borrow the handle, so a loop sends on one handle as often as it likes, and a function in the same task that only uses a channel takes it by `ref`. A handle's type says which ends it holds: a `chan T` moved where a `<-chan T` or a `chan<- T` is wanted, into a parameter, a field, a result, a send or a variable declared with that type, keeps that end and gives the other up, and the channel ends when the last sending handle is gone. When the last handle of either kind is dropped the channel is freed, with any values still in it. Two handles are equal, `==`, when they are on one channel, as in Go, so a channel can be a map key.
- **A panic in a task started with a `spawn` statement ends the program**, with the message, the drops of that task's own values, and exit status 2, as a panic in `main` does. A task started with `spawn` as an expression, `h := spawn work(job)`, keeps its panic to itself: `h.Join()` returns it, and the program goes on. Chapter 28 is about those tasks.
- **A program that can never go on stops.** When every task waits, the main task among them, and nothing is left that could wake one, no timer and no socket, the program ends with `fatal error: all tasks are asleep - deadlock!` and status 2, as Go's does: a receive no task will ever send to, a `WaitGroup` that never reaches zero, two tasks each waiting for the other. A task asleep in `time.Sleep`, or waiting on a socket, or a pending `time.After`, is something that can still wake one, so such a program waits.

`snello build -debug` checks a concurrent program as it checks any other, and reports the memory still held at the end; when a task is still running at that point the report is skipped, with a note, since what a running task owns is not a leak.

How small a task's stack is, the compiler proves. Once the program is linked, it reads every function of the binary and gives each spawn's task the stack its deepest path of calls can use, a few kilobytes for most, packed beside others, so that a spawn makes no system call and touches only the memory the task uses. A task whose depth no reading of the code can bound keeps a large stack behind a guard page instead: one that recurses, or one that calls a function value it was given, as `sync.Once.Do` calls the closure passed to it. Code the compiler did not build never runs on a small stack: a call into the system's C library, or into C a package binds, runs on the stack of the worker's own thread and comes back, so it neither sizes a task's stack nor costs a task its small one, on every system the same. Nothing in what the program does changes, only what its spawns cost, and a recursion too deep for the large stack still stops the program with the system's fault. What builds a failure, the argument of an `Err` or of a `panic`, does not size the stack: it runs where the stack has the room it needs, and on a larger stack of the task's own otherwise, so a task that reads a connection and answers it costs its 2 KB, however many ways its read and its write can fail. A debug build checks each small stack against its bound when the task ends, and stops the program if the task went deeper.

## Sharing state: `sync`

Some state genuinely must be reached from several tasks: a counter, a cache, a cancellation flag. The `sync` package has the types for it, and the compiler checks their use with the rules of chapter 6 and nothing added. The sample is cut from `compiler/internal/backendtest/testdata/sync.snello`.

- **`sync.Arc<T>`** is a handle on a value shared between tasks, as `rc.Rc` is within one: `sync.NewArc(v)` makes the first handle, `Clone` another, `Get` lends the value for reading, and the value is dropped with the last handle. An `Arc<T>` is `Send` when `T` is, so each task gets a clone of its own. An `Arc` never lends its value for changing.
- **`sync.Mutex<T>`** owns a value and lends it for changing to one task at a time. `Lock` waits for the lock and returns a guard; `Get` on the guard lends the `mut T`, and the guard gives the lock back when it is dropped, at the end of its scope. A free lock goes to whichever task asks first, which keeps a busy lock busy, but a task woken to take it that loses the race is handed the lock at the next unlock, so no task waits for ever behind tasks that keep coming.
- **`sync.RwLock<T>`** lends either for reading to any number of tasks, with `Read`, or for changing to one, with `Write`; each returns a guard of its kind. A task waiting to write holds back the readers that come after it, as Go's `RWMutex` does, so readers cannot keep a writer out; a task therefore does not `Read` again a lock it is reading.
- **A deadlock of locks panics instead of hanging.** A task that calls `Lock` on a mutex it already holds, through a second handle such as another clone of its `Arc`, panics with `deadlock: the task waits for a lock it holds`, and the trace names the `Lock`. A build with `-debug` also finds a cycle, two tasks or more each holding a lock the next waits for, and panics in the task that closes it; a release build leaves a cycle to the whole-program report, `all tasks are asleep - deadlock!`, since keeping track of every waiting task slowed a contended lock by two fifths. Locks taken for reading, and waits on a `Cond`, a `Barrier`, a `Semaphore` or a channel, are not checked.
- **`TryLock`, `TryRead` and `TryWrite`** take the lock only if they can at once, returning the guard as an option, `None` when the lock is held. They never wait, so they never wait for ever: a task that may already hold a lock through another handle, or that would take two locks in an order another task reverses, can try the second and back off instead of hanging. `TryRead` is refused while a writer waits, as `Read` would wait behind it.
- **`sync.Counter`** is an `int` several tasks add to as one step each, `hits.Add(1)`, with `Load`, `Store`, `Swap` and `CompareAndSwap`: one instruction, no lock, nothing parks, nothing allocated. **`sync.Atomic<T>`** holds a value of any type that is `Send`, `Clone` and `Eq`, which tasks read and replace as one step each: `Load` gives a copy, `Store` and `Swap` replace it, and `CompareAndSwap` replaces it when it equals the value expected, by its `Eq`. The type decides the cost, and the methods and their meaning are the same for every type. A `Word` is one instruction a step and never blocks: the integers, `bool`, an enum whose variants carry no fields, `sync.NewAtomic(Idle)` for a state and `sync.NewAtomic(false)` for a flag, and a type declared over one of them with no `Drop` and no `Eq` or `Clone` of its own. `f32` and `f64` are one instruction a step too, on their bits; their `CompareAndSwap` compares the values by `Eq`, since `0.0` equals `-0.0` and NaN equals nothing, and exchanges the bits when they are unchanged, trying again otherwise. Every other type, `string`, a struct or an enum with fields, an option, a result, a tuple, a type with an `Eq` of its own, is read and written under a lock of the runtime's, one of a fixed table that the atomic's address selects; its `Clone` and `Eq` run under that lock, so neither uses another atomic of such a type, which could find the lock held and stop the program as a deadlock. A type that is not `Send`, `Clone` and `Eq`, one holding an `rc.Rc`, a slice, a map, is refused; a value changed in more than one step is a `Mutex`. An atomic is exactly its value, `Atomic<bool>` one byte, and allocates nothing. Both take `ref self`, as a lock does, since what they hold is what makes a change through a `ref` safe, and neither is ever copied, since two copies of one would diverge in silence.
- **`sync.Once`** runs a function the first time `Do` is called and never again; **`sync.WaitGroup`** counts tasks with `Add` and `Done` and waits for zero with `Wait`. A `WaitGroup` is an owned handle like a channel: a task is given its own with `wg.Clone()` before the `spawn`, and the counter is freed with the last handle. `wg.Spawn(f, a)` spawns a task that runs `f(a)`, as `spawn f(a)` does, and counts it in and out itself, the task's value `a` moved in beside the closure as a spawned call's argument is: `wg.Spawn(func(h sync.Arc<sync.Counter>) { h.Get().Add(1) }, hits.Clone())`, with several values as one tuple. The closure itself captures only copies, since a closure stored in a `func` value does; what the task needs goes in `a`.
- **`sync.Cond`** is where tasks wait for a value under a `Mutex` to change. `c.Wait(mut g)` gives back the lock the guard `g` holds, waits for a `Signal` or a `Broadcast`, and takes the lock again before it returns, so `g` lends the value again; `c.WaitWhile(mut g, waiting)` waits for as long as `waiting` says so of the value, the loop every wait needs, since a wake only says the value may have changed. A task is in the queue before it gives the lock back, so a `Signal` sent after that is never missed. `Signal` wakes the task that has waited longest, `Broadcast` every one.
- **`sync.Barrier`** holds tasks back until `n` of them have arrived, then lets them all go, and starts the next round: `b.Wait()` gives `Some(true)` to the task that arrived last, the one to do the round's single piece of work, and `Some(false)` to the rest.
- **`sync.Semaphore`** holds units that tasks take and give back, which bounds how many run some work at once: `s.Acquire(n)` waits until `n` units are free and returns a `Permit` holding them, which gives them back when it is dropped; `TryAcquire(n)` takes them only if they are free now. Tasks are served in the order they asked, so a request for many units is not passed over for ever by requests for one. A `Permit` owns a handle on its semaphore, so it moves into the task whose work it bounds.
- **`sync.Lazy<T>`** holds a value made the first time it is asked for: `sync.NewLazy(f)`, and `Get` runs `f` on the first call and lends the value to every call after, each of them one atomic read. It is lent with `ref`, so a package variable can hold one, below.

`Cond`, `Barrier` and `Semaphore` are owned handles, as a `WaitGroup` is, each task given its own with `Clone`. Their waits are where a cancel lands (chapter 33): `Wait` and `WaitWhile` return `false`, with the lock taken again, and `Barrier.Wait` and `Acquire` give `None`, a cancelled arrival at a barrier withdrawn so that its round waits for another task. A queue handed from one task to another:

```go
jobs := sync.NewArc(sync.NewMutex([]int{}))
ready := sync.NewCond()
done := sync.NewWaitGroup()
q := jobs.Clone()
c := ready.Clone()
w := done.Clone()
done.Add(1)
spawn func() {
	g := q.Get().Lock()
	if c.WaitWhile(mut g, func(xs ref []int) bool { return len(xs) == 0 }) {
		fmt.Println(g.Get().Pop() ?? 0) // 7
	}

	w.Done()
}()

{
	g := jobs.Get().Lock()
	g.Get().Push(7)
}

ready.Signal()
done.Wait()
```


```go
counter := sync.NewArc(sync.NewMutex(0))
wg := sync.NewWaitGroup()
for i := 0; i < 4; i++ {
	c := counter.Clone()
	w := wg.Clone() // the task's own handle on the group
	wg.Add(1)
	spawn func() {
		g := c.Get().Lock()
		*g.Get() += 1
		w.Done()
	}()
}

wg.Wait()
fmt.Println(*counter.Get().Lock().Get()) // 4
```

The guard is what makes the lock safe to use: it holds a borrow of the value, so it is tied to the lock and the scope that took it. Keeping it in a struct, sending it, capturing it in a `spawn`, or binding the value of a lock the statement drops, `n := m.Lock().Get()`, are each refused by the borrow rules, with the message those rules give; and since the value is reached only through a guard, touching it without the lock cannot be written at all. The lock is released where the guard's scope ends, so a block, or a function of its own, bounds the critical section.

Each of these types is made with its `New` function, and none has a zero value: `var m sync.Mutex<int>` is refused, since a lock with nothing behind it could only fail when used (chapter 18). `WaitGroup.Add` and `Done` return `false`, leaving the count as it was, for a count that would go below zero. Each lock is reached through its own handle, so tasks taking locks of their own never wait on one another.

### Counting at scale: `sync.Sharded`

A `Counter` every task adds to is one cache line, which the cores take from one another on every add: four tasks adding 100,000 times each to one `Counter` take about ten times as long as four tasks adding to counters of their own. **`sync.Sharded<T>`** holds a value in pieces instead, one for each core, each on a cache line of its own. `sync.NewSharded(f)` makes the pieces, calling `f` once for each; `Shard()` lends the piece of the core the task is running on; and `range ref` walks every piece, which is how a total is read:

```go
var hits = sync.NewSharded(func() sync.Counter { return sync.NewCounter(0) })

func served() {
	hits.Shard().Add(1) // the piece of this core: no other core writes its line
}

func total() int {
	n := 0
	for c := range ref hits {
		n += c.Load()
	}

	return n
}
```

A piece changes only through what it holds, as any value tasks share does, so a piece is a `Counter`, an `Atomic`, a lock, or a struct of them, `struct Stats { hits sync.Counter; bytes sync.Counter }`; a `Sharded<int>` can only be read: with `plain := sync.NewSharded(func() int { return 0 })`, `*plain.Shard() += 1` is refused as every write through a `ref` is. A task may move to another core at any point where it can be switched, so it may add to the piece of the core it left: that costs the add a contended line, and loses nothing, since the add is the piece's own atomic step.

A total read while tasks still add is no single moment's count, since each piece is read at its own moment; it is exact once the tasks adding have stopped, after a `WaitGroup`'s `Wait`, say. That is the trade: adds that scale with the cores, for reads that visit every piece. A value written often and read seldom, requests served, bytes sent, errors seen, is what `Sharded` is for; a value read as often as it is written stays a `Counter`, and one that must be read exactly while it changes, a balance, stays behind a lock. A `Sharded` has no zero value either; one comes only from `NewSharded`.

## Package variables

A `var` at the top level of a file is a package variable, and it is the one value no move ever touches: a `spawn` moves what its closure mentions, a channel moves what it carries, but a package variable is mentioned by no one and reached by every task. So it is under one rule, in three sentences. It may be read from any task and lent as `ref`, and it is never assigned, lent as `mut` or moved out of. Its type is one every task may share, `Send`, so an `rc` handle cannot be one. A change goes through what it holds: a `Counter`, an `Atomic` or a lock.

```go
var names = []string{"round", "square"}       // read anywhere, by any task
var hits = sync.NewCounter(0)                  // hits.Add(1) from any task, exact
var state = sync.NewAtomic("idle")             // state.Swap("busy".Clone()), state.Load()
var cache = sync.NewMutex(map[string]int{})    // g := cache.Lock(); g.Get().Insert(k, v)
var config = load("snello.toml")               // a call: made once, on first use
var zones = sync.NewLazy(loadZones)            // zones.Get(): loadZones runs on the first Get
```

What the compiler says to the three ways of changing one, an assignment, a `mut` lent to a function or a method, and a move out:

```
main.snello:6:2: counter cannot change: every task reaches a package variable

  3 | var counter = 0
    |     ------- declared for the whole package
    ...
  6 |     counter = 1
    |     ^^^^^^^ changed here

  write: var counter = sync.NewCounter(...)
```

A package variable whose initializer is a call, the last line above, is made once, on first use, by whichever task reaches it first; a task that reaches it while another is making it waits, and a variable never used is never made, so it costs nothing; a package variable cannot be named `_`, which nothing can use, so that its value would never be computed. An initializer that reads its own variable through another function is a panic naming it, `package variable a is read by its own initializer`, and an initializer is plain code: one that waits for another task would wait forever. A variable with a literal initializer is plain memory, as before. Nothing runs before `main`, so no package function may be named `init`, a name that says it runs first: `a package function cannot be named init: nothing runs before main`; give it another name and call it where it is needed, or let a package variable's initializer do the work. The standard streams are functions for the same rule, `os.Stdout()`, since a `Write` needs a `mut` and a package variable is never lent one: each call gives a fresh handle on the descriptor, and dropping it never closes the stream.

## How tasks run

Tasks are coroutines on a few threads, a task that waits parks instead of holding a thread, a task that never waits is interrupted by a signal to its thread, its registers saved by the system and put back where it resumes, so that nothing is added to the program's code for it, and a timer is an entry in a timing wheel the workers themselves fire between tasks, so that no thread serves the timers and the task a timer wakes runs on the thread that fired it. Sockets, in the `net` package of chapter 14, park the same way. A `time.After` or `time.Tick` is an entry in a wheel, not a task, holding a handle on its channel: an `After` drops it once it has fired, and either is taken out of its wheel the moment the program drops its own last handle, since no one could receive from it. So a loop that waits in a `select` with a `time.After` beside a case that wins leaves nothing behind, as in Go since 1.23, and a `Tick` stops when its channel is dropped. Structured concurrency, where a scope joins the tasks it spawned and so could lend them a borrow, is a later design question; version one moves.
