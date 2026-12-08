# Borrow checking along paths

Status: implemented, in `compiler/types/flow.go`. This note says how the checker decides where a borrow is live: along the paths a function can take, not by the order of its lines. The rules it checks are those of `04-borrows-ref-and-mut.md`; this note is how their liveness is computed, and the rules that computation adds.

## Why paths

A borrow lives from its creation to its last use (rule 1), and while it lives its owner may not be changed, moved or dropped (rules 4 and 6). Deciding "while it lives" from source positions, a borrow held by `r` live at an access when `r` is used at a later position in the file, is simple, and wrong both ways, since positions are not paths.

It accepts programs that read freed memory, which only a `-debug` build would catch at run time:

```go
r := ref s
{
    t := "b".Clone()
    r = ref t
}
fmt.Println(*r)          // t was dropped at the brace
```

```go
for i := 0; i < 2; i++ {
    fmt.Println(*r)      // the second pass reads the t of the first
    t := "loop".Clone()
    r = ref t
}
```

And it refuses a correct program, since the use is at a later position though no path reaches it after the write:

```go
r := ref s
if cond {
    s = "b".Clone()      // fine: no path reaches the read after the write
} else {
    fmt.Println(*r)
}
```

## The decision

The checker records, as it walks a function, a small graph of what happens in it, and decides every borrow's liveness on that graph at the function's end. A borrow is live at a point when some path from that point reaches a use of it. This is how Rust's borrow checker has decided liveness since its non-lexical lifetimes, on its control-flow graph; and it is the computation the Go compiler's `cmd/compile/internal/liveness` makes over its SSA blocks to find the variables live at each call. Nothing is written in the program: the graph is the checker's.

## The graph

A function's body is cut into blocks, straight runs of events, joined by the edges control can take:

| Construct | Edges |
|---|---|
| `if`, `match`, `??`, `select`, `&&`, `\|\|` | from the point before to each arm or case, and from each arm that does not leave to the point after; an `if` with no `else`, and the left side of `&&` and `\|\|`, also go straight past |
| a match guard | from the guard's end into its arm, and on to the next arm, which runs when the guard is false, dropping what the pattern bound on the way |
| a loop | into its head, where each pass begins, then its test, then its body, then back to the head; out from the test, before any of the body; a `for` loop's post statement between the body's end and the head |
| `break`, `continue` | to the point after the loop, or to its post statement or head |
| `return`, a `?` that returns, a call that never returns, `panic` | nowhere, after dropping what every open block declares: nothing after them is used |

A match that binds a part of its value by value moves the value before any arm runs, so the move is recorded where the arms begin; an if-binding moves it before its binding holds it, the same way, so `if p := o` with `o` an option of a `mut` borrow binds what `o` held instead of colliding with its own binding.

A value is made before it is stored, and its loans are taken with it. When a value reads a variable the statement gives a value to or declares, `a = id(a)`, `a, b = b, a`, `h.src = h.src`, `r := r` in an inner block, a holder takes the value's loans before any of the statement's assignments or declarations, and each place copies them from the holder after its own assignment (`carry` in `stmt.go`). Without it the assignment to `a` ended what `a` held before the copy out of `a` ran, so `a` held nothing and a borrow of a dropped local was accepted; and `r := r` read the new `r`, declared by then, instead of the one it shadows. A value that reads no such variable carries its loans directly, as before, and no holder is made. A closure's body is a function of its own, with a graph of its own, which points to the graph of the body it is written in.

An assignment is checked in the order the program runs it, which is the language's: the indexes and keys of its places, then its values left to right, then each store, where the rest of the place, the pointer `*p` reads through, the struct a field is in, the call that gives it, is reached. The typing walk types the place before the value, which takes the place's type as its hint; the order is the lowered form's, which writes the statement as the program runs it and which both passes read (`16-ownership-on-a-lowered-form.md`): a closure's body, which runs when the closure is called, is a form of its own; a branch that leaves inside the place, a `return` or a `?`, never reaches the store, so its instructions are a block of their own. An assignment nested in the place of another is lowered in its place, its value's instructions before its own store and before the outer one. A compound assignment reads its place before the value and reaches it again to store. Several values are made as a call's arguments are, each with what the ones before lend and move in force, and what they lend stays lent to the statement's end, past the stores, so a place a value borrows keeps its value. This is what the borrow checkers of Rust, on its mid-level IR, and Swift, on SIL, have by construction, and what the checker had by hand before the form.

