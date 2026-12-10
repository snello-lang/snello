# Borrows as regions in types

Status: being built. Regions in types and the pass that decides by them run beside the checker in use, in tests alone; the checker in use is the one `10-borrow-checking.md` describes. When this is built, its rules replace that note's sections "The events", "Reading through a borrow", "Where a loan is held" and "The borrows a value holds are one region", and this note becomes the authority on them.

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
- **A signature**: the result's regions are those of its source, the receiver or the one borrowed parameter, as the rule for returned borrows has it.
- **A type's shape**: what is behind a borrow outlives the borrow.

## Deciding

For each body that holds a borrow:

1. **Where a region is live**: at every point from which a value whose type has it may still be used, backwards over the form's blocks.
2. **Solve.** A region holds the points where it is live and those of each region it must outlive. The relations are grouped into strongly connected components and each component is settled once, in order, as Rust's compiler does.
3. **Find the loans in scope**: forwards from where a loan is made, while its region holds the point and the place lent has not been given another value.
4. **Check** each read, write, move, borrow and drop against the loans in scope of an overlapping place, by the table of `04-borrows-ref-and-mut.md`, which does not change.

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

A parameter is a variable of the body like any other, given its value where the body begins, so a body may point it elsewhere. The regions of what it is given are the caller's: each is live through the whole body, and none is known to outlive another but by its type's shape. A relation the body makes between two of them that is not known is refused where it is made. That one check gives every refusal across a call:

| Program | The relation |
|---|---|
| `c.at = l`, two parameters | `l`'s region to `c`'s |
| `into.Push(word)` | `word`'s to what `into` holds |
| a method returning what it read out of a parameter | the parameter's to the receiver's |
| `return ref local` | a loan of a local to the caller's |
| a closure storing a borrow in a variable outside it | the closure's to the captured variable's |

An implementation keeping its trait's word is the same check: the trait's result names the type argument the implementation gives, so what `Next` returns is related to the borrows the receiver holds and not to the borrow of the receiver.

Generic code is checked once with a type parameter standing for itself, and each call relates what the caller gives for it, so `put<T>(dst mut T, v T)` ties its arguments with no rule for generic calls.

## Rules that are Snello's own

Each is kept from today or follows from a program having no way to write a lifetime.

1. **Two regions for a declared type**, as above. Rust has the programmer choose.
2. **A part given another borrow lets go of the first when its region is found nowhere else in the variable**: `line.text = ref b` with `text` the only borrow of `Line`, and an element of a tuple. The old borrow is gone from the variable, so its region is not live before the assignment. Rust keeps it, as it counts a variable live whole; Snello accepts these programs today.
3. **A guard locks out a second lock.** A result that holds a `mut` borrow, from a receiver lent `ref`, as `Mutex.Lock` gives, holds the receiver as `mut`, so a second `Lock` while the guard lives is refused and not a deadlock. It is asked of the receiver's own loan and of no argument beside it.
4. **A closure that borrows is used where it is made**, and a closure stores no borrow in what it captures, as today. Where a closure may go is a rule of its own; whether it borrows is the regions' answer, some loan reaching the closure's. So are the rules that what a `ref` reaches and what a package variable holds are not changed, and that a deferred call borrows whole variables: they ask about an instruction and its types, not how long a borrow lasts.
5. **A place lent `mut` to a call is held, once the call returns, as what the result can do with it.** A result that holds no `mut` borrow only reads, so the place may be read beside it: `r := grown(mut xs)`, then `len(xs)`. It is the third rule the other way round, and it is today's. Rust keeps the place as `mut`.
6. **A deferred call reaches what it borrows where the function returns.** Until then the variable may be read and given another value, and not moved; what it holds by then, the call sees, so a store into it lets go of nothing. Where the function returns the call's borrow is an access like any other, so `defer r.reset()` beside `return ref r.xs[0]` is refused. The checker in use accepts it, and the program reads a released string.
7. **An operand an operator reads where it lies is lent until the operator runs.** `n.value + fresh(mut n)` is refused, since the string on the left is not a copy. The checker in use accepts it, and the program reads a released string. A number is a copy, and a compound assignment, `s += f(mut s)`, keeps the value it read, as the specification says.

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

Each of these ran against the pass itself, beside the checker in use:

- The oracle below says the same as the solver of every body of the standard library, the examples and the tests, 9,468 of them.
- 35,000 random functions, each written in Snello and in Rust, of structs with a `mut` borrow beside a `ref`, chains, slices of borrows, generic stores, methods, trait bounds, enums and `match`, closures, loops, early returns, and parameters and results: none is refused that rustc accepts. About one in two hundred is accepted that rustc's stable checker refuses, where a borrow is replaced before it goes anywhere, or the last thing done to a value is to write one of its fields, which Rust counts as a use of the whole. The checker in use refuses about 600 that rustc accepts.
- 3,780 of the functions accepted were built with `-debug` and run twelve times each, their branches chosen at random, and none read freed memory. Of 60 refused ones run the same way, 25 did.
- Every Snello file of the repository is decided as before, but for the programs that must be refused.
- The messages of the rules that ask nothing of a region are those of the checker in use, letter for letter.

## How it is held

- **An oracle.** The published rules written as plainly as they are stated, for tests only. Every body of the repository and of the tests is decided by both, and a difference fails the test.
- **The reference compiler.** A generator writes small programs of borrows in Snello and in Rust, and the verdicts are compared, the rules above that are Snello's own set aside. It runs on a developer's machine, since the repository does not install Rust.
- **Debug runs.** Every accepted generated program is built with `-debug` and run, which stops at a read of freed memory.
- **The programs so far**: the matrix of 140 forms and the 280 or so programs of the reviews.
- **Ladders.** Chains, nesting and mutual recursion at growing sizes, with a bound on how the time grows.
- **Every Snello file of the repository**, and the checker's benchmark, against `main`.

## How it is built

Each step is a commit the one after it rests on, and the old checker decides until the fourth.

1. Regions in types and `relate`, with their tests.
2. The relations of each instruction and the four steps, run beside the old checker in tests, with the oracle. Every difference in verdict over the repository's programs is listed and explained.
3. The path-sensitive rules, the caller's side, closures and traits, until each difference is a rule of this note.
4. The new checker decides. The old one's copies, paths, stand-ins and rules for single methods are deleted in the same commit, so that no program is ever checked by a mixture.
5. The specification, the book and `10-borrow-checking.md`.

If step 2 shows a difference this note does not explain, the note is changed first, and agreed, before the code goes on.

## What it costs

Nothing at run time: the form the compiler emits from does not change. A body that holds no borrow is not looked at, as today. For one that does, the work grows with its regions, which are its types', its relations, which are its instructions', and its points; no step copies loans behind borrows, so none multiplies. Whether it is as fast as the checker in use is measured at step 2, on the checker's benchmark, and the fourth step waits on it.

## Memory safety without a collector

The argument is the published one. A loan is in scope wherever a value that could reach it may still be used; a relation is made wherever a value goes, since both come from typing; and no access that would change or free a place is accepted while a loan of it is in scope. Nothing is counted, flagged or kept at run time. What the old checker had to get right at every instruction is here one function, `relate`, and one check at the caller's side.
