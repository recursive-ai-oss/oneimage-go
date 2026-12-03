package svg

import (
	"bytes"
	"image"
	"testing"
)

// A large render is drawn in bands side by side; it must equal the render made
// from strips small enough to be drawn in one piece.
func TestBandedRenderEqualsStrips(t *testing.T) {
	doc := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 300 200" width="300" height="200">
<defs>
<linearGradient id="g"><stop offset="0" stop-color="#f80"/><stop offset="1" stop-color="#08f"/></linearGradient>
<radialGradient id="rg" cx=".3" cy=".4" r=".6"><stop offset="0" stop-color="#fff"/><stop offset="1" stop-color="#103"/></radialGradient>
<pattern id="p" width="12" height="12" patternUnits="userSpaceOnUse"><circle cx="6" cy="6" r="4" fill="#c33"/></pattern>
<filter id="b" x="-20%" y="-20%" width="140%" height="140%"><feGaussianBlur stdDeviation="4"/><feOffset dx="6" dy="9"/></filter>
<filter id="t"><feTurbulence baseFrequency=".05" numOctaves="2" seed="5"/></filter>
<clipPath id="c"><circle cx="150" cy="100" r="90"/></clipPath>
<mask id="m"><rect width="300" height="200" fill="url(#g)"/></mask>
<marker id="mk" markerWidth="6" markerHeight="6" refX="3" refY="3"><rect width="6" height="6" fill="#0a0"/></marker>
</defs>
<rect width="300" height="200" fill="url(#g)" clip-path="url(#c)"/>
<rect x="20" y="20" width="260" height="160" fill="url(#p)" mask="url(#m)"/>
<path d="M10 190 C 60 10 240 10 290 190" fill="none" stroke="#000" stroke-width="7" stroke-linejoin="miter" stroke-miterlimit="12" stroke-dasharray="11 5" marker-mid="url(#mk)"/>
<circle cx="60" cy="60" r="30" fill="url(#rg)" opacity=".7" filter="url(#b)"/>
<g opacity=".6"><rect x="150" y="90" width="120" height="90" fill="#0a0"/><polyline points="140,100 200,20 260,100" fill="none" stroke="#a00" stroke-width="14" stroke-linejoin="miter"/></g>
<rect x="190" y="130" width="90" height="60" filter="url(#t)"/>
<path d="M0 100 L300 100" stroke="#00f" stroke-width="3" transform="rotate(20 150 100)"/>
</svg>`
	d, err := Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range [][2]int{{600, 400}, {451, 307}} {
		w, h := size[0], size[1]
		if w*h < svgBandMinPixels {
			t.Fatalf("%dx%d would not be banded", w, h)
		}
		whole, err := d.Render(w, h)
		if err != nil {
			t.Fatal(err)
		}
		const strip = 40
		for y := 0; y < h; y += strip {
			r := image.Rect(0, y, w, min(y+strip, h))
			if r.Dx()*r.Dy() >= svgBandMinPixels {
				t.Fatal("strip too large")
			}
			part, err := d.RenderRegion(w, h, r)
			if err != nil {
				t.Fatal(err)
			}
			for row := 0; row < r.Dy(); row++ {
				a := part.Pix8[row*part.Stride : row*part.Stride+4*w]
				o := (y + row) * whole.Stride
				if !bytes.Equal(a, whole.Pix8[o:o+4*w]) {
					t.Fatalf("%dx%d: strip at %d differs from the banded render in row %d", w, h, y, row)
				}
			}
		}
	}
}
