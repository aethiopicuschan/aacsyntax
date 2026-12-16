package aacsyntax_test

import (
	"errors"
	"fmt"

	"github.com/aethiopicuschan/aacsyntax"
)

// silentStereo is an ADTS frame with a silent channel pair and a CRC.
var silentStereo = []byte{0xFF, 0xF8, 0x4C, 0x80, 0x01, 0xFF, 0xFC, 0x1C, 0x5C, 0x21, 0x10, 0x03, 0x20, 0x5A, 0x1C}

func ExampleFrame_ParseADTS() {
	var frame aacsyntax.Frame // Reuse it for the next frames.
	err := frame.ParseADTS(silentStereo)
	switch {
	case errors.Is(err, aacsyntax.ErrUnsupported):
		fmt.Println("leave the stream alone:", err)
		return
	case err != nil:
		fmt.Println("damaged frame:", err)
		return
	}
	for _, c := range frame.Channels {
		e := frame.Elements[c.Element]
		fmt.Printf("%v %d, channel %d: global_gain %d at bit %d, can be lowered by %d\n",
			e.Type, e.InstanceTag, c.Index, c.GlobalGain, c.GlobalGainPos, c.MaxReduction)
	}
	for _, r := range frame.CRCRanges {
		fmt.Printf("CRC: %d bits from bit %d, padded to %d\n", r.Bits, r.Start, r.PaddedBits)
	}
	// Output:
	// CPE 0, channel 0: global_gain 100 at bit 93, can be lowered by 100
	// CPE 0, channel 1: global_gain 90 at bit 104, can be lowered by 90
	// CRC: 56 bits from bit 0, padded to 56
	// CRC: 40 bits from bit 75, padded to 192
	// CRC: 11 bits from bit 104, padded to 128
}
