package aacsyntax

import "encoding/binary"

// bitReader reads bit fields, most significant bit first. Reading past the
// end is harmless: it yields zero bits and moves pos behind the end, which
// overrun reports. The parser can therefore check for the end of the data
// where it is convenient, as long as every loop is bounded.
type bitReader struct {
	data []byte
	pos  int
}

// peek returns the bits from the current position on, left-aligned. At least
// 57 bits are valid; bits past the end of the data are zero.
func (r *bitReader) peek() (window uint64) {
	i := r.pos >> 3
	if i+8 <= len(r.data) {
		window = binary.BigEndian.Uint64(r.data[i:]) << (r.pos & 7)
		return
	}
	for n := 56; i < len(r.data) && n >= 0; n -= 8 {
		window |= uint64(r.data[i]) << n
		i++
	}
	window <<= r.pos & 7
	return
}

// read returns the next n bits, 1 <= n <= 32.
func (r *bitReader) read(n int) (v int) {
	v = int(r.peek() >> (64 - n))
	r.pos += n
	return
}

// flag returns the next bit.
func (r *bitReader) flag() (set bool) {
	set = r.read(1) != 0
	return
}

// skip moves n bits ahead.
func (r *bitReader) skip(n int) {
	r.pos += n
}

// align moves to the next byte boundary, counted from bit position from.
func (r *bitReader) align(from int) {
	r.pos += -(r.pos - from) & 7
}

// overrun reports whether bits past the end of the data were consumed.
func (r *bitReader) overrun() (over bool) {
	over = r.pos > len(r.data)*8
	return
}
