package meta

// ColorDescriptionKind identifies the kind of colour declaration carried by an
// image.
type ColorDescriptionKind int

const (
	// ColorDescriptionUnknown means that no recognisable colour declaration was
	// found in the image.
	ColorDescriptionUnknown ColorDescriptionKind = iota

	// ColorDescriptionICCProfile means that the image embeds an ICC profile.
	// The raw profile bytes are available through Data.ICCProfileData.
	ColorDescriptionICCProfile

	// ColorDescriptionSRGB means that the image declares conformity to the
	// standard sRGB colour space (for example, via a PNG sRGB chunk).
	ColorDescriptionSRGB

	// ColorDescriptionGamma means that the image declares a transfer function
	// via gamma only (for example, via a PNG gAMA chunk without cHRM).
	ColorDescriptionGamma

	// ColorDescriptionGammaAndChromaticities means that the image declares both
	// a gamma transfer function and CIE xy chromaticities (for example, via PNG
	// gAMA and cHRM chunks).
	ColorDescriptionGammaAndChromaticities

	// ColorDescriptionChromaticities means that the image declares CIE xy
	// chromaticities without any gamma transfer function (for example, via a
	// PNG cHRM chunk without gAMA).
	ColorDescriptionChromaticities
)

// Chromaticities holds the CIE xy chromaticities of the white point and the
// red, green, and blue primaries of an RGB colour space.
type Chromaticities struct {
	WhiteX, WhiteY float64
	RedX, RedY     float64
	GreenX, GreenY float64
	BlueX, BlueY   float64
}

// ColorDescription describes the colour space declaration selected from an
// image's metadata.
//
// A single declaration is reported rather than merging potentially conflicting
// fields: when an image carries several colour-related declarations, the
// format's specification determines which one applies, and only that
// declaration is represented here.
type ColorDescription struct {

	// Kind identifies which kind of colour declaration was selected.
	Kind ColorDescriptionKind

	// Gamma carries the transfer-function exponent declared by a PNG gAMA
	// chunk, stored as the exponent applied to linear values when encoding:
	// image sample = linear ^ Gamma, so the decoding exponent is 1/Gamma. The
	// chunk's fixed-point value is divided by 100000; for example the
	// sRGB-compatible value 45455 is reported as Gamma 0.45455 (1/2.2).
	//
	// Gamma is zero for declarations that do not carry a gamma value.
	Gamma float64

	// Chromaticities holds the CIE xy chromaticities of the white point and
	// primaries. It is only populated for the chromaticity-bearing declaration
	// kinds.
	Chromaticities Chromaticities

	// RenderingIntent carries the rendering intent byte from an sRGB
	// declaration, as defined by the PNG specification (0 for perceptual, 1 for
	// relative colorimetric, 2 for saturation, and 3 for absolute
	// colorimetric). It is zero for other kinds of declaration.
	RenderingIntent uint8
}
