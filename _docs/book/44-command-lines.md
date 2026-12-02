# 44. Command lines: `cli`

A program's command line is a list of words, `os.Args`, the program's name first. `cli` reads it into a struct you declare: each field is a flag, an operand or the subcommand, its type says what the word must be, its default is the struct's own, and the help is written from the same declaration. Nothing is registered, and nothing is read by hand.

## A first program

```go
import (
	"cli"
	"os"
	"time"
)

enum Format {
	Text
	JSON
}

struct Options @cli.Help("Serve the files of a directory over HTTP.") {
	Port    int           = 8080             @cli.Short('p') @cli.Help("the port to listen on")
	Verbose int                              @cli.Short('v') @cli.Count @cli.Help("print more; again for more still")
	Timeout time.Duration = 30 * time.Second @cli.Help("how long a request may take")
	Log     Format                           @cli.Help("how each request is written")
	Root    string                           @cli.Positional @cli.Required @cli.Help("the directory to serve")
}

func main() {
	options := match cli.Parse<Options>(ref os.Args) {
		Ok(o) => o,
		Err(e) => {
			e.Exit()
			return
		},
	}

	serve(options)
}
```

`serve -p 9000 -vv --log json public` gives `Port` 9000, `Verbose` 2, `Timeout` its default of 30 seconds, `Log` `JSON` and `Root` `"public"`. `serve --help` prints:

```
Serve the files of a directory over HTTP.

Usage: serve [OPTIONS] <ROOT>

Arguments:
  <ROOT>                   the directory to serve

Options:
  -p, --port <PORT>        the port to listen on [default: 8080]
  -v, --verbose...         print more; again for more still
      --timeout <TIMEOUT>  how long a request may take [default: 30s]
      --log <LOG>          how each request is written [default: text] [possible values: text, json]
  -h, --help               print this help
```

and `serve --prot 9000` prints, on the standard error, with exit code 2:

```
serve: unknown flag --prot: did you mean --port?
Run 'serve --help' for usage.
```

`Parse` itself never prints, never exits and never panics: the help and every mistake are an `Error`, and `Exit` is what writes it and ends the program, with code 0 for the help and 2 for a mistake. A mistake is written after the program's name with the line that points to `--help`; a mistake in the struct itself (below) goes without that line, since the help would give the same error, and a command line with no program's name, an empty `os.Args`, without the name. A program that wants to say more, or to go on, matches the error's `Kind()` instead.

## How a command line is written

The forms are the ones POSIX and GNU tools take, so a user types what they type everywhere else:

| Written | Read as |
|---|---|
| `-p 9000`, `-p9000` | the short flag `-p` with the value `9000` |
| `--port 9000`, `--port=9000` | the long flag `--port` with the value `9000` |
| `-vv`, `-vx` | short flags that take no value, grouped behind one dash |
| `--verbose`, `--no-verbose` | a bool set, and cleared |
| `--` | the end of the flags: every word after it is an operand, `-v` included |
| `-p=5` | the short flag `-p` with the value `=5`, as `getopt` reads it: the `=` joins only a long flag to its value |
| `-` | an operand, which a program reads as the standard input |

Flags and operands may come in any order. A flag that takes a value takes the next word whatever it begins with, so `--offset -5` is the value `-5`. A long name is never shortened, `--po` for `--port`, since a script that shortens one breaks the day another flag shares the prefix. And a long name with one dash is not a long flag but short ones, as POSIX reads it: with `-p` declared, `-port` is `-p` with the value `ort`, and where no short flag answers to its first letter and the word is a long flag's name, the message says so, `unknown flag -run: did you mean --run?`.

A field's flag is its name in kebab case: `Port` is `--port`, `FailFast` `--fail-fast`, `HTTPPort` `--http-port`. `@cli.Name("listen")` names it otherwise, and `@cli.Short('p')` gives it a one-letter form; a flag has no short form unless it is given one. `-h` and `--help` are every command's.

## What a field reads

| Type | Read from |
|---|---|
| `string` | the word as it is |
| `bool` | no value: `--name` is `true`, `--no-name` `false` |
| `int`, `i8` … `u64` | decimal, or `0x1f`, `0o755`, `0b101`, with `_` between digits; out of the type's range is an error |
| `f32`, `f64` | a decimal or an exponent, `1.5`, `2e3` |
| `time.Duration` | `30s`, `1m30s`, `250ms` |
| an enum whose variants hold nothing | a variant's name in kebab case, `json` for `JSON`; the help lists them |
| `T?` | `None` when the flag is not given, `Some` of what it reads when it is |
| `[]T` | one element for each use of the flag, `-I a -I b` |
| a type that implements `cli.Value` | whatever its `Parse` reads |

`@cli.Count` makes an integer field count its flag's uses: `-vvv` is 3. Any other flag given twice keeps its last value, so `serve --port 80 --port 90` serves on 90, which lets a script's flags be overridden by one written after them; every value given is still read, so `--port abc --port 90` reports `abc`. A count holds no more uses than its type does: 128 uses of `-v` into an `i8` is an error.

