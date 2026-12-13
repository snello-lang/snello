# 6. Borrows: `ref` and `mut`

The design is in `../design/04-borrows-ref-and-mut.md` and "The call-site rule" of `../design/05-standard-library.md`. Until the closure environment copies moved values, a closure that captures a local, even by moving it, counts as a borrow of it. The programs under `../../compiler/types/testdata/errors/` show each rule being broken, every message below is the one the compiler prints, and `compiler/internal/backendtest/testdata/closures.snello` shows closures that keep the rules.

Moving is the right thing when the callee keeps the value. Most functions do not keep it; they look at it, or change it, and give it back. For those, a value is **borrowed**: lent to the callee for the length of the call, with the owner unchanged. A borrow is written `ref T` to read or `mut T` to change.

## The three modes

| Parameter | Meaning | After the call, the caller… |
|---|---|---|
| `func f(v T)` | **Take.** Ownership moves into `f`. | cannot use `v` (moved), unless `T` is `Copy` |
| `func f(v ref T)` | **Look.** A shared, read-only borrow. | still owns `v`, unchanged |
| `func f(v mut T)` | **Change.** An exclusive, mutable borrow. | still owns `v`, possibly changed |

A signature says exactly one of these three things, and the compiler holds the callee to it. A function declared `ref` cannot change its argument; one declared by value cannot be called twice with the same argument.

The choice, in one line: **reading it, `ref`; changing it, `mut`; keeping it, sending it or consuming it, by value.** `Copy` types are passed by value everywhere, and for them the first mode is a plain copy.

## At the call site

```go
strings.Fields(ref job.text)          // lend the text for the call; ref is optional here
io.Copy(mut out, mut in)              // both lent mutably for the duration of the copy
x.Describe()                          // a receiver borrows itself: no keyword
```

Passing an owned value to a `ref` parameter borrows it with no keyword, as a receiver already does; writing `ref` makes the borrow visible and means the same thing. An owned pointer is lent as what it holds: `total(head)` with `head` a `*Node` fits a `ref Node` parameter. `mut` is always written when the argument is an owned value, because a visible mutation is worth a word. A borrow variable is passed on as itself, with no keyword, since its mode is already part of its type: `visit(n)` where `n` is a `ref Node`, `bump(a, b)` where both are `mut int`. Receivers follow the parameter they are: `func (t ref Tree) Path()` reads the tree, `func (t mut Tree) AddChild()` changes it, and `func (f File) Close()` takes it.

`mut` lends something that can change: a variable, a field, element, slice or `*p` of one, or a value made for the statement, a call's result such as the stream in `fmt.Fprintln(mut os.Stderr(), "x")` or a literal of a struct. A constant never changes, so `mut` of one is refused, whether it is named, `mut limit`, written as a literal, `mut 5`, or computed from constants, `mut (limit * 2)` or `mut int(limit)`; what the callee wrote would go to a copy and be lost. A method with a `mut` receiver called on a constant is refused for the same reason, and so is `mut s[0]` on a string, since the bytes of a string do not change. Copy the value into a variable and lend that:

```go
bump(mut limit)                       // ERROR "mut needs a place, a variable or a field, element or *p of one: limit is not one"
n := limit
bump(mut n)                           // fine: n is a variable
```

A borrow can also be bound to a local name, and then it lives from that line to its last use, on any path the function can take:

```go
n := ref t.nodes[id]                  // n is a borrow of one node, no copy
if !n.live { return }
visit(n)
```

Through a borrow, fields and methods are reached with a dot; no `*` is written. A method that takes its receiver by value takes the value the borrow reaches: a Copy value is copied, and the borrow stays yours; a value that is not Copy cannot leave the borrow, so the method needs a `ref` receiver, or a clone to take:

```go
func grow(s mut Square) int {
	before := s.Area() + s.Area()        // Square is Copy: each call reads a copy
	s.side += 1                           // and s still changes the square
	return before
}

func title(l mut Label) string {
	return l.Text()                       // ERROR "cannot move l out of a borrow"
}
```

Replacing the whole value behind a `mut` is the one place `*` appears: `*cur = Some(&Node{...})`, and for a `mut int` named `n`, `*n += 1`. Writing `n = 5`, `n += 1` or `n++` instead is an error, because assigning to a borrow variable rebinds it to another place, as in `cur = mut n.left`.

## The rules

The compiler enforces six rules. They are what make it possible to never write down how long a borrow lasts: every borrow has an obvious owner, and the compiler finds it.

