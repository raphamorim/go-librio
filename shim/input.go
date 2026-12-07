//go:build librio_shim

package shim

/*
#include "rio_go.h"
*/
import "C"

import (
	"errors"
	"math"
)

// Every method here makes bytes for the program (key encodings, mouse
// reports, pastes) and queues them as output; read them with ReadOutput
// or DrainOutput.

// Key names a key with no shift applied, as the native RIO_GO_KEY_*.
type Key uint32

// Keys.
const (
	KeyChar         Key = C.RIO_GO_KEY_CHAR // a character key; set KeyEvent.Rune
	KeyEnter        Key = C.RIO_GO_KEY_ENTER
	KeyTab          Key = C.RIO_GO_KEY_TAB
	KeyBackspace    Key = C.RIO_GO_KEY_BACKSPACE
	KeyEscape       Key = C.RIO_GO_KEY_ESCAPE
	KeyUp           Key = C.RIO_GO_KEY_UP
	KeyDown         Key = C.RIO_GO_KEY_DOWN
	KeyLeft         Key = C.RIO_GO_KEY_LEFT
	KeyRight        Key = C.RIO_GO_KEY_RIGHT
	KeyHome         Key = C.RIO_GO_KEY_HOME
	KeyEnd          Key = C.RIO_GO_KEY_END
	KeyPageUp       Key = C.RIO_GO_KEY_PAGE_UP
	KeyPageDown     Key = C.RIO_GO_KEY_PAGE_DOWN
	KeyInsert       Key = C.RIO_GO_KEY_INSERT
	KeyDelete       Key = C.RIO_GO_KEY_DELETE
	KeyF            Key = C.RIO_GO_KEY_F    // a function key; set KeyEvent.Function
	KeyNone         Key = C.RIO_GO_KEY_NONE // no key: the event carries only Text
	KeyCapsLock     Key = C.RIO_GO_KEY_CAPS_LOCK
	KeyShiftLeft    Key = C.RIO_GO_KEY_SHIFT_LEFT
	KeyShiftRight   Key = C.RIO_GO_KEY_SHIFT_RIGHT
	KeyControlLeft  Key = C.RIO_GO_KEY_CONTROL_LEFT
	KeyControlRight Key = C.RIO_GO_KEY_CONTROL_RIGHT
	KeyAltLeft      Key = C.RIO_GO_KEY_ALT_LEFT
	KeyAltRight     Key = C.RIO_GO_KEY_ALT_RIGHT
	KeySuperLeft    Key = C.RIO_GO_KEY_SUPER_LEFT
	KeySuperRight   Key = C.RIO_GO_KEY_SUPER_RIGHT
	// KeyKeypad is a numpad key; KeyEvent.Rune is its symbol: '0' to
	// '9', '.', '/', '*', '-', '+', '=', or '\r' for Enter.
	KeyKeypad Key = C.RIO_GO_KEY_KEYPAD
)

// KeyAction is a press, a repeat or a release.
type KeyAction uint32

// Key actions, as the native RIO_GO_KEY_ACTION_*.
const (
	KeyPress   KeyAction = C.RIO_GO_KEY_ACTION_PRESS
	KeyRepeat  KeyAction = C.RIO_GO_KEY_ACTION_REPEAT
	KeyRelease KeyAction = C.RIO_GO_KEY_ACTION_RELEASE
)

// Mods are modifier keys, as the native RIO_GO_MOD_*.
type Mods uint8

// Modifiers.
const (
	ModShift Mods = C.RIO_GO_MOD_SHIFT
	ModCtrl  Mods = C.RIO_GO_MOD_CTRL
	ModAlt   Mods = C.RIO_GO_MOD_ALT
	ModSuper Mods = C.RIO_GO_MOD_SUPER
)

// KeyEvent is a key event as the platform gave it. The terminal decides
// what the program receives, from the modes the program set.
type KeyEvent struct {
	Action KeyAction
	Key    Key
	// Rune is the character for KeyChar and KeyKeypad, with no shift
	// applied: shift+a is 'a', and "A" goes in Text.
	Rune rune
	// Function is 1 to 12 for KeyF.
	Function uint8
	// Mods are the modifiers held.
	Mods Mods
	// ConsumedMods are the modifiers the platform used to make Text, so
	// they are not encoded twice; 0 when unknown.
	ConsumedMods Mods
	// Composing is true while an input method owns the key. Nothing is
	// sent; the text comes when the composition commits.
	Composing bool
	// Text is what the platform made for the key, after dead keys and
	// input methods.
	Text string
}

