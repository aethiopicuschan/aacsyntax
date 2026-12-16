package aacsyntax_test

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/aethiopicuschan/aacsyntax"
)

// errorKinds are the classes of errors, one of which every error belongs to.
var errorKinds = []error{aacsyntax.ErrTruncated, aacsyntax.ErrSyntax, aacsyntax.ErrUnsupported, aacsyntax.ErrLength}

// violation is a problem found by checkResult.
type violation string

// checkResult checks what has to hold for every result, whatever the data
// is. It returns "" if all is well.
func checkResult(data []byte, f *aacsyntax.Frame, err error) (problem violation) {
	size := len(data) * 8
	if err != nil {
		kinds := 0
		for _, kind := range errorKinds {
			if errors.Is(err, kind) {
				kinds++
			}
		}
		var detail *aacsyntax.Error
		if kinds != 1 || !errors.As(err, &detail) || detail.Error() == "" {
			return violation(fmt.Sprintf("error of %d kinds: %v", kinds, err))
		}
	} else if f.ConsumedBits != size || len(f.Elements) == 0 || f.Elements[len(f.Elements)-1].Type != aacsyntax.END {
		return "no error, but the block was not read to its end"
	}
	if f.ConsumedBits < 0 || f.ConsumedBits > size {
		return violation(fmt.Sprintf("%d of %d bits consumed", f.ConsumedBits, size))
	}
	end := 0
	for i, e := range f.Elements {
		if e.End <= e.Start || e.End > size || i > 0 && e.Start != end {
			return violation(fmt.Sprintf("element %d is misplaced: %+v", i, e))
		}
		end = e.End
	}
	for i, c := range f.Channels {
		if c.GlobalGainPos < 0 || c.GlobalGainPos+8 > size && c.Element < len(f.Elements) || c.MaxReduction > c.GlobalGain {
			return violation(fmt.Sprintf("channel %d is wrong: %+v", i, c))
		}
		if c.Element > len(f.Elements) || err == nil && c.Element >= len(f.Elements) {
			return violation(fmt.Sprintf("channel %d is in no element: %+v", i, c))
		}
	}
	for i, r := range f.CRCRanges {
		if r.Start < 0 || r.Bits < 0 || r.Start+r.Bits > size || r.PaddedBits < r.Bits {
			return violation(fmt.Sprintf("range %d is wrong: %+v", i, r))
		}
	}
	return
}

