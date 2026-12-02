package icc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"unicode/utf16"
)

// Signature is a four-character ICC code.
type Signature uint32

func sig(s string) Signature { return Signature(binary.BigEndian.Uint32([]byte(s))) }

// String returns the four characters.
func (s Signature) String() string {
	b := [4]byte{}
	binary.BigEndian.PutUint32(b[:], uint32(s))
	return string(b[:])
}

// Colour spaces, profile classes and PCS values.
var (
	SpaceGray = sig("GRAY")
	SpaceRGB  = sig("RGB ")
	SpaceCMYK = sig("CMYK")
	SpaceLab  = sig("Lab ")
	SpaceXYZ  = sig("XYZ ")

	ClassInput   = sig("scnr")
	ClassDisplay = sig("mntr")
	ClassOutput  = sig("prtr")
	ClassSpace   = sig("spac")
)

// ErrInvalid is wrapped by every error Parse returns for a damaged or
// unusable profile.
var ErrInvalid = errors.New("icc: invalid profile")

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Profile is a parsed ICC profile: header facts plus the model used to convert
// colours (matrix/TRC, gray TRC or look-up tables).
type Profile struct {
	// Data holds the profile bytes exactly as read (trimmed to the size the
	// header declares).
	Data         []byte
	Major, Minor int
	Class        Signature
	Space, PCS   Signature
	Description  string
	// White is the media white point (the 'wtpt' tag; D50 when absent).
	White [3]float64

	hasMatrix bool
	colorants Mat3 // columns are the red, green and blue colorants
	trc       [3]*Curve
	a2b, b2a  [3]*LUT
	invCache  [3]*InvTable
}

// Channels returns the number of device channels.
func (p *Profile) Channels() int {
	switch p.Space {
	case SpaceGray:
		return 1
	case SpaceCMYK:
		return 4
	}
	return 3
}

// IsMatrix reports whether the profile is an RGB matrix/TRC profile.
func (p *Profile) IsMatrix() bool { return p.hasMatrix && p.Space == SpaceRGB }

// IsGrayTRC reports whether the profile is a gray profile with one curve.
func (p *Profile) IsGrayTRC() bool {
	return p.Space == SpaceGray && p.trc[0] != nil && p.a2b[0] == nil && p.a2b[1] == nil
}

// HasLUT reports whether the profile converts through look-up tables (an
// A2B tag exists).
func (p *Profile) HasLUT() bool { return p.a2b[0] != nil || p.a2b[1] != nil || p.a2b[2] != nil }

// IsLinear reports whether every transfer curve of a matrix or gray profile
// is the identity. Table profiles and others are not linear.
func (p *Profile) IsLinear() bool {
	switch {
	case p.IsMatrix():
		return p.trc[0].IsLinear() && p.trc[1].IsLinear() && p.trc[2].IsLinear()
	case p.IsGrayTRC():
		return p.trc[0].IsLinear()
	}
	return false
}

// Colorants returns the matrix of a matrix profile: its columns are the XYZ
// of the red, green and blue colorants.
func (p *Profile) Colorants() (Mat3, bool) { return p.colorants, p.hasMatrix }

// TRC returns the transfer curve of channel i (0..2) of a matrix profile, or
// curve 0 of a gray profile; nil when there is none.
func (p *Profile) TRC(i int) *Curve { return p.trc[i] }

type tagEntry struct{ off, size int }

const headerSize = 128

