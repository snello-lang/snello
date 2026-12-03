# The boundary with C

A package of a program's own may bind C: it declares functions without a body, and C files in its directory define them. This is the one way a program runs code the compiler does not check. The compiler checks the Snello side of the boundary and the form of what crosses it; what the C side does is the C side's to answer for, under the obligations this section lists, and what this specification promises of a program that binds C is set out at its end ([why](../design/08-packages.md#6-a-packages-c)).

## Binding a function

A function declared without a body in a package of the program's own is a binding: its definition is the C side's. The package a program is built from, its main package, does not bind C, and a function without a body in it is refused, `missing function body`; a program binds C through a package it imports, a directory a reader can find ([the main package](12-packages-and-modules.md#the-main-package)).

<!-- spec: program -->
```go
package main

import "fmt"

func cbrt(x f64) f64 // ERROR "missing function body"

func main() {
	fmt.Println(cbrt(27))
}
```

A binding is a function of the package, exported or not, called and named as any other is, and a call of it is checked as any call is: an argument lent `ref` is shared and one lent `mut` is held alone for the call ([borrows](08-ownership.md#borrows)). It is a function and not a method, and it has no type parameter, since C has neither:

<!-- spec: fragment -->
```go
package cube

// Cbrt is the cube root of x, which the package's C defines.
func Cbrt(x f64) f64

struct Solid { side f64 }

func (s ref Solid) volume() f64 // refused: a method
func first<T>(xs ref []T) int   // refused: a type parameter
```

| Declaration | Refused with |
|---|---|
| a method without a body | `cannot bind a method to C: bind a function and write the method over it` |
| a generic function without a body | `cannot bind a generic function to C` |
| a parameter or a result of a type that does not cross | `cannot cross to C: map[string]int, in parameter counts`, `cannot cross to C: string, in the result` |

A package that declares a binding must have a `.c` file chosen for the platform the program is built for; one that has none is refused where it is imported, `package noc declares Get without a body and has no .c file beside it to define it`, and so is one with `.h` files and no `.c` file.

## What crosses

A binding's parameters and result are of the types below, each passed as the C type the runtime's header, `snello.h`, gives it. Nothing is converted on the way: a value crosses in the form the program holds it in.

| Snello type | Crosses | C type |
|---|---|---|
| `bool` | as a parameter or a result, by value | `bool` |
| `i8`, `i16`, `i32`, `i64` | as a parameter or a result, by value | `int8_t`, `int16_t`, `int32_t`, `int64_t` |
| `u8`, `u16`, `u32`, `u64` | as a parameter or a result, by value | `uint8_t`, `uint16_t`, `uint32_t`, `uint64_t` |
| `int`, `uint` | as a parameter or a result, by value | `sn_int`, `sn_uint`, which are `int64_t` and `uint64_t` |
| `byte`, `rune` | as `u8` and `i32` do | `uint8_t`, `int32_t` |
| `f32`, `f64` | as a parameter or a result, by value | `float`, `double` |
| `ref string` | as a parameter: a view of the string's bytes | `sn_string`, its bytes at `ptr`, `len` of them |
| `ref []byte` | as a parameter: a view of the slice's bytes | `sn_slice_u8`, its bytes at `ptr`, `len` of them, room for `cap` |
| `mut []byte` | as a parameter: a buffer to fill | `sn_slice_u8 *` |
| `mut T`, `T` a number type or `bool` | as a parameter: an out-parameter | a pointer to `T`'s C type, `sn_int *` |
| no result | | `void` |

Every other type is refused, at the parameter or the result that has it, `cannot cross to C: T, in parameter NAME` or `cannot cross to C: T, in the result`: an owned `string` or slice, `[]byte` among them; a `ref` or `mut` of a slice of other than bytes, and a `mut string`; a `ref` of a number or a `bool`; an array, a map, a channel, a pointer, a struct, an enum, a type declared over a number, `type Celsius f64`; an option, a `Result`, a tuple, a function, a trait value; a variadic parameter, which is a slice; and a result that is a borrow, or more than one value. So no value that owns memory crosses, and nothing C is given is the C side's to free.

<!-- spec: fragment -->
```go
package tally

// Sum adds the bytes of xs, which C reads as a view.
func Sum(xs ref []byte) int

// Fill writes b over the whole room of buf and returns how many bytes
// it wrote: C fills the buffer and sets its length.
func Fill(buf mut []byte, b byte) int

// Parse reads a decimal number from s into n and reports whether s
// was one: a view in, an out-parameter back.
func Parse(s ref string, n mut int) bool
```

## The symbol and the header

The C side defines each binding under its symbol, which is derived from the package's path and the function's name and is never chosen: `snm_`, the path with each `/` written `__` and each `.` and `-` written `_`, then `_` and the function's name. `Cbrt` in the package `mathx` is `snm_mathx_Cbrt`, and `Parse` in `codec/text` is `snm_codec__text_Parse`. A package of a required module has the path the module's first require name gives it and its directory under the module ([import paths](12-packages-and-modules.md#import-paths)). Two packages whose paths would give one prefix are refused when the program is built, `import paths a.b and a_b would share one symbol prefix`.

For each package that binds C, the build writes a header named for the last element of the package's path, `tally.snello.h`, which includes `snello.h` and declares every binding of the package under its symbol, with its C types and its parameters' names. It is the authority on each name, and the package's C includes it, so that the C compiler holds each definition to its declaration. For a package `tally` of the three bindings above, it is:

```c
// Written by the Snello compiler for package tally: the C side defines these under these names. Do not edit.

#include "snello.h"

sn_int snm_tally_Sum(sn_slice_u8 xs);
sn_int snm_tally_Fill(sn_slice_u8 * buf, uint8_t b);
bool snm_tally_Parse(sn_string s, sn_int * n);
```

A package may not hold a file of the header's name, which is refused where the package is imported, `tally.snello.h is the header the compiler writes for the package; rename it`.

## The C side

The C side of a package is the files of its directory whose names end in `.c` and `.h`, chosen for the platform by their names as its source files are, `shim_linux.c` for Linux alone ([a file for one platform](12-packages-and-modules.md#a-file-for-one-platform)). Each `.c` file is compiled with the program, as C11, with the flags the runtime is compiled with, under which a warning is an error; the files of each package are compiled apart from every other package's, so that two packages may each have a `util.c`. A file includes the package's header, its own `.h` files and the system's headers. A definition whose types differ from its declaration in the header fails the build at the C compiler, and a binding the C side does not define fails it at the link.

```c
// mathx.c: the C side of package mathx, one line that calls the system's cbrt.
#include "mathx.snello.h"

#include <math.h>

double snm_mathx_Cbrt(double x) { return cbrt(x); }
```

The C side's objects are linked into the program with the runtime's and every other package's, in one space of names: a name of external linkage the C side defines, beside its bindings, must be one no other C of the program defines, and none that begins with `sn_`, `SN_` or `snm_`, which are the runtime's and the compiler's.

## A system library

A system library the C side calls is named in the module file of the package's module, `link m`, and a program that imports any package of the module is linked with it, as `-lNAME` ([the module file](12-packages-and-modules.md#the-module-file)). A library is named by the name the system's linker finds it by, never by a flag or a path. On Windows, whose C library holds the C library's mathematics, `link c` and `link m` ask for nothing more, so a module that links `m` builds on every platform.

```text
// snello.mod
module bound

snello 0.1.0

link m // the system's math library, for mathx
```

## A handle

An object the C side keeps for the program, a connection or a parser's state, crosses as an `int`: the object's address, which the program holds and passes back and never reads. The package wraps it in a struct of its own, in a field the package alone can name, with a `Drop` method that calls the binding that frees it, so that the C object is freed where the struct is dropped ([types that implement Drop](08-ownership.md#types-that-implement-drop)). The struct is made and dropped by the program as any value is:

<!-- spec: fragment -->
```go
package tally

// A Tally is a counter the C side keeps, freed where the Tally is dropped.
struct Tally impl Drop { handle int }

func (t mut Tally) Drop() { release(t.handle) }

// Add adds n and returns the count.
func (t mut Tally) Add(n int) int { return add(t.handle, n) }

// Open makes a counter starting at start.
func Open(start int) *Tally { return &Tally{handle: open(start)} }

func open(start int) int

func add(handle int, n int) int

func release(handle int)
```

```c
// tally.c, the part for the handle: the counter is the C side's own memory.
#include "tally.snello.h"

#include <stdlib.h>

struct counter {
    int64_t n;
};

sn_int snm_tally_open(sn_int start) {
    struct counter *c = malloc(sizeof *c);
    c->n = start;
    return (sn_int)(intptr_t)c;
}

sn_int snm_tally_add(sn_int handle, sn_int n) {
    struct counter *c = (struct counter *)(intptr_t)handle;
    c->n += n;
    return c->n;
}

void snm_tally_release(sn_int handle) { free((struct counter *)(intptr_t)handle); }
```

The compiler knows the handle as the `int` it is. It holds the struct to the rules of ownership, so the struct is dropped once and not used after it is dropped; it does not know that the `int` is an address, and an `int` copied out of the struct and passed back after the drop reaches freed memory without a word from the compiler. The package that writes the handle answers for every use of it. A struct whose fields are `Send` is `Send`, so a task may move one that holds a handle to another task, and its C object is then used from another thread ([why](../design/08-packages.md#6-a-packages-c)).

## What the C side must keep

The compiler checks none of these. A C side keeps every one:

- **Each binding is defined** under its symbol, with the types the header declares, and returns to its caller: it never jumps past it, with `longjmp` or otherwise, and never ends the thread it runs on.
- **A view is read during the call and not after.** The bytes of a `ref string` or a `ref []byte` are read from `ptr` up to `len`, while the call runs; none is written, and no pointer into them is kept once the call returns. A view's `cap` is the program's, read for nothing.
- **A buffer is filled within its room.** Through a `mut []byte`, the C side may write the bytes from `ptr` up to `cap` and set `len` to any value from `0` to `cap`; it changes neither `ptr` nor `cap`, and keeps no pointer into the bytes once the call returns.
- **An out-parameter is written during the call**, with a value of its type, and its pointer is not kept.
- **A `bool`**, a result or written through an out-parameter, is `true` or `false`.
- **Nothing of the program is called.** The C side calls no function of the program and none of the runtime: it uses `snello.h` for the types it names alone.
- **Its memory is its own.** What the C side allocates it frees, and a handle it hands out stays valid until the binding that frees it is called with it.
- **It may be called from any thread, and by several at once.** Several tasks may call a binding at the same moment, each on its own thread, and a task may run on another thread from one call to the next, so the C side's state shared between calls is the C side's to guard, and its thread-local storage belongs to no task.
- **A system call may be interrupted.** On Linux and macOS, the runtime may send the thread a signal while the C side runs, with its handler set to restart the system calls the system restarts; a call the system does not restart returns `EINTR`, and the C side retries it.

While a binding runs, the task that called it runs nothing else, and it is not taken off its thread until the binding returns; the program's other tasks keep running on other threads.

## What this specification promises

For a program that binds C, every rule of this specification holds of its Snello code, which the compiler checks as it checks a program that binds none; a call of a binding is checked as a call of a function that reads its `ref` arguments, writes its `mut` arguments, and keeps neither past the call.

Memory safety and freedom from data races are promised for the code the compiler sees, and for that code only while the C side keeps every obligation of [what the C side must keep](#what-the-c-side-must-keep). The compiler does not see into C, and checks no obligation of it. A program whose C side breaks one has undefined behavior, and none of this specification's promises then holds of it, its Snello code's included, since C may write any memory of the process. The runtime and the standard library's own functions without a body are the implementation's, held to this specification as the compiler is; only a program's own C is past the boundary.
