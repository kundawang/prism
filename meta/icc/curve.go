package icc

import (
	"encoding/binary"
	"fmt"
	"math"
)

// colorCurve represents a one-dimensional tone response curve from an ICC
// profile. transform maps an encoded value in the range 0.0–1.0 to a decoded
// (linear) value, and inverse performs the reverse mapping.
//
// Both directions assume their input has already been clamped to 0.0–1.0.
type colorCurve interface {
	transform(x float64) float64
	inverse(y float64) float64
}

// identityCurve represents an identity tone response curve.
type identityCurve struct{}

func (identityCurve) transform(x float64) float64 { return x }
func (identityCurve) inverse(y float64) float64   { return y }

// gammaCurve represents a curve of the form y = x^gamma.
type gammaCurve struct {
	gamma        float64
	inverseGamma float64
}

func newGammaCurve(gamma float64, tag Signature) (colorCurve, error) {
	if !isFinite(gamma) || gamma <= 0 {
		return nil, fmt.Errorf("%s tag has invalid gamma value %v", tag, gamma)
	}

	if gamma == 1 {
		return identityCurve{}, nil
	}

	return &gammaCurve{
		gamma:        gamma,
		inverseGamma: 1 / gamma,
	}, nil
}

func (c *gammaCurve) transform(x float64) float64 {
	return math.Pow(x, c.gamma)
}

func (c *gammaCurve) inverse(y float64) float64 {
	return math.Pow(y, c.inverseGamma)
}

// sampledCurve represents a curve stored as uniformly spaced samples in the
// range 0.0–1.0. Values between samples are interpolated linearly.
type sampledCurve struct {
	samples []float64
}

func newSampledCurve(samples []float64, tag Signature) (colorCurve, error) {
	if len(samples) < 2 {
		return nil, fmt.Errorf("%s tag has too few curve samples", tag)
	}

	for i, sample := range samples {
		if !isFinite(sample) {
			return nil, fmt.Errorf("%s tag has non-finite curve sample at index %d", tag, i)
		}
		if i > 0 && sample < samples[i-1] {
			return nil, fmt.Errorf("%s tag curve is not monotonic (sample %d is less than sample %d)", tag, i, i-1)
		}
	}

	return &sampledCurve{samples: samples}, nil
}

func (c *sampledCurve) transform(x float64) float64 {
	n := len(c.samples)
	if n == 0 {
		return x
	}

	position := x * float64(n-1)
	index := int(math.Floor(position))

	if index < 0 {
		return c.samples[0]
	}
	if index >= n-1 {
		return c.samples[n-1]
	}

	fraction := position - float64(index)
	return c.samples[index] + (c.samples[index+1]-c.samples[index])*fraction
}

func (c *sampledCurve) inverse(y float64) float64 {
	n := len(c.samples)
	if n == 0 {
		return y
	}
	if n == 1 {
		return 0
	}

	if y <= c.samples[0] {
		return 0
	}
	if y >= c.samples[n-1] {
		return 1
	}

	// Find the first sample not less than y.
	lo, hi := 0, n-1
	for lo < hi {
		mid := (lo + hi) / 2
		if c.samples[mid] < y {
			lo = mid + 1
		} else {
			hi = mid
		}
	}

	index := lo
	y0 := c.samples[index-1]
	y1 := c.samples[index]
	if y1 == y0 {
		// The curve is flat here; use the start of the flat segment.
		return float64(index-1) / float64(n-1)
	}

	fraction := (y - y0) / (y1 - y0)
	return (float64(index-1) + fraction) / float64(n-1)
}

// parametricCurve represents one of the ICC parametric curve functions
// (function types 0–4 from the ICC specification).
type parametricCurve struct {
	functionType uint16
	gamma        float64
	inverseGamma float64
	a, b, c, d   float64
	e, f         float64

	// split is the encoded value at which the two pieces of function types 1
	// and 2 meet.
	split float64

	// threshold is the decoded value at which the two pieces of function types
	// 3 and 4 meet.
	threshold float64
}

func newParametricCurve(functionType uint16, params []float64, tag Signature) (colorCurve, error) {
	gamma := params[0]
	if !isFinite(gamma) || gamma <= 0 {
		return nil, fmt.Errorf("%s tag has invalid gamma value %v", tag, gamma)
	}

	if functionType == 0 {
		return newGammaCurve(gamma, tag)
	}

	a := params[1]
	if !isFinite(a) || a <= 0 {
		return nil, fmt.Errorf("%s tag has invalid parametric curve parameter a=%v", tag, a)
	}

	c := &parametricCurve{
		functionType: functionType,
		gamma:        gamma,
		inverseGamma: 1 / gamma,
		a:            a,
		b:            params[2],
	}
	c.split = -c.b / c.a

	switch functionType {
	case 1:
		// y = (a*x + b)^g for x >= -b/a, else 0.

	case 2:
		// y = (a*x + b)^g + c for x >= -b/a, else c.
		c.c = params[3]

	case 3:
		// y = (a*x + b)^g for x >= d, else c*x.
		c.c = params[3]
		c.d = params[4]
		if !isFinite(c.c) || c.c <= 0 {
			return nil, fmt.Errorf("%s tag has invalid parametric curve parameter c=%v", tag, c.c)
		}
		c.threshold = math.Pow(c.a*c.d+c.b, c.gamma)

	case 4:
		// y = (a*x + b)^g + e for x >= d, else c*x + f.
		c.c = params[3]
		c.d = params[4]
		c.e = params[5]
		c.f = params[6]
		if !isFinite(c.c) || c.c <= 0 {
			return nil, fmt.Errorf("%s tag has invalid parametric curve parameter c=%v", tag, c.c)
		}
		c.threshold = math.Pow(c.a*c.d+c.b, c.gamma) + c.e

	default:
		return nil, fmt.Errorf("%s tag has unsupported parametric curve function type %d", tag, functionType)
	}

	if !isFinite(c.threshold) {
		return nil, fmt.Errorf("%s tag has a non-finite parametric curve threshold", tag)
	}

	return c, nil
}

