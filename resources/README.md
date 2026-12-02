# resources

Data from upstream that Snello's library is built from, each copy pinned to a release, checked in so that a build and its tests read it offline, and regenerated into the library by a generator under `runtime/`. Nothing here is compiled into a program as it is: what the library needs of it is written into `runtime/` or `std/` by the generator, and a test fails when that output differs from what this data gives.

| Directory | What | Source | Release | Written into | Update |
|---|---|---|---|---|---|
| `ucd/VERSION/` | The Unicode Character Database's files the tables are read from, and the test files beside them | [unicode.org](https://www.unicode.org/Public/) | 18.0.0 | `runtime/c/unicode.c`, by `runtime/mkunicode.go` | as `runtime/mkunicode.go` says: add the version's files, run `go run mkunicode.go -version VERSION` in `runtime/`, and change the version it, the tests and `unicode.Version` name |

**Keeping it current.** Unicode publishes a new version once a year. Each update is a pull request of its own: change the pinned release, run the update, read what the generated files changed, and run `go test ./runtime ./std`. `TestUnicodeTables` fails when the library's copy is not what the data here gives, so a release brought in is never left out of the library.

**Licences.** The Unicode Character Database is under the [Unicode License](https://www.unicode.org/license.txt).
