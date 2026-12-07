package librio

// paletteSize is 256 indexed colors, then the named ones.
const paletteSize = 269

// ColorKind is the form of a [Color].
type ColorKind uint8

const (
	ColorNamed   ColorKind = iota // Index is a NamedColor
	ColorIndexed                  // Index is one of the 256 colors
	ColorRGB                      // RGB is the color itself
	ColorNone                     // no color
)

// Color is a color as the program asked for it. [Screen.RGB] says what it
// looks like.
type Color struct {
	Kind  ColorKind
	Index uint16
	RGB   RGB
}

// Named color indexes. 0 to 15 are the ANSI colors: black, red, green, yellow,
// blue, magenta, cyan and white, then the same in bright.
const (
	NamedForeground      = 256
	NamedBackground      = 257
	NamedCursor          = 258
	NamedDimBlack        = 259 // followed by the other seven, dimmed
	NamedLightForeground = 267
	NamedDimForeground   = 268
)

// The default colors.
var (
	Foreground  = Color{Kind: ColorNamed, Index: NamedForeground}
	Background  = Color{Kind: ColorNamed, Index: NamedBackground}
	CursorColor = Color{Kind: ColorNamed, Index: NamedCursor}
)

// RGB is a 24-bit color.
type RGB struct{ R, G, B uint8 }

func unpackRGB(v uint32) RGB { return RGB{uint8(v >> 16), uint8(v >> 8), uint8(v)} }

func unpackColor(v uint32) Color {
	switch {
	case v == none:
		return Color{Kind: ColorNone}
	case v>>24 == uint32(ColorRGB):
		return Color{Kind: ColorRGB, RGB: unpackRGB(v)}
	}
	return Color{Kind: ColorKind(v >> 24), Index: uint16(v)}
}

// Theme is the colors that programs do not choose themselves.
type Theme struct {
	ANSI                           [16]RGB // normal, then bright
	Foreground, Background, Cursor RGB
}

// DefaultTheme returns Rio's default colors.
func DefaultTheme() Theme {
	return Theme{
		ANSI: [16]RGB{
			{0x39, 0x3A, 0x3D}, {0xFF, 0x12, 0x61}, {0x2A, 0xD9, 0x47}, {0xFC, 0xBA, 0x28},
			{0x2D, 0x9A, 0xFF}, {0xDD, 0x30, 0xFF}, {0x17, 0xD5, 0xDF}, {0xE7, 0xE7, 0xE7},
			{0x6B, 0x6B, 0x6B}, {0xC5, 0x55, 0x55}, {0xAA, 0xC4, 0x74}, {0xFE, 0xCA, 0x88},
			{0x82, 0xB8, 0xC8}, {0xC2, 0x8C, 0xB8}, {0x93, 0xD3, 0xC3}, {0xF8, 0xF8, 0xF8},
		},
		Foreground: RGB{0xFF, 0xFF, 0xFF},
		Background: RGB{0x0F, 0x0D, 0x0E},
		Cursor:     RGB{0xF7, 0x12, 0xFF},
	}
}

// RGB resolves a color: first from what the program set with OSC 4, 10, 11 or
// 12, then from the terminal's [Theme]. It returns black for ColorNone.
func (s *Screen) RGB(c Color) RGB {
	switch {
	case c.Kind == ColorRGB:
		return c.RGB
	case c.Kind == ColorNone || c.Index >= paletteSize:
		return RGB{}
	case s.overrides[c.Index] != none:
		return unpackRGB(s.overrides[c.Index])
	}
	return s.theme.rgb(int(c.Index))
}

func (t *Theme) rgb(i int) RGB {
	switch {
	case i < 16:
		return t.ANSI[i]
	case i < 232: // 6x6x6 cube
		steps := [6]uint8{0, 95, 135, 175, 215, 255}
		i -= 16
		return RGB{steps[i/36], steps[i/6%6], steps[i%6]}
	case i < 256: // grays
		v := uint8(8 + (i-232)*10)
		return RGB{v, v, v}
	case i == NamedBackground:
		return t.Background
	case i == NamedCursor:
		return t.Cursor
	case i >= NamedDimBlack && i < NamedLightForeground:
		return t.ANSI[i-NamedDimBlack].dim()
	case i == NamedDimForeground:
		return t.Foreground.dim()
	}
	return t.Foreground
}

func (c RGB) dim() RGB {
	dim := func(v uint8) uint8 { return uint8(int(v) * 2 / 3) }
	return RGB{dim(c.R), dim(c.G), dim(c.B)}
}
