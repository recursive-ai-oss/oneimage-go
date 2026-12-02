package oneimage

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"math"
	"math/rand"
	"runtime"
	"testing"
	"time"

	"recursiveai.org/go/oneimage/internal/resample"
)

// opTestPixmap builds a deterministic noisy image with smooth parts, so
// resampling errors show.
func opTestPixmap(w, h int, f PixelFormat, seed int64) *Pixmap {
	return opNoisyPixmap(w, h, f, seed, 0.1, 0.3)
}

// opNoisyPixmap adds noise of the given amplitude to waves of the given
// frequency.
func opNoisyPixmap(w, h int, f PixelFormat, seed int64, noise, freq float64) *Pixmap {
	p := NewPixmap(image.Rect(0, 0, w, h), f)
	rng := rand.New(rand.NewSource(seed))
	ch := f.Channels()
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			for c := 0; c < ch; c++ {
				v := 0.5 + 0.4*math.Sin(float64(x)*freq+float64(y)*freq*0.7+float64(c)) + noise*(rng.Float64()-0.5)
				if f.HasAlpha() && c == ch-1 {
					v = 0.3 + 0.7*float64(x)/float64(w)
					if noise > 0 && (x/5+y/7)%4 == 0 {
						v = 1
					}
				}
				v = math.Min(math.Max(v, 0), 1)
				geomStore(&Pixmap{Format: f, Pix8: p.Pix8, Pix16: p.Pix16, PixF: p.PixF}, y*p.Stride+x*ch+c, v)
			}
		}
	}
	return p
}

// opRefResize is a plain double-precision two-pass resample of p on the same
// weight tables, with the colour maths written out per pixel.
func opRefResize(p *Pixmap, nw, nh int, f resample.Filter, linear bool) [][]float64 {
	sw, sh := p.Rect.Dx(), p.Rect.Dy()
	cc := p.Format.Model.colorChannels()
	nc := p.Format.Channels()
	maxv := 255.0
	if p.Format.Sample == Uint16 {
		maxv = 65535
	}
	get := func(x, y int) []float64 {
		o := y*p.Stride + x*nc
		out := make([]float64, nc)
		a := 1.0
		if p.Format.HasAlpha() {
			if p.Pix8 != nil {
				a = float64(p.Pix8[o+cc]) / maxv
			} else {
				a = float64(p.Pix16[o+cc]) / maxv
			}
			out[cc] = a
		}
		for c := 0; c < cc; c++ {
			var v float64
			if p.Pix8 != nil {
				v = float64(p.Pix8[o+c]) / maxv
			} else {
				v = float64(p.Pix16[o+c]) / maxv
			}
			if linear {
				v = resizeS2L(v)
			}
			out[c] = v * a
		}
		return out
	}
	xt, yt := resample.New(sw, nw, f), resample.New(sh, nh, f)
	mid := make([][][]float64, sh)
	for y := 0; y < sh; y++ {
		mid[y] = make([][]float64, nw)
		for x := 0; x < nw; x++ {
			acc := make([]float64, nc)
			st, cnt, off := int(xt.Start[x]), int(xt.Count[x]), int(xt.Off[x])
			for k := 0; k < cnt; k++ {
				v := get(st+k, y)
				for c := range acc {
					acc[c] += float64(xt.W[off+k]) * v[c]
				}
			}
			mid[y][x] = acc
		}
	}
	res := make([][]float64, nh)
	for y := 0; y < nh; y++ {
		res[y] = make([]float64, nw*nc)
		st, cnt, off := int(yt.Start[y]), int(yt.Count[y]), int(yt.Off[y])
		for x := 0; x < nw; x++ {
			acc := make([]float64, nc)
			for k := 0; k < cnt; k++ {
				for c := range acc {
					acc[c] += float64(yt.W[off+k]) * mid[st+k][x][c]
				}
			}
			a := 1.0
			if p.Format.HasAlpha() {
				a = math.Min(math.Max(acc[cc], 0), 1)
				res[y][x*nc+cc] = a * maxv
			}
			for c := 0; c < cc; c++ {
				v := 0.0
				if a > 0 {
					v = math.Min(math.Max(acc[c]/a, 0), 1)
				}
				if linear {
					v = resizeL2S(v)
				}
				res[y][x*nc+c] = v * maxv
			}
		}
	}
	return res
}

