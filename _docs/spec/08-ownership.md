# Ownership and borrowing

Every value has one owner, and is dropped once, when its owner goes. A value passes from one owner to another by a move; a borrow, `ref` or `mut`, lends it without passing it. The compiler decides every rule of this section when the program is compiled, from the program's text alone: nothing is counted, checked or collected when it runs, and no lifetime is written ([why](../design/01-language-design.md#memory-model)).

## Owners

The owner of a value is a variable, a parameter taken by value, a field of a value that has an owner, an element of a slice, an array or a map that has one, what an owned pointer `*T` points at, a channel the value was sent on until it is received, or, for a value no variable holds, the statement that makes it, a *temporary*. A value owns its parts: a struct its fields, an enum its variant's fields, a slice, an array and a map their elements, an option and a result the value they hold, and an owned pointer the value it points at.

When the owner goes, the value is dropped, with every part it owns ([Drops](#drops)). A value moved to another owner is dropped by that owner. There is no value without an owner and no owner shared by two variables; a value shared by several owners is held by a library type, `rc.Rc<T>` in one task and `sync.Arc<T>` across tasks, which is itself one owner of a count. A structure whose parts point at each other holds them in one owner and names them by index ([why](../design/02-arenas-and-indices.md)).

`&e` makes a new heap value of `e`'s value, owned by the pointer `&e` gives: `e`'s value moves into it, as an assignment moves it.

## Copy types

A type is *Copy*, or not, by its structure:

- the number types, `bool`, a `ref` borrow and a function type are Copy;
- `string`, an owned pointer `*T`, a slice, a map, a channel, a trait value and a `mut` borrow are not;
- an array, a tuple, an option, a result, a struct and an enum are Copy when every part of them is;
- a declared type is Copy when its underlying type is, unless it implements `Drop` or `NoCopy`, which no Copy type does;
- a type parameter is Copy when it is bounded by `Copy`.

Where a value of a type that is not Copy moves, a value of a Copy type is copied, and its source stays as it was. A declared type may list `Copy` in its implementations, which asks the compiler to confirm that it is; it is refused when a part is not Copy, `does not implement Copy: field name has type string, which is not Copy`, or when it implements `Drop` or `NoCopy`, `does not implement Copy: it implements Drop`.

<!-- spec: declarations -->
```go
struct Point { x int; y int }

struct Label impl Copy { text string } // ERROR "Label does not implement Copy: field text has type string, which is not Copy"

func copied() int {
	p := Point{x: 1, y: 2}
	q := p
	return p.x + q.y
}
```

### Types that are never copied

A struct, an enum or a type declared over another that lists the predeclared trait `NoCopy`, or a trait that refines it, is not Copy, whatever its parts are: its values move. What holds one, a struct with a field of it, an array, a tuple, an option or a result of it, is not Copy either, since a part of it is not. A type declared over a `NoCopy` type is `NoCopy` when it lists it. `NoCopy` has no method and changes nothing else: the type is `Eq`, `Send` and has a zero value as it would without it, and an operator, an index and a conversion to a number read a value of it through a borrow; but it is no `Word`; and a type that lists `Clone` too is copied where the program calls `Clone` ([why](../design/26-no-copy.md)).

<!-- spec: declarations -->
```go
struct Ticket impl NoCopy { number int }

func use(t Ticket) int { return t.number }

func twice() int {
	t := Ticket{number: 7}
	first := use(t)
	return first + use(t) // ERROR "use of moved value t"
}

struct Pass impl Copy, NoCopy { number int } // ERROR "Pass does not implement Copy: it implements NoCopy"
```

### What each type has

A type has these by its structure, or by listing the trait where the table says so. *To another task* is whether the type is `Send` ([tasks and the memory model](11-tasks-and-memory-model.md)), and the last column its zero value ([Zero values](04-types.md#zero-values)).

| Type | Copied | `==` | `Clone` | To another task | Zero value |
|---|---|---|---|---|---|
| a number, `bool` | yes | yes | yes | yes | `0`, `false` |
| `string` | no | yes | yes | yes | `""` |
| `*T` | no | if `T` has it | if `T` has it | if `T` may go | none |
| `[]T` | no | no | if `T` has it | if `T` may go | empty |
| `map[K]V` | no | no | if both have it | if both may go | empty |
| `[N]T` | if `T` is | no | if `T` has it | if `T` may go | if `T` has one |
| a tuple | if every part is | if every part has it | if every part has it | if every part may go | if every part has one |
| `T?` | if `T` is | if `T` has it | if `T` has it | if `T` may go | `None` |
| `Result<T, E>` | if both are | no | if both have it | if both may go | an `Err`, if `E` has one |
| a channel | no | yes | yes | yes | none |
| a function | yes | no | yes | yes | none |
| `ref T` | yes | if `T` has it | no | no | none |
| `mut T` | no | if `T` has it, though it is not `Eq` | no | no | none |
| a trait value | no | no | no | if the trait refines `Send` | none |
| a type parameter | if bounded by `Copy` | if bounded by `Eq` | if bounded by `Clone` | if bounded by `Send` | none |
| an enum | if every part is | if every part has it | if it lists it | if every part may go | its first variant, if its fields have one |
| a struct | if every field is | if it lists it | if it lists it | if every field may go | if every field has one |

A type that implements `Drop` is never copied and has no zero value, one that implements `NoCopy` is never copied, and a struct that implements `Opaque`, or has a field that declares a default, has no zero value.

## Moves

A value of a type that is not Copy moves out of its place into another when it is

- given to a variable, by `:=`, `var` or `=`, or to a field or an element by `=`;
- passed to a parameter taken by value, the receiver of a method that takes it by value included;
- returned;
- put in a composite literal, a tuple, a variant, an option or a result;
- sent on a channel, captured by a closure that runs once where it is written and consumes it, or captured by the closure a `spawn` runs ([Tasks and the memory model](11-tasks-and-memory-model.md));
- ranged over by value, `for _, x := range xs`, which moves each element into the loop's variable and consumes the collection;
- bound by value by a pattern out of an owned value, in a `match`, an `if` that binds, a `??` or a `?`;
- converted between a declared type and its underlying type, which gives the same value under the other type;
- given to the blank identifier, `_ = v`, which drops it.

A place a value moved out of is *dead*. Reading it, borrowing it or moving it again is refused, `use of moved value`; the message names where it moved.

<!-- spec: declarations -->
```go
func consume(s string) {}

func moved() {
	s := "hello".Clone()
	t := s
	consume(s) // ERROR "use of moved value s"
	consume(t)
}
```

A dead place lives again when it is given a value: an assignment to a moved variable, or to a moved field, stores a new value there, and the place may be used after it.

<!-- spec: declarations -->
```go
func consume(s string) {}

func given() {
	s := "a".Clone()
	consume(s)
	s = "b".Clone()
	consume(s)
}
```

A conversion moves as passing by value does; a borrow converted is a borrow of the other type.

<!-- spec: declarations -->
```go
type Name string

func converted(n Name) string {
	s := string(n)
	print(n) // ERROR "use of moved value n"
	return s
}
```

## Moves along paths

Whether a place is dead is decided along the paths the function can take, not by the order of its lines. A use is refused when some path reaches it from a move with no store to the place on the way: a value moved in one branch of an `if` or a `match` is dead after the branches join, unless every path that moved it gives it a value again.

<!-- spec: declarations -->
```go
func consume(s string) {}

func branch(c bool) {
	s := "hello".Clone()
	if c {
		consume(s)
	}

	print(s) // ERROR "use of moved value s"
}

func everyPath(c bool) {
	s := "hello".Clone()
	if c {
		consume(s)
		s = "again".Clone()
	}

	print(s)
}
```

A loop's body runs again after it ends, so a value declared before a loop and moved in its body is dead at the start of the next pass, unless the body gives it a value again before the pass ends: `moved in a previous iteration of the loop`. This holds for a `for` loop's init and post statements and for every range loop.

<!-- spec: declarations -->
```go
func consume(s string) {}

func looped() {
	s := "hello".Clone()
	for i := 0; i < 3; i++ {
		consume(s) // ERROR "s moved in a previous iteration of the loop"
	}
}

func refilled() {
	s := "hello".Clone()
	for i := 0; i < 3; i++ {
		consume(s)
		s = "next".Clone()
	}

	print(s)
}
```

An assignment in a loop gives a value back after the loop only on the paths that leave the loop through it: a loop with a condition may run its body no time, so it gives nothing back, and a loop without one gives back what every `break` path assigned. An assignment inside a closure gives nothing back to the function around it.

<!-- spec: declarations -->
```go
func consume(s string) {}

func conditional(n int) {
	s := "a".Clone()
	consume(s)
	for i := 0; i < n; i++ {
		s = "b".Clone()
	}

	print(s) // ERROR "use of moved value s"
}

func endless() {
	s := "a".Clone()
	consume(s)
	for {
		s = "b".Clone()
		break
	}

	print(s)
}

func inClosure() {
	s := "a".Clone()
	consume(s)
	f := func() { s = "b".Clone() }
	f()
	print(s) // ERROR "use of moved value s"
}
```

A match guard runs whether or not its arm is taken, so it must not move a value declared before the match, `cannot move s in a match guard`.

<!-- spec: declarations -->
```go
func take(s string) int { return len(s) }

func guarded(n int) int {
	s := "hello".Clone()
	return match n {
		1 if take(s) > 0 => 1, // ERROR "cannot move s in a match guard: it runs whether or not its arm is taken; lend it with ref"
		_ => 2,
	}
}
```

## Partial moves

A field may be moved out of a struct that a variable owns whole. The field is then dead, and so is the whole: a use of the whole value is refused, `use of partially moved value`, while the fields not moved may still be read, borrowed and moved. An assignment to the moved field makes the whole live again. The fields not moved are dropped where the variable is.

<!-- spec: declarations -->
```go
struct Node { value string; id int }

func keepNode(n Node) {}

func partial() {
	n := Node{value: "x".Clone(), id: 1}
	v := n.value
	print(n.id)
	print(v)
	keepNode(n) // ERROR "use of partially moved value n"
}

func restored() {
	n := Node{value: "x".Clone(), id: 1}
	v := n.value
	n.value = "y".Clone()
	keepNode(n)
	print(v)
}
```

No part moves out of a value whose type implements `Drop` ([Types that implement Drop](#types-that-implement-drop)).

## Moving out of a borrow or an element

Nothing moves out through a borrow: the owner keeps what it lends. A move of a borrowed value or of a part of one is refused, `cannot move n.value out of a borrow`.

A method that takes its receiver by value, called through borrows and owned pointers with no `*` written, takes the value they reach, as `(*p).Area()` takes it ([selectors](06-expressions.md#selectors)): a Copy value is copied, and the borrow or the pointer stays as it was, used again after. A value that is not Copy moves: through a borrow that is a move out of a borrow, refused, `cannot move l out of a borrow`; through owned pointers alone it moves out of the box, which the pointer keeps and frees when it goes, and the pointer is not used again. An operator a type's method gives takes its operand so too through a borrow ([operator traits](09-traits-and-generics.md#operator-traits)).

<!-- spec: declarations -->
```go
struct Square impl Copy, Clone { side int }

func (s Square) Area() int { return s.side * s.side }

struct Label { text string }

func (l Label) Text() string { return l.text }

func areas(s mut Square, owned *Square) int {
	n := s.Area() + s.Area() + owned.Area()
	s.side += 1
	return n + owned.Area()
}

func boxed(owned *Label) string {
	return owned.Text()
}

func text(l mut Label) string {
	return l.Text() // ERROR "cannot move l out of a borrow"
}
```

An index expression lends the element it names; it does not move it. A move of an element of a slice, an array or a map, or of a part of one, is refused, `cannot move xs[0] out of the slice`. A Copy element is copied. The value a `??`, a `match` or an `if` that binds, a `?` or a range by value takes out of an element is such a move, and is refused alike; lent, `ref xs[0].name ?? "-"`, `for _, t := range ref xs[0].tags`, it is a borrow of the element's. An element an index trait lends is a borrow of the container for as long as it lives, `ref` through `Index` and `mut` through `IndexMut`, as the method's returned borrow is ([returned borrows](#returned-borrows)): it is not moved out, `cannot move g[0] out of a borrow`, and while it lives the container is borrowed, `cannot borrow g as mut: g is borrowed as ref by first`. A `match`, an `if` that binds, `??` and `?` only read the element, through `Index`, and bind or give `ref` borrows; a change through them is written `mut g[0]`, through `IndexMut`, `cannot assign to *s through a ref borrow`.

<!-- spec: declarations -->
```go
struct Node { value string }

func value(n ref Node) string {
	return n.value // ERROR "cannot move n.value out of a borrow"
}

func first(xs []string) string {
	s := xs[0] // ERROR "cannot move xs[0] out of the slice"
	return s
}

struct Row { name string?; tags []string }

func label(rows []Row) string {
	return rows[0].name ?? "-" // ERROR "cannot move rows[0].name out of the slice"
}

func count(rows []Row) int {
	n := 0
	for _, t := range rows[0].tags { // ERROR "cannot move rows[0].tags out of the slice"
		n += len(t)
	}

	return n
}

func lent(rows []Row) int {
	n := len(ref rows[0].name ?? "-")
	for _, t := range ref rows[0].tags {
		n += len(t)
	}

	return n
}

struct Slots impl Index<int, string?>, IndexMut<int, string?> { items []string? }

func (s ref Slots) Index(i int) ref (string?) { return ref s.items[i] }

func (s mut Slots) IndexMut(i int) mut (string?) { return mut s.items[i] }

func read(g Slots) int {
	n := len(g[0] ?? "-")
	match g[1] {
		Some(s) => n += len(s),
		None => {},
	}

	return n
}

func change(g Slots) {
	match mut g[0] {
		Some(s) => *s = "new".Clone(),
		None => {},
	}

	match g[1] {
		Some(s) => *s = "new".Clone(), // ERROR "cannot assign to *s through a ref borrow"
		None => {},
	}
}
```

A value leaves a place it cannot move out of by one of these, each of which leaves the place holding a value:

- `take(mut p)` moves the value out of the place `p` and leaves the zero value of its type, `None` for an option; it is refused for a type with no zero value ([Zero values](04-types.md#zero-values)), `has no zero value to leave behind`;
- `replace(mut p, v)` moves the value out of `p` and leaves `v`, for every type;
- a slice's `Remove(i)` and `Pop()` move an element out and shorten the slice;
- `Clone()` makes a copy, and the original stays.

<!-- spec: declarations -->
```go
struct Res impl Drop { n int }

func (r mut Res) Drop() {}

func out(xs mut []string, opts mut []string?, rs mut []Res) {
	a := take(mut opts[0])
	b := replace(mut xs[0], "new".Clone())
	c := xs.Pop()
	d := xs.Remove(0)
	e := xs[0].Clone()
	r := take(mut rs[0]) // ERROR "cannot take rs[0]: Res has no zero value to leave behind"
	print(len(b), len(e))
}
```

## Borrows

A *borrow* lends a value without moving it. `ref x` makes a shared borrow of the place `x`, of type `ref T`, through which the value is read and not changed; `mut x` makes an exclusive borrow, of type `mut T`, through which it is read and changed. The types are given under [Types](04-types.md#borrow-types).

A borrow is written where it is declared, in the type of a parameter, a receiver, a variable or a field, and where it is made, as `ref x` and `mut x`. At a call, an owned value passed to a parameter of type `ref T` is lent for the call without the `ref` being written, as a receiver is; an owned place passed to a parameter of type `mut T` is written `mut`, and without it the call is refused, `cannot use n (int) as mut int`. A borrow variable is passed on as itself, with no keyword. An owned pointer `*T` passed to a `ref T` parameter lends what it points at.

<!-- spec: declarations -->
```go
func bump(n mut int) { *n += 1 }

func length(s ref string) int { return len(s) }

func lend() int {
	n := 1
	s := "word".Clone()
	bump(mut n)
	bump(n) // ERROR "cannot use n (int) as mut int"
	return length(s) + length(ref s) + n
}
```

A field or a method is reached through a borrow as through the value, with no `*`: `n.value`. The value a borrow points at is written `*r`, read as `*r` and given a whole new value as `*r = v` through a `mut` borrow.

Nothing is changed through a `ref` borrow: an assignment through one is refused, `cannot assign to n.value through a ref borrow`, and so is a `mut` borrow of a part of one, `cannot borrow t.nodes as mut through a ref receiver`, which a call of a method with a `mut` receiver makes. It holds past a `mut` borrow or an owned pointer held in a field the `ref` reaches, whichever way the write goes: `k.m.value` and `*k.m` with `k` a `ref` and `m` a `mut` borrow are reached through `k`, which shares them with every other reader, and `k.m` is not passed as itself where a `mut` borrow is wanted, to a generic function's `mut T` as to any other, `cannot borrow k.m as mut through a ref borrow`. A range over a slice or an array of `mut` borrows reached through a `ref` gives each as a `ref`, since the collection still holds the `mut` borrow: `for x := range ref xs { *x = v }` is refused, `cannot assign to *x through a ref borrow`. A range that binds a `mut` borrow of each element, over a collection the function owns or reaches through `mut` borrows alone, lends the collection `mut` for the loop; one that binds only indexes or reads lends it `ref`.

<!-- spec: declarations -->
```go
struct Node { value string }

struct Tree { nodes []int }

func rename(n ref Node) {
	n.value = "x".Clone() // ERROR "cannot assign to n.value through a ref borrow"
}

struct Keeper { m mut Node }

func reset(k ref Keeper) {
	k.m.value = "y".Clone() // ERROR "cannot assign to k.m.value through a ref borrow"
}

func relabel(n mut Node) { n.value = "z".Clone() }

func pass(k ref Keeper) {
	relabel(k.m) // ERROR "cannot borrow k.m as mut through a ref borrow"
}

func (t ref Tree) Add(n int) {
	t.nodes.Push(n) // ERROR "cannot borrow t.nodes as mut through a ref receiver"
}

func (t mut Tree) Grow(n int) {
	t.nodes.Push(n)
}
```

`mut` lends a place that can change: a variable, or a field, an element or `*p` of one. A constant, a literal, a call's result and a byte of a string are not places, and a `mut` of one is refused, `mut needs a place, a variable or a field, element or *p of one`. `take` and `replace` name themselves in the message in place of `mut`. A `ref` of a value that is not a place lends a temporary ([Temporaries](#temporaries)).

<!-- spec: declarations -->
```go
const limit = 3

func bump(n mut int) { *n += 1 }

func constant() {
	bump(mut limit) // ERROR "mut needs a place, a variable or a field, element or *p of one: limit is not one"
}
```

## Any number of ref, or one mut

While a value is borrowed `mut`, no other borrow of it exists; while it is borrowed `ref`, any number of other `ref` borrows of it may exist, and no `mut`. A borrow that breaks this while the other is live is refused, `cannot borrow xs as mut: xs is borrowed as ref` and `cannot borrow n as mut: n is already borrowed as mut`. A call of a method with a `mut` receiver borrows the receiver `mut`. The message names the borrow it collides with, where it was made and the use that keeps it live.

<!-- spec: declarations -->
```go
func shared() {
	xs := []int{1, 2}
	a := ref xs
	b := ref xs
	print(len(a) + len(b))
}

func refThenMut() {
	xs := []int{1, 2}
	r := ref xs
	xs.Push(3) // ERROR "cannot borrow xs as mut: xs is borrowed as ref"
	print(len(r))
}

func twoMut() {
	n := 0
	a := mut n
	b := mut n // ERROR "cannot borrow n as mut: n is already borrowed as mut"
	*a += 1
	*b += 1
}
```

Borrows of two different fields of one struct do not overlap and may both be `mut`. A borrow of an element, or of a slice of an array, overlaps the whole collection and every other element, since the compiler does not compare indexes: two `mut` borrows into one slice are refused, `cannot borrow xs[j] as mut: xs is already borrowed as mut`.

<!-- spec: declarations -->
```go
struct Pair { a int; b int }

struct Entry { prev int; next int }

func fields(p mut Pair) {
	x := mut p.a
	y := mut p.b
	*x += 1
	*y += 1
}

func relink(xs mut []Entry, i int, j int) {
	a := mut xs[i]
	b := mut xs[j] // ERROR "cannot borrow xs[j] as mut: xs is already borrowed as mut"
	a.next = j
	b.prev = i
}
```

## The owner is frozen while borrowed

While a borrow of a value is live, the owner does not change it, move it or drop it: an assignment to the value or to a part of it is refused, `cannot assign to s: s is borrowed`, alone or as one of several values, and a move of it is refused, `cannot move s: s is borrowed`. While the borrow is `ref`, the owner may read the value and lend it `ref`; while it is `mut`, the owner may do neither, `cannot use s: s is borrowed as mut by m`.

<!-- spec: declarations -->
```go
func consume(s string) {}

func assigned() {
	s := "a".Clone()
	r := ref s
	s = "b".Clone() // ERROR "cannot assign to s: s is borrowed"
	print(r)
}

func movedAway() {
	s := "a".Clone()
	r := ref s
	consume(s) // ERROR "cannot move s: s is borrowed"
	print(r)
}

func readWhileMut() {
	s := "a".Clone()
	m := mut s
	print(s) // ERROR "cannot use s: s is borrowed as mut by m"
	*m = "b".Clone()
}

func afterLastUse() {
	s := "a".Clone()
	r := ref s
	print(r)
	s = "b".Clone()
	consume(s)
}
```

A value that holds a `mut` borrow, a borrow variable, or an option, a tuple or a struct that holds one, carries the borrow wherever it moves, so the place it borrows stays frozen until the last use of the value it moved into, `already borrowed as mut by p`.

<!-- spec: declarations -->
```go
func eat(s mut string) {}

func spoil(xs mut []string) { xs.Push("filler".Clone()) }

func carried() {
	xs := []string{"first".Clone()}
	p := mut xs[0]
	spoil(mut xs) // ERROR "cannot borrow xs as mut: xs is already borrowed as mut by p"
	q := p
	eat(q)
}
```

## Where a borrow lives

A borrow lives from where it is made to its last use, inside the function that makes it ([why](../design/04-borrows-ref-and-mut.md#the-rules)):

- a borrow lent to a call, `length(ref s)` or a receiver, ends when the call returns, unless the call's result borrows it ([Returned borrows](#returned-borrows));
- a borrow made in an expression and held by no variable ends with its statement;
- a borrow held by a variable, a field or any value that holds borrows lives to the last use of that value, on any path the function can take from where it was made.

Whether a borrow is live at a point is decided along the paths the function can take: it is live where some path from that point reaches a use of what holds it before that holder is given another value. A use reached by no path after a change of the owner does not collide with it ([why](../design/10-borrow-checking.md)).

<!-- spec: declarations -->
```go
func paths(c bool) {
	s := "a".Clone()
	r := ref s
	if c {
		s = "b".Clone()
	} else {
		print(r)
	}
}
```

The arguments of a call are evaluated, and the borrows they make for themselves end, before the receiver is lent for the call, so `v.Push(len(v))` is accepted. A `mut` argument is lent in its place among the arguments, so an argument after it does not use what it lends, `cannot use v: v is borrowed as mut` ([Evaluation order](#evaluation-order)).

<!-- spec: declarations -->
```go
func fill(xs mut []int, n int) {}

func pushed() {
	v := []int{1}
	v.Push(len(v))
	fill(mut v, len(v)) // ERROR "cannot use v: v is borrowed as mut"
}
```

### The owner outlives the borrow

A variable is dropped at the end of the block, loop body, clause or arm that declares it, on every path out of it, and a loop's body ends on every pass. A borrow of a variable may be held by a value declared outside its block, but it is refused if a use of that value is reached after the variable is dropped, `cannot keep a borrow of t in r: t is dropped at the end of its block`; for a use on the next pass of a loop the message ends `used in the next pass of the loop`.

<!-- spec: declarations -->
```go
func outlives() {
	s := "outer".Clone()
	r := ref s
	{
		t := "inner".Clone()
		r = ref t // ERROR "cannot keep a borrow of t in r: t is dropped at the end of its block"
	}

	print(r)
}

func nextPass() {
	s := "first".Clone()
	r := ref s
	for i := 0; i < 3; i++ {
		print(r)
		t := "pass".Clone()
		r = ref t // ERROR "used in the next pass of the loop"
	}
}
```

A block's value, the value of an `if` or a `match` arm, must not borrow a variable the block declares, which is dropped as the block ends, `cannot keep a borrow of t: t is dropped at the end of its block`.

<!-- spec: declarations -->
```go
func blockValue(full bool) {
	s := "outer".Clone()
	x := if full {
		t := "inner".Clone()
		ref t // ERROR "cannot keep a borrow of t: t is dropped at the end of its block"
	} else {
		ref s
	}

	print(x)
}
```

### Temporaries

A value no variable holds, a call's result or a value an operator, a `??`, an `if` or a `match` makes, is a *temporary*: it is dropped when its statement ends, with every part of it, a field, an element, a piece of a string, and what an owned pointer it is points at. A borrow of a temporary, or of a part of one, may be used within the statement, lent to a call, ranged over or matched on. It must not be held past the statement, whether written with `ref` or made where a borrow is wanted, in a declaration of a borrow type, an assignment, a literal's field or an option: `cannot keep a borrow of a temporary: row() is dropped when the statement ends`, and on a return, `cannot return a borrow of a temporary`. A literal and a constant are not temporaries.

<!-- spec: declarations -->
```go
struct Row { name string }

func row() Row { return Row{name: "r".Clone()} }

func used() int {
	return len(row().name.Trim())
}

func kept() {
	n := row().name.Trim() // ERROR "cannot keep a borrow of a temporary: row() is dropped when the statement ends"
	print(n)
}

func viaVariable() {
	r := row()
	n := r.name.Trim()
	print(n)
}
```

An `if` or a `match` whose branches are owned values moves the chosen one into its result, a temporary. One whose result is a borrow gives a borrow from every branch: a branch that is an owned value is refused, `the if gives a borrow, and this branch an owned value`, since that value would have no owner and never be dropped.

<!-- spec: declarations -->
```go
func owned() string { return "made".Clone() }

func chosen(c bool, p ref string) ref string {
	return if c { p } else { owned() } // ERROR "the if gives a borrow, and this branch an owned value"
}
```

### Deferred calls

A deferred call's arguments are evaluated at the `defer` statement and the call runs when the function returns, so what they borrow is held until then. It is checked as the same call made in place is: what its signature says it may keep, it keeps. A variable lent to it is read when it runs: `defer fmt.Println(ref s)` prints what `s` holds as the function returns. A deferred call borrows only a whole variable, one that holds no borrow or one that is a borrow, or a field of one reached through fields alone, none of them a pointer or a borrow, `defer l.lines.Push(x)`, which it reaches where it runs as it reaches the variable; a borrow of an element, of what a pointer points at or of any other part of a value is refused, `a deferred call borrows only a whole variable or a field of one, one that is a borrow or holds none`. What it borrows must not be moved, dropped or, for a borrow variable, pointed elsewhere before the function returns: a variable of an inner block is refused, `cannot keep a borrow of t in the deferred call`. Where the function returns, the call's borrow is one like any other, so it does not change what the function returns a borrow of, `cannot borrow r as mut: r.xs is borrowed as ref`. The variables are dropped there the last declared first, and each deferred call runs, the last first, after the variables declared after its `defer` statement are dropped and before those declared before it, so what it reaches holds no borrow of a later one: `defer show(r)`, then `r.inner = mut later` with `later` declared after the `defer`, is `cannot keep a borrow of later in the deferred call: later is dropped at the end of its block`.

<!-- spec: declarations -->
```go
func show(x ref int) {}

func showText(s ref string) {}

func deferred() {
	xs := []int{1, 2}
	defer show(ref xs[0]) // ERROR "a deferred call borrows only a whole variable or a field of one, one that is a borrow or holds none: ref xs[0] is not one"
	{
		t := "inner".Clone()
		defer showText(ref t) // ERROR "cannot keep a borrow of t in the deferred call: t is dropped at the end of its block"
	}
}
```

## A borrow of a borrow

A borrow of a borrow is a borrow of its target. `ref r` of a `ref T` and `ref m` of a `mut T` are `ref T`, a copy of the borrow; `mut m` of a `mut T` is `m` lent on, a `mut T`. A `mut` of a `ref` borrow is refused, `cannot borrow r as mut: r is a ref borrow`, and so is the type `mut ref T` written, `cannot write mut of a borrow type`, since either would widen a `ref` or make a second `mut` of one value. The same holds where a type parameter stands for a borrow: `ref T` with `T` a `ref int` is a `ref int` ([why](../design/00-syntax-conventions.md#ownership-and-borrowing)).

<!-- spec: declarations -->
```go
func collapse(x ref int, m mut int) int {
	a := ref x
	var b ref int = a
	c := mut m
	*c += 1
	return *b
}

func widen(r ref string) {
	m := mut r // ERROR "cannot borrow r as mut: r is a ref borrow"
	print(m)
}

func written(x mut ref int) {} // ERROR "cannot write mut of a borrow type"
```

A borrow variable may be given a borrow derived from itself, `cur = mut n.left` where `n` was reached through `cur`: the old borrow ends where the new one is stored, which walks a chain of owned pointers one slot at a time.

<!-- spec: declarations -->
```go
struct Node { key int; left *Node?; right *Node? }

struct Tree { root *Node? }

func (t mut Tree) Insert(k int) {
	cur := mut t.root
	for {
		n := cur ?? {
			*cur = Some(&Node{key: k, left: None, right: None})
			return
		}

		match {
			k < n.key => cur = mut n.left,
			k > n.key => cur = mut n.right,
			_ => return,
		}
	}
}
```

## Passing a borrow on

A borrow is passed on narrower or equal: a `mut T` where a `ref T` or a `mut T` is wanted, a `ref T` where a `ref T` is wanted, and never a `ref T` where a `mut T` is, `cannot use xs (ref []int) as mut []int`. A borrow of a field or an element is made from a borrow of the whole: from `t mut Tree`, `mut t.nodes[i]`.

<!-- spec: declarations -->
```go
func push(xs mut []int) { xs.Push(1) }

func count(xs ref []int) int { return len(xs) }

func narrower(xs mut []int) int {
	push(xs)
	return count(xs)
}

func wider(xs ref []int) {
	push(xs) // ERROR "cannot use xs (ref []int) as mut []int"
}
```

## Returned borrows

A function's result may hold a borrow only of what its signature says ([why](../design/04-borrows-ref-and-mut.md#the-rules)):

| The function | Its result borrows from |
|---|---|
| a method whose receiver is `ref` or `mut` | the receiver, and each parameter marked `keep` |
| any other, with parameters marked `keep` | those, and no other |
| any other, with none marked and one parameter whose type holds a borrow | that one |
| a function or a method, with none marked and several such parameters | refused on its `func` line, `returns a borrow but has two borrowed parameters` |
| a closure or a function type, with none marked and several such parameters | the first of them |

A receiver taken by value gives what it holds only when it is marked, `func (keep v View) Text() ref string`. A returned borrow of a parameter that is none of these is refused, `cannot return a borrow of x`, and the message says where to write `keep`. A borrow of a local, a parameter taken by value among them, is refused, `cannot return a borrow of local s`, whether returned alone or in a tuple, a struct, an option, a result or a variant; so is a borrow of a package variable, `a returned borrow is tied to the receiver or a borrowed parameter`. A slice of a value is a borrow of it.

At a call, the borrow of the input is extended to the last use of the result: while the result is live, the input stays borrowed as the result is. A type's own operator is such a call, and so is a compound assignment through one: after `j += k`, `j` holds what the operator's result does.

<!-- spec: declarations -->
```go
struct Stack { items []string }

func (s ref Stack) Peek() ref string? {
	if len(s.items) == 0 {
		return None
	}

	return Some(ref s.items[len(s.items)-1])
}

func (s mut Stack) Push(x string) { s.items.Push(x) }

func (s ref Stack) Pick(x ref string) ref string {
	return x // ERROR "a method's returned borrow is tied to its receiver, or to what is marked keep: write keep x"
}

func (s ref Stack) Either(keep x ref string) ref string {
	return if len(s.items) == 0 { x } else { ref s.items[0] }
}

var fallback = "none"

func Fallback() ref string {
	return ref fallback // ERROR "a returned borrow is tied to the receiver or a borrowed parameter"
}

func Trim(s ref string) ref string { return s }

func Longest(a ref string, b ref string) ref string { // ERROR "Longest returns a borrow but has two borrowed parameters"
	return a
}

func Longer(keep a, b ref string) ref string {
	return if len(a) > len(b) { a } else { b }
}

func greeting() ref string {
	s := "hello".Clone()
	return ref s // ERROR "cannot return a borrow of local s"
}

func held() {
	st := Stack{items: []string{"a".Clone()}}
	top := st.Peek()
	st.Push("b".Clone()) // ERROR "cannot borrow st as mut: st is borrowed as ref by top"
	print(top.IsSome())
}
```

## Kept borrows

`keep` before the name of a parameter or a receiver says that what is lent there may still be used after the call returns ([why](../design/04-borrows-ref-and-mut.md#a-borrow-kept-after-the-call)). Without it, the loan ends when the call returns, but for the two results above that need no mark.

- **What is marked.** A parameter or a receiver whose type holds a borrow, or a receiver of type `Self`, of a function, a method, a trait's method, a closure or a function type. Anything else is refused, `keep is for a borrow: n is int, and nothing is lent there`, and so is a variadic `...ref T`, whose arguments are lent for the call alone.
- **What the function may do.** Return what is marked, as above, or store it in a parameter or a receiver that can hold a borrow: one that is `mut` of a type that holds a borrow or names a type parameter, and one taken by value that holds a `mut` borrow. A function value and a trait's method may be given for a type parameter a value that holds a `mut` borrow, and a call of one counts it so. A parameter not marked is stored in no other, `cannot store a borrow of name in l: l is the caller's, and the signature does not say that it may hold name: write keep name`. A mark on a function that can do neither is refused, `show has nowhere to keep text`.
- **What the caller respects.** What is given for a marked parameter stays lent, as it was lent, while any of these is used: the result, when it holds a borrow, and each argument the function may have stored it in. The caller knows it from the signature, whatever the body does. Nothing lives longer for it, and nothing is done when the program runs.
- **Traits.** The trait's method says what is kept, and a call through the trait or a bound goes by it. A type's method may mark less, and marking more is refused, `Names.Put keeps item, and Sink.Put does not say so`.
- **Function values.** A function that marks a parameter is given only for a function type that marks it too, and one whose result borrows from a parameter only where the type says so ([assignability](04-types.md#assignability)), or as the argument of a call whose parameter says the same by a type parameter, `f func(T, T) T`, and is only called.
- **Type parameters.** Where two parameters name one type parameter, as in `func put<T>(xs mut []T, x T)`, the types say that `xs` may hold `x`, and no mark is written.

<!-- spec: declarations -->
```go
struct Lexeme { text ref string }

func (l mut Lexeme) Reset(keep text ref string) { l.text = text }

func add(words mut []ref string, keep word ref string) { words.Push(word) }

func lost(words mut []ref string, word ref string) {
	words.Push(word) // ERROR "write keep word"
}

func find(keep words mut []string, word ref string) ref string {
	if len(words) == 0 {
		words.Push(word.Clone())
	}

	return ref words[0]
}

func kept() {
	words := []ref string{}
	first := "first".Clone()
	add(mut words, ref first)
	first = "again".Clone() // ERROR "cannot assign to first: first is borrowed by words"
	print(len(words))
}

func free() {
	words := []string{}
	word := "word".Clone()
	found := find(mut words, ref word)
	word = "other".Clone() // found holds words, and not word
	print(len(found), len(word))
}

func count(keep n int) {} // ERROR "keep is for a borrow"
```

## Values that hold borrows

A struct with a field of a borrow type, an enum with such a variant, a tuple, option or result of a borrow, and a closure that captures by borrow, hold borrows, and each is a borrow: it obeys every rule of this section. Such a value may be made, lent and passed down, and returned by the rule for [returned borrows](#returned-borrows).

A value that holds a borrow cannot be held by owned data the compiler does not follow: a channel and a pointer of one, written as a type, are refused, `a channel cannot carry a borrow`, `a channel cannot carry Lexer: it holds a borrow`, `a pointer cannot hold a borrow`, and so is the pointer `&` would make of one. It cannot be given to a spawned task, as an argument or a capture, `a spawned task cannot hold a borrow` ([Tasks and the memory model](11-tasks-and-memory-model.md)). A slice, an array and a map of one are followed, and hold what their elements, or their keys and values, borrow, as a struct with a `ref` field does ([Slices and arrays of borrows](#slices-and-arrays-of-borrows), [Maps of borrows](#maps-of-borrows)).

<!-- spec: declarations -->
```go
struct Lexer {
	src ref string
	pos int
}

func NewLexer(src ref string) Lexer { return Lexer{src: src, pos: 0} }

func (l ref Lexer) Rest() ref string { return l.src[l.pos:] }

func lexing() {
	a := "1 + 2".Clone()
	l := NewLexer(ref a)
	print(l.Rest())
	lexers := []Lexer{l}
	print(len(lexers))
	byName := map[string]Lexer{"a": l}
	print(len(byName))
	ch := make(chan ref string, 1) // ERROR "a channel cannot carry a borrow"
	lexing := make(chan Lexer, 1) // ERROR "a channel cannot carry Lexer: it holds a borrow"
	spawn show(l.Rest()) // ERROR "a spawned task cannot hold a borrow"
}

func show(s ref string) {}

func boxed(p *ref int) {} // ERROR "a pointer cannot hold a borrow"
```

A store follows these rules where the compiler can follow it, and is refused where it cannot:

- a value that borrows its own data neither moves nor changes that data while the borrow is used, `cannot move v: v.own is borrowed by v`;
- a `mut` parameter is the caller's: nothing is stored in it but a borrow of the parameter itself and of what is marked `keep` ([kept borrows](#kept-borrows)), `cannot store a borrow of name in l: l is the caller's, and the signature does not say that it may hold name: write keep name`, and a method stores in its receiver no borrow of the receiver's own data, `v is the caller's, which may change or free v.own while the borrow is kept`;
- a type with a `Drop` reads what it borrows when it is dropped, so what it borrows must outlive it ([Drops](#drops)).

<!-- spec: declarations -->
```go
struct Label {
	text ref string
	size int
}

struct V {
	r   ref []int
	own []int
}

func rename(l mut Label, name ref string) {
	l.text = name // ERROR "cannot store a borrow of name in l: l is the caller's, and the signature does not say that it may hold name: write keep name"
}

func (v mut V) pointAtOwn() {
	v.r = ref v.own // ERROR "cannot store a borrow of v.own in v: v is the caller's, which may change or free v.own while the borrow is kept"
}

func itself() {
	a := []int{7}
	v := V{r: ref a, own: []int{1}}
	v.r = ref v.own
	v.own = []int{2} // ERROR "cannot assign to v.own: v.own is borrowed by v"
	print(len(v.r))
}
```

### Slices and arrays of borrows

A slice or an array whose elements hold borrows, `[]ref T`, `[]mut T`, `[N]ref T` and `[N]mut T`, or one of a struct that holds a borrow, is written as any slice or array is. It owns its elements, the borrows, and not what they borrow: it borrows every owner its elements borrow, each until the slice is last used, and is a borrow itself, lent, returned and refused where any borrow is.

- **A store adds.** A literal's elements, `Push`, `Insert`, `Extend`, `Copy` and `xs[i] = r`, into the slice, into a slice that is an element of another, or through a `mut` borrow of it, add what is stored to what the slice holds and take nothing away, since its elements are not told apart. None of the four methods is used as a value on such a slice, `cannot use Push as a value: it keeps a borrow in its receiver, and a call through a value keeps nothing`. An element given back to its own slice, `xs.Push(xs[0])`, is read out before the slice is lent to the method. Giving the variable a new value lets go of what it held; `Clear`, `Pop`, `Truncate` and `Remove` do not.
- **An element read out** of a slice of `ref` borrows, by index, `First`, `Last`, `Pop`, `Remove` or a range, holds what the slice holds and not the slice, so the slice may be changed while the element is used; so does a clone of the slice. A `mut` element taken out keeps the slice lent while it is used. A view, `xs[a:b]`, holds the slice as well.
- **A range lends it.** A range by value over a slice or an array whose elements hold borrows consumes nothing: an element that is a borrow is handed out itself, and one that owns its value, a `[]ref string` in a `[][]ref string`, as a `ref` of it.
- **`take` and `replace`.** The value they give holds what the place held, wherever the value goes, and the place holds what `replace` puts in it.
- **Returned.** A method returns nothing read out of what another parameter's value holds, where it is read or kept in a local first, unless that parameter is marked `keep`. A method whose result borrows its receiver is not used as a value, `cannot use First as a value: its result borrows its receiver, which a call through a value does not name`.
- **Two regions.** A value of a declared type holds its borrows as two: the `mut` borrows it holds itself, whose places are lent while the value is used, and everything else, the `ref` borrows it holds and what is behind any borrow it holds. What is read out of any part of the second holds the whole of it, and a store into one part adds to it and lets go of nothing; giving the variable a new value lets go of what it held, and so does giving one to the only part that holds a borrow. What a `mut` borrow in a value points at holds what the value holds beside it, from where the value is made, since a method may put the one in the other. A value moved takes what it holds with it.
- **Through a borrow.** A value that holds `ref` borrows read out of a place reached through a borrow, `*line`, `page.line` or `words.Pop()` with `line`, `page` and `words` borrows, by a read, `take`, `replace`, `Pop`, `Remove`, `First`, `Last` or `Clone`, holds what the place holds and not the place, as one read out of a variable does.
- **`mut` elements.** A place is borrowed `mut` by one element at most. A range over a slice the function owns or holds `mut` that names its elements gives each as a `mut` borrow and lends the slice `mut` for the loop; reached through a `ref`, the elements are given as `ref`s ([range clauses](07-statements.md#range-clauses)).
- **No zero value.** A borrow has none, so an array of borrows is declared with its elements, and `make` fills no slice of them.
- **Across a call.** A function stores in a `mut []ref T` parameter, the caller's, no borrow of another parameter and nothing read out of what another parameter's value holds, `into.Push(from[0])`, unless that one is marked `keep`; a generic function says the tie in its types, `func put<T>(xs mut []T, x T)`. A closure's body stores no borrow in a variable declared outside it, by an assignment or by any call that stores.

<!-- spec: declarations -->
```go
func words(s ref string) []ref string {
	out := []ref string{}
	for _, w := range s.Fields() {
		out.Push(w)
	}

	return out
}

func kept() {
	one := "one".Clone()
	views := []ref string{ref one}
	{
		two := "two".Clone()
		views.Push(ref two) // ERROR "cannot keep a borrow of two in views: two is dropped at the end of its block"
	}

	print(len(views))
}

func changed() {
	one := "one".Clone()
	views := []ref string{ref one}
	one = "two".Clone() // ERROR "cannot assign to one: one is borrowed by views"
	print(len(views))
}

func add(views mut []ref string, word ref string) {
	views.Push(word) // ERROR "cannot store a borrow of word in views: views is the caller's, and the signature does not say that it may hold word: write keep word"
}

func grown() {
	one := "one".Clone()
	views := []ref string{ref one}
	head := views[0:1]
	views.Push(ref one) // ERROR "cannot borrow views as mut: views is borrowed as ref by head"
	print(len(head))
}

func empty() {
	var pair [2]ref string // ERROR "cannot declare pair without a value: [2]ref string has no zero value"
	print(len(pair))
}
```

### Maps of borrows

A map whose key type or value type holds a borrow, `map[ref string]int`, `map[string]ref User`, `map[ref string][]ref User`, or a map of a struct that holds one, is written as any map is. It borrows every owner its keys and its values borrow, each until the map is last used, and is a borrow itself, lent, returned and refused where any borrow is. The rules of [slices of borrows](#slices-and-arrays-of-borrows) are its rules:

- **A key** is a `ref`, or holds one, and never a `mut` borrow, through which it could be changed where it lies. It is compared and hashed by what it borrows, which nothing changes while the map is used.
- **A store adds.** A literal's entries, `Insert`, `GetOrInsert`, `m[k] = v` and a store through `GetMut` add what they store to what the map holds, and `Remove` and `Retain` take nothing away. The key is added by whatever makes an entry: `m[k] = v`, `m[k] op= v`, a write to a part of `m[k]`, a method called on it that takes its receiver `mut`, and `mut m[k]`.
- **A look-up keeps nothing.** `Get`, `GetMut`, `Contains`, `Remove` and a read of `m[k]` compare the key they are given, which may end before the map.
- **A value read out** that is a borrow, by `Get`, `Remove` or a range, and a key that is one, given by a range, hold what the map holds and not the map, as an element of a slice does. A value with no zero value, a `ref` among them, is read with `Get` ([Map types](04-types.md#map-types)).
- **A range lends it.** A range by value over a map that holds borrows consumes nothing: a key or a value that is a borrow is handed out itself, and one that owns its value, the `string` of a `map[string]ref User`, as a `ref` of it. The predicate of `Retain` takes a value that is a borrow as that borrow.

<!-- spec: declarations -->
```go
struct User {
	name string
	city string
}

func tally(text ref string) map[ref string]int {
	counts := map[ref string]int{}
	for _, word := range text.Split(" ") {
		counts[word] += 1
	}

	return counts
}

func looked(counts ref map[ref string]int) int {
	word := "the".Clone()
	return counts.Get(ref word) ?? 0
}

func named() {
	users := []User{{name: "Ann", city: "Paris"}}
	byName := map[string]ref User{}
	for _, user := range ref users {
		byName[user.name.Clone()] = user
	}

	users.Push(User{name: "Bob", city: "Rome"}) // ERROR "cannot borrow users as mut: users is borrowed as ref by byName"
	print(len(byName))
}

func keyed() {
	counts := map[ref string][]int{}
	{
		word := "a".Clone()
		counts[ref word].Push(1) // ERROR "cannot keep a borrow of word in counts: word is dropped at the end of its block"
	}

	print(len(counts))
}

func mark(counts mut map[ref string]int, word ref string) {
	counts[word] = 1 // ERROR "cannot store a borrow of word in counts: counts is the caller's, and the signature does not say that it may hold word: write keep word"
}
```

## Closures

A closure captures each variable it mentions in the weakest mode its body needs:

- by copy, when the variable's type is Copy, holds no borrow, and the body only reads it: the closure holds the value as it was when the closure was made;
- by `ref`, when the body only reads a value that is not Copy, or the variable is a borrow;
- by `mut`, when the body assigns to it or lends it `mut`;
- by move, when the body consumes it, in a closure that runs once where it is written, and for every variable a closure given to `spawn` mentions: the variable is dead after the closure is made.

A closure runs once where it is written when it is called there, deferred or spawned. Any other closure, one held in a variable or passed to a call, may run more than once, and its body must not move a variable it captures, or a part of one: a second run would find it gone. Such a move is refused, `cannot move s out of a closure, which may run more than once`; the closure clones what it consumes instead.

A closure that captures by `ref` or `mut` holds a borrow and is a borrow. One that captures only by copy holds none and goes anywhere a value goes.

<!-- spec: declarations -->
```go
func consume(s string) {}

func adder(offset int) func(int) int {
	return func(x int) int { return x + offset }
}

func consumed() {
	s := "hello".Clone()
	defer func() { consume(s) }()
	print(s) // ERROR "use of moved value s"
}

func held() {
	s := "hello".Clone()
	f := func() { consume(s) } // ERROR "cannot move s out of a closure, which may run more than once"
	f()
	g := func() { consume(s.Clone()) }
	g()
	g()
}
```

A closure that borrows is used where it is made: bound with `:=`, called, or passed to a call. It is refused where the compiler would have to follow it from value to value:

- returned, `closure captures n by borrow and cannot be returned`;
- stored in owned data, a slice, a field, a tuple or behind a pointer, `closure captures count by borrow and cannot be stored`;
- chosen by an `if` or a `match`, or given out of a block, `a closure that borrows cannot be chosen by if or match, or come out of a block`;
- copied to another variable, `a closure that borrows cannot be copied to another variable`, or assigned with `=`, `a closure that borrows cannot be assigned with =`;
- spawned, `closure f captures s by borrow and cannot be spawned`;
- passed to a parameter the called function keeps, `closure captures r by borrow and cannot be passed to store, which keeps f`.

A function keeps a parameter whose type is a function type or a type parameter when its body, or a closure written in it, stores it in a field, an element or a map, puts it in a variant or behind a pointer, returns it, sends it, spawns it, gives it to another variable, or passes it to a parameter that is kept; calling it keeps nothing. A function or method that keeps a parameter is only called by name, never used as a value, and a type's method keeps no more than its trait's declaration of the method keeps ([why](../design/04-borrows-ref-and-mut.md#a-closure-passed-to-a-function)).

A closure may not store a borrow in a variable declared outside it, `cannot store a borrow in r from inside a closure: r is declared outside it`, since what the closure borrows ends with each call.

<!-- spec: declarations -->
```go
struct Keeper { f func() int }

func store(k mut Keeper, f func() int) { k.f = f }

func run(f func() int) int { return f() }

func counter() func() int {
	n := 0
	return func() int { n += 1; return n } // ERROR "closure captures n by borrow and cannot be returned"
}

func handlers() {
	count := 0
	fs := []func(){}
	fs.Push(func() { count += 1 }) // ERROR "closure captures count by borrow and cannot be stored"
}

func passed(k mut Keeper) int {
	s := "hello".Clone()
	n := run(func() int { return len(s) })
	store(k, func() int { return len(s) }) // ERROR "closure captures s by borrow and cannot be passed to store, which keeps f"
	return n
}

func chosen(loud bool) {
	s := "shown".Clone()
	show := if loud {
		func() { print(s) } // ERROR "a closure that borrows cannot be chosen by if or match, or come out of a block"
	} else {
		func() { print("quiet") }
	}

	show()
}

func copied() {
	s := "shown".Clone()
	f := func() { print(len(s)) }
	g := f // ERROR "a closure that borrows cannot be copied to another variable"
	var h func() = func() {}
	h = func() { print(s) } // ERROR "a closure that borrows cannot be assigned with ="
	h()
	spawn f() // ERROR "closure f captures s by borrow and cannot be spawned"
}

func pointer() {
	s := "outer".Clone()
	r := ref s
	z := "other".Clone()
	point := func() {
		r = ref z // ERROR "cannot store a borrow in r from inside a closure: r is declared outside it"
	}

	point()
	print(r)
}
```

## Borrows in generic code

A type argument may hold a borrow, `ref int` or a struct with a `ref` field, and a bound may take one, `I: iter.Iterator<ref int>`. A generic body is checked once, for every type argument; four rules follow a borrow through it, with nothing written and nothing checked when the program runs ([why](../design/00-syntax-conventions.md#a-type-argument-that-holds-a-borrow)).

1. **An instance holds what its type arguments hold.** An instance of a generic type over a type argument that holds a borrow holds that borrow, and is a value that holds borrows. A type argument that holds a borrow is refused where the instance would keep it out of the compiler's sight:
   - in a channel or a pointer, in the instance's fields or in the signature of the function called, `a pointer cannot hold View: it holds a borrow`; a slice and a map of one are followed;
   - by a generic body that makes a trait value of a value whose type mentions the type parameter, or captures one in a closure, or passes the parameter to a function that does, `hide's T cannot hold View: it holds a borrow, which hide hides in a trait value`;
   - by a generic body that lends a function it is given a value of its own, or one that ends before what the function makes of it, for the type parameter the function's result mentions, `last's K cannot hold ref string: it holds a borrow, which last may make of something that ends first`;
   - by a generic body that matches on the type parameter, however the body is reached, `kind's T cannot hold View: it holds a borrow, which kind matches on the type of`.

   What a trait's default method does of these is asked where a type that takes the method lists the trait.
2. **A generic call passes borrows along.** The result of a call of a generic function or method holds what the type parameters its type mentions hold in the arguments, what a bound of theirs gives, `I: iter.Iterator<T>`, and what a function it is given makes of the others, `f func(T) U`. A body that makes a value of one type parameter of another's in no such way is refused. An argument lent `mut` whose parameter mentions such a type parameter takes what the other arguments of that type parameter hold, since the body may store one in it: `cannot keep a borrow of t in b: t is dropped at the end of its block`.
3. **An implementation keeps its trait's word.** Where a trait declares a result whose type mentions a type parameter that no borrow it writes leads to, `Next() T?`, an implementation's result holds only borrows stored inside its receiver and the parameters whose declared type mentions `Self` or the trait's parameters, reached through `ref` borrows: never a borrow of what the receiver owns, `o owns it, and Iterator<ref int>.Next returns only what o borrows`, nor the borrow a parameter is, nor a borrow reached through a `mut`. A call of such a method gives a result that holds what the receiver holds and does not borrow the receiver; a method that keeps no trait's word gives a result that borrows its receiver.
4. **A bound may take a borrow.** `ref T` and `mut T` are types like any other in a list of type arguments, a bound's included. A trait value of a trait over a borrow, `iter.Iterator<ref int>` as a type, is refused, `a trait value cannot hold a borrow`.

<!-- spec: declarations -->
```go
import "iter"

struct View { s ref string }

struct Boxed<T> { held *T }

func boxed<T>(v T) Boxed<T> { return Boxed<T>{held: &v} }

struct Bag<T> { items []T }

func newBag<T>() Bag<T> { return Bag<T>{items: []T{}} }

func (b mut Bag<T>) Add(x T) { b.items.Push(x) }

struct Own impl iter.Iterator<ref int> { n int }

func (o mut Own) Next() ref int? {
	return Some(ref o.n) // ERROR "cannot return a borrow of o.n: o owns it, and Iterator<ref int>.Next returns only what o borrows"
}

func Sum<I: iter.Iterator<ref int>>(it mut I) int {
	total := 0
	for {
		x := it.Next() ?? break
		total += *x
	}

	return total
}

func hidden(it iter.Iterator<ref int>) {} // ERROR "a trait value cannot hold a borrow"

func summed() int {
	xs := []int{1, 2, 3}
	it := iter.Over(ref xs)
	return Sum(mut it)
}

func mapped() {
	s := "a".Clone()
	b := boxed(View{s: ref s}) // ERROR "a pointer cannot hold View: it holds a borrow"
}

func added() {
	b := newBag<ref string>()
	{
		t := "b".Clone()
		b.Add(ref t) // ERROR "cannot keep a borrow of t in b: t is dropped at the end of its block"
	}

	print(len(b.items))
}
```

A body that hides its type parameter in a trait value refuses a type argument that holds a borrow where the call is made, and names the place it hides it:

<!-- spec: declarations -->
```go
trait Show {
	func (s ref Self) Text() string
}

struct View impl Show { s ref string }

func (v ref View) Text() string { return (*v.s).Clone() }

struct Wrap<T: Show> impl Show { x T }

func (w ref Wrap<T>) Text() string { return w.x.Text() }

func hide<T: Show + Copy>(x ref T) Show { return Wrap<T>{x: *x} }

func shown() string {
	s := "a".Clone()
	v := View{s: ref s}
	return hide(ref v).Text() // ERROR "hide's T cannot hold View: it holds a borrow, which hide hides in a trait value"
}
```

What a function given to a generic one makes of a borrow may hold it. A body that lends the function what its caller lent it gives a result that holds that borrow, and one that lends it a value of its own takes no type argument that holds a borrow for the result:

<!-- spec: declarations -->
```go
func lent<T, K>(x ref T, key func(ref T) K) K { return key(x) }

func last<T, K>(x T, key func(ref T) K) K { return key(ref x) }

func whole(s ref string) ref string { return s }

func length(s ref string) int { return len(s) }

func keys(s ref string) {
	print(lent(s, whole))
	print(last("a".Clone(), length))
	print(last("a".Clone(), whole)) // ERROR "last's K cannot hold ref string: it holds a borrow, which last may make of something that ends first"
}
```

A match on a type parameter is decided for each type argument a call gives it, and refuses one that holds a borrow at the call:

<!-- spec: declarations -->
```go
struct View { s ref string }

func kind<T>(x ref T) int {
	return match T {
		int => 1,
		_ => 2,
	}
}

func viewed(v ref View) int {
	return kind(v) // ERROR "kind's T cannot hold View: it holds a borrow, which kind matches on the type of"
}
```

## Drops

A value is *dropped* when its owner goes: what it owns is freed, and, for a type that implements `Drop`, its `Drop` method runs first. A value is dropped once, by its last owner; a value moved away is dropped by the owner it moved to, and a place a value moved out of is not dropped. Whether a value that may have moved on some path is still owned is known when the program runs, and a value is dropped only if it is.

- **A variable** is dropped where the block, loop body, clause or arm that declares it ends, on every path out of it, `break`, `continue` and `return`; a panic runs, on its way out, the `Drop` methods of what it leaves and drops its channel handles, but frees no other memory ([what a panic does](10-errors-and-panics.md#what-a-panic-does)); the variables of one block are dropped last declared first. A loop body's variables are dropped at the end of every pass.
- **A deferred call** runs when its function returns, after the variables declared after its `defer` statement are dropped and before those declared before it.
- **A value given over** by an assignment is dropped when the new value is stored, after the new value is made.
- **A temporary** is dropped when its statement ends.
- **A value given to the blank identifier**, `_ = v`, is dropped there.
- **The parts of a value** are dropped after its own `Drop` runs, a struct's fields in the order they are declared, a slice's and an array's elements in the order of their indexes.

<!-- spec: program -->
```go
package main

import "fmt"

struct Res impl Drop { name string }

func (r mut Res) Drop() { fmt.Println("drop", r.name) }

func named(n string) Res { return Res{name: n} }

func main() {
	a := named("a")
	defer fmt.Println("deferred")
	b := named("b")
	{
		c := named("c")
	}

	b = named("b2")
	d := named("d")
	_ = d
	fmt.Println("end")
}
```

This program prints `drop c`, `drop b`, `drop d`, `end`, `drop b2`, `deferred` and `drop a`, in that order.

A `Drop` is run by the language, once: a program does not call it, take it as a method value, defer it or reach it through a bound, `cannot call Drop by hand: it runs once, when r goes; to drop it now, write _ = r`.

<!-- spec: declarations -->
```go
struct Res impl Drop { n int }

func (r mut Res) Drop() {}

func early() {
	r := Res{n: 1}
	r.Drop() // ERROR "cannot call Drop by hand: it runs once, when r goes; to drop it now, write _ = r"
}
```

Because a value given to the blank identifier is dropped at once, a value made there whose `Drop` ends what it borrows, a lock's guard, is refused, `the blank name would drop this sync.Guard<int> at once`; a guard held by a variable may be given to it, which ends the borrow there.

<!-- spec: declarations -->
```go
import "sync"

func count(m ref sync.Mutex<int>) {
	_ = m.Lock() // ERROR "the blank name would drop this sync.Guard<int> at once"
	g := m.Lock()
	*g.Get() += 1
	_ = g
}
```

A value whose type has a `Drop` that may read what the value borrows uses that borrow when it is dropped, so what it borrows must outlive it: the message names the drop, `used when p is dropped`.

<!-- spec: declarations -->
```go
struct Peek impl Drop {
	src ref string
}

func (p mut Peek) Drop() { print(p.src) }

func dropReads() {
	s := "outer".Clone()
	p := Peek{src: ref s}
	{
		t := "inner".Clone()
		p.src = ref t // ERROR "cannot keep a borrow of t in p: t is dropped at the end of its block"
	}
}
```

## Types that implement Drop

A type that implements `Drop` declares `func (t mut T) Drop()`, and lists `Drop`, or a trait that requires it, among its implementations. Such a type:

- is a struct or an enum, or a type declared over one; a type declared over a number, a string or a slice is refused, `Handle cannot implement Drop: it is declared over int, and only a struct or an enum has a Drop`;
- has no zero value, and nor does a type with a part of it, so a declaration without a value, `make` with a length, a map read and `take` of one are refused ([Zero values](04-types.md#zero-values));
- is not Copy, and nor is a type with a part of it;
- keeps its parts until it goes: no field moves out of a value of it, through any path of fields, by a move, a return or an `if` that binds, `cannot move s.name out of s: S implements Drop`, and no pattern binds a variant's part by value out of one, `cannot bind n by value out of a value of E, which implements Drop`. `replace` and `take` leave a value in the place, a clone copies, and a match on a borrow lends.

<!-- spec: declarations -->
```go
type Handle int impl Drop // ERROR "Handle cannot implement Drop: it is declared over int, and only a struct or an enum has a Drop"

func (h mut Handle) Drop() {}

struct S impl Drop { name string }

func (s mut S) Drop() {}

enum E impl Drop { A(name string); B }

func (e mut E) Drop() {}

func field(s S) string {
	return s.name // ERROR "cannot move s.name out of s: S implements Drop"
}

func replaced(s mut S) string {
	return replace(mut s.name, "".Clone())
}

func variant(e E) string {
	return match e {
		A(n) => n, // ERROR "cannot bind n by value out of a value of E, which implements Drop"
		B => "".Clone(),
	}
}

struct Holder impl Copy { s S } // ERROR "Holder does not implement Copy: field s has type S, which is not Copy"

func declared(m map[string]S) {
	var s S // ERROR "cannot declare s without a value: S has no zero value"
	var h Holder // ERROR "cannot declare h without a value: Holder has no zero value"
	ss := make([]S, 2) // ERROR "make cannot fill a []S: S has no zero value"
	print(m["a"].name) // ERROR "cannot read m["a"]: S has no zero value for a key the map does not hold"
}
```

## Patterns and borrows

A pattern that binds out of an owned value binds by value and moves what it binds; a pattern on a borrow binds borrows of the same kind, `Copy` parts or not: `Full(p)` matched on a `s mut Slot` binds `p` as a `mut Point`. On a place reached through a borrow, a field of it matched, a binding copies a Copy part and borrows the rest as that borrow does, `ref` or `mut`. A `mut` binding through a read of a map lent `mut` is refused, `cannot bind mut through m["k"]`, since a key the map does not hold reads the zero value; `GetMut` lends the entry. A binding out of the option a call gives holds what the call lent: `if v := m.Get(k)` keeps `m` borrowed while `v` lives, `cannot assign to m["b"]: m is borrowed by v`.

<!-- spec: declarations -->
```go
struct Point { x int; y int }

enum Slot { Full(Point); Empty }

func moveIn(s mut Slot) {
	match s {
		Full(p) => p.x = 3,
		Empty => {},
	}
}

func entry(m mut map[string]Point) {
	match m["k"] { // ERROR "cannot bind mut through m["k"]: a key the map does not hold reads the zero value; use m.GetMut("k")"
		p => p.x = 1,
	}
}

enum Named { Has(string); No }

struct Box { named Named; at Point? }

func through(b mut Box) {
	match b.named {
		Has(s) => *s = "renamed".Clone(),
		No => {},
	}

	match b.at {
		Some(p) => {
			var q mut Point = p // ERROR "cannot use p (Point) as mut Point in declaration"
		},
		None => {},
	}
}

func held(m mut map[string]string) {
	if v := m.Get("a") {
		m["b"] = "b".Clone() // ERROR "cannot assign to m["b"]: m is borrowed by v"
		print(v)
	}
}
```

## Evaluation order

Moves and borrows take effect in the order the program evaluates its expressions ([Expressions](06-expressions.md)), and the compiler checks them in that order ([why](../design/16-ownership-on-a-lowered-form.md)):

- the operands of an operator are evaluated left to right; one that is a place and not Copy, `s` in `s + next(mut s)`, is read where it lies when the operator runs, so it is lent until then, `cannot borrow s as mut: s is borrowed as ref`, and a sum of several strings is one operator;
- in a call, the receiver is read, the arguments are evaluated left to right, each `mut` argument is lent in its place among them, and the receiver is lent last, after the arguments;
- in an assignment, the indexes and keys of its places are evaluated left to right, then its values left to right, then each store, where the rest of its place is reached; a value is made before it is stored, so `a, b = b, a` swaps;
- a compound assignment reads its place, evaluates its value, and reaches the place again to store; one whose place is reached through an index trait evaluates the key, then the value, then calls `IndexMut` once and reads and stores through it, so a key that is a borrow stays lent while the value is evaluated, `cannot borrow name as mut: name is borrowed as ref`;
- in an assignment through an index trait, `c[k] = v`, the key is evaluated with the place's other indexes, before the value, and `IndexMut` is called where the store is made;
- a `defer` evaluates its arguments where it is written;
- an index or a key is evaluated where it is written, so a value moved in it is moved for what follows.

A move or a borrow made earlier in this order is in force for what is evaluated later in the same statement.

<!-- spec: declarations -->
```go
struct B { n int; name string }

func growB(b mut B) int { return 1 }

func drained(v []string) string { return "" }

func take(s string) int { return 0 }

func again() {
	b := B{n: 0, name: "b".Clone()}
	r := mut b
	r.n += growB(mut b) // ERROR "cannot borrow b as mut: b is already borrowed as mut by r"
}

func drains(v []string) {
	r := mut v[0]
	*r += drained(v) // ERROR "cannot move v: v is borrowed by r"
}

func indexed(xs []int) {
	s := "a".Clone()
	n := xs[take(s)]
	print(len(s)) // ERROR "use of moved value s"
}
```
