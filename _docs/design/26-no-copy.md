# `NoCopy`: a type that is never copied

Status: built.

## The problem

A value of a type that owns nothing is copied: a number, an enum of numbers, a struct of them. That is the right default for a `Point`. It is wrong for a few types, and nothing in the language lets one say so.

`sync.Atomic<T>` is one. Two copies of an atomic would each hold a value of their own, so it carries a field for no other reason than to stop the copy:

```go
struct Atomic<T: Send + Clone + Eq> {
	value T
	kind  [0]*T // holds nothing: it keeps an Atomic from being Copy, and makes it Send as T is
}
```

A pointer is never copied, so neither is an array of pointers, even of none. It works, and three things are wrong with it:

- **A reader cannot tell what the field is for.** `Deque` and `Mutex` have the same field, for another reason.
- **A program meets the same need** and has no plain way to meet it. A ticket meant to be used once is used twice, and nothing is said:

```go
struct Ticket { number int }

func use(t Ticket) { fmt.Println("used", t.number) }

t := Ticket{number: 7}
use(t)
use(t) // accepted: the ticket is copied
```

- **Its comment gives a second reason that is not one.** `value T` already decides whether an `Atomic` may go to another task.

None of this is a question of memory safety. What is copied owns nothing, so an unwanted copy gives a wrong answer and never a use of freed memory.

## The decision

**A type that lists `NoCopy` is never copied: it moves.** The defaults of every other type stay as they are.

```go
struct Atomic<T: Send + Clone + Eq> impl NoCopy, Opaque { value T }

struct Ticket impl NoCopy { number int }
enum Key impl NoCopy { Red; Blue }
type TicketID int impl NoCopy
```

`NoCopy` is a predeclared trait with no method, listed after `impl` as `Drop` and `Opaque` are. The rules:

| | |
|---|---|
| Who may list it | a struct, an enum, and a type declared with `type`, generic or not |
| What holds one | moves too: a struct with such a field, an option, an array or a tuple of one |
| A trait that refines it | makes each type that lists that trait `NoCopy` |
| With `Copy` | refused, `Ticket does not implement Copy: it implements NoCopy` |
| With `Drop` | allowed, and changes nothing: a type with a `Drop` moves already |
| With `Clone` | allowed: a clone is asked for by name, and only the silent copy is refused |
| `Eq`, `Send`, the zero value | as they would be without it |
| `Word` | never: a word is read by copying it. An `Atomic` of a `NoCopy` type takes its lock form |
| A type declared over one, `type Other Ticket` | copied unless it lists `NoCopy` itself, as it lists `Eq` for itself. `Other(t)` takes the ticket. An `Other` is then copied, and each copy converts back to a ticket: a program can make two by name, as it can with a second literal. What no other package may make is an `Opaque` struct |

A program that declares a `NoCopy` of its own keeps it: its name hides the predeclared one, as with every predeclared name.

## What the compiler says

The errors are those of any value that moves. Three texts change:

- **Why it moved.** `moved here, since a Ticket is not copied` becomes `moved here, since a Ticket is NoCopy`.
- **A bound that wants `Copy`.** The advice today would be `list Copy on Ticket`, which is refused in turn. It becomes the reason, `it implements NoCopy`, and for a type that holds one the field, `field ticket has type Ticket, which is not Copy`: a type that could be `Copy` is, so there is nothing to list.
- **The offer of a clone.** A type declared over a number has the number's `Clone`, so the compiler would offer `use(k.Clone())`. It offers that for a `NoCopy` type only when the type lists `Clone`.

## What goes from the library

| Field | After |
|---|---|
| `Atomic`'s `kind [0]*T` | removed: `Atomic` lists `NoCopy` and `Opaque` |
| `Mutex`'s and `RwLock`'s `boxType [0]*box<T>` | removed: it decides nothing of the lock |

The field also kept an `Atomic`, and a `Counter`, which holds one, from having a zero value, since an array of pointers has none. `sync` says that one comes only from `NewAtomic` or `NewCounter`, so `Atomic` lists `Opaque` as well, which says it by name.

The locks do not need `NoCopy`. `Mutex<T: Send>` asks for a `T` that may go to another task before the field is looked at, and its `Drop` keeps it from being copied. With the field taken out, a lock on an `rc.Rc`, on a slice of borrows and on an unbounded `T` is refused with the message it has now, and a lock still moves. A type a program declares over a lock, `type M sync.Mutex<int>`, is copied and has a zero value without the field; it is no lock: it has none of the lock's methods, and though a borrowed lock may be read as an `M`, an `M` never becomes a lock.

### The one use that stays

`Arc`, `Rc`, `Weak`, `Deque`, `btree.Map` and `Buffer` keep a field of this kind, and copying is not why. Each owns values it reaches by an address held as an `int`, and accepts any `T`. Without the field the compiler would see a number, and let a `Deque` of `rc.Rc` go to another task, where two tasks could change one count at once. **There the field is a matter of memory safety.** An array of no pointers takes no memory, and has these effects:

| Effect | Why |
|---|---|
| the struct may go to another task only when `T` may | an array is `Send` as its element is, and a pointer as what it points to |
| the struct cannot be made over a borrow | a pointer cannot hold one |
| a type may hold a `Deque` of itself | a pointer ends the recursion, where `[0]T` would be refused |

With `Atomic` and the locks gone from the list, the field has one purpose wherever it is met: it names the type behind an address. `05-standard-library.md` says so once, in a section of its own, and each field's comment says which values its address leads to.

## Every type's defaults

No document gave these in one place, and one was wrong: the comment of `Copy` in `std/builtin`, which an editor shows, said a struct is `Copy` when it lists it, where the specification and the compiler say when every field is. The comment is corrected, and [the specification](../spec/08-ownership.md#what-each-type-has) has the table.

## What it costs

- **No program breaks.** With the trait added, `Atomic` listing it and the three fields gone, in a trial copy of the compiler, every test package of `std`, `x` and Larder checks, 107 of them, and so do the 159 programs of the examples and the backend's tests. The tests of `std/sync` pass.
- **One more trait to learn**, which few programs need: `Atomic` is the only type of `std` that lists it.
- **Forgetting it is silent.** The value is copied and the compiler says nothing. It is not a fault of memory, as above.
- **Nothing at run time.** The field took no memory, and a move writes the bytes a copy does.

## What others do

- **Swift** copies by default, and a type refuses with `~Copyable`. This is the same choice.
- **Rust** moves by default, and a type asks to be copied, `#[derive(Copy, Clone)]`.
- **Go** has no such rule in the language. Its library marks a type with a field, `noCopy`, that a separate tool, `go vet`, looks for.

## What was considered

- **A struct is copied only when it lists `Copy`.** It gives copying the rule `==` has, needs no new trait, and an author who forgets is told at the second use. It breaks programs written for 0.1.0. It needs a rule for generic structs, since `struct Pair<A, B> impl Copy` is refused today and an unlisted `Pair<int, int>` is copied. And it does nothing for an enum or a type over a number. Of 104 structs in `std`, the examples, `x` and Larder that are copied without listing it, 10 would have to; the cost is small there and unknown elsewhere. What it adds is a reminder, and that is not worth breaking a program for.
- **Document the field and change nothing.** A program would learn that a type is kept from being copied by an array of no pointers.
- **An empty `Drop`.** It stops the copy, and it is another trick: it says a value has something to give back when it has not, and it takes the zero value away.
