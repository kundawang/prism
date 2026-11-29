package prism

import (
	"errors"
	"fmt"
	"image"
	"math"
	"sync"

	"github.com/mandykoh/go-parallel"
	"github.com/mandykoh/prism/ciexyy"
	"github.com/mandykoh/prism/ciexyz"
	"github.com/mandykoh/prism/linear"
	"github.com/mandykoh/prism/linear/lut"
)

// ColorSpace identifies the colour space that encoded colour values in an
// image belong to. It is used by ConvertImageToSRGB to select the transfer
// curve, RGB primaries, and white point needed to interpret those values.
//
// The zero value is ColorSpaceUnknown so that failing to name a source colour
// space is reported as an error rather than being silently interpreted as
// sRGB.
type ColorSpace int

const (
	// ColorSpaceUnknown does not identify a colour space and is the zero value
	// of ColorSpace. It is not accepted by ConvertImageToSRGB.
	ColorSpaceUnknown ColorSpace = iota

	// ColorSpaceSRGB identifies the sRGB colour space (IEC 61966-2-1), which
	// uses the sRGB transfer curve and a D65 white point.
	ColorSpaceSRGB

	// ColorSpaceDisplayP3 identifies the Display P3 colour space, which uses
	// the sRGB transfer curve, wider RGB primaries, and a D65 white point.
	ColorSpaceDisplayP3

	// ColorSpaceAdobeRGB identifies Adobe RGB (1998), which uses a pure gamma
	// transfer curve and a D65 white point.
	ColorSpaceAdobeRGB

	// ColorSpaceProPhotoRGB identifies Pro Photo RGB, which uses a pure gamma
	// transfer curve with a linear toe and a D50 white point.
	ColorSpaceProPhotoRGB
)

// String returns a human-readable name for this colour space.
func (cs ColorSpace) String() string {
	switch cs {
	case ColorSpaceSRGB:
		return "sRGB"
	case ColorSpaceDisplayP3:
		return "Display P3"
	case ColorSpaceAdobeRGB:
		return "Adobe RGB (1998)"
	case ColorSpaceProPhotoRGB:
		return "Pro Photo RGB"
	default:
		return fmt.Sprintf("ColorSpace(%d)", int(cs))
	}
}

// valid reports whether this colour space is one that ConvertImageToSRGB can
// convert from.
func (cs ColorSpace) valid() bool {
	return cs >= ColorSpaceSRGB && cs <= ColorSpaceProPhotoRGB
}

var (
	// ErrUnsupportedColorSpace is returned (wrapped) by ConvertImageToSRGB when
	// the source colour space is not one it can convert from. It can be tested
	// for with errors.Is.
	ErrUnsupportedColorSpace = errors.New("unsupported source colour space")

	// ErrUnsupportedImageType is returned (wrapped) by ConvertImageToSRGB when
	// the source image is not an 8-bit or 16-bit RGBA/NRGBA image. It can be
	// tested for with errors.Is.
	ErrUnsupportedImageType = errors.New("unsupported source image type")
)

// A mat3 is an RGB colour matrix stored as rows of coefficients. Applying it to
// a column vector yields the transformed colour.
type mat3 [3][3]float32

func (m mat3) apply(r, g, b float32) (float32, float32, float32) {
	return r*m[0][0] + g*m[0][1] + b*m[0][2],
		r*m[1][0] + g*m[1][1] + b*m[1][2],
		r*m[2][0] + g*m[2][1] + b*m[2][2]
}

// A colorSpaceTransform holds everything needed to interpret encoded values in
// a particular source colour space and convert them to linear sRGB values.
type colorSpaceTransform struct {
	// toXYZ converts linear source RGB values to CIE XYZ relative to the
	// source white point.
	toXYZ mat3

	// adaptation adapts CIE XYZ from the source white point to the sRGB D65
	// white point. It is nil when the source already uses D65.
	adaptation *ciexyz.ChromaticAdaptation

	// decode converts a normalised encoded component to a normalised linear
	// component according to the source transfer curve.
	decode func(float32) float32

	// decode8 is a look-up table for dereferencing 8-bit encoded components.
	decode8 [256]float32

	// decode16Once and decode16 back the look-up table for dereferencing
	// 16-bit encoded components. The table is built lazily because it is
	// relatively large and most images are 8-bit.
	decode16Once sync.Once
	decode16     []float32
}

