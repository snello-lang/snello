# 14. The standard library

The samples are cut from `compiler/internal/backendtest/testdata/library.snello`, `files.snello`, `text.snello`, `order.snello`, `arena.snello`, `shared.snello`, `buffered.snello`, `clocks.snello` and `streams.snello`, and from `examples/traits/traits.snello` and `14-files.snello`.

Snello predeclares little: the basic types, `Option` and `Result`, the methods of slices, maps and strings, the built-in functions and the standard traits. Everything else lives in a package, and a program names what it uses through an import, as the earlier chapters did with `fmt`:

```go
import ("fmt"; "math")
```

## Importing a package

An import names a package by its path, and the program refers to the package's members through the last element of the path and a dot: `math.Pi`, `math.Sqrt(x)`. A different name may be given, `import m "math"`, and the members are then `m.Pi` and `m.Sqrt`. Only the exported names of a package are visible, the ones starting with a capital letter; the rest are the package's own. Importing a path the library does not have is reported at the import, `package nosuch is not in the standard library`, and nothing further is said about the names the program takes from it.

Every package's documentation is printed by `snello doc`, `snello doc strings` for a package and `snello doc strings.Builder` for a name in it (chapter 37). What needs no import is documented too, `snello doc builtin`: `std/builtin/builtin.snello` declares the basic types, `Option` and `Result` with their methods, the methods of slices, maps and strings, the built-in functions and the standard traits, each with its comment, as Go's package `builtin` does. Nothing in it is compiled, and `import "builtin"` is refused, `package builtin is not imported: its names are predeclared`; a test keeps every signature in it in step with the compiler's own.

A library package is ordinary Snello, compiled with the program into the same binary, so a library function costs what a function of the program costs, and the compiler sees through the call as it sees through any other. A library function is a value like any function:

```go
func apply(f func(f64) f64, x f64) f64 { return f(x) }

fmt.Println(apply(math.Sqrt, 2) > 1.41)   // true
```

A few library functions are not written in Snello: the runtime provides them in C, and the package declares them without a body, `func Sqrt(x f64) f64`; the compiler provides `fmt`'s and `os.Exit`, declared the same way. A program cannot do the same; a function without a body is `missing function body`. A library's types are named through the package too, `io.Error`, `os.File`, in a signature or an `impl` list alike, and only their exported fields and methods are reachable from outside the package.

## The packages

