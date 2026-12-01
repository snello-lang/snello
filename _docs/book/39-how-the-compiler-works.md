# 39. How the compiler works

`snello` is one program, written in Go, and it carries inside it everything a build needs but the system's compilers, clang and the C compiler: the standard library's source and the C runtime every program links against. A build is a short sequence of steps, each a package of the compiler, and this chapter walks them in order: what each takes, what it decides and what it hands on. The design notes under `_docs/design/` hold the reasons behind each decision; this chapter is the map.

## The pipeline

```mermaid
flowchart LR
    src[".snello files<br/>and snello.mod"] --> load["importer<br/>loads the packages"]
    load --> scan["scanner<br/>tokens"] --> parse["parser<br/>syntax tree"] --> check["checker<br/>types, moves, borrows, Send"]
    check --> ir["emitter<br/>LLVM IR: the program's module"] --> clang["clang<br/>-O2 in a release build"]
    clang --> link["link<br/>LTO in a release build"]
    rt["runtime objects,<br/>from the cache"] --> link
    std["standard packages:<br/>export data and objects,<br/>from the cache"] --> check
    std --> link
    link --> trace["trace table<br/>written in"] --> bounds["stack bounds<br/>written in"] --> bin["the binary"]
```

Nothing in the pipeline is a daemon or a server: `snello build` runs the steps once, left to right, and exits. The packages of the compiler mirror the Go toolchain's: `token`, `scanner`, `ast` and `parser` follow `go/token`, `go/scanner`, `go/ast` and `go/parser`, and the checker follows `go/types`, so a reader who knows how Go compiles Go knows where to look.

## Loading a program

The importer finds the program's files and every package they import. A program is a file or a directory; the nearest `snello.mod` above it marks the module's root, and an import path names a directory under that root, a package the compiler ships, or a module a `require` line names, fetched by version into the module cache (chapter 35). The standard library is embedded in the compiler: `std/` is read from inside the binary, so a build needs no installation beside `snello` itself; only the library's own tests, run from a checkout, read it from disk. A file's name chooses its platform, as `poll_linux.snello` is built for Linux alone (chapter 34), and the loader keeps the files that match the target.

Each package's files are scanned and parsed into a syntax tree, then checked as one package; a package imported is loaded and checked before the package that imports it, so that every name an import brings is known with its type. `fmt` is loaded into every program whether or not a file imports it, since the code the emitter writes for printing a value calls fmt's own functions for a verb's character, cut and padding; `strconv` is loaded into a package that prints a number or quotes, whose text and quoting are strconv's, and into no other, so that a program printing only text does not check it. The loader's result is the program: its files, their trees, and the checker's tables.

A build does not check the standard library each time. The first build that loads a standard package checks it from its files and writes what the check made of it, its **export data**, into `packages/` in the cache directory: every declaration, the bodies of its generic functions and of its traits' default methods with the checker's records of them, and the few facts a program's code needs of the rest, which functions the runtime defines and how each package variable gets its value. Every build after reads that file in place of the package's files, into the same types and objects the checker makes, so the program is checked against the library exactly as before, at a fraction of the cost: a program of `fmt`, `strings`, `slices` and `strconv` loads and checks in under two milliseconds where checking them from their files took fourteen. An entry is named by the compiler's own build, the platform and the package's path, and holds a hash of its contents that every read checks, so that a damaged file is made again and never trusted. The commands that show the library's source, `snello doc`, the language server and a test of a standard package itself, read its files as before.

## The checker

The checker decides everything about meaning before any code is written: every expression's type, every move, every borrow, every value that crosses a task. It walks a package's files a phase at a time, so that a declaration in one file is known to every other before any body is entered.

