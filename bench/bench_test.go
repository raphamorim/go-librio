// Package bench compares librio-go with other terminal emulators for Go. It is
// a module of its own so that they are not dependencies of librio-go.
//
// Run it with make bench-compare.
package bench

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"charm.land/cvt"
	librio "github.com/raphamorim/librio-go"
	libghostty "github.com/shintaoku/libghostty-go"
)

// Every emulator has this size, and keeps about this much history.
const (
	cols       = 80
	rows       = 24
	scrollback = 10_000
)

type emulator interface {
	io.Writer
	// screen returns the visible text.
	screen() string
	close()
}

type engine struct {
	name string
	new  func(testing.TB) emulator
}

var engines = []engine{
	{"librio-" + librio.Engine, newLibrio},
	{"cvt", newCVT},
	{"ghostty-wasm", newGhosttyWasm},
}

type librioTerm struct{ *librio.Terminal }

func newLibrio(tb testing.TB) emulator {
	term, err := librio.NewTerminal(librio.WithSize(cols, rows), librio.WithScrollback(scrollback))
	if err != nil {
		tb.Fatal(err)
	}
	return librioTerm{term}
}

func (t librioTerm) screen() string {
	s, err := t.Screen()
	if err != nil {
		panic(err)
	}
	return s.String()
}

func (t librioTerm) close() { t.Close() }

type cvtTerm struct{ *cvt.Emulator }

func newCVT(testing.TB) emulator {
	term := cvt.NewEmulator(cols, rows)
	term.SetScrollbackSize(scrollback)
	go io.Copy(io.Discard, term) // replies block it otherwise
	return cvtTerm{term}
}

func (t cvtTerm) screen() string { return t.String() }
func (t cvtTerm) close()         { t.Close() }

// github.com/gx14ac/libghostty-go: Ghostty as WebAssembly, in wazero.
type ghosttyWasmTerm struct{ term *libghostty.Terminal }

var ghosttyRuntime *libghostty.Runtime

func newGhosttyWasm(tb testing.TB) emulator {
	ctx := context.Background()
	if ghosttyRuntime == nil {
		r, err := libghostty.NewRuntime(ctx)
		if err != nil {
			tb.Fatal(err)
		}
		ghosttyRuntime = r
	}
	// Its scrollback is in bytes, and a cell takes 8.
	term, err := ghosttyRuntime.NewTerminal(ctx, cols, rows, scrollback*cols*8)
	if err != nil {
		tb.Fatal(err)
	}
	return ghosttyWasmTerm{term}
}

func (t ghosttyWasmTerm) Write(p []byte) (int, error) {
	if err := t.term.Feed(context.Background(), p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (t ghosttyWasmTerm) screen() string {
	dump, err := t.term.DumpScreen(context.Background(), libghostty.DumpPlain)
	if err != nil {
		panic(err)
	}
	return string(dump.VT)
}

func (t ghosttyWasmTerm) close() { t.term.Close(context.Background()) }

// The same workloads as librio-go's own benchmarks, about 64 KiB each.
var workloads = []struct{ name, line string }{
	{"ASCII", "the quick brown fox jumps over the lazy dog, then does it again\r\n"},
	{"Color", "\x1b[1;32mok\x1b[0m \x1b[38;5;208mpkg/a\x1b[0m \x1b[38;2;90;90;90m0.12s\x1b[0m \x1b[4mx\x1b[24m\r\n"},
	{"Unicode", "漢字かな交じり文 résumé naïve 🎉 👨‍👩‍👧 Ελληνικά кириллица\r\n"},
	{"Cursor", "\x1b[5;10Ha\x1b[12;40Hb\x1b[Kc\x1b[2;2Hd\x1b[3Ae\x1b[7Cf"},
}

func workload(line string) []byte {
	return bytes.Repeat([]byte(line), 64*1024/len(line))
}

// write fails the benchmark on an error, so that a broken emulator is not a
// fast one.
func write(tb testing.TB, e emulator, data []byte) {
	if _, err := e.Write(data); err != nil {
		tb.Fatal(err)
	}
}

func BenchmarkParse(b *testing.B) {
	for _, w := range workloads {
		data := workload(w.line)
		for _, engine := range engines {
			b.Run(w.name+"/engine="+engine.name, func(b *testing.B) {
				e := engine.new(b)
				defer e.close()
				// Fill the scrollback, for the steady state. ghostty-wasm
				// crashes here on Unicode, though not without scrollback.
				for range 16 {
					if _, err := e.Write(data); err != nil {
						b.Skip("crashed: ", err)
					}
				}
				b.SetBytes(int64(len(data)))
				for b.Loop() {
					write(b, e, data)
				}
			})
		}
	}
}

// A line of output, then the text of the full screen.
func BenchmarkScreenText(b *testing.B) {
	line := []byte(workloads[0].line)
	for _, engine := range engines {
		b.Run("engine="+engine.name, func(b *testing.B) {
			e := engine.new(b)
			defer e.close()
			write(b, e, workload(workloads[0].line))
			for b.Loop() {
				write(b, e, line)
				e.screen()
			}
		})
	}
}

// Without the time to load an engine, once per process.
func BenchmarkNew(b *testing.B) {
	for _, engine := range engines {
		b.Run("engine="+engine.name, func(b *testing.B) {
			engine.new(b).close()
			for b.Loop() {
				engine.new(b).close()
			}
		})
	}
}

// The emulators must agree on the result for their speed to be comparable.
func TestSameScreen(t *testing.T) {
	for _, w := range workloads {
		var want string
		for i, engine := range engines {
			e := engine.new(t)
			write(t, e, workload(w.line))
			lines := strings.Split(e.screen(), "\n")
			for i := range lines {
				lines[i] = strings.TrimRight(lines[i], " \r")
			}
			got := strings.TrimRight(strings.Join(lines, "\n"), "\n")
			e.close()
			if i == 0 {
				want = got
			}
			if got == "" || got != want {
				t.Errorf("%s: %s shows\n%s\nbut %s shows\n%s", w.name, engine.name, got, engines[0].name, want)
			}
		}
	}
}
