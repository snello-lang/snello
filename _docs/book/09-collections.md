# 9. Collections: slices, maps and strings

`compiler/internal/backendtest/testdata/slices.snello`, `maps.snello` and `closures.snello` exercise this chapter, and the programs `string-methods`, `slice-methods`, `map-option-result-methods` and `search-long-needle` in `backendtest.go` its methods; `TestStringSearch` and `TestSearchLinear` in `runtime/runtime_test.go` hold the string searches to a plain reference and to linear time. The methods are declared in `compiler/types/library.go`, with the bound each asks of the element, lowered in `compiler/llvm/methods.go`, and the string searches are the runtime's, in `runtime/c/string.c`.

A slice is an owned, growable list. A map is an owned table from keys to values. A string is an owned sequence of bytes holding UTF-8 text. All three own their memory, so the rules of chapter 5 apply to them: they move when assigned or passed by value, they are lent with `ref` and `mut`, and they are freed when their owner is dropped. None of them is ever `nil`; a slice or map declared without a value is empty and ready to use.

## Slices

A slice literal lists its elements, and `make` builds one of a given length, filled with the element's zero value; for an element with no zero value, a pointer or a type with `Drop` (chapter 18), `make([]T, 0, n)` reserves the room and `Push` fills it:

```go
xs := []int{3, 1, 2}
path := []string{}
buf := make([]int?, cap)
```

`len(xs)` is the number of elements and `cap(xs)` the room before the next growth. `xs[i]` reads or writes an element, and an index outside the slice stops the program with `index out of range [5] with length 3`. `xs[lo:hi]` lends the elements from `lo` up to `hi`: the result is a borrow of the slice, with the type `ref []T`, or `mut []T` when `xs` was reached through a `mut`, and of a declared slice type its own, so a view of an `Ints` is a `ref Ints` with the methods `Ints` declares, `(mut is[1:]).Bump()`, and passes where a `ref []int` is wanted, as `ref is` does. A view of a declared string type is one too, `n[1:]` a `ref Name`, compared with a literal as the value is, `n[1:3] == "ne"`, and converted to read it as a string, `show(string(n[1:]))`, since `string` is itself a named type and the two do not pass for each other unwritten (chapter 5, conversions). A sub-slice is a window on its slice's elements: a function given `mut xs[1:4]` may change, sort and reverse those elements, but their number is the slice's to change, so `Push`, `Pop`, `Insert`, `Remove`, `RemoveValue` and `Clear` on a sub-slice, or replacing it whole, stop the program with `Push on a sub-slice: it lends the elements of its slice and cannot change its length`, before anything is changed. `cap` of a sub-slice is its length.

Growing and shrinking are methods, since a slice owns its elements and the methods say what happens to them:

| Method | What it does |
|---|---|
| `xs.Push(v)` | Appends `v`, growing the slice when it is full |
| `xs.Pop()` | Removes and returns the last element, as `T?`: `None` when the slice is empty |
| `xs.Insert(i, v)` | Puts `v` at index `i`, moving the rest up |
| `xs.Remove(i)` | Removes and returns the element at `i` |
| `xs.RemoveValue(v)` | Removes the first element equal to `v`; reports whether one was found |
| `xs.Contains(v)` | Reports whether an element equals `v` |
| `xs.Index(v)` | The position of the first element equal to `v`, as `int?`: `None` when there is none |
| `xs.First()`, `xs.Last()` | The first or last element as a borrow, `ref T?`: `None` when the slice is empty |
| `xs.Extend(ys)` | Appends a clone of every element of `ys`, growing the slice once; a `Clone` the element's type writes runs for each |
| `xs.Copy(src)` | Copies the elements of `src` to the start of `xs`, as many as the shorter of the two holds, and returns how many; the length is kept, and the elements must be `Copy` |
| `xs.CopyWithin(lo, hi)` | Moves `xs[lo:hi]` to the start of `xs`, the ranges possibly overlapping; the length is kept, a range `xs[lo:hi]` could not take panics, and the elements must be `Copy` |
| `xs.Grow(n)` | Makes room for `n` more elements in at most one allocation and keeps the length; an `n` of zero or less does nothing, and one no memory could hold panics |
| `xs.Truncate(n)` | Drops the elements from `n` on and keeps the room; an `n` past the end changes nothing, and zero or less empties the slice |
| `xs.Clear()` | Removes every element and keeps the room |
| `xs.Swap(i, j)` | Exchanges the elements at `i` and `j`, moving each into the other's place |
| `xs.Reverse()` | Reverses the elements in place |
| `xs.Sort()`, `xs.SortBy(less)` | Sort in place, keeping equal elements in their order; `Sort` orders numbers and strings, `SortBy` takes the ordering as a function |
| `xs.Clone()` | A new slice holding a copy of every element |

