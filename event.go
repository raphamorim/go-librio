package librio

import "time"

// Event is something the terminal tells its host. It is one of the types in
// this package whose names end in Event.
type Event interface{ event() }

// WakeupEvent means that [Terminal.Screen] has something new to show.
type WakeupEvent struct{}

// TitleEvent means the program set the window title.
type TitleEvent struct{ Title, Subtitle string }

// BellEvent means the program rang the bell.
type BellEvent struct{}

// CursorBlinkEvent means the program changed whether the cursor blinks.
type CursorBlinkEvent struct{}

// ProgressState is the state of a [ProgressEvent].
type ProgressState uint8

const (
	ProgressRemove ProgressState = iota
	ProgressSet
	ProgressError
	ProgressIndeterminate
	ProgressPaused
)

// ProgressEvent is a progress report (OSC 9;4).
type ProgressEvent struct {
	State ProgressState
	Value int // 0 to 100
}

// ClipboardEvent means the program asked to set the clipboard (OSC 52), or
// the primary selection. Whether to allow it is up to the host.
type ClipboardEvent struct {
	Primary bool
	Text    string
}

// CommandFinishedEvent means a shell with integration (OSC 133) finished a
// command.
type CommandFinishedEvent struct {
	// ExitStatus is nil if the shell did not say.
	ExitStatus *int
	Duration   time.Duration
}

// NotificationEvent is a request for a desktop notification (OSC 9 or 777).
// librio limits its length and rate and removes deceptive characters.
type NotificationEvent struct {
	Title string // may be empty
	Body  string
}

// ProgramStatusKind is what a [ProgramStatusEvent] says.
type ProgramStatusKind uint8

const (
	// ProgramStatusReport sets the record at ID.
	ProgramStatusReport ProgramStatusKind = iota
	// ProgramStatusPromptStart means a shell prompt appeared: drop working
	// and blocked records.
	ProgramStatusPromptStart
	// ProgramStatusReset means the terminal was reset: drop every record.
	ProgramStatusReset
)

// ProgramState is the state of a program status record.
type ProgramState uint8

const (
	ProgramIdle ProgramState = iota
	ProgramWorking
	ProgramDone
	ProgramBlocked
	ProgramError
	// ProgramClear removes the record at ID and those beneath it, or every
	// record if ID is empty.
	ProgramClear
)

// BlockedOn is what a blocked program is waiting for.
type BlockedOn uint8

const (
	BlockedUnspecified BlockedOn = iota
	BlockedPermission
	BlockedQuestion
	BlockedAuth
)

// ProgramStatusEvent is a program status report or a reason to drop some
// (OSC 7501); see [WithProgramStatus]. The host keeps the records. A report
// replaces its record entirely. The fields after Kind are only for reports.
type ProgramStatusEvent struct {
	Kind      ProgramStatusKind
	State     ProgramState
	BlockedOn BlockedOn
	Progress  int    // 0 to 100, or -1 if there is none
	ID        string // slash-separated path, empty for the root record
	App       string
	Message   string
	Title     string
}

func (WakeupEvent) event()          {}
func (TitleEvent) event()           {}
func (BellEvent) event()            {}
func (CursorBlinkEvent) event()     {}
func (ProgressEvent) event()        {}
func (ClipboardEvent) event()       {}
func (CommandFinishedEvent) event() {}
func (NotificationEvent) event()    {}
func (ProgramStatusEvent) event()   {}

// collect moves the module's queued events to t.queue. Holding t.mu keeps
// the queue in the order things happened.
func (t *Terminal) collect() error {
	packed, err := t.call(t.fn.events)
	if err != nil {
		return err
	}
	data, ok := t.result(packed)
	if !ok {
		return nil
	}
	t.queueMu.Lock()
	defer t.queueMu.Unlock()
	for r := (reader{data}); len(r.data) > 0; {
		item := readEvent(&r)
		if _, output := item.([]byte); output && t.onOutput != nil || !output && t.onEvent != nil {
			t.queue = append(t.queue, item)
		}
	}
	return nil
}

// readEvent decodes an event in the encoding of vt/src/lib.rs.
func readEvent(r *reader) any {
	switch tag := r.word(); tag {
	case 0:
		return []byte(r.string())
	case 1:
		return WakeupEvent{}
	case 2:
		return TitleEvent{Title: r.string(), Subtitle: r.string()}
	case 3:
		return BellEvent{}
	case 4:
		return CursorBlinkEvent{}
	case 5:
		return ProgressEvent{State: ProgressState(r.word()), Value: r.int()}
	case 6:
		return ClipboardEvent{Primary: r.word() == 1, Text: r.string()}
	case 7:
		event := CommandFinishedEvent{}
		known, status := r.word() != 0, int(int32(r.word()))
		if known {
			event.ExitStatus = &status
		}
		event.Duration = time.Duration(r.long())
		return event
	case 8:
		return NotificationEvent{Title: r.string(), Body: r.string()}
	case 9:
		event := ProgramStatusEvent{Kind: ProgramStatusKind(r.word()), Progress: -1}
		if event.Kind == ProgramStatusReport {
			event.State = ProgramState(r.word())
			event.BlockedOn = BlockedOn(r.word())
			event.Progress = int(int32(r.word()))
			event.ID, event.App, event.Message, event.Title = r.string(), r.string(), r.string(), r.string()
		}
		return event
	default:
		panic("librio: librio.wasm does not match this package: unknown event")
	}
}

// dispatch delivers queued items, unless a call further up the stack or on
// another goroutine already is, in which case that one delivers them. So
// handlers may use the terminal, never run concurrently, and see everything
// in order.
func (t *Terminal) dispatch() {
	t.queueMu.Lock()
	if t.dispatching {
		t.queueMu.Unlock()
		return
	}
	t.dispatching = true
	// Deferred so that a handler's panic does not stop later deliveries.
	locked := true
	defer func() {
		if !locked {
			t.queueMu.Lock()
		}
		t.dispatching = false
		t.queueMu.Unlock()
	}()
	for len(t.queue) > 0 {
		items := t.queue
		item := items[0]
		items[0] = nil
		t.queue = items[1:]
		t.queueMu.Unlock()
		locked = false
		switch item := item.(type) {
		case []byte:
			t.onOutput(item)
		case Event:
			t.onEvent(item)
		}
		t.queueMu.Lock()
		locked = true
	}
	t.queue = nil
}