The events, each in its block, in the order the program does them:

| Event | Recorded when |
|---|---|
| use of `v` | `v` or any part of it is read |
| loan: `v` holds a borrow of a place, in the part `path` of `v` | `ref s`, `mut s`, a call whose result borrows, a closure that captures, a pattern bound through a borrow, `h.src = ref t` |
| copy: `v` takes the loans another variable holds | a `ref` borrow read out of a variable or a field, `q := r` or `r = h.src`; a moved `mut` borrow, `q := p`; a closure copied, `h := g` |
| assignment to `v`, or to a part of it | `v = e`, `v.f = e`, and a declaration, which gives the variable its first value; recorded after the value is made, where the store reaches the place |
| access to a place: read, write, move, `ref` or `mut` | the accesses rule 4 checks |
| drop of `v` | where the block that declares `v` ends, on every path out of it, last declared first, as the backend drops |

A borrow lent for one call or statement, and a borrow of a temporary, end with their call or statement and need no graph: they are checked where they are made.

## Three passes over the graph

Each runs once per function, after its walk, to a fixed point, as Go's liveness pass does.

- **Liveness**, backwards: `v` is live at a point when some path from it reaches a use of `v` before an assignment to the whole of `v` or its drop. The drop of a variable whose type runs a `Drop` that may read what it borrows is a use of it there.
- **Loans in effect**, forwards: a loan is in effect at a point when some path from where it was made reaches the point with no assignment to its holder, or to the part of it the loan is in, on the way. A drop ends a variable's life, not what it holds: a value carried out of its block still holds what the block's names held.
- **Variables dropped**, forwards: the variables some path to a point has dropped and not declared again since.

A copy gives its new holder a loan in the part of it that reaches the place, and a path of a loan goes through at most sixteen borrows, its `*` parts, and has at most 256 parts of any kind (`pathLimit` and `partsLimit` in `flow.go`): a copy that would make a longer one is refused, `cannot follow a borrow of a in x: it would be held through more than 16 borrows of x`. A path grows without end only through borrows, since a value nests by value only as deep as its type, so a deep struct is followed whatever its depth. So every function has finitely many loans, and the copies reach their fixed point whatever the program, a place given a borrow of itself included, which without the limit made each round a loan with a path one part longer and never ended; the access paths of pointer analysis are bounded the same way, k-limited after Jones and Muchnick, "Flow analysis and optimization of LISP-like structures", POPL 1979. A refusal, rather than a path cut to its prefix, keeps every `*` the rules of a read through a borrow go by. No place in the repository's programs comes near the limit: `snello check` over every Snello file of the repository gives what it gave without it.

A loan is **live** at a point when it is in effect there and its holder is live there. An access collides with every live loan of an overlapping place, by the kinds rule 4 gives; a drop of `v` collides with every live loan of `v`, which is rule 6; and a loan made of a variable already dropped, a block's value borrowing the block's own local, is refused. Each collision is reported with where the loan began and the use that keeps it live, the first one a path from the access reaches.

## Reading through a borrow

What a variable can reach through another is fixed when it does so. A borrow made of a place that holds borrows itself, a borrow variable or a struct with a borrow field, copies the loans that place holds at that moment, each in the part of the new holder that reaches it, so the new holder keeps them alive whatever the place is given afterwards, and lets go of each as that part is given another value. Two kinds of borrow are kept apart:

- **A borrow of what a borrow variable points to**, `x := r.Get(k)` or `m := cur ?? return`, keeps the pointee lent; `r` itself may be pointed elsewhere, and the old pointee stays lent through `x`. A `mut` one keeps `r` from being used while it lives: `cannot use cur: cur is borrowed as mut by m`.
- **A borrow of the variable itself**, made by a closure that captures it, reads the variable when the closure is called, so the variable may not be pointed elsewhere while the closure lives: `cannot assign to r: r is borrowed by g`.

