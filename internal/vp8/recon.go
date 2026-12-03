package vp8

const (
	ybps = 32 // stride of the luma work block
	cbps = 16 // stride of a chroma work block
)

// reconstruct predicts one macroblock into the work blocks, adds the
// residual and stores the result in the frame (sections 12 and 14). The
// neighbours are unfiltered pixels: the loop filter runs after the whole
// frame is reconstructed.
func (k *work) reconstruct(mb *mbInfo, mx, my int) {
	f := k.f
	k.fillBorders(mx, my)
	yw := k.yw[:]
	if mb.ymode == bPred {
		// Subblocks in the right column of rows 1-3 take their above-right
		// pixels from the macroblock above and to the right (section 12.3).
		for by := 1; by < 4; by++ {
			copy(yw[by*4*ybps+17:by*4*ybps+21], yw[17:21])
		}
		for j := 0; j < 16; j++ {
			o := (j>>2*4+1)*ybps + (j&3)*4 + 1
			predict4(mb.bmodes[j], yw, o, ybps)
			k.addResidual(yw, o, ybps, j)
		}
	} else {
		predictBlock(yw, ybps, 16, int(mb.ymode), mx > 0, my > 0)
		for j := 0; j < 16; j++ {
			o := (j>>2*4+1)*ybps + (j&3)*4 + 1
			k.addResidual(yw, o, ybps, j)
		}
	}
	predictBlock(k.uw[:], cbps, 8, int(mb.uvmode), mx > 0, my > 0)
	predictBlock(k.vw[:], cbps, 8, int(mb.uvmode), mx > 0, my > 0)
	for j := 0; j < 4; j++ {
		o := (j>>1*4+1)*cbps + (j&1)*4 + 1
		k.addResidual(k.uw[:], o, cbps, 16+j)
		k.addResidual(k.vw[:], o, cbps, 20+j)
	}
	ys, cs := f.YStride, f.UVStride
	yo := my*16*ys + mx*16
	for r := 0; r < 16; r++ {
		copy(f.Y[yo+r*ys:yo+r*ys+16], yw[(r+1)*ybps+1:(r+1)*ybps+17])
	}
	co := my*8*cs + mx*8
	for r := 0; r < 8; r++ {
		copy(f.U[co+r*cs:co+r*cs+8], k.uw[(r+1)*cbps+1:(r+1)*cbps+9])
		copy(f.V[co+r*cs:co+r*cs+8], k.vw[(r+1)*cbps+1:(r+1)*cbps+9])
	}
}

// fillBorders loads the row above and the column to the left of a
// macroblock into the work blocks. Outside the frame the row above reads 127
// and the column to the left 129 (section 12.2); the above-right pixels of
// the last macroblock in a row repeat its last above pixel.
func (k *work) fillBorders(mx, my int) {
	f := k.f
	ys, cs := f.YStride, f.UVStride
	yw, uw, vw := k.yw[:], k.uw[:], k.vw[:]
	yo := my*16*ys + mx*16
	co := my*8*cs + mx*8
	if my > 0 {
		copy(yw[1:17], f.Y[yo-ys:yo-ys+16])
		if mx < k.mbw-1 {
			copy(yw[17:21], f.Y[yo-ys+16:yo-ys+20])
		} else {
			v := f.Y[yo-ys+15]
			yw[17], yw[18], yw[19], yw[20] = v, v, v, v
		}
		copy(uw[1:9], f.U[co-cs:co-cs+8])
		copy(vw[1:9], f.V[co-cs:co-cs+8])
		if mx > 0 {
			yw[0], uw[0], vw[0] = f.Y[yo-ys-1], f.U[co-cs-1], f.V[co-cs-1]
		} else {
			yw[0], uw[0], vw[0] = 129, 129, 129
		}
	} else {
		for i := 0; i < 21; i++ {
			yw[i] = 127
		}
		for i := 0; i < 9; i++ {
			uw[i], vw[i] = 127, 127
		}
	}
	if mx > 0 {
		for r := 0; r < 16; r++ {
			yw[(r+1)*ybps] = f.Y[yo+r*ys-1]
		}
		for r := 0; r < 8; r++ {
			uw[(r+1)*cbps] = f.U[co+r*cs-1]
			vw[(r+1)*cbps] = f.V[co+r*cs-1]
		}
	} else {
		for r := 0; r < 16; r++ {
			yw[(r+1)*ybps] = 129
		}
		for r := 0; r < 8; r++ {
			uw[(r+1)*cbps] = 129
			vw[(r+1)*cbps] = 129
		}
	}
}

