# Constant time: `crypto/subtle`

Status: built. This note is the design of the standard library's `crypto/subtle` package; where building it changed a decision, the section says so and why.

## What it is for

Code that handles a secret must take the same time, and touch the same memory, whatever the secret is. The package gives a program the operations to write such code, and the promise that the compiler keeps them so.

## Why a library cannot do it

The usual way is a mask: all ones or all zeros, made from a secret bit, so that `(a & mask) | (b & ^mask)` picks one of two values with no branch. An optimizer knows what such a mask is, and is free to undo it. This loop, which copies `b` over `a` when a secret bit is 1 and reads both either way,

```go
mask := 0 - (bit & 1)
for i := 0; i < len(a); i++ {
	a[i] = (a[i] & ^mask) | (b[i] & mask)
}
```

compiled in a release build by clang 19.1.7, reads only one of the two, chosen by the secret: on arm64 `csel x9, x20, x19, eq` and `ldr x9, [x9]`, and on x86-64 `cmoveq` and a load through the pointer it chose. The secret decides which memory is read, which is what an attack through the cache sees. Neither the source nor a test of its results shows it.

## API

```go
struct Choice impl Copy, Clone, fmt.Formatter

func (c Choice) And(other Choice) Choice
func (c Choice) Or(other Choice) Choice
func (c Choice) Xor(other Choice) Choice
func (c Choice) Not() Choice
func (c Choice) Declassify() bool

func FromBit(bit u64) Choice                    // the lowest bit of bit
func Equal<T: Copy>(a, b T) Choice              // integers
func Less<T: Copy>(a, b T) Choice               // integers, signed or not
func EqualBytes(a, b ref []byte) Choice

func Select<T: Copy>(choice Choice, a, b T) T   // a when choice is true, b otherwise; integers
func Assign<T: Copy>(choice Choice, into mut []T, from ref []T) bool
func Swap<T: Copy>(choice Choice, a, b mut []T) bool

func WithDataIndependentTiming<R>(body func() R) R
```

A token checked, and a step of a curve's ladder:

```go
if subtle.EqualBytes(ref given, ref expected).Declassify() {
	// the caller may know whether they matched
}

choice := subtle.FromBit(scalar >> u64(i))
subtle.Swap(choice, mut r0, mut r1)
```

## The design

- **A `Choice` is not a `bool`.** It is a true or a false that is still a secret. `if choice` does not compile, it has no `==`, and it prints as its type's name and never its value. Go's `crypto/subtle` gives the condition as an `int`, 0 or 1, which `if v == 1` takes without a word, and whose functions are undefined for any other value; Rust's `subtle` crate, which its cryptography libraries stand on, gives a `Choice`, and so does this. Its one field is the package's own, so no program makes one from a value that is neither.
- **`Declassify` is the one way out,** named after BoringSSL's `constant_time_declassify`. It says in the source that from here the value is no secret, and a search for the word finds each place a program says so. Rust's crate converts through `bool::from`, which reads as any conversion does.
- **A `Choice` holds a mask, and the mask has passed a barrier.** The barrier is an empty piece of assembly that takes a value and gives it back, so that the optimizer must take it for any value at all: it no longer knows that the mask is all ones or all zeros, and has nothing to turn into a choice. It is BoringSSL's `value_barrier` and OpenSSL's, and costs no instruction. Checked with clang 19.1.7 on the loop above, written in C over eight words: eight loads through an address the secret chose without the barrier and none with it, on arm64 and on x86-64. Over a length known only at run time it has none either, and is still written with vector instructions.
- **The compiler writes the barrier,** `barrier(mask u64) u64`, declared without a body and not exported. The operations are Snello over it: a `Choice` is made in `FromBit`, `Equal`, `Less` and `EqualBytes`, each of which ends in the barrier, and the methods that join two of them work on masks the optimizer knows nothing of. It is marked as having no other effect, so it moves out of a loop, and is kept in a debug build too.
- **LLVM's own constant-time select,** `llvm.ct.select`, would say the same to the compiler directly. It is proposed and in review, and is in no version Snello builds with. When it is, `Select`'s lowering may use it, and nothing a program sees changes.
- **`Equal` and `Less` are written without a comparison,** which a compiler may turn into a branch: equality from the sign bit of `d | -d`, where `d` is the two values' XOR, and order from the borrow of a subtraction, as Hacker's Delight has both. A signed value has its sign bit turned first.
- **`EqualBytes` reads every byte** of two slices of one length, sixteen at a time through `simd`, the last sixteen over the end where they may read bytes a second time, two vectors of eight for a length from 8 to 15, and a byte at a time below; it gathers the differences before it looks at them. Slices of different lengths are unequal at once: a length is no secret, as in every library named here.
- **`Assign` and `Swap` read and write every element of both slices,** whatever the choice. Slices of different lengths are left as they were and the answer is `false`, as `simd`'s `Store` answers, since the library panics on no mistake. A cryptography library that uses them on arrays of one length has nothing to check.
- **A predeclared integer type alone** is taken by `Equal`, `Less`, `Select`, `Assign` and `Swap`; any other, a type declared over one too, is refused where the program is compiled, at its own line (`11-reflection-at-compile-time.md`).

## The processor's own timing

Constant-time code rests on instructions whose time does not depend on their values. On arm64 a processor may run even an addition faster for some values unless the `DIT` bit is set (FEAT_DIT), which Apple's processors have.

