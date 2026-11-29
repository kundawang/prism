package icc

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path"
	"testing"

	"github.com/mandykoh/prism/ciexyz"
)

// loadProfileForTest reads a profile from the test-profiles directory.
func loadProfileForTest(fileName string) (*Profile, error) {
	profileFile, err := os.Open(path.Join("../../test-profiles", fileName))
	if err != nil {
		return nil, fmt.Errorf("error opening '%s': %w", fileName, err)
	}
	defer profileFile.Close()

	return NewProfileReader(bufio.NewReader(profileFile)).ReadProfile()
}

// testProfileTags builds the raw bytes of a minimal ICC profile containing the
// specified tags. The profile has an RGB data colour space and XYZ profile
// connection space.
func testProfileTags(tags map[Signature][]byte) []byte {
	buf := &bytes.Buffer{}

	// Header
	_ = binary.Write(buf, binary.BigEndian, uint32(0))           // Profile size (unused by reader)
	_, _ = buf.Write([]byte{'t', 'e', 's', 't'})                 // Preferred CMM
	_, _ = buf.Write([]byte{4, 0, 0, 0})                         // Version
	_, _ = buf.Write([]byte{'m', 'n', 't', 'r'})                 // Device class
	_, _ = buf.Write([]byte{'R', 'G', 'B', ' '})                 // Data colour space
	_, _ = buf.Write([]byte{'X', 'Y', 'Z', ' '})                 // Profile connection space
	_, _ = buf.Write(make([]byte, 12))                           // Creation date/time
	_, _ = buf.Write([]byte{'a', 'c', 's', 'p'})                 // Profile signature
	_, _ = buf.Write([]byte{'t', 'e', 's', 't'})                 // Primary platform
	_, _ = buf.Write(make([]byte, 4))                            // Profile flags
	_, _ = buf.Write(make([]byte, 4))                            // Device manufacturer
	_, _ = buf.Write(make([]byte, 4))                            // Device model
	_, _ = buf.Write(make([]byte, 8))                            // Device attributes
	_, _ = buf.Write(make([]byte, 4))                            // Rendering intent
	_, _ = buf.Write([]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}) // PCS illuminant
	_, _ = buf.Write(make([]byte, 4))                            // Profile creator
	_, _ = buf.Write(make([]byte, 16))                           // Profile ID
	_, _ = buf.Write(make([]byte, 28))                           // Reserved

	// Tag table
	signatures := make([]Signature, 0, len(tags))
	for sig := range tags {
		signatures = append(signatures, sig)
	}

	_ = binary.Write(buf, binary.BigEndian, uint32(len(signatures)))

	offset := 128 + 4 + len(signatures)*12
	type entry struct {
		sig    Signature
		offset uint32
		size   uint32
	}
	entries := make([]entry, 0, len(signatures))
	for _, sig := range signatures {
		size := len(tags[sig])
		entries = append(entries, entry{sig: sig, offset: uint32(offset), size: uint32(size)})
		offset += size
	}

	for _, e := range entries {
		_ = binary.Write(buf, binary.BigEndian, uint32(e.sig))
		_ = binary.Write(buf, binary.BigEndian, e.offset)
		_ = binary.Write(buf, binary.BigEndian, e.size)
	}

	for _, e := range entries {
		_, _ = buf.Write(tags[e.sig])
	}

	return buf.Bytes()
}

func testXYZTag(x, y, z float64) []byte {
	buf := &bytes.Buffer{}
	_, _ = buf.Write([]byte{'X', 'Y', 'Z', ' '})
	_, _ = buf.Write(make([]byte, 4)) // Reserved
	for _, v := range []float64{x, y, z} {
		_ = binary.Write(buf, binary.BigEndian, int32(math.Round(v*65536)))
	}
	return buf.Bytes()
}

func testIdentityCurveTag() []byte {
	buf := &bytes.Buffer{}
	_, _ = buf.Write([]byte{'c', 'u', 'r', 'v'})
	_, _ = buf.Write(make([]byte, 4)) // Reserved
	_ = binary.Write(buf, binary.BigEndian, uint32(0))
	return buf.Bytes()
}

func testGammaCurveTag(gamma float64) []byte {
	buf := &bytes.Buffer{}
	_, _ = buf.Write([]byte{'c', 'u', 'r', 'v'})
	_, _ = buf.Write(make([]byte, 4)) // Reserved
	_ = binary.Write(buf, binary.BigEndian, uint32(1))
	_ = binary.Write(buf, binary.BigEndian, uint16(math.Round(gamma*256)))
	return buf.Bytes()
}

