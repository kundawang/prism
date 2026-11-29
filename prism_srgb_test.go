package prism_test

import (
	"errors"
	"image"
	"image/color"
	"testing"

	"github.com/mandykoh/prism"
	"github.com/mandykoh/prism/adobergb"
	"github.com/mandykoh/prism/ciexyz"
	"github.com/mandykoh/prism/displayp3"
	"github.com/mandykoh/prism/prophotorgb"
	"github.com/mandykoh/prism/srgb"
)

// referenceConvert performs a per-pixel colour conversion using the individual
// colour space packages’ colour-object APIs. It deliberately shares no code
// with ConvertImageToSRGB, providing an independent reference to check against.
func referenceConvert(c color.NRGBA, srcColorSpace prism.ColorSpace) color.NRGBA {
	switch srcColorSpace {
	case prism.ColorSpaceSRGB:
		inCol, alpha := srgb.ColorFromNRGBA(c)
		return srgb.ColorFromXYZ(inCol.ToXYZ()).ToNRGBA(alpha)

	case prism.ColorSpaceDisplayP3:
		inCol, alpha := displayp3.ColorFromNRGBA(c)
		return srgb.ColorFromXYZ(inCol.ToXYZ()).ToNRGBA(alpha)

	case prism.ColorSpaceAdobeRGB:
		inCol, alpha := adobergb.ColorFromNRGBA(c)
		return srgb.ColorFromXYZ(inCol.ToXYZ()).ToNRGBA(alpha)

	case prism.ColorSpaceProPhotoRGB:
		inCol, alpha := prophotorgb.ColorFromNRGBA(c)
		adaptation := ciexyz.AdaptBetweenXYYWhitePoints(
			prophotorgb.StandardWhitePoint,
			srgb.StandardWhitePoint,
		)
		return srgb.ColorFromXYZ(adaptation.Apply(inCol.ToXYZ())).ToNRGBA(alpha)

	default:
		panic("unsupported colour space in reference")
	}
}

// referenceConvertNRGBA64 is the 16-bit equivalent of referenceConvert, using
// the 16-bit transfer curve decoders exposed by each colour space package.
func referenceConvertNRGBA64(c color.NRGBA64, srcColorSpace prism.ColorSpace) color.NRGBA64 {
	var linear srgb.Color

	switch srcColorSpace {
	case prism.ColorSpaceSRGB:
		linear = srgb.ColorFromXYZ(srgb.ColorFromLinear(
			srgb.From16Bit(c.R), srgb.From16Bit(c.G), srgb.From16Bit(c.B),
		).ToXYZ())

	case prism.ColorSpaceDisplayP3:
		linear = srgb.ColorFromXYZ(displayp3.ColorFromLinear(
			srgb.From16Bit(c.R), srgb.From16Bit(c.G), srgb.From16Bit(c.B),
		).ToXYZ())

	case prism.ColorSpaceAdobeRGB:
		linear = srgb.ColorFromXYZ(adobergb.ColorFromLinear(
			adobergb.From16Bit(c.R), adobergb.From16Bit(c.G), adobergb.From16Bit(c.B),
		).ToXYZ())

	case prism.ColorSpaceProPhotoRGB:
		adaptation := ciexyz.AdaptBetweenXYYWhitePoints(
			prophotorgb.StandardWhitePoint,
			srgb.StandardWhitePoint,
		)
		linear = srgb.ColorFromXYZ(adaptation.Apply(prophotorgb.ColorFromLinear(
			prophotorgb.From16Bit(c.R), prophotorgb.From16Bit(c.G), prophotorgb.From16Bit(c.B),
		).ToXYZ()))

	default:
		panic("unsupported colour space in reference")
	}

	return color.NRGBA64{
		R: srgb.To16Bit(linear.R),
		G: srgb.To16Bit(linear.G),
		B: srgb.To16Bit(linear.B),
		A: c.A,
	}
}

func nrgbaImageFrom(rect image.Rectangle, pixels []color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(rect)
	for i, c := range pixels {
		x := rect.Min.X + i%rect.Dx()
		y := rect.Min.Y + i/rect.Dx()
		img.SetNRGBA(x, y, c)
	}
	return img
}

