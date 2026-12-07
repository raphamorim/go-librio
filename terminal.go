package librio

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/tetratelabs/wazero/api"
)

// ErrClosed is returned by methods of a closed [Terminal].
var ErrClosed = errors.New("librio: terminal is closed")

// feedChunk bounds how much of the module's memory one Write needs.
const feedChunk = 64 * 1024

// Terminal is one terminal emulator. It is safe for concurrent use, and
// separate terminals run in parallel.
//
// Every method returns an error after [Terminal.Close], and after a crash
// inside librio, which closes the terminal but nothing else.
type Terminal struct {
	onOutput func([]byte)
	onEvent  func(Event)
	theme    Theme

	mu       sync.Mutex // guards everything below, and the instance
	err      error      // set once the instance is unusable
	instance api.Module
	memory   api.Memory
	stack    [8]uint64
	stderr   tail
	screen   *Screen
	fn       struct {
		buffer, new, events, feed, text, paste, pasteIsSafe, key,
		mouseButton, mouseMotion, scrollWheel, scroll, setFocus,
		setAltIsMeta, setGraphemeClustering, resize, modeBits,
		selectionBegin, selectionUpdate, selectionClear, selectionText,
		dump, serialize, workingDir, search, urlAt, frame, images,
		imageRGBA api.Function
	}

	queueMu     sync.Mutex
	queue       []any // []byte for output, or an Event
	dispatching bool
}

func (t *Terminal) bind() {
	for name, fn := range map[string]*api.Function{
		"rio_buffer":                  &t.fn.buffer,
		"rio_new":                     &t.fn.new,
		"rio_events":                  &t.fn.events,
		"rio_feed":                    &t.fn.feed,
		"rio_text":                    &t.fn.text,
		"rio_paste":                   &t.fn.paste,
		"rio_paste_is_safe":           &t.fn.pasteIsSafe,
		"rio_key":                     &t.fn.key,
		"rio_mouse_button":            &t.fn.mouseButton,
		"rio_mouse_motion":            &t.fn.mouseMotion,
		"rio_scroll_wheel":            &t.fn.scrollWheel,
		"rio_scroll":                  &t.fn.scroll,
		"rio_set_focus":               &t.fn.setFocus,
		"rio_set_alt_is_meta":         &t.fn.setAltIsMeta,
		"rio_set_grapheme_clustering": &t.fn.setGraphemeClustering,
		"rio_resize":                  &t.fn.resize,
		"rio_mode_bits":               &t.fn.modeBits,
		"rio_selection_begin":         &t.fn.selectionBegin,
		"rio_selection_update":        &t.fn.selectionUpdate,
		"rio_selection_clear":         &t.fn.selectionClear,
		"rio_selection_text":          &t.fn.selectionText,
		"rio_dump":                    &t.fn.dump,
		"rio_serialize":               &t.fn.serialize,
		"rio_working_dir":             &t.fn.workingDir,
		"rio_search":                  &t.fn.search,
		"rio_url_at":                  &t.fn.urlAt,
		"rio_frame":                   &t.fn.frame,
		"rio_images":                  &t.fn.images,
		"rio_image_rgba":              &t.fn.imageRGBA,
	} {
		if *fn = t.instance.ExportedFunction(name); *fn == nil {
			panic("librio: librio.wasm does not match this package: no " + name)
		}
	}
}

// Close releases the terminal's memory. Closing it again does nothing.
func (t *Terminal) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.err != nil {
		return nil
	}
	t.err = ErrClosed
	return t.instance.Close(context.Background())
}

// call runs an exported function and returns its result, 0 if it has none.
// The caller holds t.mu, as it must until it has read the result's memory.
func (t *Terminal) call(fn api.Function, args ...uint64) (uint64, error) {
	if t.err != nil {
		return 0, t.err
	}
	t.stack[0] = 0
	copy(t.stack[:], args)
	ctx := context.Background()
	if err := fn.CallWithStack(ctx, t.stack[:]); err != nil {
		// A trap leaves librio's state undefined, so the instance is done.
		if message := strings.TrimSpace(string(t.stderr)); message != "" {
			err = fmt.Errorf("%s: %w", message, err)
		}
		t.err = fmt.Errorf("librio: terminal crashed: %w", err)
		t.instance.Close(ctx)
		return 0, t.err
	}
	if len(fn.Definition().ResultTypes()) == 0 {
		return 0, nil
	}
	return t.stack[0], nil
}

