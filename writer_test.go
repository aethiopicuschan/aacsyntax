package aacsyntax_test

import (
	"slices"

	"github.com/aethiopicuschan/aacsyntax"
)

// bitWriter appends bit fields, most significant bit first.
type bitWriter struct {
	data []byte
	bits int
}

// write appends the n low bits of v.
func (w *bitWriter) write(v int, n int) {
	for i := n - 1; i >= 0; i-- {
		if w.bits&7 == 0 {
			w.data = append(w.data, 0)
		}
		w.data[w.bits>>3] |= byte(v>>i&1) << (7 - w.bits&7)
		w.bits++
	}
}

// flag appends a single bit.
func (w *bitWriter) flag(set bool) {
	v := 0
	if set {
		v = 1
	}
	w.write(v, 1)
}

// bytes appends whole bytes.
func (w *bitWriter) bytes(b []byte) {
	for _, v := range b {
		w.write(int(v), 8)
	}
}

// align appends zero bits up to the next byte boundary.
func (w *bitWriter) align() {
	w.write(0, -w.bits&7)
}

// codeword appends a codeword of a codebook.
func (w *bitWriter) codeword(book int, index int) {
	code, bits := aacsyntax.Codeword(book, index)
	w.write(int(code), bits)
}

// delta appends a difference coded with the scale factor codebook.
func (w *bitWriter) delta(d int) {
	w.codeword(aacsyntax.ScalefactorBook, d+60)
}

// tuple appends the codeword for the given values along with their signs and
// escape sequences.
func (w *bitWriter) tuple(book int, values []int) {
	_, base, signed := aacsyntax.SpectrumShape(book)
	index := 0
	for _, v := range values {
		switch {
		case signed:
			v += base / 2
		case book == 11:
			v = min(max(v, -v), 16)
		default:
			v = max(v, -v)
		}
		index = index*base + v
	}
	w.codeword(book, index)
	if signed {
		return
	}
	for _, v := range values {
		if v != 0 {
			w.flag(v < 0)
		}
	}
	if book != 11 {
		return
	}
	for _, v := range values {
		if v = max(v, -v); v >= 16 {
			w.escape(v)
		}
	}
}

// escape appends the escape sequence for a magnitude of 16 or more.
func (w *bitWriter) escape(v int) {
	prefix := 0
	for v>>(prefix+5) != 0 {
		prefix++
	}
	w.write(1<<(prefix+1)-2, prefix+1)
	w.write(v-1<<(prefix+4), prefix+4)
}

// testBand describes a scale factor band of a channel in one window group.
type testBand struct {
	// book is the codebook.
	book int
	// delta is the difference of the scale factor, intensity position or
	// noise energy. For the first noise band it is the PCM value minus 256.
	delta int
}

// testPulse is a pulse of pulse_data.
type testPulse struct{ offset, amp int }

// testFilter is a filter of tns_data.
type testFilter struct {
	length, order int
	compress      bool
}

// testTNS is the TNS data of a window.
type testTNS struct {
	fine    bool
	filters []testFilter
}

// testChannel describes an individual_channel_stream.
type testChannel struct {
	gain     int
	sequence aacsyntax.WindowSequence
	// grouping is scale_factor_grouping.
	grouping int
	// bands holds the bands of each window group; all groups must have the
	// same number of bands.
	bands [][]testBand
	// values yields the coefficients, in the order of the stream. A nil
	// function stands for zeros.
	values func(i int) int
	// pulseStart and pulses make up pulse_data.
	pulseStart int
	pulses     []testPulse
	// tns holds tns_data for each window.
	tns []testTNS
	// gainControl, predictor and reserved set the flags of the same meaning.
	gainControl, predictor, reserved bool
	// maxBand overrides max_sfb, if it is not 0.
	maxBand int
}

// groupLengths returns the number of windows of each group.
func (c testChannel) groupLengths() (lengths []int) {
	lengths = []int{1}
	if c.sequence != aacsyntax.EightShort {
		return
	}
	for i := 6; i >= 0; i-- {
		if c.grouping>>i&1 != 0 {
			lengths[len(lengths)-1]++
		} else {
			lengths = append(lengths, 1)
		}
	}
	return
}

