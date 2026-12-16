package aacsyntax_test

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/aethiopicuschan/aacsyntax"
)

// repeatBands returns n bands with the same content.
func repeatBands(n int, band testBand) (bands []testBand) {
	bands = slices.Repeat([]testBand{band}, n)
	return
}

// longChannel returns a channel with a long window that uses all codebooks
// with a spectrum.
func longChannel(gain int) (c testChannel) {
	var bands []testBand
	for book := range 12 {
		bands = append(bands, testBand{book: book, delta: book%3 - 1}, testBand{book: book, delta: 1})
	}
	c = testChannel{gain: gain, bands: [][]testBand{bands}, values: func(i int) int { return i%3 - 1 }}
	return
}

// shortChannel returns a channel with short windows in groups of 3, 1 and 4.
func shortChannel(gain int) (c testChannel) {
	c = testChannel{
		gain: gain, sequence: aacsyntax.EightShort, grouping: 0b1100111,
		bands: [][]testBand{
			append(repeatBands(8, testBand{book: 5, delta: -1}), repeatBands(4, testBand{book: 11, delta: 2})...),
			append(repeatBands(5, testBand{book: 0}), repeatBands(7, testBand{book: 3, delta: -3})...),
			append(repeatBands(9, testBand{book: 8, delta: 1}), repeatBands(3, testBand{book: 2, delta: 0})...),
		},
		values: func(i int) int { return i%3 - 1 },
	}
	return
}

// minimalChannel returns a channel without any bands.
func minimalChannel(gain int) (c testChannel) {
	c = testChannel{gain: gain}
	return
}

