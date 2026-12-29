# Borrows as regions in types

Status: built, in `compiler/types/region*.go`. This note is the authority on how the checker follows a borrow; `10-borrow-checking.md` says why along paths, and holds the rule for a slice of borrows.

## The problem

The checker follows a borrow from variable to variable. Each instruction that may move a borrow, a store, a `Push`, a call, a `Drop`, a pattern, a range, has code that copies the loans one variable holds into another, each at a path, through each `mut` borrow on the way. A form with no such code is a hole, and a form whose code copies too much is slow or refuses a correct program. Every round of work on it has closed the forms it was shown and left others.

Four faults show that the shape, not a line, is wrong:

- A borrow that joins a value after it is built, `multi.sources.Push(ref text)`, is not tied to what the value's `mut` borrow points at, and `multi.flush()` then leaves a view of `text` in a slice that outlives it.
- `func point(c mut Cursor, l mut Line) { c.at = l }` is accepted, and the caller's cursor points at a line it does not know it borrows.
- A store through a `mut` borrow lets go of borrows the value still holds.
- A chain of 40 values, each with a `mut` borrow of the one before, takes seconds to check, and 80 exhaust two gigabytes, since each copy multiplies the loans behind it.

## The decision

**A borrow's region is part of its type, and the checker relates regions wherever it relates types.** This is how Rust's borrow checker works (RFC 2094, "Non-lexical lifetimes"), and the idea is Tofte and Talpin's: a region in the type of every reference, found by inference.

An assignment, an argument, a result, a pattern, a push and a captured variable are all one thing to a type checker: a value of one type goes where another is wanted. So there is one function that relates two types, `relate`, and one place a form can be forgotten, the typing rule every form already passes through. Nothing is written in a program: every region is inferred.

## Regions

Every variable and temporary of a body whose type holds a borrow has that type with a region for each borrow in it, numbered for the body:

| Type | Regions |
|---|---|
| `ref T`, `mut T` | one for the borrow, and those of `T` |
| `[]T`, `[N]T`, `T?`, `Result<T, E>` | those of the types they hold |
| a tuple | those of each element, each its own; a parameter that is a tuple has two, a hold and a data, as a declared type does, since a signature says nothing of its elements apart |
| a closure | one, for what it captures, where it is a variable, a parameter or a temporary; none as a part of another type, since a closure that borrows is put in none |
| a generic type `G<A>` | its own two, below, and those of `A` |
| a declared type that holds a borrow | two |

### A declared type has two regions

A struct or an enum whose fields hold borrows has two regions, found from its declaration and never written:

- **its hold**, how long the `mut` borrows it holds itself last;
- **its data**, everything else: the `ref` borrows it holds, and whatever is behind any borrow it holds. The data outlives the hold.

```go
struct Sink {
    source ref string        // data
    out    mut []ref string  // the mut borrow is hold; the views behind it are data
}
```

It is the struct a Rust programmer writes as `Sink<'b, 'a: 'b> { source: &'a str, out: &'b mut Vec<&'a str> }`. What follows from it:

- `s.out.Push(s.source)` is accepted in a method: both are data. A lexer's `l.tok = l.src[a:b]` is accepted for the same reason.
- `words` is lent only while the sink is used, since that is the hold; after the sink's last use `words` is read again.
- `words` holds what the sink's source holds from the line that builds the sink, whatever is later called on it, since a `mut` borrow relates what is behind it both ways.

**One region was tried first and is wrong.** With one, the `mut` borrow of `words` lasts as long as the views inside `words`, so `words` could never be read once a sink had been built on it. Rust refuses that program too when the struct is given one lifetime.

**One region a field was considered.** It is the most precise at the caller, and it refuses `l.tok = l.src[a:b]` in the callee, since nothing would say the two fields may be exchanged. Two is the fewest that accepts both the methods and the callers.

A type that reaches itself, `struct Node { label ref string; next mut Node? }`, has the same two, and the node behind its borrow has data for both. So a type has finitely many regions however deep its values nest, and a chain of any length adds two a link.

## Relating two types

A value of type `A` given where `B` is wanted relates their regions, at the point where it is given:

