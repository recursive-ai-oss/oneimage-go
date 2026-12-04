package pdf

import (
	"bytes"
	"crypto/md5"
	"crypto/rc4"
	"errors"
	"fmt"
	"image"
	"strings"
	"testing"

	"recursiveai.org/go/oneimage"
)

// pdfPad is the password padding string of ISO 32000-2 7.6.4.3.
var pdfPad = []byte{
	0x28, 0xBF, 0x4E, 0x5E, 0x4E, 0x75, 0x8A, 0x41, 0x64, 0x00, 0x4E, 0x56, 0xFF, 0xFA, 0x01, 0x08,
	0x2E, 0x2E, 0x00, 0xB6, 0xD0, 0x68, 0x3E, 0x80, 0x2F, 0x0C, 0xA9, 0xFE, 0x64, 0x53, 0x69, 0x7A,
}

func rc4Bytes(key, data []byte) []byte {
	c, err := rc4.NewCipher(key)
	if err != nil {
		panic(err)
	}
	out := make([]byte, len(data))
	c.XORKeyStream(out, data)
	return out
}

// encryptedDoc builds a one-page file encrypted with the standard security
// handler, 40-bit RC4 (V 1, R 2), user and owner password both empty
// (ISO 32000-2 7.6.3 and 7.6.4): the page paints a red square.
func encryptedDoc() []byte { return encryptedDocFor("", "") }

// pdfPadded is a password padded or cut to 32 bytes (7.6.4.3).
func pdfPadded(pw string) []byte { return append([]byte(pw), pdfPad...)[:32] }

// encryptedDocFor is encryptedDoc with the given user and owner passwords.
func encryptedDocFor(user, owner string) []byte {
	id := []byte("0123456789abcdef")
	const perms = -4
	// Algorithm 3: the owner entry, from the owner password.
	ownerKey := md5.Sum(pdfPadded(owner))
	o := rc4Bytes(ownerKey[:5], pdfPadded(user))
	// Algorithm 2: the file key, from the padded user password.
	h := md5.New()
	h.Write(pdfPadded(user))
	h.Write(o)
	h.Write([]byte{byte(perms & 0xff), byte(perms >> 8 & 0xff), byte(perms >> 16 & 0xff), byte(perms >> 24 & 0xff)})
	h.Write(id)
	key := h.Sum(nil)[:5]
	// Algorithm 4: the user entry.
	u := rc4Bytes(key, pdfPad)
	// Algorithm 1: the key of one object.
	const contentObj = 4
	ok := md5.Sum(append(append([]byte(nil), key...), contentObj, 0, 0, 0, 0))
	content := rc4Bytes(ok[:10], []byte("1 0 0 rg 0 0 8 8 re f"))

	hex := func(b []byte) string { return fmt.Sprintf("<%x>", b) }
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	offs := make([]int, 0, 5)
	obj := func(body string) {
		offs = append(offs, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(offs), body)
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj("<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	obj("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 8 8] /Contents 4 0 R /Resources << >> >>")
	obj(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content))
	obj(fmt.Sprintf("<< /Filter /Standard /V 1 /R 2 /O %s /U %s /P %d >>", hex(o), hex(u), perms))
	x := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Encrypt 5 0 R /ID [%s %s] >>\nstartxref\n%d\n%%%%EOF\n",
		len(offs)+1, hex(id), hex(id), x)
	return out.Bytes()
}

// A file whose user password is empty opens without a password and with a
// password it does not need: the retry with no password is what lets the
// second case through.
func TestEncryptedEmptyPassword(t *testing.T) {
	doc := encryptedDoc()
	for _, opts := range [][]Option{nil, {WithPassword("unneeded")}} {
		pm := render1(t, doc, opts...)
		if got := px(pm, 4, 4); got != red {
			t.Errorf("options %d: pixel = %v, want red", len(opts), got)
		}
	}
}

// A file that needs a password is refused without one, matching the format
// category.
func TestEncryptedNeedsPassword(t *testing.T) {
	// Replace the user entry so no password opens the file.
	doc := bytes.Replace(encryptedDoc(), []byte("/U <"), []byte("/U <ff"), 1)
	_, err := renderBytes(doc)
	if !errors.Is(err, oneimage.ErrFormat) {
		t.Errorf("got %v, want a format error", err)
	}
}

