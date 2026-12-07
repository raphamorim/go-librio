//go:build librio_shim

package shim

/*
#cgo CFLAGS: -I${SRCDIR}/native/include
#cgo pkg-config: rio_go
#include "rio_go.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"time"
	"unsafe"
)

var (
	// ErrClosed is returned by a method of a closed Terminal, and by a
	// second call to Close.
	ErrClosed = errors.New("shim: terminal is closed")
	// ErrInvalidOption is returned for an option or an argument that is
	// out of range. librio would clamp or truncate such a value, so the
	// package rejects it instead.
	ErrInvalidOption = errors.New("shim: invalid option")
	// ErrABIMismatch is returned by New when the linked native library
	// was built from a different shim/native than the Go code: rebuild it
	// with shim/build.sh.
	ErrABIMismatch = errors.New("shim: native library ABI version mismatch")
)

// NativeError is an error that the native library reported, with its
// message.
type NativeError struct {
	// Op is the operation that failed, such as "new" or "search".
	Op string
	// Message is the native message, as it was given.
	Message string
}

func (e *NativeError) Error() string {
	return "shim: " + e.Op + ": " + e.Message
}

// Size is the size of the screen in cells and in pixels.
type Size struct {
	// Columns and Rows are the screen size in cells, from 2 to 65535.
	Columns, Rows int
	// PixelWidth and PixelHeight are the screen size in pixels, from 0
	// to 65535. Programs can ask for it; 0 means unknown.
	PixelWidth, PixelHeight int
}

// Options configure a new Terminal.
type Options struct {
	// Columns and Rows are the screen size in cells, from 2 to 65535.
	Columns, Rows int
	// Scrollback is how many lines of history to keep, 0 or more.
	Scrollback int
	// PixelWidth and PixelHeight are the screen size in pixels, from 0
	// to 65535; 0 means unknown.
	PixelWidth, PixelHeight int
}

// DefaultOptions returns a 80x24 screen with 10000 lines of scrollback
// and no pixel size.
func DefaultOptions() Options {
	return Options{Columns: 80, Rows: 24, Scrollback: 10000}
}

func checkRange(name string, v, lo, hi int) error {
	if v < lo || v > hi {
		return fmt.Errorf("%w: %s is %d, not in [%d, %d]", ErrInvalidOption, name, v, lo, hi)
	}
	return nil
}

func (s Size) validate() error {
	return errors.Join(
		checkRange("Columns", s.Columns, 2, math.MaxUint16),
		checkRange("Rows", s.Rows, 2, math.MaxUint16),
		checkRange("PixelWidth", s.PixelWidth, 0, math.MaxUint16),
		checkRange("PixelHeight", s.PixelHeight, 0, math.MaxUint16),
	)
}

func (o Options) validate() error {
	return errors.Join(
		Size{o.Columns, o.Rows, o.PixelWidth, o.PixelHeight}.validate(),
		checkRange("Scrollback", o.Scrollback, 0, math.MaxInt),
	)
}

func checkABI(library, header uint32) error {
	if library != header {
		return fmt.Errorf("%w: library %d, header %d", ErrABIMismatch, library, header)
	}
	return nil
}

// Terminal is one terminal emulator. It is safe for concurrent use.
// Call Close to free its native memory.
type Terminal struct {
	mu sync.Mutex
	t  *C.rio_go_terminal
}

// New creates a Terminal. It does not change opts.
func New(opts Options) (*Terminal, error) {
	if err := checkABI(uint32(C.rio_go_abi_version()), C.RIO_GO_ABI_VERSION); err != nil {
		return nil, err
	}
	if err := opts.validate(); err != nil {
		return nil, err
	}
	var msg C.rio_go_string
	t := C.rio_go_new(C.uint16_t(opts.Columns), C.uint16_t(opts.Rows),
		C.uint16_t(opts.PixelWidth), C.uint16_t(opts.PixelHeight),
		C.size_t(opts.Scrollback), &msg)
	if t == nil {
		m, _ := takeString(msg)
		return nil, &NativeError{Op: "new", Message: m}
	}
	return &Terminal{t: t}, nil
}

// lock locks t and returns its native terminal, or returns ErrClosed
// without the lock.
func (t *Terminal) lock() (*C.rio_go_terminal, error) {
	t.mu.Lock()
	if t.t == nil {
		t.mu.Unlock()
		return nil, ErrClosed
	}
	return t.t, nil
}

// Close frees the terminal. Output and events that were not read are
// lost. Later calls of Close, and of every other method, return
// ErrClosed.
func (t *Terminal) Close() error {
	n, err := t.lock()
	if err != nil {
		return err
	}
	defer t.mu.Unlock()
	C.rio_go_free(n)
	t.t = nil
	return nil
}

func cBytes(p []byte) *C.uint8_t {
	return (*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(p)))
}

func cString(s string) *C.char {
	return (*C.char)(unsafe.Pointer(unsafe.StringData(s)))
}

// takeString copies a string that the native library allocated and
// frees it. ok is false for "no string".
func takeString(s C.rio_go_string) (str string, ok bool) {
	if s.ptr == nil {
		return "", false
	}
	defer C.rio_go_string_free(s)
	return goString(s), true
}

// goString copies s. C.GoStringN would cut the length to a C int.
func goString(s C.rio_go_string) string {
	return string(unsafe.Slice((*byte)(unsafe.Pointer(s.ptr)), s.len))
}

// Write feeds program output into the emulator: the bytes a program
// prints, with its escape sequences. The parser keeps its state between
// calls, so a UTF-8 character or an escape sequence can be split across
// writes. Replies to queries in p are queued as output (see ReadOutput).
// Write always takes all of p, so Terminal is an io.Writer.
func (t *Terminal) Write(p []byte) (int, error) {
	n, err := t.lock()
	if err != nil {
		return 0, err
	}
	defer t.mu.Unlock()
	if len(p) > 0 {
		C.rio_go_write(n, cBytes(p), C.size_t(len(p)))
	}
	return len(p), nil
}

// Resize changes the screen size. The program learns of it only from the
// host, for example through a PTY window size change.
func (t *Terminal) Resize(s Size) error {
	if err := s.validate(); err != nil {
		return err
	}
	n, err := t.lock()
	if err != nil {
		return err
	}
	defer t.mu.Unlock()
	C.rio_go_resize(n, C.uint16_t(s.Columns), C.uint16_t(s.Rows),
		C.uint16_t(s.PixelWidth), C.uint16_t(s.PixelHeight))
	return nil
}

// ReadOutput moves pending output of the emulator, the bytes for the
// program, into p and returns how many it moved. It does not block: it
// returns 0 and a nil error when nothing is pending. Bytes come out in the
// order the emulator made them.
func (t *Terminal) ReadOutput(p []byte) (int, error) {
	n, err := t.lock()
	if err != nil {
		return 0, err
	}
	defer t.mu.Unlock()
	if len(p) == 0 {
		return 0, nil
	}
	read := C.rio_go_read_output(n, cBytes(p), C.size_t(len(p)))
	return int(read), nil
}

// DrainOutput returns all pending output of the emulator, the bytes for
// the program, in order. It returns nil when nothing is pending or the
// terminal is closed.
func (t *Terminal) DrainOutput() []byte {
	n, err := t.lock()
	if err != nil {
		return nil
	}
	defer t.mu.Unlock()
	size := C.rio_go_output_len(n)
	if size == 0 {
		return nil
	}
	out := make([]byte, size)
	return out[:C.rio_go_read_output(n, cBytes(out), size)]
}

// SyncTimeout is how long a synchronized update (mode 2026) can hold the
// screen. While a program has one open, Snapshot returns the screen as
// it was before the update. When the program does not end it, the held
// screen shows in the first snapshot that is SyncTimeout or more after
// the program started the update; each new start restarts the time. So a
// host that takes snapshots only after output takes one more about
// SyncTimeout after the last Write.
const SyncTimeout = time.Second

// HistorySize returns how many lines the scrollback holds now.
func (t *Terminal) HistorySize() (int, error) {
	n, err := t.lock()
	if err != nil {
		return 0, err
	}
	defer t.mu.Unlock()
	return int(C.rio_go_history_size(n)), nil
}

// DumpText returns the scrollback and the screen as plain UTF-8 text.
func (t *Terminal) DumpText() (string, error) {
	n, err := t.lock()
	if err != nil {
		return "", err
	}
	defer t.mu.Unlock()
	s, _ := takeString(C.rio_go_dump(n))
	return s, nil
}

// Serialize returns the scrollback and the screen as a VT stream, with
// SGR styles and OSC 8 links. Write it into a new Terminal of the same
// width to make the buffer again.
func (t *Terminal) Serialize() ([]byte, error) {
	n, err := t.lock()
	if err != nil {
		return nil, err
	}
	defer t.mu.Unlock()
	s, _ := takeString(C.rio_go_serialize(n))
	return []byte(s), nil
}

// Match is one search result. Lines count from the top of the
// scrollback, so a match keeps its place while the view scrolls. Line
// HistorySize() is the top row of the screen. The end is inclusive.
type Match struct {
	StartLine, StartCol int
	EndLine, EndCol     int
}

// Search finds up to limit matches of a regular expression (Rio's
// regex-automata syntax) in the scrollback and the screen, from top to
// bottom. A limit of 0 finds nothing. An invalid pattern returns a
// *NativeError with the message of the regular expression parser.
func (t *Terminal) Search(pattern string, limit int) ([]Match, error) {
	if limit < 0 {
		return nil, fmt.Errorf("%w: limit is %d", ErrInvalidOption, limit)
	}
	n, err := t.lock()
	if err != nil {
		return nil, err
	}
	defer t.mu.Unlock()
	out := make([]C.rio_go_match, min(limit, 64))
	for {
		var msg C.rio_go_string
		found := int64(C.rio_go_search(n, cString(pattern), C.size_t(len(pattern)),
			C.size_t(limit), unsafe.SliceData(out), C.size_t(len(out)), &msg))
		if found < 0 {
			m, _ := takeString(msg)
			return nil, &NativeError{Op: "search", Message: m}
		}
		if found > int64(len(out)) {
			out = make([]C.rio_go_match, found)
			continue
		}
		matches := make([]Match, found)
		for i := range matches {
			m := out[i]
			matches[i] = Match{
				StartLine: int(m.start_line), StartCol: int(m.start_col),
				EndLine: int(m.end_line), EndCol: int(m.end_col),
			}
		}
		return matches, nil
	}
}
