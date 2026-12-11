# Lexical elements

## Source text

Source text is Unicode encoded in UTF-8. A byte sequence that is not valid UTF-8 is refused, `illegal UTF-8 encoding`. The text is not normalized: a letter written with a combining accent and the same letter written as one code point are two different sequences, and an identifier spelled one way is not the identifier spelled the other. Each code point is distinct, so upper and lower case are different characters.

```ebnf
newline        = /* the code point U+000A */ .
unicode_char   = /* any code point but U+000A */ .
unicode_letter = /* a code point Unicode classifies as a letter, category L */ .
unicode_digit  = /* a code point Unicode classifies as a decimal digit, category Nd */ .
```

```ebnf
letter        = unicode_letter | "_" .
decimal_digit = "0" … "9" .
binary_digit  = "0" | "1" .
octal_digit   = "0" … "7" .
hex_digit     = "0" … "9" | "A" … "F" | "a" … "f" .
```

## Comments

A line comment starts with `//` and runs to the end of its line. A general comment starts with `/*` and ends at the first `*/` after it; a general comment that is not ended is refused, `comment not terminated`. Comments do not nest, and a comment does not start inside a rune or string literal.

A comment acts as a space between tokens, but for a general comment that holds a newline, which acts as a newline.

## Tokens

The tokens are identifiers, keywords, operators and punctuation, and literals. White space, the spaces (U+0020), horizontal tabs (U+0009), carriage returns (U+000D) and newlines (U+000A), separates tokens and is otherwise ignored, but for a newline that ends a line where a semicolon is inserted. The text is broken into tokens by taking, from where the last token ended, the longest sequence of characters that forms a token. A character that starts no token is refused, `illegal character`.

## Semicolons

The grammar ends statements and declarations with `";"`. A program rarely writes one: a semicolon is inserted after the last token of a line when that token is

- an identifier, or one of the keywords `break`, `continue`, `return`, `Self` and `super`;
- a keyword written after a `.`, which is a name there;
- an integer, floating-point, rune or string literal;
- one of the operators and punctuation `)`, `]`, `}`, `++`, `--`, `?`, `>` and `>>`.

A semicolon is inserted, too, before a `)` or a `}` that closes a statement list on the same line, so that a block may be written on one line, `{ return x }`.

`>` and `>>` end a line when they close a list of type arguments, `cache Arc<RwLock<Entry>>`; so a comparison or a shift does not break its line after its operator, and its right operand is written on the same line.

<!-- spec: statements -->
```go
words := []string{
	"one",
	"two",
}
total := len(words) +
	1
if total > 2 { return }
```

## Identifiers

An identifier names a program entity, a variable, a type, a function, a field, a package. It is a letter followed by letters and digits, where a letter is a Unicode letter or `_`.

```ebnf
identifier = letter { letter | unicode_digit } .
```

`_`, the blank identifier, names nothing: a value assigned to it is dropped, and it declares no name. The predeclared identifiers are listed under declarations and scope.

## Keywords

These words are reserved and are not identifiers:

```
break     case      chan      const     continue  default   defer     else
enum      for       func      if        impl      import    keep      map
match     mut       package   range     ref       return    select    Self
spawn     struct    super     switch    trait     type      var
```

`switch` is reserved and refused wherever it is written, with a message that names `match`, which does its work.

<!-- spec: statements -->
```go
n := 3
switch n { // ERROR "match"
}
```

`case` and `default` are written only in a `select` statement. After a `.`, a keyword is a name, as `f.type` names a field's type in compile-time reflection.

## Operators and punctuation

These sequences of characters are operators, assignment operators and punctuation:

```
+    &     +=    &=     &&    ==    !=    (    )
-    |     -=    |=     ||    <     <=    [    ]
*    ^     *=    ^=     <-    >     >=    {    }
/    <<    /=    <<=    ++    =     :=    ,    ;
%    >>    %=    >>=    --    !     ...   .    :
     &^          &^=          ?     ??    =>   ..=   @
```

`..` alone is no token and is refused, `unexpected '..'; did you mean '..='?`.

## Integer literals

An integer literal is a sequence of digits that stands for an integer constant. A prefix sets its base: `0b` or `0B` binary, `0o` or `0O` octal, `0x` or `0X` hexadecimal; a literal of more than one digit whose first is `0` and has no letter after it is octal too, `0755`. A literal of any other first digit is decimal. An underscore may stand between two digits for readability, `1_000_000`, and nowhere else: not after a prefix, not at the end, and not two together, `'_' must separate successive digits`.

