# Borrows: `ref` and `mut`

Status: decided. This note explains the three ways a value can be handed to a function in Snello, what `ref` and `mut` mean, the rules the compiler enforces, and what they buy. It is the part of the memory model a Go developer meets first, on the first function signature they write.

## The problem

Go gives you two ways to pass a value, and one of them means four things at once.

```go
func Area(r Rect) f64       // by value: a copy
func Grow(r *Rect)              // by pointer
```

A `*Rect` parameter says "do not copy", but it also silently says "may be mutated", "may be nil", and "may be kept after the call returns". The caller cannot tell from the signature which of those `Grow` will do. Code reviews, documentation, and bugs all live in that gap.

Without a garbage collector the gap is fatal rather than annoying. If a callee may keep the pointer, the caller cannot free the value when it is done. Something has to say, in the signature, whether the callee is looking, changing, or taking.

## The three parameter modes

| Snello | Meaning | Go equivalent | After the call, the caller… |
|---|---|---|---|
| `func f(v T)` | **Take.** Ownership moves into `f`. | by value, when the callee keeps it | cannot use `v` (moved), unless `T` is `Copy` |
| `func f(v ref T)` | **Look.** A shared, read-only borrow. | `*T` or by value, when the callee only reads | still owns `v`, unchanged |
| `func f(v mut T)` | **Change.** An exclusive, mutable borrow. | `*T`, when the callee mutates | still owns `v`, possibly changed |

The same three modes apply to method receivers:

```go
func (s ref Server) GetUser(...)      // reads the server
func (t mut Tree) AddChild(...)       // changes the tree
func (f File) Close() io.Error?       // consumes the file; it cannot be used after
```

And to local bindings and call sites, where the keyword marks what is being created:

```go
n := ref t.nodes[id]                  // n is a borrow of one node, no copy
strings.Fields(ref job.text)          // lend the text for the call; `ref` is optional here
sort.Sort(mut list)                   // lend the list for mutation
```

At a call site `mut` is always written and `ref` may be left out: an owned value passed where a `ref T` parameter is expected is borrowed for the call without a keyword, exactly as a receiver is, so `fmt.Println("error:", e)` lends `e` and keeps it. Writing the `ref` makes the same borrow visible. An owned pointer is borrowed the same way, as what it holds: `total(head)` with `head *Node` lends the node to a `ref Node` parameter. A visible mutation is worth a word, as Go's `&x` is; a read is not. Decided in `05-standard-library.md`, "The call-site rule".

`Copy` types (numbers, bools, small plain structs) are copied rather than moved when passed by value, so for them the first row behaves like Go and borrowing is rarely needed.

## The rules

1. **A borrow lives from its creation to its last use, inside one function.** A borrow passed to a callee ends when the callee returns. A borrow bound to a local, `n := ref t.nodes[id]`, ends at the last use of `n` on any path the function can take. The compiler computes this; nothing is written.
2. **A borrow cannot be stored in owned data or sent.** It cannot be put in a field of an owned struct, captured by a closure that is stored, placed in a channel, or captured by `spawn`, or passed to a function that keeps it. A struct or closure that holds a borrow is itself a borrow (see below).
3. **A borrow may be returned only when its source is unambiguous.** The compiler ties a returned borrow to exactly one input:
   - the receiver, for a method with a `ref` or `mut` receiver: `func (s ref Stack<T>) Peek() ref T?`;
   - otherwise the only borrowed parameter: `func Trim(s ref string) ref string`. A function with two borrowed inputs and a borrowed output is rejected: `func Longest(a ref string, b ref string) ref string` cannot be written; return a clone or an index instead. At the call site, the input borrow is extended to the last use of the returned one. This is exactly the rule Rust applies when no lifetime is written; Snello has no syntax for the cases it does not cover.
