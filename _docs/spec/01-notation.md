# Notation

The syntax is given in Extended Backus-Naur Form, as ISO/IEC 14977 defines it and the Go specification writes it:

```
Syntax      = { Production } .
Production  = production_name "=" [ Expression ] "." .
Expression  = Term { "|" Term } .
Term        = Factor { Factor } .
Factor      = production_name | token [ "…" token ] | Group | Option | Repetition .
Group       = "(" Expression ")" .
Option      = "[" Expression "]" .
Repetition  = "{" Expression "}" .
```

The operators, from the loosest to the tightest:

| Operator | Means |
|---|---|
| `\|` | either |
| `()` | grouping |
| `[]` | zero or one |
| `{}` | zero or more |

A production's name in lower case names a lexical token, made of characters; in mixed case, a syntactic production, made of tokens. A token is written in double quotes, `"func"`, or in backquotes, `` `"` ``. `a … b` is the set of characters from `a` to `b`, either included. A production whose right side is a comment, `/* … */`, is defined by the comment's words, for a set of characters the notation cannot list, the Unicode letters.

Every grammar block of this specification, fenced as `ebnf`, is part of one grammar, whose start is `SourceFile`. The productions above are the notation's own, written in that notation, and are not part of it.