func assertMatchesReference8(t *testing.T, src *image.NRGBA, srcColorSpace prism.ColorSpace, parallelism int) {
	t.Helper()

	out, err := prism.ConvertImageToSRGB(src, srcColorSpace, parallelism)
	if err != nil {
		t.Fatalf("ConvertImageToSRGB(%v) returned error: %v", srcColorSpace, err)
	}

	if out.Bounds() != src.Bounds() {
		t.Fatalf("Expected output bounds %v but got %v", src.Bounds(), out.Bounds())
	}

	outImg, ok := out.(*image.NRGBA)
	if !ok {
		t.Fatalf("Expected *image.NRGBA output for %T input but got %T", src, out)
	}

	for y := src.Rect.Min.Y; y < src.Rect.Max.Y; y++ {
		for x := src.Rect.Min.X; x < src.Rect.Max.X; x++ {
			expected := referenceConvert(src.NRGBAAt(x, y), srcColorSpace)
			actual := outImg.NRGBAAt(x, y)
			if actual != expected {
				t.Errorf("At (%d, %d) converting %v: expected %v but got %v",
					x, y, src.NRGBAAt(x, y), expected, actual)
			}
		}
	}
}

// fixedSample2x2 is the fixed sample image used to check conversions against
// the independent per-colour reference. Its four pixels cover the categories
// called out by the conversion requirements:
//
//   - (0, 0): a neutral grey
//   - (1, 0): the Display P3 red primary
//   - (0, 1): the Display P3 green primary
//   - (1, 1): the Display P3 blue primary, semi-transparent (alpha 128)
func fixedSample2x2() *image.NRGBA {
	return nrgbaImageFrom(image.Rect(0, 0, 2, 2), []color.NRGBA{
		{R: 128, G: 128, B: 128, A: 255}, // neutral grey
		{R: 255, G: 0, B: 0, A: 255},     // P3 red primary
		{R: 0, G: 255, B: 0, A: 255},     // P3 green primary
		{R: 0, G: 0, B: 255, A: 128},     // P3 blue primary, semi-transparent
	})
}

func TestConvertImageToSRGB_Fixed2x2Sample(t *testing.T) {
	src := fixedSample2x2()

	for _, parallelism := range []int{0, -1, 1, 2, 4, 100} {
		t.Run("parallelism="+itoa(parallelism), func(t *testing.T) {
			assertMatchesReference8(t, src, prism.ColorSpaceDisplayP3, parallelism)
		})
	}
}

func TestConvertImageToSRGB_NeutralGrey(t *testing.T) {
	// Neutral greys lie on the white point axis, so in a D65 space with the
	// sRGB curve (Display P3) they must pass through unchanged.
	src := nrgbaImageFrom(image.Rect(0, 0, 4, 1), []color.NRGBA{
		{R: 0, G: 0, B: 0, A: 255},
		{R: 64, G: 64, B: 64, A: 255},
		{R: 128, G: 128, B: 128, A: 255},
		{R: 255, G: 255, B: 255, A: 255},
	})

	out, err := prism.ConvertImageToSRGB(src, prism.ColorSpaceDisplayP3, 4)
	if err != nil {
		t.Fatal(err)
	}
	outImg := out.(*image.NRGBA)

	for x := 0; x < 4; x++ {
		expected := src.NRGBAAt(x, 0)
		if actual := outImg.NRGBAAt(x, 0); actual != expected {
			t.Errorf("Expected neutral grey %v to be preserved but got %v", expected, actual)
		}
	}

	// Pro Photo RGB uses a D50 white point, so neutral grey must shift under
	// chromatic adaptation to D65. It must remain neutral (R==G==B) and
	// brighter than the D50 input.
	ppOut, err := prism.ConvertImageToSRGB(src, prism.ColorSpaceProPhotoRGB, 4)
	if err != nil {
		t.Fatal(err)
	}
	ppImg := ppOut.(*image.NRGBA)
	middle := ppImg.NRGBAAt(2, 0)
	if !(middle.R == middle.G && middle.G == middle.B) {
		t.Errorf("Expected adapted neutral grey to remain neutral but got %v", middle)
	}
	if middle.R <= 128 {
		t.Errorf("Expected D50-to-D65 adaptation to brighten neutral grey above 128 but got %v", middle)
	}
}

