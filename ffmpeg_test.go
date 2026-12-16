package aacsyntax_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/aethiopicuschan/aacsyntax"
)

// The tests in this file compare the parser and the writer of the tests with
// ffmpeg, which is run as a program and is not needed otherwise.

// ffmpeg runs ffmpeg and returns what it writes to its standard output and
// the errors it reports. It skips the test if there is no ffmpeg.
func ffmpeg(t *testing.T, input []byte, args ...string) (output []byte, messages string) {
	t.Helper()
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	command := exec.Command(path, append([]string{"-nostdin", "-hide_banner", "-v", "error"}, args...)...)
	command.Stdin = bytes.NewReader(input)
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err = command.Run(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, stderr.String())
	}
	output, messages = stdout.Bytes(), stderr.String()
	return
}

// decode decodes an ADTS stream to interleaved samples.
func decode(t *testing.T, stream []byte) (samples []float64, messages string) {
	t.Helper()
	output, messages := ffmpeg(t, stream, "-f", "aac", "-i", "pipe:0", "-f", "f32le", "pipe:1")
	samples = make([]float64, len(output)/4)
	for i := range samples {
		samples[i] = float64(math.Float32frombits(binary.LittleEndian.Uint32(output[i*4:])))
	}
	return
}

// level returns the RMS level of samples in dB.
func level(samples []float64) (db float64) {
	sum := 0.0
	for _, s := range samples {
		sum += s * s
	}
	db = 10 * math.Log10(sum/float64(len(samples)))
	return
}

// splitADTS splits a stream of undamaged ADTS frames.
func splitADTS(t *testing.T, stream []byte) (frames [][]byte) {
	t.Helper()
	for len(stream) > 0 {
		header, err := aacsyntax.ParseADTSHeader(stream)
		if err != nil || header.FrameLength > len(stream) {
			t.Fatalf("no frame at %d bytes before the end: %v", len(stream), err)
		}
		frames = append(frames, stream[:header.FrameLength])
		stream = stream[header.FrameLength:]
	}
	return
}

func TestFadeWithFFmpeg(t *testing.T) {
	t.Parallel()

	const (
		noise  = "anoisesrc=d=3:c=pink:r=%[1]d:a=0.5:s=1"
		tones  = "aevalsrc='0.3*sin(2*PI*440*t)+0.1*sin(2*PI*3000*t)|0.2*sin(2*PI*660*t)':s=%[1]d:d=3"
		clicks = "aevalsrc='0.5*sin(2*PI*1000*t)*lt(mod(t,0.25),0.01)+0.05*random(0)':s=%[1]d:d=3"
		both   = "anoisesrc=d=3:c=white:r=%[1]d:a=0.2:s=1[n];sine=f=700:d=3:r=%[1]d[s];[n][s]join=inputs=2:channel_layout=stereo"
	)
	testcases := []struct {
		name     string
		source   string
		rate     int
		channels int
		args     []string
	}{
		{name: "tones in stereo", source: tones, rate: 48000, channels: 2},
		{name: "noise in mono", source: noise, rate: 48000, channels: 1},
		{name: "noise without PNS", source: noise, rate: 44100, channels: 2, args: []string{"-aac_pns", "0"}},
		{name: "noise at a low bit rate", source: noise, rate: 32000, channels: 2, args: []string{"-b:a", "48k"}},
		{name: "transients", source: clicks, rate: 48000, channels: 2},
		{name: "noise and tone", source: both, rate: 48000, channels: 2, args: []string{"-b:a", "64k"}},
		{name: "5.1 channels", source: noise, rate: 48000, channels: 6, args: []string{"-b:a", "256k"}},
		{name: "low sampling frequency", source: noise, rate: 16000, channels: 1},
		{name: "high sampling frequency", source: tones, rate: 96000, channels: 2},
	}
	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			args := []string{"-filter_complex", fmt.Sprintf(tc.source, tc.rate), "-ac", fmt.Sprint(tc.channels), "-c:a", "aac"}
			args = append(args, tc.args...)
			stream, messages := ffmpeg(t, nil, append(args, "-f", "adts", "pipe:1")...)
			assert.Empty(t, messages)
			original, messages := decode(t, stream)
			assert.Empty(t, messages)
			frames := splitADTS(t, stream)
			assert.Greater(t, len(frames), 10)

			for _, steps := range []int{1, 4, 12, 24} {
				faded := make([]byte, 0, len(stream))
				var f aacsyntax.Frame
				for i, frame := range frames {
					if !assert.NoError(t, f.ParseADTS(frame), "frame %d", i) {
						return
					}
					assert.Len(t, f.Channels, tc.channels)
					frame = bytes.Clone(frame)
					for _, c := range f.Channels {
						setGain(frame, c.GlobalGainPos, int(c.GlobalGain)-min(steps, int(c.MaxReduction)))
					}
					assert.NoError(t, f.ParseADTS(frame))
					faded = append(faded, frame...)
				}
				lowered, messages := decode(t, faded)
				assert.Empty(t, messages)
				assert.Len(t, lowered, len(original))
				want := 20 * math.Log10(2) / 4 * float64(steps)
				assert.InDelta(t, want, level(original)-level(lowered), 0.2, "%d steps", steps)
			}
		})
	}
}