func testSampledCurveTag(samples []float64) []byte {
	buf := &bytes.Buffer{}
	_, _ = buf.Write([]byte{'c', 'u', 'r', 'v'})
	_, _ = buf.Write(make([]byte, 4)) // Reserved
	_ = binary.Write(buf, binary.BigEndian, uint32(len(samples)))
	for _, s := range samples {
		_ = binary.Write(buf, binary.BigEndian, uint16(math.Round(s*65535)))
	}
	return buf.Bytes()
}

func testParametricCurveTag(functionType uint16, params []float64) []byte {
	buf := &bytes.Buffer{}
	_, _ = buf.Write([]byte{'p', 'a', 'r', 'a'})
	_, _ = buf.Write(make([]byte, 4)) // Reserved
	_ = binary.Write(buf, binary.BigEndian, functionType)
	_ = binary.Write(buf, binary.BigEndian, uint16(0)) // Reserved
	for _, p := range params {
		_ = binary.Write(buf, binary.BigEndian, int32(math.Round(p*65536)))
	}
	return buf.Bytes()
}

// sRGBColorants are the colourant matrix columns of sRGB relative to D65,
// adapted to the ICC D50 connection space using the same values used elsewhere
// in prism.
var testSRGBColorants = [3][3]float64{
	{0.4360747, 0.2225045, 0.0139322},
	{0.3850649, 0.7168786, 0.0971045},
	{0.1430804, 0.0606169, 0.7141733},
}

func testSRGBMatrixProfile() *Profile {
	tags := map[Signature][]byte{
		redColorantTagSignature:   testXYZTag(testSRGBColorants[0][0], testSRGBColorants[0][1], testSRGBColorants[0][2]),
		greenColorantTagSignature: testXYZTag(testSRGBColorants[1][0], testSRGBColorants[1][1], testSRGBColorants[1][2]),
		blueColorantTagSignature:  testXYZTag(testSRGBColorants[2][0], testSRGBColorants[2][1], testSRGBColorants[2][2]),
		redTRCTagSignature:        testIdentityCurveTag(),
		greenTRCTagSignature:      testIdentityCurveTag(),
		blueTRCTagSignature:       testIdentityCurveTag(),
	}

	profile, err := NewProfileReader(bytes.NewReader(testProfileTags(tags))).ReadProfile()
	if err != nil {
		panic(err)
	}
	return profile
}

func assertColorClose(t *testing.T, actual, expected ciexyz.Color, tolerance float64, context string) {
	t.Helper()
	if math.Abs(float64(expected.X)-float64(actual.X)) > tolerance ||
		math.Abs(float64(expected.Y)-float64(actual.Y)) > tolerance ||
		math.Abs(float64(expected.Z)-float64(actual.Z)) > tolerance {

		t.Errorf("%s: expected %+v but got %+v", context, expected, actual)
	}
}

func assertRGBClose(t *testing.T, actual, expected RGBColor, tolerance float64, context string) {
	t.Helper()
	if math.Abs(float64(expected.R)-float64(actual.R)) > tolerance ||
		math.Abs(float64(expected.G)-float64(actual.G)) > tolerance ||
		math.Abs(float64(expected.B)-float64(actual.B)) > tolerance {

		t.Errorf("%s: expected %+v but got %+v", context, expected, actual)
	}
}