The `slices` package adds what these do not, as functions over a slice lent, `ref xs`, or lent for changing, `mut xs`, since a method on `[]T` is the language's:

| Function | What it does |
|---|---|
| `slices.IndexBy(ref xs, f)`, `slices.ContainsBy(ref xs, f)` | The position of the first element `f` says yes to, as `int?`, and whether there is one |
| `slices.Min(ref xs)`, `slices.Max(ref xs)` | The least and the greatest element by `Cmp`, as `ref T?` |
| `slices.Equal(ref xs, ref ys)` | Whether two slices hold the same elements in the same order |
| `slices.Retain(mut xs, predicate)` | Drops the elements `predicate` refuses, in place, keeping the order |
| `slices.Dedup(mut xs)` | Drops each element equal to the one before it, so a sorted slice holds each value once |
| `slices.Fill(mut xs, ref v)` | Sets every element to a clone of `v` |
| `slices.Concat(ref a, ref b, ...)`, `slices.Repeat(ref xs, n)` | A new slice of clones of the elements, joined, or repeated `n` times; `Repeat` gives `([]T)?`, `None` for a negative `n` or one no memory could hold |
| `slices.Chunks(ref xs, n)`, `slices.Windows(ref xs, n)` | Walks over the slice in pieces of `n`, and over every run of `n` neighbours, each piece lent |
| `slices.EachChunk(mut xs, n, f)` | Gives `f` each piece of `n` lent for changing, since a walk cannot lend for changing |

`sort` orders and searches: `sort.Sort(mut xs)` and `sort.SortBy(mut xs, less)`, `sort.Search(ref xs, ref x)` on a sorted slice and `sort.SearchBy(ref xs, cmp)` with the order as a function, and `sort.IsSorted`.

`Push`, `Pop`, `Insert`, `Remove`, `RemoveValue`, `Clear`, `Swap`, `Reverse`, `Sort`, `Extend`, `Copy`, `CopyWithin`, `Grow` and `Truncate` change the slice, so they need it owned or lent with `mut`; through a `ref` they are an error. `Swap` is how an algorithm moves elements it does not own a copy of: Go's `xs[i], xs[j] = xs[j], xs[i]` would move each element out of the slice, which is refused for a type that is not `Copy`, `cannot move xs[j] out of the slice`. The core tree uses most of them:

```go
t.nodes.Push(Node{value: value, parent: Some(parent), children: []NodeID{}, live: true})
t.nodes[parent].children.Push(id)
children := t.nodes[id].children.Clone()
t.nodes[parent].children.RemoveValue(id)
path.Reverse()
```

The range form of `for` walks a slice. `for i, x := range xs` gives the index and the element; `for _, x := range xs` only the element; `for i := range xs` only the index. The element is lent, not copied, when the slice is reached through a borrow, so through a `mut` the loop can change it in place:

```go
func (b mut Bag) bump() {
    for _, v := range b.items {
        *v += 1
    }
}
```

Ranging over an owned slice by value moves each element out, as chapter 5 describes, which is how `wordfreq` turns a map into a list.