func TestConvertImageToSRGB_Primaries(t *testing.T) {
	src := nrgbaImageFrom(image.Rect(0, 0, 3, 1), []color.NRGBA{
		{R: 255, G: 0, B: 0, A: 255},
		{R: 0, G: 255, B: 0, A: 255},
		{R: 0, B: 255, A: 255},
	})

	for _, srcColorSpace := range []prism.ColorSpace{
		prism.ColorSpaceSRGB,
		prism.ColorSpaceDisplayP3,
		prism.ColorSpaceAdobeRGB,
		prism.ColorSpaceProPhotoRGB,
	} {
		t.Run(srcColorSpace.String(), func(t *testing.T) {
			assertMatchesReference8(t, src, srcColorSpace, 3)
		})
	}
}

func TestConvertImageToSRGB_SemiTransparentPreservesAlpha(t *testing.T) {
	src := nrgbaImageFrom(image.Rect(0, 0, 4, 1), []color.NRGBA{
		{R: 200, G: 100, B: 50, A: 1},
		{R: 200, G: 100, B: 50, A: 64},
		{R: 200, G: 100, B: 50, A: 128},
		{R: 200, G: 100, B: 50, A: 254},
	})

	for _, srcColorSpace := range []prism.ColorSpace{
		prism.ColorSpaceSRGB,
		prism.ColorSpaceDisplayP3,
		prism.ColorSpaceAdobeRGB,
		prism.ColorSpaceProPhotoRGB,
	} {
		out, err := prism.ConvertImageToSRGB(src, srcColorSpace, 4)
		if err != nil {
			t.Fatal(err)
		}
		outImg := out.(*image.NRGBA)

		for x := 0; x < 4; x++ {
			in := src.NRGBAAt(x, 0)
			actual := outImg.NRGBAAt(x, 0)
			if actual.A != in.A {
				t.Errorf("%v: expected alpha %d to be preserved but got %d", srcColorSpace, in.A, actual.A)
			}
			if expected := referenceConvert(in, srcColorSpace); actual != expected {
				t.Errorf("%v: expected %v but got %v", srcColorSpace, expected, actual)
			}
		}
	}
}

func TestConvertImageToSRGB_DoesNotDarkenSemiTransparent(t *testing.T) {
	// Converting a fully opaque pixel and a semi-transparent pixel with the
	// same straight colour must yield the same straight colour (only alpha
	// differs). A naive linearise-then-divide implementation would darken the
	// semi-transparent pixel.
	src := nrgbaImageFrom(image.Rect(0, 0, 2, 1), []color.NRGBA{
		{R: 200, G: 100, B: 50, A: 255},
		{R: 200, G: 100, B: 50, A: 128},
	})

	out, err := prism.ConvertImageToSRGB(src, prism.ColorSpaceDisplayP3, 2)
	if err != nil {
		t.Fatal(err)
	}
	outImg := out.(*image.NRGBA)

	opaque := outImg.NRGBAAt(0, 0)
	semi := outImg.NRGBAAt(1, 0)

	if opaque.R != semi.R || opaque.G != semi.G || opaque.B != semi.B {
		t.Errorf("Expected semi-transparent colour %v to match opaque colour %v", semi, opaque)
	}
	if semi.A != 128 {
		t.Errorf("Expected alpha 128 to be preserved but got %d", semi.A)
	}
}

