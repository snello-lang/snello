# 49. Vectors: `simd`

A processor can do one thing to many numbers at once. Its vector registers hold 16 bytes, and one instruction compares sixteen bytes with sixteen others, adds four 32-bit integers to four others, or looks sixteen bytes up in a table of sixteen. A loop over bytes written that way runs several times faster than the same loop a byte at a time. Searching text for a byte, checking that bytes are UTF-8, turning bytes into hexadecimal or base64 and back: this is the work vectors are for, and the package `simd` gives them to a Snello program, on every processor Snello builds for.

```go
import "simd"

needle := simd.Vector<u8, 16>.Splat('\n')
block := simd.Vector<u8, 16>.Load(text, at) ?? break
if first := block.Equal(needle).FirstSet() {
	return Some(at + first)
}
```

Most code needs none of this. A loop over a slice that does arithmetic on each element is often turned into vector instructions by the compiler on its own, and a loop that reads a few hundred bytes is fast enough either way. Reach for `simd` when a loop over many bytes is the hot path of a program and a profile shows it, and when the loop does what the compiler cannot find on its own: stop at the first match, look bytes up in a table, or check many conditions at once.

## Vectors

A `Vector<T, N>` holds `N` lanes of the number type `T`, and the lanes fill one register, 128 bits, or half of one, 64 bits:

| Lanes | 128 bits | 64 bits |
|---|---|---|
| 8-bit | `Vector<u8, 16>`, `Vector<i8, 16>` | `Vector<u8, 8>`, `Vector<i8, 8>` |
| 16-bit | `Vector<u16, 8>`, `Vector<i16, 8>` | `Vector<u16, 4>`, `Vector<i16, 4>` |
| 32-bit | `Vector<u32, 4>`, `Vector<i32, 4>`, `Vector<f32, 4>` | `Vector<u32, 2>`, `Vector<i32, 2>`, `Vector<f32, 2>` |
| 64-bit | `Vector<u64, 2>`, `Vector<i64, 2>`, `Vector<f64, 2>` | `Vector<u64, 1>`, `Vector<i64, 1>`, `Vector<f64, 1>` |

Any other pair is refused where the program is compiled, with the pairs that would do: `Vector<u8, 4>` fills 32 bits, and the compiler says to use 16 or 8 lanes of `u8`. A vector is a `Copy` value of 16 or 8 bytes. It is passed, returned and stored as cheaply as a number is, and it never allocates.

A vector goes wherever a number goes: a variable, a parameter, a field of a struct, an element of a tuple, an array, a slice or a map, the value of an option, a variable a closure uses. One place is closed to a vector of 128 bits: it is aligned to its 16 bytes, and the value and the error of a `Result` and the fields of an enum's variant are kept in words, so `Result<simd.Vector<u8, 16>, Error>` is refused where the program is compiled, and the message says why. A task's handle holds its function's result in a `Result` too, so a function spawned for its handle cannot return a vector of 128 bits either. Return an option, a struct or a tuple that holds the vector there. A half vector, one word, goes there too.

Because the type is generic over its lanes, a function can be written once for every shape, and `N`, a length parameter (chapter 48), is a number the function can use:

```go
func count<T: Copy + Add, N: int>(values ref []T, wanted T) int {
	needle := simd.Vector<T, N>.Splat(wanted)
	total := 0
	for at := 0; at+N <= len(values); at += N {
		block := simd.Vector<T, N>.Load(values, at) ?? break
		total += block.Equal(needle).Count()
	}

	return total
}
```

## Making a vector and reading it

| Way | What it gives |
|---|---|
| `Vector<T, N>.Splat(value)` | every lane `value` |
| `Vector<T, N>.FromArray(lanes)` | lane `i` the array's element `i` |
| `Vector<T, N>.Load(slice, at)` | the `N` elements of a slice from `at`, or `None` when fewer than `N` remain |
| `v.ToArray()` | the lanes as an array |
| `v.Store(mut slice, at)` | the lanes written into a slice from `at`, `false` and nothing written when they do not fit |
| `v[i]` | lane `i` |

