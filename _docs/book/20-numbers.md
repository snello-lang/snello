# 20. Numbers: `math`, `math/bits`, `math/rand` and `crypto/rand`

Four packages work on numbers: `math` has the functions and constants of floating-point arithmetic and the limits of the number types, `math/bits` counts and moves the bits of an unsigned integer, `math/rand` draws random numbers, and `crypto/rand` draws the random bytes of a secret. `examples/numbers/` runs every name in this chapter on a fixed input.

This chapter is for a developer computing with numbers.

No function in the three packages panics on a mistake of its caller's. Every function of `math` and `math/bits` has an answer for every argument, and a random number asked for below a bound that leaves none is `None`.

## `math`: the functions

Every function takes and returns an `f64`. A program working in another float type converts at the call, `f64(x)`, and a literal written as an argument takes the type on its own, so `math.Pow(2, 10)` needs no `2.0`.

| Functions | What they return |
|---|---|
| `Floor`, `Ceil`, `Trunc`, `Round` | the whole number below, above, toward zero, and nearest, a half going away from zero |
| `Sqrt`, `Cbrt`, `Pow`, `Hypot` | the square root, the cube root, `x` to the power `y`, and the square root of `p*p + q*q` without overflow on the way |
| `Exp`, `Log`, `Log2`, `Log10` | e to the power `x`, and the logarithm to base e, 2 and 10 |
| `Sin`, `Cos`, `Tan` | the sine, cosine and tangent of an angle in radians |
| `Asin`, `Acos`, `Atan`, `Atan2` | the angle of a sine, a cosine and a tangent; `Atan2(y, x)` is the angle of the point, in the quadrant the two signs say |
| `Sinh`, `Cosh`, `Tanh` | the hyperbolic sine, cosine and tangent |
| `Mod` | the remainder of `x` divided by `y`, with the sign of `x` |
| `Abs`, `Min`, `Max` | the absolute value, the smaller and the larger |
| `Inf`, `NaN`, `IsInf`, `IsNaN` | an infinity by its sign, a value that is not a number, and the tests for them |
| `Signbit`, `Copysign` | whether a value is negative, negative zero included, and a value with another's sign |
| `Dim` | `x - y` when positive, else 0 |
| `Frexp`, `Ldexp` | a float as a fraction in [½, 1) and a power of two, `(f64, int)`, and the float back from them |
| `Modf` | the whole part and the fraction, `(f64, f64)`, both with the sign of `x` |
| `Remainder`, `FMA` | the IEEE remainder, `x` less the nearest multiple of `y`, and `x*y + z` rounded once |
| `Expm1`, `Log1p`, `Exp2` | e^x - 1 and log(1 + x), exact near zero where the plain forms lose their digits, and 2^x |
| `Asinh`, `Acosh`, `Atanh` | the inverse hyperbolic functions |
| `Gamma`, `Lgamma` | the gamma function, and the logarithm of its magnitude with its sign, `(f64, int)` |
| `Erf`, `Erfc` | the error function and its complement, exact where `1 - Erf(x)` would be zero |
| `Nextafter`, `Pow10` | the next float toward `y`, and 10^n over the whole range of a double, within one unit in the last place |
| `Float64bits`, `Float64frombits`, `Float32bits`, `Float32frombits` | the bits of a float as the unsigned integer of its width and back: a copy, which the compiler writes in place |

```go
fmt.Println(math.Floor(-2.5), math.Ceil(-2.5), math.Trunc(-2.5), math.Round(-2.5))   // -3 -2 -2 -3
fmt.Println(math.Sqrt(144), math.Mod(-7, 3))                                         // 12 -1
fmt.Printf("%.6f %.6f %.6f\n", math.Pow(2, 10), math.Log2(1024), math.Hypot(3, 4))   // 1024.000000 10.000000 5.000000
fmt.Printf("%.6f %.6f\n", math.Sin(math.Pi / 6), math.Atan2(1, -1))                  // 0.500000 2.356194
```