Two slices do not compare with `==`: equality of a list is a question with more than one answer, and `slices.Equal(ref xs, ref ys)` gives the usual one, element by element. Elements compare, which is what `Contains`, `RemoveValue` and `Index` use, so their element must be `Eq`, or a slice of such elements, which they compare element by element, or a borrow of one, as the pieces `Split` gives are; `Sort` needs `Ord`, `Extend` and `Clone` need `Clone`, and `Copy` and `CopyWithin` need `Copy`, and the compiler says so at the call: `Contains needs the elements to be Eq: Point is not`. A `[]byte` has the string's text methods of its own, chapter 19: `b.Equal(o)` compares the bytes of two, `b.Find(sub)` and `b.FindLast(sub)` give the offset of a run of bytes, `int?`, by the search `s.Index` makes, and `Count`, `HasPrefix`, `HasSuffix`, the trims, `ToUpper`, `ToLower`, `Fields`, `Lines`, `Split`, `SplitN` and `SplitOnce` work on the bytes as on a string; `b.Index(c)` and `b.Contains(c)` find one byte, as they find one element of any slice.

## Strings

A string is immutable bytes. `len(s)` is its length in bytes and `s[i]` the byte at `i`, of type `byte`; `s[lo:hi]` lends the bytes between, as a `ref string`. `+` builds a new string from two, and `==` and `<` compare bytes. `for i, r := range s` yields each rune and the byte offset it starts at, and the string is lent for the loop; chapter 19 has runes, the `unicode` packages and what a string that is not valid UTF-8 reads as. `[]byte(s)` copies the bytes into a slice that can be changed, and `string(b)` copies a byte slice into a string; both leave their operand as it was. When no code reads the operand after the conversion, the compiler gives its bytes to the new value instead of copying them, which the program cannot see: a function that builds a string in a buffer and returns `string(out)` makes one allocation, not two.

Operations on text are methods. Most return views into the string, which cost nothing and live as borrows do:

| Method | Returns |
|---|---|
| `s.Len()` | The length in bytes, like `len(s)` |
| `s.Bytes()` | The bytes as a `ref []byte`, a view with nothing copied: what an `io.Writer` is handed, where `[]byte(s)` copies |
| `s.Trim()` | `s` without white space at either end, as a borrow: Go's `strings.TrimSpace` |
| `s.Fields()` | The pieces between white space, each a borrow; use it in a `for` |
| `s.Lines()` | The lines, without their newline or a carriage return before it, each a borrow; a last line without a newline counts, a trailing newline makes no empty one. Go's `strings.Lines` keeps each newline |
| `s.Split(sep)` | The pieces between each `sep`, likewise; an empty `sep` gives each UTF-8 sequence, and none of an empty string |
| `s.SplitOnce(sep)` | The parts before and after the first `sep`, as `(ref string, ref string)?` |
| `s.SplitN(sep, n)` | At most `n` pieces, the last holding the rest; zero or less gives none, since `Split` is the name for all |
| `s.SplitAfter(sep)`, `s.SplitAfterN(sep, n)` | The same cuts made after each `sep`, so each piece but the last keeps it and the pieces join back to `s` |
| `s.TrimSpace()` | The same as `Trim`, under Go's name |
| `s.TrimPrefix(p)`, `s.TrimSuffix(p)` | `s` without `p` at its start or end, as a borrow; `s` itself when `p` is not there |
| `s.CutPrefix(p)`, `s.CutSuffix(p)` | The rest after `p` at the start, or before `p` at the end, as `ref string?`: `None` when `p` is not there, so `if rest := line.CutPrefix("--") { ... }` says whether it cut |
| `s.TrimLeft(cutset)`, `s.TrimRight(cutset)`, `s.TrimAny(cutset)` | `s` without the runes of `cutset` at its start, its end, or both, as a borrow: `line.TrimAny(" -")` strips spaces and dashes from both ends |
| `s.Index(t)`, `s.LastIndex(t)` | The offset of the first or last `t`, as `int?`: `None` when it is not there |
| `s.IndexAny(chars)`, `s.LastIndexAny(chars)`, `s.ContainsAny(chars)` | The offset of the first or last rune that is one of the runes of `chars`, as `int?`, and whether there is one: `line.IndexAny(":=")` finds the first of either |
| `s.IndexByte(c)`, `s.LastIndexByte(c)` | The offset of the first or last byte `c`, as `int?` |
| `s.Count(t)` | How many times `t` occurs without overlapping; an empty `t` counts the runes plus one |
| `s.Replace(old, new, n)`, `s.ReplaceAll(old, new)` | A new, owned string with the first `n`, or every, `old` replaced; `n` of zero or less replaces none |
| `s.HasPrefix(t)`, `s.HasSuffix(t)`, `s.Contains(t)` | Whether `t` begins, ends or appears in `s` |
| `s.ToUpper()`, `s.ToLower()` | A new, owned string, every letter changed by Unicode's full case mapping, so `"ß".ToUpper()` is `"SS"` (chapter 19) |
| `s.Clone()` | A new, owned copy of `s` |