func TestConvertImageToSRGB_PremultipliedMatchesStraight(t *testing.T) {
	// A premultiplied RGBA pixel must convert to the same result as the
	// equivalent straight NRGBA pixel (up to premultiplication quantisation).
	for _, alpha := range []uint8{1, 16, 64, 128, 200, 254, 255} {
		for _, straight := range []uint8{0, 1, 50, 128, 200, 255} {
			premultiplied := uint8(int(straight) * int(alpha) / 255)

			rgbaImg := image.NewRGBA(image.Rect(0, 0, 1, 1))
			rgbaImg.SetRGBA(0, 0, color.RGBA{R: premultiplied, G: premultiplied, B: premultiplied, A: alpha})

			// Recover the straight value the premultiplied pixel represents,
			// matching what the converter un-premultiplies to.
			recovered := uint8((int(premultiplied)*255 + int(alpha)/2) / int(alpha))
			nrgbaImg := image.NewNRGBA(image.Rect(0, 0, 1, 1))
			nrgbaImg.SetNRGBA(0, 0, color.NRGBA{R: recovered, G: recovered, B: recovered, A: alpha})

			rgbaOut, err := prism.ConvertImageToSRGB(rgbaImg, prism.ColorSpaceSRGB, 1)
			if err != nil {
				t.Fatal(err)
			}
			nrgbaOut, err := prism.ConvertImageToSRGB(nrgbaImg, prism.ColorSpaceSRGB, 1)
			if err != nil {
				t.Fatal(err)
			}

			gotRGBA := rgbaOut.(*image.NRGBA).NRGBAAt(0, 0)
			gotNRGBA := nrgbaOut.(*image.NRGBA).NRGBAAt(0, 0)

			if gotRGBA.A != alpha {
				t.Errorf("Expected alpha %d to be preserved from RGBA input but got %d", alpha, gotRGBA.A)
			}
			if diff := absInt(int(gotRGBA.R) - int(gotNRGBA.R)); diff > 2 {
				t.Errorf("Premultiplied alpha=%d straight=%d: expected RGBA result %v to match NRGBA result %v (diff %d)",
					alpha, straight, gotRGBA, gotNRGBA, diff)
			}
		}
	}
}

func TestConvertImageToSRGB_TransparentPixels(t *testing.T) {
	t.Run("preserves colour of fully transparent straight pixels", func(t *testing.T) {
		src := nrgbaImageFrom(image.Rect(0, 0, 2, 1), []color.NRGBA{
			{R: 200, G: 100, B: 50, A: 0},
			{R: 200, G: 100, B: 50, A: 255},
		})

		out, err := prism.ConvertImageToSRGB(src, prism.ColorSpaceDisplayP3, 2)
		if err != nil {
			t.Fatal(err)
		}
		outImg := out.(*image.NRGBA)

		transparent := outImg.NRGBAAt(0, 0)
		opaque := outImg.NRGBAAt(1, 0)

		if transparent.A != 0 {
			t.Errorf("Expected transparent pixel to remain transparent but got %v", transparent)
		}
		if transparent.R != opaque.R || transparent.G != opaque.G || transparent.B != opaque.B {
			t.Errorf("Expected transparent pixel colour %v to match opaque %v", transparent, opaque)
		}
	})

	t.Run("writes fully transparent black for premultiplied zero alpha", func(t *testing.T) {
		src := image.NewRGBA(image.Rect(0, 0, 1, 1))
		src.SetRGBA(0, 0, color.RGBA{})

		out, err := prism.ConvertImageToSRGB(src, prism.ColorSpaceDisplayP3, 1)
		if err != nil {
			t.Fatal(err)
		}

		if actual := out.(*image.NRGBA).NRGBAAt(0, 0); actual != (color.NRGBA{}) {
			t.Errorf("Expected fully transparent black but got %v", actual)
		}
	})
}

func TestConvertImageToSRGB_OutOfGamutIsClipped(t *testing.T) {
	// The Display P3 red primary lies outside the sRGB gamut. Converting it
	// must produce valid, in-range 8-bit components rather than wrapping or
	// overflowing.
	src := nrgbaImageFrom(image.Rect(0, 0, 1, 1), []color.NRGBA{
		{R: 255, G: 0, B: 0, A: 255},
	})

	out, err := prism.ConvertImageToSRGB(src, prism.ColorSpaceDisplayP3, 1)
	if err != nil {
		t.Fatal(err)
	}

	actual := out.(*image.NRGBA).NRGBAAt(0, 0)
	// The out-of-gamut red is clipped to the maximum sRGB red.
	if actual != (color.NRGBA{R: 255, G: 0, B: 0, A: 255}) {
		t.Errorf("Expected out-of-gamut P3 red to clip to %v but got %v",
			color.NRGBA{R: 255, G: 0, B: 0, A: 255}, actual)
	}
}