4. **Any number of `ref`, or exactly one `mut`.** While a value is borrowed `mut`, no other borrow of it exists and the owner cannot touch it. While it is borrowed `ref`, any number of other `ref` borrows may exist, but no `mut` and no mutation by the owner.
5. **A borrow can be passed on, narrower or equal.** A `mut T` can be passed to a function wanting `ref T` or `mut T`. A `ref T` can only be passed on as `ref T`. A borrow of a borrow is a borrow of its target: `ref r` of a `ref T` and `ref m` of a `mut T` are `ref T`, a copy of the borrow, as C++ collapses a reference to a reference, and `mut` of a borrow is refused, since it would widen a `ref` or give a second `mut` of one value. A borrow of a field or element can be derived from a borrow of the whole: from `t mut Tree`, `mut t.nodes[i]`. What a `ref` reaches is read only all the way down, a `mut` borrow or an owned pointer held in a field it reaches among it, whichever way the write goes: with `r ref K` and `K`'s `m` a `mut` borrow, `r.m.s = x` and `*r.m = x` are refused, `cannot assign to r.m.s through a ref borrow`, `(*r.m).Push(x)` with `m` a `mut` borrow of a slice, `cannot borrow (*r.m) as mut through a ref borrow`, and so is passing `r.m` as itself where a `mut` borrow is wanted, `cannot borrow r.m as mut through a ref borrow`, since a value shared through `r` could otherwise be changed behind every other reader. The checker keeps this rule once, on the lowered form's stores and `mut` borrows (`16-ownership-on-a-lowered-form.md`), and nowhere in the typing walk, so that it holds for every construct, written or still to come. A borrow variable may be reassigned to a borrow derived from itself.
6. **The owner outlives every borrow.** Guaranteed by rules 1 to 3: a borrow never leaves the function that can see its owner, except by rule 3, where it rides on an input borrow the caller already holds.

One ordering rule makes rule 4 practical. **In a call, the arguments are evaluated first, and their borrows end, before the receiver or a `mut` argument is borrowed.** So `v.Push(v.Len())` is legal: `v.Len()` borrows `v` as `ref`, returns, and the borrow is over before `Push` takes `v` as `mut`. What rule 4 rejects is a borrow that must still be live when the `mut` one starts, such as a `ref` bound to a local and used after the call.

Two more decisions came with the checker. **What a pattern binds through a borrow.** A `match`, an `if` binding or `??` on a borrow variable binds borrows of the same kind, `Copy` or not: `Full(p)` through `s mut Slot` makes `p` a `mut Point`. On a place reached through a borrow, `t.nodes[id].parent` in a method on `t mut Tree`, a binding copies what `:=` would copy and borrows the rest, so `parent` is a plain `NodeID` and does not keep `t.nodes` lent; changing a `Copy` payload in place is written `match mut xs[0]`, as a mutation at a call site is written `mut`. This is the rule Rust applies to a place scrutinee, with the borrow of a non-`Copy` part where Rust would refuse to move. **A `mut` binding through a map read is refused**, with a message naming `m.GetMut(k)`, since `m[k]` for a key the map does not hold reads the zero value and a write to it would be lost. **A binding out of a call's option holds what the call lent** (found by the review of the standard library): `if v := a.Get(i)` and `match a.GetMut(i) { Some(m) => ... }` hold `a`, as `v := a.Get(i).Expect(..)` always did; before, a binding on an owned scrutinee held nothing, so the body could remove the value and read it freed.

**A borrow of a temporary dies with its statement** (when the debug build printed poison for `t := s.Clone().Trim()`). A value no variable holds is dropped when its statement ends, so a borrow of it may be used within the statement, ranged over or matched on, but not bound to a variable or returned: `cannot keep a borrow of a temporary: s.Clone() is dropped when the statement ends`. A literal or a constant is not a temporary. A part of a temporary is the temporary: a field, `boxed().name`, an element, `row().tags[0]`, a piece, `row().name[0:1]`, and what an owned pointer points at, `*boxed()`, so `n := boxed().name.Trim()` and `r := ref *boxed()` are refused naming `boxed()`. A borrow made where one is wanted without `ref` written is a borrow all the same: `var r ref Row = boxed()`, an assignment, a literal's field and `Some(boxed())` held as a `(ref Row)?` are refused as `ref boxed()` is (after the compiled programs were found reading the freed row in each, and two of them printing garbage the debug build did not catch). The checker marks an owned value lent to a call or a `ref`, or made a borrow where one is wanted, marks each part reached from a marked value with the same temporary, carries the mark onto a call whose result borrows it, and refuses a binding or a return of a marked value.

