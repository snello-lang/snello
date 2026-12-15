# 50. Secrets in constant time: `crypto/subtle`

A program that checks a secret can give it away by how long it takes. Compare two passwords with `==` and the comparison stops at the first byte that differs, so a guess with a right first byte takes a little longer than one with a wrong one, and an attacker who can time many guesses finds the secret a byte at a time. The same holds for memory: a program that looks in one of two places by a secret bit leaves a trace of which in the processor's cache.

`crypto/subtle` compares and picks in constant time: it takes the same time and touches the same memory whatever the secret is.

```go
import "crypto/subtle"

if subtle.EqualBytes(ref given, ref expected).Declassify() {
	fmt.Println("welcome")
}
```

Most programs need that one line, for a token, a key or a signature that comes from outside. The rest of the package is for writing cryptography, and a program that only uses cryptography takes it from a library.

## A `Choice` is a secret yes or no

`EqualBytes` returns no `bool` but a `subtle.Choice`, a true or a false that is still a secret. A program cannot act on one by accident: `if choice` does not compile, two of them have no `==`, and one prints as `subtle.Choice` and never as its value.

| Makes a `Choice` | True when |
|---|---|
| `FromBit(bit)` | the lowest bit of a `u64` is 1 |
| `Equal(a, b)`, `Less(a, b)` | two integers of one type are equal, or the first is less |
| `EqualBytes(ref a, ref b)` | two byte slices hold the same bytes; slices of different lengths never do |

Choices join with `And`, `Or`, `Xor` and `Not`. When the answer is no secret any more, since the program is about to send it, `Declassify` gives the `bool`. The word is there to be searched for: each place it stands is a place where the program says that this may be known.

## Acting on a `Choice`

Three functions do one thing or another by a `Choice` without a branch:

```go
smaller := subtle.Select(subtle.Less(a, b), a, b)          // a or b, and nothing tells which

_ = subtle.Assign(replace, mut key, ref fresh)             // key becomes fresh, or stays
_ = subtle.Swap(subtle.FromBit(scalar>>u64(i)), mut r0, mut r1)   // the two change places, or stay
```

They work on the predeclared integer types, `u8` to `u64`, `int` and the rest, and on slices of them; a type declared over one is converted first. `Assign` and `Swap` read and write every element either way, and return `false`, with nothing changed, for slices of different lengths.

## Why not a mask of your own

Programs in other languages do this with a mask, all ones or all zeros made from the secret bit:

```go
mask := 0 - (bit & 1)
for i := 0; i < len(a); i++ {
	a[i] = (a[i] & ^mask) | (b[i] & mask)
}
```

It reads as if it took both slices every time. The optimizer sees what the mask is for, and in a release build this loop reads only one of the two, the one the secret picks, which is the very thing the mask was to hide. The results are right, so no test of them shows it. The functions of `crypto/subtle` are kept as they are written; a mask of a program's own is not.

## When the processor itself is uneven

Some arm64 processors, Apple's among them, may run even an addition faster for some values unless they are asked not to. `WithDataIndependentTiming` asks, for as long as a function runs, and returns what the function returned:

```go
signature := subtle.WithDataIndependentTiming(func() []byte {
	return sign(ref key, ref message)
})
```

Nothing else in the package asks by itself, `EqualBytes` included, since asking costs about 50 nanoseconds, more than most of its operations: where it matters, put it around the whole piece of work. The setting is the task's: it stays with the task if it waits and goes on elsewhere, the tasks it spawns meanwhile have it too, and no other task does. Where the processor has no such setting or the system keeps it to itself, as on x86-64 and on Windows, the function just runs.

## What is left out

- **A secret used elsewhere.** A branch on a secret, an index by one, or a division of one takes a time that tells of it, and the package cannot see it.
- **What a processor does ahead of time on a guess,** which is the system's and the processor's to limit.
- **Wiping a secret from memory.** A key dropped stays in freed memory until something else is written there.
- **Cryptography itself:** hashes, ciphers and signatures are a library's, in `x/crypto`.