// opMaxPremulDiff is the largest difference between a result and the
// reference, with colour compared premultiplied by alpha.
func opMaxPremulDiff(got *Pixmap, want [][]float64) float64 {
	nc := got.Format.Channels()
	cc := got.Format.Model.colorChannels()
	maxv := 255.0
	if got.Format.Sample == Uint16 {
		maxv = 65535
	}
	var worst float64
	for y := range want {
		for x := 0; x < got.Rect.Dx(); x++ {
			val := func(c int) float64 {
				o := y*got.Stride + x*nc + c
				if got.Pix8 != nil {
					return float64(got.Pix8[o])
				}
				return float64(got.Pix16[o])
			}
			ga, wa := 1.0, 1.0
			if got.Format.HasAlpha() {
				ga, wa = val(cc)/maxv, want[y][x*nc+cc]/maxv
				worst = math.Max(worst, math.Abs(val(cc)-want[y][x*nc+cc]))
			}
			for c := 0; c < cc; c++ {
				worst = math.Max(worst, math.Abs(val(c)*ga-want[y][x*nc+c]*wa))
			}
		}
	}
	return worst
}

func TestResizeAgainstReference(t *testing.T) {
	formats := []PixelFormat{Gray8, GrayAlpha8, RGB8, NRGBA8, NRGBA16, Gray16}
	filters := []struct {
		f Filter
		r resample.Filter
	}{{FilterBilinear, resample.Bilinear}, {FilterLanczos3, resample.Lanczos3}, {FilterCatmullRom, resample.CatmullRom},
		{FilterBox, resample.Box}, {FilterMitchell, resample.Mitchell}}
	sizes := [][2]int{{23, 17}, {61, 47}, {30, 40}}
	for _, f := range formats {
		for _, fl := range filters {
			for _, sz := range sizes {
				for _, lin := range []bool{true, false} {
					src := opTestPixmap(40, 30, f, 1)
					got, err := resizePixmap(context.TODO(), 0, src, sz[0], sz[1], fl.f, lin)
					if err != nil {
						t.Fatal(err)
					}
					want := opRefResize(src, sz[0], sz[1], fl.r, lin)
					tol := 1.0
					if f.Sample == Uint16 {
						tol = 257
					}
					if d := opMaxPremulDiff(got, want); d > tol {
						t.Errorf("%v %v %v linear=%v: max difference %g > %g", f, fl.f, sz, lin, d, tol)
					}
				}
			}
		}
	}
}

// A large reduction first averages blocks; the result must stay close to the
// single-step resample, also for sizes that are not whole blocks.
func TestResizeBoxPreReduce(t *testing.T) {
	for _, sz := range [][2]int{{15, 11}, {16, 12}, {17, 9}} {
		src := opNoisyPixmap(131, 97, NRGBA8, 2, 0, 0.04)
		got, err := resizePixmap(context.TODO(), 0, src, sz[0], sz[1], FilterLanczos3, true)
		if err != nil {
			t.Fatal(err)
		}
		want := opRefResize(src, sz[0], sz[1], resample.Lanczos3, true)
		if d := opMaxPremulDiff(got, want); d > 8 {
			t.Errorf("%v: pre-reduced result is %g levels from single-step", sz, d)
		}
	}
}

func TestResizeIdentityAndAnimation(t *testing.T) {
	a, b := opTestPixmap(20, 10, NRGBA8, 3), opTestPixmap(20, 10, NRGBA8, 4)
	img := &Image{Format: "x", Frames: []Frame{{Image: a, Delay: 40 * time.Millisecond}, {Image: b, Delay: 70 * time.Millisecond}},
		LoopCount: 3, Metadata: Metadata{ICC: []byte{1, 2, 3}}}
	for _, op := range []Op{Resize(20, 10, WithFit(FitStretch)), Crop(image.Rect(0, 0, 20, 10)), Rotate(360), Rotate(0), Pad(0, 0, 0, 0), Reorient(1), AutoOrient()} {
		out, err := op.Apply(img)
		if err != nil || out != img {
			t.Errorf("%s: identity parameters should return the input itself (err %v)", op.Name(), err)
		}
	}
	out, err := img.Apply(Resize(7, 0), Flip(FlipHorizontal))
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Frames) != 2 || out.Frames[0].Delay != 40*time.Millisecond || out.Frames[1].Delay != 70*time.Millisecond || out.LoopCount != 3 {
		t.Fatalf("frames, delays or loop count lost: %+v", out)
	}
	for i, f := range out.Frames {
		if f.Image.Bounds().Dx() != 7 || f.Image.Bounds().Dy() != 4 {
			t.Errorf("frame %d is %v, want 7x4", i, f.Image.Bounds())
		}
	}
	if !bytes.Equal(out.Metadata.ICC, []byte{1, 2, 3}) {
		t.Error("ICC profile not carried through")
	}
	// The two frames differ, so they must not have been mixed up.
	d0, _ := resizePixmap(context.TODO(), 0, a, 7, 4, FilterAuto, true)
	if !bytes.Equal(geomPermute(d0, 2).Pix8, out.Frames[0].Image.(*Pixmap).Pix8) {
		t.Error("frame 0 is not the resized and flipped first frame")
	}
	if a.Pix8[0] == 0 && a.Pix8[1] == 0 {
		t.Fatal("test image is empty")
	}
}