| Types | Relation |
|---|---|
| `ref 'a T` to `ref 'b U` | what `'a` holds, `'b` holds; `T` to `U` |
| `mut 'a T` to `mut 'b U` | what `'a` holds, `'b` holds; `T` to `U` **and** `U` to `T` |
| a slice, array, option, result, tuple | each type held, in turn |
| a declared type | hold to hold, data to data; data both ways when a `mut` borrow of the type reaches it |

The second row is the whole of "a store through a `mut` borrow reaches its target": what is behind a `mut` borrow may be written from either side, so both sides hold the same. It is invariance, the rule for a mutable reference in any sound type system with subtyping.

Five things make relations, and nothing else does:

- **A borrow**, `ref p` or `mut p`, makes a loan of `p` in the region of the borrow it gives. A borrow of a place behind a borrow, `mut r.f`, also keeps that borrow's region, back to the first `ref` on the way (RFC 2094, "Reborrow constraints").
- **A value given**: an assignment, a declaration, a return, a field of a literal, a pattern's binding, a range's variable, a captured variable.
- **A call**: the callee's signature is taken with a fresh region for each in it, each argument is given to its parameter, and the result is given from its type. `Push` is `func <T>(xs mut []T, x T)` and needs no rule of its own; nor do `Extend`, `Insert`, `Pop`, `take`, `replace`, `Map`, an operator, a `Drop`, or the `Next` a range calls.
- **A signature**: the result's regions are those of its sources, the receiver, the one borrowed parameter or those marked `keep`, as the rule for returned borrows has it; and the regions of a parameter marked `keep` go into those of each other parameter that takes a borrow, both ways where what is kept may be written through.
- **A type's shape**: what is behind a borrow outlives the borrow.

## Deciding

For each body that holds a borrow:

1. **Where a region is live**: at every point from which a value whose type has it may still be used, backwards over the form's blocks. A `Drop` that reads what it borrows is a use, where the next section says.
2. **Solve.** A region holds the points where it is live and those of each region it must outlive. The relations are grouped into strongly connected components and each component is settled once, in order, as Rust's compiler does.
3. **Find the loans in scope**: forwards from where a loan is made, while its region holds the point and the place lent has not been given another value.
4. **Check** each read, write, move, borrow and drop against the loans in scope of an overlapping place, by the table of `04-borrows-ref-and-mut.md`, which does not change.

### Where a drop counts as a use

A lock's guard ends the lock in its `Drop`, so the drop at the end of a scope uses what the variable borrows. It does so only where the variable may still hold its value:

```go
g := m.Lock()
_ = g            // the guard is dropped here
h := m.Lock()    // accepted: nothing is dropped at the end of the scope for g
```

A pass forwards over the form finds, at each point, the variables that are **empty**: the value was moved out on every way there, what it was moved to has taken it, and the variable was given no other. Three things follow.

- **The drop of an empty variable is no use**, at the end of its scope or where it is given another value. After `if early { _ = g }` the guard may still be held, so `m.Lock()` is refused.
- **Going back into a block, what is live leaves out the regions of the variables empty at its end.** In `if early { _ = g; h := m.Lock() }` the drop that follows the `if` is a use for the other way to it, and not for this one.
- **A value on its way is held.** In `f(g, m.Lock())` the guard is moved first and dropped by `f`, so the second lock is refused. The same holds of `_, h := g, m.Lock()`, whose blank name drops the guard once both values are made.

A store over a value that is still held drops the old value and then gives the new one, two steps: after `g = n.Lock()` the guard of `m` is gone and `m` may be locked. A temporary that takes the value of an `if` or a `match` holds nothing before it, in a loop's second pass as in its first.

This is the published rule. RFC 2094, "Layer 3: Accommodating dropck", keeps apart where a value may be used later and where it may be dropped later, and Rust's compiler follows a drop back only through the points where the variable may be initialized. As there, a variable moved **in parts** is counted still, whichever parts are left: after `_ = pair.guard`, or a `match` that takes the guard out of an option, what the guard borrowed is free again only at the end of the variable's scope. Moving the whole variable, or an inner block, ends it sooner. So is a variable a closure moves: the closure may do it on one of its paths alone, and then the function drops the value where the variable's scope ends, after what follows the call.

