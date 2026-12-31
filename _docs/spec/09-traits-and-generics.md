# Traits and generics

A trait names what a type has: methods, functions of the type and fields. A type implements a trait by listing it after `impl` on its declaration and having what the trait requires. A trait is the bound of a type parameter, which a generic declaration is checked against once and compiled for each list of type arguments a program gives it; and a trait's name used as a type is the type of a trait value, which holds a value of any type that implements it. A generic function may also ask, when the program is compiled, which type it was given, and go through that type's fields and variants. The declarations themselves are written as [declarations and scope](05-declarations.md) gives them: [trait declarations](05-declarations.md#trait-declarations), [type parameters](05-declarations.md#type-parameters) and [attributes](05-declarations.md#attributes).

## Traits

A trait's members are of four kinds.

- A **required method** is declared without a body. A type that implements the trait declares a method of that name and signature, `Self` read as the type.
- A **default method** is declared with a body. A type that implements the trait has it unless the type declares a method of that name, which then overrides it.
- A **field**, declared after `var`, is a field every implementing type holds.
- A **function of the type**, declared with no receiver, is a function each implementing type declares as its own, `func Point.Parse(...)` ([functions of a type](05-declarations.md#function-declarations)).

A method's receiver is `Self`, `ref Self` or `mut Self`, and any other is refused, `a trait method's receiver is Self, ref Self or mut Self`. A required method and a function of the type declare no type parameters of their own, `a required method cannot have type parameters: an implementor's method has none`; a default method may. A function of the type is declared by its name alone, `func Of(text ref string) Self`, with `Self` for the implementing type, and one written with a type before its name is refused, `a trait's function is of the type that implements it`; it has no body, `a trait's function has no default body` ([why](../design/00-syntax-conventions.md#functions-of-a-type)).

<!-- spec: declarations -->
```go
trait Shape {
	func (s ref Self) Area() f64
	func (s ref Self) Describe() string { return "a shape" }
}

trait Named {
	var name string
	func (n ref Self) Name() ref string { return ref n.name }
}

trait Parse {
	func Of(text ref string) Self
}

trait Wrong {
	func (s int) Size() int // ERROR "a trait method's receiver is Self, ref Self or mut Self"
	func (s ref Self) Map<U>(u U) U // ERROR "a required method cannot have type parameters"
	func Count() int { return 0 } // ERROR "a trait's function has no default body"
	func Wrong.Make() Self // ERROR "a trait's function is of the type that implements it"
}
```

A default method is checked once, as a function generic over `Self`: in its body a value of `Self` has the fields and methods of the trait and of the traits it refines, and nothing else, and is moved unless the trait refines `Copy`. A default calls a function of the type on `Self`, `Self.Of(text)`. A trait field takes no default value ([trait declarations](05-declarations.md#trait-declarations)), follows the rules of a struct field, and is read through the receiver: a default on `ref Self` lends the field or clones it, and does not move it out ([ownership](08-ownership.md#moving-out-of-a-borrow-or-an-element)).

## Refinement

A trait that names other traits after `:` refines them: every type that implements it implements them too, and must have what each of them requires. Inside the trait the members of the traits it refines are its own. A trait that refines itself, directly or through others, is refused, `trait A refines itself`.

<!-- spec: declarations -->
```go
trait Shape {
	func (s ref Self) Area() f64
}

trait Solid: Shape {
	func (s ref Self) Volume() f64
	func (s ref Self) Density() f64 { return s.Area() / s.Volume() }
}

struct Cube impl Solid { side f64 }

func (c ref Cube) Area() f64 { return 6.0 * c.side * c.side }

func (c ref Cube) Volume() f64 { return c.side * c.side * c.side }

trait A: B {} // ERROR "trait A refines itself"

trait B: A {}
```

## Implementing a trait

A struct, an enum and a type declared with `type` list the traits they implement after `impl` ([ImplList](05-declarations.md#type-declarations)). A trait is implemented only by being listed, by the type or by a trait the type lists that refines it; having the methods is not enough. A name in the list that is not a trait is refused, `int is not a trait`, and so is a trait listed twice, `Shape listed twice`. `Send` is never listed, `Send is not listed: a type is Send when every field is`: a type is `Send` by its structure ([tasks and the memory model](11-tasks-and-memory-model.md)).

Once every method of the package is declared, each type is checked against what it lists, and against the traits those refine:

- The type gets the default methods it does not declare, in [resolution order](#resolution-order-and-super).
- Each required method is declared by the type, or is a default the type has from another of its traits, with the signature the trait gives, `Self` read as the type: the same receiver, taken the same way, the same parameters and the same result. A missing one is refused at the trait's name in the list, `Circle does not implement Shape: missing method Area() f64`, with `, required by Shape` when the requirement comes through a refined trait; one of another signature, `method Circle.Area has the wrong signature for Shape: have (Circle) Area() f64, want (ref Circle) Area() f64`.
- Each function the trait requires is declared as a function of the type, `Circle does not implement Parse: missing function Circle.Of(ref string) Circle`. A method does not stand for a required function, nor a function for a method, `Circle.Of is a method, and Parse wants a function of the type`.
- A default the type overrides is held to the same signature.

<!-- spec: declarations -->
```go
trait Shape {
	func (s ref Self) Area() f64
}

trait Parse {
	func Of(text ref string) Self
}

struct Circle impl Shape, Parse { r f64 }

func (c ref Circle) Area() f64 { return 3.0 * c.r * c.r }

func Circle.Of(text ref string) Circle { return Circle{r: f64(len(text))} }

struct Square impl Shape { side f64 } // ERROR "Square does not implement Shape: missing method Area() f64"

struct Disc impl Shape { r f64 }

func (d Disc) Area() f64 { return d.r } // ERROR "method Disc.Area has the wrong signature for Shape"

struct Ring impl Parse { r f64 } // ERROR "Ring does not implement Parse: missing function Ring.Of(ref string) Ring"

type Count int impl Shape, Shape // ERROR "Shape listed twice"

func (c ref Count) Area() f64 { return 0.0 }
```

### Trait fields

A struct holds the fields of the traits it implements beside its own, in its resolution order, with `Self` read as the struct; a literal of the struct gives them as it gives its own, `Circle{r: 1.0, name: "c"}`, and a field of a trait is read and set on a value of the struct as its own fields are. A field's name means one place: a trait's field that has the name of a field the struct declares is refused, `field name is also a field of Named`, and so are two traits that give the struct a field of one name, `Circle gets a field name from both Tagged and Named` for `struct Circle impl Named, Tagged`. Only a struct has a place for a field: an enum or a type declared with `type` that lists a trait with a field is refused, `Kind is not a struct and cannot carry the field name of Named`.

<!-- spec: declarations -->
```go
trait Named {
	var name string
}

struct Circle impl Named { r f64 }

func circle() string {
	c := Circle{r: 1.0, name: "unit"}
	return c.name
}

struct Label impl Named {
	name string // ERROR "field name is also a field of Named"
}

enum Kind impl Named { Small; Large } // ERROR "Kind is not a struct and cannot carry the field name of Named"
```

## A trait's name

Where a trait is wanted, in an `impl` list, after a trait's `:` and in a bound, a name is looked up as a trait: it names the nearest trait of that name in scope, past any type of that name that shadows it. So a package may declare a type named `Error` and list the predeclared trait `Error` on it. Elsewhere, the name means what the scopes give it ([scope](05-declarations.md#scope), [why](../design/00-syntax-conventions.md#traits)).

<!-- spec: declarations -->
```go
struct Error impl Error {
	text string
}

func fail() Error { return Error{text: "failed"} }
```

## Resolution order and super

A type's methods are found in its *resolution order*: the methods the type declares; then its traits, taken from its `impl` list from right to left, each trait followed by the traits it refines, right to left in its own list, and a trait reached more than once kept only at the last place it is reached, so that a trait always comes before the traits it refines. The first default found for a name the type does not declare is the one the type has. Which method a call reaches is decided when the program is compiled, for each type, and every call of a method on a value of a declared type, or of a type parameter in each instance, is a direct call ([why](../design/01-language-design.md#traits)).

Two traits that each give a default of one name, neither refining the other, are an *ambiguity*: the type is refused, `Circle inherits Describe from both Shape and Printed: declare Circle.Describe to choose`, unless it declares the method itself. A default in a trait that a winning default's trait refines is overridden by it, and is no ambiguity.

`super.M(args)`, written in a method, calls the next definition of `M` after the one being checked: in a method a type declares, the first default for `M` in the type's resolution order; in a trait's default, the first default for `M` among the traits that trait refines, in their order, for the type that inherits it. The receiver is the method's own, taken as `M`'s receiver says. `super` is written only in a method, `super is only defined inside a method`, and only called, `super.Describe must be called`; a `super.M` with no default after the one being checked is refused, `no trait of Circle defines Describe with a body`.

<!-- spec: declarations -->
```go
trait Shape {
	func (s ref Self) Describe() string { return "a shape" }
}

trait Round: Shape {
	func (s ref Self) Describe() string { return "round, " + super.Describe() }
}

trait Printed {
	func (s ref Self) Describe() string { return "printed" }
}

struct Circle impl Round { r f64 }

struct Disc impl Round { r f64 }

func (d ref Disc) Describe() string { return "a disc, " + super.Describe() }

struct Stamp impl Shape, Printed { r f64 } // ERROR "Stamp inherits Describe from both Printed and Shape: declare Stamp.Describe to choose"

struct Seal impl Shape, Printed { r f64 }

func (s ref Seal) Describe() string { return "a seal" }

func describe() string {
	value := super.Describe() // ERROR "super is only defined inside a method"
	return Circle{r: 1.0}.Describe()
}
```

`Circle{r: 1.0}.Describe()` is `"round, a shape"`, and `Disc{r: 1.0}.Describe()` is `"a disc, round, a shape"`.

## The standard traits

These traits are predeclared ([predeclared identifiers](05-declarations.md#predeclared-identifiers)). Every method is on `ref Self` but `Drop`'s, on `mut Self`, the arithmetic operator traits', on `Self`, and those of `IndexMut` and `LookupMut`, on `mut Self`: indexing lends and never consumes, so the index traits' methods take their receiver lent.

| Trait | Requires | Refines |
|---|---|---|
| `Copy` | nothing: a value is copied where it would move | |
| `NoCopy` | nothing: a value moves, whatever the type is made of | |
| `Clone` | `Clone() Self` | |
| `Eq` | `Eq(o ref Self) bool` | |
| `Ord` | `Cmp(o ref Self) Ordering` | `Eq` |
| `Hash` | `Hash() u64` | `Eq` |
| `Error` | `Error() string` and `Source() Error?` | |
| `Drop` | `Drop()`, on `mut Self` | |
| `Send` | nothing, and is never listed | |
| `Word` | nothing, and is never listed | |
| `Add`, `Sub`, `Mul`, `Div`, `Rem` | `Add(o Self) Self`, and so on, on `Self` | |
| `Neg` | `Neg() Self`, on `Self` | |
| `Index<K, V>` | `Index(k K) ref V` | |
| `IndexMut<K, V>` | `IndexMut(k K) mut V`, on `mut Self` | `Index<K, V>` |
| `Lookup<K, V>` | `Get(k K) ref V?` | |
| `LookupMut<K, V>` | `GetMut(k K) mut V?`, on `mut Self` | `Lookup<K, V>` |
| `Reflect`, `Opaque`, `Attribute` | nothing | |
| `FieldAttribute`, `VariantAttribute`, `TypeAttribute` | nothing | `Attribute` |

Some types implement a standard trait by their structure, with nothing listed:

- `Copy`, `Send` and `Word` are properties of a type's structure alone, as [Copy types](08-ownership.md#copy-types) and [tasks and the memory model](11-tasks-and-memory-model.md) give, a struct's and an enum's included.
- `Eq`: the number types, `bool`, `string`, a channel type, and an option, a tuple, an owned pointer, a `ref` and an enum whose parts are all `Eq`; these are the comparable types of [comparison operators](06-expressions.md#comparison-operators). A `ref` compares and hashes as what it borrows. An array, a slice, a map, a `mut` borrow, a function type and a trait value are not `Eq`.
- `Hash`: the `Eq` types but `f32` and `f64`, since a NaN equals no value, itself included, and those whose parts are not `Hash`.
- `Ord`: the number types and `string`.
- `Clone`: every predeclared type, a channel and a function type, and a slice, an array, an option, a result, a map, a tuple and an owned pointer whose parts are `Clone`; a borrow is not.
- A type declared with `type` over a predeclared type or a type literal, `type ID int`, implements what that type does, and what it lists. When it declares `Eq`, `Cmp`, `Hash` or `Clone` with the trait's signature, that method is the one `==`, a comparison through a bound, a slice, a map or a derived method calls, listed or not; a method of that name with another signature, `Hash() string`, is not the trait's.

A type is `Word` when one atomic instruction of the processor reads and writes a value of it whole: an integer type, `bool`, an enum whose variants carry no fields, and a type declared over one of them that implements neither `Drop` nor `NoCopy`. Each is `Copy` and at most eight bytes, and its `Eq` is the equality of its bits, which is why a floating-point type is not one. `Word` is the bound by which `sync.Atomic<T>` chooses one instruction over a lock, a program may bound a type parameter by it, and a type never lists it, `Word is not listed: a type is Word when one instruction reads and writes it whole`.

A struct implements `Clone`, `Eq`, `Ord`, `Hash` and `Error` only by listing them, and an enum `Clone`, `Ord` and `Error`; a type implements `Drop`, the operator traits, the index traits and every trait a program declares only by listing them, the numbers' and `string`'s operators aside ([operator traits](#operator-traits)). The numbers, `bool` and `string` have methods named `Eq`, `Cmp` and `Clone`, and `Hash`, with their own type for `Self`, taking the other operand by value, or lent for a string; `bool` has no `Cmp`, and `f32` and `f64` have a `Hash` method though they are not `Hash`.

### Derived methods

A declared type that lists `Clone`, `Eq`, `Ord`, `Hash` or `Error`, or a trait that refines one of them, and declares no method the trait requires, has the method *derived*, written by the compiler, a struct's and an enum's from its fields:

- `Clone` clones each field; `Eq` is true when every field is equal, an enum's when the two are one variant with equal fields; `Cmp` orders by the fields in their declared order, an enum's by its variants' order and then their fields; `Hash` hashes the fields. Each field, and each field of each variant, must implement the trait, and the first that does not is refused, `Bag does not implement Eq: field items has type []f64, which is not Eq`, or for an enum, `variant Leaf has a field of type ...`.
- `Error` is the value as the verb `%v` prints it, so each field must be one the `fmt` package prints, and `Source` is `None`.
- `Copy` is no method; listing it asks the compiler to confirm that every field is `Copy` and that the type implements neither `Drop` nor `NoCopy` ([Copy types](08-ownership.md#copy-types)).

A type declared with `type` over one that is neither a struct nor an enum has the method derived from that type:

- `Eq` compares, and `Clone` clones, what the type holds: the elements of a slice or an array, the parts of a tuple, the value of an option, a result or an owned pointer, and for `Clone` a map's keys and values. Two slices are equal when their lengths are and each element equals the other's in its place. Each part must have the trait, a type parameter by its bound; a borrow compares as what it borrows, and a `ref`, as any `Copy` value, clones as its bytes. The first part that does not is refused, `Files does not implement Clone: it holds File, which is not Clone`. A map has no derived `Eq`, `Scores does not implement Eq: it is declared over map[string]int, which is not Eq`.
- `Ord`, `Hash` and `Copy` are the type's own, which must implement them, `Version does not implement Ord: it is declared over []int, which is not Ord`.
- `Error` is the value as `%v` prints it, so the type must be one the `fmt` package prints.

A trait value has none of `Eq`, `Ord`, `Hash`, `Clone` and `Copy`, though its trait refine one, so a part or a field that is one is refused as well.

A method the type declares is kept, and checked as any is. A type that lists `Hash`, and declares one of `Eq` and `Hash` and has the other derived, is refused, `writes one of Eq and Hash and derives the other: write both or neither, since equal values must hash alike`. `Drop` is never derived; what a type that implements it is and may do is as [types that implement Drop](08-ownership.md#types-that-implement-drop) gives.

<!-- spec: declarations -->
```go
struct Point impl Clone, Eq, Hash, Ord, Copy { x int; y int }

enum Tree impl Clone { Leaf(n int); Node(kids []Tree) }

struct Bag impl Eq { items []f64 } // ERROR "Bag does not implement Eq: field items has type []f64, which is not Eq"

struct Key impl Hash { n int } // ERROR "Key writes one of Eq and Hash and derives the other"

func (k ref Key) Eq(o ref Key) bool { return k.n == o.n }

struct ParseError impl Error { line int; reason string }

func points(p Point) bool {
	q := p.Clone()
	return p == q && p.Cmp(ref q) == Equal
}
```

### Opaque structs

A struct that implements `Opaque` is made by its own package alone, so having a value of it says what the package checked before making one ([why](../design/00-syntax-conventions.md#opaque-structs)). Its own package writes its literal as any struct's. For every other package a literal is refused, `cannot build account.Administrator with a literal: it is Opaque, so only package account makes one; use account.Login`, the message naming a function of the package that gives one, and so is a reflecting function used with it, `account.Administrator is Opaque, so only package account builds one or reads its fields; use what package account exports for it` ([what reflection reaches](#what-reflection-reaches)), and a view of a borrowed one as another type, `cannot convert ref account.Administrator to Look: account.Administrator is Opaque, so only package account sees one as another type` ([conversions](04-types.md#conversions)).

It has no zero value in any package, its own included: a declaration without a value is refused, `cannot declare a without a value: account.Administrator is Opaque, made only by package account, and has no zero value; give it one from account.Login, or declare it account.Administrator?`, and so is each other way of making one that [zero values](04-types.md#zero-values) lists, a conversion among them. A value it was given a program copies, when the struct is `Copy`, moves, lends, passes and holds as any other.

Only a struct implements `Opaque`, or a trait that refines it, `Phase cannot be Opaque: only a struct can be`. The struct exports no field, a field a trait gives it included, `Email cannot be Opaque: its field Address is exported, so any package could change it`, and does not implement `Reflect`, `Email cannot be Opaque and Reflect: Reflect lets every package build one, and Opaque lets none`.

<!-- spec: declarations -->
```go
struct Email impl Clone, Opaque { address string }

func ParseEmail(text string) Email? {
	if !text.Contains("@") {
		return None
	}

	return Some(Email{address: text})
}

func (e ref Email) Address() ref string { return ref e.address }

struct Letter { to Email; body string }

struct Site impl Opaque { Host string } // ERROR "Site cannot be Opaque: its field Host is exported"

enum Phase impl Opaque { Idle; Busy } // ERROR "Phase cannot be Opaque: only a struct can be"

struct Both impl Opaque, Reflect { n int } // ERROR "Both cannot be Opaque and Reflect"

func opaque() {
	var none Email // ERROR "cannot declare none without a value: Email is Opaque"
	var letter Letter // ERROR "cannot declare letter without a value: Letter has no zero value"
	var maybe Email?
	maybe = ParseEmail("ada@example.org")
	_ = maybe
	_ = none
	_ = letter
}
```

### Equality and map keys

`==` and `!=` on a struct go through its `Eq`, written or derived; on an enum, through its `Eq` when it writes or lists one, by its variants and fields otherwise; and on any other declared type, through its `Eq` when it writes or lists one, as the type underneath compares otherwise ([comparison operators](06-expressions.md#comparison-operators)). `<`, `<=`, `>` and `>=` apply to the numbers, the strings and the types declared over them alone; a type that implements `Ord`, and a type parameter bounded by it, is ordered by calling its `Cmp`, and `a < b` on it is refused, `operator < is not defined on T`.

A map's key type implements `Hash`, and so `Eq`: a map finds a key by the key's `Hash` and `Eq`, written or derived. A key type that does not is refused, `f64 cannot be a map key: it does not implement Hash`; so is one that writes its `Eq` and not its `Hash`, whose equal keys would hash apart, `Code cannot be a map key: it writes Eq and not Hash, and equal values must hash alike`; and a trait value is never a key, whatever its trait refines, `cannot be a map key: a trait value cannot be one` ([map types](04-types.md#map-types)).

<!-- spec: declarations -->
```go
struct Id impl Eq, Hash { n int }

enum Color { Red; Green }

struct Place { x int }

var byId map[Id]string

var byColor map[Color]int

var byPlace map[Place]int // ERROR "Place cannot be a map key: it does not implement Hash"

var byWeight map[f64]int // ERROR "f64 cannot be a map key: it does not implement Hash"

enum Reading { Temperature(t f64); Missing }

var byReading map[Reading]int // ERROR "Reading cannot be a map key: it does not implement Hash"

type Code int

func (a ref Code) Eq(b ref Code) bool { return int(*a)%10 == int(*b)%10 }

var byCode map[Code]int // ERROR "Code cannot be a map key: it writes Eq and not Hash, and equal values must hash alike"

func less<T: Ord>(a ref T, b ref T) bool {
	return a.Cmp(b) == Less
}
```

### Operator traits

A struct or an enum that lists `Add`, `Sub`, `Mul`, `Div` or `Rem` has the binary operator `+`, `-`, `*`, `/` or `%` through the method of that name, and one that lists `Neg` the unary `-`; each method takes its receiver by value and returns `Self`, and how an operator calls it is as [arithmetic operators](06-expressions.md#arithmetic-operators) gives. A binary operator trait takes one type argument, the type of the right operand, `Mul<f64>`, and `Mul` alone is `Mul<Self>`: `Mul` listed satisfies a bound `Mul<V>` for the type `V` itself, and `Mul<V>` listed on `V` satisfies `Mul`. A type lists one instance of each operator trait, `Mul listed twice`. Any other standard trait takes no type argument, `Eq takes no type arguments`, and an operator trait takes one, `Mul takes one type argument, the type of the other operand`. The numbers implement every operator trait with their own type on the right, and `string` implements `Add`. `a op= b` is `a = a op b` for every type `op` applies to ([why](../design/00-syntax-conventions.md#traits)).

<!-- spec: declarations -->
```go
struct Vec impl Add, Mul<f64>, Neg, Copy { x f64; y f64 }

func (a Vec) Add(b Vec) Vec { return Vec{x: a.x + b.x, y: a.y + b.y} }

func (a Vec) Mul(k f64) Vec { return Vec{x: a.x * k, y: a.y * k} }

func (a Vec) Neg() Vec { return Vec{x: -a.x, y: -a.y} }

func scale(v Vec) Vec {
	w := v + v * 2.0
	w += -v
	return w
}

struct Pair impl Eq<int> { a int } // ERROR "Eq takes no type arguments"
```

### Index traits

A struct or an enum that lists an index trait has the index expression `c[k]` through its methods ([index expressions](06-expressions.md#index-expressions)), in one of two forms. `Index<K, V>` and `IndexMut<K, V>` give the *place form*: `c[k]` is the element, of type `V`, that `Index` lends where it is read and `IndexMut` lends where it is changed or lent `mut`, a place as a slice's element is. `Lookup<K, V>` and `LookupMut<K, V>` give the *option form*, for a container whose key may have no element: `c[k]` is the option `Get` lends, and `mut c[k]` the one `GetMut` lends. `K` is the type of the key, passed as the method's argument, a borrow `ref K` when the container lends its keys, and `V` the element's; `V` is not a borrow in `IndexMut` and `LookupMut`, `cannot write mut of a borrow type: IndexMut lends mut ref f64; write the type it borrows`.

Each takes its two type arguments, `Index takes two type arguments, the key's type and the element's`, and a type lists one instance of each, as of any generic trait. `IndexMut` refines `Index`, and `LookupMut` `Lookup`, at the same arguments, so a type that lists the first writes both methods. A type is indexed in one form, `Grid lists Index and Lookup: a type is indexed as a place or as an option, not both`, and a bound or a trait that asks for both is refused alike. Only a struct or an enum lists one, `Index is listed by a struct or an enum: Rows is declared over []f64`: an array, a slice, a map and a string keep their own index. A type parameter bounded by an index trait is indexed through it, and a name a package declares that is not a trait, `arena.Index<T>`, hides none of them from an `impl` list ([why](../design/00-syntax-conventions.md#the-index-operator-traits)).

<!-- spec: declarations -->
```go
struct Grid impl IndexMut<int, []f64> { rows [][]f64 }

func (g ref Grid) Index(i int) ref []f64 { return ref g.rows[i] }

func (g mut Grid) IndexMut(i int) mut []f64 { return mut g.rows[i] }

func diagonal<C: IndexMut<int, []f64>>(c mut C, n int, v f64) {
	for i := 0; i < n; i++ {
		c[i][i] = v
	}
}

func trace(g ref Grid) f64 {
	t := 0.0
	for i := 0; i < len(g.rows); i++ {
		t += g[i][i]
	}

	return t
}

struct Both impl Index<int, f64>, Lookup<int, f64> { v []f64 } // ERROR "Both lists Index and Lookup: a type is indexed as a place or as an option, not both"

type Rows []f64 impl Index<int, f64> // ERROR "Index is listed by a struct or an enum: Rows is declared over []f64"
```

## Trait values

A trait's name used as a type is the type of a *trait value*, which owns a value of any type that implements the trait; how a value becomes one, and what a trait value is not, are as [trait types](04-types.md#trait-types) gives ([why](../design/00-syntax-conventions.md#traits)). A call of a method on a trait value calls, through a table made for the value's type when the program is compiled, the method that type has, its own or a default it inherits; a trait value is dropped by dropping the value it holds.

On a trait value, `x.f` reaches the fields and methods of the trait and of the traits it refines, but for those a table cannot hold, which are refused with the reason:

- a method whose parameters or result mention `Self`, `cannot call Same through Shape: its signature mentions Self`, and a field whose type does, `cannot reach kids through Tree: its type mentions Self`;
- a method with type parameters of its own, `cannot call Map through Shape: it has type parameters, compiled for each type, which a trait value's table cannot hold; take the value as a bound`;
- a function of the type, which takes no value, and is not reached through the trait's name either, `Shape has no function Unit`.

A trait value is `Send` when its trait refines `Send`, and not otherwise, since the type of the value it holds is not known ([tasks and the memory model](11-tasks-and-memory-model.md)). A trait value is a type argument for a type parameter bounded by its own trait, or by a trait that trait refines, only when every method, function and field of the bound's traits can be reached through it; otherwise the use is refused, `cannot use Shape as the type parameter T of total: the method Same of Shape mentions Self`. A trait value is not a value of another trait.

<!-- spec: declarations -->
```go
trait Shape {
	func (s ref Self) Area() f64
	func (s ref Self) Same(o ref Self) bool
	func (s ref Self) Map<U>(u U) U { return u }
	func Unit() Self
}

func area(s Shape) f64 { return s.Area() }

func same(s Shape, t Shape) bool {
	return s.Same(t) // ERROR "cannot call Same through Shape: its signature mentions Self"
}

func mapped(s Shape) int {
	return s.Map(1) // ERROR "cannot call Map through Shape: it has type parameters"
}

func unit() Shape {
	return Shape.Unit() // ERROR "Shape has no function Unit"
}

func total<T: Shape>(xs ref []T) f64 { return 0.0 }

func shapes(xs ref []Shape) f64 {
	return total(xs) // ERROR "cannot use Shape as the type parameter T of total"
}

trait Measured: Send {
	func (m ref Self) Size() f64
}

trait Local {
	func (l ref Self) Size() f64
}

func sum<T: Measured>(xs ref []T) f64 { return 0.0 }

func measure(xs []Measured, m Measured, l Local) f64 {
	spawn func() { _ = m.Size() }()
	spawn func() { _ = l.Size() }() // ERROR "Local does not refine Send"
	return sum(ref xs)
}
```

## Generic traits

A trait declared with type parameters is *generic*, `trait Listener<E>`, and is named with its type arguments, `Listener<Order>`, an *instance* of it, wherever it is named: in an `impl` list, in a bound and as a type. A generic trait named without them is refused, in an `impl` list or a bound `Listener takes 1 type argument: Listener<...>`, and as a type as [trait types](04-types.md#trait-types) gives; with a number of them other than its parameters', `Listener takes 1 type argument`. In an instance, each type parameter of the trait is read as its argument, in the members' signatures and in its defaults. An argument may name a type parameter of the declaration that lists or bounds it, `struct Logged<E> impl Listener<E>`.

An instance with every argument given is a type, the type of a trait value of that instance ([trait types](04-types.md#trait-types)); each instance is its own type, and a value of one is not a value of another, `Listener<int> and Listener<string> are two instances of Listener, each its own type`.

A type implements a generic trait at one argument: one type does not implement two instances of one trait, by listing them or through the traits they refine. Two listed are refused, `Listener<string> listed with another instance of Listener: a type implements a generic trait at one argument`, and one listed and one reached through refinement, `Audit implements Listener<int> and through Refunds, Listener<string>: a type implements a generic trait at one argument`; the same holds for the bounds of one type parameter, and for the traits a trait refines. Inference reads that one instance off a type: a type argument that a bound names, `L: Listener<E>`, is inferred from the instance the type given for `L` implements ([generic calls](06-expressions.md#generic-calls), [why](../design/00-syntax-conventions.md#an-instance-of-a-generic-trait-as-a-type)).

<!-- spec: declarations -->
```go
trait Listener<E> {
	func (l mut Self) On(e ref E)
	func (l mut Self) OnAll(es ref []E) {
		for _, e := range es {
			l.On(e)
		}
	}
}

struct Audit impl Listener<int> { seen int }

func (a mut Audit) On(e ref int) { a.seen += 1 }

struct Logged<E> impl Listener<E> { count int }

func (l mut Logged<E>) On(e ref E) { l.count += 1 }

func send<E, L: Listener<E>>(l mut L, e E) { l.On(ref e) }

func notify<E>(ls mut []Listener<E>, e ref E) {
	for i := 0; i < len(ls); i++ {
		ls[i].On(e)
	}
}

func events() {
	var audit Audit = Audit{seen: 0}
	send(mut audit, 5)
	listeners := []Listener<int>{Audit{seen: 0}, Logged<int>{count: 0}}
	notify(mut listeners, ref 1)
}

trait Refunds: Listener<string> {}

struct Both impl Listener<int>, Listener<string> { n int } // ERROR "Listener<string> listed with another instance of Listener"

func (b mut Both) On(e ref int) {}

struct Mixed impl Listener<int>, Refunds { n int } // ERROR "Mixed implements Listener<int> and through Refunds, Listener<string>: a type implements a generic trait at one argument"
```

## Generic declarations

A struct, an enum, a trait, a type declared with `type`, a function and a method may declare type parameters ([type parameters](05-declarations.md#type-parameters)). A generic type is a type only as an instance, its arguments written or inferred ([instances of generic types](04-types.md#instances-of-generic-types)); a generic function or method is called with its arguments written or inferred, and is not a value otherwise ([generic calls](06-expressions.md#generic-calls)). A method of a generic type belongs to every instance of the type, its receiver naming the type's parameters ([method declarations](05-declarations.md#method-declarations)); a method may declare type parameters of its own, after its name, on a generic type or on one that is not, and its call gives or infers them as a generic function's does ([why](../design/00-syntax-conventions.md#types)).

<!-- spec: declarations -->
```go
struct Stack<T> { items []T }

func Stack<T>.New() Stack<T> { return Stack<T>{items: []T{}} }

func (s mut Stack<T>) Push(v T) { s.items.Push(v) }

func (s ref Stack<T>) Map<U>(f func(ref T) U) Stack<U> {
	out := Stack<U>.New()
	for _, v := range s.items {
		out.Push(f(v))
	}
	return out
}

enum Tree<T> { Leaf(v T); Node(left *Tree<T>, right *Tree<T>) }

type Pair<T> (T, T)

func consume<T>(p Pair<T>) Pair<T> { return p }

func stacks() {
	var s Stack<int> = Stack<int>.New()
	s.Push(1)
	words := s.Map(func(v ref int) string { return "n" })
	_ = words
}
```

### Bounds

A type parameter's bounds are the traits after its `:`, joined with `+`; a bound may be an instance of a generic trait, and its arguments may name the declaration's type parameters, `T: Mul<T>`. A type argument must implement each bound of its parameter, or the use is refused, `cannot use Point as the type parameter T of largest: Point does not implement Ord`; an inferred argument is held to the bounds as a written one is.

A generic declaration is checked once, for every type argument its bounds admit. In its body a value of a type parameter `T` has what the bounds give and nothing else:

- the fields and methods the bounds' traits, and the traits they refine, declare, `x.f` and `x.M(...)`, with `T` for `Self`; any other is refused, `Clone is not a field or method of ref T: no bound of T declares it`;
- the functions of the type the bounds declare, called on the parameter, `T.Of(text)`, and not on a value, `Of is a function of T, which takes no value of it: call T.Of(...)`;
- `==` when a bound is `Eq`, or refines it; `Cmp`, never `<`, when one is `Ord`; the operator of an operator trait it is bounded by;
- copies when a bound is `Copy`; otherwise a value of `T` moves ([moves](08-ownership.md#moves));
- no zero value: `var t T` is refused, `T has no zero value` ([zero values](04-types.md#zero-values)).

How a borrow is followed through a generic body, and the type arguments that hold one, are as [borrows in generic code](08-ownership.md#borrows-in-generic-code) gives.

<!-- spec: declarations -->
```go
trait Parse {
	func Of(text ref string) Self
}

func read<T: Parse>(text ref string) T { return T.Of(text) }

func twice<T: Copy>(v T) (T, T) { return (v, v) }

func same<T: Eq>(a ref T, b ref T) bool { return a == b }

func largest<T: Ord + Copy>(xs ref []T) T? {
	var best T? = None
	for _, x := range xs {
		best = match best {
			Some(b) => if x.Cmp(ref b) == Greater { Some(x) } else { Some(b) },
			None => Some(x),
		}
	}
	return best
}

struct Point { x int }

func uses() {
	values := []int{3, 1, 2}
	top := largest(ref values)
	points := []Point{Point{x: 1}}
	best := largest(ref points) // ERROR "cannot use Point as the type parameter T of largest: Point does not implement Ord"
	_ = top
}

func moved<T>(v T) (T, T) {
	return (v, v) // ERROR "use of moved value v"
}

func cloned<T>(v ref T) T {
	return v.Clone() // ERROR "Clone is not a field or method of ref T: no bound of T declares it"
}

func empty<T>() T {
	var t T // ERROR "T has no zero value"
	return t
}
```

### Length parameters

A type parameter bounded by `int` is a *length parameter*: it stands for a constant `int`, the length an instance gives it, and not for a type. `int` is its one bound, `a length parameter is bounded by int alone`, and a bound that is a type and no trait is refused otherwise, `a type parameter is bounded by traits, or by int for a length` ([why](../design/00-syntax-conventions.md#a-length-as-a-generic-parameter)).

- **Its argument** is an integer literal, `Ring<byte, 1024>`, the name of a constant, `Ring<byte, Capacity>`, a constant expression in parentheses, `Ring<byte, (1 << 10)>`, or a length parameter of the declaration around it, passed on; it is held to what an array's length is held to, `array length must be a non-negative integer constant`. A type where a length is wanted, or a length where a type is, is refused, `Ring's N is a length: give it a constant int, not int`, `Ring's T is a type, not 1024`. Two instances are one type when their arguments are, a length by its value.
- **Inference** gives a length parameter the length of an array argument, `[N]T` against `[4]f64`, and the length a generic type's argument holds, `Ring<T, N>` against `Ring<byte, 16>`, as it gives a type parameter its type ([generic calls](06-expressions.md#generic-calls)).
- **In the declaration** `N` is a value of type `int`, the instance's length, and the length of an array in a type, `[N]T`, `[N][N]f64`. It is no constant: `const h = N / 2` is refused, `N is a length each instance gives, not a constant: use it as a value`. In a type, an array's length is a length parameter or a constant, `[N * 2]T` refused, `an array's length in a generic declaration is a length parameter or a constant`. An array a length parameter sizes has the zero value of its element in every slot when the element has one, `[N]byte{}`, and is written empty, `an array of a length parameter's length is written empty, [N]int{}, or made with make([N]int, v)`; `make([N]T, v)` fills one ([built-in functions](06-expressions.md#built-in-functions)).
- **A constant index** into an array a length parameter sizes is checked against the length of each instance the package declaring it makes ([the checks of an instance](#the-checks-of-an-instance)); one an instance made in another package reaches, and any other index, is checked as the program runs.

<!-- spec: declarations -->
```go
const capacity = 4

struct Ring<T, N: int> {
	slots [N]T?
	count int
}

func (r mut Ring<T, N>) Push(v T) bool {
	if r.count == N {
		return false
	}

	r.slots[r.count] = Some(v)
	r.count++
	return true
}

func Sum<N: int>(xs ref [N]f64) f64 {
	total := 0.0
	for i := 0; i < N; i++ {
		total += xs[i]
	}

	return total
}

func lengths() {
	r := Ring<string, capacity>{}
	_ = r.Push("a".Clone())
	_ = Sum(ref [3]f64{1, 2, 3})
	_ = Sum<2>(ref [2]f64{1, 1})
	big := Ring<byte, (1 << 10)>{}
	_ = big
}

struct Window<N: u8> { at int } // ERROR "a length parameter is bounded by int alone"

struct Twice<T, N: int> { both [N * 2]T } // ERROR "an array's length in a generic declaration is a length parameter or a constant"

var wrong Ring<byte, int> // ERROR "Ring's N is a length: give it a constant int, not int"
```

### Instantiation

A generic declaration is compiled once for each distinct list of type arguments a program instantiates it with, each instance a declaration of its own, its type parameters replaced by its arguments: a call of a method or of a function of the type on a value or a type parameter in it is a direct call of that type's own. Two instances of one declaration with identical arguments are one ([type identity](04-types.md#type-identity)).

Since each instance is compiled, the instances a program needs are finite. A generic type that refers to itself, directly or through other generic types, with arguments that grow, is refused, `S<T> refers to itself as S<[]T>, whose arguments grow with each instance: it would need instances without end`; so is a generic function that calls itself, or another that calls it back, with an argument that wraps its own type parameter, `the call deeper<[]T> grows the type parameter T each time around: it would need instances without end`. A type that holds itself by value, generic or not, is refused, `invalid recursive type`; only a pointer, a slice or a map breaks the chain ([why](../design/00-syntax-conventions.md#types)).

<!-- spec: declarations -->
```go
struct List<T> { head *List<T>? }

struct S<T> { next *S<[]T>? } // ERROR "S<T> refers to itself as S<[]T>, whose arguments grow with each instance"

func deeper<T>(v T, n int) {
	if n > 0 {
		deeper<[]T>([]T{v}, n - 1) // ERROR "grows the type parameter T each time around"
	}
}
```

## Compile-time reflection

A generic function may ask which type its type parameter is, go through a struct's fields and an enum's variants, reach a field, and build a value from its fields, all while the program is compiled: the function is checked once, as any generic function, and compiled for each type with the one arm the type matches kept and each loop over parts written out once per part. Nothing describing a type is kept in the program when it runs ([why](../design/11-reflection-at-compile-time.md)).

```ebnf
TypePattern  = "_" | "struct" | "enum" | Type { "|" Type } .
PartsHead    = "for" identifier ":=" "range" Expression .
PartsElement = "for" identifier ":=" "range" Expression "{" [ "[" identifier "]" ":" ] Element [ ";" ] "}" .
PartSelector = "." "[" identifier "]" .
PartType     = identifier "." "type" .
```

A `TypePattern` is an arm of a match on a type, and a `PartsHead` the head of the arm a match writes once for each variant ([match expressions](06-expressions.md#match-expressions)); a `PartsElement` is an element of a composite literal and the one argument of a call ([composite literals](06-expressions.md#composite-literals), [primary expressions](06-expressions.md#primary-expressions)); a `PartSelector` follows a primary expression; and a `PartType` stands where a type's name does, its `identifier` a part a loop gives.

### Match on a type

A `match` whose value is a type parameter's name is a *match on a type*: its arms are `TypePattern`s ([match expressions](06-expressions.md#match-expressions)). The name is a type parameter of the function, of its receiver's type or of the trait whose default holds it, a shape's name an outer arm bound, or a field's type, `f.type`. A value of the parameter's name in scope hides it, and is refused, `T is a value here, which hides the type parameter`. `match Self` is refused, `a match on a type is on a type parameter by its name, and Self is none`: `Self` is passed to a generic function, which matches on its own parameter. A match on any other name is a match on a value, and a type is no value, `int (type) is not an expression`.

The arms are tried in order and the first that takes the type is the one the instance keeps:

- **A type**, `int`, `Point`, `List<int>`, takes that type alone. A type declared over another takes the arm that names it, its kind's or `_`, and never the arm of the type it is declared over.
- **A shape**, `E?`, `[]E`, `*E`, `map[K]V`, `[N]E`, takes any type of that form; a name in it that names nothing in scope is a type parameter of the arm's own, bound to the part the type has there, and in `[N]E`, `N` is the array's length, an `int` value, not a constant.
- **A trait** with no type arguments takes any type that implements it; in the arm the parameter is bounded by the trait as well, and its methods and functions are called. A generic trait is not named in an arm, `an arm names a trait, not an instance of a generic one`.
- **`struct`** takes any struct, and **`enum`** any enum, and in the arm the type's parts are reached by `fields` and `variants`.
- **`_`** takes every type.
- **Types joined by `|`** take any of them, and the arm is checked once for each.

In an arm, the type parameter is read as what the arm matched: a value `v` of type `ref T` in an `int` arm is a `ref int`. An arm takes no guard, `an arm of a match on a type takes no guard`. A name that is neither a type nor a trait, standing alone as an arm, is refused, since it would take every type, `Shw names no type or trait: an arm for any type is _`; and an arm the parameter's bounds rule out, `T is never Point: Point does not implement Ord`. A match on a type is not exhaustive by itself: an instance whose type no arm takes is refused where the function is used, as [the checks of an instance](#the-checks-of-an-instance) gives.

<!-- spec: declarations -->
```go
struct Point { x int; y int }

type Celsius f64

func kind<T>(v ref T) string {
	return match T {
		Point => "a point",
		i8 | i16 | i32 | i64 | int => "an integer",
		f64 => "a float",
		string => "text",
		E? => "an option",
		[]E => "a slice",
		[N]E => "an array",
		struct => "a struct",
		enum => "an enum",
		_ => "something else",
	}
}

func names() {
	_ = kind(ref Point{x: 1, y: 2})
	_ = kind(ref Celsius(1.5))
}

func wrong<T>(v ref T) string {
	return match T {
		Shw => "any", // ERROR "Shw names no type or trait: an arm for any type is _"
		_ => "other",
	}
}

func hidden<T>(v ref T) string {
	T := 1
	return match T { // ERROR "T is a value here, which hides the type parameter"
		_ => "any",
	}
}

func notParam(v int) string {
	return match int { // ERROR "int (type) is not an expression"
		_ => "int",
	}
}
```

`kind` gives `"a point"` for a `Point`, and `"something else"` for a `Celsius`, which no arm names.

### Fields and variants

In a `struct` arm, `fields(T)` gives the struct's fields to a `for` loop, `for f := range fields(T) { ... }`, which is written out once for each field the reflecting function [reaches](#what-reflection-reaches), in their declared order; in an `enum` arm, `variants(T)` gives its variants. `fields` and `variants` take one type parameter an arm of `struct` or `enum` matched, `fields takes a type parameter that an arm struct of a match on it matched`, and `fields` takes a variant a loop gives, `fields(c)`. A loop over parts names one part, and is left by neither `break` nor `continue`, holds no `defer`, `defer cannot be inside a loop over a type's parts`, and no `select` ([statements](07-statements.md#break-and-continue)).

A part a loop gives is no value, and has:

- `f.name`, the field's or the variant's name as declared, a constant `string`;
- `f.type`, the field's type, written where a type is, `PartType`, as `readValue<f.type>(...)`, and matched by `match f.type`; in an expression it is refused, `f.type is a type, written where a type is`;
- `f.default`, the field's default, a value of `f.type?`: `Some` of it, or `None` for a field that declares none;
- for a variant, `fields(c)`, its fields.

`v.[f]`, a `PartSelector`, is the field `f` of `v`, as `v.x` is the field `x`, of type `f.type`, a type parameter of the loop with no bounds. It is reached as `v` is, read through a `ref`, changed through a `mut`, and never moved out of `v`; `f` is a field a loop gives, `is no part a loop gives`, of the type of `v`.

A value of `T` is built from its fields by a composite literal of one `PartsElement`, `T{ for f := range fields(T) { [f]: value } }`, which gives each field its value, one copy of the element for each field, in the order of the fields; nothing else is written beside the loop, `a value of T is built from its fields, T{ for f := range fields(T) { [f]: value } }, one loop and nothing beside it`. A variant a loop gives is built by a call of it with one `PartsElement` and no key, `c(for f := range fields(c) { value })`. A `?` in a value that leaves drops the fields made before it, as in any literal. A reflecting function builds no array, `a reflecting function builds no array of a length a type parameter gives`.

In an `enum` arm, a `match` on a variable `v` of the type may have one arm, a `PartsHead`, `for c := range variants(T) => body`, written out once for each variant, so that the match covers them all; it is the match's only arm, `a match written once for each variant has that arm alone`. In the arm `v` holds the variant `c`, and `v.[f]` reaches the fields of `fields(c)`: while the arm runs `v` is not assigned, moved or lent `mut`, `cannot assign to v: the arm written for each variant holds it`.

<!-- spec: program -->
```go
package main

import "fmt"

struct Point { x int; y int = 7 }

enum Shape { Circle(r f64); Square(side f64, label string) }

func show<T>(v ref T) string {
	return match T {
		int => fmt.Sprint(v),
		f64 => fmt.Sprint(v),
		string => v.Clone(),
		struct => {
			text := "{"
			for f := range fields(T) {
				text += f.name + ":" + show(ref v.[f]) + " "
			}
			text + "}"
		},
		enum => match v {
			for c := range variants(T) => {
				text := c.name + "("
				for f := range fields(c) {
					text += show(ref v.[f]) + " "
				}
				text + ")"
			},
		},
		_ => "?",
	}
}

func defaults<T>() T? {
	return match T {
		struct => Some(T{ for f := range fields(T) { [f]: f.default? } }),
		_ => None,
	}
}

func main() {
	fmt.Println(show(ref Point{x: 1, y: 2}))
	fmt.Println(show(ref Square(2.0, "box")))
	fmt.Println(defaults<Point>().IsNone())
}
```

### What reflection reaches

A reflecting function reaches the fields and variants its package can name: every field and variant of a type its package declares, the exported ones of another package's, and a blank field of any. A type that lists the predeclared trait `Reflect` opens all its fields and variants to every reflecting function, which may then read them and build a value of it; `Reflect` opens only the fields its type's package declares, so a type declared over another package's struct opens none of them. A function of another package reaches nothing of a struct that implements `Opaque`, not even that it has no fields ([Opaque structs](#opaque-structs)). A type with a field or a variant a function cannot reach is refused where the function is used with it, `field buf of strings.Builder is not exported; export it, or list Reflect on strings.Builder`; nothing is passed over in silence. A field or variant reached is read as code written by hand would read it ([why](../design/11-reflection-at-compile-time.md#3-what-reflection-reaches)).

A match on a type takes no type argument that holds a borrow, `kind's T cannot hold View: it holds a borrow, which kind matches on the type of`, and a loop over parts reaches no field that holds one, `field src of Decoder holds a borrow, ref string, which no type argument holds` ([borrows in generic code](08-ownership.md#borrows-in-generic-code)).

<!-- spec: program -->
```go
package main

import "strings"

struct Config impl Reflect { port int; host string }

func count<T>(v ref T) int {
	return match T {
		struct => {
			n := 0
			for f := range fields(T) {
				n += 1
			}
			n
		},
		_ => 0,
	}
}

func main() {
	_ = count(ref Config{port: 80, host: "local"})
	b := strings.Builder{}
	_ = count(ref b) // ERROR "is not exported; export it, or list Reflect on strings.Builder"
}
```

### Refusing a type

`refuse(message)`, the predeclared function, refuses the program where an instance reaches it, with the message. The message is one string the compiler knows, string constants and parts' names, `c.name`, joined with `+`; any other is refused, `refuse's message is text the compiler knows`. `refuse` gives no value, as `panic` gives none ([errors and panics](10-errors-and-panics.md)), and is written where a value of any type is wanted. Outside a generic function, every program that holds a `refuse` reaches it, and the checker refuses it where it is written.

What an instance reaches is decided by the walk below: the arm a type takes; for a `match` on `attr(x, A)`, the arm `Some` when `A` is written on `x` and `None` when it is not; and for a `match` on a part's name, `f.name` or `c.name`, against string literals, the arm the name takes in each copy of the loop. A match with a guard, or on any other value, is decided when the program runs, and every arm of it is walked.

<!-- spec: declarations -->
```go
enum Answer { Yes; No }

func encode<T>(v ref T) string {
	return match T {
		enum => "an enum",
		struct => refuse("encode takes enums alone"),
		_ => "",
	}
}

struct Point { x int }

func uses() {
	_ = encode(ref Yes)
	_ = encode(ref Point{x: 1}) // ERROR "encode takes enums alone"
}
```

### The checks of an instance

A reflecting function is checked once, and what depends on the type it is given is asked where the program uses it, after the package's functions are checked: from each call with its types known, the checker follows the calls of generic functions inside, with the types each is given, through the arms each type takes and the parts each loop gives. The calls begin in every function's body and in every package variable's value. An operator that calls a method of its operand's type, `a / b` calling `Div`, `-a` calling `Neg`, `a /= b`, `a[i]` calling `Index`, is followed as the call it is, and a mistake it reaches is reported at the operator. So is each method the program calls without naming it: `Eq` behind `==` and `!=`, of the operands and of what they hold, an option's value, a tuple's elements, a deriving struct's fields; an element's `Eq` behind a slice's `Contains`, `Index` and `RemoveValue`, its `Cmp` behind `Sort` and its `Clone` behind `Clone` and `Extend`; a key's `Hash` and `Eq` behind a map's literal, index and methods; a derived method's calls of what its type holds; the `Format`, `Error` or `String` a printed value prints through; the `Next` a `range` over an iterator calls; and the `Drop` of a value made, a literal or a zero value, and of what it holds. A mistake is reported once, at the call the program wrote, with the chain of instances that led to it, `describe<Server>, describe<chan int>: no arm of the match on T takes chan int`. An instance is refused when:

- no arm of a match on a type takes its type, `no arm of the match on T takes chan int`;
- it reaches a `refuse`;
- a field or variant is not reached, or holds a borrow ([what reflection reaches](#what-reflection-reaches));
- a constant index into an array a length parameter of the package sizes is past the instance's length, `fifth<4>: index 5 out of bounds for [4]int`;
- a function is given a type that holds the type an earlier call of it on the chain was given, which holds the type a call before that was given, so that the types grow without end, `f<[][]int> holds f<[]int>, which holds f<int>; the types grow without end`; a recursive type, an enum `Value` holding `[]Value`, does not grow;
- the chain of calls of generic functions, each with types not asked about before, goes deeper than 256, `the calls of generic functions go deeper than 256, more than the compiler follows`.

<!-- spec: declarations -->
```go
func describe<T>(v ref T) string {
	return match T {
		int => "int",
		struct => {
			text := ""
			for f := range fields(T) {
				text += describe(ref v.[f])
			}
			text
		},
	}
}

struct Server { port int; jobs chan int }

func uses(s ref Server) {
	_ = describe(ref 1)
	_ = describe(s) // ERROR "no arm of the match on T takes chan int"
}
```

## Attributes

An attribute is a constant written on a field, a variant or a struct or enum type, of a type that lists `Attribute` or one of the traits that refine it; where it is written, and what is refused there, are as [attributes](05-declarations.md#attributes) gives. A type that lists `Attribute` is one a constant may have, a number, a string, a bool or a struct of them, and is not generic, `G cannot be an attribute: an attribute is a constant, a number, a string, a bool or a struct of them, and not generic` ([why](../design/11-reflection-at-compile-time.md#8-attributes)).

`attr(x, A)`, the predeclared function, gives the attribute of type `A` written on `x`, an `A?`: `Some` of it, or `None` when no attribute of type `A` is written there. `x` is a part a loop over `fields` or `variants` gives, `attr(f, Doc)` reading a field's and `attr(c, Doc)` a variant's, or a type parameter a `struct` or `enum` arm matched, `attr(T, Doc)` reading the type's; any other is refused, `attr reads the attributes of a part a loop over fields or variants gives`. `A` is a type that lists `Attribute`, `int is not an attribute's type`, and `attr` takes two arguments, `attr takes what an attribute is written on and the attribute's type`. In each instance, and in each copy of a loop written out per part, `attr` is a constant. An attribute is read wherever the field, the variant or the type it is written on is [reached](#what-reflection-reaches).

<!-- spec: declarations -->
```go
type Name string impl FieldAttribute

struct Skip impl FieldAttribute {}

type Usage string impl TypeAttribute

struct Options @Usage("the server's options") {
	host string @Name("host")
	port int = 8080
	debug bool @Skip
}

func keys<T>() string {
	return match T {
		struct => {
			text := match attr(T, Usage) { Some(u) => string(u), None => "" }
			for f := range fields(T) {
				if attr(f, Skip).IsNone() {
					text += match attr(f, Name) { Some(n) => string(n), None => f.name }
				}
			}
			text
		},
		_ => "",
	}
}

struct Generic<T> impl Attribute { v T } // ERROR "Generic cannot be an attribute"

func wrong<T>(v ref T) bool {
	return attr(v, Name).IsSome() // ERROR "attr reads the attributes of a part a loop over fields or variants gives"
}
```
