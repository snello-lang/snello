# Examples

Programs written in Snello, one folder each, with what the program prints beside it in `name.out`. Start with `hello/`, then read whichever shows what you came for. `tree/` and `pipeline/` are written in Go as well, to put the two side by side.

To build and run one:

```
go build -o snello ./cmd/snello
./snello build examples/hello/hello.snello
./hello
```

The binary is written to the current directory, named after the file, or after the folder for a program of several packages, with `.exe` for a program built for Windows.

| Folder | What it shows |
|---|---|
| hello/ | The smallest program: one line printed |
| tree/ | Parent pointers three ways: Go pointers, indices into a slice, an `Arena` |
| pipeline/ | Channels and ownership crossing tasks, Go beside Snello |
| cache-server/ | Long-lived shared state, a borrow per request, `Drop` for a connection; a server over `net` |
| graph/ | A graph in an arena, breadth-first search over a deque, a heap with an `Ord` bound |
| parser/ | Sum types, `match`, owned pointers for recursion, a struct holding a borrow |
| linked-list/ | `*Node?` links, `take`, partial moves, a borrow returned from a `ref` receiver |
| traits/ | `impl`, default methods, trait fields, `super`, a trait as a type |
| generics/ | Bounds, consuming against borrowing in generic functions, a conditional `impl` |
| errors/ | `Result`, an error enum of one's own, `?` and `??` |
| wordfreq/ | An owned string against borrowed pieces of it, maps, sorting |
| tokens/ | A tokenizer that returns views of its input, a slice of borrows a program writes, `[]ref string`: no token is copied, and the slice borrows the source while it is used |
| text/ | The everyday methods of strings and slices: searches that give an option, trims that lend, `Replace`, `SplitN`, `GetOrInsert`, `Extend` and `Truncate` |
| numbers/ | `math`, `math/bits` and `math/rand`: a throw followed with the math functions, the limits of the number types, a board kept in the bits of a `u64`, and a deck shuffled by a generator with a seed, which deals the same hand on every run |
| records/ | `bytes`, `io` and `bufio` for a file format of the program's own: records encoded into a `bytes.Buffer` and decoded from any reader with `io.ReadFull`, a cut record reported as an error, `Seek` back to a record, a header looked at with `Peek`, `ReadBytes`, `UnreadByte`, a word `Scanner`, `io.ReadAll` and `io.Discard` |
| json/ | A JSON value type, encoder and decoder written in the example itself, over `strings` and `strconv`: a recursive enum holding collections, a decoder holding a borrow of its input |
| worker-pool/ | `select`, timeouts, a cancellation token |
| metrics/ | Counting from many tasks at once: a server's statistics in a `sync.Sharded`, a piece per core, added to without contention and added up for a report |
| actor/ | State a task owns, message passing, reply channels |
| files/ | `Drop` against `defer`, a consuming `Close`; then `os.OpenFile` to append to a log, `MkdirAll`, `Rename`, `ReadDir` and `Stat` |
| paths/ | `path` on paths as a user types them: `Clean` to see a path that climbs out of its directory, `Join`, `Split`, `Dir`, `Base`, `Ext` and `IsAbs`, with the environment read by `os.LookupEnv` and set by `os.Setenv` |
| logging/ | A logger with levels whose methods take a format and its arguments as `fmt.Printf` does, through a `fmt.Args`: each call checked against its format at its line, and a level that is off formatting nothing |
| lru/ | A map into a linked list kept in an arena; two `mut` paths into one slice refused |
| containers/ | Containers of one's own over `buffer.Buffer<T>`: a bounded queue that gives a value back when full, and a slab that reuses the numbers of what it removed, every slot checked and none tagged |
| mpsc/ | A bounded queue for many producers and one consumer, a ring over `buffer.Buffer<T>` guarded by a `sync.Mutex` with two `sync.Cond`s; for handing values between tasks a channel is this already, lock-free |
| ring/ | A bounded queue held in place: a ring of jobs over `buffer.Fixed`, its capacity a length parameter `N: int`, with nothing allocated for its slots, and one function over queues of any capacity |
| matrix/ | `Copy` types, operator traits, a `Grid` indexed `m[i][j]` through `Index` and `IndexMut`, no hidden allocation |
| state-machine/ | Enum states, consuming transitions, a connection closed where its state is dropped |
| iterators/ | Closure capture modes, an iterator over `iter.Iterator` and its adapters |
| subprocess/ | `os/exec`: a program that runs itself as a worker, collects a run's output whole, talks to a worker over its pipes while a task runs beside, reads its exit code, drops a worker it no longer needs, which kills it, and meets the error of a program that does not exist |
| bst/ | A `mut` borrow walked down a chain of boxes, delete in place |
| handles/ | `spawn` as an expression: a handle on a task, `Join` giving the result or the panic that ended the task, handles joined by another task |
| group/ | `task.Group`: batches waited for together, a server stopped by the cancel another task's bug makes and `Wait` reporting the bug, and a task started again by a loop over `Join` with its limit |
| channels/ | Channels that end by ownership: a producer that returns ends its channel and the consumer's range with it, a stop that is the drop of the one sending handle, and a sender whose receiver is gone dropping its value and asking `Open` |
| packaged/ | A program of two files with a package of its own beside it, and the package's tests: `snello test examples/packaged/shapes` |
| bound/ | A program with three packages beside it that bind C, one with a C file and a Snello file per system, Linux, macOS and Windows: `snello build examples/bound` |
| geometry/ | A library at the root of its module, named by the module line, `module geometry`: its tests import it as `"geometry"`, and so does the package `polygon` under it: `snello test examples/geometry` |

A program that reads files has them in `name.files/` beside it, copied beside the binary before it runs. The cache server serves rather than prints, so `cache-server.script` beside it holds what the suite sends and expects back, a section per connection.

## The suite

`go test ./examples` builds every program here that has its `.out`, as a release and a debug build, and compares what it prints; a program without one must be named as pending in `suite_test.go`, with what it waits for. The two programs of several packages, the folders with a `snello.mod`, are built by the compiler's tests.

The programs that test one feature at a time are in `compiler/internal/backendtest/testdata/`, and the programs the checker must refuse, one per rule with its message, are in `compiler/types/testdata/errors/`.
