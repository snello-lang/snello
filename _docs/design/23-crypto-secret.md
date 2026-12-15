# Secrets wiped from memory: `crypto/secret`

Status: built. This note is the design of the standard library's `crypto/secret` package; where building it changed a decision, the section says so and why.

## What it is for

A key that a program has finished with stays in its memory until something is written over it, for seconds or for days (Chow et al., 2005). A core dump, a page written to swap, or another flaw that reads memory finds it there. The standards ask that it be erased as soon as it is done with: FIPS 140-3, through ISO/IEC 19790, calls it zeroisation.

`crypto/subtle` keeps a secret out of a program's timing (`22-crypto-subtle.md`). This package keeps it out of memory once it is done with. They are two packages since they are two subjects.

## What is left behind today

Measured on Linux on arm64, clang 19.1.7, by a program that searches its own memory for a key of 32 bytes it has finished with, in a release build:

| How the key was held | Copies left |
|---|---|
| dropped, never wiped | 1 |
| on the stack, zeroed by a loop at the end or by its type's `Drop` | 1 |
| in a slice that grew while it was filled, then zeroed | 3 |
| in a struct that was moved | 2 |
| in a slice of its full length, zeroed in `Drop` | 0 |
| **behind an owned pointer, moved, zeroed in `Drop`** | **0** |

Four different things go wrong:

- **The wipe is removed.** Nothing reads the zeros, so the optimizer leaves them out: CWE-14, found again and again in real software (Yang et al., 2017). On the heap it does not happen today, because the optimizer does not know Snello's allocator. That is luck, and no promise.
- **A move copies,** and leaves the old bytes.
- **A slice that grows** leaves its old blocks.
- **Work on a key leaves pieces of it** on the stack and in registers, which the program has no name for (Simon et al., 2018).

## Where others stop

| | The wipe is certain | Moves leave nothing | Growth leaves nothing | Stack and registers |
|---|---|---|---|---|
| C's `explicit_bzero`, C23's `memset_explicit` | yes, where it is called | no | no | no |
| Rust's `zeroize` and `secrecy` | yes, where a type asks for it | boxed values only | no, as their documentation says | no |
| Go's `runtime/secret`, an experiment | yes, but of the heap only once the collector finds it | not a question there | as the heap | yes, on Linux |
| Jasmin (Arranz Olmos et al., 2024) | yes, proved | yes | no heap | yes |
| **Snello, this design** | **yes, by the type** | **yes** | **cannot grow** | **yes** |

The common mistake is to give a function that wipes and leave the programmer to find every copy. Here the type leaves no copy to find, and the runtime, which owns every task's stack, erases the rest.

## API

```go
// A Box holds N integers as a secret.
struct Box<T: Copy, N: int> impl Drop, fmt.Formatter

func New<T: Copy, N: int>() Box<T, N>              // all zeros, to be filled in place
func (b ref Box<T, N>) Expose() ref [N]T
func (b mut Box<T, N>) ExposeMut() mut [N]T

func Zeroize<T: Copy>(integers mut []T)            // for a buffer of the program's own
func Do<R>(body func() R) R
```

```go
var key = secret.New<u8, 32>()
rand.Read(mut key.ExposeMut()[:])?

signature := secret.Do(func() []byte {
	return sign(key.Expose(), ref message)
})
// key is wiped where it is dropped: at the end of its scope, on an early return, or with its task
```

The names have precedents: `Box`, `Expose` and `ExposeMut` are Rust's `secrecy`'s, `Do` is Go's `runtime/secret`'s, and `Zeroize` is the standards' word and Rust's.

## The design

### `Box`: a key with one copy

- **It is an owned pointer to an array.** A move moves the pointer, so the key stays in one place for its whole life. This is the row of the table above that leaves nothing.
- **It cannot grow,** since it lends an array of a fixed length and never a slice that could be pushed to.
- **It is made empty and filled in place.** A constructor that took the key would leave the copy it was given, the mistake `secrecy`'s first constructor made.
- **It is wiped by its `Drop`,** which no program has to remember, and which runs on an early return, in a cancelled task and as a panic unwinds. With no garbage collector, that moment is a line of the program and not some later time.
- **What a key should not do does not compile:** it has no `Clone`, no `==` and no encoding. It prints as `secret.Box`. Two are compared with `subtle.EqualBytes`.
- **It holds integers alone,** which is what keys are. A type that held a pointer would have more to wipe than its own bytes.

### `Zeroize`: a wipe that is certain

It writes zeros, then hands their address to `kept`, an empty piece of assembly the compiler writes that says it may read all memory, so the optimizer must leave them written. It is the barrier BoringSSL's `OPENSSL_cleanse` ends with, and the kind Yang et al. found to hold. `Box` wipes itself by it.

### `Do`: the stack and the registers

`Do` runs `body` and then erases what `body` left, before it returns what `body` returned.

