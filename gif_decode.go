package oneimage

import (
	"bytes"
	"errors"
	"image"
	"time"

	"recursiveai.org/go/oneimage/internal/lzw"
)

// gifDecoder reads GIF87a and GIF89a.
//
// Every frame is returned as a full-canvas NRGBA picture: the
// screen after the frame was drawn, following the frames before it and their
// disposal methods. The screen starts fully transparent, and "restore to
// background" clears to transparent too, whatever the background colour index
// says; that is what browsers do. A frame draws only the pixels that are not
// its transparent index. A rectangle that leaves the screen is clipped (one
// wholly outside draws nothing). A screen of zero width or height means the
// bounding box of the frames.
//
// Delay is the stored hundredths of a second times ten milliseconds.
// Image.LoopCount is the number of plays in all (0 for forever): a NETSCAPE2.0
// or ANIMEXTS1.0 count of N means N repeats after the first play, so N+1
// plays and 0 forever; no extension is one play; a one-frame image has 0.
// Image.Metadata carries an XMP packet ("XMP DataXMP" extension) and an ICC
// profile ("ICCRGBG1012" extension); comment, plain-text and unknown extensions
// are skipped. Details is a *[GIFInfo].
//
// Damaged data is an error of category ErrFormat: a bad signature, a cut header,
// colour table or block, an unknown block introducer, no image at all, an LZW
// code that names an entry that does not exist, and image data that ends before
// its frame is full. A missing trailer, and bytes after it, are accepted. A
// pixel index past its colour table is opaque black. A frame with no colour
// table at all is an error.
//
// Image data may not expand beyond Limits.MaxExpansionRatio (plus a small
// allowance) times its compressed size.
//
// KeepIndexed is ignored: composited frames can hold more than 256 colours.
type gifDecoder struct{}

func (gifDecoder) Capabilities() Capabilities { return 0 }

func (gifDecoder) Identify(data []byte, lim Limits) (Info, error) {
	lim = lim.Resolved()
	f, err := parseGIF(data, lim)
	if err != nil {
		return Info{}, err
	}
	cw, ch := f.canvas()
	if err := lim.CheckFrame(gifName, cw, ch); err != nil {
		return Info{}, err
	}
	info := Info{
		Format:    gifName,
		Width:     cw,
		Height:    ch,
		NumFrames: len(f.frames),
		LoopCount: f.loopCount(),
		BitDepth:  8,
		HasAlpha:  f.hasAlpha(cw, ch),
		HasICC:    len(f.meta.ICC) > 0,
		HasXMP:    len(f.meta.XMP) > 0,
		Metadata:  f.meta,
	}
	for _, fr := range f.frames {
		info.FrameInfo = append(info.FrameInfo, FrameInfo{Width: cw, Height: ch, Delay: time.Duration(fr.delayCS) * 10 * time.Millisecond})
	}
	info.Details = f.info()
	return info, nil
}

// gifFrameRec is one frame as found in the file.
type gifFrameRec struct {
	info       GIFFrameInfo
	delayCS    int
	palette    []byte // 3 bytes per entry; nil without a local table
	minCode    int
	dataStart  int // offset of the first data sub-block's length byte
	dataLength int // payload bytes over all sub-blocks
}

type gifFile struct {
	version    string
	sw, sh, bg int
	global     []byte
	frames     []gifFrameRec
	plays      int // plays from a loop extension; -1 without one
	meta       Metadata
}

func (f *gifFile) canvas() (w, h int) {
	if f.sw > 0 && f.sh > 0 {
		return f.sw, f.sh
	}
	for _, fr := range f.frames {
		w = max(w, fr.info.Bounds.Max.X)
		h = max(h, fr.info.Bounds.Max.Y)
	}
	return
}

func (f *gifFile) loopCount() int {
	if len(f.frames) <= 1 {
		return 0
	}
	if f.plays < 0 {
		return 1
	}
	return f.plays
}