| Package | What it has |
|---|---|
| `fmt` | `Println`, `Printf`, `Sprintf`, `Sprint`, and `Fprint`, `Fprintln` and `Fprintf` writing to a `mut io.Writer`, and the `Stringer` and `Formatter` traits with `State`. A format knows `%v`, `%d`, `%x`, `%X`, `%o`, `%b`, `%c`, `%s`, `%q`, `%f`, `%e`, `%g`, `%t` and `%%`, a precision, `%.2f`, `%.3d`, `%.2s`, a width before the verb, `%6d`, or `%-6s` to pad on the right, and a zero before the width to pad a number with zeros, `%05d` and `%02x`; it is checked against its arguments when the program is compiled |
| `io` | `Error` with `Error()`, `Kind()` and `Written()`, the bytes a write took before it failed, `NewError` for the errors a program's own reader or writer reports and `WithWritten` for one that fails partway, the `Kind` enum, the `Reader`, `Writer`, `Seeker`, `ReaderAt` and `WriterAt` traits and `SeekFrom`, `Copy`, `CopyN`, `ReadAll`, `ReadFull`, `WriteString`, `LimitReader`, `ChainReader`, `Discard` |
| `os` | `Args`, `Stdin()`, `Stdout()`, `Stderr()`, `File` with `Name`, `Read`, `Write`, `WriteString`, `ReadAt`, `WriteAt`, `Seek`, `Sync` and `Close`, `Open`, `Create`, `ReadToString`, `WriteString`, `MkdirTemp`, `Remove`, `RemoveAll`, `Exit`, `Cores`, the processors the runtime runs tasks on, for sizing a pool of workers; `OpenFile` with the flags `O_RDONLY`, `O_WRONLY`, `O_RDWR`, `O_APPEND`, `O_CREATE`, `O_EXCL`, `O_SYNC` and `O_TRUNC`, `OpenOptions` with `Open`, `ReadFile` and `WriteFile` for bytes; `Stat` and `Lstat` returning a `FileInfo` with `Name`, `Size`, `Mode`, `ModTime` and `IsDir`, `FileMode` with `IsDir`, `IsRegular`, `Perm` and `Type`, `ReadDir` returning `DirEntry` values with `Name`, `IsDir` and `Type`, `Mkdir`, `MkdirAll`, `Rename`, `Getwd`, `Chdir`; the environment, `Getenv`, `LookupEnv`, `Setenv`, `Unsetenv` and `Environ`; `TempDir`, `Getpid` and `Hostname` |
| `encoding/json` | `Marshal` and `Unmarshal` of any type, with no code written for it, over reflection at compile time (chapter 24); `Error` with `Offset` |
| `path` | `Clean`, `Join`, `Split`, `Dir`, `Base`, `Ext` and `IsAbs` on paths separated by slashes, as pure functions of strings |
| `path/filepath` | The same seven for the paths of files, with the system's separator, and `Separator`, `VolumeName` and `IsSeparator` |
| `testing`, `expect` | the test runner and the assertions of chapter 16, imported by test files alone: `testing.Main`, `Run`, `Log`, `Logf`, `Skip`, `TempDir`, `Parallel`, `Loop`, `ResetTimer`, `ReportAllocs`, `Short`; `expect.Equal`, `NotEqual`, `EqualSlice`, `EqualText`, `True`, `False`, `Fail`, `Failf`, `IsSome`, `IsNone`, `IsOk`, `IsErr`, `Contains`, `ContainsElem`, `HasPrefix`, `HasSuffix`, `Len`, `Empty`, `Golden`, `Panics`, `PanicsWith`, each a panic the runner catches through `testing.Catch`, with the file, line, expression and operands the compiler hands them |
| `math` | `Pi`, `E`, `Ln2`; the functions over `f64`: `Sqrt`, `Cbrt`, `Floor`, `Ceil`, `Trunc`, `Round`, `Mod`, `Pow`, `Exp`, `Log`, `Log2`, `Log10`, `Hypot`, the trigonometric and hyperbolic ones, `Abs`, `Min`, `Max`, `Inf`, `NaN`, `IsInf`, `IsNaN`, `Signbit`, `Copysign`, `Dim`, `Frexp`, `Ldexp`, `Modf`, `Remainder`, `FMA`, `Expm1`, `Log1p`, `Exp2`, `Asinh`, `Acosh`, `Atanh`, `Gamma`, `Lgamma`, `Erf`, `Erfc`, `Nextafter`, `Pow10`, `Float64bits`, `Float64frombits`, `Float32bits` and `Float32frombits`; the limits `MaxInt`, `MinInt`, `MaxFloat64`, `SmallestNonzeroFloat64` and the sized ones, each of its own type (chapter 20) |
| `math/bits` | `LeadingZeros`, `TrailingZeros`, `OnesCount`, `Len`, `RotateLeft`, `Reverse` and `ReverseBytes`, each for `uint` and, as `LeadingZeros8` to `LeadingZeros64`, for `u8` to `u64`; the compiler writes each as the processor's instruction (chapter 20); `Add64`, `Sub64` and `Mul64` on two words at once, the instructions themselves, and `Div64`, a 128-bit division as an option |
| `math/rand` | `Rand`, from `New(seed1, seed2)`, a generator that gives the same numbers for the same seed, with `Int`, `Int64`, `IntN` returning `int?`, `Float64`, `Shuffle` and `Perm`; and the same six as package functions over a source keyed from the system (chapter 20) |
| `strings` | `Builder`, an `io.Writer`, with `Write`, `WriteString`, `WriteByte`, `WriteRune`, `Grow`, `Len`, `String` and `Reset`; `Reader`, from `NewReader`, an `io.Reader` and `io.Seeker` over a string it owns, with `ReadByte`, `ReadRune`, `UnreadByte` and `UnreadRune`; `Replacer`, from `NewReplacer`, many replacements in one pass; `ContainsFunc`; `Repeat`, a `string?` that is `None` for a negative count, `Join`, `ToLower`, `ToUpper` and `ToTitle` by Unicode's full case mapping, `EqualIgnoreCase`, `ToValidUTF8`, `IndexRune`, `ContainsRune`, `IndexFunc`, `LastIndexFunc`, `TrimFunc`, `TrimLeftFunc`, `TrimRightFunc`, `FieldsFunc`, `Map`, `Fields` |
| `strconv` | `Atoi`, `Itoa`, `ParseInt`, `ParseUint`, `FormatInt` and `FormatUint` in a base from 2 to 36, `AppendInt`, `AppendUint`, `AppendFloat`, `AppendFloat32`, `AppendBool` and `AppendQuote` writing into a `mut []byte`, `ParseFloat`, `ParseFloat32`, `FormatFloat` and `FormatFloat32` with a precision, `ParseBool`, `FormatBool`, `Quote`, `Unquote`, and `Error` with `Func`, `Text`, `Msg` and `Kind()`, `Syntax`, `Range` or `Base`, which is `Clone` so that a program's error may hold one and give it through `Source` (chapter 17) |
| `sort` | `Sort` and `Search` over any `Ord` element, `SortBy` and `SearchBy` with an order of the program's own, `IsSorted` |
| `slices` | Functions over a slice of any element: `IndexBy`, `ContainsBy`, `Min`, `Max`, `Equal`, `Retain`, `Dedup`, `Fill`, `Concat`, `Repeat`, and the walks `Chunks` and `Windows` with `EachChunk` for changing pieces; chapter 9 |
| `maps` | `Keys` and `Values`, walks over a map's keys or values lending each in insertion order, `Extend` from an iterator of pairs and `FromIter`; chapter 9 |
| `heap` | `Heap<T: Ord>`, a priority queue: `New`, `From` to build one from a slice in linear time, `Push`, `Pop` returning the least element first or `None`, `Peek`, `PeekMut` lending the least element for changing and sifting it back when the borrow ends, `Len`, `IsEmpty`, `Clear`, `Extend` from an iterator, `Retain`, `Drain` handing every element out, and `IntoSorted`, the heap turned into a sorted slice in place. It is a binary heap over a slice, the layout and algorithm of Go's `container/heap` and Rust's `BinaryHeap`, with Rust's bottom-up `Pop`, so `Push` and `Pop` take O(log n) comparisons; a type that wants the greatest first gives itself a `Cmp` that says so. Elements that compare `Equal` come out in no set order (`examples/graph/graph.snello`); `Reverse<T>` holds a value and orders it the other way round, so a `Heap<Reverse<T>>` gives the greatest first: `heap.Reverse<int>{V: 3}`, read back as `.V` |
| `time` | `Duration` with the constants `Nanosecond` to `Hour`, its readings, `String`, `Round`, `Truncate` and `Abs`, and `ParseDuration` reading what `String` writes; `Time` with `Add`, `Sub`, `Before`, `After`, `IsZero`, `Unix`, `UnixNano` and `String`, `Now`, `Unix`, `Since`, `Sleep`, and `After` and `Tick` as entries in the runtime's timing wheels: a `Tick` keeps to its period and drops the ticks a slow receiver misses, and a `Tick` of zero or less never ticks. The calendar, in UTC: `Date(year, month, day, hour, min, sec, nsec)` gives a `Time?`, `None` for a day that does not exist, such as 30 February; `Year`, `Month`, `Day`, `Hour`, `Minute`, `Second`, `Nanosecond`, `Weekday` and `YearDay` read it back, `Month` and `Weekday` being enums, `January` to `December` and `Monday` to `Sunday`; `AddDate` adds years, months and days and keeps to the last day of a shorter month, 31 January and a month on being 28 or 29 February, as Java's and Rust's calendars do and Go's does not; `Truncate` and `Round` on a `Time` count from year 1. `Format` and `Parse` take a layout of strftime directives, `%Y-%m-%d %H:%M:%S`, which the compiler checks as it checks a `fmt` format, so a layout is a literal or a constant and a mistake in it is a compile error; the layouts `RFC3339`, `RFC3339Nano`, `DateTime`, `DateOnly`, `TimeOnly` and `Kitchen` are constants, and `Parse` is strict, giving a `ParseError` that says what was wrong and where. `Timer` and `Ticker` are values with `Stop` and `Reset`, dropped stopped: `Stop` reports whether the time was still to come or had not been received, and after it nothing is received, as in Go since 1.23. A `Time` reaches far past any date a program meets, and one from `Now` carries the monotonic clock's reading, so `Since` and `Sub` between two `Now`s are not moved by the system setting its clock; `Sub` gives the longest `Duration` when the span is longer, and `Unix` rounds down, all as in Go (`compiler/internal/backendtest/testdata/clocks.snello`) |
| `arena` | `Arena<T>` with `Insert`, `Get`, `GetMut`, `Remove`, `Len` and `Iter`, `Index<T>`, `New`; chapter 13 |
| `rc` | `Rc<T>` with `Get`, `GetMut`, `Clone`, `Downgrade`, `StrongCount`, `WeakCount` and `TryUnwrap`, which takes the value out of the only `Rc` on it and gives the `Rc` back otherwise, `Weak<T>` with `Upgrade` and `Clone`, `New` |
| `deque` | `Deque<T>`, a double-ended queue: `PushBack` and `PopFront` make a queue, `PushBack` and `PopBack` a stack, `PushFront`, `Front`, `Back`, `Get`, `GetMut`, `Insert` and `Remove` in the middle, `Rotate`, `Truncate`, `Retain`, `Extend`, `Len`, `IsEmpty`, `Cap`, `Clear`, `Iter`, `IterMut`; `New`, `WithCapacity`, and the functions `Contains` and `Index`. A ring over one buffer, each end constant time and a push amortized, the middle a move of the shorter side; it prints as `deque[a b c]`; chapter 9 |
| `set` | `Set<T>` of values that are `Eq` and `Hash`: `Insert` reports whether the value was new, `Contains`, `Remove` reports whether it was there, `Len`, `IsEmpty`, `Clear`, `Iter` in insertion order, `Extend`, `Retain`, and the algebra in place by a set used up, `Union`, `Intersection`, `Difference`, `SymmetricDifference`, with `IsSubset`, `IsSuperset`, `IsDisjoint`; `New`, `From`, `FromIter`, and the function `Clone`. A map of the values to nothing; it prints as `set[a b c]`; chapter 9 |
| `btree` | `Map<K, V>` and `Set<T>` with keys that are `Ord`, kept in order: `Insert` returning the value replaced, `Get`, `GetMut`, `Contains`, `Remove`, `First`, `Last`, `PopFirst`, `PopLast`, `Len`, `IsEmpty`, `Clear`, `Iter` in key order, `Range(from, to)` and `From(key)`; `New`, `NewSet`. A B-tree whose node is one block of up to fifteen keys, each operation `O(log n)` comparisons touching one block a level, one comparison a node for keys arriving in order, and a walk `O(1)` an entry; they print as `map[a:1 b:2]` and `set[1 2]`; chapter 9 |
| `net` | `Listen` on an address and a port, `Listener` with `Port`, `Addr`, `Accept` and `SetDeadline`, `Dial` and `DialTimeout`, `LookupHost`, `Conn` with `Read`, `Write`, `WriteString`, `Close`, `LocalAddr`, `RemoteAddr` and Go's deadlines, `SetDeadline`, `SetReadDeadline` and `SetWriteDeadline`, an `io.Reader` and `io.Writer`; an operation that would block parks the task, so a task per connection costs no thread. A host is an IPv4 address, an IPv6 one or a name, looked up through the system's resolver while the task parks; addresses print as Go's, `[::1]:8080`. A failure reads as Go's, `dial tcp 127.0.0.1:1: connect: connection refused`, and its `Kind` is `Refused`, `Reset`, `TimedOut` or, for a name with no address, `NotExist`; an empty host is every address to `Listen` and this machine to `Dial` |
| `os/exec` | `Command`, `Cmd` with the fields `Path`, `Args`, `Dir`, `Env`, `Stdin`, `Stdout` and `Stderr`, each stream `Inherit`, `Piped` or `Null`, and `Start`, `Run` and `Output`; `Child` with `Stdin`, `Stdout` and `Stderr`, the `Pipe` of each stream piped, `Pid`, `Wait`, `Kill`, `Terminate` and `Detach`, a child dropped before `Wait` killed and collected; `Pipe`, an `io.Reader` and `io.Writer`; `Status` with `Success`, `Code` and `Signal`; `Output`; `LookPath`; chapter 36 |
| `os/signal` | `Signal`, `Interrupt` and `Terminate`, and `Notify`, a channel the signals asked for arrive on, one slot deep; a signal no channel asked for cancels the program as a deadline cancels a function, and ends it by the signal once `main` returns; chapter 36 |
| `bufio` | `Writer` with `Write`, `WriteString`, `WriteByte`, `WriteRune`, `Flush`, `Buffered`, `Available`, `Size`, `Reset` and `Get`, `Reader` with `Read`, `ReadByte`, `ReadRune`, `UnreadRune`, `UnreadByte`, `Peek`, `ReadString`, `ReadBytes`, `ReadSlice`, `Discard`, `Buffered`, `Size`, `Reset` and `Get`, `Scanner` with `Scan`, `Bytes`, `Text`, `Err` and `Buffer`, `Split` and the split functions `ScanLines`, `ScanWords`, `ScanRunes` and `ScanBytes`, and `MaxScanTokenSize`; `NewWriter`, `NewWriterSize`, `NewReader`, `NewScanner` for lines, `Words` for words and `NewScannerSplit` for a split function's tokens |
| `bytes` | `Buffer`, a growable `io.Writer` and `io.Reader` and a `fmt.Stringer`, with `Write`, `WriteString`, `WriteByte`, `WriteRune`, `Grow`, `Cap`, `Available`, `Read`, `ReadByte`, `ReadRune`, `UnreadByte`, `UnreadRune`, `ReadBytes`, `ReadString`, `Next`, `Bytes`, `String`, `Len`, `Truncate` and `Reset`; `NewBuffer`, `NewBufferString` |
| `unicode` | Every class by general category, `IsLetter`, `IsTitle`, `IsMark`, `IsNumber`, `IsDigit`, `IsPunct`, `IsSymbol`, `IsControl`, `IsGraphic`, `IsPrint`, and `IsSpace`; the derived properties `IsUpper`, `IsLower`, `IsAlphabetic`, `IsIDStart`, `IsIDContinue` and `IsEmoji`; `Category`, `Script`, `ScriptCode` and `InScript`; `DigitValue` and `NumericValue`; `ToUpper`, `ToLower`, `ToTitle` and `CaseFold`; `MaxRune` and `Version`; over Unicode 18's own tables (chapter 19) |
| `unicode/utf8` | `RuneLen`, `ValidRune`, `AppendRune`, `DecodeRune` and `DecodeRuneInString`, `DecodeLastRune` and `DecodeLastRuneInString`, `Valid` and `ValidString`, `RuneCount` and `RuneCountInString`, `FullRune` and `FullRuneInString`, `RuneStart`, `RuneError`, `RuneSelf`, `UTFMax` and `MaxRune` (chapter 19) |
| `unicode/utf16` | `Encode`, `Decode`, `AppendRune`, `EncodeRune`, `DecodeRune`, `RuneLen` and `IsSurrogate`; `EncodeBytes` and `DecodeBytes` with `Order`, `BigEndian` or `LittleEndian`, and the byte-order mark (chapter 19) |
| `unicode/norm` | `Form`, `NFC`, `NFD`, `NFKC` and `NFKD`, `String` and `IsNormalString` (chapter 19) |
| `unicode/segment` | `Graphemes`, `Words` and `Sentences`, by annex 29's rules; `Kind`, `Count` and `Next`, for counting and walking without a slice; `IsWord` (chapter 19) |