Text is UTF-8: `ToUpper` and `ToLower` change every letter by Unicode's full case mapping, `"àéî".ToUpper()` is `ÀÉÎ` and `"ß".ToUpper()` is `SS` (chapter 19), white space for `Trim` and `Fields` is what Unicode calls white space, a no-break space or an ideographic space among it, and a byte that is not valid UTF-8 reads as the replacement character U+FFFD, which `ToUpper` writes in its place. `compiler/internal/backendtest/testdata/unicode.snello` checks each against Go's output. A slice expression out of range stops the program in Go's words, `slice bounds out of range [3:1]` or `[:10] with length 3`, and so does `make` with a negative length or a capacity below it, `makeslice: len out of range`.

The pieces `Fields`, `Lines`, `Split` and `SplitN` yield borrow the string they came from, so `for _, w := range text.Fields()` lends `text` for the loop; they come as a slice of borrows, `[]ref string`, a type a program writes too (chapter 6). To keep a piece, clone it or build an owned string from it, which is what `wordfreq` does with `w.ToLower()` before using the word as a map key. `SplitOnce` is made for `if` with a binding: A variable holding the pieces holds the string as long as it is used, as a variable holding a `ref string` does: `parts := s.Split(",")` then `s = t` while `parts` is still read is refused, `cannot assign to s: s is borrowed by parts`, and pieces of another string pushed or extended into `parts` make it hold that string too.

```go
if (k, v) := line.SplitOnce("=") {
    settings.Insert(k.Trim().Clone(), v.Trim().Clone())
}
```

## Maps

A map holds one value per key. A map literal lists its entries, or none, and `make(map[K]V)` is the same as the empty literal:

```go
kv := map[string]string{}
counts := map[string]int{}
```

`m[k] = v` stores a value, making the entry when the key is new, and `m[k]` reads one. Reading a key that is not there gives the value type's zero value and leaves the map unchanged, so `counts[w] += 1` counts a word whether or not it was seen before. For values with no zero value, chapter 18, reading `m[k]` and writing part of it, `m[k].f = v`, are refused: `m.Get(k)` and `m.GetMut(k)` say whether the key is there, and `m[k] = v` stores a whole value. `len(m)` is the number of entries.

The methods say what happens to the entry:

| Method | What it does |
|---|---|
| `m.Get(k)` | The value as a borrow, `ref V?`: `None` when the key is absent |
| `m.GetMut(k)` | The same as a `mut V?`, to change the value in place |
| `m.Insert(k, v)` | Stores `v` under `k`, replacing what was there |
| `m.GetOrInsert(k, v)` | The value under `k` as a `mut V`, storing `v` first when the key is absent; one lookup either way, and `k` and `v` are dropped when the key is there |
| `m.Remove(k)` | Takes the entry out and returns its value as `V?` |
| `m.Contains(k)` | Whether the key is there |
| `m.Retain(predicate)` | Calls `predicate(ref k, mut v)` once per entry, in order, and drops every entry it returns false for; a kept value may be changed |
| `m.Clone()` | A new map with a clone of every entry; its keys and values must be `Clone` |

`GetOrInsert` is the counter's method when `m[k] += 1` will not do, a value with no zero value or one to build only once: `*groups.GetOrInsert(key, 0) += 1`.