func clip255(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

// predictBlock fills an n x n block (16 for luma, 8 for chroma) from the
// border around it (section 12.2).
func predictBlock(b []uint8, stride, n, mode int, haveLeft, haveTop bool) {
	o := stride + 1
	switch mode {
	case dcPred:
		shift := 3
		if n == 16 {
			shift = 4
		}
		sum, v := 0, 128
		switch {
		case haveLeft && haveTop:
			for i := 0; i < n; i++ {
				sum += int(b[o-stride+i]) + int(b[o+i*stride-1])
			}
			v = (sum + n) >> (shift + 1)
		case haveTop:
			for i := 0; i < n; i++ {
				sum += int(b[o-stride+i])
			}
			v = (sum + n>>1) >> shift
		case haveLeft:
			for i := 0; i < n; i++ {
				sum += int(b[o+i*stride-1])
			}
			v = (sum + n>>1) >> shift
		}
		for r := 0; r < n; r++ {
			row := b[o+r*stride : o+r*stride+n]
			for c := range row {
				row[c] = uint8(v)
			}
		}
	case vPred:
		for r := 0; r < n; r++ {
			copy(b[o+r*stride:o+r*stride+n], b[o-stride:o-stride+n])
		}
	case hPred:
		for r := 0; r < n; r++ {
			v := b[o+r*stride-1]
			row := b[o+r*stride : o+r*stride+n]
			for c := range row {
				row[c] = v
			}
		}
	default: // tmPred
		p := int(b[o-stride-1])
		for r := 0; r < n; r++ {
			l := int(b[o+r*stride-1]) - p
			row := b[o+r*stride : o+r*stride+n]
			top := b[o-stride : o-stride+n]
			for c := range row {
				row[c] = clip255(l + int(top[c]))
			}
		}
	}
}

func avg3(x, y, z uint8) uint8 { return uint8((int(x) + 2*int(y) + int(z) + 2) >> 2) }
func avg2(x, y uint8) uint8    { return uint8((int(x) + int(y) + 1) >> 1) }

// predict4 predicts the 4x4 subblock at offset o (section 12.3).
func predict4(mode uint8, b []uint8, o, stride int) {
	var B [16]uint8
	predict4Block(mode, b, o, stride, &B)
	for r := 0; r < 4; r++ {
		copy(b[o+r*stride:o+r*stride+4], B[r*4:r*4+4])
	}
}

// predict4Block computes the prediction of subblock mode for the block at o
// into B (row-major, stride 4) from the pixels above and to the left of it.
func predict4Block(mode uint8, b []uint8, o, stride int, B *[16]uint8) {
	var A [8]uint8
	copy(A[:], b[o-stride:o-stride+8])
	L := [4]uint8{b[o-1], b[o+stride-1], b[o+2*stride-1], b[o+3*stride-1]}
	P := b[o-stride-1]
	switch mode {
	case bDC:
		v := uint8((int(A[0]) + int(A[1]) + int(A[2]) + int(A[3]) + int(L[0]) + int(L[1]) + int(L[2]) + int(L[3]) + 4) >> 3)
		for i := range B {
			B[i] = v
		}
	case bTM:
		for r := 0; r < 4; r++ {
			for c := 0; c < 4; c++ {
				B[r*4+c] = clip255(int(L[r]) + int(A[c]) - int(P))
			}
		}
	case bVE:
		row := [4]uint8{avg3(P, A[0], A[1]), avg3(A[0], A[1], A[2]), avg3(A[1], A[2], A[3]), avg3(A[2], A[3], A[4])}
		for r := 0; r < 4; r++ {
			copy(B[r*4:], row[:])
		}
	case bHE:
		v := [4]uint8{avg3(P, L[0], L[1]), avg3(L[0], L[1], L[2]), avg3(L[1], L[2], L[3]), avg3(L[2], L[3], L[3])}
		for r := 0; r < 4; r++ {
			for c := 0; c < 4; c++ {
				B[r*4+c] = v[r]
			}
		}
	case bLD:
		B[0] = avg3(A[0], A[1], A[2])
		B[1], B[4] = avg3(A[1], A[2], A[3]), avg3(A[1], A[2], A[3])
		v := avg3(A[2], A[3], A[4])
		B[2], B[5], B[8] = v, v, v
		v = avg3(A[3], A[4], A[5])
		B[3], B[6], B[9], B[12] = v, v, v, v
		v = avg3(A[4], A[5], A[6])
		B[7], B[10], B[13] = v, v, v
		v = avg3(A[5], A[6], A[7])
		B[11], B[14] = v, v
		B[15] = avg3(A[6], A[7], A[7])
	default:
		E := [9]uint8{L[3], L[2], L[1], L[0], P, A[0], A[1], A[2], A[3]}
		a3 := func(i int) uint8 { return avg3(E[i-1], E[i], E[i+1]) }
		a2 := func(i int) uint8 { return avg2(E[i], E[i+1]) }
		switch mode {
		case bRD:
			B[12] = a3(1)
			B[13], B[8] = a3(2), a3(2)
			B[14], B[9], B[4] = a3(3), a3(3), a3(3)
			B[15], B[10], B[5], B[0] = a3(4), a3(4), a3(4), a3(4)
			B[11], B[6], B[1] = a3(5), a3(5), a3(5)
			B[7], B[2] = a3(6), a3(6)
			B[3] = a3(7)
		case bVR:
			B[12] = a3(2)
			B[8] = a3(3)
			B[13], B[4] = a3(4), a3(4)
			B[9], B[0] = a2(4), a2(4)
			B[14], B[5] = a3(5), a3(5)
			B[10], B[1] = a2(5), a2(5)
			B[15], B[6] = a3(6), a3(6)
			B[11], B[2] = a2(6), a2(6)
			B[7] = a3(7)
			B[3] = a2(7)
		case bVL:
			a3a := func(i int) uint8 { return avg3(A[i-1], A[i], A[i+1]) }
			a2a := func(i int) uint8 { return avg2(A[i], A[i+1]) }
			B[0] = a2a(0)
			B[4] = a3a(1)
			B[8], B[1] = a2a(1), a2a(1)
			B[5], B[12] = a3a(2), a3a(2)
			B[9], B[2] = a2a(2), a2a(2)
			B[13], B[6] = a3a(3), a3a(3)
			B[10], B[3] = a2a(3), a2a(3)
			B[14], B[7] = a3a(4), a3a(4)
			B[11] = a3a(5)
			B[15] = a3a(6)
		case bHD:
			B[12] = a2(0)
			B[13] = a3(1)
			B[8], B[14] = a2(1), a2(1)
			B[9], B[15] = a3(2), a3(2)
			B[10], B[4] = a2(2), a2(2)
			B[11], B[5] = a3(3), a3(3)
			B[6], B[0] = a2(3), a2(3)
			B[7], B[1] = a3(4), a3(4)
			B[2] = a3(5)
			B[3] = a3(6)
		default: // bHU
			B[0] = avg2(L[0], L[1])
			B[1] = avg3(L[0], L[1], L[2])
			B[2], B[4] = avg2(L[1], L[2]), avg2(L[1], L[2])
			B[3], B[5] = avg3(L[1], L[2], L[3]), avg3(L[1], L[2], L[3])
			B[6], B[8] = avg2(L[2], L[3]), avg2(L[2], L[3])
			B[7], B[9] = avg3(L[2], L[3], L[3]), avg3(L[2], L[3], L[3])
			B[10], B[11], B[12], B[13], B[14], B[15] = L[3], L[3], L[3], L[3], L[3], L[3]
		}
	}
}

// addResidual adds the inverse transform of block j to the 4x4 pixels at o.
func (k *work) addResidual(b []uint8, o, stride, j int) {
	c := &k.blk[j]
	switch {
	case k.ends[j] > 1:
		idctAdd(b, o, stride, c)
	case c[0] != 0:
		dc := (int(c[0]) + 4) >> 3
		for r := 0; r < 4; r++ {
			row := b[o+r*stride : o+r*stride+4]
			for i := range row {
				row[i] = clip255(int(row[i]) + dc)
			}
		}
	}
}

// idctAdd is the inverse DCT of section 14.4 (vertical pass first), added to
// the prediction.
func idctAdd(b []uint8, o, stride int, c *[16]int16) {
	var t [16]int
	for i := 0; i < 4; i++ {
		c0, c4, c8, c12 := int(c[i]), int(c[4+i]), int(c[8+i]), int(c[12+i])
		a1 := c0 + c8
		b1 := c0 - c8
		c1 := (c4*35468)>>16 - (c12 + (c12*20091)>>16)
		d1 := c4 + (c4*20091)>>16 + (c12*35468)>>16
		t[i] = a1 + d1
		t[12+i] = a1 - d1
		t[4+i] = b1 + c1
		t[8+i] = b1 - c1
	}
	for i := 0; i < 4; i++ {
		r0, r1, r2, r3 := t[4*i], t[4*i+1], t[4*i+2], t[4*i+3]
		a1 := r0 + r2
		b1 := r0 - r2
		c1 := (r1*35468)>>16 - (r3 + (r3*20091)>>16)
		d1 := r1 + (r1*20091)>>16 + (r3*35468)>>16
		row := b[o+i*stride : o+i*stride+4]
		row[0] = clip255(int(row[0]) + (a1+d1+4)>>3)
		row[3] = clip255(int(row[3]) + (a1-d1+4)>>3)
		row[1] = clip255(int(row[1]) + (b1+c1+4)>>3)
		row[2] = clip255(int(row[2]) + (b1-c1+4)>>3)
	}
}

// iwht is the inverse Walsh-Hadamard transform of the Y2 block (section
// 14.3); output i becomes the DC of luma block i.
func iwht(in *[16]int16, blk *[25][16]int16) {
	var t [16]int
	for i := 0; i < 4; i++ {
		a1 := int(in[i]) + int(in[12+i])
		b1 := int(in[4+i]) + int(in[8+i])
		c1 := int(in[4+i]) - int(in[8+i])
		d1 := int(in[i]) - int(in[12+i])
		t[i] = a1 + b1
		t[4+i] = c1 + d1
		t[8+i] = a1 - b1
		t[12+i] = d1 - c1
	}
	for i := 0; i < 4; i++ {
		a1 := t[4*i] + t[4*i+3]
		b1 := t[4*i+1] + t[4*i+2]
		c1 := t[4*i+1] - t[4*i+2]
		d1 := t[4*i] - t[4*i+3]
		blk[4*i][0] = int16((a1 + b1 + 3) >> 3)
		blk[4*i+1][0] = int16((c1 + d1 + 3) >> 3)
		blk[4*i+2][0] = int16((a1 - b1 + 3) >> 3)
		blk[4*i+3][0] = int16((d1 - c1 + 3) >> 3)
	}
}
