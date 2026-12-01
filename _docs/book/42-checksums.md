# 42. Checksums: `hash/crc32` and `hash/fnv`

A checksum is a short number computed from bytes, which changes when the bytes do. A file format carries one to tell a reader its bytes arrived as written; a network protocol carries one in every packet; a program keeps one to tell whether a block changed since it last looked. Two packages compute them: `hash/crc32`, the 32-bit cyclic redundancy check formats and protocols name, and `hash/fnv`, the quick FNV-1a hash of a key or a block.

Neither is a defence against someone who changes the bytes on purpose: anyone can compute a new checksum to match. A password, a signature or anything an attacker would profit from forging needs a hash of cryptography, which lives in a library outside the standard library. A secret key or token comes from `crypto/rand` (chapter 20).

## `hash/crc32`

```go
import "hash/crc32"

sum := crc32.ChecksumIEEE(data)                     // zip's, PNG's, Ethernet's
iscsi := crc32.Checksum(data, crc32.Castagnoli)    // iSCSI's, ext4's, SCTP's
```

A CRC-32 is the remainder of the bytes, read as a long polynomial, divided by a fixed one of degree 32, and it catches every run of changed bits up to 32 long and almost every other change. Two polynomials are in use and both are here, as the values of `crc32.Polynomial`: `IEEE`, the one zip, gzip, PNG and Ethernet carry, and `Castagnoli`, the one iSCSI, SCTP, ext4 and many newer formats carry. A format names its polynomial; read its specification and use that one.

| Function | What it returns |
|---|---|
| `ChecksumIEEE(data)` | the CRC-32 of `data` by the IEEE polynomial |
| `Checksum(data, polynomial)` | the CRC-32 of `data` by either polynomial |
| `Update(crc, polynomial, data)` | the CRC-32 of the bytes `crc` is the checksum of, followed by `data` |
| `New(polynomial)` | a `Digest` of no bytes, to write to |

A `Digest` is an `io.Writer`, so a stream is checked as it is read, without holding it in memory:

```go
d := crc32.New(crc32.IEEE)
io.Copy(mut d, mut file)?
if d.Sum32() != expected {
	return Err(corrupt(name))
}
```

`Sum32` gives the checksum of what was written so far and leaves the digest as it was, so more can follow; `Reset` starts again from no bytes. A digest is a plain value: a copy goes on from where it was made. The checksum of bytes written in pieces, through a digest or `Update`, is the checksum of the same bytes at once.

The package computes the checksum with the processor's own instructions where it has them, and the answer is the same whichever way it takes:

- **arm64**, every Apple processor and almost every Linux and Windows machine: the CRC instructions, for both polynomials, three chains of them side by side on a buffer of 504 bytes or more, which the processor overlaps.
- **x86-64** with SSE4.2, every machine of the last fifteen years: the CRC instruction for Castagnoli's polynomial, three chains side by side as on arm64; and for the IEEE polynomial, which has no instruction, carry-less multiplication from 64 bytes up.
- **Any other processor:** eight bytes a step through eight tables.

On an Apple M1 (macOS 27.2.1, Go 1.27.4), 64 KB takes 2.7 µs by either polynomial, about 24 GB a second, where Go's `hash/crc32` takes 7.7.

## `hash/fnv`

```go
import "hash/fnv"

bucket := fnv.Sum64(key.Bytes()) % buckets
h := fnv.New32()
io.Copy(mut h, mut file)?
fingerprint := h.Sum32()
```

FNV-1a, by Fowler, Noll and Vo, is a hash of one multiply and one exclusive or a byte: short, quick on short keys, and named by formats and protocols that want a hash and no table. `Sum32` and `Sum64` hash bytes at hand; `New32` and `New64` give a `Hash32` or a `Hash64`, an `io.Writer` with `Sum32` or `Sum64` and `Reset`, as a `Digest` is.