`Get` and `GetMut` answer with an optional because the entry may be absent, which is what `config` relies on:

```go
text := kv.Get(ref key) ?? return Err(Missing(key))
```

A key is any type that is `Eq` and `Hash` (chapter 11): numbers, strings, booleans, enums and tuples of those by their structure, an owned pointer and a `ref` by what they point at, and a struct that lists `Hash`. A slice, a map or a trait value cannot be a key, and the compiler says so at the map type. A map owns its keys and values, so inserting a borrowed string clones it first: `kv.Insert(k.Trim().Clone(), v.Trim().Clone())`. Where the text outlives the map there is nothing to clone: a `map[ref string]int` keeps the borrows themselves (chapter 6, "Maps of borrows").

`for k, v := range m` walks the entries in the order they were inserted, which is also the order a map prints in: `map[one:1 two:2]`. Through a `mut` borrow the values are lent for writing, as slice elements are; ranging over an owned map by value moves each key and value out, which is how `wordfreq` turns its counts into a list to sort; a map that holds borrows is lent to the loop instead, and keeps its entries.

Two maps do not compare with `==`, for the same reason two slices do not.

The `maps` package walks and fills a map: `maps.Keys(ref m)` and `maps.Values(ref m)` are walks over the keys or the values alone, lending each in insertion order, with the adapters of chapter 31, `maps.Keys(ref ages).Map(clone).Collect()`; `maps.Extend(mut m, mut it)` adds the pairs an iterator gives, a key already there taking the new value, and `maps.FromIter(mut it)` makes a map of them.

## Deques and sets

Two collections of the standard library stand beside the slice and the map. A `deque.Deque<T>` is a queue with two ends: `PushBack` and `PopFront` make a queue, `PushBack` and `PopBack` a stack, and `Front`, `Back` and `Get` read without removing. Each takes constant time, a push amortized over the doubling of the buffer, since the elements lie in a ring over one buffer, where a slice used as a queue moves every remaining element down on each `Remove(0)`. A deque has no zero value, since it frees its buffer when it goes: one comes from `deque.New<T>()`, or from `deque.WithCapacity<T>(n)`, which gives `None` for a room no memory could hold: `deque.WithCapacity<int>(100) ?? deque.New<int>()`. A deque prints as `deque[a b c]` and a set as `set[a b c]`.

The middle is reached too: `d.Insert(i, v)` and `d.Remove(i)` move the shorter side of the ring, at most half the elements, where a slice moves everything after `i`; an `i` past either end clamps for `Insert` and gives `None` for `Remove`. `d.Rotate(n)` turns the deque `n` places toward the back, the last `n` elements coming round to the front, a negative `n` the other way, by moving the fewer elements; a full ring moves none. `d.Truncate(n)` keeps the first `n`, `d.Retain(predicate)` drops the elements `keep` refuses in one pass, `d.Extend(mut it)` adds an iterator's items at the back, and `deque.Contains(ref d, ref v)` and `deque.Index(ref d, ref v)` find an element by `Eq`, functions since they ask more of `T` than the type does. A range over the deque lent `mut` changes the elements in place: `for v := range mut d { *v *= 2 }`.

```go
queue := deque.New<NodeID>()
queue.PushBack(start)
for {
	n := queue.PopFront() ?? break
	visit(n)
}
```

A `set.Set<T>` holds each value once, for a `T` that is `Eq` and `Hash` as a map's key is. `Insert` adds a value and reports whether it was new, `Contains` asks, `Remove` takes one out and reports whether it was there, and `set.From(xs)` makes one from a slice. It is a map of the values to nothing, as Go writes `map[T]struct{}`, so it costs what the map costs.
`set.FromIter(mut it)` and `s.Extend(mut it)` take the items of an iterator of owned values, and `s.Retain(predicate)` drops the values `predicate` refuses.

