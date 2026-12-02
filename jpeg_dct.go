package oneimage

import "math"

// The DCT kernels of the JPEG codec: the accurate integer inverse transform
// (the Loeffler, Ligtenberg and Moschytz factorisation with 13-bit constants),
// the reduced-size inverse transforms for 1/2, 1/4 and 1/8 decoding, and the
// matching forward transform. Everything is integer arithmetic, so the output
// is the same on every platform.

const (
	dctConstBits = 13
	// 1.0 scaled by 2^13 for the constants of the factorisation: sqrt(2)*cos
	// terms of T.81 A.3.3 as the LLM flowgraph uses them.
	fix0_298631336 = 2446
	fix0_390180644 = 3196
	fix0_541196100 = 4433
	fix0_765366865 = 6270
	fix0_899976223 = 7373
	fix1_175875602 = 9633
	fix1_501321110 = 12299
	fix1_847759065 = 15137
	fix1_961570560 = 16069
	fix2_053119869 = 16819
	fix2_562915447 = 20995
	fix3_072711026 = 25172
)

type jpegSample interface{ ~uint8 | ~uint16 }

// jpegIDCT performs the 8x8 inverse DCT of the dequantised block (coef times
// quant) and stores the level-shifted, clamped samples at dst with the given
// row stride. bits is the sample precision (8 or 12).
func jpegIDCT[T jpegSample](coef *[64]int16, quant *[64]int32, dst []T, stride int, bits uint) {
	// Pass 1 keeps extra fractional bits; fewer at 12 bits so that
	// intermediate values stay inside 32 bits.
	pass1 := uint(2)
	if bits > 8 {
		pass1 = 1
	}
	var ws [64]int32
	s1 := dctConstBits - pass1
	r1 := int32(1) << (s1 - 1)
	for c := 0; c < 8; c++ {
		i0 := int32(coef[c]) * quant[c]
		if coef[c+8] == 0 && coef[c+16] == 0 && coef[c+24] == 0 && coef[c+32] == 0 &&
			coef[c+40] == 0 && coef[c+48] == 0 && coef[c+56] == 0 {
			v := i0 << pass1
			ws[c], ws[c+8], ws[c+16], ws[c+24] = v, v, v, v
			ws[c+32], ws[c+40], ws[c+48], ws[c+56] = v, v, v, v
			continue
		}
		i1 := int32(coef[c+8]) * quant[c+8]
		i2 := int32(coef[c+16]) * quant[c+16]
		i3 := int32(coef[c+24]) * quant[c+24]
		i4 := int32(coef[c+32]) * quant[c+32]
		i5 := int32(coef[c+40]) * quant[c+40]
		i6 := int32(coef[c+48]) * quant[c+48]
		i7 := int32(coef[c+56]) * quant[c+56]
		t10, t11, t12, t13, o0, o1, o2, o3 := idct1D(i0, i1, i2, i3, i4, i5, i6, i7)
		ws[c] = (t10 + o3 + r1) >> s1
		ws[c+56] = (t10 - o3 + r1) >> s1
		ws[c+8] = (t11 + o2 + r1) >> s1
		ws[c+48] = (t11 - o2 + r1) >> s1
		ws[c+16] = (t12 + o1 + r1) >> s1
		ws[c+40] = (t12 - o1 + r1) >> s1
		ws[c+24] = (t13 + o0 + r1) >> s1
		ws[c+32] = (t13 - o0 + r1) >> s1
	}
	s2 := dctConstBits + pass1 + 3
	r2 := int32(1) << (s2 - 1)
	center := int32(1) << (bits - 1)
	maxv := int32(1)<<bits - 1
	for r := 0; r < 8; r++ {
		w := ws[r*8 : r*8+8 : r*8+8]
		row := dst[r*stride : r*stride+8 : r*stride+8]
		if w[1]|w[2]|w[3]|w[4]|w[5]|w[6]|w[7] == 0 {
			// Only the row's first term is left: all eight outputs are equal.
			v := T(clampI32(((w[0]+int32(1)<<(pass1+2))>>(pass1+3))+center, maxv))
			row[0], row[1], row[2], row[3], row[4], row[5], row[6], row[7] = v, v, v, v, v, v, v, v
			continue
		}
		t10, t11, t12, t13, o0, o1, o2, o3 := idct1D(w[0], w[1], w[2], w[3], w[4], w[5], w[6], w[7])
		row[0] = T(clampI32(((t10+o3+r2)>>s2)+center, maxv))
		row[7] = T(clampI32(((t10-o3+r2)>>s2)+center, maxv))
		row[1] = T(clampI32(((t11+o2+r2)>>s2)+center, maxv))
		row[6] = T(clampI32(((t11-o2+r2)>>s2)+center, maxv))
		row[2] = T(clampI32(((t12+o1+r2)>>s2)+center, maxv))
		row[5] = T(clampI32(((t12-o1+r2)>>s2)+center, maxv))
		row[3] = T(clampI32(((t13+o0+r2)>>s2)+center, maxv))
		row[4] = T(clampI32(((t13-o0+r2)>>s2)+center, maxv))
	}
}