func (f *gifFile) hasAlpha(cw, ch int) bool {
	for i, fr := range f.frames {
		if fr.info.TransparentIndex >= 0 {
			return true
		}
		if i == 0 && fr.info.Bounds != image.Rect(0, 0, cw, ch) {
			return true
		}
	}
	return false
}

func (f *gifFile) info() *GIFInfo {
	gi := &GIFInfo{Version: f.version, ScreenWidth: f.sw, ScreenHeight: f.sh, BackgroundIndex: f.bg, GlobalPalette: f.global != nil}
	gi.Frames = make([]GIFFrameInfo, len(f.frames))
	for i, fr := range f.frames {
		gi.Frames[i] = fr.info
	}
	return gi
}

func le16(b []byte) int { return int(b[0]) | int(b[1])<<8 }

// gifWalk follows data sub-blocks from pos (the first length byte) to their
// terminator and returns the offset after it and the payload size.
func gifWalk(data []byte, pos int) (end, payload int, err error) {
	for {
		if pos >= len(data) {
			return 0, 0, gifFormatErr("data ends inside a block")
		}
		n := int(data[pos])
		pos++
		if n == 0 {
			return pos, payload, nil
		}
		if pos+n > len(data) {
			return 0, 0, gifFormatErr("data ends inside a block")
		}
		payload += n
		pos += n
	}
}

// gifJoin appends the payload of the sub-blocks starting at pos.
func gifJoin(dst, data []byte, pos int) []byte {
	for pos < len(data) {
		n := int(data[pos])
		pos++
		if n == 0 || pos+n > len(data) {
			break
		}
		dst = append(dst, data[pos:pos+n]...)
		pos += n
	}
	return dst
}

// The XMP extension ends in a 258-byte "magic trailer" that makes the packet
// parse as data sub-blocks whatever its bytes are: 0x01, 0xFF down to 0x00, and
// the block terminator.
func gifHasXMPTrailer(b []byte) bool {
	if len(b) < 258 {
		return false
	}
	t := b[len(b)-258:]
	if t[0] != 1 || t[257] != 0 {
		return false
	}
	for i := 1; i <= 256; i++ {
		if int(t[i]) != 256-i {
			return false
		}
	}
	return true
}

