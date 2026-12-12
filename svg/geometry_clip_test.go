package svg

import (
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/oneimage"
)

// The documents below are the inputs the CSS and compositing specifications
// describe for each feature; every pixel checked is arithmetic on the document.

func geoDoc(w, h int, body string) string {
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="%d" height="%d">`, w, h) + body + `</svg>`
}

func wantPixel(t *testing.T, pm *oneimage.Pixmap, x, y int, want [4]uint8, what string) {
	t.Helper()
	if got := px(t, pm, x, y); got != want {
		t.Errorf("%s: pixel (%d,%d) = %v, want %v", what, x, y, got, want)
	}
}

var (
	geoNone   = [4]uint8{}
	geoGreen  = [4]uint8{0, 128, 0, 255}
	geoBlue   = [4]uint8{0, 0, 255, 255}
	geoPurple = [4]uint8{128, 0, 128, 255}
)

func TestCSSGeometryPropertiesSizeAndPlaceShapes(t *testing.T) {
	// A rect with no size attributes is drawn at the size CSS gives it.
	pm := renderOK(t, geoDoc(120, 120, `<rect style="width:100px;height:100px;fill:purple"/>`), 120, 120)
	wantPixel(t, pm, 50, 50, geoPurple, "style width and height")
	wantPixel(t, pm, 110, 50, geoNone, "outside the styled rect")

	pm = renderOK(t, geoDoc(200, 200, `
<rect style="x:10px;y:10px;width:60px;height:40px" fill="green"/>
<rect style="x:110px;y:10px;width:80px;height:80px;rx:40px;ry:40px" fill="green"/>
<circle style="cx:50px;cy:150px;r:40px" fill="green"/>
<ellipse style="cx:150px;cy:150px;rx:40px;ry:25px" fill="green"/>`), 200, 200)
	wantPixel(t, pm, 40, 30, geoGreen, "rect x, y, width, height")
	wantPixel(t, pm, 75, 30, geoNone, "right of the rect")
	wantPixel(t, pm, 150, 50, geoGreen, "rounded rect centre")
	wantPixel(t, pm, 111, 11, geoNone, "rx and ry round the corner")
	wantPixel(t, pm, 50, 150, geoGreen, "circle cx, cy, r")
	wantPixel(t, pm, 5, 150, geoNone, "outside the circle")
	wantPixel(t, pm, 150, 150, geoGreen, "ellipse centre")
	wantPixel(t, pm, 150, 120, geoNone, "above the ellipse's ry")
}

func TestCSSGeometryPropertiesCascade(t *testing.T) {
	doc := geoDoc(200, 60, `<style>#b{width:30px} #c{width:25px !important}</style>
<rect x="10" y="10" width="10" height="10" style="width:40px;height:30px" fill="green"/>
<rect id="b" x="60" y="10" width="50" height="30" style="width:20px" fill="green"/>
<rect id="c" x="90" y="10" height="30" style="width:60px" fill="green"/>
<rect x="130" y="10" width="25" height="30" style="width:abc;height:30" fill="green"/>
<rect x="170" y="10" width="20" height="30" style="width:auto" fill="green"/>`)
	pm := renderOK(t, doc, 200, 60)
	wantPixel(t, pm, 45, 35, geoGreen, "style beats the attribute")
	wantPixel(t, pm, 55, 35, geoNone, "past the styled width")
	wantPixel(t, pm, 70, 25, geoGreen, "a style attribute beats a style sheet rule")
	wantPixel(t, pm, 85, 25, geoNone, "past the style attribute's width")
	wantPixel(t, pm, 100, 25, geoGreen, "an important rule beats the style attribute")
	wantPixel(t, pm, 120, 25, geoNone, "past the important width")
	wantPixel(t, pm, 140, 25, geoGreen, "an invalid declaration leaves the attribute")
	wantPixel(t, pm, 180, 25, geoNone, "width:auto is 0 for a rect")
}

func TestCSSGeometryPropertiesElementScope(t *testing.T) {
	// width and height are properties of rect, image and the outermost svg: a
	// nested svg keeps its attributes. x and y do apply to a nested svg.
	doc := geoDoc(120, 60, `<svg style="x:60px;y:10px;width:10px;height:10px" width="40" height="40" viewBox="0 0 40 40"><rect width="100" height="100" fill="blue"/></svg>`)
	pm := renderOK(t, doc, 120, 60)
	wantPixel(t, pm, 90, 30, geoBlue, "nested svg placed by CSS x and y, sized by attributes")
	wantPixel(t, pm, 105, 30, geoNone, "clipped to the nested viewport")
	// A group takes no geometry properties; its children are not resized.
	pm = renderOK(t, geoDoc(60, 60, `<g style="width:10px;x:30px"><rect width="40" height="40" fill="blue"/></g>`), 60, 60)
	wantPixel(t, pm, 35, 35, geoBlue, "geometry properties do not apply to g")
	// The outermost svg is sized by CSS.
	d, err := Parse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" style="width:60px;height:40px"><rect width="100%" height="100%" fill="green"/></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	if w, h := d.Size(); w != 60 || h != 40 {
		t.Errorf("document size = %v x %v, want 60 x 40", w, h)
	}
}

func TestMixBlendModeOnSVGChildren(t *testing.T) {
	// Red multiplied with the aqua below it is black, inside the document's own isolated group.
	doc := geoDoc(400, 400, `<rect width="100" height="100" fill="aqua"/><rect width="100" height="100" fill="red" style="mix-blend-mode:multiply"/>`)
	pm := renderOK(t, doc, 400, 400)
	wantPixel(t, pm, 50, 50, [4]uint8{0, 0, 0, 255}, "multiply of red and aqua")
	wantPixel(t, pm, 150, 50, geoNone, "nothing outside")
	// Over a transparent backdrop the source is drawn as it is.
	pm = renderOK(t, geoDoc(20, 20, `<rect width="20" height="20" fill="red" style="mix-blend-mode:multiply"/>`), 20, 20)
	wantPixel(t, pm, 10, 10, [4]uint8{255, 0, 0, 255}, "blend over a transparent backdrop")
	// mix-blend-mode is a CSS property only; as an attribute it has no effect.
	doc = geoDoc(100, 100, `<rect width="100" height="100" fill="aqua"/><rect width="100" height="100" fill="red" mix-blend-mode="multiply"/>`)
	wantPixel(t, renderOK(t, doc, 100, 100), 50, 50, [4]uint8{255, 0, 0, 255}, "attribute is not a presentation attribute")
}

func TestClipPathPathOnContainerUsesBoxOrigin(t *testing.T) {
	// path() coordinates start at the reference box's origin: the group's
	// bounding box begins at y = -100, so the clip covers user y 0 to 100.
	doc := `<svg xmlns="http://www.w3.org/2000/svg" width="200" height="300" viewBox="0 -100 200 300">
<g style="clip-path:path('M0 100h100v100h-100z')"><rect y="-100" width="100" height="300" fill="red"/><rect width="100" height="100" fill="green"/></g></svg>`
	pm := renderOK(t, doc, 200, 300)
	wantPixel(t, pm, 50, 150, geoGreen, "inside the clip")
	wantPixel(t, pm, 50, 50, geoNone, "above the clip")
	wantPixel(t, pm, 50, 250, geoNone, "below the clip")
	wantPixel(t, pm, 150, 150, geoNone, "right of the clip")
}

func TestClipPathViewBoxPercentages(t *testing.T) {
	// 25% of sqrt((200^2 + 200^2) / 2) is 50; the centre is 10px up and left of the middle.
	doc := geoDoc(200, 200, `<rect x="20" y="20" width="135" height="135" fill="blue" clip-path="circle(25% at calc(50% - 10px) calc(50% - 10px)) view-box"/>`)
	pm := renderOK(t, doc, 200, 200)
	wantPixel(t, pm, 90, 90, geoBlue, "circle centre")
	wantPixel(t, pm, 90, 45, geoBlue, "just inside the radius")
	wantPixel(t, pm, 90, 35, geoNone, "outside the radius")
	wantPixel(t, pm, 25, 25, geoNone, "corner of the rect, outside the circle")
	// The view-box sits at the origin of the user coordinate system, whatever the viewBox's own corner.
	doc = `<svg xmlns="http://www.w3.org/2000/svg" width="200" height="200" viewBox="50 50 100 100"><rect x="60" y="60" width="80" height="80" fill="green" style="clip-path:inset(20px) view-box"/></svg>`
	pm = renderOK(t, doc, 200, 200)
	wantPixel(t, pm, 40, 40, geoGreen, "inside inset(20px) of the 100 x 100 box")
	wantPixel(t, pm, 80, 80, geoNone, "past user 80")
}

func TestClipPathBasicShapesAndBoxes(t *testing.T) {
	type tc struct {
		clip    string
		in, out [2]int
	}
	// A 60 x 60 green rect at 20, 20 with a 20 wide stroke around it, in a 100 x 100 viewport.
	cases := []tc{
		{"inset(10px 20px 5px 0)", [2]int{40, 50}, [2]int{70, 50}},
		{"circle(25px at 30px 30px)", [2]int{50, 50}, [2]int{50, 80}},
		{"ellipse(30px 20px at 50% 50%)", [2]int{75, 50}, [2]int{50, 75}},
		{"polygon(0 0, 100% 0, 100% 100%)", [2]int{70, 30}, [2]int{30, 70}},
		{"path('M10 10h40v40h-40z')", [2]int{40, 40}, [2]int{75, 75}},
		{"rect(10px 50px 50px 10px)", [2]int{40, 40}, [2]int{75, 75}},
		{"xywh(10px 10px 40px 40px)", [2]int{40, 40}, [2]int{75, 75}},
		{"inset(10px round 15px)", [2]int{50, 50}, [2]int{31, 31}},
		{"circle(calc(10px + 25%) at calc(50% - 10px) calc(50% + 5px))", [2]int{40, 55}, [2]int{70, 40}},
		{"circle(farthest-side at left top)", [2]int{30, 30}, [2]int{75, 75}},
	}
	for _, c := range cases {
		doc := geoDoc(100, 100, `<rect x="20" y="20" width="60" height="60" fill="green" style="clip-path:`+c.clip+`"/>`)
		pm := renderOK(t, doc, 100, 100)
		wantPixel(t, pm, c.in[0], c.in[1], geoGreen, c.clip+" inside")
		wantPixel(t, pm, c.out[0], c.out[1], geoNone, c.clip+" outside")
	}
	// Reference boxes: inset(15px) against the stroke box (10..90), the fill box (20..80) or the viewport (0..100).
	boxes := map[string]int{"": 25, "stroke-box": 25, "border-box": 25, "fill-box": 35, "content-box": 35, "view-box": 15}
	for box, edge := range boxes {
		doc := geoDoc(100, 100, `<rect x="20" y="20" width="60" height="60" fill="green" stroke="blue" stroke-width="20" style="clip-path:inset(15px) `+box+`"/>`)
		pm := renderOK(t, doc, 100, 100)
		if p := px(t, pm, edge+1, 50); p[3] != 255 {
			t.Errorf("inside clip-path box %q: pixel (%d,50) = %v, want painted", box, edge+1, p)
		}
		wantPixel(t, pm, edge-1, 50, geoNone, "outside "+box)
	}
	// A geometry box on its own clips to the box.
	doc := geoDoc(100, 100, `<rect x="20" y="20" width="60" height="60" fill="green" stroke="blue" stroke-width="20" style="clip-path:fill-box"/>`)
	pm := renderOK(t, doc, 100, 100)
	wantPixel(t, pm, 15, 50, geoNone, "stroke outside the fill box is clipped")
	wantPixel(t, pm, 25, 50, geoBlue, "stroke inside the fill box stays")
	// An invalid value or an unknown reference clips nothing.
	for _, bad := range []string{"circle(-5px)", "polygon()", "inset()", "foo(10px)", "circle(10px) circle(20px)", "url(#missing)", "none"} {
		pm = renderOK(t, geoDoc(100, 100, `<rect x="20" y="20" width="60" height="60" fill="green" style="clip-path:`+bad+`"/>`), 100, 100)
		wantPixel(t, pm, 25, 25, geoGreen, "invalid clip-path "+bad)
	}
	// The presentation attribute works, and the style property beats it.
	pm = renderOK(t, geoDoc(100, 100, `<rect x="20" y="20" width="60" height="60" fill="green" clip-path="inset(10px)"/>`), 100, 100)
	wantPixel(t, pm, 25, 25, geoNone, "clip-path attribute")
	pm = renderOK(t, geoDoc(100, 100, `<rect x="20" y="20" width="60" height="60" fill="green" clip-path="inset(10px)" style="clip-path:none"/>`), 100, 100)
	wantPixel(t, pm, 25, 25, geoGreen, "style beats the clip-path attribute")
}

func TestClipPathShapeParsing(t *testing.T) {
	for _, v := range []string{"circle(50%) view-box", "view-box circle(50%)", "stroke-box", "inset(1px 2px round 3px / 4px)", "polygon(nonzero, 0 0, 1px 1px, 2px 0)",
		"path(evenodd, 'M0 0h1v1z')", "ellipse(closest-side farthest-side at 10% 20%)", "xywh(1px 2px 3px 4px)", "content-box"} {
		if _, ok := parseClipShape(v); !ok {
			t.Errorf("parseClipShape(%q) rejected a valid value", v)
		}
	}
	for _, v := range []string{"", "none", "url(#a)", "circle(", "circle(1px))", "foo()", "fill-box fill-box", "circle() inset()", "'unterminated"} {
		if _, ok := parseClipShape(v); ok {
			t.Errorf("parseClipShape(%q) accepted an invalid value", v)
		}
	}
	st := &style{fontSize: 10}
	for in, want := range map[string]clipLP{
		"10px": {0, 10}, "50%": {50, 0}, "0": {0, 0}, "calc(50% - 10px)": {50, -10}, "calc(2 * (10px + 5%))": {10, 20},
		"calc(100% / 4)": {25, 0}, "2em": {0, 20},
	} {
		got, ok := parseClipLP(in, st)
		if !ok || got != want {
			t.Errorf("parseClipLP(%q) = %v, %v; want %v", in, got, ok, want)
		}
	}
	for _, in := range []string{"10", "calc(10px * 5px)", "calc(1px +2px)", "calc(1px / 0)", "calc(", "abc", strings.Repeat("calc(", 40) + "1px" + strings.Repeat(")", 40)} {
		if _, ok := parseClipLP(in, st); ok {
			t.Errorf("parseClipLP(%q) accepted an invalid value", in)
		}
	}
}

func TestClipPathTextUsesRawGlyphGeometry(t *testing.T) {
	// The clip is the glyph outlines: fill:none, the stroke and the text-shadow change nothing.
	doc := `<svg xmlns="http://www.w3.org/2000/svg" width="200" height="100"><clipPath id="c"><text x="30" y="50" style="font:50px/1 KitBox;fill:none;stroke:red;stroke-width:10px;text-shadow:grey 10px 10px">Hello</text></clipPath>
<rect width="200" height="100" fill="green" clip-path="url(#c)"/></svg>`
	pm := textRenderSized(t, doc, 200, 100)
	wantPixel(t, pm, 55, 30, geoGreen, "inside the H")
	wantPixel(t, pm, 100, 40, geoGreen, "inside the e")
	wantPixel(t, pm, 32, 30, geoNone, "the stroke does not widen the glyph")
	wantPixel(t, pm, 100, 20, geoNone, "above the x-height box of e")
	wantPixel(t, pm, 80, 55, geoNone, "the shadow offset is not a clip")
}

func textRenderSized(t testing.TB, doc string, w, h int) *oneimage.Pixmap {
	t.Helper()
	pm, err := Render([]byte(doc), w, h, textFont(t, "own/KitBox-Regular.ttf"))
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return pm
}

func TestFilterOnElementWithEmptyGeometryDrawsNothing(t *testing.T) {
	const f = `<filter id="f" filterUnits="userSpaceOnUse" x="0" y="0" width="100" height="100"><feFlood flood-color="red"/></filter>`
	doc := geoDoc(200, 200, f+`<rect x="10" y="10" width="0" height="0" filter="url(#f)"/><circle cx="40" cy="40" r="0" filter="url(#f)"/>
<ellipse cx="50" cy="50" rx="0" ry="20" filter="url(#f)"/><path d="" filter="url(#f)"/><polygon points="" filter="url(#f)"/>
<image x="10" y="10" width="10" height="0" filter="url(#f)"/>`)
	pm := renderOK(t, doc, 200, 200)
	for _, p := range [][2]int{{5, 5}, {50, 50}, {99, 99}, {15, 15}} {
		wantPixel(t, pm, p[0], p[1], geoNone, "filter on an empty element")
	}
	for _, el := range []string{`<rect x="10" y="10" height="10"/>`, `<rect x="10" y="10" width="10" height="0"/>`, `<ellipse cx="20" cy="20" rx="10" ry="0"/>`,
		`<image x="10" y="10" width="0" height="10" href="data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="/>`} {
		pm = renderOK(t, geoDoc(100, 100, f+strings.Replace(el, "/>", ` filter="url(#f)"/>`, 1)), 100, 100)
		wantPixel(t, pm, 50, 50, geoNone, "filter on "+el[:20])
	}
	// What has segments or points, or is a container, is still filtered.
	for _, el := range []string{`<rect x="10" y="10" width="20" height="20"/>`, `<path d="M10 10"/>`, `<polyline points="10,10"/>`, `<g/>`} {
		pm = renderOK(t, geoDoc(100, 100, f+strings.Replace(el, "/>", ` filter="url(#f)"/>`, 1)), 100, 100)
		wantPixel(t, pm, 50, 50, [4]uint8{255, 0, 0, 255}, "filter on "+el)
	}
}

// Past the miter limit, miter-clip cuts the miter at half the limit times the
// width from the vertex where plain miter bevels it away (SVG 2 section 13.5).
func TestStrokeLinejoinMiterClipCutsInsteadOfBevelling(t *testing.T) {
	draw := func(join string) *oneimage.Pixmap {
		doc := `<svg xmlns="http://www.w3.org/2000/svg" width="140" height="100"><path d="M10 50 L90 50 L10 56" fill="none" stroke="#000" stroke-width="10" stroke-miterlimit="4" stroke-linejoin="` + join + `"/></svg>`
		pm, err := Render([]byte(doc), 140, 100)
		if err != nil {
			t.Fatal(err)
		}
		return pm
	}
	miter, clip := draw("miter"), draw("miter-clip")
	// The vertex is at x=90; the clip line is 4*5 = 20 further on.
	wantPixel(t, clip, 105, 50, [4]uint8{0, 0, 0, 255}, "clipped miter reaches 15 past the vertex")
	wantPixel(t, clip, 109, 51, [4]uint8{0, 0, 0, 255}, "clipped miter still reaches 19 past the vertex")
	wantPixel(t, clip, 116, 51, geoNone, "clipped miter stops at 20 past the vertex")
	wantPixel(t, miter, 105, 50, geoNone, "a bevelled miter does not reach 15 past the vertex")
}

// shape() spells path commands with CSS values (CSS Shapes 1 section 3.1.1);
// the reference box is the 60 x 60 rect at 20, 20.
func TestClipPathShapeFunction(t *testing.T) {
	type tc struct {
		clip    string
		in, out [2]int
	}
	cases := []tc{
		{"shape(from 0 0, line to 100% 0, line to 100% 100%, close)", [2]int{70, 30}, [2]int{30, 70}},
		{"shape(from 10px 10px, line by 40px 0, line by 0 40px, line by -40px 0)", [2]int{50, 50}, [2]int{75, 75}},
		{"shape(evenodd from left top, hline to right, vline to bottom, hline to left, close, move to 25% 25%, hline to 75%, vline to 75%, hline to 25%, close)", [2]int{25, 25}, [2]int{50, 50}},
		{"shape(from 0 0, curve to 100% 0 with 50% 100%)", [2]int{50, 30}, [2]int{50, 60}},
		{"shape(from 0 0, curve to 100% 0 with 0 100% / 100% 100%)", [2]int{50, 40}, [2]int{50, 70}},
		{"shape(from 0 0, curve by 60px 0 with 30px 60px from start)", [2]int{50, 30}, [2]int{50, 60}},
		{"shape(from 0 50%, arc to 100% 50% of 50% cw)", [2]int{50, 35}, [2]int{50, 65}},
		{"shape(from 0 50%, arc to 100% 50% of 30px ccw)", [2]int{50, 65}, [2]int{50, 35}},
		// smooth reflects the previous second control point: the curve reaches x=93.75% at y=25%.
		{"shape(from 0 100%, curve to 50% 50% with 0 100% / 0 50%, smooth to 100% 0 with 100% 0, line to 100% 100%, close)", [2]int{78, 60}, [2]int{71, 35}},
	}
	for _, c := range cases {
		doc := geoDoc(100, 100, `<rect x="20" y="20" width="60" height="60" fill="green" style="clip-path:`+c.clip+`"/>`)
		pm := renderOK(t, doc, 100, 100)
		wantPixel(t, pm, c.in[0], c.in[1], geoGreen, c.clip+" inside")
		wantPixel(t, pm, c.out[0], c.out[1], geoNone, c.clip+" outside")
	}
	// A shape that does not parse clips nothing.
	for _, bad := range []string{"shape(line to 0 0)", "shape(from 0 0)", "shape(from 0 0, line 1px 2px)", "shape(from 0 0, arc to 10px 10px)",
		"shape(from 0 0, curve to 10px 10px)", "shape(from 0 0, hline by 5% 5%)", "shape(from 0 0, close now)", "shape(from 0 0, jump to 1px 1px)", "shape(from 0 0,, line to 1px 1px)"} {
		pm := renderOK(t, geoDoc(100, 100, `<rect x="20" y="20" width="60" height="60" fill="green" style="clip-path:`+bad+`"/>`), 100, 100)
		wantPixel(t, pm, 25, 25, geoGreen, "invalid clip-path "+bad)
	}
}