The algebra changes a set in place by another set, which it takes and uses up, moving the values and copying nothing: `a.Union(b)` adds `b`'s values, `a.Intersection(b)` keeps only the values `b` holds too, `a.Difference(b)` removes the values `b` holds, and `a.SymmetricDifference(b)` leaves the values held by exactly one of the two. After the call `b` is gone; to keep it, give a copy, `a.Union(set.Clone(ref b))`, so the one copy a program pays is written where it is paid. `a.IsSubset(ref b)`, `a.IsSuperset(ref b)` and `a.IsDisjoint(ref b)` compare two sets and change neither. A walk over what two sets share is a loop: `for v := range b.Iter() { if a.Contains(v) { ... } }`.

```go
seen := set.New<string>()
for _, w := range ref words {
	if !seen.Insert(w.Clone()) {
		fmt.Println("again:", w)
	}
}
```

Both are walked with `range` over the collection lent, which lends each element for the loop: `for v := range ref d` from front to back, and `for v := range ref s` in the order the values were inserted. A walk over a collection is a value with a `Next` method, chapter 3, which the collection's `Iter` gives and `range ref` calls for it, as `range mut` calls `IterMut` where the type has one; `d.Iter()` is written out when adapters follow it, `d.Iter().Filter(f)`. The loop holds the collection lent until it ends, so the body reads it and cannot change it.

## Ordered maps and sets

A `map[K]V` finds a key in constant time and keeps its entries in the order they were inserted. When the keys themselves must stay in order, least first, `btree.Map<K, V>` and `btree.Set<T>` do, for a `K` or `T` that is `Ord`: a range over either walks the keys in the order of their `Cmp`, `First` and `Last` read the ends, `PopFirst` and `PopLast` take them, and `Range(from, to)` and `From(key)` walk from a given key. The price is `O(log n)` comparisons per lookup instead of one hash, which for a million keys is about twenty.

```go
ranks := btree.New<string, int>()
ranks.Insert("pear".Clone(), 3)
ranks.Insert("apple".Clone(), 1)
if old := ranks.Insert("pear".Clone(), 30) { ... } // Some(3): the key was there
for name, rank := range ref ranks { ... }           // apple 1, then pear 30
for name, rank := range ranks.Range("b", "q") { ... } // from b up to but not q
first := ranks.First() ?? return                   // (ref "apple", ref 1)
```

`Insert` returns the value a key had, or `None` when the key is new; `Get`, `GetMut`, `Contains` and `Remove` are the hash map's, each `O(log n)`. A map has no zero value, since it frees its nodes when it goes: one comes from `btree.New<K, V>()`, and a set from `btree.NewSet<T>()`. A map prints as `map[apple:1 pear:30]`, in key order. A `btree.Set<T>` is the same over values alone: `Insert` reports whether the value was new, `Remove` whether it was there, and it prints as `set[1 3 5]`. Both are B-trees: a node is one block of up to fifteen keys, an inner node's keys each beside the child before it, every leaf at the same depth, a scan of each node's keys on the way down with the last key first, so keys that arrive in order pass each node in one comparison, and no node moved on a change but the one that splits or merges. Chapter 14 names what each operation costs.

## Building a container

A container of your own, a ring that refuses past a size, a slab that hands out numbers, a table that probes for itself, needs slots that may be empty. A `[]T?` gives one, at the cost of a tag beside every value, up to eight bytes for a small `T`. A `buffer.Buffer<T>` gives the same with one bit a slot, kept apart from the values, and checks every reach of a slot by it:

```go
b := buffer.New<string>(8) ?? return     // eight slots, all empty
_ = b.Insert(3, "a".Clone())            // None: stored; Some(v) gives v back when slot 3 is full
fmt.Println(b[3], b.Count())            // a 1
if v := b.Get(4) { ... }                // None: slot 4 is empty
name := b.Remove(3)                     // the value out; slot 3 is empty again
```

