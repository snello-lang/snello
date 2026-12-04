# 46. Hashing for a table of your own: `hash/maphash`

A `map` hashes its keys for you. A program that keeps a table of its own, a cache with its own eviction, an interner that hands out small numbers for strings, a server that holds each key and its value in one block, needs the hash itself, to choose the slot a key goes in. `hash/maphash` gives it the one the maps use.

## Why the hash needs a key

A hash table is fast while its keys spread over its slots. If many keys fall in one slot, every lookup of them walks the same list, and a table of a million keys can answer like a list of a million. A hash that is the same in every program, as `hash/fnv`'s is, lets anyone who chooses a table's keys, a client sending names to a server, compute in advance keys that all fall together, and send them. This is called hash flooding, or HashDoS.

The defence is a key the program draws when it starts and keeps to itself: the hash of a name depends on the key, so nobody outside the program can tell which names collide. Snello's maps are keyed so, and `hash/maphash` hands the same keyed hash to a program.

## A `Seed`

```go
import "hash/maphash"

seed := maphash.MakeSeed()
```

A `Seed` is the key. `MakeSeed` draws a new one from the runtime's random source each time it is called, so two seeds differ, and a program run twice draws different ones. A `Seed` is a plain value, copied as one; its words cannot be read, and it prints as `maphash.Seed{…}` by every verb, so it cannot leak into a log.

## Hashing

| Function | What it returns |
|---|---|
| `Bytes(seed, b)` | the hash of the bytes `b` |
| `String(seed, s)` | the hash of the string `s`, which is `Bytes` of its bytes |
| `Of(seed, v)` | the hash of any value whose type implements `Hash` (chapter 11), a struct of the program's among them |

```go
slot := int(maphash.String(seed, ref name) & mask)

struct point impl Hash {
	x int
	y int
}

cell := maphash.Of(seed, ref point{x: 3, y: 4})
```

Under one seed, equal input always hashes equal; under two seeds the hashes of the same input are unrelated. `Of` keys the hash a type's `Hash` gives and cannot repair it: a `Hash` written as `x*31 + y` gives `{0, 31}` and `{1, 0}` one hash under every seed. Listing `Hash` and writing no method, as `point` does, has the compiler derive it from the fields, each field's hash mixed in under the program's own seed (chapter 11), which is what a type whose keys a stranger chooses needs. None of the functions allocates or panics, and each is as fast as a map's own hashing, a few nanoseconds for a short key.

## One seed or one per table

A program may draw one seed and use it for every table, or one per table. One per table means a table whose hashes were learned, by a bug that printed them or by timing its answers, tells nothing about another table; it costs one `MakeSeed` per table and two words in each. Keep the seed beside the table it keys, and draw a new one when the table is rebuilt from scratch if you want its layout to change.

## What a hash is not for

A seed is new on every run, so a hash is meaningful only inside the run that computed it:

- **Never store a hash or send it to another program**, since the next run hashes the same key differently. A file format or a protocol that names a hash wants one that is the same everywhere: `hash/fnv` or `hash/crc32` (chapter 42).
- **A hash is not a checksum or a signature.** It says nothing about whether bytes were changed on purpose; that needs a hash of cryptography.
- **Equal hashes do not mean equal keys.** Two different keys can share a hash; a table compares the keys themselves once their hashes match.
