package librio

import (
	"encoding/binary"
	"strings"
)

// Screen is a snapshot of what the terminal shows. It never changes, so it can
// be used from any goroutine while the terminal goes on.
type Screen struct {
	Rows, Cols int
	Cursor     Cursor
	// Scrolled is how many lines the view is scrolled back, 0 at the bottom.
	Scrolled int
	// History is how many lines of scrollback there are.
	History int
	// AltScreen means a full-screen program is showing.
	AltScreen bool
	// Selection is nil when nothing in view is selected.
	Selection *Selection

	cells     [][]Cell // rows are shared between screens, so never modified
	dirty     []bool
	overrides [paletteSize]uint32
	theme     Theme
}

// Cursor is where the cursor is and how to draw it.
type Cursor struct {
	Row, Col int
	Shape    CursorShape
}

// CursorShape is how to draw the cursor.
type CursorShape uint8

const (
	CursorBlock CursorShape = iota
	CursorUnderline
	CursorBeam
	// CursorHidden means the program hid it or the view is scrolled back.
	CursorHidden
)

// Selection is the part of the selection in view. The end is inclusive.
type Selection struct {
	StartRow, StartCol int
	EndRow, EndCol     int
	Block              bool // a rectangle rather than a run of text
}

// Contains reports whether a cell is selected.
func (s *Selection) Contains(row, col int) bool {
	if s == nil || row < s.StartRow || row > s.EndRow {
		return false
	}
	return (col >= s.StartCol || !s.Block && row > s.StartRow) &&
		(col <= s.EndCol || !s.Block && row < s.EndRow)
}

// Width is how a cell takes part in a double-width character.
type Width uint8

const (
	Narrow Width = iota
	// Wide is the first cell of a double-width character.
	Wide
	// Spacer is the second cell of a double-width character. Draw nothing.
	Spacer
	// LeadingSpacer is the empty last cell of a row whose next character was
	// too wide for it and wrapped.
	LeadingSpacer
)

// Attrs is a set of text attributes. At most one of the underlines is set.
type Attrs uint16

const (
	// Inverse means to swap FG and BG when drawing; they are not swapped
	// already.
	Inverse Attrs = 1 << iota
	Bold
	Italic
	Dim
	Hidden
	Strikeout
	Underline
	DoubleUnderline
	CurlyUnderline
	DottedUnderline
	DashedUnderline
	SlowBlink
	RapidBlink
)

// AnyUnderline has every kind of underline, to test for one.
const AnyUnderline = Underline | DoubleUnderline | CurlyUnderline | DottedUnderline | DashedUnderline

// Cell is one cell of the screen.
type Cell struct {
	// Rune is the character, 0 in an empty cell. If the cell holds more than
	// one code point, this is only the first; see Text.
	Rune   rune
	Width  Width
	Attrs  Attrs
	FG, BG Color
	// UnderlineColor has kind ColorNone if the underline has the text's color.
	UnderlineColor Color

	extras *extras
}

type extras struct{ cluster, link string }

// Text returns the cell's whole text: one character as the user sees it,
// which may be several code points. It is "" for an empty cell or a spacer.
func (c Cell) Text() string {
	switch {
	case c.extras != nil && c.extras.cluster != "":
		return c.extras.cluster
	case c.Rune == 0 || c.Width == Spacer || c.Width == LeadingSpacer:
		return ""
	}
	return string(c.Rune)
}

// Link returns the target of the cell's hyperlink (OSC 8), or "".
func (c Cell) Link() string {
	if c.extras == nil {
		return ""
	}
	return c.extras.link
}

// Screen returns a snapshot of the current view. Only rows that changed are
// copied, so calling it for every frame is cheap.
//
// While the program is in the middle of a synchronized update (mode 2026),
// this is still the screen from before it, until the update ends or times out.
func (t *Terminal) Screen() (*Screen, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.updateScreen()
}

// ScreenText returns the text of the current view, the same as the String
// method of [Terminal.Screen]'s result, but faster when that is all you need.
// It does not affect which rows the next Screen reports as dirty.
func (t *Terminal) ScreenText() (string, error) {
	text, _, err := t.read(opScreenText)
	return text, err
}

