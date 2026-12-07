//go:build librio_shim

package shim

/*
#include "rio_go.h"
*/
import "C"

import (
	"strings"
	"unsafe"
)

// ColorKind says how a program chose a color.
type ColorKind uint8

// Color kinds, as the native RIO_GO_COLOR_*.
const (
	ColorNamed   ColorKind = C.RIO_GO_COLOR_NAMED   // a named color, such as the default foreground
	ColorIndexed ColorKind = C.RIO_GO_COLOR_INDEXED // an index into the 256-color palette
	ColorRGB     ColorKind = C.RIO_GO_COLOR_RGB     // a direct RGB color
	ColorNone    ColorKind = C.RIO_GO_COLOR_NONE    // no color; R, G and B are 0
)

// Color is a cell color. R, G and B are resolved with Rio's default
// palette and the colors the program set (OSC 4, 10, 11), so a renderer
// can use them directly.
type Color struct {
	Kind ColorKind
	// Value is the named-color id for ColorNamed and the palette index
	// for ColorIndexed.
	Value   uint16
	R, G, B uint8
}

// StyleFlags are the SGR styles of a cell.
type StyleFlags uint16

// Styles, as the native RIO_GO_STYLE_*. At most one underline style and at
// most one blink style is set.
const (
	StyleInverse         StyleFlags = C.RIO_GO_STYLE_INVERSE // swap Fg and Bg when drawing
	StyleBold            StyleFlags = C.RIO_GO_STYLE_BOLD
	StyleItalic          StyleFlags = C.RIO_GO_STYLE_ITALIC
	StyleDim             StyleFlags = C.RIO_GO_STYLE_DIM
	StyleHidden          StyleFlags = C.RIO_GO_STYLE_HIDDEN
	StyleStrikeout       StyleFlags = C.RIO_GO_STYLE_STRIKEOUT
	StyleUnderline       StyleFlags = C.RIO_GO_STYLE_UNDERLINE
	StyleDoubleUnderline StyleFlags = C.RIO_GO_STYLE_DOUBLE_UNDERLINE
	StyleUndercurl       StyleFlags = C.RIO_GO_STYLE_UNDERCURL
	StyleDottedUnderline StyleFlags = C.RIO_GO_STYLE_DOTTED_UNDERLINE
	StyleDashedUnderline StyleFlags = C.RIO_GO_STYLE_DASHED_UNDERLINE
	StyleSlowBlink       StyleFlags = C.RIO_GO_STYLE_SLOW_BLINK
	StyleRapidBlink      StyleFlags = C.RIO_GO_STYLE_RAPID_BLINK
)

// CellWidth says which part of a character a cell holds.
type CellWidth uint8

// Cell widths, as the native RIO_GO_CELL_WIDTH_*.
const (
	// WidthNarrow is a cell with a character of one column.
	WidthNarrow CellWidth = C.RIO_GO_CELL_WIDTH_NARROW
	// WidthWide is the first cell of a character of two columns.
	WidthWide CellWidth = C.RIO_GO_CELL_WIDTH_WIDE
	// WidthSpacer is the second cell of a wide character. Draw nothing
	// in it; its Text is empty.
	WidthSpacer CellWidth = C.RIO_GO_CELL_WIDTH_SPACER
	// WidthLeadingSpacer is a blank last column, left when a wide
	// character did not fit and wrapped to the next row.
	WidthLeadingSpacer CellWidth = C.RIO_GO_CELL_WIDTH_LEADING_SPACER
)

// CellFlags are markers on a cell.
type CellFlags uint8

// Cell flags, as the native RIO_GO_CELL_FLAG_*.
const (
	// FlagWrapline is set on the last cell of a row that continues on
	// the next row (a soft wrap).
	FlagWrapline CellFlags = C.RIO_GO_CELL_FLAG_WRAPLINE
	// FlagCluster is set when Text has more than one code point, such
	// as a base character with combining marks.
	FlagCluster CellFlags = C.RIO_GO_CELL_FLAG_CLUSTER
	// FlagUnderlineColor is set when the cell has an SGR 58 underline
	// color in Underline.
	FlagUnderlineColor CellFlags = C.RIO_GO_CELL_FLAG_UNDERLINE_COLOR
	// FlagHyperlink is set when the cell is part of an OSC 8 link; see
	// Frame.LinkAt.
	FlagHyperlink CellFlags = C.RIO_GO_CELL_FLAG_HYPERLINK
)

// Cell is one cell of a Frame.
type Cell struct {
	// Text is the character in the cell, with its combining marks or
	// grapheme cluster. A blank cell holds " ", and a WidthSpacer cell
	// holds "".
	Text  string
	Width CellWidth
	Flags CellFlags
	// Fg and Bg are given before StyleInverse: swap them when drawing a
	// cell with that style.
	Fg, Bg Color
	// Underline is the SGR 58 underline color, with Kind ColorNone when
	// the program set none: then draw the underline in the text color.
	Underline Color
	Style     StyleFlags
}

// CursorShape is the shape of the cursor.
type CursorShape uint8

// Cursor shapes, as the native RIO_GO_CURSOR_*.
const (
	CursorBlock     CursorShape = C.RIO_GO_CURSOR_BLOCK
	CursorUnderline CursorShape = C.RIO_GO_CURSOR_UNDERLINE
	CursorBeam      CursorShape = C.RIO_GO_CURSOR_BEAM
	// CursorHidden is the shape when the program hid the cursor or the
	// view is scrolled into the scrollback.
	CursorHidden CursorShape = C.RIO_GO_CURSOR_HIDDEN
)

