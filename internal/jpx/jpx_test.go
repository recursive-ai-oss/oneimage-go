package jpx

import (
	"bufio"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The corpus under testdata/gen is written by tools/jpxgen: streams from an
// independent encoder, expectations from an independent decoder.

type jpxExpPlane struct {
	w, h   int
	signed bool
	v      []int32 // sample values in the coded range
}

func jpxReadExp(t testing.TB, path string) []jpxExpPlane {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	n := int(binary.LittleEndian.Uint32(b))
	b = b[4:]
	var out []jpxExpPlane
	for i := 0; i < n; i++ {
		w := int(binary.LittleEndian.Uint32(b))
		h := int(binary.LittleEndian.Uint32(b[4:]))
		sg := b[8] == 1
		b = b[9:]
		p := jpxExpPlane{w: w, h: h, signed: sg, v: make([]int32, w*h)}
		for j := range p.v {
			x := int32(binary.LittleEndian.Uint16(b[2*j:]))
			if sg {
				x -= 32768
			}
			p.v[j] = x
		}
		b = b[2*w*h:]
		out = append(out, p)
	}
	return out
}

type jpxCase struct {
	id, stream, mode string
	reduce           int
	region           Rect
	tol              int
	exp              string
}

func jpxManifest(t testing.TB) []jpxCase {
	f, err := os.Open(filepath.Join("testdata", "gen", "manifest.tsv"))
	if err != nil {
		t.Skip("no corpus")
	}
	defer f.Close()
	var out []jpxCase
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		p := strings.Split(sc.Text(), "\t")
		if len(p) < 7 {
			continue
		}
		c := jpxCase{id: p[0], stream: p[1], mode: p[2], exp: p[6]}
		c.reduce, _ = strconv.Atoi(p[3])
		if p[4] != "" {
			q := strings.Split(p[4], ",")
			v := make([]int, 4)
			for i := range v {
				v[i], _ = strconv.Atoi(q[i])
			}
			c.region = Rect{v[0], v[1], v[2], v[3]}
		}
		c.tol, _ = strconv.Atoi(p[5])
		out = append(out, c)
	}
	return out
}

// jpxCompare returns the number of differing samples and the largest error.
func jpxCompare(got []int32, want []int32) (bad int, maxErr int) {
	for i := range want {
		d := int(got[i]) - int(want[i])
		if d < 0 {
			d = -d
		}
		if d > maxErr {
			maxErr = d
		}
	}
	return
}

func TestGeneratedCorpus(t *testing.T) {
	for _, c := range jpxManifest(t) {
		t.Run(c.id, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", "gen", c.stream))
			if err != nil {
				t.Fatal(err)
			}
			want := jpxReadExp(t, filepath.Join("testdata", "gen", c.exp))
			opts := &Options{Reduce: c.reduce}
			if c.region.set() {
				// The witness's window is in absolute reference-grid coordinates;
				// ours is relative to the image origin.
				_, cs, err := openStream(data, DefaultLimits(), false)
				if err != nil {
					t.Fatal(err)
				}
				opts.Region = Rect{c.region.X0 - cs.siz.x0, c.region.Y0 - cs.siz.y0, c.region.X1 - cs.siz.x0, c.region.Y1 - cs.siz.y0}
			}
			var got [][]int32
			var sizes [][2]int
			if c.mode == "comps" {
				opts.Region = Rect{}
				comps, damaged, err := DecodeComponents(data, opts)
				if err != nil {
					t.Fatal(err)
				}
				if damaged {
					t.Error("damaged")
				}
				for _, cp := range comps {
					got = append(got, cp.Samples)
					sizes = append(sizes, [2]int{cp.Width, cp.Height})
				}
				if c.region.set() {
					got, sizes = nil, nil
					for i, cp := range comps {
						dx, dy := cp.DX, cp.DY
						x0, x1 := ceilDiv(c.region.X0, dx), ceilDiv(c.region.X1, dx)
						y0, y1 := ceilDiv(c.region.Y0, dy), ceilDiv(c.region.Y1, dy)
						if x0 < cp.X0 || y0 < cp.Y0 || x1 > cp.X0+cp.Width || y1 > cp.Y0+cp.Height {
							t.Fatalf("component %d plane %d,%d+%dx%d does not cover %d,%d,%d,%d", i, cp.X0, cp.Y0, cp.Width, cp.Height, x0, y0, x1, y1)
						}
						crop := make([]int32, 0, (x1-x0)*(y1-y0))
						for y := y0; y < y1; y++ {
							row := (y-cp.Y0)*cp.Width - cp.X0
							crop = append(crop, cp.Samples[row+x0:row+x1]...)
						}
						got = append(got, crop)
						sizes = append(sizes, [2]int{x1 - x0, y1 - y0})
					}
				}
			} else {
				img, err := Decode(data, opts)
				if err != nil {
					t.Fatal(err)
				}
				for _, ch := range img.Channels {
					v := make([]int32, len(ch.Pix))
					for i, p := range ch.Pix {
						v[i] = int32(p)
						if ch.Signed {
							v[i] -= 1 << uint(ch.Depth-1)
						}
					}
					got = append(got, v)
					sizes = append(sizes, [2]int{img.Width, img.Height})
				}
			}
			if len(got) != len(want) {
				t.Fatalf("components: got %d want %d", len(got), len(want))
			}
			for i := range want {
				if sizes[i] != [2]int{want[i].w, want[i].h} {
					t.Fatalf("comp %d size %v want %dx%d", i, sizes[i], want[i].w, want[i].h)
				}
				_, maxErr := jpxCompare(got[i], want[i].v)
				if maxErr > c.tol {
					t.Fatalf("comp %d max error %d > %d", i, maxErr, c.tol)
				}
			}
		})
	}
}