A load and a store check the slice's bounds once, for all their lanes, and need no alignment: any index of any slice will do. They never read or write past a slice's end; where the lanes do not fit, `Load` gives `None` and `Store` gives `false`, so a loop stops with `?? break` and never needs a check of its own. `v[i]` past the lanes stops the program, as an array's index past its end does.

## Arithmetic and bits

`+`, `-` and `*` work lane by lane, and `-v` negates every lane. An integer lane wraps, as Snello's integers do: `250 + 10` is `4` in a `u8` lane. `/` divides float lanes; no processor divides integer lanes, so `/` on them is refused where the program is compiled. `a == b` is true when every lane of `a` equals the same lane of `b`.

| Method | Each lane |
|---|---|
| `Min`, `Max` | the lesser or the greater of the two, signed or unsigned as the lane type is; of a float and a NaN, the float; of `0.0` and `-0.0`, which are equal, either |
| `AddSaturated`, `SubSaturated` | the sum or the difference, stopping at the lane type's ends: `250 + 10` is `255` in a `u8` lane; for 8- and 16-bit lanes |
| `And`, `Or`, `Xor`, `AndNot`, `Not` | the bits, a float's as its IEEE 754 bits |
| `ShiftLeft(count)`, `ShiftRight(count)` | the bits shifted, zeros in, or the sign for a signed lane shifted right; a count of the width or more gives zero lanes, or every bit the sign; integer lanes alone |

`ReduceSum`, `ReduceMin` and `ReduceMax` fold the lanes into one value. A float sum adds the lanes in their order, so a program gives the same sum on every processor. The least and the greatest of float lanes pass a NaN over, and are a NaN only when every lane is one.

## Masks

Comparing two vectors gives a `Mask<T, N>`, one lane true or false for each lane: `Equal`, `NotEqual`, `Less`, `LessEqual`, `Greater` and `GreaterEqual`. A float lane compares as IEEE 754 says: a NaN is equal to nothing, itself included.

| Method | What it gives |
|---|---|
| `m.Any()`, `m.All()` | whether a lane is true, or every lane |
| `m.FirstSet()`, `m.LastSet()` | the first or the last true lane, `None` when there is none |
| `m.Count()` | how many lanes are true |
| `m.ToBits()` | the lanes as one integer, lane `i` bit `i` |
| `m.Select(a, b)` | lane `i` of `a` where lane `i` of the mask is true, of `b` where it is false |
| `And`, `Or`, `Xor`, `Not` | masks joined |

`Select` is an `if` over every lane at once, with no branch: the lanes of a vector of letters made upper case where they are lower case, the others left alone, is

```go
lower := block.GreaterEqual(simd.Vector<u8, 16>.Splat('a')).And(block.LessEqual(simd.Vector<u8, 16>.Splat('z')))
upper := lower.Select(block - simd.Vector<u8, 16>.Splat(32), block)
```

## A search

The first line break in a text, sixteen bytes a step. The last step loads the last sixteen bytes again, overlapping the step before, and shifts away the lanes already looked at, so no byte is looked at by a loop of its own unless the whole text is shorter than sixteen bytes:

```go
func lineBreak(text ref []u8) int? {
	needle := simd.Vector<u8, 16>.Splat('\n')
	at := 0
	for at+16 <= len(text) {
		block := simd.Vector<u8, 16>.Load(text, at) ?? break
		if first := block.Equal(needle).FirstSet() {
			return Some(at + first)
		}

		at += 16
	}

	if at < len(text) && len(text) >= 16 {
		last := simd.Vector<u8, 16>.Load(text, len(text)-16) ?? return None
		found := last.Equal(needle).ToBits() >> u64(at-(len(text)-16))
		if found != 0 {
			return Some(at + bits.TrailingZeros64(found))
		}

		return None
	}

	for i := at; i < len(text); i++ {
		if text[i] == '\n' {
			return Some(i)
		}
	}

	return None
}
```