// idct1D is one 8-point inverse transform scaled by 2^13: the four even-part
// sums and the four odd-part terms, which the caller combines.
func idct1D(i0, i1, i2, i3, i4, i5, i6, i7 int32) (t10, t11, t12, t13, o0, o1, o2, o3 int32) {
	// Even part: rotation of inputs 2 and 6, plus the sum and difference of
	// inputs 0 and 4.
	z1 := (i2 + i6) * fix0_541196100
	tmp2 := z1 + i6*(-fix1_847759065)
	tmp3 := z1 + i2*fix0_765366865
	tmp0 := (i0 + i4) << dctConstBits
	tmp1 := (i0 - i4) << dctConstBits
	t10 = tmp0 + tmp3
	t13 = tmp0 - tmp3
	t11 = tmp1 + tmp2
	t12 = tmp1 - tmp2
	// Odd part: inputs 1, 3, 5 and 7.
	o0, o1, o2, o3 = i7, i5, i3, i1
	z1 = o0 + o3
	z2 := o1 + o2
	z3 := o0 + o2
	z4 := o1 + o3
	z5 := (z3 + z4) * fix1_175875602
	o0 *= fix0_298631336
	o1 *= fix2_053119869
	o2 *= fix3_072711026
	o3 *= fix1_501321110
	z1 *= -fix0_899976223
	z2 *= -fix2_562915447
	z3 *= -fix1_961570560
	z4 *= -fix0_390180644
	z3 += z5
	z4 += z5
	o0 += z1 + z3
	o1 += z2 + z4
	o2 += z2 + z3
	o3 += z1 + z4
	return
}

func clampI32(v, maxv int32) int32 {
	if v < 0 {
		return 0
	}
	if v > maxv {
		return maxv
	}
	return v
}

// jpegIDCTDC stores the block of a coefficient array with only a DC term.
func jpegIDCTDC[T jpegSample](dc int32, quant0 int32, dst []T, stride int, n int, bits uint) {
	v := (dc*quant0 + 4) >> 3
	v = clampI32(v+int32(1)<<(bits-1), int32(1)<<bits-1)
	for y := 0; y < n; y++ {
		row := dst[y*stride : y*stride+n]
		for x := range row {
			row[x] = T(v)
		}
	}
}

// reducedMat[k] holds, for the output sizes 2 and 4 (k = 1 and 2), the
// matrix that maps the 8 coefficients of one dimension to n output samples.
// Each output sample is the mean of the 8/n samples of the full inverse
// transform it replaces, which is the reduced-size inverse DCT of T.81 A.3.3
// applied to a block that was filtered and decimated in the DCT domain: the
// weights are 0.5*C(u)*mean(cos((2i+1)u*pi/16)). They are stored scaled by
// 2^13 times redScale (4*sqrt(2) for 4 outputs, 8*sqrt(2) for 2), which keeps
// the constants large enough that rounding them costs well under a level;
// redShift1 and redShift2 take the scale back out after each pass, leaving
// two fractional bits between the passes (one at 12 bits).
var reducedMat [3][4][8]int32

var (
	redShift1 = [3]uint{0, 13, 12}
	redShift2 = [3]uint{0, 20, 19}
)

func init() {
	for k, n := range [...]int{0, 2, 4} {
		if n == 0 {
			continue
		}
		g := 8 / n
		scale := 4 * math.Sqrt2
		if n == 2 {
			scale = 8 * math.Sqrt2
		}
		for m := 0; m < n; m++ {
			for u := 0; u < 8; u++ {
				cu := 1.0
				if u == 0 {
					cu = 1 / math.Sqrt2
				}
				var s float64
				for i := m * g; i < (m+1)*g; i++ {
					s += math.Cos(float64(2*i+1) * float64(u) * math.Pi / 16)
				}
				a := 0.5 * cu * s / float64(g)
				if u == 4 || math.Abs(a) < 1e-9 {
					a = 0
				}
				reducedMat[k][m][u] = int32(math.Round(a * scale * (1 << dctConstBits)))
			}
		}
	}
}

