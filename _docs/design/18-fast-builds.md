# Fast builds: whole-program optimization at the speed of a cached build

Status: steps 1 and 2 built; step 3 proposed. This note is the design the work is done from.

## Why

A Snello program is compiled whole: the program and every library package it reaches are one LLVM module, and a release build links it with the runtime through link-time optimization, so the library is inlined into the program across every package boundary. That is why the library's rows beat Go's. It also makes every release build pay for work no edit changed. Measured on an Apple M1 MacBook Pro of eight cores, macOS 27.2.1, Apple clang 21 and Go 1.27.4, median of ten builds, the cache warm:

| Program | Snello release build | Go build after an edit |
|---|---|---|
| hello world, a string printed | 270 ms | |
| an int and a float printed | 288 ms | 150 ms |
| `strconv.Itoa` and `ParseFloat` called | 360 ms | |

The steps of the second build, timed through a wrapper around clang: the front end and a query of clang's version 30 ms, the module's compile 24 ms, **the first link 175 ms**, the final link with the trace's table 38 ms, the trace's patch and the stacks' analysis 33 ms. Two costs stand out.

- **The first link re-optimizes the whole runtime on every build.** The runtime is compiled once and cached as LLVM's IR under `-flto`, and full link-time optimization merges it with the program into one module and optimizes and compiles all of it, the scheduler and the allocator with hello world, whatever changed.
- **The library's Snello is compiled from source on every build.** Moving `ParseFloat` from the runtime's C into Snello took the build of the third program from 321 ms to 360 ms: the module's compile went from 26 ms to 85 ms, clang optimizing the library's code it had compiled the build before. Moving the formatting of numbers would put that cost on every program that prints a number.

The goal: **a release build after an edit as fast as Go's build, with binaries optimized across the whole program as they are now**, and a library written in Snello costing a build no more than the C it replaced.

## Precedents

- **ThinLTO** (Johnson, Amini and Li, "ThinLTO: Scalable and Incremental Link-Time Optimization", CGO 2017): each module keeps a summary of its functions; the link reads the summaries, decides which functions to import into which module for inlining, and optimizes and compiles each module apart, in parallel, so a function is inlined across modules without the modules being merged. Its incremental mode caches each module's optimized object under a key of the module's hash, what it imports and what it exports: macOS's linker by `-cache_path_lto`, LLVM's `lld` by `--thinlto-cache-dir` and `/lldltocache`, LLVM's plugin by `cache-dir`. Chrome's and Android's builds use it; Cargo's release profile optimizes with ThinLTO within a crate by default.
- **Go's build cache**: every action, a package's compile or a link, keyed by a hash of its inputs, and a package compiled once into an archive every program that imports it links.
- **Rust and Swift** ship their standard libraries compiled, Rust's with the IR its link-time optimization reads; Zig compiles its `compiler_rt` on first use and caches it, as Snello's runtime cache does already (`07-lowering.md`).
- **C++'s inline functions and templates**: each translation unit that uses one emits it, as `linkonce_odr`, and the linker keeps one copy; the one-definition rule is what makes the copies interchangeable.

## The design, in three steps

Each step is one change, measured before and after on the programs above and on `SNELLO_BENCH=1 go test ./bench`, and none goes in if a row of the benchmarks or of the library's own measurements gets slower.

### 1. ThinLTO, kept module by module

The runtime is compiled under `-flto=thin` in place of `-flto`, the program's module too, so that a release build optimizes each module apart, the functions it inlines imported from the others, and keeps what it made of each: the runtime's modules are optimized and compiled once and taken from a cache on every build after, and the program's module, which changes, is optimized again.

Where the modules are compiled and kept depends on the linker, since the linkers' own support differs, as tried on each:

- **macOS's linker and GNU's** run ThinLTO in the first link with the link-time optimizer's own cache, `lto/` in Snello's cache directory: `-cache_path_lto` with `-prune_after_lto` and `-prune_interval_lto` for macOS's, `cache-dir=` and `cache-policy=` for LLVM's plugin. The optimizer's objects, one per module, are written beside the build, `-object_path_lto` and `obj-path`, on a cache hit as on a miss, and the trace's table is read from them.
- **LLVM's linkers, `lld` and `lld-link`**, leave the optimizer's objects empty with their cache on, a bug of every release to LLVM 23 that its main branch fixed, and `lld-link` writes none of them under ThinLTO. With them the build runs ThinLTO itself, as Bazel and Buck2 distribute it: a link writes ThinLTO's index alone, `--thinlto-index-only` and `/thinlto-index-only`, each module is compiled apart by `clang -fthinlto-index`, as many at once as there are processors, kept in `lto/` under a hash of the compiler, the flags, the module and its index, and the final link joins the native objects, in the index link's order. A module's index names the modules it imports from, so the one that imports from the program's module, the trace's, is compiled again with it, beside it.
- The index is written by the linker and read by clang, so a build distributes ThinLTO only when the two are of one LLVM release, which each says in its version; Apple's clang is of none. Otherwise ELF's `lld` runs ThinLTO in the link without the cache, and Windows links under full link-time optimization, as before.
- **ThinLTO imports a function into another module only under a limit of its size, 100 IR instructions by default**, so the map's lookup, 173, stayed a call in a loop where full LTO had inlined it; the limit is 200, the largest runtime function a program's loops call.
- **ThinLTO keeps a function another module imported and inlined defined in its own module**, called or not, which full LTO's internalizing had dropped: each module is optimized apart and cannot know that every caller inlined it. Every linker is asked to leave out what nothing reaches: macOS's final link with `-dead_strip`; Linux's with `--gc-sections`, the optimizer's objects written with a section for each function and datum, by the plugin's `-function-sections` and by `-ffunction-sections -fdata-sections` where the build runs ThinLTO's compiles itself; Windows' with `/opt:ref`, which its linker leaves off once a symbol table is asked for. The cube root's one-line function, inlined into its only caller, is gone again from a release binary, `TestRuntimeInlined`. Binaries are still larger than full LTO's once a program prints numbers: the cube root's program has 49 KB of code against full LTO's 37 KB, on arm64 Linux in the development image on an M1 MacBook Pro, Debian clang 19. LLVM's Mach-O linker internalizes, per Chromium's use of it on every macOS release build; it is the measured option for macOS, beside Apple's.
- **A definition both modules of a split program may write is in a COMDAT group of its own name** on Linux and Windows, as clang writes an inline function's: Windows' linker refuses a second definition of a name outside a group as a duplicate, where a weak definition alone serves ELF and Mach-O, and Linux's link keeps one copy of a group. Mach-O objects have no groups, and LLVM refuses to write one for macOS. `TestSplitGroups` links the two modules of a split program for Windows.

