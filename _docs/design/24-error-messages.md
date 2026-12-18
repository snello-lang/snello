# Error messages

Status: built.

An error should leave the reader with one thing to do. So every error has three parts: what is wrong, why, and what to write. When the compiler can correct the program, it shows the corrected lines, and it has checked them first.

## 1. The two forms of an error

An error has a message of one line, `Error.Msg`, and a detail, `Error.Detail`. The message says everything in one sentence and names places by line and column. It is for tools, and for an editor that shows no related information. The refused programs under `compiler/types/testdata/errors` hold the checker to it. The detail is what a person is shown, in the terminal and in the editor. The two are written apart, so that one can be improved without touching the other.

```go
type Detail struct {
	Head   string          // what is wrong, in one sentence
	At     *token.Position // where the mistake is, when it was noticed later
	Of     string          // the source text to underline there
	Label  string          // what is said under it
	Marks  []Mark          // the other places that explain the error
	Why    string          // the rule, when no mark shows the reason
	Fixes  []Fix           // the corrections that might work
	Write  string          // the code to write, with ... for the parts to choose
	Advice string          // what to do, in words
	Holes  []Fix           // edits that leave a part to fill in, for an editor
	Cause  ErrorList       // for an import, the errors of the package
	Told   bool            // an earlier error already says this
}
```

An error with no detail is shown from its message, which is written as `headline: reason; instruction`. `explain.Tell` splits it into those parts.

## 2. The rules of a text

1. The headline says what is wrong in the program's own names: `b is used after it was moved into take`. It uses no word that the book does not teach.
2. The marks say why. One is on the error. The others are on what decided it: the parameter that says `ref`, the field that has another type, the case that is missing.
3. `why:` gives a rule of the language, only when no mark can show it.
4. `fix:` shows the corrected lines, with what is new marked. There are at most two. The second, `or:`, is for another intention.
5. A fix is never a guess. It is shown only once it is proved. It never makes up a value, the handling of an error or the body of a function: that would compile and do the wrong thing.
6. A fix that compiles and does something else than the program says is not offered at all. Section 4 lists the cases.
7. `write:` shows the form when a part of it is the programmer's to choose, marked `...`.
8. One mistake gives one error. A name that is not defined is not refused again at each use, and a type that lacks two methods is refused once, with both. The checker still reports each, and marks the later ones `Told`.
9. A package that does not compile is told by its own errors, in place of the import's.

`TestEveryRefusal` checks that every error of the refused programs says what to do, in words or as the code to write: a fix is shown only once it is proved, so it cannot be all an error has. `TestTold` holds the whole text of one program for each kind of mistake, under `compiler/explain/testdata`.

## 3. How a fix is proved

The checker offers the fixes that might work, the likeliest first, and does not decide whether they do. `fix.Prove` applies each in memory and checks the program again. A fix is kept when:

- its error is gone;
- no new error is on a line the fix wrote;
- there is no new error of the same stage or an earlier one.

The third condition is there because an error can hide another. A file that does not parse is not typed, and a body with a type error is not checked for moves. So a fix that breaks the types would seem to remove a move error. Each error records its stage, `Syntax`, `Types` or `Flow`, for this.

**A fix that gives a value away is held to more.** Where a borrow is written and the value itself is required, as in `take(ref src)` for a function that takes a `string`, the first fix writes `take(src)`, which moves `src`. A use of `src` after that is refused in a later stage and on another line, so the three conditions would keep the fix. Such a fix is marked `Moves`, and it is kept only when the check finds no new error at all, and no error of syntax or of types anywhere: a function with a type error is not checked for moves, so a later use of `src` in it would go unseen. With `src` used afterwards, or the call in a loop, only the copy is shown, `take(src.Clone())`. An error that the first one was hiding holds the fix back too, since the check cannot tell it from one the fix made.

A file that does not parse is not checked any further. So a fix of a syntax error is judged with the other syntax errors fixed too, and is not shown when one of them has no fix.

This settles questions the checker cannot answer where it stands. Whether a function can borrow a parameter depends on its body. The compiler need not work that out: it changes the parameter to `ref` and checks.