func TestConvertImageToSRGB_NonZeroOrigin(t *testing.T) {
	rect := image.Rect(10, 20, 12, 22)

	for _, srcColorSpace := range []prism.ColorSpace{
		prism.ColorSpaceSRGB,
		prism.ColorSpaceDisplayP3,
		prism.ColorSpaceAdobeRGB,
		prism.ColorSpaceProPhotoRGB,
	} {
		t.Run(srcColorSpace.String(), func(t *testing.T) {
			src := nrgbaImageFrom(rect, []color.NRGBA{
				{R: 128, G: 128, B: 128, A: 255},
				{R: 255, G: 0, B: 0, A: 255},
				{R: 0, G: 255, B: 0, A: 128},
				{R: 0, G: 0, B: 255, A: 64},
			})

			out, err := prism.ConvertImageToSRGB(src, srcColorSpace, 2)
			if err != nil {
				t.Fatal(err)
			}
			if out.Bounds() != rect {
				t.Fatalf("Expected bounds %v but got %v", rect, out.Bounds())
			}

			outImg := out.(*image.NRGBA)
			for y := rect.Min.Y; y < rect.Max.Y; y++ {
				for x := rect.Min.X; x < rect.Max.X; x++ {
					expected := referenceConvert(src.NRGBAAt(x, y), srcColorSpace)
					if actual := outImg.NRGBAAt(x, y); actual != expected {
						t.Errorf("At (%d, %d): expected %v but got %v", x, y, expected, actual)
					}
				}
			}
		})
	}
}

func TestConvertImageToSRGB_DoesNotModifyInput(t *testing.T) {
	newSrc := func() *image.NRGBA {
		return nrgbaImageFrom(image.Rect(0, 0, 2, 2), []color.NRGBA{
			{R: 128, G: 128, B: 128, A: 255},
			{R: 255, G: 0, B: 0, A: 255},
			{R: 0, G: 255, B: 0, A: 128},
			{R: 0, G: 0, B: 255, A: 0},
		})
	}

	src := newSrc()
	original := make([]uint8, len(src.Pix))
	copy(original, src.Pix)

	for _, srcColorSpace := range []prism.ColorSpace{
		prism.ColorSpaceSRGB,
		prism.ColorSpaceDisplayP3,
		prism.ColorSpaceAdobeRGB,
		prism.ColorSpaceProPhotoRGB,
	} {
		if _, err := prism.ConvertImageToSRGB(src, srcColorSpace, 4); err != nil {
			t.Fatal(err)
		}
		for i := range original {
			if src.Pix[i] != original[i] {
				t.Fatalf("Input image was modified by %v conversion at byte %d", srcColorSpace, i)
			}
		}
	}
}

func TestConvertImageToSRGB_InvalidColorSpace(t *testing.T) {
	src := nrgbaImageFrom(image.Rect(0, 0, 1, 1), []color.NRGBA{{R: 1, G: 2, B: 3, A: 255}})

	for _, srcColorSpace := range []prism.ColorSpace{
		prism.ColorSpaceUnknown,
		prism.ColorSpace(-1),
		prism.ColorSpaceProPhotoRGB + 1,
		prism.ColorSpace(1000),
	} {
		out, err := prism.ConvertImageToSRGB(src, srcColorSpace, 1)
		if err == nil {
			t.Errorf("Expected an error for colour space %v but got none", srcColorSpace)
		}
		if !errors.Is(err, prism.ErrUnsupportedColorSpace) {
			t.Errorf("Expected error for %v to wrap ErrUnsupportedColorSpace but got %v", srcColorSpace, err)
		}
		if out != nil {
			t.Errorf("Expected nil output for invalid colour space %v but got %T", srcColorSpace, out)
		}
	}
}

func TestConvertImageToSRGB_UnsupportedImageType(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 1, 1))

	out, err := prism.ConvertImageToSRGB(src, prism.ColorSpaceSRGB, 1)
	if err == nil {
		t.Fatal("Expected an error for unsupported image type but got none")
	}
	if !errors.Is(err, prism.ErrUnsupportedImageType) {
		t.Errorf("Expected error to wrap ErrUnsupportedImageType but got %v", err)
	}
	if out != nil {
		t.Errorf("Expected nil output for unsupported image type but got %T", out)
	}
}

