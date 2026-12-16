package aacsyntax

import "fmt"

// ElementType is id_syn_ele, the kind of a syntactic element.
type ElementType uint8

// The syntactic elements of a raw_data_block.
const (
	SCE ElementType = iota // single_channel_element
	CPE                    // channel_pair_element
	CCE                    // coupling_channel_element
	LFE                    // lfe_channel_element
	DSE                    // data_stream_element
	PCE                    // program_config_element
	FIL                    // fill_element
	END                    // terminator
)

// String returns the abbreviation the standard uses.
func (t ElementType) String() string {
	names := [...]string{"SCE", "CPE", "CCE", "LFE", "DSE", "PCE", "FIL", "END"}
	if int(t) < len(names) {
		return names[t]
	}
	return fmt.Sprintf("ElementType(%d)", uint8(t))
}

// WindowSequence is window_sequence, the way a channel is split into windows.
type WindowSequence uint8

// The window sequences.
const (
	OnlyLong WindowSequence = iota
	LongStart
	EightShort
	LongStop
)

// String returns the name the standard uses.
func (s WindowSequence) String() string {
	names := [...]string{"ONLY_LONG_SEQUENCE", "LONG_START_SEQUENCE", "EIGHT_SHORT_SEQUENCE", "LONG_STOP_SEQUENCE"}
	if int(s) < len(names) {
		return names[s]
	}
	return fmt.Sprintf("WindowSequence(%d)", uint8(s))
}

// Element is a syntactic element of a raw_data_block.
type Element struct {
	// Type is the kind of the element.
	Type ElementType
	// InstanceTag is element_instance_tag. It is 0 for FIL and END, which have none.
	InstanceTag uint8
	// Start is the position of the first bit of id_syn_ele.
	Start int
	// End is the position behind the last bit of the element. The alignment
	// behind END is not part of it.
	End int
}

// Channel describes an individual_channel_stream. Every SCE, LFE and CCE has
// one and every CPE has two.
type Channel struct {
	// Element is the index into Frame.Elements of the element the channel is in.
	Element int
	// Index is the number of the channel within the element: 1 for the second
	// channel of a CPE and 0 otherwise.
	Index int
	// GlobalGainPos is the position of the first of the 8 bits of global_gain.
	// It need not be a multiple of 8.
	GlobalGainPos int
	// GlobalGain is the value of global_gain.
	GlobalGain uint8
	// MaxReduction is the greatest number that can be subtracted from
	// global_gain such that global_gain and all scale factors that follow from
	// it stay in their range of 0 to 255. Noise energies (PNS) have no range in
	// the standard; they are kept at -100 or above, the least value ffmpeg
	// follows without clipping. If one is below that already, MaxReduction is 0.
	// One step is 2^(1/4), or about 1.5 dB.
	MaxReduction uint8
	// WindowSequence is window_sequence. The channels of a CPE with
	// common_window share it.
	WindowSequence WindowSequence
}

// CRCRange is a range of bits the CRC of an ADTS frame covers.
type CRCRange struct {
	// Start is the position of the first bit of the range.
	Start int
	// Bits is the number of bits of the frame in the range.
	Bits int
	// PaddedBits is the number of bits to feed into the CRC: the Bits bits of
	// the frame, followed by PaddedBits-Bits zero bits.
	PaddedBits int
}

// Frame is the result of parsing a frame. The zero value is ready for use.
// Parsing into the same Frame again reuses its memory, so that parsing a
// stream does not allocate; slices taken from it are overwritten then. A Frame
// must not be used by several goroutines at once.
//
// All positions are numbers of bits, counted from the first (most
// significant) bit of the first byte of the slice passed to the parser, which
// is bit 0. The header of an ADTS frame thus counts too.
//
// After an error the Frame holds what was read before it. That helps to
// diagnose a problem, but is no basis for changing the frame: positions read
// from damaged data can be wrong. ErrLength is the exception insofar as the
// block itself was read completely.
type Frame struct {
	// Header is the ADTS header. ParseRawDataBlock leaves it zero.
	Header ADTSHeader
	// Elements holds the syntactic elements in the order of the stream. The
	// last one is END, unless there was an error.
	Elements []Element
	// Channels holds the channels in the order of the stream.
	Channels []Channel
	// CRCRanges holds the ranges the CRC covers, in the order in which they
	// have to be fed into it. Ranges may overlap; the bits in question are fed
	// twice. They are present even if the frame has no CRC. ParseRawDataBlock
	// yields only those of the raw_data_block, without the header.
	CRCRanges []CRCRange
	// ConsumedBits is the position behind the last bit that was read,
	// including the alignment behind END. Without an error it is 8 times the
	// length of the slice. After ErrTruncated it is the end of the data.
	ConsumedBits int
}

// reset empties f and keeps its memory.
func (f *Frame) reset() {
	*f = Frame{
		Elements:  f.Elements[:0],
		Channels:  f.Channels[:0],
		CRCRanges: f.CRCRanges[:0],
	}
}