// blockWriter builds a raw_data_block and notes what the parser should find.
type blockWriter struct {
	bitWriter
	// rate is sampling_frequency_index.
	rate     int
	elements []aacsyntax.Element
	channels []aacsyntax.Channel
	ranges   []aacsyntax.CRCRange
}

// element writes id_syn_ele and element_instance_tag, followed by body.
func (w *blockWriter) element(kind aacsyntax.ElementType, tag int, body func()) {
	e := aacsyntax.Element{Type: kind, InstanceTag: uint8(tag), Start: w.bits}
	w.write(int(kind), 3)
	if kind != aacsyntax.FIL && kind != aacsyntax.END {
		w.write(tag, 4)
	}
	if body != nil {
		body()
	}
	e.End = w.bits
	w.elements = append(w.elements, e)
}

// protect notes a range of the CRC that starts at the given position and ends
// at the current one.
func (w *blockWriter) protect(start int, padded int) {
	w.ranges = append(w.ranges, aacsyntax.CRCRange{Start: start, Bits: min(w.bits-start, padded), PaddedBits: padded})
}

// icsInfo writes ics_info.
func (w *blockWriter) icsInfo(c testChannel) {
	maxBand := c.maxBand
	if maxBand == 0 && len(c.bands) > 0 {
		maxBand = len(c.bands[0])
	}
	w.flag(c.reserved)
	w.write(int(c.sequence), 2)
	w.write(1, 1) // window_shape
	if c.sequence == aacsyntax.EightShort {
		w.write(maxBand, 4)
		w.write(c.grouping, 7)
		return
	}
	w.write(maxBand, 6)
	w.flag(c.predictor)
}

// stream writes individual_channel_stream as the index-th one of the element
// that is being written and notes the channel it makes up.
func (w *blockWriter) stream(c testChannel, index int, common bool) {
	short := c.sequence == aacsyntax.EightShort
	channel := aacsyntax.Channel{
		Element: len(w.elements), Index: index, GlobalGainPos: w.bits,
		GlobalGain: uint8(c.gain), WindowSequence: c.sequence,
	}
	w.write(c.gain, 8)
	if !common {
		w.icsInfo(c)
	}
	w.sectionData(c.bands, short)
	channel.MaxReduction = uint8(max(w.scalefactorData(c.bands, c.gain), 0))
	w.flag(len(c.pulses) > 0)
	if len(c.pulses) > 0 {
		w.write(len(c.pulses)-1, 2)
		w.write(c.pulseStart, 6)
		for _, p := range c.pulses {
			w.write(p.offset, 5)
			w.write(p.amp, 4)
		}
	}
	w.flag(len(c.tns) > 0)
	w.tnsData(c.tns, short)
	w.flag(c.gainControl)
	w.spectralData(c)
	w.channels = append(w.channels, channel)
}

// sectionData writes section_data with sections as long as possible.
func (w *blockWriter) sectionData(groups [][]testBand, short bool) {
	width := 5
	if short {
		width = 3
	}
	escape := 1<<width - 1
	for _, bands := range groups {
		for start := 0; start < len(bands); {
			end := start + 1
			for end < len(bands) && bands[end].book == bands[start].book {
				end++
			}
			w.write(bands[start].book, 4)
			length := end - start
			for ; length >= escape; length -= escape {
				w.write(escape, width)
			}
			w.write(length, width)
			start = end
		}
	}
}

// scalefactorData writes scale_factor_data and returns by how much the gain
// can be lowered at most.
func (w *blockWriter) scalefactorData(groups [][]testBand, gain int) (reduction int) {
	factor, noise := gain, gain-90
	reduction = gain
	noiseStarted := false
	for _, band := range slices.Concat(groups...) {
		switch band.book {
		case 0:
		case 13:
			noise += band.delta
			reduction = min(reduction, noise-aacsyntax.MinNoiseEnergy)
			if noiseStarted {
				w.delta(band.delta)
			} else {
				noiseStarted = true
				w.write(band.delta+256, 9)
			}
		case 14, 15:
			w.delta(band.delta)
		default:
			factor += band.delta
			reduction = min(reduction, factor)
			w.delta(band.delta)
		}
	}
	return
}