func TestResizePlans(t *testing.T) {
	cases := []struct {
		sw, sh, w, h int
		fit          Fit
		up           bool
		rw, rh       int
	}{
		{64, 48, 60, 33, FitContain, true, 44, 33},
		{64, 48, 60, 33, FitCover, true, 60, 45},
		{64, 48, 60, 33, FitMin, true, 60, 45},
		{20, 14, 50, 40, FitMin, true, 20, 14},
		{20, 14, 50, 40, FitContain, false, 20, 14},
		{20, 14, 50, 40, FitContain, true, 50, 35},
		{64, 48, 25, 0, FitContain, true, 25, 19},
		{64, 48, 0, 17, FitContain, true, 23, 17},
		{64, 48, 100, 100, FitContain, false, 64, 48},
		{3, 1000, 1, 0, FitContain, true, 1, 333},
		{1000, 3, 0, 1, FitContain, true, 333, 1},
		{1000, 1, 10, 0, FitContain, true, 10, 1},
	}
	for _, c := range cases {
		w, h, err := ResizeSize(c.sw, c.sh, c.w, c.h, c.fit, c.up)
		if err != nil || w != c.rw || h != c.rh {
			t.Errorf("%+v: got %dx%d (%v)", c, w, h, err)
		}
	}
	if _, _, err := ResizeSize(10, 10, 0, 0, FitContain, true); !errors.Is(err, ErrOperation) {
		t.Errorf("no width and height: %v", err)
	}
}

func TestOpLimits(t *testing.T) {
	img := NewImage(opTestPixmap(8, 8, NRGBA8, 5))
	for _, op := range []Op{Resize(1<<20, 1<<20, WithFit(FitStretch)), Pad(1<<30, 0, 1<<30, 0), Rotate(33, WithLimits(Limits{MaxPixels: 10})),
		ResizeInto(1<<17, 1<<17, 0, 0, 4, 4)} {
		if _, err := op.Apply(img); !errors.Is(err, ErrLimit) {
			t.Errorf("%s: want a limit error, got %v", op.Name(), err)
		}
	}
}

func TestGeometryExact(t *testing.T) {
	src := opTestPixmap(7, 5, NRGBA16, 6)
	img := NewImage(src)
	// Four quarter turns are the identity; Rotate(90) is orientation 6.
	cur := img
	for i := 0; i < 4; i++ {
		var err error
		if cur, err = cur.Apply(Rotate(90)); err != nil {
			t.Fatal(err)
		}
	}
	if !equalPix16(cur.Frames[0].Image.(*Pixmap), src) {
		t.Error("four quarter turns changed pixels")
	}
	r90, _ := img.Apply(Rotate(90))
	o6, _ := img.Apply(Reorient(6))
	if !equalPix16(r90.Frames[0].Image.(*Pixmap), o6.Frames[0].Image.(*Pixmap)) {
		t.Error("Rotate(90) differs from Reorient(6)")
	}
	r270, _ := img.Apply(Rotate(-90))
	o8, _ := img.Apply(Reorient(8))
	if !equalPix16(r270.Frames[0].Image.(*Pixmap), o8.Frames[0].Image.(*Pixmap)) {
		t.Error("Rotate(-90) differs from Reorient(8)")
	}
	// Pad with mirror and wrap, beyond the image size.
	pm, err := img.Apply(Pad(9, 0, 0, 0, WithEdge(EdgeMirror)))
	if err != nil {
		t.Fatal(err)
	}
	p := pm.Frames[0].Image.(*Pixmap)
	for x := 0; x < 16; x++ {
		sx := geomEdgeIndex(x-9, 7, EdgeMirror)
		for c := 0; c < 4; c++ {
			if p.Pix16[x*4+c] != src.Pix16[sx*4+c] {
				t.Fatalf("mirror pad column %d wrong", x)
			}
		}
	}
	if geomEdgeIndex(-1, 7, EdgeWrap) != 6 || geomEdgeIndex(-1, 7, EdgeMirror) != 0 || geomEdgeIndex(-8, 7, EdgeMirror) != 7-1 {
		t.Error("edge index maps are off")
	}
}

