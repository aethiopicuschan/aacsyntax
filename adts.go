package aacsyntax

const (
	// adtsHeaderBits is the length of the header without crc_check. The CRC
	// covers all of it.
	adtsHeaderBits = 56
	// crcBits is the length of crc_check.
	crcBits = 16
	// profileLC is the profile of AAC-LC in an ADTS header, and its object_type
	// in a program_config_element.
	profileLC = 1
	// samplingFrequencies is the number of sampling frequencies with an index.
	samplingFrequencies = 13
)

// ADTSHeader holds the fields of an ADTS header.
type ADTSHeader struct {
	// MPEG2 is the bit ID: true for MPEG-2 AAC, false for MPEG-4 AAC.
	MPEG2 bool
	// ProtectionAbsent tells that the frame carries no CRC.
	ProtectionAbsent bool
	// Profile is the field profile: 0 for Main, 1 for LC, 2 for SSR, 3 for LTP.
	Profile uint8
	// SamplingFrequencyIndex is sampling_frequency_index.
	SamplingFrequencyIndex uint8
	// ChannelConfiguration is channel_configuration.
	ChannelConfiguration uint8
	// FrameLength is aac_frame_length: the number of bytes of the frame,
	// including the header and the CRC.
	FrameLength int
	// BufferFullness is adts_buffer_fullness.
	BufferFullness uint16
	// RawDataBlocks is the number of raw_data_blocks in the frame, which is
	// number_of_raw_data_blocks_in_frame plus 1.
	RawDataBlocks int
	// CRC is crc_check, or 0 if ProtectionAbsent is set. In a frame with
	// several raw_data_blocks it is elsewhere, and this field is 0 as well.
	CRC uint16
}

// ParseADTSHeader parses the ADTS header at the start of data. It does not
// require the rest of the frame, so that it can be used to find out how many
// bytes to collect. A header of another profile or with several
// raw_data_blocks is not an error here.
func ParseADTSHeader(data []byte) (header ADTSHeader, err error) {
	p := parser{data: data}
	header, err = p.adtsHeader()
	return
}

// adtsHeader parses an ADTS header including crc_check.
func (p *parser) adtsHeader() (header ADTSHeader, err error) {
	if len(p.data) >= 2 && (p.data[0] != 0xFF || p.data[1]&0xF6 != 0xF0) {
		p.pos = 16
		err = p.fail(ErrSyntax, "no syncword with layer 0")
		return
	}
	if len(p.data)*8 < adtsHeaderBits {
		p.pos = adtsHeaderBits
		err = p.fail(ErrTruncated, "")
		return
	}
	var h ADTSHeader
	p.skip(12) // syncword
	h.MPEG2 = p.flag()
	p.skip(2) // layer
	h.ProtectionAbsent = p.flag()
	h.Profile = uint8(p.read(2))
	h.SamplingFrequencyIndex = uint8(p.read(4))
	p.skip(1) // private_bit
	h.ChannelConfiguration = uint8(p.read(3))
	p.skip(4) // original_copy, home, copyright_identification_bit, copyright_identification_start
	h.FrameLength = p.read(13)
	h.BufferFullness = uint16(p.read(11))
	h.RawDataBlocks = p.read(2) + 1
	if h.SamplingFrequencyIndex >= samplingFrequencies {
		err = p.fail(ErrSyntax, "reserved sampling_frequency_index")
		return
	}
	size := adtsHeaderBits
	if !h.ProtectionAbsent {
		size += crcBits
	}
	if h.FrameLength*8 <= size {
		err = p.fail(ErrSyntax, "aac_frame_length leaves no room for a raw_data_block")
		return
	}
	if !h.ProtectionAbsent && h.RawDataBlocks == 1 {
		crc := p.read(crcBits)
		if p.overrun() {
			err = p.fail(ErrTruncated, "")
			return
		}
		h.CRC = uint16(crc)
	}
	header = h
	return
}

// ParseADTS parses a complete ADTS frame, which data must hold exactly, from
// the syncword to the last byte aac_frame_length counts. It replaces the
// content of f and does not modify data. The CRC is not checked.
//
// The error is nil if the syntax can be followed up to the terminator and the
// terminator is in the last byte of the frame.
func (f *Frame) ParseADTS(data []byte) (err error) {
	f.reset()
	p := parser{data: data, frame: f, declaredLC: true}
	defer func() { f.ConsumedBits = min(p.pos, len(p.data)*8) }()
	if f.Header, err = p.adtsHeader(); err != nil {
		return
	}
	if f.Header.Profile != profileLC {
		err = p.fail(ErrUnsupported, "profile is not LC")
		return
	}
	if f.Header.RawDataBlocks != 1 {
		err = p.fail(ErrUnsupported, "several raw_data_blocks in a frame")
		return
	}
	length := f.Header.FrameLength
	if len(data) < length {
		err = &Error{Kind: ErrTruncated, Pos: len(data) * 8, Detail: "slice is shorter than aac_frame_length"}
		return
	}
	f.CRCRanges = append(f.CRCRanges, CRCRange{Start: 0, Bits: adtsHeaderBits, PaddedBits: adtsHeaderBits})
	p.data = data[:length]
	p.setSamplingFrequency(int(f.Header.SamplingFrequencyIndex))
	if err = p.rawDataBlock(); err != nil {
		return
	}
	if len(data) > length {
		err = p.fail(ErrLength, "slice is longer than aac_frame_length")
	}
	return
}

// ParseRawDataBlock parses a raw_data_block, which data must hold exactly,
// including the alignment at its end. samplingFrequencyIndex is
// sampling_frequency_index as in an ADTS header; values other than 0 to 12
// are unsupported. It replaces the content of f and does not modify data.
//
// The profile has to be LC and the number of samples per frame 1024. A block
// need not tell its profile: another one is reported as ErrUnsupported if a
// program_config_element declares it or if tools that LC does not have are
// in use. A frame of 960 samples cannot be recognized.
func (f *Frame) ParseRawDataBlock(data []byte, samplingFrequencyIndex int) (err error) {
	f.reset()
	p := parser{data: data, frame: f}
	defer func() { f.ConsumedBits = min(p.pos, len(p.data)*8) }()
	if samplingFrequencyIndex < 0 || samplingFrequencyIndex >= samplingFrequencies {
		err = p.fail(ErrUnsupported, "sampling_frequency_index out of range")
		return
	}
	p.setSamplingFrequency(samplingFrequencyIndex)
	err = p.rawDataBlock()
	return
}
