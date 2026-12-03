package oneimage

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"io"
	"unicode/utf8"

	"recursiveai.org/go/oneimage/internal/flate"
)

// PNGInfo holds the facts a PNG file states about itself. Decoding fills it in
// [Image.Details] and [Info.Details]; the colour chunks are reported as stored
// and are never applied to pixels (the specification leaves colour
// management to the application). When an *Image carrying a *PNGInfo is
// encoded as PNG, the colour chunks that are set are written again.
type PNGInfo struct {
	// ColorType and BitDepth are the IHDR values: colour type 0 (gray), 2
	// (truecolour), 3 (palette), 4 (gray with alpha) or 6 (truecolour with
	// alpha), and the bits per sample (1, 2, 4, 8 or 16).
	ColorType, BitDepth uint8
	// Interlaced reports Adam7 interlacing.
	Interlaced bool
	// Animated reports that an acTL chunk is present (APNG).
	Animated bool
	// Gamma is the gAMA value in units of 1/100000, nil when absent.
	Gamma *uint32
	// Chromaticities holds the eight cHRM values (white point x, y, red x, y,
	// green x, y, blue x, y, each in units of 1/100000), nil when absent.
	Chromaticities *[8]uint32
	// SRGBIntent is the sRGB rendering intent (0 to 3), nil when absent.
	SRGBIntent *uint8
	// CICP holds the cICP code points (colour primaries, transfer function,
	// matrix coefficients, full-range flag), nil when absent.
	CICP *[4]uint8
}

var pngSignature = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

func init() {
	RegisterFormat(Format{
		Name:       "png",
		MIMEType:   "image/png",
		Extensions: []string{".png", ".apng"},
		Sniff:      func(head []byte) bool { return bytes.HasPrefix(head, pngSignature) },
		Decoder:    pngDecoder{},
		Encoder:    pngEncoder{},
		NewOptions: func() any { return new(PNGOptions) },
	})
}

const pngName = "png"

func pngFormatErr(msg string, args ...any) error { return formatErr(pngName, msg, args...) }

// Chunk types as big-endian integers, for cheap switches.
const (
	ctIHDR = 'I'<<24 | 'H'<<16 | 'D'<<8 | 'R'
	ctPLTE = 'P'<<24 | 'L'<<16 | 'T'<<8 | 'E'
	ctIDAT = 'I'<<24 | 'D'<<16 | 'A'<<8 | 'T'
	ctIEND = 'I'<<24 | 'E'<<16 | 'N'<<8 | 'D'
	ctTRNS = 't'<<24 | 'R'<<16 | 'N'<<8 | 'S'
	ctGAMA = 'g'<<24 | 'A'<<16 | 'M'<<8 | 'A'
	ctCHRM = 'c'<<24 | 'H'<<16 | 'R'<<8 | 'M'
	ctSRGB = 's'<<24 | 'R'<<16 | 'G'<<8 | 'B'
	ctICCP = 'i'<<24 | 'C'<<16 | 'C'<<8 | 'P'
	ctCICP = 'c'<<24 | 'I'<<16 | 'C'<<8 | 'P'
	ctSBIT = 's'<<24 | 'B'<<16 | 'I'<<8 | 'T'
	ctBKGD = 'b'<<24 | 'K'<<16 | 'G'<<8 | 'D'
	ctHIST = 'h'<<24 | 'I'<<16 | 'S'<<8 | 'T'
	ctPHYS = 'p'<<24 | 'H'<<16 | 'Y'<<8 | 's'
	ctMDCV = 'm'<<24 | 'D'<<16 | 'C'<<8 | 'V'
	ctCLLI = 'c'<<24 | 'L'<<16 | 'L'<<8 | 'I'
	ctEXIF = 'e'<<24 | 'X'<<16 | 'I'<<8 | 'f'
	ctTEXT = 't'<<24 | 'E'<<16 | 'X'<<8 | 't'
	ctZTXT = 'z'<<24 | 'T'<<16 | 'X'<<8 | 't'
	ctITXT = 'i'<<24 | 'T'<<16 | 'X'<<8 | 't'
	ctACTL = 'a'<<24 | 'c'<<16 | 'T'<<8 | 'L'
	ctFCTL = 'f'<<24 | 'c'<<16 | 'T'<<8 | 'L'
	ctFDAT = 'f'<<24 | 'd'<<16 | 'A'<<8 | 'T'
)

var crcTable = crc32.IEEETable

// png.go helpers shared by the decoder and encoder.

// channelsPerPixel returns samples per pixel for a PNG colour type.
func pngChannels(ct uint8) int {
	switch ct {
	case 2:
		return 3
	case 4:
		return 2
	case 6:
		return 4
	}
	return 1
}

// validPNGDepth implements the colour type and bit depth table of PNG 3rd ed.
// section 11.2.2.
func validPNGDepth(ct, depth uint8) bool {
	switch ct {
	case 0:
		return depth == 1 || depth == 2 || depth == 4 || depth == 8 || depth == 16
	case 3:
		return depth == 1 || depth == 2 || depth == 4 || depth == 8
	case 2, 4, 6:
		return depth == 8 || depth == 16
	}
	return false
}

// adam7 passes (x0, y0, dx, dy), PNG 3rd ed. section 7.2.
var adam7 = [7][4]int{{0, 0, 8, 8}, {4, 0, 8, 8}, {0, 4, 4, 8}, {2, 0, 4, 4}, {0, 2, 2, 4}, {1, 0, 2, 2}, {0, 1, 1, 2}}

// pngRawSize returns the bytes of filtered scanline data (filter bytes
// included) of a w by h image.
func pngRawSize(w, h int, ct, depth uint8, interlaced bool) int64 {
	bpp := int64(pngChannels(ct)) * int64(depth)
	if !interlaced {
		return int64(h) * (1 + (int64(w)*bpp+7)/8)
	}
	var total int64
	for _, p := range adam7 {
		pw := int64(w-p[0]+p[2]-1) / int64(p[2])
		ph := int64(h-p[1]+p[3]-1) / int64(p[3])
		if w <= p[0] {
			pw = 0
		}
		if h <= p[1] {
			ph = 0
		}
		if pw > 0 && ph > 0 {
			total += ph * (1 + (pw*bpp+7)/8)
		}
	}
	return total
}

// latin1ToUTF8 converts ISO 8859-1 bytes to a UTF-8 string.
func latin1ToUTF8(b []byte) string {
	ascii := true
	for _, c := range b {
		if c >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return string(b)
	}
	out := make([]byte, 0, len(b)+8)
	for _, c := range b {
		out = utf8.AppendRune(out, rune(c))
	}
	return string(out)
}

// utf8ToLatin1 converts to ISO 8859-1; runes above U+00FF become '?'.
func utf8ToLatin1(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xff {
			r = '?'
		}
		out = append(out, byte(r))
	}
	return out
}

// pngInflate decompresses a zlib stream within maxOut bytes. A wrong checksum
// is reported as flate.ErrChecksum with the data read so far.
func pngInflate(z []byte, maxOut int64, ratio float64) ([]byte, error) {
	r := flate.NewZlibReader(bytes.NewReader(z))
	r.SetLimits(maxOut, ratio)
	var out bytes.Buffer
	_, err := io.Copy(&out, r)
	return out.Bytes(), err
}

func be32(b []byte) uint32 { return binary.BigEndian.Uint32(b) }
