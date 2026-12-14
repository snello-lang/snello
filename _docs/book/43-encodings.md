# 43. Bytes as text and as layouts: `encoding/hex`, `encoding/base64` and `encoding/binary`

Bytes leave a program in two ways. As text, where only printable characters travel: a hash in a log line, a key in a configuration file, a token in a URL. And as a layout, where a file format or a network protocol says which byte means what: a header of a magic number, a version and a length, in a stated byte order. `encoding/hex` and `encoding/base64` write bytes as text and read them back; `encoding/binary` writes numbers, and arrays and structs of them, as a layout, and reads them back.

None of the three stops the program. A buffer too short is `None`, `false` or an error; text that does not decode, and input that ends too soon, are errors that say why and where.

## `encoding/hex`

```go
import "encoding/hex"

text := hex.EncodeToString(ref digest)        // "9f86d081884c7d65..."
key := hex.DecodeString(ref text)?
```

Each byte is two digits, written in lowercase and read in either case. A byte that is no digit, a space included, is an `Error` whose `Offset` says where and whose `Byte` says which; an odd number of digits ends one short:

```go
match hex.DecodeString("00 1") {
	Ok(bytes) => use(bytes),
	Err(e) => fmt.Println(e),   // encoding/hex: invalid byte 0x20 at offset 2
}
```

| Function | What it does |
|---|---|
| `EncodeToString(src)`, `DecodeString(s)` | to a new string, and from one |
| `AppendEncode(mut dst, src)`, `AppendDecode(mut dst, src)` | after what `dst` holds, growing it |
| `Encode(mut dst, src)`, `Decode(mut dst, src)` | into a buffer, a stack array among them; `None` or `ShortBuffer` when it is too short |
| `EncodedLen(n)`, `DecodedLen(n)` | `2*n` and `n/2` |
| `Dump(data)` | the view `hexdump -C` prints |
| `NewEncoder(mut w)`, `NewDecoder(mut r)`, `NewDumper(mut w)` | the same over a stream |

A stream `Decoder`, of hex or of base64, gives the bytes before a fault first, then the error on that read and on every read after it, so a caller never takes a fault for a clean end.

`Dump` shows bytes for a person: an offset, sixteen bytes in hex, the same bytes as text.

```
00000000  53 6e 65 6c 6c 6f 20 69  73 20 61 20 63 6f 6d 70  |Snello is a comp|
00000010  69 6c 65 64 2e                                    |iled.|
```

## `encoding/base64`

```go
import "encoding/base64"

token := base64.RawURL.EncodeToString(ref bytes)
data := base64.Std.DecodeString(ref text)?
```

Base64 writes three bytes as four characters of an alphabet of 64. RFC 4648 gives two alphabets, and each comes padded or not:

| Encoding | Alphabet | Last group | Used by |
|---|---|---|---|
| `Std` | `A`–`Z`, `a`–`z`, `0`–`9`, `+`, `/` | padded with `=` | MIME, PEM, most formats |
| `URL` | `-` and `_` for `+` and `/` | padded | URLs and file names |
| `RawStd` | as `Std` | short, no `=` | |
| `RawURL` | as `URL` | short, no `=` | JSON Web Tokens |

`NewEncoding(alphabet)` makes another, `WithPadding('*')` and `WithoutPadding()` change the padding, and the methods are those of `encoding/hex`: `EncodeToString`, `DecodeString`, `Append...`, `Encode` and `Decode` into a buffer, `EncodedLen` and `DecodedLen`, and `NewEncoder` and `NewDecoder` over a stream. An `Encoder` holds the last bytes until they make a group, so it is closed when the bytes end, which writes the last group:

```go
enc := base64.NewEncoder(base64.Std, mut out)
io.Copy(mut enc, mut f)?
enc.Close()?
```

**Decoding is strict**, so that bytes have one text. A byte outside the alphabet is refused, whitespace included; so is padding missing, misplaced or written on a `Raw` encoding; and so is a last character that carries bits its group does not use. `Zh==` and `Zg==` would both read as `f` if those bits were passed over, and RFC 4648 asks encoders to write them as zeros so that a text is the only one for its bytes. Text cut into lines, as MIME and PEM cut it, says so where it is read:

