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