// validBlocks are blocks that cover the supported syntax.
var validBlocks = []struct {
	name          string
	configuration int
	build         func(w *blockWriter)
	// noiseLimited tells that a noise energy limits the reduction of a gain.
	// Going beyond that is not a violation of the syntax.
	noiseLimited bool
}{
	{name: "silent mono", configuration: 1, build: func(w *blockWriter) {
		w.single(aacsyntax.SCE, 0, minimalChannel(0))
	}},
	{name: "mono with all codebooks", configuration: 1, build: func(w *blockWriter) {
		w.single(aacsyntax.SCE, 3, longChannel(140))
	}},
	{name: "start and stop windows", configuration: 1, build: func(w *blockWriter) {
		start, stop := longChannel(140), longChannel(141)
		start.sequence, stop.sequence = aacsyntax.LongStart, aacsyntax.LongStop
		w.single(aacsyntax.SCE, 0, start)
		w.single(aacsyntax.SCE, 1, stop)
	}},
	{name: "short windows", configuration: 1, build: func(w *blockWriter) {
		w.single(aacsyntax.SCE, 0, shortChannel(120))
	}},
	{name: "all bands", configuration: 1, build: func(w *blockWriter) {
		long := testChannel{gain: 100, bands: [][]testBand{repeatBands(len(aacsyntax.BandOffsets(w.rate, false))-1, testBand{book: 1})}}
		short := testChannel{gain: 100, sequence: aacsyntax.EightShort}
		for range 8 {
			short.bands = append(short.bands, repeatBands(len(aacsyntax.BandOffsets(w.rate, true))-1, testBand{book: 7}))
		}
		w.single(aacsyntax.SCE, 0, long)
		w.single(aacsyntax.SCE, 1, short)
	}},
	{name: "stereo without common window", configuration: 2, build: func(w *blockWriter) {
		w.pair(0, false, 0, longChannel(130), shortChannel(150))
	}},
	{name: "silent stereo", configuration: 2, build: func(w *blockWriter) {
		w.pair(0, true, 0, minimalChannel(7), minimalChannel(9))
	}},
	{name: "stereo with M/S per band", configuration: 2, build: func(w *blockWriter) {
		w.pair(0, true, 1, longChannel(130), longChannel(131))
	}},
	{name: "stereo with M/S per band and short windows", configuration: 2, build: func(w *blockWriter) {
		w.pair(0, true, 1, shortChannel(130), shortChannel(131))
	}},
	{name: "stereo with M/S in all bands", configuration: 2, build: func(w *blockWriter) {
		w.pair(0, true, 2, longChannel(130), longChannel(131))
	}},
	{name: "intensity stereo", configuration: 2, build: func(w *blockWriter) {
		right := longChannel(60)
		for i := range right.bands[0] {
			if i >= 10 {
				right.bands[0][i] = testBand{book: 14 + i%2, delta: -30 + i}
			}
		}
		w.pair(0, true, 1, longChannel(130), right)
	}},
	{name: "PNS", configuration: 2, noiseLimited: true, build: func(w *blockWriter) {
		left, right := longChannel(130), longChannel(120)
		left.bands[0][4] = testBand{book: 13, delta: -70}
		left.bands[0][9] = testBand{book: 13, delta: -20}
		left.bands[0][20] = testBand{book: 13, delta: 50}
		right.bands[0][23] = testBand{book: 13, delta: 255}
		w.pair(0, true, 1, left, right)
	}},
	{name: "TNS", configuration: 1, build: func(w *blockWriter) {
		long, short := longChannel(130), shortChannel(130)
		long.tns = []testTNS{{fine: true, filters: []testFilter{
			{length: 10, order: 12}, {length: 5, order: 0}, {length: 20, order: 7, compress: true},
		}}}
		short.tns = make([]testTNS, 8)
		short.tns[2] = testTNS{filters: []testFilter{{length: 9, order: 7}}}
		short.tns[7] = testTNS{fine: true, filters: []testFilter{{length: 3, order: 1, compress: true}}}
		w.single(aacsyntax.SCE, 0, long)
		w.single(aacsyntax.SCE, 1, short)
	}},
	{name: "pulses", configuration: 1, build: func(w *blockWriter) {
		one, four := longChannel(130), longChannel(130)
		one.pulses = []testPulse{{offset: 31, amp: 15}}
		four.pulseStart = len(aacsyntax.BandOffsets(w.rate, false)) - 2
		four.pulses = []testPulse{{offset: 3, amp: 1}, {offset: 0, amp: 0}, {offset: 31, amp: 7}, {offset: 1, amp: 15}}
		if w.rate == 12 {
			four.pulseStart--
		}
		four.pulseStart -= 2
		w.single(aacsyntax.SCE, 0, one)
		w.single(aacsyntax.SCE, 1, four)
	}},
	{name: "escape sequences", configuration: 1, build: func(w *blockWriter) {
		c := testChannel{gain: 100, bands: [][]testBand{repeatBands(20, testBand{book: 11})}}
		values := []int{15, 16, -17, 31, 32, -63, 64, 0, 1023, 4096, -8191, 8191}
		c.values = func(i int) int { return values[i%len(values)] }
		w.single(aacsyntax.SCE, 0, c)
	}},
	{name: "5.1 channels", configuration: 6, build: func(w *blockWriter) {
		w.single(aacsyntax.SCE, 0, longChannel(130))
		w.pair(0, true, 1, longChannel(131), longChannel(132))
		w.pair(1, false, 0, shortChannel(133), longChannel(134))
		w.single(aacsyntax.LFE, 0, testChannel{gain: 110, bands: [][]testBand{repeatBands(3, testBand{book: 9, delta: -4})}})
		w.fill(nil)
	}},
	{name: "dual mono", configuration: 0, build: func(w *blockWriter) {
		w.single(aacsyntax.SCE, 0, longChannel(130))
		w.single(aacsyntax.SCE, 1, shortChannel(90))
	}},
	{name: "dependently switched coupling channel", configuration: 2, build: func(w *blockWriter) {
		w.pair(0, true, 0, longChannel(130), longChannel(131))
		c := longChannel(99)
		c.bands[0][5] = testBand{book: 0}
		c.bands[0][6] = testBand{book: 13, delta: 3}
		w.coupling(2, false, []testTarget{{}, {pair: true, left: true, right: true}, {pair: true, left: true}, {pair: true}}, c)
	}},
	{name: "dependently switched coupling channel with short windows", configuration: 1, build: func(w *blockWriter) {
		w.single(aacsyntax.SCE, 0, shortChannel(130))
		w.coupling(0, false, slices.Repeat([]testTarget{{pair: true, left: true, right: true}}, 8), shortChannel(99))
	}},
	{name: "independently switched coupling channel", configuration: 1, build: func(w *blockWriter) {
		w.coupling(15, true, []testTarget{{pair: true, left: true, right: true}, {}, {}}, longChannel(12))
		w.single(aacsyntax.SCE, 0, longChannel(130))
	}},
	{name: "coupling channel with a single target", configuration: 1, build: func(w *blockWriter) {
		w.single(aacsyntax.SCE, 0, longChannel(130))
		w.coupling(0, false, []testTarget{{}}, minimalChannel(33))
	}},
	{name: "program configuration", configuration: 0, build: func(w *blockWriter) {
		w.program(1, testProgram{front: 2, side: 1, back: 3, lfe: 1, assoc: 2, coupling: 1, mono: true, stereo: true, matrix: true, comment: "comment"})
		w.single(aacsyntax.SCE, 0, longChannel(130))
	}},
	{name: "empty program configuration behind other elements", configuration: 0, build: func(w *blockWriter) {
		w.single(aacsyntax.SCE, 0, longChannel(130))
		w.program(0, testProgram{})
		w.program(0, testProgram{front: 15, side: 15, back: 15, lfe: 3, assoc: 7, coupling: 15, comment: string(make([]byte, 255))})
	}},
	{name: "data streams", configuration: 1, build: func(w *blockWriter) {
		w.dataStream(0, false, nil)
		w.dataStream(1, true, nil)
		w.single(aacsyntax.SCE, 0, longChannel(130))
		w.dataStream(2, true, []byte{1, 2, 3})
		w.dataStream(2, false, bytes.Repeat([]byte{0xFF}, 254))
		w.dataStream(2, false, bytes.Repeat([]byte{0xFF}, 255))
		w.dataStream(2, true, bytes.Repeat([]byte{0xFF}, 510))
	}},
	{name: "fill elements", configuration: 1, build: func(w *blockWriter) {
		w.fill(nil)
		w.single(aacsyntax.SCE, 0, longChannel(130))
		w.fill([]byte{0xD0, 1, 2, 3})
		w.fill(bytes.Repeat([]byte{0xFF}, 14))
		w.fill(bytes.Repeat([]byte{0xFF}, 15))
		w.fill(bytes.Repeat([]byte{0xFF}, 269))
	}},
	{name: "terminator only", configuration: 1, build: func(*blockWriter) {}},
}

