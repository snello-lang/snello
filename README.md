<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="_docs/brand/wordmark-dark.svg">
    <img alt="Snello" src="_docs/brand/wordmark-light.svg" width="220">
  </picture>
</p>

<p align="center">
  <a href="https://github.com/snello-lang/snello/releases"><img alt="Release" src="https://img.shields.io/github/v/release/snello-lang/snello?include_prereleases&label=release"></a>
  <a href="https://github.com/snello-lang/snello/actions/workflows/test.yml"><img alt="Tests" src="https://img.shields.io/github/actions/workflow/status/snello-lang/snello/test.yml?label=tests"></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/github/license/snello-lang/snello?label=license"></a>
</p>

---

Snello is a compiled language with Go's syntax and memory safety without a garbage collector. Every value has one owner and is freed when that owner dies; the compiler checks each use, with no lifetime annotations. A program builds to a native executable and runs tasks and channels on Snello's own scheduler. *Snello* is Italian for lean and nimble.

## Features

### A small, familiar language

Snello uses Go's syntax so that Go developers can read it immediately, but its semantics, library and implementation are its own. It is not a drop-in replacement for Go: code is ported, not copied. The [language design](_docs/design/01-language-design.md#what-snello-leaves-out) explains what Snello deliberately leaves out.

- **Go's syntax.** `func`, `:=`, slices, maps, `defer`, `range`, methods with named receivers, multiple results, exported names by capitalization. [Appendix B](_docs/book/B-snello-for-go-programmers.md) lists what carries over and what to unlearn.
- **Enums with data, and exhaustive `match`.** Variants carry fields, patterns destructure them, and a `match` that misses a case does not compile.
- **Traits.** Declared methods with defaults, fields, refinement and `super`, implemented by `impl`; a trait as a type is a value of any type that implements it. The standard traits, `Eq`, `Ord`, `Hash`, `Clone`, `Copy` and `Drop`, and the operator traits come with the language, and the compiler derives the ones it can.
- **Generics.** Generic types, functions and methods with trait bounds, inferred at the call, compiled once per instance with no boxing.
- **Compile-time reflection and attributes.** A function can inspect a type, its fields and variants, and typed attributes on them. The compiler resolves that information at build time.
- **More that keeps code plain.** Default field values, functions of a type (`Point.Of(...)`), owned pointers for recursive data, arenas with generation-checked indices, variadic functions, and iterators with `Map`, `Filter`, `Zip`, `Fold` and `Collect`.

### Safe without a collector

The compiler enforces ownership, borrowing and task-boundary rules without a garbage collector or lifetime annotations. Snello has no `unsafe` construct or raw pointer; C bindings are the boundary the compiler cannot inspect.

- **Memory safety.** The compiler rejects use after free, double free, borrows that outlive their values and unsafe sharing across tasks. Bounds checks stop a program instead of reading outside a slice, and a stale arena index returns `None`.
- **No garbage collector.** Every value has one owner and is freed when that owner dies, including on panic paths, with its `Drop` implementation run there. Shared ownership is explicit through `rc`.
- **Borrows without lifetime annotations.** A borrow is written `ref` or `mut` at the declaration and at the call, and lives inside one function: the compiler infers how long, or refuses the program with a message that says why.
- **No data races.** The compiler infers `Send` from a type's structure and rejects values that cannot safely cross a task boundary.
- **C when needed.** A bodyless function can bind to C supplied beside its package, and a handle can release itself through `Drop`.

### Errors are values

There is no `nil` or exception mechanism. An absent value is an `Option`, a recoverable failure is a `Result`, and the caller decides how to handle it. Panics are reserved for bugs and failed runtime checks.

- **No `nil`, no exceptions.** An absent value is `T?`, a failure is a `Result`, `?` passes it up and `??` gives a default. A value is never empty: a type without a sensible zero value has none.
- **No callable `panic`.** The checker rejects calls to `panic`; expected failures are represented by `Result` or `Option`.
- **Useful panic reports.** A failed runtime check, such as an out-of-bounds index, stops the program and prints the message and the task's stack, including file and line information in stripped builds ([chapter 17](_docs/book/17-errors.md#what-a-panic-prints)).
- **Tasks that fail on their own.** `spawn` gives a handle whose `Join` returns the task's result or the panic that ended it; a group of tasks is cancelled together, and a deadline bounds a function's calls and every task they start.

### Native builds and concurrency

- **Native binaries through LLVM.** The compiler writes LLVM IR, and clang builds it with Snello's C runtime. Release builds optimize the program and runtime together.
- **Tasks and channels.** `spawn` starts a task on Snello's own scheduler, one worker per core with work stealing and preemption, so a task that computes without waiting never holds up the others. Channels and `select` connect them, and a channel ends when its last sender is dropped.
- **Bounded task stacks.** When the compiler can prove a task's stack bound, the runtime gives it a stack of that size. Other tasks use a guarded stack. C library and bound C calls run on the worker thread's stack.
- **Six target platforms.** Snello targets Linux, macOS and Windows on x86-64 and arm64. Support tiers differ by platform, and cross-compilation requires the target linker and system files. [Chapter 34](_docs/book/34-platforms.md) lists the current guarantees and supported Linux environments.

### The library is Snello

The standard library is written in Snello. C is limited to the runtime and native bindings that make individual system or library calls.

