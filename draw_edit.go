package oneimage

import (
	"fmt"
	"image/color"
)

// DrawLine strokes the straight line from one point to another.
func (p *Pixmap) DrawLine(pen Pen, from, to Vec2, opts ...DrawOption) error {
	path, err := PolylinePath([]Vec2{from, to})
	if err != nil {
		return err
	}
	return p.StrokePath(pen, path, opts...)
}

// DrawPolyline strokes the open figure through the points.
func (p *Pixmap) DrawPolyline(pen Pen, points []Vec2, opts ...DrawOption) error {
	path, err := PolylinePath(points)
	if err != nil {
		return err
	}
	return p.StrokePath(pen, path, opts...)
}

// DrawPolygon strokes the closed figure through the points.
func (p *Pixmap) DrawPolygon(pen Pen, points []Vec2, opts ...DrawOption) error {
	path, err := PolygonPath(points)
	if err != nil {
		return err
	}
	return p.StrokePath(pen, path, opts...)
}

// DrawBeziers strokes a chain of cubic Béziers: the first point, then three
// points (two controls and an end) for every curve; points left over are
// ignored.
func (p *Pixmap) DrawBeziers(pen Pen, points []Vec2, opts ...DrawOption) error {
	var b PathBuilder
	if len(points) >= 4 {
		b.MoveTo(points[0].X, points[0].Y)
		for i := 1; i+2 < len(points); i += 3 {
			b.CubicTo(points[i].X, points[i].Y, points[i+1].X, points[i+1].Y, points[i+2].X, points[i+2].Y)
		}
	}
	path, err := b.Path()
	if err != nil {
		return err
	}
	return p.StrokePath(pen, path, opts...)
}

// DrawRect strokes the outline of a rectangle.
func (p *Pixmap) DrawRect(pen Pen, x, y, w, h float64, opts ...DrawOption) error {
	path, err := RectPath(x, y, w, h)
	if err != nil {
		return err
	}
	return p.StrokePath(pen, path, opts...)
}

// DrawEllipse strokes the outline of an ellipse.
func (p *Pixmap) DrawEllipse(pen Pen, cx, cy, rx, ry float64, opts ...DrawOption) error {
	path, err := EllipsePath(cx, cy, rx, ry)
	if err != nil {
		return err
	}
	return p.StrokePath(pen, path, opts...)
}

// Edit returns a copy of the image in which fn has changed every frame. fn
// receives each frame as a Pixmap it may draw on freely; the receiver and its
// frames are never modified. Frames keep their delays, and the metadata is
// carried over. Every frame is drawn in its own pixel grid, so an animation
// survives the edit. The first error stops the work and is returned.
func (m *Image) Edit(fn func(frame *Pixmap) error) (*Image, error) {
	if m == nil || len(m.Frames) == 0 {
		return nil, fmt.Errorf("%w: image without frames", ErrOperation)
	}
	out := *m
	out.Frames = make([]Frame, len(m.Frames))
	for i, f := range m.Frames {
		pm := FromImage(f.Image)
		if pm == nil {
			return nil, errNoPixels()
		}
		pm = pm.Clone()
		if err := fn(pm); err != nil {
			return nil, err
		}
		out.Frames[i] = Frame{Image: pm, Delay: f.Delay}
	}
	return &out, nil
}

// FillPath is [Pixmap.FillPath] on every frame of a copy of the image.
func (m *Image) FillPath(brush Brush, path Path, opts ...DrawOption) (*Image, error) {
	return m.Edit(func(p *Pixmap) error { return p.FillPath(brush, path, opts...) })
}

// StrokePath is [Pixmap.StrokePath] on every frame of a copy of the image.
func (m *Image) StrokePath(pen Pen, path Path, opts ...DrawOption) (*Image, error) {
	return m.Edit(func(p *Pixmap) error { return p.StrokePath(pen, path, opts...) })
}

// FillColor is [Pixmap.FillColor] on every frame of a copy of the image.
func (m *Image) FillColor(c color.NRGBA, opts ...DrawOption) (*Image, error) {
	return m.Edit(func(p *Pixmap) error { return p.FillColor(c, opts...) })
}

// ClearColor is [Pixmap.ClearColor] on every frame of a copy of the image.
func (m *Image) ClearColor(c color.NRGBA) (*Image, error) {
	return m.Edit(func(p *Pixmap) error { return p.ClearColor(c) })
}

// ClipPath is [Pixmap.ClipPath] on every frame of a copy of the image.
func (m *Image) ClipPath(path Path, fn func(*Pixmap) (*Pixmap, error), opts ...DrawOption) (*Image, error) {
	return m.Edit(func(p *Pixmap) error { return p.ClipPath(path, fn, opts...) })
}