func parseGIF(data []byte, lim Limits) (*gifFile, error) {
	if len(data) < 6 || (!bytes.HasPrefix(data, []byte("GIF87a")) && !bytes.HasPrefix(data, []byte("GIF89a"))) {
		return nil, gifFormatErr("bad signature")
	}
	if len(data) < 13 {
		return nil, gifFormatErr("data ends inside the screen descriptor")
	}
	f := &gifFile{version: string(data[3:6]), plays: -1}
	f.sw, f.sh = le16(data[6:]), le16(data[8:])
	flags := data[10]
	f.bg = int(data[11])
	pos := 13
	if flags&0x80 != 0 {
		n := 3 << (flags&7 + 1)
		if pos+n > len(data) {
			return nil, gifFormatErr("data ends inside the global colour table")
		}
		f.global = data[pos : pos+n]
		pos += n
	}
	type gce struct {
		set        bool
		disposal   GIFDisposal
		trans, dly int
	}
	var pend gce
	var metaBytes int64
	for pos < len(data) {
		intro := data[pos]
		pos++
		switch intro {
		case 0x3B: // trailer: whatever follows is ignored
			pos = len(data)
		case 0x21:
			if pos+1 >= len(data) {
				return nil, gifFormatErr("data ends inside an extension")
			}
			label := data[pos]
			pos++
			end, payload, err := gifWalk(data, pos)
			if err != nil {
				return nil, err
			}
			first := int(data[pos])
			switch {
			case label == 0xF9 && first >= 4:
				b := data[pos+1 : pos+1+first]
				pend = gce{set: true, disposal: GIFDisposal(b[0] >> 2 & 7), trans: -1, dly: le16(b[1:])}
				if pend.disposal > GIFDisposalPrevious {
					pend.disposal = GIFDisposalNone
				}
				if b[0]&1 != 0 {
					pend.trans = int(b[3])
				}
			case label == 0xFF && first == 11:
				id := string(data[pos+1 : pos+12])
				body := pos + 1 + first
				switch id {
				case "NETSCAPE2.0", "ANIMEXTS1.0":
					if body+4 <= len(data) && data[body] >= 3 && data[body+1] == 1 && f.plays < 0 {
						if n := le16(data[body+2:]); n == 0 {
							f.plays = 0
						} else {
							f.plays = n + 1
						}
					}
				case "XMP DataXMP":
					metaBytes += int64(end - body)
					if metaBytes > lim.MaxMetadataBytes {
						return nil, &LimitError{Format: gifName, Limit: "metadata bytes", Max: lim.MaxMetadataBytes}
					}
					if f.meta.XMP == nil {
						if raw := data[body:end]; gifHasXMPTrailer(raw) {
							f.meta.XMP = append([]byte(nil), raw[:len(raw)-258]...)
						} else {
							f.meta.XMP = gifJoin(nil, data, body)
						}
					}
				case "ICCRGBG1012":
					metaBytes += int64(payload)
					if metaBytes > lim.MaxMetadataBytes {
						return nil, &LimitError{Format: gifName, Limit: "metadata bytes", Max: lim.MaxMetadataBytes}
					}
					if f.meta.ICC == nil {
						f.meta.ICC = gifJoin(nil, data, body)
					}
				}
			}
			pos = end
		case 0x2C:
			if pos+9 > len(data) {
				return nil, gifFormatErr("data ends inside an image descriptor")
			}
			var fr gifFrameRec
			l, t, w, h := le16(data[pos:]), le16(data[pos+2:]), le16(data[pos+4:]), le16(data[pos+6:])
			iflags := data[pos+8]
			pos += 9
			if w == 0 || h == 0 {
				return nil, gifFormatErr("frame %d is empty", len(f.frames))
			}
			fr.info = GIFFrameInfo{Bounds: image.Rect(l, t, l+w, t+h), Interlaced: iflags&0x40 != 0, TransparentIndex: -1}
			if iflags&0x80 != 0 {
				n := 3 << (iflags&7 + 1)
				if pos+n > len(data) {
					return nil, gifFormatErr("data ends inside a local colour table")
				}
				fr.palette = data[pos : pos+n]
				fr.info.LocalPalette = true
				pos += n
			}
			if pos >= len(data) {
				return nil, gifFormatErr("data ends before the image data")
			}
			fr.minCode = int(data[pos])
			pos++
			if fr.minCode < 2 || fr.minCode > 8 {
				return nil, gifFormatErr("LZW minimum code size %d is outside 2 to 8", fr.minCode)
			}
			end, payload, err := gifWalk(data, pos)
			if err != nil {
				return nil, err
			}
			fr.dataStart, fr.dataLength = pos, payload
			pos = end
			if pend.set {
				fr.info.Disposal, fr.info.TransparentIndex, fr.delayCS = pend.disposal, pend.trans, pend.dly
			}
			pend = gce{}
			if len(f.frames) >= lim.MaxFrames {
				return nil, &LimitError{Format: gifName, Limit: "frames", Value: int64(len(f.frames) + 1), Max: int64(lim.MaxFrames)}
			}
			f.frames = append(f.frames, fr)
		default:
			return nil, gifFormatErr("unknown block introducer 0x%02x", intro)
		}
	}
	if len(f.frames) == 0 {
		return nil, gifFormatErr("no image data")
	}
	return f, nil
}