// Parse reads a profile. maxBytes bounds the accepted size (0 means 64 MiB).
// It validates the header, the tag table and every tag the converter uses;
// profiles of device-link, abstract or named-colour class, ICC major version
// above 4 and unknown colour spaces are refused.
func Parse(data []byte, maxBytes int) (*Profile, error) {
	if maxBytes <= 0 {
		maxBytes = 64 << 20
	}
	if len(data) < headerSize+4 {
		return nil, invalid("shorter than a header and tag count")
	}
	if len(data) > maxBytes {
		return nil, invalid("larger than %d bytes", maxBytes)
	}
	size := int(binary.BigEndian.Uint32(data))
	if size > len(data) || size < headerSize+4 {
		return nil, invalid("size field %d does not fit the data (%d bytes)", size, len(data))
	}
	data = data[:size]
	if string(data[36:40]) != "acsp" {
		return nil, invalid("no acsp signature")
	}
	p := &Profile{Data: data, Major: int(data[8]), Minor: int(data[9] >> 4)}
	if p.Major < 2 || p.Major > 4 {
		return nil, invalid("version %d is not supported", p.Major)
	}
	p.Class = Signature(binary.BigEndian.Uint32(data[12:]))
	switch p.Class {
	case ClassInput, ClassDisplay, ClassOutput, ClassSpace:
	default:
		return nil, invalid("profile class %q is not supported", p.Class.String())
	}
	p.Space = Signature(binary.BigEndian.Uint32(data[16:]))
	switch p.Space {
	case SpaceGray, SpaceRGB, SpaceCMYK, SpaceLab:
	default:
		return nil, invalid("colour space %q is not supported", p.Space.String())
	}
	p.PCS = Signature(binary.BigEndian.Uint32(data[20:]))
	if p.PCS != SpaceXYZ && p.PCS != SpaceLab {
		return nil, invalid("PCS %q is not XYZ or Lab", p.PCS.String())
	}
	count := int(binary.BigEndian.Uint32(data[128:]))
	if count < 0 || count > (len(data)-132)/12 {
		return nil, invalid("tag table of %d entries overruns the profile", count)
	}
	tags := make(map[Signature]tagEntry, count)
	for i := 0; i < count; i++ {
		e := data[132+12*i:]
		s := Signature(binary.BigEndian.Uint32(e))
		off, sz := int64(binary.BigEndian.Uint32(e[4:])), int64(binary.BigEndian.Uint32(e[8:]))
		if off < 0 || sz < 0 || off+sz > int64(len(data)) {
			return nil, invalid("tag %q overruns the profile", s.String())
		}
		if _, dup := tags[s]; !dup {
			tags[s] = tagEntry{int(off), int(sz)}
		}
	}
	tag := func(s string) []byte {
		t, ok := tags[sig(s)]
		if !ok {
			return nil
		}
		return data[t.off : t.off+t.size]
	}
	p.White = D50
	if b := tag("wtpt"); len(b) >= 20 && string(b[:4]) == "XYZ " {
		p.White = [3]float64{s15f16(b[8:]), s15f16(b[12:]), s15f16(b[16:])}
		if !(p.White[0] > 0 && p.White[1] > 0 && p.White[2] > 0) {
			p.White = D50
		}
	}
	p.Description = parseDescription(tag("desc"))

	// Look-up tables, by intent index: A2B0/B2A0 perceptual, 1 relative, 2 saturation.
	lutNames := [3]string{"0", "1", "2"}
	var lutErr error
	for i := 0; i < 3; i++ {
		if b := tag("A2B" + lutNames[i]); b != nil {
			l, err := parseAnyLUT(b, false)
			if err != nil {
				lutErr = errors.Join(lutErr, err)
			} else if l.NIn != p.Channels() || l.NOut != 3 {
				lutErr = errors.Join(lutErr, errLUT)
			} else {
				p.a2b[i] = l
			}
		}
		if b := tag("B2A" + lutNames[i]); b != nil {
			l, err := parseAnyLUT(b, p.PCS == SpaceXYZ)
			if err == nil && (l.NIn != 3 || l.NOut != p.Channels()) {
				err = errLUT
			}
			if err == nil {
				p.b2a[i] = l
			}
			// An unusable B2A only costs the reverse direction.
		}
	}
	if p.HasLUT() {
		return p, nil
	}
	if lutErr != nil {
		if errors.Is(lutErr, ErrUnsupportedLUT) {
			return nil, lutErr
		}
		return nil, invalid("bad look-up table")
	}
	switch p.Space {
	case SpaceRGB:
		var cols [3][3]float64
		for i, n := range [3]string{"rXYZ", "gXYZ", "bXYZ"} {
			b := tag(n)
			if len(b) < 20 || string(b[:4]) != "XYZ " {
				return nil, invalid("missing colorant %s", n)
			}
			cols[i] = [3]float64{s15f16(b[8:]), s15f16(b[12:]), s15f16(b[16:])}
		}
		for i, n := range [3]string{"rTRC", "gTRC", "bTRC"} {
			b := tag(n)
			if b == nil {
				return nil, invalid("missing curve %s", n)
			}
			c, _, err := ParseCurve(b)
			if err != nil {
				return nil, invalid("bad curve %s", n)
			}
			p.trc[i] = c
		}
		for i := 0; i < 3; i++ {
			for j := 0; j < 3; j++ {
				p.colorants[i][j] = cols[j][i]
			}
		}
		if _, ok := p.colorants.Inverse(); !ok {
			return nil, invalid("singular colorant matrix")
		}
		p.hasMatrix = true
	case SpaceGray:
		b := tag("kTRC")
		if b == nil {
			return nil, invalid("gray profile without kTRC")
		}
		c, _, err := ParseCurve(b)
		if err != nil {
			return nil, invalid("bad curve kTRC")
		}
		p.trc[0] = c
	case SpaceLab:
		// Lab device data needs no tables.
	default:
		return nil, invalid("%s profile without an A2B table", p.Space.String())
	}
	return p, nil
}

func parseAnyLUT(b []byte, xyzIn bool) (*LUT, error) {
	if len(b) < 8 {
		return nil, errLUT
	}
	switch string(b[:4]) {
	case "mft1", "mft2":
		return parseLUT8or16(b, xyzIn)
	case "mAB ", "mBA ":
		return parseMAB(b)
	}
	return nil, errLUT
}

func parseDescription(b []byte) string {
	if len(b) < 12 {
		return ""
	}
	switch string(b[:4]) {
	case "desc":
		n := int(binary.BigEndian.Uint32(b[8:]))
		if n <= 0 || 12+n > len(b) {
			return ""
		}
		s := b[12 : 12+n]
		for i, c := range s {
			if c == 0 {
				s = s[:i]
				break
			}
		}
		r := make([]rune, len(s))
		for i, c := range s {
			r[i] = rune(c)
		}
		return string(r)
	case "mluc":
		if len(b) < 28 || binary.BigEndian.Uint32(b[8:]) == 0 {
			return ""
		}
		l, o := int(binary.BigEndian.Uint32(b[20:])), int(binary.BigEndian.Uint32(b[24:]))
		if l < 0 || o < 0 || o > len(b) || l > len(b)-o {
			return ""
		}
		u := make([]uint16, l/2)
		for i := range u {
			u[i] = binary.BigEndian.Uint16(b[o+2*i:])
		}
		return string(utf16.Decode(u))
	}
	return ""
}