func (t *colorSpaceTransform) ensureDecode16() {
	t.decode16Once.Do(func() {
		table := lut.Build16BitToLinear(t.decode)
		t.decode16 = table[:]
	})
}

// sRGB transfer curve, matching the definitions used by the srgb package.
func srgbDecode(v float32) float32 {
	if v <= 0.0031308*12.92 {
		return v / 12.92
	}
	return float32(math.Pow((float64(v)+0.055)/1.055, 2.4))
}

func srgbEncode(v float32) float32 {
	if v <= 0.0031308 {
		return v * 12.92
	}
	return float32(1.055*math.Pow(float64(v), 1/2.4) - 0.055)
}

// Adobe RGB (1998) transfer curve, matching the adobergb package.
func adobeRGBDecode(v float32) float32 {
	return float32(math.Pow(float64(v), 563.0/256))
}

const proPhotoConstantE = 1.0 / 512.0

// Pro Photo RGB transfer curve, matching the prophotorgb package.
func proPhotoRGBDecode(v float32) float32 {
	if v < proPhotoConstantE*16 {
		return v / 16
	}
	return float32(math.Pow(float64(v), 1.8))
}

var (
	// srgbWhitePoint is the reference white point of the destination sRGB
	// colour space.
	srgbWhitePoint = ciexyy.D65

	// srgbFromXYZ converts CIE XYZ relative to D65 to linear sRGB.
	srgbFromXYZ mat3

	// srgbEncode8 is a look-up table for encoding linear sRGB values as 8-bit
	// components. It matches srgb.To8Bit.
	srgbEncode8 [512]uint8

	// srgbEncode16Once and srgbEncode16 back the look-up table for encoding
	// linear sRGB values as 16-bit components. The table matches srgb.To16Bit.
	srgbEncode16Once sync.Once
	srgbEncode16     []uint16

	// transforms holds the conversion parameters for each supported source
	// colour space, indexed by ColorSpace.
	transforms [ColorSpaceProPhotoRGB + 1]*colorSpaceTransform

	// sRGB uses the same primaries as the srgb package.
	srgbPrimariesRed   = ciexyy.Color{X: 0.64, Y: 0.33, YY: 1}
	srgbPrimariesGreen = ciexyy.Color{X: 0.3, Y: 0.6, YY: 1}
	srgbPrimariesBlue  = ciexyy.Color{X: 0.15, Y: 0.06, YY: 1}
)

func init() {
	encodeLUT := lut.BuildLinearTo8Bit(srgbEncode)
	srgbEncode8 = encodeLUT

	srgbFromXYZ = matrixFromPrimaries(
		srgbPrimariesRed,
		srgbPrimariesGreen,
		srgbPrimariesBlue,
		srgbWhitePoint,
		true,
	)

	transforms[ColorSpaceSRGB] = newColorSpaceTransform(
		srgbPrimariesRed,
		srgbPrimariesGreen,
		srgbPrimariesBlue,
		srgbWhitePoint,
		srgbDecode,
	)

	// Display P3 shares sRGB’s transfer curve but has wider primaries.
	transforms[ColorSpaceDisplayP3] = newColorSpaceTransform(
		ciexyy.Color{X: 0.68, Y: 0.32, YY: 1},
		ciexyy.Color{X: 0.265, Y: 0.69, YY: 1},
		ciexyy.Color{X: 0.15, Y: 0.06, YY: 1},
		ciexyy.D65,
		srgbDecode,
	)

	transforms[ColorSpaceAdobeRGB] = newColorSpaceTransform(
		ciexyy.Color{X: 0.64, Y: 0.33, YY: 1},
		ciexyy.Color{X: 0.21, Y: 0.71, YY: 1},
		ciexyy.Color{X: 0.15, Y: 0.06, YY: 1},
		ciexyy.D65,
		adobeRGBDecode,
	)

	transforms[ColorSpaceProPhotoRGB] = newColorSpaceTransform(
		ciexyy.Color{X: 0.734699, Y: 0.265301, YY: 1},
		ciexyy.Color{X: 0.159597, Y: 0.840403, YY: 1},
		ciexyy.Color{X: 0.036598, Y: 0.000105, YY: 1},
		ciexyy.D50,
		proPhotoRGBDecode,
	)
}

