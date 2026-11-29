package icc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/mandykoh/prism/ciexyz"
	"github.com/mandykoh/prism/matrix"
)

// RGBColor represents an RGB colour value encoded in the colour space of an
// ICC profile. Each component is nominally in the range 0.0–1.0, where 0.0 is
// the darkest representable value and 1.0 is the brightest.
type RGBColor struct {
	R float32
	G float32
	B float32
}

// RGBColorSpace provides colour conversion for an ICC profile that describes
// an RGB colour space using the matrix/TRC model.
//
// Conversions use the profile connection space (PCS) as the intermediate
// representation. The PCS XYZ values produced and consumed by this type are
// media-relative values relative to the ICC D50 white point (see WhitePoint).
// Callers needing to express colours relative to a different white point can
// apply a chromatic adaptation to the XYZ values (see
// ciexyz.AdaptBetweenXYZWhitePoints).
//
// Only the ICC matrix/TRC model is supported. Profiles that rely on a LUT-based
// transform (for example those containing 'A2B0' but no matrix/TRC tags) are
// rejected. When both models are present, the matrix/TRC tags take precedence.
// The supported tag types are:
//
//   - 'XYZ ' colourant tags ('rXYZ', 'gXYZ', 'bXYZ')
//   - 'curv' tone response curves: identity (zero samples), a single gamma
//     value, or a table of monotonic samples
//   - 'para' parametric curves of function types 0–4
type RGBColorSpace struct {
	toXYZ   matrix.Matrix3
	fromXYZ matrix.Matrix3

	redCurve   colorCurve
	greenCurve colorCurve
	blueCurve  colorCurve
}

// WhitePoint returns the white point of the profile connection space, which is
// the ICC D50 illuminant.
func (s *RGBColorSpace) WhitePoint() ciexyz.Color {
	return ciexyz.D50
}

// EncodedToXYZ converts an encoded RGB colour to a CIE XYZ colour in the
// profile connection space.
//
// Encoded components outside the range 0.0–1.0 are clipped to the encoding
// range before conversion. An error is returned if any component is not
// finite.
func (s *RGBColorSpace) EncodedToXYZ(c RGBColor) (ciexyz.Color, error) {
	if !isFinite(float64(c.R)) || !isFinite(float64(c.G)) || !isFinite(float64(c.B)) {
		return ciexyz.Color{}, errors.New("RGB colour has a non-finite component")
	}

	v := s.toXYZ.MulV(matrix.Vector3{
		s.redCurve.transform(clamp01(float64(c.R))),
		s.greenCurve.transform(clamp01(float64(c.G))),
		s.blueCurve.transform(clamp01(float64(c.B))),
	})

	return ciexyz.Color{
		X: float32(v[0]),
		Y: float32(v[1]),
		Z: float32(v[2]),
	}, nil
}

// XYZToEncoded converts a CIE XYZ colour in the profile connection space to an
// encoded RGB colour.
//
// Linear RGB components outside the range 0.0–1.0—which occurs for colours
// outside the gamut of the RGB colour space—are clipped to the encoding range
// before applying the inverse tone response curves. An error is returned if
// any component of c is not finite.
func (s *RGBColorSpace) XYZToEncoded(c ciexyz.Color) (RGBColor, error) {
	if !isFinite(float64(c.X)) || !isFinite(float64(c.Y)) || !isFinite(float64(c.Z)) {
		return RGBColor{}, errors.New("XYZ colour has a non-finite component")
	}

	v := s.fromXYZ.MulV(c.ToV())

	return RGBColor{
		R: float32(s.redCurve.inverse(clamp01(v[0]))),
		G: float32(s.greenCurve.inverse(clamp01(v[1]))),
		B: float32(s.blueCurve.inverse(clamp01(v[2]))),
	}, nil
}

