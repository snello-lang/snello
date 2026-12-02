# 45. Dates, times and zones: `time`

A program meets time in three shapes, and `time` gives each its own type so that one is never mistaken for another:

| Shape | Type | Example |
|---|---|---|
| An instant, the same moment everywhere | `Time` | when a request arrived, a deadline |
| An instant read in a place's time zone | `Zoned` | a meeting at 11:30 in Paris |
| A date or a time of day that names no zone | `PlainDate`, `PlainTime`, `PlainDateTime` | a birthday, an opening hour, a spreadsheet's timestamp |

A `Duration` is an exact span, `90 * time.Minute`; a `Period` is a span of the calendar, a month whatever its days.

## Instants

`time.Now()` is a `Time`: seconds and nanoseconds since 1970 in UTC, with a reading of the monotonic clock that `Sub` and `Since` measure on. Its accessors, its `Format` and its `String` read it in UTC, `2026-12-02 10:30:00 +0000 UTC`, and `==` means the same instant. A `Time` is `Copy`: it allocates nothing and is passed by value.

```go
start := time.Now()
work()
fmt.Println(time.Since(start))                    // 1.25s
deadline := start.Add(5 * time.Second)
```

`Date(year, month, day, hour, min, sec, nsec)` returns the `Time` of a UTC date, `None` for one that does not exist, 30 February; `Unix`, `UnixMilli` and `UnixMicro` make one from a count since 1970, and the methods of the same names give the count back.

## Dates and times without a zone

A birthday is a day, not an instant: kept as midnight UTC, 1 March is still 28 February in New York, the classic bug. `PlainDate` is a day of the calendar, `PlainTime` a time of day, and `PlainDateTime` both, none of them tied to a zone:

```go
due := time.PlainDate.Of(2026, time.January, 31)?
fmt.Println(due.AddDate(0, 1, 0))                 // 2026-02-28, the day clamped to the month's last
year, week := due.ISOWeek()                      // 2026, 5: Saturday of ISO week 5

opens := time.PlainTime.Of(9, 0, 0, 0)?
fmt.Println(opens.Add(15 * time.Hour))            // 00:00:00, around the clock
start := due.At(opens)                            // 2026-01-31T09:00:00
```

`Of` returns `None` for a day the month lacks; nothing is carried into the next month. The three are `Copy`, compare with `Before`, `After` and `Cmp`, key a map, and print in ISO 8601. A year past 9999 is written in ISO's expanded form, `+012345-01-31`. A `Time`'s `Date()`, `Clock()` and `DateTime()` give its UTC parts as these values.

**How long between two dates.** `Until` gives a `Period`, years, months and days, the end not counted, the way an age is counted:

```go
fmt.Println(birthday.Until(today))                // P41Y2M3D
fmt.Println(birthday.Until(today).Years)          // 41
fmt.Println(start.DaysUntil(end))                 // 365
```

Whole months come first, then the days left, every part of one sign. From 31 January to 28 February is `P28D`, and to 1 March `P1M1D`, since a month after 31 January is 28 February. For a start before its end, `start.Add(start.Until(end))` is `end`. A `Period` prints in ISO 8601: `P0D` when zero, `-P1Y2M` when negative.

## Zones

A `Location` is a time zone: the offsets from UTC a place's clocks have kept and will keep. `LoadLocation` reads one from the IANA database by its name, and a `Time`'s `In` reads the instant there:

```go
paris := time.LoadLocation("Europe/Paris")?
meeting := time.Now().In(ref paris)
fmt.Println(meeting)                              // 2026-12-02 11:30:00 +0100 CET
abbreviation, offset := meeting.Zone()            // CET, 3600
```

A `Zoned` has the accessors a `Time` has, read in its zone, its `Time()`, its `Location()`, and `Zone()`, the abbreviation and the offset at that instant. It holds its `Location`, shared by every value made from it, so a `Zoned` is `Clone`, not `Copy`. Two `Zoned` are equal when they are the same instant in zones of the same name.

