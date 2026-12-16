package aacsyntax

import "math/bits"

const (
	// maxSections is the greatest number of sections of a channel that contain
	// a band: 8 groups of 15 bands. A long window has at most 51 bands.
	maxSections = 8 * 15
	// maxGlobalGain is the greatest value of global_gain and of a scale factor.
	maxGlobalGain = 255
	// noiseOffset is NOISE_OFFSET: noise energies start at global_gain minus this.
	noiseOffset = 90
	// noiseStartOffset is subtracted from the first, PCM coded dpcm_noise_nrg.
	noiseStartOffset = 256
	// minNoiseEnergy is the least noise energy MaxReduction leaves behind. The
	// standard states no range for noise energies. This is the value below
	// which ffmpeg clips them; the noise is inaudible long before.
	minNoiseEnergy = -100
	// maxLongTNSOrder is the greatest order of a TNS filter in a long window
	// of AAC-LC. In a short window the width of the field limits it to 7.
	maxLongTNSOrder = 12
	// maxMainTNSOrder is the same for the Main profile, the greatest of all.
	maxMainTNSOrder = 20
	// windowLength is the number of coefficients of a long window.
	windowLength = 1024
)

// windowInfo is what the rest of a channel depends on in ics_info.
type windowInfo struct {
	sequence WindowSequence
	// maxBand is max_sfb.
	maxBand int
	// groups is num_window_groups.
	groups int
	// grouping is scale_factor_grouping with a leading 0: the first window
	// opens a group, and so does every window with a 0.
	grouping uint8
	// offsets is the scale factor band table for the window length.
	offsets []uint16
}

// section is a run of bands with the same codebook.
type section struct {
	book, start, end uint8
}

// windowInfo parses ics_info.
func (p *parser) windowInfo() (info windowInfo, err error) {
	if p.flag() {
		err = p.fail(ErrSyntax, "ics_reserved_bit is set")
		return
	}
	info.sequence = WindowSequence(p.read(2))
	p.skip(1) // window_shape
	if info.sequence == EightShort {
		info.maxBand = p.read(4)
		info.grouping = uint8(p.read(7))
		info.groups = 8 - bits.OnesCount8(info.grouping)
		info.offsets = p.shortOffsets
	} else {
		info.maxBand = p.read(6)
		info.groups = 1
		info.offsets = p.longOffsets
		if p.flag() {
			err = p.foreign("predictor_data_present is set")
			return
		}
	}
	if info.maxBand >= len(info.offsets) {
		err = p.fail(ErrSyntax, "max_sfb exceeds the number of scale factor bands")
	}
	return
}

// channelStream parses individual_channel_stream, the index-th one of its
// element. shared is the ics_info of a CPE with common_window, or nil. coded
// is the number of bands with a codebook other than ZERO_HCB.
func (p *parser) channelStream(index int, shared *windowInfo) (coded int, err error) {
	channel := Channel{Element: len(p.frame.Elements), Index: index, GlobalGainPos: p.pos}
	channel.GlobalGain = uint8(p.read(8))
	var info windowInfo
	if shared != nil {
		info = *shared
	} else if info, err = p.windowInfo(); err != nil {
		return
	}
	channel.WindowSequence = info.sequence
	var ends [8]int
	if err = p.sectionData(&info, shared != nil && index == 1, &ends); err != nil {
		return
	}
	if coded, err = p.scalefactorData(&channel, ends[:info.groups]); err != nil {
		return
	}
	if p.flag() { // pulse_data_present
		if err = p.pulseData(&info); err != nil {
			return
		}
	}
	if p.flag() { // tns_data_present
		if err = p.tnsData(&info); err != nil {
			return
		}
	}
	if p.flag() { // gain_control_data_present
		err = p.foreign("gain_control_data_present is set")
		return
	}
	if err = p.spectralData(&info, ends[:info.groups]); err != nil {
		return
	}
	p.frame.Channels = append(p.frame.Channels, channel)
	return
}

// sectionData parses section_data into p.sections. ends receives for each
// group the index behind its last section.
func (p *parser) sectionData(info *windowInfo, allowIntensity bool, ends *[8]int) (err error) {
	width := 5
	if info.sequence == EightShort {
		width = 3
	}
	escape := 1<<width - 1
	n := 0
	for group := range info.groups {
		for band := 0; band < info.maxBand; {
			book := p.read(4)
			length := 0
			for {
				increment := p.read(width)
				length += increment
				if increment != escape || band+length > info.maxBand {
					break
				}
			}
			if book == bookReserved {
				err = p.fail(ErrSyntax, "reserved codebook 12")
				return
			}
			if (book == bookIntensity || book == bookIntensity2) && !allowIntensity {
				err = p.fail(ErrSyntax, "intensity stereo outside of the second channel of a CPE with common_window")
				return
			}
			if band+length > info.maxBand {
				err = p.fail(ErrSyntax, "section exceeds max_sfb")
				return
			}
			if length == 0 {
				// The standard does not rule out empty sections. They make no
				// progress, so the end of the data has to end the loop.
				if p.overrun() {
					err = p.fail(ErrTruncated, "")
					return
				}
				continue
			}
			p.sections[n] = section{book: uint8(book), start: uint8(band), end: uint8(band + length)}
			n++
			band += length
		}
		ends[group] = n
	}
	return
}