1. **A borrow lives inside one function, from its creation to its last use.** A borrow passed to a callee ends when the callee returns. The compiler computes this; nothing is written.
2. **A borrow cannot be stored or sent.** Not in a field of an owned struct, not in a map or behind a pointer, not on a channel, not captured by `spawn`. A struct, a slice or a closure that holds a borrow is itself a borrow and obeys the same rules.
3. **A borrow ends with the call it was lent to, unless the signature says otherwise.** A borrow can be returned from one obvious source with nothing written: the receiver, for a `ref` or `mut` method, or the only borrowed parameter. For anything else, returned or stored, the parameter is marked `keep` ([below](#keep-a-borrow-used-after-the-call)).
4. **Any number of `ref`, or exactly one `mut`.** While a value is borrowed `mut`, nothing else may look at it, including its owner. While it is borrowed `ref`, any number of other `ref` borrows may exist, but nothing may change it, given a value alone or as one of several: `x, n = two()` while `r := ref x` is used is refused as `x = s` is, `cannot assign to x: x is borrowed by r`.
5. **A borrow passes on narrower or equal.** A `mut T` can be handed to a function wanting `ref T` or `mut T`; a `ref T` only as `ref T`. A borrow of a borrow is a borrow of its target: `ref r` of a `ref int` is a `ref int`, a copy of the borrow, and `ref m` of a `mut int` is a `ref int` too, so a function over borrowed items takes `func(x ref int) bool` whether the items are owned or lent; `mut` of a borrow is refused, since it would widen a `ref` or give two `mut` borrows of one value, and `mut m` of a `mut int` is `m`'s borrow lent on. A borrow of a value passes where a borrow of a type the value is assignable to is wanted: `ref ids` of an `IDs`, declared `type IDs []int`, is a `ref []int`, as `ids` passes for a `[]int`. A borrow of a field or element can be taken from a borrow of the whole, and a borrow variable may be reassigned to a borrow derived from itself. What a `ref` reaches is read only all the way down, a `mut` borrow held in a field it reaches among it: with `r ref K` and `K`'s `m` a `mut` borrow, `r.m.s = x` is refused, `cannot assign to r.m.s through a ref borrow`, and so are `(*r.m).Push(x)` and `grow(r.m)` for a `grow` that takes `mut`, `cannot borrow r.m as mut through a ref borrow`, generic or not, since every other reader of what `r` shares would see it change. A range over a slice of `mut` borrows reached through a `ref` gives each as a `ref`: `for x := range ref xs` reads what each points at. Over a slice the function owns or holds `mut`, `for x := range xs` gives each as a `mut` borrow and lends the slice `mut` for the loop, so nothing else may read it meanwhile: the slice still holds each `mut` borrow, and anything reading through it would see the change. A loop that binds only the index, `for i := range xs`, or pieces it only reads, lends the slice `ref`, so the body may read `xs[i]`. Writing `mut` does not widen a `ref`: `mut r` where `r` is a `ref`, and `mut xs[0:2]` where `xs` is a `ref []int`, are refused, while `mut xs[0:2]` of a slice the function owns, or holds `mut`, lends that piece for changing. The view `mut xs[0:2]` is the function's: it is given to a call, `sort(mut xs[0:2])`, kept in a variable, `v := mut xs[0:2]`, and walked, `v = mut v[1:]`, anywhere in the function while the view is used, and neither returned, alone or in a tuple or struct, nor stored in what the caller owns, `c.rest = mut c.rest[1:]`; to give a view back, return the bounds, or the slice it views.
6. **The owner outlives every borrow.** This follows from the others: a borrow never leaves the function that can see its owner, except by rule 3, where the signature tells the caller what it must keep in place.

Rule 6 reaches one value the others do not name: a temporary, a value no variable holds, such as the result of `s.Clone()` in `s.Clone().Trim()`. A temporary is dropped when its statement ends, so a borrow of it can be used inside the statement, `fmt.Println(s.Clone().Trim())`, ranged over, matched on, but not kept in a variable or returned:

```go
t := s.Clone().Trim()                 // ERROR "cannot keep a borrow of a temporary: s.Clone() is dropped when the statement ends"
```

Bind the clone first, `c := s.Clone(); t := c.Trim()`, and `t` borrows `c`, which lives to the end of the scope. A literal is not a temporary: `t := "  lit  ".Trim()` is fine, since the literal lives for the whole program, and neither is a string an `if` or a `match` chooses among literals, `t := id(if c { "a" } else { "b" })`, whose bytes are the literal's; a number one chooses is copied into the `if`'s value, which is a temporary. A temporary's fields and elements are places in it, read and lent where they are, `len(row().tags)`, `grow(mut row().tags)`, and dropped with it once; none is moved out of it (chapter 5). They die with it, and so does what a pointer the statement made points at, so a borrow of any of them is a borrow of the temporary, kept nowhere:

```go
n := boxed().name.Trim()              // ERROR "cannot keep a borrow of a temporary: boxed() is dropped when the statement ends"
var r ref Row = boxed()               // ERROR "cannot keep a borrow of a temporary: boxed() is dropped when the statement ends"
```

The second has no `ref` written, but a `ref Row` made from the `*Row` the call returns borrows it all the same. Bind the pointer first, `p := boxed()`, and borrow from `p`.

What a value holds is what it is made of, followed through every step that makes it. A tuple, a struct or a variant made of a borrow of a temporary holds that borrow, so `a, b := (ref mk(), 1)` may use `a` only within its statement, while `a, b := (p, 1)` gives `a` what `p` holds, kept as long as `p`'s owner lives. A call's result holds what the argument it borrows from holds, so a local passed where a borrow is wanted and returned through the call, `return at(x)`, is a borrow of the local, refused as `ref x` is. A borrow given where a borrow is wanted, or `ref x` written of a borrow variable, is `x`'s borrow passed on: `rr := ref x` holds what `x` holds, a copy of its borrow, and `x` may be given another value or dropped under it. The same goes for what a loop or a pattern binds through a borrow: `for _, x := range mk().Split(",")` and `match ref Pair(mk(), "lit")` give bindings that point into the value `mk()` made, usable inside the statement and kept nowhere, while `for _, x := range p.Split(",") { return x }` returns what `p` lends.

Rule 4 is the one you will meet first. A method with a `mut` receiver creates a `mut` borrow, so a `ref` held across the call is a conflict:

```go
xs := []int{1, 2}
r := ref xs
xs.Push(3)                            // ERROR "cannot borrow xs as mut: xs is borrowed as ref"
fmt.Println(r)
```

Move the `Println` before the `Push`, or the `Push` before the `ref`, and it compiles: the borrow `r` ends at its last use. The message names both ends, where `r` was created and the use that keeps it alive: `xs is borrowed as ref by r at 16:5, used at 18:17`. Arguments are evaluated before the receiver is borrowed, so `xs.Push(len(xs))` and `xs.Insert(xs.Pop() ?? 0, 2)` are fine: the borrow each argument takes is over before `Push` takes its `mut`. The same rule is why a slice cannot be grown while a borrow of an element is live, why a map cannot be changed while it is being ranged, and why an iterator cannot be invalidated: each of those is a write during a read, and the compiler rejects it.

A value chosen at run time borrows from every place it may come from: `x := if c { ref s } else { ref z }` holds both `s` and `z`, as `match` does over its arms and `o ?? ref z` over both sides, so neither may change while `x` is used, and `return if c { s } else { ref z }` is refused when `z` is a local.

A borrow a call returns stays lent while it is passed along. In `fmt.Println(m.Get("a"), m.Remove("b"))` the first argument still points into `m` when `Remove` would change it, which could move the very entry being printed, so the call is refused: `cannot borrow m as mut: m is borrowed as ref at 4:14`. Print the borrow in a statement of its own, or turn it into text first, `fmt.Println(fmt.Sprint(m.Get("a")), m.Remove("b"))`. A borrow read into a value before the call takes its `mut` is over, so `m.Insert("b", *(m.Get("a") ?? ref 0) + 1)` is fine.

While a value is lent `mut`, the owner may not even read it: `a := mut n; fmt.Println(n); *a += 1` is `cannot use n: n is borrowed as mut by a`.

## How long a borrow lives

A borrow lives while some path the function can take still reaches a use of it. The compiler follows the paths, not the order of the lines: the arms of an `if` and a `match`, the right side of `&&` and `||`, a loop going round, a `break`, a `continue`, a `return` and a `?` that returns, each of which drops what its open blocks declare. Nothing about it is written. This section is what that means in practice; every rule here refuses a program that could read freed or changed memory.

### Branches

An access on one arm of an `if` collides only with the borrows live on that arm, so a write in one arm and a read in the other are fine:

```go
r := ref s
if full {
    s = "b".Clone()                   // fine: no path reaches the read after the write
} else {
    fmt.Println(*r)
}
```

### Loops

A loop's next pass reaches what its body read before, so a borrow created before a loop and used anywhere inside it is live for the whole loop: `used in the next pass of the loop at 12:9`. A `break` leaves the loop for good: a loop that moves the collection it ranges over and then breaks is fine, since no pass comes round to read it. A range loop's variables are each pass's own, and one that is a borrow of an element keeps the collection lent while it is used.

### Blocks

A local dies at the end of the block that declares it: the closing brace of a block, a loop's body on every pass, an `if` or a `match` arm, or where a `break` or `continue` leaves it. A borrow of it may be kept in a variable declared outside the block, but not used after the block ends:

```go
s := "outer".Clone()
r := ref s
{
    t := "inner".Clone()
    r = ref t                         // ERROR "cannot keep a borrow of t in r: t is dropped at the end of its block at 6:1, used at 7:14"
}
fmt.Println(*r)
```

The message names where `t` is dropped and the use that would read it. Give `r` another borrow before that use, `r = ref s`, and the program is fine. A value is made before it is stored, so what it reads it keeps: `r = pick(r)`, `r = r` and `a, b = b, a` leave each place holding what its value held, and `r := r` in an inner block holds what the outer `r` holds, so none of them hides `t` from the check. A tuple holds the borrow a part makes: `(mut j, 1)` is a `(mut int, int)`, as a name given `mut j` is a `mut int`, and passed to a call it lends `j` once, for the call, as a struct's literal does, `Counter{count: mut j}`. The values of a statement of several, `var`, `:=` or `=`, are checked as a call's arguments are, left to right, each with what the ones before it lend and move in force: `r, x := ref s, take(s)` is refused as `two(ref s, take(s))` is, since `take` would free what `r` borrows, and `a, c := s, fmt.Sprint(s)` as a use of the moved `s`. A place given where a borrow is wanted is lent, as an argument is: `var r, q ref []int = xs, grow(mut xs)` is refused, since `grow` would change `xs` under `r`. What the values lend stays lent until the statement ends, past its stores, so a place a value borrows keeps its value: `a, r = next, ref a` is refused, since `r` would borrow the `a` the statement replaces. In a loop the same holds pass by pass: a borrow of the body's variable may be used later in the same pass, but not read by the next pass before it is given another borrow, `t is dropped at the end of its block at 22:5, used in the next pass of the loop at 19:22`.

A block's value may not borrow what the block declares, since the block's locals are gone by the time the value is taken: `x := if full { t := "inner".Clone(); ref t } else { ref s }` is `cannot keep a borrow of t: t is dropped at the end of its block`, and so is a literal or a variant that holds such a borrow, `Holder{src: ref t}`. A value that borrows from outside the block, or an arm's binding that borrows the matched value, is carried out whole: `x := match m.Get(k) { Some(v) => v, None => return }` keeps `m` lent while `x` is used.

### Fields and borrows of borrows

A struct holds what is stored in its fields: `l.text = ref t` makes `l` hold `t`, and `l` cannot be used after `t`'s block, whichever field is read, until `l.text` is given another borrow. A store through a `mut` borrow is a store into what it points to: with `m := mut l`, `m.text = ref t` makes `l` hold `t`. It goes on through every borrow on its way, wherever the borrow is held: with `k := Pair{m: mut l}`, `k.m.text = ref t` makes `l` hold `t` too, and so does `bag.items[0].text = ref t` when the items are `mut` borrows of lines and the first is `mut l`. A store through a borrow adds to what the place holds and lets go of nothing: after `m.text = ref u`, `l` holds `t` and `u` both, until `l` itself, or `l.text`, is given a new value by name. `Push`, `Insert`, `Extend` and `Copy` through a `mut` borrow of a slice reach the slice the same way: `n.r.items.Push(ref u)` with `n.r` a `mut` borrow of `names` makes `names` hold `u`, and `names` is not used past it, `cannot keep a borrow of u in names: u is dropped at the end of its block`.

A struct with borrows in two fields holds them as one: what you read out of either field holds what both hold. A function the struct is lent to may put one where the other was, a lexer pointing its token at a piece of its source with `l.tok = l.src[a:b]`, and nothing in a signature says which field ended up with what. So `kept := pair.first` cannot be used after what `pair.second` borrows is gone, and giving one field another borrow does not let go of the first; give the variable a whole new value for that.

A `mut` borrow in the struct ties what it points at to the struct. A sink that holds a source and a `mut` slice to push into is fine to write, `s.out.Push(s.source)`, and the compiler accounts for it where the sink is built:

```go
words := []ref string{}
{
    text := "text".Clone()
    sink := Sink{source: ref text, out: mut words} // ERROR "cannot keep a borrow of text in words: text is dropped at the end of its block"
    sink.step()
}
fmt.Println(len(words))
```

From the line that builds `sink`, `words` holds what `sink` holds, whether or not `step` is ever called. Declare `text` where `words` is declared and the program compiles. A value with one borrowed part, a slice of views or a struct with one `ref` field, is unchanged: it holds what that part holds, and giving the part another borrow lets go of the first.

A borrow read out of another, `q := r`, or out of a field, `q := l.text`, holds what that one held when it was read, and `r` may then point elsewhere without freeing it. A `mut` borrow read through another, `m := cur ?? return`, keeps that one lent while it lives: `cannot use cur: cur is borrowed as mut by m`.

### Closures

A closure borrows what it captures where it is made, and calling it is a use of what it borrows. Only a closure that runs once where it is written, called there, deferred or spawned, may move what it captures, and it moves it there; one held in a variable or passed to a call may run again, so a move in its body is refused, `cannot move s out of a closure, which may run more than once`, and it clones what it consumes instead. A closure that borrows is used where it is made: bound with `:=`, called, or passed to a call. It cannot be chosen by `if` or `match`, come out of a block, be assigned with `=` or be copied to another variable, since what it borrows would have to be followed from value to value: `a closure that borrows cannot be chosen by if or match, or come out of a block: it is used where it is made, bound with :=, called, or passed to a call`. Choose inside the closure instead, or give each closure its own name. A closure that borrows nothing may go anywhere.

A closure that captures a borrow variable reads the variable when it is called, so the variable may not point elsewhere meanwhile: `cannot assign to r: r is borrowed by g`. It reads what the variable views too, so it cannot also change the place viewed: `t := s.Trim(); g := func() { s = u; print(t) }` is `cannot borrow s as mut: s is borrowed as ref by t`, since the write would free what `t` sees; read the view first, or clone it. A closure may not store a borrow in a variable declared outside it, since what the closure borrows lives only while it is called: `cannot store a borrow in r from inside a closure: r is declared outside it, and what the closure borrows ends with each call`. Return the value from the closure, and assign it where the variable is declared.

### A `mut` parameter is the caller's

A function may change what a `mut` parameter holds, but not store in it a borrow of another parameter: the caller could not see that the one now borrows the other, and would free it while the first still points at it. Where that is what the function is for, say so with `keep` ([below](#keep-a-borrow-used-after-the-call)).

```go
func rename(l mut Label, name ref string) {
    l.text = name                     // ERROR "cannot store a borrow of name in l: l is the caller's, and the signature does not say that it may hold name: write keep name"
}
```

The compiler follows the store however it is written: through a copy of the parameter, `m := l; m.text = name`, inside a literal, `l.inner = Inner{src: name}`, or through a `mut` borrow held in a field of a parameter taken by value. Storing what the parameter held already, `l.text = l.title`, is fine. Write `keep name ref string`, or take the value by value and own it.

A value may borrow its own data, and then stays where it is and keeps that data while the borrow is used; the caller's value may not be made to, through a method, since the caller would not know.

```go
v.r = ref v.own                       // fine, while v stays where it is
w := v                                // ERROR "cannot move v: v.own is borrowed by v", when v.r or w.r is read after

func (v mut V) pointAtOwn() {
    v.r = ref v.own                   // ERROR "cannot store a borrow of v.own in v: v is the caller's, which may change or free v.own while the borrow is kept"
}
```

Keep an index instead, or keep the borrow in a value of its own beside the owner.

### Deferred calls

A deferred call runs when the function returns or panics, after every other use, and before the variables it borrows are dropped, which are declared before it. It borrows only whole variables and their fields: its receiver, an argument, or what a deferred closure captures. One that holds no borrow is reached only when the call runs, so it may be read and changed before then, but not moved away or dropped:

```go
t := Tally{n: 1, name: "t".Clone()}
defer t.Add(5)                        // fine: t is reached when the function returns
t.Add(1)
consume(t)                               // ERROR "cannot move t: t is borrowed by the deferred call"
```

A field of such a variable, or of what a borrow variable points at, is reached the same way, so `defer s.log.lines.Push("closed".Clone())` adds the line after everything the function pushed, and `defer show(ref s.log.name)` shows the name the function left. Until the call runs the field may be read and given a new value, and neither it nor its variable may be moved. An element is not reached so, `defer show(ref xs[0])` being refused, since the slice may grow before the call runs, and neither is a field through a pointer or a borrow; defer a closure that makes the call instead.

The variables declared after a `defer` are dropped before that call runs, the last declared first, as their blocks would drop them. So a deferred call cannot see a borrow of one of them: `defer show(r)`, then `r.inner = mut later` with `later` declared after the `defer`, is refused, `cannot keep a borrow of later in the deferred call: later is dropped at the end of its block`. Declare `later` before the `defer`.

A borrow variable, the receiver of `defer s.cleanup()` in a method on `s mut Server`, is read by the call when it runs, so it may not be pointed elsewhere before then, and what it points to is held as it would be by the variable: the place it views cannot be given a new value before the call runs, since that would free what the view sees, `t := s.Trim(); defer show(t); s = u` being `cannot assign to s: s is borrowed by the deferred call`; `defer show(ref s)` reads `s` as it is when it runs, and `s` may change. A deferred print or built-in, `defer fmt.Println(s)`, `defer print(s)`, saves its arguments when the `defer` runs, a view of each, so what it sees is held until the call does: `s = u` after it is `cannot assign to s: s is borrowed by the deferred call`, while a `Copy` value, an `int`, is saved whole and may change. A part of a value the statement makes, `defer fmt.Println(of("d").a)`, has nothing to view by then, as the `defer` drops the value it made: `a deferred call reads what it prints when it runs, after the defer statement drops of(...): keep of(...) in a variable first, and print from it`; a value made whole, `defer fmt.Println(of("d"))`, is the call's own and is printed as it is. Anything else may move or die before the call runs, and is refused where the call is deferred: an element, `defer show(ref xs[0])`; what a borrow points to; a value that holds a borrow; a closure that borrows, called or passed: `a deferred call borrows only a whole variable or a field of one, one that is a borrow or holds none: ref xs[0] is not one`. A local of an inner block is dropped when the block ends, before the call runs: `{ t := "inner".Clone(); defer show(ref t) }` is `cannot keep a borrow of t in the deferred call: t is dropped at the end of its block, and the deferred call runs when the function returns`. Take the value whole, or make the call before the function returns.

### `Drop`

A type with a `Drop` may read what it borrows when it is dropped, so what it borrows must outlive it. Variables are dropped last declared first, so a value declared after the one that borrows it is dropped first:

```go
p := Peek{src: ref s}
{
    t := "inner".Clone()
    p.src = ref t                     // ERROR "cannot keep a borrow of t in p: t is dropped at the end of its block at 5:1, used when p is dropped at 6:1, by its Drop"
}
```

Replacing such a value, `p = Peek{...}`, runs the old one's `Drop` there, which is a use too. A type without a `Drop` anywhere in it borrows only until its last use, like any other.

## Walking a structure

Rule 5 is what makes pointer-chasing code possible. A borrow variable can be re-pointed at a borrow reached through itself, so a `mut` walk down a chain of `*Node?` slots is one loop:

```go
func (t mut Tree) Insert(k int, v string) {
    cur := mut t.root
    for {
        n := cur ?? { *cur = Some(&Node{key: k, val: v, left: None, right: None}); return }
        if k < n.key {
            cur = mut n.left
        } else if k > n.key {
            cur = mut n.right
        } else {
            n.val = v
            return
        }
    }
}
```

Each `cur = mut n.left` ends the old borrow and starts one derived from it, with the same owner behind it. The type of `cur` is `mut (*Node?)`, a mutable borrow of an optional pointer. The same shape with `ref` is `Get`.

Two `mut` borrows into one slice at the same time are rejected, because the compiler cannot prove `i` and `j` differ:

```go
a := mut xs[i]
b := mut xs[j]                        // ERROR "cannot borrow xs[j] as mut: xs is already borrowed as mut"
```

The idiom is to copy the needed values out first, then write. `Remove` in the core tree clones a child list before recursing for exactly this reason. Two `mut` borrows of different fields of one struct are fine; the fields are known to be distinct.

## Matching through a borrow

A `match`, an `if` binding and `??` bind what is inside the value they look at, and the binding keeps the borrow of the value. On a borrow variable the bindings are borrows of the same kind: through `s mut Slot`, `Full(p)` makes `p` a `mut Point`, and `p.Shift(1, 1)` changes the point in the slot. On a place reached through a borrow, `t.nodes[id].parent` inside a method on `t mut Tree`, a binding copies what `:=` would copy and borrows the rest: `if parent := t.nodes[id].parent` makes `parent` a plain `NodeID`, free to index `t.nodes` again, while `if n := t.nodes[id].next` makes `n` a `mut *Node` that keeps `t.nodes` lent. To change a `Copy` payload in place, write the borrow out, as a call does: `match mut xs[0] { Full(n) => *n += 1, Vacant => {} }`. An option a call returns lends what the call lent: `if v := a.Get(i)` keeps `a` lent for as long as `v` is used, exactly as `v := a.Get(i).Expect("there")` does, so removing from `a` inside the body is refused while `v` is still to be read. A function's result lends the argument passed to its one borrowed parameter, wherever that parameter stands: `if v := pick(0, ref m)` keeps `m` lent, as a method's result keeps its receiver. The `else` branch and the `None` arm hold nothing, since the binding is not in scope there.

A `mut` binding through a map read is refused, because `m[k]` for a key the map does not hold reads the zero value and a write to it would go nowhere: `cannot bind mut through m[k]: a key the map does not hold reads the zero value; use m.GetMut(k)`.

`Expect`, `Unwrap` and `UnwrapOr` take the optional or `Result` they open, as `Close` takes a file, so `o.Expect("present")` moves `o` unless its type is `Copy`.

## Returning a borrow

A method may return a borrow into its receiver, and the result lives as long as the receiver borrow does:

```go
func (s ref Stack) Peek() ref string? {
    n := s.head ?? return None
    return Some(ref n.value)
}
```

A function may do the same with its only borrowed parameter: `func Trim(s ref string) ref string`. With two borrowed parameters the caller would not know which one the result is of, so the signature must say it:

```go
func Longest(a ref string, b ref string) ref string {    // ERROR "Longest returns a borrow but has two borrowed parameters"
```

## `keep`: a borrow used after the call

**`keep` before a parameter says that what is lent there may still be used after the call returns.** With it, a function may return what it was lent, or store it in another argument or in its receiver:

```go
func longest(keep a, b ref string) ref string {
    return if len(a) > len(b) { a } else { b }
}

func add(words mut []ref string, keep name ref string) {
    words.Push(name)
}

func (l mut Lexer) Reset(keep text ref string) {
    l.src = text
}
```

Most functions need no `keep`. Write the function without it; where it is needed, the compiler refuses the line that needs it and says what to write.

| The function | `keep`? |
|---|---|
| reads or changes what it is given, and gives back a number, an owned value, or nothing | no |
| returns a borrow of its receiver, or of its only borrowed parameter | no |
| stores a clone, `words.Push(name.Clone())` | no |
| stores what it was lent in another argument, or in its receiver | yes, on what is stored |
| returns a borrow that may come from one of several arguments | yes, on each it may come from |

A caller writes nothing. It is held to what the signature says: what it lent stays in place while the result, or the argument that may hold it, is still used.

```go
words := []ref string{}
name := "Ada".Clone()
add(mut words, ref name)
name = "Bob".Clone()                  // ERROR "cannot assign to name: name is borrowed by words"
fmt.Println(len(words))
```

**`keep` makes nothing live longer.** It copies nothing and costs nothing when the program runs. It lets the compiler check that the value is still there.

- **Mark only what is kept.** `func find(keep words mut []string, word ref string) ref string` returns a borrow of `words`, so `word` may go as soon as the call returns.
- **A receiver may be marked too.** A method that takes a small value that holds a borrow gives it back with `func (keep v View) Text() ref string`.
- **Names that share a type share the mark**: `keep a, b ref string` marks both.
- **A trait says it for its types.** A method may keep less than its trait's does, never more, since a call through the trait goes by the trait. A function that keeps an argument is given only where the function type says `keep` too, `func(mut []ref string, keep ref string)`.
- **A shared type parameter already says it.** `func put<T>(xs mut []T, x T)` needs no `keep`: both sides are `T`, so `xs` may hold `x`. So `longest` above may be given to `Reduce`, which takes a `func(T, T) T`.
- **It is for borrows.** On an `int` or an owned `string`, or where the function has nowhere to keep it, it is refused.
- **Where two arguments could hold it**, the caller counts it held by both.

## Structs and closures that hold a borrow

A struct with a `ref` or `mut` field is itself a borrow. It can be built and used inside a function and dropped before the function returns, which is exactly what a lexer needs:

```go
struct Lexer {
    src ref string          // the Lexer is therefore a borrow
    pos int
}

func Parse(src ref string) Result<Expr, ParseError> {
    p := Parser{lex: Lexer{src: src, pos: 0}, cur: EOF}
    ...
}
```

It is returned only as a borrow is, tied to what the signature says, so `NewLexer(src ref string) Lexer` is fine and `text.Fields()` can return a slice of views that borrows `text`. It cannot be stored behind a pointer, or sent: `a pointer cannot hold Lexer: it holds a borrow`, reported where the type is written, as `a channel cannot carry a borrow` is; a slice or a map of lexers is a borrow as each lexer is (below). It may be a type argument, and the instance holds its borrow under the same rules: an iterator over a deque is one, and so is every adapter over it (chapter 31). A closure that reads a local that is not `Copy`, or assigns a local, captures it by borrow and is a borrow in the same way: it may be passed to a call, bound to a variable and called, but not stored in a field, slice or map or behind a pointer, sent, spawned or returned. A `Copy` value the closure only reads is copied in when the closure is made, so the closure holds no borrow and may go anywhere; a function value is never copied in, since what it borrows is known by the variable holding it, not by its type, so a closure calling another closure borrows it: `adder(10)` returns `func(x int) int { return x + offset }`, and `snap := func() int { return n }` keeps the `n` of that moment, whatever is assigned to `n` after. One that captures nothing may go anywhere too; one that moves what it captures owns it, and will be allowed everywhere once the compiler copies moved values into the closure. A `counter()` that returns a closure incrementing a local is rejected, because the closure assigns the local, which dies when `counter` returns; the state goes into a struct with a method instead. A variable bound to a closure holds its borrows, so `g := func() { xs.Push(1) }` keeps `xs` lent `mut` until the last use of `g`.

### Passing a closure to a function

A closure that borrows may be passed to a function that calls it while it runs, as `SortBy` does:

```go
bias := "ab".Clone()
xs.SortBy(func(a ref int, b ref int) bool { return *a + bias.Len() < *b }) // fine: SortBy only calls it
```

It may not be passed to a function that keeps it, one whose body stores it somewhere that outlives the call:

```go
struct Keeper { f func() string }

func store(k mut Keeper, f func() string) { k.f = f }

func main() {
    k := Keeper{f: func() string { return "".Clone() }}
    {
        s := "hello".Clone()
        r := ref s
        store(mut k, func() string { return (*r).Clone() }) // ERROR "closure captures r by borrow and cannot be passed to store, which keeps f: assigned to k.f at 3:45; pass a closure that borrows nothing, or give it what it needs by value"
    }
    fmt.Println(k.f())                                       // would read s, dropped at the brace
}
```

Nothing in `store`'s signature says it keeps `f`: the compiler reads it from the body. A function keeps a parameter of a function type, or of a type parameter's type, when it stores it in a field, an element, a map or a variant, or behind a pointer with `&`, returns it, sends it, spawns it, gives it to another variable, or passes it to a function that keeps it, in its own body or in a closure written inside it; calling it keeps nothing. Giving the parameter to another variable counts as keeping it, however the variable is then used, so a wrapper that aliases its callback, `g := f; g()`, keeps it; call the parameter directly instead. The message names the line that keeps it. A closure that borrows nothing, or captures only by copy, may be kept. Since a call through a function value cannot see which body it reaches, a function that keeps a parameter can only be called by name, not used as a value, and a closure cannot keep its own parameter; a type's method may keep no more than its trait's declaration of it.

## Slices of borrows

A slice may hold borrows. `[]ref string` is a slice of views, each a pointer and a length into a string something else owns: it is what `Fields` and `Split` return, and a type a program writes for itself. A tokenizer that hands back views of its input copies no token:

```go
func words(s ref string) []ref string {
    out := []ref string{}
    for _, w := range s.Fields() {
        out.Push(w)
    }

    return out
}

line := "to be or not".Clone()
ws := words(ref line)
fmt.Println(len(ws), *ws[0], *ws[3])  // 4 to not
```

The slice owns its elements, the borrows, and not what they borrow, so it is a borrow itself: **a slice of borrows borrows every owner its elements borrow**, each until the slice is last used. Nothing says so in the source: no lifetime is written, on the slice, on a struct that holds one or on a function that returns one. The compiler follows each store, and refuses what would leave a view of something that is gone or changed:

```go
views := []ref string{ref one}
{
    two := "two".Clone()
    views.Push(ref two)               // ERROR "cannot keep a borrow of two in views: two is dropped at the end of its block"
}
fmt.Println(views)
```

```go
views := []ref string{ref one}
views.Push(ref two)
two = "three".Clone()                 // ERROR "cannot assign to two: two is borrowed by views"
fmt.Println(views)
```

What follows from that one sentence:

- **Every store adds.** A literal's elements, `Push`, `Insert`, `Extend`, `Copy` and `xs[i] = r` each add what they store to what the slice holds, into the slice, into a slice that is an element of another, `lines[0].Push(w)`, or through a `mut` borrow of it. None takes anything away, since the compiler does not tell one element from another: after `xs[0] = ref b` the slice holds `b` and still what it held. Only giving the variable a new value lets go, `xs = []ref string{}`. `Clear`, `Pop`, `Truncate` and `Remove` do not, so a buffer of views filled again on each pass of a loop is a new slice each pass.
- **An element read out is a view of its owner, not of the slice.** `w := views[0]` copies a pointer and a length, so `views` may be pushed to, sorted or given a new value while `w` is used; `First`, `Last`, `Pop`, `Remove` and a range give the same, and `views.Clone()` is a second slice of the same views. A view of the slice, `views[0:1]`, points into the slice's own elements and keeps it lent: `cannot borrow views as mut: views is borrowed as ref by head`.
- **It ranges as any slice.** `for i := range views` gives the indexes, `for _, w := range views` each view, `for i, w := range views` both. The loop lends the slice and consumes nothing: over a slice of slices of views, `for _, ws := range lines`, each `ws` is a `ref` of the inner slice, which `lines` still has after the loop.
- **It is a borrow in every other way.** It is returned as a borrow is, as `words` above is tied to `s`; a struct with a field of it holds a borrow, and may hold a slice of itself beside one, a tree of views, `struct Node { kids []Node; tok ref string }`; it goes into no channel or pointer and to no spawned task. A closure stores no borrow in a slice declared outside it, by `Push` as by an assignment, `cannot store a borrow in words from inside a closure: words is declared outside it`. `Push`, `Insert`, `Extend` and `Copy` are called on a slice of borrows and never used as values, `cannot use Push as a value: it keeps a borrow in its receiver`. What `take` and `replace` give holds what the slice held, wherever the value goes. Through a `mut` borrow of the slice it is the same: `last := words.Pop() ?? return` with `words mut []ref string` holds what the caller's slice held and not the slice, so `words.Insert(0, last)` puts it back.
- **Lent to a function**, `ref []ref string` reads it. Lent `mut`, the function may sort it, swap its elements and push what it already holds, but stores in it no borrow of another parameter, nor an element read out of another parameter's slice, `into.Push(from[0])`, unless that one is marked `keep`: `cannot store a borrow of word in views: views is the caller's, and the signature does not say that it may hold word: write keep word`. Return the slice instead, as `words` does, or write the function generically, `func put<T>(xs mut []T, x T)`, whose shared `T` says that `x` goes into `xs`.

A slice of `mut` borrows, `[]mut T`, is a batch of places to change. A place is in it once, `cannot borrow count as mut: count is already borrowed as mut`, and the places stay lent `mut` while the slice is used:

```go
first, second := Count{n: 1}, Count{n: 2}
counts := []mut Count{mut first}
counts.Push(mut second)
counts[0].n = 10
for _, c := range counts {
    c.n += 1
}

fmt.Println(first.n, second.n)        // 11 3
```

A range over it gives each element as a `mut` borrow and lends the slice `mut` for the loop; reached through a `ref`, `for _, c := range ref counts`, the elements come as `ref`s, since nothing is changed through a `ref`.

An array holds borrows the same way, `[2]ref string{ref a, ref b}` and `[2]mut Count{mut first, mut second}`. A borrow has no zero value, so an array of borrows is declared with its elements, `cannot declare pair without a value: [2]ref string has no zero value`, and `make` fills no slice of them: write `make([]ref string, 0, n)` and `Push`.

A view costs two words whatever it views. `examples/tokens` is a tokenizer written this way, and `compiler/internal/backendtest/testdata/slices-of-borrows.snello` runs every form above.

## Maps of borrows

A map may hold borrows too, as keys, as values or both. Counting the words of a text copies none of them, and an index over a slice of users holds the users, not copies of them:

```go
func count(text ref string) map[ref string]int {
    counts := map[ref string]int{}
    for _, word := range text.Split(" ") {
        counts[word] += 1
    }

    return counts
}

byName := map[string]ref User{}
for _, user := range ref users {
    byName[user.name.Clone()] = user
}

if user := byName.Get("Bob") {
    fmt.Println(user.city)
}
```

It is the slice's sentence again: **a map of borrows borrows every owner its keys and its values borrow**, each until the map is last used, and nothing says so in the source.

```go
counts := map[ref string]int{}
{
    word := "gone".Clone()
    counts[ref word] = 1              // ERROR "cannot keep a borrow of word in counts: word is dropped at the end of its block"
}
fmt.Println(counts)
```

What follows for a map:

- **Making an entry keeps its key.** `m[k] = v`, `m[k] += v`, `m[k].Push(x)`, `mut m[k]`, `Insert`, `GetOrInsert` and a literal all do. **Looking one up does not:** `Get`, `Contains`, `Remove` and a read of `m[k]` take a key that may go right after, so `counts.Get(ref typed)` asks with a word that lives no longer than the question.
- **A key is a `ref`, never a `mut`.** It compares and hashes as what it borrows, and nothing can change that while the map is used, which is what a hash table needs of its keys. A `(ref string, int)` and a struct with `ref` fields that lists `Eq` and `Hash` are keys too, and a `set.Set<ref string>` is a set of borrows.
- **What you read out borrows the owner, not the map**, as a slice's element does: the map may be changed while `user` above is used.
- **The loop lends it.** `for name, user := range byName` consumes nothing: `user` is the borrow the map holds, and `name`, which the map owns, comes as a `ref string`.
- **A borrow has no zero value**, so a value that is one is read with `Get`, not `byName[name]`: `cannot read byName[name]: ref User has no zero value for a key the map does not hold`.
- **`Retain`'s predicate takes the borrow itself**, `byName.Retain(func(name ref string, user ref User) bool { return user.city == "Rome" })`.

Own the keys instead, `map[string]int`, when the map outlives the text; `compiler/internal/backendtest/testdata/maps-of-borrows.snello` runs every form above.

## What cannot be written

| Not expressible | Idiom instead |
|---|---|
| An owned value holding a borrow: `*Lexer`, `chan ref T`, a stored callback that captures a local | A slice or a map of borrows, an iterator (a borrow-holding struct), indexes, or own the data |
| A closure that returns a borrow of what it captured, `func() ref string { return ref w }` | Pass it as an argument, or write the code in place |
| A closure that stores a borrow in a variable outside it | A loop, or return the borrow and store it outside |
| A trait value of a type that holds a borrow, `show(View{s: ref s})` | A bound, `func show<N: Namer>(n ref N)` |
| A deferred call on an element, `defer show(ref xs[0])`, or on a field through a pointer | `defer func() { show(ref xs[0]) }()` |
| Two elements of one slice at once, `add(mut xs[0], ref xs[1])` | Copy one out first |
| A method called while a field of its receiver is lent | Change the field in place, or a function of the fields it needs |
| A self-referential struct | An arena with indexes (chapter 13) |
| Lending a local to a spawned task | Move it in, or share it through `sync.Arc` (chapter 10) |

## What the compiler reports

A refusal is shown beside the program, each place marked: where the borrow was made, what may not be done while it is used, and the use that keeps it alive.

```
main.snello:7:2: cannot assign to name: name is borrowed by words

  6 | words.Push(ref name)
    | ---------- borrowed here
  7 | name = "Bob".Clone()
    | ^^^^ changed here
  8 | print(len(words))
    |           ----- still used here
```

An editor that shows no other place than the error's own is sent one line that names them, `by words at 6:2, used at 8:12`. The messages, and the program that shows each:

| Message | Program |
|---|---|
| `cannot borrow xs as mut: xs is borrowed as ref` | `mut-while-ref` |
| `cannot borrow n as mut: n is already borrowed as mut` | `two-mut`, `two-slots` |
| `cannot borrow n as ref: n is already borrowed as mut`, `cannot use n: n is borrowed as mut` | `TestBorrows` in `compiler/types/borrow_test.go` |
| `cannot assign to s: s is borrowed`, `cannot move s: s is borrowed` | `assign-while-borrowed`, `move-while-borrowed` |
| `cannot use xs (ref []int) as mut []int` | `ref-as-mut` |
| `cannot assign to n.value through a ref borrow` | `assign-through-ref` |
| `cannot borrow t.nodes as mut through a ref receiver` | `mut-through-ref-receiver` |
| `cannot borrow h.m as mut through a ref borrow` | `mut-through-ref-argument` |
| `cannot keep a borrow of u in names: u is dropped at the end of its block`, for a `Push` through a `mut` borrow of `names` | `push-through-borrow` |
| `cannot borrow s as mut: s is borrowed as ref`, `cannot move s: s is borrowed`, for an operand or an argument a later one changes or takes, `s + next(mut s)`, `fmt.Println(s, taken(s))` | `operand-changed` |
| `cannot borrow i as mut: i.xs is borrowed as ref at 18:9, and the function returns it`, for a deferred call | `defer-changes-returned` |
| `applied's U cannot hold ref string: it holds a borrow, which applied may make of something that ends first`, for what a function given to a generic one makes of a value of its own | `made-of-local` |
| `cannot use Put as a value: it may keep what v borrows in what it is given mut, and a call through a value keeps nothing` | `method-value-keeps` |
| `...; the function is too long to follow each of its paths: move a part of it into another`, after a refusal the paths of a shorter function might have shown to be none | `TestRegionPrecision` in `compiler/types/regionsolve_test.go` |
| `cannot keep a borrow of two in words: two is dropped at the end of its block`, `cannot assign to two: two is borrowed by words`, for a slice of borrows | `slice-of-borrows-outlives`, `slice-of-borrows-owner-changed` |
| `cannot borrow words as mut: words is borrowed as ref by head`, for a view of a slice of borrows | `slice-of-borrows-view` |
| `cannot store a borrow of word in words: words is the caller's, and the signature does not say that it may hold word: write keep word` | `slice-of-borrows-into-caller` |
| `cannot return a borrow of local local`, `cannot spawn with words: ref string is a borrow`, for a slice of borrows | `slice-of-borrows-returned`, `slice-of-borrows-spawned` |
| `cannot borrow count as mut: count is already borrowed as mut`, in a slice of `mut` borrows | `slice-of-mut-borrows-twice` |
| `cannot declare pair without a value: [2]ref string has no zero value`, `make cannot fill a []ref string: ref string has no zero value` | `array-of-borrows-no-zero` |
| `mut needs a place, a variable or a field, element or *p of one: limit is not one`, `Warm lends its receiver mut, which needs a place, ...` | `mut-of-constant`, `TestExprErrors` and `TestMutOfPackageConstant` in `compiler/types/expr_test.go` |
| `cannot borrow r as mut: r is a ref borrow`, `cannot borrow xs[0:1] as mut: it is a slice of xs, reached through a ref borrow`, `cannot borrow m as mut: m is borrowed as ref at ...` for a borrow passed beside it | `TestLending` in `compiler/types/borrow_test.go` |
| `cannot bind mut through m[k]: ... use m.GetMut(k)` | `TestBorrows` |
| `a pointer cannot hold Line: it holds a borrow`, `a channel cannot carry a borrow`, `a spawned task cannot hold a borrow` | `pointer-of-borrow`, `borrow-on-channel`, `borrow-across-spawn` |
| `Longest returns a borrow but has two borrowed parameters: write keep before each it may return, a or b` | `return-two-borrows` |
| `keep is for a borrow: n is int, and nothing is lent there`, `show has nowhere to keep text: it returns no borrow, and no mut argument holds one` | `keep-nothing-lent` |
| `Names.Put keeps item, and Sink.Put does not say so: write keep there as well, or store a clone` | `keep-beyond-trait` |
| `cannot keep a borrow of second in words: second is dropped at the end of its block`, for what a call kept | `kept-borrow-outlived` |
| `cannot return a borrow of local s`, `cannot return a borrow of m: a method's returned borrow is tied to its receiver, or to what is marked keep: write keep m` | `return-local-borrow`, `TestEscapes` in `compiler/types/escape_test.go` |
| `cannot keep a borrow of a temporary: s.Clone() is dropped when the statement ends`, `cannot return a borrow of a temporary: ...` | `TestBorrows`, `TestEscapes`, `lent-through-values` |
| `cannot keep a borrow of t in r: t is dropped at the end of its block at 21:5, used at 22:18`; `... at the end of the loop's pass ...`, `... where its block is left ...`, `... used in the next pass of the loop ...` | `borrow-outlives-block`, `borrow-field-outlives-block`, `borrow-next-pass`, `TestFlowPaths` in `compiler/types/flow_test.go` |
| `cannot keep a borrow of t: t is dropped at the end of its block` | `borrow-out-of-block` |
| `cannot store a borrow of name in l: l is the caller's, and the signature does not say that it may hold name: write keep name` | `borrow-into-caller`, `borrow-from-another-parameter` |
| `cannot assign to source: source is borrowed by old`, for what `take`, `replace` and `Pop` give, bound, returned or put in another value | `take-holds-borrow` |
| `closure size captures name by borrow and cannot be stored`, for `&size` | `closure-in-pointer` |
| `cannot return a borrow of entry: a method's returned borrow is tied to its receiver, or to what is marked keep: write keep entry`, for what is read out of another parameter's value, from a local too | `return-borrow-through-parameter` |
| `cannot use Push as a value: it keeps a borrow in its receiver, and a call through a value keeps nothing` | `slice-of-borrows-method-value` |
| `cannot use First as a value: its result borrows its receiver, which a call through a value does not name` | `method-value-result` |
| `cannot keep a borrow of text in words: text is dropped at the end of its block`, where a value that holds `text` and a `mut` borrow of `words` is built; `cannot keep a borrow of short in kept`, for a view read out of a struct that holds `short` in another field | `value-one-region` |
| `cannot borrow names[0] as ref: names is already borrowed as mut by both`, for a value with a `ref` before its `mut` | `mut-borrow-beside-ref` |
| `cannot store a borrow of v.own in v: v is the caller's, which may change or free v.own while the borrow is kept` | `borrow-into-itself` |
| `cannot move v: v.own is borrowed by v`, `cannot assign to v.own: v.own is borrowed by v`, for a value that borrows its own data | `borrow-of-itself` |
| `cannot store a borrow in r from inside a closure: r is declared outside it, ...`; `... and r outlives the closure` | `closure-stores-borrow`, `closure-stores-borrow-by-call` |
| `cannot keep a borrow of t in the deferred call: ..., and the deferred call runs when the function returns` | `defer-outlives-block` |
| `a deferred call borrows only a whole variable or a field of one, one that is a borrow or holds none: ref xs[0] is not one`, `a deferred call cannot call g: it is a closure that borrows` | `defer-borrows-whole`, `TestRegionModel` |
| `a deferred call reads what it prints when it runs, after the defer statement drops of(...): keep of(...) in a variable first, and print from it` | `TestRegionModel`, `defer-prints.snello` |
| `a closure that borrows cannot be chosen by if or match, or come out of a block`, `... assigned with =`, `... copied to another variable` | `closure-used-where-made`, `TestRegionModel` |
| `cannot keep a borrow of t in p: ..., used when p is dropped at 5:1, by its Drop` | `drop-reads-borrow` |
| `cannot keep a borrow of one in names: one is dropped at the end of its block`, for a map of borrows | `map-of-borrows-outlives`, and for its keys `map-of-borrowed-keys` |
| `cannot assign to name: name is borrowed by counts`, `cannot borrow name as mut: name is already borrowed as mut by names`, for a map of borrows | `map-of-borrows-owner-changed` |
| `cannot return a borrow of local local`, `cannot store a borrow of word in counts: counts is the caller's, and the signature does not say that it may hold word: write keep word`, for a map of borrows | `map-of-borrows-escapes` |
| `mut string cannot be a map key: it does not implement Hash` | `mut-borrow-as-key` |
| `closure captures n by borrow and cannot be returned`, `... stored`, `... sent`, `... spawned` | `closure-returned`, `closure-stored`, `TestEscapes` |
| `closure captures r by borrow and cannot be passed to store, which keeps f: assigned to k.f at ...`; `cannot use store as a value: it keeps its parameter f, ...`; `a closure cannot keep its parameter f: ...`; `method On keeps its parameter f, ..., which the trait's On does not` | `callback-kept`, `TestKeeps` |
