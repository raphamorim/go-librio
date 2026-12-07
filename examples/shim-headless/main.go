//go:build librio_shim

// Command headless feeds program output to a terminal with no program
// and no PTY, then prints the screen and the style of one cell.
package main

import (
	"fmt"
	"log"

	"github.com/raphamorim/go-librio/shim"
)

func main() {
	term, err := shim.New(shim.Options{Columns: 40, Rows: 6, Scrollback: 100})
	if err != nil {
		log.Fatal(err)
	}
	defer term.Close()

	// What a program would print: text, SGR styles, an OSC 8 link, and a
	// title change. The escape sequence after "Hello, " is split across
	// two writes on purpose; the parser keeps its state.
	fmt.Fprint(term, "Hello, \x1b[1;38;2;255;128;0")
	fmt.Fprint(term, "mRio\x1b[0m!\r\n")
	fmt.Fprint(term, "wide: 一二三, combined: e\u0301\r\n")
	fmt.Fprint(term, "\x1b]8;;https://rioterm.com\x1b\\a link\x1b]8;;\x1b\\\r\n")
	fmt.Fprint(term, "\x1b]2;headless demo\x07")

	frame, err := term.Snapshot()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("screen %dx%d, cursor at row %d col %d\n", frame.Columns, frame.Rows, frame.Cursor.Row, frame.Cursor.Col)
	for row := range frame.Rows {
		fmt.Printf("%d |%s\n", row, frame.LineText(row))
	}

	cell := frame.Cell(0, 7)
	fmt.Printf("cell (0,7): %q bold=%v fg=#%02x%02x%02x\n", cell.Text, cell.Style&shim.StyleBold != 0, cell.Fg.R, cell.Fg.G, cell.Fg.B)
	fmt.Printf("link at (2,0): %s\n", frame.LinkAt(2, 0))
	for _, event := range term.Events() {
		fmt.Printf("event: %#v\n", event)
	}
}