A function that answers two things returns a pair, taken apart where it is called: `frac, exp := math.Frexp(8)` gives `0.5` and `4`, `whole, frac := math.Modf(-2.5)` gives `-2` and `-0.5`, and `lg, sign := math.Lgamma(-0.5)` the logarithm with the sign of the gamma function there, `-1`. A binary format or a hash reads a float through its bits, `math.Float64bits(1.0)` is `0x3ff0000000000000`, and `Float64frombits` makes the float back; the compiler writes the two as a copy of the bits, in place, so they cost nothing.

```go
fmt.Println(math.Float64bits(1.0), math.Float32bits(f32(1.0)), math.Float64frombits(0x4000000000000000))   // 4607182418800017408 1065353216 2
fmt.Println(math.Gamma(5), math.Erf(math.Inf(1)), math.Pow10(-3), math.Nextafter(1, 2))                    // 24 1 0.001 1.0000000000000002
```

The special cases are those of IEEE 754 as the C standard lists them, which Go's `math` follows too: the square root or the logarithm of a negative number is `NaN`, the logarithm of zero is `-Inf`, anything to the power zero is 1, and a remainder by zero is `NaN`. None of them is an error to handle: the result says what happened, and `IsNaN` and `IsInf` read it.

```go
nan := math.Sqrt(-1)
fmt.Println(nan == nan, math.IsNaN(nan))                       // false true
fmt.Println(math.Log(0), math.IsInf(math.Log(0), -1))          // -Inf true
```

A `NaN` equals nothing, itself included, so `x == math.NaN()` is always false and `IsNaN` is the test. `IsInf(x, sign)` asks for the positive infinity with a sign above zero, the negative one with a sign below, and either with zero.

**How exact the results are.** Every function is written in Snello, in the package, and none calls the system's math library: a function gives the same result, to the last bit, on Linux, macOS and Windows, on either processor. `Sqrt`, `Floor`, `Ceil`, `Trunc`, `Round`, `Mod`, `Remainder`, `Abs`, `Copysign`, `Nextafter`, `Frexp`, `Ldexp`, `Modf` and `FMA` are exact. The powers, the logarithms, the trigonometry and its inverses, `Sinh`, `Cosh`, `Tanh` and `Acosh` are within one unit in the last place of the true result; `Asinh`, `Atanh`, `Erf`, `Erfc`, `Gamma` and `Lgamma` within a few. A result within a unit is still not the exact one, and another language's library may round the last digit the other way: a program that compares its numbers with another program's prints them to the places it means, `%.6f`, and compares them within a tolerance, never with `==`.

**Other projects' code.** The functions follow published algorithms, and some are written from other projects' code, whose notices [THIRD_PARTY_NOTICES.md](../../THIRD_PARTY_NOTICES.md) gathers. One asks something of you: a program you distribute as a binary that calls `math.FMA` includes its notice, David Schultz's, in its documentation.

## `math`: the constants and the limits

`Pi`, `E` and `Ln2` are `f64`s. The limits each have the type they are the limit of:

| Constants | Type |
|---|---|
| `MaxInt`, `MinInt` | `int` |
| `MaxInt8`, `MinInt8` to `MaxInt64`, `MinInt64` | `i8` to `i64` |
| `MaxUint`, `MaxUint8` to `MaxUint64` | `uint`, `u8` to `u64` |
| `MaxFloat64`, `SmallestNonzeroFloat64` | `f64`: the largest finite value and the smallest above zero |
| `MaxFloat32`, `SmallestNonzeroFloat32` | `f32` |

```go
var top u8 = math.MaxUint8     // 255
top += 1                       // 0: integer arithmetic wraps
total := int(math.MaxInt32) + 1   // 2147483648: converted first, so the sum is an int's
```

A typed limit compares and assigns to a value of its own type with no conversion, and needs one beside a value of another, as any two number types do (chapter 3). A sum that must not wrap is `CheckedAdd` (chapter 3).

## `math/bits`