// put copies data into the module for the next call.
func (t *Terminal) put(data string) error {
	if uint64(len(data)) > 1<<31 {
		return errors.New("librio: input too large")
	}
	ptr, err := t.call(t.fn.buffer, uint64(len(data)))
	if err != nil {
		return err
	}
	if !t.memory.WriteString(uint32(ptr), data) {
		return errors.New("librio: input buffer out of range")
	}
	return nil
}

// result returns the bytes a packed result points at, and whether there is
// one. They are only valid until the next call.
func (t *Terminal) result(packed uint64) ([]byte, bool) {
	if packed == 0 {
		return nil, false
	}
	data, ok := t.memory.Read(uint32(packed>>32), uint32(packed))
	return data, ok
}

// do runs f with the terminal locked, then delivers the events it caused.
func (t *Terminal) do(f func() error) error {
	t.mu.Lock()
	err := f()
	if t.err == nil {
		if eventsErr := t.collect(); err == nil {
			err = eventsErr
		}
	}
	t.mu.Unlock()
	t.dispatch()
	return err
}

// act is do for a single call.
func (t *Terminal) act(fn api.Function, args ...uint64) (result uint64, err error) {
	err = t.do(func() error {
		result, err = t.call(fn, args...)
		return err
	})
	return result, err
}

// actWith is act for a call that takes the length of data as its first
// argument.
func (t *Terminal) actWith(data string, fn api.Function, args ...uint64) (result uint64, err error) {
	err = t.do(func() error {
		if err := t.put(data); err != nil {
			return err
		}
		result, err = t.call(fn, append([]uint64{uint64(len(data))}, args...)...)
		return err
	})
	return result, err
}

// read runs a call that changes nothing and copies out its bytes.
func (t *Terminal) read(fn api.Function, args ...uint64) (string, bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	packed, err := t.call(fn, args...)
	if err != nil {
		return "", false, err
	}
	data, ok := t.result(packed)
	return string(data), ok, nil
}

// Write feeds the terminal output from the program it is showing. Sequences
// and characters may be split across writes.
func (t *Terminal) Write(p []byte) (int, error) {
	written := 0
	for written < len(p) {
		chunk := p[written:min(written+feedChunk, len(p))]
		err := t.do(func() error {
			ptr, err := t.call(t.fn.buffer, uint64(len(chunk)))
			if err != nil {
				return err
			}
			if !t.memory.Write(uint32(ptr), chunk) {
				return errors.New("librio: input buffer out of range")
			}
			_, err = t.call(t.fn.feed, uint64(len(chunk)))
			return err
		})
		if err != nil {
			return written, err
		}
		written += len(chunk)
	}
	return written, nil
}

// Size is a terminal size: in cells, and the whole grid in pixels. The pixel
// size may be 0 when there is none; see [WithPixelSize].
type Size struct {
	Cols, Rows              uint16
	PixelWidth, PixelHeight uint16
}

func (s Size) validate() error {
	if s.Cols < 2 || s.Rows < 2 {
		return fmt.Errorf("librio: invalid size %dx%d: the minimum is 2x2", s.Cols, s.Rows)
	}
	return nil
}

// Resize changes the size, reflowing wrapped lines. The minimum is 2 by 2.
func (t *Terminal) Resize(size Size) error {
	if err := size.validate(); err != nil {
		return err
	}
	_, err := t.act(t.fn.resize, uint64(size.Cols), uint64(size.Rows),
		uint64(size.PixelWidth), uint64(size.PixelHeight))
	return err
}

// Scroll moves the view by lines, positive towards older history.
func (t *Terminal) Scroll(lines int) error {
	_, err := t.act(t.fn.scroll, clamp32(lines))
	return err
}

// SetGraphemeClustering sets the default for grapheme cluster processing (DEC
// private mode 2027), which is on. Programs can still change it.
func (t *Terminal) SetGraphemeClustering(enabled bool) error {
	_, err := t.act(t.fn.setGraphemeClustering, flag(enabled))
	return err
}

// Text returns the scrollback and the screen as plain text.
func (t *Terminal) Text() (string, error) {
	text, _, err := t.read(t.fn.dump)
	return text, err
}

// Serialize returns the scrollback and the screen as a stream that recreates
// their text, styles and hyperlinks when written to a new terminal of the
// same width. It does not carry the modes, the cursor position, images, or
// the screen that is not showing.
func (t *Terminal) Serialize() (string, error) {
	data, _, err := t.read(t.fn.serialize)
	return data, err
}

// WorkingDir returns the directory the shell last reported (OSC 7), or ""
// if it has not.
func (t *Terminal) WorkingDir() (string, error) {
	dir, _, err := t.read(t.fn.workingDir)
	return dir, err
}

