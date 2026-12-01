# Instructions for AI agents

This file is read by coding agents working in this repository. It says what the project is, how work is done here, and what must not change without a human decision.

## What this is

Snello is a programming language: Go's syntax and concurrency, memory safety without a garbage collector, no lifetime annotations, and Scala-style traits. It is not Go and not a drop-in replacement for Go: it takes Go's syntax so that a Go developer reads it at once, and decides everything else, its semantics, its library and its implementation, on its own terms. The compiler in this repository builds the whole language to native binaries through LLVM, with tasks and channels on Snello's own scheduler and a standard library written in Snello. The compiler is written in Go, after the Go toolchain's own packages, and a Snello program runs on Snello's own runtime with nothing of Go inside it.

## Read first, in this order

1. `_docs/design/01-language-design.md`: every decision and why.
2. `_docs/design/00-syntax-conventions.md`: the syntax the examples use.
3. `_docs/design/02-` to `04-`: the memory model notes; `10-borrow-checking.md`: how the checker decides where a borrow is live, along a function's paths; `16-ownership-on-a-lowered-form.md`: the form in evaluation order the move and borrow passes are to run on, and why.
4. `_docs/design/05-standard-library.md`: what the language predeclares, where every other name comes from, and the signature rules.
5. `_docs/design/06-tasks-and-channels.md`: the runtime interface the compiler emits for tasks and channels, and the scheduler behind it.
6. `_docs/design/07-lowering.md`: the shape of every value and the point of every release, as the emitter writes them.
7. `_docs/design/08-packages.md`: a directory as a package, the module file, and how an import path is found.
8. `_docs/design/12-platforms.md`: the platforms Snello supports, their tiers, the oldest version of each system, and the Windows port.
9. `_docs/design/13-documentation.md`: doc comments, `snello doc`, examples and the pages in a browser.
10. `_docs/design/14-distribution.md`: versions, the release cadence and channels, what a release holds and how it is trusted, and how Snello is installed.
11. `_docs/design/15-language-server.md`: the language server, `snello lsp`, the protocol it speaks, how it keeps documents and checks their packages, its diagnostics, hover and definition, symbols, references and rename.
12. `_docs/design/17-runtime-probes.md`: the probes the runtime announces its tasks and allocations through, to the system's own tracers on each platform, in place of a profiler of Snello's own; proposed, not built. `_docs/design/18-fast-builds.md`: a release build's link under ThinLTO with the optimizer's cache, the library's code compiled once for what a program reaches, and the compiler's version and the trace's table kept, built; the standard library compiled and checked once per compiler, its export data and objects in the cache, which a build reads and links by what its code calls, built; the predeclared methods' move into `strings` and `slices`, proposed. `_docs/design/19-formatting.md`: `snello fmt`, the formatter, its layout, the form of each construct, the groups of the imports and the check that it never changes a program; built: the command, the language server's formatting, and `make check` and `make fmt` over the repository's Snello files.
13. `_docs/book/README.md`: the user-facing book and which chapters exist.
14. `examples/README.md`: what each example shows, and where the feature programs and the refused programs live.
15. `CODING_STANDARDS.md`: how code is written here.
16. The [milestones](https://github.com/snello-lang/snello/milestones) and the issue of the current task: what is done, what is next, and the acceptance criteria for each task. See "Planning" below.

Do not propose anything these documents already decided without saying which decision you are reopening and why.

## How work is done

- **One slice at a time.** Land one small, runnable, tested piece per turn, explain what it does and why it is shaped that way, and stop so the owner can read it. Do not deliver several packages at once.
- **Snello's own reasons.** Every design choice is argued from what Snello needs: memory safety without a garbage collector, its ownership and borrow rules, simplicity a Go developer can read, and performance measured against the best implementation known. Another language, Go first among them, is a reference to compare with and learn from, named in the design notes, and never the reason: "as Go does" decides nothing, matching Go is not a goal, and a choice taken from another language is shown right for Snello first, with that language's known mistakes left behind. The compiler's packages are laid out after the Go toolchain's, `go/scanner`, `go/parser`, `go/types`, so that a reader finds their way, and each differs wherever Snello is better served. Explain a feature to a reader in terms a Go developer knows, never in Rust's vocabulary, OCaml's or type theory's.
- **The standard library is Snello, the runtime is C.** Every decision, loop, retry, policy and error text of a package under `std/` is written in Snello. C is written for two things only: a native, a function a package declares without a body, that is one call of the system or of a system library and nothing more, a system call or a function of the C math library, each justified as such in review; and the runtime proper, the scheduler, the allocator, the channels, the timers, the poller, the signal thread and the panics, which own threads and memory no Snello code runs on. A method the language predeclares, as `Copy`, `Extend` or `Index`, is written by the backend into the code it emits, as an instruction, an intrinsic or a loop, never as a function added to the runtime. What the library needs and Snello cannot yet say is a language feature, proposed to the owner and designed before it is built, never a C helper: a library a Snello programmer could not have written proves nothing about the language. C written before the rule stays C, and no package logic is added to it: new C is the runtime proper or a native of one call, nothing else. `_docs/design/05-standard-library.md`, "How the library is built", states the rule and lists that C.
- **Design before code.** A new construct goes into the syntax conventions and an example before it goes into the parser.
- **Tests with every slice.** Table tests, error tests, and the examples sweep, using only the standard `testing` package.
- **The book grows with the code.** `_docs/book/` is the language book for users. A slice that implements or decides a language feature writes or updates the chapter that owns it in the same change, and keeps the chapter true to the code. The book's `README.md` lists the chapters.
- **Do not commit or push.** The owner commits. Leave the working tree clean of temporary files.
- **Conventional Commits.** A commit message and a pull request's title are `type(scope)!: subject`, the type one of `feat`, `fix`, `docs`, `test`, `ci`, `chore`, `refactor`, `perf` or `revert`, the scope optional, the subject in lower case with no period, the body after a blank line saying what changed and why. `.github/workflows/commitlint.yml` checks every commit and `pr-title-checker.yml` every title, as GoAkt's do, since a squash merge makes the title the commit on main.
- **No AI authorship.** Do not credit an AI tool, model, or bot as an author anywhere in a contribution. This includes `Co-Authored-By` commit trailers (e.g. `Co-Authored-By: Claude ...`), "Generated with ..." footers in PR descriptions, and any other attribution to an AI tool in commits, PR descriptions, issues, code, or comments. If your tooling adds such lines by default, remove them before committing and before opening the PR. The human who submits the PR is its sole author and must be able to explain and defend every line of it in review. PRs that credit an AI tool as an author will not be reviewed until the attribution is removed.

## Planning

The work is planned on GitHub, not in the repository. A [milestone](https://github.com/snello-lang/snello/milestones) is a stage of the roadmap. The pinned [Roadmap](https://github.com/snello-lang/snello/issues/122) issue lists every open issue in the order it is to be done: the next task is its first unchecked one, and a new issue is added to it in its place. An issue is one task, the size of one pull request, written in one shape: a **Description**, the **Acceptance criteria** and the **Verification** as checklists, then the **Dependencies**, the **Files** and the **Scope** (S, M or L). Each issue carries one or more area labels: `compiler/runtime` for the compiler, its emitter, the C runtime and the toolchain, `corelibs` for the standard library under `std/`, and `lib` for the libraries that ship outside the compiler under `lib/`. Check a box only after running its verification step; a pull request closes its issue. A new task is a new issue in the same shape, in its milestone.

- **Vertical slices.** Every task ends with a command that does something visible on a real file, not with a layer that cannot be run.
- **Negative tests are first-class.** A checker change comes with the programs it must refuse, each with its expected message, in the style of the Go compiler's errorcheck tests.

### Definition of done, for every task

- `gofmt -l .` prints nothing; `go vet ./...` and `go test ./...` are clean.
- Every new file of code or of the build carries the license header: `.go`, `.snello`, `.c`, `.h`, `.sh`, `.py`, `.js`, `.css`, `.html`, a `Dockerfile` and the `Makefile`.
- A package that processes source has a benchmark over the examples, and the task's commit records the allocations-per-operation figure if it changed.
- The design documents and the book are updated in the same change when the task changes what they describe.
- The issue's own verification steps have been run.

## Constraints that need a human to change

- **Zero dependencies.** The compiler imports only the standard library.
- **No garbage collector**, anywhere. Snello programs are native binaries: the code the compiler emits and its runtime own every allocation, and nothing may rely on a collector. Go is the language the compiler is written in, nothing more.
- **Simplicity.** Snello is as simple as Go: as small a language, and every construct readable by a Go developer without a glossary. Go's simplicity is the bar; Go's approach is never the method: a construct earns its place by what Snello needs, and being in Go is no reason to add a feature, solve a problem Go's way, or keep a flaw. The list of things deliberately left out is in the design document under "What Snello leaves out"; do not add any of them back.
- **The examples are the acceptance suite.** Every change keeps all twenty processing, and each one with an expected output running. Changing an example to make a change pass requires changing the design document in the same change.
- **License header** on every file of code or of the build, scripts, Dockerfiles and the Makefile included, in the forms shown in `CODING_STANDARDS.md`.
- **Markdown is not hard-wrapped.** One line per paragraph; never reflow prose to a column width.
- **Snello code in Markdown is fenced as `go`.** GitHub does not know Snello, and Go's highlighting fits its syntax.

## Commands

```
go build ./...        # must be clean
go vet ./...          # must be clean
gofmt -l .            # must print nothing
go test ./...         # must pass
make fmt              # snello fmt over the Snello files, gofmt over the Go files, clang-format over the C and black over the Python, before every commit
make doc              # what snello doc prints, each form and flag once, from build/doc.sh
make doc-serve        # snello doc -http, the pages at http://localhost:6060/ until stopped; in the image, published on the host's loopback address alone
make distros          # a developer's first five minutes on Debian, Ubuntu, Fedora and Arch, in images of their own: snello doctor, then new, run and test with clang, and the install line without it; needs Docker and Go on the host
go run ./cmd/snello lex FILE     # print the token stream of a Snello file
go run ./cmd/snello parse FILE   # print the syntax tree, with its comments
go run ./cmd/snello check FILE   # report what the checker finds; silent when the file is correct
go run ./cmd/snello fmt FILE|DIR # lay out Snello files in place; -l lists the files that would change, -d prints the diff
go run ./cmd/snello env          # what a build reads here, each setting with its value and where it comes from
go run ./cmd/snello build FILE   # build a native binary in the current directory through LLVM; needs clang on the PATH, or CLANG set, and for -debug cc, clang on Windows, or CC set
go run ./cmd/snello build DIR    # the same for a program of every .snello file in a directory, named after it
go run ./cmd/snello emit FILE    # print the IR module that build compiles
go run ./cmd/snello lsp          # the language server, which an editor starts and talks to over standard input and output
go run ./cmd/snello build -target linux/arm64 FILE   # build for another platform: lld and the target's system files, a sysroot SNELLO_SYSROOT_<system>_<processor> names, Linux's off Linux (build/sysroot.sh writes one) and Windows' off Windows (xwin splat writes one); _docs/book/32-the-snello-command.md lists the variables
```

## Layout

| Path | Contents |
|---|---|
| `_docs/design/` | Design documents, numbered |
| `_docs/book/` | The language book, written chapter by chapter as features land |
| `examples/` | The programs a reader starts from, one folder each: `hello/`, the twenty design programs, with Go versions beside the first two in `tree/` and `pipeline/`, and two programs of several packages, `packaged/` with a package's tests and `bound/` binding C; each with what it prints beside it, `name.out`, and the files it reads in `name.files/`; `suite_test.go` builds and runs every one that has an `.out` and names the rest as pending |
| `compiler/` | The compiler, written in Go, one package per pass; nothing under it ships inside a Snello program, which carries only `runtime/` and `std/` |
| `compiler/token/` | Token kinds and positions, modeled on `go/token`; a `FileSet` gives every file of a load, the program's and its imports', distinct positions |
| `compiler/scanner/` | The lexer, modeled on `go/scanner` |
| `compiler/ast/` | The syntax tree, modeled on `go/ast`; `encode.go` writes a tree to bytes and `decode.go` reads it back, for the bodies a package's export data carries |
| `compiler/parser/` | The parser, modeled on `go/parser` |
| `compiler/diff/` | The shortest edit script between two lists of lines, Myers' algorithm in linear space, for `snello fmt -d` and the language server's formatting |
| `compiler/format/` | The formatter `snello fmt` runs: a printer over the syntax tree that walks the source's tokens beside it, placing each comment and keeping each line break the author wrote (`printer.go`, `nodes.go`), the imports grouped (`imports.go`), and the check that the formatted text parses back to the same tree and comments (`compare.go`) |
| `compiler/types/` | Types, objects, scopes and the checker, modeled on `go/types`; `format.go` is the grammar of `fmt`'s formats, which the checker checks and the emitter lowers; `flow.go` the graph of each body the borrow pass decides liveness on; `export.go` and `exportread.go` a checked package written as export data and read back, which a build reads in place of a standard package's files; `init.go` how each package variable gets its value, which every module that names it reads alike; `testdata/errors/` the programs the checker must refuse, one per rule with its message |
| `compiler/toolchain/` | What a build needs from the system, each tried as a build uses it: clang reading the IR the emitter writes, a link with link-time optimization, the C compiler, the command on the path; the install command for the system it runs on; a build finds its compilers through it and `snello doctor` runs every check |
| `compiler/platform/` | The systems and processors Snello builds for, `Target`, its triple and its sysroot's variable, `Parse` for `-target`, and the rule that reads a file's name for the platform it is for, `poll_linux.snello`, modeled on Go's `internal/platform` and go/build |
| `compiler/version/` | The version of Snello this compiler is, `Current`, and the first release, `First`; reads and orders Semantic Versioning 2.0 versions, for the module file's `snello` line |
| `compiler/importer/` | Loads the packages a program imports, modeled on `go/importer`: a standard package from the embedded library, or for a build from the export data kept of it (`exports.go`), a package of the program's own from the directory its path names under the root `snello.mod` marks, or under a `require` line (`mod.go`), a module required by version fetched by `git` into the module cache and hashed (`modcache.go`), one version of each repository selected and `snello.lock` written and checked (`versions.go`), the module file's require lines changed for the dependency commands (`requires.go`), the main package of a file or a directory for the driver and the tests (`program.go`), and a module's packages and every platform's files of one (`packages.go`); its tests check every standard package compiles and keep `std/builtin/` in step with the checker |
| `compiler/lower/` | The rules the emitter writes by: what it takes in, the names of the symbols, the library functions the compiler writes |
| `compiler/native/` | The native half of a build: the runtime's compile and its cache, ThinLTO's link, its cache and the optimizer's objects for each linker, the compiles of each module the build runs itself with LLVM's linkers (`linker.go`), the header a package that binds C is given, declaring each bound function, and that C's compile, the target's checks and flags, the link and the debug bundle |
| `compiler/stack/` | The bound of each task's stack, read from the linked Mach-O, ELF or PE binary by the system's disassembler after the build links it, and written into the variable of the task's bound, beside the task's function and found by its name, for the runtime to give the task a small stack, a macOS binary's ad-hoc signature hashed again in Go after the patch (`sign.go`); `testdata/libc.c` measures the stack each C library function the runtime calls uses, and `testdata/libc_windows.c` each function of Windows' system libraries and C runtime, which the package's allowances are held to |
| `compiler/natvis/` | The visualizers Windows' debuggers show a program's values by, written from a debug build's own types into the PDB |
| `compiler/trace/` | The table of a panic's trace: read from the debugging information of the native code a program is linked from, or on Windows of a first link's image, written as a Mach-O, ELF or COFF object for the final link, and its anchors patched into the binary |
| `compiler/llvm/` | The emitter: the checked program as LLVM IR over the C runtime, compiled by clang: one module, or for a build the program's and one for each standard package, which `BuildProgram` compiles once for each compiler and keeps in the cache with its declarations and the packages it names, linking those the program's code calls; `StdExports` is where a build keeps the packages' export data |
| `compiler/internal/backendtest/` | The programs the compiler's tests build and run, with what each must give; `testdata/` the programs of one file that exercise a feature each, with what each prints beside it |
| `runtime/` | The C runtime every Snello program links against, under `c/`, one file a part: `snello.c` the core, a program's start and end, panics and what more than one file uses, which `internal.h` declares for the runtime alone; `slice.c`, `sort.c` (driftsort), `string.c`, `map.c`, `chan.c` and `sync.c` the values, channels and locks; `rune.c` the bindings of the unicode packages, the one-call lookups `unicode/norm` and `unicode/segment` read among them; `os.c`, `print.c`, `rand.c` and `testing.c` the runtime's half of those packages, `math.c` the system's math library, one call for each function, `time.c` the clocks and `Sleep`; `alloc.c` the allocator, `unicode.c` the tables of Unicode's properties, case, categories, scripts, normalization and the break properties among them, that `mkunicode.go` writes from Unicode's data files, beside `mkpow10.go` and `mkziggurat.go`, which write the tables of `strconv` and `math/rand` into the library, `sched.c` the scheduler, its preemption included, `scope.c` the scopes cancellation and deadlines belong to, `timer.c` the timers, `net.c` the poller and sockets, `lookup.c` the addresses and the names they look up, on threads of its own, `process.c` the signals and the programs a program runs, with the Windows child in `process_windows.c`, `trace.c` the trace a panic prints and `tracetable.c` its tables for a program that carries none, `debug.c` the checking build; `system.h` the system's threads, locks, conditions and one-time setup, inlined to the POSIX calls on Linux and macOS and to Windows' own primitives on Windows; `os_windows.c` the `os` package's calls on Windows, in place of `os.c`'s; embedded by the package, which `compiler/native` compiles, the files in parallel |
| `release/` | The release's own tooling, apart from the development image and the Makefile, with `README.md`, the procedure step by step and why each step: `build.sh` builds the six platforms' archives and their checksums into `dist/`, the same bytes wherever it runs; `smoke.sh` runs a developer's first five minutes from an archive on the path, which the release workflow runs on each platform before publishing; `prepare.sh` writes a version, its changelog file under `changelogs/` from the commits since the last release through `changelog.sh`, and its line in the index `CHANGELOG.md`, for the pull request that prepares a release, `make release-prepare VERSION=X.Y.Z`; `dry-run.sh` builds the archives and smoke-tests this machine's, `make release-dry-run`; `archive/` is the Go program that writes an archive, the same bytes wherever it runs; `install.sh` and `install.ps1` are the one-line install a developer runs, served from main |
| `build/sysroot.sh` | Writes a Linux target's system files, a sysroot, from Debian's image under Docker, for a build for Linux on another system |
| `build/distros/` | An image of each Linux distribution `snello doctor` names a fix for, bare and with clang, and `check.sh`, which `build/distros.sh` and `make distros` run in each |
| `internal/measure/` | Runs a program for a test and reports how long it ran and its own peak memory, through a small C measurer that forks and execs it on Linux and macOS, since Linux folds a Go parent's peak into a child it starts, and on Windows through a handle opened as the program starts, read for its peak working set; the churn tests and the benchmarks read peaks through it |
| `internal/testproc/` | Starts the programs a test runs so that none outlives the test binary, ended however it ends, a timeout, a crash or a kill: on Linux and macOS they join a process group a guard process leads, which kills the group once the binary is gone; on Windows the binary is in a job that kills its processes when it ends. Every test that runs a program starts it through `testproc.Command` |
| `bench/` | The benchmark programs in Snello and Go behind the design document's performance table, each built as `snello build` builds it, timed by `SNELLO_BENCH=1 go test ./bench -run TestBenchmarks -v` |
| `.github/workflows/` | `commitlint.yml` and `pr-title-checker.yml` hold commit messages and pull request titles to Conventional Commits; `release.yml` builds the six archives twice on a tag a maintainer pushes, holds them equal, smoke-tests each on its platform, signs, attests and publishes them with an SBOM for each attested to its archive, and started by hand is a dry run that publishes nothing; `../renovate.json` tells Renovate how to keep the pinned actions, the image's base and Go current; `test.yml`, when code changed, which its first job decides from the files a change touched, checks gofmt and vet; runs `go test ./...`, `make test` and `make check` in the development image on the x86-64 and arm64 Linux runners, the three natively on the arm64 macOS runner and the x86-64 Windows runner, and, without blocking a change, on the Intel macOS runner and the arm64 Windows runner, with `make` under Git's Bash on Windows, and `make distros` on both Linux runners; and times the benchmarks on the two Linux runners into the job's summary, on every pull request and never on a push to main, which takes changes through a pull request held up to date with it; the README's badge is its status |
| `std/` | The standard library, written in Snello, one directory per package, embedded in the compiler by `std.go`, the only Go in it; `builtin/` documents the predeclared names and is never imported |
| `cmd/snello/` | The command-line driver; `deps.go` is the dependency commands, `add`, `remove`, `update`, `deps` and `fetch`, `lsp.go` the language server, `snello lsp`, and `heap.go` the heap a command starts with, so that a build, a process of a fraction of a second, does not spend it collecting |
| `lsp/` | The language server: `jsonrpc/` the framing of the protocol's messages, `protocol/` the protocol's types the server uses, `server/` the documents, the checks through the compiler's own loader and checker, the diagnostics, hover and definition, symbols, references and rename, completion, the runnables and the formatting |
| `_docs/brand/` | Logo and palette |

## When the design and the code disagree

The design document wins until the owner says otherwise. Report the disagreement; do not silently change either side.
