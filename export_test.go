package aacsyntax

// BandOffsets exposes the scale factor band tables.
func BandOffsets(samplingFrequencyIndex int, short bool) (offsets []uint16) {
	offsets = longBandOffsets[samplingFrequencyIndex]
	if short {
		offsets = shortBandOffsets[samplingFrequencyIndex]
	}
	return
}

// ScalefactorBook selects the scale factor codebook in Codeword, Codewords
// and Lookup.
const ScalefactorBook = 0

// Codewords returns the number of codewords of a codebook.
func Codewords(book int) (n int) {
	n = len(codebook(book))
	return
}

// Codeword returns a codeword, right-aligned, and its length.
func Codeword(book int, index int) (code uint32, bits int) {
	c := codebook(book)[index]
	code, bits = c.code, int(c.bits)
	return
}

// codebook returns the codewords of a codebook.
func codebook(book int) (codewords []codeword) {
	codewords = spectrumCodewords[book]
	if book == ScalefactorBook {
		codewords = scalefactorCodewords
	}
	return
}

// SpectrumShape exposes spectrumShapes.
func SpectrumShape(book int) (values int, base int, signed bool) {
	s := spectrumShapes[book]
	values, base, signed = s.values, s.base, s.signed
	return
}

// Lookup decodes the codeword at the start of window, which holds the bits
// left-aligned. size includes the sign bits behind the codeword.
func Lookup(book int, window uint64) (index int, size int, escapes int) {
	table := spectrumTables[book]
	if book == ScalefactorBook {
		table = scalefactorTable
	}
	e := table.find(window)
	index, size, escapes = e.index(), e.size(), e.escapes()
	return
}

// MinNoiseEnergy exposes minNoiseEnergy.
const MinNoiseEnergy = minNoiseEnergy