// powNonNegative is math.Pow, but treats a negative base as zero. Negative
// bases can arise from floating point rounding at the boundary between the two
// pieces of a parametric curve.
func powNonNegative(base, exponent float64) float64 {
	if base < 0 {
		return 0
	}
	return math.Pow(base, exponent)
}

func (c *parametricCurve) transform(x float64) float64 {
	switch c.functionType {
	case 1:
		if x < c.split {
			return 0
		}
		return powNonNegative(c.a*x+c.b, c.gamma)

	case 2:
		if x < c.split {
			return c.c
		}
		return powNonNegative(c.a*x+c.b, c.gamma) + c.c

	case 3:
		if x < c.d {
			return c.c * x
		}
		return powNonNegative(c.a*x+c.b, c.gamma)

	case 4:
		if x < c.d {
			return c.c*x + c.f
		}
		return powNonNegative(c.a*x+c.b, c.gamma) + c.e

	default:
		return x
	}
}

func (c *parametricCurve) inverse(y float64) float64 {
	switch c.functionType {
	case 1:
		if y <= 0 {
			return clamp01(c.split)
		}
		return clamp01((math.Pow(y, c.inverseGamma) - c.b) / c.a)

	case 2:
		if y <= c.c {
			return 0
		}
		return clamp01((math.Pow(y-c.c, c.inverseGamma) - c.b) / c.a)

	case 3:
		if y < c.threshold {
			return clamp01(y / c.c)
		}
		return clamp01((math.Pow(y, c.inverseGamma) - c.b) / c.a)

	case 4:
		if y < c.threshold {
			return clamp01((y - c.f) / c.c)
		}
		return clamp01((math.Pow(y-c.e, c.inverseGamma) - c.b) / c.a)

	default:
		return y
	}
}

// parseColorCurve parses the tag data for a one-dimensional tone response
// curve.
func parseColorCurve(data []byte, tag Signature) (colorCurve, error) {
	if len(data) < 4 {
		return nil, fmt.Errorf("%s tag is truncated", tag)
	}

	switch tagType := Signature(binary.BigEndian.Uint32(data[0:4])); tagType {
	case curveTypeSignature:
		return parseCurveTag(data, tag)

	case parametricCurveTypeSignature:
		return parseParametricCurveTag(data, tag)

	default:
		return nil, fmt.Errorf("%s tag has unsupported curve type %s", tag, tagType)
	}
}

// parseCurveTag parses a 'curv' tag.
func parseCurveTag(data []byte, tag Signature) (colorCurve, error) {
	const headerSize = 12
	if len(data) < headerSize {
		return nil, fmt.Errorf("%s tag is truncated", tag)
	}

	sampleCount := binary.BigEndian.Uint32(data[8:12])

	switch sampleCount {
	case 0:
		// An empty curve is the identity curve.
		return identityCurve{}, nil

	case 1:
		const gammaSize = 2
		if len(data) < headerSize+gammaSize {
			return nil, fmt.Errorf("%s tag is truncated", tag)
		}
		gamma := float64(binary.BigEndian.Uint16(data[12:14])) / 256
		return newGammaCurve(gamma, tag)

	default:
		requiredSize := uint64(headerSize) + 2*uint64(sampleCount)
		if uint64(len(data)) < requiredSize {
			return nil, fmt.Errorf("%s tag is truncated", tag)
		}

		samples := make([]float64, sampleCount)
		for i := range samples {
			sample := binary.BigEndian.Uint16(data[headerSize+2*i : headerSize+2*i+2])
			samples[i] = float64(sample) / 65535
		}
		return newSampledCurve(samples, tag)
	}
}

// parseParametricCurveTag parses a 'para' tag.
func parseParametricCurveTag(data []byte, tag Signature) (colorCurve, error) {
	const headerSize = 12
	if len(data) < headerSize {
		return nil, fmt.Errorf("%s tag is truncated", tag)
	}

	functionType := binary.BigEndian.Uint16(data[8:10])

	var parameterCount int
	switch functionType {
	case 0:
		parameterCount = 1
	case 1:
		parameterCount = 3
	case 2:
		parameterCount = 4
	case 3:
		parameterCount = 5
	case 4:
		parameterCount = 7
	default:
		return nil, fmt.Errorf("%s tag has unsupported parametric curve function type %d", tag, functionType)
	}

	requiredSize := headerSize + 4*parameterCount
	if len(data) < requiredSize {
		return nil, fmt.Errorf("%s tag is truncated", tag)
	}

	params := make([]float64, parameterCount)
	for i := range params {
		params[i] = readS15Fixed16(data[headerSize+4*i:])
	}

	return newParametricCurve(functionType, params, tag)
}
