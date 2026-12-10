# Statements

Statements control execution. A function's body is a block, whose statements run one after another, in the order they are written, unless a statement sends control elsewhere.

```ebnf
Statement  = Declaration | SimpleStmt | EmptyStmt | Block | IfStmt | ForStmt | SelectStmt |
             ReturnStmt | BreakStmt | ContinueStmt | DeferStmt | SpawnStmt .
SimpleStmt = ExpressionStmt | SendStmt | IncDecStmt | Assignment | ShortVarDecl .
```

The keyword a statement begins with decides its kind. A statement that begins with no keyword is a simple statement, whose kind is decided by the token after its first expression, or after its list of expressions: `:=`, `=` or an assignment operator, `++` or `--`, `<-`, or none. A statement that begins with a token no statement begins with is refused, `expected statement`; a type, a struct, an enum, a trait, a function and a method are declared at the top level alone, and a declaration of one in a block is refused with that message ([declarations](05-declarations.md#source-files)).

<!-- spec: statements -->
```go
type Celsius f64 // ERROR "expected statement, found 'type'"
```

## Blocks

```ebnf
Block         = "{" StatementList "}" .
StatementList = { Statement ";" } .
```

A block is a list of statements in braces, which run in order. Each statement of the list ends with a semicolon, which is nearly always the one inserted at the end of its line; two statements on one line are separated by a `;` written out, and the last before a `}` on the same line needs none ([semicolons](02-lexical-elements.md#semicolons)). A block written as a statement is a block of its own, inside the block it is written in: what it declares is in scope to its end, and is dropped there ([blocks](05-declarations.md#blocks), [drops](08-ownership.md#drops)).

<!-- spec: statements -->
```go
total := 0
{
	step := 2
	total += step; total++
}
_ = total
_ = step // ERROR "undefined: step"
```

## Terminating statements

A *terminating* statement is one after which control never reaches the statement that follows it:

1. a `return`, a `break` or a `continue`;
2. an expression statement whose expression gives no value: a call of `panic` or of another function that never returns, or a `match` each of whose arms ends in a terminating statement or is such a call;
3. a block whose statement list ends in a terminating statement;
4. an `if`, of either form, with an `else`, whose block and `else` both end in a terminating statement;
5. a `for` with no condition and no range clause that no `break` leaves;
6. a `select` each of whose cases ends in a terminating statement, and so a `select` with no case.

A statement list ends in a terminating statement when its last statement is one. A function with a result must end its body with a terminating statement: one whose body can reach its closing brace is refused, `missing return at the end of the function`. A `break` leaves the `for` whose body it is written in, outside any loop inside that body, wherever it stands there: as a statement, as a `match` arm's body, in a `select` case, or on the right of `??` ([break and continue](#break-and-continue)). A statement after a terminating statement is not refused, and never runs.

<!-- spec: declarations -->
```go
func sign(n int) int {
	if n < 0 {
		return -1
	} else if n > 0 {
		return 1
	} else {
		return 0
	}
}

func forever(ch ref <-chan int) int {
	for {
		_ = <-ch
	}
}

func kind(n int) string {
	match n {
		0 => return "zero",
		_ => return "other",
	}
}

func firstPositive(xs ref []int) int {
	for _, x := range xs {
		if *x > 0 {
			return *x
		}
	}
} // ERROR "missing return at the end of the function"

func drain(ch ref <-chan int) int {
	for {
		select {
		case v := <-ch:
			_ = v
		default:
			break
		}
	}
} // ERROR "missing return at the end of the function"
```

## Empty statements

```ebnf
EmptyStmt = ";" .
```

The empty statement is a `;` where a statement begins, and does nothing; like any statement it is ended by a `;`, so it is written `;;`, or `;` before a `}` on the same line, `{ ; }`. A `;` with no `;` after it, alone on a line after another statement, is refused, `expected ';' or newline`. The clauses a `for` leaves out, `for ;; {`, are no empty statements ([for statements](#for-statements)).

<!-- spec: statements -->
```go
count := 1
;;
{ ; }
count++; ;; count++
_ = count
```

## Expression statements

```ebnf
ExpressionStmt = Expression .
```

An expression standing as a statement is evaluated, and the value it gives, if any, is dropped at the end of the statement, as a value no variable holds is ([drops](08-ownership.md#drops)). Any expression may stand as a statement: a call, a receive, a `match` ([match statements](#match-statements)), and an expression whose value nothing reads, `x + 1`.

<!-- spec: statements -->
```go
ch := make(chan int, 1)
ch <- 1
<-ch
len("ignored")
print("printed\n")
```

## Send statements

```ebnf
SendStmt = Expression "<-" Expression .
```

A send statement sends the value of its right operand on the channel its left operand gives. The left operand must be a channel that may send, `chan T` or `chan<- T`, and the value must be assignable to its element type `T`. A value of another type on the left is refused, `cannot send on a value of type`, and a receive-only channel, `cannot send on a receive-only channel`. The channel is evaluated first, then the value; the send then waits until the channel takes it. The value moves into the channel ([moves](08-ownership.md#moves)); what a send waits for, and what it does when no receiving handle of the channel is left, are as [tasks and the memory model](11-tasks-and-memory-model.md) says ([why](../design/00-syntax-conventions.md#a-channel-ends-by-ownership)).

<!-- spec: statements -->
```go
jobs := make(chan string, 2)
jobs <- "first".Clone()
var results <-chan string = jobs
results <- "back" // ERROR "cannot send on a receive-only channel"
count := 3
count <- 1 // ERROR "cannot send on a value of type int"
```

## Increment and decrement statements

```ebnf
IncDecStmt = Expression ( "++" | "--" ) .
```

`x++` adds one to the place `x` and `x--` subtracts one: each is the assignment `x += 1` or `x -= 1` with `x` evaluated once. The operand must be a place that may be assigned ([assignments](#assignments)) of a number type; another type is refused, `++ is not defined on string`. A variable that is a borrow is not a number: its target is changed through it, `(*n)++`, and `n++` is refused, `++ is not defined on mut int`. `x++` is a statement, and gives no value: `y := x++` is refused, `expected ';' or newline, found '++'`.

<!-- spec: statements -->
```go
hits := 0
hits++
ratio := 1.5
ratio--
name := "n".Clone()
name++ // ERROR "++ is not defined on string"
_ = hits
```

## Assignments

```ebnf
Assignment = Expression ( "=" | assign_op ) Expression |
             Expression "," ExpressionList ( "=" | assign_op ) ExpressionList .
assign_op  = "+=" | "-=" | "*=" | "/=" | "%=" | "&=" | "|=" | "^=" | "<<=" | ">>=" | "&^=" .
```

An assignment stores a value in a place. Each expression on the left of `=` must be a place: a variable, a field of a place, an element of a slice or an array that is a place, an entry of a map, which the assignment makes when the map does not hold its key, what a pointer points at, `*p`, what a `mut` borrow points at, `*m`, or the blank identifier `_`. A constant or a literal is refused, `a constant or a literal is no place`, and so is a value an expression makes, a call's result or a field of one, `it is no place, but a value the expression makes, which the statement would drop with what it stores`; a place reached through a `ref` borrow is read-only, `cannot assign to r.x through a ref` ([borrows](08-ownership.md#borrows)). The value must be assignable to the place's type ([assignability](04-types.md#assignability)).

One place on the left takes one expression on the right. A list of places takes a list of values of the same length, `a, b = b, a`, or one value that is a tuple of as many parts, a call returning several results among them, each place taking its part; other counts are refused, `assignment mismatch: 2 names but 3 values`. The places' indexes and keys are evaluated left to right, then the values left to right, then each value is stored, so `a, b = b, a` swaps ([evaluation order](08-ownership.md#evaluation-order)). A value assigned to `_` is dropped there, and the old value of a place is dropped when the new one is stored ([drops](08-ownership.md#drops)). What an assignment moves, and what it lends when the place is a borrow variable, which `=` points at another place while `*m = v` writes through it, are as [ownership](08-ownership.md#moves) says ([why](../design/00-syntax-conventions.md#grammar-rules-decided-by-the-parser)).

`x op= y`, for an operator `op` of `+`, `-`, `*`, `/`, `%`, `&`, `|`, `^`, `<<`, `>>` and `&^`, is `x = x op y`, with the indexes and keys of the place `x` evaluated once: the value of `x` is read, then `y` is evaluated, then the result is stored in `x` ([evaluation order](08-ownership.md#evaluation-order)). A place reached through an index trait, `c[k] op= y`, is the exception: `k` is evaluated, then `y`, then `IndexMut` is called once, and the operator reads and stores through the borrow it lends, one lookup with the key passed once ([index traits](09-traits-and-generics.md#index-traits)). It takes one place and one value, and a list is refused, `+= takes one place and one value`. `y` must be assignable to the type of `x`, shifts included. `+=` is defined on numbers and strings, `-=`, `*=` and `/=` on numbers, and the others on integers, each refused on another type, `-= is not defined on string`; on a type that gives the operator by a method, `op=` calls it as `op` does ([arithmetic operators](06-expressions.md#arithmetic-operators)).

<!-- spec: declarations -->
```go
struct Point { x, y int }

func origin() Point { return Point{x: 0, y: 0} }

func assign() {
	p := Point{x: 1, y: 2}
	p.x, p.y = p.y, p.x
	counts := map[string]int{}
	counts["a"] = 1
	counts["b"] += 2
	var low, high = 1, 9
	low, high = (high, low)
	var mask u8 = 0b1010
	mask &^= 0b0010
	mask <<= 1
	greeting := "hello".Clone()
	greeting += ", world"
	greeting -= "world" // ERROR "-= is not defined on string"
	low, high = 1, 2, 3 // ERROR "assignment mismatch: 2 names but 3 values"
	3 = low // ERROR "a constant or a literal is no place"
	origin().x = 1 // ERROR "it is no place, but a value the expression makes"
	var shift int = 2
	mask <<= shift // ERROR "cannot use shift (int) as u8 in assignment"
}
```

## Short variable declarations

```ebnf
ShortVarDecl = identifier ":=" Expression |
               identifier "," IdentifierList ":=" ExpressionList .
```

A short variable declaration declares a variable for each name on its left, of the type of the value it takes, and gives it that value: it is a [variable declaration](05-declarations.md#variable-declarations) with values and no type. One name takes one expression, and a list of names a list of values of the same length, or one value that is a tuple of as many parts, which it takes apart, a call returning several results among them; `x := 1, 2` is refused, `expected ';' or newline, found ','`, and a count that does not fit, `assignment mismatch: 3 names but a value of type (int, string)`. Only names stand on the left, `_` among them, which takes its value and drops it; anything else is refused, `non-name on the left side of :=`.

A name already declared in the same block is not declared again: the declaration assigns it its value, which must be assignable to its type. At least one name on the left must be new to the block, else the declaration is refused, `no new variables on the left side of :=`. A name declared in an enclosing block is declared anew, hiding the outer one ([scope](05-declarations.md#scope)). The values are evaluated before any name is declared, so a value reads the names of the enclosing blocks.

<!-- spec: statements -->
```go
pair := (7, "seven")
n, word := pair
count, word := 1, "one"
total := count + n
_ = word
_ = total
first, second, third := pair // ERROR "assignment mismatch: 3 names but a value of type (int, string)"
total := 2 // ERROR "no new variables on the left side of :="
```

## Local declarations

A [constant declaration](05-declarations.md#constant-declarations) and a [variable declaration](05-declarations.md#variable-declarations) may stand in a block as statements, written as at the top level. A local constant or variable is in scope from the end of its declaration to the end of the innermost block that holds it, and a local variable is dropped at the end of that block ([scope](05-declarations.md#scope), [drops](08-ownership.md#drops)). A local variable is assigned, lent and moved as [ownership](08-ownership.md) allows, and the rules of [package variables](05-declarations.md#package-variables) are a package variable's alone.

<!-- spec: statements -->
```go
const limit = 3
var seen int
var name, size = "snello", 6
for seen < limit {
	seen++
}
_ = name
_ = size
```

## If statements

```ebnf
IfStmt = "if" ( [ SimpleStmt ";" ] Expression | Pattern ":=" Expression ) Block
         [ "else" ( IfStmt | Block ) ] .
```

An `if` statement runs its block when a condition holds, and its `else`, when it has one, otherwise. The condition is an expression of type `bool`; another type is refused, `cannot use size (int) as bool in condition`. A simple statement before the condition, ended with `;`, runs first. The `if` is a block of its own, which holds the names that statement declares: they are in scope in the condition, the block and the `else` ([blocks](05-declarations.md#blocks)). A header with no condition is refused, `expected condition`, and a statement where the condition stands, `expected a condition, found a statement`.

In the header, a `{` after a name opens the block, so a composite literal there is written in parentheses: `if p == (Point{x: 0, y: 0}) {` ([why](../design/00-syntax-conventions.md#grammar-rules-decided-by-the-parser)).

<!-- spec: statements -->
```go
size := 12
if half := size / 2; half > 4 {
	print("large\n")
} else if half > 2 {
	print("medium\n")
} else {
	print("small, half is ", half, "\n")
}
if size { // ERROR "cannot use size (int) as bool in condition"
}
```

An `if` whose header is a pattern, `:=` and an expression, with `{` right after, *binds*: the expression is an option, `T?`, and when it holds a value that the pattern matches, the pattern's names are bound to that value's parts and the block runs; when it is `None`, or the value does not match, the `else` runs, when there is one. The pattern is matched against the value inside the option, so `if n := find() {` binds `n` to it; a pattern may be a name, `_`, a tuple of patterns, `if (k, v) := entry {`, a variant with its fields, `if Circle(r) := shape {`, or any other pattern a `match` arm takes ([patterns](06-expressions.md#patterns)). The names the pattern binds are in scope in the block alone, not in the `else`. A borrowed option binds borrows of its value's parts, an owned one binds the parts themselves ([patterns and borrows](08-ownership.md#patterns-and-borrows)). An expression of a type that is not an option is refused, `if x := v binds an option; int is not one`, and a list of names or of values, `an if binding has one pattern and one value`. A binding takes no simple statement before it ([why](../design/00-syntax-conventions.md#grammar-rules-decided-by-the-parser)).

<!-- spec: declarations -->
```go
enum Shape {
	Circle(r f64)
	Square(side f64)
}

func find(xs ref []int, want int) int? {
	for i, x := range xs {
		if *x == want {
			return Some(i)
		}
	}

	return None
}

func entry() (string, int)? { return Some(("width", 4)) }

func describe(xs ref []int, shape Shape?) {
	if i := find(xs, 3) {
		print("found at ", i, "\n")
	} else if (key, value) := entry() {
		print(key, " ", value, "\n")
	} else if Circle(r) := shape {
		print("a circle of radius ", r, "\n")
	} else {
		print("none\n")
	}

	if n := 3 { // ERROR "if x := v binds an option; int is not one"
	}
}
```

## For statements

```ebnf
ForStmt   = "for" [ Expression | ForClause | RangeClause ] Block .
ForClause = [ SimpleStmt ] ";" [ Expression ] ";" [ SimpleStmt ] .
```

A `for` statement runs its block, the loop's body, again and again, as its header says:

- with no header, `for {`, without end, until a `break` or a `return` leaves it;
- with a condition alone, `for n < limit {`, before each pass, until the condition is false;
- with a for clause, `for i := 0; i < n; i++ {`, the first simple statement, the *init*, once before the first pass, then the condition before each pass, and the second simple statement, the *post*, after each pass; the condition, when left out, always holds, and either statement may be left out, with its `;`s kept, `for ; n < 6; {`;
- with a range clause, once for each item of what it ranges over ([range clauses](#range-clauses)).

A condition is an expression of type `bool`; another type is refused, `cannot use sum (int) as bool in condition`, and a statement written where the condition alone stands, `expected a condition, found a statement`. The `for` is a block of its own, which holds the names the init declares: they are declared once, for the whole loop, and are in scope in the condition, the post and the body. The body is a block inside it, whose names are declared again on each pass and dropped at its end ([drops](08-ownership.md#drops)); a value moved in one pass is gone in the next unless the pass gives it a value again ([moves](08-ownership.md#moves)). In the header, a `{` after a name opens the body, so a composite literal there is written in parentheses, or with its type written out, as `[]int{5, 3}` ([why](../design/00-syntax-conventions.md#grammar-rules-decided-by-the-parser)).

<!-- spec: statements -->
```go
sum := 0
for i := 0; i < 4; i++ {
	sum += i
}
for sum < 100 {
	sum *= 2
}
for {
	sum--
	if sum < 50 {
		break
	}
}
for ; sum > 40; {
	sum -= 3
}
for sum { // ERROR "cannot use sum (int) as bool in condition"
}
```

<!-- spec: statements -->
```go
for n := 3 { // ERROR "expected a condition, found a statement"
}
```

## Range clauses

```ebnf
RangeClause = [ Expression [ "," Expression ] ( "=" | ":=" ) ] "range" Expression .
```

A range clause runs the loop's body once for each item of the value of the expression after `range`, which is evaluated once, before the first pass. It takes no variable, `for range ch {`, one, or two; a third is refused, `range allows at most two variables`. With `:=` the variables are names, declared for each pass and in scope in the body, `_` among them, and anything else is refused, `non-name on the left side of range :=`; with `=` they are places, assigned at the start of each pass, as an assignment assigns them. Any other operator is refused, `'range' needs ':=' or '='`.

What the variables take depends on what is ranged over:

| Ranged over | First variable | Second variable |
|---|---|---|
| a slice `[]T` or an array `[N]T` | the index, an `int`, from 0 up | the element, a `T` |
| a string | the byte offset the rune starts at, an `int` | the rune |
| a map `map[K]V` | the key, a `K` | the value, a `V` |
| a channel `chan T` or `<-chan T` | each value received, a `T` | none |
| an iterator, whose `Next` gives `U?` | each item, a `U` | none, or the second part of a pair `U` |

A slice, an array or a map is ranged by value, `range xs`, by `ref`, `range ref xs`, or by `mut`, `range mut xs`. By value the loop consumes it, each element moving into the loop's variable, unless it is Copy, when the loop reads a copy ([moves](08-ownership.md#moves)); by `ref` each element and key is a `ref T` and the collection is lent for the loop; by `mut` each element and value is a `mut T` and the collection is lent `mut` for the loop, so that the body changes the elements through them, `*x += 1`, while a map's key stays a `ref K`, since a key changed in place would leave its entry where its old hash put it, `cannot assign to *k through a ref borrow`. A collection that is a borrow, a parameter of type `ref []T`, is ranged as that borrow, its elements borrowed alike; what is lent is held until the loop ends ([borrows](08-ownership.md#borrows)) ([why](../design/00-syntax-conventions.md#ownership-and-borrowing)). A string is lent for the loop, and its runes are copies. An element that is a borrow is handed out itself: a `ref` is copied into the variable, and a `mut` borrow is lent on, as a `ref` when the collection is reached through a `ref`; a slice or an array of borrows is lent for the loop and never consumed, `mut` when the loop names its `mut` elements ([Slices and arrays of borrows](08-ownership.md#slices-and-arrays-of-borrows)). A channel or an iterator held by a variable is lent `mut` for the loop, and one a call makes for the loop is dropped when the loop ends.

A slice and an array are ranged in the order of their indexes. A map is ranged in the order its keys were inserted; storing a new value for a key it holds keeps the key's place. A string is ranged by runes, decoded from UTF-8, `for i, r := range s` giving each rune and the offset of its first byte and `for i := range s` the offsets alone; a byte that does not start a valid UTF-8 sequence gives the rune U+FFFD, and the loop moves on one byte ([why](../design/00-syntax-conventions.md#grammar-rules-decided-by-the-parser)). A channel is ranged by receiving from it, until it has ended and its buffer is empty, which it does when its last sending handle is dropped ([tasks and the memory model](11-tasks-and-memory-model.md)); a send-only channel is refused, `cannot range over a value of type chan<- int`. A channel and an iterator take one variable, and a second is refused, `range over in permits only one iteration variable`. Nothing else is ranged over: an integer is refused, `cannot range over a value of type int`.

<!-- spec: statements -->
```go
xs := []int{10, 20, 30}
for i, x := range ref xs {
	print(i, " ", *x, "\n")
}
for _, x := range mut xs {
	*x += 1
}
for i := range ref xs {
	_ = i
}
for range ref xs {
	print("tick\n")
}
for i, r := range "héllo" {
	print(i, " ", r, "\n")
}
ages := map[string]int{"ada": 36, "alan": 41}
for name, age := range ref ages {
	print(name, " ", *age, "\n")
}
var last int
for _, last = range ref xs {
}
words := []string{"a".Clone(), "b".Clone()}
for _, w := range words {
	print(w, "\n")
}
for i := range 10 { // ERROR "cannot range over a value of type int"
}
```

### Iterators

An *iterator* is a value of a declared type that has a method `Next` with a `mut` receiver, no parameters and no type parameters, returning an option, `U?`. No trait names an iterator: a type is one by this method alone. A range over an iterator calls `Next` before each pass and runs the body with the item it gives, until it gives `None`. One variable takes the item; two take the two parts of an item that is a pair, a tuple of two, and are refused for any other item, `yields one int at a time, which takes one iteration variable`. `Next` changes the iterator, so an iterator reached through a `ref` cannot be ranged over, `Next changes the iterator, which a ref lends for reading; range over the variable, or mut of it` ([why](../design/00-syntax-conventions.md#grammar-rules-decided-by-the-parser)).

A slice of borrows, the type the library gives for the pieces of a string, `strings.Fields(s)`, and which a program writes as `[]ref string`, is no iterator: it ranges as any slice does, one variable the index, `for _, w := range strings.Fields(s)` each piece.

A collection of a program's own is ranged lent through the method that gives its iterator. When the type of `s` has no `Next` but has a method `Iter`, on a borrowed receiver, taking nothing, not generic, and returning an iterator, `range ref s`, and `range s` when `s` is a borrow, are `range s.Iter()`; `range mut s` is `range s.IterMut()`, by a method `IterMut` of that shape, or `range s.Iter()` when the type has none. Such a collection ranged by value is refused, `cannot range over b: a Bag is walked lent, for v := range ref b, through its Iter`.

<!-- spec: declarations -->
```go
struct Countdown { left int }

func (c mut Countdown) Next() int? {
	if c.left == 0 {
		return None
	}

	c.left--
	return Some(c.left + 1)
}

struct Bag { items []string }

struct BagIter { items ref []string; at int }

func (it mut BagIter) Next() (int, ref string)? {
	if it.at >= len(it.items) {
		return None
	}

	it.at++
	return Some((it.at - 1, ref it.items[it.at-1]))
}

func (b ref Bag) Iter() BagIter { return BagIter{items: ref b.items, at: 0} }

func countdown() Countdown { return Countdown{left: 3} }

func walk(b Bag, shared ref Countdown) {
	for n := range countdown() {
		print(n, "\n")
	}

	for i, item := range ref b {
		print(i, " ", item, "\n")
	}

	for n := range shared { // ERROR "Next changes the iterator, which a ref lends for reading"
	}

	for item := range b { // ERROR "cannot range over b: a Bag is walked lent, for v := range ref b, through its Iter"
	}
}
```

## Break and continue

```ebnf
BreakStmt    = "break" .
ContinueStmt = "continue" .
```

A `break` ends the innermost `for` loop it is written in, and control goes on after the loop; a `continue` ends the loop's current pass, and the loop goes on to its post statement, its condition or its next item. A `match` and a `select` are not loops, and catch neither: a `break` in a `match` arm or a `select` case inside a loop ends that loop. There are no labels: to leave an outer loop from an inner one, the loops are written in a function of their own, which the inner loop leaves with `return` ([why](../design/01-language-design.md#what-snello-leaves-out)). A `break` or a `continue` outside any loop is refused, `break is not inside a loop`. Both may stand as a `match` arm's body and on the right of `??` ([the coalesce operator](06-expressions.md#the-coalesce-operator)), with the same meaning. A loop over a type's parts, which compile-time reflection writes out once per part, is left by neither, `break cannot leave a loop over a type's parts` ([traits and generics](09-traits-and-generics.md)) ([why](../design/00-syntax-conventions.md#grammar-rules-decided-by-the-parser)).

<!-- spec: statements -->
```go
tasks := make(chan int, 3)
tasks <- 1
tasks <- 2
for i := 0; i < 10; i++ {
	match i % 3 {
		0 => continue,
		1 => print(i, "\n"),
		_ => break,
	}
}
for {
	select {
	case t := <-tasks:
		print(t ?? 0, "\n")
	default:
		break
	}
}
break // ERROR "break is not inside a loop"
```

<!-- spec: declarations -->
```go
func countFields<T>() int {
	n := 0
	match T {
		struct => {
			for f := range fields(T) {
				if f.name == "skip" {
					break // ERROR "break cannot leave a loop over a type's parts"
				}

				n++
			}
		},
		_ => {},
	}

	return n
}
```

## Return statements

```ebnf
ReturnStmt = "return" [ Expression ] .
```

A `return` ends the function it is written in and gives its result. A function with no result type returns `()`, and its `return` gives no value or `()`. A function with a result returns one value, which must be assignable to the result type, and its `return` without one is refused, `return needs a value of type int`. Several results are one tuple, returned as one value, `return (n, rest)`, or as a variable that holds the tuple: `return n, rest` is refused, `return gives one value, and several are one tuple: write return (a, b)`, and a tuple of another number of parts, `return has 3 values; the function returns (int, string)` ([why](../design/00-syntax-conventions.md#grammar-rules-decided-by-the-parser)). A `return` in a closure ends the closure's call. The value is evaluated, then the function's deferred calls run and its variables are dropped, as [drops](08-ownership.md#drops) orders them; what a returned value may borrow is as [returned borrows](08-ownership.md#returned-borrows) says. A `return` may stand as a `match` arm's body and on the right of `??`.

<!-- spec: declarations -->
```go
func split(s ref string) (int, string) {
	return (len(s), s.Clone())
}

func pass(s ref string) (int, string) {
	pair := split(s)
	return pair
}

func stop() {
	return
}

func count() int {
	return // ERROR "return needs a value of type int"
}

func three() (int, string) {
	return (1, "one", 1.0) // ERROR "return has 3 values; the function returns (int, string)"
}
```

<!-- spec: declarations -->
```go
func both() (int, string) {
	return 1, "one" // ERROR "return gives one value, and several are one tuple: write return (a, b)"
}
```

## Defer statements

```ebnf
DeferStmt = "defer" Expression .
```

A `defer` statement defers a call: the function value, the receiver and the arguments are evaluated where the statement runs, and the call is made when the function that holds the statement returns, or when a panic leaves it ([errors and panics](10-errors-and-panics.md)). The calls a function defers run last deferred first, each once, interleaved with the drops of its variables as [drops](08-ownership.md#drops) orders them; a `defer` that does not run defers nothing. The expression must be a call; another is refused, `expression in defer must be a function call`. What a deferred call may borrow, and for how long, is as [deferred calls](08-ownership.md#deferred-calls) says. A closure deferred where it is written, `defer func() { ... }()`, runs once, and may move what it captures ([closures](08-ownership.md#closures)). A `defer` is not written in a loop over a type's parts, `defer cannot be inside a loop over a type's parts` ([traits and generics](09-traits-and-generics.md)).

A `defer` inside a `for` loop of the function it is written in is refused when the program is built, `the LLVM backend does not support defer inside a loop yet`; a closure called in the loop may defer, its deferred calls running when it returns.

<!-- spec: declarations -->
```go
import "fmt"

func cleanup(name ref string) { fmt.Println("closing", name) }

func work() {
	name := "log".Clone()
	defer cleanup(name)
	defer func() { fmt.Println("done") }()
	for i := 0; i < 2; i++ {
		func() {
			defer fmt.Println("pass", i)
		}()
	}
}
```

<!-- spec: declarations -->
```go
func cleanup() {}

func work() {
	defer cleanup // ERROR "expression in defer must be a function call"
}
```

<!-- spec: declarations -->
```go
func note(name string) {}

func eachField<T>() {
	match T {
		struct => {
			for f := range fields(T) {
				defer note(f.name) // ERROR "defer cannot be inside a loop over a type's parts"
			}
		},
		_ => {},
	}
}
```

## Spawn statements

```ebnf
SpawnStmt = "spawn" Expression .
```

A `spawn` statement starts a new task that runs a call, and goes on at once, without waiting for it. The expression must be a call, of a function, a method or a function value, a closure written in the statement among them; another expression is refused, `expression in spawn must be a function call`, and a call of a built-in, a conversion or a variant, which gives the task no function to run, `spawn runs a function, a method or a function value; spawn a closure that calls it`. The function value, the receiver and the arguments are evaluated in the spawning task, where the statement runs, and move into the new task; the call's result is dropped. Each must be `Send`, and none may be or hold a borrow, nor may the function take one, in its receiver or a parameter, `a spawned task cannot hold a borrow`. A closure written in the statement moves every variable it mentions into the task, and runs once ([closures](08-ownership.md#closures)). A panic in a task a `spawn` statement starts ends the program ([errors and panics](10-errors-and-panics.md)). `spawn` written as an expression, `h := spawn f(x)`, starts the task in the same way and gives a handle on it; the handle, `Send`, tasks and what a spawn orders are as [tasks and the memory model](11-tasks-and-memory-model.md) says ([why](../design/00-syntax-conventions.md#concurrency)).

<!-- spec: declarations -->
```go
enum Event { Tick(int) }

struct Job { id int }

func (j Job) Run() {}

func (j mut Job) Bump() { j.id++ }

func work(id int, out chan<- int) { out <- id }

func start() {
	results := make(chan int, 4)
	spawn work(1, results.Clone())
	job := Job{id: 2}
	spawn job.Run()
	run := work
	spawn run(3, results.Clone())
	spawn func() { work(4, results) }()
	other := Job{id: 5}
	spawn other.Bump() // ERROR "a spawned task cannot hold a borrow"
	spawn len("text") // ERROR "cannot spawn len, a built-in: spawn runs a function, a method or a function value"
	spawn Tick(1) // ERROR "cannot spawn Tick, a variant"
}
```

<!-- spec: declarations -->
```go
func work() {}

func start() {
	spawn work // ERROR "expression in spawn must be a function call"
}
```

## Select statements

```ebnf
SelectStmt = "select" "{" { CommClause } "}" .
CommClause = CommCase ":" StatementList .
CommCase   = "case" ( SendStmt | RecvStmt ) | "default" .
RecvStmt   = [ Expression "=" | identifier ":=" ] Expression .
```

A `select` statement waits until one of several channel operations can proceed, and runs that one and its case's statements. A case is a send statement, or a receive: a receive expression `<-ch` ([receive operator](06-expressions.md#receive-operator)), alone, assigned to a place with `=`, or declaring a variable with `:=`. A receive gives an option, `T?`, `None` once its channel has ended, so the variable a receive case declares is a `T?`. A case is a block of its own, which holds the variable its receive declares, in scope in its statements ([blocks](05-declarations.md#blocks)).

When the `select` runs, the channel of every case, and the value of every send case, are evaluated once, in the order the cases are written. If one or more cases can proceed, one of them is chosen at random; a receive case on a channel that has ended can proceed, with `None`, and so can a send case on a channel no receiving handle is left on, which drops its value. If none can and there is a `default` case, the `default` case runs; with no `default`, the `select` waits until one can. Only the case chosen sends or receives, and then its statements run. A `select` with no case waits forever. A `break` or a `continue` in a case refers to the loop around the `select` ([break and continue](#break-and-continue)). What a `select` waits for, how a cancelled task's `select` proceeds and what it orders are as [tasks and the memory model](11-tasks-and-memory-model.md) says ([why](../design/06-tasks-and-channels.md#the-interface)).

<!-- spec: statements -->
```go
requests := make(chan int, 1)
replies := make(chan int, 1)
done := make(chan (), 1)
requests <- 4
var last int?
select {
case r := <-requests:
	replies <- (r ?? 0) * 2
case last = <-replies:
case replies <- 0:
case <-done:
	print("done\n")
default:
	print("nothing ready\n")
}
_ = last
```

## Match statements

A `match` written as a statement is an expression statement: it runs the arm the value matches, and the value the arms give, if any, is dropped. Its arms, patterns and guards are those of the `match` expression ([match expressions](06-expressions.md#match-expressions)), and so are its rules: the arms cover every value, `match is not exhaustive`, and give one type, so an arm that gives a value beside one that gives none is refused, `match branches have different types: int and ()`. An arm's body may be one statement, written after `=>` and ended by the `,`: an assignment, `x = 1`, an increment, a send, `out <- v`, a `return`, a `break` or a `continue`, each giving `()`, or a block. A `match` is not a loop: a `break` or a `continue` in its arm refers to the loop around it. A `match` none of whose arms gives a value is a terminating statement ([terminating statements](#terminating-statements)).

<!-- spec: declarations -->
```go
enum Command { Add(int); Reset; Stop }

func next() int { return 1 }

func apply(commands ref []Command, out chan<- int) {
	total := 0
	for _, c := range commands {
		match c {
			Add(n) => total += *n,
			Reset => total = 0,
			Stop => break,
		}
	}

	match {
		total > 9 => out <- total,
		_ => {},
	}

	match total {
		0 => next(),
		_ => {}, // ERROR "match branches have different types: int and ()"
	}
}
```

## Switch

There is no `switch` statement: `match` does its work, on a value, `match x { 1 | 2 => ... }`, and with no value on conditions, the first that holds, `match { x > 0 => ..., _ => ... }`. The word `switch` is reserved, and a `switch` is refused wherever it is written, with its header and body, `Snello has no switch: use match` ([why](../design/01-language-design.md#what-snello-leaves-out)).

<!-- spec: statements -->
```go
n := 3
switch n { // ERROR "Snello has no switch: use match"
case 3:
	print("three\n")
}
```