**A local dies at the end of its block**, as a temporary dies at the end of its statement. Every variable is dropped where the block, loop body, clause or arm that declares it ends, last declared first. A borrow of it may be held by a variable declared outside that block, but not used after the block ends: `cannot keep a borrow of t in r: t is dropped at the end of its block at 13:5, used at 14:18`. The checker decides this, and every other question of whether a borrow is live, along the paths the function can take, not by the order of its lines (`10-borrow-checking.md`). Refusals follow where a path cannot be followed, each as Rust refuses it when no lifetime is written: a block's value may not borrow the block's own local; a function may not store in a `mut` parameter a borrow of anything but the parameter itself, since the caller cannot see it; a closure may not store a borrow in a variable outside it; a closure that borrows is used where it is made, bound with `:=`, called or passed to a call; and a deferred call borrows only whole variables, one that holds no borrow, which may not be moved or dropped before it runs, when the function returns, or a borrow variable, which may not be pointed elsewhere before then, and whose place may not be given a new value, which would free what the view the call saved sees. A type with a `Drop` uses what it borrows when it is dropped, so what it borrows must outlive it.

So Snello has lifetimes. It infers every one of them and rejects the programs where inference is ambiguous, instead of asking for an annotation. Rules 2 and 3 are what make inference always possible: a borrow never outlives the function it was created in, except by riding on one input borrow.

## What cannot be written

The price of never annotating. Each has an idiom the examples use.

| Not expressible | Idiom instead | Example |
|---|---|---|
| A function returning one of two borrowed inputs | Return a clone, or an index | |
| An owned value holding a borrow: `map[string]ref T`, `*Lexer`, a stored callback capturing a local | A slice of borrows, an iterator (a borrow-holding struct), indices, or own the data | 10, 18 |
| A self-referential struct | An arena with indices | 01, 15 |
| Lending a local to a spawned task | Move it in, or share through `Arc` | 02, 03 |

## No value is empty

The rule of zero values is in `00-syntax-conventions.md`. The borrow rules make every borrow point at a live value; they said nothing about the value itself, and Go's zero values let a value exist that holds nothing: `var p *int` compiled to a null that `*p` followed, and `var m sync.Mutex<int>` to a lock whose `Lock` panicked. A pointer, a channel, a function, a trait value, a type parameter and a type that implements `Drop` now have no zero value, nor does anything holding one, and the checker refuses every way of making one: a declaration with no value, a literal that leaves such a field out, an array literal too short, `make` with a length, a map read that could miss, and `take`.

Why it keeps every guarantee: the rule only refuses. A program the checker accepted before and accepts now means what it meant; the programs it refuses are those that made an empty value, which nothing could use safely. No check runs at run time and no value grows a flag: a `*T` is still one word, now never null, and an empty value is written `T?`, which the checker makes every use handle. Every `Drop` runs on a value that was built, by its type's constructor or by a literal, never on a zero a declaration made; outside its package, a literal of such a type cannot leave a field out. `replace`, the one addition, moves a value out of a place and leaves a valid one in the same step, so the place is never empty, and its borrow of the place follows the rules of any `mut` borrow. No collector is involved: every value still has one owner and is freed by its `Drop`.

## What `ref` buys

- **No copy.** Passing a large struct, a slice, or a string by `ref` moves nothing and allocates nothing.
- **A promise of no change.** The callee cannot mutate through a `ref`, and the compiler enforces it. The caller knows its value is intact.
- **Many readers at once.** Several `ref` borrows of one value may exist together, so read-heavy code is never serialized by the type system.
- **No nil.** A `ref T` always refers to a live value. Absence is `ref T?`.

## What `mut` buys

- **Mutation without giving up ownership.** The callee changes the value in place; the caller still owns it afterward. This is the common Go `*T` case, made explicit.
- **No aliasing.** Exactly one `mut` exists at a time, so a function holding one knows nothing else can observe or change the value while it works. Whole classes of bugs, iterator invalidation, a map modified during a range, a slice reallocated under a pointer, cannot happen.
- **Locks become borrows.** `Mutex<T>.Lock()` returns a guard that is a `mut T`. Holding the lock and holding the borrow are the same thing, so touching the data without the lock, or forgetting to release it, is a compile error rather than a bug.
- **Intent is in the signature.** A reader sees `mut` and knows the function changes its argument. A reviewer sees `ref` and knows it does not.

## What taking by value buys

- **Transfer of responsibility.** `Close(f File)` consumes the file, so a closed file cannot be used again. `step(s State, ev Event) State` moves the old state in and builds the new one from its parts without cloning.
- **The callee may keep it.** Storing a value in a struct, sending it on a channel, or capturing it in a task all require owning it. By-value is how ownership gets there.