A store through a `mut` borrow is a store into what it points to: with `m := mut h`, `m.src = ref t` makes `h` hold `t`, and lets go of what `h.src` held before, when `h` is the one place `m` may point to there; a `mut` borrow that may point to one of two places on some path leaves each as it was.

## Where a loan is held

A loan says which part of its holder holds the borrow, a path of the holder's type: `src` of a `Holder`, `r.*.s` of an `Outer`, behind its borrow `r`, where `*` marks the step through a borrow. These rules keep every loan where a read, a store, an assignment or a drop of its holder finds it.

- **A path is written as its holder holds it** (`starredPath`): with a `*` for each borrow it steps through, the variable itself when it is one, `x.items` with `x := ref bag` read as `*.items`, a borrow field, `h.r.s` read as `r.*.s`, a borrow element or a borrow field of one, `hold.items[0].m.s` read as `items.[].m.*.s`, and a variant's field or a tuple's element that is a borrow, `?A.?0.s` read as `?A.?0.*.s`, a variant's name and its field's index taken as one step; a field after an option is its value's, `oh.o.m`, and after a slice its elements', a place being named up to its first element. A part whose type is not known, a pattern's part a place's name leaves out among them, may be behind a borrow, and a `*` is written before it, so that a store goes through whatever is there. A read copies from the written path, and every store goes through it, a final `*` of the store's own included, `*mk.m = v`.
- **A copy between parts of different types holds every loan in the whole part** (`samePart`): an element out of a slice, a part out of a generic call's result, a value made part of a struct of another type, `Wrap{o: Outer{r: ref inner}}`, whose places are lent without the position in the value each sits at. Any part of it a read reaches then finds them; a copy between parts of one type keeps each loan's path. A borrow of a place held in a part that is no borrow holds what the place holds in the whole part, as a copy into it.
- **A read through a borrow skips only the borrow's own loan** (`borrow.own`): the one made where the holder's part is that borrow, `r := ref h`, or a copy of it that kept its path. `x := *r` and `y := r.s` hold what `r` points at holds and not `r`'s loan of `h`; every other loan held there, one a generic call's result or a nested literal gave the whole part, may be what `r` points at holds, and is copied. Two loans of one copy are one loan only when they are alike in every way, the own mark among them, so that a copied loan never takes the mark of an own one.
- **An element read out of a slice of `ref` borrows**, by index, `First`, `Last`, `Pop`, `Remove` or a `range`, **holds what the slice holds**, not a borrow of the slice (`copyElement`, `readsElement`); so does one of a slice of `mut` borrows that `Pop`, `Remove` or a `range mut` takes out. `First` and `Last` on `mut` borrows give a `ref` of the element in its slot, which keeps the slice borrowed while it is read, so that the slot is not given another borrow meanwhile. A `range` through a `ref`, `range ref xs` or `range r.items` with `r` a `ref`, gives each `mut` borrow as a `ref` of its target (`lentPiece`), as an array's range does: the slice still holds the `mut` borrow, and a second `mut` of its target beside it would change what every reader of the slice sees, `view := ref xs[0].items` freed by `*x = Inner{..}` in the loop. A range lends what it walks `mut` exactly when it changes it, by binding a `mut` borrow of each element, or by walking an iterator or a channel, and the place is reached through no `ref`; otherwise `ref`, so that `for i := range q.xs { n += q.xs[i] }` reads `q.xs` in its body (`rangeSource`). That `mut` lend is what makes `view := ref xs[0].items` across `for x := range xs { *x = .. }` a conflict, and a range over a field reached through a `mut` borrow, `range b.items` with `b mut Bag`, lent `ref` before, freed a string `r := ref b.items[0]` still pointed at. Whether a range names each piece or each index is decided once, by the type the program writes (`RangesPieces`), which the backend asks too, past borrows and owned pointers alike.
- **A `mut` borrow read out of a place**, bound out of a variant, a `Result`, a tuple or an option, or taken by `??`, **holds what the place holds** beside its loan of the place: it is that borrow, so a store through it reaches the target.
- **A store through a borrow goes through every `mut` loan held where the borrow is or in a part that holds it**, which is all a store can go through, **and on through each further borrow** the place it reaches is behind (`throughOn`): `mk.m.s = ref u` with `mk := mut k` and `k.m` a `mut` borrow of `h` gives `h` the borrow of `u`, through `k`, as `mb.items[0].s`, `w.o.r.m.s`, `hold.items[0].m.s` and stores through a `mut` borrow bound out of an option, a variant, a `Result` or a tuple do. The target takes no loan of itself, which only says where the borrow points. Each step is a pair of the store's copy, made in order and once, as part of the copies' fixed point, so that it is in effect where the store is; a loan it reaches is taken on once, however many stores reach it, and a store's step looks only at the loans its own copy made, so a function's time grows with its loans times the points each is live at, the bound of a dataflow over loans. Timed by `snello check` in Docker's Linux virtual machine on an Apple M1 under macOS 27.2, linux/arm64, one container of 2 GB at a time: 600 stores through two borrows, `mk.m.s = ref u0` to `ref u599`, each `u` its own string, check in 186 ms, and 600 stores through one, `m.s = ref u`, in 132 ms, where the checker before these rules, which followed those, took 6.3 s for 300 and passed 60 s for 600; 600 stores into a field reached through an element, `hold.items[0].m.s`, which it did not follow, check in 286 ms, and 300 in 83; a tower of 16 structs, each holding two borrows of the one below, checks in 290 ms, where it passed 60 s. A store into an element goes through the first borrow of its path (`elementThrough`). `Push`, `Insert`, `Extend` and `Copy` through a borrow anywhere in the receiver's path, `h.r.Push(ref t)` with `h.r` a borrow, are refused, `Push stores it where the checker cannot follow it`.

