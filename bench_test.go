package aacsyntax_test

import (
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/aethiopicuschan/aacsyntax"
)

// broadcastFrame returns a frame that resembles those of digital television:
// stereo at 48 kHz and about 200 kbit/s.
func broadcastFrame() (frame []byte) {
	rng := rand.New(rand.NewPCG(1, 2))
	channel := func() (c testChannel) {
		c = testChannel{gain: 150, values: func(i int) int { return rng.IntN(5) - 2 }}
		var bands []testBand
		for i := range 42 {
			bands = append(bands, testBand{book: []int{11, 9, 7, 5, 3}[i/9], delta: rng.IntN(5) - 2})
		}
		c.bands = [][]testBand{bands}
		return
	}
	w := &blockWriter{rate: 3}
	w.pair(0, true, 1, channel(), channel())
	w.fill(nil)
	w.end()
	frame = w.adts(adtsFields{profile: 1, rate: 3, configuration: 2})
	return
}

func BenchmarkParseADTS(b *testing.B) {
	frame := broadcastFrame()
	var f aacsyntax.Frame
	assert.NoError(b, f.ParseADTS(frame))
	b.SetBytes(int64(len(frame)))
	b.ReportAllocs()
	for b.Loop() {
		if err := f.ParseADTS(frame); err != nil {
			b.Fatal(err)
		}
	}
}
