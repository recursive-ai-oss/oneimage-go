package metafile

import (
	"math"
)

// devPixel returns the shift of half a device pixel and the size of a whole
// one, in logical units, along each axis. ok is false under a rotation or
// skew, where GDI's pixel-grid adjustments are not applied, and for a
// singular map.
func (e *emfInterp) devPixel() (half, whole Point, ok bool) {
	t := e.total()
	if math.Abs(t[1]) > 1e-9*math.Max(1, math.Abs(t[0])) || math.Abs(t[2]) > 1e-9*math.Max(1, math.Abs(t[3])) ||
		t[0] == 0 || t[3] == 0 || math.IsNaN(t[0]) || math.IsNaN(t[3]) || math.IsInf(t[0], 0) || math.IsInf(t[3], 0) {
		return Point{}, Point{}, false
	}
	return pt(0.5/t[0], 0.5/t[3]), pt(1/t[0], 1/t[3]), true
}

// inclusiveBox is the box GDI fills for a shape recorded as (l, t, r, b):
// one device pixel more at the right and bottom (the edge with the larger
// device coordinate).
func (e *emfInterp) inclusiveBox(r Rect) Rect {
	r = r.Normalized()
	_, w, ok := e.devPixel()
	if !ok || e.exclusive {
		return r
	}
	if w.X > 0 {
		r.Right += w.X
	} else {
		r.Left += w.X
	}
	if w.Y > 0 {
		r.Bottom += w.Y
	} else {
		r.Top += w.Y
	}
	return r
}

// strokeShift moves stroke geometry by half a device pixel.
func (e *emfInterp) strokeShift(p Outline) Outline {
	h, _, ok := e.devPixel()
	if !ok {
		return p
	}
	return p.Transform(Matrix{1, 0, 0, 1, h.X, h.Y})
}

// strokeShiftOwned is strokeShift for a path nothing else holds: it moves the
// points where they are.
func (e *emfInterp) strokeShiftOwned(p Outline) Outline {
	h, _, ok := e.devPixel()
	if !ok {
		return p
	}
	m := Matrix{1, 0, 0, 1, h.X, h.Y}
	for i, pt := range p.pts {
		p.pts[i] = m.Apply(pt)
	}
	return p
}

func (e *emfInterp) moveTo(p Point) {
	e.dc.pos = p
	if e.br.open {
		e.br.b.MoveTo(e.total().Apply(p))
	}
}

func (e *emfInterp) lineTo(p Point) {
	from := e.dc.pos
	e.dc.pos = p
	if e.br.open {
		t := e.total()
		if !e.br.b.HasCurrentPoint() {
			e.br.b.MoveTo(t.Apply(from))
		}
		e.br.b.LineTo(t.Apply(p))
		return
	}
	var b OutlineBuilder
	_ = b
	pb := newOutlineBuilder(8)
	pb.MoveTo(from).LineTo(p)
	path, _ := pb.buildOnce()
	e.stroke(e.strokeShiftOwned(path))
}

func (e *emfInterp) setPixel() {
	p := e.pt(8)
	c := colorRef(e.u32(16))
	_, w, ok := e.devPixel()
	if !ok {
		w = pt(1, 1)
	}
	pb := newOutlineBuilder(8)
	pb.Rect(p.X, p.Y, p.X+w.X, p.Y+w.Y)
	path, _ := pb.buildOnce()
	if e.br.open {
		return
	}
	e.ensureTransform()
	e.emit(FillPath{Base: Base{e.rec}, Path: path, Rule: NonZero, Paint: SolidPaint{c}, Mix: e.dc.rop2})
}

// fillRule is the rule a filled polygon or path uses: the polygon fill mode.
func (e *emfInterp) fillRule() FillRule {
	if e.dc.polyFill == 2 {
		return NonZero
	}
	return EvenOdd
}

// fill emits a fill with the selected brush (nothing for a hollow brush).
func (e *emfInterp) fill(p Outline, rule FillRule) {
	br := e.brushSpec(e.dc.brush.brush)
	if br == nil || p.IsEmpty() {
		return
	}
	e.ensureTransform()
	e.emit(FillPath{Base: Base{e.rec}, Path: p, Rule: rule, Paint: br, Mix: e.dc.rop2})
}

