package layers

import "testing"

func TestGradientFillDefaultsToTheLayer(t *testing.T) {
	if !NewGradientFill(EffectGradient{}).AlignWithLayer {
		t.Fatal("a new gradient fill is not aligned with the layer")
	}
}
