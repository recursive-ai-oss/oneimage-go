package oneimage

import (
	"fmt"
	"sync"

	"recursiveai.org/go/oneimage/internal/icc"
)

// RenderingIntent is an ICC rendering intent: how colours outside the
// destination's gamut and the white and black points are treated when
// converting between profiles.
type RenderingIntent uint8

// The four intents of ICC.1 clause 6.3.4.
const (
	// RelativeColorimetric maps the source white to the destination white and
	// clips out-of-gamut colours. It is the default.
	RelativeColorimetric RenderingIntent = iota
	// Perceptual uses the profiles' perceptual tables where they have them.
	Perceptual
	// Saturation uses the saturation tables where they exist.
	Saturation
	// AbsoluteColorimetric keeps colours as measured, scaling by the media
	// white points (a paper white is not mapped to white). Black point
	// compensation does not apply.
	AbsoluteColorimetric
)

// String returns the name of the RenderingIntent, spelled as its text form and Parse function read it.
func (i RenderingIntent) String() string {
	switch i {
	case RelativeColorimetric:
		return "relative-colorimetric"
	case Perceptual:
		return "perceptual"
	case Saturation:
		return "saturation"
	case AbsoluteColorimetric:
		return "absolute-colorimetric"
	}
	return fmt.Sprintf("RenderingIntent(%d)", uint8(i))
}

func (i RenderingIntent) icc() icc.Intent {
	switch i {
	case Perceptual:
		return icc.Perceptual
	case Saturation:
		return icc.Saturation
	case AbsoluteColorimetric:
		return icc.AbsoluteColorimetric
	}
	return icc.RelativeColorimetric
}

// Profile is a parsed ICC profile (version 2 or 4): RGB and gray
// matrix/TRC profiles and profiles built on lut8, lut16, lutAToB and lutBToA
// tables for gray, RGB, CMYK and Lab colour spaces. A Profile is immutable and
// safe for concurrent use. Obtain one from [ParseProfile], from the built-in
// constructors ([SRGB], [DisplayP3], [GenericCMYK], ...) or from an image's
// embedded profile with [Image.Profile].
type Profile struct {
	p     *icc.Profile
	name  string // built-in name, empty for parsed profiles
	bytes []byte

	hashOnce sync.Once
	sum      [32]byte
}

// ParseProfile reads an ICC profile. The profile's bytes are kept exactly, so
// [Profile.Bytes] returns what was read. Device-link, abstract and
// named-colour profiles, ICC.2 (iccMAX) profiles, unknown colour spaces,
// truncated data, tag tables that run past the data and profiles missing the
// tags their colour model needs are refused with an error matching
// [ErrFormat]; a well-formed profile using tables this library cannot
// evaluate (more than four channels) matches [ErrUnsupported]. Profiles larger
// than [DefaultLimits]' MaxMetadataBytes are refused with [ErrLimit].
func ParseProfile(data []byte) (*Profile, error) {
	return ParseProfileLimits(data, Limits{})
}

// ParseProfileLimits is ParseProfile with explicit limits (only
// MaxMetadataBytes applies).
func ParseProfileLimits(data []byte, lim Limits) (*Profile, error) {
	lim = lim.Resolved()
	max := lim.MaxMetadataBytes
	if max <= 0 || max > 1<<30 {
		max = 1 << 30
	}
	if int64(len(data)) > max {
		return nil, &LimitError{Format: "icc", Limit: "profile bytes", Value: int64(len(data)), Max: max}
	}
	p, err := icc.Parse(data, int(max))
	if err != nil {
		if iccIsUnsupportedLUT(err) {
			return nil, &UnsupportedError{Format: "icc", Feature: "table with more than four channels"}
		}
		return nil, &FormatError{Format: "icc", Msg: err.Error()}
	}
	return &Profile{p: p, bytes: p.Data}, nil
}

// Model returns the colour model of the profile's device space.
func (p *Profile) Model() ColorModel {
	switch p.p.Space {
	case icc.SpaceGray:
		return Gray
	case icc.SpaceRGB:
		return RGB
	case icc.SpaceCMYK:
		return CMYK
	}
	return Lab
}

// Description returns the profile's description text ("" when it has none).
func (p *Profile) Description() string { return p.p.Description }

// Bytes returns the profile as ICC data. The slice is shared: do not modify
// it.
func (p *Profile) Bytes() []byte { return p.bytes }

// MajorVersion returns the ICC major version, 2 or 4.
func (p *Profile) MajorVersion() int { return p.p.Major }

// IsLinear reports whether the profile is a matrix or gray profile whose
// transfer curves are all the identity (linear light).
func (p *Profile) IsLinear() bool { return p.p.IsLinear() }

