package text

import "recursiveai.org/go/onefont"

type hintFace struct{}

func (fc *face) hintedOutline(g onefont.GlyphID, px float64) ([]onefont.PathSegment, bool) {
	return nil, false
}
