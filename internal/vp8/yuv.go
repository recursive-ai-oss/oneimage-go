package vp8

// YUV to RGB, with the chroma planes upsampled bilinearly ("fancy"
// upsampling: each output chroma sample mixes its four nearest samples with
// weights 9, 3, 3 and 1 over sixteen), then converted with the BT.601
// limited-range fixed-point formula of libwebp's default output.

func yuvToRGB(y, u, v int) (r, g, b byte) {
	yy := (y * 19077) >> 8
	ri := (yy + (v*26149)>>8 - 14234) >> 6
	gi := (yy - (u*6419)>>8 - (v*13320)>>8 + 8708) >> 6
	bi := (yy + (u*33050)>>8 - 17685) >> 6
	return clip255(ri), clip255(gi), clip255(bi)
}

// ToRGB writes the cropped frame into dst as RGB (channels 3) or RGBA with
// alpha 255 (channels 4), rows stride bytes apart.
func (f *Frame) ToRGB(dst []byte, stride, channels int) {
	w, h := f.Width, f.Height
	cw, ch := (w+1)>>1, (h+1)>>1
	// Rows read the planes and write their own output, so bands run side by side.
	parallelRows(f.workers, h, w*h, func(y0, y1 int) {
		ur := make([]byte, w)
		vr := make([]byte, w)
		for y := y0; y < y1; y++ {
			cy := y >> 1
			ny := cy + 1
			if y&1 == 0 {
				ny = cy - 1
			}
			if ny < 0 {
				ny = 0
			}
			if ny >= ch {
				ny = ch - 1
			}
			upsampleRow(ur, f.U[cy*f.UVStride:cy*f.UVStride+cw], f.U[ny*f.UVStride:ny*f.UVStride+cw])
			upsampleRow(vr, f.V[cy*f.UVStride:cy*f.UVStride+cw], f.V[ny*f.UVStride:ny*f.UVStride+cw])
			yrow := f.Y[y*f.YStride : y*f.YStride+w]
			out := dst[y*stride:]
			if channels == 4 {
				out = out[:4*w]
				for x, yv := range yrow {
					r, g, b := yuvToRGB(int(yv), int(ur[x]), int(vr[x]))
					out[4*x], out[4*x+1], out[4*x+2], out[4*x+3] = r, g, b, 255
				}
			} else {
				out = out[:3*w]
				for x, yv := range yrow {
					r, g, b := yuvToRGB(int(yv), int(ur[x]), int(vr[x]))
					out[3*x], out[3*x+1], out[3*x+2] = r, g, b
				}
			}
		}
	})
}

// upsampleRow expands one chroma row to full width, mixing the near row with
// the vertically adjacent far row.
func upsampleRow(dst, near, far []byte) {
	w := len(dst)
	cw := len(near)
	for x := 0; x < w; x++ {
		cx := x >> 1
		nx := cx + 1
		if x&1 == 0 {
			nx = cx - 1
		}
		if nx < 0 {
			nx = 0
		}
		if nx >= cw {
			nx = cw - 1
		}
		dst[x] = byte((9*int(near[cx]) + 3*int(near[nx]) + 3*int(far[cx]) + int(far[nx]) + 8) >> 4)
	}
}