func TestErrors(t *testing.T) {
	t.Parallel()

	// mono returns a block with a single channel that the testcase spoils.
	mono := func(change func(c *testChannel)) (data []byte) {
		w := &blockWriter{rate: 3}
		c := longChannel(130)
		change(&c)
		w.single(aacsyntax.SCE, 0, c)
		w.end()
		data = w.data
		return
	}
	stereo := func(common bool, mask int, left testChannel, right testChannel) (data []byte) {
		w := &blockWriter{rate: 3}
		w.pair(0, common, mask, left, right)
		w.end()
		data = w.data
		return
	}
	program := func(objectType int) (data []byte) {
		w := &blockWriter{rate: 3}
		w.program(0, testProgram{front: 1})
		w.end()
		data = w.data
		data[0] = data[0]&^1 | byte(objectType>>1)
		data[1] = data[1]&^0x80 | byte(objectType&1<<7)
		return
	}
	intensity := testChannel{gain: 100, bands: [][]testBand{repeatBands(2, testBand{book: 15})}}
	plain := testChannel{gain: 100, bands: [][]testBand{repeatBands(2, testBand{book: 1})}}

	testcases := []struct {
		name  string
		input []byte
		rate  int
		want  error
		// wantLC is the error for the same block in an ADTS frame, if it differs.
		wantLC error
	}{
		{name: "empty", want: aacsyntax.ErrTruncated},
		{name: "reserved bit", rate: 3, input: mono(func(c *testChannel) { c.reserved = true }), want: aacsyntax.ErrSyntax},
		{name: "prediction", rate: 3, input: mono(func(c *testChannel) { c.predictor = true }), want: aacsyntax.ErrUnsupported, wantLC: aacsyntax.ErrSyntax},
		{name: "gain control", rate: 3, input: mono(func(c *testChannel) { c.gainControl = true }), want: aacsyntax.ErrUnsupported, wantLC: aacsyntax.ErrSyntax},
		{name: "max_sfb too great", rate: 3, input: mono(func(c *testChannel) { c.maxBand = 50 }), want: aacsyntax.ErrSyntax},
		{name: "max_sfb too great for short windows", rate: 3, input: mono(func(c *testChannel) { *c = shortChannel(100); c.maxBand = 15 }), want: aacsyntax.ErrSyntax},
		{name: "section too long", rate: 3, input: mono(func(c *testChannel) { c.maxBand = 1 }), want: aacsyntax.ErrSyntax},
		{name: "reserved codebook", rate: 3, input: mono(func(c *testChannel) { c.bands = [][]testBand{{{book: 12}}} }), want: aacsyntax.ErrSyntax},
		{name: "scale factor below 0", rate: 3, input: mono(func(c *testChannel) { c.gain = 9; c.bands = [][]testBand{{{book: 1, delta: -10}}} }), want: aacsyntax.ErrSyntax},
		{name: "scale factor above 255", rate: 3, input: mono(func(c *testChannel) { c.gain = 250; c.bands = [][]testBand{{{book: 1, delta: 6}}} }), want: aacsyntax.ErrSyntax},
		{name: "TNS order of the Main profile", rate: 3, input: mono(func(c *testChannel) { c.tns = []testTNS{{filters: []testFilter{{order: 20}}}} }), want: aacsyntax.ErrUnsupported, wantLC: aacsyntax.ErrSyntax},
		{name: "TNS order too great", rate: 3, input: mono(func(c *testChannel) { c.tns = []testTNS{{filters: []testFilter{{order: 21}}}} }), want: aacsyntax.ErrSyntax},
		{name: "pulses with short windows", rate: 3, input: mono(func(c *testChannel) { *c = shortChannel(100); c.pulses = []testPulse{{}} }), want: aacsyntax.ErrSyntax},
		{name: "pulse_start_sfb too great", rate: 3, input: mono(func(c *testChannel) { c.pulses = []testPulse{{}}; c.pulseStart = 49 }), want: aacsyntax.ErrSyntax},
		{name: "pulse behind the spectrum", rate: 3, input: mono(func(c *testChannel) {
			c.pulseStart = 48
			c.pulses = []testPulse{{offset: 31}, {offset: 31}, {offset: 31}, {offset: 3}}
		}), want: aacsyntax.ErrSyntax},
		{name: "escape sequence too long", rate: 3, input: mono(func(c *testChannel) {
			c.bands = [][]testBand{{{book: 11}}}
			c.values = func(int) int { return 8192 }
		}), want: aacsyntax.ErrSyntax},
		{name: "reserved ms_mask_present", rate: 3, input: stereo(true, 3, plain, plain), want: aacsyntax.ErrSyntax},
		{name: "intensity in a single channel", rate: 3, input: mono(func(c *testChannel) { *c = intensity }), want: aacsyntax.ErrSyntax},
		{name: "intensity in the first channel", rate: 3, input: stereo(true, 0, intensity, plain), want: aacsyntax.ErrSyntax},
		{name: "intensity without common window", rate: 3, input: stereo(false, 0, plain, intensity), want: aacsyntax.ErrSyntax},
		{name: "program configuration of the Main profile", rate: 3, input: program(0), want: aacsyntax.ErrUnsupported, wantLC: aacsyntax.ErrSyntax},
		{name: "program configuration of the LTP profile", rate: 3, input: program(3), want: aacsyntax.ErrUnsupported, wantLC: aacsyntax.ErrSyntax},
		{name: "data behind the terminator", rate: 3, input: append(mono(func(*testChannel) {}), 0), want: aacsyntax.ErrLength},
		{name: "zeros only", rate: 3, input: make([]byte, 64), want: aacsyntax.ErrTruncated},
		{name: "negative sampling frequency index", rate: -1, input: []byte{0xE0}, want: aacsyntax.ErrUnsupported},
		{name: "reserved sampling frequency index", rate: 13, input: []byte{0xE0}, want: aacsyntax.ErrUnsupported},
	}
	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var f aacsyntax.Frame
			err := f.ParseRawDataBlock(tc.input, tc.rate)
			assert.ErrorIs(t, err, tc.want)
			assert.Empty(t, checkResult(tc.input, &f, err))
			if len(tc.input) == 0 || tc.rate != 3 {
				return
			}
			want := tc.want
			if tc.wantLC != nil {
				want = tc.wantLC
			}
			frame := (&blockWriter{data: tc.input}).adts(adtsFields{profile: 1, rate: 3})
			err = f.ParseADTS(frame)
			assert.ErrorIs(t, err, want)
			assert.Empty(t, checkResult(frame, &f, err))
		})
	}
}