// stroke emits a stroke with the selected pen (nothing for a null pen).
func (e *emfInterp) stroke(p Outline) {
	pen, ok := e.penSpec()
	if !ok || p.IsEmpty() {
		return
	}
	e.ensureTransform()
	e.emit(StrokePath{Base: Base{e.rec}, Path: p, Pen: pen, Mix: e.dc.rop2})
}

// shape draws a closed shape: the box-adjusted fill, then the shifted stroke.
// Inside a path bracket the fill geometry joins the path instead.
func (e *emfInterp) shape(fill, stroke Outline, rule FillRule, doFill, shift bool) {
	if e.br.open {
		e.addToBracket(fill)
		return
	}
	if doFill {
		e.fill(fill, rule)
	}
	if shift {
		stroke = e.strokeShift(stroke)
	}
	e.stroke(stroke)
}

// addToBracket appends path figures (logical units) to the open path,
// converted to device units.
func (e *emfInterp) addToBracket(p Outline) {
	if p.IsEmpty() {
		return
	}
	e.br.b.AddPath(p.Transform(e.total()))
}

func rectFigure(r Rect) Outline {
	pb := newOutlineBuilder(8)
	pb.Rect(r.Left, r.Top, r.Right, r.Bottom)
	p, _ := pb.buildOnce()
	return p
}

const kappa = 0.5522847498307936

func ellipseFigure(r Rect) Outline {
	r = r.Normalized()
	cx, cy := (r.Left+r.Right)/2, (r.Top+r.Bottom)/2
	rx, ry := (r.Right-r.Left)/2, (r.Bottom-r.Top)/2
	kx, ky := rx*kappa, ry*kappa
	pb := newOutlineBuilder(16)
	pb.MoveTo(pt(r.Right, cy))
	pb.CubicTo(pt(r.Right, cy+ky), pt(cx+kx, r.Bottom), pt(cx, r.Bottom))
	pb.CubicTo(pt(cx-kx, r.Bottom), pt(r.Left, cy+ky), pt(r.Left, cy))
	pb.CubicTo(pt(r.Left, cy-ky), pt(cx-kx, r.Top), pt(cx, r.Top))
	pb.CubicTo(pt(cx+kx, r.Top), pt(r.Right, cy-ky), pt(r.Right, cy))
	pb.Close()
	p, _ := pb.buildOnce()
	return p
}

func roundRectFigure(r Rect, cw, ch float64) Outline {
	r = r.Normalized()
	rx, ry := math.Abs(cw)/2, math.Abs(ch)/2
	rx, ry = math.Min(rx, r.Width()/2), math.Min(ry, r.Height()/2)
	if rx <= 0 || ry <= 0 {
		return rectFigure(r)
	}
	kx, ky := rx*kappa, ry*kappa
	pb := newOutlineBuilder(32)
	pb.MoveTo(pt(r.Left+rx, r.Top))
	pb.LineTo(pt(r.Right-rx, r.Top))
	pb.CubicTo(pt(r.Right-rx+kx, r.Top), pt(r.Right, r.Top+ry-ky), pt(r.Right, r.Top+ry))
	pb.LineTo(pt(r.Right, r.Bottom-ry))
	pb.CubicTo(pt(r.Right, r.Bottom-ry+ky), pt(r.Right-rx+kx, r.Bottom), pt(r.Right-rx, r.Bottom))
	pb.LineTo(pt(r.Left+rx, r.Bottom))
	pb.CubicTo(pt(r.Left+rx-kx, r.Bottom), pt(r.Left, r.Bottom-ry+ky), pt(r.Left, r.Bottom-ry))
	pb.LineTo(pt(r.Left, r.Top+ry))
	pb.CubicTo(pt(r.Left, r.Top+ry-ky), pt(r.Left+rx-kx, r.Top), pt(r.Left+rx, r.Top))
	pb.Close()
	p, _ := pb.buildOnce()
	return p
}