```mermaid
flowchart TD
    a["imports and declared names<br/>of every file"] --> b["trait lists, then types<br/>and their cycles"] --> c["constants and<br/>default field values"] --> d["signatures, impl lists,<br/>attributes"] --> e["initializers of variables"] --> f["bodies, one walk each"]
    f --> g["types of expressions,<br/>inference of type arguments"]
    g --> h["lowering: each body as the<br/>program evaluates it"]
    h --> i["moves and borrows: decided<br/>on the body's form and its flow graph"]
    i --> j["after every body: what each<br/>function keeps, and the<br/>cycles among calls"]
```

Inside a body the typing walk decides types, and then the body is lowered to a form: a list of instructions in the order the program evaluates them, reads, moves, borrows, calls, stores and drops, in blocks joined by the edges control can take (`16-ownership-on-a-lowered-form.md`). The move pass runs over the form and keeps the set of places moved at each point, joining the paths where they meet, so that a value moved in one arm of an `if` is gone after it, and one moved inside a loop is gone on its next pass (chapter 5). The borrow pass records every borrow and every use from the form's instructions on the body's flow graph and decides where each borrow is live by three passes over the graph, which is how a program never writes a lifetime (chapter 6, and `10-borrow-checking.md` for the algorithm). What a value lends, the places and the temporaries a borrow in it is of, is followed back through the instructions that make the value, so the check of what a `return` lets out and the rule that no borrow of a temporary outlives its statement see a literal, a call, an `if` or a tuple the same way, whatever the expression's shape. The form also says what each closure captures, by copy, by move or as a borrow of one kind or the other (chapter 6), and which places move, for the emitter. Running the passes on the form rather than on the syntax tree is what lets a compound assignment, a call's arguments or an `if` used as a value be checked in the order they run; a body that does not type is not checked by them, since what they would say follows from the typing's refusal. Once every body is walked, the keeping pass finds the parameters each function lets outlive the call, by storing, returning or sending them, since a function keeps what the functions it calls keep. `Send` is a property of a type, computed from its structure where a value crosses a task and never declared (chapter 10). Generic uses are inferred from their arguments and each instance is recorded (chapter 12); the type arguments of every generic call go into the checker's tables, since the emitter writes one copy per instance.

What leaves the checker is a set of tables keyed by the syntax tree's nodes: the type of each expression, the moves, the captures and whether each is a copy, the instances of generics, and for each function what it keeps. The emitter reads those tables and decides nothing about ownership itself; that is the contract `07-lowering.md` records.

## The emitter

The compiler builds through LLVM alone. The emitter, `compiler/llvm`, turns the checked program into an LLVM IR module and hands it to clang, which reads IR into the same optimizer that compiles the runtime, so the two are optimized as one. A build's module holds the program's own code and the instances of the generic functions it uses, the library's among them; each standard package's other code is a module of its own, written and compiled once and kept (below). It walks the syntax tree directly, with no intermediate form of its own between the tree and the text: every decision such a form would carry is a rule over the checker's tables, and those rules live in `compiler/lower`. The checker's form is the one statement of the order a statement runs in; whether the emitter reads it from there is a later stage (`07-lowering.md`).

What the emitter decides is the shape of every value in memory, the order of evaluation, where each value is released, and how a panic finds the values still to release. Every function it writes goes in one text section of the program's own, the only code the scheduler takes a task off its worker in (chapter 10): the C library and a package's C side are outside it and are never interrupted. A generic function is written once per instance, from a worklist that ends when no new instance is asked for; a trait's default method is one such instance per implementing type. A library function the runtime provides is declared without a body in `std/` and written as a call into the runtime, under names the emitter takes from `lower`, since the runtime declares some of them.

## From text to a binary