// scalefactorDelta reads a codeword of the scale factor codebook.
func (p *parser) scalefactorDelta() (delta int) {
	e := scalefactorTable.find(p.peek())
	p.pos += e.size()
	delta = e.index() - scalefactorDeltaOffset
	return
}

// scalefactorData parses scale_factor_data and derives channel.MaxReduction
// from it. coded is the number of bands with a codebook other than ZERO_HCB.
func (p *parser) scalefactorData(channel *Channel, ends []int) (coded int, err error) {
	gain := int(channel.GlobalGain)
	factor, noise := gain, gain-noiseOffset
	limit := gain
	noiseStarted := false
	for _, s := range p.sections[:ends[len(ends)-1]] {
		if s.book == bookZero {
			continue
		}
		coded += int(s.end - s.start)
		for range s.end - s.start {
			switch s.book {
			case bookIntensity, bookIntensity2:
				// The positions are relative to the left channel.
				p.scalefactorDelta()
			case bookNoise:
				if !noiseStarted {
					noiseStarted = true
					noise += p.read(9) - noiseStartOffset
				} else {
					noise += p.scalefactorDelta()
				}
				limit = min(limit, noise-minNoiseEnergy)
			default:
				factor += p.scalefactorDelta()
				if factor < 0 || factor > maxGlobalGain {
					err = p.fail(ErrSyntax, "scale factor out of range")
					return
				}
				limit = min(limit, factor)
			}
		}
	}
	channel.MaxReduction = uint8(max(limit, 0))
	return
}

// pulseData parses pulse_data.
func (p *parser) pulseData(info *windowInfo) (err error) {
	if info.sequence == EightShort {
		err = p.fail(ErrSyntax, "pulse data with short windows")
		return
	}
	count := p.read(2) + 1
	band := p.read(6) // pulse_start_sfb
	if band >= len(info.offsets)-1 {
		err = p.fail(ErrSyntax, "pulse_start_sfb exceeds the number of scale factor bands")
		return
	}
	position := int(info.offsets[band])
	for range count {
		position += p.read(5) // pulse_offset
		p.skip(4)             // pulse_amp
	}
	if position >= windowLength {
		err = p.fail(ErrSyntax, "pulse behind the end of the spectrum")
	}
	return
}

// tnsData parses tns_data.
func (p *parser) tnsData(info *windowInfo) (err error) {
	windows, countBits, lengthBits, orderBits := 1, 2, 6, 5
	if info.sequence == EightShort {
		windows, countBits, lengthBits, orderBits = 8, 1, 4, 3
	}
	for range windows {
		filters := p.read(countBits) // n_filt
		if filters == 0 {
			continue
		}
		resolution := p.read(1) + 3 // coef_res
		for range filters {
			p.skip(lengthBits) // length
			order := p.read(orderBits)
			if order > maxMainTNSOrder {
				err = p.fail(ErrSyntax, "order of a TNS filter exceeds the limit of all profiles")
				return
			}
			if order > maxLongTNSOrder {
				err = p.foreign("order of a TNS filter exceeds the limit of AAC-LC")
				return
			}
			if order == 0 {
				continue
			}
			p.skip(1)                                // direction
			p.skip(order * (resolution - p.read(1))) // coef_compress, coef
		}
	}
	return
}

// spectralData parses spectral_data.
func (p *parser) spectralData(info *windowInfo, ends []int) (err error) {
	// The bit behind the one of the first window, followed by the others.
	grouping := info.grouping << 1
	first := 0
	for _, end := range ends {
		windows := bits.LeadingZeros8(^grouping) + 1
		grouping <<= windows
		for _, s := range p.sections[first:end] {
			if s.book == bookZero || s.book > bookEscape {
				continue
			}
			count := int(info.offsets[s.end]-info.offsets[s.start]) * windows
			if s.book == bookEscape {
				if err = p.escapedValues(count); err != nil {
					return
				}
			} else {
				p.values(spectrumTables[s.book], count/spectrumShapes[s.book].values)
			}
			if p.overrun() {
				err = p.fail(ErrTruncated, "")
				return
			}
		}
		first = end
	}
	return
}

// values skips count codewords and the sign bits behind them.
func (p *parser) values(table lookupTable, count int) {
	for range count {
		p.pos += table.find(p.peek()).size()
	}
}

// escapedValues skips the codewords of codebook 11 for count coefficients
// along with the sign bits and escape sequences behind them.
func (p *parser) escapedValues(count int) (err error) {
	table := spectrumTables[bookEscape]
	for range count / 2 {
		e := table.find(p.peek())
		p.pos += e.size()
		for range e.escapes() {
			prefix := bits.LeadingZeros64(^p.peek())
			if prefix > maxEscapePrefix {
				p.pos += maxEscapePrefix + 1
				err = p.fail(ErrSyntax, "escape sequence above 8191")
				return
			}
			p.pos += prefix + 1 + prefix + 4
		}
	}
	return
}