func TestParseRawDataBlock(t *testing.T) {
	t.Parallel()

	for _, tc := range validBlocks {
		for rate := range 13 {
			t.Run(fmt.Sprintf("%s at sampling frequency %d", tc.name, rate), func(t *testing.T) {
				t.Parallel()

				w := &blockWriter{rate: rate}
				tc.build(w)
				w.end()
				input := bytes.Clone(w.data)
				var f aacsyntax.Frame
				assert.NoError(t, f.ParseRawDataBlock(w.data, rate))
				assert.Equal(t, w.elements, f.Elements)
				assert.Equal(t, w.channels, f.Channels)
				assert.Equal(t, w.ranges, f.CRCRanges)
				assert.Equal(t, len(w.data)*8, f.ConsumedBits)
				assert.Zero(t, f.Header)
				assert.Equal(t, input, w.data, "the input must not be modified")
			})
		}
	}
}

func TestParseADTS(t *testing.T) {
	t.Parallel()

	for _, tc := range validBlocks {
		for _, noCRC := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, CRC absent: %v", tc.name, noCRC), func(t *testing.T) {
				t.Parallel()

				w := &blockWriter{rate: 3}
				tc.build(w)
				w.end()
				h := adtsFields{profile: 1, rate: 3, configuration: tc.configuration, noCRC: noCRC}
				frame := w.adts(h)

				var f aacsyntax.Frame
				assert.NoError(t, f.ParseADTS(frame))
				assert.Equal(t, aacsyntax.ADTSHeader{
					MPEG2: true, ProtectionAbsent: noCRC, Profile: 1, SamplingFrequencyIndex: 3,
					ChannelConfiguration: uint8(tc.configuration), FrameLength: len(frame), BufferFullness: 0x7FF,
					RawDataBlocks: 1, CRC: f.Header.CRC,
				}, f.Header)
				if noCRC {
					assert.Zero(t, f.Header.CRC)
				} else {
					assert.Equal(t, f.Header.CRC, frameCRC(frame, f.CRCRanges))
				}

				// Everything is where the writer put it, behind the header.
				offset := h.headerSize() * 8
				ranges := []aacsyntax.CRCRange{{Bits: 56, PaddedBits: 56}}
				for _, r := range w.ranges {
					r.Start += offset
					ranges = append(ranges, r)
				}
				assert.Equal(t, ranges, f.CRCRanges)
				for i := range w.elements {
					w.elements[i].Start += offset
					w.elements[i].End += offset
				}
				assert.Equal(t, w.elements, f.Elements)
				for i := range w.channels {
					w.channels[i].GlobalGainPos += offset
				}
				assert.Equal(t, w.channels, f.Channels)
				for _, c := range f.Channels {
					var r bitWriter
					for i := range 8 {
						at := c.GlobalGainPos + i
						r.write(int(frame[at>>3]>>(7-at&7)), 1)
					}
					assert.Equal(t, c.GlobalGain, r.data[0])
				}
				assert.Equal(t, len(frame)*8, f.ConsumedBits)
			})
		}
	}
}

