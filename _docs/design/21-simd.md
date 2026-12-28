# SIMD vector types

Status: built: the package, its lowering and its tests, `Prefetch`, and the moves out of the runtime's C, the searches of a string and a byte slice and UTF-8 validation, with `encoding/hex` and `encoding/base64` on vectors. This note is the design of the standard library's `simd` package; where building it changes a decision, the section will say so and why. The processor's cryptographic instructions are built too.

**Contents**

- [What it is for](#what-it-is-for)
- [The types](#the-types)
- [Operations](#operations)
- [The processor each target is built for](#the-processor-each-target-is-built-for)
- [Width](#width)
- [How it is built](#how-it-is-built)
- [What moves out of the runtime's C](#what-moves-out-of-the-runtimes-c)
- [Prefetch](#prefetch)
- [The processor's cryptographic instructions](#the-processors-cryptographic-instructions)
- [Memory safety and no collector](#memory-safety-and-no-collector)
- [Tests](#tests)

## What it is for

A processor's SIMD instructions work on a register of 16 bytes at once: sixteen bytes compared with one instruction, four 32-bit integers added with one. Without the package a Snello program cannot say that, and its fastest code was written in the runtime's C: the substring search, the byte search and UTF-8 validation. A library outside the core cannot write C at all, so a scan in `x/regexp` or a parser in `x` was as fast as a loop of one byte at a time. The bar is to match or beat Go on every row, and every row that scans bytes is decided by SIMD.

An auto-vectorizer is no substitute: it vectorizes a simple loop when it can prove it safe, promises nothing a program can rely on, and never writes a byte shuffle used as a table lookup, which the fastest known search for several strings (Hyperscan's Teddy), base64 (Muła and Lemire, 2018) and UTF-8 validation (Keiser and Lemire, 2021) all rest on.

The package adds no syntax, as `01-language-design.md` says of accelerators: a vector is a `Copy` value with methods and operator traits.

## The types

Two generic types, a vector and a mask, each of a lane type and a lane count:

```go
simd.Vector<T, N: int>   // N lanes of T, held in one register
simd.Mask<T, N: int>     // the result of comparing two Vector<T, N>, a lane true or false
```

`T` is one of `i8`, `i16`, `i32`, `i64`, `u8`, `u16`, `u32`, `u64`, `f32` and `f64`, and `N` the lanes that fill 128 bits, `Vector<u8, 16>`, `Vector<i32, 4>`, `Vector<f64, 2>`, or 64, `Vector<u8, 8>`, `Vector<f32, 2>`. Any other pair is refused where the program is compiled, with the pairs that are allowed.

**Half vectors.** A vector of 64 bits is a run too short for a whole one: from 8 to 15 bytes, two of them overlapping read every byte with no loop. This note first had 128 bits alone; measured, a search of 15 bytes took 8.9 ns with the loop a run below 16 bytes needs, and 2.6 with two half vectors. The C library's `memchr` is as fast there by reading a whole 16 bytes past the run's end within its page, undefined behaviour in LLVM's terms that Snello does not write. Rust's `u8x8`, .NET's `Vector64<T>` and arm64's 64-bit registers are the precedent; x86-64 reads one with `movq`.

**Generic, not a type per shape.** Rust's `Simd<T, N>`, C++26's `std::simd<T>`, Swift's `SIMD16<T>`, Zig's `@Vector(N, T)` and .NET's `Vector128<T>` are all generic over the lane type, and the first four over the count; Go's `simd/archsimd` and WebAssembly write a name for each shape, `Uint8x16`. A name for each shape, `U8x16`, was considered. The generic types are taken because one method is then written once for every shape, and because Snello's length parameters let an algorithm be written once for any width, a scan over `Vector<u8, N>`, which a family of names cannot. Snello has no type aliases, so the short names would be types of their own with no methods; a program that wants a short name declares a function returning the type it uses.

**A vector is an LLVM vector,** aligned to its size (Memory safety, below, has what a vector of 16 bytes may not be held in). The backend writes `Vector<u8, 16>` as `<16 x i8>` and `Vector<f32, 4>` as `<4 x float>`, held in a register and passed by value between Snello's functions, as Rust's `repr(simd)` and Zig's `@Vector` are lowered. It is not a struct of an array: a struct is moved through memory at every operation in a build that does not optimize, and is taken apart by the optimizer only when it can see the whole of its use.

**A mask is a vector of its lanes' width,** each lane all ones or all zeros: `Mask<u8, 16>` is `<16 x i8>`. It is what both processors' comparisons give, `pcmpeqb` on x86-64 and `cmeq` on arm64, what Rust's `Mask<T, N>` holds, and what a select reads with no conversion. A mask of one bit a lane, `<16 x i1>`, would be packed and unpacked at every use.

## Operations

Each operation is lane by lane unless it says otherwise, and each is defined for every input: no operation is undefined behaviour, and none panics.

**Making and taking apart.**
- `Vector<T, N>.Splat(value T)`, every lane the value: Rust's `splat`, Swift's `init(repeating:)`.
- `Vector<T, N>.FromArray(lanes [N]T)` and `v.ToArray() [N]T`: Rust's `from_array` and `to_array`.
- `Vector<T, N>.Load(from ref []T, at int) Vector<T, N>?`: the N elements of a slice from an index, `None` when fewer than N remain from it, or the index is negative; and `v.Store(into mut []T, at int) bool`, `false` with nothing written when fewer than N remain. Rust's `from_slice` and `copy_to_slice`, and C++26's `copy_from`, panic past the end; nothing in Snello's standard library does. A load and a store are unaligned, at LLVM's alignment of the lane, so that no address a slice holds is a fault.
- `v[i]`, a lane, through `Index`, which stops the program at an index past the lanes as an array's index does.

**Arithmetic.** `+`, `-` and `*` through the operator traits, wrapping as integer arithmetic does; `/` for `f32` and `f64` alone, since no processor divides integer lanes; `-v` through `Neg`. `Min`, `Max` and, for 8- and 16-bit lanes, `AddSaturated` and `SubSaturated`, which stop at the lane type's ends: .NET's and Go's `archsimd`'s names. 32- and 64-bit lanes have no saturating instruction on x86-64, so the two are left out for them. `Min` and `Max` of a float lane and a NaN give the float, LLVM's `minnum` and `maxnum`; of a zero and a negative zero, which compare equal, they give either, as Rust's `simd_min` and C's `fmin` do: arm64's instruction gives the negative one for the least, x86-64's the second of the two, and the instructions that would make them agree are a cost every other lane would pay.

An operation a lane type lacks, `/` on integer lanes, a shift of float lanes, a saturating add of 32-bit ones, is a `refuse` in its arm of a match on the lane type (`11-reflection-at-compile-time.md`), so the program that reaches it is refused where it is compiled, at its own line. The walk that finds the instances reaching a `refuse` follows operators as it follows calls, and the calls the compiler makes on its own (`11-reflection-at-compile-time.md`), from every function's body and every package variable's value: `a / b` on two `Vector<i32, 4>` is refused at the `/`, in a generic function at the call that gives it the integer lanes, and in a package variable's value at that value. A shape an operation does not take is refused the same way, by a `match` on the vector's whole type: `Shuffle` on anything but sixteen bytes, and `As` to lanes that fill another width, each at the line that calls it.

**Bitwise.** `And`, `Or`, `Xor`, `AndNot` and `Not`, as methods: Snello's operator traits are the arithmetic ones, and `&`, `|` and `^` on a vector would need traits of their own, a change to the language that a method makes unnecessary. .NET and Go's `archsimd` name them so.

**Shifts.** `ShiftLeft(count int)` and `ShiftRight(count int)`, every lane by the same count, logical for an unsigned lane and arithmetic for a signed one. A count of the lane's width or more gives 0, or all of a negative lane's sign for an arithmetic shift, as Snello's integer shifts do; LLVM's own shift gives an undefined lane there, which the backend never writes. Integer lanes alone: a shift of float lanes is refused where the program is compiled.

**Comparisons.** `Equal`, `NotEqual`, `Less`, `LessEqual`, `Greater` and `GreaterEqual`, each giving a `Mask<T, N>`: Go's `archsimd`'s names. They are methods because `==` is `Eq`, which gives one `bool`: `a == b` is true when every lane is equal, and is what `Eq` on a vector means. A float lane compares as IEEE 754 says: a NaN is not equal to itself, and `NotEqual` is true of it.

**Reductions.** `ReduceSum`, `ReduceMin` and `ReduceMax`, the lanes folded into one value: Rust's `reduce_sum`, `reduce_min` and `reduce_max`. An integer sum wraps; a float sum adds the lanes in their order, so that it gives the same value on every target. A float's least and greatest pass a NaN over, and are a NaN when every lane is one.

**Shuffles.** `Shuffle(indices Vector<u8, 16>) Vector<u8, 16>` on a vector of 16 bytes: lane `i` of the result is the lane of `v` that `indices[i]` names, or 0 where it names none, past 15. .NET's `Vector128.Shuffle` and Rust's `swizzle_dyn` give 0 past the end too. It is the table lookup Teddy, base64 and UTF-8 validation rest on: `tbl` on arm64, which gives 0 past 15 itself, and `pshufb` on x86-64, whose indices past 15 are first raised past 127 by a saturating add so that it gives 0 for them as `tbl` does.

**Interleaving.** `v.Interleave(o)` gives the lanes of the two in turn, the first vector the turns of their first halves and the second of their second halves, and `v.Deinterleave(o)` undoes it, the even lanes of the two and the odd ones: Rust's `interleave` and `deinterleave`, `zip1`, `zip2`, `uzp1` and `uzp2` on arm64, `punpckl` and `punpckh` on x86-64, each one fixed `shufflevector`. They put the two digits of each byte in order in hexadecimal and take them apart again, and lay out base64's groups.

**Reinterpretation.** `v.As<U, M>() Vector<U, M>`, the same bits read as other lanes that fill as many, 128 or 64, .NET's `As<T, U>`: a byte vector's search result read as wider lanes, a float's bits as an integer's.

**Masks.** For `m Mask<T, N>`:
- `m.Any()` and `m.All()`;
- `m.ToBits() u64`, lane `i` as bit `i`: x86's `pmovmskb` and .NET's `ExtractMostSignificantBits`, Rust's and Go's `archsimd`'s `to_bitmask` and `ToBits`, written on arm64 as a mask and a sum across, three instructions;
- `m.FirstSet() int?`, the first lane set, `None` when none is: Rust's `first_set`; and `m.LastSet() int?`, the last, for a search from the end, the pair the C++ Parallelism TS v2 names `find_first_set` and `find_last_set` (C++26's `reduce_min_index` and `reduce_max_index`) and Highway `FindFirstTrue` and `FindLastTrue`;
- `m.Count() int`, the lanes set;
- `m.Select(a, b Vector<T, N>) Vector<T, N>`, each lane `a`'s where the mask is set and `b`'s where it is not: Rust's `select`;
- `And`, `Or`, `Xor` and `Not`.

## The processor each target is built for

**Decided: every x86-64 build is compiled for x86-64-v2,** SSSE3, SSE4.1, SSE4.2 and POPCNT, which Intel's processors have had since 2008 and AMD's since 2011, their low-power ones since 2013, which Windows 11 requires from version 24H2, and which Red Hat Enterprise Linux 9 and SUSE Linux Enterprise 16 require (`12-platforms.md` has what it means for a machine that runs a Snello program). arm64 builds keep clang's default, whose NEON has every operation above. The level is one constant, `platform.X86Level`, given to every compile of the runtime's C as `-march` and to the question the backend asks clang of the processor's attributes (`07-lowering.md`), so that every function of the program and of the runtime names the same processor and one is written into the other.

Each of the mature implementations chose otherwise, and each choice has its known cost. Go (`GOAMD64=v1`) and Rust keep the architecture's first level, SSE2, by default, and leave speed to a flag or to choosing at run time, as Google's Highway and simdjson do and as `hash/crc32` does here: each function that shuffles bytes compiled twice and the processor asked once at start, so that a default build is slow and every library carries the second path. Zig builds for the host's own processor by default, and a binary built on one machine stops with an illegal instruction on an older one. The level the platforms already require is a floor every processor of those years and after meets, and it needs neither: every build has the byte shuffle, in two instructions, `pshufb` after a saturating add.

The byte shuffle was first written for the first level as each lane's element of the table at its index, which LLVM writes as `pshufb` where the level has SSSE3, in eight instructions, and as SSE2's where it has not, in some eighty; at x86-64-v2 the two are always there.

## Width

128 bits in this version, and 64 for runs too short. arm64 has no wider register outside SVE, whose width is not known when the program is compiled, so a 256-bit vector there is two 128-bit ones; and AVX2, x86-64's 256-bit integer instructions, is x86-64-v3, past the level every build names. A program written over `Vector<u8, N>` takes a 256-bit width with no change once one is added.

## How it is built

The package is ordinary Snello: the two structs and their methods, each method's body a call of a function of the package declared without a body, `vectorAdd<T, N>(a, b)`, which the backend writes in place, as `sync.Atomic`'s and `buffer.Buffer`'s are (`05-standard-library.md`). The backend:

- writes an instance of `simd.Vector` or `simd.Mask` as an LLVM vector type, and refuses a pair of lane type and count that fills neither 128 bits nor 64;
- writes each operation as LLVM's vector instructions, `add`, `icmp`, `select`, `shufflevector`, its generic intrinsics, `llvm.smin`, `llvm.uadd.sat`, `llvm.vector.reduce.add`, and for the shuffle, which LLVM has no generic form of, the target's: `llvm.aarch64.neon.tbl1` and `llvm.x86.ssse3.pshuf.b.128`;
- writes `Any`, `FirstSet` and `LastSet` on arm64 through the mask narrowed to a 64-bit word, `shrn` by four, a nibble a byte, tested and searched in a general register, the first lane from its trailing zeros and the last from its leading zeros, as simdjson's, glibc's `memrchr` and Rust's `memchr` crate's arm64 searches do, where a reduction across the vector, `umaxv`, takes longer; on x86-64 through `pmovmskb`. `ToBits` gives a bit a lane, which arm64 has no instruction for and writes as a mask and a sum across, so a search reads the place of a whole mask with `FirstSet` or `LastSet`, and takes `ToBits` only where lanes are cut, shifted or joined (the byte search, below, has the measurement);
- marks the methods of `simd` to be inlined always, so that a build that does not optimize writes a vector's operation in its caller and keeps the vector in a register rather than calling a function for each `+`.

## What moves out of the runtime's C

Every number below is of release builds on an Apple M1, 8 cores, 16 GB, macOS 27.2.1, Snello with Apple clang 21.0.0 and Go 1.27.4, in nanoseconds unless marked. A search's rows are the median of five builds whose code lands at five offsets, since one build's placement moves a short search by half a nanosecond; "C" is the runtime's C the row replaces.

**The searches, moved.** The methods of a string and of a byte slice that search, count, split and replace are Snello, in `std/builtin` (`05-standard-library.md`, `std/builtin`): `IndexByte`, `LastIndexByte`, `Index`, `LastIndex`, `Contains`, `Find`, `FindLast`, `Count`, `Replace`, `ReplaceAll`, `Split`, `SplitN`, `SplitAfter`, `SplitAfterN`, `SplitOnce` and the slice's `Index` of a byte. The runtime's `find`, its Two-Way search, its reverse byte search, its counts, splits and replacement, and the `memchr` behind `IndexByte` are removed, with the C tests that held them; `std/builtin`'s tests hold the Snello to a plain reference at every length, place and byte value, and the program `search-linear.snello` holds the searches linear.

*The byte search.* Fewer than sixteen bytes as two half vectors, or a byte at a time below eight; then the first sixteen, a vector alone and two joined, so that a byte found early waits on one compare, as `memchr` begins with narrow steps; then 128 bytes a step, eight vectors compared and their masks joined before one test, the place taken from the step's own masks; a window over the end's 128 bytes ends a search for a byte the text lacks; sixteen a step and one vector over the end for the rest. The byte last, each search waiting on the one before:

| Bytes | C | Go | Snello |
|---|---|---|---|
| 7 | 9.7 | 11.2 | 2.9 |
| 16 | 9.7 | 11.2 | 6.7 |
| 64 | 9.5 | 10.1 | 8.3 |
| 256 | 12.7 | 12.3 | 11.3 |
| 1 KB | 28.2 | 21.8 | 19.2 |
| 64 KB | 1,351 | 1,007 | 734 |

A byte at 20, 35 or 70 of 1 KB is found in 7.6, 8.0 and 8.9, where the C took 9.3, 9.4 and 9.8. One row is behind the C: a byte at 100, found by the first 128-byte step, in 10.9 where `memchr`, sixteen bytes a step, took 10.4, since the step's place is chosen among four masks after its joined test; searches that do not wait on one another are ahead there too. Starting the 128-byte steps at 128 takes that row ahead, to 8.3 with two vectors a step for bytes 32 to 127 and to 10.1 with one step of four vectors for bytes 64 to 127; but each made the last byte of 200, 256 and 1,024 bytes 3 to 6% slower, 12.3, 12.0 and 19.8 where they take 11.8, 11.3 and 19.2, since those searches then take their place among a step's masks rather than from the window over the end, so neither is kept. `LastIndexByte` is the same from the end, its place read with `LastSet`: 17.7 for 1 KB where the C's eight bytes a word took 89 and Go takes 335, and the last byte of 64 in 8.1 where the C took 8.2. Read through `ToBits`, a mask and a sum across on arm64, the last byte of 64 took 9.4.

*The pattern search.* A pattern of two bytes or more is filtered by its first and its last byte, as Muła's search filters one, sixteen places a pair of vectors, and compared where both match: fewer than eight bytes in the search's own code, the bytes between the ends alone; eight to fifteen as two half vectors, and longer sixteen a step, the last step moved back over bytes compared already, so that no comparison ends in a loop of bytes. The first sixty-four places are tested for the pattern's first byte at once, four vectors joined before one test, which is all they cost a text that has none there, as Go's `Index` ends such a search by its byte search; where a place begins with it, the pattern's last byte filters sixteen places a step, the steps that hold the first byte alone and in turn, so that a match found early has loaded no step past its own; the first candidate is compared there, and a plain loop takes the rest when it fails. Past them 128 places a step are passed over while none begins with the pattern's first byte, at the byte search's speed, as Go's `Index` skips to the first byte, and sixty-four a step are filtered where one does. The budget and Two-Way are the C's (`05-standard-library.md`, the search), Two-Way one function read forwards or from the end.

| `Index` | C | Go | Snello |
|---|---|---|---|
| absent, 64 bytes, pattern of 2 to 32 | 7.1 to 11.6 | 5.6 | 4.2 |
| absent, its first byte present, 64 bytes | 10.3 to 13.0 | | 4.8 to 5.5 |
| absent, 1 KB | 105 to 110 | 17.6 | 17.7 |
| absent, 64 KB | 6,510 | 1,016 | 797 |
| found at 35, pattern of 4, 64 bytes and 1 KB | 9.0 | 7.6 and 7.3 | 6.35 and 7.1 |
| found at 26, pattern of 27, 64 bytes | 9.7 | 17.4 | 6.45 |
| period sixteen, pattern of 64 failing at its end, 64 KB | 62,870 | 82,400 | 4,780 |

No row is behind the C, and none behind Go but 1 KB without the pattern, level with it. Three shapes of the first sixty-four places were measured, and the one kept is the one that loses neither a text without the pattern nor one with it: each step tested as it is made took 7.1 for the first and 7.4 for the second; the four pairs joined before one test, 5.1 to 5.8 and 9 to 12.6, behind the C; the first byte tested alone first, 4.2 and 6.35. Two things the machine code showed are worth keeping. A load whose place the compiler cannot see inside the text is checked, and in a step of sixteen places the checks were eight of its sixteen instructions: the steps read through two windows of the text, one of each place's first byte and one of its last, sliced once at the places' number. And masks kept in an array are stored and loaded again at each step, which cost a pattern found early more than the loads the array saved; they are plain variables, the four steps written out. `LastIndex` mirrors the filter, sixteen places a step from the last: 64.6 for 1 KB where the C took 113 and Go 1,287.

*Counts, splits and replacements.* `Count`, `ReplaceAll` and a split of every piece walk the matches in one pass of the filter (`Matches` in `search.snello`), where a search for each match would set the filter up each time; one byte is counted sixty-four bytes a step, four vectors each adding its lanes' matches into its own lanes. In 64 bytes that takes 5.1 where Go takes 3.8 and the C 5.2: the four counters are summed by two reductions each, and adding them first as 16-bit pairs and summing once measured no faster, 5.1 again, and the row stays behind Go's. A split into at most sixteen pieces finds each cut once and keeps its place in an array of its own, where the C counted the pieces and then cut; `SplitOnce` is the search and two views.

| 1 KB of prose | C | Go | Snello |
|---|---|---|---|
| `Count("e")` | 43.9 | 21.1 | 19.3 |
| `Count("the ")` | 407 | 708 | 298 |
| `ReplaceAll("the", "a")` | 1,046 | 1,601 | 761 |
| `Split(" ")` | 2,832 | 2,449 | 1,096 |
| `SplitN(" ", 4)` | 28.2 | 31.8 | 19.7 |
| `SplitOnce("lazy")` | 9.0 | 9.0 | 7.2 |

**UTF-8 validation, moved.** `utf8.Valid` and `ValidString` are Snello: from 32 bytes, Keiser and Lemire's method, sixteen bytes a step, three tables looked up with `Shuffle` for each byte and the one before it, the bytes two and three before read by unaligned loads one, two and three back, and a run of 64 bytes of ASCII passed by one test; below 32, two vectors or two half vectors over the start and the end for ASCII, and a rune at a time otherwise. Its three tables are written with the names of their fault bits, and a table that names a constant is made when the program first uses it, so a call checks that they are made. The C validator of `runtime/c/rune.c` is removed. On the machine above:

| Input | Runtime's C | Go | `simd` |
|---|---|---|---|
| 64 KB of ASCII | 20.7 µs | 1.07 µs | 0.83 µs |
| 64 KB of runes of every width | 46 µs | 44.4 µs | 5.95 µs |
| 15 bytes | 7.9 ns | 7.5 ns | 2.87 ns |

**`encoding/base64`, on vectors.** Twelve bytes to sixteen characters a step, for any alphabet: the bytes gathered four groups to four 32-bit lanes by `Shuffle`, the four indices of each shifted out of its lane, as Muła and Lemire's encoder takes them apart, and looked up in the alphabet's four quarters, the index less 0, 16, 32 and 48 in each, which gives a character in one quarter and 0 in the others. Decoding looks each character up in the first 128 of the alphabet's values as eight tables of sixteen, a character past ASCII, an ignored one or any other not of the alphabet ending the steps for the loop that names its offset, and packs the sextets in pairs, from two steps on; a group of four characters is read at once after the eights. 8 KB encoded in 1.23 µs, where it took 3.3 and Go takes 4.1, and decoded in 2.13 µs, where it took 3.95 and Go takes 4.2. In one build, four short rows are within 0.8 ns behind what they were, an 8-byte input encoded and texts of 16, 24 and 32 characters decoded, the test for a step joining code that had none; 64 bytes and up are 1.5 to 3 times ahead.

**`encoding/hex`, on vectors.** Sixteen bytes a step: each half of a byte looked up in a table of the sixteen digits and the two digits put in order by `Interleave`; decoding splits the digits by `Deinterleave`, checks and turns each into its value lane by lane, and leaves a step with a byte that is no digit to the loop that names its offset. 16 KB encoded in 1.14 µs, where it took 5.25 and Go takes 12.5; 32 KB of digits decoded in 1.99 µs, where it took 9.0 and Go takes 13.6.

The map's probe of a group of slots stays in the runtime: it is the map's own layout, which the runtime keeps as it keeps the allocator's, and a move would be a change to the map, not a use of `simd`.

## Prefetch

`simd.Prefetch(from, at)` asks the processor to start loading the element `from[at]` into its caches, for a read the program makes soon. It does not wait for the memory and changes nothing the program computes; an `at` outside `from` asks for nothing.

**What it is for.** A lookup in a table larger than the caches waits for memory, about a hundred nanoseconds. When the lookups of a batch are independent loads, the processor already overlaps their waits by running ahead, and a prefetch adds nothing. When each lookup is a chain, a place read and then the place it names, and work separates one lookup from the next, the processor cannot run ahead to the next lookup's loads, and the waits follow one another. A program that knows a batch of lookups ahead, a server running a pipeline of commands, prefetches the first level of every lookup, then reads each and prefetches the next level, then does the work, so that the waits of the batch overlap. A server for Redis's protocol does this for the keys of a pipelined batch: Valkey 8.0's memory access amortization.

**Measured.** A table of 16M words looked up 4M times at random places, each lookup two levels and a little work, on one core: 136 ns a lookup one after another, 43 ns with a batch of 16 prefetched in two stages, the same sum. The same lookups of one level, independent loads with nothing between them, take 6 ns either way: the processor overlaps them alone. Measured on an Apple M1 (4 performance and 4 efficiency cores, 16 GB), macOS 27.2.1, in Docker 29.10.2's Linux VM (kernel 7.0.14), Debian clang 19.1.7, Go 1.27.2.

**The shape.** A slice and an index, as `Vector.Load` takes them: the bounds are checked in Snello, so the instruction is given an element that is there, and an index outside is no error, since a prefetch is a hint and the package never stops a program. A borrow of one value, `Prefetch(ref x)`, was considered; the address a slice's element has is what a batch of lookups holds, and a borrow of a slice or a string is its view, not the place of its elements.

**Read, kept in every level, data.** The instruction is LLVM's `llvm.prefetch` with a read, the highest locality and the data cache: `prfm pldl1keep` on arm64 and `prefetcht0` on x86-64. These are what C's `__builtin_prefetch` asks for when given no more. A prefetch for a write, and the lower localities, are left until a program shows a need: a lookup reads its key before it writes its value.

**Why in `simd`.** A prefetch is one of the processor's instructions that no Snello can say, as a vector's are, and the languages put it beside their vector intrinsics: Rust's `_mm_prefetch` in `core::arch`, .NET's `Sse.Prefetch0` in `System.Runtime.Intrinsics`. Zig makes it a builtin, `@prefetch`, and Go keeps one in its runtime, unexported. Snello adds no word to the language for it, as for vectors; `simd` holds the processor's instructions that the language does not.

**How it is built.** `Prefetch` checks the index and calls `prefetchRead`, a function without a body that the backend writes as the call of `llvm.prefetch.p0` on the element's address; `lower.SimdOp` names it with the vector and mask operations. Like every function of the package, its instance is written into its caller, so a prefetch costs the check and the one instruction. The lowering test holds the call to `llvm.prefetch.p0` on every target, in both builds, and clang compiles each module; the package's tests hold every element unchanged after prefetches inside and outside the slice and of an empty one.

## The processor's cryptographic instructions

Status: built.

### What they are for

Processors have instructions for the steps of AES, SHA-2 and SHA-3, and for multiplying with no carries, which AES-GCM needs. `x/crypto` is written in Snello with no C, so it cannot reach them today. On an Apple M1, its SHA-256 of 8 KiB takes 28.3 µs where Go's, in assembly, takes 3.6, and its AES-128-GCM takes 32 µs where Go's takes 4.6.

Three things make this more than a list of functions:

- **Not every processor has them.** x86-64-v2 promises none, and neither does arm64's baseline, which Linux and Windows builds use. An instruction the processor lacks stops the program.
- **A function must be compiled for them.** LLVM writes such a function into a caller only when the caller is compiled for the same instructions. Otherwise each round of AES is a call, which costs more than the round.
- **The two processors differ.** Each splits a round of AES, and lays out the state of SHA-256, in its own way.

### The design: a value that proves the processor was asked

Each set of instructions is a type of `simd`. Its `Detect` asks the processor, and gives a value or `None`. The operations are the value's methods, so there is no way to write one without having asked.

```go
func encrypt(key ref roundKeys, blocks mut []byte) {
	match simd.AES.Detect() {
		Some(aes) => encryptByInstructions(aes, key, blocks),
		None => encryptBitsliced(key, blocks),
	}
}

// Compiled for AES's instructions, because it takes a simd.AES.
func encryptByInstructions(aes simd.AES, key ref roundKeys, blocks mut []byte) {
	// a loop of aes.EncryptRound(state, roundKey), each one instruction or two
}
```

**The rule.** A function is compiled for a set of instructions when a parameter, its receiver or a variable it captures is one of these values, a borrow of one, or a struct that holds either. Having the value means the processor has the instructions, so the function is safe to run wherever it can be called.

No attribute, no keyword and no unsafe call is added to the language. The rule changes the speed of a function and never what it computes.

- **A struct counts, at any depth,** so a cipher keeps its proof beside its keys, `struct cipher { aes simd.AES; keys roundKeys }`, and its methods are compiled for it.
- **An option, a slice, a map and an enum do not count,** since each may hold no value.
- **A generic function is decided for each instance,** from the types it is compiled with.
- **A function that asks and then loops itself is correct and slow:** it is not compiled for the instructions, so each operation is a call. The package's documentation says to pass the value to a function that holds the loop. It is not refused, since one operation outside a loop is a fair use.

### The proof cannot be made any other way

Each type is a struct with no fields that implements `Opaque`, `struct AES impl Copy, Opaque {}`, so only `simd` makes one, and only in the type's `Detect` ([Opaque structs](00-syntax-conventions.md#opaque-structs)). It takes no memory and is `Copy`. The two proofs of `hash/crc32` are plain structs: no other package can name them, so nothing needs refusing.

Each other way to one is refused when the program is compiled: a declaration without a value, `simd.AES{}`, `make([]simd.AES, 1)`, a read of a map's missing key, a conversion from a struct of the same shape, and a reflecting function that would build one. Copies, a field, an option, a package variable and a closure given to `spawn` all work.

**Across tasks.** The proof is `Copy` and `Send`, and a package variable may hold it. The system reports what every core of the machine has, so an answer holds on whichever core a task moves to.

### The operations

Each gives the same result on both processors.

| Type | x86-64 | arm64 |
|---|---|---|
| `simd.AES` | AES-NI | FEAT_AES |
| `simd.CarrylessMultiply` | PCLMULQDQ | FEAT_PMULL |
| `simd.SHA256` | SHA extensions | FEAT_SHA256 |
| `simd.SHA512` | `None` always | FEAT_SHA512 |
| `simd.SHA3` | `None` always | FEAT_SHA3 |

```go
func (a AES) EncryptRound(state, key Vector<u8, 16>) Vector<u8, 16>
func (a AES) EncryptLastRound(state, key Vector<u8, 16>) Vector<u8, 16>
func (a AES) DecryptRound(state, key Vector<u8, 16>) Vector<u8, 16>
func (a AES) DecryptLastRound(state, key Vector<u8, 16>) Vector<u8, 16>
func (a AES) InverseMixColumns(key Vector<u8, 16>) Vector<u8, 16>

func (c CarrylessMultiply) Low(a, b Vector<u64, 2>) Vector<u64, 2>      // lane 0 of each
func (c CarrylessMultiply) High(a, b Vector<u64, 2>) Vector<u64, 2>     // lane 1 of each
func (c CarrylessMultiply) LowHigh(a, b Vector<u64, 2>) Vector<u64, 2>  // lane 0 of a, lane 1 of b

func (s SHA256) FourRounds(state SHA256State, words Vector<u32, 4>) SHA256State
func (s SHA256) Schedule(a, b, c, d Vector<u32, 4>) Vector<u32, 4>

func (s SHA512) TwoRounds(state SHA512State, words Vector<u64, 2>) SHA512State
func (s SHA512) Schedule(a, b, e, f, h Vector<u64, 2>) Vector<u64, 2>
```

**A round of AES adds its key last,** as x86-64's instruction does. arm64's adds it first, so there the round is written with a key of zero and the real key added after it. LLVM joins that addition to the next round's instruction. Three rounds written this way compile, with clang 19.1.7, to the code written by hand for arm64: `aese` and `aesmc` for each round but the last, which has no `aesmc`, and one `eor` at the end.

**No operation makes round keys.** x86-64 has an instruction for them and arm64 has none. `EncryptLastRound` with a word in every column and a key of zero gives the word's bytes substituted, which is the step the key schedule needs, on both.

**SHA-2's state is a type of its own,** `SHA256State` and `SHA512State`, made by `FromArray` and read by `ToArray`. x86-64 keeps SHA-256's eight words in another order than arm64, so the order is changed once, before the first block and after the last. `state + before` adds the words, as the end of a block needs. `Schedule` gives the next words of the message schedule: from the four vectors before them for SHA-256, and for SHA-512 from the five of the eight before them that it reads, the first, second, fifth, sixth and eighth.

**SHA-3 has no operations of its own.** Its instructions are an exclusive or of three values, two that join one with a rotation, and one that joins it with a bit clear, which any processor can do in more steps. LLVM 19.1.7 chooses all four from plain vector operations once the function is compiled for them. So `simd.SHA3` is a proof alone, and `Vector` gains `RotateLeft(count)`, for every processor. One permutation, written once, serves both.

SHA-3's instructions pay when two states are hashed side by side, as ML-KEM and ML-DSA can do, and hardly for one:

| Keccak-f[1600] | Time for each state |
|---|---|
| one state, in general registers | 1,228 and 1,361 ns |
| one state, by the instructions | 1,275 and 1,045 ns |
| two states, plain vectors | 2,091 and 1,791 ns |
| two states, by the instructions | 737 and 626 ns |

Two runs of a C program on an Apple M1, in Docker's Linux on arm64, clang 19.1.7, each the median of 15.

### How it is built

**One table in the backend** (`compiler/llvm/instructions.go`) names, for each type, the feature LLVM compiles for on each processor. `writeBody` looks through the types of the parameters, the receiver and the captured variables. It gives the function the attribute group of the features it finds, one group for each set of features in use. The groups are filled with the target's attributes once the module is written (`target.go`). A part of a function moved out of it because it is seldom run keeps its group.

**On macOS on arm64 every function is compiled for them already,** since clang's default there is the M1, which has all five. Naming a feature the target has changes nothing, so the backend does not look.

**The backend writes an operation in place of its call** in a function compiled for its instructions, so neither a release nor a debug build has a call for each round. Anywhere else the operation is an ordinary call of the method, which is itself compiled for them.

**arm64's rounds of SHA-256 copy the half of the state that is read, not the one that is written.** Its two instructions each read both halves as they were and write over one, so one half is copied for every four rounds. LLVM copies the half the first instruction writes over, and the rounds then wait on the copy: 64 KB take 29.6 µs where they take 26.8 with the other half copied, as Go's assembly does. The backend writes that copy itself, by an empty line of assembly LLVM cannot see through.

**No function is marked to be inlined always for this,** unlike the rest of `simd`. LLVM obeys that mark even when the caller is not compiled for the instructions. Tried with clang 19.1.7, it wrote `aese` into a function that was not, and such a function may run before the processor is asked.

**On a processor that has no such instructions,** the runtime never says it has them, so `Detect` gives `None`, and the body of an operation, which nothing can reach, is a trap.

**The runtime asks the processor once,** at start-up, in `runtime/c/cpu.c`, before any task runs.

| Target | How the processor is asked |
|---|---|
| x86-64 | `cpuid`: leaf 1 for AES and PCLMULQDQ, leaf 7 for SHA |
| arm64 Linux | the kernel's capability bits, `AT_HWCAP` |
| arm64 macOS | nothing to ask: every Apple processor it runs on has them |
| arm64 Windows | `IsProcessorFeaturePresent`: 30 for AES, PMULL and SHA-256, 64 for SHA-3, 65 for SHA-512 |

One feature of LLVM's may cover two of Arm's: `+aes` is AES and PMULL, `+sha2` is SHA-1 and SHA-256, and `+sha3` is SHA-512 and SHA-3. LLVM may use either of a pair in a function compiled for it, so `Detect` gives a value only when the processor has both.

**`hash/crc32` is written on it.** The folding is on `simd.CarrylessMultiply`. The CRC instructions are the methods of two proofs of the package's own, one for each polynomial, not exported, since `hash/crc32` is already the way to use them. Both meet one trait, so the loops, a chain and three side by side, are written once and compiled for each. The 400 lines of the backend that wrote the loops in LLVM's language are gone.

The move costs at most 0.6 ns at any length to 4 KB, and nothing that can be measured past it. In nanoseconds, the median of 21 runs, old and new in turn:

| Bytes | IEEE before | after | Castagnoli before | after |
|---|---|---|---|---|
| 1 | 3.5 | 2.9 | 3.5 | 2.9 |
| 16 | 2.9 | 3.2 | 3.2 | 2.9 |
| 64 | 9.0 | 8.3 | 8.9 | 8.3 |
| 128 | 15.9 | 15.9 | 15.9 | 15.9 |
| 504 | 29.3 | 29.6 | 29.3 | 29.9 |
| 1,024 | 60.7 | 59.6 | 60.3 | 59.8 |
| 1,500 | 115.6 | 115.7 | 115.2 | 115.5 |
| 4,032 | 170.6 | 170.8 | 170.6 | 170.6 |
| 65,536 | 2,766 | 2,768 | 2,766 | 2,768 |

The most a length here is slower by is 0.6 ns, at 504 bytes by Castagnoli's, and 64 KB is within 0.1%. Each checksum goes on from the one before, so that each call waits on the last. Timed as calls that do not wait on one another, a length of 100 or 128 bytes takes one of two times up to 40% apart, before and after alike and by one polynomial and not the other, though their machine code is the same but for the instruction: the processor overlaps the calls, and how well depends on more than the code.

A debug build keeps the speed too, 10.5 ns for 64 bytes where it took 11.2 and 2,767 for 64 KB where it took 2,785, since a slice's bounds are tested in place there (`07-lowering.md`). By a call at each step, 504 bytes took 8.6 times as long, and 64 KB 11 times.

On the machine above. The same programs built for x86-64 and run on it under Rosetta 2, indicative only, are within the runs' own spread of 3%. Two things keep them there. The bytes left are a slice made shorter at each step, so the compiler proves every load is inside it and checks none. And a chain carries its CRC in 64 bits, as x86-64's instruction does: carried in 32, it was widened at each step, and 4 KB took a tenth longer.

### Other designs considered

- **An attribute on the function,** Rust's `#[target_feature]`. It adds a word to the language, and does not show that anyone asked: calling such a function from one without the attribute is `unsafe`.
- **A question and free functions,** Go's `archsimd.X86` beside `AESEncryptOneRound`. Nothing ties the two, so a program that forgets to ask compiles, and stops on another machine.
- **Whole algorithms in the backend,** as `hash/crc32`'s loops were. Each new algorithm would be the compiler's work, and a library could write none.
- **A value as evidence** is the idea of Rust's `fearless_simd` library. There the compiler does not know what the value means, so the library relies on inlining everything into one marked function. Rust's RFC 3525 would have the compiler read the value's type, as here. It is open, and its implementation waits on other work in the compiler.

Snello needs no new syntax for it, and one trait, `Opaque`, that any package may use, for two reasons. Every generic function is compiled for the types it is given, so the type is always known. And these instructions work on registers of 128 bits, which every function already passes the same way.

### Not here

- **AVX2's and AVX-512's wider forms** of these instructions. They are added only if a measurement against Go needs them, and need an answer to how a wider vector is passed between functions compiled for different processors.
- **SHA-512 on x86-64.** The instructions exist on few processors, and work on 256 bits.
- **SHA-1's instructions.** SHA-1 is broken, and `x/crypto` keeps it for old formats alone.

### Measured

`bench/crypto`: SHA-256 and AES-128-GCM written in Snello on these types, beside Go's `crypto/sha256` and `crypto/cipher`, whose loops are assembly. Nanoseconds a message, the median of eight runs, the two programs in turn.

| Message | SHA-256, Snello | Go | AES-128-GCM, Snello | Go |
|---|---|---|---|---|
| 64 bytes | 48 | 58 | 22 | 82 |
| 1 KB | 437 | 450 | 135 | 205 |
| 64 KB | 26,660 | 27,135 | 8,625 | 9,801 |

On an Apple M1, 8 cores, macOS, clang 22.1.8, Go 1.27.5. Every row is ahead. CI's Linux runners write the same table, for arm64 and for x86-64, to the summary of their `bench` job. The two are timed on macOS itself and not in a virtual machine on it: in Docker's, on the same processor, a loop of the same instructions takes 50 ns for eight blocks where it takes 16 on macOS, and the forms of the loop come out in another order.

The loop that seals eight blocks at a time is written for each processor, in `crypto_arm64.snello` and `crypto_amd64.snello`; the rest is shared.

- **On x86-64 the hash goes between the rounds.** The eight blocks before are hashed while the next eight are encrypted: a multiplication holds its unit of the processor for longer than a round does, and the rounds run beside it.
- **On arm64 the hash follows the rounds.** A server processor such as the Neoverse N2 does two vector operations a cycle whichever they are, so the loop with the fewest operations is the fastest, and between the rounds the hash costs eight more a turn.
- **On both the steps are written out.** A loop over the rounds that is left a loop keeps the round's key apart from the instruction, one operation more a block and a round on arm64, and a loop over the blocks keeps the eight states in memory.
- **On both the count is added in the order it is encrypted in,** while it does not carry out of its last byte, which spares a shuffle a block.

### Constant time

The instructions read no table by a secret, which the usual AES without them does. On arm64, `subtle.WithDataIndependentTiming` sets the processor's timing bit around work on a secret (`22-crypto-subtle.md`).

### Memory safety

Every operation takes and gives values that are `Copy`, and none reads or writes memory. The proof holds no pointer. Nothing allocates, and nothing needs a collector. The one new way a program could go wrong is an instruction the processor lacks, and the proof is what rules it out.

### How it is tested

- **Each operation against a plain reference** in Snello, on random values and the vectors of FIPS 197, FIPS 180-4 and FIPS 202, on every target that has it.
- **Each algorithm against an independent implementation, on both processors.** A program writes the algorithm with the instructions, and is run on this machine's processor and, emulated, on the other. Its answers on random keys and data of every size are held to those of Go's standard library, which the tests already run on: `crypto/aes` for AES, `crypto/sha256`, `crypto/sha512` and `crypto/sha3` for the hashes, `hash/crc32` for the checksums, and AES-GCM for the carry-less multiplication. It is a tool of the tests alone, and nothing of it is in the library or in a program.
- **Each way of forging a proof,** above, refused at its line.
- **The machine code, on the six targets.** In a program that uses every set, each such instruction lies in a function compiled for it, and a loop of a package outside the standard library has its rounds in place with no call.
- **The other path, by emulation.** On x86-64, under qemu's Nehalem, which has none of these instructions, and its Westmere, which has AES and PCLMULQDQ alone. On arm64, under its Cortex-A72, which lacks SHA-512 and SHA-3. Every arm64 processor that qemu 10.0.13 offers in user mode has AES, PMULL and SHA-256, so for those the test answers the program's `getauxval` with each bit of a pair cleared in turn, and then with all of them cleared.
- **What the runtime says of the processor,** held to what the system lists: `/proc/cpuinfo` on Linux and `sysctl` on macOS. A set of instructions the runtime missed would cost a program its speed and change no answer, so no other test would see it. Windows gives no such list, so there the test asks only for the sets that every processor Windows 11 runs on has.
- **SHA-256 and AES-GCM in Snello,** beside Go's `crypto` on 64 bytes, 1 KB and 64 KB, every row behind reported first.
- **`hash/crc32`** at every length it is measured at now, before and after.

### References

- Arm, *Architecture Reference Manual for A-profile*: FEAT_AES, FEAT_PMULL, FEAT_SHA256, FEAT_SHA512 and FEAT_SHA3. Intel, *Software Developer's Manual*, volume 2: AESENC, PCLMULQDQ and SHA256RNDS2.
- NIST, FIPS 197, FIPS 180-4 and FIPS 202.
- Levien, [Towards fearless SIMD, 7 years later](https://linebender.org/blog/towards-fearless-simd/): a value as evidence of what the processor has.
- Rust, [RFC 3525](https://github.com/rust-lang/rfcs/pull/3525), struct target features, and [its implementation](https://github.com/rust-lang/rust/pull/129881).
- Microsoft, [IsProcessorFeaturePresent](https://learn.microsoft.com/windows/win32/api/processthreadsapi/nf-processthreadsapi-isprocessorfeaturepresent).

## Memory safety and no collector

A vector is a `Copy` value of 16 bytes or 8. It holds no pointer and nothing to drop, so it is moved and copied as a number is. A load and a store go through a slice and its bounds, checked once for the whole run of lanes: no operation reads or writes memory the program does not own, and nothing allocates.

**A prefetch** takes a borrow of the slice for the call and checks the index against it before the instruction is given the element's address, so the address is always one the program may read. The instruction reads nothing the language sees, never faults and changes no memory; it needs no collector and gives the borrow checker nothing new to check.

**Alignment.** A vector of 16 bytes is aligned to them, and the processor's aligned moves fault at any other address, so every place that holds one is aligned or the copy is written unaligned. A variable, a parameter, a field of a struct, an element of a tuple, an array, a slice or a map, and an option's value are laid out by the vector's alignment. The value and the error of a `Result` and the fields of an enum's variant are words, aligned to 8, so a vector of 16 bytes there is refused where the program is compiled, by the rule that refuses a struct aligned past a word there (`types.AlignOf`), and the message says the vector is aligned to its 16 bytes; a half vector, a word, is allowed. A `Result` the checker does not see, made by an instance of a generic function or by a task's handle on a function that returns a vector, `Result<simd.Vector<u8, 16>, task.Panic>`, and a variant of an instance of a generic enum, are refused by the backend with the same message at the call that makes them. A closure's captured copies are words of its record too: a vector of 16 bytes is stored there at the word's alignment and copied into an aligned slot when the closure runs, which is sound because a closure that assigns to a captured variable holds a borrow of it and no copy.

## Tests

The package's tests hold the operations to a scalar reference lane by lane, for integer and float lanes, whole vectors and half ones, with the edges: wrapping and saturation at the lane type's ends, shifts by 0, by the width less one and past it, a NaN on either side of a comparison, of `Min` and `Max` and in a reduction, a load and a store at the last place that fits and one past it. The compiler's tests hold the lowering for both processors, each refusal with the line it is reported at, and a vector in each place a value is held, a closure's copy among them. They run in release and debug builds.