A type of your own reads itself by implementing `cli.Value`:

```go
struct Color impl cli.Value {
	name string
}

func Color.Parse(text ref string) Result<Color, string> {
	return match text {
		"red" | "green" | "blue" => Ok(Color{name: text.Clone()}),
		_ => Err("not a color"),
	}
}
```

`--color pink` is then `invalid value "pink" for --color: not a color`.

## A flag that is not given

A flag not given is a field left out of a struct literal: it takes its default, and without one its type's zero value, `0`, `""`, `false`, `None`, an empty slice, or an enum's first variant, which is why `Log` above is `Text` unless `--log` says otherwise. `@cli.Required` says the command line must give it: `missing flag --output`, or `missing argument <ROOT>` for an operand. A field whose type has no zero value and that declares no default, a `cli.Value` type among them, is required by the same rule a literal follows, and the help marks it so. A field cannot be both required and defaulted, since the default would never be taken.

## Operands

A field marked `@cli.Positional` is an operand. Operands are filled in the order their fields are declared; a slice takes every operand left, so it comes last; an operand more than the fields take is `unexpected argument "extra"`. The help writes a required operand as `<ROOT>` and one that may be left out as `[ROOT]`, with `...` after a slice.

## Subcommands

A tool with subcommands, as `git commit` or `snello build`, marks a field `@cli.Subcommand`. Its type is an enum: each variant is a subcommand, named by the variant in kebab case, and holds nothing or one struct, the subcommand's own options, read by the same rules.

```go
struct Tool @cli.Help("a tool of subcommands") {
	Verbose bool    @cli.Short('v')
	Command Command @cli.Subcommand
}

enum Command {
	Build(BuildOptions) @cli.Help("compile the program")
	Clean               @cli.Help("remove what was built")
}

struct BuildOptions {
	Output  string @cli.Short('o') @cli.Required @cli.Help("where to write it")
	Release bool   @cli.Short('r') @cli.Help("optimize")
}
```

`tool -v build -o out -r` sets `Verbose` for the tool and gives `Build` with `Output` `"out"` and `Release` `true`: the flags before the subcommand's name are the tool's, the words after it the subcommand's. `tool build --help` prints the help of `build`, headed by its `Help`, even when the tool's own flags before the name hold a mistake, and `tool biuld` says `unknown subcommand "biuld": did you mean build?`. The subcommand must be given unless the field is an option, `Command?`, which is `None` without one, or `@cli.Required` says it must be anyway. The help of a subcommand goes on its variant: `@cli.Help` on the field is refused, since nothing would print it. A struct with a subcommand takes no operands of its own, which would read as the subcommand's name.

## Mistakes in the declaration

What a field's type or attributes get wrong is refused when the program is compiled, with the chain of calls that reached it:

```
cli.Parse<O>, cli.parseCommand<O>, cli.table<O>, cli.countRole<string>: cli.Count counts a flag's uses into an integer field
```

A type `cli` cannot read, an enum value whose variant holds a field, `@cli.Short` or `@cli.Count` on an operand or the subcommand, `@cli.Help` on the subcommand's field, and `@cli.Subcommand` on a field that is no enum are refused the same way. What two fields get wrong together, two answering to `--port` or to `-x`, a bool `Cache` beside a field `NoCache`, whose `--no-cache` would be both, a field taking `--help` or `-h`, an operand after a slice, a required operand after one that may be left out, which could only be given by giving both, and two subcommands or two choices of an enum answering to one name, `HTTP` and `Http`, is an error of kind `Declaration` from every `Parse`, naming the fields, so the program's first run or its first test shows it.

## What it leaves out

Environment variables and configuration files as a flag's source, shell completions, colour, prompts, a flag whose value is optional, `--color[=WHEN]`, maps, and groups of flags that exclude each other, which an enum choice says better. There is no `--version`, since the library knows no version: declare `Version bool` and print your own.

## For maintainers

`std/cli/cli.snello` is Snello throughout, with no C. `Parse<T>` builds a table of the fields, `table<T>`, holding for each its name as declared, its `Name`, its short form and its role, all constants, so the table costs one allocation. Each field's role is decided where the program is compiled, by matches on its attributes and its type, and a mistake one field makes is refused there, once: the paths that read the values return an error no run reaches instead of refusing again. `declared` checks what two fields decide together on every parse, comparing names in kebab case byte by byte through `nameByte`, which walks a field's name as the flag it writes without copying it. `scan` reads the words against the table into a list of uses, and the struct is built with one literal over `fields(T)`, each field's value from its uses, its default, or its type's zero. The help, `help<T>`, and the names in a message are made only when they are asked for. Measured against Go's `flag` on an Apple M1, macOS 27.2.1, Go 1.27.4: a command line of nine flags and three operands in 745 ns against 810.
