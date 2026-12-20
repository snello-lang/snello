# SIMD vector types

Status: built: the package, its lowering and its tests, `Prefetch`, and the moves out of the runtime's C, the searches of a string and a byte slice and UTF-8 validation, with `encoding/hex` and `encoding/base64` on vectors. This note is the design of the standard library's `simd` package; where building it changes a decision, the section will say so and why.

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

## Memory safety and no collector

A vector is a `Copy` value of 16 bytes or 8. It holds no pointer and nothing to drop, so it is moved and copied as a number is. A load and a store go through a slice and its bounds, checked once for the whole run of lanes: no operation reads or writes memory the program does not own, and nothing allocates.

**A prefetch** takes a borrow of the slice for the call and checks the index against it before the instruction is given the element's address, so the address is always one the program may read. The instruction reads nothing the language sees, never faults and changes no memory; it needs no collector and gives the borrow checker nothing new to check.

**Alignment.** A vector of 16 bytes is aligned to them, and the processor's aligned moves fault at any other address, so every place that holds one is aligned or the copy is written unaligned. A variable, a parameter, a field of a struct, an element of a tuple, an array, a slice or a map, and an option's value are laid out by the vector's alignment. The value and the error of a `Result` and the fields of an enum's variant are words, aligned to 8, so a vector of 16 bytes there is refused where the program is compiled, by the rule that refuses a struct aligned past a word there (`types.AlignOf`), and the message says the vector is aligned to its 16 bytes; a half vector, a word, is allowed. A `Result` the checker does not see, made by an instance of a generic function or by a task's handle on a function that returns a vector, `Result<simd.Vector<u8, 16>, task.Panic>`, and a variant of an instance of a generic enum, are refused by the backend with the same message at the call that makes them. A closure's captured copies are words of its record too: a vector of 16 bytes is stored there at the word's alignment and copied into an aligned slot when the closure runs, which is sound because a closure that assigns to a captured variable holds a borrow of it and no copy.

## Tests

The package's tests hold the operations to a scalar reference lane by lane, for integer and float lanes, whole vectors and half ones, with the edges: wrapping and saturation at the lane type's ends, shifts by 0, by the width less one and past it, a NaN on either side of a comparison, of `Min` and `Max` and in a reduction, a load and a store at the last place that fits and one past it. The compiler's tests hold the lowering for both processors, each refusal with the line it is reported at, and a vector in each place a value is held, a closure's copy among them. They run in release and debug builds.