func TestConvertImageToSRGB_ParallelismIsEquivalent(t *testing.T) {
	// Build a larger image so multiple rows are spread across workers.
	const size = 32
	src := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			src.SetNRGBA(x, y, color.NRGBA{
				R: uint8(x * 8),
				G: uint8(y * 8),
				B: uint8((x * y * 7) & 0xFF),
				A: uint8((x*16 + y*4) & 0xFF),
			})
		}
	}

	reference, err := prism.ConvertImageToSRGB(src, prism.ColorSpaceDisplayP3, 1)
	if err != nil {
		t.Fatal(err)
	}
	referenceImg := reference.(*image.NRGBA)

	for _, parallelism := range []int{0, -1, 2, 3, 7, 64} {
		out, err := prism.ConvertImageToSRGB(src, prism.ColorSpaceDisplayP3, parallelism)
		if err != nil {
			t.Fatal(err)
		}
		outImg := out.(*image.NRGBA)

		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				if expected, actual := referenceImg.NRGBAAt(x, y), outImg.NRGBAAt(x, y); expected != actual {
					t.Fatalf("parallelism=%d: at (%d, %d) expected %v but got %v",
						parallelism, x, y, expected, actual)
				}
			}
		}
	}
}

func TestConvertImageToSRGB_SixteenBit(t *testing.T) {
	newSrc := func() *image.NRGBA64 {
		src := image.NewNRGBA64(image.Rect(0, 0, 2, 2))
		src.SetNRGBA64(0, 0, color.NRGBA64{R: 32768, G: 32768, B: 32768, A: 65535}) // neutral grey
		src.SetNRGBA64(1, 0, color.NRGBA64{R: 65535, A: 65535})                     // red primary
		src.SetNRGBA64(0, 1, color.NRGBA64{G: 65535, A: 32768})                     // green, semi-transparent
		src.SetNRGBA64(1, 1, color.NRGBA64{B: 65535, A: 0})                         // blue, transparent
		return src
	}

	for _, srcColorSpace := range []prism.ColorSpace{
		prism.ColorSpaceSRGB,
		prism.ColorSpaceDisplayP3,
		prism.ColorSpaceAdobeRGB,
		prism.ColorSpaceProPhotoRGB,
	} {
		t.Run(srcColorSpace.String(), func(t *testing.T) {
			src := newSrc()

			out, err := prism.ConvertImageToSRGB(src, srcColorSpace, 2)
			if err != nil {
				t.Fatal(err)
			}
			if out.Bounds() != src.Bounds() {
				t.Fatalf("Expected bounds %v but got %v", src.Bounds(), out.Bounds())
			}
			outImg, ok := out.(*image.NRGBA64)
			if !ok {
				t.Fatalf("Expected *image.NRGBA64 output but got %T", out)
			}

			for y := 0; y < 2; y++ {
				for x := 0; x < 2; x++ {
					expected := referenceConvertNRGBA64(src.NRGBA64At(x, y), srcColorSpace)
					if actual := outImg.NRGBA64At(x, y); actual != expected {
						t.Errorf("At (%d, %d): expected %v but got %v", x, y, expected, actual)
					}
				}
			}
		})
	}
}

func TestConvertImageToSRGB_SixteenBitPremultiplied(t *testing.T) {
	src := image.NewRGBA64(image.Rect(0, 0, 1, 1))
	// Premultiplied mid-grey at 50% alpha.
	src.SetRGBA64(0, 0, color.RGBA64{R: 32768, G: 32768, B: 32768, A: 32768})

	out, err := prism.ConvertImageToSRGB(src, prism.ColorSpaceSRGB, 1)
	if err != nil {
		t.Fatal(err)
	}
	outImg := out.(*image.NRGBA64)
	actual := outImg.NRGBA64At(0, 0)

	if actual.A != 32768 {
		t.Errorf("Expected alpha 32768 to be preserved but got %d", actual.A)
	}
	// Un-premultiplying mid-grey at 50% alpha gives a straight colour of
	// approximately 65535; converting sRGB to sRGB must keep it there.
	if absInt(int(actual.R)-65535) > 2 {
		t.Errorf("Expected un-premultiplied ~65535 but got %d", actual.R)
	}
}