func TestRGBColorSpace(t *testing.T) {
	t.Run("EncodedToXYZ()", func(t *testing.T) {

		t.Run("converts red, green, blue, black, and white with identity curves", func(t *testing.T) {
			cs, err := testSRGBMatrixProfile().RGBColorSpace()
			if err != nil {
				t.Fatalf("Expected success but got error: %v", err)
			}

			cases := []struct {
				Input    RGBColor
				Expected ciexyz.Color
			}{
				{Input: RGBColor{0, 0, 0}, Expected: ciexyz.Color{X: 0, Y: 0, Z: 0}},
				{Input: RGBColor{1, 0, 0}, Expected: ciexyz.Color{X: 0.4361, Y: 0.2225, Z: 0.0139}},
				{Input: RGBColor{0, 1, 0}, Expected: ciexyz.Color{X: 0.3851, Y: 0.7169, Z: 0.0971}},
				{Input: RGBColor{0, 0, 1}, Expected: ciexyz.Color{X: 0.1431, Y: 0.0606, Z: 0.7142}},
				{Input: RGBColor{1, 1, 1}, Expected: ciexyz.Color{X: 0.9642, Y: 1.0, Z: 0.8252}},
			}

			for _, c := range cases {
				actual, err := cs.EncodedToXYZ(c.Input)
				if err != nil {
					t.Errorf("Expected success converting %+v but got error: %v", c.Input, err)
					continue
				}
				assertColorClose(t, actual, c.Expected, 0.001, "converting "+rgbString(c.Input))
			}
		})

		t.Run("applies per-channel tone response curves", func(t *testing.T) {
			tags := map[Signature][]byte{
				redColorantTagSignature:   testXYZTag(0.5, 0.0, 0.0),
				greenColorantTagSignature: testXYZTag(0.0, 0.5, 0.0),
				blueColorantTagSignature:  testXYZTag(0.0, 0.0, 0.5),
				redTRCTagSignature:        testGammaCurveTag(2.0),
				greenTRCTagSignature:      testGammaCurveTag(2.0),
				blueTRCTagSignature:       testGammaCurveTag(2.0),
			}

			profile, err := NewProfileReader(bytes.NewReader(testProfileTags(tags))).ReadProfile()
			if err != nil {
				t.Fatalf("Error reading profile: %v", err)
			}

			cs, err := profile.RGBColorSpace()
			if err != nil {
				t.Fatalf("Expected success but got error: %v", err)
			}

			// 0.5^2 = 0.25, so an encoded mid grey maps to 0.25 × 0.5 XYZ.
			actual, err := cs.EncodedToXYZ(RGBColor{0.5, 0.5, 0.5})
			if err != nil {
				t.Fatalf("Expected success but got error: %v", err)
			}
			assertColorClose(t, actual, ciexyz.Color{X: 0.125, Y: 0.125, Z: 0.125}, 0.0001, "converting mid grey")

			// White is unaffected by a gamma curve.
			actual, err = cs.EncodedToXYZ(RGBColor{1, 1, 1})
			if err != nil {
				t.Fatalf("Expected success but got error: %v", err)
			}
			assertColorClose(t, actual, ciexyz.Color{X: 0.5, Y: 0.5, Z: 0.5}, 0.0001, "converting white")
		})

		t.Run("clips encoded values outside 0.0–1.0", func(t *testing.T) {
			cs, err := testSRGBMatrixProfile().RGBColorSpace()
			if err != nil {
				t.Fatalf("Expected success but got error: %v", err)
			}

			below, err := cs.EncodedToXYZ(RGBColor{-0.5, 0, 0})
			if err != nil {
				t.Fatalf("Expected success but got error: %v", err)
			}
			above, err := cs.EncodedToXYZ(RGBColor{2, 0, 0})
			if err != nil {
				t.Fatalf("Expected success but got error: %v", err)
			}

			black, _ := cs.EncodedToXYZ(RGBColor{0, 0, 0})
			red, _ := cs.EncodedToXYZ(RGBColor{1, 0, 0})

			assertColorClose(t, below, black, 1e-6, "clipping below range")
			assertColorClose(t, above, red, 1e-6, "clipping above range")
		})

		t.Run("returns an error for non-finite input", func(t *testing.T) {
			cs, err := testSRGBMatrixProfile().RGBColorSpace()
			if err != nil {
				t.Fatalf("Expected success but got error: %v", err)
			}

			for _, c := range []RGBColor{
				{float32(math.NaN()), 0, 0},
				{0, float32(math.Inf(1)), 0},
				{0, 0, float32(math.Inf(-1))},
			} {
				if _, err := cs.EncodedToXYZ(c); err == nil {
					t.Errorf("Expected an error converting %+v but succeeded", c)
				}
			}
		})
	})

	t.Run("XYZToEncoded()", func(t *testing.T) {

		t.Run("round-trips encoded colours", func(t *testing.T) {
			cs, err := testSRGBMatrixProfile().RGBColorSpace()
			if err != nil {
				t.Fatalf("Expected success but got error: %v", err)
			}

			inputs := []RGBColor{
				{0, 0, 0},
				{1, 1, 1},
				{1, 0.5, 0.25},
				{0.2, 0.4, 0.6},
			}

			for _, input := range inputs {
				xyz, err := cs.EncodedToXYZ(input)
				if err != nil {
					t.Fatalf("Error converting %+v to XYZ: %v", input, err)
				}

				actual, err := cs.XYZToEncoded(xyz)
				if err != nil {
					t.Fatalf("Error converting %+v back to RGB: %v", xyz, err)
				}

				assertRGBClose(t, actual, input, 0.0005, "round-tripping "+rgbString(input))
			}
		})

		t.Run("round-trips colours through tone response curves", func(t *testing.T) {
			tags := map[Signature][]byte{
				redColorantTagSignature:   testXYZTag(testSRGBColorants[0][0], testSRGBColorants[0][1], testSRGBColorants[0][2]),
				greenColorantTagSignature: testXYZTag(testSRGBColorants[1][0], testSRGBColorants[1][1], testSRGBColorants[1][2]),
				blueColorantTagSignature:  testXYZTag(testSRGBColorants[2][0], testSRGBColorants[2][1], testSRGBColorants[2][2]),
				redTRCTagSignature:        testParametricCurveTag(3, []float64{2.4, 1 / 1.055, 0.055 / 1.055, 1 / 12.92, 0.0031308 * 12.92}),
				greenTRCTagSignature:      testParametricCurveTag(3, []float64{2.4, 1 / 1.055, 0.055 / 1.055, 1 / 12.92, 0.0031308 * 12.92}),
				blueTRCTagSignature:       testParametricCurveTag(3, []float64{2.4, 1 / 1.055, 0.055 / 1.055, 1 / 12.92, 0.0031308 * 12.92}),
			}

			profile, err := NewProfileReader(bytes.NewReader(testProfileTags(tags))).ReadProfile()
			if err != nil {
				t.Fatalf("Error reading profile: %v", err)
			}

			cs, err := profile.RGBColorSpace()
			if err != nil {
				t.Fatalf("Expected success but got error: %v", err)
			}

			for _, input := range []RGBColor{{0, 0, 0}, {1, 1, 1}, {0.75, 0.25, 0.5}, {0.01, 0.5, 0.99}} {
				xyz, err := cs.EncodedToXYZ(input)
				if err != nil {
					t.Fatalf("Error converting %+v to XYZ: %v", input, err)
				}

				actual, err := cs.XYZToEncoded(xyz)
				if err != nil {
					t.Fatalf("Error converting %+v back to RGB: %v", xyz, err)
				}

				assertRGBClose(t, actual, input, 0.001, "round-tripping "+rgbString(input))
			}
		})

		t.Run("clips out-of-gamut colours to the encoding range", func(t *testing.T) {
			cs, err := testSRGBMatrixProfile().RGBColorSpace()
			if err != nil {
				t.Fatalf("Expected success but got error: %v", err)
			}

			// A strongly green XYZ colour is outside the sRGB gamut and produces
			// a negative red component.
			actual, err := cs.XYZToEncoded(ciexyz.Color{X: 0, Y: 1, Z: 0})
			if err != nil {
				t.Fatalf("Expected success but got error: %v", err)
			}

			if actual.R != 0 || actual.B != 0 {
				t.Errorf("Expected out-of-gamut components to be clipped to 0 but got %+v", actual)
			}
			if actual.G < 0 || actual.G > 1 {
				t.Errorf("Expected gamut-mapped components within 0–1 but got %+v", actual)
			}
		})

		t.Run("returns an error for non-finite input", func(t *testing.T) {
			cs, err := testSRGBMatrixProfile().RGBColorSpace()
			if err != nil {
				t.Fatalf("Expected success but got error: %v", err)
			}

			for _, c := range []ciexyz.Color{
				{X: float32(math.NaN()), Y: 0, Z: 0},
				{X: 0, Y: float32(math.Inf(1)), Z: 0},
				{X: 0, Y: 0, Z: float32(math.Inf(-1))},
			} {
				if _, err := cs.XYZToEncoded(c); err == nil {
					t.Errorf("Expected an error converting %+v but succeeded", c)
				}
			}
		})
	})

	t.Run("WhitePoint()", func(t *testing.T) {
		cs, err := testSRGBMatrixProfile().RGBColorSpace()
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}

		assertColorClose(t, cs.WhitePoint(), ciexyz.D50, 1e-6, "white point")
	})

	t.Run("profile with a known matrix produces red and white XYZ", func(t *testing.T) {
		cs, err := testSRGBMatrixProfile().RGBColorSpace()
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}

		red, err := cs.EncodedToXYZ(RGBColor{1, 0, 0})
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}
		assertColorClose(t, red, ciexyz.Color{X: 0.4361, Y: 0.2225, Z: 0.0139}, 0.001, "red")

		white, err := cs.EncodedToXYZ(RGBColor{1, 1, 1})
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}
		assertColorClose(t, white, ciexyz.Color{X: 0.9642, Y: 1.0, Z: 0.8252}, 0.001, "white")
	})
}

