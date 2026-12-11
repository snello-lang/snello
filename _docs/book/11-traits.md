# 11. Traits

A trait value of `Error` or `fmt.Stringer` prints as its message, and one of `fmt.Formatter` as its `Format` writes; any other trait value does not print yet. The samples are cut from `compiler/internal/backendtest/testdata/traits.snello` and `examples/traits/traits.snello`.

A trait is a set of methods a type promises to have. A type declares which traits it implements, and the compiler checks the promise. A trait is also what a generic function asks of its type parameters: `T: Shape` means any `T` that implements `Shape`, and inside the function `T` has `Shape`'s methods.

## Declaring a trait

A trait lists its methods as method declarations without bodies, with `Self` as the receiver's type. `Self` stands for whatever type implements the trait:

```go
trait Shape {
    func (s ref Self) Area() f64
    func (s ref Self) Name() string
}
```

The receiver is written as any receiver is, `Self`, `ref Self` or `mut Self`, and says how the method borrows or takes the value it is called on, exactly as it would on a struct. A trait method with another receiver type is refused: the receiver of a trait method is `Self`.

## Implementing a trait

A type says what it implements on its declaration, after the word `impl`, and its methods are ordinary methods:

```go
struct Circle impl Shape {
    r f64
}

func (c ref Circle) Area() f64    { return 3.0 * c.r * c.r }
func (c ref Circle) Name() string { return "circle" }
```

There is nothing else to write. The compiler reads `Self` as `Circle` and checks that every method the trait requires is declared on `Circle` with the signature the trait gives it: the same receiver mode, the same parameters, the same results. An enum implements a trait the same way, `enum Kind impl Named { ... }`.

The list is the implementation. A type with an `Area` and a `Name` but no `impl Shape` is not a `Shape`, however its methods look, and a type implements exactly the traits it lists: each one is a separate promise, and none brings another with it. The standard traits are no exception, so a type that wants `+`, `==` and to be copied rather than moved lists `Add`, `Eq` and `Copy`, each on its own.

A missing method is reported at the trait's name in the `impl` list, with the method as the trait wrote it:

```go
struct Tri impl Shape {}                                  // ERROR "Tri does not implement Shape: missing method Name() string"
func (t ref Tri) Area() f64 { return 0.0 }
```

A method that is there but does not match is reported at the method, with both signatures:

```go
struct Sq impl Named {}
func (s Sq) Label() int { return 0 }                      // ERROR "method Sq.Label has the wrong signature for Named: have (Sq) Label() int, want (ref Sq) Label() string"
```

A type implements only the traits it lists. A type with an `Area` and a `Name` method that does not say `impl Shape` is not a `Shape`, and cannot be passed where one is asked for. The declaration is the promise; the methods alone are not.

A trait's name is looked up as a trait. A package may declare a type with the same name as a trait, as `io` declares its `Error` type, and still list that trait on the type: in an `impl` list or a bound, `Error` means the trait behind the type of that name, since a type cannot stand there.

## Default methods