func TestADTSErrors(t *testing.T) {
	t.Parallel()

	w := &blockWriter{rate: 3}
	w.single(aacsyntax.SCE, 0, longChannel(130))
	w.end()
	valid := w.adts(adtsFields{profile: 1, rate: 3, configuration: 1})
	changed := func(change func(data []byte)) (data []byte) {
		data = bytes.Clone(valid)
		change(data)
		return
	}
	setLength := func(data []byte, length int) {
		data[3] = data[3]&^0x03 | byte(length>>11)
		data[4] = byte(length >> 3)
		data[5] = data[5]&0x1F | byte(length<<5)
	}

	testcases := []struct {
		name  string
		input []byte
		want  error
		// wantHeader is the error ParseADTSHeader returns.
		wantHeader error
	}{
		{name: "empty", want: aacsyntax.ErrTruncated, wantHeader: aacsyntax.ErrTruncated},
		{name: "one byte", input: valid[:1], want: aacsyntax.ErrTruncated, wantHeader: aacsyntax.ErrTruncated},
		{name: "incomplete header", input: valid[:6], want: aacsyntax.ErrTruncated, wantHeader: aacsyntax.ErrTruncated},
		{name: "incomplete CRC", input: valid[:8], want: aacsyntax.ErrTruncated, wantHeader: aacsyntax.ErrTruncated},
		{name: "header only", input: valid[:9], want: aacsyntax.ErrTruncated},
		{name: "last byte missing", input: valid[:len(valid)-1], want: aacsyntax.ErrTruncated},
		{name: "no syncword", input: valid[1:], want: aacsyntax.ErrSyntax, wantHeader: aacsyntax.ErrSyntax},
		{name: "no syncword in two bytes", input: []byte{0, 0}, want: aacsyntax.ErrSyntax, wantHeader: aacsyntax.ErrSyntax},
		{name: "layer", input: changed(func(d []byte) { d[1] |= 0x02 }), want: aacsyntax.ErrSyntax, wantHeader: aacsyntax.ErrSyntax},
		{name: "reserved sampling frequency", input: changed(func(d []byte) { d[2] |= 0x34 }), want: aacsyntax.ErrSyntax, wantHeader: aacsyntax.ErrSyntax},
		{name: "length without room for a block", input: changed(func(d []byte) { setLength(d, 9) }), want: aacsyntax.ErrSyntax, wantHeader: aacsyntax.ErrSyntax},
		{name: "length too small", input: changed(func(d []byte) { setLength(d, len(valid)-1) }), want: aacsyntax.ErrTruncated},
		{name: "length too great", input: changed(func(d []byte) { setLength(d, len(valid)+1) }), want: aacsyntax.ErrTruncated},
		{name: "length and data too great", input: append(changed(func(d []byte) { setLength(d, len(valid)+1) }), 0), want: aacsyntax.ErrLength},
		{name: "data behind the frame", input: slices.Concat(valid, valid), want: aacsyntax.ErrLength},
		{name: "Main profile", input: w.adts(adtsFields{profile: 0, rate: 3}), want: aacsyntax.ErrUnsupported},
		{name: "SSR profile", input: w.adts(adtsFields{profile: 2, rate: 3}), want: aacsyntax.ErrUnsupported},
		{name: "LTP profile", input: w.adts(adtsFields{profile: 3, rate: 3, mpeg4: true}), want: aacsyntax.ErrUnsupported},
		{name: "several blocks", input: w.adts(adtsFields{profile: 1, rate: 3, extraBlocks: 1}), want: aacsyntax.ErrUnsupported},
	}
	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var f aacsyntax.Frame
			err := f.ParseADTS(tc.input)
			assert.ErrorIs(t, err, tc.want)
			assert.Empty(t, checkResult(tc.input, &f, err))
			header, err := aacsyntax.ParseADTSHeader(tc.input)
			assert.Equal(t, f.Header, header)
			if tc.wantHeader != nil {
				assert.ErrorIs(t, err, tc.wantHeader)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestParseADTSHeader(t *testing.T) {
	t.Parallel()

	testcases := []struct {
		name  string
		input []byte
		want  aacsyntax.ADTSHeader
	}{
		{
			name:  "MPEG-2 LC 48 kHz stereo with CRC",
			input: []byte{0xFF, 0xF8, 0x4C, 0xA0, 0x2F, 0x01, 0x64, 0x42, 0x15},
			want: aacsyntax.ADTSHeader{
				MPEG2: true, Profile: 1, SamplingFrequencyIndex: 3, ChannelConfiguration: 2,
				FrameLength: 376, BufferFullness: 89, RawDataBlocks: 1, CRC: 0x4215,
			},
		},
		{
			name:  "MPEG-4 LC 44.1 kHz mono without CRC",
			input: []byte{0xFF, 0xF1, 0x50, 0x40, 0x10, 0x1F, 0xFC},
			want: aacsyntax.ADTSHeader{
				ProtectionAbsent: true, Profile: 1, SamplingFrequencyIndex: 4, ChannelConfiguration: 1,
				FrameLength: 128, BufferFullness: 0x7FF, RawDataBlocks: 1,
			},
		},
		{
			name:  "several raw data blocks",
			input: []byte{0xFF, 0xF8, 0x4C, 0xA0, 0x2F, 0x01, 0x67},
			want: aacsyntax.ADTSHeader{
				MPEG2: true, Profile: 1, SamplingFrequencyIndex: 3, ChannelConfiguration: 2,
				FrameLength: 376, BufferFullness: 89, RawDataBlocks: 4,
			},
		},
	}
	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			header, err := aacsyntax.ParseADTSHeader(tc.input)
			assert.NoError(t, err)
			assert.Equal(t, tc.want, header)
		})
	}
}