func (e *emfInterp) boxShape(typ int) {
	r := e.rectAt(8)
	fb := e.inclusiveBox(r)
	rn := r.Normalized()
	shift := true
	if h, _, ok := e.devPixel(); e.exclusive && ok {
		// A WMF box already excludes its far edges: the stroke runs half a
		// device pixel inside it on every side.
		h = pt(math.Abs(h.X), math.Abs(h.Y))
		rn = Rect{rn.Left + h.X, rn.Top + h.Y, rn.Right - h.X, rn.Bottom - h.Y}
		shift = false
	}
	if e.dc.pen.pen.style&0xF == 6 && !e.dc.pen.pen.ext && e.dc.pen.pen.width > 1 {
		// PS_INSIDEFRAME: the stroke lies inside the filled box.
		h := e.dc.pen.pen.width / 2
		rn = Rect{fb.Left + h, fb.Top + h, fb.Right - h, fb.Bottom - h}
		shift = false
	}
	if e.dc.rop2 != MixCopyPen {
		// With a raster operation other than copy the brush stays out from
		// under the overlap of a wide pen: the fill is the stroke box less
		// half the pen width.
		if pen, ok := e.penSpec(); ok && !pen.IsCosmetic {
			h, _, _ := e.devPixel()
			if !shift {
				h = Point{}
			}
			hw := pen.Width / 2
			fb = Rect{rn.Left + h.X + hw, rn.Top + h.Y + hw, rn.Right + h.X - hw, rn.Bottom + h.Y - hw}
		}
	}
	switch typ {
	case emrRectangle:
		e.shape(rectFigure(fb), rectFigure(rn), NonZero, true, shift)
	case emrEllipse:
		e.shape(ellipseFigure(fb), ellipseFigure(rn), NonZero, true, shift)
	case emrRoundRect:
		cw, ch := float64(e.i32(24)), float64(e.i32(28))
		e.shape(roundRectFigure(fb, cw, ch), roundRectFigure(rn, cw, ch), NonZero, true, shift)
	}
}

// maxArcSweep is the longest sweep one arc is built for: 16 full turns.
const maxArcSweep = 32 * math.Pi

// arcSegments appends the cubic Béziers of an elliptical arc to pb, from
// parametric angle a0 sweeping by sweep radians (positive is clockwise on
// screen, y down). The pen is assumed to be at the arc's start.
//
// The sweep of ANGLEARC and similar records is a 32-bit float the file
// controls: a non-finite value draws nothing and a huge one is cut to 16 full
// turns, which paints the same curve over itself, so the work follows the
// record and not the number it holds.
func arcSegments(pb *OutlineBuilder, cx, cy, rx, ry, a0, sweep float64) {
	if math.IsNaN(sweep) || math.IsInf(sweep, 0) || math.IsNaN(a0) || math.IsInf(a0, 0) {
		return
	}
	sweep = max(-maxArcSweep, min(maxArcSweep, sweep))
	n := int(math.Ceil(math.Abs(sweep)/(math.Pi/2) - 1e-9))
	if n < 1 {
		n = 1
	}
	d := sweep / float64(n)
	k := 4.0 / 3.0 * math.Tan(d/4)
	a := a0
	for i := 0; i < n && pb.Err() == nil; i++ {
		b := a + d
		c1, s1 := math.Cos(a), math.Sin(a)
		c2, s2 := math.Cos(b), math.Sin(b)
		pb.CubicTo(
			pt(cx+rx*(c1-k*s1), cy+ry*(s1+k*c1)),
			pt(cx+rx*(c2+k*s2), cy+ry*(s2-k*c2)),
			pt(cx+rx*c2, cy+ry*s2))
		a = b
	}
}

// arcParams converts the start and end points of an ARC record to the
// parametric start angle and the sweep for the current arc direction.
func (e *emfInterp) arcParams(r Rect, ps, pe Point) (cx, cy, rx, ry, a0, sweep float64) {
	r = r.Normalized()
	cx, cy = (r.Left+r.Right)/2, (r.Top+r.Bottom)/2
	rx, ry = r.Width()/2, r.Height()/2
	ang := func(p Point) float64 {
		if rx == 0 || ry == 0 {
			return 0
		}
		return math.Atan2((p.Y-cy)/ry, (p.X-cx)/rx)
	}
	as, ae := ang(ps), ang(pe)
	if e.dc.arcDir == 2 {
		sweep = math.Mod(ae-as, 2*math.Pi)
		if sweep <= 0 {
			sweep += 2 * math.Pi
		}
	} else {
		sweep = -math.Mod(as-ae, 2*math.Pi)
		if sweep >= 0 {
			sweep -= 2 * math.Pi
		}
	}
	return cx, cy, rx, ry, as, sweep
}