`UTC()` is UTC, `FixedZone(name, offset)` a zone that never changes, and `Local()` the machine's: `TZ` when it is set, a zone's name, a file's path after a colon or a POSIX rule such as `EST5EDT,M3.2.0,M11.1.0`, else the system's setting. A zone that cannot be read is UTC.

**Where the zones come from.** On Linux and macOS, the system's database under `/usr/share/zoneinfo`, which the system keeps current, or the directory `TZDIR` names. Windows has no such files, so the library carries a copy of the database for Windows programs alone. A name is matched without regard to case and the zone named as the database spells it, so `europe/paris` loads `Europe/Paris` on every system. A name the database does not hold is a `ZoneError` of kind `NotFound`, saying where it looked; a name that is no zone's, `../x`, is `Invalid`. A zone is read once, kept under the database's spelling, and shared by every later `LoadLocation` of that spelling; a name in another case is matched against the database again on each load, so that the cache holds one entry a zone. Reading a time in a zone takes no lock.

## Times a zone skips or repeats

Twice a year many zones move their clocks. In spring Paris goes from 02:00 straight to 03:00, so 02:30 that day never happens; in autumn 02:00 to 03:00 happens twice. Reading such a time in a zone needs a rule, and `PlainDateTime.In` takes the one of RFC 5545, java.time and JavaScript's Temporal: a skipped time moves forward by the gap, a repeated one is its first passing.

```go
skipped := time.PlainDateTime.Of(2026, time.March, 29, 2, 30, 0, 0)?
fmt.Println(skipped.In(ref paris))                // 2026-03-29 03:30:00 +0200 CEST
```

A program that must choose for itself asks the zone with `Resolve`, whose answer is an enum the compiler holds a `match` to cover:

```go
match paris.Resolve(dt) {
	Unique(at) => book(at),
	Skipped(before, after) => book(after),        // or ask the user
	Repeated(earlier, later) => askWhich(earlier, later),
}
```

**The start of a day.** A day does not always begin at midnight: São Paulo moved its clocks at midnight, so 18 October 2015 began at 01:00. `StartOfDay` gives the first instant that exists; a day's end is the next day's start:

```go
today := time.Now().In(ref paris).StartOfDay()
```

`PlainDate.StartOfDay(loc)` is `None` for a day the zone skipped whole, as Samoa skipped 30 December 2011.

**Arithmetic in a zone.** `Add` adds an exact span, `AddDate` calendar days, keeping the time of day:

```go
noon := time.PlainDateTime.Of(2026, time.March, 28, 12, 0, 0, 0)?.In(ref paris)
fmt.Println(noon.AddDate(0, 0, 1))                // 2026-03-29 12:00:00 +0200 CEST, 23 hours later
fmt.Println(noon.Add(24 * time.Hour))             // 2026-03-29 13:00:00 +0200 CEST
```

## Writing and reading

A layout is strftime's: `%Y-%m-%d %H:%M:%S`. The compiler checks every layout, a literal or a constant, against what it writes: a directive that does not exist, or an hour in a `PlainDate`'s layout, is a compile error, not wrong text.

```
d.Format("%F %H")    // a PlainDate has no time of day: %H
```

The zone's directives are `%z` (`+0100`), `%:z` (`+01:00`), `%Z` (`CET`), and `%Q`, the zone's IANA name, `Europe/Paris`, or its offset for a zone that has none. The layout constants are `RFC3339`, `RFC3339Nano`, `DateTime`, `DateOnly`, `TimeOnly`, `Kitchen`, and `RFC9557`, RFC 9557's timestamp with the zone in brackets:

```go
fmt.Println(meeting.Format(time.RFC9557))         // 2026-12-02T11:30:00+01:00[Europe/Paris]
```

`Parse` reads a `Time`; `PlainDate.Parse`, `PlainTime.Parse` and `PlainDateTime.Parse` read the plain values; and `ParseInLocation` reads a `Zoned`, in the zone the text names with `%Q`, else the one given:

```go
z := time.ParseInLocation(time.RFC9557, "2026-07-02T11:30:00+02:00[Europe/Paris]", ref time.UTC())?
```

Every parse is strict: text the layout does not describe is an error saying where. For RFC 9557, an offset that disagrees with the named zone is refused, compared to the minute, since an offset is written to the minute, and the zone's exact offset then taken; `[!Europe/Paris]`, a zone marked critical, is read; tags after the zone, `[u-ca=iso8601]`, are passed over unless marked critical, `[!x=y]`, which is refused, as is a tag with no key or value, `[=]`. Tags are read only after a layout's `[%Q]` or `[%:Q]`; brackets elsewhere in a layout are its own text. An abbreviation, `%Z`, must be the zone's at that time, and chooses between the two passings of a repeated hour.

## Timers

`Sleep(d)` pauses the task; `After(d)` and `Tick(d)` are channels a time arrives on; a `Timer` and a `Ticker` can be stopped and reset (chapter 10). `AfterFunc` calls a function on a task of its own once the time has passed, and again after each `Reset`. The task owns a value you give it and lends it to the function, as `spawn` moves its arguments into a task:

```go
done := make(chan bool, 1)
reminder := time.AfterFunc(10 * time.Second, done.Clone(), func(send mut chan bool) { send <- true })
defer reminder.Stop()
```

Dropping the `Timer` stops it, as `Stop` does, so keep it for as long as the function is to run. Its channel `C` belongs to the task, and a receive from it would take a firing from the function: leave it alone.

## What it leaves out

Month and day names in other languages, calendars other than the Gregorian, and leap seconds belong with locale data, outside the standard library.

## For maintainers

`std/time/time.snello` holds `Time`, `Duration`, the timers, and the layout machinery: `formatMoment` writes a `moment`, a value taken apart with its zone's offset, abbreviation and name, and `readLayout` reads a text into a `reading`. `plain.snello` holds the plain values and `Period`, each a count of days or nanoseconds read through the calendar `Time` already has. `zone.snello` holds `Location`, the reader of TZif files of RFC 9636 and of POSIX TZ rules, and `periodAt`, a binary search over a zone's transitions with the period in effect when the zone was loaded kept aside, and the footer's rule past the last transition. `zoned.snello` holds `Zoned`, `Resolve` and `ParseInLocation`; `PlainDateTime.In` finds a time's period directly, and weighs candidates only within a day of a change of offset. `Resolve` walks every period the zone's offsets could reach the time from, at most `mostPeriods`, so two changes in one day are each seen. `zoneinfo.snello` holds `LoadLocation`'s cache and `Local`, and `zoneinfo_unix.snello` and `zoneinfo_windows.snello` where each system's zones come from. `time` cannot import `os`, which imports it, so it reads files through natives of its own, each forwarding to the runtime's `os` call; on Windows `GetDynamicTimeZoneInformation` names the registry's zone, which CLDR's table maps to its IANA name.

The Windows copy, `tzdata_windows.snello`, is written by `runtime/mktzdata.go` from `resources/tzdata/` and `resources/cldr/`, which `resources/update.sh` fetches and compiles from the releases it pins. To move to a new IANA release, change `TZ_VERSION` in the script, run `sh resources/update.sh`, and commit what it changed; `TestTzdataTables` fails when the copy is not what the resources give. The tests load their zones from `resources/tzdata/` through `TZDIR`.

Measured against Go's `time` on an Apple M1, macOS 27.2.1, Go 1.27.4, on tzdata 2026f as `resources/` holds it: `t.In(loc).Hour()` in 18.5 ns against 64, `Format` in a zone 55 against 191, `PlainDateTime.In` 101 against Go's `Date` in a zone 159, and `LoadLocation` of a zone already loaded 84 ns against Go's 25.2 µs, which reads the file again each time. On macOS's own files, whose transitions run to 2037, Go's `t.In(loc).Hour()` takes 14 ns against 18; the other rows stay ahead. Design note 05 says where the time goes.