// SendText queues text for the program as typed input.
func (t *Terminal) SendText(s string) error {
	n, err := t.lock()
	if err != nil {
		return err
	}
	defer t.mu.Unlock()
	if s != "" {
		C.rio_go_send(n, cString(s), C.size_t(len(s)))
	}
	return nil
}

// SendKey encodes a key event for the program and queues it. It returns
// true when the terminal used the event.
func (t *Terminal) SendKey(k KeyEvent) (bool, error) {
	n, err := t.lock()
	if err != nil {
		return false, err
	}
	defer t.mu.Unlock()
	ok := C.rio_go_key(n, C.uint32_t(k.Action), C.uint32_t(k.Key), C.uint32_t(k.Rune),
		C.uint8_t(k.Function), C.uint8_t(k.Mods), C.uint8_t(k.ConsumedMods), C.bool(k.Composing),
		cString(k.Text), C.size_t(len(k.Text)))
	return bool(ok), nil
}

// Paste queues s for the program as pasted text, bracketed when the
// program enabled bracketed paste (mode 2004). The control bytes that a
// tty or the terminal acts on (NUL, BS, ENQ, EOT, ESC, DEL, and ^C, ^\,
// ^U, ^Z, ^Q, ^S, ^W, ^V, ^R, ^O) are sent as spaces; tab, line breaks
// and other bytes are kept. Without brackets, a line feed is sent as a
// carriage return.
func (t *Terminal) Paste(s string) error {
	n, err := t.lock()
	if err != nil {
		return err
	}
	defer t.mu.Unlock()
	if s != "" {
		C.rio_go_paste(n, cString(s), C.size_t(len(s)))
	}
	return nil
}

// PasteIsSafe reports whether s can be pasted without asking the user.
// With bracketed paste, only text with a bracket end is unsafe; without
// it, text with a line break is unsafe too, as each line would run.
func (t *Terminal) PasteIsSafe(s string) (bool, error) {
	n, err := t.lock()
	if err != nil {
		return false, err
	}
	defer t.mu.Unlock()
	return bool(C.rio_go_paste_is_safe(n, cString(s), C.size_t(len(s)))), nil
}

// SetFocus tells the terminal whether it has the keyboard focus. A
// program that asked for focus events (mode 1004) gets CSI I or CSI O as
// output. A terminal starts without focus.
func (t *Terminal) SetFocus(focused bool) error {
	n, err := t.lock()
	if err != nil {
		return err
	}
	defer t.mu.Unlock()
	C.rio_go_set_focus(n, C.bool(focused))
	return nil
}

// Modes are terminal modes that a host uses for its own input decisions.
type Modes struct {
	// MouseReporting is true when the program asked for mouse events.
	MouseReporting bool
	// AppCursorKeys is true in application cursor key mode (DECCKM).
	AppCursorKeys bool
	// AltScreen is true when the program uses the alternate screen.
	AltScreen bool
	// BracketedPaste is true when the program enabled mode 2004.
	BracketedPaste bool
}

// Modes returns the current terminal modes.
func (t *Terminal) Modes() (Modes, error) {
	n, err := t.lock()
	if err != nil {
		return Modes{}, err
	}
	defer t.mu.Unlock()
	bits := C.rio_go_mode_bits(n)
	return Modes{
		MouseReporting: bits&(1<<0) != 0,
		AppCursorKeys:  bits&(1<<1) != 0,
		AltScreen:      bits&(1<<2) != 0,
		BracketedPaste: bits&(1<<3) != 0,
	}, nil
}

// Scroll moves the view by lines: up into the scrollback when lines is
// positive, down when it is negative. It sends nothing to the program.
func (t *Terminal) Scroll(lines int) error {
	if err := checkRange("lines", lines, math.MinInt32, math.MaxInt32); err != nil {
		return err
	}
	n, err := t.lock()
	if err != nil {
		return err
	}
	defer t.mu.Unlock()
	C.rio_go_scroll(n, C.int32_t(lines))
	return nil
}

func checkCell(col, row int) error {
	return errors.Join(
		checkRange("col", col, 0, math.MaxUint16),
		checkRange("row", row, 0, math.MaxUint16),
	)
}