// RGBColorSpace returns a colour converter for this profile.
//
// This entry point deliberately supports only RGB profiles that use the
// matrix/TRC model: the data colour space must be RGB, the profile connection
// space must be XYZ, and the 'rXYZ', 'gXYZ', 'bXYZ', 'rTRC', 'gTRC', and 'bTRC'
// tags must all be present and valid. Missing or corrupt tags, unsupported
// curve types, non-monotonic sampled curves, and profiles that only provide a
// LUT-based transform all result in an error. When both a LUT-based transform
// and valid matrix/TRC tags are present, the matrix/TRC tags are used.
func (p *Profile) RGBColorSpace() (*RGBColorSpace, error) {
	if p == nil {
		return nil, errors.New("ICC profile is nil")
	}

	if p.Header.DataColorSpace != ColorSpaceRGB {
		return nil, fmt.Errorf("ICC profile data colour space %s is not RGB", p.Header.DataColorSpace)
	}

	if p.Header.ProfileConnectionSpace != ColorSpaceXYZ {
		return nil, fmt.Errorf("ICC profile connection space %s is not XYZ", p.Header.ProfileConnectionSpace)
	}

	requiredTags := []Signature{
		redColorantTagSignature,
		greenColorantTagSignature,
		blueColorantTagSignature,
		redTRCTagSignature,
		greenTRCTagSignature,
		blueTRCTagSignature,
	}

	allPresent := true
	for _, tag := range requiredTags {
		if !p.TagTable.contains(tag) {
			allPresent = false
			break
		}
	}

	if !allPresent {
		if p.hasLUTBasedTransform() {
			return nil, errors.New("ICC profile uses a LUT-based colour transform, which is not supported (only matrix/TRC RGB profiles are supported)")
		}

		for _, tag := range requiredTags {
			if !p.TagTable.contains(tag) {
				return nil, fmt.Errorf("ICC profile is missing required %s tag", tag)
			}
		}
	}

	red, err := p.readColorant(redColorantTagSignature)
	if err != nil {
		return nil, err
	}

	green, err := p.readColorant(greenColorantTagSignature)
	if err != nil {
		return nil, err
	}

	blue, err := p.readColorant(blueColorantTagSignature)
	if err != nil {
		return nil, err
	}

	redCurve, err := p.readCurve(redTRCTagSignature)
	if err != nil {
		return nil, err
	}

	greenCurve, err := p.readCurve(greenTRCTagSignature)
	if err != nil {
		return nil, err
	}

	blueCurve, err := p.readCurve(blueTRCTagSignature)
	if err != nil {
		return nil, err
	}

	toXYZ := matrix.Matrix3{red, green, blue}

	det := toXYZ[0][0]*(toXYZ[1][1]*toXYZ[2][2]-toXYZ[2][1]*toXYZ[1][2]) -
		toXYZ[1][0]*(toXYZ[0][1]*toXYZ[2][2]-toXYZ[2][1]*toXYZ[0][2]) +
		toXYZ[2][0]*(toXYZ[0][1]*toXYZ[1][2]-toXYZ[1][1]*toXYZ[0][2])

	if !isFinite(det) || math.Abs(det) < 1e-12 {
		return nil, errors.New("ICC profile colourant matrix is not invertible")
	}

	fromXYZ := toXYZ.Inverse()
	for _, column := range fromXYZ {
		for _, component := range column {
			if !isFinite(component) {
				return nil, errors.New("ICC profile colourant matrix is not invertible")
			}
		}
	}

	return &RGBColorSpace{
		toXYZ:      toXYZ,
		fromXYZ:    fromXYZ,
		redCurve:   redCurve,
		greenCurve: greenCurve,
		blueCurve:  blueCurve,
	}, nil
}

func (p *Profile) hasLUTBasedTransform() bool {
	lutTags := []Signature{
		AToB0TagSignature,
		AToB1TagSignature,
		AToB2TagSignature,
		BToA0TagSignature,
		BToA1TagSignature,
		BToA2TagSignature,
		multiProcessAToBTagSignature,
		multiProcessBToATagSignature,
	}

	for _, tag := range lutTags {
		if p.TagTable.contains(tag) {
			return true
		}
	}

	return false
}

func (p *Profile) readColorant(tag Signature) (matrix.Vector3, error) {
	data, ok := p.TagTable.get(tag)
	if !ok {
		return matrix.Vector3{}, fmt.Errorf("ICC profile is missing required %s tag", tag)
	}

	const colorantSize = 20 // type signature + reserved + 3 × s15Fixed16Number

	if len(data) < colorantSize {
		return matrix.Vector3{}, fmt.Errorf("%s tag is truncated", tag)
	}

	if tagType := Signature(binary.BigEndian.Uint32(data[0:4])); tagType != xyzTypeSignature {
		return matrix.Vector3{}, fmt.Errorf("%s tag has unsupported type %s", tag, tagType)
	}

	result := matrix.Vector3{
		readS15Fixed16(data[8:]),
		readS15Fixed16(data[12:]),
		readS15Fixed16(data[16:]),
	}

	for _, component := range result {
		if !isFinite(component) {
			return matrix.Vector3{}, fmt.Errorf("%s tag has a non-finite component", tag)
		}
	}

	return result, nil
}

func (p *Profile) readCurve(tag Signature) (colorCurve, error) {
	data, ok := p.TagTable.get(tag)
	if !ok {
		return nil, fmt.Errorf("ICC profile is missing required %s tag", tag)
	}

	return parseColorCurve(data, tag)
}