// Modes are the terminal modes a host may need for its own input decisions.
type Modes struct {
	// MouseReporting means the program wants mouse events.
	MouseReporting bool
	// AppCursor is application cursor keys (DECCKM).
	AppCursor bool
	// AltScreen means a full-screen program is showing.
	AltScreen bool
	// BracketedPaste is mode 2004.
	BracketedPaste bool
}

// Modes returns the modes set now.
func (t *Terminal) Modes() (Modes, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	bits, err := t.call(t.fn.modeBits)
	return Modes{
		MouseReporting: bits&1 != 0,
		AppCursor:      bits&2 != 0,
		AltScreen:      bits&4 != 0,
		BracketedPaste: bits&8 != 0,
	}, err
}

// Match is a search result. Rows count from the top of the scrollback, so the
// screen's first row is [Screen.History]. The end is inclusive.
type Match struct {
	StartRow, StartCol int
	EndRow, EndCol     int
}

// ErrPattern is returned by [Terminal.Search] for an invalid pattern.
var ErrPattern = errors.New("librio: invalid search pattern")

// Search finds up to limit matches of a regular expression (Rust regex
// syntax) in the scrollback and the screen, from the top.
func (t *Terminal) Search(pattern string, limit int) ([]Match, error) {
	if limit <= 0 {
		return nil, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.put(pattern); err != nil {
		return nil, err
	}
	packed, err := t.call(t.fn.search, uint64(len(pattern)), clamp32(limit))
	if err != nil {
		return nil, err
	}
	data, ok := t.result(packed)
	if !ok {
		return nil, ErrPattern
	}
	r := reader{data}
	matches := make([]Match, 0, len(data)/16)
	for len(r.data) > 0 {
		matches = append(matches, Match{r.int(), r.int(), r.int(), r.int()})
	}
	return matches, nil
}

// URL is a plain-text URL found on the screen, with the columns it covers on
// the row that was asked about. EndCol is inclusive.
type URL struct {
	URL              string
	StartCol, EndCol int
}

// URLAt finds the plain-text URL under a cell of the view, following wrapped
// lines, and reports whether there is one. For links the program made
// explicitly (OSC 8), see [Cell.Link].
func (t *Terminal) URLAt(row, col int) (URL, bool, error) {
	if row < 0 || col < 0 {
		return URL{}, false, nil
	}
	data, ok, err := t.read(t.fn.urlAt, clamp32(row), clamp32(col))
	if err != nil || !ok {
		return URL{}, false, err
	}
	r := reader{[]byte(data)}
	start, end := r.int(), r.int()
	return URL{URL: r.string(), StartCol: start, EndCol: end}, true, nil
}

// SelectionKind is how a selection grows.
type SelectionKind uint8

const (
	SelectCells SelectionKind = iota // cell by cell
	SelectWords                      // whole words, as on a double click
	SelectLines                      // whole lines, as on a triple click
	SelectBlock                      // a rectangle
)

// Side is the half of a cell the pointer is on. It decides whether the cell
// at that end is part of a selection.
type Side uint8

const (
	Left Side = iota
	Right
)

// StartSelection starts a selection at a cell of the view, replacing any
// other. Positions outside the view are moved to its edge.
func (t *Terminal) StartSelection(row, col int, side Side, kind SelectionKind) error {
	_, err := t.act(t.fn.selectionBegin, clamp32(row), clamp32(col), uint64(kind), uint64(side))
	return err
}

// ExtendSelection moves the end of the selection, if there is one.
func (t *Terminal) ExtendSelection(row, col int, side Side) error {
	_, err := t.act(t.fn.selectionUpdate, clamp32(row), clamp32(col), uint64(side))
	return err
}

// ClearSelection removes the selection.
func (t *Terminal) ClearSelection() error {
	_, err := t.act(t.fn.selectionClear)
	return err
}

// SelectedText returns the selected text, or "" without a selection.
func (t *Terminal) SelectedText() (string, error) {
	text, _, err := t.read(t.fn.selectionText)
	return text, err
}

func flag(b bool) uint64 {
	if b {
		return 1
	}
	return 0
}

// clamp32 encodes n as an i32 argument, keeping clear of the extremes so that
// librio can do arithmetic on it.
func clamp32(n int) uint64 {
	const limit = 1 << 24
	return api.EncodeI32(int32(max(-limit, min(n, limit))))
}

// tail is a writer that keeps the end of what it is given.
type tail []byte

func (t *tail) Write(p []byte) (int, error) {
	*t = append(*t, p...)
	if extra := len(*t) - 4096; extra > 0 {
		*t = append((*t)[:0], (*t)[extra:]...)
	}
	return len(p), nil
}