// ScrollWheel reports a wheel scroll of lines (positive is up) with the
// pointer on the cell at col and row. The program gets it as a mouse
// report when it asked for mouse events, or as cursor keys on the
// alternate screen with alternate scroll on; else the view scrolls. It
// returns true when the program got it. lines must be within ±65535, as
// each line can become a report for the program.
func (t *Terminal) ScrollWheel(lines, col, row int, mods Mods) (bool, error) {
	if err := checkRange("lines", lines, -math.MaxUint16, math.MaxUint16); err != nil {
		return false, err
	}
	if err := checkCell(col, row); err != nil {
		return false, err
	}
	n, err := t.lock()
	if err != nil {
		return false, err
	}
	defer t.mu.Unlock()
	return bool(C.rio_go_scroll_wheel(n, C.int32_t(lines), C.uint16_t(col), C.uint16_t(row), C.uint8_t(mods))), nil
}

// MouseButton is a mouse button.
type MouseButton uint8

// Mouse buttons.
const (
	MouseLeft   MouseButton = 0
	MouseMiddle MouseButton = 1
	MouseRight  MouseButton = 2
	// MouseNone is for MouseMotion with no button held.
	MouseNone MouseButton = 3
)

// MouseButton reports a press or a release of a button on the cell at col
// and row. It returns true when a report went to the program; then the
// host should not start its own selection.
func (t *Terminal) MouseButton(col, row int, button MouseButton, pressed bool, mods Mods) (bool, error) {
	if err := checkCell(col, row); err != nil {
		return false, err
	}
	n, err := t.lock()
	if err != nil {
		return false, err
	}
	defer t.mu.Unlock()
	return bool(C.rio_go_mouse_button(n, C.uint16_t(col), C.uint16_t(row), C.uint8_t(button), C.bool(pressed), C.uint8_t(mods))), nil
}

// MouseMotion reports the pointer on the cell at col and row, with button
// held (MouseNone for no button). It returns true when a report went to
// the program.
func (t *Terminal) MouseMotion(col, row int, button MouseButton, mods Mods) (bool, error) {
	if err := checkCell(col, row); err != nil {
		return false, err
	}
	n, err := t.lock()
	if err != nil {
		return false, err
	}
	defer t.mu.Unlock()
	return bool(C.rio_go_mouse_motion(n, C.uint16_t(col), C.uint16_t(row), C.uint8_t(button), C.uint8_t(mods))), nil
}

// SelectionKind is how a selection grows.
type SelectionKind uint8

// Selection kinds, as the native RIO_GO_SELECTION_*.
const (
	SelectSimple SelectionKind = C.RIO_GO_SELECTION_SIMPLE
	SelectWord   SelectionKind = C.RIO_GO_SELECTION_WORD
	SelectLine   SelectionKind = C.RIO_GO_SELECTION_LINE
	SelectBlock  SelectionKind = C.RIO_GO_SELECTION_BLOCK
)

// BeginSelection starts a selection at the viewport cell at row and col.
// rightHalf says whether the pointer is in the right half of the cell,
// which decides whether the cell is in the selection. A row below the
// viewport or a column past it means its last row or column.
func (t *Terminal) BeginSelection(row, col int, kind SelectionKind, rightHalf bool) error {
	if err := checkSelectionCell(row, col); err != nil {
		return err
	}
	n, err := t.lock()
	if err != nil {
		return err
	}
	defer t.mu.Unlock()
	C.rio_go_selection_begin(n, C.int32_t(row), C.uint16_t(col), C.uint8_t(kind), C.bool(rightHalf))
	return nil
}

// UpdateSelection moves the end of the selection to the viewport cell at
// row and col. Rows and columns past the viewport are clamped as in
// BeginSelection, so a drag below the window selects to the last row.
func (t *Terminal) UpdateSelection(row, col int, rightHalf bool) error {
	if err := checkSelectionCell(row, col); err != nil {
		return err
	}
	n, err := t.lock()
	if err != nil {
		return err
	}
	defer t.mu.Unlock()
	C.rio_go_selection_update(n, C.int32_t(row), C.uint16_t(col), C.bool(rightHalf))
	return nil
}

func checkSelectionCell(row, col int) error {
	return errors.Join(
		checkRange("row", row, math.MinInt32, math.MaxInt32),
		checkRange("col", col, 0, math.MaxUint16),
	)
}

// ClearSelection removes the selection.
func (t *Terminal) ClearSelection() error {
	n, err := t.lock()
	if err != nil {
		return err
	}
	defer t.mu.Unlock()
	C.rio_go_selection_clear(n)
	return nil
}

// SelectedText returns the text of the selection, or "" when nothing is
// selected.
func (t *Terminal) SelectedText() (string, error) {
	n, err := t.lock()
	if err != nil {
		return "", err
	}
	defer t.mu.Unlock()
	s, _ := takeString(C.rio_go_selection_text(n))
	return s, nil
}