// matrixFromPrimaries generates the matrix converting between a linear RGB
// space with the specified primaries and white point and CIE XYZ. When inverse
// is true, the returned matrix converts from CIE XYZ to linear RGB.
func matrixFromPrimaries(r, g, b, whitePoint ciexyy.Color, inverse bool) mat3 {
	var m = ciexyz.TransformToXYZForXYYPrimaries(r, g, b, whitePoint)
	if inverse {
		m = ciexyz.TransformFromXYZForXYYPrimaries(r, g, b, whitePoint)
	}

	return mat3{
		{float32(m[0][0]), float32(m[1][0]), float32(m[2][0])},
		{float32(m[0][1]), float32(m[1][1]), float32(m[2][1])},
		{float32(m[0][2]), float32(m[1][2]), float32(m[2][2])},
	}
}

func newColorSpaceTransform(r, g, b, whitePoint ciexyy.Color, decode func(float32) float32) *colorSpaceTransform {
	t := &colorSpaceTransform{
		toXYZ:  matrixFromPrimaries(r, g, b, whitePoint, false),
		decode: decode,
	}
	t.decode8 = lut.Build8BitToLinear(decode)

	// Only spaces whose white point differs from sRGB need chromatic
	// adaptation. Applying an identity adaptation would introduce pointless
	// floating point error.
	if whitePoint != srgbWhitePoint {
		adaptation := ciexyz.AdaptBetweenXYYWhitePoints(whitePoint, srgbWhitePoint)
		t.adaptation = &adaptation
	}

	return t
}

// ensureSRGBEncode16LUT builds the shared look-up table used to encode linear
// sRGB values as 16-bit components.
func ensureSRGBEncode16LUT() {
	srgbEncode16Once.Do(func() {
		table := lut.BuildLinearTo16Bit(srgbEncode)
		srgbEncode16 = table[:]
	})
}

// toSRGBLinear converts normalised linear source RGB values to normalised
// linear sRGB values, including chromatic adaptation when the source and
// destination white points differ.
func (t *colorSpaceTransform) toSRGBLinear(r, g, b float32) (float32, float32, float32) {
	x, y, z := t.toXYZ.apply(r, g, b)

	if t.adaptation != nil {
		adapted := t.adaptation.Apply(ciexyz.Color{X: x, Y: y, Z: z})
		x, y, z = adapted.X, adapted.Y, adapted.Z
	}

	return srgbFromXYZ.apply(x, y, z)
}

func (t *colorSpaceTransform) encode8(r, g, b float32) (uint8, uint8, uint8) {
	sr, sg, sb := t.toSRGBLinear(r, g, b)
	return srgbEncode8[linear.NormalisedTo9Bit(sr)],
		srgbEncode8[linear.NormalisedTo9Bit(sg)],
		srgbEncode8[linear.NormalisedTo9Bit(sb)]
}

func (t *colorSpaceTransform) encode16(r, g, b float32) (uint16, uint16, uint16) {
	ensureSRGBEncode16LUT()
	sr, sg, sb := t.toSRGBLinear(r, g, b)
	return srgbEncode16[linear.NormalisedTo16Bit(sr)],
		srgbEncode16[linear.NormalisedTo16Bit(sg)],
		srgbEncode16[linear.NormalisedTo16Bit(sb)]
}

