# Packages and modules

A program is a main package and every package it imports, directly or through another. A package is either a standard package, which the compiler carries, or a package of the program's own, which is a directory of source files. A module is a directory tree of packages marked by a module file, `snello.mod`, at its root; it says where the program's own packages are found, which version of the language they are written for, which modules they depend on, and which system libraries they link.

## Packages

The files of a package are the source files of one directory that are chosen for the platform the program is built for ([a file for one platform](#a-file-for-one-platform)): every file whose name ends in `.snello`, but for a test file, whose name ends in `_test.snello`, and a file whose name begins with `.` or `_`, which is no file of any package. A test file is a file of its package only when the package's tests are built. A test file may instead name the package `NAME_test`, where `NAME` is its directory's package: such files are the package's external tests, a package of their own that imports `NAME` as any other package does, and the import path of the directory followed by `_test` names them. The packages `testing` and `expect`, and every import path that ends in `_test`, are imported by test files alone; an import of one from another file of a package of the program's own is refused, `package testing is imported by test files alone`.

Each file of a package begins with a package clause, and every file of one package names the same package; a directory whose files name two is refused, `found packages shapes (area.snello) and shape (shape.snello) in shapes`. The package's name is the name its clauses give. The top-level declarations of every file of a package are in one package block, so a name declared in one file is seen in every other, in any order of the files, and a name declared in two files is refused as it is in one, `redeclared in this block`, with the other declaration's place. Imports are per file: a file sees the packages it imports and not those its neighbours import ([declarations and scope](05-declarations.md)) ([why](../design/08-packages.md#1-a-directory-is-a-package)).

A method is declared in the package that declares its receiver's type. A method whose receiver's type is another package's is refused, `cannot define new methods on non-local type`.

<!-- spec: program -->
```go
package main

import "strings"

func (b ref strings.Builder) Size() int { return 0 } // ERROR "cannot define new methods on non-local type strings.Builder"

func main() {}
```

## The main package

A program is the package that declares a function named `main`, whatever its package clause names. Built from a directory, the program is every file of the directory chosen for the platform; built from one file, the program is that file alone, and no file beside it is read. A build of a package that declares no `main` is refused, `function main is undeclared in package shapes`, or, for a package whose clause names `main`, `function main is undeclared in the main package`; a package whose `main` is not a function is refused, `cannot declare main - must be func`. A check of a package, as opposed to a build, takes a package with no `main`, so that a library is checked on its own ([why](../design/08-packages.md#2-the-main-package)).

A package whose clause names `main` is never imported: an import path that leads to one is refused, `import "tool" is a program, not an importable package`. A package of another name that declares a function `main` may be imported, and its `main` is an ordinary function there.

The main package does not bind C: a function declared without a body in it is refused, `missing function body` ([the boundary with C](14-boundary-with-c.md)).

<!-- spec: program -->
```go
package main

func cbrt(x f64) f64 // ERROR "missing function body"

func main() {}
```

## A file for one platform

A file is chosen for a platform by its name, and by nothing inside it. The platform is the system and the processor the program is built for, the host's unless the build names another. The name is read this way:

1. The extension is cut at the first `.`; then the name's first element, up to the first `_`, is set aside, and a last element `_test` with it. A name with no `_` is for every platform.
2. Of what is left, when the last two elements are a system and a processor, `_linux_amd64`, the file is for that system on that processor alone.
3. Otherwise, when the last element is a system, `_linux`, the file is for that system on every processor; when it is a processor, `_arm64`, for that processor on every system.
4. The word `unix` stands where a system does for every system that is a Unix, Linux and macOS among the supported ones and not Windows: `_unix` and `_unix_arm64`.
5. A name whose last element is no system and no processor is for every platform.

The systems a name may give are `aix`, `android`, `darwin`, `dragonfly`, `freebsd`, `hurd`, `illumos`, `ios`, `js`, `linux`, `nacl`, `netbsd`, `openbsd`, `plan9`, `solaris`, `wasip1`, `windows` and `zos`, and `unix` for the Unix systems among them; the processors are `386`, `amd64`, `amd64p32`, `arm`, `armbe`, `arm64`, `arm64be`, `loong64`, `mips`, `mipsle`, `mips64`, `mips64le`, `mips64p32`, `mips64p32le`, `ppc`, `ppc64`, `ppc64le`, `riscv`, `riscv64`, `s390`, `s390x`, `sparc`, `sparc64` and `wasm`. A program is built for the systems `darwin`, `linux` and `windows` and the processors `amd64` and `arm64`, so a file named for any other system or processor is chosen for no build. A word that is no system's and no processor's, a misspelling among them, is part of the name and chooses nothing.

A program built for `amd64` runs on a processor of the x86-64-v2 level, one with SSSE3, SSE4.1, SSE4.2 and POPCNT, and one built for `arm64` on any processor of the architecture, each of which has its vector instructions, Advanced SIMD. The reasons are in the design note on vectors, [`21-simd.md`](../design/21-simd.md).

| File | Chosen for |
|---|---|
| `poll.snello`, `linux.snello`, `string_builder.snello` | every platform |
| `poll_linux.snello`, `poll_linux_test.snello` | Linux, on every processor |
| `poll_arm64.snello` | arm64, on every system |
| `poll_darwin_arm64.snello` | macOS on arm64 |
| `poll_unix.snello`, `shim_unix.c` | Linux and macOS, not Windows |
| `poll_freebsd.snello` | no platform a program is built for |
| `.#poll.snello`, `_old.snello` | none: no file of the package |

The rule chooses the source files, the test files and the C files ([the boundary with C](14-boundary-with-c.md)) of every package, the program's, a module's, a required module's and a standard package's alike. A file named alone to a build is the whole program, whatever its name says. A directory whose source files are all for other platforms is no package on this one and is refused, `every .snello file in poll is for another platform than darwin/arm64` ([why](../design/08-packages.md#7-a-file-for-one-platform)).

## Import paths

An import path is one or more elements separated by `/`. An element is not empty and is not `.` or `..`, and holds only the letters `a` to `z` and `A` to `Z`, the digits, `.`, `-` and `_`. A path that breaks one of these is refused, `malformed import path`, with the rule it breaks: `empty path element`, `a relative path; name the package by its directory under the module`, or `invalid character`. The path `builtin` names the package of the predeclared names, their documentation and the bodies of the methods among them the implementation writes in Snello, and is refused, `package builtin is not imported: its names are predeclared`. A path whose last element ends in `_test`, `shapes_test`, names the external tests of the package at the path before the suffix, found as that path is, and only a test file imports it ([packages](#packages)).

An import path is found in three places, in this order, and the first that has it answers:

1. **The standard library.** A path that names a standard package is that package; nothing else answers it.
2. **The module's directories.** A path names the directory at that place under the root of the module the importing file is in, each element spelled as the path spells it, upper and lower case apart even on a file system that folds case: `shapes` is the directory `shapes` beside the module file, and `cycle/a` is `cycle/a`. The module's name ([the module file](#the-module-file)) names the root itself, the directory of the module file: in a module named `geo`, `geo` is the package at the root. A path that begins with the module's name and continues, `geo/shapes`, is no path of the module's own and is refused, `import "geo/shapes": in its own module a package is named by its directory under the root, import "shapes"`, unless a directory of the module is spelled so. The directory must hold a source file, else the import is refused, `no package at`; one whose source files are all for other platforms is refused as [a file for one platform](#a-file-for-one-platform) says.
3. **The require lines.** A path whose first element is the name a `require` line of the module gives names the directory the line leads to, and the rest of the path a directory under it: with `require regexp ../regexp`, `regexp` is the directory `../regexp` and `regexp/syntax` is `../regexp/syntax`.

A path that both a directory of the module and a require line answer is refused, `import "twin" is both a directory of the module and under the required twin`. A require line names a directory without its being checked: a directory that does not exist, or holds no package where the path leads, is refused at the import, `no package at`. A path none of the three answers is refused, `package other is not in the standard library, in the module's directories or in its require lines`; a file in no module finds the standard library alone, and a path the standard library does not have is refused, `is not in the standard library, and no snello.mod above the program marks a module`.

<!-- spec: program -->
```go
package main

import "nosuch" // ERROR "package nosuch is not in the standard library"

func main() {}
```

A required module's own files are answered within that module: by the standard library, by the module's directories, its root by its own name among them, and by its own module file's require lines, never by the program's. A required module is its directory: one directory reached through several require lines, under one name or several, is one module and its packages one set of packages. Its packages are named by the first require name that reached it and their directory under it, so that a package `util` of a dependency `regexp` is the package `regexp/util`, apart from the program's own `util`; its root is named by that require name alone, whether the program reaches it by the require line or the module's own files by its name.

An import cycle is refused at the import that closes it, with the cycle written out, `import cycle: cycle/a imports cycle/b imports cycle/a`. Two import paths of packages of the program's own whose characters outside letters, digits and `/` differ alone, `a.b` and `a_b`, are refused when the program is built, `import paths a.b and a_b would share one symbol prefix` ([why](../design/08-packages.md#4-how-an-import-path-is-found)).

## The module file

The module of a program is marked by the nearest file `snello.mod` in the program's directory or in a directory above it; a module file deeper in the tree, or above the nearest, is not read for the program, and a program with no module file above it is in no module. A module file names its module, and the name names the package at its root; every other package of the module is named by its directory under the root, and a dependency by the name a require line gives.

The module file is text. It is read a line at a time, each line split into words at white space, a carriage return among it, and the last line need not end in a newline. A word that begins with `//` starts a comment, which runs to the end of the line; a `//` inside a word, as in a URL, starts none. A line of no word is passed over. Every other line is one directive, named by its first word. Its grammar is the module file's own, apart from the language's:

```text
ModFile     = { ModLine } .
ModLine     = [ ModDirective ] [ mod_comment ] newline .
ModDirective = ModModule | ModVersion | ModRequire | ModLink .
ModModule   = "module" mod_name .
ModVersion  = "snello" mod_version .
ModRequire  = "require" mod_name ( mod_directory | mod_url mod_version ) .
ModLink     = "link" mod_library .

mod_comment   = "//" { unicode_char } .
mod_version   = mod_number "." mod_number "." mod_number [ "-" mod_identifiers ] [ "+" mod_identifiers ] .
mod_number    = "0" | ( "1" … "9" ) { decimal_digit } .
mod_identifiers = mod_identifier { "." mod_identifier } .
mod_identifier  = ( letter | decimal_digit | "-" ) { letter | decimal_digit | "-" } .
mod_name      = /* one element of an import path */ .
mod_directory = /* a word: a path on disk, absolute or relative to the module file's directory */ .
mod_url       = /* a word: a repository's URL, under "Versions and the lock file" */ .
mod_library   = /* a word with no "/", no "\" and no leading "-" */ .
```

Words are separated by spaces and tabs; in `mod_identifier`, `letter` is an ASCII letter. A numeric `mod_identifier` of the pre-release, after `-`, has no leading zero, as SemVer 2.0 has it.

```text
// The module of the program in this directory.
module app

snello 0.1.0

require regexp ../regexp
require scan https://github.com/example/scan 1.2.0

link m // the system's math library
```

The directives:

- **`module NAME`** names the module, and every module file holds it once. `NAME` is one element of an import path, under the rules of [import paths](#import-paths), not the first element of a standard package's path, and not ending in `_test`, which names a package's external tests. In the module, the import path `NAME` names the package at the module's root ([import paths](#import-paths)), which the module's commands check, test and document by it. A program requires the module under a name its require line gives, the module's own or another. A directory a require line leads to that holds no module file is a directory of packages with no name of its own, named by the require line alone.
- **`snello VERSION`** names the version of the language the module is written for ([the language version](#the-language-version)).
- **`require NAME DIR`** says that the import path `NAME`, and every path under it, is found in the directory `DIR`, relative to the module file's directory or absolute. `NAME` is one element of an import path, under the rules of [import paths](#import-paths), and not the first element of a standard package's path. `DIR` may hold a module file of its own, whose require lines and link lines are its module's, or none. A directory is read as it is on disk and is not locked.
- **`require NAME URL VERSION`** says that `NAME` is found in the git repository at `URL`, at the release `VERSION` ([versions and the lock file](#versions-and-the-lock-file)).
- **`link NAME`** names a system library the module's packages need, which the system's linker finds by its name; a program that imports any package of the module is linked with it, as `-lNAME`. A library named twice is linked once. A module's link lines go with its packages, wherever the module is required from. On Windows, whose C library holds the C library's mathematics, `link c` and `link m` ask for nothing more ([the boundary with C](14-boundary-with-c.md#a-system-library)).

The directives may come in any order. A file holds its `module` line, and may hold nothing else beside comments.

What the module file refuses, each with the file and the line:

| Line | Refused with |
|---|---|
| a first word that is no directive, `exclude`, `go` | `snello.mod:3: unknown directive "exclude"` |
| a file with no `module` line | `snello.mod: no module line: name the module, module NAME, as snello init writes it` |
| a second `module` line | `a second module line` |
| `module` with no name, or with two | `module needs one name, module NAME` |
| a module's name with a `/` | `a module's name is one element, and "a/b" has a /: it names the module's root` |
| a module's name that is no element of an import path, `./a`, or the first element of a standard package's path | `malformed import path "./a": a relative path`, `strings is a standard package` |
| a module's name ending in `_test` | `a module's name does not end in _test, which names a package's external tests` |
| a required name that is the module's own | `require geo: the module's own name, which names its root` |
| a second `snello` line | `a second snello line` |
| `snello` with no version, or with two | `snello needs one version, snello 0.1.0` |
| `snello` with a version SemVer does not write, `0.1`, `v0.1.0` | `malformed version "0.1": a version is MAJOR.MINOR.PATCH, snello 0.1.0` |
| `require` with other than two or three words after it | `require needs a name and a directory, or a name, a repository's URL and a version` |
| a required name with a `/` | `a required name is one element, and "a/b" has a /` |
| a required name that is no element of an import path, `./a` | `malformed import path "./a": a relative path` |
| a required name that is the first element of a standard package's path, `strings` or `encoding` | `snello.mod:1: strings is a standard package` |
| a required name required twice | `a second require of` |
| a `link` with no library or with two | `link needs a library name` |
| a `link` of a flag or a path, `-lm`, `/usr/lib/m` | `link names a library the system's linker finds, as -l does, not a flag or a path` |

A directory at the module's root whose name is the first element of a standard package's path, `strings` or `encoding`, and which holds a source file for any platform, is refused when the module file is read, `the directory strings shadows the standard package strings; rename it`; so is a directory at the root that has the module's name and holds a source file, which the name would also name, `the directory geo has the module's name, which names the module's root; rename one`. A directory under it that is no standard package, `strings/extra`, is a directory of the module as any other is. A required module's file is read under the same rules when an import first reaches the module ([why](../design/08-packages.md#3-the-module-file)).

## The language version

The `snello` line names the oldest version of the language a module's packages are written for, a Semantic Versioning 2.0 version, `snello 0.1.0`, which a module file holds once. Two versions are ordered by SemVer's precedence: major, minor and patch numerically; a pre-release before the release it leads to, `0.2.0-rc.1` before `0.2.0`, and two pre-releases by their identifiers, numbers numerically and below words, words in ASCII order, the shorter first when the longer begins with it; build metadata orders nothing.

A module written for a later version than the compiler's is refused when its file is read, before any other line of the file is, `snello.mod:1: this module needs snello 0.3.0; this is snello`, ending `upgrade the compiler`. The compiler's version is compared without its pre-release, so a pre-release of a version compiles the modules written for that version. The module of the program is checked, every module whose package the program imports, and every module required by version the program reaches, whose file decides the [selection of versions](#versions-and-the-lock-file); a module a `require NAME DIR` line leads to and no import reaches is not checked, and its file, when it does not read, is passed over. A module file with no `snello` line, and a required directory with no module file, is read as written for `0.1.0`, the first version; the command that builds, checks or tests a module whose file has no line warns of it, `has no snello line: it is read as snello 0.1.0`, and warns of no other module. A program in no module, and the standard library, are read at the compiler's version.

Every rule of this specification holds for every module whose version is `0.1.0` or earlier, the versions this specification defines. Packages of modules written for different versions build into one program, each checked under its own module's version, and the version changes no value's layout or passing ([why](../design/08-packages.md#decisions)).

## Versions and the lock file

**The repository and the version.** In `require NAME URL VERSION`, `URL` is a git repository's address with its scheme: `https://` or `ssh://` with a host, or `file:///` with an absolute path for a repository on the machine's own disk. It is written one way, so that one repository is one module: printable ASCII with no space, its host in lower case, no `/` at its end, no empty, `.` or `..` element in its path, no query, no fragment and no password. A URL that breaks one is refused, `a repository is named by its URL, https://host/path, and "https://Example.com/re" has a host in upper case: write it in lower case`, naming the rule it breaks. `VERSION` is a SemVer version with no build metadata, refused otherwise, `a version is MAJOR.MINOR.PATCH, with no build metadata, and names the tag vMAJOR.MINOR.PATCH`; it names the repository's tag `v` and the version, `v0.2.0` for `0.2.0` and `v0.2.0-rc.1` for `0.2.0-rc.1`. A branch is never taken for a version, even one named as the tag is. The module the line names is the files of the tag's tree, as the repository holds them, byte for byte.

**One version of each repository.** A program builds against one version of each repository it reaches by version. The requirements are the program's module's require lines by version, those of every module of the program's own it reaches by a directory, and those of every module it reaches by version, the versions that lose the selection included. Of the versions required of one repository, the highest is selected, by SemVer's precedence: each requirement is the lowest version its module accepts, so the highest of them is the oldest version every module accepts, and the selection depends on the requirements alone, never on what the repository holds when the program is built. This is minimal version selection ([why](../design/08-packages.md#9-dependencies-by-version)).

Two versions are compatible when they share their first number other than zero: from `1.0.0` the same major version; below it, the same minor version; below `0.1.0`, the same patch version. Each requirement the program makes, and each a selected module makes, must be compatible with the version selected of its repository; one that is not is refused, naming both and who requires each, `https://github.com/example/regexp is required at 0.2.0 by https://github.com/example/scan 1.0.0 and at 0.3.0 by the program; a program builds against one`. A version that loses the selection is never built, and its requirements are not held to the selection: one that is lower than the version selected, or incompatible with it, refuses nothing. Two major versions of one repository are therefore never in one program. A repository reached both by version and through a `require NAME DIR` line is two modules, the directory and the version.

**Inside a module required by version.** Such a module is read as any required module is, with its own require lines followed, but it may not require by a directory, `requires lexer by a directory, ../lexer, which a module fetched by version cannot reach`, and a module fetched from a host may not require a `file:///` repository, `a repository on its author's disk, which a module fetched from a host cannot reach`. Its `snello` line is checked as every module's is.

**The lock file.** Beside the module file of the program's module, the file `snello.lock` records every module the program reaches by version, the versions that lose the selection included, one line each, sorted by URL and then by version: the URL, the version, the commit the tag named, and the hash of the module's files, `h1:` and the base64 of a SHA-256 over the SHA-256 and path of every file, in order of path.

```text
https://github.com/example/regexp 0.2.0 3f2a9c1d0b4757e1a8c0e6d2b9f4a7c3e5d1b8a0 h1:5dHbX2q0vJ9mJm8rB3a1cZ0rT8pYw4nVhE6sKfUoL2g=
https://github.com/example/scan 1.0.0 8e01d77a52c94b6f3d2e1a0c9b8f7e6d5c4b3a29 h1:Qm7cR1nP8bV0xY3zK6wT9sL2dF5gH4jA7eU1iO0pM3c=
```

A build writes the file when the modules it records change, adding a module a new requirement reaches and dropping one no longer reached, and removes it when the program requires nothing by version. A build holds every module to it: a module whose tag, fetched anew, names another commit than the lock file records, or whose files hash otherwise, is refused, naming both commits or both hashes, `was locked at commit`, and nothing is built from it. A line of the lock file that is not a URL, a version, a commit and a hash is refused with its line. The lock file of a required module is not read. So the files a program is built from are decided by the module files and the lock file alone, the same on every machine.

## The standard library's privileges

A standard package is checked under rules a package of the program's own is not given:

- **A function without a body.** A standard package declares a function without a body, which the runtime defines. In the main package one is refused, `missing function body`; in another package of the program's own, it binds C under the rules of [the boundary with C](14-boundary-with-c.md).
- **`...ref any`**, a variadic parameter of every type, which the functions of `fmt` that print values with no format take, `Println`, `Sprint`, `Fprint` and `Fprintln`, and which the compiler writes for each call by its arguments' types. A function that takes a format takes a `fmt.Args`, which any package's function may ([Format arguments](06-expressions.md#format-arguments)). A package of the program's own is refused it, `...ref any is the library's printing functions' alone`.
- **`local`**, the field of the standard library's types that stay in their task. A package of the program's own is refused it, `local is a field of the standard library's types that stay in their task; a program does not write it`.
- **A type that frees what it reaches by an address says what it is.** A type of the standard library that implements `Drop` is `Send` only when each of its type parameters is, but for a length and one bounded by `Send`; one whose fields do not say so is refused, `Deque has a Drop, and no field says that it holds T`. A type of a program's own is not asked ([why](../design/05-standard-library.md#the-type-behind-an-address)).
- **A value changed through a `ref`.** The functions the compiler writes for `sync` change the value of an `Atomic<T>` through the `ref` its methods hold: as one atomic instruction when `T` is `Word`, and lent for changing under the lock of the slot the atomic's address selects otherwise. A package of the program's own has no such function, and changes a value several tasks reach through an `Atomic`, a `Counter` or a lock, as [tasks and the memory model](11-tasks-and-memory-model.md) says.
- **`testing` and `expect` from any file.** A standard package's files that are not test files may import them, `expect` being built on `testing`; a package of the program's own imports them from its test files alone ([packages](#packages)).
- **Functions the compiler writes**, by their package and name: the printing functions of `fmt` and the lowered functions of `rc` and `sync`. They belong to those standard packages' paths, which no package of the program's own can take.

<!-- spec: declarations -->
```go
struct Cell {
	tag local // ERROR "local is a field of the standard library's types"
}

func Count(xs ...ref any) int { return 0 } // ERROR "...ref any is the library's printing functions' alone"

func Cbrt(x f64) f64 // ERROR "missing function body"
```

The standard library answers an import path before a module does, and no directory or require line of a module may take a standard package's name. A module, wherever it is from, is checked by the same checker under the same rules as the program's own packages, with no privilege of the standard library's ([why](../design/08-packages.md#decisions)).
