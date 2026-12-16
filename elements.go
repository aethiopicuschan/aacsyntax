package aacsyntax

const (
	// elementCRCBits is the number of leading bits of a channel element the
	// CRC covers, counted from behind id_syn_ele.
	elementCRCBits = 192
	// secondStreamCRCBits is the number of leading bits of the second
	// individual_channel_stream of a CPE the CRC covers.
	secondStreamCRCBits = 128
)

// parser reads a raw_data_block into a Frame.
type parser struct {
	bitReader
	frame *Frame
	// declaredLC tells that a header declares the stream to be AAC-LC, so that
	// the tools of other profiles are a violation rather than unsupported.
	declaredLC bool
	// longOffsets and shortOffsets are the scale factor band tables for the
	// sampling frequency.
	longOffsets, shortOffsets []uint16
	// blockStart is the position of the first bit of the raw_data_block, which
	// byte_alignment refers to.
	blockStart int
	sections   [maxSections]section
}

// fail returns an error of the given kind at the current position. If the
// data has ended by then, whatever is wrong is a consequence of that, and the
// error is ErrTruncated.
func (p *parser) fail(kind error, detail string) (err error) {
	if kind == ErrTruncated || p.overrun() {
		kind, detail = ErrTruncated, "syntax continues behind the end of the data"
	}
	err = &Error{Kind: kind, Pos: p.pos, Detail: detail}
	return
}

// foreign returns the error for a tool that AAC-LC does not have.
func (p *parser) foreign(detail string) (err error) {
	kind := ErrUnsupported
	if p.declaredLC {
		kind = ErrSyntax
	}
	err = p.fail(kind, detail)
	return
}

// setSamplingFrequency selects the tables for a valid sampling_frequency_index.
func (p *parser) setSamplingFrequency(index int) {
	p.longOffsets, p.shortOffsets = longBandOffsets[index], shortBandOffsets[index]
}

// rawDataBlock parses raw_data_block and checks that it ends with the data.
func (p *parser) rawDataBlock() (err error) {
	p.blockStart = p.pos
	for {
		start := p.pos
		kind := ElementType(p.read(3))
		if p.overrun() {
			err = p.fail(ErrTruncated, "")
			return
		}
		body := p.pos
		if kind == END {
			p.frame.Elements = append(p.frame.Elements, Element{Type: END, Start: start, End: p.pos})
			p.align(p.blockStart)
			if p.pos != len(p.data)*8 {
				err = p.fail(ErrLength, "data remains behind the terminator")
			}
			return
		}
		second := 0
		tag := 0
		if kind != FIL {
			tag = p.read(4)
		}
		switch kind {
		case SCE, LFE:
			_, err = p.channelStream(0, nil)
		case CPE:
			second, err = p.channelPair()
		case CCE:
			err = p.couplingChannel()
		case DSE:
			p.dataStream()
		case PCE:
			err = p.programConfig()
		case FIL:
			p.fill()
		}
		if err == nil && p.overrun() {
			err = p.fail(ErrTruncated, "")
		}
		if err != nil {
			return
		}
		p.frame.Elements = append(p.frame.Elements, Element{Type: kind, InstanceTag: uint8(tag), Start: start, End: p.pos})
		switch kind {
		case SCE, CPE, CCE, LFE:
			p.protect(body, elementCRCBits)
			if kind == CPE {
				p.protect(second, secondStreamCRCBits)
			}
		case DSE, PCE:
			p.protect(body, p.pos-body)
		}
	}
}

// protect notes that the CRC covers padded bits from start on, of which those
// behind the current position, the end of the element, are zero.
func (p *parser) protect(start int, padded int) {
	p.frame.CRCRanges = append(p.frame.CRCRanges, CRCRange{
		Start:      start,
		Bits:       min(p.pos-start, padded),
		PaddedBits: padded,
	})
}

// channelPair parses channel_pair_element behind element_instance_tag.
// second is the position of the second individual_channel_stream.
func (p *parser) channelPair() (second int, err error) {
	var shared *windowInfo
	if p.flag() { // common_window
		var info windowInfo
		if info, err = p.windowInfo(); err != nil {
			return
		}
		shared = &info
		switch p.read(2) { // ms_mask_present
		case 1:
			p.skip(info.groups * info.maxBand) // ms_used
		case 3:
			err = p.fail(ErrSyntax, "reserved ms_mask_present")
			return
		}
	}
	if _, err = p.channelStream(0, shared); err != nil {
		return
	}
	second = p.pos
	_, err = p.channelStream(1, shared)
	return
}

// couplingChannel parses coupling_channel_element behind element_instance_tag.
func (p *parser) couplingChannel() (err error) {
	independent := p.flag() // ind_sw_cce_flag
	lists := 0              // num_gain_element_lists
	for range p.read(3) + 1 {
		lists++
		pair := p.flag() // cc_target_is_cpe
		p.skip(4)        // cc_target_tag_select
		if pair && p.read(2) == 3 {
			lists++ // both cc_l and cc_r
		}
	}
	p.skip(4) // cc_domain, gain_element_sign, gain_element_scale
	coded, err := p.channelStream(0, nil)
	if err != nil {
		return
	}
	for range lists - 1 {
		count := coded
		if independent || p.flag() { // common_gain_element_present
			count = 1 // common_gain_element
		}
		for range count { // dpcm_gain_element
			p.scalefactorDelta()
		}
	}
	return
}

// dataStream parses data_stream_element behind element_instance_tag.
func (p *parser) dataStream() {
	aligned := p.flag() // data_byte_align_flag
	count := p.read(8)
	if count == 255 {
		count += p.read(8) // esc_count
	}
	if aligned {
		p.align(p.blockStart)
	}
	p.skip(count * 8)
}

// programConfig parses program_config_element behind element_instance_tag.
func (p *parser) programConfig() (err error) {
	if p.read(2) != profileLC { // object_type
		err = p.foreign("object_type of a program_config_element is not LC")
		return
	}
	p.skip(4)           // sampling_frequency_index
	pairs := p.read(4)  // num_front_channel_elements
	pairs += p.read(4)  // num_side_channel_elements
	pairs += p.read(4)  // num_back_channel_elements
	single := p.read(2) // num_lfe_channel_elements
	single += p.read(3) // num_assoc_data_elements
	pairs += p.read(4)  // num_valid_cc_elements
	if p.flag() {       // mono_mixdown_present
		p.skip(4)
	}
	if p.flag() { // stereo_mixdown_present
		p.skip(4)
	}
	if p.flag() { // matrix_mixdown_idx_present
		p.skip(3)
	}
	// A flag and a tag for each element of the first kind, a tag for the others.
	p.skip(5*pairs + 4*single)
	p.align(p.blockStart)
	p.skip(p.read(8) * 8) // comment_field_bytes, comment_field_data
	return
}

// fill parses fill_element. What it contains, such as SBR data, is skipped.
func (p *parser) fill() {
	count := p.read(4)
	if count == 15 {
		count += p.read(8) - 1 // esc_count
	}
	p.skip(count * 8)
}