// clampUnit clamps a normalised value to the range 0.0–1.0.
func clampUnit(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// ConvertImageToSRGB converts an image encoded in a known source colour space
// to sRGB, returning a new image with the same bounds as src.
//
// srcColorSpace explicitly identifies the colour space of the values in src;
// there is no reliable way to infer it from an image.Image, so it must be
// supplied. The colour space’s own transfer curve, RGB primaries, and white
// point are used, with chromatic adaptation applied when the white point
// differs from sRGB’s D65 (as it does for Pro Photo RGB).
//
// The following source image types are supported:
//
//   - image.NRGBA and image.RGBA (8-bit), producing an *image.NRGBA
//   - image.NRGBA64 and image.RGBA64 (16-bit), producing an *image.NRGBA64
//
// The result always contains non-premultiplied (straight) colour values and
// preserves each pixel’s alpha channel exactly. Premultiplied RGBA/RGBA64
// inputs are un-premultiplied in encoded space before their transfer curve is
// decoded; this avoids the darkening that results from linearising
// premultiplied values and dividing by alpha afterwards.
//
// Fully transparent pixels: for the non-premultiplied formats the colour
// components are still meaningful and are converted like any other pixel. For
// the premultiplied formats a zero alpha implies zero colour, which is written
// as fully transparent black.
//
// Source colours that fall outside the sRGB gamut are clipped to the nearest
// representable sRGB value on a per-component basis.
//
// src is never modified. Any other image type is rejected with an error
// wrapping ErrUnsupportedImageType, and an unrecognised source colour space is
// rejected with an error wrapping ErrUnsupportedColorSpace.
//
// parallelism specifies the degree of parallel processing; a value of 4
// indicates that processing may be spread across up to four threads. Values
// less than 1 are treated as 1.
func ConvertImageToSRGB(src image.Image, srcColorSpace ColorSpace, parallelism int) (image.Image, error) {
	if !srcColorSpace.valid() {
		return nil, fmt.Errorf("%w: %v", ErrUnsupportedColorSpace, srcColorSpace)
	}

	t := transforms[srcColorSpace]

	if parallelism < 1 {
		parallelism = 1
	}

	switch img := src.(type) {

	case *image.NRGBA:
		return convertNRGBAToSRGB(img, t, parallelism), nil

	case *image.RGBA:
		return convertRGBAToSRGB(img, t, parallelism), nil

	case *image.NRGBA64:
		// The 16-bit source decode table is needed for every pixel here, so
		// build it once before spreading work across workers.
		t.ensureDecode16()
		return convertNRGBA64ToSRGB(img, t, parallelism), nil

	case *image.RGBA64:
		return convertRGBA64ToSRGB(img, t, parallelism), nil

	default:
		return nil, fmt.Errorf("%w: %T", ErrUnsupportedImageType, src)
	}
}

// clampParallelism limits the number of workers to the number of rows so that
// small images do not spawn pointless goroutines.
func clampParallelism(parallelism, rows int) int {
	if parallelism > rows {
		return rows
	}
	return parallelism
}

func convertNRGBAToSRGB(src *image.NRGBA, t *colorSpaceTransform, parallelism int) *image.NRGBA {
	dst := image.NewNRGBA(src.Rect)
	bounds := src.Rect
	workers := clampParallelism(parallelism, bounds.Dy())

	parallel.RunWorkers(workers, func(workerNum, workerCount int) {
		for y := bounds.Min.Y + workerNum; y < bounds.Max.Y; y += workerCount {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				srcOffset := src.PixOffset(x, y)
				dstOffset := dst.PixOffset(x, y)

				a := src.Pix[srcOffset+3]

				r, g, b := t.encode8(
					t.decode8[src.Pix[srcOffset]],
					t.decode8[src.Pix[srcOffset+1]],
					t.decode8[src.Pix[srcOffset+2]],
				)

				dst.Pix[dstOffset] = r
				dst.Pix[dstOffset+1] = g
				dst.Pix[dstOffset+2] = b
				dst.Pix[dstOffset+3] = a
			}
		}
	})

	return dst
}

func convertRGBAToSRGB(src *image.RGBA, t *colorSpaceTransform, parallelism int) *image.NRGBA {
	dst := image.NewNRGBA(src.Rect)
	bounds := src.Rect
	workers := clampParallelism(parallelism, bounds.Dy())

	parallel.RunWorkers(workers, func(workerNum, workerCount int) {
		for y := bounds.Min.Y + workerNum; y < bounds.Max.Y; y += workerCount {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				srcOffset := src.PixOffset(x, y)
				dstOffset := dst.PixOffset(x, y)

				a := src.Pix[srcOffset+3]
				if a == 0 {
					dst.Pix[dstOffset] = 0
					dst.Pix[dstOffset+1] = 0
					dst.Pix[dstOffset+2] = 0
					dst.Pix[dstOffset+3] = 0
					continue
				}

				// Values in image.RGBA are encoded and premultiplied, so
				// recover the straight encoded colour before decoding the
				// transfer curve. Dividing after decoding would darken
				// semi-transparent colours.
				alpha := float32(a)
				r := t.decode(clampUnit(float32(src.Pix[srcOffset]) / alpha))
				g := t.decode(clampUnit(float32(src.Pix[srcOffset+1]) / alpha))
				b := t.decode(clampUnit(float32(src.Pix[srcOffset+2]) / alpha))

				er, eg, eb := t.encode8(r, g, b)

				dst.Pix[dstOffset] = er
				dst.Pix[dstOffset+1] = eg
				dst.Pix[dstOffset+2] = eb
				dst.Pix[dstOffset+3] = a
			}
		}
	})

	return dst
}

