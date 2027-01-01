# Instructions for AI agents

This file is read by coding agents working in this repository. It says what the project is, how work is done here, and what must not change without a human decision.

## What this is

Snello is a programming language: Go's syntax and concurrency, memory safety without a garbage collector, no lifetime annotations, and Scala-style traits. It is not Go and not a drop-in replacement for Go: it takes Go's syntax so that a Go developer reads it at once, and decides everything else, its semantics, its library and its implementation, on its own terms. The compiler in this repository builds the whole language to native binaries through LLVM, with tasks and channels on Snello's own scheduler and a standard library written in Snello. The compiler is written in Go, after the Go toolchain's own packages, and a Snello program runs on Snello's own runtime with nothing of Go inside it.

## Sources of truth

Read only what governs the task; do not load the whole repository's documentation by default.

1. The current issue defines the task's scope, acceptance criteria and verification.
2. `_docs/spec/` defines what a Snello program means where the specification is written. `compiler/spec` checks its examples and grammar.
3. `_docs/design/` records the accepted decisions and their reasons. Read each note's status before treating proposed work as built.
4. `CODING_STANDARDS.md` defines the code, test, comment, license and formatting rules.
5. The code is the current implementation, not permission to override the specification or an accepted design silently.

When these sources disagree, follow "Disagreements" at the end of this file. Do not reopen a decided question without naming the decision, the new evidence and the reason it should change.

## What to read for a task

Always read the current issue, the relevant specification section, the relevant design note and `CODING_STANDARDS.md`. Then use the route below.

