# Negative programs

Programs the checker must reject. Each breaks exactly one rule and carries exactly one `// ERROR "text"` comment on the line the error is reported at; the checker's message for that line must contain the text, and no other line may produce an error. This is the form the Go compiler's errorcheck tests use and the form `compiler/parser/testdata/errors/` already uses for syntax errors.

Every file's header comment states the rule it breaks and the idiom that fixes it, so the file doubles as documentation of the message. The book's chapters [Ownership](https://snello-lang.org/book/05-ownership/) and [Borrows](https://snello-lang.org/book/06-borrows/) explain the same rules in prose.

## Rules and the programs that test them

Rules are numbered as in `../../../../_docs/design/04-borrows-ref-and-mut.md`; the move rules come from `01-language-design.md` and the task-boundary rules from `03-ownership-across-tasks.md`.

| Rule | Program |
|---|---|
| A moved value is dead | use-after-move, use-after-move-unicode, move-in-branch, closure-moves, use-after-close |
| A move inside a loop happens every iteration | move-in-loop |
| A closure that may run more than once, held or passed, moves nothing it captures; one spawned, deferred or called where it is written runs once and may | closure-moves-twice |
| A spawned task holds no borrow: a printing function, which lends what it is given, is spawned through a closure | spawn-lends |
| Indexing lends; it does not move | move-out-of-slice |
| Nothing moves out through a borrow | move-out-of-borrow |
| A method taking its receiver by value, called through borrows and pointers, takes the value they reach: one that is not Copy cannot leave a borrow, a Copy one is read | value-receiver-not-copy, value-receiver-not-copy-through-pointer |
| `??`, a match, an `if` that binds and `?` take the value they unwrap out of the place: out of an element, which an index only lends, that is a move, refused; through a borrow they lend, and `?` on a borrow of a `Result` refuses to give up an error that is not Copy | coalesce-out-of-element, match-out-of-element, if-binds-out-of-element, try-out-of-element, try-error-through-borrow |
| A partial move ends the whole | partial-move |
| No part leaves a value whose type implements `Drop`, whose `Drop` reads it when the value goes: no move, return or pattern binding by value takes a field or a variant's part out | move-out-of-drop |
| 4. Any number of `ref`, or exactly one `mut` | mut-while-ref, two-mut, two-mut-unicode, two-slots |
| 4. The owner is frozen while borrowed, assigned alone or as one of several values | assign-while-borrowed, move-while-borrowed |
| An array is sliced only where a place holds it | array-slice-temporary |
| A constant bound of a slice of an array is within its length | array-slice-bounds |
| A value holding a `mut` borrow carries it wherever it moves, so what it borrows is frozen until the move | holder-moved |
| 5. A borrow passes on narrower or equal | ref-as-mut (a type mismatch), assign-through-ref, mut-through-ref-receiver, mut-through-ref-argument |
| `mut` lends something that can change: not a constant, a literal or a byte of a string | mut-of-constant |
| A slice method that compares, orders or copies the elements asks it of their type | element-not-eq |
| A type declared over another derives Eq and Clone when what it holds has them, and any other standard trait when the type it is declared over does | declared-over-not-eq |
| Copy and CopyWithin copy elements as their bytes, so the element type is Copy; Copy's source is lent apart from the slice; Text's string borrows the slice while it is used | copy-not-copy, copy-into-itself, text-across-push |
| A number written down is one its type holds | literal-overflows |
| A constant is computed by the compiler: from literals, constants, operators and conversions between number types, in its type's arithmetic, with no overflow, division by zero or fraction lost, and from no constant that leads back to it | const-not-constant, const-overflows, const-cycle |
| A package variable's inferred type is known once its declaration is checked, in the order of the files | global-before-type |
| Only its own package makes a value of an Opaque type, which is a struct that exports no field and is not Reflect | opaque-elsewhere, opaque-declared |
| A type that lists `NoCopy` is never copied, nor is what holds one: its values move, and it is not `Copy` | no-copy, no-copy-with-copy |
| A package variable is made on first use, so one named `_`, which nothing can use, is refused | blank-package-var |
| `panic` takes one message, a string, printed as the program ends; a value of another type is refused, not formatted | panic-not-string |
| Nothing runs before `main`, so no package function may be named `init`, a name that says it runs first | init-func |
| A borrow of a local leaves its function in no tuple, struct, option or result, nested or chosen by a branch; a slice of a local is a borrow of it | literal-borrow-escapes |
| A tuple holds its elements as a struct holds its fields: a closure that borrows a local cannot be put in one | tuple-closure-stored |
| A method whose result borrows its receiver is not used as a value: a call through the value names no receiver for the result to be tied to | method-value-result |
| A pointer holds its value as a field holds its own: a closure that borrows cannot be put behind one, written there or passed to a function that puts its parameter there | closure-in-pointer |
| A return ends a function, so no package variable's initializer holds one, after `??`, in a match arm or in a branch | return-outside-function |
| An if or a match with an owned branch moves the chosen value into a temporary, which no `ref` slot may keep or return; lend each branch instead | branch-temporary |
| An if or a match that gives a borrow gives one from every branch: an owned branch would be moved into a borrow no one owns and never dropped | owned-branch-lent |
| A value an expression makes and lends, a `??` of an owned option, an argument a generic instance takes as a borrow, or a number an if of number literals copies, lives to its statement's end | lent-temporary |
| An assignment writes a place, never a value an expression makes: a call's result, a `??` or an if | assign-to-value |
| A value lends what the values it is made of lend: a local lent to a call whose result is returned, a view of a value made here kept, a generic store of one, a tuple's element that borrows one, an element ranged over or a part matched through a borrow of one, a borrow of a local's own place or field returned through another local or from a closure, a parameter taken by value, a deferred print of what a call borrows of one, a borrow read through a local borrow and kept, a borrow lending its own slot, a borrow pushed into a slice past its owner, a value lent while a field holds a dead borrow, a borrow variable given another value while its slot is borrowed, a `mut` view of a slice returned or kept past its block | lent-through-values |
| The blank name drops what it is given, so a value made there whose `Drop` ends what it borrows, a lock's guard, `var _ = m.Lock()`, is refused | blank-guard |
| A variadic `...T` parameter owns its arguments, a closure that borrows none of them; a `...ref T` one lends them for the call alone, no borrow of them returned; `...` passes a slice to a variadic parameter of the program's alone; a deferred call holds what its variadic arguments lend | variadic-moved, variadic-kept, variadic-lent, variadic-spread, variadic-deferred |
| A field's default is a constant expression of the field's type, one for each name, none for a field of a type parameter, an embedded one or a trait's; a struct that declares a default has no zero value, so a declaration without a value, `make` and a map read are refused, and a positional literal leaves out only the last fields, those with a default | default-not-constant, default-no-zero |
| A conversion between a declared type and its underlying type moves a value that is not `Copy`; a borrow converted is a view, a borrow, which owns nothing to give | conversion-moves |
| A field a loop over a type's parts reaches is lent, never moved; such a loop, written out once per part, takes no `break`, `continue`, `defer` or `select` | reflect-lent, reflect-loop |
| The pieces of a string hold the string, as does a slice they are stored in | pieces-outlive-string, pieces-stored |
| A deferred call holds what a borrow it is given views | defer-holds-view |
| A deferred print or built-in saves a view of each argument, so what it sees is held until the call runs, a Copy value aside, and a variable written `ref v`, which it reads when it runs | defer-printed |
| A closure that captures a view cannot change the place it views | closure-writes-viewed |
| 2. A borrow cannot be stored in a channel or a pointer, nor a closure that borrows anywhere | borrow-on-channel, closure-stored, callback-kept, pointer-of-borrow |
| `Push`, `Insert`, `Extend` and `Copy` through a `mut` borrow of a slice reach the slice, which holds what is pushed | push-through-borrow |
| An operand that is a place is read when its operator or its call runs: no operand after it changes or takes it | operand-changed |
| A deferred call does not change what the function returns a borrow of | defer-changes-returned |
| What a function given to a generic one makes of a value lent to it may hold it: one that lends it a value of its own takes no type that holds a borrow for what is made | made-of-local |
| A method that may keep what an argument borrows in its receiver is no value | method-value-keeps |
| A slice or an array of borrows borrows every owner its elements borrow: it is not used past one, no owner changes while it is used, a view of it holds the slice, it is returned and spawned as a borrow is, a function stores no borrow of another parameter in the caller's, two `mut` borrows of one place are refused in it, a method that stores in it is no value, and it has no zero-valued elements | slice-of-borrows-outlives, slice-of-borrows-owner-changed, slice-of-borrows-view, slice-of-borrows-returned, slice-of-borrows-spawned, slice-of-borrows-into-caller, slice-of-mut-borrows-twice, array-of-borrows-no-zero, slice-of-borrows-method-value |
| A map of borrows borrows every owner its keys and its values borrow: it is not used past one, no owner changes while it is used, whatever makes an entry keeps its key, it is returned and spawned as a borrow is, a function stores no borrow of another parameter in the caller's, and no key is a `mut` borrow | map-of-borrows-outlives, map-of-borrowed-keys, map-of-borrows-owner-changed, map-of-borrows-escapes, mut-borrow-as-key |
| A `mut` borrow of a place that holds a `ref`, an element or a map's value, keeps its container lent `mut` while it is used | mut-slot-of-borrow |
| The index or the key inside a place is evaluated before the place is reached, and what it moves is moved | index-moves |
| 2. A borrow cannot cross a task boundary | borrow-across-spawn, borrow-on-channel |
| A spawn moves what its closure mentions | use-after-spawn, spawn-twice |
| What crosses a task boundary is `Send` | spawn-not-send, channel-not-send |
| Lock-protected data is reached only through a guard, a borrow | guard-across-spawn, guard-of-temporary |
| A Cond's Wait takes the lock again before it returns, so the guard it was lent still holds the lock: the lock cannot be taken again while the guard lives | cond-guard-kept |
| A Cond, a Barrier, a Semaphore and a Lazy hold state no zero value stands in for, so each comes only from its New function | sync-waits-no-zero |
| A Lazy's value is made in one task and lent to every task after, so its type is Send | lazy-not-send |
| A UDPConn and a UnixListener own a socket no zero value stands in for, and SplitHostPort's host and port are views of its argument | net-no-zero |
| The races a task can make: a value used after it was sent, an Arc's value changed, a borrowing closure spawned | use-after-send, mutate-through-arc, borrowing-closure-spawned |
| 3. A returned borrow has one source, and a method's is its receiver: nothing read out of another parameter's value is returned, where it is read or from a local | return-two-borrows, return-local-borrow, closure-returned, return-borrow-through-parameter |
| An iterator over a collection, and every adapter over it, holds the collection's borrow: the collection outlives it and does not change while it lives, and owned data cannot hold it | iter-outlives-source, iter-source-changed, iter-adapter-stored |
| An iterator's items borrow what the iterator borrows, through `ref` borrows, never the iterator itself | iter-next-borrows-itself |
| A method's result borrows its receiver, unless the method keeps its trait's word: an iterator that lists `iter.Iterator` gives items that may be held while the next is pulled, one that lists no trait does not | iter-item-ties-receiver |
| A word-keeping method's result holds what its arguments hold, a parameter taken by value included | word-argument-held |
| A type argument that holds a borrow makes an instance that holds it: not in a map, a channel or a pointer, not hidden in a trait value or a closure by a generic body, and given to an argument lent `mut` by a generic call | generic-owned-borrow, generic-hides-borrow, generic-mut-takes-borrow |
| 1. and 6. A borrow lives inside one function; the owner outlives it | return-local-borrow, closure-returned |
| 6. A local dies at the end of its block, on every path: a borrow of it is not used after, through a variable, a field or a loop's next pass | borrow-outlives-block, borrow-field-outlives-block, borrow-next-pass |
| 6. A block's value does not borrow the block's own local | borrow-out-of-block |
| 6. A `mut` parameter is the caller's: nothing but itself is stored in it, no borrow of its own data, and nothing read out of what another parameter's value holds, unless that one is marked `keep` | borrow-into-caller, borrow-into-itself, borrow-from-another-parameter |
| The value `take`, `replace`, `Pop` and `Remove` give holds what the place held, wherever the value goes and whether the place is a variable or reached through a borrow, and the place holds what `replace` puts in it | take-holds-borrow |
| 6. A value that borrows its own data neither moves nor changes that data while the borrow is used | borrow-of-itself |
| 6. The `ref` borrows a value holds in two parts or more, and what is behind its `mut` ones, are one region: what is read out of any part holds what the whole holds, a part given another lets go of nothing, and what a `mut` borrow in the value points at takes what the value holds where the value is built, whatever is later done with it | value-one-region |
| 5. A value holds a `mut` borrow wherever in it the borrow is, after a `ref` as before one, in a literal, a tuple and a call's result | mut-borrow-beside-ref |
| 6. A closure stores no borrow in a variable outside it, by an assignment or by any call that stores, `Push`, `Extend`, a generic function or a store through a `mut` borrow of it | closure-stores-borrow, closure-stores-borrow-by-call |
| 6. A deferred call borrows only whole variables, one that holds no borrow or a borrow variable, or a field of one, and keeps them until the function returns, when it reaches them | defer-borrows-whole, defer-outlives-block, defer-part-moved |
| The variables declared after a defer are dropped before its call runs, which reaches no borrow of one | defer-later-dropped |
| 6. A deferred call is checked as any call is, by its signature: it stores no borrow the function was given in what another parameter points at | defer-stores-borrow |
| 6. `j += k` through a type's own operator is a call of it, and `j` holds what `k` borrows | operator-keeps-operand |
| What is given for a parameter marked `keep` stays lent while the result, or a `mut` argument that can hold it, is used | kept-borrow-outlived |
| `keep` is written on a named parameter that holds a borrow, where the function has somewhere to keep it | keep-nothing-lent |
| A method keeps no more than its trait's says, and a function no more than the function type it is given for | keep-beyond-trait |
| 6. A closure that borrows is used where it is made | closure-used-where-made |
| The closure a `spawn` runs takes along no closure that borrows | spawn-takes-closure |
| 6. A `Drop` uses what its value borrows, so it must outlive the value | drop-reads-borrow |
| No `nil` | nil-used |
| A package variable is read and lent as `ref` by every task, and never assigned, lent as `mut` or moved out of; its type is `Send` | global-assigned, global-mut, global-moved, global-not-send, global-declared-not-send, global-trait-not-send |
| `?` passes an error into the one variant of the function's error enum that holds its type, or into a trait value; a derived `Error()` needs printable fields; `%+v` prints an error's chain and nothing else | try-ambiguous, try-no-variant, error-unprintable, format-plus |
| A format is checked when the program is compiled: each verb prints the types it is for, the `0` flag pads a number, and a width and a precision are a million at most | format-verb, format-zero, format-size |
| A function takes a `fmt.Args` last and once; a call writes a constant format and its arguments in its place, checked as `Printf`'s; the `Args` lends the arguments and lives in its statement, built by a call alone and never sent to a task | args-last, args-format-constant, args-format-verb, args-kept, args-literal, args-spawned |
| A length parameter, `N: int`, is bounded by `int` alone and given a constant `int`; in a type an array's length is a length parameter or a constant; it is a value in the body, not a constant; a constant index into an array it sizes is held to the length of each instance its package makes; such an array is written empty or made with `make([N]T, v)`, whose element is `Copy` | length-bound, length-arithmetic, length-not-constant, length-kind, length-index, length-array-literal, make-array-copy |
| A bare name in a pattern binds, or names a variant or `true` and `false`; a constant's name is refused, since it would bind and match every value | match-constant |
| A range over an iterator calls `Next` on it: not through a `ref`; one variable, or two for a pair; what it borrows, and the iterator variable itself, are lent for the loop | range-iterator |
| A type's `Drop` runs once, when its value goes: a program does not call it, take it as a value, defer it or reach it through a bound; `_ = v` drops a value early | drop-by-hand |
| A value no variable holds is dropped when its statement ends, with every part of it, a field, an element, a piece, what a pointer it is points at: a borrow of any of them, written with `ref` or made where a borrow is wanted, is not kept past the statement | borrow-of-temporary-part |
| A type that implements `Drop` is a struct or an enum, or a type declared over one, whose live flag is kept beside its fields | drop-not-composite |
| An index trait takes two type arguments, the key's type and the element's | index-trait-args |
| The index traits are listed by a struct or an enum, or a type declared over one: a slice, a map or a string keeps its own index | index-trait-not-composite |
| A type is indexed as a place, `Index`, or as an option, `Lookup`, not both; a bound or a trait asking for both is refused | index-trait-forms |
| `IndexMut` and `LookupMut` lend `mut V`, so `V` is not a borrow | index-mut-borrow |
| `c[k]` is written, or lent `mut`, through `IndexMut`; a type with `Index` alone is only read | index-read-only |
| `c[k]` through `Lookup` is an option, not a place: it is not assigned or changed, and `mut c[k]` is not lent through a `ref` | index-option-place |
| `c[k]` through an index trait borrows the container while it is held and is lent, never moved out | index-trait-borrow |
| `c[k] = v` and `c[k] op= v` evaluate `k` before `v`, so a key that is a borrow stays lent while the value is evaluated | index-key-borrow |
| `match` is exhaustive | missing-arm |
| `?` propagates to the same kind | wrong-question-kind |

The checker handles every program here: nil-used, missing-arm, wrong-question-kind, ref-as-mut, mut-of-constant, element-not-eq, declared-over-not-eq, copy-not-copy, copy-into-itself, text-across-push, literal-overflows, pieces-outlive-string, pieces-stored, defer-holds-view, closure-writes-viewed, the eight move programs, the seven borrow programs of rules 4 and 5, the ten of rule 6 along a function's paths, and the eight escape programs of rules 2, 3 and 6; `handledErrors` in `compiler/types/check_test.go` lists them, and a program not on the list must produce no error. A message about a live borrow ends with both ends of the conflict: `by r at 16:5, used at 18:17`.

## Message conventions

The messages are the plan for the checker, chosen here so that they read the same way across rules:

- A dead value: `use of moved value X`, `use of partially moved value X`, `X moved in a previous iteration of the loop`.
- A move that is not allowed: `cannot move X out of ...`, `cannot move X: X is borrowed`.
- A borrow that is not allowed: `cannot borrow X as mut: <reason>`, where the reason is `X is borrowed as ref` or `X is already borrowed as mut`; `... through a ref receiver` for the receiver case. Passing a `ref` where a `mut` is wanted is a type mismatch: `cannot use X (ref T) as mut T`.
- A write that is not allowed: `cannot assign to X: X is borrowed`, `cannot assign to X through a ref borrow`.
- A `mut` of something that cannot change: `mut needs a place, a variable or a field, element or *p of one: X is not one`; `take` and `replace` name themselves in place of `mut`, and a `mut` receiver reads `M lends its receiver mut, which needs a place, ...`.
- An escaping borrow: `cannot return ...`, `... cannot be returned`, `... cannot be stored`, `a spawned task cannot hold a borrow`, `a channel cannot carry a borrow`, `a pointer cannot hold a borrow`.
- A value that is not `Send`: `cannot spawn with X: <why>`, `a channel cannot carry T: <why>`, where the reason names the part that stops the crossing: `rc.Rc<int> stays in its task`, `ref T is a borrow`, `Shape does not refine Send`, `T is not bounded by Send`.
- A signature that cannot be written (`return-two-borrows`) is reported on the `func` line; a statement that breaks a rule is reported on its own line. An error in a type does not cascade: the line after `map[string]ref string{}` is not reported again.
- Rule 4 is checked after the arguments of a call are evaluated, so `v.Push(v.Len())` is accepted (`04-borrows-ref-and-mut.md`, ordering rule); no negative program tests the call itself.

The programs assume the call-site rule from `05-standard-library.md`, "The call-site rule": an owned value passed to a `ref` parameter is borrowed without a keyword, `mut` is written when the argument is an owned place, and a borrow variable is passed on as itself with no keyword, since its mode is part of its type (`bump(a, b)` in `two-mut`, `push(xs)` in `ref-as-mut`).

The checker reports both ends of a conflict, the use and the move, or the two borrows, as Go reports both uses of a redeclared name. The annotation names only the line the error is anchored at.