A loan held in a larger part than it is in holds more, never less, which is as conservative as a coarser path always is. `snello check` over every Snello file of the repository gives what it gave before these rules, each a hole of the checker before them closed; and a matrix of the ways a borrow is bound, a field, an element, a variant, a `Result`, a tuple, an option, a generic result and a borrow of each, each written through by a field and by `*` and each read through, refuses every program among them that reads freed memory, 74 of them, of which the checker accepted 55 before these rules, and accepts every correct one it accepted. Correct programs are refused where a loan is held in a whole part: a store through one `mut` borrow of a nested literal that also holds a `ref` borrow, `W{o: Two{a: mut h1, b: ref h2}}` and `w.o.a.s = ref d`, holds `d` in `h2` as well, since the literal lends both places with its whole value's `mut`; `x := *w.o.r` keeps `inner` itself lent as well as what it holds; and a part of a value given a new borrow, `x.name = ref c` with `x` a generic call's result or an element read out of such a slice, lets go of nothing the whole part holds. Recording for each place a value lends the position in the value where it sits, which would keep `o.a` apart from `o.b` and the parts of a result apart, is the precise form, and changes how every lend is followed; it is considered, for when a program needs it.

## What it refuses

The rules the computation adds, each a refusal of a program that would read freed memory, each as Rust refuses it when no lifetime is written:

