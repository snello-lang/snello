# 41. Networking

The design is the `net` package of `../design/05-standard-library.md`. The package is `std/net/`, written in Snello: TCP in `net.snello`, addresses as values in `addr.snello`, service names in `port.snello`, UDP, Unix sockets and a connection's options in `socket.snello`, each system's constants in `socket_darwin.snello`, `socket_linux.snello` and `socket_windows.snello`. The runtime's side is the poller and the sockets in `runtime/c/net.c` and the names looked up in `runtime/c/lookup.c`.

A network program is written as blocking code and runs as event-driven code. A read with nothing to read parks its task, and the runtime's poller wakes it when the bytes come, so a server is a task per connection, and ten thousand idle connections are ten thousand parked tasks and no threads.

## A TCP server and its client

`Listen` opens a `Listener` on a host and a port, `Accept` waits for the next connection, and `Dial` makes one. A `Conn` is an `io.Reader` and an `io.Writer`, so `bufio` and `io.Copy` work over it as over a file, and it closes when it goes out of scope:

```go
l := net.Listen("127.0.0.1", 8080)?
for {
	c := l.Accept()?
	spawn serve(c)
}
```

```go
c := net.Dial("127.0.0.1", 8080)?
c.WriteString("hello\n")?
```

A port of 0 asks the system for a free one, which `l.Port()` reports. `Listen("", port)` listens on every address of both families where the system has IPv6, `Listen("0.0.0.0", port)` on every IPv4 address alone, and `Listen("::", port)` on both, an IPv4 client printing as IPv4, `127.0.0.1:50338`. `l.Addr()`, `c.LocalAddr()` and `c.RemoteAddr()` lend the addresses as strings, an IPv6 one in brackets, `"[::1]:8080"`.

## Deadlines

A server must not let a client that stops sending hold its task for ever. A deadline is a point in time after which a read or a write that has not finished fails instead of waiting, with an `io.Error` of Kind `io.TimedOut`, `read tcp 127.0.0.1:50338->127.0.0.1:8080: i/o timeout`. It holds for every read and write from when it is set until it is moved, so one deadline bounds a whole request however many reads it takes, and a server sets one per request:

```go
func serve(c net.Conn) {
	buf := make([]byte, 4096)
	for {
		c.SetReadDeadline(time.Now().Add(30 * time.Second)).Expect("deadline")
		n := match c.Read(mut buf) {
			Ok(n) => n,
			Err(e) => {
				if e.Kind() == io.TimedOut {
					fmt.Println("idle client dropped")
				}
				return
			},
		}
		if n == 0 {
			return // the client closed its side
		}
		c.Write(buf[0:n]).Expect("echo")
	}
}
```

`SetDeadline` sets the reads' and the writes' together, `SetReadDeadline` and `SetWriteDeadline` one of them, and a `Listener`'s `SetDeadline` bounds `Accept`. The zero `Time`, `time.Time{}`, clears a deadline; one that has passed fails every operation at once, even with bytes waiting, until it is set again. `DialTimeout(host, port, timeout)` gives up on a connection not made in time. A write whose deadline passes partway, or that a broken connection cuts short, has written the first `e.Written()` bytes. Every socket of the package, UDP's and Unix's too, has the same deadlines, and a task's cancel, chapter 33, ends any wait with Kind `io.Cancelled`.

## Names

A host is an IPv4 address, `"127.0.0.1"`, an IPv6 one, `"::1"`, or `"fe80::1%en0"` with the interface it is on, or a name, `"example.com"`. A name is looked up through the system's resolver, the hosts file and then the name servers, and `Dial` tries its addresses in the order the system prefers them until one connects. `LookupHost` gives the addresses themselves:

```go
match net.LookupHost("localhost") {
	Ok(addrs) => fmt.Println(addrs), // [::1 127.0.0.1]
	Err(e) => fmt.Println(e),        // lookup nosuch.invalid: no such host
}
```

A name server that does not answer holds a lookup for seconds. The task parks meanwhile, and the lookup runs on a thread of the runtime's that does nothing else, so it holds no worker and stops no other task's sockets; `DialTimeout`'s timeout covers the lookup, `dial tcp: lookup example.com: i/o timeout`. A name with no address is an Error of Kind `io.NotExist`.

