// Package librio is a terminal emulator core for Go: Rio's VT parser, grid,
// scrollback, input encoding and image protocols, without a renderer.
//
// It runs librio (https://github.com/raphamorim/rio) in one of two ways, with
// the same API and no Rust toolchain needed for either. Where cgo is enabled
// and the module has a prebuilt library for the platform, it links that.
// Elsewhere it runs librio compiled to WebAssembly, with wazero, and works
// wherever Go does. The build tag librio_wasm always selects the latter, which
// also keeps librio away from the file system. [Engine] says which is in use.
//
// A [Terminal] is an [io.Writer]: write a program's output to it, and read
// the result with [Terminal.Screen] or [Terminal.Text]. Input goes the other
// way. [Terminal.Key], [Terminal.Paste] and the mouse methods encode what the
// user did for the modes the program has set, and hand the bytes to the
// [WithOutput] function, as do replies to the program's queries.
//
// Rows and columns count from 0 and always come in that order.
package librio

import (
	"fmt"
	"sync"
)

// RuntimeOption configures [NewRuntime].
type RuntimeOption func(*runtimeOptions)

type runtimeOptions struct{ cacheDir string }

// WithCacheDir keeps the compiled module in dir, which is created if needed,
// so that later processes start without compiling it again. It does nothing
// in the cgo engine. The directory
// holds native code that will be run: it must not be writable by others.
func WithCacheDir(dir string) RuntimeOption {
	return func(o *runtimeOptions) { o.cacheDir = dir }
}

// NewTerminal creates a terminal.
func (r *Runtime) NewTerminal(opts ...Option) (*Terminal, error) {
	o := options{cols: 80, rows: 24, scrollback: 10_000, theme: DefaultTheme()}
	for _, opt := range opts {
		opt(&o)
	}
	size := Size{Cols: o.cols, Rows: o.rows, PixelWidth: o.pixelWidth, PixelHeight: o.pixelHeight}
	if err := size.validate(); err != nil {
		return nil, err
	}

	t := &Terminal{
		onOutput: o.onOutput,
		onEvent:  o.onEvent,
		theme:    o.theme,
	}
	engine, err := r.newEngine()
	if err != nil {
		return nil, err
	}
	t.engine = engine

	packed, err := t.call(opNew,
		uint64(o.cols), uint64(o.rows), uint64(o.pixelWidth), uint64(o.pixelHeight),
		uint64(o.scrollback), flag(o.programStatus))
	if err != nil {
		t.Close()
		return nil, err
	}
	if message, failed := t.result(packed); failed {
		err := fmt.Errorf("librio: create terminal: %s", message)
		t.Close()
		return nil, err
	}
	return t, nil
}

var defaultRuntime = sync.OnceValues(func() (*Runtime, error) { return NewRuntime() })

// NewTerminal creates a terminal on a [Runtime] shared by the whole program.
// The first call compiles librio, which takes a moment.
func NewTerminal(opts ...Option) (*Terminal, error) {
	r, err := defaultRuntime()
	if err != nil {
		return nil, err
	}
	return r.NewTerminal(opts...)
}

// Option configures a new terminal.
type Option func(*options)

type options struct {
	cols, rows              uint16
	pixelWidth, pixelHeight uint16
	scrollback              uint32
	onOutput                func([]byte)
	onEvent                 func(Event)
	programStatus           bool
	theme                   Theme
}

// WithSize sets the size in cells, 80 by 24 by default.
func WithSize(cols, rows uint16) Option {
	return func(o *options) { o.cols, o.rows = cols, rows }
}

// WithPixelSize sets the size of the whole grid in pixels. Image protocols
// need it to map images onto cells; without it images are not placed.
func WithPixelSize(width, height uint16) Option {
	return func(o *options) { o.pixelWidth, o.pixelHeight = width, height }
}

// WithScrollback sets how many lines of history to keep, 10000 by default.
func WithScrollback(lines uint32) Option {
	return func(o *options) { o.scrollback = lines }
}

// WithOutput sets the function that receives bytes for the program: encoded
// input, and replies to its queries. Usually it writes them to a PTY.
//
// Calls come one at a time and in order, from inside the Terminal method that
// caused them or from a concurrent one. The terminal is not locked meanwhile,
// so f may use it. f may keep the slice.
func WithOutput(f func([]byte)) Option {
	return func(o *options) { o.onOutput = f }
}

// WithEvents sets the function that receives events such as title changes.
// It is called under the same terms as the [WithOutput] function, and in
// order with it.
func WithEvents(f func(Event)) Option {
	return func(o *options) { o.onEvent = f }
}

// WithProgramStatus enables OSC 7501 program status. The terminal then tells
// programs that ask that it supports status reports, and delivers them as
// [ProgramStatusEvent]s.
func WithProgramStatus() Option {
	return func(o *options) { o.programStatus = true }
}

// WithTheme sets the colors that [Screen.RGB] resolves against.
func WithTheme(theme Theme) Option {
	return func(o *options) { o.theme = theme }
}
