package icc

import "fmt"

type Signature uint32

const (
	ProfileFileSignature           Signature = 0x61637370 // 'acsp'
	DescSignature                  Signature = 0x64657363 // 'desc'
	MultiLocalisedUnicodeSignature Signature = 0x6D6C7563 // 'mluc'
)

// Tag type signatures.
const (
	xyzTypeSignature             Signature = 0x58595A20 // 'XYZ '
	curveTypeSignature           Signature = 0x63757276 // 'curv'
	parametricCurveTypeSignature Signature = 0x70617261 // 'para'
)

// Matrix/TRC tag signatures.
const (
	redColorantTagSignature   Signature = 0x7258595A // 'rXYZ'
	greenColorantTagSignature Signature = 0x6758595A // 'gXYZ'
	blueColorantTagSignature  Signature = 0x6258595A // 'bXYZ'
	redTRCTagSignature        Signature = 0x72545243 // 'rTRC'
	greenTRCTagSignature      Signature = 0x67545243 // 'gTRC'
	blueTRCTagSignature       Signature = 0x62545243 // 'bTRC'
)

// LUT-based tag signatures. These are used only to identify profiles that
// cannot be interpreted using the matrix/TRC model.
const (
	AToB0TagSignature            Signature = 0x41324230 // 'A2B0'
	AToB1TagSignature            Signature = 0x41324231 // 'A2B1'
	AToB2TagSignature            Signature = 0x41324232 // 'A2B2'
	BToA0TagSignature            Signature = 0x42324130 // 'B2A0'
	BToA1TagSignature            Signature = 0x42324131 // 'B2A1'
	BToA2TagSignature            Signature = 0x42324132 // 'B2A2'
	multiProcessAToBTagSignature Signature = 0x6D414220 // 'mAB '
	multiProcessBToATagSignature Signature = 0x6D424120 // 'mBA '
)

func (s Signature) String() string {
	v := [4]byte{
		maskNull(byte((s >> 24) & 0xff)),
		maskNull(byte((s >> 16) & 0xff)),
		maskNull(byte((s >> 8) & 0xff)),
		maskNull(byte(s & 0xff)),
	}

	return fmt.Sprintf("'%c%c%c%c'", v[0], v[1], v[2], v[3])
}

func maskNull(b byte) byte {
	if b == 0 {
		return ' '
	}
	return b
}