Every package the library's design names is written now but `regexp`; `sync` is chapter 10's and `task` chapter 28's, since they are about tasks. A range over an arena lent is `range ref a`, through its `Iter`, and every collection's iterator is an `iter.Iterator` with the adapters of chapter 31.

## io and os

Every `os` function that can fail returns a `Result` whose error is an `io.Error`: the operation that failed, the path or stream it was on, and the system's reason. It prints as one line, `open /nonexistent: no such file or directory`, because a type implementing the `Error` trait prints as its `Error()` message wherever a value is printed, inside an `Err(...)` as well. A program that must tell one failure from another asks `e.Kind()`, which is `NotExist`, `Permission`, `Exists`, `Other`, or for a connection `Refused`, `Reset` or `TimedOut`. A program's own reader, writer or parser reports its failures the same way, with `io.NewError("parse", "config.toml", "unexpected end", io.Other)`; an error on no path prints without one, `decode: bad header`, and one with no operation is its message alone.

```go
func copy(src ref string, dst ref string) Result<i64, io.Error> {
	in := os.Open(src)?
	out := os.Create(dst)?
	n := io.Copy(mut out, mut in)?
	out.Close()?
	in.Close()?
	return Ok(n)
}
```

An `os.File` implements `Drop`: a file that goes out of scope is closed, on every path out of the function. `Close` consumes the file and reports the failure, which `Drop` cannot, so a program that cares about the error calls `Close` and one that does not lets the file go. The three standard streams are files too, open when the program starts, and stay open for its life: `os.Stdout().WriteString("direct\n")`. Nothing is held back on them: what `fmt` prints and what is written to `os.Stdout` and `os.Stderr` go out at once and in order, a prompt printed without a newline shows before the program reads its answer, and a write that fails says so at the write. `fmt.Println` builds its whole line and writes it once, so two tasks' lines never interleave. A program that writes much in small pieces wraps the stream in a `bufio.Writer`. On a Windows console the streams are read and written as the console's own UTF-16, so a program's text shows as written whatever the console's code page, and a line that starts with Ctrl-Z ends the input, as Ctrl-D does on a terminal elsewhere. `os.WriteString(path, s)` writes a whole file as `ReadToString` reads one; `os.Remove` removes one file or empty directory, `os.RemoveAll` a whole tree, naming the entry it failed on when it fails; `os.MkdirTemp(dir, "build-*")` puts a random number where the pattern's last `*` is, and when `dir` itself is missing reports its stat, `stat /tmp/gone: no such file or directory`, as Go does. `compiler/internal/backendtest/testdata/streams.snello` and `files.snello` show these.

`io.Reader` and `io.Writer` are traits with one method each, `Read(buf mut []byte)` and `Write(buf ref []byte)`, and `os.File` implements both, and `io.Seeker` too; a program's own types may too, and then `io.Copy` and `fmt.Fprintln` work on them. `io.Copy` is a generic function over the two traits, `Copy<W: Writer, R: Reader>(dst mut W, src mut R)`, so a copy between two files is one copy of the function, with the reads and writes called directly. A writer that takes fewer bytes than it was given is asked again for the rest.

`io.ReadAll(mut r)` reads a reader to its end and returns every byte, and `io.ReadFull(mut r, mut buf)` reads exactly `len(buf)` bytes, asking `Read` as often as it takes, which a decoder needs for a field of a fixed size. `ReadFull` returns `0` when the input ends before any byte, as `Read` does at the end, and an error of kind `io.UnexpectedEOF` when it ends partway, since the field is not all there: a clean end and a cut record are told apart, as Go's `ReadFull` tells `io.EOF` from `io.ErrUnexpectedEOF`.

```go
field := make([]byte, 3)
for io.ReadFull(mut r, mut field)? == 3 {      // 0 at a clean end; a cut record is an error
	name := make([]byte, int(field[2]))
	io.ReadFull(mut r, mut name)?
}
```

`io.Discard` is a writer that keeps nothing, for output a program must write and does not want. It is a type with nothing in it, so its zero value is ready, `var sink io.Discard`, and a struct field or a function's result can be one. It is not a package variable, as Go's is, since a package variable is never lent `mut`.

`io.CopyN(mut dst, mut src, n)` copies `n` bytes and no more, and reports a source that ends first as an error of kind `UnexpectedEOF` whose `Written()` is the count it managed. `io.WriteString(mut w, s)` writes a string to any writer with nothing copied: `s.Bytes()` lends the string's bytes as a `ref []byte`, the view a writer reads, where `[]byte(s)` would copy them. `io.LimitReader(mut r, n)` is a reader that ends after `n` bytes and borrows `r`, which reads on from the limit once the limited reader is gone, so a record is read out of a stream through `ReadAll` or a decoder; `io.ChainReader(a, b)` reads two readers it takes as one stream, the first to its end, then the second, and a third is a chain of a chain.

```go
head := io.ReadAll(mut io.LimitReader(mut f, 16))?       // the first 16 bytes; f reads on from byte 16
io.WriteString(mut out, "HTTP/1.1 200 OK\r\n")?       // no copy of the literal
both := io.ChainReader(strings.NewReader(header), body)  // body, an os.File, is taken
```

`f.ReadAt(mut buf, off)` and `f.WriteAt(ref buf, off)` read and write at an offset from the start and leave the file's position where it was, so two readers share one file and a record is read by its number; `ReadAt` returns fewer bytes than asked only at the end and none past it, and `WriteAt` past the end leaves a gap of zeros. They are `io.ReaderAt` and `io.WriterAt`, which `strings.Reader` implements for reading too.

`f.Seek(pos)` moves a file's position and returns the new one, counted from the start. Where to is an `io.SeekFrom`: `io.Start(n)` from the start, `io.Current(n)` from where the file is and `io.End(n)` from its end, the last two signed. This is Rust's shape rather than Go's `Seek(offset, whence)`, whose `whence` is an `int` that can hold a value meaning nothing; here a position before the start cannot be written, and there is no fourth way to count. Moving past the end is allowed, as the system allows it; a pipe or a terminal has no position, and seeking one fails.

```go
at := f.Seek(io.Start(33))?           // the third record
rest := io.ReadAll(mut f)?
size := f.Seek(io.End(0))?
```

### Opening a file with flags

`os.Open` reads and `os.Create` makes or empties. Everything else is `os.OpenFile(path, flag, perm)`, with Go's flags: one of `os.O_RDONLY`, `os.O_WRONLY` and `os.O_RDWR`, and any of `os.O_APPEND`, `os.O_CREATE`, `os.O_EXCL`, `os.O_SYNC` and `os.O_TRUNC` added with `|`. `perm` is the permissions of a file the call makes, before the umask, written in octal as the system writes them. Windows keeps no such permissions and has no umask: a file made without the owner's write bit is read-only, and the rest of `perm` is not kept.

```go
func log(path ref string, line ref string) Result<(), io.Error> {
	f := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)?   // made when missing, every write at the end
	f.WriteString(line)?
	return f.Close()
}
```

`os.OpenOptions` says the same with named settings, each a field with a default (chapter 23): `Read` is `true`, `Perm` is `0o666`, and the rest are `false`. `Append` implies `Write`. `Create`, `Truncate` and `Exclusive` need `Write` or `Append`, and `Truncate` cannot go with `Append`, so a file opened for reading alone is never made or emptied; any other combination is an invalid argument.

```go
f := os.OpenOptions{Read: false, Append: true, Create: true, Perm: 0o600}.Open(path)?   // the log above
```

`O_CREATE|O_EXCL` fails with an error of kind `io.Exists` when the file is there, which is how a program takes a lock file or refuses to overwrite. The flags' numbers are Snello's own, the same on every system, where Go's are the system's and differ between Linux and macOS; a flag the package does not name is an invalid argument. `os.ReadFile(path)` reads a whole file as bytes, into one block of the size the file reports, and `os.WriteFile(path, data, perm)` writes one, beside `ReadToString` and `WriteString` for text.

### What the system says of a file

`os.Stat(path)` returns a `FileInfo`: `Name()`, the last element of the path, `Size()` in bytes, `Mode()`, `ModTime()`, a `time.Time`, and `IsDir()`. `Stat` follows a symbolic link and describes the file it leads to; `os.Lstat` describes the link itself. A `FileInfo` is a struct, not Go's interface, since there is one kind of it.

`Mode()` is an `os.FileMode`, with Go's bits: the nine permission bits as the system writes them, and a bit for each kind of file that is not a regular one, `os.ModeDir`, `os.ModeSymlink`, `os.ModeNamedPipe`, `os.ModeSocket`, `os.ModeDevice`, `os.ModeCharDevice`, and `os.ModeSetuid`, `os.ModeSetgid` and `os.ModeSticky`. `m.IsDir()`, `m.IsRegular()`, `m.Perm()` and `m.Type()` read it, and it prints as `ls` prints a mode. On Windows the nine bits are made from the file's read-only flag, `0444` for a read-only file, `0666` for any other, and `0777` for a directory, `0555` for a read-only one, so the example below prints `-rw-rw-rw-` there:

```go
fi := os.Stat("notes.txt")?
fmt.Println(fi.Name(), fi.Size(), fi.Mode())      // notes.txt 5 -rw-r--r--
if fi.Mode().Perm() & 0o077 != 0 {
	fmt.Println("others can read it")
}
```

### Directories

`os.ReadDir(path)` returns what a directory holds as a slice of `DirEntry`, sorted by name, without `.` and `..`. An entry has `Name()`, `IsDir()` and `Type()`, the bits of its kind, which reading the directory gives without asking the system about each file; `os.Stat` of the name says the rest. `os.Mkdir(path, perm)` makes one directory, whose parent must exist, and `os.MkdirAll(path, perm)` makes it and every parent it lacks, and is no failure when it is there already. `os.Rename(from, to)` renames or moves a file or a directory and replaces a file `to` names; a `to` that is a directory is refused as `file exists`, as Go refuses it.