```mermaid
flowchart TD
    mod["the IR module"] --> obj["the program's object"]
    pkgs["standard packages' objects,<br/>compiled once, kept in SNELLO_CACHE:<br/>those the program's code calls"] --> first
    cache["the runtime's sources,<br/>embedded"] --> rtobj["runtime objects, compiled once<br/>per compiler and flags,<br/>kept in SNELLO_CACHE"]
    bind["the C side of a package<br/>that binds C"] --> bobj["its objects"]
    obj --> first["first link, with LTO:<br/>one optimized image"]
    rtobj --> first
    bobj --> first
    first --> table["the trace table, read from the<br/>object the optimizer kept"]
    table --> final["final link, with the table"]
    final --> patch["each anchor's address and<br/>each task's stack bound<br/>written into the binary"]
    patch --> bin["the binary"]
```

The runtime is compiled once for each compiler and set of flags and kept in a cache, as Go keeps its build cache: an entry is named by a hash of the runtime's sources and headers, the compiler and the flags, and a build that finds the system headers changed makes the entry anew. A build therefore compiles only the program and links the runtime's objects, which is why the second build on a machine is fast and the first is not.

A build writes one module, the program's, and links it with an object for each standard package its code calls. A package's object holds every function of the package that is not generic, compiled once for each compiler, platform and kind of build and kept in `packages/` beside its export data, so that an edit of the program compiles the program's module alone. The build links the packages the program's code names and the ones those name in turn, as a linker takes from an archive the members that resolve a symbol: a program that only prints a string links no package's object at all, and what a linked package holds that nothing reaches is left out by the link. Each package's object drops its own variables when the program ends, through a function `main` calls for each package linked. A release build links with link-time optimization: the modules and the runtime are compiled to IR and optimized together, so a runtime function a program calls in a loop is written into it in place of the call. The optimization is ThinLTO, which optimizes each module apart with the functions it inlines imported from the others, and keeps what it made of each in a cache, `lto/` in the cache directory, so that a build after an edit optimizes again only the program's module; with LLVM's linkers the compiler runs those per-module compiles itself and keeps their objects, and where clang and the linker come from different LLVM releases a Windows link optimizes all of it as one (`_docs/design/18-fast-builds.md`). Such a build links twice. The first link runs the optimizer and keeps the objects it wrote, one for each module on Linux and macOS, with their functions and their lines; on Windows the first link's image is read instead. From that the compiler writes the trace table, the one a panic walks to print its frames by name and line (chapter 17), and the final link joins the table in, on Linux stripping the debugging sections a release build has no more use for. Then two things are written into the finished binary in place: each anchor's address for the trace, found by its symbol, and the bound of each task's stack. A debug build links once, its objects native already, each with its line tables, and the table is read from them.

The stack bound is the one analysis that reads the binary rather than the source. After the link, `compiler/stack` reads every function as the system's disassembler prints it, its frame from the instructions that move the stack pointer and the calls it makes, and walks from the runtime's task entry to the deepest path of each spawn, so that most tasks run on a few kilobytes packed beside others and a spawn makes no system call (chapter 10). Whatever it does not understand makes the task unbounded, never smaller, and a failure of the analysis leaves every task on a large guarded stack and never fails a build.

## Debug and release

`snello build -debug` builds the same program for a debugger and for checking:

| | Release | Debug |
|---|---|---|
| The program's functions | optimized, inlined into one another and the runtime | left as written, `optnone`, one frame per function |
| The runtime | optimized with the program, LTO | compiled with its checks, `SN_DEBUG`: the allocator poisons and counts every block, a small stack is checked against its bound as its task ends, a wake that reaches an ended task stops the program |
| At the end | nothing | the blocks still held are reported, chapter 10 |
| Debugging information | none in the binary: the line tables are read for the trace table and left out | full, with the types; `dsymutil` on macOS, visualizers on Windows |
| A panic's trace | the frames the optimizer kept | every frame as written, since the passes that merge or split code are off |

Chapter 32 lists the variables that change where a build reads from.

## The commands