```go
mime := base64.Std.Ignoring("\r\n") ?? return
body := mime.DecodeString(ref text)?
```

Every error has a kind and the offset of the byte at fault: `InvalidByte`, `Length`, `Padding`, `NonZeroPadBits`, `ShortBuffer`.

## `encoding/binary`

```go
import "encoding/binary"

struct Header {
	Magic   [4]u8
	Version u16
	_       u16    // reserved
	Length  u32
}

var h Header
binary.Read(mut f, binary.BigEndian, mut h)?
if h.Version != 1 {
	return Err(unsupported(h.Version))
}
```

A file format or a protocol says in which order a number's bytes come: `BigEndian`, the high byte first, network order; `LittleEndian`, the low byte first, as the processor holds it. The order is a value, `binary.Order`, so a format that names its order in its own header is read the same way. `NativeEndian` is the processor's, for data that never leaves the machine.

**One number** is read from a slice and written into one by the order's methods, for 16, 32 and 64 bits:

```go
length := binary.BigEndian.Uint32(packet[4:]) ?? return Err(short())   // None when fewer than 4 bytes
binary.LittleEndian.PutUint16(mut buf, 7)                                // false, writing nothing, when too short
binary.BigEndian.AppendUint64(mut out, id)
```

**A whole value** of a fixed size, a number of a stated width, a float, a `bool`, or an array or a struct of them, is laid out field after field in the order the fields are declared, with nothing between:

| Function | What it does |
|---|---|
| `Read(mut r, order, mut v)`, `Write(mut w, order, ref v)` | over a stream; `Read` gives `false` when the input ends before the value begins |
| `Decode(ref buf, order, mut v)`, `Encode(mut buf, order, ref v)`, `Append(mut buf, order, ref v)` | over bytes |
| `Size<T>()` | the bytes a `T` takes |

A blank field, `_ u16` or `_ [6]u8`, is a format's reserved bytes: written as zeros and passed over when read. A `bool` is one byte, `1` or `0`, and any other byte is an error, so a byte has one reading. `int` and `uint` are refused, since a format states its widths: write `i64` or `u64`. A string, a slice, an option or an enum has no fixed size and is refused where the function is used with it, naming the field.

`Read` fills a value the caller made. Only a type with a zero value can be made with `var`, so only plain data can be read into: a struct that owns a file, a lock or a pointer is refused where it is declared, and no byte from a file ever stands in for something the program owns.

**Variable-length integers**, varints, take one byte for a small number and up to ten for a large one, seven bits a byte, as protobuf, WebAssembly and many formats write them:

```go
binary.AppendUvarint(mut out, 300)        // ac 02
binary.AppendVarint(mut out, -1)          // 01, by ZigZag: 0, -1, 1, -2 are 0, 1, 2, 3
length, n := binary.Uvarint(ref buf)?     // the value and the bytes it took
next := binary.ReadUvarint(mut r)? ?? break
```

Input that ends inside a varint is `UnexpectedEOF`; one longer than ten bytes, or whose tenth byte is above 1, overflows 64 bits and is refused, where some readers drop the extra bits and read another number. A varint padded within ten bytes, `81 00` for 1, is read, as every library reads it.

## How fast

Measured on an Apple M1, 8 cores, 16 GB, macOS 27.2.1, Snello with Apple clang 21.0.0, against Go 1.27.4's packages:

| | Snello | Go |
|---|---|---|
| hex, encode 16 KB | 1.14 µs | 12.5 µs |
| hex, decode 32 KB of digits | 1.99 µs | 13.6 µs |
| base64, encode 8 KB | 1.23 µs | 4.1 µs |
| base64, decode 8 KB | 2.13 µs | 4.2 µs |
| binary, encode a 65-byte struct | 52 ns | 168 ns |
| binary, decode a 65-byte struct | 48 ns | 208 ns |
| varint of 1 byte | 4.1 ns | 5.6 ns |
| varint of 3 bytes | 5.4 ns | 6.6 ns |
| varint of 10 bytes | 9.1 ns | 9.4 ns |

A struct is three to four times faster because the compiler writes the code for each type: a read of each field in turn, the sizes constants. Go's `binary.Read` walks a description of the type on every call.
