# Types

A type sets the values a variable, a parameter, a field or an expression may hold, the operations on them, and whether a value of it is copied or moved ([Ownership and borrowing](08-ownership.md#copy-types)). A type is written by its name, a predeclared type, a declared type or a type parameter, or by a *type literal* that builds it from other types.

```ebnf
Type           = PrefixedType | OptionType .
PrefixedType   = PointerType | BorrowType | CoreType .
CoreType       = TypeName [ TypeArgs ] | "Self" | ArrayType | SliceType | MapType |
                 ChanType | FunctionType | TupleType .
TypeName       = identifier | QualifiedIdent | PartType .
QualifiedIdent = identifier "." identifier .
TypeArgs       = "<" TypeArg { "," TypeArg } ">" .
TypeArg        = Type | int_lit | "(" Expression ")" .
```

A `TypeName` names a type in scope, or, qualified by a package's name, a type that package exports, `http.Request`; a `PartType`, `f.type`, is the type of a part a loop over a type's parts reaches ([compile-time reflection](09-traits-and-generics.md#compile-time-reflection)). A name that is not a type is refused, `count is not a type`. `Self` is the type that implements a trait, and is written only inside one, `Self is only defined inside a trait` ([Traits and generics](09-traits-and-generics.md)).

The *named types* are the predeclared types, the declared types and the type parameters; every other type is a type literal. Each type has an *underlying type*: a predeclared type and a type literal are their own, a struct, an enum or a trait is the one its declaration declares, and a type declared over another, `type Celsius f64`, has the underlying type of the type it is declared over.

## Number types

The number types are predeclared:

| Type | Values |
|---|---|
| `i8` | the signed integers of 8 bits, -128 to 127 |
| `i16` | the signed integers of 16 bits, -32768 to 32767 |
| `i32` | the signed integers of 32 bits, -2147483648 to 2147483647 |
| `i64` | the signed integers of 64 bits, -9223372036854775808 to 9223372036854775807 |
| `int` | the signed integers of 64 bits, as `i64`'s |
| `u8` | the unsigned integers of 8 bits, 0 to 255 |
| `u16` | the unsigned integers of 16 bits, 0 to 65535 |
| `u32` | the unsigned integers of 32 bits, 0 to 4294967295 |
| `u64` | the unsigned integers of 64 bits, 0 to 18446744073709551615 |
| `uint` | the unsigned integers of 64 bits, as `u64`'s |
| `f32` | the IEEE 754 binary32 floating-point numbers |
| `f64` | the IEEE 754 binary64 floating-point numbers |

`byte` is another name for `u8` and `rune` another name for `i32`: the same types, not types declared over them. `int` and `i64` are two types, and so are `uint` and `u64`. `int` is the type of a length, a capacity and an index ([why](../design/05-standard-library.md#number-types)).

A signed integer is held in two's complement. Integer arithmetic wraps at its type's width when the program runs, the least value of a signed type divided by -1 giving the least value and a remainder of zero, and an integer division or remainder by zero panics; floating-point arithmetic is IEEE 754's, where a division by zero gives an infinity or a NaN. No number converts to another type by itself: two operands of different number types are refused, `mismatched types i32 and i64 in +`, and are converted by a [conversion](#conversions).

<!-- spec: declarations -->
```go
func widths(a i32, b i64, c byte, r rune) i64 {
	var d u8 = c
	var e i32 = r
	_ = d + 1
	_ = e + 1
	return i64(a) + b
}

func mixed(a i32, b i64) i64 {
	return a + b // ERROR "mismatched types i32 and i64 in +"
}
```

## Booleans

`bool` is the predeclared type of a condition. Its values are the predeclared constants `true` and `false`.

## Strings

`string` is the predeclared type of text: an immutable sequence of bytes, by convention the UTF-8 of the text, though nothing requires a string to be valid UTF-8. Its length is its number of bytes, `len(s)`, and the byte at index `i` is `s[i]`, a `byte` ([Expressions](06-expressions.md)). A string's bytes are never changed: a new string is made by `+`, a conversion or a method.

## The other predeclared types

`Ordering` is a predeclared enum with the variants `Less`, `Equal` and `Greater`, what a `Cmp` method gives ([Traits and generics](09-traits-and-generics.md)).

The predeclared names `any` and `local` name types a program does not write: `any is only the type of a variadic parameter, ...ref any` of the functions of `fmt` that print values with no format, which have no body: the compiler writes each call by its arguments' own types, so no value of type `any` exists when the program runs, and `local is a field of the standard library's types that stay in their task`.

<!-- spec: declarations -->
```go
func ordered(a int, b int) bool {
	return a.Cmp(ref b) == Less
}

var value any // ERROR "any is only the type of a variadic parameter, ...ref any"
```

## Array types

```ebnf
ArrayType   = "[" ArrayLength "]" Type .
ArrayLength = Expression .
```

An array `[N]T` holds `N` values of its element type `T`, in order. The length is part of the type, and is a constant expression of an integer type whose value is at least zero ([Array lengths](03-constants.md#array-lengths)), or, in a generic declaration, a length parameter, whose instance gives the length ([Length parameters](09-traits-and-generics.md#length-parameters)). An array whose element type holds a borrow, `[2]ref string`, holds what its elements borrow and is a borrow itself, declared with its elements, since a borrow has no zero value ([Slices and arrays of borrows](08-ownership.md#slices-and-arrays-of-borrows)). An array is Copy when its element type is ([Copy types](08-ownership.md#copy-types)).

## Slice types

```ebnf
SliceType = "[" "]" Type .
```

A slice `[]T` holds any number of values of its element type `T`, in order, and owns them; its length changes as it grows and shrinks. A slice whose element type holds a borrow, `[]ref T`, `[]mut T` or a slice of a struct that holds one, owns the borrows and not what they borrow: it holds what its elements borrow and is a borrow itself ([Slices and arrays of borrows](08-ownership.md#slices-and-arrays-of-borrows)). A slice is not Copy.

## Map types

```ebnf
MapType = "map" "[" Type "]" Type .
```

A map `map[K]V` holds one value of the value type `V` for each of a set of distinct keys of the key type `K`, and owns its keys and values. The key type implements `Hash` ([Traits and generics](09-traits-and-generics.md)), `[]int cannot be a map key: it does not implement Hash`; `f32` and `f64` do not, since a NaN equals nothing, `f64 cannot be a map key`, and is not a trait type, `cannot be a map key: a trait value cannot be one`. A key may be a `ref` of such a type, `map[ref string]int`, and not a `mut` borrow, `mut string cannot be a map key: it does not implement Hash`. A map whose key type or value type holds a borrow, `map[ref string]int` or `map[string]ref User`, holds what its keys and its values borrow and is a borrow itself ([Maps of borrows](08-ownership.md#maps-of-borrows)). A map is not Copy.

<!-- spec: declarations -->
```go
trait Shape { func (s ref Self) Area() f64 }

var counts map[string]int
var byID map[int][]string
var bySlice map[[]int]int // ERROR "[]int cannot be a map key: it does not implement Hash"
var byShape map[Shape]int // ERROR "Shape cannot be a map key: a trait value cannot be one"
var borrowed map[string]ref int // ERROR "borrowed cannot be a package variable: ref int is a borrow"
var byChange map[mut string]int // ERROR "mut string cannot be a map key: it does not implement Hash"
```

## Channel types

```ebnf
ChanType = ( "chan" | "chan" "<-" | "<-" "chan" ) Type .
```

A channel type is the type of a handle on a channel, through which tasks hand values of its element type to each other. Its direction is part of the type: a `chan T` handle sends and receives, a `chan<- T` only sends, and a `<-chan T` only receives. A `<-` written right after `chan` is that channel's direction, so `chan <-chan int` is `chan<- chan int`, a sending handle of handles; a handle of receiving handles is written with parentheses, `chan (<-chan int)`. A `chan T` is assignable where a handle of either direction with the same element type is wanted ([Assignability](#assignability)); a directional handle converts to no other direction.

The element type of a channel is `Send` and holds no borrow, `a channel cannot carry a borrow`, `a channel cannot carry rc.Rc<int>: rc.Rc<int> stays in its task` ([Tasks and the memory model](11-tasks-and-memory-model.md)). A channel that carries only a signal carries the unit, `chan ()`. A channel handle is not Copy, and has no zero value ([why](../design/00-syntax-conventions.md#a-channel-ends-by-ownership)).

<!-- spec: program -->
```go
package main

import "rc"

func produce(out chan<- int) {
	out <- 1
}

func main() {
	ch := make(chan int, 1)
	produce(ch.Clone())
	var receiving <-chan int = ch
	_ = receiving
	handles := make(chan (<-chan int), 1)
	_ = handles
	signals := make(chan (), 1)
	signals <- ()
	shared := make(chan rc.Rc<int>) // ERROR "a channel cannot carry rc.Rc<int>: rc.Rc<int> stays in its task"
	_ = shared
}
```

## Pointer types

```ebnf
PointerType = "*" PrefixedType .
```

A pointer `*T` is the one owner of a value of type `T` on the heap, which `&e` makes from the value of `e`. It is not Copy, and a pointer is never null: there is no `nil`, and a pointer that may be absent is an option, `*T?`. The type a pointer points at holds no borrow, `a pointer cannot hold a borrow`. A type holds itself through a pointer, `next *Node?` ([why](../design/00-syntax-conventions.md#heap-allocation)).

## Borrow types

```ebnf
BorrowType = ( "ref" | "mut" ) PrefixedType .
```

`ref T` is the type of a shared borrow of a value of type `T`, through which the value is read; `mut T` is the type of an exclusive borrow, through which it is read and changed. `ref x` and `mut x` make them; where a borrow lives, what it lends and what it freezes are given under [Ownership and borrowing](08-ownership.md#borrows). A `ref` borrow is Copy and a `mut` borrow is not.

A borrow of a borrow is a borrow of its target: `ref (ref T)` and `ref (mut T)` are the type `ref T`. `mut` of a borrow type is refused, `cannot write mut of a borrow type` ([A borrow of a borrow](08-ownership.md#a-borrow-of-a-borrow)).

A borrow is held by a variable, a parameter, a result, or a part of a struct, an enum, a tuple, an option or a result, which then holds a borrow itself; owned data does not hold one ([Values that hold borrows](08-ownership.md#values-that-hold-borrows)). A borrow type has no zero value; a borrow that may be absent is an option, `ref T?`.

<!-- spec: declarations -->
```go
func first(xs ref []int) ref int? {
	return xs.First()
}

func bump(n mut int) {
	*n += 1
}

func lend() {
	n := 1
	bump(mut n)
	var r ref mut int = mut n
	var shared ref int = r
	_ = shared
}

func widen(m mut ref int) {} // ERROR "cannot write mut of a borrow type"
```

## Option types

```ebnf
OptionType = PrefixedType "?" .
```

An option `T?` holds a value of type `T` or nothing: `Some(v)` or `None`, the two variants of an enum the language knows. It owns the value it holds. There is no other name for the type: `Option<int>` is refused, `undefined: Option`.

`?` applies to the whole pointer or borrow before it, and to the element inside a container, since a container's element is a whole `Type`: `*Node?` is an optional pointer, `ref T?` an optional borrow, `[]int?` a slice of optional integers, `map[K]V?` a map of optional values, `chan T?` a channel of optional values and `func() int?` a function that returns an optional. A whole container or function is made optional in parentheses, `([]int)?`, `(func() int)?`, and an option of an option is `(T?)?` ([why](../design/00-syntax-conventions.md#grammar-rules-decided-by-the-parser)). An option is Copy when `T` is.

<!-- spec: statements -->
```go
each := []int?{Some(1), None}
var whole ([]int)? = None
var nested (int?)? = Some(None)
var next *int? = None
_ = each
_ = whole
_ = nested
_ = next
```

## Tuple types

```ebnf
TupleType = "(" [ Type { "," Type } [ "," ] ] ")" .
```

A tuple `(T1, T2, ...)` of two or more types holds one value of each, in order; a tuple value is written `(1, "one")`, and several results of a function are one tuple. `()` is the *unit*, the tuple of no types, whose one value is written `()`: the result of a function that returns nothing. One type in parentheses is that type, `(int)` is `int`, and a comma may follow the last type. A tuple is Copy when every element type is.

<!-- spec: statements -->
```go
var pair (int, string) = (1, "one")
var unit () = ()
var plain (int) = 5
n, word := pair
_ = unit
_ = plain + n
_ = word
```

## Function types

```ebnf
FunctionType = "func" Parameters [ Result ] .
```

A function type is the type of a function value: the types of its parameters, each with its `ref` or `mut` where it borrows and its `keep` where it is kept, the form of a variadic last parameter, and its result type. A function with no result has the result `()`, and several results are one tuple, `func() (int, string)`. Parameter names may be written in a function type, `func(x int) int`, and are no part of it.

The last parameter may be variadic, in one of two forms ([why](../design/00-syntax-conventions.md#variadic-functions)): `...T`, which the function receives as an owned `[]T`, and `...ref T`, which it receives as a `ref []T` lent for the call. `...mut T` is refused, `a variadic parameter is ...T or ...ref T, not ...mut T`, and so is `...` before any parameter but the last, `can only use ... with the final parameter`. A variadic function's type is its own: `func(...int) int` is not `func([]int) int`.

A function value is Copy ([Copy types](08-ownership.md#copy-types)); a closure that captures by borrow is itself a borrow ([Closures](08-ownership.md#closures)). A function type has no zero value.

<!-- spec: declarations -->
```go
func sum(xs ...int) int {
	total := 0
	for _, x := range xs {
		total += x
	}
	return total
}

func join(separator string, parts ...ref string) string {
	return separator.Clone()
}

func apply(f func(x int) int, v int) int {
	return f(v)
}

func takes(xs ...mut int) {} // ERROR "a variadic parameter is ...T or ...ref T, not ...mut T"

func variadic() {
	var f func(...int) int = sum
	var g func(string, ...ref string) string = join
	var h func([]int) int = sum // ERROR "cannot use sum (func(...int) int) as func([]int) int in declaration"
	_ = f
	_ = g
}
```

## Struct types

A struct type is declared by `struct`, with its fields, each a name and a type ([Declarations and scope](05-declarations.md)); a struct type exists only by its declaration, and the word `struct` in a type is refused, `a struct is declared with a name, struct Name { ... }; a value that carries nothing is ()`. A struct is a named type. Its field names are distinct, `duplicate field x`. A field may declare a default value ([Default field values](#default-field-values)).

A struct's alignment is its widest field's, and its size is its fields' at their alignments, rounded to it. The predeclared attribute `Align` ([Attributes](05-declarations.md#attributes)) gives a struct an alignment of its own, a power of two from 1 to 128, a cache line: the struct's alignment is the greater of it and its fields', its size is rounded to that alignment, and every placement of a value of it honours it, a local, a package variable, a field, an array's or a slice's element, and every block the runtime allocates for one. A struct holding an aligned struct as a field takes its alignment. An aligned struct is not a variant's field nor a `Result`'s value or error, whose payload is words at a fixed offset, `an aligned struct is not a variant's field: hold it in a struct, an option or a tuple`.

A struct does not contain itself, through its fields or the fields of the structs it holds, but through a pointer, a slice or a map: `invalid recursive type Loop: it contains itself; hold it through a pointer, *Loop`. A struct with a field that holds a borrow holds one itself ([Values that hold borrows](08-ownership.md#values-that-hold-borrows)), and a struct is Copy when every field is and it does not implement `Drop` ([Copy types](08-ownership.md#copy-types)).

<!-- spec: declarations -->
```go
struct Node {
	value int
	next  *Node?
}

struct Labeled {
	node  Node
	label string
}

struct Loop { next Loop } // ERROR "invalid recursive type Loop: it contains itself; hold it through a pointer, *Loop"

struct Twice { x int; x string } // ERROR "duplicate field x"
```

<!-- spec: declarations -->
```go
var empty struct{} // ERROR "a struct is declared with a name, struct Name { ... }; a value that carries nothing is ()"
```

## Enum types

An enum type is declared by `enum`, with its variants, each a name with fields or with none ([Declarations and scope](05-declarations.md)). A value of an enum is one of its variants, with a value for each of that variant's fields. An enum is a named type, and is not a number: it converts to no other type, `cannot convert State to int`. A variant's field holds one value and is not variadic.

<!-- spec: declarations -->
```go
enum State {
	Idle
	Busy(jobs int)
}

func number(s State) int {
	return int(s) // ERROR "cannot convert State to int"
}
```

## Trait types

A trait's name used as a type is the type of a *trait value*: a value of any declared type that implements the trait, which the trait value owns, and whose methods it calls through the trait ([Traits and generics](09-traits-and-generics.md)). A value of such a type becomes a trait value where one is wanted ([Assignability](#assignability)); a borrow does not, `a trait value is made from an owned value, not a borrow`, and a type that holds a borrow does not either. A trait value is not Copy, has no zero value, and is no map key.

An instance of a generic trait with every argument given, `Listener<Order>`, is a type, and each instance is its own: a `Listener<int>` is no `Listener<string>`. A generic trait's name without its arguments is no type, `Listener is a generic trait: as a type it takes its arguments, Listener<...>`, and an argument that holds a borrow is refused, `a trait value cannot hold a borrow` ([why](../design/00-syntax-conventions.md#an-instance-of-a-generic-trait-as-a-type)).

<!-- spec: declarations -->
```go
trait Shape { func (s ref Self) Area() f64 }

struct Circle impl Shape { r f64 }

func (c ref Circle) Area() f64 { return 3.0 * c.r * c.r }

struct Square { side f64 }

trait Listener<E> { func (l mut Self) On(e ref E) }

struct Audit impl Listener<int> { seen int }

func (a mut Audit) On(e ref int) { a.seen += 1 }

func shapes() {
	var all []Shape = []Shape{Circle{r: 1.0}}
	var listeners []Listener<int> = []Listener<int>{Audit{seen: 0}}
	c := Circle{r: 2.0}
	var lent Shape = ref c // ERROR "a trait value is made from an owned value, not a borrow"
	var square Shape = Square{side: 1.0} // ERROR "Square does not implement Shape"
	_ = all
	_ = listeners
}

func generic(l Listener) {} // ERROR "Listener is a generic trait: as a type it takes its arguments, Listener<...>"
```

## Result types

`Result<T, E>` is the predeclared type of a value of `T` or an error of `E`: `Ok(v)` or `Err(e)`, the two variants of an enum the language knows ([Errors and panics](10-errors-and-panics.md)). It takes exactly two type arguments, `Result takes two type arguments: Result<T, E>`. A program that declares a type named `Result` of its own shadows it, as any declaration shadows a predeclared name. A result is Copy when `T` and `E` both are.

<!-- spec: declarations -->
```go
func parse(text ref string) Result<int, string> {
	if len(text) == 0 {
		return Err("empty".Clone())
	}
	return Ok(len(text))
}

func half(r Result<int>) {} // ERROR "Result takes two type arguments: Result<T, E>"
```

## Instances of generic types

A generic struct, enum or declared type, declared with type parameters, is a type only with its arguments written or inferred: `List<int>` is the *instance* of `List` with `int` for its parameter ([Traits and generics](09-traits-and-generics.md)). An instance takes one argument for each parameter, `List takes 1 type argument: List<T>`, and a type that is not generic takes none, `IDs is not generic: write IDs`. Two instances of one declaration with identical arguments are one type. A length parameter takes a length, an integer literal, a constant's name or a constant expression in parentheses, a parenthesized argument read as an expression when it holds a literal or an operator outside an array's length and a type's arguments and as a tuple type otherwise, `Ring<byte, 1024>`, `Ring<byte, (1 << 10)>`, where the other parameters take types ([length parameters](09-traits-and-generics.md#length-parameters)).

<!-- spec: declarations -->
```go
struct List<T> { items []T }

type IDs []int

var numbers List<int> = List<int>{items: []int{}}
var pairs List<int, string> // ERROR "List takes 1 type argument: List<T>"
var wrong IDs<int> // ERROR "IDs is not generic: write IDs"
```

## Declared types

`type Name T` declares a new named type whose underlying type is `T`'s ([Declarations and scope](05-declarations.md)). Its values are made and used as `T`'s are: it keeps `T`'s literals and operators, a struct's fields, and the methods the language gives the predeclared type under it, a string's `ToUpper` or an integer's `Abs`. It has none of the methods declared for `T` when `T` is itself a declared type, and it has its own methods and implements what its declaration lists after `impl`. A value of one type is not a value of the other: they convert to each other by a [conversion](#conversions), `Celsius(21.5)`, `f64(c)` ([why](../design/00-syntax-conventions.md#types)).

`type` declares nothing else: a struct, an enum and a trait are declared by their own keywords, `type Node struct { ... }` is refused, `a struct or enum declaration is spelled 'struct Node {' or 'enum Node {'`, and there is no alias, `type A = B`.

<!-- spec: declarations -->
```go
type Celsius f64

func (c Celsius) Fahrenheit() f64 { return f64(c) * 9.0 / 5.0 + 32.0 }

type Reading Celsius

type Name string

func declared() {
	var c Celsius = 21.5
	warmer := c + 1.5
	f := warmer.Fahrenheit()
	upper := Name("host").ToUpper()
	var r Reading = 3.0
	_ = r.Fahrenheit() // ERROR "Fahrenheit is not a field or method of Reading"
	var x f64 = c // ERROR "cannot use c (Celsius) as f64 in declaration"
	_ = f
	_ = upper
}
```

<!-- spec: declarations -->
```go
type Node struct { value int } // ERROR "a struct or enum declaration is spelled 'struct Node {' or 'enum Node {'"
```

## Type identity

Two types are *identical* when they are the same type:

- A named type is identical only to itself: two declarations declare two types, however alike they are written. An instance of a generic type is identical to an instance of the same declaration whose type arguments are identical, pairwise. `byte` is `u8`, and `rune` is `i32`.
- Two type literals are identical when they are of the same form and their parts are identical: arrays of the same length and identical elements; slices, pointers and options of identical elements; maps of identical keys and identical values; channels of the same direction and identical elements; borrows of the same kind, `ref` or `mut`, of identical targets; tuples of as many elements, identical in order; results of identical value and error types; function types of as many parameters, each marked `keep` in both or in neither, of identical types in order, with the same variadic form and identical results, whatever the parameters' names.

## Assignability

A value of type `V` is *assignable* to a place of type `T`, a variable, a field, an element, a parameter or a result, when:

1. `V` and `T` are identical;
2. `V` and `T` have identical underlying types and at least one of them is not a named type, so a `[]string` goes where a `type Names []string` is wanted, and back;
3. `V` is a channel type of both directions, or a type declared over one, and `T` a channel type of the same element in one direction; and a `ref` of the one where a `ref` of the other is wanted;
4. `V` is `mut E` and `T` is `ref E`, or `V` and `T` are function types that differ in this alone, that `T` marks `keep` a parameter `V` does not;
5. `T` is `ref E` and `V` is assignable to `E`: the value is lent to the place, as [Borrows](08-ownership.md#borrows) gives;
6. `T` is `ref E` and `V` is `*E`, `ref *E` or `mut *E`, or `T` is `mut E` and `V` is `mut *E`: what the pointer holds is lent;
7. `T` is `ref U`, `V` is `ref D` or `mut D`, `D` is a declared type, and `U`, its underlying type, is not a named type: the declared value is read as its underlying type;
8. `V` is `ref E` or `mut E`, `E` is Copy, and `E` is assignable to `T`: the value is read through the borrow;
9. `T` is a trait type and `V` a declared type that implements the trait and holds no borrow: the value becomes a trait value, moved into it, or copied when it is Copy;
10. `V` is the type of an expression that does not return, a call of `panic` among them, which is assignable to every type.

Anything else is refused, `cannot use c (Count) as int in declaration`, the message naming the value, the type wanted and the role of the place; for a trait type it says why, `Square does not implement Shape`.

<!-- spec: declarations -->
```go
type Count int
type Names []string
type Ints []int

func total(xs ref []int) int { return len(xs) }

func grow(xs mut []int) { xs.Push(1) }

func assign(out chan<- int, n Names) {
	var plain []string = n
	var again Names = plain
	ch := make(chan int)
	var sending chan<- int = ch
	k := 5
	var lent ref int = k
	var read int = lent
	boxed := &k
	var through ref int = boxed
	ids := Ints([]int{1, 2})
	sized := total(ref ids)
	var number int = if k > 0 { k } else { return }
	var c Count = 3
	var i int = c // ERROR "cannot use c (Count) as int in declaration"
	grow(mut ids) // ERROR "cannot use a value of type mut Ints as mut []int in argument"
	_ = again
	_ = sending
	_ = read
	_ = through
	_ = sized
	_ = number
}
```

## Conversions

A conversion `T(x)` gives the value of `x`, one expression, as a value of type `T` ([Expressions](06-expressions.md)). It is allowed:

- **Between number types.** An integer converted to an integer type keeps its low bits, extended by zeros or by its sign, as the source is unsigned or signed, when the target is wider; a floating-point value converted to an integer type drops its fraction, rounding toward zero, a value past the target's range giving the nearest end of it and a NaN zero; an integer converted to a floating-point type, and a floating-point value to the other floating-point type, round to the nearest value. A constant conversion is held to keep the value ([Conversions in constants](03-constants.md#conversions-in-constants)).
- **Between types of identical underlying types**, not both number types: a declared type and its underlying type, `Celsius(21.5)`, `f64(c)`; two types declared over identical types; two structs whose fields have the same names and identical types, in order. The conversion gives the value itself under the other type, which moves a value that is not Copy ([Moves](08-ownership.md#moves)). When the two types differ and either has no zero value but for the defaults it declares and its type parameters, it is refused, `has no zero value, so it converts to and from no other type`; a generic type is converted to with its type arguments, `Pair<int>((1, 2))`.
- **Between `string` and `[]byte`**, both ways, which copies the bytes into a new value and leaves the operand with its owner, an implementation giving the new value the operand's bytes in place of a copy where no code reads the operand after the conversion, which no program can tell apart; and **from a `rune` or a `[]rune` to a `string`**, its UTF-8, a value that is not a code point written as U+FFFD. An integer of a type other than `rune` does not convert to a string, `cannot convert int to string`, and a string does not convert to `[]rune`, whose runes `s.Runes()` gives.

A borrow of a Copy value converts as the value it reads. A conversion of a borrow of a value that is not Copy, `ref x` or `mut x`, gives a *view*, a borrow of the same kind of the same value as the other type, lending what the operand lends and owning nothing. Reading a value of a declared type as its underlying type is any package's, `string(ref name)`, `[]int(ref ids)`; seeing a borrowed value as a declared type, and a `mut` view of a declared type as another, are the declaring package's alone, `cannot convert ref string to json.Name: only package json, which declares Name, may see a value as one`. A borrowed `Opaque` struct is seen as another type by its own package alone, by `ref` as by `mut` ([Opaque structs](09-traits-and-generics.md#opaque-structs)) ([why](../design/00-syntax-conventions.md#traits)).

Every other conversion is refused, `cannot convert State to int`; a trait type is no conversion's target, `cannot convert Circle to Shape`, since an assignment makes a trait value ([Assignability](#assignability)).

<!-- spec: declarations -->
```go
type Celsius f64
type Fahrenheit f64
type Name string
type IDs []int
type Other []int

struct Point { x int; y int }
struct Pair { x int; y int }
struct Box { p *int }
type Boxed Box

func conversions(c Celsius, n Name, b Box) {
	f := Fahrenheit(c)
	raw := f64(c)
	whole := int(raw)
	small := u8(whole)
	text := string(n)
	bytes := []byte(text)
	back := string(bytes)
	letter := string('A')
	word := string([]rune{'h', 'i'})
	ids := IDs([]int{1, 2})
	other := Other(ids)
	plain := []int(other)
	view := []int(ref plain)
	pair := Pair(Point{x: 1, y: 2})
	number := string(65) // ERROR "cannot convert int to string"
	runes := []rune(back) // ERROR "cannot convert string to []rune"
	truth := bool(small) // ERROR "cannot convert u8 to bool"
	boxed := Boxed(b) // ERROR "cannot convert Box to Boxed: Boxed has no zero value, so it converts to and from no other type"
	_ = f
	_ = letter
	_ = word
	_ = view
	_ = pair
}
```

<!-- spec: program -->
```go
package main

import "encoding/json"

func main() {
	host := "example.org".Clone()
	owned := json.Name(host.Clone())
	read := string(ref owned)
	seen := json.Name(ref host) // ERROR "cannot convert ref string to json.Name: only package json, which declares Name, may see a value as one"
	_ = read
	_ = seen
}
```

## Zero values

A type's *zero value* is the value a variable of it starts with when it is declared without one. A type has a zero value only when that value is a real value of the type ([why](../design/00-syntax-conventions.md#zero-values)):

| Type | Zero value |
|---|---|
| a number type | `0` |
| `bool` | `false` |
| `string` | `""` |
| `T?` | `None`, whatever `T` is |
| `[]T`, `map[K]V` | empty, whatever the element |
| `[N]T` | `N` zero values of `T` |
| a tuple | the zero value of each element |
| a struct that declares no default | the zero value of each field |
| an enum | its first variant, with the zero value of each of its fields |
| `Result<T, E>` | `Err` of `E`'s zero value |
| a declared type | its underlying type's |

These types have none:

- a pointer `*T`, a borrow `ref T` or `mut T`, a channel type, a function type and a trait type;
- a type that implements `Drop` ([Types that implement Drop](08-ownership.md#types-that-implement-drop));
- a struct that implements `Opaque` ([Opaque structs](09-traits-and-generics.md#opaque-structs));
- a type parameter;
- a struct with a field that declares a default ([Default field values](#default-field-values));
- an enum with no variants;
- an array of any length, zero included, whose element type has none, a tuple or a struct with a part of a type that has none, an enum whose first variant has a field of one, and a `Result` whose error type has none.

Every way of making a zero value refuses a type without one, with what to write instead:

- a declaration without a value, `cannot declare p without a value: *int has no zero value; give it one, or declare it *int?`, and later assignments do not stand for the value;
- a struct literal that leaves out a field of such a type with no default, `missing field p in a Box literal: *int has no zero value`;
- an array literal with fewer elements than the length, `too few elements for [3]*int: 1 of 3, and *int has no zero value for the rest`;
- `make` with a length that is not the literal `0`, `make cannot fill a []*int: *int has no zero value`;
- a map read whose value type has none, `cannot read m["a"]: *int has no zero value for a key the map does not hold; use m.Get("a")`, and a write of part of such an entry, `cannot write through`;
- `take` of a place of such a type ([Moving out of a borrow or an element](08-ownership.md#moving-out-of-a-borrow-or-an-element));
- a conversion to or from such a type ([Conversions](#conversions)).

<!-- spec: declarations -->
```go
struct Box { p *int }

enum State { Idle; Busy(jobs int) }

enum Link { Closed; Open(p *int) }

enum Held { Holding(p *int); Released }

func zeros(m map[string]*int) {
	var n int
	var s string
	var state State
	var link Link
	var maybe *int?
	var counts map[string]int
	var result Result<*int, string>
	var p *int // ERROR "cannot declare p without a value: *int has no zero value; give it one, or declare it *int?"
	var held Held // ERROR "cannot declare held without a value: Held has no zero value"
	var pair (int, *int) // ERROR "cannot declare pair without a value: (int, *int) has no zero value"
	var none [0]*int // ERROR "cannot declare none without a value: [0]*int has no zero value"
	b := Box{} // ERROR "missing field p in a Box literal: *int has no zero value"
	a, c := 1, 2
	arr := [3]*int{&a, &c} // ERROR "too few elements for [3]*int: 2 of 3, and *int has no zero value for the rest"
	full := make([]*int, 4) // ERROR "make cannot fill a []*int: *int has no zero value"
	room := make([]*int, 0, 4)
	x := m["a"] // ERROR "cannot read m["a"]: *int has no zero value for a key the map does not hold; use m.Get("a")"
	_ = n
	_ = s
	_ = room
}
```

## Default field values

A struct field may declare a default value after its type, `port int = 8080` ([Declarations and scope](05-declarations.md)): a constant expression of the field's type, checked and folded as a constant's value is ([Constants](03-constants.md)), so a value that is not constant is refused, `f() is not constant`, and one of another type, `cannot use a value of type string as int in field default`. Fields declared together take one default each, `w, h f64 = 1.0, 2.0`, `a default for each field: 2 names but 1 default`. A field whose type is or holds a type parameter takes none, `a field of type T takes no default`, and neither does an embedded field, `an embedded field takes no default`, or a trait's field, `a trait field takes no default` ([why](../design/00-syntax-conventions.md#default-field-values)).

A keyed struct literal that leaves a field out gives it its default, or, when it declares none, its zero value, and is refused when its type has none ([Zero values](#zero-values)). A positional literal may stop before the last fields when each field it leaves out declares a default, `Size{3}`; any other positional literal gives every field, `a positional struct literal gives every field but the last ones that declare a default`. A literal of another package's struct may leave out a field that is not exported when that field declares a default.

A struct with a field that declares a default has no zero value, nor has a type that holds one, since a zero value would skip the defaults: a declaration without a value is refused, `cannot declare o without a value: Options declares defaults, which a zero value would skip; write o := Options{}`, and `Options{}` is the value with every default. Such a struct converts to a type declared over it, which shares its defaults.

<!-- spec: declarations -->
```go
struct Options {
	read  bool = true
	write bool
	perm  u32 = 0o666
}

struct Size { w int; h int = 1 }

struct Pair { a int = 1; b int }

struct Area { w, h f64 = 1.0, 2.0 }

type Settings Options

func f() int { return 1 }

struct Computed { n int = f() } // ERROR "f() is not constant"

struct Typed { n int = "eight" } // ERROR "cannot use a value of type string as int in field default"

struct Short { w, h f64 = 1.0 } // ERROR "a default for each field: 2 names but 1 default"

struct Generic<T> { v T = 0 } // ERROR "a field of type T takes no default"

trait Named { var name string = "anon" } // ERROR "a trait field takes no default"

func defaults() {
	writing := Options{write: true}
	square := Size{3}
	settings := Settings(Options{})
	var o Options // ERROR "cannot declare o without a value: Options declares defaults, which a zero value would skip; write o := Options{}"
	pair := Pair{2} // ERROR "a positional struct literal gives every field but the last ones that declare a default: Pair has 2 fields, not 1"
	_ = writing
	_ = square
	_ = settings
}
```