The commands that run the pipeline: `snello build` runs it whole; `snello run` builds and runs; `snello debug` builds for a debugger and starts one; `snello test` generates a main that runs the package's tests and builds that (chapter 16); `snello check` stops after the checker and reports what it found; `snello emit` prints the IR module a build would compile; `snello lex` and `snello parse` print the tokens and the tree. `snello env` prints what a build reads and where each setting comes from, and `snello doctor` tries each piece of the toolchain as a build uses it. `-target SYSTEM/PROCESSOR` builds for another platform with that platform's system files (chapter 34). Chapter 32 has every command.

## For maintainers

The packages, each with its counterpart in Go's toolchain where it has one:

| Package | What it does | Modeled on |
|---|---|---|
| `compiler/token` | token kinds and positions; a position is a byte offset, resolved to a line only when printed, and every file of one load has positions of its own | `go/token` |
| `compiler/scanner` | the lexer, with Go's semicolon insertion | `go/scanner` |
| `compiler/ast` | the syntax tree, and its writing to bytes and reading back for a package's export data (`encode.go`, `decode.go`) | `go/ast` |
| `compiler/parser` | the parser | `go/parser` |
| `compiler/diff` | the shortest edit script between two lists of lines, for `snello fmt -d` and the language server's formatting | |
| `compiler/format` | the formatter `snello fmt` runs: the tree printed beside the source's tokens, the imports grouped, and the formatted text parsed back and compared before it is written | `go/printer`, `go/format` |
| `compiler/types` | the checker: types, inference, moves, borrows on the flow graph, keeping, closures, `Send`, `fmt` formats; a checked package written as export data and read back (`export.go`, `exportread.go`) | `go/types` |
| `compiler/importer` | loads packages: the embedded library, from its files or from the export data a build keeps of it, the module's directories, modules by version, the lock file | `go/importer` |
| `compiler/platform` | the systems and processors, `-target`, the rule that reads a file's name for its platform | Go's `internal/platform` |
| `compiler/version` | the compiler's version and the module file's `snello` line | |
| `compiler/lower` | the rules the emitter writes by: names, what a value needs when dropped, the library functions, the instances | |
| `compiler/llvm` | the emitter: the program's module and a module of each standard package, which clang compiles, the packages' once; the build, which keeps their objects and export data and links those the program's code calls | |
| `compiler/native` | the native side of a build: the runtime's compile and cache, the header a package that binds C is given, the link and the debug bundle | |
| `compiler/stack` | the bound of each task's stack, read from the linked binary | |
| `compiler/trace` | the trace table of a panic, read from the debugging information and written as an object | |
| `compiler/natvis` | the visualizers a Windows debugger shows a debug build's values by | |
| `compiler/internal/backendtest` | the programs the compiler's tests build and run, with what each must give | |
| `compiler/testrun` | the generated main of `snello test` and the runner's output | |
| `compiler/toolchain` | what a build needs from the system, each tried as a build uses it | |
| `runtime/c` | the C runtime: the scheduler, channels, locks, timers, sockets, the allocator, panics | Go's runtime, in C |
| `std` | the standard library, in Snello, embedded | |
| `cmd/snello` | the command | |
| `internal/measure` | runs a program for a test and reports its time and peak memory | |
| `lsp/jsonrpc` | the framing of the language server's messages | |
| `lsp/protocol` | the Language Server Protocol's types the server uses | |
| `lsp/server` | the language server: documents, checks through the importer and the checker, diagnostics, hover and definition, symbols, references and rename (chapter 40) | |

Three tests hold the whole to one behaviour. The programs under `compiler/internal/backendtest/testdata/`, and the list beside them in Go, are built and run in release and debug, and each must print what the list or its `.out` file says, the same for both builds, so that a rule the emitter breaks fails before it is merged; the programs under `examples/`, each with its expected output beside it, are the acceptance suite, every change keeping all of them running; and every package of the standard library is compiled by the importer's tests, so that a change to the checker that refuses a library's program fails there. A change to what the emitter decides is written into `07-lowering.md` in the same change, since that note is the record the emitter is written against.