func TestTruncatedBlock(t *testing.T) {
	t.Parallel()

	for _, tc := range validBlocks {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			w := &blockWriter{rate: 3}
			tc.build(w)
			w.end()
			var f aacsyntax.Frame
			for n := range w.data {
				// A copy makes reads behind the end fail.
				data := slices.Clip(bytes.Clone(w.data[:n]))
				err := f.ParseRawDataBlock(data, 3)
				if !errors.Is(err, aacsyntax.ErrTruncated) {
					t.Fatalf("%d of %d bytes: %v", n, len(w.data), err)
				}
				if problem := checkResult(data, &f, err); problem != "" {
					t.Fatalf("%d of %d bytes: %s", n, len(w.data), problem)
				}
			}
		})
	}
}

func TestFlippedBits(t *testing.T) {
	t.Parallel()

	for _, tc := range validBlocks {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			w := &blockWriter{rate: 3}
			tc.build(w)
			w.end()
			frame := w.adts(adtsFields{profile: 1, rate: 3, configuration: tc.configuration})
			var f aacsyntax.Frame
			for bit := range len(frame) * 8 {
				data := bytes.Clone(frame)
				data[bit>>3] ^= 1 << (bit & 7)
				err := f.ParseADTS(data)
				if problem := checkResult(data, &f, err); problem != "" {
					t.Fatalf("bit %d: %s", bit, problem)
				}
			}
		})
	}
}

func FuzzParseRawDataBlock(f *testing.F) {
	for _, tc := range validBlocks {
		w := &blockWriter{rate: 3}
		tc.build(w)
		w.end()
		f.Add(w.data, 3)
	}
	f.Fuzz(func(t *testing.T, data []byte, rate int) {
		input := bytes.Clone(data)
		var frame aacsyntax.Frame
		err := frame.ParseRawDataBlock(data, rate)
		assert.Equal(t, input, data)
		assert.Empty(t, checkResult(data, &frame, err))
		if err != nil {
			return
		}
		// Within the limits, the gains do not matter for the syntax.
		elements := slices.Clone(frame.Elements)
		for _, c := range frame.Channels {
			setGain(data, c.GlobalGainPos, int(c.GlobalGain-c.MaxReduction))
		}
		assert.NoError(t, frame.ParseRawDataBlock(data, rate))
		assert.Equal(t, elements, frame.Elements)
	})
}

func FuzzParseADTS(f *testing.F) {
	for _, tc := range validBlocks {
		w := &blockWriter{rate: 3}
		tc.build(w)
		w.end()
		f.Add(w.adts(adtsFields{profile: 1, rate: 3, configuration: tc.configuration}))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		input := bytes.Clone(data)
		var frame aacsyntax.Frame
		err := frame.ParseADTS(data)
		assert.Equal(t, input, data)
		assert.Empty(t, checkResult(data, &frame, err))
	})
}