// stillStream returns a stream that repeats a block, which is enough for a
// decoder to reach a steady state.
func stillStream(w *blockWriter, h adtsFields) (stream []byte) {
	stream = bytes.Repeat(w.adts(h), 4)
	return
}

// TestCodebooksWithFFmpeg has ffmpeg decode every codeword. The same values
// are written once with the codebook in question and once with codebook 11
// (or, for that one, with any other). If ffmpeg assigned other values or
// another length to one of the codewords, the sound of the first channel or
// that of the second one behind it would differ.
func TestCodebooksWithFFmpeg(t *testing.T) {
	t.Parallel()

	for book := 1; book < books; book++ {
		t.Run(fmt.Sprintf("codebook %d", book), func(t *testing.T) {
			t.Parallel()

			size, base, signed := aacsyntax.SpectrumShape(book)
			var values []int
			for i := range aacsyntax.Codewords(book) {
				tuple := make([]int, size)
				for j, rest := size-1, i; j >= 0; j-- {
					tuple[j] = rest % base
					if signed {
						tuple[j] -= base / 2
					} else if (i+j)%2 != 0 {
						tuple[j] = -tuple[j]
					}
					rest /= base
				}
				values = append(values, tuple...)
			}
			at := func(i int) (v int) {
				if i < len(values) {
					v = values[i]
				}
				return
			}
			build := func(book int) (samples []float64) {
				w := &blockWriter{rate: 3}
				first := testChannel{gain: 120, bands: [][]testBand{repeatBands(42, testBand{book: book})}, values: at}
				w.pair(0, false, 0, first, longChannel(130))
				w.end()
				samples, messages := decode(t, stillStream(w, adtsFields{profile: 1, rate: 3, configuration: 2}))
				assert.Empty(t, messages)
				assert.Len(t, samples, 4*2*1024)
				return
			}
			samples := build(book)
			if book != 11 {
				assert.Equal(t, build(11), samples)
				return
			}
			// No other codebook holds the greatest values. The second channel
			// still tells whether the length of every codeword is right.
			w := &blockWriter{rate: 3}
			w.pair(0, false, 0, minimalChannel(120), longChannel(130))
			w.end()
			reference, messages := decode(t, stillStream(w, adtsFields{profile: 1, rate: 3, configuration: 2}))
			assert.Empty(t, messages)
			for i := 1; i < len(samples); i += 2 {
				if samples[i] != reference[i] {
					t.Fatalf("sample %d of the second channel differs", i/2)
				}
			}
		})
	}
}

// TestScalefactorsWithFFmpeg has ffmpeg decode every codeword of the scale
// factor codebook. Bands without any sound go down by every difference and up
// again. If ffmpeg read another difference or length somewhere, the sound of
// the last band would differ from the one without the detours.
func TestScalefactorsWithFFmpeg(t *testing.T) {
	t.Parallel()

	const pairs = 24
	for first := 1; first <= 60; first += pairs {
		t.Run(fmt.Sprintf("differences from %d", first), func(t *testing.T) {
			t.Parallel()

			build := func(detour bool) (samples []float64) {
				var bands []testBand
				for d := first; d < first+pairs; d++ {
					step := 0
					if detour && d <= 60 {
						step = d
					}
					bands = append(bands, testBand{book: 2, delta: -step}, testBand{book: 2, delta: step})
				}
				w := &blockWriter{rate: 3}
				last := int(aacsyntax.BandOffsets(w.rate, false)[len(bands)])
				w.single(aacsyntax.SCE, 0, testChannel{
					gain:  220,
					bands: [][]testBand{append(bands, testBand{book: 1})},
					values: func(i int) (v int) {
						if i >= last {
							v = 1
						}
						return
					},
				})
				w.end()
				samples, messages := decode(t, stillStream(w, adtsFields{profile: 1, rate: 3, configuration: 1}))
				assert.Empty(t, messages)
				return
			}
			samples := build(true)
			assert.Greater(t, level(samples), -100.0)
			assert.Equal(t, build(false), samples)
		})
	}
}