```go
for _, e := range ref os.ReadDir(dir)? {
	if e.IsDir() {
		fmt.Println(e.Name() + "/")
	}
}
```

`os.Getwd()` returns the current directory and `os.Chdir(path)` changes it, for the whole program, every task of it, as the system has one. `Getwd` is Go's: the `PWD` of the environment when it is an absolute path naming the current directory, which is the path the user came by, and what the system says otherwise.

Every error is worded as Go's is, so a program's messages read the same in both: `mkdir /a/b: no such file or directory`, `open /tmp/x: not a directory` for a `ReadDir` of a file, `rename old new: no such file or directory`.

### The environment

`os.Getenv(key)` returns a variable's value, and an empty string when it is not set. `os.LookupEnv(key)` returns a `string?` that tells the two apart: `None` when the variable is not set, `Some("")` when it is set to nothing, where Go returns a string and a `bool`.

```go
root := os.LookupEnv("BACKUP_ROOT") ?? "/backup"
```

On Windows a variable's name is matched with no regard to its case, `Path` and `PATH` being one variable, as the system matches it.

`os.Setenv(key, value)` sets a variable and `os.Unsetenv(key)` removes one; `os.Environ()` returns them all, each as `KEY=value`. `Setenv` refuses an empty key, a key holding `=` and a zero byte in either, with Go's error, `setenv: invalid argument`.

The environment a program reads is a copy the runtime makes, the first time it is asked, of the one the program was started with, kept under a lock with an index by key, as Go keeps its own. Any task may read it while another sets a variable. The variables the program started with lie in one block that lives as long as the program, and a read lends a string from it with nothing copied, as a string literal and an argument of the command line are lent; a variable the program set owns its bytes, which a later `Setenv` may free, so a read of it returns a copy. `Setenv` changes that copy and never the C library's environment: the C library's `setenv` moves memory another thread's `getenv` may be reading, which is why Rust made its `set_var` unsafe. So a C library bound to the program (chapter 14's last section) reads the environment the program was started with.

`os.TempDir()` is the directory for temporary files: `TMPDIR`, or `/tmp`, on Linux and macOS, and on Windows the system's, from `TMP`, `TEMP` or the user's profile. `os.Getpid()` is the number of the process, and `os.Hostname()` the machine's name.

### Links, times, sizes and temporary files

A file's permissions, times and size are set by path: `os.Chmod(ref path, 0o755)` sets the permission bits, and the setuid, setgid and sticky bits where the system keeps them; `os.Chtimes(ref path, None, Some(time.Now()))` sets the time last changed and leaves the time last read as it is, each time an option so that a program sets one without reading the other first; `os.Truncate(ref path, 0)` empties a file, and a size past the end grows it with zero bytes. `os.Link(ref old, ref new)` makes a second name for a file, which lives while either name does, and `os.Symlink("current.log", ref link)` a symbolic link holding a path as written, relative to the link's own directory when relative; `os.Readlink(ref link)` reads that text back, `Lstat` sees the link and `Stat` what it points at. `os.CreateTemp("", "upload-*.bin")` makes and opens a new file under the system's temporary directory, 0600, its name the pattern with a random number for its `*`; the caller removes it when done, `defer os.Remove(f.Name())` with the name taken first. An open `File` answers `Stat`, what the system says of it now, its name the last element of the path it was opened by, and `Truncate`, which does not move the position of the next read or write.

On Windows, which keeps no permissions, `Chmod` sets or clears the read-only flag from the owner's write bit; a symbolic link to a directory is made as a directory link, which takes the target to exist, and making a link takes the right developer mode gives; `Readlink` reads a link or a junction. Every function reports as the rest of the package does: `chmod /x: no such file or directory`, `link OLD NEW: file exists`, `readlink /x: invalid argument` for a file that is no link.

`os.Abs(ref path)` is the path made absolute against the current directory and cleaned, and `os.EvalSymlinks(ref path)` is where the file system arrives when it reads the path, every link followed, element by element, as a path a program shows a user or compares with another; a chain of more than 255 links is an error, as a loop would be.

### The program and its user

`os.Executable()` is the absolute path of the running program's file, what the system says started it, so a program finds the files beside itself with `filepath.Dir`; the system is asked once, and the string is lent from a block kept for the program's life, as `Getenv`'s are. `os.UserHomeDir()` is the home, `HOME` or `USERPROFILE`; `os.UserConfigDir()` and `os.UserCacheDir()` are where a program keeps its configuration and its cache, under a directory named for it: `XDG_CONFIG_HOME` and `XDG_CACHE_HOME` on Linux, with `.config` and `.cache` under the home as the defaults, `Library/Application Support` and `Library/Caches` on macOS, `AppData` and `LocalAppData` on Windows. A home not defined is an error, and so is a relative `$XDG_CONFIG_HOME`; nothing is made or checked to exist. `os.Getppid()` is the parent's process id, and `os.Getuid()` and `os.Getgid()` the user's and the group's, `int?` that is `None` on Windows, which has no such ids.

## bytes

`bytes.Buffer` is a run of bytes written at its end and read from its front: what an encoder writes into and a decoder reads from. It is an `io.Writer`, an `io.Reader` and a `fmt.Stringer`, so `fmt.Fprintf` writes into it, `io.Copy` and `io.ReadAll` read from it, and `fmt.Println` prints what it holds. Its zero value is ready, `var b bytes.Buffer`, and `NewBuffer(b)` takes a slice to read, `NewBufferString(s)` a copy of a string.

The writing half is `strings.Builder`'s: `WriteString`, `WriteByte`, `WriteRune` and `Grow`, which cannot fail and return nothing, and `Write`, which is `io.Writer`'s method and so returns a `Result`. `Cap()` is the capacity of the slice under it and `Available()` the room left after the bytes written, read or not, so a writer that knows what comes can `Grow` once. The reading half is `bufio.Reader`'s, without the errors a Buffer cannot have: `ReadByte` gives a `byte?`, `ReadRune` a `(rune, int)?`, `ReadBytes` and `ReadString` the bytes up to a delimiter, `None` once every byte was read, and `UnreadByte` and `UnreadRune` put the last back, when the last call was the read: a write or a `Grow` between them ends that, and they return `false`. `Next(n)` reads `n` bytes and lends them, and `Bytes()` lends what is left, each until the Buffer is next asked anything, which the compiler holds a program to: Go's documentation says those slices stop being valid at the next change, and here using one after it is a compile error. `Truncate(n)` keeps the first `n` bytes not read yet, as a slice's `Truncate` does, where Go's panics for an `n` out of range.

```go
var b bytes.Buffer
b.WriteString("REC1")
b.WriteByte(1)
fmt.Fprintf(mut b, "%d", 42)
fmt.Println(b.Len(), b.ReadByte())         // 7 Some(82)
```

The Buffer is Go's: one slice, and an index into it where reading has got to. All of it is dropped once everything is read. When the slice is full, the bytes not read yet move to its start only if they fill at most half of it, and otherwise the slice grows, which is Go's rule: a move of some bytes always makes room for as many more, so a queue with a long backlog does not move the backlog on every write. Ten million writes of eight bytes, each followed by a read of seven, take 0.02 s and peak at 58 MB, against 0.06 s and 84 MB for Go's.

Go's `bytes` package also has searches and comparisons on `[]byte` as functions; in Snello they are methods of the slice, `b.Equal(o)` and `b.Find(sub)` (chapter 9), so the package has only the Buffer. Go's `ReadFrom` and `WriteTo` are left out: they exist so that Go's `io.Copy` can find a faster path by asking an interface at run time, which Snello's `io.Copy`, compiled for the two types it is given, has no counterpart for.

## path

`path` works on paths as strings: it asks the system nothing, so it serves a path in a URL as well as a file's. Its functions are Go's, with Go's results.

```go
path.Clean("a//b/./c/../d/")        // "a/b/d": the shortest path naming the same place
path.Join("/usr/lib", "../bin")     // "/usr/bin": joined with a slash, then cleaned
path.Dir("/usr/lib/snello")         // "/usr/lib"
path.Base("/usr/lib/snello")        // "snello"
path.Ext("notes.tar.gz")            // ".gz"
dir, file := path.Split("a/b/c.txt") // "a/b/" and "c.txt"
path.IsAbs("/usr")                  // true
path.Match("*.txt", "notes.txt")    // Ok(true): the shell's patterns, * and ? stopping at a slash, [a-z] a class
```

`filepath` is the same for the system's own paths, a backslash on Windows, and adds `Match` with the system's separator, `SplitList` for a list such as `PATH`, `ToSlash` and `FromSlash` for a path that crosses systems, and `IsLocal`, which says whether a name stays under the current directory, the check a program makes before joining a name it was given to a directory of its own. All of them read strings and ask the system nothing; what asks the system of a path is `os`'s: `os.Abs` makes a path absolute against the current directory, `os.EvalSymlinks` follows every link in it, `os.WalkDir` walks a tree, and `os.Glob` lists the files fitting a pattern, an element at a time:

```go
for _, name := range ref os.Glob("logs/*.log")? {
	os.Remove(ref name)?
}

os.WalkDir(ref root, func(path ref string, found Result<ref os.DirEntry, io.Error>) os.Walk {
	match found {
		Ok(e) => fmt.Println(path, e.IsDir()), // the entry, as its directory listed it
		Err(e) => fmt.Println("unreadable:", e), // the error that stopped a directory from being read
	}

	return os.Continue // or os.SkipDir, os.SkipAll, os.Stop(err)
})?
```

`WalkDir` gives the directory before what it holds, the entries in the order of their names, each directory read once, and follows no link; its function answers with a `Walk`: `Continue`, `SkipDir` for the directory just given or, after a file, the rest of its directory, `SkipAll`, or `Stop` with an error, which `WalkDir` returns.