| Rule | Example | Message |
|---|---|---|
| A local dies at the end of its block | `{ t := ...; r = ref t }; print(*r)` | `cannot keep a borrow of t in r: t is dropped at the end of its block at 21:5, used at 22:18` |
| A loop's body ends on every pass | a borrow of the body's `t` read by the next pass | `... used in the next pass of the loop at 19:22` |
| A block's value may not borrow the block's local | `x := if c { t := ...; ref t } else { ... }` | `cannot keep a borrow of t: t is dropped at the end of its block` |
| A `mut` parameter is the caller's | `func rename(l mut Label, name ref string) { l.text = name }` | `cannot store a borrow of name in l: l is the caller's, and a signature cannot say that it borrows name` |
| A value holds no borrow of its own data | `v.r = ref v.own`, and `func (v mut V) pointAtOwn() { v.r = ref v.own }` | `cannot store a borrow of v.own in v: a value cannot borrow its own data, which changes or goes with it`, and for the caller's value `... v is the caller's, which may change or free v.own while the borrow is kept` |
| A closure may not store a borrow outside itself | `func() { r = ref z }` | `cannot store a borrow in r from inside a closure: r is declared outside it, and what the closure borrows ends with each call` |
| A deferred call borrows only a whole variable, one that is a borrow or holds none | `defer show(ref xs[0])` | `a deferred call borrows only a whole variable, one that is a borrow or holds none: ref xs[0] is not one` |
| A deferred print views no part of a value the statement makes and drops | `defer fmt.Println(of("d").a)` | `a deferred call reads what it prints when it runs, after the defer statement drops of(...): keep of(...) in a variable first, and print from it` |
| A deferred call keeps those until the function returns | `{ t := ...; defer show(ref t) }` | `cannot keep a borrow of t in the deferred call: ..., and the deferred call runs when the function returns` |
| A closure that borrows is used where it is made | `g := if c { func() { use(s) } } else { ... }` | `a closure that borrows cannot be chosen by if or match, or come out of a block: it is used where it is made, bound with :=, called, or passed to a call` |
| A `Drop` uses what its value borrows | `p := Peek{src: ref s}; { t := ...; p.src = ref t }` | `... used when p is dropped at 5:1, by its Drop` |

A store into the caller's places is followed however it is written, through a copy of the parameter, a literal or a field holding a `mut` borrow: each parameter that carries a borrow holds, in the graph, a borrow of a variable standing for what the caller owns behind it, and a borrow stored into that variable, of anything but itself, is refused. A `mut` parameter may still be changed, and may be given what it held already, `l.text = l.title`. A closure that borrows is used where it is made, bound with `:=`, called or passed to a call, so what it borrows is known where it is used; one that borrows nothing goes anywhere. Rust accepts a store like `rename`'s only when a lifetime ties the two parameters, which Snello does not write. A deferred call runs when the function returns or panics, after every other use and before the drop of every variable declared before it, so it may borrow them; it borrows only whole variables: one that holds no borrow may be read and changed before then, and only moving or dropping it collides; a borrow variable, the `mut` receiver of `defer s.cleanup()`, is read by the call when it runs, so it may not be pointed elsewhere before, and what it points to is held as the variable is, a write to it colliding as with any borrow, since the view the call saved would see freed bytes: only the deferred call's own whole variable may be changed before it runs (`flowLoan` gives a copied loan none of that leave). An argument passed as `any`, `defer fmt.Println(t)`, is held by its own type (`deferView`): a whole variable as every argument is, and a view made for the call, `defer fmt.Println(s.Trim())`, by the places it is lent from, held until the function returns, since nothing else reads it. A type with no `Drop` anywhere in it borrows only until its last use. A slice of borrows, which a program cannot write and `Split`, `SplitN`, `Fields` and `Lines` give, holds what its pieces borrow, as a struct with a `ref` field does; `Push`, `Insert` and `Extend` on one add what they store, as an assignment's target takes what its value holds, and only on a slice a variable owns; a store into an element, `xs[i] = r`, adds what it stores and lets go of nothing, since the checker does not know which element it replaces, and one through a borrow of the slice, `mv[0] = r` with `mv := mut parts`, or through a borrow of a value holding it, `mb.items[0] = r`, is a store through that borrow, which the slice it points to takes, as `m.src = ref t` through `m := mut h` is (`elementThrough`); a `range` over one lends its pieces to the loop, as over a borrow, rather than consuming it. An element read out of one, by index, `First`, `Last`, `Pop` or `Remove`, is a copy of its words, a view's or a borrow's address, into what the slice borrows, so it holds what the slice holds and leaves the slice free, to be grown, given the element back or given a new value while the element lives, as a `ref` field read out of a struct does (`copyElement`, and `readsElement` for the methods, whose `ref T` is the element itself); without it, `x := parts[0]; parts.Push(x)` gave the slice a borrow of itself, and copying it built paths without end. A value read through a borrow, `x := *p`, holds what `p` points at holds and not `p`'s own borrow of it, as a copy of the place would (`sources` says the source was reached through `*`, and `derive` copies the `*` part of the holder's loans, `copyLoans` leaving the borrow variable's own loan behind). A closure's captures are uses of the captured variables where the closure is made (`funcLit`), so a view captured keeps the viewed place lent while the closure may run, and the closure cannot capture that place `mut`.

