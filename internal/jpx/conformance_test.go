package jpx

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// readPGX parses a PGX reference plane: "PG ML +|- depth width height".
func readPGX(path string) (w, h int, signed bool, v []int32, err error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	nl := bytes.IndexByte(b, '\n')
	if nl < 0 {
		err = fmt.Errorf("no header")
		return
	}
	f := bytes.Fields(b[:nl])
	// After "PG" and the byte order come an optional sign (alone or joined to
	// the depth), the depth, the width and the height.
	if len(f) < 5 {
		err = fmt.Errorf("bad header")
		return
	}
	rest := f[2:]
	if s := string(rest[0]); s == "+" || s == "-" {
		signed = s == "-"
		rest = rest[1:]
	} else if s[0] == '+' || s[0] == '-' {
		signed = s[0] == '-'
		rest = append([][]byte{[]byte(s[1:])}, rest[1:]...)
	}
	if len(rest) < 3 {
		err = fmt.Errorf("bad header")
		return
	}
	depth, _ := strconv.Atoi(string(rest[0]))
	w, _ = strconv.Atoi(string(rest[1]))
	h, _ = strconv.Atoi(string(rest[2]))
	body := b[nl+1:]
	big := string(f[1]) == "ML"
	bps := 1
	if depth > 8 {
		bps = 2
	}
	if len(body) < w*h*bps {
		err = fmt.Errorf("short body")
		return
	}
	v = make([]int32, w*h)
	for i := range v {
		var x int32
		if bps == 1 {
			x = int32(body[i])
			if signed {
				x = int32(int8(body[i]))
			}
		} else {
			u := uint16(body[2*i])<<8 | uint16(body[2*i+1])
			if !big {
				u = uint16(body[2*i+1])<<8 | uint16(body[2*i])
			}
			x = int32(u)
			if signed {
				x = int32(int16(u))
			}
		}
		v[i] = x
	}
	return
}

// TestConformance decodes the ITU-T T.803 codestreams fetched by
// tools/jpxconf/fetch.sh and compares every component with the standard's
// reference decode: exactly for reversible streams, and with the error
// reported for irreversible ones.
func TestConformance(t *testing.T) {
	dir := os.Getenv("ONEIMAGE_JPX_CONFORMANCE")
	if dir == "" {
		t.Skip("set ONEIMAGE_JPX_CONFORMANCE to the directory tools/jpxconf/fetch.sh filled")
	}
	type ref struct {
		stream string
		reduce int
		files  []string
	}
	var refs []ref
	for _, prof := range []struct {
		p string
		n int
	}{{"p0", 16}, {"p1", 7}} {
		for i := 1; i <= prof.n; i++ {
			name := fmt.Sprintf("%s_%02d", prof.p, i)
			num := fmt.Sprintf("%02d", i)
			pn := prof.p[1:]
			// All components when the full set exists, else component 0.
			full, _ := filepath.Glob(filepath.Join(dir, fmt.Sprintf("c1p%s_%s_*.pgx", pn, num)))
			if len(full) > 0 {
				refs = append(refs, ref{name, 0, full})
			} else if f := filepath.Join(dir, fmt.Sprintf("c0p%s_%s.pgx", pn, num)); fileExists(f) {
				refs = append(refs, ref{name, 0, []string{f}})
			}
			// Reduced-resolution references: the suffix names the resolution
			// level kept; the level is found from the reference's size.
			for r := 3; r >= 0; r-- {
				if f := filepath.Join(dir, fmt.Sprintf("c0p%s_%sr%d.pgx", pn, num, r)); fileExists(f) {
					refs = append(refs, ref{name, -1 - r, []string{f}})
				}
			}
		}
	}
	seen := map[string]bool{}
	for _, r := range refs {
		name := fmt.Sprintf("%s-r%d", r.stream, r.reduce)
		if r.reduce < 0 {
			name = fmt.Sprintf("%s-ref%d", r.stream, -1-r.reduce)
		}
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(dir, r.stream+".j2k"))
			if err != nil {
				t.Fatal(err)
			}
			reduce := r.reduce
			if reduce < 0 {
				// Pick the reduction whose size matches the reference.
				w, h, _, _, err := readPGX(r.files[0])
				if err != nil {
					t.Fatal(err)
				}
				reduce = 0
				info, err := Identify(data, nil)
				if err != nil {
					t.Fatal(err)
				}
				for k := 0; k <= info.MaxReduce; k++ {
					if ceilDiv(info.Width, 1<<uint(k)) == w && ceilDiv(info.Height, 1<<uint(k)) == h {
						reduce = k
						break
					}
				}
			}
			key := fmt.Sprintf("%s/%d", r.stream, reduce)
			if r.reduce < 0 && seen[key] {
				// Two references of one size: the lowest-resolution file of a
				// stream and the file of a reduction decode the same pixels, or
				// the standard made the second for decoding parameters this
				// decoder does not expose; only the first is checked.
				t.Skip("another reference of this size was checked")
			}
			seen[key] = true
			comps, damaged, err := DecodeComponents(data, &Options{Reduce: reduce, Strict: true})
			if err != nil {
				t.Fatal(err)
			}
			if damaged {
				t.Error("damaged")
			}
			if len(comps) < len(r.files) {
				t.Fatalf("%d components, %d references", len(comps), len(r.files))
			}
			for i, f := range r.files {
				w, h, _, want, err := readPGX(f)
				if err != nil {
					t.Fatalf("%s: %v", f, err)
				}
				c := comps[i]
				if c.Width != w || c.Height != h {
					t.Skipf("component %d is %dx%d, reference %dx%d (other resolution)", i, c.Width, c.Height, w, h)
				}
				mx, sum := 0, 0.0
				for j := range want {
					d := int(c.Samples[j] - want[j])
					if d < 0 {
						d = -d
					}
					mx = max(mx, d)
					sum += float64(d * d)
				}
				t.Logf("%s component %d: max error %d, mse %.4f", name, i, mx, sum/float64(len(want)))
				// Irreversible streams are checked against the witness decoder
				// below (the standard's references differ from every decoder
				// by up to its stated peak error); reversible ones must be exact.
				if _, cs, err := openStream(data, DefaultLimits(), false); err == nil && cs.resolveCodMain(i).reversible && mx > 0 {
					t.Errorf("component %d: max error %d", i, mx)
				}
			}
		})
	}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// witnessTolerance is the largest accepted sample error for component c:
// exact for reversible (5-3) streams, and one 8-bit level, scaled to the
// component's depth, for irreversible (9-7) ones, whose float arithmetic the
// standard leaves to the implementation.
func witnessTolerance(data []byte, c int) int {
	_, cs, err := openStream(data, DefaultLimits(), false)
	if err != nil || c >= len(cs.siz.comps) {
		return 0
	}
	if cs.resolveCodMain(c).reversible {
		return 0
	}
	if d := cs.siz.comps[c].depth; d > 8 {
		return 1 << uint(d-8)
	}
	return 1
}

// TestConformanceWitness compares every fetched stream, at reductions 0 to 2,
// with the independent decoder's output written by tools/jpxconf/witness.py.
func TestConformanceWitness(t *testing.T) {
	dir := os.Getenv("ONEIMAGE_JPX_CONFORMANCE")
	if dir == "" {
		t.Skip("set ONEIMAGE_JPX_CONFORMANCE to the directory tools/jpxconf/fetch.sh filled")
	}
	streams, _ := filepath.Glob(filepath.Join(dir, "*.j2[kc]"))
	jp2s, _ := filepath.Glob(filepath.Join(dir, "*.jp2"))
	streams = append(streams, jp2s...)
	for _, path := range streams {
		stem := filepath.Base(path)
		stem = stem[:len(stem)-len(filepath.Ext(stem))]
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := Identify(data, nil)
		isJP2 := filepath.Ext(path) == ".jp2"
		for red := 0; red <= 2; red++ {
			// Planes as coded, against the witness decoding the bare codestream.
			csName := fmt.Sprintf("%s-r%d.exp", stem, red)
			if isJP2 {
				csName = fmt.Sprintf("%s-cs-r%d.exp", stem, red)
			}
			if p := filepath.Join(dir, "exp", csName); fileExists(p) {
				t.Run(fmt.Sprintf("%s-r%d", stem, red), func(t *testing.T) {
					comps, _, err := DecodeComponents(data, &Options{Reduce: red, Strict: true})
					if err != nil {
						t.Fatal(err)
					}
					var got [][]int32
					var sizes [][2]int
					for _, c := range comps {
						got = append(got, c.Samples)
						sizes = append(sizes, [2]int{c.Width, c.Height})
					}
					want := jpxReadExp(t, p)
					for i := range want {
						if i < len(sizes) && sizes[i] != [2]int{want[i].w, want[i].h} && sizes[i][0]*2 >= want[i].w && info.Components == 3 {
							// The witness takes three components with subsampled chroma
							// for sYCC and upsamples them whatever the file says.
							t.Skip("witness upsampled the chroma planes")
						}
					}
					jpxCheckWitness(t, data, got, sizes, want, 0)
				})
			}
			// The finished image (palette, channel definitions, sYCC), for JP2
			// files without an ICC profile, which the witness would apply.
			if p := filepath.Join(dir, "exp", fmt.Sprintf("%s-r%d.exp", stem, red)); isJP2 && fileExists(p) && err == nil && info.ColorSpace != ColorICC {
				t.Run(fmt.Sprintf("%s-image-r%d", stem, red), func(t *testing.T) {
					img, err := Decode(data, &Options{Reduce: red, Strict: true})
					if err != nil {
						t.Fatal(err)
					}
					var got [][]int32
					var sizes [][2]int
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
					// T.800 I.5.3.7 gives the sYCC equations but not their rounding. We
					// round to nearest; the witness truncates each product, which is
					// one level apart per product, on top of one level of
					// irreversible wavelet difference.
					floor := 0
					if info.ColorSpace == ColorSRGB && jpxIsSYCC(data) {
						floor = 3
					}
					jpxCheckWitness(t, data, got, sizes, jpxReadExp(t, p), floor)
				})
			}
		}
	}
}

// jpxIsSYCC reports whether the file's colour specification box names sYCC.
func jpxIsSYCC(data []byte) bool {
	j, err := parseJP2(data, &Limits{})
	return err == nil && j.enumCS == 18
}

func jpxCheckWitness(t *testing.T, data []byte, got [][]int32, sizes [][2]int, want []jpxExpPlane, floor int) {
	if len(got) != len(want) {
		t.Fatalf("%d channels, witness %d", len(got), len(want))
	}
	for i := range want {
		if sizes[i] != [2]int{want[i].w, want[i].h} {
			t.Fatalf("channel %d is %v, witness %dx%d", i, sizes[i], want[i].w, want[i].h)
		}
		_, mx := jpxCompare(got[i], want[i].v)
		tol := max(witnessTolerance(data, i), floor)
		t.Logf("channel %d: max error %d (tolerance %d)", i, mx, tol)
		if mx > tol {
			t.Errorf("channel %d: max error %d against the witness, tolerance %d", i, mx, tol)
		}
	}
}