The step's other savings, on macOS: the stack analysis runs its three disassemblies of a macOS binary at once, not one after another; and a macOS binary patched after the link, its trace's anchors and its tasks' bounds, is signed again in Go, each page hashed again into the ad-hoc signature the linker wrote, as Go's linker writes one, where a run of `codesign` cost 15 ms.

As built, on the machine above, median of ten, against full LTO, a build after an edit: macOS 185 ms where it was 293; Linux, in the development image on four cores of the same machine, 143 ms with GNU's linker and 125 ms with `lld`, where full LTO took 229 ms to build hello world; Go's build after an edit, 150 ms on the Mac. The cost: macOS binaries of programs that print numbers are larger, 92 KB where full LTO's were 55 KB, Linux's about a tenth; `json`'s encode is 4% slower than under full LTO, on both systems, and every other row of the benchmarks is level or faster.

### 2. The library's code, compiled once

A program's module holds the library's code it reaches beside its own, so every build after an edit compiles the library's code again: a program that calls `strconv`'s `ParseFloat` and `Itoa` spent 85 ms in its module's compile where one without them spent 26. Go and Rust build after an edit in 129 and 108 ms on the machine above because their libraries are compiled already: a build compiles the program's code alone.

The emitter writes two modules for a program in place of one: **the library's**, every function of a standard package that is not generic and that the program reaches, the package variables, and the instances and helpers that code needs; and **the program's**, all the rest, its own code with the instances its types make, the declarations of the library's functions it calls, and the trace's table of names, for both. Each is written by an emitter of its own over the one checked program, with counters of its own, so that what the library's module holds depends on what the program reaches of the library and on nothing the program's own code says. The library's module is compiled under the hash of its text, the compiler and the flags, and the object is kept in Snello's cache: an edit that does not change what the program reaches of the library finds it there, and ThinLTO's own caches, the linker's or the build's, find its optimized object there too.

The key is the module's own text, not a promise that the library's code is the same for every program: what the emitter writes for library code does depend on the program in places, the size of a function value's box on the program's largest closure first of all, and a key of the text compiles the module again whenever that changes, which stays correct by construction.

What the two modules agree on:

- **A library function either module calls** is defined in the library's module with external, hidden linkage, so that the program's module can call it, the link internalizes it for the optimizer, and the binary exports nothing; the program's module declares it. Library code calls no function of the program's by name, only through a trait's table or a function value, which the program's module builds.
- **What both modules may write is `linkonce_odr`**, hidden: an instance of a generic function, a drop, a clone, a print, a comparison, a trait's table. The linker keeps one, and the two are the same, written by one compiler from one program.
- **A library package's variables** are defined in the library's module and declared in the program's; the program's own stay in the program's.
- **The names of the trace** are one table, in the program's module, which names the library's functions too.

A debug build writes the same two modules and keeps the library's native object, its debugging information in it, so that `snello run` and `snello test` gain as `snello build` does. The gate is the same as step 1's: every test, the examples and the benchmark rows as fast as before, and the build after an edit measured against Go's.

As built, the library's objects are kept in `library/` in Snello's cache. A constant is each module's own, written local in both, since a constant's name in the library's space may be a name the runtime's C defines, `net.cancelled` and the runtime's `sn_net_cancelled`; `TestLibraryNamesDistinct` holds every function and variable a standard package may export to no name the runtime defines, and `TestEmitSplitStable` holds the library's module to the same text for two programs that reach the same library code. The program's `main`, which drops the library's variables at exit, asks for the instances of their drops itself. On the machine above, median of ten, a build after an edit of a program that calls `strconv`'s `ParseFloat` and `Itoa` takes 199 ms, where it took 258 with step 1 alone; one that only prints, 183 ms, from 188.

### 3. What every build still does twice

The query of clang's version on every build, 12 ms, is answered from the cache while the compiler's path, size and time are unchanged, as the runtime's key already knows them. The final link, 38 ms, exists to add the trace's table; a table written into space the first link reserves, as its anchors are patched into the binary already, saves it. Each is measured before it is decided.

## What a developer sees

Nothing to learn and nothing to set: no flag, no build directory, no step before the first build. The first build after an install fills the cache, as it compiles the runtime today; every build after it compiles what changed, and the binary it gives is optimized across the whole program as before. `SNELLO_CACHE=off` builds everything from source, as it does today, and gives the same binary.

## Memory safety

The change is to how the compiled code is kept and linked, not to what is compiled: the checker and the borrow checker see the same program, and the emitter writes the same functions. The rules above hold the library's code identical whatever program links it, and a debug build's checks are compiled into its own modules as they are into the program's.