// Cursor is the cursor of a Frame, in screen cells.
type Cursor struct {
	Row, Col int
	Shape    CursorShape
	// Visible is false when Shape is CursorHidden.
	Visible bool
}

// Selection is the selected area of a Frame, in viewport cells, with an
// inclusive end.
type Selection struct {
	StartRow, StartCol int
	EndRow, EndCol     int
	// Block is true for a rectangular selection.
	Block bool
}

// Frame is a copy of the visible screen. Go owns it: it does not change
// when the terminal changes, and it stays valid after Close.
type Frame struct {
	Columns, Rows int
	Cursor        Cursor
	// Selection is nil when nothing is selected.
	Selection *Selection
	// DisplayOffset is how many lines the view is scrolled up into the
	// scrollback; 0 shows the bottom.
	DisplayOffset int
	// AltScreen is true when the program uses the alternate screen.
	AltScreen bool
	// DirtyRows are the rows that changed since the previous snapshot,
	// in order. The first snapshot has every row.
	DirtyRows []int
	// Cells holds Rows*Columns cells, row by row.
	Cells []Cell

	links map[int]string
}

// Cell returns the cell at row and col, or a zero Cell when they are out
// of range.
func (f *Frame) Cell(row, col int) Cell {
	if row < 0 || row >= f.Rows || col < 0 || col >= f.Columns {
		return Cell{}
	}
	return f.Cells[row*f.Columns+col]
}

// LineText returns the text of a row without its trailing spaces, or ""
// when row is out of range.
func (f *Frame) LineText(row int) string {
	if row < 0 || row >= f.Rows {
		return ""
	}
	var b strings.Builder
	for _, c := range f.Cells[row*f.Columns : (row+1)*f.Columns] {
		b.WriteString(c.Text)
	}
	return strings.TrimRight(b.String(), " ")
}

// LinkAt returns the OSC 8 link URI of the cell at row and col, or ""
// when it has none.
func (f *Frame) LinkAt(row, col int) string {
	if row < 0 || row >= f.Rows || col < 0 || col >= f.Columns {
		return ""
	}
	return f.links[row*f.Columns+col]
}

var asciiText [128]string

func init() {
	for i := range asciiText {
		asciiText[i] = string(rune(i))
	}
}

func goColor(c C.rio_go_color) Color {
	return Color{Kind: ColorKind(c.kind), Value: uint16(c.value), R: uint8(c.r), G: uint8(c.g), B: uint8(c.b)}
}

// Snapshot copies the visible screen into a new Frame. It shows the
// program output written so far, except during a synchronized update
// (see SyncTimeout).
func (t *Terminal) Snapshot() (*Frame, error) {
	n, err := t.lock()
	if err != nil {
		return nil, err
	}
	defer t.mu.Unlock()
	var info C.rio_go_frame
	C.rio_go_update(n, &info)

	rows, cols := int(info.rows), int(info.columns)
	f := &Frame{Columns: cols, Rows: rows, Cells: make([]Cell, rows*cols)}
	row := make([]C.rio_go_cell, cols)
	for r := range rows {
		clear(row)
		C.rio_go_row_cells(n, C.uint16_t(r), unsafe.SliceData(row), C.size_t(cols))
		for c := range cols {
			src := &row[c]
			cell := &f.Cells[r*cols+c]
			cell.Width = CellWidth(src.width)
			cell.Flags = CellFlags(src.flags)
			cell.Fg = goColor(src.fg)
			cell.Bg = goColor(src.bg)
			cell.Underline = goColor(src.underline)
			cell.Style = StyleFlags(src.style)
			switch {
			case cell.Width == WidthSpacer:
			case cell.Flags&FlagCluster != 0:
				cell.Text, _ = takeString(C.rio_go_cell_text(n, C.uint16_t(r), C.uint16_t(c)))
			case src.codepoint < 128:
				cell.Text = asciiText[src.codepoint]
			default:
				cell.Text = string(rune(src.codepoint))
			}
			if cell.Flags&FlagHyperlink != 0 {
				if uri, ok := takeString(C.rio_go_link_at(n, C.uint16_t(r), C.uint16_t(c))); ok {
					if f.links == nil {
						f.links = make(map[int]string)
					}
					f.links[r*cols+c] = uri
				}
			}
		}
		if C.rio_go_row_dirty(n, C.uint16_t(r)) {
			f.DirtyRows = append(f.DirtyRows, r)
		}
	}
	C.rio_go_reset_dirty(n)

	shape := CursorShape(info.cursor_shape)
	f.Cursor = Cursor{Row: int(info.cursor_row), Col: int(info.cursor_col), Shape: shape, Visible: shape != CursorHidden}
	if info.has_selection {
		f.Selection = &Selection{
			StartRow: int(info.selection_start_row), StartCol: int(info.selection_start_col),
			EndRow: int(info.selection_end_row), EndCol: int(info.selection_end_col),
			Block: bool(info.selection_block),
		}
	}
	f.DisplayOffset = int(info.display_offset)
	f.AltScreen = bool(info.alt_screen)
	return f, nil
}