// tnsData writes tns_data.
func (w *blockWriter) tnsData(windows []testTNS, short bool) {
	countBits, lengthBits, orderBits := 2, 6, 5
	if short {
		countBits, lengthBits, orderBits = 1, 4, 3
	}
	for _, t := range windows {
		w.write(len(t.filters), countBits)
		if len(t.filters) == 0 {
			continue
		}
		w.flag(t.fine)
		for _, f := range t.filters {
			w.write(f.length, lengthBits)
			w.write(f.order, orderBits)
			if f.order == 0 {
				continue
			}
			w.flag(false) // direction
			w.flag(f.compress)
			bits := 3
			if t.fine {
				bits++
			}
			if f.compress {
				bits--
			}
			for range f.order {
				w.write(1, bits)
			}
		}
	}
}

// spectralData writes spectral_data.
func (w *blockWriter) spectralData(c testChannel) {
	offsets := aacsyntax.BandOffsets(w.rate, c.sequence == aacsyntax.EightShort)
	lengths := c.groupLengths()
	i := 0
	for g, bands := range c.bands {
		for b, band := range bands {
			if band.book == 0 || band.book > 11 {
				continue
			}
			size, _, _ := aacsyntax.SpectrumShape(band.book)
			values := make([]int, size)
			for range int(offsets[b+1]-offsets[b]) * lengths[g] / size {
				for j := range values {
					if c.values != nil {
						values[j] = c.values(i)
					}
					i++
				}
				w.tuple(band.book, values)
			}
		}
	}
}

// single writes a single_channel_element or lfe_channel_element.
func (w *blockWriter) single(kind aacsyntax.ElementType, tag int, c testChannel) {
	start := w.bits + 3
	w.element(kind, tag, func() { w.stream(c, 0, false) })
	w.protect(start, 192)
}

// pair writes a channel_pair_element. With common, the window of the first
// channel counts for both. mask is ms_mask_present.
func (w *blockWriter) pair(tag int, common bool, mask int, first testChannel, second testChannel) {
	start := w.bits + 3
	secondStart := 0
	w.element(aacsyntax.CPE, tag, func() {
		w.flag(common)
		if common {
			w.icsInfo(first)
			w.write(mask, 2)
			if mask == 1 {
				for i := range len(slices.Concat(first.bands...)) {
					w.write(i&1, 1)
				}
			}
		}
		w.stream(first, 0, common)
		secondStart = w.bits
		w.stream(second, 1, common)
	})
	w.protect(start, 192)
	w.protect(secondStart, 128)
}

// testTarget is an element a coupling channel is added to.
type testTarget struct{ pair, left, right bool }

// coupling writes a coupling_channel_element. The lists of gains alternate
// between one gain per band and a common gain, unless independent demands
// common ones.
func (w *blockWriter) coupling(tag int, independent bool, targets []testTarget, c testChannel) {
	start := w.bits + 3
	w.element(aacsyntax.CCE, tag, func() {
		w.flag(independent)
		w.write(len(targets)-1, 3)
		lists := 0
		for i, t := range targets {
			lists++
			w.flag(t.pair)
			w.write(i, 4)
			if t.pair {
				w.flag(t.left)
				w.flag(t.right)
				if t.left && t.right {
					lists++
				}
			}
		}
		w.write(0b1101, 4) // cc_domain, gain_element_sign, gain_element_scale
		w.stream(c, 0, false)
		for list := 1; list < lists; list++ {
			common := independent || list%2 == 0
			if !independent {
				w.flag(common)
			}
			if common {
				w.delta(-list)
				continue
			}
			for _, band := range slices.Concat(c.bands...) {
				if band.book != 0 {
					w.delta(list)
				}
			}
		}
	})
	w.protect(start, 192)
}

// dataStream writes a data_stream_element.
func (w *blockWriter) dataStream(tag int, align bool, payload []byte) {
	start := w.bits + 3
	w.element(aacsyntax.DSE, tag, func() {
		w.flag(align)
		w.write(min(len(payload), 255), 8)
		if len(payload) >= 255 {
			w.write(len(payload)-255, 8)
		}
		if align {
			w.align()
		}
		w.bytes(payload)
	})
	w.protect(start, w.bits-start)
}

