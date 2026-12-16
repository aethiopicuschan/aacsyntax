package aacsyntax

// Codebook numbers (sect_cb) with a special meaning.
const (
	bookZero       = 0
	bookEscape     = 11
	bookReserved   = 12
	bookNoise      = 13
	bookIntensity2 = 14
	bookIntensity  = 15
)

const (
	// scalefactorDeltaOffset is the difference the first entry of
	// scalefactorCodewords stands for, negated.
	scalefactorDeltaOffset = 60
	// escapeValue is the value of codebook 11 that an escape sequence replaces.
	escapeValue = 16
	// maxEscapePrefix is the greatest number of ones in front of an escape
	// sequence. More would yield values above 8191, the greatest one allowed.
	maxEscapePrefix = 8
	// rootBits is the number of bits the first level of a lookup table decodes.
	rootBits = 9
)

// spectrumShape describes how the index of a codeword maps to values.
type spectrumShape struct {
	// values is the number of coefficients a codeword stands for.
	values int
	// base is the number of different values of a coefficient.
	base int
	// signed tells that the codewords include the signs. Otherwise a sign bit
	// per nonzero coefficient follows.
	signed bool
}

// spectrumShapes is indexed by the number of the codebook.
var spectrumShapes = [12]spectrumShape{
	1:  {values: 4, base: 3, signed: true},
	2:  {values: 4, base: 3, signed: true},
	3:  {values: 4, base: 3},
	4:  {values: 4, base: 3},
	5:  {values: 2, base: 9, signed: true},
	6:  {values: 2, base: 9, signed: true},
	7:  {values: 2, base: 8},
	8:  {values: 2, base: 8},
	9:  {values: 2, base: 13},
	10: {values: 2, base: 13},
	11: {values: 2, base: 17},
}

// entry is what a lookup table yields for a codeword:
//
//	bits 0-7   number of bits to consume: the codeword and the sign bits behind it
//	bits 8-9   number of escape sequences that follow
//	bit  15    set if the codeword is longer than rootBits; bits 0-7 then
//	           hold the index width of the second level and bits 16-31 its offset
//	bits 16-31 index of the codeword
type entry uint32

const entryLink entry = 1 << 15

// size returns the number of bits to consume.
func (e entry) size() (n int) {
	n = int(e & 0xFF)
	return
}

// escapes returns the number of escape sequences that follow.
func (e entry) escapes() (n int) {
	n = int(e >> 8 & 3)
	return
}

// index returns the index of the codeword.
func (e entry) index() (i int) {
	i = int(e >> 16)
	return
}

// lookupTable decodes the codewords of a codebook in at most two steps.
type lookupTable []entry

var (
	scalefactorTable = newLookupTable(scalefactorCodewords, nil)
	spectrumTables   = newSpectrumTables()
)

// newSpectrumTables builds the lookup tables of the codebooks 1 to 11.
func newSpectrumTables() (tables [12]lookupTable) {
	for book := 1; book < len(tables); book++ {
		shape := spectrumShapes[book]
		tables[book] = newLookupTable(spectrumCodewords[book], func(index int) (signs int, escapes int) {
			if shape.signed {
				return
			}
			for range shape.values {
				value := index % shape.base
				index /= shape.base
				if value != 0 {
					signs++
				}
				if value == escapeValue {
					escapes++
				}
			}
			return
		})
	}
	return
}

// newLookupTable builds the lookup table of a complete prefix code. suffix
// returns how many sign bits and escape sequences follow a codeword.
func newLookupTable(codewords []codeword, suffix func(index int) (signs int, escapes int)) (table lookupTable) {
	// sub holds the index width of the second level behind each entry of the
	// first one: what the longest codeword with that prefix has left.
	var sub [1 << rootBits]int
	for _, c := range codewords {
		if rest := int(c.bits) - rootBits; rest > 0 {
			prefix := c.code >> rest
			sub[prefix] = max(sub[prefix], rest)
		}
	}
	table = make(lookupTable, 1<<rootBits)
	for prefix, width := range sub {
		if width > 0 {
			table[prefix] = entryLink | entry(len(table))<<16 | entry(width)
			table = append(table, make(lookupTable, 1<<width)...)
		}
	}
	for i, c := range codewords {
		size := int(c.bits)
		e := entry(i) << 16
		if suffix != nil {
			signs, escapes := suffix(i)
			e |= entry(escapes)<<8 | entry(size+signs)
		} else {
			e |= entry(size)
		}
		// Every index that starts with the codeword leads to it.
		first, free := int(c.code), rootBits-size
		if free < 0 {
			link := table[c.code>>-free]
			width := link.size()
			free += width
			first = link.index() + int(c.code)&(1<<(size-rootBits)-1)<<free
		} else {
			first <<= free
		}
		for j := range 1 << free {
			table[first+j] = e
		}
	}
	return
}

// find returns the entry for the codeword at the start of window, which holds
// the upcoming bits left-aligned.
func (t lookupTable) find(window uint64) (e entry) {
	e = t[window>>(64-rootBits)]
	if e&entryLink != 0 {
		e = t[e.index()+int(window<<rootBits>>(64-e.size()))]
	}
	return
}