## What it costs

- **A choice at every signature.** Go developers write `T` or `*T` by habit; Snello asks which of three things the function does. The default is easy, `ref` for reading, `mut` for changing, by value for keeping, but it is a decision Go does not ask for.
- **Some Go patterns need restructuring.** Holding a `mut` borrow of one slice element while mutating another is rejected, so code copies the needed values out first (`../../examples/lru/lru.snello`). Two mutable borrows of one struct's different fields are allowed; two of the same slice are not, because the compiler cannot prove the indices differ.
- **Borrow-holding structs and closures.** A struct with a `ref` or `mut` field, and a closure that captures by borrow, are themselves borrows and obey every rule above. A `Lexer` holding `src ref string` is legal for the duration of a parse (the parser example); storing it in owned data or sending it is not. Returning one follows rule 3 like any borrow: tied to the receiver or to the only borrowed parameter. That is how `text.Fields()` returns an iterator that borrows its receiver, and why `NewLexer(src ref string) Lexer` is legal while `NewLexer(src ref string, name ref string) Lexer` is not. (an earlier draft said a borrow-holding struct could never be returned.)

## A closure passed to a function

A closure that borrows is a borrow, and it may be passed to a function. Whether that is safe depends on what the function does with it: one that only calls it, `xs.SortBy(func(a ref int, b ref int) bool { ... })`, is done with it when it returns; one that stores it, `func store(k mut Keeper, f func() string) { k.f = f }`, lets it outlive the borrow it carries. The parameter's type, `func() string`, does not say which, so the checker reads it from the body.

- **What keeps a parameter.** A function keeps a parameter whose argument may be a closure, one of a function type or of a type parameter's type, when its body, or a closure written inside it, stores it in a field, an element or a map, puts it in a variant, returns it, sends it, spawns it, gives it to another variable, or passes it to a parameter that is kept; a value chosen by an `if` or `match` expression counts for each branch. Calling it, and passing it to a parameter that is not kept, keep nothing. Giving it to a variable counts whatever the variable then does, which is coarser than Go's analysis and keeps the rule a reading of the body, not a second analysis of it. Most functions that take a function only call it: `SortBy`, the `strings` functions that take a predicate, `Once.Do`, `Option.Map`.
- **The rule.** A closure that borrows cannot be passed to a parameter that is kept: `closure captures r by borrow and cannot be passed to store, which keeps f: assigned to k.f at 7:45; pass a closure that borrows nothing, or give it what it needs by value`. One that borrows nothing, capturing only copies, may be kept; one that moves what it captures runs once where it is written and is no value to keep (`00-syntax-conventions.md`, closures).
- **Through a value.** A call through a function value, or through a trait, cannot see the body it reaches. So a function or method that keeps a parameter cannot be used as a value, only called by name; a closure cannot keep its own parameter; and a type's method may keep no more than its trait's declaration of the method keeps, which is what its default body keeps, or nothing when it has none. Every call that does not name its callee therefore reaches a function that keeps nothing.
- **When it is decided.** A parameter may be passed on to a function declared later, so what each function keeps is settled when its package's bodies are all checked, by following each parameter passed on to a fixed point; the calls that passed a closure that borrows are then checked. A package another imports is finished first.

This keeps rule 2 across a call with nothing written in the source and nothing done when the program runs: a closure that borrows reaches owned data only through a function that keeps it, and each such function is known, by name, where the closure is passed. It is Go's escape analysis, which decides from a body that a parameter leaks, used as a rule rather than an optimization. Swift answers the same question with `@escaping` written on the parameter, which shows the contract in the signature; Snello reads it from the body instead, since it writes no annotation, at the cost that a function changed to keep a parameter changes what its callers may pass.

## Choosing, in one line

Reading it: `ref`. Changing it: `mut`. Keeping it, sending it, or consuming it: by value.

## Precedent

Rust's `&T` and `&mut T` with the same shared-or-exclusive rule, minus lifetimes. Hylo's `let`, `inout`, and `sink` parameter conventions, which are the same three modes under different names. The second-class values paper by Osvald et al. for the escape restriction that makes lifetimes unnecessary. Swift's `borrowing` and `consuming` modifiers, added for the same reason.
