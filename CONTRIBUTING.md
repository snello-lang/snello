# Contributing to Snello

Thank you for helping build Snello. This page says how to find work, how to set up, how to test a change, and what a pull request needs.

## Finding work

The work is planned on GitHub. Each release has a roadmap, a pinned issue named *Roadmap to X.Y.Z* ([the open one](https://github.com/snello-lang/snello/issues?q=is%3Aissue%20is%3Aopen%20%22Roadmap%20to%22%20in%3Atitle)), which lists that release's issues in the order they are to be done, and each [milestone](https://github.com/snello-lang/snello/milestones) is a stage of the work. An issue is one task, the size of one pull request: a description, the acceptance criteria and the verification steps as checklists, then the issues it depends on, the files it touches and its scope (S, M or L). Its label says where it lives:

| Label | Where |
|---|---|
| `compiler/runtime` | The compiler under `compiler/`, its emitter, the C runtime under `runtime/`, and the tools under `cmd/` |
| `corelibs` | The standard library under `std/`, written in Snello |
| `x` | The project's libraries outside the standard library, imported under `x/`, `"x/http"` |

Comment on an issue before starting it, so two people do not build the same thing. A bug, or a feature that is not planned, starts as a new issue in the same shape.

## Setting up

You need Go 1.27.2 or later, `clang`, which compiles the IR the compiler writes, and a C compiler, `cc`, which compiles a debug build's runtime and links it; on Windows clang is both, with Visual Studio's Build Tools beside it, and the binaries are named with `.exe`. The compiler has no dependencies beyond Go's standard library.

```
git clone https://github.com/snello-lang/snello
cd snello
go build -o bin/snello ./cmd/snello
bin/snello build examples/hello/hello.snello
./hello
```

`clang` and `cc` are found on the path, or `CLANG` and `CC` name them; [chapter 32](https://snello-lang.org/book/32-the-snello-command/07-environment/) of the book lists every variable `snello` reads.

**Where to work.** The compiler is developed on Linux and macOS: the build's scripts under `build/` and the release's under `release/` are POSIX `sh`, run by the Makefile, and the development image is Linux. Windows is not excluded: with Git for Windows, whose Bash runs the same scripts, GNU make from `choco install make`, and LLVM with Visual Studio's Build Tools, `go test ./...`, `make test` and `make check` run as they do elsewhere, which is how CI runs them on both Windows runners on every change; what is not yet built on Windows is listed in [the platforms note](_docs/design/12-platforms.md). A release is cut from Linux or macOS.

Before changing anything, read the design that governs it: [the language design](_docs/design/01-language-design.md) for every decision and why, [the syntax conventions](_docs/design/00-syntax-conventions.md), and the note on the part you are changing in [`_docs/design/`](_docs/design/). The design wins over the code: when they disagree, say so in the issue rather than change either side.

## Testing a change

```
go build ./...
go vet ./...
gofmt -l .
go test ./...
```

`gofmt -l .` must print nothing. `go test ./...` builds and runs every example as a release build and as a debug build, so it needs `clang` and `cc` and takes a few minutes; `go test ./compiler/...` is the quick loop while you work.

The suite checks more than what each program prints:

- **The IR the backend writes.** Every module the tests build, the program's and each standard package's, is compiled with LLVM's verifier on, so a module that breaks the IR's rules fails the build with the instruction named instead of compiling into something. The tests turn it on by setting `SNELLO_VERIFY_IR=1` before they build; a user's build leaves it off and pays nothing for it. A clang too old to know the verifier's flag builds without it.
- **The runtime's C under clang's static analyzer.** `TestRuntimeAnalyzer` analyzes every file of the runtime as a debug and a release build compile it for the platform the tests run on, and fails on any report. A fact the analyzer cannot see for itself is stated where it holds, with `internal.h`'s `SN_ASSUME` and the reason beside it; the analyzer takes it as true and every build compiles it to nothing.
- **The runtime's C under the undefined-behaviour sanitizer.** `SNELLO_TRAP_UB=1 go test ./runtime ./compiler/stack ./compiler/llvm ./examples ./std` compiles the runtime, and a package's C, with the sanitizer in trap mode, so that an operation C leaves undefined stops the program at a trap instruction a debugger shows; it needs no sanitizer library. It is run by hand, on Linux and macOS, after a change to the runtime's C. The runtime calls `memcpy`, `memmove`, `memset`, `memcmp` and `memchr` through `internal.h`'s `sn_` forms, which do nothing for no bytes, since the pointer of an empty string or slice is NULL; `TestMemoryThroughForms` refuses a bare call.
- **The language server against the command.** `TestRefusedPrograms` opens every program under `compiler/types/testdata/errors` in a server and requires the diagnostics `snello check` gives: the same errors and messages, at the place the command shows each, over what it underlines, counted in UTF-16 as the protocol asks. Some of the programs have text outside ASCII before the error, one of them a character UTF-16 counts as two.

The Makefile runs Snello's own tests through `snello test`: `make test` runs the library's and the examples' tests, `make test-std` and `make test-examples` each half, and `make check` runs `snello check` over the examples and holds every Snello file of the repository to `snello fmt`'s layout, listing any that `make fmt` would change. `make doc` shows what `snello doc` prints, each form and flag once, and `make doc-serve` serves the pages at `http://localhost:6060/`. Each runs inside the Linux image CI uses, built from `build/Dockerfile`, so it needs Docker; `NATIVE=1` runs it on your machine instead. `build/run.sh go test ./...` runs the Go tests inside the same image. CI runs the tests on x86-64 Linux, arm64 Linux, arm64 macOS and x86-64 Windows, and on arm64 Windows without blocking a change; on Windows `make` runs under Git's Bash with `NATIVE=1`.

## A pull request

- **One issue, one pull request.** Keep it to the issue's scope, and check off its acceptance criteria as you meet them.
- **Tests with the change.** Every Go file has its `_test.go`. A checker change comes with the programs it must refuse, each with its expected message. Use only Go's `testing` package.
- **Docs with the change.** A change to the language updates its design note in the same pull request, and its chapter of [the book](https://snello-lang.org/book/) in a pull request to [docsite](https://github.com/snello-lang/docsite), where the book is written, opened beside it.
- **Snello is not Go.** Snello takes Go's syntax and is as simple as Go, and is otherwise its own language, not a drop-in replacement for Go: Go's simplicity is the bar, never Go's approach. A change is argued from what Snello needs, its memory safety without a garbage collector, its ownership rules, its simplicity and its measured performance; what Go or another language does is a comparison worth making in the design notes, never the reason, and a behaviour or a flaw is not kept because Go has it.
- **The library is Snello, the runtime is C.** The logic of a package under `std/`, every decision, loop, retry and error message, is written in Snello. C is written only for a native that makes one call of the system or of a system library, and for the runtime's own scheduler, allocator, channels, timers, poller, signal thread and panics. A method the language predeclares is written by the compiler into the code it emits, not added to the runtime. A capability Snello lacks is a language feature to propose in an issue, not a C helper. C written before the rule stays C, and no package logic is added to it: new C is the runtime proper or a native of one call, nothing else. [The design of the standard library](_docs/design/05-standard-library.md#how-the-library-is-built) states the rule and lists that C.
- **The style.** [The coding standards](CODING_STANDARDS.md) say how code is written here; every file of code or of the build, `.go`, `.snello`, `.c`, `.sh`, the Dockerfiles and the `Makefile` among them, starts with the license header they show. Markdown is not hard-wrapped, and Snello code in it is fenced as `go`, since GitHub does not highlight Snello.
- **Conventional Commits.** Commit messages and the pull request's title are `type(scope)!: subject`: the type one of `feat`, `fix`, `docs`, `test`, `ci`, `chore`, `refactor`, `perf` or `revert`, the subject in lower case with no period, body lines at most 100 characters. CI checks both, and a squash merge makes the title the commit on `main`.
- **You are the author.** You must be able to explain and defend every line in review. Contributors working with AI tools also follow [AGENTS.md](AGENTS.md), which forbids crediting a tool as an author.

## Releasing

The maintainers decide what is released and when; nothing is released by a push, a pull request or a schedule. A release is prepared in a pull request, the version and the release's changelog file, and cut by a tag a maintainer pushes on its merge; a workflow builds, checks, signs and publishes it from the tag. The steps, with the reason for each, are in [release/README.md](release/README.md).

## Conduct

Everyone taking part follows [the code of conduct](CODE_OF_CONDUCT.md).