`math/bits` has seven operations on the bits of an unsigned integer, each for `uint` and, with the width in its name, for `u8`, `u16`, `u32` and `u64`, `ReverseBytes` without the `u8` form, one byte having no order to reverse:

| Function | What it returns |
|---|---|
| `LeadingZeros(x)` | the zero bits above the highest one bit |
| `TrailingZeros(x)` | the zero bits below the lowest one bit |
| `OnesCount(x)` | the one bits |
| `Len(x)` | the bits needed to write `x` |
| `RotateLeft(x, k)` | `x` turned left by `k` bits, the bits leaving at the top coming back at the bottom |
| `Reverse(x)` | `x` with its bits in the opposite order |
| `ReverseBytes(x)` | `x` with its bytes in the opposite order, for `uint`, `u16`, `u32` and `u64`: the other byte order |

```go
var board u64 = 0x00ff00000000ff00
fmt.Println(bits.OnesCount64(board), bits.TrailingZeros64(board), bits.Len64(board))   // 16 8 56

var row u8 = 0b00010110
fmt.Println(bits.Reverse8(row), bits.RotateLeft8(row, 3), bits.LeadingZeros8(row))     // 104 176 3
```

Every one is defined for every argument. Zero has as many leading and trailing zeros as the type has bits, `bits.LeadingZeros8(0)` is 8, and a length of zero. A rotation by a negative count turns right, and a count of the width or more turns as the count modulo the width does, so `RotateLeft8(x, 8)` is `x`.

Four functions work on two words at once, the arithmetic a hash, a checksum or a number of many words is built from. `Add64(x, y, carry)` gives the sum and the carry out of it, `Sub64(x, y, borrow)` the difference and the borrow, `Mul64(x, y)` the high and low halves of the 128-bit product, and `Div64(hi, lo, y)` the quotient and remainder of a 128-bit number as an option: `None` for a zero divisor, or a quotient that does not fit 64 bits, where Go's panics.

```go
sum, carry := bits.Add64(1<<63, 1<<63, 0)         // 0 1
hi, lo := bits.Mul64(1<<32, 1<<32)                 // 1 0
quo, rem := bits.Div64(hi, lo+5, 1<<32) ?? return  // 4294967296 5
```

A call of one of these is not a call when the program runs: the compiler writes the processor's instruction in its place, in a debug build as in a release build, the two-word operations included. A function of the package is still a value a program may keep and pass on, `f := bits.OnesCount64`, and a call through the value is an ordinary call.

## `math/rand`: a generator with a seed

`rand.New(seed1, seed2)` returns a `Rand`, a generator that gives the same numbers for the same two seed words, on every system and in every build. It is for a simulation, a test or a game, where a run must be repeatable.

```go
r := rand.New(2026, 79)
roll := r.IntN(6) ?? 0          // 0 to 5
chance := r.Float64()           // 0 up to, not including, 1
r.Shuffle(mut deck)             // the deck in a random order
order := r.Perm(6)              // 0 to 5 in a random order
```

| Method | What it returns |
|---|---|
| `Int()`, `Int64()` | a random `int` or `i64` that is not negative |
| `IntN(n)` | an `int?`: a number from 0 up to, not including, `n`, each as likely as another, or `None` when `n` is zero or negative |
| `Uint64()`, `Uint32()` | a random `u64` or `u32`, every value as likely as another |
| `Float64()`, `Float32()` | an `f64` or `f32` from 0 up to, not including, 1 |
| `NormFloat64()` | a number from the normal distribution with mean 0 and standard deviation 1: `mean + stddev*r.NormFloat64()` for another |
| `ExpFloat64()` | a number from the exponential distribution with rate 1, greater than 0: `r.ExpFloat64() / rate` for another rate |
| `Shuffle(xs)` | nothing: the elements of `xs` are put in a random order, every order as likely as another |
| `Perm(n)` | the numbers 0 to `n-1` in a random order, in a slice it allocates; no numbers when `n` is zero or negative |