func (t *Terminal) updateScreen() (*Screen, error) {
	packed, err := t.call(opFrame)
	if err != nil {
		return nil, err
	}
	data, _ := t.result(packed)
	r := reader{data}

	s := &Screen{theme: t.theme}
	s.Rows, s.Cols = r.int(), r.int()
	s.Cursor = Cursor{Row: r.int(), Col: r.int(), Shape: CursorShape(r.word())}
	s.Scrolled, s.History = r.int(), r.int()
	s.AltScreen = r.word() != 0
	selected := r.word() != 0
	selection := Selection{r.int(), r.int(), r.int(), r.int(), r.word() != 0}
	if selected {
		s.Selection = &selection
	}
	for i := range s.overrides {
		s.overrides[i] = r.word()
	}

	s.cells = make([][]Cell, s.Rows)
	s.dirty = make([]bool, s.Rows)
	if t.screen != nil {
		// After a resize this is the wrong size, but then every row follows.
		copy(s.cells, t.screen.cells)
	}
	for range r.int() {
		row := r.int()
		s.cells[row] = readRow(&r, s.Cols)
		s.dirty[row] = true
	}
	t.screen = s
	return s, nil
}

func readRow(r *reader, cols int) []Cell {
	cells := make([]Cell, cols)
	for i := range cells {
		head := r.word()
		cells[i] = Cell{
			Rune:           rune(head & 0x1F_FFFF),
			Width:          Width(head >> 21 & 3),
			FG:             unpackColor(r.word()),
			BG:             unpackColor(r.word()),
			UnderlineColor: unpackColor(r.word()),
			Attrs:          Attrs(r.word()),
		}
	}
	// Cells of one link are usually next to each other and can share it.
	last := &extras{}
	for range r.int() {
		col := r.int()
		cluster, link := r.bytes(), r.bytes()
		if string(cluster) != last.cluster || string(link) != last.link {
			next := &extras{cluster: string(cluster), link: last.link}
			if string(link) != last.link {
				next.link = string(link)
			}
			last = next
		}
		cells[col].extras = last
	}
	return cells
}

// Cell returns the cell at a position, or an empty one if it is outside the
// screen.
func (s *Screen) Cell(row, col int) Cell {
	if row < 0 || row >= s.Rows || col < 0 || col >= s.Cols {
		return Cell{FG: Foreground, BG: Background, UnderlineColor: Color{Kind: ColorNone}}
	}
	return s.cells[row][col]
}

// Row returns the cells of a row. The slice must not be modified: other
// screens may share it.
func (s *Screen) Row(row int) []Cell { return s.cells[row] }

// Dirty reports whether a row may differ from the one in the screen that the
// terminal returned before this one. Cursor movement does not make a row
// dirty, and neither do changes to the palette that [Screen.RGB] uses.
func (s *Screen) Dirty(row int) bool { return s.dirty[row] }

// RowText returns the text of a row without trailing blanks.
func (s *Screen) RowText(row int) string {
	var b strings.Builder
	for _, cell := range s.cells[row] {
		switch text := cell.Text(); {
		case text != "":
			b.WriteString(text)
		case cell.Width == Narrow:
			b.WriteByte(' ')
		}
	}
	return strings.TrimRight(b.String(), " ")
}

// String returns the text of the screen, without trailing blank rows.
func (s *Screen) String() string {
	rows := make([]string, s.Rows)
	for i := range rows {
		rows[i] = s.RowText(i)
	}
	return strings.TrimRight(strings.Join(rows, "\n"), "\n")
}

// reader decodes what vt/src/lib.rs encodes. The two are built together, so
// running out of data is a bug and panics.
type reader struct{ data []byte }

func (r *reader) word() uint32 {
	v := binary.LittleEndian.Uint32(r.data)
	r.data = r.data[4:]
	return v
}

func (r *reader) long() uint64 {
	v := binary.LittleEndian.Uint64(r.data)
	r.data = r.data[8:]
	return v
}

func (r *reader) int() int { return int(r.word()) }

// bytes returns a length-prefixed string, nil for an absent one, without
// copying it.
func (r *reader) bytes() []byte {
	n := r.word()
	if n == none {
		return nil
	}
	v := r.data[:n]
	r.data = r.data[n:]
	return v
}

func (r *reader) string() string { return string(r.bytes()) }

// none stands for an absent value.
const none = 1<<32 - 1