- **`WithDataIndependentTiming(body)`** sets the bit, runs `body`, puts the bit back as it was, and returns what `body` returned. On a processor without the bit it only runs `body`. It takes a function and gives no guard to drop, since a guard could be moved to another task and dropped there. The bit is put back by a `defer`, so that a panic a test catches leaves it as it was.
- **It goes around a whole operation,** a signature or a message sealed, and not around each step: a call around an empty function takes 55 ns on an Apple M1, the wait below included. The package's other functions do not set it themselves, and say so.
- **`body` is kept between the two.** Its arithmetic depends on no call beside it, so an optimizer that wrote `body` into its caller could do some of it before the bit is set or after it is put back. The compiler writes the call of `body` itself, `apart(body)`, as one that is never replaced by the function's own code, and gives its captured values to a piece of empty assembly first, so that the calls on either side may have written them as far as the optimizer knows and nothing is moved past them. The call goes through a register, which the analysis of stacks cannot follow, so a task that uses it has a guarded stack, as a task that calls any function value the optimizer leaves in place.
- **What came before is waited for once the bit is set,** by `dsb nsh` and `isb`. Arm's manual asks for neither; Apple's documentation does, and Linux runs on Apple's processors too, so it is done on every arm64 system. Nothing is waited for when the bit is cleared.
- **The bit is the thread's, and a task moves between threads,** so it is kept with the task. Each task has a flag that says it wants the bit, and each thread one that says it is set. Where the scheduler switches a thread to a task it compares the two, and changes the bit only when they differ: one comparison a switch for a program that never uses it. Go keeps it so, for the same reason.
- **A preempted task needs nothing more, and the reason differs by system.** Its registers are saved and put back by a signal's return (`06-tasks-and-channels.md`). Measured with a C program that changes the bit in a signal handler's saved context: Linux sets the bit from that context, and macOS leaves the bit as the thread has it. The scheduler has set the thread's bit before the return, to what the task wants, so both give the same.
- **A new thread starts with the bit clear.** Linux gives a thread the bit as the one that made it has it, and the scheduler may start a thread while a task that asked is running, so each clears it before its first task.
- **A task spawned inside `body` wants the bit too,** so that work on a secret split among tasks is covered. It is one byte copied at a spawn.
- **Where it does nothing.** On x86-64 the same setting belongs to the system, which a program cannot change. On Windows on arm64 no documented call says whether the processor has the bit, so it is taken to have none.

## What is promised, and what is not

In a release build and a debug build, on every target, no operation of the package branches on a `Choice` or a secret argument, or chooses an address by one.

It does not cover, and the package's documentation says so:

- a mask a program makes itself, as the loop above shows: it uses a `Choice` in its place;
- a branch on a secret, an index by one, and a division of one, which the package cannot see;
- what a processor does ahead of time on a guess (Spectre), which is the system's and the processor's to limit;
- timing on x86-64 and on arm64 without `DIT` beyond what the processor's maker documents.

## Memory safety and no collector

Every operation is on values and on slices within their bounds. Nothing allocates, nothing fails at run time but by the `false` above, and no program gains a way to write assembly: the barrier is not exported.

## Tests

- **The machine code.** For each of the six targets, the loop above written with `Assign`, and a program that uses each operation in a loop, are compiled in a release build, and the code holds no conditional selection, of a value or of an address; a function that uses every operation on single values, with no loop, holds no branch either. A loop's own branches are told from a secret's by no pattern, and are left to memcheck, below. The same loop with a plain mask, and a function that declassifies, are compiled beside them and must be found, so that the checks are known to see the fault.
- **Valgrind's memcheck, on Linux, on both processors.** A secret is marked as uninitialized memory, and memcheck follows it through the machine code of a release build, and of a debug build, and reports every branch and every address that depends on it: ctgrind's method, which BoringSSL uses. It says nothing of any operation of the package. It reports the loop above with its plain mask, in the release build, which is the one that undoes it, and a branch on a `Choice` declassified too early, so it is known to see both. It is one of the compiler's tests, and the image the Linux jobs run in has Valgrind.
- **The bit,** read back on a processor that has it, at every step of tasks that are preempted and moved from thread to thread, on Linux and on macOS: set for a task that asked and clear for one beside it that did not, after a park too, in a task spawned meanwhile, and clear once no one asks, on threads made while it was asked for as well. A task that panics inside `body` leaves it to no other. With the scheduler's comparison taken out, the test finds it wrong.
- **`body` in its place:** on the six targets, a call between the two that set the bit and put it back, with none of its arithmetic beside them.
- **The results,** against plain operators on random values and on the ends of each type.

## Measurements

On an Apple M1, in Docker's Linux on arm64, Snello with Debian's clang 19.1.7 and Go 1.27.2, nanoseconds a call, the median of three rounds taking turns:

| Bytes | Go's `ConstantTimeCompare` | `EqualBytes` |
|---|---|---|
| 16 | 6.7 | 2.6 |
| 32 | 11.8 | 3.2 |
| 1,024 | 523 | 35.5 |

The scheduler, whose switch makes one more comparison and whose spawn copies one more byte, is level with what it was before, the median of eleven runs taking turns on the same machine: 165 ns a spawn and 96 ns a switch, both before and after.

## References

BoringSSL's `crypto/internal.h`; OpenSSL's `constant_time.h`; Rust's `subtle`; Go's `crypto/subtle` and its runtime's handling of `DIT`; Langley's ctgrind; Warren, *Hacker's Delight*, chapter 2; Arm's description of `DIT`.
