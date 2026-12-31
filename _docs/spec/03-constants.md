# Constants

A *constant* is a value the compiler computes when the program is compiled. A constant declaration names one, `const KB = 1 << 10`, at the top level of a file or inside a function; its grammar is given under [Declarations and scope](05-declarations.md). The compiler checks every constant where it is declared, so an overflow, a division by zero or a lost fraction in one is refused there, and nothing is computed for it when the program runs ([why](../design/00-syntax-conventions.md#constants)).

## Constant declarations

A constant declaration gives each name one value, a constant expression, and an optional type: `const Name T = value`. Several names take as many values, in order, `const Width, Height = 640, 480`. A declaration without a value is refused, `const X needs a value`, and so is one whose names and values differ in number, `assignment mismatch: 2 names but 1 values`.

The constant has the type the declaration writes, and the value must be assignable to it ([Assignability](04-types.md#assignability)); a declaration that writes none gives the constant the type of its value ([Types of constants](#types-of-constants)). A use of the constant's name is an expression of that type whose value is the constant's.

<!-- spec: declarations -->
```go
const KB = 1 << 10
const Limit u8 = 3 * 80
const Comma byte = ','
const Name = "snello"
const Greeting = "hello, " + Name
const Ratio = 2.5
const Large = KB > 1000 && !false
const Width, Height = 640, 480

const Missing int // ERROR "const Missing needs a value"
const Left, Right = 1 // ERROR "assignment mismatch: 2 names but 1 values"
```

A constant named `_`, the blank identifier, is checked as any other and names nothing.

## Constant expressions

A *constant expression* is one of:

- an integer, floating-point, rune or string literal;
- `true` or `false`;
- the name of a constant, of this package or, qualified, of another, `math.MaxInt8`, whose value is not a struct;
- a constant expression in parentheses;
- a unary `-`, `^` or `!` applied to a constant expression;
- a binary operator, `+ - * / %`, `& | ^ &^ << >>`, `== != < <= > >=` or `&& ||`, applied to two constant expressions;
- a conversion of a constant expression to a number type or a type declared over one, `f64(KB)`, `u8(Limit)`, `Celsius(21.5)`, or, of a string or a bool, to `string`, `bool` or a type declared over one of them, `Host("example")` for `type Host string`.

Nothing else is a constant expression: not a call, a built-in function's included, not a variable, an index, a slice, a field, a method, a composite literal inside an expression, `Some`, or `None`. A constant declaration whose value is not a constant expression is refused, naming the first part that is not constant: `f() is not constant`, `n is not constant`, `len(...) is not constant`. Nor is `==` or `!=` on a type that writes its own `Eq`, which it calls, `seven == eight is not constant`.

<!-- spec: declarations -->
```go
func f() int { return 1 }

var n = 3

const FromCall = f() // ERROR "f() is not constant"
const FromVariable = n // ERROR "n is not constant"
const Length = len("abc") // ERROR "len(...) is not constant"
const First = "abc"[0] // ERROR "[0] is not constant"
const Bigger = max(1, 2) // ERROR "max(...) is not constant"
```

The operators in a constant expression have the meaning and the operand types [Expressions](06-expressions.md) gives them; in particular both operands of a binary operator, a shift's included, have one type.

## Types of constants

There are no untyped constants: a constant expression is typed as every expression is. A literal takes the type its context gives it, the type the declaration writes, or the type of the operand on the other side of an operator; with no context, an integer literal is an `int`, a floating-point literal an `f64`, a rune literal a `rune`, and a string literal a `string`. `true` and `false` are constants of type `bool`, not literals, and take no other type. A constant of one type is not a value of another: `const MB i64 = KB * KB` is refused when `KB` is an `int`, and is written with conversions, `i64(KB) * i64(KB)` ([why](../design/01-language-design.md#what-snello-leaves-out)).

A constant's type must be a number type, `bool`, `string`, a type declared over one of these, `type Celsius f64`, or a struct type each field of which has such a type ([Struct constants](#struct-constants)). A value of any other type is refused, `a constant is a number, a bool, a string or a struct of them, not a []int`, and an option is not constant, `None is not constant`.

<!-- spec: declarations -->
```go
type Celsius f64
type Host string
type Flag bool

const KB = 1 << 10
const Boiling Celsius = 100.0
const Freezing = Celsius(0.0)
const Server = Host("example.org")
const Debug = Flag(true)
const Quiet = !Debug
const Kilo f64 = 1000

const MB i64 = KB * KB // ERROR "cannot use a value of type int as i64 in declaration"
const MB2 i64 = i64(KB) * i64(KB)
const Verbose Flag = true // ERROR "cannot use true (bool) as Flag in declaration"
const Mixed = 2.0 * KB // ERROR "mismatched types f64 and int in *"
const Ids = []int{1, 2} // ERROR "a constant is a number, a bool, a string or a struct of them, not a []int"
const Nothing int? = None // ERROR "None is not constant"
```

## Folding

The compiler computes a constant expression in the arithmetic of its type, each operation in turn, and holds each result to the type.

An integer operation is computed exactly, and its result must be a value of the type; one outside the type's range is refused, `constant 1099511627776 overflows i32`, as a literal outside it is, `300 overflows u8`, where the same operation when the program runs wraps. `/` truncates toward zero and `%` takes the sign of the dividend, so `-7 / 2` is `-3` and `-7 % 2` is `-1`. A division or a remainder by zero is refused, `division by zero`. `^x` is the bitwise complement within the type: `^u8(0x0F)` is `0xF0`, and on a signed type `^x` is `-x - 1`.

A shift count must not be negative, `negative shift count -1`. `x << n` is `x` times 2 to the `n`, which must be a value of the type; `x >> n` is `x` divided by 2 to the `n`, rounded toward minus infinity, so a right shift of a negative value by a count past its width is `-1`, and of any other value `0`.

A floating-point operation is the IEEE 754 operation of the type, `f64` or `f32`, rounded to the nearest value of the type, as the same operation is when the program runs, a negative zero included; an `f32` expression rounds each result to an `f32`. A floating-point literal is the `f64` nearest its text, and in an `f32` context the `f32` nearest that. A result too large for the type is refused, `constant 1e400 overflows f64`, so no constant is infinite or not a number. A division by zero is refused, `division by zero`, and `%` is not defined on floating-point types.

A comparison gives a `bool`; strings compare byte by byte, and `+` joins two strings. `&&` and `||` give the `bool` their operands give.

<!-- spec: declarations -->
```go
const Quotient = -7 / 2
const Remainder = -7 % 2
const Mask = ^u8(0x0F)
const Shifted = -8 >> 1
const Third f32 = 1.0 / 3.0
const Joined = "con" + "stant"
const Ordered = "apple" < "banana"

const Big i32 = 1 << 40 // ERROR "constant 1099511627776 overflows i32"
const Byte u8 = 300 // ERROR "300 overflows u8"
const Wrapped = u8(255) + 1 // ERROR "constant 256 overflows u8"
const Zero = 1 / 0 // ERROR "division by zero"
const FloatZero = 1.0 / 0.0 // ERROR "division by zero"
const Negative = 1 << -1 // ERROR "negative shift count -1"
const Huge = 1e308 * 10.0 // ERROR "overflows f64"
```

## Conversions in constants

A conversion in a constant expression keeps the value, and is refused when the target cannot hold it:

- an integer converted to an integer type must be a value of that type, `constant 300 overflows u8`;
- a floating-point value converted to an integer type must have no fraction, `constant 2.5 truncated to int`, and be a value of the type;
- an integer converted to a floating-point type is rounded to the nearest value of it, and one converted between `f64` and `f32` likewise, and the result must not be infinite;
- a string stays a string and a bool a bool, under the name of a type declared over one, and a conversion between a number and a string or a bool is refused, `constant 65 does not convert to string`: a rune does not become a string in a constant.

<!-- spec: declarations -->
```go
const KB = 1 << 10
const Large = 300

const Float = f64(KB)
const Whole = int(2.0)
const Narrow = u8(KB / 8)

const Lost = int(2.5) // ERROR "constant 2.5 truncated to int"
const Over = u8(Large) // ERROR "constant 300 overflows u8"
const Letter = string('A') // ERROR "constant 65 does not convert to string"
```

## Struct constants

A constant's value may be a struct literal each field of which is a constant expression or such a struct literal itself: `const Origin = Point{x: 0, y: 0}`. Each field is folded as a constant is, and a field the literal leaves out takes its default ([Default field values](04-types.md#default-field-values)) or its zero value.

A struct constant is a value only as a whole: it is no part of a constant expression, so `const Again = Origin` is refused, `Origin is not constant: a struct constant is no part of a constant expression`, and so is a field of it in a constant, `Origin.x is not constant`. Where a value is computed when the program runs, the constant is a value of its struct type, and its fields are read as any struct's are.

<!-- spec: declarations -->
```go
struct Point { x int; y int }

struct Size { width int; height int = 1 }

const Origin = Point{x: 0, y: 0}
const Unit = Size{width: 1}

const Again = Origin // ERROR "Origin is not constant: a struct constant is no part of a constant expression"
const Across = Origin.x // ERROR "Origin.x is not constant"

func moved() int {
	p := Origin
	return p.y + Origin.x + Unit.height
}
```

## Order of declarations

The top-level constants of a package may name each other in any order and from any of its files: a constant is computed the first time another constant, an array length or a type needs it. A type declared over another that a constant's type or conversion names is resolved the same way, so `const N Count = 4` may come before `type Count int`.

A constant whose value needs itself, directly or through other constants, is refused, `initialization cycle: A refers to itself`, the message naming each step of the chain.

<!-- spec: declarations -->
```go
const N Count = 4
type Count int

const Total = Part + 1
const Part = 2

const A = B // ERROR "initialization cycle: A refers to B, B refers to C, C refers to A"
const B = C
const C = A
const Again = Again + 1 // ERROR "initialization cycle: Again refers to itself"
```

A constant declared inside a function is computed where it is declared, and sees the constants declared before it, as a local variable does; one declared after it is not in scope.

<!-- spec: statements -->
```go
const Step = 2
const Twice = Step * 2
const Early = Later + 1 // ERROR "undefined: Later"
const Later = 3
_ = Twice
```

## Array lengths

The length of an array type, `[N]T`, is a constant expression of an integer type, whatever its type, whose value is at least zero ([Array types](04-types.md#array-types)). A length that is negative or not an integer is refused, `array length must be a non-negative integer constant, not -1`, and so is one that is not constant, `array length must be a non-negative integer constant: n is not constant`.

<!-- spec: declarations -->
```go
type Count int

const KB = 1 << 10
const N Count = 4

var block [N]byte
var table [2 * KB + 1]int
var small [u8(3)]bool

var n = 3
var negative [-1]int // ERROR "array length must be a non-negative integer constant, not -1"
var fraction [2.5]int // ERROR "array length must be a non-negative integer constant, not 2.5"
var variable [n]int // ERROR "array length must be a non-negative integer constant: n is not constant"
```

## Constants outside constant declarations

Only a constant's value, an array length and a field's default are folded. Any other expression is computed when the program runs, even when every operand of it is a constant: `x := KB * KB` is a multiplication of two `int`s that wraps at the type's width, and `q := 1 / 0` is accepted and panics when it runs, as a division by zero of variables does ([Errors and panics](10-errors-and-panics.md)). A literal is held to its type wherever it is written, `300 overflows u8`.

<!-- spec: statements -->
```go
const KB = 1 << 10
huge := KB * KB * KB * KB * KB * KB * KB
shifted := 1 << 70
var b u8 = 300 // ERROR "300 overflows u8"
_ = huge + shifted
_ = b
```