The pass runs only in a body that moves a whole variable whose `Drop` reads what it borrows.

### Where that refuses, the path-sensitive rules decide

The steps above hold a relation at every point once it is made. Snello already accepts programs that need more, and they stay accepted:

```go
func first(names mut []string) ref string {
    if x := names.First() {
        return x
    }

    names.Push("default".Clone())   // no path from the return reaches this
    return ref names[0]
}
```

Rust's stable checker refuses this function. So a body the steps refuse is decided again by the rules published for its successor, Polonius (N. Matsakis, "An alias-based formulation of the borrow checker"): a region holds a set of loans at each point, a relation holds from the point where it is made and goes on only while both its regions are live, and a loan is in scope where a live region holds it. The first steps refuse every program the second refuses, so a body they accept is never looked at twice. Almost every body is decided by the first.

The second is bounded: a body that asks more than a fixed amount of work of it keeps the first decision, a refusal. So checking always ends, and no program is accepted because it was too large to follow. The amount is far above what programs need: of every body in the repository, four need the second, the largest with 10 regions over 33 steps.

**The version in Rust's nightly compiler is not the model.** It answers the same question by a faster search, and its authors still list its soundness as work to do and its speed as too slow. The published rules are short enough to be written as they are.

## The caller's side

A parameter is a variable of the body like any other, given its value where the body begins, so a body may point it elsewhere. The regions of what it is given are the caller's: each is live through the whole body, and none is known to outlive another but by its type's shape. A relation the body makes between two of them that is not known is refused where it is made. A parameter marked `keep` makes the relation known, to the body and at each call alike. That one check gives every refusal across a call:

| Program | The relation |
|---|---|
| `c.at = l`, two parameters | `l`'s region to `c`'s |
| `into.Push(word)` | `word`'s to what `into` holds |
| a method returning what it read out of a parameter | the parameter's to the receiver's |
| `return ref local` | a loan of a local to the caller's |
| a closure storing a borrow in a variable outside it | the closure's to the captured variable's |

An implementation keeping its trait's word is the same check: the trait's result names the type argument the implementation gives, so what `Next` returns is related to the borrows the receiver holds and not to the borrow of the receiver.

Generic code is checked once. In the body a type parameter stands for itself, with one region for whatever a value of it holds, the caller's, which every mention of it shares; and each call relates what the caller gives for it, so `put<T>(dst mut T, v T)` ties its arguments with no rule for generic calls. A value of one type parameter is made of another's only by what the declaration says makes it, and a body that makes one in any other way is refused. What is known of a type parameter's region is known of it alone: `x` goes into `T` and `T` outlives a third region says nothing of `x` and the third, since the type that stands for `T` may be an `int`, and then no call makes the two relations one.

### What a generic declaration says

A declaration says more of its type parameters than where its parameters and fields name them, and what it says ties them:

- **A bound**, `I: Iterator<T>`: what `T` stands for is read from the line that says so, `struct Iter<T> impl Iterator<ref T>`, in the type arguments of the value that stands for `I`. So the `T` of an iterator over a container is the container's `T`, and no other argument's, whatever the types of both are. A borrow the `impl` line writes itself, `impl Iterator<ref string>`, may be of anything the value holds, and is one with every other borrow the line writes, since a method may return what it is given.
- **A function it takes**, `f func(T) U`, makes a `U` of a `T`; and `f func(ref T) U` may make one that holds what it is lent, so a `U` holds what the arguments that can hold a `T` hold, for that is what it may be lent a part of. It holds them as the result of any function does: the borrow of what `f` is given is the `U`'s own, and not one behind a `mut` borrow in it.
- **A borrow a bound writes itself**, `I: Iterator<ref string>`, no type parameter stands for: in the body it is the region of `I`, and in a declared type it is the type's data.

One function states the ties, and it is read two ways, as the rule for a result is: the body relies on them, and each call, and each instance of a declared type, makes them. So a body that pushes what a `ref string` iterator gives into the caller's slice is refused, unless the element's type is a parameter the bound names.

