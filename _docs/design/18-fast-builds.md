# Fast builds: whole-program optimization at the speed of a cached build

Status: step 1 built; steps 2 and 3 proposed. This note is the design the work is done from.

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
- **macOS's linker keeps every function of each module in the optimizer's objects**, called or not, which full LTO's internalizing had dropped: the final link strips what nothing reaches, `-dead_strip`, and binaries are still larger than full LTO's once a program prints numbers. LLVM's Mach-O linker internalizes, per Chromium's use of it on every macOS release build; it is the measured option for macOS, beside Apple's.

The step's other savings, on macOS: the stack analysis runs its three disassemblies of a macOS binary at once, not one after another; and a macOS binary patched after the link, its trace's anchors and its tasks' bounds, is signed again in Go, each page hashed again into the ad-hoc signature the linker wrote, as Go's linker writes one, where a run of `codesign` cost 15 ms.

As built, on the machine above, median of ten, against full LTO, a build after an edit: macOS 185 ms where it was 293; Linux, in the development image on four cores of the same machine, 143 ms with GNU's linker and 125 ms with `lld`, where full LTO took 229 ms to build hello world; Go's build after an edit, 150 ms on the Mac. The cost: macOS binaries of programs that print numbers are larger, 92 KB where full LTO's were 55 KB, Linux's about a tenth; `json`'s encode is 4% slower than under full LTO, on both systems, and every other row of the benchmarks is level or faster.

### 2. The library's modules, compiled once

Each package of the standard library is compiled once for each compiler, target and kind of build into a module of its own, kept in Snello's cache beside the runtime and keyed as the runtime is, by everything it depends on: the compiler, which embeds the library's source, the target, the kind of build and the C compiler. A program's module then holds the program alone, and calls into the library as it calls into the runtime; the link imports what it inlines, as it does from the runtime.

What makes a package's module the same whatever program it is linked into:

- **Every function of the package that is not generic is in its module**, not only those a program reaches; the link drops what nothing calls.
- **The library's functions are external and hidden**, so that the program's module can call them, the link internalizes them for the optimizer, and no symbol is exported from the binary.
- **What more than one module may write is `linkonce_odr`**: an instance of a generic function or type, a drop, a clone, an equality, a trait's table, a constant string. The program's module writes the instances of the library's generics it uses, and a package's module writes those its own code uses; the linker keeps one of each, which are the same by construction, since both are written by one compiler from one source.
- **Nothing the emitter writes for a package depends on the program**: the step's first commit lists every state the emitter keeps across a module and holds each to the package, with a test that compiles a package alone and inside two programs and compares its functions.

A debug build keeps the library's modules as native objects with their debugging information, compiled once the same way, so that `snello run` and `snello test` gain as `snello build` does.

### 3. What every build still does twice

The query of clang's version on every build, 12 ms, is answered from the cache while the compiler's path, size and time are unchanged, as the runtime's key already knows them. The final link, 38 ms, exists to add the trace's table; a table written into space the first link reserves, as its anchors are patched into the binary already, saves it. Each is measured before it is decided.

## What a developer sees

Nothing to learn and nothing to set: no flag, no build directory, no step before the first build. The first build after an install fills the cache, as it compiles the runtime today; every build after it compiles what changed, and the binary it gives is optimized across the whole program as before. `SNELLO_CACHE=off` builds everything from source, as it does today, and gives the same binary.

## Memory safety

The change is to how the compiled code is kept and linked, not to what is compiled: the checker and the borrow checker see the same program, and the emitter writes the same functions. The rules above hold the library's code identical whatever program links it, and a debug build's checks are compiled into its own modules as they are into the program's.
