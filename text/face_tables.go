package text

import (
	"encoding/binary"

	"recursiveai.org/go/onefont"
)

// rtlm reports whether the face's GSUB has a right-to-left mirroring feature,
// in which case the font mirrors brackets itself.
func (fc *face) rtlm() bool {
	fc.rtlmOnce.Do(func() {
		fc.hasRtlm = gsubHasFeature(fc.f.Table(onefont.TagGSUB), "rtlm")
	})
	return fc.hasRtlm
}

func gsubHasFeature(t []byte, tag string) bool {
	if len(t) < 10 {
		return false
	}
	fl := int(binary.BigEndian.Uint16(t[6:]))
	if fl+2 > len(t) {
		return false
	}
	n := int(binary.BigEndian.Uint16(t[fl:]))
	for i := 0; i < n; i++ {
		o := fl + 2 + 6*i
		if o+4 > len(t) {
			return false
		}
		if string(t[o:o+4]) == tag {
			return true
		}
	}
	return false
}