`LookupPort` reads a service's port, a number being its own port and a name read from the system's services file, `/etc/services`, or Windows' `drivers\etc\services`:

```go
port := net.LookupPort("tcp", "https")? // 443
```

## Ending one direction, and a connection's options

`CloseWrite` ends a connection's writes while it still reads: the other side reads the end once it has read what came before, which is how a client says its request is whole. `CloseRead` ends its reads, which then return 0 at once:

```go
c.WriteString(request)?
c.CloseWrite()?
reply := io.ReadAll(mut c)?
```

`SetNoDelay(true)`, as every TCP connection starts, sends a small write at once, and `SetNoDelay(false)` gathers small writes into fewer packets. `SetKeepAlive(Some(30 * time.Second))` has the system probe a connection idle for thirty seconds, and every thirty after, so that a peer gone without a word is found; `SetKeepAlive(None)` stops the probes.

## UDP

A `UDPConn` is a UDP socket. `ListenUDP` binds one to a host and a port and reads any peer's datagrams; `ReadFrom` gives the length and the sender, and `WriteTo` answers it:

```go
c := net.ListenUDP("127.0.0.1", 5353)?
buf := make([]byte, 1500)
for {
	n, from := c.ReadFrom(mut buf)?
	c.WriteTo(buf[:n], from)?
}
```

`DialUDP` connects one to a single peer: `Read` and `Write` then take and give that peer's datagrams, as an `io.Reader` and an `io.Writer`, and the system drops any other's. No datagram is sent by the dial, so a peer that does not listen is learned at a read, an Error of Kind `io.Refused` where the system reports it:

```go
c := net.DialUDP("127.0.0.1", 5353)?
c.Write(query)?
n := c.Read(mut buf)?
```

A datagram is read whole, or cut to the buffer given, the rest dropped, as every system cuts it. `LocalAddr` is the address the socket is bound to, with the port the system picked, and `RemoteAddr` the peer, `None` for a socket `ListenUDP` made. `SetBroadcast(true)` lets the socket send to a broadcast address and `SetTTL(hops)` sets how far its datagrams go. `JoinGroup(group, iface)` makes it a member of a multicast group on the interface named, or on the one the system picks for `""`, until `LeaveGroup` or the socket's close; macOS cannot leave an IPv6 group with no interface named, so a program there names it, or closes the socket; `SetMulticastTTL` and `SetMulticastLoopback` set how far the socket's own multicast datagrams go and whether they come back to this machine:

```go
c := net.ListenUDP("", 5353)?
c.JoinGroup(net.ParseAddr("224.0.0.251")?, "")?
```

## Unix sockets

A Unix socket is a connection between programs on one machine, named by a path. `ListenUnix` gives a `UnixListener`, whose `Accept` gives a `Conn`, and `DialUnix` connects to one; the `Conn` is the same type TCP's is, with its deadlines and `CloseWrite`, and its messages name the network, `read unix /tmp/app.sock: ...`:

```go
l := net.ListenUnix("/tmp/app.sock")?
c := l.Accept()?
```

```go
c := net.DialUnix("/tmp/app.sock")?
```

The listener's `Drop` removes its file, so a server started again listens at the same path. On Linux a path that starts with `@` is a name in the abstract namespace, which no file holds. A path taken already, or one too long for the system's address, is an Error. Datagrams over a Unix socket are left out, since Windows has none; UDP on the loopback address serves the need.

## Addresses as values

An `Addr` is an IP address as a value, IPv4 or IPv6, with an IPv6 address's zone, the interface a link-local address is on. It is copied like an integer, compared with `==`, ordered and a map's key, and its zero value is `0.0.0.0`, a real address, so an `Addr` is always one. `ParseAddr` reads one and `String` writes it back in its canonical text, an IPv6 address by RFC 5952, lower case, no leading zeros and its longest run of zero groups as `::`:

```go
a := net.ParseAddr("2001:0db8:0000:0000:0000:0000:0000:0001")?
fmt.Println(a) // 2001:db8::1
b := net.ParseAddr("fe80::1%en0")?
fmt.Println(b.Is6(), b.Zone()) // true en0
```

