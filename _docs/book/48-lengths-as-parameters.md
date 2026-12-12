# 48. Lengths as parameters

An array carries its length in its type: `[4]f64` and `[3]f64` are two types. A generic declaration can take that length as a parameter beside its types, written `N: int`, and the program chooses it where it uses the declaration:

```go
struct Ring<T, N: int> {
	slots [N]T?
	head  int
	count int
}

func Sum<N: int>(xs ref [N]f64) f64 {
	total := 0.0
	for i := 0; i < N; i++ {
		total += xs[i]
	}

	return total
}

r := Ring<string, 64>{}            // 64 slots, in r itself
total := Sum(ref samples)          // samples is a [4]f64, so N is 4
```

`compiler/internal/backendtest/testdata/length-parameters.snello` is the program this chapter is cut from, and `examples/ring` is a bounded queue built on it; both run in release and debug builds.

## Why it is there

A ring of 64 messages in a task, a stack of 16 frames in a parser, a window of 8 samples in a filter: each holds its items inside itself, in its owner's frame or struct, with nothing allocated and nothing to free. Without a length parameter such a structure is written once for each size, or takes a slice, which is a pointer to a block somewhere else. With one, it is written once, and the size is chosen where it is used.

A function over arrays is the same: `Sum` above takes an array of any length, and the array stays where its owner keeps it. The call looks like any call, since the length is found from the argument.

## Declaring one

A type parameter bounded by `int` is a length. It may be a parameter of a struct, an enum, a function, a method and a trait, anywhere in the list:

```go
struct Grid<N: int> {
	cells [N][N]byte
}

enum Reading<N: int> {
	Samples(values [N]int)
	Missing
}
```

`int` is the only bound a length takes; any other is refused:

```go
struct Window<N: u8> { at int }        // ERROR "a length parameter is bounded by int alone"
struct Box<T: string> { at int }       // ERROR "string is not a trait: a type parameter is bounded by traits, or by int for a length"
```

## Giving one

The length is a constant: a number, the name of a constant, or a constant expression in parentheses. A length parameter of the declaration around is passed on by its name:

```go
const capacity = 4

a := Ring<byte, 1024>{}
b := Ring<byte, capacity>{}
c := Ring<byte, (1 << 10)>{}           // the parentheses keep << out of the < >

func Drain<T, N: int>(r mut Ring<T, N>) int { ... }   // N passed on to Ring
```

The parentheses are needed because `<` and `>` already close the list of type arguments. A length must be known when the program is compiled, as an array's is:

```go
n := 4
d := Ring<byte, n>{}                   // ERROR "array length must be a non-negative integer constant: n is not constant"
e := Ring<byte, int>{}                 // ERROR "Ring's N is a length: give it a constant int, not int"
```

Usually the length is not written at all. A call finds it from the arguments, as it finds a type: `Sum(ref samples)` with a `[4]f64` gives `N` the length 4, and `Drain(mut r)` with a `Ring<byte, 16>` gives it 16. Two arguments that need two lengths for one parameter are refused as two types are, by the argument that does not fit.

`Ring<byte, 1024>` and `Ring<byte, (1 << 10)>` are the same type, since their lengths are equal.

## Using one

Inside the declaration, `N` is an `int`, the length the instance gave: it is used as any value, `r.count == N`, `i % N`, and as an array's length in a type, `[N]T`, `[N][N]f64`.

It is not a constant of the language, since the declaration is checked once for every length it may be given:

```go
const half = N / 2                     // ERROR "N is a length each instance gives, not a constant: use it as a value"
half := N / 2                          // fine: a value
```

In a type, an array's length is `N` itself or a constant. `[N * 2]T` is refused, since telling whether two such types are the same would mean proving two expressions equal for every `N`:

```go
struct Twice<T, N: int> {
	both [N * 2]T                      // ERROR "an array's length in a generic declaration is a length parameter or a constant"
}
```

Give the other length a parameter of its own, `M: int`, instead.

## Arrays of a length parameter's length