func rgbString(c RGBColor) string {
	return fmt.Sprintf("RGB(%v, %v, %v)", c.R, c.G, c.B)
}

func TestRGBColorSpaceErrors(t *testing.T) {
	validTags := func() map[Signature][]byte {
		return map[Signature][]byte{
			redColorantTagSignature:   testXYZTag(testSRGBColorants[0][0], testSRGBColorants[0][1], testSRGBColorants[0][2]),
			greenColorantTagSignature: testXYZTag(testSRGBColorants[1][0], testSRGBColorants[1][1], testSRGBColorants[1][2]),
			blueColorantTagSignature:  testXYZTag(testSRGBColorants[2][0], testSRGBColorants[2][1], testSRGBColorants[2][2]),
			redTRCTagSignature:        testIdentityCurveTag(),
			greenTRCTagSignature:      testIdentityCurveTag(),
			blueTRCTagSignature:       testIdentityCurveTag(),
		}
	}

	buildProfile := func(t *testing.T, tags map[Signature][]byte) *Profile {
		t.Helper()
		profile, err := NewProfileReader(bytes.NewReader(testProfileTags(tags))).ReadProfile()
		if err != nil {
			t.Fatalf("Error reading profile: %v", err)
		}
		return profile
	}

	expectError := func(t *testing.T, profile *Profile, context string) {
		t.Helper()
		if _, err := profile.RGBColorSpace(); err == nil {
			t.Errorf("%s: expected an error but succeeded", context)
		}
	}

	t.Run("rejects profiles with a non-RGB data colour space", func(t *testing.T) {
		tags := validTags()
		tags[redColorantTagSignature] = testXYZTag(0.4361, 0.2225, 0.0139)
		data := testProfileTags(tags)

		// Overwrite the data colour space field with 'GRAY'.
		copy(data[16:20], []byte{'G', 'R', 'A', 'Y'})

		profile, err := NewProfileReader(bytes.NewReader(data)).ReadProfile()
		if err != nil {
			t.Fatalf("Error reading profile: %v", err)
		}

		expectError(t, profile, "non-RGB data colour space")
	})

	t.Run("rejects profiles with a non-XYZ connection space", func(t *testing.T) {
		data := testProfileTags(validTags())

		// Overwrite the connection space field with 'Lab '.
		copy(data[20:24], []byte{'L', 'a', 'b', ' '})

		profile, err := NewProfileReader(bytes.NewReader(data)).ReadProfile()
		if err != nil {
			t.Fatalf("Error reading profile: %v", err)
		}

		expectError(t, profile, "non-XYZ connection space")
	})

	t.Run("rejects profiles with missing tags", func(t *testing.T) {
		for _, missing := range []Signature{
			redColorantTagSignature,
			greenColorantTagSignature,
			blueColorantTagSignature,
			redTRCTagSignature,
			greenTRCTagSignature,
			blueTRCTagSignature,
		} {
			tags := validTags()
			delete(tags, missing)
			expectError(t, buildProfile(t, tags), "missing "+missing.String())
		}
	})

	t.Run("rejects profiles with corrupt colourant tags", func(t *testing.T) {
		t.Run("truncated", func(t *testing.T) {
			tags := validTags()
			tags[redColorantTagSignature] = testXYZTag(0.4361, 0.2225, 0.0139)[:12]
			expectError(t, buildProfile(t, tags), "truncated colourant")
		})

		t.Run("wrong type signature", func(t *testing.T) {
			tags := validTags()
			bad := testXYZTag(0.4361, 0.2225, 0.0139)
			copy(bad[0:4], []byte{'b', 'a', 'd', ' '})
			tags[redColorantTagSignature] = bad
			expectError(t, buildProfile(t, tags), "wrong colourant type")
		})

		t.Run("singular matrix", func(t *testing.T) {
			tags := validTags()
			zero := testXYZTag(0, 0, 0)
			tags[redColorantTagSignature] = zero
			tags[greenColorantTagSignature] = zero
			tags[blueColorantTagSignature] = zero
			expectError(t, buildProfile(t, tags), "singular matrix")
		})
	})

	t.Run("rejects profiles with corrupt curve tags", func(t *testing.T) {
		t.Run("truncated", func(t *testing.T) {
			tags := validTags()
			tags[redTRCTagSignature] = []byte{'c', 'u', 'r', 'v'}
			expectError(t, buildProfile(t, tags), "truncated curve")
		})

		t.Run("unsupported curve type", func(t *testing.T) {
			tags := validTags()
			bad := testIdentityCurveTag()
			copy(bad[0:4], []byte{'z', 'z', 'z', 'z'})
			tags[redTRCTagSignature] = bad
			expectError(t, buildProfile(t, tags), "unsupported curve type")
		})

		t.Run("truncated curve table", func(t *testing.T) {
			tags := validTags()
			bad := testSampledCurveTag([]float64{0, 0.5, 1})
			tags[redTRCTagSignature] = bad[:len(bad)-2]
			expectError(t, buildProfile(t, tags), "truncated curve table")
		})

		t.Run("non-monotonic curve table", func(t *testing.T) {
			tags := validTags()
			tags[redTRCTagSignature] = testSampledCurveTag([]float64{0, 0.75, 0.5, 1})
			expectError(t, buildProfile(t, tags), "non-monotonic curve table")
		})

		t.Run("zero gamma", func(t *testing.T) {
			tags := validTags()
			tags[redTRCTagSignature] = testGammaCurveTag(0)
			expectError(t, buildProfile(t, tags), "zero gamma")
		})

		t.Run("unsupported parametric function type", func(t *testing.T) {
			tags := validTags()
			tags[redTRCTagSignature] = testParametricCurveTag(5, []float64{1})
			expectError(t, buildProfile(t, tags), "unsupported parametric function type")
		})
	})

	t.Run("rejects LUT-based profiles", func(t *testing.T) {
		t.Run("when matrix/TRC tags are absent", func(t *testing.T) {
			tags := map[Signature][]byte{
				AToB0TagSignature: {'m', 'f', 't', '2'},
			}
			expectError(t, buildProfile(t, tags), "LUT-only profile")
		})

		t.Run("prefers matrix/TRC tags when both are present", func(t *testing.T) {
			tags := validTags()
			tags[AToB0TagSignature] = []byte{'m', 'f', 't', '2'}

			cs, err := buildProfile(t, tags).RGBColorSpace()
			if err != nil {
				t.Fatalf("Expected success but got error: %v", err)
			}

			red, err := cs.EncodedToXYZ(RGBColor{1, 0, 0})
			if err != nil {
				t.Fatalf("Expected success but got error: %v", err)
			}
			assertColorClose(t, red, ciexyz.Color{X: 0.4361, Y: 0.2225, Z: 0.0139}, 0.001, "matrix/TRC conversion with LUT tag present")
		})
	})
}