`Clean` applies four rules until none applies: several slashes become one, an element that is a single dot is dropped, an element that is two dots is dropped with the element before it, and two dots at the start of a path that starts with a slash are dropped. So a path a user typed that climbs out of where it started shows it after `Clean`, by starting with two dots, which `examples/paths/paths.snello` uses to refuse one.

`Join` takes two paths, where Go's takes any number; three are joined two at a time, `path.Join(ref path.Join(a, b), c)`. An empty one is left out, and the result is cleaned.

`Base`, `Ext` and `Split` lend parts of the path they are given: nothing is copied, and the borrow rules keep the path alive while the part is used. `Clean`, `Join` and `Dir` return a new string. A path that is clean already, which most are, is checked in one pass and copied; one that is not is rewritten an element at a time.

`path/filepath` is the same seven functions for the paths of files, with the system's separator: on Linux and macOS a slash, where the two packages agree, and on Windows a backslash, `filepath.Separator`. On Windows `filepath` takes a slash as a separator too, as the system does, writes a backslash wherever it cleans or joins, and keeps a path's volume in front, a drive, `C:`, a share, `\\server\share`, or a device's path, `\\?\C:`, which `filepath.VolumeName` gives and which `Dir` and `Clean` never take away; `filepath.IsSeparator(c)` says whether a byte is a separator. A program that means a file's path says `filepath`, and one that means a path in a URL says `path`, whose separator is a slash everywhere.

## math

`math` works over `f64`, as `Pi` is one and every function takes and returns one; a program with another float type converts at the call. Chapter 20 has the whole package, with `math/bits` and `math/rand`; this section is the start of it.

```go
func (c ref Circle) Area() f64      { return math.Pi * c.r * c.r }
func (c ref Circle) Perimeter() f64 { return 2 * math.Pi * c.r }
```

```go
fmt.Println(math.Sqrt(16), math.Abs(-3.5), math.Min(2, 7), math.Max(2, 7))   // 4 3.5 2 7
fmt.Printf("%.2f %.0f %f\n", math.Pi, math.Pi, 1.5)                        // 3.14 3 1.500000
```

The literals `2` and `7` take the type the parameters ask for, as chapter 3 says, so `math.Min(2, 7)` needs no `2.0`. The edges are Go's: `Abs(-0)` is `+0`; `Min` answers `-Inf` when either value is, then `NaN` when either is, and takes `-0` as the smaller zero, `Max` the same with `+Inf` and `+0`. The predeclared `min` and `max` follow Go's specification instead, where `NaN` wins over everything:

```go
fmt.Println(math.Min(nan, 1), math.Min(1, nan), math.Max(nan, 1), math.Min(-inf, nan), math.Max(inf, nan))
// NaN NaN NaN -Inf +Inf
fmt.Println(min(nan, 1.0), min(1.0, nan), max(nan, 1.0), max(1.0, nan), min(-inf, nan))
// NaN NaN NaN NaN NaN
```

## strings and strconv

What a string can do on its own is a method of the string, chapter 9: `s.Len()`, `s.Fields()`, `s.ToLower()`. The `strings` package has what works on more than one string or builds a new one piece by piece, and the same transformations as functions, for a call that reads better that way or a function value to pass along. A `Builder` copies each string it is given in one piece, and `Repeat` and `Join` work out the length of their result and allocate it once. `Repeat` gives a `string?`: `None` for a negative count, or one whose result an `int` could not count, so the caller decides, `strings.Repeat(s, n) ?? ""`, where Go stops the program. A search for a string, `Contains`, `Index`, `LastIndex`, `Count`, `Replace`, `Split`, `SplitN` or `SplitOnce`, takes time in proportion to the text and the string sought, however close that string comes to matching everywhere: a fast filter on its first two bytes finds the candidates, and the Two-Way search glibc and Rust use takes over when they keep failing late, where Go's `Index` can take a second on 20 MB.

```go
var b strings.Builder
b.WriteString("tea")
b.WriteByte('k')
fmt.Println(b.String(), b.Len())                          // snello 4
fmt.Println(strings.Repeat("ab", 3) ?? "", strings.Join(ref parts, ", "))   // ababab x, y, z
```

A `Builder` accumulates bytes; its zero value is ready to use, `String()` gives the text so far as a new string, `Reset()` empties it, and `Grow(n)` makes room for `n` more bytes in at most one allocation, for a builder whose final length is known; a count of zero or less, or one too large to add, does nothing. `strings.NewReader(s)` gives a string to whatever reads bytes, `bufio` or `io.Copy`, as an `io.Reader`; it owns the string, so that a `bufio.Scanner` can hold it, which a borrow could not, and a literal moves in with nothing copied. Each `Read` copies what fits, and a read at the end gives zero; `ReadByte` and `ReadRune` give one at a time, as `byte?` and `(rune, int)?`, `None` at the end, since reading a string cannot fail, `UnreadByte` and `UnreadRune` step back over the last one read, and `Seek` moves to a position from the start, the current one or the end, as `io.Seeker` says. `Join` takes a borrowed slice of strings and a separator. A `Builder` is an `io.Writer`, so `fmt.Fprintf(mut b, "%d", n)` writes into it and `io.Copy(mut b, mut r)` fills it, each byte appended once. A `strings.Replacer` makes several replacements in one pass, chapter 19.

`strconv` reads numbers, bools and quoted strings from text and writes them back, as a new string or, by the `Append` functions, after the bytes of a `mut []byte`, so that a line of numbers is built with no string between: `strconv.AppendInt(mut line, n, 10)` writes what `FormatInt(n, 10)` returns and reports `false`, writing nothing, for a base outside 2 to 36; `AppendFloat(mut line, f, 2)`, `AppendBool` and `AppendQuote` write what their `Format` functions and `Quote` return. Reading can fail, so every function that reads returns a `Result` whose error is a `strconv.Error`, with the function, the text and the reason, printing as `strconv.Atoi: parsing "4x": invalid syntax`. Writing cannot fail, and no function of the package panics on what it is given.

```go
fmt.Println(strconv.Atoi("42"), strconv.Atoi("4x"))
// Ok(42) Err("strconv.Atoi: parsing \"4x\": invalid syntax")
match strconv.Atoi("x") {
	Ok(n) => fmt.Println(n),
	Err(e) => fmt.Println(e.Func, e.Text, e.Msg),            // Atoi x invalid syntax
}
```

An error's `Kind()` says which failure it is, as Go's `ErrSyntax` and `ErrRange` do, so a program tells them apart without reading the message: `strconv.Syntax` for text that is not of the kind asked for, `strconv.Range` for a number the type does not hold, and `strconv.Base` for a base that is none. A range is a number's: text that is no number is a syntax error however large the digits it starts with, so `Atoi("99999999999999999999x")` is `Syntax`, where Go and Rust report the range as soon as the digits pass it. A program that clamps on `Range` therefore never clamps on text that was no number.

**Integers.** `Atoi` and `Itoa` are base ten. `ParseInt(s, base)` and `ParseUint(s, base)` read an `int` and a `uint` in a base from 2 to 36, the letters `a` to `z` in either case standing for ten to thirty-five. A base of 0 reads the base from the text, as an integer is written in a program: `0x` for sixteen, `0o` or a leading `0` for eight, `0b` for two, ten without one; and only then may an underscore stand between two digits or after the prefix. `FormatInt(n, base)` and `FormatUint(n, base)` write in a base, and return a `string?`: `None` for a base below 2 or above 36, where Go's `FormatInt` stops the program, so the caller decides, `strconv.FormatInt(n, base) ?? ""`. The base read from the text is for reading only, so `FormatInt(n, 0)` is `None`.

```go
fmt.Println(strconv.ParseInt("ff", 16), strconv.ParseInt("-0x_1F", 0), strconv.ParseInt("0755", 0))
// Ok(255) Ok(-31) Ok(493)
fmt.Println(strconv.ParseInt("12", 37), strconv.ParseUint("-1", 10))
// Err("strconv.ParseInt: parsing \"12\": invalid base 37") Err("strconv.ParseUint: parsing \"-1\": invalid syntax")
fmt.Println(strconv.FormatInt(-255, 16), strconv.FormatUint(255, 2), strconv.FormatInt(255, 1))
// Some("-ff") Some("11111111") None
```

A number in base sixteen, eight or two is more often printed with a verb, `%x`, `%o` and `%b` below, which take no base that could be wrong; `FormatInt` is for a base known only when the program runs.

**Floats.** `ParseFloat` reads what Go's `ParseFloat` reads, underscores between digits and hexadecimal floats with their `p` exponent included, `1_000.5` and `0x1p-2`, and refuses what Go refuses, `-nan` and `0x10`. The result is the `f64` nearest the number written, however many digits it has, a tie going to the even one; a number past the largest `f64` is a `Range` error, and one too small to hold rounds to zero, as a literal does. `ParseFloat32` reads an `f32` the same way, and is not `f32(ParseFloat(s))`: that rounds twice, to the nearest `f64` and then to the nearest `f32`, and the two roundings can land one `f32` away from the nearest.

```go
fmt.Println(strconv.ParseFloat32("1.00000017881393432617187499"))   // Ok(1.0000001), the nearest f32
fmt.Println(f32(strconv.ParseFloat("1.00000017881393432617187499").UnwrapOr(0)))   // 1.0000002, rounded twice
```

`FormatFloat(f, prec)` writes `f` with `prec` digits after the point, rounded to them, as `%.2f` does, for a precision known only when the program runs. A negative `prec` asks for the shortest text that reads back as the same number, as `fmt.Println` prints a float. Every digit written is exact, however many are asked for. An `f64` is a whole number times a power of two no smaller than 2⁻¹⁰⁷⁴, and 2⁻ᵏ written in decimal has exactly k digits after its point, so no `f64` has a digit that is not zero past the 1074th: `FormatFloat(5e-324, 1074)` is the smallest `f64` written out in full, 751 digits after 323 zeros, and a larger `prec` adds zeros that cost no arithmetic. `FormatFloat32` does the same for an `f32`, whose shortest text is the shortest that reads back as the same `f32`.

