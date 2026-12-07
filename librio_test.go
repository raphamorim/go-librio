package librio

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func newTerm(t testing.TB, opts ...Option) *Terminal {
	t.Helper()
	term, err := NewTerminal(opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { term.Close() })
	return term
}

func feed(t testing.TB, term *Terminal, s string) {
	t.Helper()
	if n, err := term.Write([]byte(s)); err != nil || n != len(s) {
		t.Fatalf("Write = %d, %v", n, err)
	}
}

func screen(t testing.TB, term *Terminal) *Screen {
	t.Helper()
	s, err := term.Screen()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// must unwraps a result that is not expected to fail.
func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func check(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestScreen(t *testing.T) {
	term := newTerm(t, WithSize(20, 4))
	feed(t, term, "plain \x1b[1;31mred\x1b[0m\r\n\x1b[38;2;1;2;3;48;5;200;4:3;58;5;9mX\x1b[0m")
	s := screen(t, term)

	if got, want := s.String(), "plain red\nX"; got != want {
		t.Errorf("String = %q, want %q", got, want)
	}
	if s.Rows != 4 || s.Cols != 20 {
		t.Errorf("size = %dx%d", s.Cols, s.Rows)
	}
	if want := (Cursor{Row: 1, Col: 1}); s.Cursor != want {
		t.Errorf("Cursor = %+v, want %+v", s.Cursor, want)
	}
	red := s.Cell(0, 6)
	if red.Rune != 'r' || red.Attrs != Bold || s.RGB(red.FG) != DefaultTheme().ANSI[1] {
		t.Errorf("red cell = %+v", red)
	}
	if bg := s.RGB(red.BG); bg != DefaultTheme().Background {
		t.Errorf("background = %v", bg)
	}
	x := s.Cell(1, 0)
	want := Cell{
		Rune: 'X', Attrs: CurlyUnderline,
		FG:             Color{Kind: ColorRGB, RGB: RGB{1, 2, 3}},
		BG:             Color{Kind: ColorIndexed, Index: 200},
		UnderlineColor: Color{Kind: ColorIndexed, Index: 9},
	}
	if x != want {
		t.Errorf("styled cell = %+v, want %+v", x, want)
	}
	if got := s.Cell(99, 0); got.Text() != "" || got.UnderlineColor.Kind != ColorNone {
		t.Errorf("outside = %+v", got)
	}
}

func TestErasedBackground(t *testing.T) {
	term := newTerm(t, WithSize(10, 2))
	feed(t, term, "\x1b[48;2;10;20;30m\x1b[2J")
	cell := screen(t, term).Cell(1, 5)
	if cell.Text() != "" || cell.BG.RGB != (RGB{10, 20, 30}) {
		t.Errorf("cell = %+v", cell)
	}
}

func TestWideAndClusters(t *testing.T) {
	const family = "👨‍👩‍👧"
	term := newTerm(t, WithSize(20, 2))
	feed(t, term, "漢é"+family+"!")
	s := screen(t, term)
	if s.Cell(0, 0).Width != Wide || s.Cell(0, 1).Width != Spacer {
		t.Errorf("widths = %v, %v", s.Cell(0, 0).Width, s.Cell(0, 1).Width)
	}
	if got := s.Cell(0, 2).Text(); got != "é" {
		t.Errorf("combining = %q", got)
	}
	if got := s.Cell(0, 3).Text(); got != family {
		t.Errorf("emoji = %q", got)
	}
	if got, want := s.RowText(0), "漢é"+family+"!"; got != want {
		t.Errorf("RowText = %q, want %q", got, want)
	}
}

func TestSplitWrites(t *testing.T) {
	term := newTerm(t)
	for _, b := range []byte("\x1b[32mé漢\x1b[0m") {
		feed(t, term, string([]byte{b}))
	}
	s := screen(t, term)
	if s.String() != "é漢" || s.Cell(0, 0).FG.Index != 2 {
		t.Errorf("screen = %q, %+v", s, s.Cell(0, 0))
	}
}

func TestLinks(t *testing.T) {
	term := newTerm(t, WithSize(40, 3))
	feed(t, term, "\x1b]8;;https://a.example\x1b\\aa\x1b]8;;https://b.example\x1b\\é\x1b]8;;\x1b\\c\r\nsee https://rioterm.com/x now")
	s := screen(t, term)
	var links []string
	for col := range 4 {
		links = append(links, s.Cell(0, col).Link())
	}
	if want := []string{"https://a.example", "https://a.example", "https://b.example", ""}; !reflect.DeepEqual(links, want) {
		t.Errorf("links = %q", links)
	}
	if got := s.Cell(0, 2).Text(); got != "é" {
		t.Errorf("linked cluster = %q", got)
	}
	url, ok, err := term.URLAt(1, 10)
	if want := (URL{"https://rioterm.com/x", 4, 24}); err != nil || !ok || url != want {
		t.Errorf("URLAt = %+v, %v, %v", url, ok, err)
	}
	for _, pos := range [][2]int{{1, 0}, {-1, 0}, {3, 0}, {0, 40}, {1 << 40, 1 << 40}} {
		if _, ok, err := term.URLAt(pos[0], pos[1]); ok || err != nil {
			t.Errorf("URLAt%v = %v, %v", pos, ok, err)
		}
	}
}

func TestDirtyRowsAndSnapshots(t *testing.T) {
	term := newTerm(t, WithSize(10, 3))
	feed(t, term, "one\r\ntwo")
	first := screen(t, term)
	if !first.Dirty(0) || !first.Dirty(2) {
		t.Error("the first screen should be all dirty")
	}
	feed(t, term, "\x1b[1;1H")
	if s := screen(t, term); s.Dirty(0) || s.Dirty(1) || s.Cursor.Row != 0 {
		t.Error("moving the cursor should only move the cursor")
	}
	feed(t, term, "\x1b[2;1HTWO")
	second := screen(t, term)
	if second.Dirty(0) || !second.Dirty(1) || second.Dirty(2) {
		t.Errorf("dirty = %v", second.dirty)
	}
	if first.String() != "one\ntwo" || second.String() != "one\nTWO" {
		t.Errorf("screens = %q, %q", first, second)
	}
}

func TestScreenText(t *testing.T) {
	for name, output := range map[string]string{
		"empty":          "",
		"styled":         "a \x1b[1;31mred\x1b[0m  \r\n\r\n  indented\t.",
		"clusters":       "漢e\u0301👨‍👩‍👧!\r\n\x1b]8;;https://x.example\x1b\\li\u0301nk\x1b]8;;\x1b\\",
		"wrapped wide":   "123456789漢字漢字漢字",
		"background":     "x\x1b[48;5;9m\x1b[K\x1b[0m\r\ny\x1b[44m\x1b[2;5Hz",
		"scrolled":       strings.Repeat("line\r\n", 20) + "end",
		"alternate":      "shell\x1b[?1049hfull",
		"synchronized":   "\x1b[?2026hhidden",
		"no-break space": "a\u00a0\u3000",
	} {
		term := newTerm(t, WithSize(10, 5))
		feed(t, term, output)
		text := must(term.ScreenText())
		if want := screen(t, term).String(); text != want {
			t.Errorf("%s: ScreenText = %q, Screen = %q", name, text, want)
		}
	}
}

func TestScreenTextKeepsRowsDirty(t *testing.T) {
	term := newTerm(t, WithSize(10, 3))
	screen(t, term)
	feed(t, term, "\x1b[2;1Hnew")
	must(term.ScreenText())
	if s := screen(t, term); s.Dirty(0) || !s.Dirty(1) || s.RowText(1) != "new" {
		t.Errorf("dirty = %v, %q", s.dirty, s)
	}
	check(t, term.Resize(Size{Cols: 6, Rows: 4}))
	must(term.ScreenText())
	if s := screen(t, term); s.Rows != 4 || len(s.Row(3)) != 6 || s.RowText(1) != "new" {
		t.Errorf("after a resize: %q", s)
	}
}

func TestResize(t *testing.T) {
	term := newTerm(t, WithSize(10, 4))
	feed(t, term, "abcdefghij")
	screen(t, term)
	for _, size := range []Size{{Cols: 5, Rows: 6}, {Cols: 200, Rows: 2}, {Cols: 2, Rows: 80}, {Cols: 10, Rows: 4}} {
		check(t, term.Resize(size))
		s := screen(t, term)
		if s.Cols != int(size.Cols) || s.Rows != int(size.Rows) || len(s.Row(s.Rows-1)) != s.Cols {
			t.Errorf("after %+v: %dx%d", size, s.Cols, s.Rows)
		}
	}
	if got := strings.TrimSpace(must(term.Text())); got != "abcdefghij" {
		t.Errorf("reflowed text = %q", got)
	}
	if term.Resize(Size{Cols: 1, Rows: 10}) == nil {
		t.Error("a one-column terminal should be refused")
	}
}

func TestScrollbackAndSearch(t *testing.T) {
	term := newTerm(t, WithSize(20, 3), WithScrollback(100))
	for i := range 10 {
		feed(t, term, fmt.Sprintf("line %d\r\n", i))
	}
	s := screen(t, term)
	if s.History != 8 || s.String() != "line 8\nline 9" {
		t.Errorf("history %d, screen %q", s.History, s)
	}
	check(t, term.Scroll(2))
	if s = screen(t, term); s.Scrolled != 2 || s.RowText(0) != "line 6" || s.Cursor.Shape != CursorHidden {
		t.Errorf("scrolled %d, %q, cursor %+v", s.Scrolled, s, s.Cursor)
	}
	check(t, term.Scroll(1<<40))
	if s = screen(t, term); s.Scrolled != 8 || s.RowText(0) != "line 0" {
		t.Errorf("scrolled %d, %q", s.Scrolled, s)
	}
	check(t, term.Scroll(-1<<40))
	if s = screen(t, term); s.Scrolled != 0 {
		t.Errorf("scrolled %d", s.Scrolled)
	}
	matches, err := term.Search(`line [29]`, 10)
	if want := []Match{{2, 0, 2, 5}, {9, 0, 9, 5}}; err != nil || !reflect.DeepEqual(matches, want) {
		t.Errorf("Search = %v, %v", matches, err)
	}
	if matches, err := term.Search("absent", 10); err != nil || len(matches) != 0 {
		t.Errorf("Search(absent) = %v, %v", matches, err)
	}
	if _, err := term.Search("(", 10); !errors.Is(err, ErrPattern) {
		t.Errorf("Search(invalid) = %v", err)
	}
}

func TestSerialize(t *testing.T) {
	a := newTerm(t, WithSize(20, 3))
	feed(t, a, "1\r\n2\r\n3\r\n\x1b[1;35mbold\x1b[0m \x1b]8;;https://x.example\x1b\\link\x1b]8;;\x1b\\")
	b := newTerm(t, WithSize(20, 3))
	feed(t, b, must(a.Serialize()))
	if x, y := must(a.Text()), must(b.Text()); x != y {
		t.Errorf("text %q became %q", x, y)
	}
	cell, link := screen(t, b).Cell(2, 0), screen(t, b).Cell(2, 6)
	if cell.Attrs != Bold || cell.FG.Index != 5 || link.Link() != "https://x.example" {
		t.Errorf("cells = %+v, %q", cell, link.Link())
	}
}

func TestInput(t *testing.T) {
	var out bytes.Buffer
	term := newTerm(t, WithOutput(func(p []byte) { out.Write(p) }))
	expect := func(name, want string) {
		t.Helper()
		if got := out.String(); got != want {
			t.Errorf("%s sent %q, want %q", name, got, want)
		}
		out.Reset()
	}
	key := func(e KeyEvent) { t.Helper(); must(term.Key(e)) }

	key(KeyEvent{Rune: 'a', Text: "a"})
	expect("a", "a")
	key(KeyEvent{Rune: 'a', Mods: ModShift, Text: "A"})
	expect("A", "A")
	key(KeyEvent{Rune: 'c', Mods: ModCtrl})
	expect("ctrl+c", "\x03")
	key(KeyEvent{Rune: 'd', Mods: ModAlt, Text: "d"})
	expect("alt+d", "\x1bd")
	check(t, term.SetAltIsMeta(false))
	key(KeyEvent{Rune: 'd', Mods: ModAlt, Text: "∂"})
	expect("option+d", "∂")
	check(t, term.SetAltIsMeta(true))
	key(KeyEvent{Key: KeyNone, Text: "漢字"})
	expect("input method", "漢字")
	key(KeyEvent{Key: KeyEnter})
	expect("enter", "\r")
	key(KeyEvent{Key: KeyF5})
	expect("F5", "\x1b[15~")
	key(KeyEvent{Key: KeyUp})
	expect("up", "\x1b[A")
	feed(t, term, "\x1b[?1h")
	key(KeyEvent{Key: KeyUp})
	expect("application up", "\x1bOA")
	feed(t, term, "\x1b=")
	key(KeyEvent{Key: KeyKeypad, Rune: '5', Text: "5"})
	expect("application keypad", "\x1bOu")
	if sent := must(term.Key(KeyEvent{Rune: 'a', Action: KeyRelease})); sent {
		t.Error("a release was sent")
	}
	feed(t, term, "\x1b[>1u")
	key(KeyEvent{Key: KeyEscape})
	expect("kitty escape", "\x1b[27u")

	if must(term.PasteIsSafe("a\nb")) || !must(term.PasteIsSafe("ab")) {
		t.Error("PasteIsSafe is wrong")
	}
	check(t, term.Paste("a\nb"))
	expect("paste", "a\rb")
	feed(t, term, "\x1b[?2004h")
	check(t, term.Paste("a\x1b[201~b"))
	expect("bracketed paste", "\x1b[200~a [201~b\x1b[201~")
	check(t, term.Paste(""))
	check(t, term.SendText(""))
	expect("nothing", "")
	check(t, term.SendText("raw\x1b"))
	expect("text", "raw\x1b")
	big := strings.Repeat("x", 300_000)
	check(t, term.SendText(big))
	expect("large text", big)

	if must(term.MousePress(1, 2, MouseLeft, 0)) {
		t.Error("the mouse was reported without a mode")
	}
	feed(t, term, "\x1b[?1003h\x1b[?1006h")
	must(term.MousePress(1, 2, MouseLeft, ModCtrl))
	must(term.MouseRelease(1, 2, MouseLeft, 0))
	must(term.MouseMove(3, 4, MouseNone, 0))
	must(term.ScrollWheel(1, 0, 0, 0))
	expect("mouse", "\x1b[<16;3;2M\x1b[<0;3;2m\x1b[<35;5;4M\x1b[<64;1;1M")

	feed(t, term, "\x1b[?1004h")
	out.Reset()
	check(t, term.SetFocus(true))
	expect("focus", "\x1b[I")

	if m := must(term.Modes()); m != (Modes{MouseReporting: true, AppCursor: true, BracketedPaste: true}) {
		t.Errorf("Modes = %+v", m)
	}
}

func TestSelection(t *testing.T) {
	term := newTerm(t, WithSize(20, 4))
	feed(t, term, "hello brave world\r\nsecond")
	check(t, term.StartSelection(0, 8, Left, SelectWords))
	if got := must(term.SelectedText()); got != "brave" {
		t.Errorf("word = %q", got)
	}
	sel := screen(t, term).Selection
	if want := (Selection{0, 6, 0, 10, false}); sel == nil || *sel != want {
		t.Errorf("Selection = %+v", sel)
	}
	if !sel.Contains(0, 6) || sel.Contains(0, 11) {
		t.Error("Contains is wrong")
	}
	check(t, term.StartSelection(0, 12, Left, SelectCells))
	check(t, term.ExtendSelection(1, 2, Right))
	if got := must(term.SelectedText()); got != "world\nsec" {
		t.Errorf("cells = %q", got)
	}
	// A drag can leave the window in every direction.
	check(t, term.StartSelection(-1<<40, -5, Left, SelectCells))
	check(t, term.ExtendSelection(1<<40, 1<<40, Right))
	if got := strings.TrimSpace(must(term.SelectedText())); got != "hello brave world\nsecond" {
		t.Errorf("everything = %q", got)
	}
	check(t, term.ClearSelection())
	if got := must(term.SelectedText()); got != "" || screen(t, term).Selection != nil {
		t.Errorf("cleared selection = %q", got)
	}
}

func TestEvents(t *testing.T) {
	var events []Event
	term := newTerm(t, WithProgramStatus(), WithEvents(func(e Event) {
		if e != (WakeupEvent{}) {
			events = append(events, e)
		}
	}))
	b64 := base64.StdEncoding.EncodeToString
	feed(t, term, "\x1b]2;title\x07\x07"+
		"\x1b]9;4;1;42\x07"+
		"\x1b]52;c;"+b64([]byte("copied"))+"\x07"+
		"\x1b]777;notify;Build;done\x07"+
		"\x1b]7;file:///tmp/x\x07"+
		"\x1b]133;C\x07\x1b]133;D;3\x07")
	if len(events) != 6 {
		t.Fatalf("events = %#v", events)
	}
	want := []Event{
		TitleEvent{Title: "title"}, BellEvent{}, ProgressEvent{ProgressSet, 42},
		ClipboardEvent{Text: "copied"}, NotificationEvent{"Build", "done"},
	}
	if !reflect.DeepEqual(events[:5], want) {
		t.Errorf("events = %#v", events[:5])
	}
	done, ok := events[5].(CommandFinishedEvent)
	if !ok || done.ExitStatus == nil || *done.ExitStatus != 3 || done.Duration < 0 || done.Duration > time.Minute {
		t.Errorf("command = %#v", events[5])
	}
	if dir := must(term.WorkingDir()); dir != "/tmp/x" {
		t.Errorf("WorkingDir = %q", dir)
	}
}

func TestWakeup(t *testing.T) {
	wakeups := 0
	term := newTerm(t, WithEvents(func(e Event) {
		if e == (WakeupEvent{}) {
			wakeups++
		}
	}))
	for range 3 {
		before := wakeups
		feed(t, term, "x")
		if wakeups == before {
			t.Error("no wakeup for new output")
		}
		screen(t, term)
	}
}

// Handlers may use the terminal, and what that causes comes after.
func TestReentrantHandler(t *testing.T) {
	var term *Terminal
	var got []string
	term = newTerm(t,
		WithOutput(func(p []byte) { got = append(got, string(p)) }),
		WithEvents(func(e Event) {
			if e, ok := e.(TitleEvent); ok {
				got = append(got, screen(t, term).String())
				check(t, term.SendText("from handler"))
				got = append(got, e.Title)
			}
		}))
	feed(t, term, "shown\x1b]2;t\x07\x1b[6n")
	if want := []string{"shown", "t", "\x1b[1;6R", "from handler"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestHandlerPanic(t *testing.T) {
	calls := 0
	term := newTerm(t, WithOutput(func([]byte) {
		if calls++; calls == 1 {
			panic("handler")
		}
	}))
	func() {
		defer func() { recover() }()
		term.SendText("a")
	}()
	check(t, term.SendText("b"))
	if calls != 2 {
		t.Errorf("handler was called %d times", calls)
	}
}

func TestPalette(t *testing.T) {
	theme := DefaultTheme()
	theme.Background = RGB{9, 9, 9}
	term := newTerm(t, WithTheme(theme))
	if got := screen(t, term).RGB(Background); got != theme.Background {
		t.Errorf("theme background = %v", got)
	}
	feed(t, term, "\x1b]11;#102030\x07\x1b]4;1;#405060\x07")
	s := screen(t, term)
	if s.RGB(Background) != (RGB{0x10, 0x20, 0x30}) || s.RGB(Color{Kind: ColorIndexed, Index: 1}) != (RGB{0x40, 0x50, 0x60}) {
		t.Errorf("overrides = %v, %v", s.RGB(Background), s.RGB(Color{Kind: ColorIndexed, Index: 1}))
	}
	feed(t, term, "\x1b]111\x07")
	if got := screen(t, term).RGB(Background); got != theme.Background {
		t.Errorf("reset background = %v", got)
	}
	for index, want := range map[uint16]RGB{16: {}, 231: {255, 255, 255}, 232: {8, 8, 8}, 255: {238, 238, 238}} {
		if got := s.RGB(Color{Kind: ColorIndexed, Index: index}); got != want {
			t.Errorf("color %d = %v, want %v", index, got, want)
		}
	}
}

// The timeout needs the module to have a real clock.
func TestSynchronizedUpdate(t *testing.T) {
	term := newTerm(t)
	feed(t, term, "\x1b[?2026hhalf")
	s := screen(t, term)
	if s.Rows != 24 || s.String() != "" {
		t.Errorf("during the update: %d rows, %q", s.Rows, s)
	}
	for deadline := time.Now().Add(10 * time.Second); screen(t, term).String() != "half"; {
		if time.Now().After(deadline) {
			t.Fatal("the update never timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAltScreen(t *testing.T) {
	term := newTerm(t)
	feed(t, term, "shell\x1b[?1049h\x1b[Hvim")
	if s := screen(t, term); !s.AltScreen || s.String() != "vim" {
		t.Errorf("alt %v, %q", s.AltScreen, s)
	}
	feed(t, term, "\x1b[?1049l")
	if s := screen(t, term); s.AltScreen || s.String() != "shell" {
		t.Errorf("alt %v, %q", s.AltScreen, s)
	}
}

func TestImages(t *testing.T) {
	pixels := []byte{255, 0, 0, 255, 0, 255, 0, 128} // 2x1
	sequences := map[ImageProtocol]string{
		ImageKitty:  "\x1b_Ga=T,f=32,s=2,v=1,i=7;" + base64.StdEncoding.EncodeToString(pixels) + "\x1b\\",
		ImageInline: "\x1bPq#0;2;100;0;0#0~~\x1b\\",
	}
	for protocol, sequence := range sequences {
		term := newTerm(t, WithSize(10, 5), WithPixelSize(100, 100))
		feed(t, term, "\x1b[2;3H"+sequence)
		screen(t, term)
		images := must(term.Images(10, 20))
		if len(images) != 1 {
			t.Fatalf("protocol %d: images = %+v", protocol, images)
		}
		p := images[0]
		if p.Image.Protocol != protocol || p.X != 20 || p.Y != 20 || p.Width <= 0 || p.Stamp == 0 || p.SrcX1 != 1 {
			t.Errorf("protocol %d: placement = %+v", protocol, p)
		}
		img := must(term.Image(p.Image))
		if img == nil || img.Rect.Dx() != 2 {
			t.Fatalf("protocol %d: image = %+v", protocol, img)
		}
		if protocol == ImageKitty && !bytes.Equal(img.Pix, pixels) {
			t.Errorf("pixels = %v", img.Pix)
		}
		if img := must(term.Image(ImageID{protocol, 12345})); img != nil {
			t.Error("found an image that does not exist")
		}
	}
}

func TestCrashIsContained(t *testing.T) {
	victim, other := newTerm(t), newTerm(t)
	// Claiming more input than there is makes the Rust side panic.
	_, err := victim.act(opFeed, 1<<30)
	if err == nil || !strings.Contains(err.Error(), "panicked at") {
		t.Fatalf("error = %v", err)
	}
	if _, again := victim.Write([]byte("x")); again == nil {
		t.Error("the crashed terminal still works")
	}
	if _, err := victim.Screen(); err == nil {
		t.Error("the crashed terminal still has a screen")
	}
	feed(t, other, "fine")
	if got := screen(t, other).String(); got != "fine" {
		t.Errorf("other terminal = %q", got)
	}
}

func TestClose(t *testing.T) {
	term := newTerm(t)
	check(t, term.Close())
	check(t, term.Close())
	if _, err := term.Write([]byte("x")); !errors.Is(err, ErrClosed) {
		t.Errorf("Write = %v", err)
	}
	if _, err := term.Text(); !errors.Is(err, ErrClosed) {
		t.Errorf("Text = %v", err)
	}
}

func TestConcurrentUse(t *testing.T) {
	var out bytes.Buffer // unguarded: handlers must not overlap
	term := newTerm(t, WithOutput(func(p []byte) { out.Write(p) }))
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				term.Write([]byte("x\x1b[c\r\n"))
				term.SendText("k")
				if s, err := term.Screen(); err != nil || len(s.String()) > 24*81 {
					t.Error("bad screen", err)
				}
			}
		}()
	}
	wg.Wait()
	if got := strings.Count(out.String(), "k"); got != 400 {
		t.Errorf("%d of 400 inputs arrived", got)
	}
}

func TestRuntimeCache(t *testing.T) {
	dir := t.TempDir()
	for range 2 {
		r, err := NewRuntime(WithCacheDir(dir))
		check(t, err)
		term, err := r.NewTerminal()
		check(t, err)
		feed(t, term, "cached")
		if got := screen(t, term).String(); got != "cached" {
			t.Errorf("screen = %q", got)
		}
		check(t, r.Close())
	}
}

func FuzzTerminal(f *testing.F) {
	f.Add([]byte("\x1b[31mhi\x1b[0m\r\n漢"), uint8(10), uint8(5))
	f.Fuzz(func(t *testing.T, data []byte, cols, rows uint8) {
		term := newTerm(t, WithSize(20, 5), WithScrollback(50))
		size := Size{Cols: max(2, uint16(cols)), Rows: max(2, uint16(rows))}
		half := len(data) / 2
		feed(t, term, string(data[:half]))
		check(t, term.Resize(size))
		feed(t, term, string(data[half:]))
		// A synchronized update could time out between the two.
		if text, want := must(term.ScreenText()), screen(t, term).String(); text != want && !bytes.Contains(data, []byte("2026")) {
			t.Errorf("ScreenText = %q, Screen = %q", text, want)
		}
		must(term.Serialize())
		must(term.Text())
	})
}

// A progress line that redraws itself ends up as what a user would see.
func Example() {
	term, err := NewTerminal(WithSize(40, 5))
	if err != nil {
		panic(err)
	}
	defer term.Close()

	for _, percent := range []int{10, 55, 100} {
		fmt.Fprintf(term, "\r\x1b[Kbuilding %d%%", percent)
	}
	fmt.Fprint(term, "\r\n\x1b[3;38;5;208mrio\x1b[0m is ready")

	screen, err := term.Screen()
	if err != nil {
		panic(err)
	}
	fmt.Println(screen)
	cell := screen.Cell(1, 0)
	fmt.Println(cell.Text(), cell.Attrs&Italic != 0, screen.RGB(cell.FG))
	// Output:
	// building 100%
	// rio is ready
	// r true {255 135 0}
}

func BenchmarkCompile(b *testing.B) {
	for b.Loop() {
		r := must(NewRuntime())
		r.Close()
	}
}

func BenchmarkCachedCompile(b *testing.B) {
	dir := b.TempDir()
	must(NewRuntime(WithCacheDir(dir))).Close()
	for b.Loop() {
		must(NewRuntime(WithCacheDir(dir))).Close()
	}
}

func BenchmarkNewTerminal(b *testing.B) {
	newTerm(b)
	for b.Loop() {
		must(NewTerminal()).Close()
	}
}

// workloads are kinds of output, about 64 KiB each.
var workloads = []struct{ name, line string }{
	{"ASCII", "the quick brown fox jumps over the lazy dog, then does it again\r\n"},
	{"Color", "\x1b[1;32mok\x1b[0m \x1b[38;5;208mpkg/a\x1b[0m \x1b[38;2;90;90;90m0.12s\x1b[0m \x1b[4mx\x1b[24m\r\n"},
	{"Unicode", "漢字かな交じり文 résumé naïve 🎉 👨‍👩‍👧 Ελληνικά кириллица\r\n"},
	{"Cursor", "\x1b[5;10Ha\x1b[12;40Hb\x1b[Kc\x1b[2;2Hd\x1b[3Ae\x1b[7Cf"},
}

func BenchmarkWrite(b *testing.B) {
	for _, w := range workloads {
		data := bytes.Repeat([]byte(w.line), 64*1024/len(w.line))
		b.Run(w.name, func(b *testing.B) {
			term := newTerm(b)
			b.SetBytes(int64(len(data)))
			for b.Loop() {
				term.Write(data)
			}
		})
	}
}

// Writes this small mostly measure the cost of a call.
func BenchmarkWriteByte(b *testing.B) {
	term := newTerm(b)
	for b.Loop() {
		term.Write([]byte("x"))
	}
}

func BenchmarkKey(b *testing.B) {
	term := newTerm(b, WithOutput(func([]byte) {}))
	for b.Loop() {
		term.Key(KeyEvent{Key: KeyUp})
	}
}

// One terminal per goroutine.
func BenchmarkWriteParallel(b *testing.B) {
	data := bytes.Repeat([]byte(workloads[1].line), 64*1024/len(workloads[1].line))
	b.SetBytes(int64(len(data)))
	b.RunParallel(func(pb *testing.PB) {
		term := must(NewTerminal())
		defer term.Close()
		for pb.Next() {
			term.Write(data)
		}
	})
}

func BenchmarkScreen(b *testing.B) {
	for name, change := range map[string]string{"OneRow": "\rx", "Full": "x\r\n"} {
		b.Run(name, func(b *testing.B) {
			term := newTerm(b)
			for b.Loop() {
				term.Write([]byte(change))
				term.Screen()
			}
		})
	}
}