// jpegIDCTReduced computes the n x n (n = 2 or 4) reduced inverse DCT.
func jpegIDCTReduced[T jpegSample](coef *[64]int16, quant *[64]int32, dst []T, stride int, n int, bits uint) {
	k := 1
	if n == 4 {
		k = 2
	}
	mat := &reducedMat[k]
	s1, s2 := redShift1[k], redShift2[k]
	if bits > 8 {
		// One fractional bit between the passes keeps 12-bit sums in range.
		s1++
		s2--
	}
	var tmp [4][8]int64 // tmp[m][col]: columns transformed to n rows
	for c := 0; c < 8; c++ {
		if c == 4 {
			continue // the weight of the fourth frequency is zero
		}
		var col [8]int64
		for r := 0; r < 8; r++ {
			col[r] = int64(coef[r*8+c]) * int64(quant[r*8+c])
		}
		for m := 0; m < n; m++ {
			var s int64
			for u := 0; u < 8; u++ {
				s += int64(mat[m][u]) * col[u]
			}
			tmp[m][c] = (s + 1<<(s1-1)) >> s1
		}
	}
	center := int64(1) << (bits - 1)
	maxv := int64(1)<<bits - 1
	for m := 0; m < n; m++ {
		for x := 0; x < n; x++ {
			var s int64
			for u := 0; u < 8; u++ {
				s += int64(mat[x][u]) * tmp[m][u]
			}
			v := ((s + 1<<(s2-1)) >> s2) + center
			if v < 0 {
				v = 0
			} else if v > maxv {
				v = maxv
			}
			dst[m*stride+x] = T(v)
		}
	}
}

// jpegFDCT is the forward 8x8 DCT of level-shifted samples, in place. The
// output is the true DCT scaled up by 8, which the quantiser divides out.
func jpegFDCT(d *[64]int32) {
	const pass1 = 2
	for r := 0; r < 8; r++ {
		w := d[r*8 : r*8+8 : r*8+8]
		t0 := w[0] + w[7]
		t7 := w[0] - w[7]
		t1 := w[1] + w[6]
		t6 := w[1] - w[6]
		t2 := w[2] + w[5]
		t5 := w[2] - w[5]
		t3 := w[3] + w[4]
		t4 := w[3] - w[4]
		t10 := t0 + t3
		t13 := t0 - t3
		t11 := t1 + t2
		t12 := t1 - t2
		w[0] = (t10 + t11) << pass1
		w[4] = (t10 - t11) << pass1
		z1 := (t12 + t13) * fix0_541196100
		w[2] = (z1 + t13*fix0_765366865 + 1<<(dctConstBits-pass1-1)) >> (dctConstBits - pass1)
		w[6] = (z1 - t12*fix1_847759065 + 1<<(dctConstBits-pass1-1)) >> (dctConstBits - pass1)
		z1 = t4 + t7
		z2 := t5 + t6
		z3 := t4 + t6
		z4 := t5 + t7
		z5 := (z3 + z4) * fix1_175875602
		t4 *= fix0_298631336
		t5 *= fix2_053119869
		t6 *= fix3_072711026
		t7 *= fix1_501321110
		z1 *= -fix0_899976223
		z2 *= -fix2_562915447
		z3 *= -fix1_961570560
		z4 *= -fix0_390180644
		z3 += z5
		z4 += z5
		const rr = 1 << (dctConstBits - pass1 - 1)
		w[7] = (t4 + z1 + z3 + rr) >> (dctConstBits - pass1)
		w[5] = (t5 + z2 + z4 + rr) >> (dctConstBits - pass1)
		w[3] = (t6 + z2 + z3 + rr) >> (dctConstBits - pass1)
		w[1] = (t7 + z1 + z4 + rr) >> (dctConstBits - pass1)
	}
	for c := 0; c < 8; c++ {
		t0 := d[c] + d[c+56]
		t7 := d[c] - d[c+56]
		t1 := d[c+8] + d[c+48]
		t6 := d[c+8] - d[c+48]
		t2 := d[c+16] + d[c+40]
		t5 := d[c+16] - d[c+40]
		t3 := d[c+24] + d[c+32]
		t4 := d[c+24] - d[c+32]
		t10 := t0 + t3
		t13 := t0 - t3
		t11 := t1 + t2
		t12 := t1 - t2
		d[c] = (t10 + t11 + 1<<(pass1-1)) >> pass1
		d[c+32] = (t10 - t11 + 1<<(pass1-1)) >> pass1
		z1 := (t12 + t13) * fix0_541196100
		const s = dctConstBits + pass1
		const rr = 1 << (s - 1)
		d[c+16] = (z1 + t13*fix0_765366865 + rr) >> s
		d[c+48] = (z1 - t12*fix1_847759065 + rr) >> s
		z1 = t4 + t7
		z2 := t5 + t6
		z3 := t4 + t6
		z4 := t5 + t7
		z5 := (z3 + z4) * fix1_175875602
		t4 *= fix0_298631336
		t5 *= fix2_053119869
		t6 *= fix3_072711026
		t7 *= fix1_501321110
		z1 *= -fix0_899976223
		z2 *= -fix2_562915447
		z3 *= -fix1_961570560
		z4 *= -fix0_390180644
		z3 += z5
		z4 += z5
		d[c+56] = (t4 + z1 + z3 + rr) >> s
		d[c+40] = (t5 + z2 + z4 + rr) >> s
		d[c+24] = (t6 + z2 + z3 + rr) >> s
		d[c+8] = (t7 + z1 + z4 + rr) >> s
	}
}