```go
fmt.Println(strconv.FormatFloat(2.5, 2), strconv.FormatFloat(1e21, 0), strconv.FormatFloat(1e21, -1))
// 2.50 1000000000000000000000 1e+21
fmt.Println(strconv.FormatFloat32(f32(0.1), -1), strconv.FormatFloat(f64(f32(0.1)), -1))
// 0.1 0.10000000149011612
```

**Bools and quoted strings.** `ParseBool` reads `1`, `t`, `T`, `true`, `TRUE` and `True` as true and `0`, `f`, `F`, `false`, `FALSE` and `False` as false, as Go's does, and `FormatBool` writes `true` or `false`. `Quote` writes a string as a literal in double quotes, as `%q` does, and `Unquote` reads a literal back: a string in double quotes with its escapes, a string in back quotes taken as it is, or one character in single quotes, given as a string. The whole text must be the literal.

```go
fmt.Println(strconv.Quote("a\tb"), strconv.Unquote("\"a\\tb\""), strconv.Unquote("'x'"), strconv.Unquote("\"open"))
// "a\tb" Ok("a\tb") Ok("x") Err("strconv.Unquote: parsing \"\\\"open\": invalid syntax")
```

*For maintainers.* The integer and bool functions are written in Snello, `ParseUint` after Go's. The float reader is Snello, `std/strconv/float.snello`, over the exact decimal of `std/strconv/decimal.snello` and the table of powers of ten in `std/strconv/pow10.snello`, a package array of constants `runtime/mkpow10.go` writes; `Quote` is the `quoteString` the compiler calls for `%q`, and `Unquote` is Snello too. A float is read as Go 1.27 reads one: the digits into an integer of at most nineteen and a power of ten; a number both of whose parts a float holds exactly by one multiplication or division; any other by unrounded scaling, one 128-bit multiplication by the power of ten from the table floats are printed with; and a number of more digits than nineteen, when the digits left out could change the rounding, by exact decimal arithmetic. Nothing is allocated and nothing is asked of the C library, whose `strtod` reads by the program's locale: a C library a program binds may set the locale to one that writes a comma for the point, and `ParseFloat("1.5")` then failed. Writing is Snello too, and never `printf`: the shortest form and a form of at most eighteen digits by unrounded scaling over the same table, `std/strconv/digits.snello`, and a float asked for with more digits from every digit it has, by the exact decimal arithmetic. The text of every number a program prints, `%d` to `%g` and a value's `%v`, is strconv's, which the compiler calls by name, and strconv is checked only for a program that prints a number. A million calls of each text, the median of three runs on an Apple M1 MacBook Pro of eight cores, macOS 27.2.1, Apple clang 21 and Go 1.27.4, in nanoseconds a call against Go's `ParseFloat`: `3.14159` 16 against 23, the largest double 40 against 48, thirty digits 64 against 70, `0x1.8p3` 28 against 40, and a text of 62 characters whose rounding only the exact decimal settles 1,389 against 1,492. `TestParseFloat` in `std/std_test.go` holds the reader to Go's `strconv` on generated texts, the ties between two floats written out in full among them, `TestFormatFloat` holds the writers to Go's `strconv`, and `TestNumberVerbs` holds a program's `Printf` of every verb to Go's `fmt` in both builds; `std/std_test.go` also has a fuzz test for each of `ParseFloat`, `Atoi` and `Unquote`, which asks a Snello program for the library's answer and holds it to Go's: `go test ./std -run '^$' -fuzz FuzzParseFloat -fuzztime 10m`. An input the fuzzer finds is fixed and kept as a seed of the fuzz test and as a case of the package's own tests.

## fmt

`fmt` is the one package the compiler writes itself: `Println` and its kin take arguments of any type, `func Println(args ...ref any)` as `std/fmt/fmt.snello` declares it, and the compiler chooses how to print each one from its type, so no formatting happens at run time and the format of `Printf` is read when the program is compiled. `...ref any` is the library's spelling for that; a program's own variadic function takes arguments of the type it names, `...T` or `...ref T`, as chapter 22 says. `Fprint`, `Fprintln` and `Fprintf` write where they are told, to any value implementing `io.Writer`, lent `mut`:

```go
fmt.Fprintln(mut os.Stdout(), "to", "stdout", 1)                       // to stdout 1
fmt.Fprintf(mut os.Stdout(), "%5d|%-4s|%3s|%2.1f|\n", 42, "ab", "abcdef", 2.25)   // "   42|ab  |abcdef|2.2|"
fmt.Fprint(mut os.Stdout(), "n=", 1, 2, "\n")                          // n=1 2
```

A width pads with spaces to the left of the value, or to the right after a minus, counting characters rather than bytes, so `é` is one; a value already wider is printed whole. Each of the three writes its text with one call of the writer's `Write`, and says nothing about a failure, as Go programs rarely look at one. `Fprint` joins its arguments as `Sprint` does, with a space between two only when neither is a string, and adds no newline.

The verbs are Go's, and print what Go's print: `%v` any value, `%d` an integer, `%s` a string, an `error`, or a value that prints as its `Error` or `String` method, which includes a type parameter bounded by `Error` or `fmt.Stringer` and a trait value whose trait refines one, `%q` a string quoted and escaped as Go's `strconv.Quote` escapes it, or an integer as its rune in single quotes, `%f` a float, `%t` a bool. `%x`, `%X`, `%o` and `%b` print an integer in base sixteen, with small letters or capitals, eight and two, a negative one as a minus sign and its digits, `-ff`; `%x` and `%X` also print the bytes of a string or a `[]u8`, two digits each, which is how a digest is printed. `%c` prints an integer as the character it is, and U+FFFD for one that is no character. `%e` prints a float with an exponent, `1.234568e+03`, and `%g` in the shortest form, as `%v` prints one. A precision is a float's digits after the point with `%f` and `%e` and in all with `%g` and `%v`, a string's characters with `%s`, `%q` and `%v`, and an integer's least digits with `%d`, `%x`, `%X`, `%o` and `%b`. A zero before the width pads a number with zeros after its sign instead of spaces before it, `%05d`, `%02x` and `%08.3f`; the minus flag overrides it, and so does a precision on an integer, as in Go, and an infinity or `NaN`, which has no digits to put zeros before, is padded with spaces. The zero flag goes with a number printed as one and nothing else: not with a string, and not with `%v`, `%x` or `%X` of a number whose type prints as its `String`. A width and a precision are a million at most, the bound Go's `fmt` holds one to when it is passed as an argument, where a larger one prints `%!(BADWIDTH)`; here it is written in the format, so a larger one is refused when the program is compiled. The verbs a string takes, `%v`, `%s`, `%q`, `%x` and `%X`, print a value through its `Error` or `String` method, whatever its type is declared over, as Go's do; every other verb prints the value itself, so `%g` of a temperature that prints as `21.5°C` is `21.5`, and `%d` of a level that prints as `low` is its number. `%+v` prints an error's chain, its message and then each source's after a colon and a space, and the `+` flag goes nowhere else (chapter 17). Since the format is read when the program is compiled, it is also checked then, as `go vet` checks Go's, but as an error: a verb that does not fit its argument, `fmt.Printf format %d takes an integer, not string`, an argument the format does not read, a verb or flag `fmt` does not have, and a format that is neither a string literal nor a constant declared as one are refused, since its text must be known when the program is built. A float prints in the shortest form that reads back as it, with Go's rule for the exponent, and an `f32` with the digits an `f32` needs:

```go
fmt.Println(0.1, 1.0/3, 5e-324, 1e21, 1e20, 123456789.0, 1e6, 123456.0)
// 0.1 0.3333333333333333 5e-324 1e+21 1e+20 1.23456789e+08 1e+06 123456
fmt.Println(inf, -inf, nan, 9007199254740993.0, Some(inf), []f64{nan, 1})
// +Inf -Inf NaN 9.007199254740992e+15 Some(+Inf) [NaN 1]
fmt.Printf("[%.3d] [%8.3d] [%.3d] [%.0d] [%-5d|] [%t]\n", 7, 7, -7, 0, 42, false)
// [007] [     007] [-007] [] [42   |] [false]
fmt.Printf("[%x] [%X] [%o] [%b] [%c] [%x] [%x]\n", 255, 255, 8, 5, 'é', -255, "hi")
// [ff] [FF] [10] [101] [é] [-ff] [6869]
fmt.Printf("[%e] [%.2e] [%g] [%.3g]\n", 1234.5678, 1234.5678, 1e21, 1234.5678)
// [1.234568e+03] [1.23e+03] [1e+21] [1.23e+03]
fmt.Printf("[%05d] [%05d] [%02x] [%08b] [%08.3f] [%-05d] [%06.3d]\n", 42, -42, 7, 5, 3.14159, 42, 42)
// [00042] [-0042] [07] [00000101] [0003.142] [42   ] [   042]
```

A type that implements `fmt.Stringer`, a `String` method returning a string listed after `impl`, prints as what that method returns, by `Println`, `%v`, `%s` and `%q`, and inside a struct or a slice too, as a type implementing `Error` prints as its message:

```go
struct Celsius impl fmt.Stringer {
	deg f64
}

func (c ref Celsius) String() string { return fmt.Sprintf("%.1f°C", c.deg) }
```

`fmt.Println(c, Reading{place: "attic", temp: Celsius{deg: -3}})` then prints `21.5°C {attic -3.0°C}`. The trait is named, as every Snello trait is: a type with a `String` method that does not list `fmt.Stringer` prints as its fields, or, declared over a number, as its number; `time.Duration` lists it, `type Duration i64 impl fmt.Stringer`, and prints as `1h30m0s`. The samples are from `compiler/internal/backendtest/testdata/formats.snello`.