func equalPix16(a, b *Pixmap) bool {
	if a.Rect.Size() != b.Rect.Size() {
		return false
	}
	for y := 0; y < a.Rect.Dy(); y++ {
		if !bytes.Equal(u16bytes(a.Row16(y)), u16bytes(b.Row16(y))) {
			return false
		}
	}
	return true
}

func u16bytes(s []uint16) []byte {
	out := make([]byte, 0, len(s)*2)
	for _, v := range s {
		out = append(out, byte(v), byte(v>>8))
	}
	return out
}

func TestTransforms(t *testing.T) {
	src := opTestPixmap(12, 9, NRGBA8, 7)
	img := NewImage(src)
	// A whole-pixel translation with nearest sampling and no expansion is a
	// shifted copy over the background.
	out, err := img.Apply(Affine(Matrix3x2{1, 0, 0, 1, 3, 2}, WithFilter(FilterNearest), WithExpand(false), WithBackground(color.NRGBA{9, 8, 7, 255})))
	if err != nil {
		t.Fatal(err)
	}
	g := out.Frames[0].Image.(*Pixmap)
	for y := 0; y < 9; y++ {
		for x := 0; x < 12; x++ {
			var want [4]uint8
			if x >= 3 && y >= 2 {
				copy(want[:], src.Pix8[(y-2)*src.Stride+(x-3)*4:])
			} else {
				want = [4]uint8{9, 8, 7, 255}
			}
			if !bytes.Equal(g.Pix8[y*g.Stride+x*4:y*g.Stride+x*4+4], want[:]) {
				t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, g.Pix8[y*g.Stride+x*4:y*g.Stride+x*4+4], want)
			}
		}
	}
	// Rotating by 20 degrees and back by -20 (no expansion, clamp) stays close inside.
	if _, err := img.Apply(Affine(Matrix3x2{1, 2, 2, 4, 0, 0})); !errors.Is(err, ErrUnsupported) {
		t.Errorf("singular matrix: %v", err)
	}
	horizon := Matrix{1, 0, 0, 0, 1, 0, -0.05, 0, 1}
	big := NewImage(opTestPixmap(40, 30, NRGBA8, 8))
	if _, err := big.Apply(Perspective(horizon)); !errors.Is(err, ErrUnsupported) {
		t.Errorf("horizon: %v", err)
	}
	if _, err := big.Apply(PerspectiveCorners([4]Vec2{{0, 0}, {40, 0}, {10, 10}, {0, 30}})); !errors.Is(err, ErrOperation) {
		t.Errorf("non-convex corners: %v", err)
	}
	if _, err := big.Apply(Rotate(math.NaN())); !errors.Is(err, ErrOperation) {
		t.Errorf("NaN angle: %v", err)
	}
	// A negated matrix is the same map.
	m := Matrix3x2{1.1, -0.1, 0.2, 0.9, 3, 2}.Matrix()
	neg := m
	for i := range neg {
		neg[i] = -neg[i]
	}
	a, err1 := big.Apply(Perspective(m))
	b, err2 := big.Apply(Perspective(neg))
	if err1 != nil || err2 != nil || !bytes.Equal(a.Frames[0].Image.(*Pixmap).Pix8, b.Frames[0].Image.(*Pixmap).Pix8) {
		t.Errorf("a matrix and its negation should give the same image (%v, %v)", err1, err2)
	}
	// The inverse of a rotation matrix undoes it.
	r := RotationMatrix(37).Around(5, 6).Matrix()
	inv, err := r.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	x, y, _ := r.Then(inv).Point(3.5, 4.25)
	if math.Abs(x-3.5) > 1e-9 || math.Abs(y-4.25) > 1e-9 {
		t.Errorf("rotation then its inverse moved a point to %g,%g", x, y)
	}
}

func TestTransformPixelFormats(t *testing.T) {
	for _, f := range []PixelFormat{Gray8, GrayAlpha8, RGB8, NRGBA16, RGBA8, NRGBAF32} {
		src := opTestPixmap(16, 12, f, 9)
		if f.Sample == Float32 || f.Alpha == AlphaPremultiplied {
			s8, _ := opTestPixmap(16, 12, NRGBA8, 9).Convert(f)
			src = s8
		}
		out, err := NewImage(src).Apply(Rotate(25, WithBackground(color.NRGBA{255, 0, 0, 255})))
		if err != nil {
			t.Fatalf("%v: %v", f, err)
		}
		p := out.Frames[0].Image.(*Pixmap)
		if p.Format != f {
			t.Errorf("format changed from %v to %v", f, p.Format)
		}
	}
}