An array `[N]T` has a zero value when `T` has one: `N` zeros, or `N` empty options. It is written empty:

```go
xs := [N]int{}                         // N zeros
slots := [N]T?{}                       // N times None, for any T
```

`[N]T{}` with `T` a type parameter is refused, since `T` has no zero value (`[N]T has no zero value: T has none`), and so is a literal with elements, since how many fit depends on the instance.

To fill an array with one value, `make` takes the array type and the value:

```go
spaces := make([8]byte, ' ')           // eight spaces
items := make([N]T, fill)              // N copies of fill
```

Each slot gets a copy of the value's bits, so the element must be `Copy`: a string would be cloned `N` times, which `make` would hide, so it is refused, `make([2]string, v) copies v into every slot, so the element is Copy: string is not`.

`make` is what lets a library keep its items side by side with a count, in place, for any `Copy` element, and lend the ones in use as a slice:

```go
struct Stack<T: Copy, N: int> {
	items [N]T
	count int
}

func NewStack<T: Copy, N: int>(fill T) Stack<T, N> {
	return Stack<T, N>{items: make([N]T, fill)}
}

func (s ref Stack<T, N>) Items() ref []T {
	return ref s.items[0:s.count]      // the items in use, side by side
}
```

## Indexes are checked for each length

A constant index into `[N]T` is checked when the program uses the declaration with a length. The error is reported where that use is:

```go
func fifth<N: int>(xs ref [N]int) int {
	return xs[5]
}

small := [4]int{}
_ = fifth(ref small)                   // ERROR "fifth<4>: index 5 out of bounds for [4]int"
```

An index in a generic declaration of another package, used from yours, and any other index, is checked when the program runs, as every index is.

## Slots that own their values: `buffer.Fixed`

A container whose items are owned values, strings or structs that own memory, cannot fill its unused slots with copies. `buffer.Fixed<T, N>` holds `N` slots of `T` in place, each empty or full, with the operations of `buffer.Buffer<T>` (chapter 9): `Insert`, `Take`, `Get`, `GetMut`, `f[i]`, `Remove`, `Move`, `MoveFrom` and `Full`. Its zero value is `N` empty slots, and it drops what its full slots hold when it is dropped:

```go
struct Queue<T, N: int> {
	slots buffer.Fixed<T, N>
	head  int
}

func (q mut Queue<T, N>) Push(v T) T? {
	return q.slots.Insert((q.head+q.slots.Count())%N, v)   // the value back when full
}

func (q mut Queue<T, N>) Pop() T? {
	v := q.slots.Take(q.head)?
	q.head = (q.head + 1) % N
	return Some(v)
}
```

Each slot of a `Fixed` is a `T?`, so it costs the option's tag beside the value: an `int` slot is 16 bytes where a bare `int` is 8, a `string` slot 32 where a bare one is 24, and a pointer or a borrow nothing extra, since its `None` is null. Its values are not side by side as a slice. Choose by what the container holds:

| Items | Use |
|---|---|
| `Copy` values, wanted as a slice | `[N]T` from `make([N]T, v)` and a count, as `Stack` above |
| owned values, held in place | `buffer.Fixed<T, N>` |
| owned values, wanted as a slice | `buffer.Buffer<T>`, allocated once (chapter 9) |

## What it costs

A length is a constant of each instance, like a type argument: `Ring<byte, 16>` and `Ring<byte, 64>` are two types, and their methods two sets of functions, each compiled with its length in place, so `i % N` divides by a constant and a loop to `N` runs a known count. Each length a program uses makes one more copy of the code, as each type argument does.

Nothing is allocated for an array a length sizes: it lives where its owner lives, in a frame or inside a struct. The stack analysis sizes a task that holds one as it sizes one holding any array.

## Memory safe, no collector

An array whose length is a parameter is an array: its length is known for each instance, every index into it is checked, by the compiler for a constant one and when the program runs for any other, and its slots are dropped with it. An array of borrows sized by a length parameter is checked as any array of borrows is. Nothing about the length exists when the program runs beyond the number itself, compiled into the code.