A `String` gives one text, whatever the verb. A type that wants to honour the verb, the width, the precision and the flags lists `fmt.Formatter` instead and writes `Format`, which is given the verb and a `fmt.State`: the State holds the verb's width and precision as `Width()` and `Precision()`, each `int?`, its flags as `Minus()` and `Zero()`, and takes the text, as an `io.Writer` that `Fprintf` writes into, or through `Pad`, which adds a text as `%s` would under the width, the precision and the minus flag, and `PadNumber`, which adds a number's text as `%d` would, zeros after its sign with the zero flag. `fmt` pads nothing a `Format` writes, so a `Format` that only writes ignores the width:

```go
struct Money impl fmt.Formatter {
	cents int
}

func (m ref Money) Format(f mut fmt.State, verb rune) {
	if verb == 'd' {
		f.PadNumber(ref strconv.Itoa(m.cents))
		return
	}

	f.Pad(ref fmt.Sprintf("$%d.%02d", m.cents/100, m.cents%100))
}
```

`fmt.Printf("[%8v] [%-8v] [%d] [%08d]", m, m, m, m)` prints `[   $1.50] [$1.50   ] [150] [00000150]`. `Format` is called ahead of `String` or `Error`, for every verb, and the compiler, which checks a format against its arguments, lets a `Formatter` take any verb, since the type decides what each prints; the count of arguments is checked as for any type, and `%+v` stays an error's chain. `Println`, `Sprint` and a value inside a struct, a slice or an option call `Format` with `v` and no width. A trait value of `fmt.Formatter` prints through its table, as one of `fmt.Stringer` does. There is one `Format` for every verb, as Go's `Formatter` has, where Rust has a trait per verb, `Display`, `LowerHex` and the rest.

## sort and time

`sort.Sort` orders a slice in place, least first, by the `Cmp` of its element type, so it takes any slice whose elements are `Ord`: numbers, strings, and a struct or enum that lists `Ord` and gets `Cmp` derived from its fields, chapter 11. `SortBy` takes the order from a function instead. Both lend the slice `mut` and move its elements within it; nothing is copied. The sort is stable, elements that compare equal keeping their order, and is Rust's: driftsort, a quicksort where the input has no order and merges where it has, with a buffer of half the slice. A comparison that is not an order, a NaN among floats or a function that contradicts itself, leaves the order unspecified, but every element is still in the slice once. `Search` finds a value in a sorted slice, or the index where it would go.

```go
sort.Sort(mut nums)
fmt.Println(nums, sort.IsSorted(ref nums), sort.Search(ref nums, 4))   // [1 3 4 5 8] true 2
sort.SortBy(mut scores, func(a ref Score, b ref Score) bool { return a.name < b.name })
```

`time.Duration` is a span of time in nanoseconds, a number type declared over `i64`, so it adds, compares and multiplies by an integer as a number does, and the constants let one be written as a product: `10 * time.Millisecond` is a `Duration` because the literal takes its type from the constant beside it. `time.Time` is an instant, a `Copy` struct that compares with `==` and `<` and has `Add`, `Sub`, `Before` and `After`. `Now` reads the clock, `Since` measures from a `Time`, and `Sleep` waits.

```go
start := time.Now()
time.Sleep(2 * time.Millisecond)
fmt.Println(time.Since(start) >= 2*time.Millisecond)   // true
```

A `Duration`'s `String` gives it as Go prints one: hours, minutes and seconds with the zero leading units left out and the fraction without its trailing zeros, `72h3m0.5s`, `1h30m0s`, `-10s`; under a second the unit that makes the first digit nonzero, `1.5ms`, `2µs`, `999ns`; and `0s` for zero. `Duration` lists `fmt.Stringer`, `type Duration i64 impl fmt.Stringer`, so `fmt.Println(d)` prints that form, as Go's does. `Round(m)` rounds to the nearest multiple of `m`, a half away from zero, `Truncate(m)` toward zero, both leaving `d` alone for an `m` of zero or less, and `Abs` drops the sign; the longest and the most negative `Duration` behave as Go's do. A `Time` lists `fmt.Stringer` and prints in UTC as Go's does, the nanoseconds without their trailing zeros and only when there are any: `time.Unix(1700000000, 500)` prints `2023-11-14 22:13:20.0000005 +0000 UTC`. Go prints the local zone and, for a `Time` from `Now`, the monotonic reading after `m=`; Snello prints UTC and no reading. `compiler/internal/backendtest/testdata/clocks.snello` prints a table of each.

```go
fmt.Println((90 * time.Second).String(), (1500 * time.Nanosecond).String())   // 1m30s 1.5µs
fmt.Println((time.Minute + 31*time.Second).Round(time.Minute).String())       // 2m0s
fmt.Println(time.Unix(951782400, 123456789))   // 2000-02-29 00:00:00.123456789 +0000 UTC
```

`Format` writes a `Time` as a layout of strftime's directives says, `%Y` the year, `%m` the month, `%d` the day, `%H:%M:%S` the clock, `%B` and `%A` the month's and the weekday's names, `%.f` a point and the fraction of a second in as few of three, six or nine digits as hold it, and nothing at all for none, and `%z`, `%:z` and `%Z` the zone, which is UTC; a dash after the percent sign leaves the zeros off a number, `%-d`, and an underscore puts spaces in their place. The compiler checks a layout as it checks a `fmt` format, so a layout is a literal or a constant and a directive that does not exist is a compile error. `Parse` reads a text by a layout and gives a `ParseError` naming what was wrong and where, `parsing time "2026-13-01" as "%Y-%m-%d": month out of range`. The constants `RFC3339`, `RFC3339Nano`, `DateTime`, `DateOnly`, `TimeOnly` and `Kitchen` are the layouts programs meet most.

```go
t := time.Unix(1794431045, 123456789)
fmt.Println(t.Format(time.RFC3339Nano))                         // 2026-11-11T21:04:05.123456789+00:00
fmt.Println(t.Format("%A, %-d %B %Y at %I:%M %p"))             // Wednesday, 11 November 2026 at 09:04 PM
fmt.Println(time.Parse(time.DateTime, "2026-11-11 05:04:05"))   // Ok("2026-11-11 05:04:05 +0000 UTC")
```

*For maintainers.* The formatting and the parsing are Snello, in `std/time/time.snello`, over the civil-date functions the accessors use: `Format` reserves a `[]byte` once and writes a directive at a time, `Parse` reads a field at a time into a record it settles into a `Time` at the end, and the two RFC 3339 layouts, the ones programs exchange times in, are written and read in place, each field at its index. The runtime's part of `time`, `runtime/c/time.c`, is the clocks, `Sleep` and the timers.

## arena

`arena.Arena<T>` owns values in slots and hands out an `arena.Index<T>` for each, a `Copy` value of two numbers that a struct, a slice or a map holds where a pointer would go. `Get`, `GetMut` and `Remove` answer `None` for an index whose value was removed, however many values its slot has held since, because every slot carries a generation that a removal raises and an index remembers the one it was issued with. The package is generic Snello and nothing else, a slice of slots, a free list and a count. Chapter 13 is about it.

```go
a := arena.New<string>()
x := a.Insert("x")
fmt.Println(a.Get(x), a.Remove(x), a.Get(x))   // Some("x") Some("x") None
```

## rc

`rc.Rc<T>` gives one value several owners within a task. `rc.New(v)` takes the value and returns the first handle; `Clone` makes another handle on the same value, not a copy of it; `Get` lends the value to any handle for reading. A handle prints as the value it holds, so does a `Weak` while the value is there, and a struct holding either prints its value among its fields; a `Weak` whose value is gone prints `rc.Weak()`. Neither handle has a zero value; a link that may point at nothing is a `rc.Weak<T>?`. The value lives until its last handle goes, and a type with a `Drop` method shows when that is:

```go
x := rc.New(Loud{name: "x"})
{
	y := x.Clone()
	fmt.Println(y.Get().name, y.StrongCount())   // x 2
}
fmt.Println(x.StrongCount())                     // 1
```

A handle is an owned value like any other: it is moved, not copied, and a struct or a slice holds one as it holds a string. `GetMut` lends the value for changing only while the handle is the one handle, strong or weak, and answers `None` otherwise, because a change through one handle while another reads is what chapter 6 forbids; a value that must change while shared is kept in an arena instead. `Downgrade` gives a `Weak<T>`, a handle that does not keep the value alive: `Upgrade` returns an `Rc` while the value is there and `None` once its last `Rc` is gone, which is how a link back to a value another handle owns is written. That rule also means a cycle of handles cannot be built, since the link that would close it is set through `GetMut` on a handle that is no longer alone, and a lock, chapter 10's other way to change a shared value, holds only a value that may be sent, which a handle is not; so a value in an `Rc` is always released. A handle has no zero value, chapter 18: `var r rc.Rc<T>` is refused, a handle comes from `New`, `Clone` or `Downgrade`, and one that may point at nothing is a `rc.Weak<T>?`. An `Rc` is for one task; its count is a plain number, and chapter 10 will have `sync.Arc` for the other case.

The package is written in Snello over two functions the compiler provides, which copy a pointer and forget one. They are the package's own, not a program's; the count is what makes them safe, and the package is the one place the count is kept.

## bufio

`bufio` puts a buffer between the program and a file. Each of its types borrows the reader or writer under it, `mut`, for as long as it lives, so a `bufio.Writer` is a borrow-holding struct in the sense of chapter 6: lent to calls and dropped at the end of its scope, but not stored or sent. It implements `io.Writer`, so `fmt.Fprintln` and `io.Copy` write through it, and nothing reaches the file until the buffer fills or `Flush` is called, which a program defers right after making the writer.

Since a `Reader` or `Writer` holds what it wraps `mut`, the program cannot reach that value directly while the buffer lives, where Go's program keeps using it beside the buffer. `Get` lends it back through the buffer: a server reading a connection line by line through a `Reader` answers on the same connection with `r.Get().WriteString(...)`. Once the buffer's last use is past, the value is the program's again.

```go
stdout := os.Stdout()
out := bufio.NewWriter(mut stdout)
defer out.Flush()
fmt.Fprintln(mut out, "two", 2)
out.WriteByte('\n')
```