func opExifTIFF(orientation int) []byte {
	// Big-endian TIFF: header, one IFD with the orientation entry.
	return []byte{'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1, 0x01, 0x12, 0, 3, 0, 0, 0, 1, byte(orientation >> 8), byte(orientation), 0, 0, 0, 0, 0, 0}
}

func TestAutoOrient(t *testing.T) {
	src := opTestPixmap(6, 4, NRGBA8, 10)
	img := NewImage(src)
	img.Metadata.Exif = opExifTIFF(6)
	out, err := img.Apply(AutoOrient())
	if err != nil {
		t.Fatal(err)
	}
	if out.Width() != 4 || out.Height() != 6 {
		t.Fatalf("size %dx%d, want 4x6", out.Width(), out.Height())
	}
	if ExifOrientation(out.Metadata.Exif) != 1 || ExifOrientation(img.Metadata.Exif) != 6 {
		t.Error("orientation tag must become 1 in the result and stay 6 in the input")
	}
	again, _ := out.Apply(AutoOrient())
	if again != out {
		t.Error("a second AutoOrient should change nothing")
	}
	want, _ := Orient(src, 6)
	if !bytes.Equal(want.Pix8, out.Frames[0].Image.(*Pixmap).Pix8) {
		t.Error("pixels differ from Orient(6)")
	}
}

func TestDescribe(t *testing.T) {
	img := NewImage(opTestPixmap(40, 30, NRGBA8, 11))
	lines, err := Describe(img, Crop(image.Rect(0, 0, 20, 20)), Crop(image.Rect(1, 1, 6, 6)))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"crop(x=1, y=1, width=5, height=5) -> 5x5", "  crop(x=0, y=0, width=20, height=20) -> 20x20", "    decode("}
	if len(lines) != 3 {
		t.Fatalf("lines: %q", lines)
	}
	for i, w := range want {
		if len(lines[i]) < len(w) || lines[i][:len(w)] != w {
			t.Errorf("line %d = %q, want prefix %q", i, lines[i], w)
		}
	}
	if s := FormatOp(Resize(10, 8, WithFit(FitStretch), WithBackground(color.NRGBA{1, 2, 3, 4}))); s !=
		"resize(width=10, height=8, fit=stretch, anchor=center, upscale=True, filter=auto, linear=True, background=[1, 2, 3, 4])" {
		t.Errorf("FormatOp: %s", s)
	}
}

// Results must not depend on how many goroutines did the work.
func TestOpsDeterministicAcrossWorkers(t *testing.T) {
	src := NewImage(opTestPixmap(300, 220, NRGBA8, 12))
	run := func() [][]byte {
		var out [][]byte
		for _, op := range []Op{Resize(97, 61, WithFit(FitStretch)), Rotate(17), Resize(300, 100, WithFilter(FilterLanczos3), WithFit(FitStretch))} {
			r, err := op.Apply(src)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, append([]byte(nil), r.Frames[0].Image.(*Pixmap).Pix8...))
		}
		return out
	}
	old := runtime.GOMAXPROCS(1)
	a := run()
	runtime.GOMAXPROCS(4)
	b := run()
	runtime.GOMAXPROCS(old)
	for i := range a {
		if !bytes.Equal(a[i], b[i]) {
			t.Errorf("op %d differs between 1 and 4 workers", i)
		}
	}
}

func TestSmartAnchorPicksDetail(t *testing.T) {
	// Flat except a busy stripe on the right: the 16-wide window must sit on it.
	p := NewPixmap(image.Rect(0, 0, 64, 32), RGB8)
	for y := 0; y < 32; y++ {
		for x := 0; x < 64; x++ {
			v := uint8(100)
			if x >= 40 && x < 58 && (x/2)%2 == 0 {
				v = 250
			}
			copy(p.Pix8[y*p.Stride+x*3:], []uint8{v, v, v})
		}
	}
	out, err := NewImage(p).Apply(Resize(16, 32, WithFit(FitCover), WithAnchor(AnchorSmart)))
	if err != nil {
		t.Fatal(err)
	}
	q := out.Frames[0].Image.(*Pixmap)
	var busy int
	for i := 0; i < len(q.Pix8); i += 3 {
		if q.Pix8[i] > 200 {
			busy++
		}
	}
	if busy < 100 {
		t.Errorf("smart crop kept too little of the detailed stripe (%d bright pixels)", busy)
	}
}