A trait method may have a body. It is then a default: a type implementing the trait gets the method without declaring it, and may declare its own instead, unless the default's name is not exported and the trait is another package's (see [A trait's members across packages](#a-traits-members-across-packages)).

```go
trait Shape {
    func (s ref Self) Area() f64
    func (s ref Self) Name() string
    func (s ref Self) Describe() string {
        name := s.Name()
        return fmt.Sprint(name, " with area ", s.Area())
    }
}
```

Inside the body, `s` is a value of `Self`, and `Self` has exactly the trait's methods: `s.Name()` and `s.Area()` are fine, and whatever type implements `Shape` supplies them. Nothing else about `Self` is known, so a value of `Self` moves when passed or assigned, as a value of a type parameter does, unless the trait refines `Copy`. The body is checked once, when the trait is declared, not once per implementing type, and in the file the trait is declared in: it sees that file's imports and no other's, as every function of the file does.

A type that declares the method overrides the default:

```go
func (r ref Rect) Describe() string { return "a rectangle" }
```

A `Circle impl Shape` with no `Describe` of its own gets the trait's, so `circles[0].Describe()` prints `circle with area 3`, and `rects[0].Describe()` prints `a rectangle`. An override must have the signature the trait gives the method, as a required method must. A default may also satisfy another trait's requirement: a type implementing both a trait that requires `Name` and one that provides a default `Name` has it.

## A trait's members across packages

A member a trait declares with a name that is not exported, a field, a required method or a default, belongs to the trait's package. Another package cannot read the field or call the method, by any road: not on a type of its own that implements the trait and holds the field or inherits the default, not through a value of the trait, not through a type parameter the trait bounds, and not through `super`. `x.tag` and `m.hidden()` are refused with `tag of Mine is not exported`, as a struct's unexported field is; the trait's own package names them through any of these.

Nor can another package stand in for such a member. A type of another package cannot implement a trait that requires a method not exported, since its package could not name the method: `Mine cannot implement Want: Want requires want, which is not exported, so only lib's traits and types answer it`. A default of the program's own, or of a third package, does not answer it either. A trait like that is sealed, its package alone implementing it, unless the package itself gives a default of that name, in a trait refining it or in any other trait of its own; a type listing both then has its answer from the package. And a type of another package that inherits a default not exported cannot override it with a method of the same name, `Mine.secret would override Sealed.secret, which is not exported, so only lib's types override it`, so that the trait's own code, which calls the default, always runs the trait's. A trait of another package that refines it cannot stand in either, with a method for a method or a field for a field: `trait Mine2: lib.Sealed` declaring `secret` is refused with `Mine2.secret would stand for Sealed.secret, which is not exported, so only lib's traits and types declare it`. What the trait's package provides is enough, though: a required method that is not exported, answered by a default of the same package, leaves the trait open to every package. The rule holds the other way too: an unexported default does not answer a requirement of another package that happens to share its name, `Mine cannot implement Need: Need requires secret, and the one Mine inherits is Sealed's, which is not exported, so it answers only lib's traits`.

One case follows from this. A type that inherits a default another package keeps unexported and, from another trait, a default of the same name has no way to choose between them, since the way out, a method of its own, is closed: `Mine cannot implement both Other and Sealed: each gives it a default secret, and lib's are not exported, so Mine cannot declare its own to choose`. For the same reason, a package that adds a default not exported to a trait it exports breaks a type of another package that has a method of that name.

## Which default a type gets

A type may implement several traits, and more than one of them may provide a default for the same method. The compiler settles it when the program is compiled, in an order the declaration fixes:

1. The type's own methods come first. A declared method overrides every default, but for one another package keeps unexported, which it may not override.
2. Then the traits of the `impl` list, from right to left, each trait followed by the traits it refines. A trait reached more than once is consulted where it was reached last, so a trait always comes before the traits it refines, wherever the list names them.

A refining trait may override a default of the trait it refines, one of another package only when its name is exported:

```go
trait Loud: Shape {
    func (s ref Self) Describe() string {
        name := s.Name()
        return fmt.Sprint("A ", name, "!")
    }
}

struct Square impl Shape, Loud { s f64 }
```

`Square` gets `Loud`'s `Describe`, since `Loud` refines `Shape` and so comes before it; `impl Loud, Shape` would give the same answer. The call `sq.Describe()` prints `A square!`.

Two traits that both provide a default for a method, where neither refines the other, leave the choice open, and the compiler refuses to make it:

```go
struct G impl Greeter, Waver {}                           // ERROR "G inherits Greet from both Waver and Greeter: declare G.Greet to choose"
```

Declaring `G.Greet` settles it. Every definition a type sees for one method, required or default, must have the same signature once `Self` is read as the type; a disagreement is reported with both.

A default is compiled once per type that takes it, with `Self` read as that type, exactly as a generic function is compiled once per type argument. Each call of `Describe` on a `Circle` is a direct call of `Circle`'s copy, and a `Scaled<Circle>` that inherits the default gets a copy of its own.

## `super`

An override often wants to add to the method it replaces rather than start over. Inside a method, `super.M(args)` calls the next definition of `M` in the resolution order, with the method's own receiver:

```go
trait Loud: Shape {
    func (s ref Self) Describe() string {
        d := super.Describe()
        return "[loud] " + d
    }
}

func (r ref Rect) Describe() string {
    d := super.Describe()
    return "a rectangle, " + d
}
```

"Next" is read in the resolution order of the type the method runs for. Inside a type's own method, the next definition is the first default for `M` among the type's traits, so `Rect`'s `Describe` wraps the one it overrides, and `rects[0].Describe()` prints `a rectangle, rect with area 6`. Inside a trait's default, it is the first default for `M` after that trait in the type's order. Usually that is a trait the current one refines, so `Loud`'s `Describe` wraps `Shape`'s and `sq.Describe()` prints `[loud] square with area 9`. But a type's `impl` list may put another trait's definition between the two, and then `super` reaches that one:

```go
trait Plain { func (p ref Self) Tag() string { return "plain" } }
trait Fancy: Plain { func (p ref Self) Tag() string { d := super.Tag(); return "fancy " + d } }
trait Noted: Plain { func (p ref Self) Note() string { d := super.Tag(); return "note: " + d } }

struct Gift impl Fancy, Noted { n int }
```

`Gift`'s order is `Noted`, `Fancy`, `Plain`. `Noted` refines only `Plain`, but `Fancy` stands between them in `Gift`'s order, so `Noted`'s `super.Tag()` is `Fancy`'s `Tag`, whose `super` is `Plain`'s: `g.Note()` prints `note: fancy plain`. Had `Noted` defined `Tag` itself, `Gift` would have had two unrelated definitions of it, which is the ambiguity above. For the call to have one type wherever it lands, every definition of `M` a type can see must agree in signature, which the compiler checks when a refining trait redeclares a method and when a type takes its traits.

`super` stands for the receiver, so the rules of chapter 6 apply to it as to `s` or `r`: a `mut` method cannot be reached through a `ref` receiver, and the message says so, `cannot borrow super as mut: super is a ref receiver`; a value receiver passed to `super.M()` moves, as it would to `s.M()`. A `mut` receiver may call a `ref` default through `super`, as `Square`'s `Grow` does. `super` may be written inside a closure in the method, which then captures the receiver.

Which definition is next depends on the type, so the compiler settles it per implementing type when it compiles the default, and the call is direct. `super` must be followed by a method call, is defined only inside a method, and needs a definition with a body to reach: `super.M()` in a trait whose refined traits only require `M` is refused, as it is in a type none of whose traits provides a default for `M`.

## Trait fields

A trait may declare fields with `var`. Every type implementing the trait stores them, inline, after its own fields, and sets them at construction like any other field:

```go
trait Named {
    var name string
    func (n ref Self) Name() string { return n.name.Clone() }
}

struct Circle impl Shape, Named {
    r f64
}

circles := []Circle{{r: 1, name: "circle"}, {r: 2, name: "big circle"}}
rects[1].name = "unit square"
```

Inside the trait's default methods, a value of `Self` has the trait's fields as well as its methods, so `n.name` reads the field of whatever type implements `Named`; so does `x.name` on an `x` of type `T` bounded by `Named`. A field is a field: reading a `string` out of a borrowed `Self` moves it, which chapter 6 refuses, so the default above clones it, as a method of any struct would have to. The cheaper getter returns a borrow of the field, tied to the receiver as chapter 6 describes, and is what `examples/traits/traits.snello` does:

```go
func (n ref Self) Name() ref string { return ref n.name }
```

A trait field has no initial value: `var name string = "x"` is refused, `a trait field takes no default: the type that implements the trait gives the field its value`. A struct's own fields may declare one (chapter 23).

Each field name means one place. A type declaring a field a trait of its also declares is refused at the type's field, and two traits giving one type a field of the same name are refused at the type, since neither could be meant. A trait with fields can be implemented only by a struct; an enum has nowhere to store them. A field whose type puts `Self` inside owned data, `var kids []Self`, is checked again for each implementing type, so a type holding a borrow cannot be stored through it, as it could not be stored in a slice of its own (chapter 6).

## Refinement

A trait may build on another, written with a colon after its name:

```go
trait Solid: Shape {
    func (s ref Self) Volume(h f64) f64
}
```

A type implementing `Solid` must declare `Shape`'s methods as well as `Volume`, and implements `Shape` by doing so: a `Rect impl Solid` can be passed wherever a `Shape` is wanted. A trait may refine several traits, separated by commas, and a trait may not refine itself, directly or through others.

## Traits as bounds

A type parameter may be bounded by a trait. Inside the function, a value of the parameter's type has the trait's methods, and nothing else:

```go
func TotalArea<T: Shape>(xs ref []T) f64 {
    sum := 0.0
    for _, x := range xs {
        sum += x.Area()
    }

    return sum
}
```

A call checks each type argument against the bounds of its parameter, found by inference as chapter 12 describes or written at the call. A type that does not implement the trait is refused with the parameter and the trait named:

```go
TotalArea(ref circles)                                    // fine: Circle implements Shape
TotalArea(ref blobs)                                      // ERROR "cannot use Blob as the type parameter T of TotalArea: Blob does not implement Shape"
```

Without a bound, a type parameter has no methods, since the function must work for every type:

```go
func Bad<T>(x ref T) f64 { return x.Area() }              // ERROR "Area is not a method of ref T: no bound of T declares it"
```

Several bounds are joined with `+`, `T: Shape + Named`, and the parameter has the methods of all of them. A bound by a refining trait brings the refined trait's methods: with `T: Solid`, both `x.Volume(h)` and `x.Area()` are there. A generic function may pass its own parameter on to another: inside `TotalArea<T: Shape>`, a call of `Describe<U: Shape>` with a `T` is fine, since `T` implements `Shape`; a parameter without the bound is refused the same way a type would be.

A generic type takes bounds the same way, and may itself implement a trait by using them:

```go
struct Scaled<T: Shape> impl Shape {
    inner T
    k     f64
}

func (s ref Scaled<T>) Area() f64    { return s.inner.Area() * s.k * s.k }
func (s ref Scaled<T>) Name() string { return "scaled " + s.inner.Name() }
```

`Scaled<Circle>` is a `Shape`, and so is `Scaled<Scaled<Circle>>`; `Scaled<Blob>` is refused at the type, since `Blob` does not implement `Shape`.

## How a bound compiles

A call through a bound is a direct call. `TotalArea` is compiled once for `Circle` and once for `Rect`, as chapter 12 describes for any generic function, and in the copy for `Circle` the call `x.Area()` is a call of `Circle`'s own `Area`. Nothing is looked up when the program runs, and a bounded parameter costs nothing a hand-written function would not.

## The standard traits

Some traits come with the language and can be listed after `impl` or used as bounds without being declared: `Copy`, `Clone`, `Eq`, `Ord`, `Hash`, `Drop`, `Error`, the operator traits `Add`, `Sub`, `Mul`, `Div`, `Rem` and `Neg`, and the index traits `Index`, `IndexMut`, `Lookup` and `LookupMut`. Each of the first seven asks for one method, or none:

| Trait | Method | What it gives |
|---|---|---|
| `Copy` | none | the value copies instead of moving (chapter 5) |
| `Clone` | `func (s ref Self) Clone() Self` | an owned copy, asked for by name |
| `Eq` | `func (s ref Self) Eq(o ref Self) bool` | `==` and `!=` |
| `Ord`, refining `Eq` | `func (s ref Self) Cmp(o ref Self) Ordering` | `Less`, `Equal` or `Greater` |
| `Hash`, refining `Eq` | `func (s ref Self) Hash() u64` | use as a map key |
| `Drop` | `func (s mut Self) Drop()` | code that runs when the value dies (chapter 5) |
| `Error` | `func (s ref Self) Error() string`, `func (s ref Self) Source() Error?` | the message of an error value and the error it wraps; both derived when not written (chapter 17) |
| `Reflect` | none | every field and variant open to reflection from any package, and the value built from them (chapter 24) |

`Ordering` is a predeclared enum with the three cases named above, and every number and string has `Cmp`: `a.Cmp(b)` on two `int` values, `s.Cmp(t)` on two `ref string`.

The predeclared types implement these traits by their structure. Every number is `Copy`, `Clone`, `Eq` and `Ord`, and every integer `Hash`; a string is all of those but `Copy`; a `ref` is `Eq` and `Hash` when what it borrows is; a tuple, an array, an option, a slice or a map is what its parts are, so `(int, string)` is `Eq` and `Hash`, and `[]int` is `Clone` but not `Eq`. An enum whose payloads are comparable is `Eq` and `Hash` without saying so, since `==` on an enum has always been allowed. A struct is not: it implements a standard trait by listing it, and then in one of two ways. It can write the method. Or it can list the trait and write nothing, and the compiler derives the method from the fields: `Eq` compares them one by one, `Cmp` orders by the first field that differs, `Hash` combines their hashes, `Clone` clones each. Derivation needs every field to implement the trait, and the first field that does not is reported with its type:

```go
struct Pt impl Copy, Eq, Ord { x, y int }           // Eq and Cmp derived; Copy checked
struct Bag impl Eq { items []int }                    // ERROR "Bag does not implement Eq: field items has type []int, which is not Eq"
```

`Copy` is the same check with no method to derive: a type listing it must have only `Copy` fields and no `Drop` method, and is refused at the field or the method otherwise. A struct or enum of `Copy` fields is `Copy` whether or not it says so, as chapter 5 describes, so the listing is a promise the compiler keeps for you. `Ord` and `Hash` refine `Eq`, so listing either derives `Eq` as well, or checks the `Eq` you wrote beside your `Cmp` or `Hash`. A type that writes one of `Eq` and `Hash` must write the other, since a map needs equal values to hash alike, and the compiler can promise that only for the pair it derives. A bound `T: Copy` admits exactly the types whose values copy, so `Copied<string>` is refused with `string does not implement Copy`, and the same holds for the others: `T: Ord` admits numbers, strings and the types listing `Ord`.

A map key must be `Eq` and `Hash`. Integers, strings, booleans, enums and tuples of those are; `f32` and `f64` are not, since a NaN equals nothing and a key that is one could never be found again, `f64 cannot be a map key: it does not implement Hash`; a struct is when it lists `Hash`; a slice, a map or a trait value is not, and `map[Shape]int` is refused with `Shape cannot be a map key: it does not implement Hash`.

A type declared over a predeclared one, `type ID int`, is what that type is, `Ord` and `Clone` included, and it lists any other trait it implements after the type: `type Duration i64 impl fmt.Stringer` writes a `String` method and prints through it. `==` on a struct that wrote `Eq` calls it, and a map with such a key hashes and compares through the `Hash` and `Eq` it wrote; a derived method is written from the fields, so a derived `Clone` of a struct clones each field, calling the `Clone` a field's type wrote, and a derived `Cmp` of an enum orders the variants as declared and then their payloads. Numbers, strings and `bool` have `Eq`, `Hash` and `Clone` by name as well as `Cmp`, so a generic body bounded by one of those traits runs over them: `Largest<T: Ord + Clone>` in `compiler/internal/backendtest/testdata/standard.snello` finds the largest `int`, `Pt` or `Grade`.

A value whose type implements `Error` prints as its message: `fmt.Println("error:", e)` writes what `e.Error()` returns, and an `Err(e)` prints the message in quotes as it would a string. `io.Error` is one such type (chapter 14).

### The operator traits

The operator traits give a type the arithmetic operators. Each has one method, taking both operands by value and returning `Self`: `Add` asks for `func (a Self) Add(o Self) Self` and gives `+`; `Sub`, `Mul`, `Div` and `Rem` do the same for `-`, `*`, `/` and `%`; `Neg` asks for `func (a Self) Neg() Self` and gives the unary `-`. The right operand has the type of the left unless the trait is listed with an argument: `Mul<f64>` asks for `func (a Self) Mul(k f64) Self`, so a vector scales by a number. `Mul` alone means `Mul<Self>`, and the two spellings are one trait: a `Vec2` listing `Mul` satisfies a bound `T: Mul<Vec2>`, and one listing `Mul<f64>` does not satisfy `T: Mul`, since that method takes a `Vec2`. The argument may be a type parameter of the declaration, `struct P<T: Mul> impl Mul<T>`, or of the bound, `Own<T: Mul<T>>`. A type has one `Mul`, so it lists `Mul` or `Mul<f64>`, not both.

```go
struct Vec2 impl Copy, Eq, Add, Sub, Mul<f64>, Neg {
    x, y f64
}

func (a Vec2) Add(b Vec2) Vec2 { return Vec2{x: a.x + b.x, y: a.y + b.y} }
func (a Vec2) Mul(k f64) Vec2  { return Vec2{x: a.x * k, y: a.y * k} }
func (a Vec2) Neg() Vec2       { return Vec2{x: -a.x, y: -a.y} }

c := a + b
fmt.Println(c, c - a == b, a * 2.0, -a)              // {4 6} true {2 4} {-1 -2}
```

Each trait in the list stands alone: `Add` gives `+` and nothing more. `Vec2` lists `Copy` so that `a + b` leaves `a` and `b` usable, and `Eq` so that `==` is defined; without `Copy`, the operands move. `a + b` is `a.Add(b)`, and the compiler writes it as that direct call. The operands move into the method unless their type is `Copy`, as a value receiver and a by-value argument always do, so a `Money` that owns its currency string is consumed by `wallet + tip`, and a borrow of such a value cannot be an operand, as it could not be a value receiver: `cannot move a out of a borrow`. The right operand must have the type the method asks for, and a literal takes it, so `v * 2` scales by `2.0`; `v * w` on a `Vec2` that lists `Mul<f64>` is refused with `cannot use w (Vec2) as f64 in the right operand of *`. `a + a` on a value that moves is a use after a move, as `a.Add(a)` is, since the left operand is taken first. Compound assignment follows: `v += w` is `v = v + w` and `vs[0] *= 2` is `vs[0] = vs[0] * 2`, the old value going into the method and the result coming back to the place. Numbers have every operator with their own type on the right, and strings have `+`, so a bound admits them: `Sum<T: Add + Copy>` runs over a `[]int` and a `[]Vec2` alike, and `T: Mul<f64>` admits `f64` and `Vec2` but not `int`. `==` is not an operator trait, it is `Eq`; and `<` has no trait, since an ordering is asked for by name, `a.Cmp(b)`. `compiler/internal/backendtest/testdata/standard.snello` runs all of this.

### The index traits

The index traits give a struct or an enum the index expression a slice has, `c[k]`, in one of two forms. A container whose every key has an element, a matrix over a slice of rows, lists `Index<K, V>` and `IndexMut<K, V>`, and `c[k]` is the element, a place as a slice's element is. A container whose key may have no element, a deque past its end or a map without the key, lists `Lookup<K, V>` and `LookupMut<K, V>`, and `c[k]` is an option, read as one. `K` is the key's type and `V` the element's, both written:

| Trait | Method | `c[k]` is |
|---|---|---|
| `Index<K, V>` | `func (c ref Self) Index(k K) ref V` | the element, read |
| `IndexMut<K, V>`, refining `Index` | `func (c mut Self) IndexMut(k K) mut V` | the element, changed or lent `mut` |
| `Lookup<K, V>` | `func (c ref Self) Get(k K) ref V?` | an option of the element |
| `LookupMut<K, V>`, refining `Lookup` | `func (c mut Self) GetMut(k K) mut V?` | `mut c[k]`, an option of the element lent `mut` |

```go
struct Grid impl IndexMut<int, []f64> { rows [][]f64 }

func (g ref Grid) Index(i int) ref []f64 { return ref g.rows[i] }
func (g mut Grid) IndexMut(i int) mut []f64 { return mut g.rows[i] }

g[0][1] = 2.5                  // *g.IndexMut(0), then the slice's element
g[1][0] += g[0][1]             // g[0] read through Index
fmt.Println(len(g[0]))

d := deque.New<int>()
d.PushBack(7)
fmt.Println(d[0] ?? -1, d[3] ?? -1)   // 7 -1
if v := mut d[0] { *v += 1 }          // d.GetMut(0)
```

`c[k]` is a call the compiler writes, and it is checked as the call is: the borrow of `c` it makes lives as long as the element it lends, so `first := ref g[0]` followed by `g[1] = row` is refused as two borrows of `g` are, and an element that is not `Copy` is lent, never moved out, `cannot move g[0] out of a borrow`. A use that changes the element, an assignment, `op=`, `++`, a `mut` method called on it or `mut g[0]`, goes through `IndexMut`; every other through `Index`, and a type that lists `Index` alone is refused at a change, `cannot assign to r[0]: Row implements Index and not IndexMut`. The option form is no place: `d[0] = 1` is refused with `cannot assign to d[0]: deque.Deque<int> lends an option; write if v := mut d[0] { *v = x }`, so a `btree.Map` is indexed and not assigned as a built-in map is, and `Insert` adds a key. `g[i] = v` evaluates `i`, then `v`, then calls `IndexMut`, and `g[i] op= v` calls it once, after both, with the operator applied through the borrow it gives.

A type is indexed one way, `Grid lists Index and Lookup: a type is indexed as a place or as an option, not both`, and only a struct or an enum lists an index trait, since an array, a slice, a map and a string have their own index. A generic function bounded by one indexes its parameter, `func fill<C: IndexMut<int, []f64>>(c mut C)`. The standard library's `deque.Deque<T>`, `btree.Map<K, V>` and `arena.Arena<T>` list the option form over the `Get` and `GetMut` they have. `examples/matrix/matrix.snello` multiplies two `Grid`s through `m[i][j]`, and `compiler/internal/backendtest/testdata/index-order.snello` prints the order each form calls its methods in.

## A trait as a type

A trait's name is also a type. A value of type `Shape` holds a value of any type that implements `Shape`, and a `[]Shape` holds a mix of them:

```go
mixed := []Shape{Circle{r: 1, name: "circle"}, Rect{w: 2, h: 3, name: "rect"}}

func PrintAll(xs ref []Shape) {
    for _, x := range xs { fmt.Println(x.Describe()) }
}
```

A value of an implementing type becomes a `Shape` wherever a `Shape` is wanted: assigned, passed, returned, or written as an element. The value moves into the trait value, or is copied into it when its type is `Copy`; the trait value owns it from then on, so a trait value is not `Copy` and moves as a `string` does, and it is dropped with what it holds. A borrow does not become a trait value, since there would be nothing to own, and neither does a type that holds a borrow, since the trait value would hide the borrow from the rules of chapter 6. A type that does not list the trait is refused with the reason:

```go
func f(b Blob) Shape { return b }                         // ERROR "cannot use b (Blob) as Shape in return: Blob does not implement Shape"
```

A trait value has the trait's methods and fields, including the methods of the traits it refines and the defaults, and a call goes to the method of the type the value holds: `x.Describe()` on a `Shape` holding a `Rect` runs `Rect`'s `Describe`. The receiver rules are the usual ones, so a `mut` method needs a `mut Shape` or an owned one. A method whose parameters or results are written with `Self`, such as `Same(o ref Self) bool`, cannot be called through a trait value, since the value's own type is not known where the call is written; the compiler says so. A trait value also satisfies its own trait as a bound, so `TotalArea(ref mixed)` works on a `[]Shape`, with the same limit: the bound's traits must have no method or field written with `Self`, since the body may reach any of them through the parameter. `Eq<T: Comparable>` refuses two `Comparable` values with `the method Same of Comparable mentions Self`.

The cost is one allocation when the value is made and one indirect call per method call, and nothing else: the value is a pointer to the owned data and a pointer to a table of the type's methods, built once per type and trait when the program is compiled, with the method each name resolves to for that type, so an inherited default or `super` works through a trait value as it does on the type. A method taking `Self` by value consumes the trait value, as it would consume the type's value; a `mut` method needs a `mut` trait value. A trait value built in an expression and used at once, `Make().Describe()`, is dropped when its statement ends, as any such value is. A trait value cannot be built with a composite literal, `Shape{}`, since it has no fields of its own; it is made from a value. A value of a refining trait, `Logged`, is not yet usable where a `Shape` is wanted. A trait value of `Error` or of `fmt.Stringer` prints as its message, through the method of the value it holds, chapter 17; a trait value of any other trait cannot be printed yet. `compiler/internal/backendtest/testdata/traits.snello` runs the rest.

## Generic traits

A trait may take type parameters, written as a type's are, and its methods use them: `trait Iterator<T>` asks for `Next() T?`, as the library's `iter.Iterator<T>` does (chapter 31). A type implements an instance, `impl Iterator<int>`, and gets the methods with the argument in place; a generic type may implement the trait over one of its own parameters, `struct MapIter<I: Iterator<T>, T, U> impl Iterator<U>`, and a bound may name an instance, `I: Iterator<T>`, which a type argument satisfies by implementing exactly that instance. A default method may have type parameters of its own, `Map<U>(f func(T) U)`, inferred at the call from its function argument as a generic function's are; a required method may not, since the implementor's method has none to give it. Inside the trait, `Iterator<T>` names the trait itself, so a default may hand `Self` to a type bounded by it. The sample is cut from `compiler/internal/backendtest/testdata/iterators.snello`, which `examples/iterators/iterators.snello` is built on:

```go
trait Iterator<T> {
	func (it mut Self) Next() T?
	func (it Self) Map<U>(f func(T) U) MapIter<Self, T, U> { return MapIter{inner: it, f: f} }
	func (it mut Self) Collect() []T {
		out := []T{}
		for { out.Push(it.Next() ?? break) }
		return out
	}
}

struct Range impl Iterator<int> {
	cur int
	end int
}

evens := Range{0, 5}.Map(plusTen).Filter(func(x ref int) bool { return x % 2 == 0 }).Collect()   // [10 12 14]
```

Each instance of a generic trait is its own trait to the checker, made once per argument list, and a type lists one instance of it, as a type has one `Mul`. A default method of a generic trait compiles once per implementing type, with the trait's arguments and the method's own in place.

## An instance of a generic trait as a type

An instance with every argument given is a type, as a trait's name is, and its value is a trait value, which does what a `Shape` value does. Take a trait a program declares for the events it raises:

```go
trait Listener<E> {
	func (l mut Self) On(e ref E)
	func (l mut Self) OnAll(es ref []E) {
		for i := 0; i < len(es); i++ { l.On(ref es[i]) }
	}
}

struct Audit impl Listener<Order> { seen int }
struct Revenue impl Listener<Order> { sum int }
struct Logged<E> impl Listener<E> { prefix string }

func notify<E>(ls mut []Listener<E>, e ref E) {
	for i := 0; i < len(ls); i++ { ls[i].On(e) }
}

listeners := []Listener<Order>{Audit{seen: 0}, Revenue{sum: 0}, Logged<Order>{prefix: "order seen"}}
notify(mut listeners, ref Order{id: 1, total: 30})
```

`[]Listener<Order>` holds listeners of different types, which a bound cannot: `L: Listener<Order>` stands for one type in each instance of the code. It holds a value of any type that implements that instance, `Audit` or `Logged<Order>`, and each instance is its own type: `cannot use l (Listener<Order>) as Listener<Refund> in return: Listener<Order> and Listener<Refund> are two instances of Listener, each its own type`. In generic code the argument may be a type parameter, as `notify` writes it, and a field may hold one, `struct Bus<E> { listeners []Listener<E> }`. An argument cannot be a borrow, `Listener<ref string>`, since the value would hide it. Ranging over an iterator needs no trait of this kind: `range` takes any type with `Next`, by its shape.

Its methods are the instance's, called through its table: `On` and the default `OnAll`. A method the table cannot hold is refused, as on any trait value: one written with `Self`, and one with type parameters of its own, which is one function for each type argument; the compiler names the method and the reason. For the same reason such a value meets its own instance as a bound only when its trait has no such method.

A type implements a generic trait at one argument, counting the traits it reaches through refinement: with `trait Refunds: Listener<Refund>`, `struct Audit impl Listener<Order>, Refunds` is refused, `Audit implements Listener<Order> and through Refunds, Listener<Refund>: a type implements a generic trait at one argument`. So which `Listener` a type implements has one answer, and a bound's arguments are read off it: with `struct Counter impl Listener<i64>`, `send<E, L: Listener<E>>(l mut L, e E)` is called `send(mut counter, 5)`, `E` an `i64` from `Counter`'s instance and the 5 an `i64` with it. A type that implements none is named: `cannot infer the type parameter E of count: Blob implements no Listener`.

The value costs what a trait value costs: one allocation when it is made and one indirect call per method call, with a table for each pair of a type and an instance, built when the program is compiled. `compiler/internal/backendtest/testdata/generic-trait-values.snello` runs the rest, with a slice of iterators of different types.

## What is still to come

A value of a refining trait where the trait it refines is wanted, a `Logged` as a `Shape`, above.