// TestConvertImageToSRGB_AllSpacesExhaustive checks a large systematic sweep
// of input colours against the independent per-colour reference for every
// supported source colour space.
func TestConvertImageToSRGB_AllSpacesExhaustive(t *testing.T) {
	const size = 64
	src := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			src.SetNRGBA(x, y, color.NRGBA{
				R: uint8(x * 4),
				G: uint8(y * 4),
				B: uint8((x*13 + y*29) & 0xFF),
				A: uint8((x*x + y*7) & 0xFF),
			})
		}
	}

	for _, srcColorSpace := range []prism.ColorSpace{
		prism.ColorSpaceSRGB,
		prism.ColorSpaceDisplayP3,
		prism.ColorSpaceAdobeRGB,
		prism.ColorSpaceProPhotoRGB,
	} {
		t.Run(srcColorSpace.String(), func(t *testing.T) {
			assertMatchesReference8(t, src, srcColorSpace, 4)
		})
	}
}

func TestConvertImageToSRGB_AllGreysAreNeutralInD65Spaces(t *testing.T) {
	for v := 0; v < 256; v++ {
		src := nrgbaImageFrom(image.Rect(0, 0, 1, 1), []color.NRGBA{
			{R: uint8(v), G: uint8(v), B: uint8(v), A: 255},
		})

		for _, srcColorSpace := range []prism.ColorSpace{
			prism.ColorSpaceSRGB,
			prism.ColorSpaceDisplayP3,
			prism.ColorSpaceAdobeRGB,
		} {
			out, err := prism.ConvertImageToSRGB(src, srcColorSpace, 1)
			if err != nil {
				t.Fatal(err)
			}
			actual := out.(*image.NRGBA).NRGBAAt(0, 0)
			if !(actual.R == actual.G && actual.G == actual.B) {
				t.Errorf("%v: grey %d became non-neutral %v", srcColorSpace, v, actual)
			}
			if actual.A != 255 {
				t.Errorf("%v: alpha changed to %d", srcColorSpace, actual.A)
			}
		}
	}
}

func TestColorSpaceString(t *testing.T) {
	cases := map[prism.ColorSpace]string{
		prism.ColorSpaceUnknown:     "ColorSpace(0)",
		prism.ColorSpaceSRGB:        "sRGB",
		prism.ColorSpaceDisplayP3:   "Display P3",
		prism.ColorSpaceAdobeRGB:    "Adobe RGB (1998)",
		prism.ColorSpaceProPhotoRGB: "Pro Photo RGB",
	}
	for cs, expected := range cases {
		if actual := cs.String(); actual != expected {
			t.Errorf("Expected %q for %v but got %q", expected, cs, actual)
		}
	}
}

// TestConvertImageToSRGB_ExistingConversionsUnaffected verifies that pre-existing
// ConvertImageTo* behaviour is unchanged by the addition of ConvertImageToSRGB.
func TestConvertImageToSRGB_ExistingConversionsUnaffected(t *testing.T) {
	nrgba := nrgbaImageFrom(image.Rect(0, 0, 1, 1), []color.NRGBA{{R: 1, G: 2, B: 3, A: 4}})
	rgba := image.NewRGBA(image.Rect(0, 0, 1, 1))
	rgba64 := image.NewRGBA64(image.Rect(0, 0, 1, 1))

	if got := prism.ConvertImageToNRGBA(nrgba, 1); got != nrgba {
		t.Errorf("Expected ConvertImageToNRGBA to return NRGBA input unchanged")
	}
	if got := prism.ConvertImageToRGBA(rgba, 1); got != rgba {
		t.Errorf("Expected ConvertImageToRGBA to return RGBA input unchanged")
	}
	if got := prism.ConvertImageToRGBA64(rgba64, 1); got != rgba64 {
		t.Errorf("Expected ConvertImageToRGBA64 to return RGBA64 input unchanged")
	}

	if got := prism.ConvertImageToRGBA(nrgba, 1); got.Bounds() != nrgba.Bounds() {
		t.Errorf("Expected ConvertImageToRGBA to preserve bounds")
	}
	if got := prism.ConvertImageToNRGBA(rgba, 1); got.NRGBAAt(0, 0) != (color.NRGBA{}) {
		t.Errorf("Expected ConvertImageToNRGBA to preserve zero pixel values")
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	negative := v < 0
	if negative {
		v = -v
	}
	var digits [20]byte
	i := len(digits)
	for v > 0 {
		i--
		digits[i] = byte('0' + v%10)
		v /= 10
	}
	if negative {
		i--
		digits[i] = '-'
	}
	return string(digits[i:])
}