A `Scanner` reads lines: `Scan` reads the next and says whether there was one, `Bytes` lends it without its ending, a newline or a carriage return and a newline, and `Text` copies it. A last line without a newline is a line; an empty file has none; a failed read ends the scan, after what was read before it is given as the last line, and `Err` says why. A line is at most `bufio.MaxScanTokenSize`, 64 KiB, unless `sc.Buffer(n)` sets another limit; a longer one ends the scan with `bufio.Scanner: token too long`, so input a program does not control cannot make it hold a line without bound. The limit holds whatever the reader under it gives at a call, a file's whole block included, since the scanner reads no more than the limit leaves room for, as Go's does. `Bytes` borrows the scanner, so a line is used, or copied with `Text`, before the next `Scan`. A `Reader` hands out bytes, text up to a delimiter, or what an `io.Reader` is asked, from blocks it reads ahead; at the end of the input `ReadString` gives what was left and then `None`, and a later call asks the file again, so a log another program appends to is read on as it grows. A failure costs no data. A `Writer` keeps the first error it meets and returns it from every later `Write` and `Flush`, an empty write included, and a byte the file took is never written again; `NewWriterSize(w, n)` sets the buffer's size, and a size of zero or less is `NewWriter`'s 4096; a `Reader` whose file fails in the middle of `ReadString` keeps what it had read, and the next call returns it with what follows. `compiler/internal/backendtest/testdata/failures.snello` shows all three.

```go
sc := bufio.NewScanner(mut f)
for sc.Scan() {
	fmt.Println(sc.Text(), len(sc.Bytes()))
}
```

`bufio.Words(mut r)` makes a `Scanner` that reads words instead: the runs between white space, as Go's `ScanWords` splits them, white space being what `unicode.IsSpace` says it is. It is a second constructor where Go has a `Split` method, so a `Scanner` reads one kind of piece from its first `Scan` to its last, where Go's `Split` panics when called after scanning starts. The white space before a word never fills the buffer, and a word past the limit ends the scan as a long line does. A word read in many small pieces is decoded once: the search goes on from where the last stopped, where Go's `ScanWords` decodes the word again from its start after every read, which made a word of 64 KiB read a byte at a time cost Go's about two billion rune decodes.

A `Scanner` reads any other piece through a split function: `bufio.NewScannerSplit(mut r, split)` takes a `func(data ref []byte, atEOF bool) bufio.Split?`, which is given the bytes read and not scanned and whether the input has ended, and returns the next token as a range of them and how far to move past it, `bufio.Split{Start, End, Advance}`, or `None` for more input, and at the end for nothing left. `ScanLines`, `ScanWords`, `ScanRunes` and `ScanBytes` are provided; a program's own cuts its records:

```go
commas := func(data ref []byte, atEOF bool) bufio.Split? {
	if i := data.Index(ref ',') {
		return Some(bufio.Split{Start: 0, End: i, Advance: i + 1})
	}

	if atEOF && len(data) > 0 {
		return Some(bufio.Split{Start: 0, End: len(data), Advance: len(data)})
	}

	return None
}
fields := bufio.NewScannerSplit(mut f, commas)
```

The token is a range rather than a slice, as Go's split functions return, because `Bytes` lends it from the Scanner's buffer after `Scan`, where a view returned by the function could not be kept. A split function is given empty data only once the input has ended, so empty data means the end and nothing else; its `Split` must lie within the data, the token ending by `Advance`, and one outside ends the scan with `bufio.Scanner: bad split` in `Err`. `NewScanner` and `Words` keep their own searches, which resume where they stopped, so lines and words are read faster than through `ScanLines` and `ScanWords`.

A `Reader` also has `ReadSlice(delim)`, which lends the next line from the buffer with no copy, until the `Reader` is next asked anything, and refuses one the buffer cannot hold whole with `bufio: buffer full`, leaving the bytes for `ReadBytes`; `Discard(n)` moves past bytes; `Buffered` and `Size` say what the buffer holds and how large it is; `Reset` drops what it holds, keeping the reader it was made with, since the borrow is for its life. A `Writer` has `WriteRune`, `Size` and `Reset` likewise. `UnreadByte` puts back the last byte any read gave, `ReadSlice` included. A `Reader` also has `Peek(n)`, which lends the next `n` bytes without reading them, fewer at the end of the input, and refuses a count below zero or past the buffer's 4096 bytes with Go's errors, `bufio: negative count` and `bufio: buffer full`. The bytes are the buffer's, lent until the `Reader` is next asked anything, which the compiler holds a program to, where Go's documentation says they stop being valid at the next read. `ReadBytes(delim)` is `ReadString` giving bytes. `UnreadByte` puts back the last byte read, by `Read`, `ReadByte`, `ReadRune`, `ReadString` or `ReadBytes`, and returns `false`, changing nothing, before any byte was read and after a `Peek`, an `UnreadRune` or another `UnreadByte`. It is Go's rule to the letter: a read that gives nothing at the end of the input leaves the last byte read where it was, so `UnreadByte` still puts it back, and so does a `Peek` refused for its count. `UnreadRune` is stricter: it puts the rune back only when the call before it was the `ReadRune` that read it, and returns `false` after any other call. That is what Go's documentation says of its own; Go's implementation lets a few other calls through, a `Peek` refused for its count and some reads that give nothing, and Snello's none.

```go
r := bufio.NewReader(mut in)
match r.Peek(4) {
	Ok(head) => fmt.Println(string(head)),   // REC1, still to be read
	Err(e) => return Err(e),
}
```

Passing a buffered writer to `fmt.Fprintln`, which is generic over its writer, is what made the one exception to chapter 12's rule on type arguments: a function that only borrows a type parameter's values may take a type argument that holds a borrow.

## net

A server is a `Listener` and a task per connection. Each connection is written as blocking code, a read that waits for the client's bytes, and runs as event-driven code: a read with nothing to read parks the task, and the runtime's poller wakes it when the bytes come, so ten thousand idle connections are ten thousand parked tasks and no threads. A connection is an `io.Reader` and an `io.Writer`, so `bufio` and `io.Copy` work over it as over a file.

A server must not let a client that stops sending hold its task for ever. A deadline, as in Go, is a point in time after which a read or a write that has not finished fails instead of waiting, with an `io.Error` of Kind `io.TimedOut` that reads as Go's, `read tcp 127.0.0.1:50338->127.0.0.1:8080: i/o timeout`. It holds for every read and write from when it is set until it is moved, so one deadline bounds a whole request however many reads it takes, and a server sets one per request:

```go
func serve(c net.Conn) {
	buf := make([]byte, 4096)
	for {
		c.SetReadDeadline(time.Now().Add(30 * time.Second)).Expect("deadline")
		n := match c.Read(mut buf) {
			Ok(n) => n,
			Err(e) => {
				if e.Kind() == io.TimedOut {
					fmt.Println("idle client dropped")
				}
				return
			},
		}
		if n == 0 {
			return // the client closed its side
		}
		c.Write(buf[0:n]).Expect("echo")
	}
}
```

`SetDeadline` sets the reads' and the writes' together, `SetReadDeadline` and `SetWriteDeadline` one of them, and a `Listener`'s `SetDeadline` bounds `Accept`. The zero `Time`, `var none time.Time`, clears a deadline; one that has passed fails every operation at once until it is set again. `DialTimeout(host, port, timeout)` gives up on a connection not made in time. A write whose deadline passes partway, or that a broken connection or a full disk cuts short, has written the first `e.Written()` bytes, the count Go's `Write` returns beside its error.

A host is an IPv4 address, `"127.0.0.1"`, an IPv6 one, `"::1"`, or a name, `"example.com"`. A name is looked up through the system's resolver, the hosts file and then the name servers, and `Dial` tries its addresses in the order the system prefers them until one connects. `LookupHost` gives the addresses themselves:

```go
match net.LookupHost("localhost") {
	Ok(addrs) => fmt.Println(addrs), // [::1 127.0.0.1]
	Err(e) => fmt.Println(e),        // lookup nosuch.invalid: no such host
}
```

A name server that does not answer holds a lookup for seconds. The task parks meanwhile, and the lookup runs on a thread of the runtime's that does nothing else, so it holds no worker and stops no other task's sockets; `DialTimeout`'s timeout covers the lookup, `dial tcp: lookup example.com: i/o timeout`. A name with no address is an Error of `Kind` `io.NotExist`. Addresses print as Go prints them, an IPv6 one in brackets: `l.Addr()` is `"[::1]:8080"` for a `Listener` on `"::1"`, and `c.LocalAddr()` and `c.RemoteAddr()` are a connection's two ends. `Listen("", port)` listens on every address of both families, where the system has IPv6, `Listen("0.0.0.0", port)` on every IPv4 address alone, and `Listen("::", port)` on both, an IPv4 client printing as IPv4, `127.0.0.1:50338`.

*For maintainers.* Addresses are read and printed in `runtime/c/lookup.c`, and the names looked up there, by `getaddrinfo`, `GetAddrInfoW` on Windows, on a pool of threads started as lookups need them, up to 500, each ending after ten seconds with nothing to do. The task puts itself in the lookup's record before the lookup is queued and parks; the thread that finishes the lookup, or the timer of a timeout, whichever comes first, takes it out and wakes it through the runtime's handoff, `sn_handoff` in `internal.h`, and the task leaves only once that waker is done with it, since a task woken from a thread that holds no lock of the task's could otherwise end, and be freed, before the wake reads it. On Linux and macOS `runtime/runtime_test.go` replaces `getaddrinfo` with one of its own that blocks, and holds the lookups to running beside the workers and a timeout to firing on time. A lookup the task gave up on still runs to its end, since `getaddrinfo` cannot be stopped, and whichever of the two lets go of the record last frees it. Design note 05, the `net` package, has why the threads are the runtime's own and not the poller's.

## Binding C from a package

A package of your own may reach C as the standard library reaches its runtime, a function declared without a body and defined in C beside the package, with a system library named by one line in the module file. Chapter 15 is the whole of it.