A map does not use FNV: it hashes its keys with a keyed hash of its own, which an attacker who chooses the keys cannot steer. FNV is for a hash that must be the same in every program and on every machine, a bucket in a file or a name that two programs must agree on.

## Which to use

- A format or a protocol names its checksum: use the one it names.
- A checksum of your own, to tell whether bytes changed by accident: `crc32.Checksum` with `Castagnoli`, the stronger of the two, which catches more patterns of changed bits in a block of the sizes formats use. It is as fast as IEEE on arm64 and close to it on x86-64.
- A quick hash that must be stable everywhere, for a key in your own file or table: `fnv.Sum64`.
- Anything an attacker must not forge: a hash of cryptography, from a library outside the standard library, never one of these.

## For maintainers

- **`hash/fnv`** is Snello alone, `std/hash/fnv/fnv.snello`: the offset basis and prime of each width, and a loop that the compiler writes as a load, an exclusive or and a multiply a byte. Each byte waits on the previous byte's multiply, so the loop runs as fast as the processor multiplies; Go's runs at the same speed. `fnv_test.snello` holds it to the reference vectors.
- **`hash/crc32`'s portable path** is Snello, `slicing` in `crc32.snello`: Go's slicing-by-8, its eight tables per polynomial in `tables.snello`, which `runtime/mkcrc32.go` writes, as `mkpow10.go` writes `strconv`'s powers of ten.
- **The loops over instructions are the compiler's.** `crc32_arm64.snello` and `crc32_amd64.snello` declare them without bodies, each for the processor of its file: `ieeeInstructions`, `castagnoliInstructions`, `ieeeThree`, `castagnoliThree` and, on x86-64, `ieeeFolding`. `lower.CRCLoop` names them.
  - `compiler/llvm/crc.go` writes each, on its first call, as a function of the module with an attribute group of its own: the target's features and the instruction's, `+crc` on arm64, `+sse4.2,+crc32` and `+pclmul,+sse4.1` on x86-64. `Targeted` fills the group as it fills the module's own (`target.go`).
  - The rest of the module is compiled for the target alone, so a processor without the instructions never runs them.
  - One chain takes sixteen bytes a step, then eight, four, two and one.
  - Three chains take 24 bytes a round from each of three runs of 168 or 1344 bytes. `joinThree` in `crc32.snello` joins them by the CRC of a run of zeros, whose tables `mkcrc32.go` writes too: Intel's method for iSCSI, with Go's derivation.
  - The IEEE fold on x86-64 is Go's SSE code, instruction for instruction, over LLVM's `pclmulqdq` intrinsic: four 128-bit lanes folded 64 bytes on, folded into one, folded 16 bytes on, then reduced to 32 bits by Barrett's method, with the Linux kernel's constants.
- **Which path runs** is decided at each call by `hasInstructions` and `hasCarrylessMultiply`, natives reading the features `runtime/c/cpu.c` finds at start-up: `cpuid` on x86-64, `getauxval(AT_HWCAP)` on Linux arm64, `IsProcessorFeaturePresent` on Windows arm64, and always on macOS.
- **Tests.** `crc32_test.snello` holds the package to the reference vectors, every length up to 300 bytes at every alignment up to eight against a CRC computed bit by bit, lengths either side of the three-chain thresholds, streaming, a digest's copy and `io.Copy`, by whichever path the machine takes; on x86-64 the IEEE polynomial's lengths under 64 bytes, and the rest past the last 16, take the portable path. `TestCRC32Tables` in `std/std_test.go` holds every generated table to one computed afresh. `TestCRCLoops` in `compiler/llvm/crc_test.go` writes the loops for darwin/arm64, windows/arm64, linux/amd64 and windows/amd64 and has clang compile each module, which refuses an instruction whose feature its function lacks. The program `checksums` in `compiler/internal/backendtest` runs both packages and `crypto/rand` in a release and a debug build.