**Each fix is checked alone.** An earlier form applied the fixes of all the errors together, to check once. It was unsound: the fix of one error can remove another, whose own wrong fix then seems to work. The checks run at the same time instead, one for each processor.

**The cost** is paid by a refused program only. On an Apple M1, macOS 27.2, with a compiler built by Go 1.27.5, the median of 7 runs:

| Package | Compiles | With three errors |
|---|---|---|
| Larder | 85 ms | 228 ms |
| `x/http` | 131 ms | 389 ms |

The fixes of the first eight errors are proved, and the first hundred errors are explained from their surroundings. The checks that prove a fix explain none. This keeps the cost of a program with many errors in proportion to its size. For a program that compiles, the checker does the same work as before, with the same allocations.

## 4. What a proof does not show

The check proves that a fix compiles, and not that the program then does what its author meant. So four rules decide whether a fix is offered at all. Where one does not hold, the error says in words what to do.

- **An edit touches a name only when the checker knows what it refers to.** Two functions, two variants, or a function and a variable, may have the same name, and a body that is not checked yet says nothing about which is meant. So a parameter is changed to `mut` only when every call of the function is known. A misspelled name is corrected at every use only when nothing in the declaration has that name, and otherwise only where the checker found it undefined. A variable that a fix declares gets a name that nothing around it uses.
- **Only plain data is lent in place of being given away.** A function that takes a file by value may be what closes it. Making its parameter a borrow compiles, and the file stays open. So the fix is for numbers, text and collections of them, and never for a value with a `Drop` in any part, behind a pointer or not, nor for one that may hold anything: a type parameter, a trait value, a function or a channel.
- **A value is made earlier only when nothing before it can tell.** A temporary gets a statement of its own when nothing in its statement could be changed by it: what comes before it is a literal or the name of a function or a type, or, when the temporary uses no variable of the function, a variable or a field. One in an arm of a `match`, after `&&` or in a loop is not always made, and stays where it is.
- **Nothing is hidden.** A `Result` is not turned into text or a condition. A function is not made to return an error when the package leaves the result of a call unused, defers or spawns one, or uses the function as a value. A closure that changes a variable gets no copy of it, since the changes would be lost.

`TestTold` has a program for each case, under a name that begins with `nofix-`, and fails when a fix is shown for one.

## 5. Where a fix's text comes from

An edit names the text it replaces, as `ast.Source` writes it, and where it begins. `fix.Extent` finds its end by comparing tokens, so the spacing in the file does not matter. The syntax tree therefore needs no positions for the ends of expressions, which every program would pay for. An edit whose text is not found, or that would delete a comment, is not made.

## 6. Syntax errors

The parser reports the first token that cannot follow the ones before it. The mistake is often before that token: `while x > 0 {` is refused at `x`. Once a file has failed to parse, `compiler/parser/tell.go` reads the line of each error again and looks for a word that is not part of the language, a bracket that is not closed, or another way of writing a declaration, a loop or a choice. The parser itself is unchanged, so a file that parses costs nothing more.

## 7. Compared with Rust

Rust's compiler set the standard this is measured by: several places marked on the program, a reason, and a suggested change. It attaches to each suggestion a level of confidence chosen by its author, and prints it without compiling the result. Snello compiles it first, so a suggestion that does not work is not shown. Where a value has to be chosen, Rust offers a placeholder that compiles, `todo!()`; Snello shows the form with `...`, and the program stays refused until the choice is made. Rust's errors have codes with a longer explanation to look up; Snello's have none, so that the message has to be enough.

## 8. Sources

- Barik, Ford, Murphy-Hill and Parnin, [How Should Compilers Explain Problems to Developers?](https://www.microsoft.com/en-us/research/publication/how-should-compilers-explain-problems-to-developers/), ESEC/FSE 2018: developers preferred messages that give grounds for what they claim, and accepted weaker ones that offered a resolution.
- Barik and others, Do Developers Read Compiler Error Messages?, ICSE 2017 ([summary](https://neverworkintheory.org/2021/09/20/do-developers-read-compiler-error-messages.html)): reading error messages took 13 to 25 percent of the time of a task, and was as hard as reading code.
- The [Rust compiler's guide to diagnostics](https://rustc-dev-guide.rust-lang.org/diagnostics).