// Region and reduce decoding equal the crop of the whole decode.
func TestRegionEqualsCrop(t *testing.T) {
	regions := []Rect{{0, 0, 1, 1}, {5, 3, 40, 30}, {30, 20, 77, 61}, {-5, -5, 20, 20}, {60, 50, 200, 200}, {10, 10, 10, 20}}
	for _, c := range jpxManifest(t) {
		if c.reduce != 0 || c.region.set() || c.mode != "image" && !strings.HasPrefix(c.id, "tiles") && !strings.HasPrefix(c.id, "offset") && !strings.HasPrefix(c.id, "irr-rgb8-tiles") && !strings.HasPrefix(c.id, "sub-") {
			continue
		}
		data, err := os.ReadFile(filepath.Join("testdata", "gen", c.stream))
		if err != nil {
			t.Fatal(err)
		}
		for red := 0; red < 2; red++ {
			full, err := Decode(data, &Options{Reduce: red})
			if err != nil {
				t.Fatalf("%s: %v", c.id, err)
			}
			for _, r := range regions {
				img, err := Decode(data, &Options{Reduce: red, Region: r})
				if err != nil {
					t.Fatalf("%s %v: %v", c.id, r, err)
				}
				x0, y0 := max(r.X0, 0), max(r.Y0, 0)
				x1, y1 := min(r.X1, full.Width), min(r.Y1, full.Height)
				if r.empty() || x1 <= x0 || y1 <= y0 {
					if img.Width*img.Height != 0 {
						t.Fatalf("%s %v: empty region gave %dx%d", c.id, r, img.Width, img.Height)
					}
					continue
				}
				if img.Width != x1-x0 || img.Height != y1-y0 || len(img.Channels) != len(full.Channels) {
					t.Fatalf("%s r%d %v: got %dx%d want %dx%d", c.id, red, r, img.Width, img.Height, x1-x0, y1-y0)
				}
				for ch := range full.Channels {
					for y := 0; y < img.Height; y++ {
						for x := 0; x < img.Width; x++ {
							if img.Channels[ch].Pix[y*img.Width+x] != full.Channels[ch].Pix[(y0+y)*full.Width+x0+x] {
								t.Fatalf("%s r%d %v ch%d: pixel %d,%d differs", c.id, red, r, ch, x, y)
							}
						}
					}
				}
			}
		}
	}
}

// A stream cut anywhere decodes as far as it goes (Damaged set) or fails with
// a typed error; Strict turns damage into an error. Nothing panics.
func TestTruncatedStreams(t *testing.T) {
	for _, name := range []string{"rgb8", "tiles-32", "layers", "style-63", "irr-rgb8", "jp2-palette8", "tileparts-r"} {
		var data []byte
		var err error
		for _, ext := range []string{".j2k", ".jp2"} {
			if data, err = os.ReadFile(filepath.Join("testdata", "gen", name+ext)); err == nil {
				break
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		full, err := Decode(data, nil)
		if err != nil || full.Damaged {
			t.Fatalf("%s: %v", name, err)
		}
		damaged := 0
		for n := 0; n < len(data)-2; n += 1 + len(data)/150 {
			img, err := Decode(data[:n], nil)
			if err != nil {
				if !errors.Is(err, ErrFormat) && !errors.Is(err, ErrLimit) && !errors.Is(err, ErrUnsupported) {
					t.Fatalf("%s cut at %d: untyped error %v", name, n, err)
				}
				continue
			}
			if img.Damaged {
				damaged++
				if _, err := Decode(data[:n], &Options{Strict: true}); !errors.Is(err, ErrFormat) {
					t.Fatalf("%s cut at %d: strict decode gave %v", name, n, err)
				}
			}
		}
		if damaged == 0 {
			t.Errorf("%s: no cut gave a partial image", name)
		}
	}
}
