//go:build librio_shim

package shim

/*
#include "rio_go.h"
*/
import "C"

import (
	"math"
	"time"
	"unsafe"
)

// Event is something the program asked of the host, such as a new title
// or a bell. Its concrete type is one of the types below.
type Event interface {
	event()
}

// TitleChanged is a new window title (OSC 0, 1 or 2).
type TitleChanged struct {
	Title string
	// Subtitle is "" when the program sent none.
	Subtitle string
}

// Bell is a bell (BEL).
type Bell struct{}

// CursorBlinkChanged reports that the program turned cursor blinking on
// or off.
type CursorBlinkChanged struct{}

// ProgressState is the state of an OSC 9;4 progress report.
type ProgressState uint8

// Progress states, as ConEmu defines them.
const (
	ProgressRemove        ProgressState = 0
	ProgressSet           ProgressState = 1
	ProgressError         ProgressState = 2
	ProgressIndeterminate ProgressState = 3
	ProgressPaused        ProgressState = 4
)

// Progress is a progress report (OSC 9;4).
type Progress struct {
	State ProgressState
	// Value is from 0 to 100.
	Value int
}

// CommandFinished reports that a shell command finished (OSC 133 D).
type CommandFinished struct {
	// ExitStatus is valid when HasExitStatus is true.
	ExitStatus    int
	HasExitStatus bool
	// Duration is how long the command ran.
	Duration time.Duration
}

// DesktopNotification is a request for a desktop notification (OSC 9 or
// OSC 777). librio limits how often they come; when to show one is the
// host's decision.
type DesktopNotification struct {
	// Title is "" when the program sent none.
	Title string
	Body  string
}

// ClipboardKind is the clipboard that a ClipboardWrite is for.
type ClipboardKind uint8

// Clipboards.
const (
	ClipboardSystem    ClipboardKind = 0 // the system clipboard
	ClipboardSelection ClipboardKind = 1 // the primary selection
)

// ClipboardWrite is a request to put text on a clipboard (OSC 52).
type ClipboardWrite struct {
	Clipboard ClipboardKind
	Text      string
}

// Closed reports that the terminal asked to close.
type Closed struct{}

func (TitleChanged) event()        {}
func (Bell) event()                {}
func (CursorBlinkChanged) event()  {}
func (Progress) event()            {}
func (CommandFinished) event()     {}
func (DesktopNotification) event() {}
func (ClipboardWrite) event()      {}
func (Closed) event()              {}

// Events returns the events queued since the previous call, in order, and
// removes them from the queue. It returns nil when there are none or the
// terminal is closed.
func (t *Terminal) Events() []Event {
	n, err := t.lock()
	if err != nil {
		return nil
	}
	defer t.mu.Unlock()
	var size C.size_t
	raw := C.rio_go_take_events(n, &size)
	if raw == nil {
		return nil
	}
	defer C.rio_go_events_free(raw, size)
	events := make([]Event, 0, size)
	for _, e := range unsafe.Slice(raw, size) {
		// rio_go_events_free frees the strings.
		a := goString(e.text)
		b := goString(e.text2)
		switch e.kind {
		case C.RIO_GO_EVENT_TITLE:
			events = append(events, TitleChanged{Title: a, Subtitle: b})
		case C.RIO_GO_EVENT_BELL:
			events = append(events, Bell{})
		case C.RIO_GO_EVENT_CURSOR_BLINK:
			events = append(events, CursorBlinkChanged{})
		case C.RIO_GO_EVENT_PROGRESS:
			events = append(events, Progress{State: ProgressState(e.a), Value: int(e.b)})
		case C.RIO_GO_EVENT_COMMAND_FINISHED:
			done := CommandFinished{Duration: time.Duration(min(e.duration_ns, math.MaxInt64))}
			if e.has_status {
				done.ExitStatus = int(e.a)
				done.HasExitStatus = true
			}
			events = append(events, done)
		case C.RIO_GO_EVENT_NOTIFICATION:
			events = append(events, DesktopNotification{Title: a, Body: b})
		case C.RIO_GO_EVENT_CLIPBOARD:
			events = append(events, ClipboardWrite{Clipboard: ClipboardKind(e.a), Text: a})
		case C.RIO_GO_EVENT_CLOSED:
			events = append(events, Closed{})
		}
	}
	return events
}
