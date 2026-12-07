//go:build librio_shim && librio_wasm

// The cgo engine of package librio and the shim are both Rust static
// libraries, and one binary cannot link two: each holds the Rust standard
// library. So the parity tests run package librio on its wazero engine.

package shim_test

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/raphamorim/go-librio"
	"github.com/raphamorim/go-librio/shim"
)

// pair is one terminal of each package, fed the same bytes.
type pair struct {
	eng *librio.Terminal
	sh  *shim.Terminal

	mu  sync.Mutex
	out []byte // what the engine sent to the program
}

func newPair(t *testing.T, cols, rows int) *pair {
	t.Helper()
	p := &pair{}
	eng, err := librio.NewTerminal(
		librio.WithSize(uint16(cols), uint16(rows)),
		librio.WithScrollback(100),
		librio.WithOutput(func(b []byte) {
			p.mu.Lock()
			p.out = append(p.out, b...)
			p.mu.Unlock()
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	sh, err := shim.New(shim.Options{Columns: cols, Rows: rows, Scrollback: 100})
	if err != nil {
		eng.Close()
		t.Fatal(err)
	}
	p.eng, p.sh = eng, sh
	t.Cleanup(func() { eng.Close(); sh.Close() })
	return p
}

func (p *pair) write(t *testing.T, s string) {
	t.Helper()
	if _, err := p.eng.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.sh.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
}

// lines returns the screen text of each side, one string per row, with
// trailing blanks removed.
func (p *pair) lines(t *testing.T) (eng, sh []string) {
	t.Helper()
	screen, err := p.eng.Screen()
	if err != nil {
		t.Fatal(err)
	}
	frame, err := p.sh.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for row := range screen.Rows {
		eng = append(eng, screen.RowText(row))
		sh = append(sh, strings.TrimRight(frame.LineText(row), " "))
	}
	return eng, sh
}

func TestParityScreen(t *testing.T) {
	p := newPair(t, 12, 4)
	p.write(t, "plain\r\n\x1b[1;31mred\x1b[0m 中文\r\ne\u0301 cafe\u0301\r\n0123456789中")
	eng, sh := p.lines(t)
	if strings.Join(eng, "\n") != strings.Join(sh, "\n") {
		t.Fatalf("screen differs:\nengine %q\nshim   %q", eng, sh)
	}

	screen, _ := p.eng.Screen()
	frame, _ := p.sh.Snapshot()
	if screen.Cursor.Row != frame.Cursor.Row || screen.Cursor.Col != frame.Cursor.Col {
		t.Errorf("cursor: engine %d,%d shim %d,%d", screen.Cursor.Row, screen.Cursor.Col, frame.Cursor.Row, frame.Cursor.Col)
	}
	// "0123456789" leaves two columns; 中 wraps and leaves a spacer.
	for col := range 12 {
		ew, sw := screen.Cell(3, col).Width, frame.Cell(3, col).Width
		if (ew == librio.Wide) != (sw == shim.WidthWide) ||
			(ew == librio.Spacer) != (sw == shim.WidthSpacer) ||
			(ew == librio.LeadingSpacer) != (sw == shim.WidthLeadingSpacer) {
			t.Errorf("width of row 3 col %d: engine %d shim %d", col, ew, sw)
		}
	}
	if eb, sb := screen.Cell(1, 0).Attrs&librio.Bold != 0, frame.Cell(1, 0).Style&shim.StyleBold != 0; eb != sb {
		t.Errorf("bold: engine %v shim %v", eb, sb)
	}
}

func TestParityReplies(t *testing.T) {
	p := newPair(t, 20, 5)
	p.write(t, "ab\x1b[6n\x1b[c\x1b[3;4H\x1b[6n")
	p.mu.Lock()
	eng := string(p.out)
	p.mu.Unlock()
	if sh := string(p.sh.DrainOutput()); eng != sh || eng == "" {
		t.Fatalf("replies: engine %q shim %q", eng, sh)
	}
}

func TestParitySearch(t *testing.T) {
	p := newPair(t, 10, 3)
	for i := range 6 {
		p.write(t, "line"+string(rune('0'+i))+"\r\n")
	}
	em, err := p.eng.Search(`line\d`, 10)
	if err != nil {
		t.Fatal(err)
	}
	sm, err := p.sh.Search(`line\d`, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(em) != len(sm) || len(em) == 0 {
		t.Fatalf("matches: engine %v shim %v", em, sm)
	}
	for i := range em {
		e, s := em[i], sm[i]
		if e.StartRow != s.StartLine || e.StartCol != s.StartCol || e.EndRow != s.EndLine || e.EndCol != s.EndCol {
			t.Errorf("match %d: engine %v shim %v", i, e, s)
		}
	}

	if _, err := p.eng.Search(`(`, 1); !errors.Is(err, librio.ErrPattern) {
		t.Errorf("engine invalid pattern: %v", err)
	}
	var native *shim.NativeError
	if _, err := p.sh.Search(`(`, 1); !errors.As(err, &native) {
		t.Errorf("shim invalid pattern: %v", err)
	}
}

func TestParityText(t *testing.T) {
	p := newPair(t, 10, 3)
	p.write(t, "one\r\ntwo\r\nthree\r\nfour")
	if err := p.eng.Resize(librio.Size{Cols: 6, Rows: 3}); err != nil {
		t.Fatal(err)
	}
	if err := p.sh.Resize(shim.Size{Columns: 6, Rows: 3}); err != nil {
		t.Fatal(err)
	}
	eng, sh := p.lines(t)
	if strings.Join(eng, "\n") != strings.Join(sh, "\n") {
		t.Fatalf("after resize:\nengine %q\nshim   %q", eng, sh)
	}
	et, err := p.eng.Text()
	if err != nil {
		t.Fatal(err)
	}
	st, err := p.sh.DumpText()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimRight(et, "\n") != strings.TrimRight(st, "\n") {
		t.Errorf("text: engine %q shim %q", et, st)
	}
}

func TestParityConcurrentClose(t *testing.T) {
	p := newPair(t, 20, 5)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			p.eng.Write([]byte("x"))
			p.eng.Close()
		}()
		go func() {
			defer wg.Done()
			p.sh.Write([]byte("x"))
			p.sh.Close()
		}()
	}
	wg.Wait()
	if _, err := p.eng.Write([]byte("x")); err == nil {
		t.Error("engine: write after close")
	}
	if _, err := p.sh.Write([]byte("x")); !errors.Is(err, shim.ErrClosed) {
		t.Errorf("shim: write after close: %v", err)
	}
}
