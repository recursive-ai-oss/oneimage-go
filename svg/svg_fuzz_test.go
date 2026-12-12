package svg

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"recursiveai.org/go/oneimage"
)

// fuzzLimits keeps one fuzz iteration small and fast.
func fuzzLimits() Limits {
	return Limits{
		MaxDocumentBytes: 1 << 16, MaxElements: 2000, MaxDepth: 32, MaxPathSegments: 20000,
		MaxCSSBytes: 1 << 15, MaxCSSRules: 500, MaxCSSMatchSteps: 200000, MaxInstances: 2000,
		MaxTextCharacters: 2000, MaxFilterPrimitives: 16,
	}
}

// ok reports whether err is nil or one of the errors a hostile document may
// legitimately cause.
func fuzzErr(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	var fe *oneimage.FormatError
	var le *oneimage.LimitError
	if errors.As(err, &fe) || errors.As(err, &le) || errors.Is(err, oneimage.ErrUnsupported) {
		return
	}
	t.Fatalf("unexpected error type %T: %v", err, err)
}

func FuzzXML(f *testing.F) {
	f.Add([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="4" height="4"><g a="&amp;&#65;"><!-- c --><![CDATA[x]]></g></svg>`))
	f.Add([]byte("\xff\xfe<\x00s\x00v\x00g\x00/\x00>\x00"))
	f.Add([]byte(`<?xml version="1.0" encoding="ISO-8859-1"?><svg xmlns="http://www.w3.org/2000/svg"/>`))
	f.Add([]byte(`<!DOCTYPE svg [<!ENTITY a "b">]><svg>&a;</svg>`))
	// shape() commands, a clipped miter join and a filter document with no size.
	f.Add([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><path d="M2 2L14 2L3 4" fill="none" stroke="#000" stroke-width="3" stroke-linejoin="miter-clip" style="clip-path:shape(evenodd from 10% top, hline to right, curve to 50% 50% with 0 100% / 0 50%, smooth to 100% 0 with 100% 0, arc by 4px 4px of 3px 5% cw large rotate 20deg, line by calc(10% / 2) 1px, close, move to 1px 1px, vline by -2px)"/></svg>`))
	f.Add([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><filter id="f"><feGaussianBlur stdDeviation="4"/></filter></svg>`))
	f.Fuzz(func(t *testing.T, data []byte) {
		lim := fuzzLimits()
		a, err1 := parseXML(data, &lim)
		b, err2 := parseXML(data, &lim)
		if (err1 == nil) != (err2 == nil) {
			t.Fatalf("parse is not deterministic: %v / %v", err1, err2)
		}
		if err1 == nil && (a == nil || b == nil || a.name != b.name || len(a.kids) != len(b.kids)) {
			t.Fatalf("parse results differ")
		}
	})
}

func FuzzCSS(f *testing.F) {
	f.Add(`rect { fill: red } .a, #b > g:first-child { stroke: url(#x) blue !important }`, `fill:green;opacity:.5`)
	f.Add(`@media print { * { display:none } } @import "x"; a[b~="c"]::before{}`, `;;:`)
	f.Add(`rect:not(.a):nth-child(2n+1) + circle ~ path { transform: rotate(3deg) }`, `filter: blur(2px) drop-shadow(1px 1px red)`)
	f.Fuzz(func(t *testing.T, sheet, inline string) {
		if len(sheet) > 4000 || len(inline) > 1000 {
			return
		}
		var doc bytes.Buffer
		doc.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="8" height="8"><style><![CDATA[`)
		doc.WriteString(sheet)
		doc.WriteString(`]]></style><g class="a" id="b"><rect class="a" width="4" height="4" style="`)
		for _, c := range []byte(inline) { // keep the attribute well formed
			if c != '"' && c != '<' && c != '&' {
				doc.WriteByte(c)
			}
		}
		doc.WriteString(`"/><circle r="2"/></g></svg>`)
		lim := fuzzLimits()
		root, err := parseXML(doc.Bytes(), &lim)
		if err != nil {
			return
		}
		fuzzErr(t, applyStyles(root, &lim))
	})
}

func FuzzDocument(f *testing.F) {
	f.Add([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="8" height="8"><rect width="8" height="8" fill="red"/></svg>`))
	f.Add([]byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="8" height="8"><defs><linearGradient id="g"><stop offset="0"/><stop offset="1" stop-color="#fff"/></linearGradient><filter id="f"><feGaussianBlur stdDeviation="1"/><feOffset dx="2"/></filter><marker id="m" markerWidth="2" markerHeight="2"><path d="M0 0L2 1L0 2z"/></marker></defs><path d="M1 1 C 4 0 6 6 7 7 A 2 2 0 1 1 1 7z" fill="url(#g)" stroke="#000" filter="url(#f)" marker-end="url(#m)"/><use xlink:href="#m"/></svg>`))
	f.Add([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="8" height="8"><mask id="a"><rect width="8" height="8" mask="url(#b)"/></mask><mask id="b"><rect width="8" height="8" mask="url(#a)"/></mask><rect width="8" height="8" mask="url(#a)"/></svg>`))
	// Basic-shape clip paths, geometry boxes, calc(), CSS geometry properties and a filter on empty geometry.
	f.Add([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="12" height="12"><filter id="t"><feFlood flood-color="currentcolor"/><feDisplacementMap in="SourceGraphic" scale="9"/></filter><rect width="6" height="6" style="translate:50% 1px;rotate:10deg;scale:2 50%;transform-box:fill-box;mask-image:repeating-radial-gradient(circle at 20% top,red 0 2px,transparent 3px),conic-gradient(from 10deg,#fff,#000 50%),linear-gradient(to top left,blue 10%,30%,red),url(#m),none;mask-size:0 3px,cover;mask-repeat:space round,repeat-x;mask-position:right 1px bottom,center;mask-composite:exclude,subtract,intersect;mask-mode:luminance;mask-clip:no-clip" filter="url(#t)"/><mask id="m"><rect width="4" height="4" fill="#fff"/></mask></svg>`))
	f.Add([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="8" height="8" viewBox="2 2 4 4"><g style="clip-path:path('M0 1h4v2h-4z') stroke-box"><rect style="width:calc(50% - 1px);height:6px;rx:1px;clip-path:inset(1px 2px round 1px / 2px) view-box" stroke="#000" stroke-width="2"/><circle style="cx:2px;cy:2px;r:3px;clip-path:circle(calc(10% + 1px) at right 1px bottom 20%)"/><ellipse rx="0" ry="2" filter="url(#f)"/><path d="" filter="url(#f)" style="clip-path:polygon(evenodd, 0 0, 100% 0, 50% 100%)"/></g><filter id="f"><feFlood/></filter></svg>`))
	f.Fuzz(func(t *testing.T, data []byte) {
		lim := fuzzLimits()
		d, err := Parse(data, WithLimits(lim))
		if err != nil {
			fuzzErr(t, err)
			return
		}
		w, h := d.PixelSize()
		if w > 64 || h > 64 || w < 1 || h < 1 {
			w, h = 16, 16
		}
		a, err := d.Render(w, h)
		if err != nil {
			fuzzErr(t, err)
			return
		}
		b, err := d.Render(w, h)
		if err != nil || !bytes.Equal(a.Pix8, b.Pix8) {
			t.Fatalf("rendering twice differs (err %v)", err)
		}
	})
}

// FuzzText wraps random attribute values and character data in a text element,
// drawn with the test fonts: no panic, no hang, and the same pixels twice.
func FuzzText(f *testing.F) {
	f.Add("text-anchor=\"middle\" dx=\"-3 2\" rotate=\"10 20\"", "Box<tspan y=\"20\" fill=\"red\">es</tspan>")
	f.Add("writing-mode=\"tb\" letter-spacing=\"5%\" textLength=\"90\"", "A B")
	f.Add("style=\"font: bold 12px KitBox\" font-variation-settings=\"'wght' 900\"", "x<tref xlink:href=\"#t\"/>")
	f.Add("text-decoration=\"underline overline\" direction=\"rtl\"", "\u0628\u062c A")
	f.Add("", "<textPath xlink:href=\"#p\" startOffset=\"50%\">on a path</textPath>")
	fonts := [][]byte{}
	for _, n := range []string{"own/KitBox-Regular.ttf", "noto/NotoSansArabic-Subset-Regular.ttf", "variable/RobotoFlex.subset.ttf", "own/KitColorV0-Regular.ttf"} {
		data, err := os.ReadFile(textFonts + n)
		if err != nil {
			f.Fatal(err)
		}
		fonts = append(fonts, data)
	}
	f.Fuzz(func(t *testing.T, attrs, body string) {
		doc := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="64" height="64" font-family="KitBox" font-size="10"><defs><path id="p" d="M5 40 C 20 5 40 60 60 30"/><text id="t">ref</text></defs><text x="5" y="30" ` + attrs + `>` + body + `</text></svg>`
		opts := []Option{WithLimits(fuzzLimits())}
		for _, fd := range fonts {
			opts = append(opts, WithFont(fd))
		}
		d, err := Parse([]byte(doc), opts...)
		if err != nil {
			fuzzErr(t, err)
			return
		}
		a, err := d.Render(64, 64)
		if err != nil {
			fuzzErr(t, err)
			return
		}
		b, err := d.Render(64, 64)
		if err != nil || !bytes.Equal(a.Pix8, b.Pix8) {
			t.Fatalf("rendering twice differs (err %v)", err)
		}
	})
}