### What a body lends a function it is given

**A value of a type parameter never holds a borrow of the body's own.** Each type parameter has one region and it is the caller's, so a loan of a local that reaches it is refused as one that reaches a parameter is. That leaves one thing to decide: `return f(ref x)`, with `x` the body's own and `f func(ref T) U`. Whether it is safe is a question about `U`. With `U` an `int` it is; with `U` a `ref string`, `f` may return the borrow it was lent.

Rust answers it in the signature: `F: Fn(&T) -> U` says the function takes a borrow of any length, so `U` cannot hold it, and `F: Fn(&'a T) -> U` says `U` may, and then the body cannot lend it a local. Snello writes no lifetime, so the body says which of the two the function is. The relations that let a `U` hold what `f` is lent are marked as they are made. A body refused with them is decided again without them, for each type parameter apart; where that is all that was wrong, the body is accepted and the type parameter takes no type argument that holds a borrow, as one a body hides in a trait value takes none. It is decided once for the declaration, recorded with it, and passed along the generic calls that hand the parameter on.

| The body | `U` |
|---|---|
| `return f(x)`, with `x ref T` a parameter | may hold a borrow, which the result then holds |
| `return f(ref x)`, `x` its own | holds none |
| `u := f(mut xs)`, `xs` its own, and `xs` read while `u` is used | holds none |
| `last(a, f)`, where `last` is the second row | holds none |

A closure is checked by the same rule, with its own signature read as a function's is: what `func(x ref T) U { return f(x) }` gives may hold what it is lent, and whoever calls it makes that so.

The functions a declaration shows are those its parameters and fields reach: in a slice, a map, an option, a declared type inside another, or returned by another function. One it does not show, which a bound's method gives, is known to make nothing of anything, so a `U` it makes holds no borrow.

### What a call leaves out

A body relies on three things: the shape of its types, the rule for a result, and what the functions it is given make. Each is stated by one function, which the body reads as known and the call as made, so neither says less than the other. What the methods of a bound do, a body takes from their signatures alone, and there the call must say all that an implementation may do. It leaves out three things, each for a reason the implementation's own check gives:

- **A type argument the implementing type has no way into.** `Iter<T>` gives a `ref T`, and the borrow is of the container and not of what a `T` holds, since nothing in the type reads into a `T`: no function, at any depth of its fields, and no bound that lends. With either, every type argument counts.
- **What the value holds `mut`**, where no method takes a value of the type: one that is lent the value returns nothing reached through a `mut` borrow, since the next call could change it.
- **A type parameter of an arm of a `match` on a type.** What is matched on holds no borrow, and neither does a part of it. That is asked wherever a type argument is given: at a call, at an instance, and where a type lists a trait whose default methods it takes. So is the rule that a trait value hides no borrow, of a type a program writes and of one a generic call or instance makes.

### What that refuses

Snello writes no lifetime, so a signature says less than Rust's can, and these are refused though the Rust with its lifetimes written is accepted. Each has a form that is accepted, given last.

| Program | Why | Instead |
|---|---|---|
| `each(mut xs, f)` doing `xs[i] = f(ref xs[i])`, on a slice of borrows | `f func(ref T) T` may return what it is lent | `f func(T) T`, with `T: Copy` |
| `last(a, key)` with a key that returns a borrow `a` holds, and not one of `a` | `func(ref View) ref string` says only that it returns what it is lent | `key func(T) K` |
| `f(v)` with an `f func(View) ref string` that returns a literal, used after `v` ends | the signature says it may be of `v` | a result of its own type |
| `xs.Map(func(x T) U { return x.Into() })` in a generic body, with `T: Into<U>` and a `U` that holds a borrow | a body relies on no bound for what a function value makes, which may be any of that type | a loop that calls `x.Into()` |
| `q(p(x))` in a generic body, with `p func(A) ref string`, `q func(ref string) C` and a `C` that holds a borrow | the borrow between the two is of no type parameter, so nothing says that `C` may hold what `x` does | `p func(A) B` and `q func(B) C`, which name it |
| `h := func() U { return f(x) }` in a generic body, with a `U` that holds a borrow | a closure's signature says nothing of what it captures | `return f(x)`, or a closure that takes `x` |

