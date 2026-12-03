package psd_test

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"testing"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/layers"
	"recursiveai.org/go/oneimage/psd"
)

func apiImage() *oneimage.Image {
	pm := oneimage.NewPixmap(image.Rect(0, 0, 8, 8), oneimage.NRGBA8)
	for i := range pm.Pix8 {
		pm.Pix8[i] = 40
	}
	return oneimage.NewImage(pm)
}

// An options value that says nothing about compression, a nil one and a plain
// File.Save all store channels run-length encoded.
func TestDefaultCompressionIsRLE(t *testing.T) {
	enc := func(opts any) []byte {
		var b bytes.Buffer
		if err := oneimage.Encode(&b, apiImage(), "psd", opts); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	zero, nilOpts := enc(&psd.EncodeOptions{}), enc(nil)
	rle := enc(&psd.EncodeOptions{Compression: psd.RLE})
	raw := enc(&psd.EncodeOptions{Compression: psd.Raw})
	if !bytes.Equal(zero, nilOpts) || !bytes.Equal(zero, rle) {
		t.Fatalf("sizes: zero %d, nil %d, rle %d", len(zero), len(nilOpts), len(rle))
	}
	if len(raw) <= len(rle) {
		t.Fatalf("raw %d bytes is not larger than rle %d", len(raw), len(rle))
	}
	doc, _ := layers.NewDocument(8, 8, layers.DocumentOptions{})
	l, _ := doc.NewPixelLayerFromImage("a", apiImage().Frames[0].Image, 0, 0)
	doc.Root().Add(l)
	saved, err := psd.FromDocument(doc).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	def, err := psd.FromDocument(doc).Bytes(psd.WithCompression(psd.CompressionDefault))
	if err != nil || !bytes.Equal(saved, def) {
		t.Fatal("Save with no option differs from CompressionDefault")
	}
	if psd.CompressionDefault.String() != "default" {
		t.Fatal(psd.CompressionDefault.String())
	}
}

func TestNewFormatOptions(t *testing.T) {
	f := psd.NewFormat(psd.WithLimits(psd.Limits{MaxLayers: 7}), psd.WithKeepMatte(true))
	d, ok := f.Decoder.(psd.Decoder)
	if !ok || d.Limits.MaxLayers != 7 || !d.KeepMatte {
		t.Fatalf("%+v", f.Decoder)
	}
	if d := psd.NewFormat().Decoder.(psd.Decoder); d.KeepMatte || d.Limits != (psd.Limits{}) {
		t.Fatalf("defaults: %+v", d)
	}
}

func TestKindsShareTheLayerModel(t *testing.T) {
	if psd.KindPixel != layers.KindPixel || psd.KindGroup != layers.KindGroup || psd.KindAdjustment != layers.KindAdjustment {
		t.Fatal("psd kinds differ from the layer model's")
	}
	var k layers.LayerKind = psd.KindText
	if k != "text" {
		t.Fatal(k)
	}
}

func TestUnrestrictedLimits(t *testing.T) {
	u := psd.UnrestrictedLimits().Resolved()
	d := psd.DefaultLimits()
	if u.MaxLayers <= d.MaxLayers || u.MaxBlobBytes <= d.MaxBlobBytes || u.MaxEffectsPerLayer <= d.MaxEffectsPerLayer {
		t.Fatalf("%+v", u)
	}
	if (psd.Limits{}).Resolved() != d {
		t.Fatal("zero is not the default")
	}
}

func TestErrorsMatchRootCategories(t *testing.T) {
	_, err := psd.Parse([]byte("not a psd"))
	if !errors.Is(err, oneimage.ErrFormat) {
		t.Errorf("junk: %v", err)
	}
	doc, _ := layers.NewDocument(8, 8, layers.DocumentOptions{})
	l, _ := doc.NewPixelLayerFromImage("a", apiImage().Frames[0].Image, 0, 0)
	doc.Root().Add(l)
	data, err := psd.FromDocument(doc).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	_, err = psd.Parse(data, psd.WithLimits(psd.Limits{MaxLayers: 1, MaxBlobBytes: 4}), psd.WithImageLimits(oneimage.Limits{MaxPixels: 4}))
	if !errors.Is(err, oneimage.ErrLimit) {
		t.Errorf("limits: %v", err)
	}
	_, err = psd.Parse(data[:len(data)/2])
	if err == nil || !(errors.Is(err, oneimage.ErrFormat) || errors.Is(err, oneimage.ErrLimit)) {
		t.Errorf("truncated: %v", err)
	}
}

// Register the format with your own limits and read the merged image.
func ExampleNewFormat() {
	reg, err := oneimage.NewRegistry()
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := reg.Add(psd.NewFormat(psd.WithLimits(psd.Limits{MaxLayers: 100}))); err != nil {
		fmt.Println(err)
		return
	}
	doc, _ := layers.NewDocument(2, 2, layers.DocumentOptions{})
	l, _ := doc.NewPixelLayerFromImage("a", solid(2, 2, color.NRGBA{R: 255, A: 255}), 0, 0)
	doc.Root().Add(l)
	data, _ := psd.FromDocument(doc).Bytes()
	img, err := oneimage.DecodeBytes(data, oneimage.WithRegistry(reg))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(img.Format, img.Bounds().Dx(), img.Bounds().Dy())
	// Output: psd 2 2
}

// The format hands out a zero *EncodeOptions that encodes like nil options,
// and a field set through it takes effect.
func TestFormatNewOptions(t *testing.T) {
	f := psd.NewFormat()
	if f.NewOptions == nil {
		t.Fatal("psd format has no NewOptions")
	}
	o, ok := f.NewOptions().(*psd.EncodeOptions)
	if !ok || o == nil {
		t.Fatalf("NewOptions returned %T", f.NewOptions())
	}
	img := apiImage()
	a, err := oneimage.EncodeBytes(img, "psd", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := oneimage.EncodeBytes(img, "psd", o)
	if err != nil || !bytes.Equal(a, b) {
		t.Fatalf("zero options differ from nil: %v", err)
	}
	o.Compression = psd.Raw
	c, err := oneimage.EncodeBytes(img, "psd", o)
	if err != nil || bytes.Equal(a, c) {
		t.Fatalf("Raw compression did not change the output: %v", err)
	}
}