func TestMaxReduction(t *testing.T) {
	t.Parallel()

	testcases := []struct {
		name  string
		gain  int
		bands []testBand
		want  int
	}{
		{name: "no bands", gain: 42, want: 42},
		{name: "zero codebook only", gain: 42, bands: repeatBands(3, testBand{}), want: 42},
		{name: "global_gain is the least", gain: 100, bands: []testBand{{book: 1, delta: 5}, {book: 2, delta: -3}}, want: 100},
		{name: "scale factor in the middle is the least", gain: 100, bands: []testBand{{book: 1, delta: -50}, {book: 2, delta: -20}, {book: 2, delta: 60}}, want: 30},
		{name: "scale factor of 0", gain: 60, bands: []testBand{{book: 1, delta: -60}}, want: 0},
		{name: "scale factor of 255", gain: 255, bands: []testBand{{book: 1, delta: 0}}, want: 255},
		{name: "noise is the least", gain: 100, bands: []testBand{{book: 13, delta: -60}, {book: 13, delta: -20}}, want: 100 - 90 - 80 - aacsyntax.MinNoiseEnergy},
		{name: "noise above global_gain", gain: 100, bands: []testBand{{book: 13, delta: 255}}, want: 100},
		{name: "noise below its range already", gain: 10, bands: []testBand{{book: 13, delta: -256}}, want: 0},
		{name: "noise and scale factors are independent", gain: 100, bands: []testBand{{book: 13, delta: -10}, {book: 4, delta: -50}, {book: 13, delta: 10}, {book: 4, delta: 1}}, want: 50},
		{name: "codebook 13 does not move the scale factor", gain: 100, bands: []testBand{{book: 4, delta: -30}, {book: 13, delta: 0}, {book: 4, delta: -30}}, want: 40},
	}
	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			w := &blockWriter{rate: 3}
			w.single(aacsyntax.SCE, 0, testChannel{gain: tc.gain, bands: [][]testBand{tc.bands}})
			w.end()
			var f aacsyntax.Frame
			assert.NoError(t, f.ParseRawDataBlock(w.data, 3))
			assert.Equal(t, tc.want, int(f.Channels[0].MaxReduction))
		})
	}

	t.Run("intensity positions do not count", func(t *testing.T) {
		t.Parallel()

		w := &blockWriter{rate: 3}
		right := testChannel{gain: 50, bands: [][]testBand{{{book: 15, delta: -60}, {book: 14, delta: -60}, {book: 1, delta: -10}}}}
		w.pair(0, true, 0, testChannel{gain: 70, bands: [][]testBand{repeatBands(3, testBand{book: 1})}}, right)
		w.end()
		var f aacsyntax.Frame
		assert.NoError(t, f.ParseRawDataBlock(w.data, 3))
		assert.Equal(t, 70, int(f.Channels[0].MaxReduction))
		assert.Equal(t, 40, int(f.Channels[1].MaxReduction))
	})
}