// testProgram describes a program_config_element.
type testProgram struct {
	front, side, back, lfe, assoc, coupling int
	mono, stereo, matrix                    bool
	// frontPair tells that the first element in front is a pair.
	frontPair bool
	comment   string
}

// program writes a program_config_element.
func (w *blockWriter) program(tag int, c testProgram) {
	start := w.bits + 3
	w.element(aacsyntax.PCE, tag, func() {
		w.write(1, 2) // object_type
		w.write(w.rate, 4)
		w.write(c.front, 4)
		w.write(c.side, 4)
		w.write(c.back, 4)
		w.write(c.lfe, 2)
		w.write(c.assoc, 3)
		w.write(c.coupling, 4)
		w.flag(c.mono)
		if c.mono {
			w.write(9, 4)
		}
		w.flag(c.stereo)
		if c.stereo {
			w.write(9, 4)
		}
		w.flag(c.matrix)
		if c.matrix {
			w.write(5, 3)
		}
		for i := range c.front + c.side + c.back {
			w.flag(i == 0 && c.frontPair) // front_element_is_cpe
			w.write(i, 4)
		}
		for i := range c.lfe + c.assoc {
			w.write(i, 4)
		}
		for i := range c.coupling {
			w.flag(false) // cc_element_is_ind_sw
			w.write(i, 4)
		}
		w.align()
		w.write(len(c.comment), 8)
		w.bytes([]byte(c.comment))
	})
	w.protect(start, w.bits-start)
}

// fill writes a fill_element.
func (w *blockWriter) fill(payload []byte) {
	w.element(aacsyntax.FIL, 0, func() {
		w.write(min(len(payload), 15), 4)
		if len(payload) >= 15 {
			w.write(len(payload)-14, 8)
		}
		w.bytes(payload)
	})
}

// end writes the terminator and the alignment behind it.
func (w *blockWriter) end() {
	w.element(aacsyntax.END, 0, nil)
	w.align()
}

// adtsFields are the fields of an ADTS header that the tests vary.
type adtsFields struct {
	mpeg4, noCRC  bool
	profile       int
	rate          int
	configuration int
	extraBlocks   int
}

// headerSize returns the number of bytes in front of the raw_data_block.
func (h adtsFields) headerSize() (n int) {
	n = 9
	if h.noCRC {
		n = 7
	}
	return
}

// adts wraps the block in an ADTS frame. The CRC is computed over the ranges
// the writer noted, independently of the parser.
func (w *blockWriter) adts(h adtsFields) (frame []byte) {
	var head bitWriter
	head.write(0xFFF, 12)
	head.flag(!h.mpeg4)
	head.write(0, 2)
	head.flag(h.noCRC)
	head.write(h.profile, 2)
	head.write(h.rate, 4)
	head.write(0, 1)
	head.write(h.configuration, 3)
	head.write(0, 4)
	head.write(h.headerSize()+len(w.data), 13)
	head.write(0x7FF, 11)
	head.write(h.extraBlocks, 2)
	if !h.noCRC {
		crc := feedCRC(0xFFFF, head.data, aacsyntax.CRCRange{Bits: 56, PaddedBits: 56})
		for _, r := range w.ranges {
			crc = feedCRC(crc, w.data, r)
		}
		head.write(int(crc), 16)
	}
	frame = slices.Concat(head.data, w.data)
	return
}

// feedCRC feeds a range of data into the CRC of ADTS.
func feedCRC(crc uint16, data []byte, r aacsyntax.CRCRange) (out uint16) {
	out = crc
	for i := range r.PaddedBits {
		top := out >> 15
		if i < r.Bits {
			at := r.Start + i
			top ^= uint16(data[at>>3]>>(7-at&7)) & 1
		}
		out <<= 1
		if top != 0 {
			out ^= 0x8005
		}
	}
	return
}

// frameCRC computes the CRC of a frame from the ranges the parser found.
func frameCRC(frame []byte, ranges []aacsyntax.CRCRange) (crc uint16) {
	crc = 0xFFFF
	for _, r := range ranges {
		crc = feedCRC(crc, frame, r)
	}
	return
}