What these ties say is lost where a generic method is taken as a value, so a method that may put what one argument borrows where another points is none.

## Rules that are Snello's own

Each is kept from today or follows from a program having no way to write a lifetime.

1. **Two regions for a declared type**, as above. Rust has the programmer choose.
2. **A part given another borrow lets go of the first when its region is found nowhere else in the variable**: `line.text = ref b` with `text` the only borrow of `Line`, and an element of a tuple. The old borrow is gone from the variable, so its region is not live before the assignment. Rust keeps it, as it counts a variable live whole; Snello accepts these programs today.
3. **A guard locks out a second lock.** A result that holds a `mut` borrow, from a receiver lent `ref`, as `Mutex.Lock` gives, holds the receiver as `mut`, so a second `Lock` while the guard lives is refused and not a deadlock. It is asked of the receiver's own loan and of no argument beside it.
4. **A closure that borrows is used where it is made**, and a closure stores no borrow in what it captures, as today. Where a closure may go is a rule of its own; whether it borrows is the regions' answer, some loan reaching the closure's. So are the rules that what a `ref` reaches and what a package variable holds are not changed, and that a deferred call borrows whole variables and their fields: they ask about an instruction and its types, not how long a borrow lasts.
5. **A place lent `mut` to a call is held, once the call returns, as what the result can do with it.** A result that holds no `mut` borrow only reads, so the place may be read beside it: `r := grown(mut xs)`, then `len(xs)`. It is the third rule the other way round, and it is today's. Rust keeps the place as `mut`.
6. **A deferred call reaches what it borrows where the function returns.** Until then the variable may be read and given another value, and not moved; what it holds by then, the call sees, so a store into it lets go of nothing. Where the function returns the call's borrow is an access like any other, so `defer r.reset()` beside `return ref r.xs[0]` is refused. The checker before this one accepted it, and the program read a released string.
7. **An operand that is read where it lies is lent until what takes it runs**: an operator's, a built-in's, and an argument of a function that prints. `n.value + fresh(mut n)` is refused, and so is `fmt.Println(s, taken(s))`, since the string on the left is not a copy. A sum of several strings is one operator. The checker before this one accepted it, and the program read a released string. A number is a copy, and a compound assignment, `s += f(mut s)`, keeps the value it read, as the specification says.

## What changes for a program

Programs refused today and accepted: a label read while `pack(ref label, mut names)` is used; what a borrow was refused for "more than 16 borrows" or "more than 256 parts", both limits being gone; a value read in a list of values whose blank name is never used again, `_, x := Lens{text: ref s}, take(s)`.

**A value may borrow its own data.** `v.r = ref v.own` is refused today by a rule of its own, "a value cannot borrow its own data". The regions already refuse what is unsafe in it: while the borrow is used, `v` is not moved, `v.own` is not changed, and a `Drop` of `v` is refused, and a method that stores one in its receiver is refused at the caller's side. Asked of regions, the rule also refuses a correct chain of values of one type, since a node behind a borrow of its own type has one region. So it is dropped, as Rust has no such rule.

Programs accepted by the released compiler and refused, each of which Rust refuses as well, but for the third, whose value it evaluates first:

| Program | Why |
|---|---|
| `kept = pair.first`, used after what `pair.second` borrows is dropped | both fields are the struct's data |
| `r := mut line; r.text = ref b`, then the string `line.text` borrowed before is changed | a store through a borrow adds and lets go of nothing |
| `rows(mut xs)[0] += len(xs)` | the place is read through the `mut` borrow of `xs` before the value is evaluated, and stored through it after |
| `top` read again after `leaf` borrowed `mid`, which borrowed `top`, three links of one type | behind a borrow of its own type a node has one region |

The first two rows are the price of a method being free to exchange a value's parts. The message names the value that holds the borrow, as today, and the fix is a value of its own for what must live longer. How many programs of the repository need a change is measured before the old checker is removed, and reported.

## What was checked before writing this

