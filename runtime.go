// Package librio is a terminal emulator core for Go: Rio's VT parser, grid,
// scrollback, input encoding and image protocols, without a renderer.
//
// It embeds librio (https://github.com/raphamorim/rio) compiled to
// WebAssembly and runs it with wazero, so it needs no cgo and no Rust
// toolchain, and works wherever Go does.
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
	"context"
	"crypto/rand"
	_ "embed"
	"fmt"
	"sync"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

//go:generate make wasm

//go:embed librio.wasm
var wasmModule []byte

// Runtime holds the compiled librio module that terminals are instances of.
// Compiling is the slow part, so a program wants one Runtime at most; the
// package-level [NewTerminal] shares one. Create your own to control its
// lifetime or to cache the compiled module on disk.
//
// A Runtime is safe for concurrent use.
type Runtime struct {
	runtime wazero.Runtime
	module  wazero.CompiledModule
	cache   wazero.CompilationCache
}

// RuntimeOption configures [NewRuntime].
type RuntimeOption func(*runtimeOptions)

type runtimeOptions struct{ cacheDir string }

// WithCacheDir keeps the compiled module in dir, which is created if needed,
// so that later processes start without compiling it again. The directory
// holds native code that will be run: it must not be writable by others.
func WithCacheDir(dir string) RuntimeOption {
	return func(o *runtimeOptions) { o.cacheDir = dir }
}

// NewRuntime compiles librio.
func NewRuntime(opts ...RuntimeOption) (*Runtime, error) {
	var o runtimeOptions
	for _, opt := range opts {
		opt(&o)
	}

	ctx := context.Background()
	config := wazero.NewRuntimeConfig()
	r := &Runtime{}
	if o.cacheDir != "" {
		cache, err := wazero.NewCompilationCacheWithDir(o.cacheDir)
		if err != nil {
			return nil, fmt.Errorf("librio: open cache: %w", err)
		}
		r.cache = cache
		config = config.WithCompilationCache(cache)
	}
	r.runtime = wazero.NewRuntimeWithConfig(ctx, config)

	if _, err := wasi_snapshot_preview1.Instantiate(ctx, r.runtime); err != nil {
		r.Close()
		return nil, fmt.Errorf("librio: instantiate WASI: %w", err)
	}
	module, err := r.runtime.CompileModule(ctx, wasmModule)
	if err != nil {
		r.Close()
		return nil, fmt.Errorf("librio: compile: %w", err)
	}
	r.module = module
	return r, nil
}

// Close releases the runtime and every terminal made from it. No terminal of
// the runtime may be in use.
func (r *Runtime) Close() error {
	ctx := context.Background()
	err := r.runtime.Close(ctx)
	if r.cache != nil {
		if cacheErr := r.cache.Close(ctx); err == nil {
			err = cacheErr
		}
	}
	return err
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
	// The module gets a clock, entropy and somewhere to print a panic. It has
	// no file system, network, environment or arguments.
	config := wazero.NewModuleConfig().
		WithName("").
		WithStartFunctions("_initialize").
		WithSysNanotime().
		WithSysWalltime().
		WithRandSource(rand.Reader).
		WithStderr(&t.stderr)
	instance, err := r.runtime.InstantiateModule(context.Background(), r.module, config)
	if err != nil {
		return nil, fmt.Errorf("librio: instantiate: %w", err)
	}
	t.instance = instance
	t.memory = instance.Memory()
	t.bind()

	packed, err := t.call(t.fn.new,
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
