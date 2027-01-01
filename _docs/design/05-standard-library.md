# The standard library

Status: decided. This note says what the Snello standard library is: which names the language itself knows, where every other name comes from, how the library is built, the rules every library signature follows, and, package by package, what each package holds, why it is shaped so, and what it measured. It exists because the twenty example programs use library names that no other document defines, and the checker needs the answers. A decision with no precedent to follow gives its reason in place; everything else follows a precedent named in place.

The note has four parts:

- **Principles**: the precedents, what joins the library and what stays out, how names map from Go's, the signature rules, the call-site rule, the shapes the borrow checker gives an API, and how a package is measured.
- **How the library is built**: Snello source, the natives and the rule that keeps C out, the compiler's own functions, and `io.Error`.
- **What the language predeclares**: the names every file sees without an import, and the methods on the built-in types.
- **The packages**: one section per package, grouped by subject, each with its API, its design, its references and its measurements.

## Principles

### The precedents

Three languages define the space, and Snello follows Go wherever Go has an answer, as the syntax conventions require.

- **Go** keeps the language's own vocabulary to a few dozen predeclared identifiers, `len`, `make`, `append`, `error` and the basic types, and puts everything else in packages that must be imported. There is no prelude.
- **Rust** makes `Option` and `Result` library types but imports them through a prelude, and the `?` operator is language syntax that knows them.
- **Swift** does the same with less ceremony: `T?` is sugar for a library enum, and the standard library is imported implicitly.

Snello takes Go's shape, a short predeclared list and no prelude, with Swift's sugar for the option type, which the syntax conventions already fixed as `T?`.

### No prelude: everything else is imported

Go's rule, and the rule the design's "what Snello leaves out" table implies, since a prelude is an implicit. Every type and function not predeclared lives in a package and is named through it: `arena.Index<Node>`, `sync.Arc<T>`.

- The tree, cache-server, worker-pool and LRU examples name `arena.Arena`, `arena.Index` and `sync.Arc` through their packages; no example uses a library name without an import.
- `net/http` and `db` in the HTTP example and `regexp` in the grep are not part of the library and never join it (below); `json` joined as `encoding/json`, and `net` in the state machine is.

### What joins and what stays out

The library is small on purpose and stays so: the goal decided is a lean core that is rock solid, with every other library built outside the compiler on that core, as Rust's crates are built on its `std`.

- **The rule is Rust's.** A package joins the standard library when the language or the runtime needs it, `fmt`, `io`, `os`, `sync`, `time`, `net`, the collections, `arena` and `rc`, or when every program would otherwise write it, `strings`, `strconv`, `sort`, `heap`, `bufio`, `bytes`, `path`, `math`.
- **A package that speaks a protocol or talks to a service stays out**, so `regexp`, `db` and `net/http` never join, where Go ships the first and the last.
- **A format joins only when it is the language's own business or the bytes every format is read through.** `encoding/json` joined, since reflection at compile time (`11-reflection-at-compile-time.md`) needed a library that proves it, with no code written per type, and JSON is what every service speaks. `encoding/hex`, `encoding/base64` and `encoding/binary` join as the byte order and the two text forms of bytes that every format is read and written through. CSV, XML, YAML and the rest stay out.
- **The hashes of cryptography stay out**, `crypto/sha256` and its kin, which are a subject of their own, held to their test vectors and to constant time, in `x/crypto`.
- **A package that stays in is held to the industry's reference implementation** and measured against Go's and Rust's before it is done, as every package section below records.
- **What makes the rule honest** is that a library outside the compiler can be written at all, which needs packages of the program's own and a way to bind C, the subject of `08-packages.md`. `regexp` is to be written in `x`, the project's libraries outside the standard library, as the proof, and any gap it meets is a gap in the core, not a reason to move it in.

**Complete per subject.** A package that is in covers its subject whole, held to the reference implementation and measured against Go's and Rust's. A survey of every package against Go's standard library and Rust's `std` found subjects left half done, and each package section below records how its subject was finished, with its references. Where a package left something out by name, the decision is reopened there by name, and where it is not reopened, it stands. Each subject lands with its package section extended, its chapter in the book and its measurement.

**Fourteen packages join** beyond the first library, each because every program of its kind would otherwise write it, or because a library built on the core needs it: `slices`, `maps`, `btree`, `cli`, `hash/crc32` and `hash/fnv`, `hash/maphash`, `crypto/rand`, `crypto/subtle`, `crypto/secret`, `encoding/hex`, `encoding/base64` and `encoding/binary`, and `simd`. Each has its section below, marked when it is not built yet.

**Left out, each by name:**

- `log`: its line is `fmt.Fprintln(os.Stderr(), time.Now(), ...)`, one line over `fmt`, which the `iter` package's one-line rule keeps out, and a logger with levels, prefixes and sinks is a library's in `x`, as Rust keeps its `log` out of `std`.
- `io/fs`, an abstract file system, waits for a second implementation to abstract over.
- `net/http`, `net/url`, `mime` and `html` speak the web's protocols and formats, and are libraries in `x`, by the rule above.
- CSV, XML, YAML and every other format but JSON and the byte encodings are libraries in `x`, by the rule for formats above.
- The hashes of cryptography, `crypto/sha256` and its kin, are a subject of their own, held to constant time and their test vectors, in `x/crypto`; the checksums `hash/fnv` and `hash/crc32` and the secure random bytes of `crypto/rand` are in.
- `os/user`, `text/tabwriter`, `container/list` and `container/ring` are rarely needed: a linked list is beaten by a slice or `deque` for nearly every use, and a ring buffer is `deque`.

### Go's package map, Snello's signatures

Package names and layout are Go's, so a Go developer knows where to look. Inside a package the rule is: **the same name when the meaning is the same, a new name when ownership changes the meaning.**

- `strings.Repeat` is the same function in both languages. `os.ReadFile` is not: Go's returns a byte slice and a nullable error, Snello's returns `Result<string, io.Error>`, so it is `os.ReadToString`. Kotlin treats Java's library the same way: the same names where nothing changed, new ones where null safety did.
- Two string methods keep a Go name for a different meaning, recorded here so that the difference is known (found by the review of the standard library): `s.Trim()` is Go's `strings.TrimSpace`, not its `strings.Trim`, which takes the bytes to cut; and `s.Lines()` drops each newline, where Go 1.24's `strings.Lines` keeps it. Renaming them, to `TrimSpace` and to a name of their own, is not decided; until then the book and `std/builtin` say so beside each.
- **Go is a map, not a specification.** Snello is a language setting its own course, so no package pins its output to Go's, a test's expected output is the language's own and reviewed as the book is, and conformance with Go holds only where a decision in this note says "as Go's"; a task proposing a Go twin for a package is refused on this sentence.
- Everything else in `strings` and the string methods reads text as Go does: case by Unicode's simple mapping and white space by Unicode's `White_Space` property, as Go's `unicode` package reads them, from tables `runtime/mkunicode.go` writes out of the Unicode Character Database itself, `UnicodeData.txt` and `PropList.txt` at the version it names, so Snello's Unicode follows the standard and not the toolchain that builds the compiler, a byte that is not UTF-8 as U+FFFD, and a search in time in proportion to the text.

### The signature rules

Every library function follows these, so a reader can predict a signature from a function's meaning. They are Rust's conventions in Snello's words, and they follow from `04-borrows-ref-and-mut.md`.

1. A parameter that is only read is `ref T`: `strings.Repeat(s ref string, n int) string?`, `fmt.Println(args ...ref any)`.
2. A parameter that is changed is `mut T`: `sort.Sort(xs mut []T)`, `fmt.Fprintln(w mut io.Writer, args ...ref any)`.
3. A parameter that is kept, stored or sent is taken by value, which moves it: `Push(v T)`, `arena.New(v T) Index<T>`, `sync.NewArc(v T) Arc<T>`.

Results are owned. `Copy` types are by value everywhere, and for them rule 1 reads as plain pass-by-value, as in Go.

### The call-site rule

Rule 1 forces one language decision. The borrows note said a borrow at a call site is written with the keyword, `strings.Fields(ref job.text)`, and every print call in the examples passes owned values without it: `fmt.Println("error:", e)`. Under the written rule that call moves `e` into `Println`, which is not what anyone means.

**Decided: an owned value passed where a `ref T` parameter is expected is borrowed for the call**, exactly as a receiver already is: `x.Describe()` borrows `x` with no keyword.

- `mut` stays explicit at every call site, because a visible mutation is worth a word, as Go's `&x` and Swift's `&` are.
- Writing `ref` at the call site remains legal and means the same thing.
- With this rule the print calls are correct as written; the borrows note states the rule beside its call-site example.

### The shape of an API under the borrow checker

- **No function returns a `mut` piece of a slice.** The header `mut s[a:b]` points at is a slot of the function that makes it (`07-lowering.md`), so `return mut s[1:]` is refused, alone or in a tuple, an option or a struct. An API that hands out `mut` pieces gives each to a callback, `xs.EachChunk(n, func(c mut []T) { ... })`, or gives bounds the caller slices with. A `ref` piece is a copy of the header and may be returned, as `Chunks` returns them, and a `mut` element, `mut s[i]`, points into the elements and may be too.
- **A value holding a `mut` borrow carries it wherever it moves.** A reader wrapped by `LimitReader`, a collection walked by an adapter, a `PeekMut` guard: what the wrapper borrows is frozen from its making to its last use, so the book's examples make the wrapper where it is used.
- **A declared type is reached through a view.** A function over `ref string` or `ref []byte` takes `string(n)` of a declared string type, a free view, and a declared slice type as it is. A type that keeps a promise over its values keeps them in fields its package alone sees, since a value the program owns converts freely.
- **A slice of borrows is a borrow**, whoever writes it: the one a function returns, `Split`'s, `Fields`'s and `Collect`'s over borrowed items, and the one a program builds, `[]ref string{}`, each hold what their elements borrow, by the rules of `10-borrow-checking.md`, and the library has no privilege in it. `Collect` over a lending iterator gives such a slice, used while the source lives.

### How a package is measured

The numbers the package sections carry were taken on one machine unless they say otherwise: a MacBook Pro with an Apple M1 (four performance and four efficiency cores, 16 GB) under macOS 27, with Apple clang 21 and Go 1.27, each from three runs back to back on the machine otherwise idle; a number from another machine is named as such. Where a section names macOS 27.2.1 and Go 1.27.4, those are the exact versions of that machine.

## How the library is built

### Snello source, embedded in the compiler

- **One directory per import path.** The library is Snello source under `std/`, one directory per import path holding one file named after the package, `std/math/math.snello`, embedded in the compiler binary so that a build needs no library path and no environment, as Go's toolchain carries its own standard library.
- **Checked with the program.** When a program imports a path the compiler's table does not answer, the importer (`importer.Importer` in `compiler/importer/`, the counterpart of `go/importer`) parses and checks that package once, into the same `types.Info` as the program.
- **Compiled once, linked by what is reached.** The backend compiles the package into a module of its own, each of its top-level names qualified by the import path in the runtime's reserved space: `math.Sqrt` is `sn_math_Sqrt`. There is no library binary: a build compiles each standard package as a module of its own the first time a compiler needs it and keeps its object in Snello's cache, and the link optimizes the packages, the program and the runtime together, so the optimizer inlines across the boundary and leaves out what nothing reaches (`18-fast-builds.md`).
- **Every package is a `.snello` file under `std/`**, the ones the compiler writes included, since a reader expects `std/` to list the whole library, with the documentation where Go puts it.
- **Only exported names are visible** to the program, by Go's capitalization rule, and so are only the exported fields and methods of its types; an import of a path the library does not have is reported at the import.

### Natives: one system call and no more

A library function the runtime must provide is declared without a body, as a Go function implemented in assembly is, and the runtime defines it in C under that same qualified name: `func Sqrt(x f64) f64` in package `math` is `double sn_math_Sqrt(double)` in `snello.h`. A library variable declared without a value is the runtime's the same way: `var Args []string` in `os` is filled by the runtime at start-up. A program may not declare a function without a body; the checker reports `missing function body`.

- **A native is one system call and no more.** Every decision, loop, retry, policy and error text of a package is Snello, over natives that each make one call. `MkdirTemp` and `CreateTemp` draw their names, try again on a taken one, stat a missing directory and word the error in Snello over `mkdir` and `openFile`, after a review found that logic in C twice, for POSIX and for Windows, by habit and not for speed, 275 lines that went.
- **The runtime's side of `os` is small and primitive on purpose**: each function takes a descriptor and returns the system's error number, zero on success, storing its result through its last parameter, and the Snello code builds the `Result` and the `io.Error`.
- **A predeclared method is no native.** A slice's `Copy` or `Extend` is written by the backend into the code it emits, as an instruction, an intrinsic or a loop, and adds no function to the runtime.
- **The C beside the library is the runtime's own**: the scheduler, the allocator, the channels, the timers, the poller, the signal thread and the panics, which own threads and memory no Snello code runs on, and the event each task parks on in `sync`'s waits, which is the scheduler's park (the `sync` section).
- **What the library needs and Snello cannot yet express is a language feature to add**, a string lent from a package variable or a block kept for the program's life, never a C helper, since a library a Snello programmer could not have written proves nothing about the language.
- **A table lookup is the one other native.** Beside a system call, the one native allowed is a lookup of a table the runtime holds, one call that reads an entry: the Unicode tables `mkunicode.go` writes are C data, and `strings`, `unicode/norm` and `unicode/segment` read them through such lookups. A table of numbers a package reads whole is no native but a package array of constants, which the compiler emits as read-only data: the powers of ten `mkpow10.go` writes into `std/strconv/pow10.snello`, and the ziggurat's layers `mkziggurat.go` writes into `std/math/rand/ziggurat.snello`.
- **C written before this rule** stays C, and no package logic is added to it, since new C is the runtime proper or a native of one call: the sort a slice's `Sort` calls, `sort.c`; `strings`' `repeat`, which doubles inside one buffer, a copy of a slice into itself Snello does not yet write, and the full case mappings the predeclared `ToUpper` and `ToLower` call, `string.c`; `io`'s `reason` and `kindOf`; and `net`'s TCP path, its dial, accept, read and write and the parsing and printing of an address, `net.c` and `lookup.c`. `Listen` was in that list until it moved to Snello over the natives UDP and Unix sockets use, `socketOpen`, `setOption`, `bindTo` and `listenOn`, when `ListenOptions` came.
- **Every new piece of C is justified in review**, as a system call or the runtime proper, in the package section that adds it.
- **No library binds C; the system's capabilities are primitives here.** The standard library and every library of `x` bind no C. A program may, through the binding `08-packages.md` describes in section 6, as it is; a library may not, since a library that binds C is one a Snello programmer could not have written, and one more place where memory safety rests on hand-written C. What a library needs of the system becomes a primitive of the standard library instead, in the shape `os.Open` and `net.Listen` have: a `Result` for what can fail, an owned value with a `Drop` for what must be given back, and no descriptor, handle or address handed to the program, each value holding its own as a field only the package reads, as `File` holds its descriptor. The first five came from a survey of what a database's file format, a build tool, a command-line program and a server ask for first; the next comes when a library meets the need, one call at a time.

The natives of those five, each one call of the system, with what is the runtime's own beside it:

| Native | Package | The call | Beside the call |
|---|---|---|---|
| `isTerminal` | `os` | `isatty`; on Windows `GetConsoleMode`, in Snello over `consoleMode` | |
| `terminalSize` | `os` | `ioctl` with `TIOCGWINSZ`; on Windows `GetConsoleScreenBufferInfo` | |
| `consoleMode` | `os`, Windows | `GetConsoleMode` | |
| `isPipe` | `os`, Windows | `GetFileType` | |
| `fileName` | `os`, Windows | `GetFileInformationByHandleEx` with `FileNameInfo` | |
| `lock` | `os` | `flock`; on Windows `LockFileEx` | the wait announced to the scheduler, as every blocking call is |
| `unlock` | `os` | `flock` with `LOCK_UN`; on Windows `UnlockFileEx` | |
| `mapFile` | `os`, Linux and macOS | `mmap` | the mapping recorded for the handler of a fault on it, set by the first |
| `createMapping`, `mapView`, `closeMapping` | `os`, Windows | `CreateFileMappingW`, `MapViewOfFile`, `CloseHandle` | the view recorded as `mapFile` records a mapping |
| `unmapFile` | `os` | `munmap`; on Windows `UnmapViewOfFile` | the record freed |
| `inotifyOpen`, `inotifyAdd` | `os`, Linux | `inotify_init1`, `inotify_add_watch` | the watch joins the poller |
| `kqueueOpen`, `openEvents`, `watchVnode` | `os`, macOS | `kqueue`, `open` with `O_EVTONLY`, `kevent` | the queue joins the poller |
| `watchRead` | `os`, Linux and macOS | `read` of inotify's records; `kevent` of the queue's | the task parks in the poller while there are none |
| `watchClose` | `os`, Linux and macOS | `close` | the watch leaves the poller |
| `openDirectory`, `readChanges`, `closeDirectory` | `os`, Windows | `CreateFileW` for the listing, `ReadDirectoryChangesW`, `CloseHandle` | the directory joins the runtime's completion port, and a read parks the task until it completes |

`ListenOptions`' `ReusePort` and the buffers' sizes are `setOption`, the native the `net` section lists already. The five cost a program that does not use them nothing: measured in the arm64 Linux image on an Apple M1, kernel 7.0.14, clang 19, on four cores with huge pages off for the program, the median of fourteen runs each against main, `bench/memory` peaked at 34,248 KB against 34,252 with a mean round of 76 µs against 77, and `bench/tasks` at 2,512 KB against 2,604 with a spawn of 129.5 ns against 131 and a switch of 93 against 92, each within the runs' spread. A record a primitive reads, inotify's, a `kevent`'s or a `FILE_NOTIFY_INFORMATION`, is read in Snello from the bytes the call wrote; the decisions, the retries and the errors are Snello's.

### The compiler's own functions

- **`fmt` is the compiler's by design.** `std/fmt/fmt.snello` declares `Println`, `Printf`, `Sprint`, `Sprintf`, `Fprint`, `Fprintln` and `Fprintf` without bodies, with `...ref any` for the arguments the compiler takes by their types, or, for the three with a format, a `fmt.Args` the compiler builds at the call (the `fmt` section), and the backend writes each call from a table of those seven names and `os.Exit`, and the functions of `math/bits` from their names, each as an instruction; the checker holds no table of library names at all. Its functions take arguments of any type and the compiler lowers each by its type, so there is no formatter in the runtime.
- `Fprint`, `Fprintln` and `Fprintf` are generic over `W: io.Writer`, since a borrowed trait value is not a type yet, and the backend writes the formatted text with one call of the type's `Write`.
- `os.Exit` is declared `func Exit(code int)` and `testing.Fail` `func Fail(msg ref string)`, and the checker knows that neither call returns, until a signature can say so.
- **`rc` and `sync` have lowered functions of their own**, `rawNew`, `rawMut`, `rawTake` and `rc`'s `rawFree`, `moveOut` and `leak`, written by the compiler by package and name for those two packages alone (the `sync` section says why). The deque's and the btree's blocks of untagged slots are the compiler's to read and write for those packages alone too, and so is `buffer`'s, which checks each slot by its bit for any program's container.
- **The core library table is gone but for the predeclared.** Before the library was written in Snello, a table in the compiler mapped each library name onto a function of the C runtime with the same meaning. What remains of it is the predeclared methods on slices, maps, strings, options and results, each a runtime function, and the lowering of the seven functions the compiler provides.

### Written in Snello

`math`, `io`, `os`, `strconv`, `strings`, `sort`, `time`, `arena`, `rc` over its compiler-provided primitives, `bufio` and every package since are written in Snello; `fmt` is declared there and written by the compiler, and `builtin` documents the predeclared names.

- `sort.Sort` is the slice's `SortBy` with the element type's `Cmp`.
- `time.Duration` is a number type over `i64`, so a `Duration` is written as a product with a constant, `10 * time.Millisecond`.
- The word-frequency example calls `sort.SliceBy`, which is named `SortBy` as the slice method is, and the example calls `SortBy`.
- `strings.Fields` returns the slice of borrows the string's method yields.
- `strings.Builder` is a `[]byte` written to and copied out by `String()`; `strconv` reads integers, bools and floats and unquotes in Snello, and writes them, in Snello too, the text of every number a program prints among them.

### The type behind an address

Six types of the library have a field of type `[0]*T`, an array of no pointers. **It has one meaning wherever it is met: it names the type behind the address held beside it.**

```go
struct Deque<T> impl Drop, fmt.Stringer, LookupMut<int, T> {
	elemType [0]*T // names what buf leads to
	buf      int   // the address of the block of slots
	cap      int
	head     int
	len      int
}
```

**Why it is needed.** These types own values they reach by an address, which the functions the compiler provides to the library give as an `int`. The compiler decides what a struct may do from the types of its fields, and an `int` says nothing of what is behind it: a `Deque<rc.Rc<int>>` would look like four numbers. The field says that there are values of `T` there.

**How to read it.** `*T` is a pointer to a `T`, which is what the address is. `[0]` is none of them: the field holds nothing, takes no memory, and is never read. A literal writes it as `[0]*T{}`.

| Type | The field | The address beside it leads to |
|---|---|---|
| `deque.Deque<T>` | `elemType [0]*T` | the slots, `buf` |
| `buffer.Buffer<T>` | `elemType [0]*T` | the slots, `buf` |
| `btree.Map<K, V>` | `keyType [0]*K`, `valType [0]*V` | the nodes, which hold keys and values, `root` |
| `rc.Rc<T>`, `rc.Weak<T>` | `cellType [0]*cell<T>` | the counts and the value, `cell` |
| `sync.Arc<T>` | `cellType [0]*arcCell<T>` | the count and the value, `cell` |

**What the compiler concludes from it.** The rules are those of any array and any pointer; none is written for this field.

| Conclusion | Why |
|---|---|
| the struct may go to another task only when what the address leads to may | an array is `Send` as its element is, and a pointer as what it points at |
| the struct cannot be made over a borrow: `deque.New<ref string>()` is refused | a pointer cannot hold a borrow |
| a type may hold a `Deque` of itself | a pointer ends the recursion |

So a `Deque<int>` goes to another task and a `Deque<rc.Rc<int>>` does not. An `Rc` never does, whatever its `T`, since its cell has a `local` field. The pointer in `[0]*T` matters: `[0]T` would let a type be made over a borrow, and would refuse a type that holds a `Deque` of itself.

**Leaving it out is a fault of memory safety, and the compiler refuses it.** Without the field a program could give an `rc.Rc` to another task, where two tasks change one plain count at once and the value is freed too early or never. So a type of the library that has a `Drop` stays in its task when a value of any of its type parameters must, unless the parameter is a length or is bounded by `Send`:

```
deque.snello:3:14: Deque has a Drop, and no field says that it holds T

  3 | struct Deque<T> impl Drop {
    |              ^
    ...
  7 | func (d mut Deque<T>) Drop() {}
    |                       ---- frees what Deque holds

  why: it could go to another task when T may not

  add a field of type [0]*T beside the int that holds the address
```

- **The question is `Send` itself**, and not whether a field names `T`. A helper struct that holds the address, a list of the type's own values and a function that takes a `T` all name it, and say nothing of what is held.
- **Only the library is asked.** A program has no value behind an address, so its types are free to have a parameter no field mentions, as an ID typed by what it numbers does. Rust asks it of every type of every program, and gives a marker to answer with, `PhantomData<T>`.
- **A type without a `Drop` is not asked**: it frees nothing. The adapters of `iter` and `arena.Index` have such a parameter. An author who leaves out both the field and the `Drop` is therefore not told.
- **It may ask for a field that is not needed**, of a type with a `Drop` whose `T` is only a label. The library has none. The field would cost no memory. It would keep the type in its task when its `T` must stay in one, and the type could no longer be made over a borrow.

**When to write it.** A type of the library that holds an address as an `int`, and takes a `T` that is not bounded by `Send`, has the field beside the address, with a comment that says which values the address leads to. It also has a case in the compiler's test `spawn-not-send.snello`, where a value of it over an `rc.Rc` is refused at a `spawn`. Each of the six types has one.

**When not to.**

- To keep a type from being copied, list `NoCopy` ([its note](26-no-copy.md)). To keep other packages from making one, list `Opaque`. The six types need neither: each has a `Drop`, so it moves and has no zero value.
- A lock has no such field: `Mutex<T: Send>` and `RwLock<T: Send>` take only a `T` that may go to another task.
- A program has no use for it. It may write the type, as it may any array, but no value of its own is behind an address: it has a pointer, `Rc`, `Arc`, or `Buffer` to build a container on. The handle of a C object is an address, but what is behind it is C's, since a value of a type `T` never crosses to C ([the boundary with C](../spec/14-boundary-with-c.md)).

### `std/builtin` documents the predeclared names

`Option`, `Result` and the predeclared methods stay the compiler's, since `?`, `??`, the `if` binding and `T?` are language features over them and a method of their own cannot be declared in Snello; but a reader of `std/` expects the whole library there, and `Push`, `Expect` and `Map` were documented nowhere a reader of the library would look.

- `std/builtin/builtin.snello` declares them all with doc comments and no bodies, as Go's package `builtin` does, with the receivers written as a call would use them, `func (xs mut []T) Push(v T)`, `func (o T?) Map<U>(f func(v T) U) U?`. That file is never compiled, and the import of the package is refused.
- **The bodies written in Snello are in it too.** A predeclared method whose work is a library's, not an instruction's, has its body in the package's other files, which are compiled: the searches of a string and of a byte slice and what is made of them, `IndexByte`, `LastIndexByte`, `Index`, `LastIndex`, `Contains`, `Find`, `FindLast`, `Count`, `Replace`, `ReplaceAll`, the splits and the slice's `Index` of a byte, in `search.snello` and `split.snello`, over the vectors of `simd` (`21-simd.md`). The checker loads `builtin` when a call needs one of them (`types.BodyOf`), as a spawn loads `task`, so that a program that calls none reads nothing of it; the backend calls the function where it called the runtime, and `SplitOnce` makes its two views from the offset the search gives, as it made them from the runtime's. `builtin` imports `simd`, `math/bits` and `unicode/utf8` alone, and nothing under them calls one of these methods. They were to move into `strings` (`18-fast-builds.md`); but `strings` imports `unicode`, which calls `IndexByte`, so that `strings` would import itself, and `builtin`, which already declares and documents them, is the package at the bottom of the graph that Go has in `internal/bytealg`, which needs no rule of `internal` packages here.
- **A test keeps it true.** The objection to a second statement of the signatures, that it drifts, is answered by `TestBuiltin` under `std/`, which checks the file's methods as methods of holder structs and compares each with the checker's table, receiver mode, parameters and result, and reads the table's `case` names back to find a method the file omits. The file is thus the written specification of the predeclared surface, which the checker had only as code.
- Writing it found a parser gap: an optional tuple, `(ref string, ref string)?`, parsed as a parameter type but not as a result, so `SplitOnce`'s own signature could not be written; `parseResults` takes the `?` now.

### `io.Error`

`io.Error` is a struct: the operation, the path and the system's reason, with a `Kind` the program can match on, `NotExist`, `Permission`, `Exists`, `Refused`, `Reset`, `TimedOut`, `Other`, and `Error()` giving Go's wording.

- **A socket's Error is Go's `net.OpError` in the same struct**, after the review of the standard library found network errors told apart only by their text. `Path` is the network and address, `tcp 127.0.0.1:1`, or both ends of a connection, `tcp 127.0.0.1:50338->127.0.0.1:8080`, and `Msg` names the system call before the system's reason, so the line reads as Go's, `dial tcp 127.0.0.1:1: connect: connection refused`.
- The three kinds a network program acts on, a refused dial, a reset or broken connection and one timed out, are `Kind`s rather than a type of `net`'s own, since a program matches on a `Kind` already and Go's own test, `errors.Is(err, syscall.ECONNREFUSED)`, is a test of the error number.
- It implements the standard trait `Error`, which its own name shadows inside package `io`; the syntax conventions resolve a trait's name as a trait for that reason.
- `io.Errno(op, path, code)` builds one from an error number, which is how `os` reports.
- `io.Reader` and `io.Writer` are traits with one method each, and `io.Copy` is generic over them, since a borrowed trait value is not a type yet.

## What the language predeclares

These names are predeclared: visible in every file without an import, and known to the compiler. The list is deliberately short and this section is its only home; the checker's universe scope is built from it.

**Decided: the collection methods are predeclared with their types**, because Go's `append` and `len` are, and because `xs.Push(v)` with an import line above it would surprise a Go developer. The alternative was a package the program imports for them.

### Number types

The short names used by Rust, Zig, Odin, Hare, Carbon and by LLVM itself, plus Go's everyday words. This is the one place Snello's vocabulary departs from Go's on purpose: Go's syntax and keywords are what make Snello readable at first sight, while the spelling of a primitive type is vocabulary, and vocabulary is where a language shows it is not a dialect.

| Kind | Types |
|---|---|
| Signed integers | `i8`, `i16`, `i32`, `i64`, `int` |
| Unsigned integers | `u8`, `u16`, `u32`, `u64`, `uint` |
| Floating point | `f32`, `f64` |
| Aliases | `byte` for `u8`, `rune` for `i32` |

- `int` and `uint` are 64 bits, the word of every platform the language builds for, and `int` is the index type, as in Go, so there is no `usize`.
- `byte` and `rune` name a meaning rather than a width and stay because strings are UTF-8 as in Go.
- Integer arithmetic wraps on overflow as in Go; checked arithmetic is a method returning `T?`, `CheckedAdd`, `CheckedSub` and `CheckedMul` on every integer type, not a language mode.
- There is no `i128`, no complex type and no `uintptr`: the first two are library types if ever needed, the third waits for the foreign-function boundary.
- Literals take the type their context asks for; there is no untyped constant arithmetic in the first version.

### Other basic types, option and result, functions, traits

- **Other basic types:** `bool`, `string`. There is no predeclared error type: an error is a value of a type that implements the `Error` trait, `io.Error` or a program's own, so one word, `Error`, says what an error is.
- **Option and result:** `T?` with `Some` and `None`; `Result<T, E>` with `Ok` and `Err`. Both are enums the compiler knows, because `?` and `??` and `match` exhaustiveness are language features over them. Their methods: `Expect`, `Unwrap`, `UnwrapOr`, `UnwrapOrElse`, `IsSome`, `IsNone`, `IsOk`, `IsErr`, `Map`, `MapErr`, `AndThen`, `OrElse`, `Ok`, `Err`. The ones that give the inside away take their receiver; the tests lend it.
- **Functions:** `len`, `cap`, `make`, `take`, `replace`, `print`, `min`, `max` (`min` and `max` as Go has them since 1.21; `replace` moves a value out of a place and leaves another, for a type with no zero value as for any). The predeclared `min` and `max` answer `NaN` when an argument is `NaN` and take `-0` as below `+0`, as Go's specification has them, where `math.Min` and `math.Max` keep Go's own order of special cases.
- **The standard traits:** `Copy`, `NoCopy`, `Clone`, `Eq`, `Ord`, `Hash`, `Drop`, `Error`, and the operator traits `Add`, `Sub`, `Mul`, `Div`, `Rem`, `Neg`. Every number type is `Copy`, `Eq`, `Ord` and `Hash`, and implements the operator traits.

### The methods on the built-in types

Go cannot declare a method on a built-in type, so it hides these behind `append`, `delete` and the `strings` package. Snello puts them on the value, which is what the examples already write.

| On | Methods |
|---|---|
| `[]T` | `Push`, `Pop`, `Insert`, `Remove`, `RemoveValue`, `Clear`, `Swap`, `Reverse`, `Sort`, `SortBy`, `Contains`, `Index`, `First`, `Last`, `Extend`, `Copy`, `CopyWithin`, `Grow`, `Truncate`, `Clone` |
| `[]byte` | the slice's, and `Equal`, `Find`, `Text`, and the text methods of the byte layer (the `bytes` section) |
| `map[K]V` | `Get`, `GetMut`, `GetOrInsert`, `Insert`, `Remove`, `Contains`, `Retain`, `Clone` |
| `string` | `Len`, `Clone`, `Fields`, `Lines`, `Split`, `SplitN`, `SplitOnce`, `SplitAfter`, `SplitAfterN`, `Trim`, `TrimSpace`, `TrimPrefix`, `TrimSuffix`, `TrimLeft`, `TrimRight`, `TrimAny`, `CutPrefix`, `CutSuffix`, `HasPrefix`, `HasSuffix` |
| `string`, continued | `Contains`, `ContainsAny`, `Index`, `LastIndex`, `IndexAny`, `LastIndexAny`, `IndexByte`, `LastIndexByte`, `Count`, `Replace`, `ReplaceAll`, `ToUpper`, `ToLower`, `Bytes`, `Runes` |
| `byte` | `IsDigit`, `IsSpace`, `IsLetter`, `IsUpper`, `IsLower`, ASCII |
| `T?`, `Result<T, E>` | the methods listed above, with `AndThen`, `OrElse`, `UnwrapOrElse`, `Ok` and `Err` among them |
| every integer type | `CheckedAdd`, `CheckedSub`, `CheckedMul`, `Clamp`; on the signed ones `Abs` |

#### On `[]T`

- **`Swap(i, j)`** exchanges two elements in place, Rust's `slice::swap` and the `Swap` of Go's `sort.Interface`: the move an algorithm over elements that are not `Copy` makes, since `xs[i], xs[j] = xs[j], xs[i]` would move each out of the slice. The backend writes it inline, two index checks and the exchange of two elements of the type, since a call into the runtime per swap made the heap 2.4 times slower. `Reverse` swaps likewise, and `Push` with room and `Pop` of a slice that owns its elements are written inline, the runtime called only to grow or to panic.
- **`Sort` and `SortBy` are Rust's driftsort**, its stable sort since 1.81. An audit measured the first sort, a plain top-down merge sort that allocated per call and found no order already in its input, 4.7 times slower than Go on patterned input, and then Python's `listsort` with the powersort policy, which merged even input with no order in it and was three to five times slower than Rust on random input.
- **How driftsort sorts.** It keeps runs of at least about √n already in order or strictly descending, and leaves the stretches between them unsorted, joining neighbours while they fit in the buffer, until a merge needs them sorted. Then a stable quicksort sorts them, its partition writing the elements less than the pivot from the front of the buffer and the rest from the back with a select and not a branch, its pivot a recursive median of three, a pivot not greater than an earlier one taking every element equal to it out at once so that k distinct values sort in n log k, and merge sort after 2 log₂ n partitions so that nothing is quadratic.
- **Small slices and merges.** 32 or fewer elements are sorted by networks of four and eight merged from both ends at once. Runs are merged by powersort's stack, trimmed of what is already in place, picking each element with a select.
- **The buffer is half the slice**, where Rust's is the whole slice up to 8 MB, for the low memory footprint Snello wants: one more merging pass on large unordered input.
- **An inconsistent order loses no element.** A comparison that is not a consistent order, a NaN or a function that contradicts itself, leaves an unspecified order but every element in the slice once, where Rust panics; Go makes no promise.
- **Each sort is instantiated once per element type and order**, as Rust's generic sort is: the backend writes a function for it that calls the runtime's sort, which is inlined whole into that function when the program is optimized with the runtime, so the element's size and the comparison are constants there and the comparison is inlined, not called through a pointer. `SortBy` given a closure calls it, as Go's `slices.SortFunc` does, with the `ref` of each element its parameters take: the view of a string or a slice, the element itself when it is a `ref` borrow, since a borrow of a borrow is that borrow, what a `mut` borrow points at, read down to the view when it is one of a string or a slice, and the element's address otherwise; `First` and `Last` give their element's `ref` by the same rule, and `Contains`, `Index` and `RemoveValue` compare elements that are borrows by what each points at, as `==` on two borrows does.
- **Measured:** sorting a million random numbers takes 1.25 times as long as Rust's driftsort and 0.3 times as long as Go's unstable pdqsort, and a million records with a thousand distinct keys 1.5 times Rust's and a ninth of Go's.
- **A sub-slice cannot change length.** A sub-slice `xs[lo:hi]` has the type of a slice and lends its slice's buffer, so the methods that change the length, and replacing it, panic on one (after the review of the standard library found them corrupting the slice they were cut from); the check is the runtime's, as an index check is, since a function given `mut []T` cannot know which it holds.

#### On `map[K]V`

- **Missing keys and order.** `m[k]` on a missing key reads the zero value and changes nothing; `m[k] = v` and `m[k] += v` make the entry. A range visits entries in insertion order.
- **The table is Rust's `indexmap` over a Swiss table**, after an audit measured the first one behind Go and open to HashDoS: the entries in insertion order with each key's hash, and an index of control bytes, seven bits of the hash a slot, probed eight at a time, at most seven eighths full; one hash and one probe find or insert a key.
- **Keys are hashed by wyhash** keyed with a seed from the system's random source, as Go's maps are when they have no AES.
- **Measured** against Go's and Rust's maps on a million `int` keys, delete-heavy churn and iteration, it is ahead of both; on 64-byte string keys too.

#### On `string`

- **The search.** `Contains`, `Index`, `LastIndex`, `Count`, `Replace`, `Split`, `SplitN` and `SplitOnce` find a text of two bytes or more by its first and its last byte, sixteen places a vector, as Muła's search filters a pattern (`21-simd.md`): the first sixty-four places tested for the pattern's first byte at once, as Go's `Index` ends a search for a text without it, and filtered sixteen a step where it is, the rest 128 places a step while none begins with it and sixty-four a step where one does; counting the bytes each failed comparison cost, they hand the rest of the text to the Two-Way search of Crochemore and Perrin, the one glibc, musl and Rust's `str::find` make, once that cost outruns what the search moved, eight to a byte, with a few hundred and four lengths of the needle to start, so that one near miss does not hand the rest over. `Count`, `ReplaceAll` and a split of every piece walk the matches in one pass of the filter, where a search for each match would set it up each time; a split or a replacement of a few makes one search for each.
- **No needle is worse than linear.** No needle makes a search more than linear in the text and the needle, with no table and nothing allocated (after a review timed a pattern of period sixteen, 50,001 bytes in 20 MB, at 1.6 s by the Rabin-Karp fallback that came before, which counted failures and not their cost, against 0.02 s by Two-Way; Go's `strings.Index` takes 1.3 s on it). One byte is the byte search, sixteen bytes a vector (`21-simd.md`).
- **White space, fields and lines.** White space below 0x80 is found by Go's `asciiSpace` table, `Fields` over ASCII text counts its fields first and makes its result once, as Go's does, and `Lines` counts its newlines first, eight bytes at a time, and cuts each line at the next newline the word marks.
- **Case.** `ToUpper` and `ToLower` change an ASCII byte by arithmetic, and copy the text even when nothing changes, since the result is owned and the text may be another's.
- **Concatenation.** `+` over a chain, `a + "-" + b`, is one allocation, as Go's `concatstrings` makes; `s += t` writes in place when `s` owns the room and else into a block twice as large, as Rust's `String` grows, an owned string's capacity being its block's size (after an audit measured each `+` allocating and `+=` copying the whole every time).

#### Strings and runes

A string stays immutable UTF-8 bytes, with `len(s)` and `s[i]` in bytes since both are constant time; the rune is the code point, of type `rune`, an `i32`.

- **A range over a string yields runes.** `for i, r := range s` gives each rune and the byte offset it starts at; `for i := range s` the offsets alone. The string is lent for the loop, as `range s.Fields()` lends it. A byte that does not start a valid UTF-8 sequence yields U+FFFD and the loop moves on one byte, the one rule of the runtime's decoder that `ToUpper`, `Fields` and `%q` follow already, so every part of the language reads a broken string the same way. The rule is recorded in `00-syntax-conventions.md`.
- **Why runes.** A string is text, and walking text a byte at a time is right only for ASCII, so the loop that is easiest to write is the one that is right for every language; indexing stays in bytes because it is constant time, and the book says so beside the range. A loop over the bytes is the counted loop, `for i := 0; i < len(s); i++ { s[i] }`, with no allocation. No program ranged over a string before this decision, so none changed meaning.
- **The alternatives weighed.** No range over a string at all, with `s.Runes()` and a byte iterator to choose from, as Rust makes the choice explicit, costs a method and an iterator type on every loop for the case that is almost always meant. A range over grapheme clusters, what a reader sees as one character, as Swift's does, needs Unicode's segmentation tables and rules, and is a package's work if a program needs it, not the loop's.
- **`s.Runes() []rune`**, an owned slice of the runes, for a program that must index them, and **`string(rs)` and `string(r)`**, the conversions back, a value that is not a code point written as U+FFFD. Only a `rune` converts to a string: `string(65)`, which means `"A"` where it is allowed and is a common mistake for `"65"`, is refused.
- **The book** has a chapter of its own for text, `19. Text: strings, runes and Unicode`, for developers and maintainers, and chapters 3, 9 and 14 point at it.

### The everyday methods

The methods every program reaches for beside those above, on Snello's terms:

- a search that may find nothing returns `int?`, never `-1`;
- a method that can only cut lends its receiver, `ref string` into it, and never allocates;
- a method given a count it cannot honour does the nearest thing a count means, never panics, and never reads a negative count as "all", which has its own name;
- each is written on the algorithm the method beside it already uses, so none is slower than the one a program would otherwise write.

#### On `string`

- **`Index(t) int?`, `LastIndex(t) int?`**: the offset of the first or last `t`, `None` when absent; an empty `t` is at 0 and at `len(s)`. `Index` is the search `Contains` has; `LastIndex` is its mirror: the byte search from the end for one byte, the filter of the first and the last byte run from the end, sixteen places a step, and Two-Way read from the end when the comparisons cost too much, so neither is more than linear.
- **`Count(t) int`**: the occurrences of `t` that do not overlap; an empty `t` counts the runes plus one, the places between them. One byte is counted a word at a time; a longer `t` by the search above, resumed after each match.
- **`Replace(old, new, n) string`, `ReplaceAll(old, new) string`**: a new string with the first `n`, or every, `old` replaced; `n <= 0` replaces none, since `ReplaceAll` is the name for all; an empty `old` puts `new` before every rune and at the end. The matches are found and counted first, the length computed, one allocation, the pieces copied with `memcpy`; the result is owned, so it is a copy when nothing matched.
- **`TrimPrefix(p) ref string`, `TrimSuffix(p) ref string`**: `s` without `p` at its start or end, `s` itself when it is not there; a borrow into `s`: a compare and a view, no allocation.
- **`TrimSpace() ref string`**: `s` without the white space at either end, as `Trim`; `Trim`'s scan, a borrow into `s`.
- **`SplitN(sep, n) []ref string`**: at most `n` pieces, the last holding the rest; `n <= 0` gives none, since `Split` is the name for all. `Split`'s search, stopped after `n - 1` cuts, the pieces counted before the result is made.
- **`SplitAfter(sep) []ref string`, `SplitAfterN(sep, n) []ref string`**: the pieces cut after each `sep`, each but the last keeping the `sep` that ends it, so they join back to `s`; at most `n` for `SplitAfterN`, `n <= 0` giving none. `SplitN`'s pass with the cut moved past the separator: one routine for the four splits.
- **`IndexAny(chars) int?`, `LastIndexAny(chars) int?`, `ContainsAny(chars) bool`**: the offset of the first or last rune of `s` that is one of the runes of `chars`, `None` when there is none; an empty `chars` matches nothing. The runes of `chars` go in a set: a bitmap of 256 bits answers an ASCII rune by one load, and `chars` of ASCII alone never decodes a rune of `s` below 0x80; a rune past ASCII walks `chars` (Go's `asciiSet`).
- **`IndexByte(c) int?`, `LastIndexByte(c) int?`**: the offset of the first or last byte `c`, `None` when absent; the byte search over vectors, from the start or from the end (`21-simd.md`).
- **`TrimLeft(cutset) ref string`, `TrimRight(cutset) ref string`, `TrimAny(cutset) ref string`**: `s` without the runes in `cutset` at its start, its end, or both, a borrow; `Trim` with no cutset is white space, so the two-sided cut by a set is `TrimAny`, named as the `Any` searches are. The rune set above, walked from the end by `utf8.DecodeLastRune`'s rule.
- **`CutPrefix(p) ref string?`, `CutSuffix(p) ref string?`**: the rest of `s` after `p` at its start, or before `p` at its end, `None` when `p` is not there, where Go returns a second `bool`: `if rest := line.CutPrefix("--") { ... }`. `HasPrefix`'s compare and a view.
- **`Bytes() ref []byte`**: the bytes of the string lent as a slice, with nothing copied: what an `io.Writer` is handed, where `[]byte(s)` copies. A view with the mark a sub-slice carries, so it is never freed or grown, tied to the string by the borrow; Go has no safe form of it, Rust's `as_bytes` is the same borrow.

#### On `[]T` and `[]byte`

- **`Extend(ys ref []T)`**: `ys`'s elements cloned onto the end; `T` is `Clone`. One growth to the final length, then `memcpy` when the element's clone is its bytes, and its `Clone` element by element otherwise.
- **`Index(v ref T) int?`**: the position of the first element equal to `v`; `T` is `Eq`. The byte search for an element of one byte compared as its byte, a type over one that writes its own `Eq` excepted; a plain loop over the element's equality otherwise, as Go's `slices.Index` is.
- **`First() ref T?`, `Last() ref T?`**: a borrow of the first or last element, `None` when empty; a length test and a view.
- **`Truncate(n)`**: the elements from `n` on dropped, the capacity kept; `n >= len` does nothing and `n <= 0` empties it. Each dropped element's `Drop` is run, first to last, as `Clear` runs them, then the length set.
- **`[]byte`'s `Equal(o ref []byte) bool`**: whether both hold the same bytes; a length test and `memcmp`.
- **`[]byte`'s `Find(t ref []byte) int?`**: the offset of the first run of bytes equal to `t`; `Index` stays the search for one byte, as on every slice. The search `string`'s `Index` makes, over the bytes.
- **`[]byte`'s twins of the string's methods**: `SplitAfter`, `SplitAfterN`, `ContainsAny`, `IndexAny`, `LastIndexAny`, `TrimLeft`, `TrimRight`, `TrimAny`, `CutPrefix`, `CutSuffix`, the string's over the bytes read as UTF-8, each `chars` or `cutset` a `ref []byte`; `IndexByte` and `LastIndexByte` have no twin, since `Index` finds a byte in any slice and `FindLast` of one byte is the other. The string's routines on the bytes as a string view, as the other text methods.
- **One meaning of `Index`.** `Index` means one thing on every slice, the search for one element, `[]byte` included, so a generic function over `[]T` finds the same thing whatever `T` is; the search for a run of bytes is `Find`, the name Rust gives it on a byte slice beside `find_byte`. A string's needle is always text, so on `string` it is `Index`.

#### On `map[K]V`

- **`GetOrInsert(k, v) mut V`**: the value at `k`, inserting `v` first when `k` is absent; `k` and `v` are dropped when the key is there. One hash and one probe, the slot the table finds or makes.
- **`Retain(predicate func(ref K, mut V) bool)`**: `predicate` called once per entry in insertion order, every entry it refuses dropped, the rest in their order; Rust's `retain`, Go's `maps.DeleteFunc`. A predeclared method, since dropping an entry during a walk needs the entry's place, which only the runtime has.
- **How `Retain` walks.** One pass over the entries' places, as a range walks them, each entry refused unlinked at its place from the slot its stored hash leads to, its key and value dropped: no key hashed or compared, and nothing moved. The backend writes the walk for the map's type and calls `keep` directly, so the runtime makes no call through a pointer it does not own.

#### On options, results, integers and tuples

- **`T?`'s `AndThen<U>(f func(v T) U?) U?`, `OrElse(f func() T?) T?`**: `f` of the value, or the option itself; the option itself, or `f`'s. Taken, as `Map` takes it; written inline, the function called directly, no allocation.
- **`Result<T, E>`'s `Ok() T?`, `Err() E?`**: the half there is, the other dropped; taken, a branch and a move.
- **`Result<T, E>`'s `AndThen<U>(f func(v T) Result<U, E>) Result<U, E>`, `UnwrapOrElse(f func(e E) T) T`**: `f` of the value, or the error passed on; the value, or `f` of the error. Taken, inline as `Map`.
- **`CheckedAdd(o) T?`, `CheckedSub(o) T?`, `CheckedMul(o) T?`** on every integer type: the result, `None` when it does not fit. The overflow-reporting add, subtract and multiply LLVM has, one instruction and a test of its flag.
- **`Abs() T`** on the signed integers: the magnitude; the minimum, which has none in the type, stays itself, as the language's arithmetic wraps. Branchless: a negate and a select.
- **`Clamp(lo, hi) T`** on every integer type: the value held between `lo` and `hi`; `hi` when `lo > hi`. `min(max(x, lo), hi)`, two selects.
- **`Eq` through a bound** on tuples and options: `a.Eq(b)` on a `T: Eq` that is a tuple or an option, which `expect.Equal` calls, as `==` already compares them; the comparison `==` writes, called by name.

### The bounds the methods ask

- **The checker states each method's bound on the element**: `Contains`, `RemoveValue` and `Index` need `Eq`, `Sort` needs `Ord`, and `Extend` and `Clone` need `Clone`, as a generic function's bound is asked; a map's `Clone` asks `Clone` of its keys and values.
- **What meets a bound.** A slice whose own elements meet `Eq` meets it, compared element by element, as `library-corners` has always searched a `[][]int`; a borrow meets `Eq` when what it views does, and `Clone` always, so the pieces `Split` and `Fields` lend are searched and copied; and a `Copy` element meets `Clone`. An array, an option, a tuple, a result and an owned pointer meet both as what they hold does. It is one walk, `firstNotMeeting` in `compiler/types/library.go`, and a type declared over another that lists `Eq` or `Clone` is asked by it too, at its declaration, so `type Files []File impl Clone` is refused for the reason `files.Clone()` is.
- **The rest is refused** at `snello check`, `Contains needs the elements to be Eq: P is not`. That is tighter than before: a struct that lists no `Eq` was searched by its fields, which `==` refuses, a slice or a map of a type that lists no `Clone` was cloned by its fields, which a `File` shared its descriptor through, and `Sort` of a struct reached the backend, which reported it as a construct it did not support.
- **Pieces hold the string.** The pieces `Split`, `SplitN`, `Fields` and `Lines` lend are borrows of the string, and so is the slice that holds them, for as long as it is used, as a variable holding a `ref string` is: the string cannot be changed, moved or dropped while the pieces are still to be read, and a slice cloned from them holds it too. `Push`, `Insert` and `Extend` on such a slice store more borrows, and the slice holds the string each came from (`storedElement` in `compiler/types/call.go`). Before, the checker did not count a slice as holding a borrow at all, since a program cannot write one, and `parts := s.Split(","); s = t` read freed memory.
- **Cloning as bytes or one by one.** `Extend` and `Clone` copy an element with `memcpy` when its clone is its bytes: it is `Copy` and no type in it writes a `Clone` of its own (`lower.ClonesAsBytes`). Any other element is cloned one by one, so that a `Clone` the type writes runs, as a derived `Clone` calls a field's own (`standard.snello`'s `Ver`), at any depth: a `Copy` struct over such a field, a tuple, an option, a result, an array or an enum holding one; the integers, a `bool` and a struct of them stay one copy. A `Result` clones the half it holds, which before reached the backend as a construct it did not support.

### The `Error` trait, whole, and no `errors` package

Go's `errors` and `fmt.Errorf("%w")` and Rust's `thiserror` exist to write by hand what the language can do once a type says it is an error, so the trait does the three things a program otherwise writes, and the library gains no package for them.

- **`Source() Error?` is the trait's second method, and its default is none.** `trait Error { func (s ref Self) Error() string; func (s ref Self) Source() Error? }`. A type that wraps another error writes `Source` to give it; a type that writes none has the method derived, as `Eq` and `Clone` are derived, and it gives `None`.
- **The source is owned.** The result is an owned trait value, a clone of the cause or a fresh one, since a trait value owns its data and a borrowed trait value is still not a type; the cost is one allocation per call on the error path, which is where it is paid. Rust's `source()` lends `&dyn Error` for the same purpose; the owned form changes nothing in the rules of chapter 6 and needs no new type. Nothing in the library wraps today, so `io.Error` and `strconv.Error` write no `Source`; `strconv.Error` lists `Clone`, as `io.Error` did already, so that a program's error may hold either and give it through its own `Source`.
- **An enum or a struct that lists `Error` and writes no `Error()` has it derived: the message is the value as `%v` prints it.** `Unreadable("open app.conf: no such file or directory")` for a variant holding an `io.Error`, `NotFound("app.conf")` for one holding a path, `Missing` for one holding nothing. One rule, the printing rule the language has already, and no second grammar for messages: a program that wants Go's wording writes `Error()` as before, and a program that wants a quick error lists the trait and moves on.
- **What cannot be derived.** The derivation is refused, at the declaration, for a field the language cannot print, a function value or a trait value of another trait, with the field named: `E does not implement Error: field f has type func(), which cannot be printed`; and for a type declared over one of these, `Task does not implement Error: it is declared over func(), which cannot be printed`.
- **`?` passes an error on wherever an assignment would take it, and into the one variant that holds its type.** In a function returning `Result<T, E>`, `x?` on a `Result<U, F>` returns `Err` of: the error itself when `F` is `E`; a trait value holding it when `E` is a trait `F` implements, so `Result<T, Error>` is Go's `(T, error)` and an `io.Error` or a `strconv.Error` passes into it with nothing written; and the variant when `E` is an enum with exactly one variant whose only field has type `F`, so `Unreadable(cause io.Error)` takes an `io.Error` the way Rust's `From` does, without the implementation written.
- **Ambiguity is refused.** Two such variants are ambiguous and refused, `? cannot pass on an error of type io.Error from a function returning Result<Config, ConfigError>: ConfigError holds an io.Error in Read and in Write; convert it`, and none is refused as before with the reason added, `: no variant of ConfigError holds an io.Error`. Nothing else converts: `return Err(e)`, `MapErr` and a `match` stay as they are, and a conversion is never more than one step. The rule is recorded beside the other rules of `?` in `00-syntax-conventions.md`.
- **`%+v` prints the chain: the message, then each source's message after a colon and a space.** `read config: open app.conf: no such file or directory` for an error whose `Source` is the `io.Error`, and the same as `%v` for an error with no source. The flag goes with `v` only and only on a value that implements `Error` or a trait value of it; the checker refuses it anywhere else, `fmt takes the + flag on %v of an error only`, since the language checks formats and a flag that is quietly `%v` on everything else would hide a mistake. Go's `%+v` is a different thing, field names on a struct, which Snello does not have and `%v` does not need.
- **A trait value of `Error` or of `fmt.Stringer` prints as its message**, through its table, where any trait value was refused before; `fmt.Println(e)` on a `Result<T, Error>`'s error is the first thing a Go programmer writes. A trait value of any other trait is still refused.
- **The alternatives weighed.** A `Source` that is derived from the one field of a variant that implements `Error`, with the derived message leaving that field out, prints `Unreadable` for the common case and makes `%+v` the only way to read a converted error, so the message carries the cause and `Source` stays none unless written. An `errors` package with `New`, `Is` and `Wrap` would be Go's, and two of its three are a type's own business here: `Is` is a `match` on the enum, and `Wrap` is a variant. An `Error()` derived with the variant's name split into words, `not found: app.conf`, is a second printing rule for a prettier line and was not taken.

## The packages

Grouped by subject. Each section gives the package's API, its design with the reason for each decision, its references and its measurements, on the machine "How a package is measured" names unless it says otherwise.

### Collections and iteration

#### `arena`

Values in slots, named by a generational index, for the data structures whose nodes point at each other (`02-arenas-and-indices.md`).

**API.** `Arena<T>`, `Index<T>`, `New`; `Get`, `GetMut`, `Remove`; `Iter`, a walk over the values in the order of their slots, each with its `Index`, `for i, v := range a.Iter()`.

**Design.**
- **Written in Snello with no runtime at all.** `Arena<T>` is a slice of slots, each an `Option` of the value and a generation, a free list of slot numbers and a count; `Index<T>` is the slot number and the generation, `Copy`, `Eq` and `Hash`, with `T` as a phantom parameter so an index carries its element type.
- **Generations start at 1** so that the zero `Index` names nothing. `Get` and `GetMut` match on the slot's `Option` through a borrow of the arena, and `Remove` takes the value out with `take` and raises the generation.
- **`New<T>()` takes its type argument explicitly** where nothing infers it, as the LRU example's `slots: arena.New()` would need.
- **The walk.** The iteration `for i, v := range a` of `02-arenas-and-indices.md` is `range a.Iter()`, an `iter.Iterator<(Index<T>, ref T)>` (the `iter` section).
- **Printing.** An `Arena` implements `fmt.Stringer` and prints the values it holds in slot order, `arena[a b c]`, rather than its slots and generations.

#### `rc`

Shared ownership within one task: `Rc<T>` and `Weak<T>`.

**API.** `Rc<T>`, `Weak<T>`, `New`, `Get`, `GetMut`, `Clone`, `Downgrade`, `Upgrade`; `TryUnwrap` takes the value out of an `Rc` that is its only `Rc`, and gives the `Rc` back otherwise, Rust's `Rc::try_unwrap`.

**Design.**
- **The name is `rc`**, after Rust's `std::rc`, so the type reads `rc.Rc<T>`. The alternative, `shared`, says what the package is for but makes the type read `shared.Rc<T>`, a name that explains itself twice.
- **Written in Snello over functions the compiler provides for it alone**, as the `sync` section says of both packages: `Rc<T>` and `Weak<T>` each hold the shared cell's address, `cell int`, and `cellType [0]*cell<T>`, which names the type behind that address ([below](#the-type-behind-an-address)), so that the cell's `local` field keeps a handle in its task. The cell holds the strong and the weak count and the value untagged, the strong count saying whether it is there.
- **The counts.** `Clone` and `Downgrade` raise a count through `rawMut`; `Drop` lowers one, and the last `Rc` moves the value out with `moveOut` and drops it, counting itself one more `Weak` meanwhile, since the value's drop may drop `Weak`s on the same cell, and the last handle of either kind frees the cell with `rawFree`; `TryUnwrap` moves the value out of a cell it alone holds and gives its handle up with `leak`, its count spent.
- **Lending.** `Get` lends the value through the cell's address, with no case for a handle without one; `GetMut` lends it only when the strong count is 1 and the weak count 0, since a `Weak` elsewhere could otherwise be upgraded and read while the `mut` borrow lives.
- **No interior mutability.** A tree whose nodes hold `Weak` links back to their parents cannot be built with `Rc`, since a node is shared by the time its link is set, and a lock, the other way to change a shared value, holds only a value that is `Send`, which an `Rc` is not; that tree is the arena's, as `examples/tree/README.md` says.
- **Printing.** An `Rc` and a `Weak` implement `fmt.Stringer` and print as the value they hold, a `Weak` whose value is gone as `rc.Weak()`; no handle is empty.

#### `buffer`

The checked storage a container is built on: a buffer of slots, each empty or full, which any program may use to write a container of its own.

**The name.** No standard library has a checked one: each gives storage that is not checked and leaves the check to the container's author, Rust's `RawVec` under its `Vec` and `VecDeque` and its `MaybeUninit` for one slot, C++'s uninitialized storage. The name is the one they give a container's storage, a buffer: Swift's `ManagedBuffer`, its standard type for writing a container of one's own, a header and the elements after it as here, and the buffer a deque's ring is called in Rust's `VecDeque` and here. `bytes.Buffer` is another thing, the bytes a program writes and reads, in a package of its own.

**API.** `Buffer<T>`, `New`, `Empty`; `Len`, `Count`, `IsFull`; `b[i]`, `Insert`, `Take`, `Remove`, `Get`, `GetMut`; `Slice`, a run of full slots lent as a slice; `Move`, `MoveFrom`, `Grow`, `Clear`; `Full`, the full slots in order, `for i, v := range b.Full()`.

**`Fixed<T, N: int>`**, the inline form: `N` slots of `T` held in the owner's frame or struct, with the operations of `Buffer` but `Grow` and `Slice`, `MoveFrom` taking a `Fixed` of any length, and `Full` giving a `FixedIter`; its zero value is `N` empty slots, and it allocates nothing. Its slots are `[N]T?`, written in Snello with no native, each slot's option saying whether it is full, at the cost of the option's tag beside a value that has no null of its own; the reasons and the choice against a container of `Copy` items side by side are in `00-syntax-conventions.md`, A length as a generic parameter.

```go
struct Buffer<T> impl Drop, IndexMut<int, T> { ... }

func New<T>(n int) Buffer<T>?                          // n slots, all empty; None for a count whose bytes no address reaches
func Empty<T>() Buffer<T>                              // no slots, nothing allocated until it grows
func (b ref Buffer<T>) Len() int                       // the slots
func (b ref Buffer<T>) Count() int                     // the full slots
func (b ref Buffer<T>) IsFull(i int) bool              // false for a slot past either end
func (b mut Buffer<T>) Insert(i int, v T) T?           // v into the empty slot i: None once stored, v given back when it is not
func (b mut Buffer<T>) Take(i int) T?                  // the value out of slot i, empty after; None for an empty slot or one past either end
func (b mut Buffer<T>) Remove(i int) T                 // Take for a slot the container knows is full: an empty one or one past either end ends the program, as b[i] does
func (b ref Buffer<T>) Index(i int) ref T              // b[i]: lends a slot the container knows is full, ending the program as xs[i] past a slice's end does otherwise
func (b mut Buffer<T>) IndexMut(i int) mut T           // b[i] = v, and a mut method called on b[i]
func (b ref Buffer<T>) Get(i int) ref T?               // lends the value in slot i
func (b mut Buffer<T>) GetMut(i int) mut T?
func (b ref Buffer<T>) Slice(i int, n int) (ref []T)?  // lends the n full slots from i as a slice; None when one is empty or past the end
func (b mut Buffer<T>) Move(from int, to int, n int) bool // n full slots at from into n empty slots at to, the runs may overlap; false, and nothing moved, when they are not so
func (b mut Buffer<T>) MoveFrom(src mut Buffer<T>, from int, to int, n int) bool // the same between two buffers
func (b mut Buffer<T>) Grow(n int) bool                // n slots, n above Len(), the full slots kept at their indices; false, and nothing changed, when n is not above Len() or its bytes reach no address
func (b mut Buffer<T>) Clear()                         // drops what every full slot holds
func (b ref Buffer<T>) Full() Full<T>                  // iter.Iterator<(int, ref T)>
```

**Design.**
- **Why it exists.** A container is a buffer of slots and a rule about which are full: a deque, a slab, a cache, a queue with removal, a hash table that probes for itself, a tree linked by index. No value of the language says "an element or nothing" without a tag beside the element, so a library outside the compiler writes its container over `[]T?`, an option a slot, whose tag and padding cost up to eight bytes an element of a small `T` and whose check is one the container would make anyway, while `deque` and `btree` reach untagged slots through functions the compiler writes for those two packages. `buffer` is that storage made a type every program uses, checked; `deque` and `btree` keep their own, which measured faster than the buffer for a container that knows its slots (below).
- **One bit a slot says whether it is full**, and every operation reads it: a value is never read from an empty slot, dropped twice or written over without being dropped. Keeping occupancy as a bitmap apart from the values is how allocators track which fixed-size regions of a run are in use, jemalloc's runs among them (J. Evans, "A Scalable Concurrent malloc(3) Implementation for FreeBSD", BSDCan 2006), and how open-addressing tables keep a slot's state in metadata beside the slots rather than in the slot, SwissTable's control bytes (M. Kulukundis, "Designing a Fast, Efficient, Cache-friendly Hash Table, Step by Step", CppCon 2017): the value keeps its own size and layout, and the state is read without touching it. The bits and the count of full slots are words before the first slot, in the header a block of slots carries already, so a buffer is one allocation and one pointer; for up to 192 slots, every node of `btree` and a deque below that, they fit in the header's words and a buffer costs what a block costs today, and above, the header grows by a word for each 64 slots, one sixty-fourth of a word a slot.
- **A slot the container knows, and one it does not.** A container reaches most slots knowing they are full, a node's keys, a ring's live run, and some not knowing, a caller's index. The first is `b[i]` and `Remove`, which end the program on an empty slot or one past either end as `xs[i]` and a slice's `Remove` end it past a slice's end, through the same runtime check: a broken invariant of the container, not a mistake its caller can make, which Rust's `slab` and C++'s `at` treat the same way, an index that stops beside a `get` that answers. Without it a container carries an option it can never meet through every reach of its own slots, with nothing to give for a key it lends. The second is the rest of the methods, which never stop: an empty slot or one past either end is `None`; a value that is not stored, into a full slot or past the end, is given back, `Insert` returning `Some(v)`; a `Move` whose source holds an empty slot, whose destination holds a full one outside the source's run, or that reaches past the end returns `false` and moves nothing; a `Grow` to no more slots, or to more than an address reaches, returns `false`. A container that knows its invariant ignores the `bool` it cannot get wrong, and a library's caller, given a container built on a buffer, meets the container's own options and never a stop.
- **`Insert` into an empty slot, not `Put` over a full one.** One operation that only fills is one rule, "a value that is not stored is given back", where a `Put` that replaced would return either the old value or the refused one, which an option cannot tell apart. Replacing is `Take` then `Insert`, two checks of one bit.
- **A run of full slots lends as a slice.** `Slice(i, n)` checks the run's `n` bits, word by word, once, and lends `ref []T` over the slots, so a scan of a node's keys or a deque's straight run reads a slice at the slice's speed, with no bit read an element: the check is hoisted out of the loop over the run, the bound a loop over a slice already has, as a compiler hoists a range check out of a loop it dominates. It lends `ref` alone: a `mut` view could be pushed to, which a slice's view refuses by stopping, and the slots' values are changed one at a time through `GetMut`.
- **A borrow is the buffer's.** `b[i]`, `Get`, `GetMut` and `Slice` lend through the receiver, so a value lent keeps the buffer lent, and an `Insert`, `Take` or `Move` while it lives is refused by the checker as a slice's `Push` is. No rule of the borrow checker is added.
- **Moving is a move of bits.** `Move` and `Grow` move values without `Clone`, as every move of the language does, since a value has no address of its own a move would leave behind; the runs may overlap, with `memmove`'s meaning (C11 7.24.2.2). That a value may be moved as its bytes is the relocation C++ is standardizing as trivial relocatability (A. O'Dwyer, P1144) and Rust assumes of every type; here it holds of every type by the language's rule that a value has no address of its own. `Grow` grows in place: the block is allocated anew, the full slots moved to the same indices and the old one freed, through the receiver, since a buffer is one pointer and growing it is the container's decision, as `deque`'s doubling is: a container that doubles pays a constant amortized cost an element (Cormen, Leiserson, Rivest and Stein, *Introduction to Algorithms*, 3rd ed., section 17.4, dynamic tables).
- **The C it adds is the runtime's own.** The allocator's `sn_alloc_slots` takes the count of words a holder keeps before the slots, which was fixed at four, so a block's bits fit before it; and `sn_slot_empty` ends the program at `b[i]` of an empty slot, beside `sn_bounds`, which ends it at `xs[i]` past a slice's end. Both are the allocator and the panics, which the runtime owns; what a slot holds, the bits, the count and every check are Snello in `buffer`, and the block's natives are written by the compiler for that package.
- **The rest.** `Count` is kept, not counted. `Clear` and the `Drop` drop what the full slots hold, walking the bits a word at a time. `Full` walks the full slots in index order, finding each by the word's lowest set bit, one count of trailing zeros an element and one load a word (H. S. Warren, *Hacker's Delight*, 2nd ed., chapter 5), and lists `iter.Iterator<(int, ref T)>`. `New(0)` is a block of no slots. A `Buffer<T>` is `Send` when `T` is, by its fields, and has no zero value, since it frees its slots.

**Why `deque` and `btree` are not built on it.** Both were to give up their natives for a `Buffer`, and `btree` was rewritten on one first to measure it: its nodes in two slabs of buffers, linked by index, as a database names its pages (R. Bayer and E. McCreight, "Organization and Maintenance of Large Ordered Indices", Acta Informatica 1(3), 1972; G. Graefe, "Modern B-Tree Techniques", Foundations and Trends in Databases 3(4), 2011), each node's keys scanned through `Slice`, and the slots it knows are full reached through `b[i]`. It passed every test, in both builds, and lost on every row, on a million `int`s, nanoseconds an operation, medians of three run alternately on an Apple M1 under macOS 27.2:

| | insert | `Contains` | walk | remove |
|---|---|---|---|---|
| scattered keys, today | 67 | 60 | 5 | 98 |
| scattered keys, on buffers | 144 | 116 | 29 | 214 |
| keys in order, today | 18 | 37 | 4 | 30 |
| keys in order, on buffers | 65 | 80 | 8 | 100 |

The cost was not the one load a level the slabs add but the checks: a profile put it in the search, no longer inlined, which checks the run of a node's keys on each visit, in every key and value reached through two checked slots, the slab's and the node's, and in the bits every move within a node reads and writes. A container that knows its slots are full pays for checks that can never fail, which the unchecked natives never made. So `deque` and `btree` keep their natives, the standard library's two containers written for speed, and `Buffer` is for the containers a library writes, which today have only `[]T?`: the bit is cheaper than a tag, and the checks are the ones such a container makes anyway. The runtime's header of words before the slots, which the buffer's bits needed, is the one the natives use, and costs them nothing: `btree` on it measured as before, 67, 60, 5 and 100 scattered.

**Memory safety, no reflection, no collector, simplicity.** The places that touch a slot without a check are `buffer` itself and the natives of `deque` and `btree`, standard packages all, through functions the compiler writes for them alone; everything a container does goes through a check of a bit and an index: a slot it does not know about answers `None` or `false`, and one it knows is full ends the program through `b[i]` or `Remove` if its rule is broken, as `xs[i]` does, never a read of memory it does not own. Nothing is looked up at run time: `Buffer<T>` is compiled for each `T`, and the functions take `T`'s size from the compiler. No collector: a buffer is freed by its `Drop`, at a point the compiler knows. Two types, the buffer and its walk, sixteen methods and two functions, no new syntax and no new rule of the borrow checker: a reader who knows a slice reads a buffer.

**References.**
- Occupancy apart from the values: J. Evans, "A Scalable Concurrent malloc(3) Implementation for FreeBSD", BSDCan 2006; M. Kulukundis, "Designing a Fast, Efficient, Cache-friendly Hash Table, Step by Step", CppCon 2017.
- Fixed-size slots and their free list: J. Bonwick, "The Slab Allocator: An Object-Caching Kernel Memory Allocator", USENIX Summer 1994; D. Knuth, *The Art of Computer Programming*, vol. 1, sections 2.2.2 and 2.2.3.
- B-trees named by page: R. Bayer and E. McCreight, Acta Informatica 1(3), 1972; D. Comer, ACM Computing Surveys 11(2), 1979; G. Graefe, "Modern B-Tree Techniques", Foundations and Trends in Databases 3(4), 2011. Single-pass insertion and deletion and dynamic tables: Cormen, Leiserson, Rivest and Stein, *Introduction to Algorithms*, 3rd ed., chapters 17.4 and 18. Occupancy of a random B-tree: A. C. Yao, Acta Informatica 9, 1978.
- Moving by bytes: C11 7.24.2.2, `memmove`; A. O'Dwyer, P1144, trivially relocatable. Scanning a bitmap: H. S. Warren, *Hacker's Delight*, 2nd ed., chapter 5.
- A comparison, not a basis: Rust's `BTreeMap`, whose node shape, keys and values in arrays a node, the tree keeps, and its `MaybeUninit`, uninitialized slots an author tracks by hand, which the block replaces by a checked bit.

#### `deque`

A double-ended queue, the collection a Go programmer writes as a slice in the first hour of a port.

**API.** `Deque<T>`, `New`, `WithCapacity`, with `PushBack`, `PushFront`, `PopBack`, `PopFront`, `Front`, `Back`, `Get`, `GetMut`, `Len`, `IsEmpty`, `Cap`, `Clear`, `Iter`, `Insert`, `Remove`, `Rotate`, `Truncate`, `Extend`, `Retain` and `IterMut`; `deque.Contains` and `deque.Index` as functions, and `FromIter`. It prints as `deque[a b c]`.

**Design.**
- **A ring over one buffer a power of two long**, Rust's `VecDeque`, each end reached with one mask and no element moved on a push or a pop, the buffer doubled when full, its two runs moved to the new one as two blocks, so a push is constant time amortized. Go has no deque: `container/list` allocates a block per element, and a slice used as a queue moves the rest down on every `Remove(0)`.
- **Slots without a tag.** A slot of the buffer holds an element or nothing, which no value of the language can say without a tag beside the element, so the buffer is a block the compiler reads and writes for this package alone, as it writes `rc`'s and `sync`'s cells for theirs: the deque's head and count say which slots hold an element, and a slot costs the element alone.
- **`Send` and no zero value.** The struct names its elements' type, `elemType [0]*T` ([the type behind an address](#the-type-behind-an-address)), so that a `Deque` is `Send` as its elements are and a type may hold a `Deque` of itself; it has no zero value, since it frees its buffer, and `WithCapacity` returns `Deque<T>?`, `None` for a capacity whose bytes no address reaches, which the compiler's `rawFits` reports from the element's size before anything is allocated, so the library panics on no count a caller gives.
- **Two forms were built and measured before it and taken out.** Slots that were options beat this one at a steady size, 1.2, but lost to Go growing from nothing, 5.7 to 6.2, since a tag doubles a slot of `int`s and a growth touches twice the fresh memory, as Go's own slice of sixteen-byte slots grows at 8 to 11. A ring in the runtime, untagged, reached through a handle, was slower than the options on every row with the buffer grown.
- **`Insert(i, v)` and `Remove(i) T?` move the shorter side of the ring**, at most half the elements, as Rust's `VecDeque` does, in block moves round the ring: one helper moves a run of places to a run of places, each block as long as both runs lie straight in the buffer, from the back when the move toward the back is shorter than the run and from the front otherwise, so an element is read before its slot is written.
- **No panics on an index.** `Insert` clamps an index past either end, as Python's `insert` does, since the library panics on no mistake a caller can make, and `Remove` gives `None`.
- **`Rotate(n)`** turns the deque `n` places toward the back, Java's and Python's one signed method, `n` taken modulo the length, by moving the fewer elements, the `n` or the rest, into the free slots round the ring; a full ring moves none, its head alone moving.
- **The rest.** `Truncate(n)` drops from the back, `Retain(predicate)` drops in place, nothing moved up to the first element refused and each kept element moved once after it, Rust's `retain`, `Extend` takes an iterator of owned elements, `IterMut` lends each element for changing, listing no trait since its items tie to the walk, which the trait's word forbids, and `Contains` and `Index`, the slice's pair, are functions, since they ask `T` to be `Eq`.

**References.** Rust's `VecDeque`; Java's and Python's `rotate`.

**Measured.**
- On a million `int`s, nanoseconds an operation, against Go's slice queue and a ring written by hand and Rust's `VecDeque`, ahead of Go on every row and behind Rust on every row: a million pushed at the back of a new deque and then popped at the front 3.9 to 4.1, Go 4.4 to 5.0, Rust 3.1; two pushes and two pops at both ends 6.3 to 6.9, Go's ring 10.7 to 11.2, Rust 5.1 to 5.4; a push and a pop in turn at a steady size 2.7 to 2.9, Go 11.1, Rust 1.6.
- On a hundred thousand `int`s against Go's `slices` package: an insert and a remove at a place spread over the deque 7.0 µs against `slices.Insert` and `slices.Delete` at 14.0; a rotation by up to 977 places 106 ns against three reversals at 42 µs; a `Retain` pass dropping one element in 97 at 78 µs against `slices.DeleteFunc` at 111.

#### `set`

A set of values, the collection a Go programmer writes as a map in the first hour of a port.

**API.** `Set<T: Eq + Hash>`, `New`, `From`, `FromIter`, with `Insert` reporting whether the value was new, `Contains`, `Remove` reporting whether it was there, `Len`, `IsEmpty`, `Clear`, `Iter`, `Extend`, `Retain`, `Union`, `Intersection`, `Difference`, `SymmetricDifference`, `IsSubset`, `IsSuperset`, `IsDisjoint`; `set.Clone` as a function. It prints as `set[a b c]`.

**Design.**
- **A map of the values to nothing**, `map[T]()`, as Go writes a set, `map[T]struct{}`, and as Rust's `HashSet` is a `HashMap<T, ()>`: `Insert` is one `GetOrInsert` and a look at the length, so one hash, and `Iter` walks the values in the order they were inserted, as a map ranges, by the map's entries' places through `Entry`, a method every map has for a type built over one.
- **`Clear` lets the map's table go**, where Go's `clear` and Rust's keep it.
- **The algebra changes a set in place by another, which it takes and uses up.** `Union`, `Intersection`, `Difference` and `SymmetricDifference` move the other set's values in or drop them, copying nothing, the first set's order kept and new values at its end, and `IsSubset`, `IsSuperset` and `IsDisjoint` compare two lent sets, the smaller walked.
- **Why in place.** The names are Rust's `HashSet`'s and the shape is Java's `addAll`, `retainAll` and `removeAll` and C#'s `UnionWith`, `IntersectWith`, `ExceptWith` and `SymmetricExceptWith`, which change the receiver, rather than Rust's lazy walks over two lent sets: a method's returned borrow is tied to its receiver, and a walk holding two borrowed sets would need the lifetime annotation Rust writes on `union<'a>`, which Snello does not have and does not add for one package.
- **A caller who keeps the other set gives `set.Clone(ref b)`**, a function, since it asks `T` to be `Clone`, which a method of `Set` cannot, as `iter.Min` is a function; the one copy is written where it is paid. `FromIter` and `Extend` take an iterator of owned values, each once, and `Retain` is the map's.

**References.** Rust's `HashSet`; Java's and C#'s sets; Go has none.

**Measured.**
- On a million `int`s, nanoseconds an operation, against Go's `map[int]struct{}` and Rust's `HashSet`, ahead of both on every row: insert of new values 18 to 20, Go 58 to 64, Rust 51; of values present 15 to 19, Go 30, Rust 28; a hit and a miss 9.5, Go 23.5, Rust 21; a range over all 1.1, Go 8, Rust 2.6; remove 7.4 to 9.7, Go 60, Rust 31; two hundred thousand strings, one in four new, 33 to 36, Go 83 to 86, Rust 75.
- On a million `int`s against another million overlapping by half, nanoseconds a value of the set given, against Go's loops over two `map[int]struct{}`: union 35 against Go's 65, intersection 19 against 67, difference 14 against 76, symmetric difference 27 against 97.

#### `heap`

A binary min-heap.

**API.** `Heap<T: Ord>`, `New`, `From`, with `Push`, `Pop`, `Peek`, `Len`, `IsEmpty`, `Clear`, `Extend`, `Retain`, `Drain`, `IntoSorted` and `PeekMut`; `Reverse<T: Ord>`.

**Design.**
- **A binary min-heap over a slice**, in the layout and algorithm of Go's `container/heap` and Rust's `BinaryHeap`, written in Snello on `Swap`, with Rust's `Pop`, Floyd's bottom-up descent, which compares about half as often as the textbook one.
- **`Pop` returns the least element first**, as `sort` orders, and `T?` when empty, where Go's panics; a type that wants the greatest first gives itself a `Cmp` that says so, as Go's `Less` and Rust's `Reverse` do. `Reverse<T: Ord>` is a value ordered the other way round, so that a `Heap<Reverse<T>>` gives the greatest first, Rust's `cmp::Reverse`, its value the field `V`.
- **`From` builds in O(n)**, Go's `heap.Init`.
- **`Extend`** takes an iterator of owned elements and restores the order the cheaper way, Rust's `rebuild_tail`: the elements added are sifted up one by one unless they outnumber the rest, or the heap is at most 2048 elements and twice its length is less than their count times its depth, or it is larger and that is so for a depth of eleven, when it is built again whole by Floyd's construction.
- **`Retain`** compacts in place and restores the order from the first element dropped on.
- **`Drain`** hands the elements out owned in no particular order, each a pop off the slice's end, and its `Drop` empties the heap, so a `Drain` not pulled to the end leaves it empty all the same.
- **`IntoSorted`** takes the heap and sorts its slice in place, the least moved to the end of the unsorted part `n` times and the slice reversed, no allocation.
- **`PeekMut`** is a guard holding the heap `mut`, Rust's, whose `Get` lends the least element and whose `Drop` sifts it down once.

**References.** Go's `container/heap`, Rust's `BinaryHeap`, each addition on Rust's algorithm.

**Measured.**
- Two million `int`s pushed and popped (best of five): 0.20 s, against 0.25 s for a generic Go heap written the same way, 0.47 s for `container/heap` and 0.14 s for Rust's, whose sift moves a hole with unchecked indexes; on half a million strings Snello and Rust free each popped string, 0.40 s and 0.38 s, where Go's collector defers it, 0.24 s.
- On a million `int`s against Go's `container/heap`: `Extend` of a hundred thousand 11 ns an element against 32 for a `Push` each; `IntoSorted` 65 ns an element against 199 for popping every element; a `Retain` dropping one element in ten 3 ns an element against 7 for a filter and `Init`.

#### `btree`

The ordered map and set. An ordered map is the container Go programs write most often after the set; a server built on the library needs the walk from a key, and Larder needs one: redcon keeps its pub/sub subscriptions in a B-tree and walks them from a pivot.

**API.** `Map<K: Ord, V>` and `Set<T: Ord>`, keys in order, `New` and `NewSet`, with `Insert`, `Get`, `GetMut`, `Remove`, `Contains`, `Len`, `First`, `Last`, `PopFirst`, `PopLast`, `Iter` in key order, and `Range(from, to)` and `From(key)`, a walk from a given key. No zero value.

**Design.**
- **A B-tree of Rust's `BTreeMap`'s shape.** A node is one block of slots with a header of words before them, the compiler's to read and write for this package through the primitives the deque's buffer has, which gained the header, since no value of the language says "an element or nothing" without a tag beside each element, as the deque's section records.
- **One block a level.** A leaf's slots hold its keys, an inner node's each hold a key beside the child before it, and the header holds the count, the block of values and an inner node's last child, so that a search touches one block a level, as Rust's node is one allocation, where a node table and separate blocks of keys and children cost three.
- **Nodes of up to fifteen keys**, which measured fastest for scattered keys against eleven, nineteen, twenty-three and thirty-one.
- **The search.** Each node's last key is compared first, so a key greater than the node's keys passes it in one comparison, which is what makes keys inserted in order cheap, and the rest scanned in order rather than searched by halving, since the scan's branches go one way and the halving's cannot be predicted, which Rust's tree found too, and a halving without a branch on the outcome measured slower still.
- **No recursion.** An insertion splits a full node on the way down and a removal refills or merges one on the way down, so neither walks back up and nothing recurses, which keeps a task's stack bounded.
- **The walk** is a cursor holding the leaf being given and the path of inner nodes above it, shared by the map's and the set's iterators, the next entry of the same leaf costing three comparisons and no read of the tree, and a walk up to a key stops at that key's position, found once, so it holds no borrow of its bound.

**References.** Rust's `BTreeMap` and `BTreeSet` and their `range`; Go's sorted map and a Go B-tree library's `Ascend(pivot)`.

**Measured.**
- On a million `int`s, nanoseconds an operation, against Rust's `BTreeMap` and a Go B-tree library, run back to back: scattered keys, insert 83 against 104 and 106, `Contains` 67 against 98 and 88, a walk 3 an entry against 5 and 5, remove 110 against 114 and 120; keys in order, insert 15 against 56 and 20, `Contains` 37 against 39 and 38, a walk 2 against 1 and 5, remove 28 against 24 and 35.
- The rows that lose are two against Rust's tree alone, the walk and the remove of keys in order, where its iterator and its removal from the ends take paths written for them.
- Go has no ordered map, and against Go's `map` with its keys sorted when the order is wanted the walk is 3 against 74, where the hash map's own insert, lookup and delete, 60, 27 and 63, are ahead of any ordered tree's, Rust's included.

#### `slices`

The slice algorithms, as functions.

**API.** `IndexBy`, `ContainsBy`, `Min`, `Max`, `Equal`, `Retain`, `Dedup`, `Fill`, `Concat`, `Repeat`, `Chunks`, `Windows`, `EachChunk`.

**Design.**
- **Functions, not methods.** These are functions over `ref []T` and `mut []T`, as `sort`'s are, since a method on `[]T` is the compiler's, written in the backend and the runtime, where an algorithm over a slice is the library's to write in Snello.
- `Equal` joins them, since two slices do not compare with `==` and every reference has it; `BinarySearch` is `sort.Search`, in already, and `BinarySearchBy` is `sort.SearchBy`.
- `Retain` and `Dedup` work in place by swaps into the gap and one `Truncate`; `Concat` and `Repeat` are allocated once at their final length. `Repeat` returns `([]T)?`, as `strings.Repeat` returns `string?`: `None` for a negative count, or one whose elements an `int` cannot count or no address can hold, which the compiler's `rawFits` reports from the element's size, so a count no memory holds is refused and never panics.
- `Chunks(n)` and `Windows(n)` are walks lending `ref []T` pieces; `EachChunk(n, f)` gives `mut []T` pieces to a callback, since a walk cannot lend for changing (the shapes under the borrow checker, above).
- `Sort` is stable, which the slice's methods say once.

**References.** Go's `slices` package and Rust's slice methods: `binary_search`, Go's `slices.BinarySearch`; `Dedup` and `Retain`, Rust's, Go's `slices.Compact` and `DeleteFunc`; `Min` and `Max`, Go's `slices.Min` and `Max`; `Concat` and `Repeat`, Go's; `Fill`, Rust's, Java's and C#'s; `Chunks` and `Windows`, Rust's, Go's `slices.Chunk`.

**Measured.** On a million `int`s against Go's `slices`, nanoseconds an element: `Retain` dropping one in ten 0.7 against `DeleteFunc` 2.5, `Concat` of three slices 0.9 against 1.7, `Dedup` of runs of three 0.9 against `Compact` 0.7, the one losing row, since the compaction swaps each kept element into the gap where Go's copy loop assigns it, and a swap is what keeps an element that owns memory whole.

#### `maps`

The map's algorithms.

**API.** `Keys` and `Values`, walks over a map's keys or its values lending each in insertion order over `Entry`; `Extend` from an iterator of owned pairs; `FromIter`; `Equal`. The map's `Retain` is predeclared (above).

**The reasoning.** `Equal` is `slices.Equal`'s counterpart: the lengths, then each entry of the one looked up in the other and its value compared by `Eq`, whatever the order of insertion. It is a function and not `==`, which stays refused on a map and a slice: a comparison that walks both, hashing every key, is written as a call, where its cost is read. It borrows both maps and copies nothing. A type declared over a map that wants `==` lists `Eq` and writes it, in one line, with `maps.Equal`.

**References.** Go's `maps.Keys`, `Values`, `Insert`, `Collect` and `Equal`; Rust's `keys`, `values`, `extend`, `collect` and `==`.

**Measured.** A walk over a hundred thousand keys costs 1.2 nanoseconds a key where Go's `maps.Keys` costs 7.

#### `sort`

**API.** `Sort`, `SortBy`, `Search`, `SearchBy`, `IsSorted`.

**Design.** `sort.Sort` is the slice's `SortBy` with the element type's `Cmp`, the driftsort of the slice's methods; `SearchBy` beside `Search` searches by a function.

#### `iter`

The iterator trait and its adapters, and `range` over an iterator.

**API.** `trait Iterator<T> { func (it mut Self) Next() T? }`; the adapters `Map`, `Filter`, `Take`, `Skip`, `Enumerate`, `Zip`, `Chain`, `TakeWhile`, `SkipWhile`, `FlatMap`, `Rev`; the consumers `Count`, `Fold`, `Any`, `All`, `Find`, `Collect`, `MinBy`, `MaxBy`, `Last`, `Reduce`; `DoubleEnded<T>: Iterator<T>` with `NextBack() T?`; `iter.Min`, `iter.Max` and `iter.Over` as functions, `iter.Slice<T>`.

**Design.**
- **`range` over any value with `Next`, by its shape.** The walk over an arena needed what no collection of the library had: a `range` over something that is not a slice, map, string or channel. The language had put it off for an iterator trait, and a trait could not carry it then, since a type argument could not hold a borrow and an arena yields `(Index<T>, ref T)`. So `range` takes any value whose type has `Next` on a `mut` receiver returning `T?`, as Go 1.23 ranges over a function by its shape and Rust's `for` calls `next`.
- **How the loop takes it.** One variable is the item, two the parts of a pair, the iterator from a method of the collection, `a.Iter()`, as Go's `maps.All` and Rust's `iter` give theirs; what the iterator borrows is lent for the loop, an iterator variable is lent `mut` or consumed as a slice is, and one made for the loop is dropped after it (`00-syntax-conventions.md`).
- **The trait.** The four rules of "A type argument that holds a borrow" in `00-syntax-conventions.md` let a type argument hold a borrow, and package `iter` declares the trait, as Rust's `std::iter` and Go's `iter` place theirs, with the adapters and consumers as default methods and each adapter's type in `iter`, named as Rust names them. `Enumerate` gives `(int, T)`, `Zip` gives `(T, V)`, and `Collect` gives `[]T`, a slice of borrows over borrowed items, used while the source lives as `s.Lines()`'s is.
- **The test for a name.** Each adapter and consumer is in at least three of Rust's `Iterator`, Swift's `Sequence`, Java's `Stream` and C#'s LINQ, since every name added is one more for a learner. Rust's `Cloned` and `Copied` are in Rust's alone, and `Map(func(s ref string) string { return s.Clone() })` is the same in one line, so they are left out, as are the 60 more of Rust's. A name that is one line over an existing method stays out too, the one-line rule.
- **Taking and lending.** An adapter takes the iterator it wraps by value and a consumer lends it `mut`, so `it.Count()` leaves `it` to its owner and `d.Iter().Count()` lends a temporary; `Filter`, `Any`, `All` and `Find` take their test as `func(ref T) bool`, the item lent to it, as Rust's do.
- **Every iterator of the library lists the trait**, while `range` stays by shape, so a type with `Next` and no `impl` still ranges: `deque.Iter<T>` and `set.Iter<T>` are `iter.Iterator<ref T>`, `arena.Iter<T>` an `iter.Iterator<(arena.Index<T>, ref T)>`, `json.Elements` an `iter.Iterator<json.Node>` and `json.Members` an `iter.Iterator<json.Member>`.
- **A value the loop pulls from.** Go's `iter.Seq` is a function the loop calls back, with no adapters in Go's library; Snello's iterator is a value the loop pulls from, as Rust's and Swift's are, which a chain of adapters needs and which compiles, each instance a type of its own, to the loop written by hand.
- **`Fold` is not overridden.** A chain ending in `Fold` costs up to twice the loop by hand, 0.55 ns an item against 0.29 over a slice and 0.48 against 0.39 over a deque (`bench/iterators.snello`), since the loop is vectorized and a loop that leaves from inside is not. Rust closes that gap by overriding `fold` in each adapter with a call of the inner iterator's, which here would need a type to override a trait's generic default method, a feature the language does not have. It is left out: the chain is already twice as fast as Go's loop by hand, 1.26 ns, the gain would reach only a chain ending in `Fold`, and the feature would be one more rule for every trait.
- **The completed subject.** The test admits the adapters `TakeWhile`, `SkipWhile` and `FlatMap`, the consumers `MinBy`, `MaxBy`, `Last` and `Reduce`, which is `Fold` with the first item as its start, and `Rev`, iteration from the back, over a second trait `DoubleEnded<T>: Iterator<T>` with `NextBack() T?`, Rust's `DoubleEndedIterator`.
- **`Min` and `Max` are functions**, `iter.Min(mut it)`, since a default method cannot ask more of the trait's `T` than the trait does, and `T: Ord` is more. A borrow is no type that implements a trait, so over borrowed items `MinBy` and `MaxBy` compare, with the same function as over owned items, since a borrow of a borrow is a borrow of its target (`00-syntax-conventions.md`), and `Reduce` follows a `Map` to owned items, since a combiner that returns one of two borrows has two borrowed parameters, which no function may.
- **`Rev` turns the source round.** A struct lists its traits once, so an adapter cannot be double-ended only when what it wraps is, where Rust's adapters are through conditional implementations: `Rev` turns the source round and the adapters follow, `iter.Over(ref xs).Rev().Map(f)`. A slice had no iterator, a loop ranging over it directly; `iter.Over(ref xs)` gives one, `iter.Slice<T>`, double-ended as the deque's `Iter` now is.
- **Left out by the test:** `Flatten`, `StepBy`, `Peekable`, `Inspect`, `Cycle`, `Position`, `Nth` and `Partition`; `Sum` is `Fold(0, ...)` in one line and `ForEach` is `range`, so both stay out by the one-line rule. A set, a map or a deque made from an iterator is a constructor of that package, `set.FromIter(it)`, since `Collect` cannot choose its result by the type wanted.
- **Two items of one iterator may be held at once.** Building it found the checker tying an iterator's item to the iterator itself, `a := it.Next(); b := it.Next()` refused as a second `mut` borrow of `it`, where the package's own words promise that "a consumer may hold every item at once": a method's result borrowed its receiver by rule 3 of `00-syntax-conventions.md`, though the implementation's word says the result holds only what the receiver holds.
- **How the checker reads it.** The checker now reads a word-keeping method's result out of what the receiver and the arguments hold, as it reads a generic call's, where the review found the arguments followed by neither: a method returning what a by-value `Self` parameter holds, copied to a local first, compiled on main and freed under its caller (`word-argument-held`); through a `mut` borrow of the iterator the checker stays conservative and lends the borrow variable. A `Next` on a type that lists no trait keeps tying its items to the receiver, since nothing says otherwise (`iter-item-ties-receiver`).

**References.** Rust's `Iterator` and `DoubleEndedIterator`, Swift's `Sequence`, Java's `Stream`, C#'s LINQ; Go 1.23's range over a function.

#### What building the collections found

- **An element is a place whatever its index.** Building the deque found an element reached by an index that calls, `d.buf[d.slot(i)]`, copied for a `match ref` of it, and the copy dropped while the deque still held the string, and the review found the same of an element of a call's result: an element is a place whatever its index and whatever its collection, the index saved once and a call's result held for the statement, and `compiler/internal/backendtest/testdata/borrow-index.snello` holds every form in a debug build.
- **`Entry` below 0.** The review also found `Entry` reading before a map's block for a place below 0, which now starts at 0.
- **The names reached for next.** `heap.Reverse`, `rc.TryUnwrap`, `Counter.Swap`, `WaitGroup.Spawn` and a walk over an arena came with the deque and the set, each the name reached for next, as their sections record them with their measurements.
- **Zero-length arrays.** `empty-array.snello` holds the literal of a zero-length array, which the deque's `[0]T` is, its zero value and a field of one in a generic struct.

### Text

#### `strings`

The text functions beside the string's methods, and the string's reader, builder and replacer.

**API.** `Builder`, `Reader`, `NewReader`, `Replacer`, `NewReplacer`, `Repeat`, `Join`, `ToLower`, `ToUpper`, `ToTitle`, `EqualIgnoreCase`, `Fields`, `IndexRune`, `ContainsRune`, `IndexFunc`, `LastIndexFunc`, `ContainsFunc`, `TrimFunc`, `TrimLeftFunc`, `TrimRightFunc`, `FieldsFunc`, `Map`, `ToValidUTF8`.

**Design.**
- **`Builder` is an `io.Writer`**, so that `fmt.Fprintf(mut b, ...)` writes into it, as Rust's `String` implements `fmt::Write` and Go's `Builder` is an `io.Writer`. `Builder.Grow(n)` makes room for `n` more bytes, so that the writes after it do not reallocate; `n <= 0`, or an `n` no `int` can add to the length, does nothing, since it is a hint; at most one reallocation, to the larger of twice the capacity and the length plus `n`, the growth `Push` has. `strings.Builder.WriteRune(r rune)` appends the rune's UTF-8 bytes, and U+FFFD for a value that is not a code point.
- **`Repeat` is Go's**, one allocation filled by doubling copies, and `Join` writes into one buffer the result takes over, with no copy after.
- **`NewReader(s string) Reader`** is an `io.Reader` over the string's bytes, which `bufio` and `io.Copy` read: the string, which it owns, so that `bufio` can hold it, a type argument holding no borrow, and an offset; each `Read` copies what fits with `memcpy`, and returns zero at the end, as `io.Reader` says. `strings.Reader` implements `ReaderAt` too.
- **`Reader`'s `ReadByte() byte?`, `ReadRune() (rune, int)?`, `UnreadByte() bool`, `UnreadRune() bool`, `Seek(pos io.SeekFrom) Result<u64, io.Error>`**: one byte or one rune at a time, `None` at the end; a step back over the last byte, or over the rune the last `ReadRune` gave, reporting whether it could; a move to a position from the start, the current one or the end, which fails before the start and is allowed past the end, as `io.Seeker` says of a file. It keeps the offset and the width of the last rune; reading a string cannot fail, so the reads give options where `bufio.Reader`'s, over a source that can, give a `Result` of one.
- **`NewReplacer(oldnew ...ref string) Replacer?`, `Replacer.Replace(s) string`**: many replacements in one pass, at each position the first pair, in the order given, whose old string starts there, the pass moving past the match, so matches never overlap; `None` for an odd count, where Go panics. `Replace` alone, with no `WriteString`, since a `Writer` is handed the result.
- **The replacer's three shapes are Go's, with the scan made cheap.** Every old and new one byte: a 256-entry table mapped over a copy of the text in the runtime. Every old one byte: a table of pairs. Otherwise a trie of the old strings whose root is a 256-entry table answering a one-byte old string at once.
- **How the two latter scan.** They walk to the next byte some old string starts with by one runtime call, a word of eight bytes at a time for up to four such bytes and a 256-entry table past that, and copy the runs between whole. An empty old string matches before every rune and at the end, as `ReplaceAll` places it, a pair given before it taking a position alone and one given after it still matching there, as Go's does.
- **The searches over runes**: `IndexRune` and `ContainsRune`; `IndexFunc`, `LastIndexFunc`, `TrimFunc`, `TrimLeftFunc`, `TrimRightFunc` and `FieldsFunc`, over a predicate on runes; `ContainsFunc` beside `IndexFunc`, as every search by a predicate is a function of `strings`; `Map(f, s)`, a string of each rune passed through `f`, a negative result dropping the rune; and `ToValidUTF8(s, rep)`, each run of stray bytes replaced.
- **Case is Unicode's full case mapping.** `strings.ToUpper` and `ToLower`, and the string methods `s.ToUpper()` and `s.ToLower()`, apply `SpecialCasing.txt`'s mappings that hold in every language, so `"straße"` upper-cases to `"STRASSE"` and a string may change length, and lower-case a capital sigma to the final form `ς` at the end of a word, the one condition of the file that depends on context and not on language, as its rule `Final_Sigma` defines it from the `Cased` and `Case_Ignorable` properties. The rune functions keep the simple mappings, since a rune maps to one rune.
- **`strings.ToTitle` is Unicode's toTitlecase of text**: in each word, by the word boundaries of annex 29, the rune that starts it to its full title mapping and every other rune to lower case, so `"straße ﬁx"` is `"Straße Fix"`. A word starts at its first cased rune or letter, number or symbol, the start ICU adjusts to by default, so `"3RD"` is `"3rd"` where the standard's bare rule, the first cased letter, would give `"3Rd"`, and a quote before a word is passed over, `"'tis"` is `"'Tis"`; applying a rune's title mapping to every letter, which the first form gave, gives `"STRASsE"`, which no reader wants.
- **`strings.EqualIgnoreCase(s, t)`** compares by full case folding, statuses C and F, so `"Straße"` and `"STRASSE"` are equal, Unicode's default caseless match.
- **Not added:** `Compare` (`Cmp` and `<` are the string's), `Reader.WriteTo` (it stays out as for `bytes`).

**References.** Go's `strings` and Rust's `str` (`split_whitespace`, `rsplit`, `rsplitn`, `matches`, `strip_prefix`, `char_indices`); Unicode's `SpecialCasing.txt` and annex 29.

**Measured.**
- `Fprintf` into a `Builder`: 30 ns a call for a short format against Go's 71 (`BenchmarkFprintf` of the package's tests, against a Go program of the same loop).
- The replacer on 920 KB of text with three one-byte olds a line: 0.70 ns a byte against Go's 0.91; with no match 0.19 against 1.05; one two-byte old a line 0.76 against 1.72.

#### `bytes`

A growable buffer of bytes, and the text methods on `[]byte`.

**API.** `Buffer`, `NewBuffer`, `NewBufferString`, with `Cap` and `Available`; on `[]byte`, the predeclared `Find`, `FindLast`, `Count`, `HasPrefix`, `HasSuffix`, `Trim`, `TrimSpace`, `TrimPrefix`, `TrimSuffix`, `ToUpper`, `ToLower`, `Fields`, `Lines`, `Split`, `SplitN`, `SplitOnce` and the twins of the string's everyday methods.

**Design.**
- **`Buffer` is Go's**: one slice and an index where reading has got to, with Go's rule for the bytes that were read: when the slice is full, those not read yet move to its start only if they fill at most half of it, and otherwise the slice grows, so that a queue with a long backlog does not move it on every write.
- **Where it differs from Go's**, which it is fuzzed against on any sequence of its operations: Go's `UnreadByte` steps back into bytes it should not, after a `Grow` and after a line read that found nothing, where this one returns `false`; the writing methods that cannot fail return nothing, as `strings.Builder`'s do, and the reading ones give an option where Go returns `io.EOF`.
- **`Cap`** is the slice's capacity, the bytes read included, and **`Available`** the room after the bytes written, as Go's. `AvailableBuffer`, which lends that room as an empty slice to append into and hand back to `Write`, stays out: the slice would be a borrow of the Buffer, and passing it to `Write`, which takes the Buffer `mut`, is what the borrow rule refuses, as it ends `Bytes()`' lend at the next call.
- **The searches on `[]byte` are its methods**, written in the compiler over the string's routines run on the bytes as a string view, since a string and a byte slice have one layout, so a parser reads bytes with no string between. `Find` and `FindLast` of a run stand for the string's `Index` and `LastIndex`, since `Index` and `Contains` stay the slice's, of one byte, as on every slice. `TrimPrefix` and the trims lend views of the slice, `ToUpper` and `ToLower` make owned slices, and `Fields`, `Lines`, `Split`, `SplitN` and `SplitOnce` lend views, a slice of string views made one of byte views by marking each piece a view.
- **Left out:** `ReadFrom` and `WriteTo`, which serve Go's `io.Copy` a run-time interface check Snello's has no counterpart for.

**References.** Go's `bytes`; the string's own routines.

**Measured.**
- Ten million writes of eight bytes, each followed by a read of seven: 0.02 s and 58 MB, against 0.06 s and 84 MB for Go's.
- The text methods against Go's `bytes` on a megabyte of text: `Fields`, `Split`, `ToUpper` and `Count` two to six times ahead, `Lines` 0.14 ns a byte against Go's 0.27 once the newlines were counted a word at a time.

#### `strconv`

Numbers and quoted text, read and written.

**API.** `Atoi`, `Itoa`, `ParseInt`, `ParseUint`, `FormatInt`, `FormatUint`, `AppendInt`, `AppendUint`, `ParseFloat`, `ParseFloat32`, `FormatFloat`, `FormatFloat32`, `AppendFloat`, `AppendFloat32`, `ParseBool`, `FormatBool`, `AppendBool`, `Quote`, `Unquote`, `AppendQuote`, `Error`, `Kind`.

**Design: writing.**
- **The `Append` functions** write what the `Format` functions return after the bytes of a `mut []byte`, so a line of numbers is built with no string between, which the library's own rule needs, that a builder is given each piece and never a string joined for it. The integer's digits and a float's shortest form or fixed form of at most eighteen digits are made on the stack and copied once, and `AppendInt` and `AppendUint` report `false`, writing nothing, for a base outside 2 to 36.
- **The fixed form** makes as many digits as the number can have before its point, read from its binary exponent, and the precision after it, by one unrounded scaling cut at the precision and rounded half to even, so no digit is made twice; past eighteen digits every digit is worked out exactly.
- **Integers are written as Go's `formatBits` writes them**, two digits a step from a table in base ten, by shifts in a base that is a power of two and by division in any other, and 0 to 99 are views of the table, as Go's small numbers are.
- **A helper is kept small enough to inline everywhere.** A helper the digits are written by is kept small enough that the optimizer inlines it at every call whatever module it is compiled in: `writeQuad` writes its four digits through a view of the four bytes, one check of the range for the four stores', which took it from a cost of 285 to 85 against the inliner's 225, after it was found a call in every number, the shortest float then behind Go's.
- **`FormatInt` and `FormatUint` return a `string?`**, `None` for a base below 2 or above 36, where Go's panic and Rust's `from_str_radix` panics on the same mistake; `ParseInt` returns an `Error` whose `Kind` is `Base`.
- **`FormatFloat(f, prec)` writes `prec` digits after the point**, however many, as Go's does, and the shortest text for a negative `prec`. Every digit is exact, since an `f64` is a whole number times a power of two no smaller than 2⁻¹⁰⁷⁴ and 2⁻ᵏ has exactly k digits after its point, so the digits are worked out to the 1074th and zeros make up the rest with no arithmetic.
- **Of Go's four arguments** the format is a byte that can be wrong, the size is the type, `ParseFloat32` and `FormatFloat32` being the `f32` pair, and an exponent with a precision is `fmt`'s `%.2e`.
- **Not added:** `QuoteRune`, `QuoteToASCII`, `QuotedPrefix`, `CanBackquote`: `%q` on a rune and `Quote` cover the everyday cases; the rest wait for a need.

**Design: reading.**
- **`ParseInt(s, base)` and `ParseUint` read an `int` and a `uint`** and take no size in bits: a narrower type is a comparison with its limit, which `math` declares typed.
- **A float is read by Go's own steps**: the digits into an integer of at most nineteen and a power of ten, an exact product or quotient when both fit a float, else unrounded scaling, one 128-bit multiplication by the power of ten from the table floats are printed with, and exact decimal arithmetic for the texts of more digits whose rounding the digits left out could change. It is written in Snello over the table of powers of ten `runtime/mkpow10.go` writes into `std/strconv/pow10.snello`, nothing allocated, and an `f32` rounded once, with its measurements against Go's in chapter 14 of the book.
- **Why not `strtod`.** When the text went to the C library's `strtod` through a copy made for its ending zero, sixteen million calls took 0.83 s against Go's 0.52 s, and the result depended on the program's locale.
- **A range is a number's.** Text that is no number is `Syntax` however large the digits it starts with, after a fuzz test found `Atoi` answering `Range` for `9270000000000000000A`, where Go answers `Syntax` for that text and `Range` for one with a few digits more, so that a program which clamps on `Range` never clamps on text that was no number. Go and Rust report the range as soon as the digits pass it.
- **No flag in the hot loop.** The loop that reads the digits leaves at the first one past the largest `u64`, as Go's does, and the rest of the text is then only checked, digits and underscores, so that no flag is carried through the hot loop: when a flag was, and the function stayed a call, `ParseInt` of hexadecimal text took 23.3 ns against Go's 16.3; 15.6 since, its number returned with the code as a tuple and not through a pointer.
- **`ParseFloat` reads Go's grammar**, underscores and hexadecimal floats with their `p` exponent included.
- **`Unquote` reads Go's three literals** and refuses the empty character literal, `''`, which Go's takes for the empty string and Snello's scanner refuses.
- **`strconv.Error` has `Kind()`**, `Syntax`, `Range` or `Base`, read from its message, Go's `ErrSyntax` and `ErrRange` and the base Go reports without a name; it lists `Clone`.
- **Fuzzed against Go.** `ParseFloat`, `Atoi` and `Unquote` take text a program does not control, and each has a fuzz test, `std/std_test.go`: Go's fuzzer asks a Snello program, built with the runtime's checks, what the library makes of a text and holds the answer to Go's `strconv`'s for the same text, so that the library is exercised as a program reaches it and the fuzzer is steered by the coverage of the reference. No job in CI runs them: a campaign is run by hand, ten minutes a function, and an input it finds is fixed and kept as a seed of the fuzz test and a case of the package's tests.

**References.** Go's `strconv`; Russ Cox, "Floating-Point Printing and Parsing Can Be Simple And Fast".

**Measured.** By the package's benchmarks, the median of five runs, nanoseconds a call, against Go's `Append` functions, on an Apple M1 MacBook Pro of eight cores, macOS 27.2.1, Apple clang 21 and Go 1.27.4: `AppendInt` of -123456789 5.6 against 8.7, the shortest form of 123456.789 32.5 against 37.8, the same with three decimals 29.1 against 32.0, a quoted string with a tab 34.6 against 62.6. Every row of the `Append` functions is ahead of Go's.

#### `unicode`, `unicode/utf8`, `unicode/utf16`, `unicode/norm`, `unicode/segment`

Unicode text, whole: its encodings, its character properties, its case, its normalization and its segmentation. Text layout, line breaking and bidirectional ordering, and locale, collation and a language's own casing rules such as Turkish dotted i, are subjects of their own, not this one's.

**The tables.** Every table is written by `runtime/mkunicode.go` from Unicode's own files at 18.0.0, checked in under `resources/ucd/18.0.0/` so that the tests read them offline, and every algorithm is tested against the test files Unicode publishes for it, read by the runtime's tests. The meaning of each function is Unicode's, not another language's.

**`unicode`, the properties.**
- **The classes by general category:** `IsLetter`, L; `IsTitle`, Lt; `IsMark`, M; `IsNumber`, N; `IsDigit`, Nd; `IsPunct`, P; `IsSymbol`, S; `IsControl`, Cc; `IsGraphic`, L, M, N, P, S or Zs; `IsPrint`, a letter, mark, number, punctuation or symbol or the ASCII space, the table `%q` uses; `IsSpace`, the `White_Space` property, the table `Fields` and `Trim` use.
- **The derived properties beyond a category**, as Rust's and Java's case tests read them: `IsUpper` and `IsLower`, the derived `Uppercase` and `Lowercase`, which take in `Ⓐ` and `ª` beside the letters of Lu and Ll; `IsAlphabetic`; `IsIDStart` and `IsIDContinue`, `XID_Start` and `XID_Continue`, the identifiers of annex 31; and `IsEmoji`.
- **Values:** `DigitValue(r) int?` and `NumericValue(r) f64?`, a decimal digit's value and any number's, `0.5` for `½`, by `DerivedNumericValues.txt`, which adds to `UnicodeData.txt`'s values the ones Unihan gives the ideographs, `5` for `五`. `Version`, the standard's version the tables are written from. `Category(r) string`, the two letters of the general category, `Cn` for an unassigned code point.
- **Scripts:** `Script(r) string`, the rune's script by `Scripts.txt`'s long name, `Latin`, `Han`, `Common`, and `Unknown` for an unassigned code point; `ScriptCode(r) string`, its four-letter code from `PropertyValueAliases.txt`, `Latn`; and `InScript(r, name) bool`, by either.
- **The mappings:** `ToUpper`, `ToLower` and `ToTitle`, the simple one-to-one mappings, the ones `strings.ToUpper` used before full case mapping, and `CaseFold`, the simple case folding of `CaseFolding.txt`, statuses C and S, which maps every rune of a case-insensitive class to one rune of it.
- **Sets, for a program that compiles a class of runes**, as a regular expression does: `CategoryRanges(name) ([]Range)?` and `ScriptRanges(name) ([]Range)?`, the code points of a general category, a group of them (`L`, `LC`) or a script as sorted, merged `Range{Low, High}`s, and `SimpleFold(r) rune`, the next code point of `r`'s orbit, those with the same `CaseFold`, wrapping round, so that a class for `(?i)k` finds `k`, `K` and U+212A.
  - **Names.** A name is the two letters, the group's letter, the long name or an alias of `PropertyValueAliases.txt`, or a script's name, code or alias, matched by Unicode's loose matching, rule LM3 of UAX #44: case, spaces, underscores, hyphens and a leading "is" ignored. A script Unicode names that no code point has, `Katakana_Or_Hiragana`, which only `Script_Extensions` uses, gives no ranges; a name of nothing gives `None`.
  - **Where the data is.** The ranges are read from the runtime's own tables, the general categories' and the scripts', through two natives that give a table's length and one entry. Reading an entry is not library logic, and the tables are not kept twice; the choice of entries, the gaps a table leaves out (Cn, Unknown) and the merging are Snello. The names and the fold orbits are no table of the runtime's, so `runtime/mkunicode.go` writes them into `std/unicode/tables.snello`: the names' loose keys with the categories each names as a mask, and the orbits as a two-stage table, the Unicode Standard's for a lookup by code point (chapter 5, "Data Structures for Character Conversion"), a block of deltas found by the code point's high bits and the delta by its low six, equal blocks kept once.
  - **Measured** on an Apple M1, macOS 27.2.1, Go 1.27.4: `SimpleFold` 4.6 ns over ASCII's letters in turn against Go's 5.7, and 3.6 ns over code points spread across three planes against Go's 17.3, where a binary search over the orbits took 30.7 for both; `CategoryRanges("L")` 7.6 µs and `ScriptRanges("Latin")` 2.7 µs, paid once when a class is compiled. Go has no counterpart to the last two: it exports its range tables.
- **Checked whole.** A test checks every one of the 1,114,112 code points against the same files; the categories are tables of runs beside the case and space tables, searched by halving. `TestUnicodeRanges` asks every name and alias of the two properties, as written and loosely, and every code point's next in its orbit, and compares each answer with `UnicodeData.txt`, `Scripts.txt`, `CaseFolding.txt` and `PropertyValueAliases.txt`, read by the test on its own.

**`unicode/utf8`, the encoding.**
- `RuneError`, U+FFFD; `RuneLen(r) int`, the bytes the rune takes, or -1 for a value that is not a code point; `AppendRune(p mut []byte, r rune)`, which appends the encoding, named apart from an encoder writing into a buffer of fixed size since the slice grows instead.
- `DecodeRune(p ref []byte) (rune, int)` and `DecodeRuneInString(s ref string) (rune, int)`, the first rune and its width, `(RuneError, 1)` for a byte that does not start a valid sequence and `(RuneError, 0)` for empty input; `DecodeLastRune` and `DecodeLastRuneInString`, the rune that ends the bytes.
- `UTFMax`, 4; `RuneSelf`, `0x80`; `ValidRune`; `Valid` and `ValidString`, whether the bytes are UTF-8 throughout; `RuneCount` and `RuneCountInString`, without allocating; `FullRune` and `FullRuneInString`, whether the bytes begin with a whole rune or could; `RuneStart`, whether a byte starts a rune.
- It was the library's first package two levels deep, so the embedded library and the importer take a path of two elements, `unicode/utf8`, under `std/unicode/utf8/`.

**`unicode/utf16`, the other encoding**, for a program that speaks to a system or a format in UTF-16: `IsSurrogate`, `RuneLen`, `EncodeRune(r) (rune, rune)`, `DecodeRune(r1, r2) rune`, `AppendRune(p mut []u16, r)`, `Encode(s ref []rune) []u16` and `Decode(s ref []u16) []rune`, an unpaired surrogate read as U+FFFD; and `EncodeBytes(s, order, bom)` and `DecodeBytes(p, order)`, between a string and UTF-16 bytes in either order, a byte-order mark read and dropped, which is what a program reading a UTF-16 file needs.

**`unicode/norm`, normalization.**
- `enum Form { NFC; NFD; NFKC; NFKD }`; `String(f, s) string`, the string in that form, with Hangul composed and decomposed by its algorithm; `IsNormalString(f, s) bool`, by the quick check of the annex's section 9 over the quick-check values of `DerivedNormalizationProps.txt`, normalizing only for its maybe.
- Canonical decomposition, canonical ordering by combining class, and composition with the exclusions `DerivedNormalizationProps.txt` lists as `Full_Composition_Exclusion`, as the standard's annex 15 defines them, checked against every line of `NormalizationTest.txt`, and every code point the file does not list normalizing to itself.

**`unicode/segment`, text boundaries**, annex 29 whole.
- `Graphemes(s)`, what a reader sees as one character, a flag, an emoji with its modifiers, a consonant cluster of an Indian script; `Words(s)`; and `Sentences(s)`; each the pieces of `s` in order, borrows into it as `strings.Fields` gives, which join back to `s`.
- `Count(kind, s)` and `Next(kind, s, at)`, for counting and walking by offsets without the slice, `Next` an `int?` that is `None` where no segment starts, at the end or outside the string; and `IsWord(piece)`, a piece with a letter or a number.
- Checked against every line of `GraphemeBreakTest.txt`, `WordBreakTest.txt` and `SentenceBreakTest.txt`.

**The runtime's side.**
- The tables and their lookups are in `unicode.c`, generated; the bindings of `unicode` and `unicode/utf8` in `rune.c`, and the full case mappings of the predeclared `ToUpper` and `ToLower` in `string.c`, the one algorithm of text still in C, beside the lookups `strings`' Snello `ToTitle` and `EqualIgnoreCase` read, each package's functions without a body bound to them.
- Normalization and segmentation are Snello, in `unicode/norm` and `unicode/segment`, over one-call lookups of the tables in `rune.c`.
- Every algorithm takes time in proportion to its input: canonical ordering is a counting sort by combining class, and the sentence rules carry their state forward, both made so after the review measured the first forms quadratic.

**Runes elsewhere in the library.** `bufio.Reader.ReadRune()` returns `Result<(rune, int)?, io.Error>`, the rune and its width in bytes, `None` at the end, as `ReadByte` returns `Result<byte?, io.Error>`; a byte that does not start a valid sequence reads as U+FFFD of width one. `bufio.Reader.UnreadRune` puts back the rune `ReadRune` returned, for a scanner looking one rune ahead.

#### `fmt`

Printing, with formats the compiler checks.

**API.** `Println`, `Printf`, `Sprintf`, `Sprint`, `Fprint`, `Fprintln`, `Fprintf`, `Stringer`, `Formatter`, `State`.

**Design: what it prints.**
- **`fmt` prints as Go's does, and checks its formats when the program is compiled.** The functions are the compiler's (How the library is built): each call is lowered by its arguments' types.
- **A float prints in Go's shortest form**, `strconv.FormatFloat(f, 'g', -1, 64)`, with Go's rule for the exponent, an exponent from a million up and below 0.0001, and `+Inf`, `-Inf` and `NaN`; an `f32` with the fewest digits that read back as the same `f32`.
- **The shortest digits are found by unrounded scaling**, as Go's `strconv` finds them (Russ Cox, "Floating-Point Printing and Parsing Can Be Simple And Fast"), in Snello, `std/strconv/digits.snello`: the bounds of the interval of the numbers that read back as the float, scaled by a power of ten from the table `runtime/mkpow10.go` writes into `std/strconv/pow10.snello`, give the fewest digits.
- **Why unrounded scaling.** An audit found the first method, which tried precisions with the C library until one read back, 43 times slower than Go and longer than Go's text at 46 powers of two; the port of Ryū in the runtime's C that replaced it took 42.7 ns a float for the shortest form against Go's 39.1 and 78.3 for a fixed form against 38.4, where the Snello takes 32.0 and 32.7, on an Apple M1 MacBook Pro, macOS 27.2.1, Apple clang 21 and Go 1.27.4.
- **A float with a precision**, `%.2f`, `%e` and `%.3v`, scales the float itself to the digits asked for with the same multiply, rounded half to even on its exact value, for up to eighteen digits, and past them every digit of the float, its mantissa times its power of two worked out in decimal and rounded where the precision ends, Go's `decimal`, `std/strconv/decimal.snello`. So no float is read or written by the C library; twenty thousand doubles of every magnitude print in every one of those forms as Go prints them, and `Sprintf` of a line of four verbs is faster than Go's.
- **Why not `printf`.** When those went to the C library's `printf`, a program whose locale a bound C library had set to one that writes a comma printed `%.20f` of 1.5 as `1,50000000000000000000` and `%.20v` as `1.,5`, and `%.3f` of a number of twenty digits took 1.41 s for two million against Go's 0.22 s; 0.27 s since.
- **A float's exponent is written by hand.** When `%e` and the shortest form wrote it with the C library's `snprintf`, that call was 45% of the time of printing a float with an exponent, 0.31 s for five million against Go's 0.24 s; 0.24 s without it.
- **`%q` escapes as `strconv.Quote` does**, over the printable runes as Go's `strconv.IsPrint` defines them, a letter, a mark, a number, a punctuation or a symbol, or the ASCII space, which the runtime carries in `runtime/c/unicode.c`, written by `mkunicode.go` from the Unicode Character Database with the case tables. The quoting itself is Snello, strconv's `quoteString` and `quoteRune`, which the backend calls for `%q` and for a string inside a value printed as it would be written, and `strconv.Quote` is `quoteString`.
- **Every number is written the same way.** The backend writes a verb as a call, by name, of the text function of `strconv` or `fmt` for it, `compiler/types/text.go` naming each, `intText` for `%d` and `fixedText` for `%f`, and the text of 0 to 99 as a view of a table of the module, `sn_small_numbers`, a hundred views of constants, so that a small number printed allocates nothing.
- **What the checker loads.** The checker loads `fmt` into every package that is not the library's own, fmt being the compiler's, and `strconv` into one that prints a number or quotes, whose text the backend calls strconv for, so that a program that prints neither does not pay to check it. The checker notes, as it checks each call, whether the call prints through one of strconv's functions, by the one list of the printing forms, `types.PrintSite`, which the walk of what a program reaches reads too, the operands an assertion shows among them by the backend's own rule, `types.AssertionOperands`.

**Design: the verbs and flags.**
- **The verbs are Go's** `%v`, `%d`, `%s`, `%q`, `%f` and `%t`, and `%x`, `%X`, `%o` and `%b` for an integer in a base, `%c` for one as its character, and `%e` and `%g` for a float, with a width, a precision, the minus flag and the zero flag. `%x` and `%X` take the bytes of a string or a `[]u8` as well, which is how a digest is printed, and not a float, whose hexadecimal form nothing in Snello writes.
- **The zero flag** pads a number with zeros after its sign, and the checker refuses it on anything else, where Go pads a string with zeros; the minus flag overrides it, and so does a precision on an integer, as in Go.
- **A width and a precision are a million at most**, the bound Go's `fmt` holds one to when it is an argument, printing `%!(BADWIDTH)` or `%!(BADPREC)` past it, and since Snello's is written in the format the checker refuses a larger one, as Rust's compiler refuses one past its own bound of 65535. When the grammar read any number of digits into an `int`, `%.99999999999999999999f` wrapped to nine digits, and a precision past 32 bits reached the runtime as a negative size. strconv's text functions hold a precision to the same bound, so that what they write rests on no check but their own.
- **Text verbs go through `String` or `Error`.** The verbs a string takes, `%v`, `%s`, `%q`, `%x` and `%X`, print through a `String` or `Error` method whatever the type is declared over, and every other verb prints the value itself, which is Go's rule: `%x` of a type with a `String` is the bytes of what it returns, and `%g` of a float type with one is the float; the zero flag is refused on `%v`, `%x` and `%X` of a number that prints as text, which is no number.
- **Flags left out.** Of Go's other flags `+` is taken by an error's chain (the `Error` trait, above) and `#` and the space stay out: a prefix is written in the format, `0x%x`. `%T` and `%p` stay out, since there is no reflection and a pointer prints as its value, and `%U`, `%E` and `%G` until a program needs one.
- **Formats are checked as errors.** Since the compiler reads the format, the checker checks it against the arguments, as `go vet` does, but as an error: one grammar, `compiler/types/format.go`, serves the checker and the backend, which imports the checker's package already.
- **`Stringer` is named.** A type prints through its `String` method when it lists the trait `fmt.Stringer` after `impl`; Go matches `String() string` structurally, and a Snello trait is named, so the trait is declared in `std/fmt` and a type opts in, as it does for `Error`. A type of the library whose `String` gives its text lists it, so that printing one shows what it is and never its fields, which are the package's own: `net.Addr` prints `127.0.0.1`, `net.AddrPort` `127.0.0.1:8080`, and a `strings.Builder` the text written so far, as a `bytes.Buffer` prints what is not read yet.

**Design: `Formatter`.**
- **The gap was a type honouring a width, a precision and the flags**: `trait Formatter { func (s ref Self) Format(f mut fmt.State, verb rune) }`, where `State` gives the width, the precision and the flags as `Width() int?`, `Precision() int?`, `Minus()` and `Zero()`, takes the output as an `io.Writer`, and pads a text with `Pad`, a string's rule, or `PadNumber`, a number's. A type that lists `Formatter` prints what its `Format(f mut State, verb rune)` writes into the `State`.
- **`Format` comes first.** `fmt` calls `Format` for a type that lists it ahead of `Stringer` and `Error`, for every verb, and pads nothing it writes. The checker keeps checking formats as before, the count of arguments against verbs for every type, and lets a type listing `Formatter` take every verb, since its `Format` is given the verb, where Rust has a trait per verb; the `+` flag stays an error's.
- **Trait values and errors.** A trait value of `Formatter` prints through its table, as one of `Stringer` does, and a type listing `Error` and `Formatter` with no `Error()` has the message `Format` writes for `%v`.
- **The `State` is written in Snello**, `struct State impl io.Writer` over a `[]byte`; the compiler builds one and calls `Format` in a generated function per type, where it calls `String`, and the buffer moves into the text with no copy, since the `State` is the compiler's own temporary, gone after the call.

**`Args`, formatted arguments a library takes.** Built: `fmt.Args`, the rule of calls in the checker (`compiler/types/printf.go`), its lowering for the borrow checker, and the backend's `compiler/llvm/args.go`; `compiler/internal/backendtest/testdata/format-args.snello` runs every form, and `examples/logging` is a logger with levels.

- **The gap.** A library cannot take a format and its arguments as `Printf` does. `Printf`'s arguments were `...ref any`, which is no type a value has: the function has no body, and at each call the compiler writes the formatting of each argument by its type, with nothing about the type kept for run time. A library's function has a body that runs for every caller, so its arguments must be a value when it runs, and a value that says how to format each argument without reflection is a borrow of it beside a function the compiler chose for its type. So a logger took a finished string, `log.Info(fmt.Sprintf("served %d", n))`, which formats whether its level is on or off and is checked at `Sprintf` and not at the logger.
- **The type.** `fmt.Args`: a format and the arguments it formats, which the compiler builds where a function whose last parameter is of type `fmt.Args` is called with a format and its arguments in that parameter's place, `log.Info("served %d in %v", n, d)`. The format is a constant and is checked against the arguments at that line, with `Printf`'s messages; a call may instead pass on an `Args` it was given. The value is three words: the address of a constant table, the format and then the literal pieces around the verbs, one table a call site in the read-only data; the count of arguments; and the address of an array in the caller's frame of one pair an argument, its address and the formatting function the compiler chose for its type and its verb with the verb's width, precision and flags, written once a module for each type and verb. Nothing is allocated and nothing of the format is read when the program runs; a level that is off costs the pairs and the call.
- **It is a borrow, and lives in its statement.** It holds borrows of the arguments and of the pairs, which the call lays out for the statement, so the borrow checker holds it under the rules of chapter 6, given what the call makes of it: the lowering of the call makes the `Args` of a borrow of each argument and of the pairs, a temporary of the statement, and the messages name it: passed on by value to another function that takes one, `Info(a)` to `write(level, a)`, returned from one within the statement, and refused past it, `cannot keep a borrow of a temporary: the Args pass(...) is called with is dropped when the statement ends`, so never kept in a variable, a field or another task. A pair array laid out again when the statement runs again, in a loop, can then hold no `Args` of an earlier pass. A deferred call written with a format evaluates and lends its arguments as a deferred print does, and builds the `Args` when it runs. A logger that writes from another task formats into a string, `fmt.Sprintf(a)`, and sends that.
- **Nothing to take apart.** A library reads the format as written, `a.Format()`, for a sink that keys on it, and prints it as its text, an `Args` being a `Stringer`, and nothing else: its fields are `fmt`'s, so not the count of arguments, nor their types, nor one of them; nor can it build an `Args` of its own, which would be reflection under another name. An `Args` has no zero value and is not written as a literal.
- **The sinks are `fmt`'s own functions.** `Printf`, `Sprintf` and `Fprintf` take an `Args` as any library's function does, and a library formats one by handing it to them, `fmt.Fprintf(mut out, a)`; so do `testing.Logf` and `expect.Failf`. No sink is added: `Fprint` is taken already, by printing values with no format, as Go's is.
- **The functions with no format keep `...ref any`.** `Println`, `Sprint`, `Fprint` and `Fprintln` print values with no format, each by `%v`, and an `Args` is a format and its arguments, so the rule of calls does not describe them; they stay the compiler's, over `...ref any`. Two other ways were weighed: a second value the compiler builds, of the arguments alone, which would remove `any` from the library at the cost of a second type and rule, whose name has no precedent, the languages that print values with no format doing it through boxed values; and only formatted printing, as Rust's `println!` and C++'s `std::println` are, refused since every program prints with `Println`.
- **What `any` is.** Not a type a value has. `...ref any` marks a parameter of a function with no body that the compiler writes at each call: there, each argument has its own type, known when the program is compiled, and the compiler writes the call of the formatting function for that type, `strconv`'s for an `int`, the type's `String` for a `Stringer`, a printer written once for a struct. Nothing of the type is kept for run time, no value of type `any` exists, and nothing is boxed: it is a C++ parameter pack, each call compiled for its own arguments' types, and not Go's `any`, an interface value with its type beside it. It is why a library cannot have one, a library's function having one body for every caller, and why `Args` exists for it. A program cannot name `any` anywhere else, `any is only the type of a variadic parameter, ...ref any`.
- **What it costs.** A call of a sink with its format written at the call, `fmt.Printf("%d\n", n)`, is formatted in place as it always was, one direct call of each argument's text function and one join, which no program can tell from the walk, as C compilers turn `printf("%s\n", s)` into `puts(s)`; so `Printf` costs what it cost, and the benches show it. An `Args` passed on is walked by `fmt`'s `argsText`, in Snello: each piece and each argument's text appended to one buffer that becomes the string, an indirect call an argument, the design of Rust's `fmt::Arguments` and of C++'s `std::format_args`, which trades a direct call for code written once rather than at every call.
- **The name.** `Args` is the owner's choice for the type every library names in its signature, over the rule of full words; Rust names the same value `Arguments` and C++ `format_args`.

**References for `Args`.** Rust's `core::fmt::Arguments` and `format_args!`, a compiler-built value of the format's pieces and each argument beside its formatting function, tied to the statement by its lifetime; C++'s `std::format_args` and `std::basic_format_string` (V. Zverovich, "Text Formatting", P0645, and "std::format improvements", P2216, which checks the format at compile time); Go's `vet` printf check, which Snello's checker makes an error.

**Left out.** No `Errorf`: an error is a type with `Error()` and `Source()`, and `?` passes it on (the `Error` trait). No `Print`, which `Printf` and `Fprint` cover, and no `Sscanf`: text is read with `bufio.Scanner` and `strconv`, as Rust has no `scanf`. `Sprintln` and `Appendf` are Go's alone.

**References.** Go's `fmt` and `strconv`; Rust's `Display` with its `Formatter` and its `pad` and `pad_integral`, Go's `Formatter`, Java's `Formattable` and C#'s `IFormattable`.

**Measured.** `Sprintf` of a value under a width through its `Format`, padded by `Pad`, takes 63 ns against Go's 189 with a `Formatter` padding by hand, `%d` through `PadNumber` 24 against 77, and `Sprint` of the value 33 against 148, on an M1 MacBook Pro, 4+4 cores, 16 GB, macOS 27.2.1, Apple clang 21, Go 1.27.4, the median of three runs of two million calls.

### Input, output and the system

#### `io`

The reader and writer traits and the functions over them.

**API.** `Reader`, `Writer`, `Seeker`, `ReaderAt`, `WriterAt`, `SeekFrom`, `Error`, `NewError`, `Errno`, `Copy`, `CopyN`, `ReadAll`, `ReadFull`, `WriteString`, `LimitReader`, `LimitedReader`, `ChainReader`, `ChainedReader`, `Discard`; the kinds of an `Error`, `Other`, `NotExist`, `Permission`, `Exists`, `Refused`, `Reset`, `TimedOut`, `UnexpectedEOF`, `Cancelled`, `BrokenPipe` and `Unsupported`.

**Design.**
- **`ReadAll` is Go's**, blocks that grow by half and one copy into a slice of the exact length at the end.
- **`ReadFull` keeps Go's three outcomes**, with Go's plain end mapped to `Ok(0)` as `Read` has it, and the end partway an `Error` of the `Kind` `UnexpectedEOF`, which Go and Rust both have; it carries no count, as Rust's does not.
- **`Discard` is a type with no fields**, since a package variable is never lent `mut`: `var sink io.Discard`, a type a program can name in a field or a signature, as Rust's `Sink` is.
- **`Seeker.Seek` takes Rust's `SeekFrom`** rather than Go's `whence int`, whose values past the three mean nothing: `Start(u64)`, `Current(i64)` and `End(i64)`, and returns the position as a `u64`, as Rust's does.
- **`NewError(op, path, msg, kind)`** is how a program's own reader or writer reports a failure, since `Error`'s `Kind` is private to keep the kinds the system's.
- **An `Error` carries how many bytes a write took before it failed**, `e.Written()`, set with `e.WithWritten(n)`. Go's `Write` returns the count beside its error, and its `io.Writer` contract requires an error whenever the count falls short, so the count is never lost; a `Result` holds a count or an `Error` and not both, so the `Error` holds it, as Java's `InterruptedIOException` holds `bytesTransferred`, where Rust's `write_all` drops it. A connection and a file report it, since a write with a deadline may time out partway.
- **`ReaderAt` and `WriterAt`** read and write at an offset the caller gives, leaving the position `Read` and `Write` use where it was, so two readers share one file. `ReadAt` returns how many bytes it read, fewer than asked only at the end and none past it, as `Read` returns none at the end, where Go's returns the count with `io.EOF` and Rust's `read_at` the count alone.
- **On a file.** `os.File` implements both over the system's `pread` and `pwrite`, and on Windows `ReadFile` and `WriteFile` with the offset in an `OVERLAPPED`, and `strings.Reader` implements `ReaderAt`. `ReadAt` on a file asks the system as often as it takes to fill the buffer, as Go's does, so the count is short only at the end; on Windows a synchronous handle moves its position with a read at an offset, so the natives save the position first and put it back, as Go's `Pread` does, and a pipe or console there is refused as `pread` refuses one.
- **Offsets and appends.** An offset past 2^63 reads as the end, nothing, and is refused for a write. `WriteAt` on a file opened with `O_APPEND` fails, as Go's does, since every write of such a file goes to the end and the systems disagree on which wins: Linux appends, macOS and Windows write at the offset.
- **`LimitReader(mut r, n)`** is a `LimitedReader` that holds a mut borrow of the reader and ends after `n` bytes, so the reader stays its owner's and reads on from the limit once the `LimitedReader` is gone, where Go's holds the interface and Rust's `take` consumes; `Remaining()` is Go's `N`.
- **`ChainReader(a, b)`** is a `ChainedReader` that takes its two readers, since a value made of two borrows could not say which it lives by, the rule a function's returned borrow follows; a third is a chain of a chain, Rust's `chain`, and the name says two where Go's `MultiReader` takes any number through one interface.
- **`CopyN`** reports a source that ends first as `UnexpectedEOF` carrying the count copied, as `ReadFull` reports an end partway, where Go returns `io.EOF` beside the count.
- **`WriteString(mut w, s)`** hands the writer the string's bytes as a view through the string's `Bytes()`, with no copy, where Go converts the string for a writer with no `WriteString` of its own.
- **`Unsupported`** is a failure of a call or an option the system does not have, `ENOSYS`, `ENOTSUP` and `EOPNOTSUPP`, which Go's `errors.ErrUnsupported` takes all three of, and Rust's `ErrorKind::Unsupported`; `net.ListenOptions`' `ReusePort` on Windows is the first the library reports of its own accord.
- **Left out:** a `Pipe`, `TeeReader`, `SectionReader` and `MultiWriter` are Go's alone and stay out.

**References.** Go's `io`; Rust's `Read`, `Write`, `Seek`, `FileExt`, `take` and `chain`.

**Measured.**
- Twenty reads of a 100 MB file by `ReadAll` take 0.47 s, against 0.55 s for Go's.
- Against a Go program of the same loops, `BenchmarkCopyN` and `BenchmarkWriteString` of the package's tests being the Snello side: `CopyN` of 32 MB from a `strings.Reader` into `Discard` 0.11 ms a MB against 0.23, `WriteString` of a 47-byte line into a `bytes.Buffer` 1.2 ns a call against 5.5.

#### `bufio`

Buffered readers and writers, and the scanner.

**API.** `Reader`, `Writer`, `Scanner`, `Split`, `NewReader`, `NewWriter`, `NewWriterSize`, `NewScanner`, `Words`, `NewScannerSplit`, `ScanLines`, `ScanWords`, `ScanRunes`, `ScanBytes`; `Reader`'s `Peek`, `ReadBytes`, `ReadSlice`, `ReadRune`, `UnreadByte`, `UnreadRune`, `Discard`, `Buffered`, `Size`, `Reset`; `Writer`'s `WriteRune`, `Size`, `Reset`; `Scanner.Buffer(size)`.

**Design: the shape.**
- **Written in Snello over `io`'s traits.** `Writer<W: io.Writer>`, `Reader<R: io.Reader>` and `Scanner<R: io.Reader>` each hold a `mut` borrow of the value under them, so they are borrow-holding structs under the rules of `00-syntax-conventions.md`, lent and dropped but never stored, and `NewWriter(w mut W)` returns one tied to its one borrowed parameter.
- **They are readers and writers themselves.** `Writer` implements `io.Writer` and `Reader` implements `io.Reader`, so `fmt.Fprintln` and `io.Copy` take them; for that a type argument may hold a borrow, under the rules of "A type argument that holds a borrow" in `00-syntax-conventions.md`, which replaced a narrower exception for a function that only borrows values of its type parameter.
- **The scanner's limit.** The scanner keeps the unconsumed tail and reads a block when it has no newline, never more than its limit leaves room for, so a line past the limit is refused whatever the reader gives at a call, as Go's scanner reads into a buffer no larger than its limit; it strips `\n` and `\r\n`, and counts a last line without one. `Scanner.Buffer(size)` takes only the limit: Go's also takes the first buffer, which a Snello `Scanner` makes itself.
- **At the end of the input.** A `Reader` at the end of the input asks the reader under it again at the next call, as Go's does, so a file being appended to is read on; a `Writer` returns the error it keeps for an empty write too, and `NewWriterSize(w, 0)` is `NewWriter`.
- **A range over a scanner's lines**, as the grep example writes it, waits on the scanner listing the iterator trait; the Go idiom `for sc.Scan()` stands until then.

**Design: the buffers.**
- **The buffers are Go's**, after an audit measured the first ones, which moved a byte at a time and allocated per refill, about seven times slower than Go. A `Writer` and a `Reader` hold one block of 4096 bytes, filled and emptied by index, a `Scanner` one that doubles up to its limit and is compacted in place.
- **Bytes move in blocks** by `memmove` and a line's end is found by `memchr`, through five functions the package declares without a body.
- **Large writes go straight through.** A write or read at least as large as the buffer, when it holds nothing, goes straight through, as Go's does, and so does a `WriteString` longer than the room left, as Go's does to a writer that takes strings.

**Design: reading back.**
- **`Peek`, `ReadBytes` and `UnreadByte` are Go's**, `Peek` lending the bytes so that the compiler refuses a use after the next read, which Go's documentation can only ask for.
- **`UnreadByte` returns a `bool`**, as `UnreadRune` does, and puts a byte back exactly where Go's does: a read that gives nothing at the end of the input, or a `Peek` refused for its count, leaves it the last byte read.
- **`UnreadRune` puts a rune back only straight after the `ReadRune` that read it**, the rule of Go's documentation; Go's implementation lets a few other calls through, a refused `Peek` and some reads that give nothing, which would take Go's pending-error state to copy, and Snello keeps the documented rule.
- **Fuzzed against Go.** The `Reader` is fuzzed against Go's `bufio.Reader` on any sequence of reads, peeks and unreads over an input read in any pieces, with that one rule in the oracle. The scanner is fuzzed against Go's `bufio.Scanner`, by lines and by words, read in pieces down to a byte, under any limit.
- **`ReadSlice`** lends a line from the buffer and fails with `bufio: buffer full` on one the buffer cannot hold whole, the bytes left unread for `ReadBytes`, where Go's returns the buffer's contents with the error. Rust's `fill_buf` and `consume` are `ReadSlice` and `Discard`.
- **`Reset`** drops what is buffered and the unread state and keeps the reader, since the borrow is for the `Reader`'s life, where Go's takes a new one.

**Design: words and split functions.**
- **`Words` is a second constructor of the `Scanner`** where Go has `Split(ScanWords)`, which panics once scanning started; its words are Go's `ScanWords`', but its search resumes where it stopped, where Go's decodes the word again from its start after every read.
- **A split function.** A `Scanner` also reads what a split function cuts, `NewScannerSplit(mut r, split)`: a `func(data ref []byte, atEOF bool) Split?` given the bytes read and not scanned, returning the token as a range of them and how far to move, `Split{Start, End, Advance}`, or `None` for more input. It is Go's `SplitFunc` with the token as offsets, since a view returned could not be kept as the buffer's, and no error, since a program's splitter stops by returning `None` at the end.
- **The provided splitters.** `ScanLines`, `ScanWords`, `ScanRunes` and `ScanBytes` are provided, and `NewScanner` and `Words` keep their own searches, which resume where they stopped where a split function is given the whole of the unscanned bytes each time, so lines and words stay faster than Go's.
- **Empty data means the end.** A split function is given empty data only once the input has ended, since before that it has nothing to cut and the call would make every splitter guard emptiness; so empty data means one thing, the end, where a last unfinished token may still be answered.
- **A bad split.** A `Split` outside its data, a token past the move among them, ends the scan with `bufio.Scanner: bad split`, where Go's `Scanner` reports `ErrNegativeAdvance` or `ErrAdvanceTooFar`, and one that moves past nothing before the end asks for more input.
- **`WriteRune`** writes into the buffer with nothing allocated.

**References.** Go's `bufio`; Rust's `BufRead` with `lines` and `split`.

**Measured.**
- On a 101 MB file against Go's and Rust's: scanning lines, reading them as strings and `io.Copy` through a `Reader` are level with Go's; buffered writes make the same system calls as Go's and spend about 3 ns more a call in the program.
- Against a Go program of the same loops over a megabyte of text, `BenchmarkScanRunes` and `BenchmarkSplit` of the package's tests being the Snello side, nanoseconds a byte: `ScanRunes` 4.4 against 5.1, a splitter of a program's own cutting at commas 0.46 against 0.60. The call through the split function value is what both sides pay a token.

#### `os`

Files, directories, the environment, the process and the standard streams.

**API.**
- The process and streams: `Args`, `Exit`, `Cores`, `Stdin()`, `Stdout()`, `Stderr()`, `Getpid`, `Getppid`, `Getuid`, `Getgid`, `Hostname`, `Executable`.
- Files: `File`, `ReadToString`, `WriteString`, `Open`, `Create`, `OpenFile` and its flags, `OpenOptions`, `ReadFile`, `WriteFile`, `Remove`, `RemoveAll`, `Truncate`, `Chmod`, `Chtimes`, `Link`, `Symlink`, `Readlink`, `CreateTemp`, `MkdirTemp`; `File`'s `ReadAt`, `WriteAt`, `Stat` and `Truncate`.
- Directories and paths: `Stat`, `Lstat`, `FileInfo`, `FileMode`, `ReadDir`, `DirEntry`, `Mkdir`, `MkdirAll`, `Rename`, `Getwd`, `Chdir`, `TempDir`, `UserHomeDir`, `UserConfigDir`, `UserCacheDir`, `Abs`, `EvalSymlinks`, `WalkDir`, `Walk`, `Glob`.
- The environment: `Getenv`, `LookupEnv`, `Setenv`, `Unsetenv`, `Environ`.
- The terminal: `File`'s `IsTerminal`, `TerminalSize` and `HasColors`.
- A lock on a file: `File`'s `Lock`, `LockShared`, `TryLock` and `TryLockShared`.
- A mapped file: `MapFile`, giving a `MappedFile` with `Bytes` and `Len`.
- Watching a directory: `Watch`, giving a `Watcher` with `Events`, a channel of `Event`, each an `EventKind`, `Created`, `Changed`, `Removed`, `Renamed` or `Rescan`, and a `Path`.

**Design: the process.**
- **`Cores`** is Go's `runtime.NumCPU` under a plainer name, the processors the runtime starts a worker for, here because the system's facts live in `os` and a package for one function is not worth its name (when `bench/churn` needed a task per core and had no way to ask).
- **The standard streams are functions.** `os.Stdin`, `os.Stdout` and `os.Stderr` are functions giving a fresh handle on the descriptor, since `Read` and `Write` take `mut` and a package variable is never lent one; of the four ways weighed the function changes nothing in `io`, `fmt` or `bufio` and adds a pair of parentheses to eighteen places.
- **`Stdout` and `Stderr` hold nothing back**, as Go's do: `fmt.Println` builds its line and writes it once, straight to the descriptor, after the review of the standard library found C's buffer on standard output putting it out of order with standard error, holding back a prompt, and counting as written what a full disk refused.
- **`Executable`** asks the system once and lends the path from a block kept for the program's life, as `Getenv` lends a variable, released at a debug build's end.
- **`Getuid` and `Getgid` are `int?`**, `None` on Windows.

**Design: files.**
- **`ReadToString` reads into one block of the size the file reports**, and one byte more, as Go's `os.ReadFile` does, growing by doubling only for a file that reports none, a pipe or a file of `/proc`; the string owns that block, after a measurement found a 256 MB file read through a block doubled from 4 KB holding 768 MB at its peak, three times Go's and Rust's.
- **`OpenOptions` is `OpenFile`'s flags as named settings**, each a field with a default (`00-syntax-conventions.md`, Default field values), `Read` true and `Perm` `0o666`, opened with `Open`. Its rules are Rust's `OpenOptions`: `Append` implies `Write`, `Create`, `Truncate` and `Exclusive` (Rust's `create_new`) need `Write` or `Append`, and `Truncate` cannot go with `Append`, so a file opened for reading alone is never made or emptied, and any other combination is an invalid argument.
- **`OpenFile`'s flags have Go's names and numbers of Snello's own**, the same on every system, where Go's are the system's and differ between Linux and macOS; a flag the package does not name is an invalid argument.
- **Every descriptor is closed on exec.** Every descriptor the runtime makes, a file, a listening socket, a dialed or an accepted connection, is closed on exec, as Go makes every one, so that a program the process starts inherits none, after the review of `os` and `net` found files opened without it. A socket is made non-blocking and closed on exec in the one call that makes it on Linux, `socket` and `accept4` with `SOCK_NONBLOCK | SOCK_CLOEXEC`, and with `fcntl` on Darwin, which has no such flags; on Windows it is made by `WSASocketW` with `WSA_FLAG_NO_HANDLE_INHERIT`, so that no program the process starts inherits it, and made non-blocking with `ioctlsocket`.
- **`Create` opens read-write**, as Go's `Create` does: the measuring found that macOS's `fstat` costs 630 ns on a write-only descriptor and 345 on a read-write one.
- **`Chtimes` takes its two times as options**, each a `time.Time?`, `None` for a time left as it is, Rust's `FileTimes`, where Go reads a zero `Time` as that since 1.20: no sentinel, chapter 18's rule.
- **On Windows** a symbolic link to a directory is made as a directory link, the target resolved against the link's own directory first, and `Readlink` reads the reparse point of a link or a junction and gives the path back without the system's `\??\` prefix, Go's rules; `Chmod` keeps the owner's write bit alone, as the read-only flag.
- **`MkdirTemp` and `CreateTemp`** draw their names, try again on a taken one and word their errors in Snello (How the library is built).
- **Left out:** `Chown`, `SameFile`, `Expand` and `Pipe` are Go's alone and stay out.

**Design: Go's names, Go's errors.**
- **The names after `MkdirTemp` are Go's**, each over the system call Go makes, with Go's errors word for word, held to a Go program run on Linux and macOS: `mkdir P: file exists`, `open P: not a directory` for a `ReadDir` of a file, `rename OLD NEW: no such file or directory`, `setenv: invalid argument`.
- **`FileMode` has Go's bits and prints as Go's does**, `drwxr-xr-x`; `FileInfo` and `DirEntry` are structs where Go has interfaces, there being one kind of each.
- **`ReadDir`** reads through the C library's `readdir`, and on Windows through `FindFirstFileExW`, as Rust's does, takes each entry's kind from the directory and asks `lstat` only where the directory gives none, as Go's does, and sorts by name with the slice's own sort.
- **`MkdirAll` is Go's**: a `Stat` first, then the parents. **`Rename`** refuses a directory as its target, as Go's does. **`Getwd` is Go's**, `PWD` when it is an absolute path that names the current directory.
- **On Windows**, which keeps no permissions, a file's mode is made from its read-only flag, `0444` for a read-only file, `0666` for any other, and `0777` for a directory, `0555` for a read-only one, and a file made without the owner's write bit is read-only; `TempDir` is the system's, from `TMP`, `TEMP` or the user's profile; and a variable's name is matched with no regard to its case.
- **Paths through `filepath`.** `os` reads a path through `filepath`: `MkdirAll` finds a parent at either separator and never makes the volume, `FileInfo.Name` is `filepath.Base`, `RemoveAll` refuses a last element `.` after either separator, `MkdirTemp` refuses a pattern holding any separator, and `Getwd` trusts `PWD` only when `filepath.IsAbs` says it is absolute.

**Design: the user's directories and ids.** They are written in Snello per system, `os_unix.snello`, `os_linux.snello`, `os_darwin.snello` and `os_windows.snello`, with Go's rules, a relative `$XDG_CONFIG_HOME` refused.

**Design: the environment.**
- **`LookupEnv` returns a `string?`** where Go returns a string and a `bool`.
- **The environment is a copy**, made the first time it is asked about, with a hash index by key under the lock `sync.RwLock` is, as Go's `syscall` keeps its own. `Setenv` changes the copy and never calls the C library's `setenv`, which moves memory another thread's `getenv` may be reading, the reason Rust made `set_var` unsafe; so a bound C library reads the environment the program started with.
- **What the program started with is lent, not copied.** Those variables are copied once into one block that lives as long as the program, and `Getenv` and `Environ` hand out strings that point into it and own nothing, as a literal and an element of `os.Args` do; nothing frees or changes the block, so the string is good for as long as the program runs, and no collector is needed to say so.
- **A variable the program set owns its bytes**, which the next `Setenv` or `Unsetenv` of it frees, so a read of that one is a copy.

**Design: walking and matching.** The `path` package left out `Match` and `filepath`'s `Abs`, `Walk` and `Glob`; that was reopened, since a tool that walks a tree writes `WalkDir` and one that takes a pattern writes `Glob`, which is the second reason to join.
- **They are `os`'s.** `Abs`, `EvalSymlinks` (Rust's `fs::canonicalize`, which is in `fs` for the same reason), `WalkDir` and `Glob` ask the system, so they are `os`'s, since `os` imports `filepath` for `Base` and `Join` and a package cannot import the one that imports it; chapter B points a Go programmer there.
- **`os.Abs`** resolves a relative path against the current directory alone, and refuses one on another drive without a root, `D:notes.txt`, since that drive's current directory is the system's alone, where Go asks the system for it.
- **`WalkDir`** gives its function the path and a `Result<ref DirEntry, io.Error>`, the entry or the error that stopped a directory from being read, and takes a `Walk` back, `Continue`, `SkipDir`, `SkipAll` or `Stop(io.Error)`, Go's four answers as one enum rather than two sentinel errors.
- **`Glob`** reads its pattern in one pass, left to right, the directories reached so far matched against each element in turn, where Go recurses from the right and bounds the depth at ten thousand after a pattern written to exhaust the stack; a loop needs no bound, and a task's stack, which the compiler sizes, is never asked for a frame per element.

**Design: the terminal.** A command-line program colours its output and wraps its text only where a person reads it, and a progress bar needs the width; `cli` is the first user.
- **They are `File`'s methods**, `f.IsTerminal()`, `f.TerminalSize()` and `f.HasColors()`, since the descriptor is the file's alone: Rust's `IsTerminal` is a trait of the file and the streams, where Go's `x/term` takes a descriptor the program would have to be handed.
- **`TerminalSize` is `(int, int)?`**, columns then rows, `None` for no terminal and for one that does not know its size, a serial line or a pseudo-terminal nobody sized, where Go's `term.GetSize` returns zeros: no sentinel, chapter 18's rule.
- **`HasColors`** is Node's `hasColors`: a terminal, `NO_COLOR` unset or empty (no-color.org), `TERM` not `dumb`, and on Windows a console that already processes escapes. The library never changes a console's mode to make it so, where Rust's `anstream` turns the mode on, a change that outlives the program in the shell that ran it; under the old console, whose mode has it off, the text is plain, and under Windows Terminal it is coloured. Nothing forces colours on: `HasColors` says what the stream does, and forcing them is the program's choice, as `CLICOLOR_FORCE` is a program's.
- **The terminal of MSYS2 and Cygwin** is a pipe named `msys-` or `cygwin-` … `-pty`, read as Rust's `is_terminal` reads it, a pipe first by `GetFileType` and then its name; it is a terminal with colours and no size.
- **Raw mode is left out** until a program needs it.

**Design: a lock on a file.** Two processes coordinating over one file, a tool's lock file, a database guarding its directory.
- **The `File` holds the lock.** `f.Lock()` and `f.LockShared()` wait and return `Result<(), io.Error>`; `f.TryLock()` and `f.TryLockShared()` do not wait and return `Result<bool, io.Error>`, `false` when another holds the file. The lock is given back when the `File` is closed, by `Close` or `Drop`, as its descriptor is, and there is no `Unlock`: a resource is released by its owner's `Drop`, and the owner a program already holds is the `File`. A guard was built first, `Lock` giving a `FileLock` that borrowed the `File` and gave the lock back in its own `Drop`, as `sync.Mutex.Lock` gives a `Guard`; the owner's review found a program does nothing with such a guard but keep it alive, and that `_ = f.Lock()?` would give the lock back at once, so the `File` holds it.
- **One lock a `File` at a time.** A second `Lock` or `TryLock` on a `File` that holds one fails, `lock /run/app.lock: the file holds a lock already`, rather than wait on itself, which Windows would do and `flock` would turn into a conversion; one rule on every system.
- **Whole file, advisory, exclusive or shared**: `flock` on Linux and macOS, `LockFileEx` and `UnlockFileEx` on Windows, as Rust's `File::lock` family uses them, not POSIX's `fcntl` locks, which belong to the process and are released by closing any descriptor of the file. On Windows the lock is not advisory, by `LockFileEx`'s documentation: an exclusive lock "denies all other processes both read and write access", and the locking process's own second handle "cannot access the specified region", so `os.ReadFile` of a file a `File` of the same program holds locked fails; a shared lock "denies all processes write access", "including the process that first locks the region". The documentation of `Lock` says both.
- **Given back before the close on Windows**: the system gives back the lock of a closed handle in a time that "depends upon available system resources", and recommends an explicit unlock (`LockFileEx`), so `Drop` and `Close` call `UnlockFileEx` first.
- **The wait holds the worker's thread**, announced to the scheduler as every system call is, and a cancel of the task's scope does not end it; a second `File` of the same file in the same program waits as another process would.

**Design: a mapped file.** A search index, a log reader, a database's file, read as a slice with no read loop and no copy.
- **`os.MapFile(ref path)` gives a `MappedFile`**, not `os.Map` giving a `Map`, which would name a function and a type alike: Java's `FileChannel.map` gives a `MappedByteBuffer` and .NET's type is `MemoryMappedFile`, and `MapFile` is the verb before `File` that `ReadFile` has. It maps the whole file for reading; a writable mapping waits for a library that needs it, since a write through a borrow of a shared file is the memory model's question too.
- **`Bytes` lends the mapping** as `ref []byte`, so no slice of it outlives the `MappedFile`, whose `Drop` unmaps it; `Len` is its length. The slice is a view the runtime made, which the program never frees: `Drop` empties it as it unmaps, so the field's own drop finds nothing to free.
- **An empty file gives an empty slice** with nothing mapped, since every system refuses a mapping of no bytes, and a directory is refused, `map /tmp: is a directory`. A `MappedFile` is `Send`.
- **Shared, not private.** The mapping is `MAP_SHARED`, as Rust's `memmap2` and Go's `x/exp/mmap` map a file for reading. Measured on an Apple M1, macOS 27.2, with a C program that maps a file of 64 KiB, another program then writing a byte and cutting the file short: a private mapping on macOS keeps the bytes it was made with, the write unseen and the cut too, while Linux, in the arm64 Linux image on the same machine, shows both for either kind; a shared one shows the write and faults past the cut on both. So the design's first choice, private, would have read differently on the two systems.
- **Bytes another process writes** show to the reads after, on every system. That is safe: bytes have no invariant, a string lent from them with `Text()` is bytes, every index is checked against the mapping's fixed length, and the compiler emits no `noalias`, `readonly` or invariant-load marker for the slice, so each read reads the mapping, as in Go and Java.
- **A file cut short while mapped.** A read past the new end of a file another process cut short is a fault, `SIGBUS`, which no `Result` can carry. The runtime ends the program there, as an index past a slice's end does, with the trace and a message naming the file: `the file app.db was cut short while mapped: byte 8192 is past its end`. The runtime keeps a list of the live mappings, address, length and path, each record made once and reused, never freed, so that the handler reads it with no lock. The handler, set with the first mapping on the signal stack every worker has, finds the faulting address in the list and has the faulting thread call the function that ends the program, a call written into the context it was given, as Go's `sigpanic` is, with where the fault stopped, its `pc` and its frame, which the panic's trace starts from, so the trace runs from the function that read. A fault is told by its code: on Linux the kernel's codes are above zero and a signal sent has one of zero or below, `BUS_MCEERR_AR` among the kernel's, and on macOS a signal sent has a code from `SI_USER`, which is positive, up. A signal sent, `kill -BUS`, and a fault at any other address go where they went before the first mapping: to the program's own handler, or to the system's default, raised again to reach it; a fault the program had ignored ends it, as the system ends a program that ignores a fault it takes, where a signal sent stays ignored. The function asks the file's size: a byte the file no longer holds is cut short, and any other a page the device could not give, `the file app.db could not be read while mapped: byte 8192`. For comparison: Java's VM raises `InternalError`, Go's runtime crashes, Rust's mapping crates mark the mapping unsafe for this, and LMDB documents that its file must not be cut short while open.
- **Windows refuses to cut short a mapped file**: `SetEndOfFile` asks that every view be unmapped and the mapping closed first. There the fault is a page the device could not give, `EXCEPTION_IN_PAGE_ERROR`, a network drive gone or a disk removed, which a vectored handler answers the same way, writing the call into the thread's `CONTEXT`. Windows builds the exception's frames on the faulting thread's own stack before any handler runs, so every task of a program that uses `os.MapFile` keeps a guarded stack, which the compiler marks in the program's module from what the checker recorded and the analysis of the stack reads, for such a program alone (`06-tasks-and-channels.md`), and the landing is in place. The trace of such a fault is unwound from the fault's own registers, as Windows' x64 convention puts a frame pointer anywhere in a frame, which the handler keeps in words of the thread's own: on every system the landing is set in the context alone and writes nothing to the stack, where while the handler runs the system keeps what it needs to go on, the exception's record and the processor's state on Windows, the signal's frame on a thread without a stack for signals. A function that keeps no frame, and so has no unwind data, is stepped over by x64's rule for one, its return address at the stack pointer.
- **The landing never runs on a task's small stack.** A small stack holds what the compiler proved its task's own code uses and no more, with no guard page between it and the next, so a frame the compiler did not count would be written over another task's. A fault there lands on the scheduler's stack, below the frames that switched to the task, where every call into the C library from a small stack is moved, and the landing moves at once to the task's guarded stack, the one a panic and a cold call run on, where the lookup, the message and the panic run; anywhere else the landing is in place, below the red zone. The first review found the landing on the small stack, and `TestMapCutShort` now reads past the end from a spawned task as well as from `main`, in a debug build, whose checks see a write past a task's stack.
- **Tested** by `TestMapCutShort` in `std/std_test.go`: a program maps a file of 64 KiB, the test cuts it to nothing, the program reads its last byte and ends with the message and the line of its read in the trace; on Windows the cut is refused and the read gives the byte.

**Design: watching a directory.** A build tool, a reloader, a test runner.
- **`os.Watch(ref dir)` gives a `Watcher`** whose `Events()` is a `<-chan Event`, each `Event{Kind, Path}`, the kinds `Created`, `Changed`, `Removed`, `Renamed` and `Rescan`, the enum named `EventKind` as Rust's `notify` names it. A rename gives `Renamed` for the old name and `Created` for the new, as Go's `fsnotify` does. `Rescan` is the fifth kind the issue did not have: every system drops events under load and says so, `notify`'s rescan and `fsnotify`'s overflow, and the program lists the directory again.
- **One directory**, not the ones in it; a recursive watch is a `Watch` of each, written in Snello over it.
- **A task of the Watcher's watches.** `Watch` starts it in a `task.Group` of its own, under the caller's scope; it waits on the system as on a socket, holding no thread, reads what the system wrote in Snello, and sends each event. The `Watcher`'s `Drop` cancels the group: the task's wait ends, it closes what it held, and the channel ends once its events are taken, as a channel does when its last sender goes. A cancel of the caller's scope ends it the same way, and so does the directory itself removed, its own `Removed` the last event. Identical events in a row are joined, a write in pieces one `Changed`.
- **A watch is a hint and a listing is the truth**, which the documentation says.
- **Linux**: `inotify`, waited on by the poller, for `IN_CREATE`, `IN_MODIFY`, `IN_CLOSE_WRITE`, `IN_DELETE`, `IN_MOVED_FROM`, `IN_MOVED_TO`, and the directory's own `IN_DELETE_SELF` and `IN_MOVE_SELF`; past the queue's limit, 16,384 by default, `IN_Q_OVERFLOW` gives `Rescan`.
- **macOS**: `kqueue`'s `EVFILT_VNODE`, as `fsnotify` uses it. The directory reports that it changed and not which name, so the task lists it and compares with the last listing, a name gone whose file number is under a new name being a rename. A file's own writes need a descriptor for each file, so a directory of many files holds as many descriptors, and a file's writes are reported from when the Watcher met it: one written as it is made may show as `Created` alone. The documentation says both.
- **Windows**: `ReadDirectoryChangesW`, completed on the runtime's completion port as a pipe's read is: `FILE_ACTION_ADDED`, `MODIFIED`, `REMOVED`, `RENAMED_OLD_NAME` and `RENAMED_NEW_NAME`, the name read from UTF-16 by `unicode/utf16`; a buffer the system overflowed, a read of no bytes or `ERROR_NOTIFY_ENUM_DIR`, gives `Rescan`.

**References.** Go's `os`; Rust's `fs`, `env`, `OpenOptions`, `File::lock` and `IsTerminal`; Go's `x/term`; Node's `hasColors`; no-color.org; POSIX.1-2024 `mmap`, `flock` and `isatty`; Linux `inotify(7)`; `kqueue(2)`; Windows `MapViewOfFile`, `LockFileEx`, `ReadDirectoryChangesW` and `GetConsoleScreenBufferInfo`; Rust's `memmap2` and `notify`; Go's `fsnotify` and `x/exp/mmap`.

**Measured.**
- Against the same Go program on an arm64 Mac, the median of seven runs, Snello first: `Getenv` of a variable the program started with 14.0 ns against 18.6 ns, of one it set 19.7 ns against 19.7 ns, equal, and of an unset one 13.9 ns against 14.7 ns; `LookupEnv` 14.0 ns against 18.6 ns; `Setenv` 33 ns against 56 ns; `Environ` of 81 variables 195 ns against 205 ns, where copying each took 950 ns, and Rust's `env::vars`, which copies each, takes 6.3 µs.
- On the same machine: `Stat` 1.03 µs against 1.12 µs; `MkdirAll` of a directory that is there 1.03 µs against 1.12 µs; `ReadDir` of 10,000 names 4.85 ms against 5.70 ms; `ReadFile` of 100 MB 15.1 ms against 17.7 ms; `OpenFile` and `Close` 11.5 µs against 12.6 µs; `Getwd` 1.76 µs against 1.93 µs.
- On an M1 MacBook Pro, 4+4 cores, 16 GB, macOS 27.2.1, Apple clang 21, Go 1.27.4, the median of three runs, with `std/os`'s `BenchmarkFileStat`, `BenchmarkReadlink`, `BenchmarkChmod`, `BenchmarkCreateTemp` and `BenchmarkExecutable` beside the Go program they were held to: `File.Stat` 380 ns against Go's 437, `Readlink` 1.47 µs against 1.56, `Chmod` 10.5 µs against 10.7, `CreateTemp` with its `Close` and `Remove` 77 µs against 78, and `Executable` 4 ns against Go's 0, which reads a variable Go's runtime filled at start where Snello's first call asks the system and every call returns a lent string through a `Result`.
- On the same machine, with `std/os`'s `BenchmarkGlob` and `BenchmarkWalkDir` beside the Go program they were held to: `Glob` of `d*/f1*.txt` over 500 files in ten directories 421 µs against 467, `WalkDir` over the same tree 416 µs against 518, and `EvalSymlinks` of a path through one link 12.5 µs against 13.8; `std/os`'s `BenchmarkEvalSymlinks` holds that row.

#### `path`, `path/filepath`

Paths as strings: `path` for the paths of URLs, `filepath` for the system's.

**API.** `Clean`, `Join`, `Split`, `Dir`, `Base`, `Ext`, `IsAbs`, `Match`; `filepath` adds `Separator`, `VolumeName`, `IsSeparator`, `Match`, `SplitList`, `ListSeparator`, `ToSlash`, `FromSlash` and `IsLocal`.

**Design.**
- **Go's functions with Go's results**, held to the tables of Go's own tests and fuzzed against Go's `path` on any string.
- **`Join` takes two paths** where Go's takes any number, a Snello function having a fixed number of parameters, as Rust's `Path::join` does.
- **Lent and owned results.** `Base`, `Ext` and `Split` lend parts of their argument, nothing copied, where Go's share its memory; `Clean`, `Join` and `Dir` return a new string.
- **`Clean`** checks in one pass whether the path is clean already and copies it when it is, and otherwise rewrites it an element at a time into one block no longer than the path, where Go's goes a byte at a time through a buffer made on the first byte that differs.
- **`filepath` follows the system, and `path` stays a slash.** On Linux and macOS a path's separator is a slash, and `filepath` is `path`. On Windows `filepath.Separator` is a backslash; a slash separates a path's elements too, as the system's calls take it; `Clean` and `Join` write a backslash; and a path's volume, a drive, `C:`, a share, `\\server\share`, or a device's path, `\\?\C:` or `\\.\pipe\name`, stays in front, given by `VolumeName` and never taken away by `Dir` or `Clean`. `IsSeparator(c)` says whether a byte separates, a slash alone on Linux and macOS.
- **Why follow the system.** This is how the standard libraries Snello is compared with read a file's path: Go's `path/filepath`, Rust's `std::path`, Python's `ntpath` and Java's `File` each take `\` as the separator on Windows and accept `/`. A `filepath` that kept a slash everywhere would split none of the paths the system gives back, `os.Getwd()` and `os.TempDir()` among them, which come with backslashes. `path` is for the paths of URLs and keeps a slash on every system, as Go's does.
- **`Match`.** `path` has `Match`, the shell's patterns with Go's grammar, held to Go's own table, and `filepath` `Match`, `SplitList`, `ListSeparator`, `ToSlash`, `FromSlash` and `IsLocal`, every one pure, as the package's own comment promises: it asks the system nothing. Rust's `Path` has no patterns. On Windows `filepath.Match` reads a backslash as a separator and quotes nothing, as Go's does, by giving `path.Match` both texts with their separators as slashes, one matcher for both systems.
- **The functions that ask the system**, `Abs`, `EvalSymlinks`, `WalkDir` and `Glob`, are `os`'s (the `os` section).
- **Left out: `Rel`**, a string function of `filepath` that asks nothing, which stays out until a program needs it.

**References.** Go's `path` and `path/filepath`; Rust's `std::path`, Python's `ntpath`, Java's `File`.

**Measured.**
- Against Go, Snello first: `Clean` of a clean path 38 ns against 54 ns, of one that needs rewriting 71 ns against 74 ns, `Join` 64 ns against 115 ns, `Dir` 31 ns against 34 ns, `Base` 5.8 ns against 6.1 ns, `Ext` 2.7 ns against 3.3 ns, `Split` 4.2 ns against 5.1 ns.
- On an M1 MacBook Pro, 4+4 cores, 16 GB, macOS 27.2.1, Apple clang 21, Go 1.27.4, the median of three runs: `Match` of four patterns in turn 56 ns against Go's 67; `std/path`'s `BenchmarkMatch` holds that row.

#### `os/exec`

A program run as a child of this one.

**API.** `Command`, `Cmd` with the fields `Path`, `Args`, `Dir`, `Env`, `Stdin`, `Stdout`, `Stderr` and `Start`, `Run`, `Output`; `Stdio` with `Inherit`, `Piped`, `Null`; `Child` with `Stdin`, `Stdout`, `Stderr`, `Pid`, `Wait`, `Kill`, `Terminate`, `Detach`; `Pipe`, an `io.Reader` and `io.Writer`; `Status` with `Success`, `Code`, `Signal`; `Output`; `LookPath`.

**Why it belongs in the library**, with `os/signal`: a signal handler runs on whatever thread the system picks, between any two instructions, and can call almost nothing, so no safe Snello code can be one; the runtime owns the threads and the poller, and a child's exit and a signal are events the poller can take, as a socket's bytes are. What a Snello program gets that the precedents lack: a child whose exit, pipes and kill go through the scheduler like a socket, with no thread and no signal handler; a child that cannot be forgotten, since its handle owns it; and a program that an interrupt stops the way a deadline stops it, every wait returning and every drop running, where Go's exits with nothing deferred run and a C program dies where it stands.

A command is a struct with default field values (`00-syntax-conventions.md`, Default field values), run as Rust's `Command` runs one, with each standard stream told where to go:

```go
cmd := exec.Command("git", "rev-parse", "HEAD")   // Cmd{Path: "git", Args: ["rev-parse", "HEAD"]}
cmd.Dir = "/src/app"
out := cmd.Output()?                               // Output{Status, Stdout []byte, Stderr []byte}

cmd := exec.Command("sort")
cmd.Stdin = exec.Piped
cmd.Stdout = exec.Piped
child := cmd.Start()?                              // Child
w := take(mut child.Stdin)?                        // Pipe, an io.Writer; dropping it is the end of the input
r := take(mut child.Stdout)?                       // Pipe, an io.Reader
spawn feed(w)
lines := bufio.NewScanner(mut r) ...
status := child.Wait()?                            // Status: Success(), Code() int?, Signal() int?
```

**Design: `Cmd`.**
- **`Path`** is the program, looked up on `PATH` when it holds no separator, as Go's `LookPath` looks one up, with Windows' `PATHEXT`, and taken as written when it does. The name is resolved before the spawn on every system, a result in the current directory that `PATH` did not name is refused with an `io.Error`, Go's rule since its `ErrDot`, and on Windows the resolved path is given to `CreateProcessW` as the application's name, so that the system searches nothing of its own.
- **`Args`** is without the program's name, which the child sees first as C programs expect, where Go's `Args[0]` is the name itself, a mistake Go's documentation describes. `Command(name, args ...string)` fills `Path` and `Args`.
- **`Dir`** is `""` for the current directory; **`Env ([]string)?`** is `None` for this program's environment, `Some` for exactly the `KEY=value` pairs given.
- **`Stdin`, `Stdout` and `Stderr`** are each a `Stdio`, a `type Stdio int` with the constants `Inherit`, `Piped` and `Null`, since a field's default must be a constant and an enum's variant is none, `Inherit` by default, so a command that sets nothing shares this program's terminal, as a shell's child does.
- **Left out of Go's `Cmd`**: `Stdin` as an `io.Reader` the package copies from on a goroutine of its own, `ExtraFiles`, `SysProcAttr`, `Cancel` and `WaitDelay`: the first is a task the program writes in one line and sees, and the last two are what ownership does below.

**Design: running.**
- **`Start() Result<Child, io.Error>`** starts the child and returns at once; **`Run() Result<Status, io.Error>`** starts and waits; **`Output() Result<Output, io.Error>`** pipes `Stdout` and `Stderr` whatever the command set, since collecting them is its one purpose, reads both, the error stream on a task of its own so that a child writing much to both cannot fill one pipe while the parent reads the other, and waits. The three take `ref Cmd`, so a command is run again as it is.
- **A command that cannot start**, `exec nosuch: executable file not found in $PATH`, Go's message in `io.Error`'s shape, is an `io.Error` of Kind `NotExist` on the command's name.
- **A batch file on Windows is refused** before the start, since the system runs one through `cmd.exe`, which reads the arguments its own way, the finding Node answered with a refusal and Rust with an escaping of its own; a program that means to run one names `cmd /c` itself.
- **A child that ends otherwise than by exit code 0 is not an error**: `Status` says how it ended, and the program asks, where Go's `Run` returns an `*ExitError` that a program must type-assert to read the code.

**Design: `Child`.**
- **The pipes.** `Stdin Pipe?`, `Stdout Pipe?` and `Stderr Pipe?` are `Some` for each stream the command piped, which the program takes out with `take` to read or write, or to move into a task; `Pid() int`.
- **`Wait() Result<Status, io.Error>`** parks the task until the child ends, closes the child's input first when the `Stdin` field still holds it, as Rust's `wait` closes it, so that a child reading its input cannot wait for a parent that waits for it, and answers the same status when asked again.
- **`Wait` reads nothing**: a stream the command piped is read by the program, in a task when the child writes much, or collected by `Output`, which reads both, and a child blocked on a full pipe no one reads is waited for for ever, as Go's documentation of `StdoutPipe` warns.
- **`Kill() Result<(), io.Error>`** is the end no program can refuse, `SIGKILL` and `TerminateProcess`, and **`Terminate() Result<(), io.Error>`** the end a program may catch, `SIGTERM`, which on Windows is `Kill`, since Windows has no signal to send, and says so; both are `Ok` and nothing done once the child has ended.
- **`Detach()`** closes the pipes the handle still holds, the child then meeting the end of its input or a broken pipe, and lets the child go (below).
- **Edge cases.** A `Child` dropped inside a cancelled scope, where its drop can wait for nothing, is killed and left to the runtime to collect, as a detached child is; and a child whose end something else in the program collected, a bound library that waits for any child, fails its `Wait` with an error, since how it ended is lost, and is no zombie either way.
- **A `Pipe`** is an owned handle, an `io.Reader` and an `io.Writer` closed by its `Drop`, and dropping the child's `Stdin` is the end of its input, as it is in Go, Rust and Tokio; it has no deadline of its own, since `task.Within` bounds a read of it as it bounds a socket's (`06-tasks-and-channels.md`, Cancellation).

**Design: `Status`.** `Success() bool`; `Code() int?`, the exit code, `None` for a child a signal ended; `Signal() int?`, the signal, `None` for a child that exited, always on Windows, where a child Ctrl-C ended has the code `STATUS_CONTROL_C_EXIT`, printed as Go prints it, unsigned, `3221225786`; and `String()`, Go's wording, `exit status 3` and `signal: killed`. A child a signal ended has no code and a child that exited no signal, and the two are told apart by the options, where Go's `ExitCode` answers `-1` for a signal and C's `WEXITSTATUS` answers a number for either.

**Design: a child is waited on through the poller.** The scheduler's poller takes the child's end as it takes a socket's bytes, on the thread that happens to look, so that a wait for a child is a park like any other: no thread blocks in `wait4` or `waitid`, as one does for every `Process.Wait` in Go, its pidfd there for the targeting alone, and in Rust's standard library, and no `SIGCHLD` handler runs, as Tokio's reaper needs one.
- **On Linux** the child is held by a pidfd, `pidfd_open`, readable once the child ended, its status collected by `waitid` with `P_PIDFD` and a signal sent through `pidfd_send_signal`, so that a `Kill` after the child ended and its number was given to another process kills nothing, the mistargeting Go moved to pidfds to end.
- **The pidfd is opened after the spawn returns**, which reaches the child while it runs or while its exit is unreaped, so the runtime reaps every child of its own and a bound C library that sets `SIGCHLD` to be ignored, or reaps children itself, breaks every wait, which the chapter says.
- **On macOS** the child's record is readied by the runtime's signal thread at each `SIGCHLD`, which its kqueue records under the signal's default disposition, and `waitpid` collects the status.
- **Why not the kqueue's process filter.** `EVFILT_PROC` with `NOTE_EXIT`, which the first build used, is posted by the kernel before the child is marked a zombie and before the parent is signalled, as XNU's `proc_exit` has it, so a reap on that one-shot note may find nothing to collect and nothing wakes the waiter again, which CI's macOS runner showed on a detached child; `SIGCHLD` is sent after the zombie is marked, so a reap on it collects.
- **Every live child is readied at a `SIGCHLD`**, since one may stand for several, and a wait that finds its child running waits again; a child that ended before its first wait, `git rev-parse HEAD` often, is collected by that wait's reap without a park.
- **On Windows** the child's process handle is associated with the completion port by a wait completion packet, as the keeper's timer is, so no callback thread runs, and `GetExitCodeProcess` reads the code.
- **The child's pipes are the poller's too.** On Linux and macOS, `pipe2` with `O_CLOEXEC` or `pipe` and `fcntl`, this program's end made non-blocking, which is a property of that end alone and not of the child's, and registered as a socket is, since epoll and kqueue take a pipe, so a read or a write of a `Pipe` waits as a connection's does, in `net.c`'s `wait_fd`, with the same cancel.
- **Windows pipes.** On Windows a pipe cannot be polled for readiness, so this program's end is a named pipe opened with `FILE_FLAG_OVERLAPPED` and bound to the port, as Rust's standard library makes a child's pipes, and each read or write is one overlapped operation whose completion wakes the task, the completion model `12-platforms.md` set aside for sockets, taken here for the one kind of handle that has no other. A cancel of such a read calls `CancelIoEx` and parks until the completion comes, since the system holds the buffer the task lent until then, the one wait a cancel does not cut short.

**Design: a child is started by `posix_spawn`.**
- **The streams alone.** File actions `dup2` the three streams onto 0, 1 and 2, which clears their close-on-exec flags in the child and leaves every other descriptor of this program's closed at the exec, since `os` already opens every file, socket and poller close-on-exec, and `POSIX_SPAWN_CLOEXEC_DEFAULT` on macOS closes what a bound C library may have opened without it; `posix_spawn_file_actions_addchdir_np` sets `Dir`.
- **The default signal state.** `POSIX_SPAWN_SETSIGMASK` and `POSIX_SPAWN_SETSIGDEF` give the child the default mask and dispositions, so that a child never inherits an interrupt this program blocks or ignores for its own catching, the bug a program started under `nohup` or a parent that ignores `SIGINT` shows in every language whose runtime forgets it, since POSIX keeps an ignored signal ignored across `exec`. The `POSIX_SPAWN_SETSIGDEF` set holds `SIGINT`, `SIGTERM` and `SIGPIPE`, so a child inherits none of the three dispositions this program sets.
- **No page tables copied.** glibc's `posix_spawn` is `clone` with `CLONE_VFORK` since 2.24 and macOS's is the kernel's own, so a spawn copies no page tables, where `fork` of a program holding gigabytes copies them all; Go's `forkExec` and Rust's `Command` avoid `fork` for the same reason, Go with `clone` and Rust with `posix_spawn` where its options allow and `fork` where they do not. An exec that fails, the program missing, is reported by the spawn's return on both systems.
- **On macOS**, `POSIX_SPAWN_CLOEXEC_DEFAULT` closes every descriptor a file action does not name, so an `Inherit` stream is named by `posix_spawn_file_actions_addinherit_np` and a `Piped` or `Null` one by its `dup2`; `addchdir_np` is macOS 10.15's, under the floor.
- **On Windows**, `CreateProcessW` with the three handles inheritable through `PROC_THREAD_ATTRIBUTE_HANDLE_LIST`, the only handles the child gets, as Go passes them, the command line quoted by the rules the C runtime's `argv` parser reads, Go's `EscapeArg`, a UTF-16 environment, and the child on this program's console, so that a terminal's Ctrl-C reaches it as it reaches a shell's child.

**Design: two floors rise.** `pidfd_open` came in Linux 5.3, `waitid` on a pidfd in 5.4, and `posix_spawn_file_actions_addchdir_np` in glibc 2.29, all of 2019; `12-platforms.md` named kernel 3.17 and glibc 2.25, held by the calls the runtime makes, which is the rule these two calls apply: the floors become kernel 5.4 and glibc 2.29, Go's own line for pidfds. The alternative set aside, and reachable if a 2019 floor is refused: `SIGCHLD` through the signal path and `waitpid` with `WNOHANG` over every live child at each one, and a `fork` and `exec` of the runtime's own for `Dir`, more code on both counts, a walk of the children at each exit, and the signal's coalescing to reason about.

**Design: a dropped child is killed.** What dropping a `Child` not waited on does is decided here.
- **The precedents.** Go's `Process` has no drop, and Rust's `Child` none: the child runs on, unreaped, a zombie holding a process number until the parent exits, which Rust's documentation says not to do in a long-running program. Tokio kills on drop only when asked, `kill_on_drop`, and otherwise reaps the orphan on a later `SIGCHLD`; Go's `CommandContext` kills the child when the context ends, and gained `Cancel` and `WaitDelay` in 1.20 to say how.
- **Snello's handles own what they hold**, and chapter 33 of the book says why nothing runs with no one to wait for it; so a `Child` dropped before `Wait` is killed, `Kill`, and reaped, and a child meant to outlive its handle is let go on purpose, `Detach()`, which consumes the handle and leaves the child to the runtime, which reaps it when it ends, through the same pidfd, kevent or wait registration, and frees its record then: no zombie is ever left, in either case.
- **Cancellation needs no second form**: `task.Within(5 * time.Second, func() { child.Wait() })` is Go's `CommandContext` with a timeout, the `Wait` returning `Err` of Kind `io.Cancelled` as every wait does, the child running on until the handle goes, and the program choosing between the drop, a `Terminate` and a second `Wait`. A `Child` whose `Wait` answered drops nothing, since the child is gone.

**Memory safe, no collector.** The child, its pipes and a notification's channel are owned handles, closed by their `Drop` or let go by `Detach`, and the runtime's record of a child is freed when the child is reaped, save the poller's exit record on macOS and Windows, which is kept for the next child since an event of the last may still be on its way to a worker; no value crosses a task through any of them, no code runs in a handler, and nothing is traced.

**Where it is built.**
- `std/os/exec/exec.snello`, with `LookPath` in `exec_unix.snello` and `exec_windows.snello`, and `std/os/signal/signal.snello`, written in Snello over bodiless runtime functions, as `net` is.
- The runtime's side in `runtime/c/process.c`, the signals, the spawn, the pipes, the waits and the detached children's reaping, and `process_windows.c`, the Windows child and its overlapped pipes, with the poller in `net.c` watching a pipe's end for its one direction, a pidfd for reading and a child's exit, readied by the signal thread on macOS and by a wait packet on Windows, or a pipe operation's completion on a record of its own, and `scope.c` holding the root.
- `examples/subprocess/`, a program that runs itself as a worker over piped streams while a task counts beside, collects an `Output`, reads the status of a worker that exits 3, drops one, and meets the error of a program that does not exist, the same on every system.
- `std/os/exec/exec_test.snello` with what runs everywhere and `exec_unix_test.snello` and `exec_windows_test.snello` running each system's own programs; `std/os/signal/signal_unix_test.snello`, sending the process its own interrupt by `kill` of its own process number, never `raise`.
- The programs of `compiler/internal/backendtest` interrupted by their runner: one whose `Drop` must print before it ends on one interrupt, a main that computes, one blocked in a read of its input and one joining computing tasks, each ended by the second interrupt and not the first, and a notified program cancelled by nothing.
- The C-library figures of every new call in the stack analysis' tables; and chapter 36 of the book, "Running programs and catching signals", for a user and a maintainer, with chapter 33 gaining the line that an interrupt is a cancel.

**References.** Go's `os/exec`, Rust's `std::process` with Tokio's `process` over it, and Swift's `Process`.

#### `os/signal`

The terminal's interrupt and the system's terminate, delivered as values.

**API.** `Signal` with `Interrupt` and `Terminate`; `Notify`; `Ignore`, `Reset`, `Stop`.

**Design: signals as values.**
- **A signal is a value** of `enum Signal impl Copy, Clone, Eq, fmt.Stringer { Interrupt, Terminate }`, `interrupt` and `terminated` as Go prints them: the terminal's Ctrl-C and `SIGINT`, and `SIGTERM`, what `kill`, `systemd` and a container's stop send.
- **`Notify(first Signal, rest ...Signal) <-chan Signal`**, which cannot be asked for no signal, returns the receiving end of a channel the runtime holds the sending end of, one slot deep, so that a signal arriving while the last is still unread is dropped, Go's rule that the package never blocks and a buffer of one suffices, and a receive of it is a receive like any other, in a `select` or a `for range`:

```go
stop := signal.Notify(signal.Interrupt, signal.Terminate)
select {
	s := <-stop => fmt.Println("stopping:", s),
	r := <-requests => serve(r),
}
```

- **Dropping the handle is a stop.** The runtime finds no receiver at the next delivery, as a timer's channel finds none, and drops its own end then, so a channel from `Notify` lives until a signal comes, as Go's lives until `Stop`; and a signal that no channel takes, because none asked or because every one that asked has been dropped, is a signal the program did not ask for, which is a cancel (below). Nothing is lost at a drop and no disposition changes, since the runtime cannot learn of a drop before the next signal, and a `Stop` that lost the very next Ctrl-C would be worse than none.
- **`Ignore`, `Reset` and `Stop`, Go's three**, reopened from the first design, which had none: a signal ignored is dropped as it arrives and reaches no channel; `Reset` gives it back its first meaning; `Stop` takes the channel lent, `ref <-chan Signal`, and the runtime lets its sending end go, so a receive after gives what the channel still holds and then `None`, as from any channel whose senders are gone, where Go's channel stays open and a receive on it blocks.

**Design: an interrupt is a cancel.**
- **The root scope.** A signal no channel takes ends the program the way `task.Within` ends a function's work: the program has a root scope, which every task in no scope is in and every scope made in none is under, so that a `Within` in `main` nests under it; the signal cancels the root, so every wait of every task returns as the table of "What a cancelled call does" says, and `main` returns and its drops run.
- **The program then ends by the signal itself**, standard output flushed as `sn_exit` flushes it, the default disposition restored and the signal raised, M. Cracauer's rule for a program ending on a signal, which `snello run` already follows (`12-platforms.md`, Interrupts), so that a shell sees the death it sees of any program, `130` and `143` in bash.
- **What a cancel does not reach.** A cancel reaches a wait and nothing else: a task computing, a read of a file or of the terminal, which is a blocking call on the worker, a lock, and `Join` and a group's `Wait` on a task that computes, are not ended by it, as chapter 33 says of every cancel, and a `main` in one of them does not return. The second `Interrupt` ends the program at once, by the default action, which is what a user who presses Ctrl-C twice means, and is the answer for those waits; a program that must stop a computing task on an interrupt asks `task.Cancelled()` between rounds, as it does under a deadline.
- **Which drops run.** The drops that run are the main task's and those of every task that ends before it, as on any return of `main`; `os.Exit` runs none.
- **The precedents.** Go exits at once on either signal with no deferred function run, and Rust and C die where they stand; Python raises `KeyboardInterrupt` in its main thread, the nearest precedent, with one thread's unwinding where this is every task's cancel. A program that notified for a signal is not cancelled by it: the signal is its to answer.
- **The root costs a spawn nothing.** A task in no scope keeps no scope in its record, so a spawn in none reads one word and a spawn for a handle keeps the lazy word `06-tasks-and-channels.md` built to bring that spawn from 188 ns to 164; the task is known to be the root's by the empty record, its state is read from the root, and its first wait a cancel may end puts it in the root's list, under the root's lock, as a task of any scope goes in its scope's; a task that never waits pays the root's lock never.
- **A group takes such a task** out of the root's list under the root's lock, the one lock taken under a group's, with the task's own enlisting reading the handle's word under it, so the two cannot both list the task.
- **Deadlock reports.** A live `Notify` channel and a child not yet reaped each count as a wake promised from outside, as a socket's wait does, so that a `main` waiting on `<-stop` alone, or in `child.Wait()`, is not reported as a deadlock; the signal source alone, with no channel asking, counts for nothing, so a program with no way out is reported as before.

**Measured: the root against main.** The rows of "What it costs", each from `main`, were measured on the 8-core arm64 Mac against main, the medians of runs taken in turns, 201 of the spawn row and 31 of the others.
- Every row but one was level at once; the spawn stayed 4 to 5 percent behind, 185 ns against 175, through every probe of the branch's own code: the task's end with the old condition, the runtime without the signal thread, the waits without the root's reads and the scheduler with its code moved all measured as the branch did.
- The cause was in main: a worker's record is 4,048 bytes in an array the allocator aligns to 16, so whether two workers' words share a 128-byte line depended on where the heap put the array, which the branch's allocations at start moved. The record is now aligned to the line and the array allocated so.
- The spawn is 152 ns against main's 175, the quartiles 148 to 156 where main's are 166 to 185; a spawn for a handle 288 against 285, the switch 81 against 80, a `select` 38 against 39, a pipeline of buffered channels 65 ns an item against 66, a wave of 512 sleeps 1,263 µs against 1,254, a group of ten thousand members 564 ns a member against 556, within that row's spread of fifty, and a socket round trip 17.8 µs against 17.8; the stack analysis is unchanged.

**Design: no handler runs, and a thread always listens.** A blocked or ignored signal reaches the program only through a thread that waits for it, and the scheduler's threads cannot be that thread: the poller is looked at only while a task waits on a socket, and a program whose main computes, or is blocked in a read of the terminal, has no scheduler running at all until its first park. So a thread of the runtime's own waits for the signals from the program's start, started by `sn_init` before any other thread, as Go keeps a thread in its signal receive.
- **On Linux** the interrupt, the terminate and `SIGCHLD` are blocked in the main thread, a mask every thread made after inherits, the C library's helpers and a bound library's own among them, and the thread waits for them with `sigwait`.
- **On macOS**, where a signal sent to the process is never given to `sigwait`, measured, the two are ignored and the thread waits on a kqueue whose signal filter records each, which the filter does of an ignored signal, and of one sent to the process, `kill`, not of one a thread sends itself, `raise`, so a signal a bound library raises at its own thread is never seen.
- **On Windows** the handler `SetConsoleCtrlHandler` registers is that thread, on one of the system's, Ctrl-C and Ctrl-Break as `Interrupt`, answering that the event is handled, and the console's close, the logoff and the shutdown as `Terminate`, Go's mapping, after which the handler never returns, since the system ends the process when it does, within the seconds it allows. A read of the console that Ctrl-C interrupts, which the runtime makes again, returns an `io.Error` of Kind `io.Cancelled` when the task's scope is cancelled, since the handler no longer ends the program.
- **Nothing runs in a handler at all.** The thread offers the signal to the notifying channels as a timer offers its time, or cancels the root scope as a `Cancel` does, both of which take locks no handler could.
- **The same thread reaps the detached children** at each `SIGCHLD`, on Linux through `sigwait` and on macOS through its kqueue's signal filter, where one signal may stand for several, so every detached child is looked at, and on macOS every waited child is readied for its task's reap.
- **`SIGPIPE` is ignored**, set so as the runtime starts, as Rust's standard library sets it, where before nothing set it and a write to a closed pipe ended the program by the signal with no drop run. A write to a closed pipe or socket fails with an `io.Error` of a new Kind, `io.BrokenPipe`, which a program writing to a child it did not outlive meets.
- **Standard output and error end the program on a broken pipe.** A write to standard output or standard error that fails so ends the program by `SIGPIPE`, the disposition restored and the signal raised in the write, Go's rule for descriptors 1 and 2, so that `prog | head` ends `prog` as every Unix program is ended, with no handler for it; `12-platforms.md`'s Interrupts section says so.
- **`SIGHUP` keeps its default action**, ending the program as `nohup` expects it to, since the two signals named are what a program is asked to catch and the set can grow by a value.

**The choices among the precedents, in short.**
- A child's exit is waited on through the poller rather than a thread blocked in `wait4` or `waitid`, as Go's and Rust's are, or a `SIGCHLD` handler and a reaper, as Tokio's, so that a wait is a park like a socket's and no handler runs.
- A child is spawned by `posix_spawn` with the three streams alone and the default signal state, as Rust spawns one, rather than a `fork` and `exec` of the runtime's own, as Go's.
- A dropped unwaited child is killed and reaped, with `Detach` for one meant to outlive its handle, rather than left as a zombie, Go's and Rust's, or killed by an option, Tokio's.
- A signal is a value on a channel one slot deep, Go's shape. A signal no channel takes cancels the root scope, where Go exits at once with nothing run; the root keeps no scope in a task's record, so the spawn rows of `06-tasks-and-channels.md` must stay level.
- `SIGPIPE` is ignored and a broken pipe is an error, Rust's rule, but for standard output and error, where it ends the program by the signal, Go's.
- Memory safety: owned handles closed by their drops, a child's record freed at its reap, and no handler code at all.

**References.** Go's `os/signal`, Tokio's `signal`; M. Cracauer's rule for a program ending on a signal.

### Concurrency

#### `sync`

Sharing a value between tasks.

**API.** `Arc<T>`, `Mutex<T>` with `Lock` and `TryLock`, `RwLock<T>` with `Read`, `Write`, `TryRead` and `TryWrite`, `Guard<T>`, `ReadGuard<T>`, `Counter` with `Add`, `Load`, `Store`, `CompareAndSwap` and `Swap`, `Atomic<T>`, `Once`, `WaitGroup` with `Add`, `Done`, `Wait` and `Spawn(f, a)`; the constructors `NewArc`, `NewMutex`, `NewRwLock`, `NewCounter`, `NewAtomic`, `NewOnce` and `NewWaitGroup`; `Cond` with `Wait`, `WaitWhile`, `Signal` and `Broadcast`, `Barrier` with `Wait`, `Semaphore` with `Acquire` and `TryAcquire` and the `Permit` they return, `Lazy<T>` with `Get`, and `Sharded<T>` with `Shard` and `Iter`, made by `NewCond`, `NewBarrier`, `NewSemaphore`, `NewLazy` and `NewSharded`.

**Design: four facts of the language shaped it.** The package is written in Snello over bodiless runtime functions and the functions the compiler writes for it.
- **A `ref T` is a copy of `T` in the compiled program**, not a pointer, which is what makes a borrow of a small value free and a borrow of a pointer the pointer itself. So a lock cannot hold its value inline: `Lock` on a `ref Mutex<T>` would reach a copy of the value, and a change through the guard would be lost. `Mutex<T>` and `RwLock<T>` therefore hold a box on the heap, the lock's handle and the value, as `rc.Rc` holds its cell; every borrow of the lock copies the box's address and reaches the one box.
- **A handle holds its cell by address.** An `Arc`, an `rc.Rc` and an `rc.Weak` hold the address of a cell no one handle owns, `cell int`, freed by the handle the counts say is last; a `Mutex` and an `RwLock` hold the address of the box they own alone, `box int`, freed by their `Drop`. Beside it each of the three handles names the cell's type, `cellType [0]*arcCell<T>`, as [the type behind an address](#the-type-behind-an-address) says. A lock names none: `Mutex<T: Send>` asks for a `T` that may go to another task, so the lock may, and its `Drop` keeps it from being copied.
- **The steps the language refuses elsewhere are lowered functions.** `rawNew` moves a cell or a box into a block of its own; `rawMut` lends it at an address for as long as the handle is lent, its fields read in place and never the whole block copied, the one place in the language a `mut` comes from a `ref`: the value changed only under the lock, `sync`'s count only by an atomic add, and `rc`'s counts plain, since its cell stays in one task. `rawTake` moves the cell or the box out and frees the block, for the last `Arc` and for a lock's `Drop`; `rc` adds `rawFree`, `moveOut` and `leak`. The compiler writes them by package and name, for `rc` and `sync` alone.
- **Why no optional pointer.** They replaced an optional pointer in each handle, whose empty state no handle ever reached and which left every `Get`, `Lock`, `Read` and `Write` a branch with a panic in it: a handle now has no empty state, so none of them has the branch, and since a program cannot call a `Drop` by hand, no handle outlives its cell.
- **A guard is a borrow-holding struct with a `Drop`.** `Lock` and `Write` return `Guard<T>`, which holds the lock's handle and a `mut T`; `Read` returns `ReadGuard<T>` with a `ref T`. Both are tied to the lock they came from under the rules of `04-borrows-ref-and-mut.md`, so they cannot be stored, sent or outlive the lock, and `g := m.Lock().Get()` is refused as a borrow of a temporary. Their `Drop` gives the lock back.
- **The value is reached through `Get`**, as it is on `rc.Rc` and `arena.Arena`: `*g.Get() += 1` changes a number, `g.Get().Push(v)` a slice. A guard whose fields are the borrow was tried first, written `*g.v`, and set aside for the method, so that the three packages read alike.
- **A runtime lock is held as an `int`, as a file is.** The runtime's handle on a lock, its address, is a Snello `int`, so the library holds a handle the language can write and the runtime's structure stays its own; a `Mutex` or `RwLock` frees its lock in `Drop`, and a `WaitGroup`'s lock is freed by the last handle on the `Arc` it shares. A lock is the runtime allocator's, so a debug build reports one that nothing freed.
- **One runtime object serves all three**: a lock held exclusively or shared, with a count for the wait group, and the list of waiting tasks the channels use, so the scheduler parks a task on a lock as it parks one on a channel (`06-tasks-and-channels.md`).
- **A lock's uncontended path is the program's own code.** Taking a free lock is one compare-and-swap on its word and giving it back another, which read nothing of the thread, so they are not held and the link writes them into the program; a contended take, a wake and an `RwLock`'s readers are one held call each. When the path was first written into programs, with an unlock by exchange, a lock and unlock went from 10.0 ns to 9.0 on the M1 under macOS, and eight tasks on one `Mutex<int>` from 9.9 to 9.0 an add, against Go's 88; the unlock by compare-and-swap that the handoff below needs measures level with the one before it.
- **A contended lock bounds the wait of the task it woke.** A free lock goes to whichever task asks first, a task that never waited among them, which keeps the lock busy instead of idle while a woken task is switched in, and keeps a task that takes the lock again and again between short sections from switching at all. Unbounded, that let a woken waiter lose every race: eight tasks on one `Mutex<int>` waited 7 µs at p99 and 51 µs at p99.9, and a Redis server built on Snello, its whole store behind one lock, answered its slowest `SET` in 835 ms. Three rules bound it, two in the runtime's lock and one in its scheduler:
  - **A woken task beaten to the lock goes back to the head of the queue**, not its tail, so that its wait is not lost behind every task that came after it. A second beaten task, finding the lock marked already, goes right behind the first, so that the mark stays with the task at the head.
  - **It marks the lock for a handoff,** a bit in the word beside the contended one: the next unlock gives the word straight to it, the first waiter, once, instead of letting any task take it. A waiter is beaten at most once after a wake, and the lock changes hands without a race only when a waiter has lost one, which is the Linux kernel's mutex rule (`MUTEX_FLAG_HANDOFF`). An unlock that finds no mark frees the word with one compare-and-swap before it takes the queue's lock to wake a waiter, so that a task arriving meanwhile takes the free word instead of parking. The task the word was handed to holds the lock as it wakes, its own frame in the word, marked contended only while others wait, so the deadlock check still finds its holder.
  - **The unlocking task steps aside on its own worker after a handoff**, at its worker's tail, a state of its own, `STEPPED`, behind the task it woke into the worker's next slot, so that the lock is used at once instead of held by a task that is not running. In the common case it takes no lock of the scheduler's and wakes no thread: only a task it displaces from the next slot, or a full ring, goes the way of any other push. The lock's memory stays in the cache of the core both run on, the way Tokio's and Java's virtual threads hand a woken task to the waker's own worker.
- **Two other bounds were built and measured, and not kept.** A handoff every fair time drawn below 1 ms, `parking_lot`'s eventual fairness, cut the throughput of eight tasks doing work between their turns by 35 to 70%: each handoff made the lock's owner a task that was not running, and the others parked behind it. A starvation mode entered once a waiter waited 1 ms, Go's, kept the lock handing off on every unlock while 512 connections waited, which capped a one-lock Redis server at a task switch per command, 1.51M `SET`s a second against 2.05M. The rule kept hands off only after a lost race.
- **Measured** in the arm64 Linux image (Debian 13, kernel 7.0.14-linuxkit, clang 19.1.7) on an Apple M1 MacBook Pro, the program on four of its eight cores, huge pages off, against the lock before the three rules, the median of three to five alternating runs; the Go server built with Go 1.27.4. Eight tasks on one `Mutex<int>` wait 334 ns at p99 against 7,042 and 17 µs at p99.9 against 51, and take 9.54M locks a second against 8.59M; with 200 steps of work between turns, 8.73M against 8.79M; with 2,000 steps, 1.67M against 1.74M, the row that loses, by 4%, within the 1.57M to 1.80M its runs spread over. `Mutex<int>` by one, two, four and eight tasks takes 13.7, 13.1, 13.0 and 13.2 ns against 13.7, 13.2, 14.4 and 15.4. The one-lock Redis server, against a Go server of the same design behind Go's `sync.RWMutex`, on the same `redis-benchmark` command with the server on four cores and the client on the other four, takes 1.57M `SET`s a second against the Go server's 1.42M. `redis-benchmark` times a pipelined batch of 512 to its first reply and gives that to all 512: by that, Snello answers later, a median of 62 ms against 13, p99 297 against 246. Timed to the last reply, from the client's side with kernel probes, it answers each batch sooner, a median of 123 ms against 160 and a mean of 164 against 180, and its slowest tenth later, p90 359 against 333 and p99 577 against 539: a task that holds the lock answers its connection's whole batch before the next connection's, where the Go server interleaves the connections' batches. The lock is not what differs: both servers wait on it about 0.6 times a `SET`. Sharded over 64 locks it takes 5.01M `SET`s a second with a p99 of 43 ms, and 5.45M `GET`s with a p99 of 53 against the Go server's 4.37M and 123, in 108 MB against its 552, on a quarter less CPU, 14.8 s against 20.0.
- **A lock is taken without waiting by `TryLock`, `TryRead` and `TryWrite`** (Go's `TryLock` and `TryRLock`, Rust's `try_lock`, `try_read` and `try_write`, Java's `tryLock`), each returning its guard as an option, `None` when the lock is held: they never wait, so they cannot be part of a deadlock, which lets a program back off from a lock it may already hold through another handle, or from a second lock another task takes in the other order. A plain lock's try is the fast path's one compare-and-swap, written into the program; an RwLock's write try takes the word and then the readers' count from none to a writer's, giving the word back when a reader is in; a read try counts a reader in only while the count's sign says no writer holds the lock or waits for it, so that a try cannot pass a writer `Read` would wait behind. Both natives, `tryLock` and `tryLockShared`, are the lock's own, the runtime proper.

**Design: the constructors and no zero value.**
- The constructors are `NewArc`, `NewMutex`, `NewRwLock`, `NewOnce` and `NewWaitGroup`, since Snello has no function on a type, only methods on values: `sync.Arc.New(v)` as the examples first wrote it is not a form the language has.
- None of these types has a zero value (the zero values of the syntax note): each implements `Drop` or holds a type that does, so a handle comes only from its constructor, and the empty-handle panics they had, as `rc.Rc`'s had, cannot be reached; a `Once` is a `Mutex<bool>` and is made the same way.
- `Arc<T>` counts with one atomic add the runtime provides, on the cell's own field through `rawMut`, and needs no lock.

**Design: `sync.Counter` and `sync.Atomic<T>`.** A package variable changes only through what it holds (`03-ownership-across-tasks.md`, package variables), so the package has two holders beside the locks.
- **`Atomic<T: Send + Clone + Eq>`** is any value read and replaced as one step, with one API, `Load`, `Store`, `Swap` and `CompareAndSwap`, and a cost its type decides. A *word form*, an integer type, `byte`, `rune`, `bool` or an enum whose variants carry no fields, each `Copy` and at most eight bytes, is one instruction of the processor; any other `T` is read and written under a lock of the runtime's. The rule is one sentence a reader learns once, the signature does not change, and a program written over the lock form compiles and runs faster. A floating-point type is not `Word`, since its `Eq` is not bitwise, `0.0` equal to `-0.0` and NaN to nothing, which a compare-and-swap of a word is; it is one instruction a step all the same, on its bits, with a `CompareAndSwap` that is the loop every lock-free structure is built on: load the bits, compare the values by `Eq`, exchange the bits when they are unchanged, try again otherwise. A type that implements `Drop` is not `Copy` and so not a word form either.
- **An atomic is exactly its value.** `Atomic<T>` is `{ value T }` for every `T`, and allocates nothing on any path. A word form runs its instruction on `value` in place; a lock form takes a lock and reads or writes `value` in place. `Atomic<bool>` is one byte, `Atomic<i32>` four, `Atomic<int>` eight, an atomic of an enum whose variants carry no fields the enum's own eight, `Atomic<string>` sixteen and no heap block. It lists `NoCopy`, since two copies of an atomic would diverge in silence (`26-no-copy.md`), and `Opaque`, since one comes only from `NewAtomic`; `value` makes it `Send` as `T` is. The struct has no `Drop`, since `value` is dropped as any field is and nothing was allocated. `Counter` is `{ word Atomic<int> }` in the same change, `Add` on the word, and loses its allocation and its `Drop`.
- **The lock lives in the runtime, keyed by the address.** The runtime keeps one fixed table of its locks, 1,024 words, and a lock form takes the lock at the slot its own address selects, by Fibonacci hashing of the address (Knuth, *The Art of Computer Programming*, volume 3, section 6.4, multiplicative hashing), as the kernel's futex takes the bucket a word's address hashes to rather than keeping a lock beside every word. Two atomics whose addresses share a slot share a lock, which the kernel accepts for every futex in every program; the table bounds the sharing, and a word form never takes a lock at all. An atomic is moved only while no borrow of it lives, so no task is ever waiting on the slot of an address that is about to change, and a lock is never held across a move, since it is taken and given back inside one method. What the lock does hold across is the value's own code: `Clone` in `Load` and `Eq` in `CompareAndSwap` run under the slot's lock, where a futex's bucket runs none of the program's, so a `Clone` or an `Eq` that uses another atomic of a lock form may find its own slot's lock held and stop the program as a deadlock, one chance in the table's size by placement. The rule is written where the type is: a lock form's `Clone` and `Eq` use no atomic of a lock form. It cannot be coded away without `Copy`, and it is the one condition the design carries.
- **`Word`, decided by the type's structure.** The word forms are the types that implement the predeclared trait `Word`, which a type is by its structure as it is `Send` and `Copy`, and never by listing it: the integers, `bool`, an enum whose variants carry no fields, and a type declared over one of them that is without a `Drop` and not `NoCopy`. `Atomic<T>` chooses its form with `match T { Word => ..., f32 | f64 => ..., _ => ... }`, the trait arm and the type arms a match on a type has already; the natives of the word form are called from those arms alone, and the backend refuses any representation but an integer's, a `bool`'s, a fieldless enum's tag and a float's bits, so none is written for a type it cannot serve. A program may bound a type parameter of its own by `Word`, for a lock-free structure over `slots` and `Atomic<T>`, which is the one addition to the language's surface: a name beside `Send` and `Copy`, decided as they are. An `enum` arm would have taken every enum, those with fields among them, and a predicate on a type's structure is the compiler's to decide, as `Send` is.
- **The natives are the compiler's, by the type's size.** Five for the word, `wordLoad<T>(a ref Atomic<T>) T`, `wordStore<T>(a ref Atomic<T>, v T)`, `wordExchange<T>(a ref Atomic<T>, v T) T`, `wordSwap<T>(a ref Atomic<T>, old ref T, new T) bool` and `wordAdd<T>(a ref Atomic<T>, d T) T`, each one instruction on `T`'s representation at the atomic's own address, a `bool` as a byte, an enum as its tag, the `i32` its aggregate begins with, and a float as its bits; and for the lock form `slotLock<T>(a ref Atomic<T>)`, `slotUnlock<T>(a ref Atomic<T>)` and `inPlace<T>(a ref Atomic<T>) mut T`, the last lending `value` for changing through the `ref` the method holds, sound under the slot's lock alone, as `rawMut` lends a `Mutex`'s box today. Nothing converts: the natives take and give `T`, so no conversion from an enum to an integer exists or is needed. The lock is held by a value, `held<T>`, whose `Drop` gives it back, as a `Mutex` gives its lock back with its `Guard`: each lock-form method calls a helper that holds one for its body and returns the value, so the lock is given back as the helper returns and the caller drops what was replaced outside it. No unlock is written by hand anywhere in the package.
- **A write through a `ref`.** A word native changes the struct's own bytes through the `ref` its method holds, as one atomic step, and `inPlace` lends them for changing under the lock. Both are privileges of the standard library's, written in the specification beside `local`, and both are sound for the reason the memory model already gives: a value several tasks reach is changed only through an atomic or a lock, so every reader through any `ref` sees a whole value, and the word holds nothing a borrow could point into. The compiler writes these natives for `sync` alone.
- **One ordering.** Every operation on a word form is sequentially consistent, one order of all of them in the program, consistent with happens-before, which is `Counter`'s sentence in the memory model and becomes the word form's; a choice of orderings is a model to learn and a class of bugs to admit, the reordered read, that no checker finds, and the strong order costs a fence on x86-64's stores and acquire-release pairs on arm64, which a word of a concurrent structure pays once per step where a lock pays twice. The lock form keeps its sentence, each operation under its lock and before the next, the lock now the slot's.
- **The floor and the gain.** On a load, a store and a compare-and-swap of one word, Snello and Go run the same instruction, and equal within noise is the floor; a row slower than Go's after this is a regression and comes out. The gain is elsewhere: five to thirty-five times against the lock form every program had before the word form, less memory than Go for every `T` and no allocation on any path, and the lock form under contention, which already beats Go's mutex by six times. Scaling past one word is sharding's, a value held in pieces, `Sharded<T>` below, not this type's.
- **A hardware `Atomic<T>` was built, taken out, and is taken back on a new measurement.** The first one was over the integer widths, with an `Integer` bound and conversions on a type parameter, and was taken out as a larger surface for no gain: ten million increments on this machine cost 7 ns each through the word from one task and 17 ns with two tasks contending, against 10 ns and 10 to 13 ns through `Mutex<int>`. That measured increments, which `Counter` already serves. The second measurement, below, is of what a flag and a state do, loads and stores, where the lock loses by five times alone and by thirty times under four readers, since a lock serializes readers and a word does not; it also finds the handle of the first `Counter` in the numbers, 0.4 to 1.2 ns a step behind Go's inline word, which is why the value now lives inline. The surface does not grow: no bound, no conversion, the same four methods, and the names the first gaps analysis asked for, `AtomicInt` and `AtomicBool`, are `Counter` and `Atomic<bool>` still.

**Design: `Sharded<T>`, a value held in pieces.** One `Counter` every task adds to is one cache line the cores take in turn: four tasks on four cores, 100,000 adds each, take 9.94 ms on the M1 with their four counters on one line and 0.80 ms with each on a line of its own (`11-reflection-at-compile-time.md`, the measure of `Align`). `Sharded<T>` gives a program the second without laying it out by hand: a `T` a core, each on a line of its own, a task changing the one of the worker it runs on, and a reader going over them all.

```go
var hits = sync.NewSharded(func() sync.Counter { return sync.NewCounter(0) })

func served() { hits.Shard().Add(1) }

func total() int {
	n := 0
	for c := range ref hits {
		n += c.Load()
	}
	return n
}
```

- **The shape.** `struct Sharded<T: Send> impl Opaque { shards []shard<T> }` over `struct shard<T: Send> @CacheLine { value T }`, so every shard begins a line and fills it, by the allocator's promise for a slice of aligned structs. `NewSharded<T: Send>(newShard func() T) Sharded<T>` calls `newShard` once a shard, in one allocation. `Opaque` leaves a `Sharded` no zero value ([Opaque structs](00-syntax-conventions.md#opaque-structs)), since a zero one would hold no shard and `Shard` would divide by its count of none; `var s sync.Sharded<sync.Counter>` and `sync.Sharded<sync.Counter>{}` are refused as a `Mutex`'s are. `Shard() ref T` lends the shard of the worker the task runs on; `Iter() Shards<T>` lends each shard in turn, a lending iterator as `deque`'s is, `Next() ref T?`, so `range ref` reads them. A `Sharded` is a slice header: moving it moves no shard, and the `ref T` that `Shard` returns is the shard's own address, so an add through it is the shard's.
- **A shard a core, all made at once.** `NewSharded` makes as many shards as the scheduler starts workers, the cores the process may run on, and `Shard` takes the worker's index, `i := worker(); if i >= len(s.shards) { i %= len(s.shards) }`: the scheduler's first workers each have a shard of their own, and a worker the monitor adds while the others are held in system calls shares one, by a division only that worker pays. A shard for each worker the monitor may grow to, sixteen a core, was the alternative: 16 KB of `Counter` shards on eight cores against 1 KB, for workers that exist only while others are held. A shard made on first use was the other, a branch on every `Shard` and a race over who makes it, for 128 bytes a core.
- **The worker, a native that is not exported.** `worker() int` is the runtime proper: the index of the worker the calling thread is, one held call that reads the thread's own state, 0 on a thread that is no worker, which is the main thread of a program that has not started the scheduler. It stays inside `sync`, and is not added to `task`, since the index can be out of date at the next point where a task may be switched, and a program that read it would build on a value that changes under it. `Sharded` needs no more than a hint: a task switched to another worker between reading the index and using the shard changes another worker's shard, which costs contention on that one change and nothing in correctness, since every change of a shard is the shard's own atomic or lock. `cores() int` is the second native, one system call, the count the scheduler starts workers by; `os.Cores` is the same call, but `sync` cannot import `os`, which imports `time`, which imports `sync`.
- **Bound by `Send`, not by a trait of its own.** A sealed trait `Shared`, listed by `Counter`, `Atomic`, `Mutex` and `RwLock`, was proposed so that `Sharded<int>` is refused where it is written. Safety does not need it: a `ref T` changes nothing except through an atomic or a lock (`03-ownership-across-tasks.md`), so a `Sharded<int>` can only be read, and the write a program meant is refused where it is made, `cannot assign to *plain.Shard() through a ref borrow`. The trait would refuse what a program most often shards after a counter, a struct of several, `struct Stats { hits sync.Counter; bytes sync.Counter }`, and would add a name to the package for a message the borrow rules already give.
- **No `Sum`.** A method on `Sharded<Counter>` alone is not a form the language has, since a receiver names fresh type parameters, and a package function for one instantiation, `sync.Total(s ref Sharded<Counter>) int`, would be a name for one case of a loop of four lines. The loop says what a total of shards is: each shard read at its own moment, exact once the writers have stopped, as after a `WaitGroup`'s `Wait`, and otherwise no one moment's total, which is what Java's `LongAdder.sum` documents.
- **A worker's shard, not a hashed one.** Java's `LongAdder` (`Striped64`) knows no worker: a thread hashes to a cell, moves to another after a failed compare-and-swap, and the table doubles under contention, up to the processors. A scheduler that knows its worker needs none of that, so a worker's shard is its own, with no hashing and no growth path.
- **The floor and the measure.** From one task, `Shard().Add(1)` is level with the add of a `Counter` in a block of the heap, 6.94 ns against 6.96 on the M1, and with Go's `atomic.Int64`, 6.97: the worker's index costs nothing that measures, and a loop that takes its shard once before it runs no faster. `BenchmarkCounterAdd`'s 2.2 ns is a `Counter` local to the benchmark, which the optimizer sees whole, and is no floor for a value tasks share; `BenchmarkCounterAddShared` is. Four tasks of 100,000 adds take 0.80 ms against 8.8 for one shared `Counter`, eleven times less, level with four counters each aligned to a cache line of its own. Go has no sharded value in its library and keeps its scheduler's processor index unexported, so the most a Go program can write is an array of padded counters, one a goroutine: 1.87 ms with a stride of 256 bytes, which keeps each word on a line of its own wherever the array lands, against 9.19 ms for one `atomic.Int64`. As with `Align`, it is a pair of benchmarks of `sync`, `BenchmarkCounterFromTasks` and `BenchmarkShardedFromTasks`, not a test with a ratio for a floor, since a ratio depends on the cores a run is given; the tests that stay are deterministic, no add lost over four tasks, a shard a core each made once, and a walk's first shard kept while the walk goes on. The rows are under **Measured** below.
- **What it keeps.** Memory safe: a shard changes only through what it holds, an atomic or a lock, as any value several tasks reach does, and the index read can only pick a shard that exists. No reflection: the shard count is a number at run time and the layout is `Align`'s. Borrows: `Shard` and `Iter` lend from a `ref Sharded<T>` under the rules of `04-borrows-ref-and-mut.md`, so no shard outlives the value or is reached through a stale slice. No collector: the shards are one slice's elements, dropped with it, and a `Sharded` allocates once, when made. Simple: one type, one iterator, two unexported natives of a line or two each, no new trait and no new rule. Checking every example is level with main, 7.317 ms against 7.312, though `sync` now imports `iter`, which a program reaches through `time` and `os`.

**Design: `WaitGroup.Spawn`.** `Spawn(f, a)` runs `f(a)` in a task counted in the group, as `spawn f(a)` does, and is named after that statement where Go's is named after `go`. The task's value goes beside the closure, `Spawn(f func(A), a A)`, as a spawned call's argument does, because a closure stored in a `func` value captures copies alone until closure environments own what they capture; Go 1.25's `WaitGroup.Go(func())` lets the closure capture anything, which its collector makes safe.

**Design: `Cond`, `Barrier`, `Semaphore` and `Lazy`.** Written in Snello over the package's `Mutex` and `Counter` and one primitive of the runtime's, the event below; each is made by its constructor and has no zero value, as the locks have none.
- **The event, the one new C, and why.** A wait parks its task on the task's own event, `eventSelf`, `eventSet` and `eventWait`, a few dozen lines in `sync.c` over the queue of waiters and the cancellable wait the locks and the channels already park on; each task's record holds one, since a task waits in one place at a time, as each goroutine has its own wait record in Go's runtime. Parking a task is the scheduler's, which no Snello code can do: it is the runtime proper, not library logic. The queue, its order, a signal passed on, a barrier's rounds, a semaphore's grants and every cancellation path stay in Snello.
- **Why not a channel, and why not a pool.** A one-value channel per waiter was built first, in Snello alone, and measured behind Go on four rows, since a channel pays for its ring, its handles and their counts where a wake needs none: the event took a barrier's round of four from 1005 ns to 561, a cond handoff from 192 to 135, eight tasks on a semaphore of two from 529 to about 405. Events the queue kept in a pool came next, and a woken waiter took the queue's lock again to give its event back, one lock more per waiter per wait, on which the tasks of other workers contended: the event of the task's own takes no lock once woken, and took the semaphore of two to about 335 ns, the barrier to about 540 and the cond handoff to 122.
- **`Cond`** (Go's `Cond`, Rust's `Condvar`, Java's `Condition`) is a handle with `Clone`. `Wait(g mut Guard<T>) bool` gives the lock back, waits and takes it again, the guard lent `mut` for the call so that the value's borrow stays in the caller's guard; `WaitWhile(g mut Guard<T>, waiting func(ref T) bool) bool` waits until `waiting` is false of the value. `Signal` wakes the longest waiting, `Broadcast` every waiter.
- **No signal is lost.** A waiter joins the Cond's queue before it gives the lock back, so a `Signal` after that cannot miss it, and parks on its task's event, so that a wait allocates nothing. A `Signal` with no waiter is not kept.
- **Cancellation.** Both waits return `false` when the task was cancelled, the lock retaken and the guard still valid, since in a cancelled task a wait returns at once, and a loop around a `Wait` that said nothing would spin. A cancelled waiter that had already been signalled takes the wake set on its event, so that its next wait does not end at once, and passes the signal on to the next waiter, so no signal is lost.
- **`Barrier`** (Rust's, Java's `CyclicBarrier`, C#'s), `NewBarrier(n) Barrier?`, `None` for `n < 1`, a handle with `Clone`: `Wait() bool?` returns once `n` tasks have called it, `Some(true)` for the one that arrived last, `Some(false)` for the rest, and it is used again for the next round. A cancelled task withdraws its arrival and gets `None`, so the round waits for another arrival instead of breaking for everyone.
- **`Semaphore`** (Go's `x/sync` `Weighted`, Java's, C#'s, POSIX's), `NewSemaphore(n) Semaphore?`, `None` for `n < 0`, a handle with `Clone`: `Acquire(n) Permit?` waits for `n` units in the order of arrival, so a large request cannot starve behind small ones, `None` when the task is cancelled or `n` is more than the semaphore holds; `TryAcquire(n) Permit?` takes them only if they are free now and no one is queued. A `Permit` gives its units back in its `Drop` and owns a handle on the semaphore, so it is `Send` and moves into the task it bounds.
- **`Lazy<T: Send>`** (Rust's `LazyLock`, Go's `OnceValue`, Java's and C#'s `Lazy`), `NewLazy(f)` and `Get() ref T`: `f` runs on the first `Get`, in the task that makes it, and every later `Get` is one atomic load of a `Counter` and no lock. It is lent with `ref` as `Once` is, so a package variable holds one, which the time zones' cache needs. A `Get` waits while another task runs `f`, as a lock waits, not a point of cancellation, and a panic in `f` leaves it unset, so the next `Get` runs `f` again.
- **Deadlines are the task's.** The waits of `Cond`, `Barrier` and `Semaphore` are the event's cancellable wait, which a cancel ends as it ends a receive; a deadline is `task.Within`'s, so no wait takes a timeout.

**Design: a deadlock of locks found as it forms.** What the checker and the whole-program detector already caught: a lock taken again through the variable whose guard lives is refused, and a program in which no task can run again stops with `all tasks are asleep - deadlock!` (`06-tasks-and-channels.md`). What they did not: a task that takes its own lock again through a second handle while anything else lives, and two tasks that take two locks in opposite orders while any other task runs or a timer is pending; each hung, its tasks parked for ever. Deadlock is not decidable in general, and the static cures, lock levels or ordering types, put a concept on every program that locks; this finds the deadlock at run time, as it forms, and panics instead of hanging.
- **The owner is in the lock's word.** The word is 0 when the lock is free and otherwise the address of a frame on the stack of the task that holds it, with a bit set when a task may be waiting, the frame's alignment leaving the low bits free. The compare-and-swap that takes the lock writes the taker's frame instead of a 1, so the owner costs no instruction and no read of the thread, which on macOS is a call; the uncontended lock and unlock stay 9.0 ns. This is HotSpot's stack locking, whose lock word holds the address of a record on the owner's stack and whose `Thread::is_lock_owned` asks which stack holds an address. Since the word changes only by the compare-and-swap that takes the lock, it never names a task that no longer holds it.
- **A lock taken again, in every build.** A task about to park on a lock first asks whether the frame in its word is on its own stack, a spawned task's stack or the main thread's, whose top is read from the program's arguments as it starts; if it is, the task holds the lock already, through another handle, and panics with `deadlock: the task waits for a lock it holds`. The check runs only on the way to a park, so a lock taken or waited for otherwise pays nothing.
- **A cycle of tasks, in the checking build.** A task about to park on a lock's word lists itself, with the lock, under the list's own lock, and follows the chain: the lock's holder, among the listed tasks, by the stack that holds the frame in the word; the lock that holder waits for; its holder; and so on. A chain that comes back to the task is a cycle, since each task of it holds what the next waits for, and the last of them to park finds it and panics with `deadlock: the task waits for a lock held by a task that waits, through a chain of tasks waiting for locks, for a lock this task holds`; one that reaches a lock whose holder is not listed ends, since that holder runs and will give the lock back. A listed task woken for its lock tries it again and parks again while its holder holds it, so a cycle found is a deadlock.
- **Why the cycle check is the checking build's alone.** Measured on an M1 against the code before it, the median of ten alternating runs: the list's lock, taken twice on every park, slowed four tasks adding to one `Mutex<int>` from 10.0 ns an add to 14.1; without the list it was 10.0, and the check of a lock taken again alone 9.8 against 9.7. With the relock check in every build and the cycle check in the checking build, twenty alternating runs put that row at 9.4 against 9.2, one task at 9.0 against 9.1, a barrier round at 488 ns against 504 and eight tasks on a semaphore of two at 311 against 331.
- **The panic is the task's.** Its guarded values are dropped, its locks among them, and the program ends with status 2, or the handle of a task spawned as an expression receives `Err`, as for any panic; the trace names the `Lock` that would have waited for ever.
- **What it leaves out.** A cycle through a read lock, since readers share the lock and none is its owner; a wait on a `Cond`, a `Barrier`, a `Semaphore` or a channel, which is not a lock's and stays the whole-program detector's; and in a release build, a cycle of two tasks or more.
- **References.** HotSpot's stack locking and its `ThreadService::find_deadlocks_at_safepoint`, the wait-for graph a database walks, the deadlock detection `parking_lot` offers as an option, Linux's lockdep, which checks orders in a debugging kernel.

**References.** Rust's `std::sync` (`Arc`, `Mutex`, `RwLock`, `Condvar`, `Barrier`, `LazyLock`), Go's `sync` and `x/sync`.

**Measured.** `Counter` against `Mutex<int>`, above, and the word against the lock below. The batch's four types against Go 1.27's `sync.Cond`, `x/sync/semaphore` (v0.25.0) and `sync.OnceValue` and Rust 1.98's `Condvar`, `Barrier` and `LazyLock`, on a MacBook with an M1, eight cores, macOS, the median of three runs:

| Row | Snello | Go | Rust |
|---|---|---|---|
| a cond handoff between two tasks | 115 ns | 120 ns | 1450 ns (threads) |
| a barrier's round of four | 505 ns | 630 ns | 4400 ns (threads) |
| eight tasks on a semaphore of two | 333 ns | 290 ns | none in `std` |
| a semaphore's acquire and release, uncontended | 24 ns | 27.2 ns | none in `std` |
| `Lazy.Get` after the first | 1.3 ns | 2.5 ns | 0.7 ns |
| a `Mutex`'s lock and unlock, uncontended | 9.0 ns | | |

In the Linux image on the same machine, by the processors a program is given: on one, the semaphore of two 42 ns against Go's 56 and the barrier 335 against 406; on four and on eight, the semaphore level with Go's, 267 to 290 ns, and the barrier ahead, 525 against 580 and 615; on two, the semaphore 410 ns against 266 and the barrier 900 against 373, where the second worker spins once a round to find each task a wake made runnable, which is the scheduler's on two workers and not the package's. The uncontended semaphore is 35 ns there against 27.

The word against the lock, before the word form was built: `Counter` stands for the word, since it is the hardware word with a handle, and `Atomic<bool>` and `Atomic<int>` for the lock form; Go 1.27's `atomic.Bool`, `atomic.Int64` and a `sync.Mutex` over a `bool` beside them.

| Row | Snello lock | Snello word | Go word | Go mutex |
|---|---|---|---|---|
| a load, one task, macOS | 10.0 ns | 2.2 ns | 2.1 ns | 13.9 ns |
| a load, one task, Linux | 11.8 ns | 2.2 ns | 2.0 ns | 13.6 ns |
| a store, one task, macOS | 10.0 ns | 2.1 ns | 2.1 ns | |
| a store, one task, Linux | 14.8 ns | 3.2 ns | 2.0 ns | |
| two compare-and-swaps of a state, macOS | 20.3 ns | 13.3 ns | 13.2 ns | |
| two compare-and-swaps of a state, Linux | 29.0 ns | 13.3 ns | 13.3 ns | |
| 400,000 loads over four tasks, macOS | 4.46 ms | 171 µs | 122 µs | 28.5 ms |
| 400,000 loads over four tasks, Linux | 6.42 ms | 185 µs | 136 µs | 28.4 ms |

The lock form is five times the word on a load alone and twenty-six to thirty-five times under four readers; Snello's lock under four readers is six times faster than Go's mutex. The word matches Go on compare-and-swap and trails it by 0.4 to 1.2 ns on a load and a store, which is the dependent load of `Counter`'s handle before the value lived inline.

After the change, the same rows, `Atomic<bool>` now the word form and `Counter` the inline word; the shared rows load a variable the program also stores to, since the compiler removes an atomic load of a package variable the program never stores to, which a benchmark of loads must not let it:

| Row | Snello `Atomic<bool>` | Snello `Counter` | Go word |
|---|---|---|---|
| a load, one task, macOS | 2.20 ns | 2.20 ns | 2.05 ns |
| a load, one task, Linux | 2.17 ns | 2.17 ns | 2.05 ns |
| a store, one task, macOS | 2.20 ns | 2.21 ns | 2.14 ns |
| a store, one task, Linux | 2.24 ns | 2.24 ns | 2.04 ns |
| two compare-and-swaps of a state, macOS | 13.2 ns | | 13.2 ns |
| two compare-and-swaps of a state, Linux | 13.3 ns | | 13.3 ns |
| 400,000 loads over four tasks, macOS | 165 µs | 166 µs | 122 µs |
| 400,000 loads over four tasks, Linux | 180 µs | 182 µs | 136 µs |
| bytes an atomic takes | 1 (`bool`), 8 (`int`), 16 (`string`, no block) | 8 | 4 (`atomic.Bool`), 8 (`atomic.Int64`), 16 and a block per store (`atomic.Value`) |

The lock form that every program had is gone from the rows: `Atomic<bool>` is the word. On one word the instruction is the same on both sides and the rows are equal within the loop's noise; the 0.1 ns on a load and the 44 µs over 400,000 shared loads are one thing, the check a package variable made by a call pays on each access, an acquire load and a compare of its made word, which Go's statically zero atomic has not. It is the cost of every package variable with a call for its initial value, a `Mutex` or a map as much as an atomic, and a decision of its own: a constructor that only arranges constant arguments, `NewAtomic(false)`, made at the start as a literal is. Four tasks storing one word is a fight on one line on both sides, placement-bound, and swings from 103 µs to 2.2 ms between runs on both machines, so it is not a measure of the atomic and is not quoted.

`Sharded<Counter>` against one `Counter`, four counters each aligned to a cache line of its own, and Go 1.27's `atomic.Int64` alone and in an array padded to a stride of 256 bytes, one a goroutine; four tasks of 100,000 adds each. On the M1 under macOS and in the arm64 Linux image (kernel 7.0.14-linuxkit, eight processors), the median of three runs:

| Row | Snello `Sharded` | Snello `Counter` | Snello aligned array | Go `atomic.Int64` | Go padded array |
|---|---|---|---|---|---|
| an add, one task, macOS | 6.94 ns | 6.96 ns (heap) | | 6.97 ns | |
| an add, one task, Linux | 6.90 ns | 6.90 ns (heap) | | 6.92 ns | |
| 400,000 adds over four tasks, macOS | 0.80 ms | 8.83 ms | 0.80 ms | 9.19 ms | 1.87 ms |
| 400,000 adds over four tasks, Linux | 0.81 ms | 8.76 ms | 0.81 ms | 8.63 ms | 1.88 ms |

#### `task`

Handles on tasks, groups, deadlines and cancellation.

**API.** `Handle<T>` with `Join`, and `Panic` with `Message`: what `spawn` written as an expression gives, a handle on the task whose `Join` returns `Result<T, Panic>`; `Group` with `NewGroup`, `Add`, `Cancel` and `Wait`; `Within`; `Cancelled`.

**Design: cancellation and deadlines belong to the task, and no call takes a context.** The model, its comparison with Go's `context` and the runtime are in "Cancellation and deadlines" of `06-tasks-and-channels.md`; this is the library's side. Go's library needed a second form of every blocking call once `Context` came, `DialContext` beside `Dial`, and still has calls a context cannot reach; here each call is written once, and cancellation reaches it through the task that makes it.
- **`task.Within(d time.Duration, body func() T) T?`** runs `body` with a deadline `d` from now, which every call the body makes and every task it starts inherits, and returns `Some` with what the body returned, or `None` when the body was cut short, by the deadline or by a cancel of the scope around it; a value returned after the cut is dropped. A deadline only narrows: inside a scope with less time left, the earlier one holds.
- **`task.Group` is a scope.** `NewGroup` makes it under the scope it is made in, `Add` puts a task under it with every task that task starts, `Cancel` cancels it, and the first member to panic cancels the others; `Wait` returns once every member has ended, with the panic of the first to fail. `Done` goes: a member no longer selects on a channel to learn of a failure, since its waits are woken.
- **`task.Cancelled() bool`** reports whether the running task's work is cancelled: its scope or one around it cancelled, or a deadline passed.
- **Every call that waits is a point where cancellation lands, and says it in the form it has.** A call returning `Result<T, io.Error>`, `net`'s `Dial`, `Accept`, `Read`, `Write` and `LookupHost` and what is built on them, fails with Kind **`io.Cancelled`**, the new kind, or with `io.TimedOut` for a deadline, which a socket deadline already gives, so a program handles both deadlines alike. A receive gives `None` and a send drops its value, as at a channel's end; `select` sees each of its channels as ended; `time.Sleep` returns. `Join`, `Wait` and a lock wait for what they wait for.
- **No context parameter, no `ctx.Value`.** A function's signature does not change for cancellation; request-scoped data is a parameter.

### Network

#### `net`

TCP, UDP, Unix sockets and addresses as values.

**API.** `Listen`, `ListenOptions` with `ReusePort`, `ReadBuffer`, `WriteBuffer`, `Backlog`, `Listen` and `ListenUDP`, `Listener` with `Port`, `Addr`, `Accept` and `SetDeadline`, `Dial`, `DialTimeout`, `LookupHost`, `Conn` with `Read`, `Write`, `WriteString`, `Close`, `LocalAddr`, `RemoteAddr`, `SetDeadline`, `SetReadDeadline`, `SetWriteDeadline`, `CloseRead`, `CloseWrite`, `SetNoDelay`, `SetKeepAlive`, `SetReadBuffer`, `SetWriteBuffer` and `Split`, giving a `ConnReader` and a `ConnWriter`, with the scheduler's poller, over IPv4 and IPv6 and by name; `UDPConn` from `ListenUDP` and `DialUDP`; `UnixListener` from `ListenUnix` and a `Conn` from `DialUnix`; `Addr`, `AddrPort`, `AddrError`, `ParseAddr`, `ParseAddrPort`, `AddrFrom4`, `AddrFrom16`, `AddrPortFrom`, `IPv4Unspecified`, `IPv6Unspecified`, `SplitHostPort`, `JoinHostPort` and `LookupPort`.

**Design: addresses.**
- **An address is a host and a port** from 0 to 65535: the host an IPv4 address, an IPv6 one, with the interface after a `%` where it needs one, or a name, which is looked up; an empty host is every address for `Listen` and this machine for `Dial`, as in Go.
- **Errors.** A port out of range is refused with an Error that says so, `listen tcp: address 70000: invalid port`, and a name with no address is `Kind` `NotExist`, `dial tcp: lookup nosuch.invalid: no such host`.
- **IPv6.** IPv6 listens, dials and prints as Go's does, `[::1]:8080`, and `Conn.LocalAddr`, `Conn.RemoteAddr` and `Listener.Addr` lend their addresses as strings. An IPv4 peer of a listener on both families prints as IPv4, `127.0.0.1:50338`, as Go prints it.
- **What `Listen` listens on.** An empty host listens on every address of both families where the system has IPv6 and of IPv4 where it has not, as Go's does; `"::"` listens on both families, the socket made to take IPv4 as well on a system that does not by default; and `"0.0.0.0"` stays IPv4 alone, where Go quietly makes it both, which surprises the program that asked for IPv4. A name given to `Listen` listens on its first IPv4 address, Go's choice, so `localhost` is `127.0.0.1`.

**Design: names, looked up on threads of the runtime's own.**
- **The system's resolver.** `Dial("example.com", 443)` looks the name up, and `LookupHost` returns a name's addresses, through the system's resolver, `getaddrinfo`, and on Windows `GetAddrInfoW`, its name converted to UTF-16, as Rust's standard library and Go's resolver on Darwin look one up, so that the hosts file, the name service switch, mDNS and a VPN's own name servers all hold as the system has them. A client of the DNS protocol of the library's own, Go's pure resolver, is a protocol, which the rule for what joins keeps out.
- **Why threads of its own.** `getaddrinfo` blocks for as long as the name servers take, seconds for one that does not answer. A lookup on the poller's thread, where it would not block a worker either, would stop every socket's events for as long as it took, since one thread waits on the poller for all of them.
- **The pool.** The lookups run on a pool of threads of the runtime's own while the task parks, as Go runs its lookups through the system on threads of their own, at most 500 at once, and as Tokio's pool for blocking calls does, 512 with an idle thread ending after ten seconds: a thread starts when a lookup finds none idle, up to 500, and one idle for ten seconds ends.
- **Measured hung.** A program of 64 tasks in lookups against a name server that does not answer, which holds each for twenty seconds, finished its computation in one second and exited without waiting for them, measured in Linux with the name server pointed at an address that does not route.
- **A lookup given up on.** A lookup the task gave up on runs to its end on its thread, since `getaddrinfo` cannot be stopped, and the record the two share is freed by whichever of them lets it go last. The task is in the record before the lookup is queued and is always taken out by the thread or the timer, which wakes it through the runtime's handoff (`06-tasks-and-channels.md`), so it leaves only once its waker is done with it.
- **Tested beside the workers.** On Linux and macOS `runtime/runtime_test.go` holds the lookups to running beside the workers with a `getaddrinfo` of the test's own that blocks until let go: twice as many hung lookups as workers, a task spawned after them that computes, and a timeout of 50 ms that fires on time.
- **Trying the addresses.** The addresses come in the order the system sorts them, by RFC 6724 where it does, and `Dial` tries them in turn until one connects and reports the first one's failure, as Go's `dialSerial` does; the time `DialTimeout` has left after the lookup, which it covers, is shared among the addresses still to try, at least two seconds each unless less is left, Go's `partialDeadline`.
- **No Happy Eyeballs.** Go goes one step further for a name with addresses of both families, racing them with a head start of 300 ms for the first, RFC 8305's Happy Eyeballs; Rust's standard library tries them in turn, as this does, and a host whose IPv6 address does not answer holds a dial without a timeout until the system gives up on it.
- **Lookup errors.** A name with no address is an `io.Error` of `Kind` `NotExist`, worded as Go words it, `dial tcp: lookup nosuch.invalid: no such host`, and a lookup the timeout cut short is `TimedOut`, `dial tcp: lookup example.com: i/o timeout`.
- **TLS stays out**, as a library over a system library, bound as chapter 15 of the book binds C. UDP and Unix sockets, first left out, UDP until a program needs it and Unix sockets for good, are reopened by the subject's completion below.

**Design: a connection's two halves.** A server that pushes to a client while the client keeps sending, publish and subscribe the case at hand, needs one task reading a connection while others write it; a `Conn` has one owner, and none of the ways around that works: the connection under a lock has the reader hold the lock while it waits, a task cannot wait on a socket and a channel at once, and reads with a short deadline cost a wake per connection every few milliseconds.
- **`Split` hands the two directions to two owners.** `func (c Conn) Split() (ConnReader, ConnWriter)` takes the connection whole: a `ConnReader`, an `io.Reader` with `Read`, `SetReadDeadline`, `CloseRead`, `LocalAddr` and `RemoteAddr`, and a `ConnWriter`, an `io.Writer` with `Write`, `WriteString`, `SetWriteDeadline`, `CloseWrite`, `SetNoDelay`, `LocalAddr` and `RemoteAddr`, each `Send`. A Unix socket's `Conn` splits the same way, being the same type.
- **The socket closes when the last half goes.** The halves share it through a `sync.Arc` of a value whose `Drop` closes it, so it is closed once, after its last user, in either order. A half has no `Close`: closing the socket under the other half would end that half's work without its owner's word, and `CloseRead` and `CloseWrite` end one direction, as on a `Conn`.
- **No new C.** The runtime already waits for a socket's two directions apart, a word, a handoff and a deadline for each, on every system: a task parked in a read holds up no write of the other half. The halves and a `Conn` share their reads, writes, shutdowns and options as functions over the socket and its names, `readSocket`, `writeSocket`, `shutSocket` and `setSocketOption`, so that none is written twice.
- **Memory safety.** Each half has one owner, so a read and a write never race on a half; the two touch the socket's two directions, which the runtime keeps apart; the count that closes the socket is the `Arc`'s. Go lets two goroutines call `Read` and `Write` on one `net.Conn`, locking each direction inside, and the type says nothing of which may do what; owned halves say it in the type.
- **Measured.** A round trip over the loopback, a write and a read of four bytes, took 17.6 µs with `Split`'s change against 17.5 µs before, the median of seven runs each within the runs' spread, on an Apple M1, macOS 27.2.1, the program built by the compiler before and after the change: a `Conn`'s reads and writes cost what they did.

**Design: deadlines are Go's**, after the review of `os` and `net` found a server could not drop a client that stopped sending.
- A deadline is a point in time after which an operation that has not finished fails with Kind `io.TimedOut` and Go's message, `read tcp 127.0.0.1:50338->127.0.0.1:8080: i/o timeout`, holding for every operation until moved, so one deadline bounds a request of many reads, which Rust's timeout per call, `set_read_timeout`, cannot.
- The zero `Time` is none, and a deadline passed fails every operation at once, even with bytes waiting, until it is set again.
- The runtime keeps them as Go's `pollDesc` keeps `rd` and `wd`: one timer per socket and direction in the timers' heap, moved when the deadline is set again, which marks the deadline passed and takes out the task waiting.

**Design: the examples over `net`.**
- **The state machine's sketch** named a `net.Socket` and a `net.Dial("...")` with no address and no way to fail, which no library has: Go's `Dial` takes an address and returns an error, and so does this package's, `Dial(host, port)` returning a `Result<Conn, io.Error>`, and it needs a peer listening. Widening the package for a sketch would go against the rule for what joins, so the example moved to `net`, not `net` to the example: it opens a `net.Listen` on a port the system picks, dials it, and its `Session` owns the `net.Conn`; once the state that held the session is dropped, the listener's accepted side reads the end of the connection, which shows the point the example makes, that a socket closes where its state goes.
- **The cache-server example serves over `net`, and its three checker errors were the sketch's.** The sketch imported `net/http`, `db` and `json`, which the library does not have and the rule keeps out, read the map through `c.Get()[ref id]` bound as an option, called `sync.Arc.New`, and was expected to fail on `sync.NewArc(sync.NewRwLock(map[string]Entry{}))`, a nested generic call whose argument the checker would not infer.
- **Each settled on the example's side** and changed nothing in the library: a map's `Get` lends `ref V?`, which an `if` binding takes, while `m[k]` is the read that gives the zero value; `sync.NewArc` is the constructor, as `rc.New` is; and the checker infers the outer call's argument from the inner call's result, as it does for every nested call.
- **The cache server** is a server over a port it prints on standard error, speaking `GET key`, `SET key value`, `QUIT` and `SHUTDOWN` a line at a time, a task per connection holding a clone of an `Arc<RwLock<map>>`, a `GET` under the read lock and a `SET` under the write lock for the one request, and a `Session` whose `Drop` reports the close before the connection's own `Drop` closes the socket, so that the report is on standard output when the client sees the end, which is what lets the suite compare it.
- **Its accept loop** watches for the stop with a deadline of a tenth of a second on `Accept` and a `select` with a `default`, since there is no select over sockets; a server that stops on a signal is the shape `net` serves. The suite drives the program with a script beside it, `examples/cache-server/cache-server.script`, a section per connection of lines sent and replies expected, the convention for any example that serves.

**Design: the subject completed.** Every decision, loop, retry, address layout and error text is Snello: `addr.snello`, `port.snello` and `socket.snello`, with each system's constants and the layout of its `sockaddr` in `socket_darwin.snello`, `socket_linux.snello` and `socket_windows.snello`. The TCP path keeps the C it has (How the library is built); the new C is the natives below, each one call of the system.
- **Addresses as values**, in Snello alone: `Addr`, an IPv4 or IPv6 address, a `Copy` value that is `Eq`, `Ord` and `Hash`, sixteen bytes, the family and the zone, an IPv6 address's interface kept as a name in a table of the package's that a name is added to once (Go's `netip.Addr`, Rust's `IpAddr`), with `ParseAddr`, `AddrFrom4`, `AddrFrom16`, `Is4`, `Is6`, `Is4In6`, `Unmap`, `As4`, `As16`, `Zone`, `WithZone`, `IsLoopback`, `IsMulticast`, `IsPrivate`, `IsUnspecified`, `IsLinkLocalUnicast`, `IsGlobalUnicast` and `String`, written and read by RFC 4291 and RFC 5952.
- **`AddrPort`** (Go's `netip.AddrPort`, Rust's `SocketAddr`) with `AddrPortFrom`, `ParseAddrPort`, `Addr`, `Port` and `String`; `SplitHostPort`, giving views of its argument, and `JoinHostPort`, the port as text, since it may be a service's name; `LookupPort`, the services file read in Snello, `/etc/services`, and on Windows `drivers\etc\services`, of the same format.
- **UDP**: `UDPConn` (Go's `UDPConn`, Rust's `UdpSocket`) from `ListenUDP(host, port)` or `DialUDP(host, port)`, with `ReadFrom` giving the length and the sender's `AddrPort`, `WriteTo` an `AddrPort`, `Read` and `Write` once connected, `LocalAddr`, `RemoteAddr() AddrPort?`, the three deadlines, `SetBroadcast`, `SetTTL`, `JoinGroup`, `LeaveGroup`, `SetMulticastTTL`, `SetMulticastLoopback`, `Close` and `Drop`; a datagram longer than the buffer is cut, as every system cuts it.
- **Unix sockets**, stream: `ListenUnix(path)` giving a `UnixListener` with `Accept`, `Addr` and `SetDeadline`, whose `Drop` removes the socket's file so that a server started again can listen, and `DialUnix(path)` giving a `Conn`, on Linux, macOS and Windows' AF_UNIX, Linux's abstract names starting with `@` (Rust's `UnixListener` and `UnixStream`, Go's `unix`); a `Conn` names its network in its messages.
- **On `Conn`**: `CloseRead` and `CloseWrite` (Rust's `shutdown`), `SetNoDelay`, and `SetKeepAlive(idle time.Duration?)`, `None` off, `Some(d)` probing after `d` idle and every `d` after.
- **`SetReadBuffer` and `SetWriteBuffer`** on `Conn` and `UDPConn`, Go's names, `SO_RCVBUF` and `SO_SNDBUF` through `setOption`; Linux doubles the size for its bookkeeping and keeps a minimum (`socket(7)`). A value below zero or past what the option's 32 bits hold is refused before the system is asked, for every option of an int.
- **`ListenOptions` holds what must be set before a socket is bound or listens**, in the shape of `os.OpenOptions`, the struct `os` already opens a file through, so that the two read alike: `net.ListenOptions{ReusePort: true, ReadBuffer: 1 << 20, Backlog: 4096}.Listen(host, port)` and `.ListenUDP(host, port)`, each field at zero leaving the system's default. They are the settings tokio's `TcpSocket` gives before its `listen(backlog)`, `set_reuseport`, `set_recv_buffer_size` and `set_send_buffer_size`, Go's `net.ListenConfig` keeping them behind a function over the raw descriptor, which no Snello program is handed. `ReusePort` sets `SO_REUSEPORT` before the bind, which `socket(7)` says it must be, where the issue's sketch set it on a listener already bound. `ReadBuffer` and `WriteBuffer` set the buffers before the socket listens, which `tcp(7)` says is when a size takes effect on the connections, as Java's `ServerSocket` asks a receive buffer above 64 KiB to be set before it binds; a `Conn`'s `SetReadBuffer` stays for one connection. `Backlog` is `listen`'s, the system's largest at zero, as `Listen` always kept, and each system limits a larger one silently (`listen(2)` on Linux and on macOS, Winsock's `listen`). A struct of `ReusePort` alone was built first; the owner's review asked what a struct of one field gives, and these are the settings that belong in it, being the ones a socket takes only before it listens. `Listen` and `ListenUDP` are `ListenOptions{}`'s, and `Listen` moved from C to Snello to have them, over `socketOpen`, `setOption`, `bindTo` and `listenOn`: `SO_REUSEADDR` off Windows, both families on `::`, IPv4 alone where the system has no IPv6, as the C did.
- **A shared port is each system's own**, and the documentation states each rather than promising one. Linux spreads the connections `accept` takes, and the datagrams, over the sockets, by `socket(7)`, since Linux 3.9. macOS lets them share the port and does not spread them: measured on an Apple M1, macOS 27.2, two listeners with `SO_REUSEPORT` and 200 connections, 0 to the first and 200 to the second. Windows has no such option, its headers defining no `SO_REUSEPORT`, and its `SO_REUSEADDR` "allows a socket to forcibly bind to a port in use by another socket" (Microsoft's "Using SO_REUSEADDR and SO_EXCLUSIVEADDRUSE"), so `ReusePort` there is refused with an `io.Error` of the new kind `Unsupported`.
- **Multicast was in already**: `JoinGroup` and `LeaveGroup` on `UDPConn`.
- **Left out by name:** `LookupAddr`, which is a DNS client of its own in Snello, or logic added to the resolver's C, and Rust's `std` has none; datagrams over a Unix socket, which Windows lacks, UDP on loopback serving the need; Go's `netip.Prefix`, Go's alone.

**Design: the new natives, and why each is C.** Each is one call of the system, in `net.c` and `lookup.c`, returning the system's error number, which the Snello code retries on, waits on or words; an address crosses as the system's `sockaddr` in bytes, which the Snello code writes and reads for each system. Two do a step more, and both are the runtime's own: a socket made or accepted is readied for the poller, non-blocking, closed on exec and watched, as every socket the runtime makes is, and a wait parks the task.

| Native | The call | Why C |
|---|---|---|
| `socketOpen` | `socket`, `WSASocketW` on Windows | the descriptor joins the poller, the runtime's; on Windows a datagram socket is made by `WSAIoctl` not to report an unreachable peer as a reset of its next read, which would end a server's reads |
| `bindTo` | `bind` | a system call |
| `listenOn` | `listen` | a system call, with the backlog the TCP path uses |
| `connectTo` | `connect` | a system call; the wait for it is `waitReady` |
| `acceptFrom` | `accept4`, `accept` | a system call; the descriptor joins the poller, and a connection gone before it could be readied is closed and reported as `ECONNABORTED`, which the Snello loop skips as it skips one gone before the accept |
| `receiveFrom` | `recvfrom` | a system call |
| `sendTo` | `sendto` | a system call |
| `sockName` | `getsockname` | a system call |
| `peerName` | `getpeername` | a system call; a connection woken before it was made has no peer, and waits again |
| `setOption` | `setsockopt` | a system call |
| `optionInt` | `getsockopt` | a system call; a pending error read as the common code on Windows |
| `shutdownSocket` | `shutdown` | a system call |
| `waitReady` | the poller's park | parking a task is the scheduler's |
| `deadlinePassed` | the socket's deadline | the deadline's timer is the runtime's |
| `interfaceIndex` | `if_nametoindex` | a call of the system's library |
| `interfaceName` | `if_indextoname` | a call of the system's library |

**References.** Go's `net` and `net/netip`, Rust's `std::net` (`UdpSocket`, `IpAddr`, `SocketAddr`, `TcpStream::shutdown`, `set_nodelay`); RFC 6724, RFC 8305.

**Measured.** On an Apple M1 MacBook Pro of eight cores, macOS 27.2.1, against Go 1.27.4, the median of three runs, and in the arm64 Linux image on the same machine on four processors; Rust 1.98's `IpAddr` parses and prints the same four texts, the zoned one left out since it has no zone, in 111 ns:

| Row | Snello | Go |
|---|---|---|
| a UDP round trip over loopback, Linux image | 3.99 to 4.12 µs | 4.17 µs |
| a TCP round trip over loopback, Linux image | 4.49 to 4.52 µs | 4.67 µs |
| a UDP round trip over loopback, macOS | 18.1 to 19.0 µs | 18.5 to 20.1 µs |
| a TCP round trip over loopback, macOS | 18.3 to 19.6 µs | 19.2 to 19.6 µs |
| `ParseAddr` and `String` of four texts, a call, macOS | 53.7 ns | 81.7 ns |
| `ParseAddr` alone, macOS | 28.5 ns | 42.2 ns |
| `String` alone, macOS | 23.4 ns | 40.2 ns |
| `ParseAddr` and `String`, Linux image | 61.4 ns | 84.5 ns |
| `ParseAddr` alone, Linux image | 32.2 ns | 45.8 ns |
| `String` alone, Linux image | 23.2 ns | 41.0 ns |

`String` writes an address into a block of its frame, by places a register holds, and makes the string once, of its own length; a field of an IPv4 address and a group of an IPv6 one are written by divisions and shifts the compiler knows. An earlier form pushed each number onto a slice through one routine that divided by a base given when the program ran, and took 51.5 ns on macOS where Go took 40: the plain IPv4 forms were the slow ones, 45 ns against 20, and the zoned one, which takes the zones' lock to copy its name, was ahead of Go's already. A zone is found in the table by comparing its name with the few a machine has, and by a map once a program has named more than eight, so that a program reading addresses others wrote does not search a table they made long. The zones' table keeps what the system last said of an interface for a minute, the time Go's `net` keeps its own table of zones, in the two directions apart: the index for a name, on the way to a socket, and the name for an index, on the way from one, since a system may know an interface by several names and gives one, its own, for the index, so that a datagram's sender is always named as the system names it. A zone is an interface's name first, and a name no interface has is read as an index in digits, as `getaddrinfo` reads one and a TCP dial here does. A datagram to or from a zoned address then asks the system nothing, where each asked `if_nametoindex` or `if_indextoname` before: 200 calls for 200 datagrams in the Linux image and one now, and a round trip to a zoned address over loopback on macOS took 81 µs where it takes 14.9, Go's 14.9, a plain one 9.6 in the same run. The path of an Error, `udp 127.0.0.1:53` or `unix /run/app.sock`, is put together where a call has failed and nowhere else. The round trips came ahead of Go when a keeper that leaves its wait on the poller's events stopped waking another worker first (`06-tasks-and-channels.md`, history).

### Time

#### `time`

Instants, durations, the calendar, timers and tickers.

**API.** `Time`, `Duration`, `Now`, `Since`, `Unix`, `UnixMilli`, `UnixMicro`, `Date`, `Sleep`, `After`, `Tick`, `AfterFunc`, `Timer`, `NewTimer`, `Ticker`, `NewTicker`, `Nanosecond` to `Hour`, `Month`, `Weekday`, `Parse`, `ParseInLocation`, `ParseDuration`, `ParseError`, `RFC3339`, `RFC3339Nano`, `RFC9557`, `DateTime`; `Time`'s `Sub`, `Add`, `AddDate`, `Format`, `IsZero`, `Truncate`, `Round`, `Year` to `YearDay`, `ISOWeek`, `Date`, `Clock`, `DateTime`, `In`, `Local`, `UnixMilli`, `UnixMicro`; `Duration`'s `String`, `Round`, `Truncate` and `Abs`; the zones, `Location`, `Zoned`, `Civil`, `ZoneError`, and the dates and times without a zone, `PlainDate`, `PlainTime`, `PlainDateTime`, `Period`, below.

**Design: instants.**
- **A `Time` is Go's**: wall seconds and nanoseconds since 1970, which reach far past any date a program meets, and for a `Time` from `Now` a monotonic reading that comparing and `Sub` use when both hold one; `Sub` saturates at the longest `Duration`, and `==` means the same instant, Go's `Equal`. This came after the review found nanoseconds in one `i64` wrapping outside 1678 to 2262 and a `Since` the wall clock could move.
- **`Duration`** has Go's `String`, `Round`, `Truncate` and `Abs`, `String` by Go's own algorithm, `1h30m0s`, `1.5µs`, `0s`.
- **Printing.** A `Time` prints in UTC, `2006-01-02 15:04:05.999999999 +0000 UTC`, where Go prints the local zone and, for a `Time` from `Now`, the monotonic reading after `m=`: the zone's name and the reading's form need the runtime, and the civil date is Go's `absDate` computed in Snello. `fmt` prints both by their `String`, as Go's does: `type Duration i64 impl fmt.Stringer` and `struct Time impl ..., fmt.Stringer` (a `type` declaration lists traits after the type it is declared over, `00-syntax-conventions.md`).
- **The zero `Time`.** `IsZero` reports the zero `Time`, `var t time.Time`, Go's method, which a deadline of none is; Snello's zero `Time` is the start of 1970, where Go's is year 1.

**Design: the calendar.**
- **UTC for a `Time`; a zone for a `Zoned` (below).** `Date` returns `Time?`, `None` for a date that does not exist, where Go moves 30 February to 1 March; the accessors `Year` to `YearDay`, with `Month` and `Weekday` enums; `AddDate` clamps the day to the month's last, the rule of Java's and Rust's calendars, where Go's 31 January plus a month is 3 March; `Truncate` and `Round` from year 1.
- **The civil date is the Neri–Schneider algorithm**, the one Go, libstdc++ and .NET use, in Snello, for `Format` and `Parse` as for the accessors: the formatting and the parsing are Snello over it, written a directive at a time into a `[]byte` reserved once, and the runtime's part of `time` is the clocks and the timers alone.
- **The exchange layouts.** The two layouts programs exchange times in, `RFC3339` with and without the fraction, are written and read in place, each field at its index, since a text whose shape is known needs no layout read.
- **Layouts are strftime's directives** rather than Go's reference time, since a mistake in a reference layout prints as text where a mistake in `%Y-%m-%d` is caught by the compiler, which checks every layout as it checks a `fmt` format: a layout is a literal or a constant.
- **`Parse` is strict**: an unknown zone abbreviation is an error, not UTC. `ParseDuration` is Go's.

**Design: timers.**
- **`time.After` and `time.Tick`** hand a `Time` over a channel of one, which the runtime's timer fills, `Tick` dropping a tick its receiver has not taken.
- **`Timer` and `Ticker` are values over the runtime's timing wheels** with Go 1.23's `Stop` and `Reset`: no stale time is ever received after a `Stop` or a `Reset`, a `Ticker`'s tick sent before them and not received taken back too, after a loaded test machine found one still in the channel: a `Ticker` stays in its wheel after it ticks, and the stop of a timer still in its wheel took nothing back.

**Design: zones.** A `Time`'s calendar is UTC's; zones complete it.

```go
paris := time.LoadLocation("Europe/Paris")?
meeting := time.Now().In(ref paris)
fmt.Println(meeting.Hour(), meeting.Format(time.RFC9557))   // 11 2026-12-02T11:30:00+01:00[Europe/Paris]

start := time.PlainDateTime.Of(2026, time.March, 29, 2, 30, 0, 0)?.In(ref paris)   // a time Paris skips: 03:30 CEST
```

- **An instant and a time in a zone are two types.** `Time` stays what it is, an instant, `Copy`, its accessors and `Format` in UTC, and `==` the same instant. A time in a zone is a `Zoned`, made by `t.In(loc)`: the instant and its `Location`, its accessors, `Format` and calendar arithmetic read in that zone. Go keeps one `Time` that carries a `*Location`, which here would end `Time`'s `Copy`, a zone shared by many values being a counted one, and which gives Go's `==` a second meaning, the location too, that its `Equal` exists to undo. java.time (`Instant` and `ZonedDateTime`), JavaScript's Temporal (`Instant` and `ZonedDateTime`) and Rust's jiff (`Timestamp` and `Zoned`) split the two the same way; a Go developer still writes `t.In(loc).Hour()`.
- **API.**
  - `Location`, `UTC()`, `Local()`, `LoadLocation(name ref string) Result<Location, ZoneError>`, `FixedZone(name ref string, offset int) Location`, the offset in seconds east of UTC; `Location.Name()` and `String()`.
  - `Time.In(loc ref Location) Zoned` and `Time.Local() Zoned`.
  - `Zoned`: `Time()`, `Location()`, `Zone() (string, int)`, the abbreviation and the offset; `Year` to `YearDay`, `ISOWeek()`; `Date()`, `Clock()` and `DateTime()`, the zone's date and time of day as the plain values below; `StartOfDay()`; `Add`, `Sub`, `AddDate`, `In`; `Format`, `String`; `==` the same instant in a zone of the same name. It is `Clone` and `Send`, not `Copy`.
  - `PlainDateTime.In(loc ref Location) Zoned`, a date and time read in a zone; and `Location.Resolve(dt PlainDateTime) Civil`: `Unique(Zoned)`, `Skipped(before Zoned, after Zoned)` or `Repeated(earlier Zoned, later Zoned)`, for a program that chooses for itself.
  - `ParseInLocation(layout, value ref string, loc ref Location) Result<Zoned, ParseError>`: the value read in `loc`, unless it says its own offset, `%z`, or its own zone, `%Q`. RFC 9557's suffix is read as the RFC has it: a zone, `[Europe/Paris]`, or an offset, `[+01:00]`; an offset and a zone that disagree are an error whether or not the zone is marked critical, `[!Europe/Paris]`, since `Parse` is strict and the RFC lets a reader act on either. They are compared to the minute, the precision RFC 3339's offset has, and the zone's exact offset is then taken, so a time of Paris's local mean time, `+00:09:21`, written as `+00:09`, reads back as the instant it was; a suffix tag, `[key=value]`, is passed over unless it is marked critical, which is an error, as is a critical `u-ca` naming a calendar other than the Gregorian, and so is a tag with no key or no value, `[=]`. Tags are read only after a layout that ends in its zone's brackets, `[%Q]` or `[%:Q]`, so a layout's own brackets elsewhere, `[%H=%M]`, are its text.
  - Layouts gain `%Q`, the zone's IANA name, or its offset where it has none, `+0100`: a `FixedZone`, a zone of `LoadLocationFromTZData`, of a file outside the database or of a POSIX rule, whose names are no names of the database that a reader could load, and `%:Q`, the name or `+01:00`, as jiff writes them; and `RFC9557`, `%Y-%m-%dT%H:%M:%S%:z[%:Q]`, the form RFC 9557 standardised from java.time's, which Temporal and jiff exchange, an offset in its brackets written with its colon as the RFC's grammar asks. `%Z` writes the zone's abbreviation, `CET`, and a `Time` writes `UTC` for both. The compiler checks `%Q` and `%:Q` as it checks every directive.
  - `ZoneError`, the `Name` and `Kind()`, a `ZoneErrorKind`: `NotFound`, a name the database does not hold, or `Invalid`, a name that is no zone's, absolute, empty or with `..`, or a file that is no TZif.
  - `LoadLocationFromTZData(name, data)`, the zone a TZif file a program carries describes, as Go's and jiff's take one. A file whose offsets lie outside RFC 9636's range, −89999 to 93599 seconds, is `Invalid`; `FixedZone` takes such an offset as the nearest end of the range, so that every offset a `Zoned` holds is one `%z` writes.
  - A zone's name is matched without regard to case and the `Location` is named as the database spells it, `europe/paris` loading `Europe/Paris`, as jiff and Temporal match it, so that a program finds the same zones on Linux, whose file names are case-sensitive, as on macOS and Windows, whose are not. On Linux and macOS the spelling is read from the directories' own entries, the name as given where a directory has it so, and the file is opened by that spelling alone: a file system that ignores case opens a name as given and says nothing of the database's, and a directory shared from such a system into a Linux container answers a name in a spelling it does not hold with a failure it then gives the true spelling too.
- **A local time a zone skips or repeats: the compatible rule.** `In` and `AddDate` take, for a time in a gap, the time after it, shifted forward by the gap's length, and for a time in a fold, the earlier of the two: the rule of RFC 5545, java.time's `ZonedDateTime.of`, and the default of Temporal and jiff. Go documents its choice as not guaranteed. `Resolve` is exact: it walks the periods the zone's offsets could reach the time from, so a zone that changes twice in one day, or by more than an hour, gives the right answer, and a time a day or more from any change is found in its period at once. It hands both candidates to a program that must choose otherwise, as Temporal's `earlier`, `later` and `reject` do, through an enum the compiler holds a `match` to cover.
- **The database: the system's, and on Windows a copy in the library.**
  - On Linux and macOS, the TZif files of RFC 9636 under `TZDIR`, as glibc and jiff read it, else `/usr/share/zoneinfo`, `/usr/share/lib/zoneinfo` and `/usr/lib/locale/TZ`. A system's copy is updated by the system, several times a year, and every program on it agrees.
  - Windows has no such files, and its ICU, which knows the IANA zones, came in Windows 10 1903, after Snello's floor. The library holds a copy of the IANA database for Windows alone, in a file whose name chooses it, `tzdata_windows.snello`, so that no Linux or macOS program carries it, and the linker keeps it only in a program that loads a zone. `runtime/mktzdata.go` writes it from the release `resources/tzdata/` holds, which `resources/update.sh` compiles with that release's own `zic` from the version it pins, as Go's `lib/time/update.bash` does: each zone's 64-bit body and footer, the part a reader of version 2 or later reads, once however many names link to it, in base64, 597 names over 344 zones of tzdata 2026f in 296 KB of source. jiff bundles the database on Windows the same way; Go's `LoadLocation` fails there unless the program imports `time/tzdata`, about 450 KB, or finds Go's own `zoneinfo.zip`. `TestTzdataTables` fails when the library's copy is not what `resources/` gives, so a release brought in is never left out of it (`resources/README.md`).
  - A Linux image without the files, a minimal container, gets a `NotFound` that names the directories read and the package that provides them.
- **The local zone.** `TZ` empty or `UTC` is UTC; a name or `:path` is that file; a POSIX rule, `EST5EDT,M3.2.0,M11.1.0`, is a zone of that rule; else `/etc/localtime`, named by the zone its link points into, `Europe/Paris`, or `Local` when it is a file. On Windows, the registry's `TimeZoneKeyName` from `GetDynamicTimeZoneInformation`, the one native this adds, mapped to its IANA name by CLDR's `windowsZones.xml` for the territory `001`, a table the generator writes beside the database, as Go and ICU map it. A zone that cannot be found is UTC, Go's rule. `Local()` reads it once.
- **Reading a zone.** TZif as RFC 9636 specifies it, which obsoletes RFC 8536: the 64-bit body of versions 2 to 4, or the 32-bit body of version 1; its transitions, its local time types, each an offset, a daylight flag and an abbreviation, and the footer's POSIX rule for every instant after the last transition, so that a date years ahead is read as the rule says, as Go and jiff read it, with version 3's extensions, a transition's hour from −167 to 167 and daylight time all year. The rule, in a footer and in `TZ`, is POSIX's (XBD 8.3) whole: a quoted name, `<+03>-3`, which tzdata writes for a zone with no abbreviation, and a day as `Jn`, `n` or `Mm.w.d`. The leap-second records, which version 4 may truncate and give an expiry, are skipped, since a `Time` counts POSIX seconds. A lookup is a binary search over the transitions, and each `Location` keeps the period in effect when it was loaded, so `Now().In(loc)` searches nothing, as Go's does.
- **Memory safe, no collector.** A `Location` is immutable and shared through `sync.Arc`; a `Zoned` holds one, so it is `Clone` and not `Copy`, and dropping the last frees the zone. `LoadLocation` keeps the zones it loaded in a package variable under `Lazy` and a `Mutex`, one per name for the program's life, kept under the database's spelling alone, so `europe/paris` and `Europe/Paris` share one zone, a name spelled as the database spells it is read from disk once, and a name in another case is matched against the database again on each load: keeping every spelling asked for would let a program grow the cache without bound. The cache's lock is `LoadLocation`'s alone and is not held while a file is read; a `Location`, once loaded, is read with no lock, so `In`, `Format` and `Resolve` take none.
- **Also** `UnixMilli`, `UnixMicro` and their constructors, `Time`'s `Date()` and `Clock()`, its date and time of day in UTC as the plain values below, `ISOWeek`, and `AfterFunc(d, state, f)`, a `Timer` that calls `f` on a task of its own, which owns `state` and lends it `f` mut at each firing, and which `Stop` keeps from running. A closure keeps what it captures in the weakest mode its body needs, so a `func()` that sends on a channel would hold it by borrow and could not go to a task; the task owns its state as `spawn` owns its arguments. The monotonic reading stays as it is.
- **The files the zones are read through.** `time` cannot import `os`, which imports it, so it declares its own natives to open, read and close a file, read a link, a directory and the environment, each the runtime's `os` call it forwards to, and on Windows `GetDynamicTimeZoneInformation`, the one system call the registry's zone takes.
- **Measured** against Go's `time` on an Apple M1, macOS 27.2.1, Go 1.27.4, nanoseconds a call, the median of five runs, for a July time in `Europe/Paris`, out of the period each zone keeps. On tzdata 2026f as `resources/` holds it, compiled slim, so that the footer's rule gives every time after 2007, both reading the same files: `LoadLocation` of a zone already loaded 84 against 25,200, Go reading its file again on every call; `t.In(loc).Hour()` 18.5 against 64, Go parsing the rule again on every call; `Format` of a time in a zone with its offset and abbreviation 55 against 191; `PlainDateTime.In`, against Go's `Date` in a zone, 101 against 159, a time a day or more from a change of offset found in its period with no candidates weighed. On macOS's own files, compiled fat, with transitions written out to 2037, both binary-search them: `Format` 54 against 125, `PlainDateTime.In` 100 against 147, and `t.In(loc).Hour()` 18 against Go's 14, the one row behind. Of its 18, about 7 are the search, as Go's, and about 3 the guard a `Zoned` is registered under for unwinding, since it holds an `Arc` with a `Drop`, which asks the thread for its task once a call; making the counts of the `Arc` relaxed and release, as reference counters keep them, gained 0.4 and was not kept. `Format` of a `Time` went from 32 to 29 and `Parse` from 14.8 to 13.2, the weekday computed only for a layout that reads one.

**Design: dates and times without a zone.** A birthday, a due date, a shop's opening hour and a spreadsheet's timestamp name no zone, and none is a `Time`, whose day changes with the zone it is read in: midnight UTC on 1 March is still 28 February in New York, the bug a date kept as an instant makes. Three types say them, with Temporal's names, whose `Plain` says what they are, a date or a time with no zone, where java.time's `Local` reads as the machine's zone; Go's standard library has none of them, and Go programs import `cloud.google.com/go/civil` or write their own.

```go
due := time.PlainDate.Of(2026, time.January, 31)?
fmt.Println(due.AddDate(0, 1, 0))                    // 2026-02-28, the day clamped to the month's last
fmt.Println(birthday.Until(today))                   // P41Y2M3D
opens := time.PlainTime.Of(9, 0, 0, 0)?
first := due.At(opens).In(ref paris)                 // a Zoned
today := time.Now().In(ref paris).StartOfDay()       // the day's first instant in Paris
```

- **`PlainDate`**, a day of the calendar: `PlainDate.Of(year, month, day) PlainDate?`, `None` for a day the month lacks, as `Date` gives; `Year`, `Month`, `Day`, `Weekday`, `YearDay`, `ISOWeek`, `DaysInMonth`, `InLeapYear`; `AddDays`, `AddDate`, `Add(Period)`, `Until(end) Period`, `DaysUntil(end) int`; `At(PlainTime) PlainDateTime` and `StartOfDay(loc ref Location) Zoned?`; `Format`, `PlainDate.Parse(layout, value)`, and `String` in ISO 8601, `2026-01-31`, a year outside 0000 to 9999 in ISO's expanded form with its sign and six digits, `+012345-01-31`, as Temporal writes it.
- **`PlainTime`**, a time of day to the nanosecond: `PlainTime.Of(hour, min, sec, nsec) PlainTime?`; `Hour`, `Minute`, `Second`, `Nanosecond`; `Add(Duration)`, around the clock, as java.time's `LocalTime.plus` and Temporal's `PlainTime.add` go; `Format`, `Parse`, `String`, `09:00:00`.
- **`PlainDateTime`**, both: `PlainDateTime.Of(...)`, `Date()`, `Clock()`; `Add(Duration)` in days of 24 hours, since no zone moves its clock; `AddDate`, `Until`; `In(loc)`, the `Zoned` above; `Format`, `Parse`, `String`, `2026-01-31T09:00:00`.
- **Values, and a zero that is one.** Each is `Copy`, `Eq`, `Ord` and `Hash`, so it sorts and keys a map, and allocates nothing. A `PlainDate` holds its days since 1 January 1970, so its zero value is that day, as `Time`'s zero is that instant, and a zero never holds a day 0 the calendar lacks (`00-syntax-conventions.md`, Zero values); a `PlainTime` holds its nanoseconds since midnight, zero at midnight. The parts are read by the Neri–Schneider algorithm the calendar already uses.
- **`Period`**, years, months and days, a struct with those fields, `Period{Months: 1}`, written in ISO 8601 by `String`, `P1Y2M3D`, `P0D` when it is zero, and a negative one with its sign before it, `-P1Y2M`, as ISO 8601-2 writes it, where java.time writes a sign on each part, `P-1Y-2M`, which ISO has no form for. `Until` is java.time's `Period.between`: the start included and the end excluded, whole months first, then days, the parts of one sign, so that for a start before its end `start.Add(start.Until(end))` is `end`, a month added first and its day clamped; days alone are `DaysUntil`. An exact span stays a `Duration`, which `Time`'s `Sub` gives; a span in calendar units of two `Zoned` is their dates' `Until`.
- **The zone's day.** `Zoned.StartOfDay()` and `PlainDate.StartOfDay(loc)` give the first instant of the day in the zone: midnight, or the first time after a gap that swallows it, 01:00 in São Paulo on 18 October 2015, as Temporal's `startOfDay` and java.time's `atStartOfDay(zone)` give. A day's end is the next day's start, exclusive. `PlainDate.StartOfDay` is `None` for a day the zone skips whole, as Samoa skipped 30 December 2011.
- **Layouts by what a value holds.** A `PlainDate`'s `Format` and `Parse` take the date's directives and a `PlainTime`'s the clock's; the compiler refuses the others where it checks every layout, `a PlainDate has no hour: %H`.
- **Not here:** other calendars, month and day names in other languages, and leap seconds, which are the subject of locale data and its library, outside the standard library.

**References.** Go's `time`; the Neri–Schneider algorithm; RFC 9636 (TZif, obsoleting RFC 8536), RFC 9557 (zone names in timestamps), RFC 5545 (the compatible rule), POSIX's `TZ` (XBD 8.3), ISO 8601 and ISO 8601-2 (dates, periods and their signs); the IANA time zone database; CLDR's `windowsZones.xml`; java.time, Temporal and jiff for the types, the disambiguation, `Period` and the start of a day.

**Measured.** Against the C they replaced and against Go, nanoseconds a call: `Format` with `DateTime` 56 against the C's 30 and Go's 87, with `RFC3339Nano` 12 against 42 and 44, with a layout of names, `%A, %-d %B %Y %H:%M:%S %p`, 81 against 64 and 123; `Parse` of `DateTime` 41 against 24 and 93, of `RFC3339Nano` 30 against 36 and 55. A layout read directive by directive stays behind the C by the cost of adding a byte at a time to a `[]byte`, which the backend writes as a load and a store of the slice's length in memory for each byte, where the C wrote into a local array.

### Numbers

#### `math`

**API.** `Pi`, `E`, `Ln2`; over `f64`, `Sqrt`, `Cbrt`, `Floor`, `Ceil`, `Trunc`, `Round`, `Mod`, `Pow`, `Exp`, `Log`, `Log2`, `Log10`, `Sin`, `Cos`, `Tan`, `Asin`, `Acos`, `Atan`, `Atan2`, `Sinh`, `Cosh`, `Tanh`, `Hypot`, `Abs`, `Min`, `Max`, `Inf`, `NaN`, `IsNaN`, `IsInf`, `Signbit`, `Copysign`, `Dim`, `Frexp`, `Ldexp`, `Modf`, `Remainder`, `FMA`, `Expm1`, `Log1p`, `Exp2`, `Asinh`, `Acosh`, `Atanh`, `Gamma`, `Lgamma`, `Erf`, `Erfc`, `Nextafter`, `Pow10`, `Float64bits`, `Float64frombits`, `Float32bits`, `Float32frombits`; the limits `MaxInt`, `MinInt`, `MaxInt8` to `MinInt64`, `MaxUint`, `MaxUint8` to `MaxUint64`, `MaxFloat64`, `SmallestNonzeroFloat64`, `MaxFloat32`, `SmallestNonzeroFloat32`.

**Design.**
- **Written in Snello, on the task's stack.** No function calls the system's math library. Code of the C library does not run on a task's small stack, and a move to the scheduler's stack costs more than a sine does (25-c-library-off-task-stacks.md), so each function is written in the package from its published algorithm. None uses a fused multiply-add, which the language does not write for a program and x86-64-v2 has no instruction for, so a function gives the same bits on every system.
- **The sources.** `Exp`, `Exp2`, `Log`, `Log2` and `Pow` are Arm's optimized routines, a table and a short polynomial each, in the form that needs no fused multiply-add. The circular functions and their inverses, the hyperbolic functions and their inverses, `Expm1`, `Log1p`, `Log10`, `Cbrt`, `Hypot`, `Remainder`, `Erf`, `Erfc` and `Lgamma` are FreeBSD's msun; `Gamma` is Cephes'; `Mod` and the scaling under `Ldexp` are musl's; `FMA` is FreeBSD's, David Schultz's, the product formed exactly in two parts. Each file keeps its source's notice, and `THIRD_PARTY_NOTICES.md` gathers them.
- **Four are one instruction.** `Sqrt`, `Floor`, `Ceil` and `Trunc` are written in place by the backend, the processor's instruction for each, and `runtime/c/math.c` holds the same four for a value of the function.
- **The reduction of an angle is exact for any `f64`.** Below about 2^20 pi/2 it is Cody and Waite's, pi/2 taken off in parts; to 2^29 pi/2 the same with pi/2 in four parts and every rounding kept; past it Payne and Hanek's, in whole numbers, K. C. Ng's form, over 192 bits of 2/pi. The reduced angle is kept in two parts, which holds the circular functions within one unit in the last place at every size, and is what they cost against Go's, which keeps one.
- **How exact.** `Sqrt`, `Floor`, `Ceil`, `Trunc`, `Round`, `Mod`, `Remainder`, `Abs`, `Copysign`, `Nextafter`, `Frexp`, `Ldexp`, `Modf` and `FMA` are exact. `Exp`, `Exp2`, `Expm1`, `Log`, `Log2`, `Log10`, `Log1p`, `Pow`, `Cbrt`, `Hypot`, the circular functions and their inverses, `Sinh`, `Cosh`, `Tanh` and `Acosh` are within one unit in the last place. `Asinh`, `Atanh`, `Erf`, `Erfc`, `Gamma` and `Lgamma` are within a few. The special cases are IEEE 754's as the C standard lists them, which are Go's.
- **A limit is a typed literal**, `MaxInt8` an `i8`, since a constant is a literal and one with no type would be an `int`.
- **Pairs.** `Frexp`, `Modf` and `Lgamma` return a pair, the exponent, the fraction and the sign beside the value, where C stores the second through a pointer; `Lgamma`'s special cases are the C standard's, +Inf at either infinity, where Go's gives -Inf at -Inf.
- **`Pow10`** is within one unit in the last place over the whole range of a double and exact for n from 0 to 22, the product or quotient of two powers from two small tables, Go's answers bit for bit.
- **The four `Float...bits` functions are a copy of the bits**, which the backend writes in place as a move or as nothing, a `bitcast`; a value of one is the runtime's.
- **`Erf` and `Erfc` take their commonest range first.** They take their range below 0.84375 first, with no call, so that the function keeps no saved registers there.
- **`Pow10`, `Modf`, `Frexp` and `Ldexp`** are Snello too, on the bits of the float.

**References.** Arm's optimized routines; FreeBSD's msun; Cephes; musl; K. C. Ng, "Argument Reduction for Huge Arguments: Good to the Last Bit" (1992); Cody and Waite, "Software Manual for the Elementary Functions" (1980); Go's `math` and Rust's `f64` methods, for the API; IEEE 754 and the C standard's special cases.

**Measured.** On an Apple M1, 8 cores, 16 GB, macOS 27.2.1, Apple clang 21.0.0 and Go 1.27.5, nanoseconds a call over arguments spread across a range, and the largest error found against quad-precision reference values, in units in the last place.

| Function | Snello | Go | Largest error |
|---|---|---|---|
| `Exp`, `Exp2` | 3.3, 3.1 | 7.7, 7.5 | 0.51 |
| `Expm1` | 4.4 | 6.8 | 0.74 |
| `Log`, `Log2`, `Log10` | 4.0, 4.6, 5.5 | 5.7, 7.7, 6.1 | 0.54 |
| `Log1p` | 5.1 | 4.9 | 0.51 |
| `Pow` | 12.0 | 28.0 | 0.51 |
| `Cbrt`, `Hypot` | 4.1, 3.2 | 5.8, 3.5 | 0.84 |
| `Sqrt`, `Floor`, `Ceil`, `Trunc`, `Round` | 0.9 | 3.5 | exact |
| `Mod`, `Remainder` | 4.6, 6.2 | 6.9, 7.4 | exact |
| `Nextafter`, `Frexp`, `Ldexp` | 0.9 | 3.4 | exact |
| `Modf`, `Pow10` | 0.9 | 0.9, 1.0 | exact, 1 |
| `Sin`, `Cos` | 5.1, 5.2 | 4.7, 4.7 | 0.74 |
| `Sin`, `Cos` past 2^20 pi/2 | 8.3, 8.4 | 6.3, 5.0 | 0.74 |
| `Sin` past 2^29 pi/2 | 10.7 | 8.9 | 0.75 |
| `Tan` | 8.9 | 5.3 | 0.78 |
| `Tan` past 2^20 pi/2 | 13.7 | 6.4 | 0.74 |
| `Asin`, `Acos` | 3.9, 3.7 | 5.6, 5.9 | 0.83 |
| `Atan`, `Atan2` | 5.8, 8.4 | 4.7, 6.8 | 0.83 |
| `Sinh`, `Cosh`, `Tanh` | 4.2, 4.5, 5.9 | 8.8, 9.1, 8.8 | 0.82 |
| `Asinh`, `Atanh` | 6.0, 6.5 | 8.7, 8.0 | about 1.3 |
| `Acosh` | 6.5 | 8.3 | 1.00 |
| `Erf` below 0.5 | 3.7 | 4.0 | a few |
| `Erf`, `Erfc` on [1, 2) | 21.4, 21.4 | 17.7, 17.7 | a few |
| `Gamma`, `Lgamma` on [1, 11) | 16.0, 17.5 | 6.2, 9.8 | a few |

- **Behind Go:** `Sin`, `Cos`, `Tan`, `Atan`, `Atan2` and `Log1p`, and `Erf` and `Erfc` on [1, 2), `Gamma` and `Lgamma`. The circular functions pay for the reduced angle's second part, which Go's do not keep.
- **What a call takes besides time:** no allocation, and a frame of 32 bytes at most, so a task that calls any of them keeps the smallest stack, 2 KB. The tables are 11.7 KB of read-only data.

#### `math/bits`

**API.** `LeadingZeros`, `TrailingZeros`, `OnesCount`, `Len`, `RotateLeft`, `Reverse`, each for `uint` and with the width in its name for `u8`, `u16`, `u32` and `u64`; `ReverseBytes` for `uint`, `u16`, `u32` and `u64`; `Add64`, `Sub64`, `Mul64`, `Div64`.

**Design.**
- **Go's names and Go's answers**: zero has the width in zeros, and a rotation turns by the count modulo the width, a negative count to the right.
- **Instructions in place.** The backend writes a call in place as the processor's instruction, through `ctlz`, `cttz`, `ctpop`, `fshl` and `bitreverse`, in a debug build too; each function is the runtime's as well, for a program that keeps one as a value.
- **The two-word arithmetic every hash and big number needs.** `Add64(x, y, carry)` and `Sub64(x, y, borrow)` give the sum or difference and the carry or borrow out, `Mul64` the two halves of the 128-bit product, each written in place by the backend as the processor's instructions, through the `uadd.with.overflow` and `usub.with.overflow` intrinsics and a multiply widened to 128 bits, and each a function the library writes too, for a value of one.
- **`Div64(hi, lo, y)`** divides the 128-bit number and gives the quotient and remainder as an option, `None` for a zero divisor or a quotient that does not fit, where Go's panics, by one instruction on x86-64 and Knuth's algorithm D at base 2^32 elsewhere, as Go's does.
- **Thirty-eight plain signatures**, so the checker knows nothing of the package.

**References.** Go's `math/bits`; Rust's `carrying_add` and `widening_mul`.

**Measured.** Against Go, nanoseconds a call: `Add64` 0.6 against 0.9, `Mul64` 0.2 against 0.8, `Div64` 1.9 against 3.9, `ReverseBytes64` 0.15 against 0.46, a float's bits and back nothing against 3.2, since the copy is nothing.

#### `math/rand`

**API.** `Rand` from `New(seed1, seed2)` with `Int`, `Int64`, `IntN`, `Uint64`, `Uint32`, `Float64`, `Float32`, `NormFloat64`, `ExpFloat64`, `Shuffle`, `Perm`, and the same eleven as package functions.

**Design.**
- **A `Rand` is Go's PCG**, PCG-DXSM over 128 bits of state, and gives the numbers Go's `rand.New(rand.NewPCG(seed1, seed2))` gives, which the tests hold it to; a number below a bound is Lemire's multiply with its rare redraw, as Go's `uint64n`, a float is 53 bits over 2^53, and a shuffle is Fisher and Yates's from the last element down, so every draw is Go's draw.
- **The package functions draw from the runtime's source**, Go's ChaCha8, one generator a thread, so tasks draw with no lock and what they draw cannot be told from what came before; the keys are Go's runtime's, one generator for the program keyed from the system, which hands each thread its key under a lock and keys itself again, with Go's key of the clock for a system that gives no random bytes.
- **No panics.** `IntN` returns `int?`, `None` for a bound of zero or less, and `Perm` of a negative count is empty: nothing panics on a caller's mistake, and `Perm` of a count more than memory holds fails as any allocation does.
- **`Shuffle`** takes the slice by `mut` and exchanges its elements with `Swap`, so it moves elements of any type and copies none.
- **The wider draws are Go's.** `Uint64` is the generator's 64 bits, `Uint32` their high 32, `Float32` 24 bits over 2^24. `NormFloat64` and `ExpFloat64` are Marsaglia and Tsang's ziggurat ("The Ziggurat Method for Generating Random Variables", 2000), Go's draw for draw: 128 layers for the normal and 256 for the exponential, picked by bits of one draw and taken at once below the layer's bound more than 99 times in 100. Their tables, each layer's bound, width and edge density, are `std/math/rand/ziggurat.snello`, which `runtime/mkziggurat.go` computes by the paper's setup, every entry equal to Go's. A number in a distribution's tail, past the base layer's edge, about one draw in two thousand, is computed with `math.Log`, whose last bit may round otherwise than Go's: the tests hold every other number to Go's bits and the count of tail draws to Go's, so the two draw the same bits throughout. Go's own tail differs the same way between its processors, its `Log` assembly on amd64 and Go on arm64, and Rust's `rand_distr` takes the system's `ln` with no promise across platforms.

**Measured.** Over 200 million draws (best of three, an M-series laptop): a seeded `Int` 0.63 s against Go's 0.90 s, a seeded `IntN` 0.70 s against 0.92 s, a package `Int` 1.06 s against 0.97 s, the thread's generator reached through a call since a task may change threads, and a package `IntN` 1.07 s against 1.11 s. A seeded `NormFloat64` 5.63 ns against Go's 6.2, `ExpFloat64` 5.14 ns against 5.68, on an Apple M1, macOS 27.2.1, Go 1.27.4.

#### `simd`

Vectors of numbers a processor works on at once: `Vector<T, N>` and `Mask<T, N>`, of 128 bits or 64, with the arithmetic, comparisons, shuffles and reductions both processors have. Its design, the processor each target is built for, what it moved out of the runtime's C and its measurements are in `21-simd.md`.

### Encoding, hashing and command lines

#### `encoding/json`

**API.** `Marshal`, `Unmarshal`, `Error` with `Offset`; `Elements` and `Members`, iterators over a document's nodes.

**Design.**
- **Written over reflection at compile time** (`11-reflection-at-compile-time.md`) with no code per type: the struct's fields as an object under their declared names, or the names `@json.Name` gives them, with `@json.OmitEmpty` and `@json.Skip` leaving fields out (`11-reflection-at-compile-time.md`, section 8).
- **The shapes.** An option is `null` or its value, a slice an array, a map with string or integer keys an object with its keys sorted, an integer key its decimal in quotes, an enum's variants in `serde`'s default shapes, or with `@json.Tag`, `@json.Content` or `@json.Untagged` in its other three.
- **A moment and a date** of package `time` are strings. A `time.Time` is RFC 3339's date-time, as RFC 7493 section 4.3 asks of JSON, in UTC, `"2026-11-11T21:04:05Z"`, with the fraction of its second when it has one; it is read with any offset, its letters in either case and a fraction of any length, cut to the nanosecond, as the RFC lets a text be written, and a leap second is refused, since a `Time` holds none. `PlainDate` is its full-date and `PlainTime` its partial-time; `PlainDateTime` is the two joined by the `T` with no offset, which is ISO 8601's and not the RFC's. `encoding/json` knows the types, where a type of the program's own lists `Marshaler`, so that `time` does not stand on JSON. A year past 9999, which RFC 3339 has no text for, is refused. A `Duration`, a `Period` and a `Zoned` have no form in RFC 3339, and are refused where the program is compiled: a program writes the number of seconds, or the moment, it means.
- **Reading** finds a field by its key wherever it is, passes over keys the type lacks, takes a missing field's default or `None` and refuses any other, and refuses a number its field cannot hold and a key given twice, as Go's `encoding/json/v2` does.
- **Another package's type** is read through the fields it exports, or every field when it lists `Reflect`.

#### `encoding/hex`

Bytes as hexadecimal digits, two a byte: hashes, keys and identifiers written as text.

**API.**
- `EncodedLen(n int) int`, `2*n`; `DecodedLen(n int) int`, `n/2`.
- `Encode(dst mut []byte, src ref []byte) int?` writes the digits of `src` at the start of `dst` and returns how many: `None`, writing nothing, when `dst` is shorter than `EncodedLen(len(src))`. `AppendEncode(dst mut []byte, src ref []byte)` appends them; `EncodeToString(src ref []byte) string` makes a string of them.
- `Decode(dst mut []byte, src ref []byte) Result<int, Error>`, `AppendDecode(dst mut []byte, src ref []byte) Result<(), Error>` and `DecodeString(s ref string) Result<[]byte, Error>`, the inverses.
- `Dump(data ref []byte) string`, the view `hexdump -C` prints: an offset, sixteen bytes in hex, the same bytes as text. `NewDumper(w mut W) Dumper<W>`, an `io.Writer` that writes that view as bytes come, with `Close() Result<(), io.Error>` for the last line.
- `NewEncoder(w mut W) Encoder<W>`, an `io.Writer` writing the digits of what it is given; `NewDecoder(r mut R) Decoder<R>`, an `io.Reader` giving the bytes of the digits it reads.
- `Error`: `Offset`, the index in the input, `Byte`, the byte that is no digit, and `Kind()`: `InvalidByte`; `OddLength`; `ShortBuffer`, a `dst` without room for what `src` decodes to. A stream `Decoder` gives the bytes before a fault first, then the fault on that Read and every one after it.

**Design.**
- **Lowercase out, either case in**, as RFC 4648 section 8 has it and Go, Python, Java's `HexFormat` and Rust's `hex` do. Any other byte, whitespace included, is an `InvalidByte` at its offset, which Go's `InvalidByteError` does not say.
- **No crash on a short buffer.** Go's `Encode` stops the program through its bounds check when `dst` is short; here it is `None` or `ShortBuffer`, and the append forms cannot fail.
- **Tables.** Encoding reads a byte's two digits at once from a table of the 256 pairs; decoding maps each digit through a 256-byte table with an invalid mark above every digit, so that one test of a pair's `or` finds a bad one. Both go through views cut to their lengths first, so that the loop keeps no bounds test. They take what sixteen bytes a step leave.
- **Vectors, sixteen bytes a step** (`21-simd.md`). Encoding looks each half of a byte up in a table of the sixteen digits and puts the two digits in order; decoding splits the digits into the high ones and the low ones and turns each into its value lane by lane, and stops before a step with a byte that is no digit, which the table's loop finds the offset of. A step begins at 16 bytes to encode and 32 digits to decode, where the measured gain begins (Lemire, "Decoding base16 sequences quickly", 2023); a shorter text is the tables' alone.
- **Not here:** separators and prefixes, `0x` and `:`, which `strings` joins; constant-time decoding for keys, a cryptography library's (`x/crypto`).

**Measured** against Go's `encoding/hex`: encoding 16 KB 1.14 µs against 12.5, decoding 32 KB of digits 1.99 µs against 13.6; `21-simd.md` has the machine and what the tables alone took.

#### `encoding/base64`

Bytes as text in 64 characters, RFC 4648's base64 and its URL-safe form: tokens, data URLs, keys in configuration, attachments.

**API.**
- `struct Encoding impl Copy`: an alphabet, its padding or none, and the characters a decoder passes over. `Std` and `URL`, padded with `=`, and `RawStd` and `RawURL`, unpadded, are package values.
- `NewEncoding(alphabet ref string) Encoding?`, `None` unless it is 64 distinct bytes below 128 without `=`, `\r` or `\n`. `e.WithPadding(pad byte) Encoding?`, `None` when `pad` is in the alphabet; `e.WithoutPadding() Encoding`; `e.Ignoring(chars ref string) Encoding?`, a decoder that passes over the bytes of `chars`, `"\r\n"` for MIME's and PEM's lines, `None` when one is in the alphabet or the padding.
- The forms of `encoding/hex`, as methods: `EncodedLen`, `DecodedLen`, at most the bytes the input decodes to; `Encode(dst mut []byte, src ref []byte) int?`, `AppendEncode`, `EncodeToString`; `Decode(dst mut []byte, src ref []byte) Result<int, Error>`, `AppendDecode`, `DecodeString(s ref string) Result<[]byte, Error>`.
- `NewEncoder(e Encoding, w mut W) Encoder<W>`, an `io.Writer` with `Close() Result<(), io.Error>`, which writes the last group and its padding; `NewDecoder(e Encoding, r mut R) Decoder<R>`, an `io.Reader`.
- `Error`: `Offset`, `Byte` for a byte outside the alphabet, and `Kind()`: `InvalidByte`; `Length`, input that ends inside a group; `Padding`, padding missing, misplaced, on an unpadded encoding or followed by more than ignored bytes; `NonZeroPadBits`, the last character carrying bits its group does not use; `ShortBuffer`. A stream `Decoder` reads each byte of text once and keeps no more than a group between reads, and gives the bytes before a fault first, then the fault on that Read and every one after it.

**Design.**
- **One text per value.** RFC 4648 section 3.5 asks encoders for zero pad bits and lets decoders refuse others, since without that "multiple base-encoded strings can be decoded to the same binary data". A decoder here refuses them, refuses bytes outside the alphabet, whitespace included, and refuses wrong padding, as Rust's `base64` crate (`RequireCanonicalPadding`, no trailing bits), Zig's `std.base64` and `data-encoding` do by default. Go's accepts non-zero pad bits unless asked for `Strict()`, and passes over `\r\n` even then; Chatzigiannis and Chalkias, "Base64 Malleability in Practice" (AsiaCCS 2022), show decoders disagreeing on exactly this. Text that carries line breaks is read with `Ignoring("\r\n")`, said where it is read.
- **Every error says where.** `Offset` is the index of the byte that failed, or of the group that ended early.
- **No crash on a short buffer**, as in `encoding/hex`; `Close` is not left to `Drop`, which cannot report a failed write, so an encoder not closed has not written its last group, as Go's.
- **Tables, as Go's,** for what the vector steps leave. Encoding takes three bytes to four characters through a 64-entry table, a group a step; decoding maps eight characters to six bytes through a 256-byte table with an invalid mark, one test over the eight, then a group at a time for the end and to find an error's offset. Chromium's four tables of 32-bit words save the shifts but belong to an alphabet, 4 KB that every `Encoding` would carry and copy, against the 256 bytes of one table; Go's single table is kept.
- **Vectors, twelve bytes to sixteen characters a step** (`21-simd.md`), for any alphabet, written over `simd` in Snello: the encoder takes the four indices of each group apart as Muła and Lemire's does ("Faster Base64 Encoding and Decoding Using AVX2 Instructions", 2018) and looks them up in the alphabet's four quarters; the decoder looks each character up in the alphabet's values as eight tables of sixteen and packs the sextets in pairs, from two steps on, a character not of the alphabet ending the steps for the tables' loop, which names its offset. The wider kernels, AVX2's and AVX-512's, are past the 128 bits a vector has.
- **Not here:** line wrapping on encoding, the web's forgiving decoding (WHATWG Infra, TC39's `Uint8Array.fromBase64`), and constant-time decoding, which belong to the libraries for MIME and PEM, for the web and for cryptography (`x/`).

**Measured** against Go's `encoding/base64`, 8 KB: encoding 1.23 µs against 4.1, decoding 2.13 µs against 4.2; `21-simd.md` has the machine, what the tables alone took and the short rows.

#### `encoding/binary`

Numbers, and structs and arrays of them, as the bytes a file format or a network protocol lays out, in either byte order; and the variable-length integers of protobuf and LEB128.

**API.**
- `enum Order impl Copy, Eq { LittleEndian, BigEndian }`, and `NativeEndian`, the order of the processor built for, little on every platform Snello builds for; a format names its order, so `NativeEndian` is for data that never leaves the machine.
- On an order, for 16, 32 and 64 bits: `Uint32(p ref []byte) u32?`, `None` when `p` is shorter than four bytes; `PutUint32(p mut []byte, v u32) bool`, writing nothing and returning `false` when it is; `AppendUint32(p mut []byte, v u32)`. Signed numbers and floats are read through these, `i32(...)`, `math.Float32frombits(...)`.
- For a value of fixed size, a number, a float, a `bool`, or an array or a struct of them: `Size<T>() int`; `Read<T>(r mut R, order Order, v mut T) Result<bool, io.Error>`, `false` when `r` ends before the value begins, as `io.ReadFull` gives 0, so a loop over records stops cleanly, and `Write<T>(w mut W, order Order, v ref T) Result<(), io.Error>` over a stream; `Decode<T>(p ref []byte, order Order, v mut T) Result<int, io.Error>`, `Encode<T>(p mut []byte, order Order, v ref T) int?` and `Append<T>(p mut []byte, order Order, v ref T)` over bytes.
- Varints: `AppendUvarint(p mut []byte, v u64)`, `AppendVarint(p mut []byte, v i64)`, `UvarintLen(v u64) int`; `Uvarint(p ref []byte) Result<(u64, int), io.Error>` and `Varint`, the value and the bytes it took; `ReadUvarint(r mut R) Result<u64?, io.Error>` and `ReadVarint`, `None` when the input ends before a varint begins, as `json.Decoder`'s `Decode` gives `None` at the end. `MaxVarintLen64`, ten.

**Design.**
- **The order is a value.** A format may say its order in its own header, as TIFF's `II` and `MM` do, which an order chosen by type cannot follow without the code twice; a constant order folds away where the call is inlined, as Zig's `readInt` does. binrw and Swift's binary-parsing take an order as a value too; Rust's `byteorder` and zerocopy take it as a type.
- **Reading fills a value the caller made.** `var h Header` and `binary.Read(mut r, binary.BigEndian, mut h)?`. The caller's type is concrete, so the zero-value rule decides at the call whether it can be made: a struct holding a pointer, a file or a lock has no zero value and cannot be read into, which keeps the package to plain data with no trait to list, where zerocopy asks for `FromBytes` and bytemuck for `Pod`. The function writes each field through `v.[f]` and each element through `v[i]` (`11-reflection-at-compile-time.md`, sections 1 and 2), and builds no value of its own, so a type parameter's missing zero value never stands in its way. A read that fails partway leaves the numbers read so far and the zeros after them: plain data, owning nothing.
- **The layout is the declaration.** Fields in the order declared, no padding added, so the layout in memory never matters; a blank field, `_ u16` or `_ [6]u8`, one to a struct as the language allows, is skipped on reading and written as zeros, as Go's, and reflection reaches it in another package's type, since it holds only its zero (`11-reflection-at-compile-time.md`, section 3); an array is its elements in order. `int` and `uint` are refused, `write i64 or u64`, since a format states its widths. A `bool` is one byte, `1` or `0`; any other byte is an error, so a byte has one reading. A type of another package is read through the fields it exports, or every field when it lists `Reflect`, as `encoding/json` reads one. Any other type, a string, a slice, an option, an enum, is refused where the function is used with it, naming the field and why.
- **Written per type by the compiler.** What runs for `Read<Header>` is a read of each field in turn, with the sizes constants. Go's `binary.Read` walks the type's description each call; its maintainer wrote that it "was never intended to be fast, only convenient" (golang/go#34471), and a slice of structs still costs about 0.85 µs a struct (golang/go#66253).
- **Short input is an error, never a crash.** The single-number forms return `None` or `false`; a stream that ends partway is `UnexpectedEOF`; a short buffer for `Decode` is `UnexpectedEOF` too, for `Encode` `None`. Go's `Uint32` and `PutUvarint` stop the program through a bounds check.
- **Varints are protobuf's and Go's bytes:** seven bits a byte, low first, ZigZag for signed values. Always refused: input that ends inside one, more than ten bytes, and a tenth byte above 1, as Go, prost, .NET and WebAssembly refuse them, where protobuf's C++ and Java readers drop the extra bits, so the same bytes mean different numbers to different readers. Padding within ten bytes, `0x81 0x00` for 1, is read, as every library surveyed reads it and WebAssembly's linker needs for its relocations. A reader reads at most ten bytes, the bound Go added after CVE-2020-16845; input that ends before a varint begins is `None`, and input that ends inside one is `UnexpectedEOF`. A one-byte varint returns at once, and longer ones take one loop that tests the tenth byte when it comes; the unrolled read prost and protobuf's readers use for ten bytes left measured no faster here and is not used.
- **Errors are `io.Error`s**, the error of a parser of a file format (`io.NewError`): `UnexpectedEOF` for input that ends early, `Other` for an overflowing varint or a byte that is no `bool`, with the offset in the message.
- **Not here:** SQLite's, QUIC's, CBOR's and Bitcoin's integer formats, which belong to their protocols, and bulk integer compression, Stream VByte and its kin, another subject.

**Measured** against Go's `encoding/binary` on an Apple M1, macOS 27.2.1, Go 1.27.4: a struct of 65 bytes of every field kind encoded in 52 ns against 168 and decoded in 48 against 208; a varint of one byte read in 4.1 ns against 5.6, of three in 5.4 against 6.6, of ten in 9.1 against 9.4.

#### `hash/fnv`

FNV-1a, the hash of Fowler, Noll and Vo: a quick hash of a key, a name or a block, the same on every machine, which formats and protocols name.

**API.** `New32` and `New64`, the hash of no bytes, giving a `Hash32` or a `Hash64`, each an `io.Writer` with `Write`, `Sum32` or `Sum64` and `Reset`; `Sum32(data)` and `Sum64(data)` for bytes at hand.

**Design.** FNV-1a over 32 and 64 bits: each byte exclusive-ored into the hash, which is multiplied by the prime of its width. A hash is a plain value: a copy goes on from where it was made. The `Hash` trait stays `Hash() u64` and a map keeps wyhash; no hasher trait is needed or fits, and FNV is no defence against chosen keys, which the package says.

**Measured.** A block of 64 KB in 82.5 µs, Go's in 82.5 µs, on an Apple M1, macOS 27.2.1, Go 1.27.4: each byte waits on the multiply of the one before, four cycles a byte, so neither can be faster on this processor.

#### `hash/maphash`

The hash a map files its keys under, keyed by a seed the program draws, for a table a program keeps itself: a server's keys held in one block with their values, a cache, an interner. A table indexed by an unkeyed hash, `hash/fnv`'s, can be filled by someone who chooses the keys with keys that all fall in one slot (HashDoS); the maps are keyed for that reason, and a table of the program's own needs the same key.

**API.** `Seed`, made only by `MakeSeed()`, which draws it from the runtime's random source; `Bytes(seed, b)`, `String(seed, s)`, equal to `Bytes` of the string's bytes, and `Of<T: Hash>(seed, v)`, a type's `Hash()` keyed by the seed. A hash is the same for equal input under one seed, unrelated under two, and new on every run. Nothing panics or allocates.

**Design.**

- **A `Seed`, as Go's `maphash` has it.** A program may give each table a key of its own, so that a table's hashes learned, by timing or by a bug that prints them, tell nothing of another's; Swift's `Hasher`, .NET's `HashCode` and Python's `hash()` keep one key per process, which a single `Seed` for every table gives too. The `Seed`'s two words are fields no other package can name, and a `Seed` is a `fmt.Formatter` that prints `maphash.Seed{…}` by every verb, so its value never reaches a log.
- **The maps' own hash, bound and not written again.** The runtime's wyhash takes its key as an argument; `sn_hash_bytes`, the maps', passes the program's seed, so a map hashes as it did, and the package binds the same function under the `Seed`'s first word, `sn_hash__maphash_bytesKeyed` and `sn_hash__maphash_stringKeyed`, one call each. `Of` keys a type's hash with both words through `sn_hash__maphash_mixKeyed`, the mix the maps key a type's hash with, one function the maps call with the program's seed and no second word. These three are the runtime proper, the maps' hashing, and no package logic: a second wyhash in Snello would duplicate the runtime's, untested by every map, which the rule against logic in C exists to prevent from the other side.
- **`MakeSeed` is Snello**, two words of `math/rand`'s `Uint64`, the runtime's ChaCha8 generator keyed from the system's secure source at start-up.

**Measured** against Go's `hash/maphash` on an Apple M1, macOS 27.2.1, Go 1.27.4: an eight-byte key in 2.4 ns against 4.1, a kilobyte in 36 ns against 84. The maps are unchanged: the `words` benchmark ran in 0.088 s before and after.

#### `hash/crc32`

CRC-32, the checksum files and protocols carry, which a program reading one must compute: by the IEEE polynomial, which Ethernet, zip and PNG use, and by Castagnoli's, which iSCSI, SCTP and ext4 use.

**API.** `enum Polynomial { IEEE, Castagnoli }`; `New(polynomial)` giving a `Digest`, an `io.Writer` with `Write`, `Sum32` and `Reset`; `Checksum(data, polynomial)`, `ChecksumIEEE(data)` and `Update(crc, polynomial, data)`, which goes on from a checksum. No table of another polynomial: the two are what formats carry.

**Design, the processor's instructions first, as Go's and Rust's `crc32fast` compute it.**
- **Where the processor has CRC instructions,** arm64's for both polynomials and SSE4.2's for Castagnoli on x86-64, a loop takes eight bytes an instruction. On x86-64, Castagnoli's buffer of 504 bytes or more is split in three, CRC'd as three chains side by side, which the processor overlaps, and the three joined by tables of the CRC of a run of zeros, Intel's method for iSCSI with Go's derivation of the join.
- **IEEE on x86-64 has no instruction:** from 64 bytes, four 128-bit lanes are folded by carry-less multiplication, `PCLMULQDQ`, and reduced to 32 bits by Barrett's method, Intel's paper on generic polynomials with the Linux kernel's constants, which spare a byte reversal; the last bytes and a short buffer take the tables.
- **Without either,** slicing-by-8: eight tables of 256 words, eight bytes a step, the portable path, which a processor without the instructions takes.
- **Written in Snello, chosen at run time.** A loop over instructions is a function that takes the proof the processor has them, and is compiled for them (`21-simd.md`, "The processor's cryptographic instructions"): `simd.CarrylessMultiply` for the folding, and for the CRC instructions a proof of the package's own for each polynomial, `ieee`, in the file of arm64, and `castagnoli`. Only the instruction itself is the backend's. The runtime reads the processor's features once at start-up, `cpuid` on x86-64, the kernel's capability bits on Linux arm64, `IsProcessorFeaturePresent` on Windows arm64, and every Apple processor has CRC; `Detect` reads the answer.
- **Three chains on arm64 too.** Go's arm64 path runs one chain; the CRC instruction waits three cycles on the one before, so three chains, joined as on x86-64, run nearly three times as fast, for both polynomials.
- **The tables** are `std/hash/crc32/tables.snello`, which `runtime/mkcrc32.go` computes: slicing-by-8's for both polynomials, and the join's for each, the CRC of 168 and 1344 zero bytes from each byte of each of a word's four places.

**Measured** against Go's `hash/crc32`, 64 KB: on an Apple M1, macOS 27.2.1, Go 1.27.4, IEEE and Castagnoli 2.7 µs each against Go's 7.7, and the tables alone 28.8 µs; on Linux arm64 in Docker on the same machine, 2.7 µs. On x86-64, the same machine's darwin/amd64 builds under Rosetta 2, indicative only, IEEE 2.3 µs against Go's 2.5 and Castagnoli 2.8 against 3.1.
#### `crypto/rand`

Keys, tokens and nonces need the system's secure source, which `math/rand` must never stand in for; a system call, not an algorithm.

**API.** `Read(buf mut []byte) Result<(), io.Error>`, which fills `buf`; `Uint64() Result<u64, io.Error>`; `IntN(n int) Result<int?, io.Error>`, `None` for a bound of zero or less, as `math/rand`'s.

**Design.**
- **The system's own generator, by one call of it.** `getrandom` on Linux, which glibc serves from the kernel's vDSO where the kernel has one, 6.11 and later, and as a system call before; `arc4random_buf` on macOS, the system library's generator, which the kernel reseeds; `ProcessPrng` on Windows, the generator the system's other random calls draw from. These are the calls Go's `crypto/rand` makes on each system, and never the clock. The native, `fill(p mut []byte, n mut int) int`, makes the one call and returns the system's error number, storing how many bytes it gave; `Read`'s loop is Snello, taking a short count and an interrupted call again until `p` is full.
- **A failure is a `Result`, never a panic.** On every system Snello supports the source cannot fail once the system has started: Linux 5.4 has `getrandom`, which blocks only until the kernel's pool is first seeded at boot; `arc4random_buf` and `ProcessPrng` are documented never to fail. A system broken under the program could fail even so, and the library panics on nothing, so each function returns a `Result` with the system's reason, `read crypto/rand: ...`, as Rust's `getrandom` crate does. Go since 1.24 returns no error and crashes the program instead, a panic the library does not make. A caller who goes on past an `Err` goes on with no key, never with one of zeros.
- **`IntN` is unbiased** by Lemire's multiplication with its rare redraw, `math/rand`'s, over 64 bits of the source a draw.
- **The runtime's own keys,** the maps' hash seed and `math/rand`'s ChaCha8 key, stay on `sn_system_random`, drawn once at start-up, where `ProcessPrng` is now looked up once and kept.

**Measured** against Go's `crypto/rand`, nanoseconds a call, a megabyte in microseconds: on an Apple M1, macOS 27.2.1, Go 1.27.4, `Uint64` 39 against Go's 69, a 32-byte `Read` 218 against 252, a megabyte 307 against 315; on Linux 7.0 in Docker on the same machine, four cores, glibc 2.41, whose `getrandom` the vDSO serves, `Uint64` 38 against 49, 32 bytes 128 against 134, a megabyte 2,085 against 2,087, the kernel's generator setting the pace of both. Rust's standard library has no stable secure source to measure, and its `getrandom` crate is a download not made.

#### `crypto/subtle`

Operations on a secret that take the same time and touch the same memory whatever it is, kept so by the compiler. Its design is in `22-crypto-subtle.md`.

#### `crypto/secret`

Secrets wiped from memory once a program is done with them: a key held in one place and wiped as it is dropped, and the stack and registers erased after work on one. Its design is in `23-crypto-secret.md`.

#### `cli`

A program's command line read into a struct: its flags, its operands and its subcommands, and the help written from the same declaration.

```go
struct Options @cli.Help("Serve the files of a directory over HTTP.") {
	Port    int           = 8080             @cli.Short('p') @cli.Help("the port to listen on")
	Verbose int                              @cli.Short('v') @cli.Count @cli.Help("print more; again for more still")
	Timeout time.Duration = 30 * time.Second @cli.Help("how long a request may take")
	Log     Format                           @cli.Help("how each request is written")
	Root    string                           @cli.Positional @cli.Required @cli.Help("the directory to serve")
}

enum Format {
	Text
	JSON
}

func main() {
	options := match cli.Parse<Options>(ref os.Args) {
		Ok(o) => o,
		Err(e) => {
			e.Exit()
			return
		},
	}

	serve(options)
}
```

`serve -p 9000 -vv --log json public` gives `Options{Port: 9000, Verbose: 2, Timeout: 30 * time.Second, Log: JSON, Root: "public"}`, and `serve --help` prints:

```
Serve the files of a directory over HTTP.

Usage: serve [OPTIONS] <ROOT>

Arguments:
  <ROOT>                   the directory to serve

Options:
  -p, --port <PORT>        the port to listen on [default: 8080]
  -v, --verbose...         print more; again for more still
      --timeout <TIMEOUT>  how long a request may take [default: 30s]
      --log <LOG>          how each request is written [default: text] [possible values: text, json]
  -h, --help               print this help
```

**API.**
- `Parse<T>(args ref []string) Result<T, Error>` reads a command line, the program's name first, as `os.Args` holds it, into a `T`: a struct whose fields are its flags, its operands and its subcommand. The name's last element, `serve` for `/usr/local/bin/serve`, is what the help and the messages call the program.
- `Usage<T>(name ref string) string`, the help, as `--help` gives it.
- The attributes, each written after the field, the variant or the type it is for: `Help(string)`, a line of help, on a field, a variant, or the struct, where it heads the help; `Short(rune)`, the field's one-letter form; `Name(string)`, the flag's or the subcommand's name in place of the one its field or variant gives; `Positional`, the field is an operand, not a flag; `Count`, an integer field counts its flag's uses; `Subcommand`, the field is an enum of subcommands; `Required`, the field must be given.
- `Value`, a trait with the function `Parse(text ref string) Result<Self, string>`, for a type that reads itself.
- `Error`: `Kind()`, `HelpRequested`, `UnknownFlag`, `UnknownCommand`, `MissingValue`, `BadValue`, `Missing`, `Unexpected` or `Declaration`; `Error()`, the message, which for `HelpRequested` is the help, and for `BadValue` says why the value is none, `invalid value "5x" for --timeout: unknown unit "x" in duration "5x"`; and `Exit()`, which writes the help to the standard output and ends the program with status 0 for `HelpRequested`, and writes `serve: ` and the message, then `Run 'serve --help' for usage.`, to the standard error and ends it with status 2 for every other kind; a `Declaration` error goes without that line, since the help would give it again, and a command line without the program's name goes without the name and the line. A `match` that gives the options ends the arm of `Err` with `e.Exit()` and a `return`, since a function cannot yet say in its signature that it never returns.

**Design.**
- **The syntax is POSIX's and GNU's.** A short flag is `-` and one character, `-p 9000` or `-p9000`, and short flags that take no value group behind one `-`, `-vv`, `-vx` (POSIX XBD 12.2, guidelines 5 and 6); a long flag is `--` and its name, `--port 9000` or `--port=9000` (GNU `getopt_long`); `--` ends the flags, so that every argument after it is an operand (guideline 10); `-` alone is an operand, which a program reads as the standard input. Flags and operands may be mixed, as GNU's tools and every parser surveyed take them. A flag that takes a value takes the next argument whatever it begins with, `--offset -5`, as `getopt` does. Go's `-name` for a long flag is left out, since it costs the grouping of short flags; a long name is never abbreviated, `--po` for `--port`, which `getopt_long` and Python's `argparse` allow and which breaks a script the day a second flag shares the prefix (Python added `allow_abbrev=False` for it).
- **The struct is the declaration.** One declaration gives the names, the types, the defaults and the help, checked by the compiler, the way clap's derive, Swift's ArgumentParser and Odin's `core:flags` read a type; the calls of Go's `flag` and clap's builder, and the handles of the first sketch here, which existed only because a set holding a `mut` borrow of a variable freezes the variable, are left out. A field's flag is its name in kebab case, `FailFast` is `--fail-fast`, as clap's derive, argh and Swift's ArgumentParser write it; a variant's subcommand the same, `RunTests` is `run-tests`. The fields reached are those reflection reaches (`11-reflection-at-compile-time.md`, section 3): a program's own struct with exported fields, or one that lists `Reflect`.
- **A flag not given is a field left out of a literal.** It takes its default, then its type's zero value, the rule of a struct literal (`00-syntax-conventions.md`, Default field values): `false` for a bool, `None` for an option, an empty slice, `0` for a count, and an enum's first variant, which is why `Log` above is `Text` unless `--log` says otherwise. A field the program cannot do without says so with `Required`, and a command line without it is a `Missing` error; a field of a type with no zero value and no default, a `cli.Value` type among them, is required by the same rule, as a literal that leaves it out is refused, and the help marks it `[required]`. A subcommand is required unless its field is an option, since an enum's zero would choose a subcommand the command line did not name, and an option marked `Required` is required too. Go's `flag` takes the zero for every flag left out and cannot require one; clap requires every field that is neither an `Option` nor defaulted. One rule, the language's, and one attribute where the program wants more.
- **The values read.** A string; a bool, `--verbose` true and `--no-verbose` false for every bool, Swift's `.prefixedNo` and Deno's `negatable`, so that a default of `true` can be turned off; every integer type, through `strconv.ParseInt` and `ParseUint` with base 0, `0o755` and `0x1f` read as written; `f32` and `f64`; `time.Duration`, `30s` or `1m30s`, through `time.ParseDuration`; an enum whose variants hold nothing, a choice by the variant's kebab name, `--log json`, listed in the help as clap lists a `ValueEnum`; `T?` of any of these; `[]T` of any of these, one element for each use of the flag, `-I a -I b`; and a type that implements `cli.Value`, a trait with the function `Parse(text ref string) Result<Self, string>`, for any other value, as Go's `flag.Value` and clap's `value_parser` take one.
- **The last use of a flag wins**, for a flag that is not a slice or a count: `serve --port 80 --port 90` serves on 90, as Go's `flag`, `argparse` and GNU's tools have it, so that an alias or a script's flags are overridden by a later one; every use is still read, so that a mistake in one the last overrides is reported, `--port abc --port 90`, as Go's `flag`, which sets each in turn, reports it. A count is held to its type: more uses than an `i8` holds is a `BadValue`. clap refuses a second use unless the program says otherwise, and its users ask for git's last-one-wins.
- **Operands** are the fields marked `Positional`, filled in the order they are declared, a slice last taking every operand left; an operand more than the fields take is an `Unexpected` error.
- **Subcommands** are a field marked `Subcommand`, of an enum whose variants hold nothing or one struct, the subcommand's own options: `enum Command { Build(BuildOptions) @cli.Help("compile the program"), Clean }`. The flags before the subcommand's name are the struct's, the arguments after it the subcommand's struct's, read by the same rules, so `tool -v build -o out` is `-v` for the tool and `-o out` for `build`. A struct with a subcommand takes no operands of its own, which would leave `tool build` ambiguous.
- **Wrapped and coloured where a person reads it.** `Exit` wraps the help and the messages to the terminal's width, `os.File.TerminalSize`, at most 100 columns, clap's `max_term_width`, and to 100 where the stream is no terminal, which is also how `Error()` and `Usage` give them. A line's text that does not fit beside its name goes on the lines below it, indented by ten, when the names take more than four tenths of the width, clap's next-line help, and under itself otherwise. Where the stream `HasColors`, clap's `ColorChoice::Auto`, the headings are bold and the program's name before a mistake red; a mistake keeps the POSIX form, `serve: unknown flag --prot`, the name its only colour, so a message piped to a file or read under `NO_COLOR` has no escapes and reads the same.
- **Help, and errors as values.** `-h` and `--help` are every command's and every subcommand's, and give `Err` of `HelpRequested` with the help of the command they were written after, even where a flag of a command before it holds a mistake: the subcommand is read again for its help when the fields before its name fail. `Parse` never prints, never exits and never panics: a program that wants Go's and clap's behaviour calls `Exit`, and status 2 for a mistake on the command line is Go's, `argparse`'s and clap's. An unknown flag or subcommand names the nearest one known, `unknown flag --prot: did you mean --port?`, by edit distance, as clap, git and cargo do and the Command Line Interface Guidelines ask, and is never taken in its place; `-run`, a long name written with one `-`, is answered `did you mean --run?`.
- **What is refused when the program is compiled, and what `Parse` reports.** What a field's type and attributes decide alone is refused where `Parse<T>` is used (`11`, section 4, `refuse`), once, by the function that builds the table of the fields: a type the package does not read, an enum value whose variant holds a field, `Count` on a field that is no integer, `Short` or `Count` on an operand or the subcommand, `Help` on the subcommand's field, which nothing prints, `Subcommand` on a field that is no enum or whose variant holds a field that is no struct. The paths that read the values return an error no run reaches where the table refuses, so a mistake is named once. What two fields or a field's value decide, a long or a short name given twice, a bool's `--no-` form another's name, `help` or `h` taken, an operand after a slice, a required operand after one that may be left out, an operand beside a subcommand, a variant holding two structs, two subcommands or two choices of an enum answering to one name, `Required` with a default, is an error of kind `Declaration` that every `Parse<T>` returns, naming the fields, so the first run of the program, or its first test, shows it: the walk decides a part's name against a literal, not two parts against each other.
- **Memory safe, no collector.** `Parse` borrows the arguments for the call alone; the flags it reads are views into them, and the `T` it returns owns copies of what it keeps, so nothing it returns borrows the command line. The attributes are constants (`11`, section 8).
- **The help is made when it is asked for.** The table a parse reads holds, for each field, its name as declared, its `Name`, its short form and its role, all constants, so it is built with one allocation; a word on the command line is compared with a field's name in kebab case one byte at a time, `FailFast` against `fail-fast`, with nothing copied. The texts of the help, the placeholders, the defaults written out, the choices, are made only for `--help` and `Usage`, and a message's names only for the message. A first version that made them on every parse took 1,316 ns before reading a word.
- **`testing` keeps its own reader.** `testing.Main` reads its few flags, `-v`, `-run NAME` and the rest that `snello test` passes on, by hand, as before. Read through `cli`, they cost every test build: `cli.Parse<testing.options>` is an instance of a generic function, which is emitted into each program's own module where the standard library's own code is compiled once per compiler, so `snello test -c` of `std/strings` took 0.33 s against 0.30 and wrote a program of 667 KB against 599, on an Apple M1, macOS 27.2.1, the time in emitting the instance and linking the larger program. `cli` is in the library because every command-line program would otherwise write it.
- **Not here:** environment variables and configuration files as a flag's source, shell completions, colour, prompts, a flag whose value is optional, `--color[=WHEN]`, a map, groups of exclusive flags, which an enum choice says, and `--version`, since the library knows no version; a program declares a `Version bool` and prints its own.

**Measured** against Go's `flag` on an Apple M1, macOS 27.2.1, Go 1.27.4, the command line `-p 9000 -vv --log json --tag a --tag b --no-gzip --limit=4 --timeout 1m public x.html y.html` read into the nine fields of the example, Go's `FlagSet` declared and parsed on each run, its count, choice, list and option written with `Func`: 745 ns against Go's 810; a command line of one operand, 367 ns, and a struct of one flag, 65 ns. Rust's `clap` is a download not made.

### Testing

#### `testing`

**API.** `Main`, what the generated main of `snello test` calls; `Run` for a subtest, `Log` and `Logf`, `Skip`, `TempDir`, `Parallel`; `Loop`, `ResetTimer` and `ReportAllocs` for a benchmark; `Short`, `Update`; `Catch`.

**Design.**
- **`Main`** runs each test in a task of its own and reads the flags `-v`, `-run`, `-bench`, `-count`, `-failfast`, `-timeout`, `-shuffle`, `-short` and `-update`.
- **`TempDir`** returns a `Dir` whose `Drop` removes it; **`Parallel`** gates the test until the sequential ones are done and holds its lines.
- **Benchmarks** are reported as Go reports one, the allocations and bytes per op from the runtime's counts.
- **`Catch`** is what the runner catches a failed test with, over the runtime's mark, `sn_catch` (`09-testing.md`); **`Fail`** is how a test ends as failed, a native of one call into the runtime's own panic, `sn_testing_Fail`, which the mark catches: `expect`'s assertions and `Skip` end a test through it, since a program has no `panic` to call, and the checker knows the call never returns.
- **Imported by test files alone**, so nothing of a test reaches a program's binary.

**Setting the process for a test.**
- **`Setenv(key, value) Result<Env, io.Error>`** sets an environment variable for the rest of the test and returns an `Env` whose `Drop` puts back the value the variable had, or unsets it when it had none. **`Chdir(dir) Result<WorkDir, io.Error>`** changes the working directory and returns a `WorkDir` whose `Drop` changes it back. Cleanup is `Drop`, under `09-testing.md`'s decided 2, as `TempDir`'s is.
- **Held, or undone at once.** `env := expect.IsOk(testing.Setenv("HOME", dir.Path()))` keeps the variable set until `env` goes out of scope; a value dropped where it is made, `_ = testing.Setenv(...)`, restores it at once. Values are dropped in the reverse of their making, so two settings of one variable come back in order.
- **Never in a parallel test.** The environment and the working directory are the whole process's, so a test that runs beside others cannot change them without changing them under every other. `Setenv` and `Chdir` give an `Err` in a parallel test, and on a task that is no test's own; `Parallel` after either reports `false` and keeps the test sequential. Go's `t.Setenv` and `t.Chdir` panic in both cases; the library reports, since it never panics on a caller's mistake.

**`Helper()`, decided when the program is compiled.** A function whose body calls `testing.Helper()` is a helper: a failure inside it is reported at the line of its caller, as Go's `t.Helper` has it, so a test's check written once and called from many tests names the test's line.
- **How.** The compiler writes the place of a call before an `expect` call already (`09-testing.md`, decided 4). At a call of a helper it writes the call's place in the same way and holds it while the helper runs: an `expect` call inside then keeps that place and hands the runtime its parts alone, the values a failure prints. A helper calling another keeps the outermost place, which is the test's.
- **No walk at run time.** Go's `Helper` records the function's address and walks the stack at a failure, skipping marked frames; a release build inlines a helper into its caller and leaves no frame to walk, and a walk costs every failure. Decided by the compiler, it costs two calls into the runtime at each call of a helper, in test files alone, since only they import `testing`.
- **A helper called through a function value** is not known at the call, and reports its own lines, as any function does; so does a call of a helper one of whose arguments may leave the function, `check(parse(s)?)`, since the place is held before the arguments are made and a leave would skip its release.
- `Helper` itself does nothing when it runs; it is the mark the compiler reads.

**`testing/iotest`: readers and writers that misbehave on purpose**, for testing code that reads or writes, Go's `testing/iotest`. Each holds the reader or writer it wraps by a `mut` borrow, as `io.LimitedReader` does.
- `OneByteReader(r)` reads one byte at a time; `HalfReader(r)` reads half of what each call asks for, rounded up; `TimeoutReader(r)` fails its second read with an `io.Error` of `Kind` `TimedOut`, reading nothing, and reads on as `r` does after it; `ErrReader(err)` fails every read with `err`.
- `TruncateWriter(w, n)` writes the first `n` bytes to `w` and takes the rest without writing them, reporting every write whole.
- `ReadLogger(prefix, r)` and `WriteLogger(prefix, w)` write each read's or write's bytes to standard error, after `prefix`, in hexadecimal, through `fmt`, since a log line is `fmt`'s (`log` is out of the library).
- `CheckReader(newReader, content)` checks that the reader `newReader` returns reads `content` back exactly, through buffers of one byte, of half the content, of the whole and of more, a fresh reader for each, and that a read into an empty buffer reads nothing, and returns an `io.Error` that says where it first differed. It takes a function that makes the reader where Go's `TestReader` takes the reader and seeks it, since a reader that is not a `Seeker` is read once; and it is named for what it does, since a name that begins with `Test` reads as a test.
- Go's `DataErrReader` is left out. It checks that a caller handles data and an error from one call; Snello's `Read` returns a count or an `Error`, never both, so the case cannot occur.


**Fuzzing, coverage-guided, Go's design in Snello's terms (not built yet).** A fuzz test finds the inputs a hand-written table never thinks of: the bytes that crash a parser or a decoder, which the corpus method found by hand. Go's native fuzzer is the reference, `internal/fuzz` read whole; Snello keeps its engine, mutator, corpus, workers and minimizer, and departs where Snello differs, each departure said below.

- **The test.** A function of a test file named `Fuzz` and a capital, taking nothing, found as a test is. Its body gives seeds and the target:
  ```go
  func FuzzParse() {
      testing.Seed("1.5", 3)
      testing.Seed("", 0)
      testing.Fuzz(func(s ref string, n int) {
          if v := parse(s, n).Ok() { expect.Equal(ref format(v), s) }
      })
  }
  ```
  `testing.Fuzz(target)` and `testing.Seed(values...)` are provided by the compiler, as `testing.Logf` is: it checks the target's parameters against the types the fuzzer mutates and each seed's values against the parameters, and refuses anything else where it is written, `testing.Fuzz: parameter 2 of the target is a Point; the fuzzer gives string, []byte, the integers, byte, rune, f32, f64 and bool`. For each parameter it writes, into the call, the conversion from the fuzzer's value and back: what Go does through reflection when the test runs, decided when the program is compiled, with nothing of a type looked into at run time. A target takes `ref string` and `ref []byte`, lent from the fuzzer's value with no copy, or `string` and `[]byte`, copied for it; the numbers and `bool` by value. `Fuzz` is called once, after the seeds; a body that calls it twice, or not at all, fails the test.
- **The values.** Go's seventeen types in Snello's names: `string`, `[]byte`, `bool`, `byte`, `rune`, `f32`, `f64`, `int`, `i8`, `i16`, `i32`, `i64`, `uint`, `u16`, `u32`, `u64`, `u8`. An input is a list of them, one per parameter, held by the engine as an enum of the kinds, `testing`'s own.
- **Without `-fuzz`, a test.** `snello test` runs `FuzzParse` as a test: the target on every seed, then on every file of `testdata/fuzz/FuzzParse/`, each a subtest named `FuzzParse/seed#0` or `FuzzParse/<file>`, so that every input the fuzzer once failed on is a regression test from then on. No coverage, no mutation, no cache.
- **With `-fuzz NAME`, the fuzzer.** The run takes the one fuzz test `NAME` names, refused when it names none or several, after the package's tests pass. The test binary is built with clang's 8-bit counters, `-fsanitize-coverage=inline-8bit-counters`, on the program's own code, the standard library left out as Go leaves out `runtime` and its kin; the runtime is handed the counters' bounds at start, `__sanitizer_cov_8bit_counters_init`, and lends them to `testing` through two bodiless functions, one that clears them and one that copies them into a buffer of the package's, the one piece of C, since the counters are the toolchain's memory. Go's compiler inserts its counters per block and its comparison hooks are empty in native fuzzing, so counters alone are the same information.
- **Coverage.** Go's: the counters cleared before each run of the target and copied after it, each count bucketed to its top bit, 0, 1, 2, 4, …, 128, and an input is new when a bucket's bit is set that the coordinator's mask lacks; the mask is the OR of the inputs kept, rebuilt each run by a warm-up over the corpus, since counters move between builds.
- **The mutator.** Go's whole: per run one value chosen, one mutation to it; up to five mutations chained, then back to the input. Integers: add or subtract 1 to 100, within the type's range. Floats: add, subtract, multiply by 1 to 10 within range, divide by 1 to 10. `bool`: flipped half the time. Strings and byte slices: the eighteen byte operators, Go's, with its `chooseLen` (90% up to 8 bytes, 9% up to 32, 1% any) and its interesting 8-, 16- and 32-bit values. The random numbers are `math/rand`'s.
- **Workers, Go's design.** The coordinator, the test binary run with `-fuzz`, starts one worker per core, `-parallel N` to change it, each the same binary run again with a flag that makes it a worker, with its own counters. They talk over the worker's standard input and output, length-framed messages in the corpus's text: the coordinator sends an input, the mask and a budget of 100 ms, the worker fuzzes until the budget is spent, an input is new or one fails, and returns the count and the input it found. Go keeps the worker's input in shared memory so that a worker killed mid-run can be replayed; a Snello target is memory safe, so a failure is a panic the worker's mark catches, a hang is caught by the worker's own timer task, which sends the input before it exits, and an `os.Exit` in the target is refused while fuzzing as Go's is. Left is a worker the system kills, for its memory: it is reported, with no input, as Go reports a worker killed by a signal it does not count as a crash. A worker that dies is started again.
- **Minimizing.** Go's: a failing input's string and byte-slice values are cut, the tail by halves, single bytes, then ranges, then each byte replaced by a printable one, kept while it still fails, for `-fuzzminimizetime`, 60 s by default; a new input is minimized the same way while it keeps its new coverage.
- **The corpus.** Seeds, then `testdata/fuzz/NAME/`, then the inputs kept, cached under the user's cache directory, `snello/fuzz/<module>/<package>/NAME/`, each a file named by the first sixteen hex digits of its SHA-256. A file is the corpus text: a first line `snello fuzz v1`, then a value a line written as a conversion, `string("1.5")`, `[]byte("\x00")`, `int(3)`, `u8(255)`, `rune('x')`, `f64(1.5)`, `bool(true)`, read back with `strconv`. A failing input is written to `testdata/fuzz/NAME/<hash>`, and the report says how to run it again: `snello test -run=NAME/<hash>`.
- **Flags.** `-fuzz NAME`, `-fuzztime` as a duration or `Nx` runs, `-fuzzminimizetime` the same, `-parallel N`. Every three seconds the run prints Go's line, `fuzz: elapsed: 3s, execs: 120384 (40128/sec), new interesting: 12 (total: 30)`.
- **Inside the target** `testing.Parallel`, `Setenv`, `Chdir` and `Run` give their refusal or `false`, since the target runs many times in one test; `expect`, `Log` and `Skip` work as in a test.
- **Memory safety and no collector.** The engine's values are owned by the engine and lent to the target for one call; the counters are copied out, never lent; a worker is a process of its own. Nothing is added to a program that is not a test, since `testing` is imported by test files alone, and the counters are compiled only into a `-fuzz` build.

#### `expect`

The assertions of a test, each a panic with a message that says what was expected and what was found, got before want, with the file, line, call text and operands the compiler writes before the call.

**API.** `Equal`, `NotEqual`, `EqualSlice` and `EqualText` with the first difference in words, `True` and `False` with a comparison's operands and values, `Fail`, `Failf`, `IsSome`, `IsNone`, `IsOk`, `IsErr`, `Contains`, `ContainsElem`, `HasPrefix`, `HasSuffix`, `Len`, `Empty`, `Golden` with `-update`, `Panics`, `PanicsWith`. Imported by test files alone.

## What this does not decide

Which functions exist beyond the ones above. The twenty examples are the specification for that: every function the examples call exists with the signature the examples use.