`IntN` returns an option because a bound of zero leaves no number to return, and the library panics on no mistake a caller can make. `Perm` allocates its `n` numbers, and a count more than memory holds ends the program as any allocation that fails does. A program that knows its bound is positive writes `r.IntN(6) ?? 0`; one that draws an index, `xs[r.IntN(len(xs))?]`, hands the empty slice to its caller as `None` instead of indexing nothing.

`Shuffle` takes the slice itself, by `mut`, and exchanges its elements in place, so it shuffles a slice of any element, a string or a struct with a `Drop` as well as an `int`: nothing is copied.

A `Rand` is a plain struct of two words, the whole of its state, and it is copied as any struct of plain values is (chapter 5). A copy goes on from where the original was and gives the same numbers:

```go
r := rand.New(1, 2)
saved := r                             // the place to replay from
fmt.Println(r.Int() == saved.Int())    // true: the same number from both
```

That is how a program replays a sequence or tries two branches of a simulation from one point. To draw one sequence from several functions, lend the generator: a function that draws takes `r mut rand.Rand`, and the caller passes `mut r`. A `Rand` crosses into a task as any plain value does, and the task draws from its own copy.

The generator is PCG, the permuted congruential generator in its DXSM form with 128 bits of state, and the numbers are the ones Go's `math/rand/v2` gives for `rand.New(rand.NewPCG(seed1, seed2))`: a sequence a Go program recorded is the sequence a Snello program gets. One exception: a normal or exponential number from the far tail of its distribution, about one draw in two thousand, is computed with `math.Log`, and may differ from Go's in its last bit, as Go's own does between processors; it is the same on every system Snello runs on. What it gives can be worked out from what it gave. It is no source of secrets.

## `math/rand`: the package functions

`rand.Int`, `rand.IntN`, `rand.Int64`, `rand.Uint64`, `rand.Uint32`, `rand.Float64`, `rand.Float32`, `rand.NormFloat64`, `rand.ExpFloat64`, `rand.Shuffle` and `rand.Perm` are the same eleven with no generator to make and no seed:

```go
roll := rand.IntN(6) ?? 0
rand.Shuffle(mut players)
```

They draw from a source in the runtime that is keyed from the system's random bytes, and nobody can tell what they will give, from one run to the next or from the numbers before. The source is ChaCha8, the ChaCha stream cipher at eight rounds, as Go's package functions use: a program that draws a session identifier from `rand.Int()`, as programs do whatever a manual says, is not caught out.

Each thread has a generator of its own, so tasks draw with no lock and one task's numbers never slow another's. There is nothing to seed and nothing to share.

The key comes from the system's random bytes, which every system Snello runs on gives. Were a system to give none, the program would still run, on a key made of the clock: numbers that one who knows when the program started could work out, and no longer fit for an identifier that must not be guessed.

Use a `Rand` when a run must repeat, and the package functions everywhere else, but for a secret.

## `crypto/rand`: random bytes for secrets

A key, a token, a password reset link or a nonce must not be guessed by anyone, ever, and `crypto/rand` is where it comes from:

```go
import "crypto/rand"

key := make([]byte, 32)
rand.Read(mut key)?          // 32 bytes for a key
session := rand.Uint64()?    // 64 random bits
winner := rand.IntN(len(entries))? ?? return Err(noEntries())
```

`Read` fills the slice it is lent, `Uint64` gives 64 bits, and `IntN` a number below a bound, every one as likely as another, `None` for a bound of zero or less. The bytes come from the system's own generator: `getrandom` on Linux, which needs no system call on Linux 6.11 with glibc 2.41 or later, `arc4random_buf` on macOS and `ProcessPrng` on Windows, the sources Go's `crypto/rand` reads.

Each returns a `Result`. The system's generator cannot fail on any system Snello runs on once the system has started, but a system broken under a program could, and the library panics on nothing: the failure is an `Err` with the system's reason, `read crypto/rand: ...`. Handle it with `?`, so that a function never goes on with a key it never got.

`math/rand`'s package functions are fast and unpredictable too, and right for a die, a shuffle or a sample. Use `crypto/rand` for anything an attacker would profit from guessing.
