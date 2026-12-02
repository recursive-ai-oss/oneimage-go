package icc

import (
	_ "embed" // the generic CMYK profile is generated data
	"sync"
)

//go:embed data/generic_cmyk.icc
var genericCMYK []byte

// GenericCMYKBytes returns the bytes of the generic CMYK profile (generated
// from the FOGRA39 characterization data by tools/genericcmyk).
func GenericCMYKBytes() []byte { return genericCMYK }

type builtinSpec struct {
	desc    string
	prim    [3][2]float64
	white   [2]float64
	curve   CurveSpec
	compact bool
	linear  string // name of the linear variant ("" for none)
}

var (
	d65 = [2]float64{0.3127, 0.3290}
	d50 = [2]float64{0.3457, 0.3585}
)

var builtinMatrix = map[string]builtinSpec{
	"srgb":           {"sRGB", [3][2]float64{{0.64, 0.33}, {0.30, 0.60}, {0.15, 0.06}}, d65, SRGBCurve, false, "linear-srgb"},
	"srgb-compact":   {"sRGB", [3][2]float64{{0.64, 0.33}, {0.30, 0.60}, {0.15, 0.06}}, d65, SRGBCurve, true, "linear-srgb"},
	"display-p3":     {"Display P3", [3][2]float64{{0.680, 0.320}, {0.265, 0.690}, {0.150, 0.060}}, d65, SRGBCurve, false, "linear-display-p3"},
	"wide-gamut-rgb": {"Wide Gamut RGB (Adobe RGB 1998 compatible)", [3][2]float64{{0.64, 0.33}, {0.21, 0.71}, {0.15, 0.06}}, d65, Gamma(563.0 / 256), false, "linear-wide-gamut-rgb"},
	"prophoto":       {"ProPhoto RGB", [3][2]float64{{0.7347, 0.2653}, {0.1596, 0.8404}, {0.0366, 0.0001}}, d50, Gamma(1.8), false, "linear-prophoto"},
	"rec2020":        {"Rec. 2020", [3][2]float64{{0.708, 0.292}, {0.170, 0.797}, {0.131, 0.046}}, d65, BT2020Curve, false, "linear-rec2020"},
}

var linearOf = map[string]string{
	"linear-srgb": "srgb", "linear-display-p3": "display-p3", "linear-wide-gamut-rgb": "wide-gamut-rgb",
	"linear-prophoto": "prophoto", "linear-rec2020": "rec2020",
}

// BuiltinNames lists the names Builtin accepts, in a fixed order.
var BuiltinNames = []string{
	"srgb", "srgb-compact", "display-p3", "wide-gamut-rgb", "prophoto", "rec2020",
	"linear-srgb", "linear-display-p3", "linear-wide-gamut-rgb", "linear-prophoto", "linear-rec2020",
	"gray", "linear-gray", "lab-d50", "generic-cmyk",
}

var (
	builtinMu    sync.Mutex
	builtinCache = map[string]*Profile{}
)

// BuiltinBytes returns the ICC bytes of a built-in profile, nil for an unknown
// name.
func BuiltinBytes(name string) []byte {
	if s, ok := builtinMatrix[name]; ok {
		return buildSpec(s, false)
	}
	if base, ok := linearOf[name]; ok {
		return buildSpec(builtinMatrix[base], true)
	}
	switch name {
	case "gray":
		return BuildGray("Gray (sRGB curve)", SRGBCurve)
	case "linear-gray":
		return BuildGray("Gray (linear)", Linear)
	case "lab-d50":
		return BuildLab("CIE Lab (D50)")
	case "generic-cmyk":
		return genericCMYK
	}
	return nil
}

func buildSpec(s builtinSpec, linear bool) []byte {
	m := PrimariesMatrix(s.prim[0], s.prim[1], s.prim[2], s.white)
	desc, c := s.desc, s.curve
	if linear {
		desc, c = "Linear "+desc, Linear
	}
	return BuildMatrix(desc, m, c, s.compact)
}

// LinearName returns the name of the linear variant of a built-in profile
// ("" when it has none). A linear profile is its own variant.
func LinearName(name string) string {
	if s, ok := builtinMatrix[name]; ok {
		return s.linear
	}
	switch name {
	case "gray":
		return "linear-gray"
	case "linear-gray":
		return "linear-gray"
	}
	if _, ok := linearOf[name]; ok {
		return name
	}
	return ""
}

// Builtin returns the parsed built-in profile (cached), or nil.
func Builtin(name string) *Profile {
	builtinMu.Lock()
	defer builtinMu.Unlock()
	if p, ok := builtinCache[name]; ok {
		return p
	}
	b := BuiltinBytes(name)
	if b == nil {
		return nil
	}
	p, err := Parse(b, 0)
	if err != nil {
		return nil
	}
	builtinCache[name] = p
	return p
}
