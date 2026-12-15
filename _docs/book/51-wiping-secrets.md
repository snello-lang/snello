# 51. Wiping secrets from memory: `crypto/secret`

A key a program has finished with does not go away. Its bytes stay in memory until something else is written there, for seconds or for days, and a core dump, a page written to swap, or a flaw that reads memory finds them. `crypto/secret` wipes a secret as soon as the program is done with it.

```go
import (
	"crypto/rand"
	"crypto/secret"
)

var key = secret.New<u8, 32>()
rand.Read(mut key.ExposeMut()[:])?

signature := secret.Do(func() []byte {
	return sign(key.Expose(), ref message)
})
// key is wiped where it goes out of scope
```

Chapter 50 is about the other half, keeping a secret out of a program's timing.

## A `Box` holds a key

`secret.New<T, N>()` gives a `Box` of `N` integers of type `T`, all zero, to be filled where it lies. `Expose` lends them to be read and `ExposeMut` to be written.

- **It is wiped as it is dropped:** at the end of its scope, on an early return, and when its task is cancelled or fails. There is nothing to remember.
- **There is only ever one copy.** Moving a `Box`, into a struct, a slice or another task, moves a pointer and leaves the key where it is. Its length is fixed, so it never grows into a new block and leaves the old one behind.
- **It does not leak by accident.** It has no `Clone` and no `==`, and prints as `secret.Box`. Two are compared with `subtle.EqualBytes`.

Fill a `Box` in place, as above. A key read into a slice first and then copied leaves the slice's copy to be wiped as well.

## `Do` erases what the work left

Signing with a key spreads pieces of it over the stack and the processor's registers, in variables the program has no name for. `secret.Do` runs a function and then erases all of it, and returns what the function returned. It costs about a microsecond, so it goes around a whole operation, a signature or the messages of a connection, and not around each small one.

A task the function spawns has its stack erased as it ends, and so has a task that fails inside `Do`. Where the processor's timing matters too, write `subtle.WithDataIndependentTiming` inside it.

## `Zeroize` wipes a buffer of your own

```go
var block = [64]byte{}
defer secret.Zeroize(mut block[:])
```

A loop that writes zeros at the end of a function does nothing in a release build: no one reads the zeros, so the optimizer leaves the loop out. `Zeroize` writes them for certain.

Make a slice for a secret at its full length, `make([]byte, 64)`. One that grows as it is filled leaves its earlier blocks behind, with the secret in them, and nothing can wipe those.

## What is left out

- **A copy you make.** `copied := *key.Expose()` is the program's to wipe. Inside `Do` a copy on the stack is erased, and one on the heap is not: put it in a `Box`.
- **What `Do`'s function returns,** or writes to a variable outside it.
- **Copies the system made while the key was alive:** in swap, in a hibernation file, or in a core dump.
