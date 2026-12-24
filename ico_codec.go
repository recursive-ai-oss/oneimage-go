package oneimage

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"io"
)

const icoName = "ico"

func init() {
	RegisterFormat(Format{
		Name:       icoName,
		MIMEType:   "image/x-icon",
		Extensions: []string{".ico", ".cur"},
		Sniff: func(head []byte) bool {
			return bytes.HasPrefix(head, []byte{0, 0, 1, 0}) || bytes.HasPrefix(head, []byte{0, 0, 2, 0})
		},
		Decoder:    icoDecoder{},
		Encoder:    icoEncoder{},
		NewOptions: func() any { return new(ICOOptions) },
	})
}

func icoFormatErr(msg string, args ...any) error { return formatErr(icoName, msg, args...) }

// ICOEntry is one directory entry of an icon or cursor file.
type ICOEntry struct {
	// Width and Height are the directory's sizes (256 where the file stores 0).
	Width, Height int
	// BitCount is the stored bits per pixel (0 when the file leaves it out).
	BitCount int
	// HotspotX and HotspotY are a cursor's hot spot; 0 for icons.
	HotspotX, HotspotY int
	// PNG reports that the entry is a PNG file rather than a bitmap.
	PNG bool
}

// ICOInfo holds the facts an icon file states about itself.
type ICOInfo struct {
	// Cursor reports a cursor (.cur) file rather than an icon.
	Cursor bool
	// Entries lists the directory in file order.
	Entries []ICOEntry
}

// icoDecoder reads ICO and CUR files.
//
// Every directory entry is a frame, in file order, with the size its own header
// states (the directory byte of 0 means 256). The frames of one image therefore
// differ in size, and Image.Bounds is the first entry's; there is no canvas.
// An entry is a bitmap without a file header (its height is doubled: the
// colour bitmap, then a 1-bit AND mask whose set bits are transparent, rows
// padded to 4 bytes) or a PNG file, recognised by its signature and decoded by
// the PNG decoder. The colour under a masked pixel is kept with alpha 0. A
// 32-bit bitmap keeps its own alpha byte and the mask is ignored, unless every
// alpha byte is zero, when the mask decides. Hot spots of cursors are reported in
// Details, a *[ICOInfo], and not applied.
//
// Errors of category ErrFormat: a non-zero reserved field, a type other than 1
// or 2, no entries, a cut directory, an entry whose offset or size lies
// outside the file or is zero, a cut entry header, a damaged entry.
type icoDecoder struct{}

func (icoDecoder) Capabilities() Capabilities { return 0 }

func parseICODir(data []byte, lim Limits) (*ICOInfo, [][2]int, error) {
	if len(data) < 6 {
		return nil, nil, icoFormatErr("data ends inside the header")
	}
	if data[0] != 0 || data[1] != 0 {
		return nil, nil, icoFormatErr("the reserved field is not zero")
	}
	typ := binary.LittleEndian.Uint16(data[2:])
	if typ != 1 && typ != 2 {
		return nil, nil, icoFormatErr("type %d is neither icon (1) nor cursor (2)", typ)
	}
	n := int(binary.LittleEndian.Uint16(data[4:]))
	if n == 0 {
		return nil, nil, icoFormatErr("no entries")
	}
	if n > lim.MaxFrames {
		return nil, nil, &LimitError{Format: icoName, Limit: "frames", Value: int64(n), Max: int64(lim.MaxFrames)}
	}
	if len(data) < 6+16*n {
		return nil, nil, icoFormatErr("data ends inside the directory")
	}
	info := &ICOInfo{Cursor: typ == 2}
	spans := make([][2]int, n)
	for i := 0; i < n; i++ {
		e := data[6+16*i:]
		ent := ICOEntry{Width: int(e[0]), Height: int(e[1])}
		if ent.Width == 0 {
			ent.Width = 256
		}
		if ent.Height == 0 {
			ent.Height = 256
		}
		a, b := int(binary.LittleEndian.Uint16(e[4:])), int(binary.LittleEndian.Uint16(e[6:]))
		if typ == 2 {
			ent.HotspotX, ent.HotspotY = a, b
		} else {
			ent.BitCount = b
		}
		size, off := int64(le32(e[8:])), int64(le32(e[12:]))
		if size == 0 || off+size > int64(len(data)) {
			return nil, nil, icoFormatErr("entry %d lies outside the file", i)
		}
		spans[i] = [2]int{int(off), int(size)}
		ent.PNG = bytes.HasPrefix(data[off:off+size], pngSignature)
		info.Entries = append(info.Entries, ent)
	}
	return info, spans, nil
}

