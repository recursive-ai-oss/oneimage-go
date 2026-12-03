package bench

import (
	"bytes"
	"compress/flate"
	"fmt"
	"io"
	"testing"

	"recursiveai.org/go/oneimage/bench/corpus"
	oflate "recursiveai.org/go/oneimage/internal/flate"
)

var flateSets = []struct {
	name string
	mk   func() []byte
}{
	{"mixed", func() []byte { return corpus.Mixed(8<<20, 51) }},
	{"filtered", func() []byte { return corpus.Filtered(8<<20, 52) }},
}

func BenchmarkDeflate(b *testing.B) {
	for _, set := range flateSets {
		set := set
		b.Run("data="+set.name, func(b *testing.B) { benchDeflate(b, memo("flate"+set.name, set.mk)) })
	}
}

func benchDeflate(b *testing.B, data []byte) {
	for _, lvl := range []int{1, 6, 9} {
		var ours bytes.Buffer
		w := oflate.NewWriter(&ours, lvl)
		w.Write(data)
		w.Close()
		back, err := io.ReadAll(flate.NewReader(bytes.NewReader(ours.Bytes())))
		if err != nil || !bytes.Equal(back, data) {
			b.Fatalf("level %d: stdlib cannot read our stream: %v", lvl, err)
		}
		b.Run(fmt.Sprintf("level=%d/impl=stdlib", lvl), func(b *testing.B) {
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			var buf bytes.Buffer
			w, _ := flate.NewWriter(&buf, lvl)
			for b.Loop() {
				buf.Reset()
				w.Reset(&buf)
				w.Write(data)
				w.Close()
			}
			b.ReportMetric(float64(buf.Len()), "bytes")
		})
		b.Run(fmt.Sprintf("level=%d/impl=oneimage", lvl), func(b *testing.B) {
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			var buf bytes.Buffer
			w := oflate.NewWriter(&buf, lvl)
			for b.Loop() {
				buf.Reset()
				w.Reset(&buf, lvl, false)
				w.Write(data)
				w.Close()
			}
			b.ReportMetric(float64(buf.Len()), "bytes")
		})
		// The multi-goroutine writer the PNG, TIFF and other encoders use for
		// large data: deterministic output, spread over GOMAXPROCS.
		b.Run(fmt.Sprintf("level=%d/impl=oneimage-parallel", lvl), func(b *testing.B) {
			var chk bytes.Buffer
			pw := oflate.NewParallel(&chk, lvl, false, 0)
			pw.Write(data)
			pw.Close()
			if back, err := io.ReadAll(flate.NewReader(&chk)); err != nil || !bytes.Equal(back, data) {
				b.Fatalf("level %d: stdlib cannot read the parallel stream: %v", lvl, err)
			}
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			var buf bytes.Buffer
			for b.Loop() {
				buf.Reset()
				pw := oflate.NewParallel(&buf, lvl, false, 0)
				pw.Write(data)
				pw.Close()
			}
			b.ReportMetric(float64(buf.Len()), "bytes")
		})
	}
}

func BenchmarkInflate(b *testing.B) {
	for _, set := range flateSets {
		set := set
		b.Run("data="+set.name, func(b *testing.B) { benchInflate(b, memo("flate"+set.name, set.mk)) })
	}
}

func benchInflate(b *testing.B, data []byte) {
	var comp bytes.Buffer
	w, _ := flate.NewWriter(&comp, 6)
	w.Write(data)
	w.Close()
	zdata := comp.Bytes()
	buf := make([]byte, len(data))
	or := oflate.NewReader(bytes.NewReader(zdata))
	if _, err := io.ReadFull(or, buf); err != nil || !bytes.Equal(buf, data) {
		b.Fatalf("our inflate differs: %v", err)
	}
	b.Run("impl=stdlib", func(b *testing.B) {
		b.SetBytes(int64(len(data)))
		b.ReportAllocs()
		r := flate.NewReader(bytes.NewReader(zdata))
		for b.Loop() {
			r.(flate.Resetter).Reset(bytes.NewReader(zdata), nil)
			if _, err := io.ReadFull(r, buf); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("impl=oneimage", func(b *testing.B) {
		b.SetBytes(int64(len(data)))
		b.ReportAllocs()
		r := oflate.NewReader(bytes.NewReader(zdata))
		for b.Loop() {
			r.Reset(bytes.NewReader(zdata), false)
			if _, err := io.ReadFull(r, buf); err != nil {
				b.Fatal(err)
			}
		}
	})
}
