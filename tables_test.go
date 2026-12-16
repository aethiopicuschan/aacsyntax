package aacsyntax_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/aethiopicuschan/aacsyntax"
)

// books are the numbers of all codebooks, 0 being the scale factor codebook.
const books = 12

func TestCodebooksAreCompletePrefixCodes(t *testing.T) {
	t.Parallel()

	sizes := [books]int{121, 81, 81, 81, 81, 81, 81, 64, 64, 169, 169, 289}
	for book, size := range sizes {
		t.Run(fmt.Sprintf("codebook %d", book), func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, size, aacsyntax.Codewords(book))
			const scale = 32
			sum := uint64(0)
			for i := range size {
				code, bits := aacsyntax.Codeword(book, i)
				assert.Positive(t, bits)
				assert.Zero(t, uint64(code)>>bits, "codeword %d does not fit its length", i)
				sum += 1 << (scale - bits)
				for j := range size {
					other, longer := aacsyntax.Codeword(book, j)
					if i != j && bits <= longer {
						assert.NotEqual(t, code, other>>(longer-bits), "codeword %d is a prefix of codeword %d", i, j)
					}
				}
			}
			assert.Equal(t, uint64(1)<<scale, sum, "Kraft sum")
		})
	}
}

func TestCodewordsRoundTrip(t *testing.T) {
	t.Parallel()

	for book := range books {
		t.Run(fmt.Sprintf("codebook %d", book), func(t *testing.T) {
			t.Parallel()

			for i := range aacsyntax.Codewords(book) {
				code, bits := aacsyntax.Codeword(book, i)
				wantSize, wantEscapes := bits, 0
				if book != aacsyntax.ScalefactorBook {
					values, base, signed := aacsyntax.SpectrumShape(book)
					rest := i
					for range values {
						v := rest % base
						rest /= base
						if !signed && v != 0 {
							wantSize++
						}
						if book == 11 && v == 16 {
							wantEscapes++
						}
					}
				}
				// What follows the codeword must not matter.
				for _, tail := range []uint64{0, ^uint64(0), 0xAAAAAAAAAAAAAAAA} {
					index, size, escapes := aacsyntax.Lookup(book, uint64(code)<<(64-bits)|tail>>bits)
					assert.Equal(t, i, index)
					assert.Equal(t, wantSize, size)
					assert.Equal(t, wantEscapes, escapes)
				}
			}
		})
	}
}

// TestTableDigest pins the tables. The digest was taken after every codeword
// and band offset had been compared with other implementations (see
// "Tables" in README.md), so a change of it means that the comparison has to
// be repeated.
func TestTableDigest(t *testing.T) {
	t.Parallel()

	h := sha256.New()
	for book := range books {
		for i := range aacsyntax.Codewords(book) {
			code, bits := aacsyntax.Codeword(book, i)
			_, _ = fmt.Fprintf(h, "%d %d %d %x\n", book, i, bits, code)
		}
	}
	for rate := range 13 {
		_, _ = fmt.Fprintf(h, "long %d %v\n", rate, aacsyntax.BandOffsets(rate, false))
		_, _ = fmt.Fprintf(h, "short %d %v\n", rate, aacsyntax.BandOffsets(rate, true))
	}
	assert.Equal(t, "c6eed1198a42dae1ce72aa639e05eea7a8eeee966f5b1c71595b9e0ea87bff19", hex.EncodeToString(h.Sum(nil)))
}

func TestBandOffsets(t *testing.T) {
	t.Parallel()

	testcases := []struct {
		name   string
		short  bool
		length int
		bands  [13]int
	}{
		{name: "long", length: 1024, bands: [13]int{41, 41, 47, 49, 49, 51, 47, 47, 43, 43, 43, 40, 40}},
		{name: "short", short: true, length: 128, bands: [13]int{12, 12, 12, 14, 14, 14, 15, 15, 15, 15, 15, 15, 15}},
	}
	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			for rate, bands := range tc.bands {
				offsets := aacsyntax.BandOffsets(rate, tc.short)
				assert.Len(t, offsets, bands+1)
				assert.Zero(t, offsets[0])
				assert.Equal(t, tc.length, int(offsets[bands]))
				assert.IsIncreasing(t, offsets)
				for _, o := range offsets {
					assert.Zero(t, o%4, "a band must hold whole codewords")
				}
			}
		})
	}
}
