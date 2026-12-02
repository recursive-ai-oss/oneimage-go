package text

import (
	"recursiveai.org/go/onefont"
	"recursiveai.org/go/oneimage"
)

type hintFace struct{}
type colrGroup struct{}

func (l *layout) addColour(p *part, g *placedGlyph, c *cell, m affine64) bool { return false }
func (fc *face) hintedOutline(g onefont.GlyphID, px float64) ([]onefont.PathSegment, bool) {
	return nil, false
}
func (l *layout) paintGroup(dst *oneimage.Pixmap, g *colrGroup, b oneimage.Brush, opts []oneimage.DrawOption) error {
	return nil
}

type colrTable struct{ numPalettes int }

func (t *colrTable) has(g onefont.GlyphID) bool { return false }
func (fc *face) colorTable() *colrTable         { return nil }
