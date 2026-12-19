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

[Chapter 2](https://snello-lang.org/book/02-getting-started/) takes it from there, and [chapter 32](https://snello-lang.org/book/32-the-snello-command/) has every command.

Release archives and checksums are available on the [Releases page](https://github.com/snello-lang/snello/releases). To build the compiler from source, clone the repository and run `go build -o bin/snello ./cmd/snello` with Go 1.27.2 or later. [Chapter 38](https://snello-lang.org/book/38-installing/) covers installation, upgrades, uninstallation, download verification and support policy.

## Features

### A small, familiar language

Snello uses Go's syntax so that Go developers can read it immediately, but its semantics, library and implementation are its own. It is not a drop-in replacement for Go: code is ported, not copied. [Appendix B](https://snello-lang.org/book/b-snello-for-go-programmers/) lists what carries over, and the [language design](_docs/design/01-language-design.md#what-snello-leaves-out) explains what Snello deliberately leaves out.

- **Go's syntax:** `func`, `:=`, slices, maps, `defer`, `range`, methods and multiple results.
- **Enums with data and exhaustive `match`:** a `match` that misses a case does not compile.
- **Traits and generics:** traits with default methods, and generics with trait bounds, compiled once per instance with no boxing.
- **Compile-time reflection:** a function can inspect a type's fields, variants and attributes at build time.

### Safe without a collector

The compiler enforces ownership, borrowing and task-boundary rules without a garbage collector or lifetime annotations. Snello has no `unsafe` construct or raw pointer; C bindings are the boundary the compiler cannot inspect.

- **Memory safety:** the compiler rejects use after free, double free, borrows that outlive their values and unsafe sharing across tasks.
- **No garbage collector:** every value has one owner and is freed when that owner dies. Shared ownership is explicit through `rc`.
- **Borrows without lifetime annotations:** a borrow is written `ref` or `mut` and lives inside one function.

### Errors are values

There is no `nil` or exception mechanism. An absent value is an `Option`, a recoverable failure is a `Result`, and the caller decides how to handle it.

- **No callable `panic`:** the checker rejects calls to `panic`, and the standard library never panics.
- **Useful panic reports:** a failed runtime check, such as an out-of-bounds index, stops the program and prints the task's stack with file and line information ([chapter 17](https://snello-lang.org/book/17-errors/06-what-a-panic-prints/)).

### Native builds and concurrency

- **Native binaries through LLVM:** release builds optimize the program and Snello's C runtime together.
- **Tasks and channels:** `spawn`, channels and `select` on Snello's own scheduler, one worker per core with work stealing and preemption. Task groups are cancelled together, and deadlines bound their work.
- **Bounded task stacks:** a task whose stack bound the compiler can prove gets a stack of that size. C library and bound C calls run on the worker thread's stack.
- **Six target platforms:** Linux, macOS and Windows on x86-64 and arm64. [Chapter 34](https://snello-lang.org/book/34-platforms/) lists the guarantees and the supported Linux environments.

### The library is Snello

The standard library is written in Snello. C is limited to the runtime and native bindings that make individual system or library calls.

| Area | Packages |
|---|---|
| Text and numbers | `fmt`, `strings`, `bytes`, `strconv`, `unicode`, `math`, `math/bits`, `math/rand` |
| Collections | `slices`, `maps`, `deque`, `btree`, `heap`, `set`, `sort`, `iter`, `arena`, `rc` |
| Systems | `os`, `os/exec`, `os/signal`, `io`, `bufio`, `path`, `path/filepath`, `time`, `net`, `cli` |
| Concurrency | `sync`, `task` |
| Data | `encoding/json`, `encoding/hex`, `encoding/base64`, `encoding/binary`, `hash/crc32`, `hash/fnv`, `crypto/rand`, `crypto/subtle`, `crypto/secret` |
| Testing | `testing`, `testing/iotest`, `expect` |

### One command-line tool

The `snello` command manages the full development workflow: `new`, `build`, `run`, `test`, `fmt`, `check`, `doc`, `debug`, `doctor`, and `add`, `remove` and `update` for dependencies. [Chapter 32](https://snello-lang.org/book/32-the-snello-command/) has every command.

`snello lsp` is the language server, part of the same command, so the editor and the compiler have the same version. It gives errors as you type, checked quick fixes, hover, go to definition, references, rename, completion and formatting. The [VS Code extension](https://github.com/snello-lang/vscode-extension) starts it for you, and [chapter 40](https://snello-lang.org/book/40-the-language-server/) shows Neovim and Helix.

## Documentation

- [The book](https://snello-lang.org/book/): the language, one feature per chapter, from [the introduction](https://snello-lang.org/book/01-introduction/).
- [The specification](_docs/spec/): the definition of the language, what a program means and what the compiler refuses; where it and the book differ, the specification is right.
- [The design](_docs/design/): every decision behind the language and the reasoning for it.
- [Examples](examples/): programs that build and run, and programs that break each rule with the message the compiler gives.
- `snello doc -http`: the standard library's documentation, and your module's, in a browser.
- [Security](SECURITY.md): how to report a vulnerability privately, and the releases that get fixes.
- [Third-party notices](THIRD_PARTY_NOTICES.md): the code and data from other projects that Snello carries, and their notices.

## Contributing

The compiler is written in Go and depends only on Go's standard library. Development requires Go, clang and a C compiler. The pinned roadmap of the next release, [*Roadmap to X.Y.Z*](https://github.com/snello-lang/snello/issues?q=is%3Aissue%20is%3Aopen%20%22Roadmap%20to%22%20in%3Atitle), lists the planned work. See [CONTRIBUTING.md](CONTRIBUTING.md), the [coding standards](CODING_STANDARDS.md) and the [code of conduct](CODE_OF_CONDUCT.md) before contributing.