func (gifDecoder) Decode(data []byte, req *DecodeRequest) (*Image, error) {
	lim := req.Limits.Resolved()
	par := workersFor(req.Parallelism)
	f, err := parseGIF(data, lim)
	if err != nil {
		return nil, err
	}
	cw, ch := f.canvas()
	if err := lim.CheckFrame(gifName, cw, ch); err != nil {
		return nil, err
	}
	if err := lim.CheckTotal(gifName, len(f.frames), cw, ch); err != nil {
		return nil, err
	}
	if err := lim.CheckFrameBytes(gifName, cw, ch, 4); err != nil {
		return nil, err
	}
	kept := len(f.frames)
	if req.FrameLimit > 0 {
		kept = min(kept, req.FrameLimit)
	}
	if err := lim.checkFramesBytes(gifName, int64(kept)*int64(cw)*int64(ch)*4, len(data)); err != nil {
		return nil, err
	}
	img := &Image{Format: gifName, LoopCount: f.loopCount(), Metadata: f.meta, Details: f.info()}
	canvas := make([]uint8, cw*ch*4)
	screen := image.Rect(0, 0, cw, ch)
	var saved []byte
	var prevRect image.Rectangle
	var prevDisposal GIFDisposal
	// Frames decompress independently of one another, so the checks and the
	// LZW decoding of every frame run first (the decoding side by side) and
	// the frames are then drawn in order. Errors are reported for the
	// earliest frame that has one, as when the frames were handled one by one.
	nf := len(f.frames)
	if req.FrameLimit > 0 && req.FrameLimit < nf {
		nf = req.FrameLimit
	}
	type gifFrameData struct {
		idx      []byte
		pal      []byte
		checkErr error
		lzwErr   error
	}
	// Batches bound how many decoded frames wait to be drawn.
	batch := max(4, 4*par)
	for base := 0; base < nf; base += batch {
		end := min(base+batch, nf)
		fd := make([]gifFrameData, end-base)
		var pending int64
		for i := base; i < end; i++ {
			fr := &f.frames[i]
			b := fr.info.Bounds
			fw, fh := b.Dx(), b.Dy()
			// LZW cannot expand by more than 4094 bytes per 12-bit code, so a frame
			// larger than that is damaged whatever the limits are.
			if int64(fw)*int64(fh) > int64(fr.dataLength)*4096+4096 {
				fd[i-base].checkErr = gifFormatErr("frame %d: image data ends before the frame is full", i)
				break
			}
			if err := lim.CheckFrame(gifName, fw, fh); err != nil {
				fd[i-base].checkErr = err
				break
			}
			pixels := fw * fh
			// A frame cannot hold more pixels than its data can plausibly expand to.
			if float64(pixels) > lim.MaxExpansionRatio*float64(fr.dataLength)+4096 {
				fd[i-base].checkErr = &LimitError{Format: gifName, Limit: "expansion ratio", Value: int64(pixels), Max: int64(lim.MaxExpansionRatio * float64(fr.dataLength))}
				break
			}
			pal := f.global
			if fr.palette != nil {
				pal = fr.palette
			}
			if pal == nil {
				fd[i-base].checkErr = gifFormatErr("frame %d has no colour table", i)
				break
			}
			fd[i-base].pal = pal
			pending += int64(pixels)
		}
		parallelRows(par, end-base, pending, func(lo, hi int) {
			var lz lzw.Decoder
			var packed []byte
			for i := lo; i < hi; i++ {
				if fd[i].checkErr != nil || fd[i].pal == nil {
					return
				}
				fr := &f.frames[base+i]
				pixels := fr.info.Bounds.Dx() * fr.info.Bounds.Dy()
				idx := make([]byte, pixels)
				packed = gifJoin(packed[:0], data, fr.dataStart)
				n, err := lz.Decode(idx, packed, lzw.Config{LitWidth: fr.minCode})
				switch {
				case errors.Is(err, lzw.ErrCode):
					fd[i].lzwErr = gifFormatErr("frame %d: LZW code refers to an entry that does not exist", base+i)
				case err != nil || n < pixels:
					fd[i].lzwErr = gifFormatErr("frame %d: image data ends before the frame is full", base+i)
				}
				fd[i].idx = idx
			}
		})
		for i := base; i < end; i++ {
			fr := &f.frames[i]
			b := fr.info.Bounds
			fw, fh := b.Dx(), b.Dy()
			if fd[i-base].checkErr != nil {
				return nil, fd[i-base].checkErr
			}
			if fd[i-base].lzwErr != nil {
				return nil, fd[i-base].lzwErr
			}
			if err := req.cancelled(); err != nil {
				return nil, err
			}
			idx, pal := fd[i-base].idx, fd[i-base].pal

			// Dispose of the previous frame, then draw this one.
			switch prevDisposal {
			case GIFDisposalBackground:
				gifClear(canvas, cw, prevRect)
			case GIFDisposalPrevious:
				gifRestore(canvas, cw, prevRect, saved)
			}
			vis := b.Intersect(screen)
			if fr.info.Disposal == GIFDisposalPrevious && !vis.Empty() {
				saved = gifSave(saved[:0], canvas, cw, vis)
			}
			gifDraw(canvas, cw, idx, fw, fh, b, vis, fr.info.Interlaced, pal, fr.info.TransparentIndex)
			prevRect, prevDisposal = vis, fr.info.Disposal

			pm := NewPixmap(screen, NRGBA8)
			copy(pm.Pix8, canvas)
			img.Frames = append(img.Frames, Frame{Image: pm, Delay: time.Duration(fr.delayCS) * 10 * time.Millisecond})
		}
	}
	return img, nil
}

