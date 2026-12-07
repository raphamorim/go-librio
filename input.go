package librio

// Mods is a set of modifier keys.
type Mods uint8

const (
	ModShift Mods = 1 << iota
	ModCtrl
	ModAlt
	ModSuper
)

// KeyAction is what happened to a key.
type KeyAction uint8

const (
	KeyPress KeyAction = iota
	KeyRepeat
	// KeyRelease is only sent to programs that asked for key event types.
	KeyRelease
)

// Key names a key. The zero value, KeyRune, is a key that types a character.
type Key uint8

const (
	KeyRune Key = iota // KeyEvent.Rune says which
	KeyEnter
	KeyTab
	KeyBackspace
	KeyEscape
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyHome
	KeyEnd
	KeyPageUp
	KeyPageDown
	KeyInsert
	KeyDelete
	_
	// KeyNone is for an event that is only text, such as what an input method
	// commits.
	KeyNone
	// The modifiers as keys are only sent to programs that asked for every
	// key (kitty keyboard protocol).
	KeyCapsLock
	KeyShiftLeft
	KeyShiftRight
	KeyControlLeft
	KeyControlRight
	KeyAltLeft
	KeyAltRight
	KeySuperLeft
	KeySuperRight
	// KeyKeypad is a numpad key. KeyEvent.Rune is the symbol on it: a digit,
	// one of ./*-+= or '\r' for Enter.
	KeyKeypad
)

// The function keys.
const (
	KeyF1 Key = iota + 101
	KeyF2
	KeyF3
	KeyF4
	KeyF5
	KeyF6
	KeyF7
	KeyF8
	KeyF9
	KeyF10
	KeyF11
	KeyF12
)

// KeyEvent is a key event as the platform reported it.
type KeyEvent struct {
	Action KeyAction
	Key    Key
	// Rune is the character of a KeyRune key without shift applied: for
	// shift+a it is 'a', and "A" belongs in Text.
	Rune rune
	Mods Mods
	// ConsumedMods are the modifiers the platform already used to produce
	// Text, such as AltGr, so that they are not encoded again.
	ConsumedMods Mods
	// Text is what the key typed, if anything. While alt is meta (see
	// [Terminal.SetAltIsMeta]) it must be the text without alt: for option+d
	// on a Mac that is "d", not "∂".
	Text string
	// Composing means an input method has the key. Nothing is sent.
	Composing bool
}

// Key encodes a key event for the program, according to the keyboard modes it
// has set, and reports whether it sent anything. Sending input scrolls the
// view to the bottom and clears the selection.
func (t *Terminal) Key(event KeyEvent) (bool, error) {
	tag, symbol := uint64(event.Key), uint64(uint32(event.Rune))
	if event.Key >= KeyF1 && event.Key <= KeyF12 {
		tag, symbol = 15, uint64(event.Key-KeyF1)+1
	}
	var sent uint64
	err := t.do(func() (err error) {
		if event.Text != "" {
			if err := t.put(event.Text); err != nil {
				return err
			}
		}
		sent, err = t.call(t.fn.key, uint64(event.Action), tag, symbol,
			uint64(event.Mods), uint64(event.ConsumedMods), flag(event.Composing),
			uint64(len(event.Text)))
		return err
	})
	return sent != 0, err
}

// SendText sends text to the program as it is. For the clipboard, use
// [Terminal.Paste].
func (t *Terminal) SendText(text string) error {
	if text == "" {
		return nil
	}
	_, err := t.actWith(text, t.fn.text)
	return err
}

// Paste sends text as a paste, bracketed if the program asked for that.
// Control characters are replaced, so a paste cannot end its own bracket.
func (t *Terminal) Paste(text string) error {
	_, err := t.actWith(text, t.fn.paste)
	return err
}

// PasteIsSafe reports whether text can be pasted without asking the user. It
// is not safe if it tries to end a bracketed paste or, when pastes are not
// bracketed, if it has a line break, which would run a command in a shell.
func (t *Terminal) PasteIsSafe(text string) (bool, error) {
	safe, err := t.actWith(text, t.fn.pasteIsSafe)
	return safe != 0, err
}

// SetFocus tells the terminal whether it has keyboard focus, for programs that
// asked to know. A terminal starts out unfocused.
func (t *Terminal) SetFocus(focused bool) error {
	_, err := t.act(t.fn.setFocus, flag(focused))
	return err
}

// SetAltIsMeta sets whether alt sends an ESC prefix, which is the default,
// rather than the text the platform produced.
func (t *Terminal) SetAltIsMeta(enabled bool) error {
	_, err := t.act(t.fn.setAltIsMeta, flag(enabled))
	return err
}

// MouseButton is a mouse button.
type MouseButton uint8

const (
	MouseLeft MouseButton = iota
	MouseMiddle
	MouseRight
	MouseNone // for motion with no button held
)

// MousePress reports a button press to the program. It returns false if the
// program does not want it, or shift is held, and the host may start a
// selection instead.
func (t *Terminal) MousePress(row, col int, button MouseButton, mods Mods) (bool, error) {
	return t.mouseButton(row, col, button, true, mods)
}

// MouseRelease reports a button release, under the terms of
// [Terminal.MousePress].
func (t *Terminal) MouseRelease(row, col int, button MouseButton, mods Mods) (bool, error) {
	return t.mouseButton(row, col, button, false, mods)
}

func (t *Terminal) mouseButton(row, col int, button MouseButton, pressed bool, mods Mods) (bool, error) {
	if button > MouseRight {
		return false, nil
	}
	sent, err := t.act(t.fn.mouseButton, cell16(row), cell16(col), uint64(button), flag(pressed), uint64(mods))
	return sent != 0, err
}

// MouseMove reports that the pointer moved to another cell. button is the one
// held, or [MouseNone]. It returns false if the program does not want it.
func (t *Terminal) MouseMove(row, col int, button MouseButton, mods Mods) (bool, error) {
	if button > MouseNone {
		return false, nil
	}
	sent, err := t.act(t.fn.mouseMotion, cell16(row), cell16(col), uint64(button), uint64(mods))
	return sent != 0, err
}

// ScrollWheel handles a wheel scroll over a cell, positive lines being up. It
// goes to the program as mouse events or, on the alternate screen, as arrow
// keys. Otherwise it scrolls the view and returns false.
func (t *Terminal) ScrollWheel(lines, row, col int, mods Mods) (bool, error) {
	sent, err := t.act(t.fn.scrollWheel, clamp32(lines), cell16(row), cell16(col), uint64(mods))
	return sent != 0, err
}

// cell16 encodes a cell coordinate, moving it to the nearest valid one.
func cell16(n int) uint64 {
	return uint64(max(0, min(n, 0xFFFE)))
}
