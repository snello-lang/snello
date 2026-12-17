# 21. Constants

A constant is a value the compiler computes and writes into the program. It is declared with `const`, at the top level of a file or inside a function, and an array's length is one too:

```go
const KB = 1 << 10
const MB = KB * KB
const Limit u8 = 3 * 80
const Greeting = "hello, " + Name
const Name = "snello"

var buffer [4 * KB]byte
```

`compiler/internal/backendtest/testdata/constants.snello` is the program this chapter is cut from: every kind of constant, built and set beside the same arithmetic done at run time.

## Why it is there

A value that never changes belongs in one place, under a name, worked out once. Without constants it is a number copied by hand wherever it is needed, or a package variable that costs a load at every use and could be any value as far as the compiler knows. A constant gives the value a name, computes it while the program is compiled, and checks it there:

- **A value out of its type's range is a compile error.** `const Limit u8 = 300` is refused, `300 does not fit in a u8, which holds 0 to 255`. In C, `#define LIMIT 300` assigned to a `uint8_t` compiles with a warning and holds 44. Go refuses it too; Snello holds every constant to the same rule, a struct's field and an array's length included.
- **Division by zero, a lost fraction and a constant defined through itself are caught before the program runs**, each named in its message, not met as a crash or a wrong number in production.
- **One name, one value.** A limit, a size or a mask is changed in one place, and every use follows, the arrays it sizes among them: `var buffer [4 * KB]byte` grows when `KB` does.
- **No cost when the program runs.** The value is written into the program as a literal would be: nothing to compute at start-up, nothing to load, and the C compiler or LLVM sees a number it can fold further.

## What a constant is made of

A constant's value is a constant expression:

- literals: numbers, characters, `true` and `false`, strings;
- the names of other constants, of this package or another's, `math.MaxInt8`;
- the operators over numbers, `+ - * / %`, `& | ^ &^ << >>`, the unary `-` and `^`;
- the comparisons, `== != < <= > >=`, and `&& || !` over booleans;
- `+` joining strings;
- the conversions between number types, `f64(KB)`, `u8(Limit)`, `Celsius(100)` for a type declared over a number type;
- a string or a bool given another name of its kind, `Name("host")` for `type Name string`, which is how an attribute over a string is written (chapter 25);
- parentheses.

Nothing else is constant, since its value is known only when the program runs. A call, a variable, an element of a slice, `len` and a conversion of a number to a string, `string('A')`, are refused, each with its reason: the part that is not constant, or `constant 65 does not convert to string`:

```go
const n = size()        // size() is not constant
const m = count * 2     // count is not constant: count is a var
```

Such a value is a `var`, which takes any value and is made the first time it is used.

A constant is a number, a boolean or a string, or a type declared over one of them. A struct whose fields are constant expressions is a constant too, `const Origin = Point{x: 0, y: 0}`, and is read by its fields where it is used; it is a value only as a whole, so it is no part of another constant's expression, and an array or a slice is never a constant.

## Its type

A constant's literals take their type from the constant, as every literal takes its type from its context: `Limit` above is a `u8`, and `KB` is an `int`, since nothing says otherwise. A float literal is an `f64`, a character a `rune`, unless the constant gives another type: `const Comma byte = ','` is a `byte`, which `WriteByte` takes and a byte of a string compares with, as `encoding/json` names JSON's punctuation. Arithmetic is between values of one type, as everywhere, so `const MB i64 = KB * KB` is refused while `KB` is an `int`, `MB is an i64, and KB * KB is an int`, and is written `i64(KB) * i64(KB)`.

## How it is computed

The compiler works the value out in the arithmetic of the constant's type, one operation at a time, and refuses a value the type cannot hold. Arithmetic on variables wraps at run time, but a constant is a number written down, and one written past its type is a mistake:

| Refused | The message |
|---|---|
| `const Narrow i32 = 1 << 40` | `1099511627776 does not fit in an i32, which holds -2147483648 to 2147483647` |
| `const Below u8 = 1 - 2` | `-1 does not fit in a u8, which holds 0 to 255` |
| `const Halved = KB / 0`, `KB % 0` | `division by zero` |
| `const Back = 1 << -1` | `negative shift count -1` |
| `const Cut = int(2.5)` | `constant 2.5 truncated to int`: a conversion keeps the value |
| `const Byte = u8(KB)` | `1024 does not fit in a u8, which holds 0 to 255` |
| `const Far = 1e308 * 10.0` | `1e308 * 10.0 does not fit in an f64`: no constant is infinite |

An integer is computed exactly: a division truncates toward zero, a remainder has the sign of the number divided, `>>` keeps the sign, and `^` flips the bits of the type's width, so `^u8(0x0f)` is `240`. A float is computed as the processor computes it, rounded to `f64` or to `f32` after each operation, so `const Third f32 = 1.0 / 3.0` is the same `f32` as `f32(one) / f32(three)` on variables, to the bit, and `-0.0` stays a negative zero. An integer converted to a float is rounded to the nearest float. A comparison gives a `bool`.

Only a constant and an array length are computed by the compiler. Anything else is ordinary arithmetic, done when the program runs: `x := KB * KB` multiplies two `int`s at run time, and wraps if it must.

## Order

The constants at the top level of a package may be declared in any order and in any of its files: `Greeting` above uses `Name`, declared after it, and a constant may have a type declared after it, `const N Count = 4` before `type Count int`. The compiler computes each constant the first time something needs it. A constant that needs its own value, by itself or through others, is refused with the chain:

```go
const A = B + 1  // initialization cycle: A refers to B, B refers to A
const B = A * 2
```

A constant inside a function sees only what is declared before it, as a variable there does. `const _ = KB * 4` is checked like any other and written nowhere.

A package variable declared without a type takes the type of its value, which is known once its declaration has been checked, in the order of the files. `var twice = limit * 2` before `var limit = 3` is refused, `limit is used before its type is known: declare limit before this, or with its type`. Declare `limit` first, or with its type, `var limit int = 3`.

## Array lengths

An array's length is a constant expression of any integer type, at least zero:

```go
const Size = 3
var cells [Size]int
var wide [2 * Size + 1]byte
```

A length that is not constant is refused, `array length must be a non-negative integer constant: n is not constant`, and so is a negative one or a float.

## Memory safe, no collector

A constant is computed by the compiler and written into the program. Nothing is allocated, owned or freed for it, and nothing about it happens when the program runs.
