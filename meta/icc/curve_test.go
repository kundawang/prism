package icc

import (
	"math"
	"testing"
)

func parseTestCurve(t *testing.T, data []byte, tag Signature) colorCurve {
	t.Helper()
	curve, err := parseColorCurve(data, tag)
	if err != nil {
		t.Fatalf("Expected success parsing %s curve but got error: %v", tag, err)
	}
	return curve
}

func TestColorCurve(t *testing.T) {
	t.Run("identity curve", func(t *testing.T) {
		curve := parseTestCurve(t, testIdentityCurveTag(), redTRCTagSignature)

		for _, x := range []float64{0, 0.25, 0.5, 1} {
			if actual := curve.transform(x); actual != x {
				t.Errorf("Expected transform(%v)=%v but got %v", x, x, actual)
			}
			if actual := curve.inverse(x); actual != x {
				t.Errorf("Expected inverse(%v)=%v but got %v", x, x, actual)
			}
		}
	})

	t.Run("gamma curve", func(t *testing.T) {
		curve := parseTestCurve(t, testGammaCurveTag(2), redTRCTagSignature)

		if actual := curve.transform(0.5); math.Abs(actual-0.25) > 1e-9 {
			t.Errorf("Expected transform(0.5)=0.25 but got %v", actual)
		}
		if actual := curve.inverse(0.25); math.Abs(actual-0.5) > 1e-9 {
			t.Errorf("Expected inverse(0.25)=0.5 but got %v", actual)
		}
	})

	t.Run("sampled curve", func(t *testing.T) {
		curve := parseTestCurve(t, testSampledCurveTag([]float64{0, 0.25, 1}), redTRCTagSignature)

		if actual := curve.transform(0); actual != 0 {
			t.Errorf("Expected transform(0)=0 but got %v", actual)
		}
		if actual := curve.transform(0.5); math.Abs(actual-0.25) > 1e-4 {
			t.Errorf("Expected transform(0.5)=0.25 but got %v", actual)
		}
		if actual := curve.transform(1); actual != 1 {
			t.Errorf("Expected transform(1)=1 but got %v", actual)
		}
		if actual := curve.transform(0.25); math.Abs(actual-0.125) > 1e-4 {
			t.Errorf("Expected transform(0.25)=0.125 but got %v", actual)
		}
		if actual := curve.inverse(0.25); math.Abs(actual-0.5) > 1e-4 {
			t.Errorf("Expected inverse(0.25)=0.5 but got %v", actual)
		}
		if actual := curve.inverse(0); actual != 0 {
			t.Errorf("Expected inverse(0)=0 but got %v", actual)
		}
		if actual := curve.inverse(1); actual != 1 {
			t.Errorf("Expected inverse(1)=1 but got %v", actual)
		}
	})

	t.Run("sampled curve with a flat region", func(t *testing.T) {
		curve := parseTestCurve(t, testSampledCurveTag([]float64{0, 0.5, 0.5, 1}), redTRCTagSignature)

		if actual := curve.transform(0.5); math.Abs(actual-0.5) > 1e-4 {
			t.Errorf("Expected transform(0.5)=0.5 but got %v", actual)
		}
		if actual := curve.inverse(0.5); actual < 0 || actual > 1 {
			t.Errorf("Expected inverse(0.5) within 0–1 but got %v", actual)
		}
	})

	t.Run("parametric curves", func(t *testing.T) {
		srgbParams := []float64{2.4, 1 / 1.055, 0.055 / 1.055, 1 / 12.92, 0.0031308 * 12.92}

		cases := []struct {
			Name         string
			FunctionType uint16
			Params       []float64
			Input        float64
			Expected     float64
			Tolerance    float64
		}{
			// ICC curve parameters are stored as s15Fixed16Numbers, so
			// expectations use tolerances that account for that quantisation.
			{Name: "type 0 (gamma)", FunctionType: 0, Params: []float64{2}, Input: 0.5, Expected: 0.25, Tolerance: 1e-3},
			{Name: "type 1", FunctionType: 1, Params: []float64{2, 1, 0.2}, Input: 0.5, Expected: 0.49, Tolerance: 1e-3},
			{Name: "type 1 above the split", FunctionType: 1, Params: []float64{2, 1, 0.2}, Input: 0, Expected: 0.04, Tolerance: 1e-3},
			{Name: "type 1 below the split", FunctionType: 1, Params: []float64{2, 1, 0.2}, Input: -0.5, Expected: 0, Tolerance: 1e-6},
			{Name: "type 2", FunctionType: 2, Params: []float64{2, 1, 0.1, 0.05}, Input: 0.5, Expected: 0.41, Tolerance: 1e-3},
			{Name: "type 2 above the split", FunctionType: 2, Params: []float64{2, 1, 0.1, 0.05}, Input: 0, Expected: 0.06, Tolerance: 1e-3},
			{Name: "type 2 below the split", FunctionType: 2, Params: []float64{2, 1, 0.1, 0.05}, Input: -0.5, Expected: 0.05, Tolerance: 1e-3},
			{Name: "type 3 (sRGB)", FunctionType: 3, Params: srgbParams, Input: 0.5, Expected: 0.21404114, Tolerance: 1e-4},
			{Name: "type 3 linear segment", FunctionType: 3, Params: srgbParams, Input: 0.01, Expected: 0.01 / 12.92, Tolerance: 1e-4},
			{Name: "type 4 (sRGB-equivalent)", FunctionType: 4, Params: []float64{2.4, 1 / 1.055, 0.055 / 1.055, 1 / 12.92, 0.0031308 * 12.92, 0, 0}, Input: 0.5, Expected: 0.21404114, Tolerance: 1e-4},
		}

		for _, c := range cases {
			curve := parseTestCurve(t, testParametricCurveTag(c.FunctionType, c.Params), redTRCTagSignature)

			if actual := curve.transform(c.Input); math.Abs(actual-c.Expected) > c.Tolerance {
				t.Errorf("%s: expected transform(%v)=%v but got %v", c.Name, c.Input, c.Expected, actual)
			}

			// Round-trip where the curve is injective at the chosen value.
			if c.FunctionType != 1 && c.FunctionType != 2 {
				encoded := curve.transform(c.Input)
				if actual := curve.inverse(encoded); math.Abs(actual-c.Input) > 1e-4 {
					t.Errorf("%s: expected inverse(transform(%v))=%v but got %v", c.Name, c.Input, c.Input, actual)
				}
			}
		}
	})

	t.Run("rejects unsupported curve types", func(t *testing.T) {
		cases := [][]byte{
			testSampledCurveTag([]float64{0, 1, 0.5}),    // non-monotonic
			testGammaCurveTag(0),                         // zero gamma
			testParametricCurveTag(5, []float64{1}),      // unknown function type
			{'c', 'u', 'r', 'v'},                         // truncated
			{'z', 'z', 'z', 'z', 0, 0, 0, 0, 0, 0, 0, 0}, // unknown tag type
		}

		for _, data := range cases {
			if _, err := parseColorCurve(data, redTRCTagSignature); err == nil {
				t.Errorf("Expected an error parsing %v but succeeded", data)
			}
		}
	})
}
