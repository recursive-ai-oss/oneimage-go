//go:build race

package oneimage

// raceEnabled is true under the race detector, which makes allocation counts meaningless.
const raceEnabled = true
