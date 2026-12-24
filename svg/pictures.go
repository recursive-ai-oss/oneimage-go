package svg

import (
	"bytes"
	"crypto/sha256"
	"sync"

	"recursiveai.org/go/oneimage"
)

// pictureSet is the pixels of the pictures embedded in a document that one
// render has decoded, shared by its bands: each distinct picture counts once
// against Limits.MaxTotalImagePixels.
type pictureSet struct {
	mu     sync.Mutex
	seen   map[[sha256.Size]byte]bool
	pixels int64
}

// add counts a picture and reports whether it had been counted before.
func (s *pictureSet) add(payload []byte, pixels int64, max int) (bool, error) {
	key := sha256.Sum256(payload)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen[key] {
		return true, nil
	}
	if s.pixels+pixels > int64(max) {
		return false, errLimit("total image pixels", s.pixels+pixels, int64(max))
	}
	if s.seen == nil {
		s.seen = map[[sha256.Size]byte]bool{}
	}
	s.seen[key] = true
	s.pixels += pixels
	return false, nil
}

// decodePicture decodes the first frame of an embedded raster picture. Its
// size is counted from the header, before it is decoded. Decoding the same
// picture again is work its painted pixels may not show, so it counts as
// painting too.
func (r *renderer) decodePicture(payload []byte) (*oneimage.Image, error) {
	limits := oneimage.WithLimits(r.cfg.imgLimits)
	if info, err := oneimage.Identify(bytes.NewReader(payload), limits); err == nil {
		pixels := int64(info.Width) * int64(info.Height)
		again, err := r.budget.pictures.add(payload, pixels, r.lim.MaxTotalImagePixels)
		if err != nil {
			return nil, err
		}
		if again {
			if err := r.charge(pixels); err != nil {
				return nil, err
			}
		}
	}
	return oneimage.DecodeBytes(payload, limits, oneimage.WithFrameLimit(1))
}
