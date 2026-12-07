# librio-go

A terminal emulator core for Go: [Rio](https://github.com/raphamorim/rio)'s VT
parser, grid, scrollback, input encoding and image protocols. Bring your own
renderer, or none.

It is [`librio`](https://github.com/raphamorim/rio/tree/main/librio) compiled to
WebAssembly, embedded in the package and run by
[wazero](https://github.com/tetratelabs/wazero):

- **No cgo and no Rust toolchain** to use it. It cross-compiles like any Go code.
- **Isolated.** Each terminal is its own WebAssembly instance, with no access to
  files or the network. A crash in one is an error from that terminal, not a
  crash of your program.

```sh
go get github.com/raphamorim/librio-go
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

There is also selection, regex search, hyperlinks and URL detection, `Text` and
`Serialize` for the whole buffer, and kitty, sixel and iTerm2 images.

[`examples/snap`](examples/snap) runs a program in a PTY and prints its screen:

```sh
cd examples/snap
go run . -keys ':set number\r' vim -n main.go
```

## Startup

The first terminal in a process compiles the module, about half a second on an
M3 Pro. Later ones take well under a millisecond. For short-lived programs,
cache the compiled module on disk, which brings startup to about 20 ms:

```go
runtime, err := librio.NewRuntime(librio.WithCacheDir(dir))
term, err := runtime.NewTerminal()
```

On architectures wazero has no compiler for (anything but amd64 and arm64) the
module is interpreted, which works but is much slower.

## Limits

- There is no PTY. Use something like
  [creack/pty](https://github.com/creack/pty), an SSH session or a WebSocket.
- librio does not answer some queries, so programs get no reply when they ask
  for colors (OSC 4, 10, 11 and 12 with `?`), the text area's size in pixels, or
  the clipboard's contents.
- The Glyph Protocol is off.

## Development

[`vt/`](vt) is the Rust crate that wraps librio in a flat ABI. (Rio's own
`librio-wasm` uses wasm-bindgen, which needs a JavaScript host.) It pins a Rio
commit in `vt/Cargo.toml`. After changing it, rebuild the committed
`librio.wasm`; rustup installs the right toolchain:

```sh
make wasm
make test
```
