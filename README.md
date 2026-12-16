# AAC Syntax

[![License: MIT](https://img.shields.io/badge/License-MIT-brightgreen?style=flat-square)](/LICENSE)
[![Go Reference](https://pkg.go.dev/badge/github.com/aethiopicuschan/aacsyntax.svg)](https://pkg.go.dev/github.com/aethiopicuschan/aacsyntax)
[![CI](https://github.com/aethiopicuschan/aacsyntax/actions/workflows/ci.yaml/badge.svg)](https://github.com/aethiopicuschan/aacsyntax/actions/workflows/ci.yaml)
[![codecov](https://codecov.io/gh/aethiopicuschan/aacsyntax/graph/badge.svg?token=ksMsstJpyR)](https://codecov.io/gh/aethiopicuschan/aacsyntax)

`aacsyntax` is a pure Go parser for the bitstream syntax of AAC-LC. It follows a frame from the first bit to the last without decoding any sound, and tells where things are:

- the syntactic elements, with their types, tags and bit ranges
- `global_gain` of every channel: its bit position, its value, and by how much it can be lowered
- `window_sequence` of every channel
- the bit ranges the CRC of an ADTS frame covers

This makes it possible to

- **change the volume without re-encoding**, by rewriting `global_gain` (one step is about 1.5 dB) and the CRC. Where the second channel of a pair keeps its `global_gain` is only known after reading all Huffman codes of the first one.
- **detect damaged frames**, such as those of a recording with lost packets, by checking that a frame can be read to its end and is as long as it says.

Rewriting frames, computing the CRC and decoding are out of scope.

## Usage

```sh
go get -u github.com/aethiopicuschan/aacsyntax
```

```go
var frame aacsyntax.Frame // Reuse it: parsing then does not allocate.

err := frame.ParseADTS(data) // Exactly one frame, with its header and CRC.
switch {
case errors.Is(err, aacsyntax.ErrUnsupported):
	// Not AAC-LC, or several blocks in a frame. Leave the stream alone.
case err != nil:
	// Damaged: ErrTruncated, ErrSyntax or ErrLength.
}

for _, c := range frame.Channels {
	e := frame.Elements[c.Element]
	fmt.Println(e.Type, e.InstanceTag, c.Index, c.GlobalGainPos, c.GlobalGain, c.MaxReduction)
}

for _, r := range frame.CRCRanges {
	// Feed r.Bits bits from bit r.Start on into the CRC (polynomial 0x8005,
	// initial value 0xFFFF), followed by r.PaddedBits-r.Bits zero bits.
}
```

`ParseRawDataBlock` does the same for a bare `raw_data_block`, and `ParseADTSHeader` reads a header only.

All positions count bits from the first bit of the slice passed in, most significant bit first. For an ADTS frame, that includes the header. `global_gain` is usually not aligned to a byte.

### Lowering the volume

- A gain must not be lowered by more than `MaxReduction`; a scale factor would leave its range otherwise, which is a decoding error.
- Lower both channels of a pair by the same number of steps. With M/S stereo, different steps would change the stereo image. With intensity stereo, the second channel follows the first one in part of the spectrum.
- If there are coupling channels (CCE), lower them as well; they are added to their targets.
- SBR data in fill elements has its own envelope, which `global_gain` does not change.

## Scope

| Category         | Details                                                                                                                       |
| ---------------- | ----------------------------------------------------------------------------------------------------------------------------- |
| Stream           | AAC-LC with 1024 samples per frame, all sampling frequencies, any channel configuration including 5.1 and dual mono (two SCE) |
| Elements         | SCE, CPE, CCE, LFE, DSE, PCE, FIL, END                                                                                        |
| Tools            | all window sequences with grouping, M/S, intensity, PNS, TNS, pulse data, escape sequences                                    |
| Skipped          | the content of fill elements (SBR and others)                                                                                 |
| `ErrUnsupported` | the Main, SSR and LTP profiles, several `raw_data_block`s in an ADTS frame                                                    |

Some limits to be aware of:

- The standard gives no range for the energies of PNS. `MaxReduction` keeps them at -100 or above, where ffmpeg starts to clip them. That is far below audibility.
- Nothing in a frame tells frames of 960 samples from those of 1024. They are not supported, but cannot be recognized as such.
- The CRC is not checked, only its ranges are reported. It protects the header and the first bits of each element, not the whole frame.
- A `program_config_element` of another profile is `ErrUnsupported` in a bare block, but `ErrSyntax` in an ADTS frame, whose header says LC. The same holds for the tools of other profiles.
- Rules across elements are not checked: whether the elements match `channel_configuration`, whether tags are unique, and the restrictions of LFE channels.
- MPEG-2 AAC has no PNS. Codebook 13 is nevertheless accepted if the header says MPEG-2.

## Tables

The Huffman codebooks and scale factor band tables are those of ISO/IEC 14496-3. Their values come from [WaxLabel](https://github.com/ColeSpringer/WaxLabel) (MIT), which extracted them from the text of the standard; see [THIRD_PARTY_LICENSES](/THIRD_PARTY_LICENSES). All 1362 codewords and 26 band tables were compared with [WaxFlow](https://github.com/ColeSpringer/WaxFlow) and [gaad](https://github.com/Comcast/gaad) and found to be identical. In addition, the tests have ffmpeg, if it is installed, decode every codeword.

## Development

```sh
go test -race ./...
go test -run '^$' -fuzz FuzzParseADTS .
go test -run '^$' -fuzz FuzzParseRawDataBlock .
go test -run '^$' -bench . .
```