func (icoDecoder) Identify(data []byte, lim Limits) (Info, error) {
	lim = lim.Resolved()
	info, _, err := parseICODir(data, lim)
	if err != nil {
		return Info{}, err
	}
	e := info.Entries[0]
	out := Info{Format: icoName, Width: e.Width, Height: e.Height, NumFrames: len(info.Entries), BitDepth: 8, HasAlpha: true, Details: info}
	for _, en := range info.Entries {
		out.FrameInfo = append(out.FrameInfo, FrameInfo{Width: en.Width, Height: en.Height})
	}
	return out, nil
}

// icoCheckSizes adds up what the entries decode to, from their headers and
// before any is decoded: entries may share their data. Every entry counts
// against MaxTotalPixels, and the first kept against the memory of the frames.
func icoCheckSizes(data []byte, info *ICOInfo, spans [][2]int, kept int, lim Limits) error {
	var total, size int64
	for i, s := range spans {
		entry := data[s[0] : s[0]+s[1]]
		var w, h, bytesPerPixel int64
		if info.Entries[i].PNG {
			// The header chunk comes first and gives the size and depth. A
			// shorter or impossible one is left to the PNG decoder to report.
			if len(entry) <= 24 {
				continue
			}
			w, h = int64(binary.BigEndian.Uint32(entry[16:])), int64(binary.BigEndian.Uint32(entry[20:]))
			if w > hardMaxDimension || h > hardMaxDimension {
				continue
			}
			bytesPerPixel = 4
			if entry[24] == 16 {
				bytesPerPixel = 8
			}
		} else {
			d, err := parseDIB(entry, lim, true)
			if err != nil {
				return fmt.Errorf("entry %d: %w", i, err)
			}
			w, h, bytesPerPixel = int64(d.w), int64(d.h), 4
		}
		total += w * h
		if total > lim.MaxTotalPixels {
			return &LimitError{Format: icoName, Limit: "total pixels", Value: total, Max: lim.MaxTotalPixels}
		}
		size += w * h * bytesPerPixel
		if i > 0 && i < kept {
			if err := lim.checkFramesBytes(icoName, size, len(data)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (icoDecoder) Decode(data []byte, req *DecodeRequest) (*Image, error) {
	lim := req.Limits.Resolved()
	info, spans, err := parseICODir(data, lim)
	if err != nil {
		return nil, err
	}
	img := &Image{Format: icoName, Details: info}
	kept := len(spans)
	if req.FrameLimit > 0 {
		kept = min(kept, req.FrameLimit)
	}
	if err := icoCheckSizes(data, info, spans, kept, lim); err != nil {
		return nil, err
	}
	spans = spans[:kept]
	// Entries may name the same bytes: a PNG picture is decoded once and
	// copied for the others.
	type decoded struct {
		size int
		pm   *Pixmap
	}
	pngs := map[int]decoded{}
	for i, s := range spans {
		if err := req.cancelled(); err != nil {
			return nil, err
		}
		entry := data[s[0] : s[0]+s[1]]
		var fr image.Image
		if info.Entries[i].PNG {
			// A picture that decoded from fewer bytes decodes the same from more.
			if p, ok := pngs[s[0]]; ok && s[1] >= p.size {
				fr = p.pm.Clone()
			} else {
				// The entry's own metadata is not kept, so it is not decompressed.
				sub, err := decodePNG(entry, &DecodeRequest{Limits: lim, FrameLimit: 1}, pngParseOpts{light: true})
				if err != nil {
					return nil, fmt.Errorf("entry %d: %w", i, err)
				}
				fr = sub.Frames[0].Image
				if pm, ok := fr.(*Pixmap); ok {
					pngs[s[0]] = decoded{s[1], pm}
				}
			}
		} else {
			d, err := parseDIB(entry, lim, true)
			if err != nil {
				return nil, fmt.Errorf("entry %d: %w", i, err)
			}
			res, err := decodeDIB(entry, d, -1, lim, true, false)
			if err != nil {
				return nil, fmt.Errorf("entry %d: %w", i, err)
			}
			fr = res.img
		}
		img.Frames = append(img.Frames, Frame{Image: fr})
	}
	return img, nil
}

// ICOOptions configures the ICO encoder. The zero value is the default.
type ICOOptions struct {
	// PNGThreshold is the size from which an entry is stored as a PNG instead
	// of a bitmap: an entry whose larger side is at least this. 0 means 256,
	// so only 256-pixel entries are PNGs.
	PNGThreshold int
}

// icoEncoder writes ICO.
//
// Each frame becomes one entry, in order; frames may differ in size but each side
// is 1 to 256 pixels, and there are at most 65535 frames. Delays and the loop
// count are ignored. Entries are 32 bits per pixel with straight alpha: a
// bitmap entry (BGRA, bottom-up, followed by an AND mask whose bits are set
// where alpha is 0) or, from ICOOptions.PNGThreshold, a PNG file. Output
// depends only on the image and options.
type icoEncoder struct{}

// EncodeICO writes img as an icon file; each frame of an *Image becomes an
// entry. opts may be nil for the defaults. It is Encode with the "ico" format.
func EncodeICO(w io.Writer, img image.Image, opts *ICOOptions) error {
	if img == nil {
		return fmt.Errorf("%w: no image to encode", ErrOperation)
	}
	return Encode(w, img, icoName, opts)
}

func (icoEncoder) Encode(w io.Writer, img *Image, opts any, _ *EncodeRequest) error {
	var o ICOOptions
	switch v := opts.(type) {
	case nil:
	case *ICOOptions:
		if v != nil {
			o = *v
		}
	case ICOOptions:
		o = v
	default:
		return errOptions(icoName, opts)
	}
	if o.PNGThreshold < 0 {
		return fmt.Errorf("%w: ICO PNGThreshold %d is negative", ErrOperation, o.PNGThreshold)
	}
	if o.PNGThreshold == 0 {
		o.PNGThreshold = 256
	}
	n := len(img.Frames)
	if n == 0 || n > 65535 {
		return fmt.Errorf("%w: an icon holds 1 to 65535 frames, not %d", ErrOperation, n)
	}
	var entries [][]byte
	var dims [][2]int
	for i, f := range img.Frames {
		if f.Image == nil {
			return fmt.Errorf("%w: frame %d has no pixels", ErrOperation, i)
		}
		pix, fw, fh, err := straightRGBA(f.Image)
		if err != nil {
			return err
		}
		if fw < 1 || fh < 1 || fw > 256 || fh > 256 {
			return fmt.Errorf("%w: icon entries are 1 to 256 pixels on a side, not %dx%d", ErrOperation, fw, fh)
		}
		var e []byte
		if max(fw, fh) >= o.PNGThreshold {
			pm := &Pixmap{Rect: image.Rect(0, 0, fw, fh), Format: NRGBA8, Stride: 4 * fw, Pix8: pix}
			var buf bytes.Buffer
			if err := (pngEncoder{}).Encode(&buf, NewImage(pm), nil, nil); err != nil {
				return err
			}
			e = buf.Bytes()
		} else {
			e = icoDIB(pix, fw, fh)
		}
		entries = append(entries, e)
		dims = append(dims, [2]int{fw, fh})
	}
	b := []byte{0, 0, 1, 0, byte(n), byte(n >> 8)}
	off := 6 + 16*n
	for i, e := range entries {
		b = append(b, byte(dims[i][0]), byte(dims[i][1]), 0, 0) // 256 stores as 0
		b = binary.LittleEndian.AppendUint16(b, 1)
		b = binary.LittleEndian.AppendUint16(b, 32)
		b = binary.LittleEndian.AppendUint32(b, uint32(len(e)))
		b = binary.LittleEndian.AppendUint32(b, uint32(off))
		off += len(e)
	}
	for _, e := range entries {
		b = append(b, e...)
	}
	_, err := w.Write(b)
	return err
}

// icoDIB is the bitmap form of an entry: info header, BGRA rows bottom-up, AND mask.
func icoDIB(pix []uint8, w, h int) []byte {
	maskStride := (w + 31) / 32 * 4
	size := 40 + 4*w*h + maskStride*h
	b := make([]byte, 0, size)
	b = binary.LittleEndian.AppendUint32(b, 40)
	b = binary.LittleEndian.AppendUint32(b, uint32(w))
	b = binary.LittleEndian.AppendUint32(b, uint32(2*h))
	b = binary.LittleEndian.AppendUint16(b, 1)
	b = binary.LittleEndian.AppendUint16(b, 32)
	b = binary.LittleEndian.AppendUint32(b, bmpRGB)
	b = binary.LittleEndian.AppendUint32(b, uint32(4*w*h+maskStride*h))
	b = append(b, make([]byte, 16)...)
	for y := h - 1; y >= 0; y-- {
		row := pix[4*w*y:]
		for x := 0; x < w; x++ {
			b = append(b, row[4*x+2], row[4*x+1], row[4*x], row[4*x+3])
		}
	}
	for y := h - 1; y >= 0; y-- {
		row := pix[4*w*y:]
		mask := make([]byte, maskStride)
		for x := 0; x < w; x++ {
			if row[4*x+3] == 0 {
				mask[x/8] |= 0x80 >> uint(x&7)
			}
		}
		b = append(b, mask...)
	}
	return b
}