func gifClear(canvas []uint8, cw int, r image.Rectangle) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		clear(canvas[(y*cw+r.Min.X)*4 : (y*cw+r.Max.X)*4])
	}
}

func gifSave(dst, canvas []uint8, cw int, r image.Rectangle) []uint8 {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		dst = append(dst, canvas[(y*cw+r.Min.X)*4:(y*cw+r.Max.X)*4]...)
	}
	return dst
}

func gifRestore(canvas []uint8, cw int, r image.Rectangle, saved []uint8) {
	n := r.Dx() * 4
	for y := r.Min.Y; y < r.Max.Y; y++ {
		copy(canvas[(y*cw+r.Min.X)*4:], saved[(y-r.Min.Y)*n:(y-r.Min.Y+1)*n])
	}
}

// gifInterlaceRows lists, for an interlaced frame of height h, the frame row
// that each stored row belongs to (GIF89a appendix E): rows 0, 8, 16..., then
// 4, 12..., then 2, 6..., then 1, 3, 5....
func gifInterlaceRows(h int) []int32 {
	rows := make([]int32, 0, h)
	for _, p := range [4][2]int{{0, 8}, {4, 8}, {2, 4}, {1, 2}} {
		for y := p[0]; y < h; y += p[1] {
			rows = append(rows, int32(y))
		}
	}
	return rows
}

// gifDraw paints the indices of a frame (fw by fh, placed at b on the screen,
// clipped to vis) onto the canvas, leaving pixels of the transparent index.
func gifDraw(canvas []uint8, cw int, idx []byte, fw, fh int, b, vis image.Rectangle, interlaced bool, pal []byte, trans int) {
	if vis.Empty() {
		return
	}
	var table [256][4]uint8
	np := len(pal) / 3
	for i := range table {
		if i < np {
			table[i] = [4]uint8{pal[3*i], pal[3*i+1], pal[3*i+2], 255}
		} else {
			table[i] = [4]uint8{0, 0, 0, 255}
		}
	}
	var order []int32
	if interlaced {
		order = gifInterlaceRows(fh)
	}
	x0, x1 := vis.Min.X-b.Min.X, vis.Max.X-b.Min.X
	for k := 0; k < fh; k++ {
		ry := k
		if interlaced {
			ry = int(order[k])
		}
		sy := b.Min.Y + ry
		if sy < vis.Min.Y || sy >= vis.Max.Y {
			continue
		}
		src := idx[k*fw+x0 : k*fw+x1]
		dst := canvas[(sy*cw+vis.Min.X)*4 : (sy*cw+vis.Max.X)*4]
		if trans < 0 {
			for x, v := range src {
				copy(dst[4*x:4*x+4], table[v][:])
			}
			continue
		}
		for x, v := range src {
			if int(v) != trans {
				copy(dst[4*x:4*x+4], table[v][:])
			}
		}
	}
}