`AddrFrom4` and `AddrFrom16` make one from its bytes, `As4` and `As16` give them back, `As4` `None` for an IPv6 address. An IPv4 address mapped into IPv6, `::ffff:192.0.2.1`, is an IPv6 address, which `Is4In6` tells and `Unmap` turns into the IPv4 one. `WithZone` gives the address on another interface. `IsLoopback`, `IsMulticast`, `IsPrivate`, `IsLinkLocalUnicast`, `IsGlobalUnicast` and `IsUnspecified` tell the classes apart, a mapped address read as the IPv4 one it holds. `IPv4Unspecified()` and `IPv6Unspecified()` are `0.0.0.0` and `::`. Addresses sort IPv4 first, then by the address, then by the zone's name.

An `AddrPort` is an address and a port, which `ParseAddrPort` reads, `192.0.2.1:80` or `[2001:db8::1]:80`, `AddrPortFrom` makes, and `UDPConn`'s `ReadFrom` and `WriteTo` take. `SplitHostPort` cuts a `host:port` text in two, giving views of its argument, the host without its brackets and the port as text, since it may be a service's name; `JoinHostPort` puts them back together:

```go
host, port := net.SplitHostPort("[::1]:8080")? // "::1", "8080"
net.JoinHostPort("::1", "8080")              // "[::1]:8080"
```

A text that is not an address is an `AddrError`, which says what is wrong with it: `ParseAddr("1.2.3.256"): IPv4 field has value >255`.

## Errors

A failure of a socket is an `io.Error` that names the operation, the network and the address, then the system call and the system's reason, `dial tcp 127.0.0.1:1: connect: connection refused`. Its `Kind` is what a program matches on: `io.Refused` for a refused dial, `io.Reset` for a reset or broken connection, `io.TimedOut` for a deadline passed, `io.Cancelled` for the task's cancel, `io.NotExist` for a name with no address or a service the services file lacks, and `io.Other` for the rest.

## For maintainers

**Where it lives.** Every decision, loop, retry, address layout and error text is Snello. TCP's listen, dial, accept, read and write and its address text are C written before the rule that keeps C out of the library, in `net.c` and `lookup.c`, and stay so; everything this chapter adds beside them is Snello over natives that are each one call of the system, which design note 05's `net` section lists with the reason each is C. An address crosses to them as the system's `sockaddr` in bytes, which `socket.snello` writes and reads by the layout and constants of each system's file. A socket made or accepted is readied as every socket of the runtime is, non-blocking, closed on exec and registered with the poller for both directions.

**A wait.** An operation is tried once; the system's would-block parks the task through `waitReady`, which is `wait_fd` in `net.c`, the same park TCP's reads take, and the loop tries again when the poller wakes it. `deadlinePassed` is read before each try, so a passed deadline fails an operation with data waiting, as TCP's does. A read of UDP is one try, one park and one read per datagram.

**Addresses.** An `Addr` is two `u64`s, the family and a `u32` zone. A zone is a place in `zoneNames`, a package variable holding a `sync.Mutex` of the names seen, a name added once, so that an `Addr` stays a `Copy` value of four words and two of one zone compare by number; printing one copies the name under the lock. `ParseAddr` and `String` follow RFC 4291 and RFC 5952, and their messages are worded after Go's `netip`, which the tests hold them to. The services file is read once, by a `sync.Lazy` in `port.snello`.

**Tests.** `addr_test.snello` holds the parsing and printing to tables of texts, refused ones with their reasons, the classes, the forms and the order; `port_test.snello` the services; `socket_test.snello` UDP's round trips on both families, the dual-stack listener, a cut datagram, deadlines, options and multicast, refusals, a Unix socket's echo and its file's removal, a connection's options and `CloseRead`; `socket_linux_test.snello` the abstract namespace. The compiler's `TestBuildColdCache` builds a program over `net` and `time` with an empty cache, which once failed when a package was loaded on use after one that called it.

**Measured.** UDP's and TCP's round trips over loopback are ahead of Go's on macOS and in the Linux image, and `ParseAddr` with `String` is level with Go's `netip`, `String` alone behind; design note 05's `net` section has the table, the machine and why `String` trails. The round trips came ahead when a keeper that leaves its wait on the poller's events stopped waking another worker first, design note 06's history.
