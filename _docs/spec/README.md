# The Snello Programming Language Specification

Version 0.1.0 of the language, the version a module's `snello.mod` names in its `snello` line.

This is the definition of the Snello programming language: what a program is, what the compiler refuses, and what a program the compiler accepts does when it runs. A program, a second implementation, a tool and a review are held to it. It states rules; the reasons for each, the alternatives weighed and the precedents are in the design notes under [`../design/`](../design/), which each section links. The [book](https://snello-lang.org/book/) teaches the language; where the book and this specification differ, this specification is right and the book is fixed.

## Conformance

*Must*, *must not* and *is refused* state a requirement: a program that breaks one is refused by the compiler, with a message, before anything runs. *May* states a permission. A rule about what a program does when it runs, *panics*, *drops*, *happens before*, is a requirement on the implementation. A program the compiler accepts has the behavior this specification gives it, on every platform the language supports, except where a section says a behavior is the platform's.

Nothing in a program the compiler accepts has undefined behavior, unless it binds C, whose code the compiler cannot see into; [the boundary with C](14-boundary-with-c.md) says what is promised past it.

## Contents

| Section | What it defines |
|---|---|
| [Notation](01-notation.md) | The grammar's notation, EBNF |
| [Lexical elements](02-lexical-elements.md) | Source text, comments, tokens, semicolons, identifiers, keywords, operators, literals |
| [Constants](03-constants.md) | Constant expressions and how they are folded |
| [Types](04-types.md) | Every type, identity, assignability, conversions, zero values, default field values |
| [Declarations and scope](05-declarations.md) | Blocks, scopes, packages, imports, visibility, package variables |
| [Expressions](06-expressions.md) | Operands, operators and precedence, calls, evaluation order, `?` and `??`, `match` |
| [Statements](07-statements.md) | Assignment, `if`, `for` and ranges, `defer`, `spawn`, `select`, `return` |
| [Ownership and borrowing](08-ownership.md) | Moves, `Copy`, `ref` and `mut`, where a borrow lives, returned borrows, closures, drops |
| [Traits and generics](09-traits-and-generics.md) | Traits, implementations, bounds, instantiation, reflection at compile time, attributes |
| [Errors and panics](10-errors-and-panics.md) | `Result`, `Option`, the `Error` trait, what panics and what a panic does |
| [Tasks and the memory model](11-tasks-and-memory-model.md) | `Send`, channels, `select`, the happens-before order, data-race freedom |
| [Packages and modules](12-packages-and-modules.md) | Import paths, the module file, versions |
| [Program execution](13-program-execution.md) | Initialization, `main`, how a program ends, the exit status |
| [The boundary with C](14-boundary-with-c.md) | What a bound function may take and return, and what is promised past it |
| [Implementation limits](15-implementation-limits.md) | Each limit and its value, and the forms the implementation does not build yet |

## Examples

Every example of this specification is a program the tests of `compiler/spec` check with the compiler's parser and checker, and an example the compiler does not hold to it fails them. An HTML comment before each example says what it is:

- `<!-- spec: program -->`: a whole file. It compiles; a line ending in `// ERROR "text"` is one the compiler refuses, with a message that holds the text, and no other line is refused.
- `<!-- spec: declarations -->`: declarations, checked as a file of the package `p`, with the same `// ERROR` form.
- `<!-- spec: statements -->`: statements, checked as the body of a function of the package `p`, with the same `// ERROR` form.
- `<!-- spec: fragment -->`: a piece of a program shown for its shape alone, a token or an expression, which is not checked.

The compiler checks moves and borrows only in a function whose typing it accepts, so a function with a line refused for its types is not checked for ownership: an example that shows an ownership refusal keeps it in a function no type refusal is in.

A grammar block is fenced as `ebnf`, and the tests hold the grammar as a whole: every name it uses is defined, and defined once; and once `SourceFile`, the start, is defined, every production is reached from it.