- **Syntax, parser or AST:** `_docs/design/00-syntax-conventions.md`, the relevant specification grammar, and `compiler/{token,scanner,ast,parser}/`.
- **Types, ownership or borrowing:** `_docs/design/01-language-design.md` for the decisions; `04-borrows-ref-and-mut.md` for the rules of `ref` and `mut`; `10-borrow-checking.md` for why a borrow is live along paths and for the rule of a slice of borrows; `20-borrows-as-regions.md`, the authority on how the checker follows a borrow; `16-ownership-on-a-lowered-form.md` for the form the move and borrow passes run on. Data whose nodes refer to each other is `02-arenas-and-indices.md`. The rules the checker refuses have programs under `compiler/types/testdata/errors/`.
- **Tasks and data-race freedom:** `_docs/design/03-ownership-across-tasks.md` and `_docs/design/06-tasks-and-channels.md`.
- **Traits, generics or compile-time reflection:** specification section 9 and `_docs/design/11-reflection-at-compile-time.md`.
- **Standard library or predeclared names:** `_docs/design/05-standard-library.md`, `_docs/design/09-testing.md` when tests are involved, and the package under `std/`.
- **Lowering, LLVM or native builds:** `_docs/design/07-lowering.md`, `_docs/design/16-ownership-on-a-lowered-form.md`, `_docs/design/18-fast-builds.md` and the relevant packages under `compiler/{lower,llvm,native,stack,trace}/`.
- **Runtime or C boundary:** `_docs/design/06-tasks-and-channels.md`, `_docs/design/07-lowering.md`, `_docs/spec/14-boundary-with-c.md` and `_docs/design/25-c-library-off-task-stacks.md`.
- **Packages and dependencies:** `_docs/design/08-packages.md` and `compiler/importer/`.
- **Documentation, diagnostics, formatting or the language server:** the applicable note under `_docs/design/`: `13-documentation.md`, `15-language-server.md`, `19-formatting.md` or `24-error-messages.md`.
- **Platforms, distribution or release work:** `_docs/design/12-platforms.md` and `_docs/design/14-distribution.md`, then `release/README.md`.
- **Specialized runtime or library work:** read the named note under `_docs/design/`: `17-runtime-probes.md`, `21-simd.md`, `22-crypto-subtle.md` or `23-crypto-secret.md`.
- **Examples:** `examples/README.md` says what each program demonstrates and where the feature and refusal suites live.
- **User-facing language documentation:** the book is at [snello-lang.org/book](https://snello-lang.org/book/) and its source is the [docsite](https://github.com/snello-lang/docsite) repository.

## How work is done

- **Stay inside the issue.** Implement its acceptance criteria and no adjacent cleanup. A defect found outside the issue is reported at handoff, with the program that shows it, and is not fixed silently or dropped. If there is no issue or its scope is unclear, ask the owner instead of inventing one.
- **One reviewable slice at a time.** A slice is runnable, tested and visible through a command on a real file. For a large issue, implement one agreed slice and stop for review. Do not spread a slice across unrelated packages.
- **Argue from Snello's needs.** Memory safety without a collector, ownership and borrowing, simplicity for a Go developer and measured performance are reasons. Another language is evidence or a comparison, never the deciding reason. User-facing explanations use terms a Go developer knows.
- **Design before code.** A new language construct goes into the specification or syntax conventions, its design note and an example before it goes into the parser or checker.
- **Tests travel with the change.** Use the standard `testing` package only. Add table tests, error tests and the relevant example or backend program. A checker change includes each program it must refuse, with its one-line message in the `// ERROR` comment; the text a person is shown, its marks, fixes and advice, is checked in `compiler/explain`, never in that comment.
- **Documentation travels with behavior.** Update the specification and design notes when their statements change. A language feature also needs a companion change in the [docsite](https://github.com/snello-lang/docsite) repository; report that companion work at handoff if this checkout cannot contain it.
- **Do not commit or push.** The owner commits and pushes. An agent commits, pushes, or opens or changes an issue or a pull request only when the owner asks for that step; a go-ahead for one step is not one for the next. Leave no temporary files.
- **Hand off evidence.** State what changed, why it has this shape, which commands passed, what was not run and why, and any benchmark or documentation follow-up.

### The library and the runtime

The standard library is Snello; the runtime is C. Every decision, loop, retry, policy and error text under `std/` is written in Snello.

New C is allowed only for:

1. the runtime proper, which owns threads and memory that no Snello code runs on, such as the scheduler, allocator, channels, timers, poller, signal thread and panics; or
2. a native declared without a Snello body that makes one call of the system or a system library and contains no package policy.

A predeclared method such as `Copy`, `Extend` or `Index` is emitted by the backend or implemented in `std/builtin` in Snello; it is never added as a runtime convenience function. If the library cannot express what it needs, propose and design the missing language feature instead of adding a C helper. Existing C from before this rule may remain, but no package logic is added to it. `_docs/design/05-standard-library.md`, "How the library is built", is authoritative.

### Contribution metadata

- When the owner asks for a commit message or pull request title, use `type(scope)!: subject`. The type is `feat`, `fix`, `docs`, `test`, `ci`, `chore`, `refactor`, `perf` or `revert`; the scope is optional; the subject is lower case with no period. The body follows a blank line, says what changed and why, and keeps lines to 100 characters. CI checks every commit message and every pull request title, and a squash merge makes the title the commit on main.
- Do not credit an AI tool, model or bot as an author in commits, pull requests, issues, code or comments. Do not add `Co-Authored-By` trailers or "Generated with" footers. The human who submits the work is its sole author and must be able to explain every line.

## Planning

Work is planned on GitHub. A [milestone](https://github.com/snello-lang/snello/milestones) is a stage of the work, and each release has a roadmap, a pinned issue named *Roadmap to X.Y.Z*, which orders that release's issues. The next planned task is the first unchecked task on the roadmap of the next release.

One issue is one pull request, unless the owner asks for several on one branch, each then a commit of its own. It has a **Description**, checklists for **Acceptance criteria** and **Verification**, then **Dependencies**, **Files** and a **Scope** of S, M or L. Its area labels are `compiler/runtime`, `corelibs` or `x`. Before starting work intended for a pull request, confirm that the issue is not already claimed: it has no assignee and no open pull request that names it; if GitHub is unavailable or the agent is not authorized to comment, ask the owner to coordinate it. Check a box only after its verification step has run.

### Definition of done

- The issue's acceptance criteria are met and its verification steps have run.
- Targeted tests cover the changed behavior and its failures.
- `gofmt -l .` prints nothing; `go vet ./...` and `go test ./...` pass.
- `make test` and `make check` pass when the change touches Snello code, the standard library, examples, the compiler's behavior or the runtime. Report a missing tool or unsupported platform instead of claiming the check passed.
- Every new file of code or of the build carries the license header: `.go`, `.snello`, `.c`, `.h`, `.sh`, `.py`, `.js`, `.css`, `.html`, a `Dockerfile` and the `Makefile`.
- A package that processes source has a benchmark over the examples. If allocations per operation change, record the before and after figures in the handoff and pull request.
- The specification, design notes and repository documentation describe the result. User-facing language changes identify their companion docsite change.
- No temporary file or generated artifact remains outside the task's intended output.

## Constraints that need a human to change

- **Zero dependencies.** The compiler imports only the standard library.
- **No garbage collector**, anywhere. Snello programs are native binaries: the code the compiler emits and its runtime own every allocation, and nothing may rely on a collector. Go is the language the compiler is written in, nothing more.
- **Simplicity.** Snello is as simple as Go: as small a language, and every construct readable by a Go developer without a glossary. Go's simplicity is the bar; Go's approach is never the method: a construct earns its place by what Snello needs, and being in Go is no reason to add a feature, solve a problem Go's way, or keep a flaw. The list of things deliberately left out is in the design document under "What Snello leaves out"; do not add any of them back.
- **The examples are the acceptance suite.** Every program discovered by `examples/suite_test.go` keeps processing, and every program with expected output keeps producing it. The module examples continue to build and test through their owning suites. Changing an example to make a change pass requires changing the decision that the example records.
- **License header** on every file of code or of the build, scripts, Dockerfiles and the Makefile included, in the forms shown in `CODING_STANDARDS.md`.
- **Markdown is not hard-wrapped.** One line per paragraph; never reflow prose to a column width.
- **Snello code in Markdown is fenced as `go`.** GitHub does not know Snello, and Go's highlighting fits its syntax.

## Commands

Go tests that build Snello programs need `clang` and a C compiler. Make targets run in the development image by default and therefore need Docker; pass `NATIVE=1` to run them on the host.

### Required verification

```
go build ./...        # must be clean
go vet ./...          # must be clean
gofmt -l .            # must print nothing
go test ./...         # must pass
make test             # run the standard library's and examples' Snello tests
make check            # check the examples and Snello formatting
```

### Local development

```
make install          # build snello for this machine, without Docker, into ~/.local/bin or SNELLO_INSTALL, and remove what the one it replaces left in the cache
```

Run `make install` after every change to the compiler, the runtime or the standard library: the installed `snello` is also the language server an editor runs.

### Formatting and documentation

```
make fmt              # format Snello, Go, C and Python files in place; review the resulting diff
make doc              # what snello doc prints, each form and flag once, from build/doc.sh
make doc-serve        # snello doc -http, the pages at http://localhost:6060/ until stopped; in the image, published on the host's loopback address alone
make distros          # a developer's first five minutes on every supported Linux distribution, Alpine's musl among them, in images of their own: snello doctor, then new, run and test with clang, and the install line without it; needs Docker and Go on the host
make outside          # the x libraries, Larder and the site's examples, built and tested with this tree's compiler and with main's, natively, and what differs listed; BASE names another compiler than main's, X, LARDER and SITE other places to clone from
```

`make distros` is platform verification, not part of every local loop. `make outside` is run on every branch that changes the checker, the lowering or the emitter, and before each release with the last release's tag as `BASE`. `make fmt` modifies files; inspect the working tree first and do not rewrite unrelated work.

### Compiler commands

```
go run ./cmd/snello lex FILE     # print the token stream of a Snello file
go run ./cmd/snello parse FILE   # print the syntax tree, with its comments
go run ./cmd/snello check FILE   # report what the checker finds; silent when the file is correct; DIR/... checks every package below DIR
go run ./cmd/snello fmt FILE_OR_DIR # lay out Snello files in place; DIR/... is the module's packages below DIR; -l lists changes, -d prints the diff
go run ./cmd/snello env          # what a build reads here, each setting with its value and where it comes from
go run ./cmd/snello build FILE   # build a native binary in the current directory through LLVM; needs clang on the PATH, or CLANG set, and for -debug cc, clang on Windows, or CC set
go run ./cmd/snello build DIR    # the same for a program of every .snello file in a directory, named after it
go run ./cmd/snello emit FILE    # print the IR module that build compiles
go run ./cmd/snello lsp          # the language server, which an editor starts and talks to over standard input and output
go run ./cmd/snello build -target linux/arm64 FILE # cross-build; needs lld and the target sysroot
```

The book's [environment chapter](https://snello-lang.org/book/32-the-snello-command/07-environment/) lists the compiler, linker and sysroot variables.

## Layout

This is the stable map, not an inventory of implementation files. Read a package's package comment and tests before changing it.

| Path | Contents |
|---|---|
| `_docs/spec/` | The normative language specification; `compiler/spec` checks its examples and grammar |
| `_docs/design/` | Numbered design notes: decisions, alternatives, status and implementation constraints |
| `_docs/academics/`, `_docs/brand/` | Research sources and the project's visual identity |
| `examples/` | Reader-facing programs, expected output, fixtures and the acceptance suite |
| `compiler/token/`, `scanner/`, `ast/`, `parser/` | Source positions, lexing and syntax, modeled on the corresponding Go packages |
| `compiler/types/` | Types, checking, moves, ownership, borrow regions, traits, generics and export data |
| `compiler/explain/`, `fix/` | Diagnostic explanations and proved fixes |
| `compiler/format/`, `diff/`, `doc/`, `testrun/` | Formatting, documentation and test tooling |
| `compiler/importer/` | Packages, modules, dependencies, the module cache and standard-library loading |
| `compiler/lower/`, `llvm/`, `native/` | Lowered program rules, LLVM IR emission, native compilation, caching and linking |
| `compiler/stack/`, `trace/`, `natvis/` | Stack bounds, panic trace tables and Windows debugger visualizers |
| `compiler/platform/`, `toolchain/`, `version/` | Targets, host tools and compiler versions |
| `compiler/internal/backendtest/` | Small programs that pin backend behavior and output |
| `runtime/c/` | The C runtime linked into every Snello program |
| `std/` | The standard library in Snello; `std/builtin` holds compiler-loaded method bodies |
| `cmd/snello/` | The command-line driver |
| `lsp/` | JSON-RPC protocol types and the language server |
| `resources/` | Pinned Unicode, time-zone and CLDR data used to generate library tables |
| `build/`, `release/` | Development images, checks, cross-build support and release tooling |
| `internal/testproc/`, `internal/measure/` | Safe child-process lifetime and test measurements |
| `bench/` | Snello and Go benchmark programs and memory measurements |
| `.github/` | CI, release, dependency-update and contribution-policy configuration |

## Disagreements

- If the specification and a design note disagree about language semantics, report the conflict and stop; do not choose one silently.
- If an accepted design and the code disagree, the design remains the intended behavior until the owner decides otherwise. Report the disagreement; do not silently change either side.
- If an issue intentionally changes a decided behavior, update the specification and design before or with the implementation.
- If the book disagrees with the specification, the specification is right and the book is fixed through the companion docsite change.
