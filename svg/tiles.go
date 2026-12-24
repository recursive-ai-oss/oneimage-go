package svg

import "sync"

// tileKey is everything the pixels of a pattern tile depend on when the
// pattern is used outside any other reference.
type tileKey struct {
	content *node
	w, h    int
	m       mat // content space to tile pixels
	vp      [2]float64
}

// tileCache keeps the pattern tiles of one render, so that shapes and bands
// painted with the same tile draw it once. What it keeps is bounded by the
// size of one largest tile.
type tileCache struct {
	mu     sync.Mutex
	tiles  map[tileKey]*layer
	pixels int
}

func (tc *tileCache) get(k tileKey) *layer {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	return tc.tiles[k]
}

func (tc *tileCache) put(k tileKey, l *layer, max int) {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	if _, ok := tc.tiles[k]; ok || k.w*k.h > max-tc.pixels {
		return
	}
	if tc.tiles == nil {
		tc.tiles = map[tileKey]*layer{}
	}
	tc.tiles[k] = l
	tc.pixels += k.w * k.h
}