// Name returns the built-in name ("srgb", "display-p3", ...) of a built-in
// profile, "" for a parsed one.
func (p *Profile) Name() string { return p.name }

// LinearVariant returns the same colour space with linear transfer curves, or
// nil when the profile has none (look-up table, CMYK and Lab profiles). A
// linear profile is its own variant.
func (p *Profile) LinearVariant() *Profile {
	if p.name != "" {
		if n := icc.LinearName(p.name); n != "" {
			return builtinProfile(n)
		}
		return nil
	}
	if p.p.IsLinear() {
		return p
	}
	switch {
	case p.p.IsMatrix():
		cols, _ := p.p.Colorants()
		b := icc.BuildMatrix(linearDesc(p.p.Description), cols, icc.Linear, false)
		q, err := ParseProfile(b)
		if err != nil {
			return nil
		}
		return q
	case p.p.IsGrayTRC():
		q, err := ParseProfile(icc.BuildGray(linearDesc(p.p.Description), icc.Linear))
		if err != nil {
			return nil
		}
		return q
	}
	return nil
}

func linearDesc(d string) string {
	if d == "" {
		return "Linear"
	}
	return "Linear " + d
}

var (
	builtinMu    sync.Mutex
	builtinCache = map[string]*Profile{}
)

// builtinProfile returns the shared Profile of a built-in, so its hash is
// computed once.
func builtinProfile(name string) *Profile {
	builtinMu.Lock()
	defer builtinMu.Unlock()
	if p, ok := builtinCache[name]; ok {
		return p
	}
	ip := icc.Builtin(name)
	if ip == nil {
		return nil
	}
	p := &Profile{p: ip, name: name, bytes: ip.Data}
	builtinCache[name] = p
	return p
}

// BuiltinNames lists the names [BuiltinProfile] accepts.
func BuiltinNames() []string { return append([]string(nil), icc.BuiltinNames...) }

// BuiltinProfile returns a built-in profile by its kebab-case name:
// "srgb", "srgb-compact", "display-p3", "wide-gamut-rgb", "prophoto",
// "rec2020", the "linear-" variants of those (and "linear-gray"), "gray",
// "lab-d50" and "generic-cmyk". The default profile of a colour model is
// available through [DefaultProfile]. This is the lookup by name, for
// configuration and command lines; [SRGB], [DisplayP3] and the other named
// constructors return the same profiles for code that knows what it wants.
func BuiltinProfile(name string) (*Profile, bool) {
	p := builtinProfile(name)
	return p, p != nil
}

// SRGB returns the sRGB profile (ICC v4, parametric transfer curve), the same
// profile as BuiltinProfile("srgb"). It is the default for RGB data.
func SRGB() *Profile { return builtinProfile("srgb") }

// SRGBCompact returns a minimal sRGB profile (description, white point,
// colorants and one shared curve) for embedding in small outputs.
func SRGBCompact() *Profile { return builtinProfile("srgb-compact") }

// DisplayP3 returns the Display P3 profile (P3 primaries, D65, sRGB curve).
func DisplayP3() *Profile { return builtinProfile("display-p3") }

// WideGamutRGB returns the Adobe RGB (1998)-compatible profile: its
// primaries, D65 white and a 563/256 power curve.
func WideGamutRGB() *Profile { return builtinProfile("wide-gamut-rgb") }

// ProPhoto returns the ProPhoto RGB profile (D50, gamma 1.8).
func ProPhoto() *Profile { return builtinProfile("prophoto") }

// Rec2020 returns the ITU-R BT.2020 profile (BT.2020 curve).
func Rec2020() *Profile { return builtinProfile("rec2020") }

// GrayProfile returns the gray profile with the sRGB transfer curve, the
// default for gray data.
func GrayProfile() *Profile { return builtinProfile("gray") }

// LabD50 returns the CIE Lab (D50) space, the default for Lab data.
func LabD50() *Profile { return builtinProfile("lab-d50") }

// GenericCMYK returns the library's generic CMYK profile, the default for
// untagged CMYK data. It was generated from the FOGRA39 characterization data
// (ISO 12647-2 coated paper) published by Fogra; the profile is the library's
// own and implies no certification or endorsement by Fogra.
func GenericCMYK() *Profile { return builtinProfile("generic-cmyk") }

// DefaultProfile returns the profile assumed for untagged data of a colour
// model: sRGB for RGB, the gray profile with the sRGB curve for gray, the
// generic CMYK profile and CIE Lab D50.
func DefaultProfile(m ColorModel) *Profile {
	switch m {
	case Gray:
		return GrayProfile()
	case RGB:
		return SRGB()
	case CMYK:
		return GenericCMYK()
	case Lab:
		return LabD50()
	}
	return nil
}
