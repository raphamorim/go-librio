//go:build ghostty_cgo

package bench

import (
	"testing"

	"go.mitchellh.com/libghostty"
)

// go.mitchellh.com/libghostty: Ghostty as a native library, through cgo. It has
// a build tag because the library must be built separately.
func init() {
	engines = append(engines, engine{"ghostty-cgo", newGhosttyCgo})
}

type ghosttyCgoTerm struct {
	*libghostty.Terminal
	formatter *libghostty.Formatter
}

func newGhosttyCgo(tb testing.TB) emulator {
	term, err := libghostty.NewTerminal(
		libghostty.WithSize(cols, rows),
		libghostty.WithMaxScrollbackLines(scrollback),
	)
	if err != nil {
		tb.Fatal(err)
	}
	formatter, err := libghostty.NewFormatter(term,
		libghostty.WithFormatterFormat(libghostty.FormatterFormatPlain),
		libghostty.WithFormatterTrim(true),
	)
	if err != nil {
		tb.Fatal(err)
	}
	return ghosttyCgoTerm{term, formatter}
}

// By default the formatter includes the scrollback, so select the screen. The
// selection is only valid until the terminal changes.
func (t ghosttyCgoTerm) screen() string {
	start, err := t.GridRef(libghostty.Point{Tag: libghostty.PointTagActive})
	if err != nil {
		panic(err)
	}
	end, err := t.GridRef(libghostty.Point{Tag: libghostty.PointTagActive, X: cols - 1, Y: rows - 1})
	if err != nil {
		panic(err)
	}
	if err := t.formatter.SetSelection(&libghostty.Selection{Start: *start, End: *end}); err != nil {
		panic(err)
	}
	s, err := t.formatter.FormatString()
	if err != nil {
		panic(err)
	}
	return s
}

func (t ghosttyCgoTerm) close() {
	t.formatter.Close()
	t.Close()
}
