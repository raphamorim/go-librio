package librio

import (
	"image"
	"math"
)

// ImageProtocol is where an image came from.
type ImageProtocol uint8

const (
	ImageKitty  ImageProtocol = iota // kitty graphics
	ImageInline                      // sixel or iTerm2
)

// ImageLayer is where an image goes relative to the text. Draw images below
// the background, then cell backgrounds, images below the text, the text, and
// images above it.
type ImageLayer uint8

const (
	ImageBelowBackground ImageLayer = iota
	ImageBelowText
	ImageAboveText
)

// ImageID identifies an image in a terminal.
type ImageID struct {
	Protocol ImageProtocol
	ID       uint64
}

// ImagePlacement is an image, or a part of one, on the screen.
type ImagePlacement struct {
	Image ImageID
	// Stamp changes when the image's pixels do, for caching them. It is 0
	// when the pixels are not available.
	Stamp uint64
	Layer ImageLayer
	Z     int
	// X, Y, Width and Height are in pixels from the top left of the grid.
	X, Y, Width, Height float32
	// SrcX0 to SrcY1 are the corners of the part of the image to draw, from
	// 0 to 1.
	SrcX0, SrcY0, SrcX1, SrcY1 float32
}

// Images returns the images in view, in the order to draw them, for cells of
// the given size in pixels. Like [Terminal.Image], it goes with the last
// [Terminal.Screen] or [Terminal.ScreenText] call.
func (t *Terminal) Images(cellWidth, cellHeight float32) ([]ImagePlacement, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	packed, err := t.call(opImages, f32(cellWidth), f32(cellHeight))
	if err != nil {
		return nil, err
	}
	data, _ := t.result(packed)
	r := reader{data}
	float := func() float32 { return math.Float32frombits(r.word()) }
	var images []ImagePlacement
	for len(r.data) > 0 {
		var p ImagePlacement
		p.Image.Protocol = ImageProtocol(r.word())
		p.Layer = ImageLayer(r.word())
		p.Image.ID = r.long()
		p.Stamp = r.long()
		p.Z = int(int32(r.word()))
		p.X, p.Y, p.Width, p.Height = float(), float(), float(), float()
		p.SrcX0, p.SrcY0, p.SrcX1, p.SrcY1 = float(), float(), float(), float()
		images = append(images, p)
	}
	return images, nil
}

// Image returns the pixels of an image, or nil if the terminal no longer has
// it.
func (t *Terminal) Image(id ImageID) (*image.NRGBA, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	packed, err := t.call(opImageRGBA, uint64(id.Protocol), id.ID)
	if err != nil {
		return nil, err
	}
	data, ok := t.result(packed)
	if !ok {
		return nil, nil
	}
	r := reader{data}
	img := image.NewNRGBA(image.Rect(0, 0, r.int(), r.int()))
	copy(img.Pix, r.data)
	return img, nil
}

func f32(v float32) uint64 { return uint64(math.Float32bits(v)) }