// TestReductionKeepsSyntax lowers every gain by its limit and by one step
// more than that. The former must leave the block valid, the latter must not.
func TestReductionKeepsSyntax(t *testing.T) {
	t.Parallel()

	for _, tc := range validBlocks {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			w := &blockWriter{rate: 3}
			tc.build(w)
			w.end()
			var f, lowered aacsyntax.Frame
			assert.NoError(t, f.ParseRawDataBlock(w.data, 3))
			for _, c := range f.Channels {
				data := bytes.Clone(w.data)
				setGain(data, c.GlobalGainPos, int(c.GlobalGain-c.MaxReduction))
				assert.NoError(t, lowered.ParseRawDataBlock(data, 3))
				assert.Equal(t, f.Elements, lowered.Elements)
				if c.MaxReduction == c.GlobalGain || tc.noiseLimited {
					continue
				}
				setGain(data, c.GlobalGainPos, int(c.GlobalGain-c.MaxReduction)-1)
				assert.ErrorIs(t, lowered.ParseRawDataBlock(data, 3), aacsyntax.ErrSyntax)
			}
		})
	}
}

// setGain overwrites the 8 bits at a bit position.
func setGain(data []byte, pos int, gain int) {
	for i := range 8 {
		at := pos + i
		mask := byte(1) << (7 - at&7)
		data[at>>3] &^= mask
		if gain>>(7-i)&1 != 0 {
			data[at>>3] |= mask
		}
	}
}

func TestEmptySection(t *testing.T) {
	t.Parallel()

	var w bitWriter
	w.write(int(aacsyntax.SCE), 3)
	w.write(0, 4)
	w.write(100, 8)
	w.write(0, 4)  // ics_reserved_bit, window_sequence, window_shape
	w.write(40, 6) // max_sfb
	w.write(0, 1)
	for _, length := range []int{0, 8, 0, 0} {
		w.write(0, 4)
		w.write(length, 5)
	}
	w.write(0, 4)
	w.write(31, 5) // an escape with an increment of 1
	w.write(1, 5)
	w.write(0, 3)
	w.write(int(aacsyntax.END), 3)
	w.align()
	var f aacsyntax.Frame
	assert.NoError(t, f.ParseRawDataBlock(w.data, 3))
	assert.Len(t, f.Channels, 1)
}

func TestFrameReuse(t *testing.T) {
	t.Parallel()

	build := func(gain int) (data []byte) {
		w := &blockWriter{rate: 3}
		w.pair(0, true, 1, longChannel(gain), longChannel(gain+1))
		w.fill([]byte{1})
		w.end()
		data = w.adts(adtsFields{profile: 1, rate: 3, configuration: 2})
		return
	}
	first, second := build(130), build(140)
	var f, fresh aacsyntax.Frame
	assert.NoError(t, f.ParseADTS(first))
	assert.Error(t, f.ParseADTS(second[:100]))
	assert.NoError(t, f.ParseADTS(second))
	assert.NoError(t, fresh.ParseADTS(second))
	assert.Equal(t, fresh, f)
}

// TestAllocations cannot run in parallel, because it counts all allocations.
func TestAllocations(t *testing.T) {
	w := &blockWriter{rate: 3}
	w.pair(0, true, 1, longChannel(130), longChannel(131))
	w.coupling(0, false, []testTarget{{pair: true, left: true, right: true}}, longChannel(99))
	w.program(0, testProgram{front: 1})
	w.fill([]byte{1})
	w.end()
	frame := w.adts(adtsFields{profile: 1, rate: 3, configuration: 2})
	var f aacsyntax.Frame
	assert.NoError(t, f.ParseADTS(frame))
	assert.Zero(t, testing.AllocsPerRun(100, func() { _ = f.ParseADTS(frame) }))
}

func TestString(t *testing.T) {
	t.Parallel()

	testcases := []struct {
		value fmt.Stringer
		want  string
	}{
		{value: aacsyntax.SCE, want: "SCE"},
		{value: aacsyntax.END, want: "END"},
		{value: aacsyntax.ElementType(8), want: "ElementType(8)"},
		{value: aacsyntax.OnlyLong, want: "ONLY_LONG_SEQUENCE"},
		{value: aacsyntax.LongStop, want: "LONG_STOP_SEQUENCE"},
		{value: aacsyntax.WindowSequence(4), want: "WindowSequence(4)"},
	}
	for _, tc := range testcases {
		t.Run(tc.want, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.want, tc.value.String())
		})
	}
}