## How it stays memory safe without a collector

The rules are those of the borrows note; the checker applies them on every path, not on the order of the lines. It refuses a program whenever some path makes an access that collides with a loan live at that point, drops a value a live loan borrows, borrows a value already dropped, or stores a borrow where the function cannot follow it, which is what a use of freed memory or a write behind a reader is; and where following a borrow would need more than the graph, a closure as a value or a deferred call holding a borrow, the language refuses the program outright. Two reviews of the design probed it with programs that read freed memory under the debug build; each is a case of `TestFlowModel`. It accepts some programs a position check would refuse, each one where no path reaches the conflict. Nothing runs when the program does: no check, no count, no flag on a value. Every value still has one owner and is freed by its `Drop` at a point the compiler knows.

## What stays out

- **Across functions.** A borrow lives inside one function, and a call is checked by its signature alone (rules 2 and 3). Which of its parameters a function keeps is the one thing a call learns from the callee's body, decided at the end of the package; the borrows note says how.
- **Annotations.** Nothing is written in the source: where the computation cannot follow a borrow, a store into a `mut` parameter or out of a closure, the program is refused with a message that says what to write instead.

## What it costs

A function's graph has a block per branch and loop, and the passes go over its blocks once, in the order the blocks were made, which is the order control reaches them when there is no loop, and to a fixed point when there is one, with a bit set over the function's variables and another over its loans; a body that holds no borrow is not solved at all, and the graphs are kept for reuse. On the checker's benchmark over the examples, `BenchmarkCheck` in `compiler/types/check_test.go`, a check takes about 330 µs against 200 µs before, with 2,142 allocations against 2,145 and 135 KB against 139 KB: the time is the passes over each body that holds a borrow, and an access recorded for each read once a body holds one; a use is recorded only of a variable whose type can hold a borrow, and no access before the body's first borrow outside a loop, where no later borrow can reach it.

## In the code

The passes run on each body's lowered form, `16-ownership-on-a-lowered-form.md`: `compiler/types/formborrows.go` builds the graph of `flow.go` from the form's blocks, with the form's instructions as its events, and solves it at the body's end, a closure's body under its function's graph; `formmoves.go` is the move pass over the same form. `borrow.go` keeps the collisions, the access kinds and the messages, tells a borrow read out of a place from one lent by it (`sources`), and holds the recorders the pass calls per instruction, `holdValue`, `derive`, `storeHolds` and `deferHolds`, with `storedElement` in `formborrows.go`; `flowParams` and `checkEscape` in `flow.go` follow a store into the caller's places, `copyLoans` gives a copy the loans of its source in the parts that reach them, and `throughEnds` lets a store through a borrow end what the place held; `formlends.go` follows what a value lends back through the instructions that make it, the places and the temporaries a borrow in it is of, for the escape check, the rule on a borrow of a temporary and what a binding or a deferred call holds; `escape.go` follows a returned borrow through the loans in effect at the return, from the form's return instruction. `dropReads` in `predicates.go` says which types' drops read what they borrow. The typing walk of `stmt.go`, `expr.go` and `match.go` decides types alone, and the lowering, `lowering.go` and the files beside it, writes what each statement does in the order it runs. `TestFlowPaths` and `TestFlowModel` in `flow_test.go` test the graph edge by edge and case by case, `TestFormBorrows` in `formborrows_test.go` the pass over the form, `TestLends` in `formlends_test.go` what a value lends, and the programs of `testdata/errors` each rule with its message, `evaluation-order.snello` those the order of evaluation decides.