func convertNRGBA64ToSRGB(src *image.NRGBA64, t *colorSpaceTransform, parallelism int) *image.NRGBA64 {
	dst := image.NewNRGBA64(src.Rect)
	bounds := src.Rect
	workers := clampParallelism(parallelism, bounds.Dy())

	parallel.RunWorkers(workers, func(workerNum, workerCount int) {
		for y := bounds.Min.Y + workerNum; y < bounds.Max.Y; y += workerCount {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				srcOffset := src.PixOffset(x, y)
				dstOffset := dst.PixOffset(x, y)

				a := uint16(src.Pix[srcOffset+6])<<8 | uint16(src.Pix[srcOffset+7])

				r := t.decode16[uint16(src.Pix[srcOffset])<<8|uint16(src.Pix[srcOffset+1])]
				g := t.decode16[uint16(src.Pix[srcOffset+2])<<8|uint16(src.Pix[srcOffset+3])]
				b := t.decode16[uint16(src.Pix[srcOffset+4])<<8|uint16(src.Pix[srcOffset+5])]

				er, eg, eb := t.encode16(r, g, b)

				dst.Pix[dstOffset] = uint8(er >> 8)
				dst.Pix[dstOffset+1] = uint8(er)
				dst.Pix[dstOffset+2] = uint8(eg >> 8)
				dst.Pix[dstOffset+3] = uint8(eg)
				dst.Pix[dstOffset+4] = uint8(eb >> 8)
				dst.Pix[dstOffset+5] = uint8(eb)
				dst.Pix[dstOffset+6] = uint8(a >> 8)
				dst.Pix[dstOffset+7] = uint8(a)
			}
		}
	})

	return dst
}

func convertRGBA64ToSRGB(src *image.RGBA64, t *colorSpaceTransform, parallelism int) *image.NRGBA64 {
	t.ensureDecode16()

	dst := image.NewNRGBA64(src.Rect)
	bounds := src.Rect
	workers := clampParallelism(parallelism, bounds.Dy())

	parallel.RunWorkers(workers, func(workerNum, workerCount int) {
		for y := bounds.Min.Y + workerNum; y < bounds.Max.Y; y += workerCount {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				srcOffset := src.PixOffset(x, y)
				dstOffset := dst.PixOffset(x, y)

				a := uint16(src.Pix[srcOffset+6])<<8 | uint16(src.Pix[srcOffset+7])
				if a == 0 {
					for i := 0; i < 8; i++ {
						dst.Pix[dstOffset+i] = 0
					}
					continue
				}

				// As for 8-bit RGBA, un-premultiply in encoded space before
				// applying the source transfer curve.
				alpha := float32(a)
				r := t.decode(clampUnit(float32(uint16(src.Pix[srcOffset])<<8|uint16(src.Pix[srcOffset+1])) / alpha))
				g := t.decode(clampUnit(float32(uint16(src.Pix[srcOffset+2])<<8|uint16(src.Pix[srcOffset+3])) / alpha))
				b := t.decode(clampUnit(float32(uint16(src.Pix[srcOffset+4])<<8|uint16(src.Pix[srcOffset+5])) / alpha))

				er, eg, eb := t.encode16(r, g, b)

				dst.Pix[dstOffset] = uint8(er >> 8)
				dst.Pix[dstOffset+1] = uint8(er)
				dst.Pix[dstOffset+2] = uint8(eg >> 8)
				dst.Pix[dstOffset+3] = uint8(eg)
				dst.Pix[dstOffset+4] = uint8(eb >> 8)
				dst.Pix[dstOffset+5] = uint8(eb)
				dst.Pix[dstOffset+6] = uint8(a >> 8)
				dst.Pix[dstOffset+7] = uint8(a)
			}
		}
	})

	return dst
}