func TestRGBColorSpaceFromTestProfile(t *testing.T) {
	profile, err := loadProfileForTest("display-p3-v4-with-v2-desc.icc")
	if err != nil {
		t.Fatalf("Error reading profile: %v", err)
	}

	cs, err := profile.RGBColorSpace()
	if err != nil {
		t.Fatalf("Expected success but got error: %v", err)
	}

	t.Run("converts Display P3 primaries to XYZ", func(t *testing.T) {
		red, err := cs.EncodedToXYZ(RGBColor{1, 0, 0})
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}
		assertColorClose(t, red, ciexyz.Color{X: 0.5151, Y: 0.2412, Z: -0.0011}, 0.001, "Display P3 red")

		white, err := cs.EncodedToXYZ(RGBColor{1, 1, 1})
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}
		assertColorClose(t, white, ciexyz.D50, 0.001, "Display P3 white")
	})

	t.Run("round-trips Display P3 colours", func(t *testing.T) {
		for _, input := range []RGBColor{{0, 0, 0}, {1, 1, 1}, {0.8, 0.3, 0.1}, {0.1, 0.5, 0.9}} {
			xyz, err := cs.EncodedToXYZ(input)
			if err != nil {
				t.Fatalf("Error converting %+v to XYZ: %v", input, err)
			}

			actual, err := cs.XYZToEncoded(xyz)
			if err != nil {
				t.Fatalf("Error converting %+v back to RGB: %v", xyz, err)
			}

			assertRGBClose(t, actual, input, 0.005, "round-tripping "+rgbString(input))
		}
	})
}