// grayImages is a page drawing n gray images of side pixels, each a flat
// level, side by side in a row of 16-point cells.
func grayImages(n, side int) []byte {
	var b docBuilder
	res, content := "", ""
	for i := 0; i < n; i++ {
		data := bytes.Repeat([]byte{byte(60 + 40*i)}, side*side)
		im := b.stream(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceGray /BitsPerComponent 8", side, side), data)
		res += fmt.Sprintf("/Im%d %d 0 R ", i, im)
		content += fmt.Sprintf("q 16 0 0 16 %d 0 cm /Im%d Do Q ", 16*i, i)
	}
	b.page(fmt.Sprintf("[0 0 %d 16]", 16*n), content, "/XObject << "+res+">>", "")
	return b.bytes()
}

// The picture cache stays within MaxCachedPixels by dropping the picture
// used least recently, not by starting over.
func TestPictureCacheEvictsLeastRecentlyUsed(t *testing.T) {
	l := DefaultLimits()
	l.MaxCachedPixels = 800_000
	d, err := Open(grayImages(3, 600), WithRenderLimits(l), WithDPI(72))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	pm, err := d.RenderPage(0)
	if err != nil {
		t.Fatal(err)
	}
	// All three drew: their grays are 60, 100 and 140.
	for i, want := range []uint8{60, 100, 140} {
		if got := px(pm, 16*i+8, 8); got[0] != want {
			t.Errorf("image %d drew %v, want gray %d", i, got, want)
		}
	}
	if d.pics.pixels > l.MaxCachedPixels {
		t.Errorf("cache holds %d pixels, budget %d", d.pics.pixels, l.MaxCachedPixels)
	}
	if len(d.pics.m) != 2 {
		t.Errorf("cache holds %d pictures, want the 2 used last", len(d.pics.m))
	}
	got := map[uint8]bool{}
	for _, e := range d.pics.m {
		got[e.Value.(*cacheItem).pic.pix[0]] = true
	}
	if !got[100] || !got[140] {
		t.Errorf("cache holds the pictures of grays %v, want 100 and 140", got)
	}
}

// An image of more pixels than half the budget (at least a megapixel) is
// averaged down once, whatever the cache holds, and still draws its colours.
func TestPictureCacheCapsOnePicture(t *testing.T) {
	l := DefaultLimits()
	l.MaxCachedPixels = 2_000_000
	d, err := Open(grayImages(1, 1500), WithRenderLimits(l), WithDPI(72))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	pm, err := d.RenderPage(0)
	if err != nil {
		t.Fatal(err)
	}
	if got := px(pm, 8, 8); got[0] != 60 {
		t.Errorf("drew %v, want gray 60", got)
	}
	if len(d.pics.m) != 1 {
		t.Fatalf("cache holds %d pictures, want 1", len(d.pics.m))
	}
	for _, e := range d.pics.m {
		p := e.Value.(*cacheItem).pic
		if int64(p.w)*int64(p.h) > 1<<20 || p.w < 700 {
			t.Errorf("picture is %dx%d, want at most a megapixel (750x750)", p.w, p.h)
		}
	}
}

// Clips are made into masks when something is drawn under them, parents
// first: a paint under nested clips with fractional edges is cut by all of
// them, and one drawn after the inner clip is popped only by the outer.
func TestNestedClipsMadeWhenPainted(t *testing.T) {
	pm := render1(t, onePage("[0 0 16 16]",
		"q 0.5 0.5 14 14 re W n q 2.5 2.5 11 11 re W n 1 0 0 rg 0 0 16 16 re f Q 0 0 1 rg 0 0 2 16 re f Q", ""))
	if got := px(pm, 8, 8); got != red {
		t.Errorf("inside both clips: %v, want red", got)
	}
	// Pixel (1, 8) is inside the outer clip only; the page is 16 points high, so y 8 is row 8.
	if got := px(pm, 1, 8); got != blue {
		t.Errorf("inside the outer clip only: %v, want blue", got)
	}
	if got := px(pm, 15, 8); got != white {
		t.Errorf("outside both: %v, want white", got)
	}
	// The edge of the outer clip at 0.5 covers half of pixel 0.
	if got := px(pm, 0, 8); got[0] > 140 || got[0] < 115 || got[2] != 255 {
		t.Errorf("half-covered edge pixel: %v", got)
	}
	// The whole page of pushes that draw nothing stays cheap and balanced.
	var sb strings.Builder
	for i := 0; i < 2000; i++ {
		sb.WriteString("q 0.3 0.3 10.7 10.7 re W n ")
	}
	sb.WriteString("0 1 0 rg 0 0 16 16 re f")
	for i := 0; i < 2000; i++ {
		sb.WriteString(" Q")
	}
	l := DefaultLimits()
	l.MaxClipDepth = 4000
	pm = render1(t, onePage("[0 0 16 16]", sb.String(), ""), WithRenderLimits(l))
	if got := px(pm, 5, 10); got != green {
		t.Errorf("deep clips: %v, want green", got)
	}
}

// A password protects the file: without it, and with a wrong one, the error
// matches ErrPassword and the format category; the user and the owner password
// both open it.
func TestPasswordProtected(t *testing.T) {
	doc := encryptedDocFor("secret", "boss")
	for _, opts := range [][]Option{nil, {WithPassword("wrong")}} {
		_, err := renderBytes(doc, opts...)
		if !errors.Is(err, ErrPassword) || !errors.Is(err, oneimage.ErrFormat) {
			t.Errorf("options %d: got %v, want ErrPassword and ErrFormat", len(opts), err)
		}
	}
	for _, pw := range []string{"secret", "boss"} {
		pm := render1(t, doc, WithPassword(pw))
		if got := px(pm, 4, 4); got != red {
			t.Errorf("password %q: pixel = %v, want red", pw, got)
		}
	}
}

// A hairline that leaves the page to the right: a region at the top left is
// the crop of the whole page. The rasteriser used to cut an edge running left
// at the wrong border, so the coverage below the region's own height depended
// on the canvas it was drawn on.
func TestRegionOfHairlineLeavingPage(t *testing.T) {
	data := []byte("1 0 obj<<stream 000 7 m 17 01 l Bendstream2 0 obj<</MediaBox[0 0 07 10]/Contents 1 0 R/Type/Catalog/Pages 2 0 R")
	opts := fuzzOptions()
	img, err := renderBytes(data, opts...)
	if err != nil {
		t.Fatal(err)
	}
	full, _ := img.Frames[0].Pixmap()
	d, err := Open(data, opts...)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, r := range []image.Rectangle{image.Rect(0, 0, 2, 2), image.Rect(0, 1, 2, 3), image.Rect(1, 0, 2, 3)} {
		reg, err := d.RenderRegion(0, r)
		if err != nil {
			t.Fatal(err)
		}
		if _, worst := diffSamples(cropOf(full, r), cropOf(reg, reg.Rect)); worst > 1 {
			t.Errorf("region %v differs from the crop by %d levels", r, worst)
		}
	}
}
