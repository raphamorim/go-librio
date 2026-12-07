//go:build !cgo || librio_wasm || !((darwin && arm64) || librio_cgo)

package librio

import (
	"context"
	"crypto/rand"
	_ "embed"
	"errors"
	"fmt"
	"strings"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

//go:generate make wasm

//go:embed librio.wasm
var wasmModule []byte

// Engine is how this build runs librio: "cgo" or "wasm".
const Engine = "wasm"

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

// engine is an instance of the module.
type engine struct {
	instance api.Module
	memory   api.Memory
	buffer   api.Function
	fns      [opCount]api.Function
	returns  [opCount]bool
	stack    [8]uint64
	stderr   *tail
}

var exports = [opCount]string{
	opNew:                   "rio_new",
	opEvents:                "rio_events",
	opFeed:                  "rio_feed",
	opText:                  "rio_text",
	opPaste:                 "rio_paste",
	opPasteIsSafe:           "rio_paste_is_safe",
	opKey:                   "rio_key",
	opMouseButton:           "rio_mouse_button",
	opMouseMotion:           "rio_mouse_motion",
	opScrollWheel:           "rio_scroll_wheel",
	opScroll:                "rio_scroll",
	opSetFocus:              "rio_set_focus",
	opSetAltIsMeta:          "rio_set_alt_is_meta",
	opSetGraphemeClustering: "rio_set_grapheme_clustering",
	opResize:                "rio_resize",
	opModeBits:              "rio_mode_bits",
	opSelectionBegin:        "rio_selection_begin",
	opSelectionUpdate:       "rio_selection_update",
	opSelectionClear:        "rio_selection_clear",
	opSelectionText:         "rio_selection_text",
	opDump:                  "rio_dump",
	opSerialize:             "rio_serialize",
	opWorkingDir:            "rio_working_dir",
	opSearch:                "rio_search",
	opUrlAt:                 "rio_url_at",
	opFrame:                 "rio_frame",
	opImages:                "rio_images",
	opImageRGBA:             "rio_image_rgba",
	opScreenText:            "rio_screen_text",
}

func (r *Runtime) newEngine() (engine, error) {
	e := engine{stderr: &tail{}}
	// The module gets a clock, entropy and somewhere to print a panic. It has
	// no file system, network, environment or arguments.
	config := wazero.NewModuleConfig().
		WithName("").
		WithStartFunctions("_initialize").
		WithSysNanotime().
		WithSysWalltime().
		WithRandSource(rand.Reader).
		WithStderr(e.stderr)
	instance, err := r.runtime.InstantiateModule(context.Background(), r.module, config)
	if err != nil {
		return e, fmt.Errorf("librio: instantiate: %w", err)
	}
	e.instance = instance
	e.memory = instance.Memory()
	e.buffer = e.export("rio_buffer")
	for op, name := range exports {
		e.fns[op] = e.export(name)
		e.returns[op] = len(e.fns[op].Definition().ResultTypes()) > 0
	}
	return e, nil
}

func (e *engine) export(name string) api.Function {
	fn := e.instance.ExportedFunction(name)
	if fn == nil {
		panic("librio: librio.wasm does not match this package: no " + name)
	}
	return fn
}

func (e *engine) call(op op, input []byte, args []uint64) (uint64, error) {
	if len(input) > 0 {
		e.stack[0] = uint64(len(input))
		if err := e.run(e.buffer); err != nil {
			return 0, err
		}
		if !e.memory.Write(uint32(e.stack[0]), input) {
			return 0, errors.New("input buffer out of range")
		}
	}
	copy(e.stack[:], args)
	if err := e.run(e.fns[op]); err != nil {
		return 0, err
	}
	if !e.returns[op] {
		return 0, nil
	}
	return e.stack[0], nil
}

func (e *engine) run(fn api.Function) error {
	err := fn.CallWithStack(context.Background(), e.stack[:])
	if err == nil {
		return nil
	}
	if message := strings.TrimSpace(string(*e.stderr)); message != "" {
		return fmt.Errorf("%s: %w", message, err)
	}
	return err
}

// result returns the memory at a packed address and length.
func (e *engine) result(packed uint64) ([]byte, bool) {
	return e.memory.Read(uint32(packed>>32), uint32(packed))
}

func (e *engine) close() error { return e.instance.Close(context.Background()) }

// tail is a writer that keeps the end of what it is given.
type tail []byte

func (t *tail) Write(p []byte) (int, error) {
	*t = append(*t, p...)
	if extra := len(*t) - 4096; extra > 0 {
		*t = append((*t)[:0], (*t)[extra:]...)
	}
	return len(p), nil
}