- **The stack.** Every frame `body` used lies below `Do`'s own, since the compiler writes its call as one that is never replaced by the function's code, and the runtime knows where each task's stack ends. The far part is erased first, by the way the system has: on Linux its pages are given back, and are zeros when next touched, and on every system the pages that still hold anything are written. Giving a page back is advice, which a system may take and not follow, so its answer is not relied on: the system is asked next which pages it still holds. The nearest 16 KB is written over last, by a short routine in assembly that has no frame of its own, so that the erasing leaves nothing either. A guarded stack a panic or a cold call ran on is erased too. Languages that do not own their stacks have to guess how deep to clear or follow the whole call graph (Simon et al. compare the three ways).
- **The main thread's stack** has no end the runtime may trust: its limit can be changed as the program runs, and what lies below may be other memory. On Linux the system is asked where the stack's mapping begins, in `/proc/self/maps`, once, and is followed as it grows. The first version looked for the gap the system keeps below a stack, which an x86-64 emulator does not keep: it walked into the next mapping and erased it, in one run of four. Where the system does not tell, only the near part is erased.
- **The registers** a call may change are cleared by the same routine, the general ones and the vector ones, where AES keeps its keys, and on x86-64 the wider ones and their masks, which the C library uses.
- **The thread** a task runs on holds more of it than the registers: the signal stack, where the frame of any signal holds them all, and the scheduler's stack, where a task of a small stack makes its calls of the C library. Both are marked when they are written to and erased, with the registers, each time the task leaves the thread, to wait, to make room for another or for good, and as `Do` ends. So another task on that thread finds nothing, and a task that goes on elsewhere leaves nothing behind.
- **A task taken off its thread in the middle** has its registers saved twice, in the signal's frame and in the runtime's block, and they are put back through a second frame. The registers are cleared before the thread goes on, so the code it lands in begins with none of them; the block is cleared once they are put back; and the two frames are on signal stacks, erased as above. Such a task is taken off its thread like any other, since a password's hash runs long enough to hold up the rest.
- **A task spawned inside `body`** has its whole stack erased as it ends, and the arguments it was given.
- **A task counts the `Do`s it is in,** and one that ends while it counts any has its stacks erased whole. So a panic that leaves `Do` early erases too, with no `defer`, which would have a frame of its own in what is erased.
- **It is apart from `subtle.WithDataIndependentTiming`.** An operation that needs both writes one inside the other.

## What is promised, and what is not

After a `Box` is dropped, its bytes are zero. After `Do` returns, nothing `body` computed is left on its stack, on the runtime's, or in a general or a vector register. Both hold in release and debug builds, on every target.

It does not cover, and the package's documentation says so:

- **A copy the program makes of an exposed key,** `copied := *key.Expose()`, or a slice it fills from one. Inside `Do` a copy on the stack is erased; one on the heap is not.
- **What `body` returns,** which is meant to leave.
- **Registers that hold no data of the compiler's or the C library's:** x86-64's old floating-point ones, and arm64's predicates, which hold the lengths and the comparisons of the C library's copies.
- **Memory the system has already copied:** to swap, to a hibernation file, or into a core dump while the key was alive. Keeping a page out of those is a system call for each key, with limits a server meets; it is left out until a program needs it.
- **A power cut or an attack on the hardware** while the key is alive (Halderman et al., 2008).

## Memory safety and no collector

A `Box` is an owner like any other: borrowed, moved and dropped under the same rules, so a key cannot be read after it is wiped. `Do` clears only the part of the stack no live frame is in. Neither gives a program a way to write outside its own memory.

## Tests

- **The search above, as a test,** in release and debug builds on Linux, where a program can read its own memory by a file: after a `Box`, `Zeroize`, `Do` on the main task and on others, a task spawned in one, a panic in one, thirty-two tasks preempted in one, and tasks interrupted inside the C library, the program finds no copy of its key. Nor do other tasks find a piece of it in the registers of a thread where a task in `Do` waits. A slice that grew and work with no `Do` leave copies, so the search is known to see them.
- **The stack and the registers, read back** after the erasing, on every system: filled with a pattern first, on the main thread's stack, a small one and a guarded one, to 160 KB deep. What a call keeps, and the stack above, is as it was. The scheduler's stack is read back too, after a call made on it.
- **Each protection taken out in turn** makes one of these fail.
- **The machine code for all six targets** holds the zeros `Zeroize` writes, where those of a plain loop are left out.
- **What must not compile:** cloning, comparing and encoding a `Box`.

## Measurements

On an Apple M1, in Docker's Linux on arm64, clang 19.1.7:

| | Time |
|---|---|
| `Do`, however much of the stack its function used | 1.0 µs on a task, 1.2 on the main one |
| a `Box` of 32 bytes made and dropped | 15 to 20 ns |
| a slice of 32 bytes made and dropped | 10 ns |

A spawn and a switch cost what they did, the median of eleven runs taking turns: 161 and 95 ns, both before and after.

Arranz Olmos et al. report under 2% for most cryptographic routines, with a compiler that knows how deep each one goes. `Do` does not, and pays two calls of the system to be sure of the whole stack: a few hundredths of an exchange of keys or a signature, which take tens of microseconds, and more than the work itself for one short message sealed. So it goes around the work of a connection or a file, not around each message of it, and the documentation says so. Measuring it around real routines waits for `x/crypto`, which has them.

## References

- Chow, Pfaff, Garfinkel and Rosenblum, "Shredding Your Garbage: Reducing Data Lifetime Through Secure Deallocation", USENIX Security 2005.
- Halderman et al., "Lest We Remember: Cold Boot Attacks on Encryption Keys", USENIX Security 2008.
- Yang, Johannesmeyer, Olesen, Lerner and Levchenko, "Dead Store Elimination (Still) Considered Harmful", USENIX Security 2017.
- Simon, Chisnall and Anderson, "What You Get is What You C: Controlling Side Effects in Mainstream C Compilers", IEEE EuroS&P 2018.
- Arranz Olmos, Barthe et al., "High-assurance zeroization", TCHES 2024(1).
- FIPS 140-3 and ISO/IEC 19790, on zeroisation; MITRE's CWE-14; C23's `memset_explicit` (WG14 N2682).
- BoringSSL's `OPENSSL_cleanse`; Rust's `zeroize` and `secrecy`; Go's `runtime/secret`.
