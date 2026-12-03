package oneimage

import (
	"bytes"
	"image"
)

const gifName = "gif"

func init() {
	RegisterFormat(Format{
		Name:       gifName,
		MIMEType:   "image/gif",
		Extensions: []string{".gif"},
		Sniff: func(head []byte) bool {
			return bytes.HasPrefix(head, []byte("GIF87a")) || bytes.HasPrefix(head, []byte("GIF89a"))
		},
		Decoder:    gifDecoder{},
		Encoder:    gifEncoder{},
		NewOptions: func() any { return new(GIFOptions) },
	})
}

func gifFormatErr(msg string, args ...any) error { return formatErr(gifName, msg, args...) }

// GIFDisposal says what happens to a frame's rectangle before the next frame is
// drawn (GIF89a section 23).
type GIFDisposal uint8

// Disposal methods. Values 4 to 7 are reserved by the specification; decoders
// treat them as [GIFDisposalNone].
const (
	// GIFDisposalNone (0) and GIFDisposalKeep (1): leave the frame in place.
	GIFDisposalNone GIFDisposal = iota
	GIFDisposalKeep
	// GIFDisposalBackground clears the frame's rectangle to transparent.
	GIFDisposalBackground
	// GIFDisposalPrevious restores the canvas as it was before the frame.
	GIFDisposalPrevious
)

// GIFFrameInfo is what a GIF file states about one frame.
type GIFFrameInfo struct {
	// Bounds is the frame's rectangle on the screen as stored, which may extend
	// past it; decoding clips it.
	Bounds image.Rectangle
	// Interlaced reports the four-pass row order.
	Interlaced bool
	// LocalPalette reports a colour table of the frame's own.
	LocalPalette bool
	// Disposal is the frame's disposal method.
	Disposal GIFDisposal
	// TransparentIndex is the palette index that is not drawn, or -1.
	TransparentIndex int
}

// GIFInfo holds the facts a GIF file states about itself. Decoding fills it in
// [Image.Details] and [Info.Details]. The background colour index is reported
// and never painted: like browsers, the decoder starts from a transparent
// screen and clears to transparent.
type GIFInfo struct {
	// Version is "87a" or "89a".
	Version string
	// ScreenWidth and ScreenHeight are the logical screen as stored; both are
	// 0 when the file leaves it to the frames (the canvas is then their bounding
	// box).
	ScreenWidth, ScreenHeight int
	// BackgroundIndex is the stored background colour index.
	BackgroundIndex int
	// GlobalPalette reports a global colour table.
	GlobalPalette bool
	// Frames describes each frame in file order.
	Frames []GIFFrameInfo
}
