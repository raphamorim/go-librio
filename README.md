# librio-go

Go bindings for librio, the terminal emulator core of
[Rio](https://github.com/raphamorim/rio).

A `rio.Terminal` parses what a program prints, keeps the screen and the
scrollback, and encodes keys, pastes and mouse events for the program. It has
no PTY and does no I/O: your code carries the bytes. Use it to test terminal
programs, to show a remote session (SSH, WebSocket), or to put a terminal in
your own user interface.

The package uses cgo. It links `native/`, a small Rust crate in this
repository that wraps librio's Rust API in a private C ABI
(`native/include/rio_go.h`). Build it with the script in this repository.

## Build

You need Go 1.24 or later, a C compiler, `pkg-config`, `git`, and
[rustup](https://rustup.rs).

```sh
scripts/build-librio.sh
export PKG_CONFIG_PATH="$PWD/.librio/lib/pkgconfig"
go test ./...
```

The script installs the Rust toolchain in `native/rust-toolchain.toml` (the
one Rio pins) and builds `native/`. Cargo fetches librio from the Rio commit
that `native/Cargo.toml` pins, and `native/Cargo.lock` fixes every other
crate. librio is built without its default features (no PTY, no image
decoding). The script installs `lib/librio_go.a` and `lib/pkgconfig/rio_go.pc`
under a prefix (the first argument; `./.librio` when you give none) and prints
the `PKG_CONFIG_PATH` export to use.

- `RIO_SRC=/path/to/rio scripts/build-librio.sh` builds against a local Rio
  checkout instead.
- `RIO_CACHE` sets where the cargo build goes
  (`${XDG_CACHE_HOME:-~/.cache}/librio-go` by default).

`native/` and the Go code change together. `New` returns `ErrABIMismatch` when
the library was built from a different `native/`: run the script again.

## Quick start

```go
term, err := rio.New(rio.DefaultOptions()) // 80x24, 10000 lines of scrollback
if err != nil {
	log.Fatal(err)
}
defer term.Close()

term.Write([]byte("\x1b[1mHello\x1b[0m, world\r\n")) // what the program prints

frame, _ := term.Snapshot()
fmt.Println(frame.LineText(0))            // "Hello, world"
fmt.Println(frame.Cell(0, 0).Style&rio.StyleBold != 0) // true
```

## The two directions

- **Into the emulator**: `Write` takes the program's output, the bytes it
  prints. Read from the PTY, socket or pipe of the program and write here.
  `Terminal` is an `io.Writer`, and a UTF-8 character or an escape sequence can
  be split across writes.
- **To the program**: `SendText`, `SendKey`, `Paste`, `SetFocus`, mouse
  reports, and replies to queries that the program wrote (for example a cursor
  position report for `ESC [ 6 n`) make bytes for the program. They are
  queued in order. Take them with `DrainOutput` or `ReadOutput` and write them
  to the program's input.

```go
term.Write([]byte("\x1b[6n"))  // the program asks where the cursor is
reply := term.DrainOutput()    // "\x1b[1;1R": send it to the program
```

`Events` returns what the program asked of the host: a title change, a bell,
a clipboard write (OSC 52), a progress report, a desktop notification. Native
code never calls Go: librio's callbacks copy their data into queues in
`native/`, and `Events` and `DrainOutput` read them.

## Snapshots

`Snapshot` copies the visible screen into a `Frame` that Go owns: cells with
text, width, colors and styles, the cursor, the selection, the scroll offset,
the rows that changed since the previous snapshot, and OSC 8 links
(`Frame.LinkAt`). A frame does not change after you take it.

During a synchronized update (mode 2026) `Snapshot` shows the screen of the
previous snapshot, for up to `SyncTimeout` (one second) after the program
started it. When the program sends nothing more, take one more snapshot about
`SyncTimeout` after the last `Write`, so the held screen shows.

## Threading

A `Terminal` is safe for concurrent use: one mutex serializes its methods.
Call `Close` to free the native memory; after it, methods return `ErrClosed`.

## Examples

- [`examples/headless`](examples/headless): feeds bytes and prints the
  screen and a styled cell. `go run ./examples/headless`
- [`examples/pty`](examples/pty): runs a program in a PTY, pipes both
  directions, and prints text frames. It is its own module, so this module
  has no third-party dependencies. `cd examples/pty && go run . [command]`
- `ExampleTerminal_DrainOutput` in [`example_test.go`](example_test.go): a
  cursor position query and its reply.

## License

MIT, the same license as Rio. See [`LICENSE`](LICENSE).
[`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) lists the notices for Rio
and for the crates in the native library, which a program that links it must
carry.
