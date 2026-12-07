# go-librio

A terminal emulator core for Go: [Rio](https://github.com/raphamorim/rio)'s VT
parser, grid, scrollback, input encoding and image protocols. Bring your own
renderer, or none.

It runs [`librio`](https://github.com/raphamorim/rio/tree/main/librio) with one of
two engines behind the same API. Neither needs a Rust toolchain.

| | cgo | WebAssembly |
|---|---|---|
| Runs librio as | a prebuilt static library | a module in [wazero](https://github.com/tetratelabs/wazero) |
| Used when | cgo is enabled, on macOS arm64 | otherwise |
| Speed | 2 to 4 times faster parsing, no startup cost | see [Benchmarks](#benchmarks) |
| Cross-compiles | needs a C toolchain | like any Go code |
| Isolation | in your process | no access to memory, files or network |

`librio.Engine` says which one a build uses. The build tag `librio_wasm` always
selects WebAssembly. **Use it if you show output you don't trust**, for example on
a server: the kitty graphics protocol lets a program name a file for the terminal
to read, and the cgo engine does read it.

With either engine, a Rust panic is an error from that one terminal, not a crash
of your program.

Other platforms have no prebuilt library yet. On Linux and Intel Macs you can try
your own, which is untested: run `make native` in a checkout and build with
`-tags librio_cgo`, or `-tags librio_cgo,musl` on Alpine.

```sh
go get github.com/raphamorim/go-librio
```

```go
term, err := librio.NewTerminal(
	librio.WithSize(80, 24),
	// Encoded input, and replies to the program's queries.
	librio.WithOutput(func(p []byte) { pty.Write(p) }),
	librio.WithEvents(func(e librio.Event) {
		switch e := e.(type) {
		case librio.TitleEvent:
			fmt.Println("title:", e.Title)
		case librio.BellEvent:
			fmt.Println("ding")
		}
	}),
)
if err != nil {
	log.Fatal(err)
}
defer term.Close()

// A Terminal is an io.Writer for the program's output.
go io.Copy(term, pty)

// Input is encoded for the modes the program has set.
term.Key(librio.KeyEvent{Key: librio.KeyUp})
term.Key(librio.KeyEvent{Rune: 'c', Mods: librio.ModCtrl})
term.Paste("text")

// A Screen is an immutable snapshot.
screen, err := term.Screen()
for row := range screen.Rows {
	if !screen.Dirty(row) {
		continue
	}
	for col, cell := range screen.Row(row) {
		draw(row, col, cell.Text(), screen.RGB(cell.FG), screen.RGB(cell.BG), cell.Attrs)
	}
}
```

There is also selection, regex search, hyperlinks and URL detection, `ScreenText`
for the visible text, `Text` and `Serialize` for the whole buffer, and kitty, sixel and iTerm2 images.

[`examples/snap`](examples/snap) runs a program in a PTY and prints its screen:

```sh
cd examples/snap
go run . -keys ':set number\r' vim -n main.go
```

Close terminals when you are done with them. The cgo engine's memory is not
garbage collected.

## Benchmarks

Both engines run the same Rust code and the same Go code around it. Medians of 8
runs on an Apple M3 Pro with Go 1.25, from `make bench`:

| | WebAssembly | cgo | |
|---|--:|--:|--:|
| Parse plain ASCII | 360 MB/s | 1419 MB/s | 3.9x |
| Parse colored text | 96 MB/s | 253 MB/s | 2.6x |
| Parse Unicode and emoji | 73 MB/s | 239 MB/s | 3.3x |
| Parse cursor movement | 90 MB/s | 201 MB/s | 2.2x |
| Write and snapshot, one row changed | 4.0 µs | 2.6 µs | 1.6x |
| Write and snapshot, all of 80x24 changed | 56 µs | 32 µs | 1.8x |
| Write one byte | 149 ns | 160 ns | 0.9x |
| Encode a key | 250 ns | 259 ns | 1.0x |
| Create a terminal | 191 µs | 7.9 µs | 24x |
| Load the engine, once per process | 520 ms | none | |
| Load the engine from the disk cache | 19 ms | none | |

Parsing is in 64 KiB writes. For single bytes and keys the cost of the call
dominates, and calling into wazero is slightly cheaper than cgo.

A program that shows one line takes 0.5 s and 60 MB with WebAssembly, and under
10 ms and 9 MB with cgo. Its stripped binary is 7.7 MB or 4.6 MB.

To avoid most of the WebAssembly engine's startup in short-lived programs, cache
the compiled module on disk:

```go
runtime, err := librio.NewRuntime(librio.WithCacheDir(dir))
term, err := runtime.NewTerminal()
```

On architectures wazero has no compiler for (anything but amd64 and arm64) the
module is interpreted, which works but is much slower.

### Other emulators

[`bench/`](bench) compares go-librio with other terminal emulators for Go. It is a
module of its own, so they are never dependencies of yours. On the same machine and
workloads as above, at 80x24 with about 10,000 lines of scrollback, after checking
that they all end up with the same screen:

| | librio cgo | [go-libghostty] cgo | librio wasm | [libghostty-go] wasm | [cvt] pure Go |
|---|--:|--:|--:|--:|--:|
| Parse plain ASCII, MB/s | 1415 | **1589** | 358 | 40 | 53 |
| Parse colored text, MB/s | 253 | **265** | 103 | 36 | 79 |
| Parse Unicode and emoji, MB/s | 240 | **516** | 73 | crashes | 35 |
| Parse cursor movement, MB/s | 205 | **217** | 88 | 45 | 57 |
| Write a line, get the screen's text, µs | 6.2 | **4.2** | 17 | 43 | 26 |
| Create a terminal, µs | **7.8** | 8.4 | 205 | 653 | 138 |

Parsing is better higher, the others lower. Medians of 8 runs of
`make bench-compare`, with cvt v1.0.0, go-libghostty `5bbe1d0` and libghostty-go
`0684975`.

- The screen's text is from `ScreenText`. `Screen`, which a renderer needs, also
  copies the style of every changed cell and takes longer.
- libghostty-go's module is built for size, and its Ghostty is older than
  go-libghostty's, so the two say little about WebAssembly and cgo in general. It
  crashes on the Unicode workload, but not if scrollback is off.
- cvt and go-librio build with `go get` alone. go-libghostty needs libghostty-vt
  built first, with Zig.

[cvt]: https://github.com/charmbracelet/cvt
[go-libghostty]: https://github.com/mitchellh/go-libghostty
[libghostty-go]: https://github.com/gx14ac/libghostty-go

## Limits

- There is no PTY. Use something like
  [creack/pty](https://github.com/creack/pty), an SSH session or a WebSocket.
- librio does not answer some queries, so programs get no reply when they ask
  for colors (OSC 4, 10, 11 and 12 with `?`), the text area's size in pixels, or
  the clipboard's contents.
- The Glyph Protocol is off.

## The shim package

[`shim/`](shim) is a separate, opt-in binding that pulls instead of pushing:
the host reads the bytes for the program with `ReadOutput` or `DrainOutput`,
and events with `Events`, rather than through callbacks. It does not change
package librio, its engines or the default build. It links its own Rust crate,
[`shim/native`](shim/native), which wraps librio's Rust API in a private C ABI
(`rio_go_*`) and pins the same Rio commit as `vt/`. Its library is built from
source, not committed, so it needs a Rust toolchain and pkg-config:

```sh
shim/build.sh                        # prints the PKG_CONFIG_PATH to export
go test -tags librio_shim ./shim/...
make test-shim                       # Rust checks, tests and examples
```

- `Write` takes the program's output into the terminal. `ReadOutput` and
  `DrainOutput` return what goes to the program: input, pastes and replies.
- `Snapshot` copies the screen into a `Frame` that Go owns.
- A `Terminal` is safe for concurrent use.
- It has no image support. A synchronized update (mode 2026) ends after
  `shim.SyncTimeout`, at the next `Snapshot`, as librio exposes no deadline.
- One binary cannot link it and the cgo engine, as both are Rust static
  libraries. Build package librio with `-tags librio_wasm` to use both.

See [`examples/shim-headless`](examples/shim-headless) and
[`examples/shim-pty`](examples/shim-pty), and
[`shim/THIRD_PARTY_NOTICES.md`](shim/THIRD_PARTY_NOTICES.md) for the licenses
of what its library contains.

## Development

[`vt/`](vt) is the Rust crate that wraps librio in a flat ABI. (Rio's own
`librio-wasm` uses wasm-bindgen, which needs a JavaScript host.) It pins a Rio
commit in `vt/Cargo.toml`. After changing it, rebuild both committed engines;
rustup installs the right toolchain:

```sh
make wasm native
make test   # both engines
make bench
```

CI builds the native library for macOS and for Linux with glibc and with musl, each on
amd64 and arm64, tests it, and uploads it. To keep the repository small, update the
committed ones only for a release, and from a run that passed:

```sh
gh run download <run-id> --pattern 'librio_*'
mv librio_*/librio_*.a . && rmdir librio_*_*/
```

## Credits

- [libghostty-go](https://github.com/gx14ac/libghostty-go), for the approach of the
  WebAssembly engine: a terminal core embedded in a Go package and run by wazero, with
  an instance for each terminal.
- [go-libghostty](https://github.com/mitchellh/go-libghostty), whose API influenced
  this one.