```ebnf
int_lit        = decimal_lit | binary_lit | octal_lit | hex_lit .
decimal_lit    = "0" | ( "1" … "9" ) [ [ "_" ] decimal_digits ] .
binary_lit     = "0" ( "b" | "B" ) binary_digits .
octal_lit      = "0" [ "o" | "O" ] octal_digits .
hex_lit        = "0" ( "x" | "X" ) hex_digits .

decimal_digits = decimal_digit { [ "_" ] decimal_digit } .
binary_digits  = binary_digit { [ "_" ] binary_digit } .
octal_digits   = octal_digit { [ "_" ] octal_digit } .
hex_digits     = hex_digit { [ "_" ] hex_digit } .
```

A prefix with no digit after it is refused, `hexadecimal literal has no digits`, and so is a digit its base does not have, `invalid digit '8' in octal literal 089`.

<!-- spec: statements -->
```go
decimal := 1_000_000
binary := 0b1010
octal := 0o755 + 0755
hex := 0xFF
_ = decimal + binary + octal + hex
```

<!-- spec: statements -->
```go
padded := 0_7 // ERROR "'_' must separate successive digits"
_ = padded
```

## Floating-point literals

A floating-point literal is a decimal number with a fraction, an exponent, or both: an integer part, a `.` and a fraction, then `e` or `E` and a power of ten; either the integer part or the fraction may be left out, but not both, and the `.` or the exponent must be there. A `.` followed by another `.` starts no fraction, so `1..=9` is the integer 1 and the operator `..=`. There is no hexadecimal floating-point literal and no imaginary literal.

```ebnf
float_lit = decimal_digits "." [ decimal_digits ] [ exponent ] |
            decimal_digits exponent |
            "." decimal_digits [ exponent ] .
exponent  = ( "e" | "E" ) [ "+" | "-" ] decimal_digits .
```

An exponent with no digit is refused, `exponent has no digits`.

<!-- spec: statements -->
```go
values := []f64{0., 3.25, .5, 1e9, 6.022e23, 1_000.5, 2.5E-3}
_ = values
```

## Rune literals

A rune literal stands for a rune constant: an integer value, a Unicode code point. It is one character, or one escape sequence, between single quotes; anything else between them is refused, `illegal rune literal`. A character stands for its own code point; the escapes stand for these:

| Escape | Code point |
|---|---|
| `\a` | U+0007, alert |
| `\b` | U+0008, backspace |
| `\f` | U+000C, form feed |
| `\n` | U+000A, newline |
| `\r` | U+000D, carriage return |
| `\t` | U+0009, horizontal tab |
| `\v` | U+000B, vertical tab |
| `\\` | U+005C, backslash |
| `\'` | U+0027, single quote; in a rune literal alone |
| `\"` | U+0022, double quote; in a string literal alone |
| `\` and three octal digits | the code point of that value, at most 255 |
| `\x` and two hexadecimal digits | the code point of that value |
| `\u` and four hexadecimal digits | the code point of that value |
| `\U` and eight hexadecimal digits | the code point of that value |

A backslash followed by any other character is refused, `unknown escape sequence`, and so is a code point past U+10FFFF or a surrogate, U+D800 to U+DFFF, `escape sequence is invalid Unicode code point`.

```ebnf
rune_lit         = "'" ( unicode_value | byte_value ) "'" .
unicode_value    = unicode_char | little_u_value | big_u_value | escaped_char .
byte_value       = octal_byte_value | hex_byte_value .
octal_byte_value = `\` octal_digit octal_digit octal_digit .
hex_byte_value   = `\` "x" hex_digit hex_digit .
little_u_value   = `\` "u" hex_digit hex_digit hex_digit hex_digit .
big_u_value      = `\` "U" hex_digit hex_digit hex_digit hex_digit
                           hex_digit hex_digit hex_digit hex_digit .
escaped_char     = `\` ( "a" | "b" | "f" | "n" | "r" | "t" | "v" | `\` | "'" | `"` ) .
```

<!-- spec: statements -->
```go
runes := []rune{'a', 'é', '\n', '\'', '\377', '\x7f', '\u00e9', '\U0001F600'}
_ = runes
```

## String literals

A string literal stands for a string constant, a sequence of bytes. There are two forms.

A raw string literal is written between backquotes, `` `abc` ``. Its value is the characters between them as they are, newlines and carriage returns included: a backslash is itself, and a raw string cannot hold a backquote.

An interpreted string literal is written between double quotes, `"abc"`, on one line: a newline before the closing quote is refused, `string literal not terminated`. Its value is its characters' UTF-8, each escape sequence replaced as in a rune literal, but that `\x` and three-digit octal escapes stand for one byte each, which may make a string that is not valid UTF-8, and `\u` and `\U` for the UTF-8 of their code point.

```ebnf
string_lit             = raw_string_lit | interpreted_string_lit .
raw_string_lit         = "`" { unicode_char | newline } "`" .
interpreted_string_lit = `"` { unicode_value | byte_value } `"` .
```

<!-- spec: statements -->
```go
raw := `C:\path\file
a second line`
escaped := "tab\tquote\"é\u00e9\xff"
_ = len(raw) + len(escaped)
```
