//go:build librio_shim

package shim

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"
)

func newTerminal(t *testing.T, cols, rows int) *Terminal {
	t.Helper()
	opts := DefaultOptions()
	opts.Columns, opts.Rows, opts.Scrollback = cols, rows, 100
	term, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { term.Close() })
	return term
}

func write(t *testing.T, term *Terminal, chunks ...string) {
	t.Helper()
	for _, s := range chunks {
		if n, err := term.Write([]byte(s)); err != nil || n != len(s) {
			t.Fatalf("Write(%q) = %d, %v", s, n, err)
		}
	}
}

func snapshot(t *testing.T, term *Terminal) *Frame {
	t.Helper()
	f, err := term.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestSplitUTF8AndWideChar(t *testing.T) {
	term := newTerminal(t, 10, 3)
	write(t, term, "\xe4\xb8", "\x80x")
	f := snapshot(t, term)
	if c := f.Cell(0, 0); c.Text != "一" || c.Width != WidthWide {
		t.Errorf("cell 0 = %+v, want a wide 一", c)
	}
	if c := f.Cell(0, 1); c.Text != "" || c.Width != WidthSpacer {
		t.Errorf("cell 1 = %+v, want a spacer", c)
	}
	if got := f.LineText(0); got != "一x" {
		t.Errorf("LineText = %q", got)
	}
}

func TestSplitEscapeSequence(t *testing.T) {
	term := newTerminal(t, 10, 3)
	write(t, term, "\x1b", "[3", "1mR\x1b[0mN")
	f := snapshot(t, term)
	if got := f.LineText(0); got != "RN" {
		t.Fatalf("LineText = %q, want RN", got)
	}
	red, plain := f.Cell(0, 0).Fg, f.Cell(0, 1).Fg
	if red.Kind != ColorNamed || red.Value != 1 {
		t.Errorf("fg = %+v, want named red (1)", red)
	}
	if red == plain {
		t.Errorf("red and default fg are both %+v", red)
	}
}

func TestLeadingSpacerOnWrap(t *testing.T) {
	term := newTerminal(t, 10, 3)
	write(t, term, "123456789一")
	f := snapshot(t, term)
	last := f.Cell(0, 9)
	if last.Width != WidthLeadingSpacer || last.Flags&FlagWrapline == 0 {
		t.Errorf("last cell = %+v, want a wrapped leading spacer", last)
	}
	if c := f.Cell(1, 0); c.Text != "一" || c.Width != WidthWide {
		t.Errorf("next row = %+v, want a wide 一", c)
	}
}

func TestCombiningCluster(t *testing.T) {
	term := newTerminal(t, 10, 3)
	write(t, term, "e\u0301x")
	f := snapshot(t, term)
	c := f.Cell(0, 0)
	if c.Text != "e\u0301" || c.Flags&FlagCluster == 0 {
		t.Errorf("cell = %+v, want e + U+0301 with FlagCluster", c)
	}
	if got := f.LineText(0); got != "e\u0301x" {
		t.Errorf("LineText = %q", got)
	}
}

func TestStyles(t *testing.T) {
	term := newTerminal(t, 10, 3)
	write(t, term, "\x1b[1;3;4;9;38;2;10;20;30;48;5;196;58;2;1;2;3mA\x1b[0m\x1b[4:3mB")
	f := snapshot(t, term)
	a := f.Cell(0, 0)
	want := StyleBold | StyleItalic | StyleUnderline | StyleStrikeout
	if a.Style != want {
		t.Errorf("style = %b, want %b", a.Style, want)
	}
	if a.Fg != (Color{Kind: ColorRGB, R: 10, G: 20, B: 30}) {
		t.Errorf("fg = %+v", a.Fg)
	}
	if a.Bg.Kind != ColorIndexed || a.Bg.Value != 196 {
		t.Errorf("bg = %+v, want index 196", a.Bg)
	}
	if a.Flags&FlagUnderlineColor == 0 || a.Underline != (Color{Kind: ColorRGB, R: 1, G: 2, B: 3}) {
		t.Errorf("underline = %+v, flags %b", a.Underline, a.Flags)
	}
	b := f.Cell(0, 1)
	if b.Style != StyleUndercurl || b.Underline.Kind != ColorNone || b.Flags&FlagUnderlineColor != 0 {
		t.Errorf("B = %+v, want an undercurl without color", b)
	}
}

func TestHyperlink(t *testing.T) {
	term := newTerminal(t, 20, 3)
	write(t, term, "a\x1b]8;;https://rio.test\x1b\\link\x1b]8;;\x1b\\b")
	f := snapshot(t, term)
	if got := f.LinkAt(0, 1); got != "https://rio.test" {
		t.Errorf("LinkAt(0, 1) = %q", got)
	}
	if f.Cell(0, 4).Flags&FlagHyperlink == 0 {
		t.Error("no FlagHyperlink on the link")
	}
	if got := f.LinkAt(0, 0) + f.LinkAt(0, 5) + f.LinkAt(9, 9); got != "" {
		t.Errorf("links outside the link: %q", got)
	}
}

func TestQueryRepliesInOrder(t *testing.T) {
	term := newTerminal(t, 10, 3)
	write(t, term, "hi\x1b[")
	if out := term.DrainOutput(); out != nil {
		t.Fatalf("a partial query sent %q", out)
	}
	write(t, term, "6n\x1b[5n")
	if err := term.SendText("ls\r"); err != nil {
		t.Fatal(err)
	}
	want := "\x1b[1;3R\x1b[0nls\r"
	buf := make([]byte, 4)
	var got []byte
	for {
		n, err := term.ReadOutput(buf)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
		got = append(got, buf[:n]...)
	}
	if string(got) != want {
		t.Errorf("output = %q, want %q", got, want)
	}

	// A partial read leaves the rest in front of bytes queued later, also
	// when the later bytes do not fit in the buffer that holds the rest.
	big := strings.Repeat("y", 1000)
	term.SendText("abcdef")
	if n, _ := term.ReadOutput(buf); string(buf[:n]) != "abcd" {
		t.Fatalf("ReadOutput = %q", buf[:n])
	}
	term.SendText(big)
	if out := string(term.DrainOutput()); out != "ef"+big {
		t.Errorf("DrainOutput = %q", out)
	}
}

func TestInput(t *testing.T) {
	term := newTerminal(t, 10, 3)
	if ok, err := term.SendKey(KeyEvent{Key: KeyUp}); !ok || err != nil {
		t.Fatalf("SendKey = %v, %v", ok, err)
	}
	write(t, term, "\x1b[?1h\x1b[?2004h")
	term.SendKey(KeyEvent{Key: KeyUp})
	term.SendKey(KeyEvent{Key: KeyChar, Rune: 'c', Mods: ModCtrl})
	term.Paste("a\nb")
	want := "\x1b[A\x1bOA\x03\x1b[200~a\nb\x1b[201~"
	if got := string(term.DrainOutput()); got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
	m, err := term.Modes()
	if err != nil || !m.AppCursorKeys || !m.BracketedPaste || m.AltScreen || m.MouseReporting {
		t.Errorf("Modes = %+v, %v", m, err)
	}
	if safe, _ := term.PasteIsSafe("a\nb"); !safe {
		t.Error("a line break is unsafe with bracketed paste")
	}
	if safe, _ := term.PasteIsSafe("a\x1b[201~b"); safe {
		t.Error("a bracket end is safe")
	}
}

func TestResize(t *testing.T) {
	term := newTerminal(t, 10, 3)
	if err := term.Resize(Size{Columns: 40, Rows: 10}); err != nil {
		t.Fatal(err)
	}
	f := snapshot(t, term)
	if f.Columns != 40 || f.Rows != 10 || len(f.Cells) != 400 {
		t.Errorf("frame is %dx%d with %d cells", f.Columns, f.Rows, len(f.Cells))
	}
	if err := term.Resize(Size{Columns: 1, Rows: 10}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("Resize to 1 column = %v", err)
	}

	// A drag past the window keeps to the new size.
	term.BeginSelection(0, 0, SelectSimple, false)
	term.UpdateSelection(50, 50, true)
	if sel := snapshot(t, term).Selection; sel == nil || sel.EndRow != 9 || sel.EndCol != 39 {
		t.Errorf("Selection past 40x10 = %+v", sel)
	}
	if err := term.Resize(Size{Columns: 5, Rows: 2}); err != nil {
		t.Fatal(err)
	}
	term.BeginSelection(0, 0, SelectSimple, false)
	term.UpdateSelection(50, 50, true)
	if sel := snapshot(t, term).Selection; sel == nil || sel.EndRow != 1 || sel.EndCol != 4 {
		t.Errorf("Selection past 5x2 = %+v", sel)
	}
}

func TestSnapshotIsACopy(t *testing.T) {
	term := newTerminal(t, 10, 3)
	write(t, term, "before")
	f := snapshot(t, term)
	write(t, term, "\rafter!")
	if got := f.LineText(0); got != "before" {
		t.Errorf("retained frame changed to %q", got)
	}
	if got := snapshot(t, term).LineText(0); got != "after!" {
		t.Errorf("new frame = %q", got)
	}
}

func TestDirtyRows(t *testing.T) {
	term := newTerminal(t, 10, 5)
	if got := snapshot(t, term).DirtyRows; len(got) != 5 {
		t.Errorf("first snapshot dirty rows = %v, want all", got)
	}
	write(t, term, "\x1b[3;1Hx")
	got := snapshot(t, term).DirtyRows
	if !contains(got, 2) || contains(got, 4) {
		t.Errorf("dirty rows = %v, want row 2 and not row 4", got)
	}
	if got := snapshot(t, term).DirtyRows; len(got) != 0 {
		t.Errorf("dirty rows without a change = %v", got)
	}
}

func contains(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func TestCursorAndScreens(t *testing.T) {
	term := newTerminal(t, 10, 3)
	write(t, term, "ab\x1b[5 q")
	c := snapshot(t, term).Cursor
	if c != (Cursor{Row: 0, Col: 2, Shape: CursorBeam, Visible: true}) {
		t.Errorf("cursor = %+v", c)
	}
	write(t, term, "\x1b[?25l\x1b[?1049h")
	f := snapshot(t, term)
	if f.Cursor.Visible || f.Cursor.Shape != CursorHidden || !f.AltScreen {
		t.Errorf("cursor = %+v, alt screen %v", f.Cursor, f.AltScreen)
	}
}

func TestSynchronizedUpdate(t *testing.T) {
	term := newTerminal(t, 10, 3)
	write(t, term, "old")
	snapshot(t, term)
	write(t, term, "\x1b[?2026h\rnew")
	start := time.Now()
	if got := snapshot(t, term).LineText(0); got != "old" {
		t.Errorf("frame during the update = %q, want old", got)
	}
	time.Sleep(SyncTimeout - time.Since(start) + 50*time.Millisecond)
	if got := snapshot(t, term).LineText(0); got != "new" {
		t.Errorf("frame after SyncTimeout = %q, want new", got)
	}

	write(t, term, "\x1b[?2026h\rend\x1b[?2026l")
	if got := snapshot(t, term).LineText(0); got != "end" {
		t.Errorf("frame after the update ended = %q, want end", got)
	}
}

func TestSearch(t *testing.T) {
	term := newTerminal(t, 10, 3)
	write(t, term, "a1\r\nb22\r\nc\r\nd333\r\ne")
	history, err := term.HistorySize()
	if err != nil || history != 2 {
		t.Fatalf("HistorySize = %d, %v; want 2", history, err)
	}
	matches, err := term.Search("[0-9]+", 10)
	if err != nil {
		t.Fatal(err)
	}
	want := []Match{{0, 1, 0, 1}, {1, 1, 1, 2}, {3, 1, 3, 3}}
	if len(matches) != len(want) {
		t.Fatalf("matches = %v, want %v", matches, want)
	}
	for i := range want {
		if matches[i] != want[i] {
			t.Errorf("match %d = %v, want %v", i, matches[i], want[i])
		}
	}
	if m, _ := term.Search("[0-9]+", 2); len(m) != 2 {
		t.Errorf("limit 2 found %v", m)
	}
	if m, err := term.Search("[0-9]+", 0); len(m) != 0 || err != nil {
		t.Errorf("limit 0 = %v, %v", m, err)
	}

	_, err = term.Search("(", 10)
	var native *NativeError
	if !errors.As(err, &native) || native.Op != "search" || !strings.Contains(native.Message, "unclosed group") {
		t.Errorf("invalid pattern = %v", err)
	}
	_, err = term.Search("", 10)
	if err != nil {
		t.Errorf("empty pattern = %v", err)
	}
}

func TestSelection(t *testing.T) {
	term := newTerminal(t, 10, 3)
	write(t, term, "hello rio")
	if err := term.BeginSelection(0, 0, SelectSimple, false); err != nil {
		t.Fatal(err)
	}
	term.UpdateSelection(0, 4, true)
	if got, _ := term.SelectedText(); got != "hello" {
		t.Errorf("SelectedText = %q", got)
	}
	sel := snapshot(t, term).Selection
	if sel == nil || *sel != (Selection{StartRow: 0, StartCol: 0, EndRow: 0, EndCol: 4}) {
		t.Errorf("Selection = %+v", sel)
	}
	term.ClearSelection()
	if got, _ := term.SelectedText(); got != "" {
		t.Errorf("SelectedText after clear = %q", got)
	}
	if snapshot(t, term).Selection != nil {
		t.Error("a selection after clear")
	}

	// A drag below and past the window selects to its last cell.
	term.BeginSelection(0, 6, SelectSimple, false)
	term.UpdateSelection(50, 50, true)
	if got, _ := term.SelectedText(); got != "rio" {
		t.Errorf("SelectedText past the window = %q, want rio", got)
	}
	sel = snapshot(t, term).Selection
	if sel == nil || *sel != (Selection{StartRow: 0, StartCol: 6, EndRow: 2, EndCol: 9}) {
		t.Errorf("Selection past the window = %+v", sel)
	}

	// A drag far above the history while scrolled back selects to its top.
	write(t, term, "\r\n\r\n\r\nend")
	term.Scroll(1)
	term.BeginSelection(0, 0, SelectSimple, false)
	term.UpdateSelection(math.MinInt32, 0, false)
	if got, _ := term.SelectedText(); !strings.HasPrefix(got, "h") {
		t.Errorf("SelectedText above the history = %q", got)
	}
}

func TestScrollback(t *testing.T) {
	term := newTerminal(t, 10, 3)
	write(t, term, "1\r\n2\r\n3\r\n4\r\n5")
	if err := term.Scroll(2); err != nil {
		t.Fatal(err)
	}
	f := snapshot(t, term)
	if f.DisplayOffset != 2 || f.LineText(0) != "1" {
		t.Errorf("offset %d, top row %q", f.DisplayOffset, f.LineText(0))
	}
	term.Scroll(-1)
	term.Scroll(math.MaxInt32)
	if f := snapshot(t, term); f.DisplayOffset != 2 {
		t.Errorf("offset after Scroll(MaxInt32) = %d, want the top", f.DisplayOffset)
	}
	text, _ := term.DumpText()
	if !strings.Contains(text, "1") || !strings.Contains(text, "5") {
		t.Errorf("DumpText = %q", text)
	}
}

func TestSerializeRoundTrip(t *testing.T) {
	term := newTerminal(t, 20, 3)
	write(t, term, "\x1b[31mred\x1b[0m \x1b]8;;https://rio.test\x1b\\link\x1b]8;;\x1b\\")
	stream, err := term.Serialize()
	if err != nil || !bytes.Contains(stream, []byte("https://rio.test")) {
		t.Fatalf("Serialize = %q, %v", stream, err)
	}
	clone := newTerminal(t, 20, 3)
	write(t, clone, string(stream))
	a, b := snapshot(t, term), snapshot(t, clone)
	if a.LineText(0) != b.LineText(0) || a.Cell(0, 0) != b.Cell(0, 0) || b.LinkAt(0, 4) != "https://rio.test" {
		t.Errorf("copy = %q %+v, want %q %+v", b.LineText(0), b.Cell(0, 0), a.LineText(0), a.Cell(0, 0))
	}
}

func TestEvents(t *testing.T) {
	term := newTerminal(t, 10, 3)
	if ev := term.Events(); ev != nil {
		t.Fatalf("events before any output: %v", ev)
	}
	write(t, term, "\x1b]2;hello\x07\x07\x1b]9;4;1;42\x07\x1b]52;c;cmlv\x07\x1b]2;\x07")
	got := term.Events()
	want := []Event{TitleChanged{Title: "hello"}, Bell{}, Progress{State: ProgressSet, Value: 42}, ClipboardWrite{Text: "rio"}, TitleChanged{}}
	if len(got) != len(want) {
		t.Fatalf("events = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d = %#v, want %#v", i, got[i], want[i])
		}
	}
	if ev := term.Events(); ev != nil {
		t.Errorf("events after a drain: %v", ev)
	}
}

func TestClose(t *testing.T) {
	term, err := New(DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	write(t, term, "\x1b[5n")
	if err := term.Close(); err != nil {
		t.Fatal(err)
	}
	if err := term.Close(); !errors.Is(err, ErrClosed) {
		t.Errorf("second Close = %v", err)
	}
	if _, err := term.Write([]byte("x")); !errors.Is(err, ErrClosed) {
		t.Errorf("Write = %v", err)
	}
	if _, err := term.Snapshot(); !errors.Is(err, ErrClosed) {
		t.Errorf("Snapshot = %v", err)
	}
	if _, err := term.ReadOutput(make([]byte, 8)); !errors.Is(err, ErrClosed) {
		t.Errorf("ReadOutput = %v", err)
	}
	if out := term.DrainOutput(); out != nil {
		t.Errorf("DrainOutput = %q", out)
	}
}

func TestConcurrentUse(t *testing.T) {
	term, err := New(DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	// Workers run until the terminal closes under them; every call must
	// then fail with ErrClosed, not touch freed memory.
	check := func(err error) {
		if err != nil && !errors.Is(err, ErrClosed) {
			t.Error(err)
		}
	}
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; ; j++ {
				_, err := term.Write([]byte("line \x1b[6n\r\n"))
				check(err)
				check(term.SendText("x"))
				f, err := term.Snapshot()
				check(err)
				if err == nil && f.Rows != 24 {
					t.Errorf("goroutine %d: %d rows", i, f.Rows)
				}
				term.DrainOutput()
				term.Events()
				_, err = term.Search("line", 5)
				check(err)
				if errors.Is(err, ErrClosed) && j > 20 {
					return
				}
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	var closed sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		closed.Add(1)
		go func() {
			defer closed.Done()
			errs[i] = term.Close()
		}()
	}
	wg.Wait()
	closed.Wait()
	nils := 0
	for _, err := range errs {
		if err == nil {
			nils++
		} else if !errors.Is(err, ErrClosed) {
			t.Error(err)
		}
	}
	if nils != 1 {
		t.Errorf("%d Close calls succeeded, want 1", nils)
	}
}

func TestOptionValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Options)
	}{
		{"zero", func(o *Options) { *o = Options{} }},
		{"one column", func(o *Options) { o.Columns = 1 }},
		{"too many columns", func(o *Options) { o.Columns = 65536 }},
		{"too many rows", func(o *Options) { o.Rows = 1 << 20 }},
		{"negative pixels", func(o *Options) { o.PixelWidth = -1 }},
		{"too many pixels", func(o *Options) { o.PixelHeight = 65536 }},
		{"negative scrollback", func(o *Options) { o.Scrollback = -1 }},
	} {
		opts := DefaultOptions()
		tc.edit(&opts)
		before := opts
		term, err := New(opts)
		if !errors.Is(err, ErrInvalidOption) || term != nil {
			t.Errorf("%s: New = %v, %v", tc.name, term, err)
		}
		if opts != before {
			t.Errorf("%s: New changed the options", tc.name)
		}
	}

	opts := Options{Columns: 65535, Rows: 2, PixelWidth: 65535, PixelHeight: 65535}
	before := opts
	term, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	if f := snapshot(t, term); f.Columns != 65535 || f.Rows != 2 || opts != before {
		t.Errorf("frame %dx%d, options %+v", f.Columns, f.Rows, opts)
	}
	if _, err := term.MouseButton(-1, 0, MouseLeft, true, 0); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("MouseButton(-1) = %v", err)
	}
	if err := term.Scroll(1 << 40); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("Scroll(1<<40) = %v", err)
	}
	if _, err := term.ScrollWheel(math.MaxInt32, 0, 0, 0); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("ScrollWheel(MaxInt32) = %v", err)
	}
}

func TestABIVersion(t *testing.T) {
	if err := checkABI(1, 1); err != nil {
		t.Error(err)
	}
	if err := checkABI(2, 1); !errors.Is(err, ErrABIMismatch) {
		t.Errorf("checkABI(2, 1) = %v", err)
	}
}