// TestChannelSyntaxWithFFmpeg has ffmpeg decode a channel pair with the syntax
// in question in the first channel. The sound of the second one must be that
// behind an empty channel, which it is only if ffmpeg finds its start where
// the writer put it.
func TestChannelSyntaxWithFFmpeg(t *testing.T) {
	t.Parallel()

	tns, shortTNS := longChannel(130), shortChannel(130)
	tns.tns = []testTNS{{fine: true, filters: []testFilter{{length: 10, order: 12}, {length: 5}, {length: 20, order: 7, compress: true}}}}
	shortTNS.tns = make([]testTNS, 8)
	shortTNS.tns[2] = testTNS{filters: []testFilter{{length: 9, order: 7}}}
	shortTNS.tns[7] = testTNS{fine: true, filters: []testFilter{{length: 3, order: 1, compress: true}}}
	pulses := longChannel(130)
	pulses.pulseStart = 5
	pulses.pulses = []testPulse{{offset: 3, amp: 1}, {}, {offset: 31, amp: 7}, {offset: 1, amp: 15}}
	start, stop := longChannel(130), longChannel(130)
	start.sequence, stop.sequence = aacsyntax.LongStart, aacsyntax.LongStop
	noise := longChannel(130)
	noise.bands[0][4] = testBand{book: 13, delta: -70}
	noise.bands[0][9] = testBand{book: 13, delta: -20}
	escapes := testChannel{gain: 100, bands: [][]testBand{repeatBands(20, testBand{book: 11})}}
	escapes.values = func(i int) int { return (1<<(i%14) - 1) * (1 - i%3) % 8192 }

	testcases := []struct {
		name    string
		channel testChannel
	}{
		{name: "long window", channel: longChannel(130)},
		{name: "start window", channel: start},
		{name: "stop window", channel: stop},
		{name: "short windows", channel: shortChannel(130)},
		{name: "TNS", channel: tns},
		{name: "TNS with short windows", channel: shortTNS},
		{name: "pulses", channel: pulses},
		{name: "PNS", channel: noise},
		{name: "escape sequences", channel: escapes},
	}
	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			second := func(first testChannel) (samples []float64) {
				w := &blockWriter{rate: 3}
				w.pair(0, false, 0, first, longChannel(150))
				w.end()
				both, messages := decode(t, stillStream(w, adtsFields{profile: 1, rate: 3, configuration: 2}))
				assert.Empty(t, messages)
				for i := 1; i < len(both); i += 2 {
					samples = append(samples, both[i])
				}
				return
			}
			samples := second(tc.channel)
			assert.Len(t, samples, 4*1024)
			assert.Greater(t, level(samples), -100.0)
			assert.Equal(t, second(minimalChannel(0)), samples)
		})
	}
}

// TestElementsWithFFmpeg has ffmpeg decode a channel pair behind elements that
// do not contribute to the sound. It must be the same as without them.
func TestElementsWithFFmpeg(t *testing.T) {
	t.Parallel()

	// The coupling channels have all the side information but no spectrum.
	coupled := func(c testChannel) testChannel {
		c.values = nil
		return c
	}
	pair := []testTarget{{pair: true, left: true, right: true}}
	testcases := []struct {
		name  string
		build func(w *blockWriter)
	}{
		{name: "data streams", build: func(w *blockWriter) {
			w.dataStream(0, false, []byte{1, 2, 3})
			w.dataStream(1, true, bytes.Repeat([]byte{0xFF}, 255))
			w.dataStream(2, true, bytes.Repeat([]byte{0xFF}, 510))
			w.dataStream(3, false, nil)
		}},
		{name: "fill elements", build: func(w *blockWriter) {
			w.fill(nil)
			w.fill(make([]byte, 14))
			w.fill(make([]byte, 15))
			w.fill(make([]byte, 269))
		}},
		{name: "dependently switched coupling channel", build: func(w *blockWriter) {
			w.coupling(0, false, pair, coupled(longChannel(99)))
		}},
		{name: "dependently switched coupling channel with short windows", build: func(w *blockWriter) {
			w.coupling(0, false, pair, coupled(shortChannel(99)))
		}},
		{name: "independently switched coupling channel", build: func(w *blockWriter) {
			w.coupling(0, true, pair, coupled(longChannel(99)))
		}},
		{name: "coupling channel with many lists of gains", build: func(w *blockWriter) {
			w.coupling(0, false, []testTarget{pair[0], {pair: true, left: true}, {pair: true}, {}, pair[0]}, coupled(longChannel(99)))
		}},
	}
	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			sound := func(build func(w *blockWriter)) (samples []float64) {
				w := &blockWriter{rate: 3}
				// A pair in front and a coupling channel, each with tag 0.
				w.program(0, testProgram{front: 1, coupling: 1, frontPair: true, matrix: true, comment: "comment"})
				build(w)
				w.pair(0, true, 1, longChannel(150), longChannel(151))
				w.end()
				samples, messages := decode(t, stillStream(w, adtsFields{profile: 1, rate: 3}))
				assert.Empty(t, messages)
				return
			}
			samples := sound(tc.build)
			assert.Len(t, samples, 4*2*1024)
			assert.Greater(t, level(samples), -100.0)
			assert.Equal(t, sound(func(*blockWriter) {}), samples)
		})
	}
}
