# The C library off task stacks

## The problem

A task's stack is sized by proof: `compiler/stack` walks the linked program from the task's entry and gives the task the smallest class its deepest path fits, 2 KB to 64 KB (06's "Stacks"). The program's own code and the runtime's are read from the binary. The C library's code is not in the binary, so each function of it a task called in place was counted from a table of figures measured on each system, half again for margin.

Those tables were per C library, and they did not hold across one library's distributions. The same glibc measured on the distributions Snello supports used more than the allowances in nine functions, margin included. musl needed a table of its own, a compiler that fortifies by default calls functions another does not, and x86-64 calls functions of the math library that arm64 does in instructions. Some forty functions the runtime calls had no figure at all, the math functions among them, so a task that called one silently lost its small stack. Every platform Snello added would have brought another table, measured on every distribution and processor.

## The options

What Snello needs from a task's stack: memory safety without a collector, the least memory a task can hold, and nothing that has to be done again for each platform. Three ways were weighed against that. Where another runtime takes one, it is named as a comparison.

| Option | Pros | Cons | Elsewhere |
|---|---|---|---|
| Measure the C library per system | Smallest stacks; no cost per call | A table per C library, measured per distribution and processor; figures drift; every platform added brings tables | Suggested in Zig's accepted proposal of a compile-time bound, as an annotation on each external function; no runtime in production |
| A guarded fixed stack for every task | No tables; memory safe; one rule | 256 KB reserved and a page touched per task; two mappings per task against Linux's `vm.max_map_count`, some thirty thousand tasks at its default; the memory lead lost | Boost.Context, folly's fibers, every system's threads |
| No C library code on a small stack | No tables on any system; the small stacks kept; a platform added needs no measuring | A switch of stack per call into the C library; the runtime supplies what is too cheap to switch for | Go's runtime, OCaml's fibers and folly's `runInMainContext` each run C code on the thread's own stack |

Snello takes the third: it is the only one that keeps both the memory a small stack saves and one rule for every platform.

## What the sources say

Every runtime in production whose tasks have small stacks runs C on the thread's own stack, and none measures the C library. Go's runtime states that a call of C "switches to the m->g0 stack (assumed to be an operating system-allocated stack, so safe to run gcc-compiled code on)", and on macOS every call of the system library "switches to the system stack, if not already there". OCaml's fibers give the reason Snello has: "external C functions (which do not have stack overflow checks) must be performed on a separate system stack" (Sivaramakrishnan et al., "Retrofitting Effect Handlers onto OCaml", PLDI 2021), at a mean cost of one percent across its benchmarks. folly's fibers, fixed stacks in C++ with no collector, offer `runInMainContext`, which "will switch to the stack of the system thread (main context), run the functor passed to it and then switch back to the fiber-task stack".

A bound computed at compile time has precedent for code the build compiles, and stops where Snello's tables broke. Swift's tasks: "when the call graph is known, the necessary total context size for a task can be computed when the task is spawned". Zig has accepted a compile-time bound of a function's stack, one purpose being threads with smaller stacks. LLVM's developers name the limit: "calls to additional functions, like memcpy and functions from compiler-rt, whose stack usage information has to be provided externally", and Rust's static analyser of stacks does not support a dynamically linked binary, part of whose call graph arrives when it starts.

## What is Snello's own

The runtimes that run C on their thread's stack pair it with stacks that grow, checked in the prologue of every function. Snello's stacks do not grow: a task's stack is sized by proof once the program is linked, so a task's own calls carry no check at run time, and the proof now covers everything a small stack runs, the program, the runtime and the memory functions, all code the build compiled and the analysis reads. The rule that no C library code runs on a small stack is not a convention of the runtime's authors either: the analysis holds every build to it, and a call that skips the move leaves its task without a bound and fails the tests on every platform CI runs. And the switch reads no thread-local: a small stack carries the words the switch needs, found from the stack pointer alone.

## The design

### The rule

No C library code runs on a small stack. Every call the runtime makes into the C library is made on the scheduler's stack when the caller is on a small stack, and in place otherwise: on a guarded stack, the main thread's stack or the scheduler's own, where a guard page stands below and no bound is claimed.

A task's bound then covers only code the build compiled: the program's, the runtime's and the compiler's own support routines linked into the binary, all of which the analysis reads.

### The layer

One file of the runtime, `libc.c`, makes every call into the C library, and no other file names a function of it. Each function has three forms: `sn_in_place_read`, which calls the library and is called only off a small stack; a move, which packs the arguments and makes the same call on the scheduler's stack through `sn_moved_call`; and `sn_c_read`, which looks at the stack it is on and takes one or the other. `libc.h` turns each call the runtime's files write, `read(fd, p, n)`, into its `sn_c_` form, so the runtime's code reads as C and none of it can reach the library by another way. The layer is one list, a line a function, the same on every system that has the function.

A call into C a package binds is foreign code too, compiled by the user's compiler and free to call any library, so it is made the same way: the stub the compiler writes for each bound function, which already announces the call to the scheduler, packs its arguments and makes the call through `sn_foreign_call`, on the scheduler's stack from a small stack. The bound C, and every library it calls, is code no small stack runs, which is how a runtime calls foreign code wherever its tasks have small stacks.

An error's text is the runtime's own, the same on every system: the C library's wording differs between libraries, musl's "I/O error" where glibc writes "Input/output error", so the runtime's table of the texts of error numbers, Windows' until now, words them everywhere, and the C library's text is read only for a number the table does not hold.

What runs on the scheduler's stack keeps its limits: C alone, never parking, never panicking, never preempted; a failure is returned for the caller to act on. A move made while the task holds a secret marks the scheduler's stack for erasure.

### The switch

A small stack's highest 32 bytes are words of its own, above its task's first frame: the task, written as the task takes the stack, and the runner that runs it and where that runner's thread keeps `errno`, written by the runner each time it switches to the task. A move finds them from the stack pointer: the reservation the small stacks are cut from gives each address its stack's size, so the top of the stack, and the words below it, are arithmetic on the stack pointer. No thread-local is read, which on macOS is a call into the system's library, and `errno` is read through its word with no call either. A small stack outside the reservation, which exists only under a limit on the address space, asks the thread.

The scheduler's stack of a worker is its thread's own, whose size was the system's default: 8 MB on glibc, 512 KB on macOS, 1 MB on Windows and 128 KB on musl. Now that every call into the C library from a task runs there, its size is the runtime's to set, the same on every system: every thread the runtime starts has a stack of 2 MB, room for the deepest call of the C library with a wide margin, which the system backs only as it is used. The main thread's scheduler stack stays its guarded reservation.

### What the runtime supplies itself

A function too cheap to switch for is code of the runtime's, compiled with the program, which the analysis reads like any other.

The memory and string functions the compiler and the runtime call: `memcpy`, `memmove`, `memset`, `memcmp`, `bcmp`, `strlen`, `strchr`, `memchr`, `strcmp`, and `bzero` where the compiler emits it. A size up to 128 bytes is done by a few blocks of 16 bytes or less, one at each end, overlapping where the size is not a whole number of blocks, with no loop; every block is loaded before any is stored, which makes the small sizes `memmove`'s too. A larger size is done 64 bytes a step with the destination aligned. A comparison tests its blocks for equality before it looks for the first difference. The shape is the one measured on real sizes in "automemcpy: A framework for automatic generation of fundamental memory operations" (Chatelet et al., ISMM 2021): most calls are small, and a small call without a loop is what makes the function fast. They are compiled to native code outside link-time optimization, since the code generator calls them after the optimizer has run. The runtime's files are compiled with the C library's fortified wrappers off, which would turn these calls into the library's checked forms.

The saving and restoring of a mark's registers, `sn_setjmp_regs` and `sn_longjmp_regs`, on every system: the C library's `sigsetjmp` is code no small stack runs, and it must be called in the frame it marks, so it cannot move.

The math functions are written in Snello in `std/math`, as the library's rule asks of every package: a sine takes a few nanoseconds, and no switch is small beside that. Each follows the algorithm the industry's fastest libraries use, with its notice kept, and none uses a fused multiply-add, which the language does not write for a program and which x86-64-v2 has no instruction for, so a function gives the same result on every system; the measurements are in 05-standard-library.md.

### Thread-locals and the stack probe

On Linux and Windows a thread-local is read in a few instructions. On macOS it is reached through the system's accessor, a call whose first use on a thread makes the thread's block and whose every later use is a few loads and no frame. The runtime makes the block before a thread's first task, so the analysis counts the accessor as the call it is, by a constant of the system's interface, as the red zone is, not a measured figure of a library. The probe the compiler emits for a frame larger than a page is counted the same way.

### The analysis

A call into the C library on a task's path is a defect of the runtime: the analysis gives the task no bound and names the call. The tables of figures, the measuring programs and their tests, the margin and the room figures of `internal.h` are gone. Whether a platform's tasks are bounded no longer depends on its C library having been measured, only on the analysis reading its binary format and processor.

Two tests hold the runtime to the rule, and need no figures. One compiles the runtime's files as a build does, a release build's with clang and a debug build's with the C compiler, each with the build's own options, and reads each object: no object but the layer's imports a function no file of the runtime defines, besides the system's helpers for thread-locals and the stack probe, its data and the compiler's support routines. It reads objects, not a binary, so it runs on every system, Windows's among them, and for each Windows target on any system that has its files (`compiler/native`, `TestRuntimeImports`). The other links the runtime whole and walks it as the analysis walks a task, from every function a program can call to every call into a shared library, where the analysis reads the system's binaries (`compiler/stack`, `TestRuntimeCallsMoved`). A debug build checks the rule as it runs too: a call the layer makes in place ends the program if it was reached from a small stack.

## What it costs

Measured on an Apple M1, 8 cores, 16 GB, macOS 27.2.1, Apple clang 21.0.0 and Go 1.27.5, twenty million calls in a spawned task, nanoseconds a call, three runs:

| Call | Go | In place, by the tables | Switch reading thread-locals | Switch by the stack's words |
|---|---|---|---|---|
| `time.Now()` | 34.4 to 36.7 | 28.2 to 28.5 | 29.6 to 31.1 | 27.9 to 29.1 |
| `math.Sin` | 4.44 to 4.55 | 5.44 | 11.3 to 11.4 | 8.7 |

A read of the clock, the cheapest call that goes through the layer, costs nothing measurable by the stack's words, and stays ahead of Go. A sine cannot go through any switch, and in place it was already behind Go's, which is written in Go: the reason the math functions are Snello's own. Written in Snello, the sine takes 5.1 ns on that machine against Go's 4.7, within one unit in the last place at every size, and most of the package is ahead of Go; 05-standard-library.md has every function.

The memory functions against the system's on the same machine: ahead on every random spread of sizes, by up to four times for copies of 1 to 64 bytes, and ahead or level at most fixed sizes; a few fixed sizes, compares of 16 to 65 bytes and copies of 65 bytes and of 1 to 4 KB, are behind by under a nanosecond or about five percent.

The rows the change is judged on, each on main, on the change and in Go, on every platform CI runs: reading the clock; a socket's read and write, and the echo server; a contended lock and a contended channel; reading and writing a file; formatting floats; allocation past the allocator's largest class; the memory functions across sizes; the memory a task and an idle connection hold; and the benchmark programs. The bar is the project's: at or ahead of main and Go on time, allocations and bytes, every row.

## The jump buffer

The C library's `sigsetjmp` mangles the stack pointer and the return address it saves with a value secret to the process, so that a write over the buffer cannot aim a jump; the runtime's own `sn_setjmp_regs` stores them plainly, as musl's does. The buffer lives in a panic's mark on the task's own stack, which only the program's code writes, and that code cannot write past an object: the mangling guards C against its own memory errors, which Snello's code does not make, so it is left out, and nothing is spent on it at every mark.

## Memory safety

A small stack holds only code the analysis read, so its bound is proved for every path. What the C library uses runs on a stack whose low end is a guard page: the main thread's scheduler stack or a worker thread's own. An overflow there stops the program at the guard page and writes no other task's memory. Nothing is collected and no garbage collector is brought in.