func (e *emfInterp) arcShape(typ int) {
	r := e.rectAt(8)
	ps, pe := e.pt(24), e.pt(32)
	cx, cy, rx, ry, a0, sweep := e.arcParams(r, ps, pe)
	start := pt(cx+rx*math.Cos(a0), cy+ry*math.Sin(a0))
	end := pt(cx+rx*math.Cos(a0+sweep), cy+ry*math.Sin(a0+sweep))
	pb := newOutlineBuilder(64)
	switch typ {
	case emrArc, emrChord, emrPie:
		pb.MoveTo(start)
		arcSegments(pb, cx, cy, rx, ry, a0, sweep)
		if typ == emrPie {
			pb.LineTo(pt(cx, cy))
		}
		if typ != emrArc {
			pb.Close()
		}
		p, _ := pb.Build()
		if e.br.open {
			e.addToBracket(p)
			return
		}
		if typ == emrArc {
			e.stroke(e.strokeShift(p))
		} else {
			e.fill(p, NonZero)
			e.stroke(e.strokeShift(p))
		}
	case emrArcTo:
		from := e.dc.pos
		if e.br.open {
			t := e.total()
			if !e.br.b.HasCurrentPoint() {
				e.br.b.MoveTo(t.Apply(from))
			}
			pb.MoveTo(start)
			arcSegments(pb, cx, cy, rx, ry, a0, sweep)
			p, _ := pb.Build()
			// join the arc to the figure with a line to its start
			e.br.b.LineTo(t.Apply(start))
			e.br.b.AddPath(Outline{verbs: p.verbs[1:], pts: p.pts[1:]}.Transform(t))
		} else {
			pb.MoveTo(from).LineTo(start)
			arcSegments(pb, cx, cy, rx, ry, a0, sweep)
			p, _ := pb.Build()
			e.stroke(e.strokeShift(p))
		}
		e.dc.pos = end
	}
}

func (e *emfInterp) angleArc() {
	c := e.pt(8)
	r := float64(e.u32(16))
	a0 := e.f32(20) * math.Pi / 180
	sw := e.f32(24) * math.Pi / 180
	// counter-clockwise angles with y down: the point is (cx + r cos, cy - r sin)
	start := pt(c.X+r*math.Cos(a0), c.Y-r*math.Sin(a0))
	end := pt(c.X+r*math.Cos(a0+sw), c.Y-r*math.Sin(a0+sw))
	pb := newOutlineBuilder(64)
	from := e.dc.pos
	if e.br.open {
		t := e.total()
		if !e.br.b.HasCurrentPoint() {
			e.br.b.MoveTo(t.Apply(from))
		}
		pb.MoveTo(start)
		arcSegments(pb, c.X, c.Y, r, r, -a0, -sw)
		p, _ := pb.Build()
		e.br.b.LineTo(t.Apply(start))
		e.br.b.AddPath(Outline{verbs: p.verbs[1:], pts: p.pts[1:]}.Transform(t))
	} else {
		pb.MoveTo(from).LineTo(start)
		arcSegments(pb, c.X, c.Y, r, r, -a0, -sw)
		p, _ := pb.Build()
		e.stroke(e.strokeShift(p))
	}
	e.dc.pos = end
}

// readPoints reads n points of 32 or 16 bits at o.
func (e *emfInterp) readPoints(o, n int, small bool) []Point {
	size := 8
	if small {
		size = 4
	}
	if n < 0 || !e.has(o, n*size) {
		return nil
	}
	if !e.addWork(int64(n)) {
		return nil
	}
	pts := make([]Point, n)
	for i := range pts {
		if small {
			pts[i] = pt(float64(int16(le16(e.rbuf, o+4*i))), float64(int16(le16(e.rbuf, o+4*i+2))))
		} else {
			pts[i] = e.pt(o + 8*i)
		}
	}
	return pts
}

