package oneimage

import (
	"encoding/binary"
	"fmt"
)

// TotalBytes is the combined size of the metadata blobs: ICC profile, Exif,
// XMP and IPTC. Text entries are not counted.
func (m Metadata) TotalBytes() int {
	return len(m.ICC) + len(m.Exif) + len(m.XMP) + len(m.IPTC)
}

// EffectiveOrientation returns the orientation of the stored pixels, 1 to 8:
// the Orientation field when it is set, else the one in the Exif block, else 1.
func (m Metadata) EffectiveOrientation() int {
	if m.Orientation >= 1 && m.Orientation <= 8 {
		return m.Orientation
	}
	return exifOrientation(m.Exif)
}

// Stripped returns the metadata without Exif, XMP, IPTC and text entries, and
// without the ICC profile unless keepICC is set. The orientation is kept: it
// describes the pixels, not a blob.
func (m Metadata) Stripped(keepICC bool) Metadata {
	out := Metadata{Orientation: m.Orientation}
	if keepICC {
		out.ICC = m.ICC
	}
	return out
}

// WithOrientation returns the metadata with the orientation set. A value
// outside 1 to 8 is an [ErrOperation]. The Exif block is not edited here;
// encoders get it corrected from the image's size and orientation (see
// [ExifForOutput]).
func (m Metadata) WithOrientation(o int) (Metadata, error) {
	if o < 1 || o > 8 {
		return m, fmt.Errorf("%w: orientation %d is not 1 to 8", ErrOperation, o)
	}
	m.Orientation = o
	return m, nil
}

// WithICC returns the metadata with its ICC profile replaced; an empty
// profile removes it.
func (m Metadata) WithICC(icc []byte) Metadata {
	if len(icc) == 0 {
		m.ICC = nil
	} else {
		m.ICC = icc
	}
	return m
}

// StripMetadata returns a copy of img whose metadata is [Metadata.Stripped].
// The frames are shared, not copied.
func (m *Image) StripMetadata(keepICC bool) *Image {
	out := *m
	out.Metadata = m.Metadata.Stripped(keepICC)
	return &out
}

// jpegIPTC returns the IPTC-NAA data of a Photoshop 3.0 image-resource block
// (the part of an APP13 segment after "Photoshop 3.0\0"): each resource is
// "8BIM", a 2-byte id, a Pascal-string name padded to an even length, a 4-byte
// size and the data padded to an even length. Resource 0x0404 is IPTC-NAA.
// It returns nil when there is none or the block is cut short.
func jpegIPTC(b []byte) []byte {
	for len(b) >= 12 && string(b[:4]) == "8BIM" {
		id := binary.BigEndian.Uint16(b[4:])
		n := int(b[6])
		off := 7 + n
		if off&1 != 0 {
			off++
		}
		if off+4 > len(b) {
			return nil
		}
		size := int(binary.BigEndian.Uint32(b[off:]))
		off += 4
		if size < 0 || size > len(b)-off {
			return nil
		}
		if id == 0x0404 {
			return append([]byte(nil), b[off:off+size]...)
		}
		off += size + size&1
		if off > len(b) {
			return nil
		}
		b = b[off:]
	}
	return nil
}

// jpegIPTCSegment builds the APP13 payload for an IPTC block.
func jpegIPTCSegment(iptc []byte) []byte {
	out := []byte("Photoshop 3.0\x00")
	out = append(out, "8BIM"...)
	out = append(out, 0x04, 0x04, 0, 0) // id 0x0404, empty Pascal name padded to even
	out = binary.BigEndian.AppendUint32(out, uint32(len(iptc)))
	out = append(out, iptc...)
	if len(iptc)&1 != 0 {
		out = append(out, 0)
	}
	return out
}
