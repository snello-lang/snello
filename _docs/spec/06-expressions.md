# Expressions

An expression computes a value by applying operators and functions to operands. Every expression has a type, known when the program is compiled; an expression that never gives a value, a call of `panic` or a block that returns, has a type assignable to every type ([Assignability](04-types.md#assignability)).

```ebnf
Expression     = UnaryExpr | Expression binary_op Expression | CoalesceExpr .
UnaryExpr      = PrimaryExpr | unary_op UnaryExpr .
ExpressionList = Expression { "," Expression } .

binary_op = "||" | "&&" | rel_op | add_op | mul_op .
rel_op    = "==" | "!=" | "<" | "<=" | ">" | ">=" .
add_op    = "+" | "-" | "|" | "^" .
mul_op    = "*" | "/" | "%" | "<<" | ">>" | "&" | "&^" .
unary_op  = "-" | "!" | "^" | "<-" | "&" | "*" | "ref" | "mut" .
```

## Operands

An operand is the start of a primary expression: a literal, a name, an expression in parentheses, a tuple, a type written out, an `if` or a `match`, or a `spawn`.

```ebnf
Operand      = Literal | OperandName | "(" [ ExpressionList [ "," ] ] ")" |
               TypeOperand | IfExpr | MatchExpr | SpawnOperand .
OperandName  = identifier | QualifiedIdent | "super" .
TypeOperand  = "Self" | ArrayType | SliceType | MapType | ChanType | FunctionType .
SpawnOperand = "spawn" PrimaryExpr .
```

A name denotes the variable, constant, function, type or variant it is declared as in the scope where it is written ([Declarations and scope](05-declarations.md#scope)). `_` denotes nothing and is no operand, `cannot use _ as a value`; a package's name is used only before a `.`, `use of package fmt without a selector`; a generic function's name is used only where it is called, `cannot use the generic function first without calling it` ([Generic calls](#generic-calls)); and a built-in function's name only where it is called, `len must be called`. `super` is written only before a method, `super.Method()`, as [Traits and generics](09-traits-and-generics.md) gives.

One expression in parentheses is that expression, and a comma after it changes nothing. Two or more are a [tuple](#tuples), and none, `()`, is the unit.

A type is an operand in four places only: as the type of a [composite literal](#composite-literals), before the parentheses of a [conversion](#conversions), before a `.` that names a [function of the type](#selectors), `Point.Origin()`, and as the first argument of [`make`](#built-in-functions). Anywhere else it is refused, `[]int (type) is not an expression`. A type in parentheses is not a type operand, and neither is a type that starts with `*`, `ref`, `mut`, `<-` or `(`, since an operand that starts with one of them is read as an operator or a parenthesized expression: `(<-chan int)(c)` is a receive from the type `chan int`, refused, `chan int (type) is not an expression`.

`spawn` followed by a call, where a value is wanted, starts a task and gives a handle on it, of type `task.Handle<T>` for a call that returns `T` ([Tasks and the memory model](11-tasks-and-memory-model.md)).

<!-- spec: program -->
```go
package main

import "fmt"

func work() int { return 1 }

func main() {
	handle := spawn work()
	_ = handle
	numbers := make([]int, 0)
	_ = numbers
	_ = _ // ERROR "cannot use _ as a value"
	_ = fmt // ERROR "use of package fmt without a selector"
	_ = len // ERROR "len must be called"
	_ = []int // ERROR "[]int (type) is not an expression"
}
```

## Qualified names

`p.Name`, where `p` is the name an import gives a package, denotes the member `Name` that package exports: a function, a variable, a constant, a type or a variant, `io.NotExist`. A name the package does not export is not reached, `undefined: strings.isSpace` ([Packages and modules](12-packages-and-modules.md)). The grammar's `QualifiedIdent` is given under [Types](04-types.md).

## Literals

```ebnf
Literal = BasicLit | CompositeLit | FunctionLit .
BasicLit = int_lit | float_lit | rune_lit | string_lit .
```

A basic literal is written as [Lexical elements](02-lexical-elements.md) gives it and takes its type from where it is written: the type the context wants, a variable's declared type, a parameter's, a field's, or the type of the operand on the other side of a binary operator. An integer literal takes any number type wanted, a floating-point type included, and is otherwise an `int`; a floating-point literal takes a floating-point type wanted and is otherwise an `f64`; a rune literal takes any integer type wanted and is otherwise a `rune`; a string literal takes `string` or a type declared over it and is otherwise a `string` ([Types of constants](03-constants.md#types-of-constants)). An integer or rune literal the type it takes cannot hold is refused, `300 overflows u8`; a `-` written before a literal makes one negative literal, so `-128` is an `i8`. A floating-point literal where an integer type is wanted is refused, `cannot use a value of type f64 as int in declaration`.

<!-- spec: statements -->
```go
var ratio f64 = 1
var small i8 = -128
var letter byte = 'a'
scaled := ratio * 10
count := 3
_ = scaled
_ = count
var whole int = 1.5 // ERROR "cannot use a value of type f64 as int in declaration"
var tiny u8 = 300 // ERROR "300 overflows u8"
```

## Composite literals

A composite literal builds a value of a struct, an array, a slice or a map from its parts, each evaluated every time the literal is.

```ebnf
CompositeLit = LiteralType LiteralValue .
LiteralType  = TypeName [ TypeArgs ] | ArrayType | SliceType | MapType .
LiteralValue = "{" [ ElementList [ "," ] ] "}" .
ElementList  = KeyedElement { "," KeyedElement } .
KeyedElement = [ Element ":" ] Element | PartsElement .
Element      = Expression | LiteralValue .
```

The literal type's underlying type is a struct, an array, a slice or a map; any other is refused, `cannot build a value of type int with a composite literal`. An element that is itself a literal value, `{...}`, takes the element type, a map's key or value type, or a field's type for its type, `[]Point{{1, 2}, {3, 4}}`; a literal value with no type to take is refused, `a composite literal needs a type here`. A value is assigned to its element, key or field as an assignment is ([Assignability](04-types.md#assignability)), and is moved into the literal unless it is Copy ([Moves](08-ownership.md#moves)). A `PartsElement`, an element written once for each part of a type, is given under [Traits and generics](09-traits-and-generics.md).

A `{` that follows a name opens a composite literal, except in the condition of an `if`, `for` or `match`, and the value of a `match`, where it opens the block: there a literal of a named type is written in parentheses, `if p == (Point{x: 0, y: 0}) {`. A literal whose type is written out, `[]int{5, 3}`, is a literal there as well ([why](../design/00-syntax-conventions.md#grammar-rules-decided-by-the-parser)).

### Struct literals

A struct literal either names its fields, `Vec3{x: 1.0, y: 2.0, z: 3.0}`, each key the name of a field of the struct, or gives the fields' values in their declared order with no keys, `Vec3{1.0, 2.0, 3.0}`; the two forms are not mixed in one literal, `a struct literal names its fields or gives them all in order, not both`. A key that names no field is refused, `unknown field q`, a key that is not a name, `a struct literal key is a field name`, and a field named twice, `duplicate field x in a Vec3 literal`. A field of another package's struct that it does not export is not named ([Packages and modules](12-packages-and-modules.md)).

A keyed literal may leave fields out: a field left out takes the default its declaration gives it, or, when it declares none, the zero value of its type, and is refused when that type has none ([Default field values](04-types.md#default-field-values), [Zero values](04-types.md#zero-values)). A literal of another package's `Opaque` struct is refused ([Opaque structs](09-traits-and-generics.md#opaque-structs)). A positional literal gives every field, `a positional struct literal gives every field: Vec3 has 3 fields, not 2`, but that it may stop before the last fields when each field it leaves out declares a default, `Size{3}`. An embedded field is no field a literal names ([Declarations and scope](05-declarations.md)).

A literal of a generic struct written without type arguments, `Pair{a: 1, b: "one"}`, infers them from the type the context wants and then from the fields' values, as a [generic call](#generic-calls) does.

<!-- spec: declarations -->
```go
struct Vec3 { x f64; y f64; z f64 }

struct Size { w int; h int = 1 }

struct Pair<A, B> { a A; b B }

func structs() {
	named := Vec3{x: 1.0, y: 2.0, z: 3.0}
	ordered := Vec3{1.0, 2.0, 3.0}
	partial := Vec3{z: 1.0}
	square := Size{3}
	pair := Pair{a: 1, b: "one"}
	points := []Vec3{{1.0, 2.0, 3.0}, {x: 4.0}}
	_ = named
	_ = ordered
	_ = partial
	_ = square
	_ = pair
	_ = points
	short := Vec3{1.0, 2.0} // ERROR "a positional struct literal gives every field: Vec3 has 3 fields, not 2"
	mixed := Vec3{x: 1.0, 2.0, 3.0} // ERROR "a struct literal names its fields or gives them all in order, not both"
	twice := Vec3{x: 1.0, x: 2.0} // ERROR "duplicate field x in a Vec3 literal"
	unknown := Vec3{q: 1.0} // ERROR "unknown field q"
}
```

### Array, slice and map literals

An array or a slice literal lists its elements in order, without keys, `a slice literal lists its elements without keys`. A slice literal's length is the number of its elements. An array literal gives at most as many elements as the array's length, `too many elements for [2]int: 3`; the elements it does not give are the zero value of the element type, and a literal that leaves elements out of an array whose element type has no zero value is refused ([Zero values](04-types.md#zero-values)).

A map literal gives each entry as `key: value`, `a map literal needs key: value elements`; when two entries have equal keys, the later one is the map's.

<!-- spec: statements -->
```go
primes := []int{2, 3, 5, 7}
var grid [3]int = [3]int{1, 2}
ages := map[string]int{"ada": 36, "alan": 41}
nested := map[string][]int{"even": {2, 4}, "odd": {1, 3}}
_ = primes
_ = grid
_ = ages
_ = nested
keyed := [2]int{0: 1} // ERROR "a slice literal lists its elements without keys"
crowded := [2]int{1, 2, 3} // ERROR "too many elements for [2]int: 3"
loose := map[string]int{1} // ERROR "a map literal needs key: value elements"
```

## Enum variants, options and results

A variant of an enum is written by its name, qualified by its package's name when another package declares it, `io.NotExist`. A variant with no fields is a value of its enum, `Idle`; a variant with fields is called with one value for each field, in order, `Busy(3)`, and the call builds the value. A variant with fields written without its call is refused, `Busy has fields and must be written Busy(...)`, and a call with the wrong number of values, `Busy has 1 fields, not 2`. The values are moved into the variant unless they are Copy.

`Some(x)` builds an option that holds `x`, and `None` the option that holds nothing; `Ok(v)` and `Err(e)` build the two variants of a `Result` ([Option types](04-types.md#option-types), [Result types](04-types.md#result-types)). `None` takes its type from the context, and is refused where the context wants no option, `cannot tell the type of None here; the context gives it no type`; `Ok` and `Err` take theirs from the context too, `cannot tell the type of Ok(...) here; the context gives it no Result type`; `Some(x)` takes the context's type or, with none, `T?` for the type `T` of `x`. `Some`, `Ok` and `Err` are called, `Some must be called: Some(x)`.

A variant of a generic enum infers the enum's type arguments from the context and then from its values, `Leaf(1)`, or is given them, `Leaf<i64>(1)` ([Generic calls](#generic-calls)).

<!-- spec: declarations -->
```go
enum State {
	Idle
	Busy(jobs int)
}

enum Tree<T> {
	Leaf(value T)
	Empty
}

func variants() Result<int, string> {
	idle := Idle
	busy := Busy(3)
	leaf := Leaf(1)
	wide := Leaf<i64>(1)
	var none Tree<string> = Empty
	maybe := Some(2)
	var nothing int? = None
	_ = idle
	_ = busy
	_ = leaf
	_ = wide
	_ = none
	_ = maybe
	_ = nothing
	bare := Busy // ERROR "Busy has fields and must be written Busy(...)"
	extra := Busy(1, 2) // ERROR "Busy has 1 fields, not 2"
	unknown := None // ERROR "cannot tell the type of None here; the context gives it no type"
	return Ok(1)
}
```

## Tuples

`(a, b, ...)`, two or more expressions in parentheses, builds a tuple of their values, in order, whose type is the tuple of their types; `()` is the unit ([Tuple types](04-types.md#tuple-types)). Each value is moved into the tuple unless it is Copy, and a value that is a borrow, written `ref x` or `mut x` or wanted where the tuple's element is a borrow, is held as one ([Values that hold borrows](08-ownership.md#values-that-hold-borrows)). A tuple's parts are taken out by a declaration or an assignment of several names, `n, word := pair`, or by a [pattern](#patterns).

<!-- spec: statements -->
```go
pair := (1, "one")
unit := ()
n, word := pair
var typed (i64, f32) = (1, 2.5)
_ = unit
_ = n
_ = word
_ = typed
```

## Function literals

```ebnf
FunctionLit = "func" Signature FunctionBody .
```

A function literal is a *closure*: a function, written where it is used, whose value has the function type of its signature ([Function types](04-types.md#function-types)). Its parameters and result are written as a function declaration's are, a variadic last parameter included, and it declares no type parameters ([Function declarations](05-declarations.md#function-declarations)). Its body is a function body of its own: a `return` in it returns from the closure, and a [`?`](#the-try-operator) in it passes on to the closure's caller.

A closure *captures* each variable of the functions around it that its body names, and holds it in the weakest mode its body needs:

- by copy, when the variable's type is Copy and holds no borrow and the body only reads it: the closure holds the value the variable had when the closure was made;
- by `ref`, when the body only reads a value that is not Copy, or the variable is a borrow;
- by `mut`, when the body assigns to the variable or lends it `mut`;
- by move, when the body consumes the variable, and for every variable a closure given to `spawn` names: the variable is moved into the closure where the closure is written.

Which closure may consume what it captures, and so capture it by move, and where a closure that captures by `ref` or `mut`, which is a borrow, may go, are given under [Ownership and borrowing](08-ownership.md#closures) ([why](../design/00-syntax-conventions.md#closures)).

<!-- spec: declarations -->
```go
func consume(s string) {}

func apply(f func(int) int, v int) int { return f(v) }

func closures() int {
	offset := 10
	add := func(x int) int { return x + offset }
	names := []string{"ada".Clone()}
	count := func() int { return len(names) }
	total := 0
	bump := func(n int) { total += n }
	bump(add(1))
	label := "done".Clone()
	defer func() { consume(label) }()
	held := "held".Clone()
	again := func() { consume(held) } // ERROR "cannot move held out of a closure, which may run more than once"
	return apply(add, 2) + count() + total
}
```

## Primary expressions

A primary expression is an operand followed by any number of selectors, indexes, slices, calls and `?`; each applies to all that comes before it, so `t.nodes.Get(id)?` is `((t.nodes).Get(id))?`.

```ebnf
PrimaryExpr = Operand | Conversion |
              PrimaryExpr Selector |
              PrimaryExpr TypeArgs Selector |
              PrimaryExpr Index |
              PrimaryExpr Slice |
              PrimaryExpr [ TypeArgs ] Arguments |
              PrimaryExpr "?" |
              PrimaryExpr PartSelector .
Selector    = "." ( identifier | "type" | "default" ) .
Index       = "[" Expression "]" .
Slice       = "[" [ Expression ] ":" [ Expression ] "]" .
Arguments   = "(" [ ExpressionList [ "..." ] [ "," ] | PartsElement ] ")" .
```

Type arguments are written after a name or a selector alone. In an expression, a `<` after one opens type arguments when the tokens after it, up to the matching `>`, can all be part of a type, and that `>` is followed directly by `(`, `{` or `.`: `arena.New<Node>()`, `Stack<string>{}`, `Pair<int, string>.Of(1, "one")`. Otherwise the `<` is less-than; so `a < b > (c)` is a call with type arguments, and is written `(a < b) > c` when a comparison is meant ([why](../design/00-syntax-conventions.md#grammar-rules-decided-by-the-parser)).

`x.[f]`, a `PartSelector`, reaches the part of a value a loop over a type's parts gives, and `f.type` and `f.default` the type and the default of such a part; both are given under [Traits and generics](09-traits-and-generics.md).

## Selectors

`x.f` denotes the field or the method `f` of the value `x`. `x` may be a value of a struct type, a borrow of one, `ref T` or `mut T`, or an owned pointer to one, `*T`, and through any number of them: a field or a method is reached through a borrow or a pointer with no `*` written, `n.value` for `n` of type `ref *Node`. A field reached through a `ref` borrow is read and not changed through it; through a `mut` borrow, or in a value the program owns, it is a place that may be assigned ([Borrows](08-ownership.md#borrows)). A name that is neither a field nor a method of the type is refused, `size is not a field or method of Node`.

A method `x.M` used other than in a call is a *method value*: a function value of the method's signature without its receiver, bound to `x` as a call would take it, by value, `ref` or `mut` as the receiver says. A generic method is only called, `cannot use the generic method Map without calling it`. A predeclared method, a string's `ToUpper` or a slice's `Push`, is selected as a declared one is. On a trait value, or a value of a type parameter, `x.f` reaches the fields and methods the trait or the parameter's bounds declare ([Traits and generics](09-traits-and-generics.md)).

`T.F`, with `T` a type, denotes the function `F` of the type, declared `func T.F` ([Function declarations](05-declarations.md#function-declarations)), and is called through the type, `Point.Origin()`; a generic type is named with its arguments, `Pair<int, string>.Of(1, "one")`. A name that is no function of the type is refused, `Point has no function x`, and a method is called on a value, `Value is a method of Counter: call it on a value of it` ([why](../design/00-syntax-conventions.md#functions-of-a-type)).

<!-- spec: declarations -->
```go
struct Node {
	value int
	next  *Node?
}

struct Point { x int; y int }

func (n ref Node) Value() int { return n.value }

func Point.Origin() Point { return Point{x: 0, y: 0} }

func selectors(n Node, r ref Node, p *Node, rp ref *Node) int {
	read := n.Value
	origin := Point.Origin()
	size := n.size // ERROR "size is not a field or method of Node"
	field := Point.x // ERROR "Point has no function x"
	return n.value + r.value + p.value + rp.value + r.Value() + p.Value() + read() + origin.x
}
```

## Index expressions

`a[i]` denotes the element of `a` at the index or the key `i`. `a` may be an array, a slice, a string or a map, or a borrow of one, which is indexed as what it borrows:

- On an array or a slice, `i` is a value of any integer type, `index must be an integer, not string`, and `a[i]` is the element at `i`, counted from zero: a place, assigned through a slice or an array the program owns or borrows `mut`. An index below zero or not below the length panics when the program runs, `index out of range [5] with length 3`.
- On a string, `i` is a value of any integer type, and `s[i]` is the byte at the byte offset `i`, a `byte` value and not a place, so it is not assigned, `cannot assign to s[0]: a string's bytes are never changed`; an index out of range panics.
- On a map of key type `K`, `i` is a value assignable to `K`, and `m[k]` is the value the map holds for `k`. Read, it gives the value type's zero value when the map holds no such key, and a read whose value type has no zero value is refused ([Zero values](04-types.md#zero-values)); assigned, `m[k] = v` puts the entry in the map ([Statements](07-statements.md)).

- On a struct or an enum that lists an index trait ([index traits](09-traits-and-generics.md#index-traits)), or a type parameter bounded by one, `k` is a value assignable to the trait's key type `K`, passed as the method's argument is, a borrow `ref K` lending its key for the call. Through `Index` and `IndexMut`, `c[k]` is the element `*c.Index(k)`, a place of type `V`, reached through `*c.IndexMut(k)` where it is changed or lent `mut`: assigned, changed by an operator or by `++`, a field or an element of it assigned, a method with a `mut` receiver called on it, lent `mut` or ranged over `mut`; a type that lists `Index` alone is read and never changed, `cannot assign to r[0]: Row implements Index and not IndexMut`. The write method takes its receiver `mut`, as any method may, so a constant is not changed through it, `IndexMut lends its receiver mut, which needs a place, a variable or a field, element or *p of one: origin is not one`, and the element of a value the expression makes, `mk()[0]`, is assigned no more than a slice's element of one. Through `Lookup` and `LookupMut`, `c[k]` is the option `c.Get(k)`, a `ref V?`, and `mut c[k]` is `c.GetMut(k)`, a `mut V?`: it is no place, `cannot assign to b[0]: Bag lends an option; write if v := mut b[0] { *v = x }`. A message names the expression as written, `g[0]`, and never the call.

A value of any other type is not indexed, `cannot index a value of type int`. An element is moved out of its array, slice or map, or lent by an index trait, only as [Moving out of a borrow or an element](08-ownership.md#moving-out-of-a-borrow-or-an-element) allows.

<!-- spec: statements -->
```go
xs := []int{10, 20, 30}
var cells [4]u8
text := "héllo"
ages := map[string]int{"ada": 36}
var at u8 = 1
first := xs[0] + xs[at]
cells[3] = 7
b := text[1]
age := ages["ada"] + ages["nobody"]
ages["alan"] = 41
_ = first
_ = b
_ = age
wrong := xs["one"] // ERROR "index must be an integer, not string"
n := 5
digit := n[0] // ERROR "cannot index a value of type int"
```

<!-- spec: declarations -->
```go
struct Grid impl IndexMut<int, []f64> { rows [][]f64 }

func (g ref Grid) Index(i int) ref []f64 { return ref g.rows[i] }

func (g mut Grid) IndexMut(i int) mut []f64 { return mut g.rows[i] }

struct Bag impl LookupMut<int, int> { v []int }

func (b ref Bag) Get(i int) ref int? {
	if i < 0 || i >= len(b.v) {
		return None
	}

	return Some(ref b.v[i])
}

func (b mut Bag) GetMut(i int) mut int? {
	if i < 0 || i >= len(b.v) {
		return None
	}

	return Some(mut b.v[i])
}

func update(g mut Grid, b mut Bag) {
	g[0][1] = 2.5
	g[1][0] += g[0][1]
	g[1].Push(f64(len(g[0])))
	first := b[0] ?? 0
	if v := mut b[1] {
		*v += first
	}

	b[2] = 3 // ERROR "cannot assign to b[2]: Bag lends an option"
}
```

## Slice expressions

`a[lo:hi]` denotes the elements of `a` from the index `lo` up to and not including `hi`, as a *view*: a borrow of those elements that owns nothing. Either bound may be left out: `lo` is then zero and `hi` the length of `a`. Both are values of any integer type, and `0 <= lo <= hi <= len(a)` must hold when the program runs, else it panics, `slice bounds out of range [:9] with length 4`.

- On a slice of type `S`, or a borrow of one, `a[lo:hi]` is a `ref S`, a view of the slice's own type. `mut a[lo:hi]` is a `mut S`, through which the elements are changed, where `a` is owned or reached through a `mut` borrow.
- On a string, `s[lo:hi]` is a `ref string` of the bytes from offset `lo` to offset `hi`, and of a type declared over `string`, a borrow of that type.
- On an array of element type `E` held in a place, a variable, a field or an element, or reached through a borrow, `a[lo:hi]` is a `ref []E` view of its elements, and `mut a[lo:hi]` a `mut []E`. An array no place holds, a literal or a call's result by value, is not sliced, `cannot slice an array that no variable holds`, and a constant bound past the array's length is refused when the program is compiled, `index 5 out of bounds for [3]int`.

A view borrows what it is a view of, as [Borrows](08-ownership.md#borrows) gives, and it never grows: a slice view's length is fixed ([why](../design/00-syntax-conventions.md#grammar-rules-decided-by-the-parser)). A value of any other type is not sliced, `cannot slice a value of type int`.

<!-- spec: statements -->
```go
xs := []int{1, 2, 3, 4}
head := xs[:2]
count := len(head)
tail := mut xs[2:]
tail[0] = 30
text := "hello"
greeting := text[1:4]
var buffer [8]byte
front := buffer[:4]
_ = count
_ = greeting
_ = front
fresh := [3]int{1, 2, 3}[1:] // ERROR "cannot slice an array that no variable holds"
var fixed [3]int
past := fixed[1:5] // ERROR "index 5 out of bounds for [3]int"
```

## Calls

`f(a1, a2, ...)` calls the function value `f` with the arguments `a1, a2, ...`: a function, a method, a closure, a function of a type, or any other value of a function type. A value of any other type is not called, `cannot call a value of type int`. The arguments are evaluated, in [order](#order-of-evaluation), each is assigned to its parameter as an assignment assigns ([Assignability](04-types.md#assignability)), and the function runs; the call's value is the function's result, the unit for a function that declares none and one tuple for a function of several results. A call gives one argument for each parameter that is not variadic, `wrong number of arguments: have 2, want 1`.

An argument passed to a parameter of type `T` is moved into it unless it is Copy; one passed to a parameter of type `ref T` is lent for the call, whether or not `ref` is written; one passed to a parameter of type `mut T` is written `mut x` ([Borrows](08-ownership.md#borrows), [why](../design/04-borrows-ref-and-mut.md#the-three-parameter-modes)).

`x.M(args)` calls the method `M` with `x` as its receiver, taken as the method's receiver says: by value, moved unless Copy, by `ref`, or by `mut`, which needs a place that may change ([Borrows](08-ownership.md#borrows)). Which method a name selects, a type's own or a trait's, is given under [Traits and generics](09-traits-and-generics.md).

### Variadic parameters

The last parameter of a function may be variadic, `...T` or `...ref T` ([Function types](04-types.md#function-types)). A call gives it any number of arguments, none included, after the fixed ones:

- For `...T`, each argument is assigned to `T` and moved, unless Copy, into a new slice of type `[]T` the function owns.
- For `...ref T`, each argument is assigned to `ref T` and lent for the call, an owned value lent with no `ref` written, and the function receives a `ref []T` of their values.

After the last argument, `...` passes a slice itself as the variadic parameter, `Sum(nums...)`: a `[]T` moved to a `...T` parameter, and a `[]T` lent, or a `ref []T`, to a `...ref T` one. The slice is then the only argument after the fixed ones, `wrong number of arguments: have 3 with ..., want 2: 1 fixed argument, then the slice`. A call of a function with no variadic parameter takes no `...`, `cannot use ... in a call of consume: it has no variadic parameter`, nor does a call of a built-in function, a variant or a conversion, `cannot use ... in a call of len: the built-in len takes its arguments one by one`. A `...` written after an argument that is not the last is refused, `can only use ... with the final argument` ([why](../design/00-syntax-conventions.md#variadic-functions)).

<!-- spec: declarations -->
```go
func sum(xs ...int) int { return len(xs) }

func join(separator ref string, parts ...ref string) string { return separator.Clone() }

func consume(s string) {}

func variadic() {
	nums := []int{1, 2}
	none := sum()
	three := sum(1, 2, 3)
	spread := sum(nums...)
	word := "b".Clone()
	words := []string{"c".Clone()}
	joined := join(", ", "a", word)
	passed := join(", ", words...)
	_ = none + three + spread
	_ = joined
	_ = passed
	mixed := join(", ", word, words...) // ERROR "wrong number of arguments: have 3 with ..., want 2: 1 fixed argument, then the slice"
	consume(word...) // ERROR "cannot use ... in a call of consume: it has no variadic parameter"
	length := len(words...) // ERROR "cannot use ... in a call of len: the built-in len takes its arguments one by one"
	consume(word, word) // ERROR "wrong number of arguments: have 2, want 1"
}
```

### Format arguments

A function whose last parameter is of type `fmt.Args` is called with a format and its arguments in that parameter's place, as `fmt.Printf` is, and the call builds the `Args` there; or with an `Args` it was given, passed on. The format is a string literal or a constant, `info takes its format as a string literal or a constant`, and is checked against the arguments where the call is written, with the messages of `Printf`: each verb takes the types it prints, `info format %d takes an integer, not string`, and the arguments are as many as the verbs. Each argument is assigned to `ref T` of its own type and lent for the call; none is moved. A call gives no `...`, `cannot use ... in a call of info: it takes a format and its arguments, not a slice`, and an `Args` parameter is the last of its function and its only one, `fmt.Args is the last parameter of a function, once`.

An `Args` holds the borrows of the arguments and what the call lays out for them, which live until the statement that built it ends: it is passed on, formatted or dropped there, and kept past it is refused, `cannot keep a borrow of a temporary: the Args pass(...) is called with is dropped when the statement ends`. It holds borrows, so no task is spawned with one. A program builds one only by such a call: it has no zero value, and its fields are `fmt`'s alone. Its format, as it was written, is `a.Format()`, and `fmt.Printf`, `Sprintf` and `Fprintf` format it. A deferred call written with a format and its arguments evaluates and lends them as a deferred print does ([Defer statements](07-statements.md#defer-statements)), and builds the `Args` when it runs.

<!-- spec: program -->
```go
package main

import (
	"fmt"
)

struct Logger {
	verbose bool
}

func (l ref Logger) Debug(a fmt.Args) {
	if l.verbose {
		fmt.Printf(a)
	}
}

func pass(a fmt.Args) fmt.Args {
	return a
}

func forward(n int) {
	fmt.Printf(pass("%d\n", n))
	kept := pass("%d\n", n) // ERROR "cannot keep a borrow of a temporary: the Args pass(...) is called with is dropped when the statement ends"
	fmt.Printf(kept)
}

func main() {
	n := 3
	l := Logger{verbose: true}
	l.Debug("%d items\n", n)
	l.Debug("%d items\n", "three") // ERROR "l.Debug format %d takes an integer, not string"
	forward(n)
}
```

## Generic calls

A call of a generic function or method instantiates it with one type argument for each of its type parameters ([Traits and generics](09-traits-and-generics.md)). The arguments may be written after the name, `first<int>(xs)`, in order, fewer than the parameters included, and the rest are inferred; more than the parameters are refused, `pair takes 2 type arguments`. A function that is not generic takes none, `keep is not generic and takes no type arguments`.

A type argument not written is inferred, in this order:

1. from the call's arguments: each argument's type is matched against its parameter's type, and a type parameter met there is bound to the type the argument has in its place; an argument lent to a `ref T` or `mut T` parameter binds `T` to what it lends, and a value of a declared type matched against a type literal, `[]T`, matches by its underlying type. An argument whose type comes from its context, a basic literal, `None` or a composite literal with no type, is matched after the others, with the type their bindings give its parameter, so `scale(xs, 2)` with `xs` a `[]f64` makes the `2` an `f64`;
2. from the bounds of the type parameters, where a bound names another parameter;
3. from the type the context wants for the call's result, `var bytes []u8 = empty()`.

The first binding of a parameter stands; an argument that disagrees with it is refused by the assignment of the argument to its parameter. A parameter left unbound is refused, `cannot infer the type parameter T of empty: give it, empty<...>`. An inferred argument is held to its parameter's bounds as a written one is. A generic struct literal and a generic enum's variant infer their type arguments the same way, from the context first and then from their values.

<!-- spec: declarations -->
```go
func first<T>(xs ref []T) ref T? { return xs.First() }

func pair<A, B>(a A, b B) (A, B) { return (a, b) }

func empty<T>() []T { return []T{} }

func scale<T>(xs ref []T, by T) T { return by }

func consume(s string) {}

func generic() {
	values := []f64{1.5}
	head := first(ref values)
	both := pair<i64>(1, "one")
	var bytes []u8 = empty()
	ints := empty<int>()
	doubled := scale(values, 2)
	_ = head
	_ = both
	_ = bytes
	_ = ints
	_ = doubled
	unknown := empty() // ERROR "cannot infer the type parameter T of empty: give it, empty<...>"
	value := first // ERROR "cannot use the generic function first without calling it"
	extra := pair<int, string, bool>(1, "a") // ERROR "pair takes 2 type arguments"
	consume<int>("a".Clone()) // ERROR "consume is not generic and takes no type arguments"
}
```

## Conversions

```ebnf
Conversion = ( TypeName [ TypeArgs ] | TypeOperand ) "(" Expression [ "," ] ")" .
```

A call whose function is a type, `T(x)`, is a conversion of the value of `x` to the type `T`; which conversions exist and what each gives is under [Conversions](04-types.md#conversions). A conversion takes exactly one value, `a conversion takes one argument`. A type that starts with `*`, `ref`, `mut`, `<-` or `(`, or ends with `?`, is not written before a conversion's parentheses ([Operands](#operands)).

<!-- spec: statements -->
```go
var c rune = 'A'
code := i64(c)
letter := string(c)
bytes := []byte("hi")
_ = code
_ = letter
_ = bytes
both := i64(1, 2) // ERROR "a conversion takes one argument"
```

## Built-in functions

The predeclared functions ([Predeclared identifiers](05-declarations.md#predeclared-identifiers)) are called as functions are, and are no values. Each takes the arguments it lists:

- `len(x)` is the length of `x`, an `int`: the elements of a slice or an array, the bytes of a string, the entries of a map, or the values a channel buffers and has not yet given; `x` may be a borrow of one. `cap(x)` is the capacity of a slice, an array or a channel. Each takes one argument, `len takes one argument`, of one of those types, `len is not defined on int`.
- `make(T, sizes...)` builds a new value of the type `T`, a slice, a map, a channel or an array type, given as a type: `make([]T, n)` and `make([]T, n, c)` a slice of length `n`, its elements the zero value, with room for `c`; `make(map[K]V)` an empty map; `make(chan T, n)` a channel buffering `n` values; `make([N]T, v)` an array of `N` copies of `v`, whose element is `Copy`, `make([2]string, v) copies v into every slot, so the element is Copy: string is not`, and which takes that one value, `make([2]int, v) takes one value, the element every slot is given`. Each size is a value of an integer type. `make` of another type is refused, `make builds a slice, map, channel or array, not int`, a value where the type goes, `make needs a type, not a value`, and a slice of a length other than `0` whose element type has no zero value ([Zero values](04-types.md#zero-values)).
- `min(a, b, ...)` and `max(a, b, ...)` are the least and the greatest of two or more numbers of one type, `min takes at least two arguments`, `min takes numbers, not string`; a literal among them takes the type of the others. On floating-point values a NaN among them makes the result a NaN, and `-0` is less than `+0`.
- `print(args...)` writes each argument to the standard error as `fmt` prints it with `%v`, with nothing between them and no newline after.
- `take(mut place)` and `replace(mut place, v)` move a value out of a place, as [Moving out of a borrow or an element](08-ownership.md#moving-out-of-a-borrow-or-an-element) gives.
- `panic(msg)` is refused, `panic is gone: a failure is a value, an Err or a None, for the caller to handle` ([Errors and panics](10-errors-and-panics.md#there-is-no-panic-function)).
- `fields`, `variants`, `attr` and `refuse` belong to compile-time reflection ([Traits and generics](09-traits-and-generics.md)).

<!-- spec: statements -->
```go
xs := make([]int, 0, 8)
spaces := make([8]byte, ' ')
counts := make(map[string]int)
signals := make(chan (), 1)
lowest := min(len(xs), 3)
highest := max(2.5, 1.0, 4.0)
print("lowest=", lowest, "\n")
_ = counts
_ = signals
_ = highest
_ = cap(xs)
_ = spaces
_ = len(5) // ERROR "len is not defined on int"
_ = make(int) // ERROR "make builds a slice, map, channel or array, not int"
_ = min(1) // ERROR "min takes at least two arguments"
```

## Borrows, pointers and dereferences

`ref x` lends the value `x` denotes, and is of type `ref T` for `x` of type `T`; `mut x` lends it exclusively, and is of type `mut T`. A borrow of a borrow is a borrow of its target: `ref r` for `r` of type `ref T` or `mut T` is a `ref T` ([A borrow of a borrow](08-ownership.md#a-borrow-of-a-borrow)). `mut` lends only a place, and what each borrow allows and how long it lives is given under [Borrows](08-ownership.md#borrows) ([why](../design/04-borrows-ref-and-mut.md)).

`&x` moves the value of `x`, unless it is Copy, into a new block on the heap, and gives the owned pointer to it, of type `*T` ([Pointer types](04-types.md#pointer-types), [why](../design/00-syntax-conventions.md#heap-allocation)). `&Node{value: 1, next: None}` builds the value there.

`*p` denotes the value `p` points at: for an owned pointer `*T`, the value of type `T` it owns, a place; for a borrow `ref T` or `mut T`, the value it borrows, read through a `ref` and read or assigned through a `mut`, `*n += 1`. A value of any other type is not dereferenced, `cannot dereference a value of type int`, and since a borrow of a borrow is a borrow of its target, `**r` on a borrow `r` of a value is refused, with what to write.

<!-- spec: declarations -->
```go
struct Node {
	value int
	next  *Node?
}

func bump(n mut int) {
	*n += 1
}

func pointers() int {
	boxed := &Node{value: 1, next: None}
	number := &5
	*number += 1
	count := 0
	bump(mut count)
	reader := ref count
	plain := 3
	wrong := *plain // ERROR "cannot dereference a value of type int"
	return boxed.value + *number + *reader
}
```

## Operator precedence

Postfix forms, selectors, indexes, slices, calls and `?`, bind tighter than the unary operators, and the unary operators tighter than the binary ones: `-x?` is `-(x?)`, `ref x?` is `ref (x?)`, and `*p.next` is `*(p.next)`. The binary operators have five levels of precedence and `??` a sixth, the loosest:

| Precedence | Operators |
|---|---|
| 6 | `*` `/` `%` `<<` `>>` `&` `&^` |
| 5 | `+` `-` `\|` `^` |
| 4 | `==` `!=` `<` `<=` `>` `>=` |
| 3 | `&&` |
| 2 | `\|\|` |
| 1 | `??` |

Binary operators of one level group from the left, `a - b - c` is `(a - b) - c`, and `??` groups from the right, `a ?? b ?? c` is `a ?? (b ?? c)`. Since `??` is the loosest, `a ?? b == c` is `a ?? (b == c)`. A comparison gives a `bool`, so a chain of comparisons, `a < b < c`, is refused as an operand of the wrong type.

## Arithmetic operators

The two operands of a binary operator have identical types, `mismatched types i64 and u8 in <<`, the shifts included: no value converts to another type by itself, and a value of another type is converted first ([Conversions](04-types.md#conversions)). A basic literal on one side takes the type of the other side, `v * 10`. An operand that is a borrow of a Copy value is read through the borrow, `r + 1` for `r` of type `ref int`. Each operator applies to the operand types it lists; any other is refused, `operator % is not defined on f64`.

| Operator | Name | Operand types |
|---|---|---|
| `+` | sum | numbers, strings |
| `-` | difference | numbers |
| `*` | product | numbers |
| `/` | quotient | numbers |
| `%` | remainder | integers |
| `&` | bitwise and | integers |
| `\|` | bitwise or | integers |
| `^` | bitwise exclusive or | integers |
| `&^` | bit clear, and not | integers |
| `<<` | left shift | integers |
| `>>` | right shift | integers |

The unary operators: `-x` is the negation of a number, `^x` the bitwise complement of an integer, every bit flipped, and `!x` the negation of a `bool`. A type declared over a number type or `string` has the operators of the type it is declared over ([Declared types](04-types.md#declared-types)).

Integer arithmetic is done in the operands' type and wraps at its width when the program runs, a signed type in two's complement: `i8(127) + 1` is `-128`, and `-x` of the least value of a signed type is that value ([Number types](04-types.md#number-types)). `/` truncates toward zero and `%` takes the sign of the dividend, so `-7 / 2` is `-3` and `-7 % 2` is `-1`; an integer division or remainder by zero panics, `integer divide by zero`, and the least value of a signed type divided by `-1` is that value, with a remainder of zero. `x << n` shifts the bits of `x` left by `n`, filling with zeros; `x >> n` shifts them right, filling with zeros for an unsigned type and with copies of the sign bit for a signed one. The count `n` is read as an unsigned number: a count of the width of the type or more, a negative count of a signed type included, gives `0`, and `-1` for a negative `x` shifted right. Floating-point arithmetic is IEEE 754's in the operands' type, rounded to the nearest, where a division by zero gives an infinity or a NaN. A constant expression is folded, and refused when the result does not fit, rather than wrapped ([Folding](03-constants.md#folding)).

`+` on two strings gives a new string, their bytes one after the other; it borrows both operands and moves neither.

A struct or an enum that lists one of the operator traits after `impl` has its operator through the trait's method: `a + b` is `a.Add(b)`, `-` `Sub`, `*` `Mul`, `/` `Div` and `%` `Rem`, and the unary `-a` is `a.Neg()`. The left operand is the receiver, taken by value and moved unless it is Copy, before the right operand is evaluated; the right operand is assigned to the method's parameter, and the result is the method's ([Traits and generics](09-traits-and-generics.md), [why](../design/01-language-design.md#traits)).

<!-- spec: declarations -->
```go
struct Money impl Add, Copy { cents int }

func (a Money) Add(b Money) Money { return Money{cents: a.cents + b.cents} }

func arithmetic(r ref int, v f64, shift u8) {
	var wide i64 = 1
	var flags u8 = 0b1010
	sum := 1 + 2 * 3
	scaled := v * 10
	read := r + 1
	masked := flags &^ 0b0010
	shifted := flags << shift
	complement := ^flags
	text := "con" + "cat"
	total := Money{cents: 5} + Money{cents: 7}
	_ = sum
	_ = scaled
	_ = read
	_ = masked
	_ = shifted
	_ = complement
	_ = text
	_ = total
	mixed := wide << shift // ERROR "mismatched types i64 and u8 in <<"
	rest := v % 2.0 // ERROR "operator % is not defined on f64"
	negative := -"text" // ERROR "operator - is not defined on string"
}
```

## Comparison operators

The comparison operators compare two operands of identical types, as the arithmetic operators' operands are, and give a `bool`.

`==` and `!=` apply to the *comparable* types: the number types, `bool`, `string`, an option of a comparable type, a tuple of comparable types, an enum whose variants' fields are all of comparable types, a channel type, an owned pointer to a comparable type, a type declared over a comparable type, and a declared type that lists `Eq` after `impl` ([Traits and generics](09-traits-and-generics.md)). Numbers are equal when their values are, a floating-point NaN equal to nothing; strings when their bytes are; options, tuples and enums when they are the same variant and their parts are equal; two channel handles when they are handles on one channel; two pointers when the values they point at are; a declared type that writes or lists `Eq` as its `Eq` says, a type over a number or a string that writes one included. Such an `Eq` compares the values underneath by converting them, `int(*a) == int(*b)`, since `*a == *b` calls it again. Arrays, slices, maps, function values, trait values and other structs are not compared, `values of type []int cannot be compared with ==`.

`<`, `<=`, `>` and `>=` apply to the number types, to `string` and to types declared over them; strings are ordered byte by byte, and a comparison with a NaN is false. Any other type is refused, `operator < is not defined on Point`; a type that implements `Ord` is ordered by its `Cmp` method.

<!-- spec: declarations -->
```go
struct Point impl Eq { x int; y int }

struct Plain { x int }

enum State { Idle; Busy(jobs int) }

func comparisons(s ref string, xs []int, a Plain, b Plain) {
	equal := Point{x: 1, y: 2} == Point{x: 1, y: 2}
	ordered := s < "m"
	state := Busy(1) != Idle
	maybe := Some(3) == None
	pair := (1, "a") == (1, "b")
	_ = equal
	_ = ordered
	_ = state
	_ = maybe
	_ = pair
	slices := xs == xs // ERROR "values of type []int cannot be compared with =="
	structs := a == b // ERROR "values of type Plain cannot be compared with =="
	less := Point{x: 1, y: 2} < Point{x: 2, y: 1} // ERROR "operator < is not defined on Point"
}
```

## Logical operators

`&&`, `||` and `!` apply to `bool` operands and give a `bool`. `a && b` is true when both are; `a || b` when either is; `!a` when `a` is false. The right operand of `&&` is evaluated only when the left is true, and that of `||` only when the left is false.

## Receive operator

`<-ch`, for `ch` a channel handle of type `chan T` or `<-chan T`, or a borrow of one, receives a value from the channel and is of type `T?`: `Some(v)` for the value `v` received, waiting until one is sent, and `None` once the channel has ended and holds no value ([Tasks and the memory model](11-tasks-and-memory-model.md)). A send-only handle is not received from, `cannot receive from a send-only channel`, nor is a value that is no channel, `cannot receive from a value of type int`.

<!-- spec: statements -->
```go
ch := make(chan int, 1)
ch <- 5
got := <-ch
value := got ?? 0
var sending chan<- int = ch.Clone()
_ = value
none := <-sending // ERROR "cannot receive from a send-only channel"
```

## The try operator

The postfix `?` takes the value out of an option or a `Result`, or returns from the function with what it holds instead ([why](../design/01-language-design.md#features-the-goals-force)):

- In a function whose result is an option, `x?` on an option `x` is the value `Some` holds, and when `x` is `None` the function returns `None`.
- In a function whose result is `Result<T, E>`, `x?` on a `Result<U, F>` is the value `Ok` holds, and when `x` is `Err(e)` the function returns `Err` of the error `e`, passed on as an assignment would take it: as it is when `F` is `E`; as a trait value holding it when `E` is a trait that `F` implements; and wrapped in the variant when `E` is an enum with exactly one variant whose only field has type `F`. Two such variants are refused, `? cannot pass on an error of type strconv.Error from a function returning Result<int, Ambiguous>: Ambiguous holds a strconv.Error in First and in Second; convert it`, and an error type that converts in none of these ways is refused with the reason, `: no variant of ConfigError holds a strconv.Error` ([why](../design/05-standard-library.md#the-error-trait-whole-and-no-errors-package)).

The kinds do not mix: `cannot use ? on a Result in a function returning an option`, `cannot use ? on an option in a function returning a Result`. `?` in a function whose result is neither is refused, `? is only allowed in a function returning an option or a Result`, and on an operand that is neither, `? needs an option or a Result on its left, not int`. In a closure, the closure's result decides ([Function literals](#function-literals)). When `x` is a borrow of an option or a `Result`, or a place reached through one, `x?` is a borrow of the same kind of the value it holds, as `??`'s is, and a Copy value is read through it: `o?` is a `ref string` for `o` of type `ref (string?)`, and an `int` for `o` of type `ref (int?)`; the error of an `Err` goes to the caller by value, so it is Copy there, or `?` is refused, `cannot pass on the error of r through a borrow: its type string is not Copy`. Otherwise `x?` moves the option or the `Result` out of `x`: out of an element, which an index only lends, that is refused, `cannot move xs[0].name out of the slice` ([moving out of an element](08-ownership.md#moving-out-of-a-borrow-or-an-element)).

<!-- spec: declarations -->
```go
struct Row { name string?; total Result<int, string> }

func size(r ref Row) int? {
	s := r.name?
	return Some(len(s))
}

func firstSize(rows []Row) int? {
	s := rows[0].name? // ERROR "cannot move rows[0].name out of the slice"
	return Some(len(s))
}

func total(r ref Row) Result<int, string> {
	n := r.total? // ERROR "cannot pass on the error of r.total through a borrow: its type string is not Copy"
	return Ok(n)
}
```

<!-- spec: program -->
```go
package main

import "strconv"

enum ConfigError impl Error {
	BadNumber(cause strconv.Error)
	Missing
}

enum Ambiguous impl Error {
	First(cause strconv.Error)
	Second(cause strconv.Error)
}

func port(text ref string) Result<int, strconv.Error> {
	return strconv.Atoi(text)
}

func same(text ref string) Result<int, strconv.Error> {
	n := port(text)?
	return Ok(n + 1)
}

func asTrait(text ref string) Result<int, Error> {
	return Ok(port(text)?)
}

func wrapped(text ref string) Result<int, ConfigError> {
	return Ok(port(text)?)
}

func firstByte(data ref []u8) u8? {
	b := data.First()?
	return Some(*b)
}

func ambiguous(text ref string) Result<int, Ambiguous> {
	return Ok(port(text)?) // ERROR "Ambiguous holds a strconv.Error in First and in Second; convert it"
}

func mixed(text ref string) int? {
	n := port(text)? // ERROR "cannot use ? on a Result in a function returning an option"
	return Some(n)
}

func main() {
	_ = same("80")
	_ = asTrait("80")
	_ = wrapped("80")
	_ = firstByte([]u8{1})
}
```

## The coalesce operator

```ebnf
CoalesceExpr = Expression "??" CoalesceElse .
CoalesceElse = Expression | "return" [ Expression ] | BreakStmt | ContinueStmt | Block .
```

`x ?? y` is the value an option `x` holds, or a `Result` `x` holds in `Ok`, and when `x` holds none, the value of `y`: `y` is evaluated only then. `x` of any other type is refused, `?? needs an option or a Result on its left, not int`. When `x` is a borrow, or a place reached through one, `x ?? y` is a borrow of the same kind of the value it holds, `b.name ?? "none"` a `ref string` for `b` of type `ref Box`, and `y` gives one, as a value is lent where a borrow is wanted; a Copy value is read through it. Otherwise `x ?? y` is the held value, moved out of `x`, and `y` gives a value of that type, `cannot use a value of type bool as int in else value`.

What follows `??` may instead leave: `return`, with at most one value, `break`, `continue`, or a block, which ends by leaving or in a value of the held type, `the block after ?? must return, break or continue, or end in a value of type int`. `??` is the loosest operator and groups to the right ([Operator precedence](#operator-precedence)).

<!-- spec: declarations -->
```go
func sizes(o int?, r Result<int, string>, items []int?) int {
	a := o ?? 0
	b := r ?? 1
	for _, item := range items {
		n := item ?? continue
		a += n
	}

	c := o ?? { return 0 }
	d := o ?? return 1
	e := o ?? {
		base := 2
		base + 3
	}
	f := o ?? { print("none") } // ERROR "the block after ?? must return, break or continue, or end in a value of type int"
	first := o ?? r ?? 2
	same := o ?? 1 == 2 // ERROR "cannot use a value of type bool as int in else value"
	plain := 3 ?? 0 // ERROR "?? needs an option or a Result on its left, not int"
	return a + b + c + d + e + first
}
```

## If expressions

```ebnf
IfExpr = "if" Expression Block "else" ( Block | IfExpr ) .
```

An `if` written where a value is wanted is an expression: its condition, a `bool`, is evaluated, and then the first block when it is true and the `else` when it is false, and the expression's value is the value of the block that ran. A block's value is the value of its last statement when that statement is an expression; a block that ends in another statement gives the unit, and one that leaves, by `return`, `break`, `continue` or a call of `panic`, gives no value and fits any type. An `if` expression has an `else`, since it gives a value on every path, `expected 'else'`; it takes no initial statement and no binding, which an `if` statement takes ([Statements](07-statements.md)). An `if` that begins a statement is an `if` statement and gives no value, the last statement of a block included.

The branches give values of one type: the value of one branch is assignable to the type of the other, or a branch leaves; else the `if` is refused, `if branches have different types: int and string`. An `if` moves the value of the branch it takes into its result; one whose result is a borrow gives a borrow from every branch ([Temporaries](08-ownership.md#temporaries)).

<!-- spec: statements -->
```go
n := 7
parity := if n % 2 == 0 { "even" } else { "odd" }
digits := if n < 10 { 1 } else if n < 100 { 2 } else { 3 }
var sign int = if n >= 0 { 1 } else { return }
_ = parity
_ = digits
_ = sign
mixed := if n > 0 { 1 } else { "one" } // ERROR "if branches have different types: int and string"
```

<!-- spec: statements -->
```go
n := 7
half := if n > 0 { n / 2 } // ERROR "expected 'else'"
```

## Match expressions

```ebnf
MatchExpr    = "match" Expression "{" [ MatchArm { ( "," | ";" ) MatchArm } [ "," | ";" ] ] "}" |
               "match" "{" [ ConditionArm { ( "," | ";" ) ConditionArm } [ "," | ";" ] ] "}" .
MatchArm     = ( Pattern [ Guard ] | TypePattern | PartsHead ) "=>" ArmBody .
Guard        = "if" Expression .
ConditionArm = Expression "=>" ArmBody .
ArmBody      = Block | "return" [ Expression ] | BreakStmt | ContinueStmt | SimpleStmt .
```

`match x { arms }` evaluates `x`, its *scrutinee*, once, then tries its arms in order: an arm is taken when its pattern matches the value and its guard, when it has one, is true, and the first arm taken runs, its body's value the match's value. Each arm ends with a comma or a newline, the last arm with either or neither. An arm's body is an expression, a block, whose value is its last expression's as an `if`'s block's is, one simple statement, an assignment of one place, a send or an increment, or a `return` with at most one value, a `break` or a `continue`: a comma after the `return`'s value ends the arm. `break` and `continue` in an arm mean the loop around the match, which catches neither ([Statements](07-statements.md)).

A match written where a value is wanted is an expression, and its arms' values have one type as an `if`'s branches do, `match branches have different types: int and string`, an arm that leaves fitting any type; a match written as a statement gives the unit, and its arms' values are dropped. A scrutinee that is a borrow, or a place reached through one, is matched without being moved, and its bindings are borrows ([Patterns and borrows](08-ownership.md#patterns-and-borrows)). A `match` on a type parameter, whose arms are `TypePattern`s, and an arm written once for each variant of a type, `PartsHead`, are given under [Traits and generics](09-traits-and-generics.md). There is no `switch` ([Keywords](02-lexical-elements.md#keywords)).

<!-- spec: declarations -->
```go
enum Command {
	Stop
	Add(n int)
	Say(text string)
}

func run(commands []Command, out chan<- int) int {
	total := 0
	for _, command := range commands {
		match command {
			Stop => break,
			Add(n) if n < 0 => continue,
			Add(n) => total += n,
			Say(text) => out <- len(text),
		}
	}

	return total
}

func describe(c ref Command) string {
	return match c {
		Stop => "stop",
		Add(n) => {
			label := if *n > 9 { "large" } else { "small" }
			label
		},
		Say(_) => "say",
	}
}

func size(c ref Command) int {
	return match c {
		Stop => 0,
		Add(_) => 1,
		Say(_) => "text", // ERROR "match branches have different types: int and string"
	}
}
```

## Patterns

```ebnf
Pattern        = SinglePattern { "|" SinglePattern } .
SinglePattern  = "_" | LiteralPattern [ "..=" LiteralPattern ] | VariantPattern |
                 "(" [ Pattern { "," Pattern } [ "," ] ] ")" .
LiteralPattern = [ "-" ] ( int_lit | float_lit ) | rune_lit | string_lit .
VariantPattern = identifier { "." identifier } [ "(" [ Pattern { "," Pattern } [ "," ] ] ")" ] .
```

A pattern is checked against the type of the value it matches, and matches some values of that type:

- `_`, the wildcard, matches every value and binds nothing.
- A literal matches the value equal to it. It takes the type of the value matched, as a literal takes its context's, and is refused when it is not a value of that type, `cannot use a value of type string as i8 in pattern`, `300 overflows i8`. A `-` before a literal makes the negative number, `-1`, `-2.5`, and a range's bounds may be negative, `-128..=-1`; the negative number is held to the type as the literal is, `-129 overflows i8`, `-1 overflows u8`.
- `lo..=hi`, a range, matches every value from `lo` to `hi`, both included, each end a literal of the value's type.
- A name that denotes a variant without fields matches that variant, `None`, `Idle`, `io.NotExist`; a variant's name followed by patterns in parentheses matches the variant when each of its fields matches the pattern in its place, `Some(n)`, `Busy(jobs)`, one pattern for each field, `Busy has 1 fields, not 2`. A variant of the enum being matched is named without its package even when another package declares it, `End(offset)` for an `io.SeekFrom`. A variant with fields written without parentheses is refused, `Busy has fields; write Busy(...)`, a variant of another type, `Closed is not a variant of State`, and a name with patterns that is no variant, `a pattern with arguments names a variant`.
- `true` and `false` match those values of a `bool`. Any other name of a constant is no pattern, `Limit is a constant, not a pattern: write its value, or a guard, _ if x == Limit`.
- Any other name is a *binding*: it matches every value and declares a variable of that name, in scope in the arm's guard and body, which holds the value matched, moved out of an owned scrutinee unless it is Copy, or a borrow of it ([Patterns and borrows](08-ownership.md#patterns-and-borrows)). A name is bound once in a pattern, `j redeclared in this block`.
- A tuple pattern, `(p1, p2, ...)`, matches a tuple of as many elements when each matches its pattern, `a tuple pattern with 3 elements cannot match (int, string)`; `()` matches the unit, and one pattern in parentheses is that pattern.
- `p1 | p2 | ...`, alternatives, matches a value any of its patterns matches. The alternatives bind no names, `a pattern with alternatives binds no name: write _ for x, or an arm for each alternative`.

<!-- spec: program -->
```go
package main

import "io"

enum Shape {
	Circle(radius f64)
	Rect(width f64, height f64)
	Empty
}

const Limit = 3

func classify(c rune) int {
	return match c {
		'0'..='9' => 1,
		'a'..='z' | 'A'..='Z' => 2,
		'_' => 3,
		_ => 0,
	}
}

func area(s ref Shape) f64 {
	return match s {
		Circle(r) => 3.14 * *r * *r,
		Rect(w, h) => *w * *h,
		Empty => 0.0,
	}
}

func kind(e ref io.Error) int {
	return match e.Kind() {
		io.NotExist => 1,
		io.Permission | io.Exists => 2,
		_ => 3,
	}
}

func pairs(t (int, (bool, string))) int {
	return match t {
		(0, (true, _)) => 1,
		(n, (false, s)) => n + len(s),
		(_, (true, s)) => len(s),
	}
}

func flag(text ref string) bool {
	return match text {
		"-i" | "--ignore" => true,
		_ => false,
	}
}

func wrong(n int, s Shape) int {
	return match n {
		Limit => 1, // ERROR "Limit is a constant, not a pattern: write its value, or a guard, _ if x == Limit"
		-1 => 2,
		-9223372036854775809 => 5, // ERROR "-9223372036854775809 overflows int"
		_ => match s {
			Circle => 3, // ERROR "Circle has fields; write Circle(...)"
			Rect(w) => 4, // ERROR "Rect has 2 fields, not 1"
			_ => 0,
		},
	}
}

func main() {
	_ = classify('7')
	_ = area(ref Empty)
	_ = pairs((1, (false, "x")))
	_ = flag("-i")
}
```

## Guards

A guard, `if c` after an arm's pattern, is a `bool` expression evaluated after the pattern matched, with the pattern's bindings in scope; the arm is taken only when it is true, and the next arm is tried when it is false. A guard runs whether or not its arm is taken, so it must not move a value declared outside it, `cannot move s in a match guard: it runs whether or not its arm is taken; lend it with ref`; it reads, and lends with `ref` ([why](../design/00-syntax-conventions.md#grammar-rules-decided-by-the-parser)).

<!-- spec: declarations -->
```go
func eat(s string) bool { return true }

func peek(s ref string) bool { return true }

func guards(s string, n int) int {
	return match n {
		k if k < 0 => -1,
		_ if peek(s) => 0,
		_ if eat(s) => 1, // ERROR "cannot move s in a match guard: it runs whether or not its arm is taken; lend it with ref"
		_ => 2,
	}
}
```

## Exhaustiveness

A match on a value covers every value of the scrutinee's type: its arms without a guard, together, match every value, else it is refused, naming a value no arm matches, `match is not exhaustive: missing Empty`. An arm with a guard covers nothing, since its guard may be false.

A type whose values are listed by their forms is covered form by form: `bool` by `true` and `false`, an option by `Some` and `None`, a `Result` by `Ok` and `Err`, an enum by each of its variants, and a tuple by its one form, each form covered when the patterns in its parts cover their types in turn. Any other type, a number, a string, a struct, is covered only by a wildcard or a binding: literals and ranges cover none of it, so a match on an integer, a rune or a string ends in `_` or a name, whatever the ranges before it. Alternatives cover what each of them covers when they are a whole arm's pattern; inside a variant's or a tuple's parentheses they cover nothing.

A match on conditions is covered by its arm `_` ([Match on conditions](#match-on-conditions)).

<!-- spec: declarations -->
```go
enum Shape {
	Circle(radius f64)
	Empty
}

func covered(s Shape, b bool, o (int?)?, t (bool, bool)) int {
	first := match s {
		Circle(_) => 1,
		Empty => 0,
	}
	second := match t {
		(true, _) => 1,
		(false, true) => 2,
		(false, false) => 3,
	}
	third := match o {
		Some(Some(_)) => 1,
		Some(None) | None => 0,
	}
	return first + second + third
}

func missing(s Shape, b bool, n i8, o (int?)?) int {
	shape := match s { // ERROR "match is not exhaustive: missing Empty"
		Circle(_) => 1,
	}
	truth := match b { // ERROR "match is not exhaustive: missing false"
		true => 1,
	}
	small := match n { // ERROR "match is not exhaustive: missing _"
		0..=127 => 1,
	}
	nested := match o { // ERROR "match is not exhaustive: missing Some(None)"
		Some(Some(_)) => 1,
		None => 0,
	}
	guarded := match s { // ERROR "match is not exhaustive: missing Empty"
		Circle(_) => 1,
		Empty if b => 0,
	}
	return shape + truth + small + nested + guarded
}
```

## Match on conditions

`match { c1 => b1, c2 => b2, ..., _ => bn }`, a match with no scrutinee, evaluates its arms' conditions in order and runs the body of the first that is true; each condition is a `bool`. Its last arm is `_`, taken when no condition holds, and it is required there, since no condition is known to hold: `a match with no value needs a last arm _ => ..., for when no condition holds`, and an arm after it is refused, `this arm is never reached: the arm _ before it is taken whenever the ones above fail; _ comes last`. An arm is its condition alone, and two conditions are joined with `&&`, `an arm of a match with no value is its condition alone: join two with &&`. A condition, as a guard does, runs whether or not its arm is taken, and does not move a value declared outside it, `cannot move s in the condition of a match arm` ([why](../design/00-syntax-conventions.md#grammar-rules-decided-by-the-parser)).

<!-- spec: declarations -->
```go
func grade(score int) string {
	return match {
		score >= 90 => "A",
		score >= 80 && score < 90 => "B",
		_ => "F",
	}
}

func unordered(score int) string {
	return match {
		score >= 90 => "A",
		_ => "F",
		score >= 80 => "B", // ERROR "this arm is never reached: the arm _ before it is taken whenever the ones above fail; _ comes last"
	}
}

func open(score int) string {
	return match { // ERROR "a match with no value needs a last arm _ => ..., for when no condition holds"
		score >= 90 => "A",
	}
}
```

<!-- spec: declarations -->
```go
func both(a bool, b bool) int {
	return match {
		a if b => 1, // ERROR "an arm of a match with no value is its condition alone: join two with &&"
		_ => 0,
	}
}
```

## Order of evaluation

The operands of an expression are evaluated from left to right, each completely, its own operands, calls and side effects included, before the next: in `f() + g()`, `f` runs before `g`, and in `a[i] + h()` the element is read before `h` runs. In particular:

- a binary operator evaluates its left operand, then its right, but that `&&` and `||` evaluate the right only when the left leaves the answer open, and `??` evaluates its right side only when the left holds no value; an operator a declared type gives through a trait takes its left operand before the right is evaluated;
- a call evaluates the function value, then reads the receiver, then evaluates the arguments from left to right, lending each `mut` argument in its place among them, and lends the receiver last, after the arguments; the function runs when every argument is in ([Evaluation order](08-ownership.md#evaluation-order));
- a composite literal, a tuple and a variant evaluate their parts in the order they are written, a positional struct literal's in its fields' order;
- an index or a slice expression evaluates the value indexed, then the index or the bounds, before it checks the bounds; through an index trait, the value indexed is read, then the key evaluated, then the method called, as a call does;
- a `?` returns from the function as soon as its operand holds no value, and nothing after it in the expression is evaluated;
- an `if` evaluates its condition and then one branch; a `match` evaluates its scrutinee once and then, arm by arm, each pattern and guard, until one arm is taken, and only that arm's body.

A move or a borrow takes effect where its expression is evaluated, and is in force for what is evaluated after it ([Evaluation order](08-ownership.md#evaluation-order), [why](../design/07-lowering.md#evaluation-order-and-temporaries)). A panic in an operand, an index out of range or a division by zero, ends the evaluation there.

<!-- spec: declarations -->
```go
func tick(n mut int) int {
	*n += 1
	return *n
}

func order() int {
	count := 0
	first := tick(mut count) - tick(mut count)
	xs := []int{tick(mut count), tick(mut count)}
	return first + xs[0] + xs[1]
}
```