A text of 8 to 15 bytes is read just as fast with two half vectors, `Vector<u8, 8>`, one at its start and one at its end.

## Tables

`Shuffle` looks every lane of a vector of indices up in a table of sixteen bytes, an index past 15 giving 0. Sixteen values become sixteen digits, letters or classes at once. `Interleave` takes the lanes of two vectors in turn, and `Deinterleave` takes them apart again. With the two, sixteen bytes become their thirty-two hexadecimal digits:

```go
digits := simd.Vector<u8, 16>.FromArray([16]u8{'0', '1', '2', '3', '4', '5', '6', '7', '8', '9', 'a', 'b', 'c', 'd', 'e', 'f'})
low := simd.Vector<u8, 16>.Splat(0x0f)
for at := 0; at+16 <= len(src); at += 16 {
	bytes := simd.Vector<u8, 16>.Load(src, at) ?? break
	high := digits.Shuffle(bytes.ShiftRight(4))
	first, second := high.Interleave(digits.Shuffle(bytes.And(low)))
	_ = first.Store(mut out, 2*at)
	_ = second.Store(mut out, 2*at+16)
}
```

`encoding/hex` is written this way. On an Apple M1 (8 cores, 16 GB, macOS 27.2.1, Apple clang 21.0.0, Go 1.27.4) it encodes 16 KB in 1.14 µs, where it took 5.25 through a table of digits a byte at a time and Go's `encoding/hex` takes 12.5, and decodes 32 KB of digits in 1.99 µs, where Go takes 13.6.

`Shuffle` is for vectors of sixteen bytes; on any other vector the program is refused where it is compiled, at the line that calls it.

`As` reads the same bits as other lanes, the first lane's bytes the lowest: sixteen bytes as four 32-bit lanes, or a float's bits as an integer's. The lanes asked for fill as many bits as the vector has, and a program that asks for others is refused where it is compiled, at the line that calls it.

## Fast loops

A loop of vectors runs as fast as the processor allows when it follows three rules:

- **One window a step.** A step that loads several vectors slices its window once, `window := data[at:at+64]`, and loads from it at fixed places, `Load(window, 16)`. The window's one check of bounds then stands for every load's, where four loads from `data` would check four times.
- **One test a step.** A step of several vectors joins their masks, `a.Or(b).Or(c).Or(d).Any()`, and looks at each mask only once the join says one is true. Most steps find nothing, and each of those is a few instructions.
- **Half vectors for short runs.** A run of 8 to 15 bytes is two half vectors, not a loop.

The byte search written by these rules, 128 bytes a step, finds a byte at the end of 64 KB in 0.73 µs on the same machine, where the C library's `memchr` takes 1.35 and Go's `bytes.IndexByte` 1.0.

Every method of a vector is written into the function that calls it, in a build for a debugger too, so a vector stays in a register and a debug build of a vector loop is not slower than it must be.

## Processors

Every operation runs on every processor Snello builds for, and gives the same lanes for the same inputs on each, but for which of `0.0` and `-0.0` the least or the greatest of float lanes is:

- **arm64**, every Apple processor and almost every Linux and Windows machine: NEON's 128-bit registers. `Shuffle` is one instruction, `tbl`.
- **x86-64**: Snello builds every program for x86-64 at the level called x86-64-v2, which Intel's processors have had since 2008 and AMD's since 2011, their low-power ones since 2013, and which Windows 11 requires. A program does not start on an older one. `Shuffle` is two instructions there.

## What is left out

- **Vectors wider than 128 bits.** arm64 has no wider register, so a 256-bit vector there would be two 128-bit ones. A function written over `Vector<u8, N>` will take a wider vector unchanged once there is one.
- **Integer division of lanes,** which no processor has, saturating arithmetic of 32- and 64-bit lanes, which x86-64 has no instruction for, and shifts of float lanes. A program that calls one, by its method or by `/`, is refused where it is compiled, at the line that calls it.