The rules were written as a small program, outside the repository, with the types, the relations and both ways of deciding, and given 26 shapes: the four faults above, the findings of two reviews, the problem cases of RFC 2094, and the good form of each. Each was also written in Rust, structs with the two lifetimes, and compiled by rustc 1.98.1 with its stable checker and with the nightly one. All 26 verdicts are the same as both. The comparison found two mistakes on the way, each corrected above: a generic store was accepted when what a statement uses was not counted live at the statement, and the single region. The chain of 80 that exhausts two gigabytes today takes 73 ms in that program, in Python, on an Apple M1 under macOS 27.2.

This shows the rules agree with the reference on those shapes. It does not show the checker built from them will; the next section is how that is held.

## What the checker built from them was held to

- The oracle below says the same as the solver of every body of the standard library, the examples and the tests, some 9,500 of them; and every relation the pass records leaves a region some value still has, which a test asks of the same bodies.
- 50,000 random functions, each written in Snello and in Rust, of structs with a `mut` borrow beside a `ref`, chains, slices of borrows, methods, bounds, generic stores, functions given to generic ones, types generic over an iterator, enums and `match`, closures, loops, early returns, and parameters and results: none is refused that rustc accepts. Fewer than one in a hundred is accepted that rustc's stable checker refuses, where a borrow is replaced before it goes anywhere, or the last thing done to a value is to write one of its fields, which Rust counts as a use of the whole.
- 8,149 of the functions accepted were built with `-debug` and run twelve times each, their branches chosen at random, and none read freed memory. Of 60 refused ones run the same way, 25 did.
- 15,000 random generic functions, each with a function that uses it at types chosen at random, given functions that are lent what they return, iterators, stores and two-parameter traits: none is refused that rustc accepts, the Rust written with the lifetimes Snello's signatures mean. Rust refuses one in five more, for a generic function has one way there to take a function that is lent something, and here the body says which of two it is. 7,300 of those accepted, some given functions no signature shows, were built with `-debug` and run, and none read freed memory; with the rule for what a body lends taken out of the checker, the same programs did.
- Independent reviews wrote some 900 programs against it, and found what the generators had not: ties that were missing, a relation the body took for granted and no call made, operands read more than once, a deferred call in a loop. Each is a test now. What ends them is the rule above that a body relies on nothing its declaration does not say, and the list of what a call leaves out, each with its reason.
- Every Snello file of the repository is decided as before, but for the programs that must be refused and five of its test programs, which printed a value a later argument of the same call took.

## How it is held

- **An oracle.** The published rules written as plainly as they are stated, for tests only. Every body of the repository and of the tests is decided by both, and a difference fails the test.
- **The reference compiler.** A generator writes small programs of borrows in Snello and in Rust, and the verdicts are compared, the rules above that are Snello's own set aside. It runs on a developer's machine, since the repository does not install Rust.
- **Debug runs.** Every accepted generated program is built with `-debug` and run, which stops at a read of freed memory.
- **The programs so far**: the matrix of 140 forms and the 280 or so programs of the reviews.
- **Ladders.** Chains, nesting and mutual recursion at growing sizes, with a bound on how the time grows.
- **Every Snello file of the repository**, and the checker's benchmark, against `main`.

## What it costs

Nothing at run time: the form the compiler emits from does not change. The work grows with a body's regions, which are its types', its relations, which are its instructions', and its points; no step copies loans behind borrows, so none multiplies, and what the path-sensitive rules may do for one body is bounded. Chains, trees and types that reach each other, on which the checker before this one took seconds or did not end, check in tens of milliseconds. On the checker's benchmark over the examples a check takes 7.5 ms against 6.9 ms with that checker, and 15,000 allocations against 13,600, the median of six runs of each taken in turn, on two cores of an Apple M1 under macOS 27.2: part of the difference is the programs it did not look at and accepted.

## Memory safety without a collector

The argument is the published one. A loan is in scope wherever a value that could reach it may still be used; a relation is made wherever a value goes, since both come from typing; and no access that would change or free a place is accepted while a loan of it is in scope. Nothing is counted, flagged or kept at run time. What the old checker had to get right at every instruction is here one function, `relate`, and one check at the caller's side.
