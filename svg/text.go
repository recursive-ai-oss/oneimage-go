package svg

import "strings"

// textStyle holds the inherited text properties.
type textStyle struct {
	family string
}

func defaultTextStyle() textStyle { return textStyle{} }

func (r *renderer) resolveTextStyle(n *node, parent *style, s *style) {
	if v, ok := n.get("font-family"); ok {
		s.textProps.family = strings.TrimSpace(v)
	}
}

func (r *renderer) drawText(n *node, c *rctx) error { return nil }

func (r *renderer) textBBox(n *node, st *style, vp [2]float64, m mat) (rect, bool) {
	return rect{}, false
}