Two kinds of reach, as with a slice. `Get`, `GetMut`, `Take` and `Insert` answer with an option, for a slot the container does not know about, a caller's number; `b[i]` and `Remove` are for a slot the container's own rules say is full, and end the program, as `xs[i]` past a slice's end does, when that rule is broken. `Move` and `MoveFrom` move runs of full slots to empty ones, `Grow` makes the buffer longer and keeps every value where it is, `Slice(i, n)` lends a run of full slots as a slice, checked once, and `Full()` walks the full slots in order. Nothing else is needed: what a slot holds is moved in and out, never copied, and the buffer drops what it still holds when it goes.

A container whose size is fixed where it is used, a ring of 64, holds its slots in place with `buffer.Fixed<T, N>` instead, which allocates nothing; [chapter 48](48-lengths-as-parameters.md) shows it. `examples/containers` writes a bounded queue and a slab this way. The standard library's own `deque` and `btree` are written over storage of their own, which skips the checks a container that knows its slots never needs; a buffer costs them a branch on every reach, and is the right tool for a container written outside the library.

## Arrays

An array, `[4]int`, is a value of a fixed length: zero-valued by `var`, written as a literal with its elements in order, `[3]int{1, 2}` leaving the rest zero, indexed to read and write with the same bounds check as a slice, and copied whole on assignment, so a struct of arrays is `Copy` when its elements are. `len` and `cap` are its length. An array prints as a slice does, `[0 5 10 0]`, is cloned element by element inside a type that lists `Clone`, and drops each element that needs it. It is not a slice: it is not pushed to or ranged over yet, and an array is not `Eq` or `Hash` by structure, so a struct holding one writes its own `Eq`. An array a variable, field or element holds is sliced as a slice is: `buf[i:]` is a `ref []T` view of part of it, and `mut buf[i:]` a `mut []T` one, which borrow the array for as long as they live, so the array is not moved or assigned meanwhile and a view of a local array never outlives its function. That is how a function writes into a buffer on its stack and copies the part it wrote once, as `strconv.AppendInt` writes its digits:

```go
var buf [65]byte
i := len(buf)
for n >= 10 {
	i--
	buf[i] = byte('0' + n%10)
	n /= 10
}

i--
buf[i] = byte('0' + n)
out.Extend(ref buf[i:])
```

An array no variable holds, a call's result by value or a literal, is not sliced, since its elements end with the statement; one a call returns borrowed, `first(ref rows)[1:]`, lies in a variable and is. A view never grows: `Push`, `Grow` and `Extend` on it stop the program. `compiler/internal/backendtest/testdata/arrays.snello` and `examples/matrix/matrix.snello`, whose `Mat4` holds a `[16]f64`, run them.

## What the compiler reports

| Message | Meaning |
|---|---|
| `cannot index a value of type int` | Only slices, arrays, maps and strings index |
| `index must be an integer, not string` | A slice index is an integer of any integer type |
| `values of type []int cannot be compared with ==` | Compare elements, or use `Contains`; the same for maps |
| `index out of range [5] with length 3` | At run time: the program stops instead of reading past the end |
| `cannot slice an array that no variable holds` | A call's result or a literal ends with the statement; hold the array in a variable first |
| `index 70 out of bounds for [65]byte` | A constant bound of a slice of an array is past its length |

## What a value costs

A slice is three words, a pointer to its elements, a length and a capacity, and its elements lie one after another in one allocation. A map is eight words: its keys and values lie in insertion order in one block, with each key's hash, and an index finds them, a Swiss table as Go's and Rust's maps are, which compares keys only where seven bits of the hash already match; a removed entry leaves its place until the next growth compacts the block. Keys are hashed with a seed drawn when the program starts, as in Go and Rust, so keys chosen to collide cannot be prepared ahead; the seed changes nothing a program sees, since a range follows insertion order. `make(map[K]V, n)` makes room for `n` entries at once. `Push` doubles the room when it runs out, so appending `n` elements allocates about `log n` times. A string is two words, a pointer and a length, and a literal points at the program's own bytes; only `+`, `Clone`, `ToUpper` and `ToLower` allocate. `string(b)` copies the bytes of a place, which keeps them, and moves those of a temporary, `string(take(mut b))` or `string(built())`, into the string with nothing copied. A borrow of part of either is the same two or three words pointing into the middle, and allocates nothing.