func (e *emfInterp) poly(typ int, small bool) {
	n := int(e.u32(24))
	if n > e.lim.MaxPathPoints {
		e.warn("polygon has more points than the path limit; it is skipped")
		return
	}
	pts := e.readPoints(28, n, small)
	if pts == nil && n != 0 {
		e.warn("point list lies outside its record; the record is skipped")
		return
	}
	if len(pts) == 0 {
		return
	}
	if e.br.open {
		e.polyInBracket(typ, pts)
		return
	}
	pb := newOutlineBuilder(len(pts)*3 + 8)
	switch typ {
	case emrPolyline, emrPolygon:
		pb.MoveTo(pts[0])
		for _, p := range pts[1:] {
			pb.LineTo(p)
		}
		path, _ := pb.Build()
		if typ == emrPolygon {
			pb.Close()
			path, _ = pb.Build()
			e.fill(path, e.fillRule())
		}
		e.stroke(e.strokeShift(path))
	case emrPolylineTo:
		pb.MoveTo(e.dc.pos)
		for _, p := range pts {
			pb.LineTo(p)
		}
		path, _ := pb.Build()
		e.stroke(e.strokeShift(path))
		e.dc.pos = pts[len(pts)-1]
	case emrPolyBezier:
		pb.MoveTo(pts[0])
		bezierPoints(pb, pts[1:])
		path, _ := pb.Build()
		e.stroke(e.strokeShift(path))
	case emrPolyBezierTo:
		pb.MoveTo(e.dc.pos)
		bezierPoints(pb, pts)
		path, _ := pb.Build()
		e.stroke(e.strokeShift(path))
		e.dc.pos = pts[len(pts)-1]
	}
}

func bezierPoints(pb *OutlineBuilder, pts []Point) {
	for i := 0; i+2 < len(pts); i += 3 {
		pb.CubicTo(pts[i], pts[i+1], pts[i+2])
	}
}

func (e *emfInterp) polyInBracket(typ int, pts []Point) {
	t := e.total()
	b := e.br.b
	switch typ {
	case emrPolyline, emrPolygon:
		b.MoveTo(t.Apply(pts[0]))
		for _, p := range pts[1:] {
			b.LineTo(t.Apply(p))
		}
		if typ == emrPolygon {
			b.Close()
		}
	case emrPolylineTo:
		if !b.HasCurrentPoint() {
			b.MoveTo(t.Apply(e.dc.pos))
		}
		for _, p := range pts {
			b.LineTo(t.Apply(p))
		}
		e.dc.pos = pts[len(pts)-1]
	case emrPolyBezier:
		b.MoveTo(t.Apply(pts[0]))
		for i := 1; i+2 < len(pts); i += 3 {
			b.CubicTo(t.Apply(pts[i]), t.Apply(pts[i+1]), t.Apply(pts[i+2]))
		}
	case emrPolyBezierTo:
		if !b.HasCurrentPoint() {
			b.MoveTo(t.Apply(e.dc.pos))
		}
		for i := 0; i+2 < len(pts); i += 3 {
			b.CubicTo(t.Apply(pts[i]), t.Apply(pts[i+1]), t.Apply(pts[i+2]))
		}
		e.dc.pos = pts[len(pts)-1]
	}
}

func (e *emfInterp) polyPoly(typ int, small bool) {
	np, total := int(e.u32(24)), int(e.u32(28))
	if np < 0 || total < 0 || np > e.lim.MaxPathPoints || total > e.lim.MaxPathPoints || !e.has(32, 4*np) {
		e.warn("polygon counts are damaged; the record is skipped")
		return
	}
	counts := make([]int, np)
	sum := 0
	for i := range counts {
		counts[i] = int(e.u32(32 + 4*i))
		if counts[i] < 0 {
			e.warn("polygon counts are damaged; the record is skipped")
			return
		}
		sum += counts[i]
		if sum > total {
			e.warn("polygon counts exceed the point count; the record is skipped")
			return
		}
	}
	pts := e.readPoints(32+4*np, total, small)
	if pts == nil && total != 0 {
		e.warn("point list lies outside its record; the record is skipped")
		return
	}
	pb := newOutlineBuilder(total + np + 8)
	closed := typ == emrPolyPolygon
	i := 0
	for _, c := range counts {
		if c == 0 {
			continue
		}
		pb.MoveTo(pts[i])
		for _, p := range pts[i+1 : i+c] {
			pb.LineTo(p)
		}
		if closed {
			pb.Close()
		}
		i += c
	}
	path, _ := pb.Build()
	if e.br.open {
		e.addToBracket(path)
		return
	}
	if closed {
		e.fill(path, e.fillRule())
	}
	e.stroke(e.strokeShift(path))
}