| Area | Packages |
|---|---|
| Text and numbers | `fmt` with formats checked at compile time, `strings`, `bytes`, `strconv`, `unicode` with `utf8`, `utf16`, normalization and segmentation, `math`, `math/bits`, `math/rand` |
| Collections | slices and maps built in, with `slices` and `maps` beside them, `deque`, `btree`, `heap`, `set`, `sort`, `iter`, `arena`, `rc` |
| Systems | `os`, `os/exec`, `os/signal`, `io`, `bufio`, `path`, `path/filepath`, `time`, `net` with TCP, UDP and Unix sockets, `cli` for the command line |
| Concurrency | `sync`, `task` |
| Data | `encoding/json`, `encoding/hex`, `encoding/base64`, `encoding/binary`, `hash/crc32`, `hash/fnv`, `crypto/rand`, `crypto/subtle`, `crypto/secret` |
| Testing | `testing`, `testing/iotest`, `expect` |

### One command-line tool

The `snello` command manages the full development workflow. Native builds also require clang 15 or later.

- **`new`, `init`, `build`, `run`:** start a module and build to a native binary, a file or a directory at a time.
- **`test`:** tests as plain functions, subtests, parallel tests, benchmarks, examples and golden files.
- **`fmt`:** every file laid out in the language's one form, in place, or listed or diffed for a script to stop on.
- **`check`, `doc`, `doc -http`:** the checker's errors without a build, and every package's documentation in a terminal or a browser.
- **`add`, `remove`, `update`, `deps`, `fetch`:** dependencies by their repository and a release tag, locked in `snello.lock`, fetched once into a module cache.
- **`debug`:** a debug build under lldb, gdb or cdb, with Snello's values and tasks shown.
- **`lsp`:** the language server, below.
- **`doctor`, `env`, `version`:** what a build needs and how to fix what is missing, and what it reads.

`snello lsp` is part of the `snello` command, so the language server and compiler have the same version. It uses the compiler's loader and checker for editor diagnostics.

- **Errors as you type.** Syntax and checker errors, including borrow-checker errors, are reported on the source they identify, for saved or unsaved files and test files.
- **Checked quick fixes.** Before offering a correction, the compiler checks it with the rest of the program.
- **Every platform's files.** A file for another system, `poll_windows.snello` open on a Mac, is checked for its own system.
- **Hover and go to definition.** A name's declaration as the checker types it, with its doc comment, and a jump to where it is declared: in the module, a module it requires or the standard library.
- **Outline and workspace symbols.** A file's declarations as a tree, and every declaration of the module found by a few of its letters.
- **References, counted over each declaration.** How many names refer to each function, type, method, constant and variable, and how many types implement each trait, as code lenses that open the list.
- **References and rename.** Every use of a name across the module, and a rename of all of them at once, refused when the program would no longer compile or would mean something else.
- **Completion.** After a dot, the members of what is before it; on a name, every name visible there; in an import, the packages.
- **Formatting.** Format Document, and format on save, lay a file out as `snello fmt` does.
- **Programs and tests to run.** Where each `main`, test, benchmark and example is, with the command that runs it alone, for an editor to put a run button on.

The [VS Code extension](https://github.com/snello-lang/vscode-extension) starts it for you, and [chapter 40](_docs/book/40-the-language-server.md) shows Neovim and Helix, which need only the command.

## Install

Linux and macOS:

```sh
curl -fsSL https://raw.githubusercontent.com/snello-lang/snello/main/release/install.sh | sh
```

Windows, in PowerShell 5.1 or later:

```powershell
irm https://raw.githubusercontent.com/snello-lang/snello/main/release/install.ps1 | iex
```

The installer selects the latest release, or the newest pre-release before the first stable release. It verifies the archive against the release checksums, verifies its provenance when the GitHub CLI is signed in, and runs `snello doctor`. If clang is missing, the installer can offer to install it.

Then:

```sh
snello new hello
cd hello
snello run .
```

[Chapter 2](_docs/book/02-getting-started.md) takes it from there, and [chapter 32](_docs/book/32-the-snello-command.md) has every command.

Release archives and checksums are available on the [Releases page](https://github.com/snello-lang/snello/releases). To build the compiler from source, clone the repository and run `go build -o bin/snello ./cmd/snello` with Go 1.27.2 or later. [Chapter 38](_docs/book/38-installing.md) covers installation, upgrades, uninstallation, download verification and support policy.

## Documentation

- [The book](_docs/book/): the language, one feature per chapter, from [the introduction](_docs/book/01-introduction.md).
- [The specification](_docs/spec/): the definition of the language, what a program means and what the compiler refuses; where it and the book differ, the specification is right.
- [The design](_docs/design/): every decision behind the language and the reasoning for it.
- [Examples](examples/): programs that build and run, and programs that break each rule with the message the compiler gives.
- `snello doc -http`: the standard library's documentation, and your module's, in a browser.
- [Security](SECURITY.md): how to report a vulnerability privately, and the releases that get fixes.
- [Third-party notices](THIRD_PARTY_NOTICES.md): the code and data from other projects that Snello carries, and their notices.

## Contributing

The compiler is written in Go and depends only on Go's standard library. Development requires Go, clang and a C compiler. The pinned [roadmap](https://github.com/snello-lang/snello/issues/122) lists planned work. See [CONTRIBUTING.md](CONTRIBUTING.md), the [coding standards](CODING_STANDARDS.md) and the [code of conduct](CODE_OF_CONDUCT.md) before contributing.