func (e *emfInterp) polyDraw(small bool) {
	n := int(e.u32(24))
	if n < 0 || n > e.lim.MaxPathPoints {
		e.warn("polydraw has too many points; the record is skipped")
		return
	}
	pts := e.readPoints(28, n, small)
	ptSize := 8
	if small {
		ptSize = 4
	}
	if (pts == nil && n != 0) || !e.has(28+n*ptSize, n) {
		e.warn("polydraw data lies outside its record; the record is skipped")
		return
	}
	types := e.rbuf[28+n*ptSize : 28+n*ptSize+n]
	t := e.total()
	pb := newOutlineBuilder(n*3 + 8)
	open := e.br.open
	b := pb
	if open {
		b = e.br.b
	}
	cur := e.dc.pos
	conv := func(p Point) Point {
		if open {
			return t.Apply(p)
		}
		return p
	}
	started := b.HasCurrentPoint()
	if !started {
		b.MoveTo(conv(cur))
	}
	for i := 0; i < n; i++ {
		switch types[i] &^ 1 {
		case 6: // PT_MOVETO
			b.MoveTo(conv(pts[i]))
			cur = pts[i]
		case 2: // PT_LINETO
			b.LineTo(conv(pts[i]))
			cur = pts[i]
		case 4: // PT_BEZIERTO, three points at a time
			if i+2 < n {
				b.CubicTo(conv(pts[i]), conv(pts[i+1]), conv(pts[i+2]))
				cur = pts[i+2]
				if types[i+2]&1 != 0 {
					b.Close()
				}
				i += 2
				continue
			}
		}
		if types[i]&1 != 0 {
			b.Close()
		}
	}
	e.dc.pos = cur
	if !open {
		path, _ := pb.Build()
		e.stroke(e.strokeShift(path))
	}
}

// ---------------------------------------------------------------- paths and clips

// paintPath fills and/or strokes the path bracket's path, which holds device
// units, so it is drawn under an identity transform inside its own save.
func (e *emfInterp) paintPath(typ int) {
	if e.br.open {
		e.br.open = false
	}
	if e.br.b == nil {
		return
	}
	path, err := e.br.b.Build()
	e.br = pathBracket{}
	if err != nil {
		e.warn("path has more points than the path limit; it is skipped")
		return
	}
	if path.IsEmpty() {
		return
	}
	e.save()
	e.setTransform(Identity)
	if typ == emrFillPath || typ == emrStrokeAndFillPath {
		if br := e.brushSpec(e.dc.brush.brush); br != nil {
			e.emit(FillPath{Base: Base{e.rec}, Path: path, Rule: e.fillRule(), Paint: br, Mix: e.dc.rop2})
		}
	}
	if typ == emrStrokePath || typ == emrStrokeAndFillPath {
		if pen, ok := e.penSpec(); ok {
			t := e.total()
			if !pen.IsCosmetic {
				s := math.Sqrt(math.Abs(t[0]*t[3] - t[1]*t[2]))
				pen.Width *= s
				for i := range pen.Dashes {
					pen.Dashes[i] *= s
				}
			}
			sp := path
			if _, _, ok := e.devPixel(); ok {
				sp = path.Transform(Matrix{1, 0, 0, 1, 0.5, 0.5})
			}
			e.emit(StrokePath{Base: Base{e.rec}, Path: sp, Pen: pen, Mix: e.dc.rop2})
		}
	}
	e.restore()
}

func clipModeOf(m int) (ClipMode, bool) {
	switch m {
	case 1:
		return ClipIntersect, true
	case 2:
		return ClipUnion, true
	case 3:
		return ClipXor, true
	case 4:
		return ClipExclude, true
	case 5:
		return ClipReplace, true
	}
	return 0, false
}

func (e *emfInterp) selectClipPath(mode int) {
	if e.br.open {
		e.br.open = false
	}
	if e.br.b == nil {
		e.warn("SelectClipPath without a path; the clip is unchanged")
		return
	}
	path, _ := e.br.b.Build()
	e.br = pathBracket{}
	if path.IsEmpty() {
		return // GDI fails the call and leaves the clip as it is
	}
	m, ok := clipModeOf(mode)
	if !ok {
		e.warn("SelectClipPath mode is not valid; the clip is unchanged")
		return
	}
	e.emit(Clip{Base: Base{e.rec}, Mode: m, Path: path, Rule: e.fillRule()})
}

func (e *emfInterp) clipRect(typ int) {
	r := e.rectAt(8).Normalized()
	t := e.total()
	p := rectFigure(r).Transform(t)
	mode := ClipIntersect
	if typ == emrExcludeClipRect {
		mode = ClipExclude
	}
	e.emit(Clip{Base: Base{e.rec}, Mode: mode, Path: p, Rule: NonZero})
}
