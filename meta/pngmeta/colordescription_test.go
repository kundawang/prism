package pngmeta

import (
	"bytes"
	"compress/zlib"
	"io"
	"testing"

	"github.com/mandykoh/prism/meta"
	"github.com/mandykoh/prism/meta/binary"
)

// writeChunk writes a complete PNG chunk (length, type, data, and a dummy CRC)
// to dst.
func writeChunk(dst *bytes.Buffer, chunkType [4]byte, data []byte) {
	_ = binary.WriteU32Big(dst, uint32(len(data)))
	dst.Write(chunkType[:])
	dst.Write(data)
	_ = binary.WriteU32Big(dst, uint32(0))
}

// writeIHDRChunk writes a minimal 15x16, 8-bit IHDR chunk.
func writeIHDRChunk(dst *bytes.Buffer) {
	headerData := [13]byte{0, 0, 0, 15, 0, 0, 0, 16, 8}
	writeChunk(dst, chunkTypeIHDR, headerData[:])
}

func writeSRGBChunk(dst *bytes.Buffer, intent byte) {
	writeChunk(dst, chunkTypesRGB, []byte{intent})
}

func writeGAMAChunk(dst *bytes.Buffer, rawGamma uint32) {
	data := &bytes.Buffer{}
	_ = binary.WriteU32Big(data, rawGamma)
	writeChunk(dst, chunkTypegAMA, data.Bytes())
}

func writecHRMChunk(dst *bytes.Buffer, values [8]uint32) {
	data := &bytes.Buffer{}
	for _, v := range values {
		_ = binary.WriteU32Big(data, v)
	}
	writeChunk(dst, chunkTypecHRM, data.Bytes())
}

func writeValidICCPChunk(dst *bytes.Buffer, profileData []byte) {
	compressed := &bytes.Buffer{}
	zWriter := zlib.NewWriter(compressed)
	if _, err := zWriter.Write(profileData); err != nil {
		panic(err)
	}
	if err := zWriter.Close(); err != nil {
		panic(err)
	}

	profileName := []byte("SomeProfile")
	_ = binary.WriteU32Big(dst, uint32(len(profileName)+2+compressed.Len()))
	dst.Write(chunkTypeiCCP[:])
	dst.Write(profileName)
	dst.WriteByte(0x00)
	dst.WriteByte(0x00)
	dst.Write(compressed.Bytes())
	_ = binary.WriteU32Big(dst, uint32(0))
}

// sRGB test fixtures, matching the values used by the PNG specification.
const (
	srgbGammaValue        = uint32(45455) // 1/2.2
	conflictingGammaValue = uint32(22000) // not the sRGB-compatible gamma
)

var srgbChromaticities = [8]uint32{
	31270, 32900, // white point
	64000, 33000, // red
	30000, 60000, // green
	15000, 6000, // blue
}

func TestColorDescription(t *testing.T) {

	t.Run("is unknown when no colour chunk is present", func(t *testing.T) {
		data := &bytes.Buffer{}
		data.Write(pngSignature[:])
		writeIHDRChunk(data)

		md, err := extractMetadata(data)
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}

		if expected, actual := meta.ColorDescriptionUnknown, md.ColorDescription().Kind; expected != actual {
			t.Errorf("Expected colour description kind %v but got %v", expected, actual)
		}
	})

	t.Run("selects sRGB over a conflicting gAMA in the same image", func(t *testing.T) {
		// Fixed chunk sequence: IHDR, sRGB, then a conflicting gAMA. Per the PNG
		// specification, the sRGB declaration takes precedence and the gAMA data
		// must not be mixed into the description.
		data := &bytes.Buffer{}
		data.Write(pngSignature[:])
		writeIHDRChunk(data)
		writeSRGBChunk(data, 0)
		writeGAMAChunk(data, conflictingGammaValue)

		md, err := extractMetadata(data)
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}

		desc := md.ColorDescription()
		if expected, actual := meta.ColorDescriptionSRGB, desc.Kind; expected != actual {
			t.Fatalf("Expected sRGB colour description %v but got %v", expected, actual)
		}
		if desc.Gamma != 0 {
			t.Errorf("Expected no gamma on an sRGB description but got %v", desc.Gamma)
		}
		if expected, actual := uint8(0), desc.RenderingIntent; expected != actual {
			t.Errorf("Expected rendering intent %d but got %d", expected, actual)
		}

		iccData, iccErr := md.ICCProfileData()
		if iccErr != nil {
			t.Errorf("Expected no ICC error but got: %v", iccErr)
		}
		if iccData != nil {
			t.Errorf("Expected no ICC profile data but got %d bytes", len(iccData))
		}
	})

	t.Run("preserves the sRGB rendering intent", func(t *testing.T) {
		data := &bytes.Buffer{}
		data.Write(pngSignature[:])
		writeIHDRChunk(data)
		writeSRGBChunk(data, 3)

		md, err := extractMetadata(data)
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}

		desc := md.ColorDescription()
		if expected, actual := meta.ColorDescriptionSRGB, desc.Kind; expected != actual {
			t.Fatalf("Expected sRGB colour description but got %v", actual)
		}
		if expected, actual := uint8(3), desc.RenderingIntent; expected != actual {
			t.Errorf("Expected rendering intent %d but got %d", expected, actual)
		}
	})

	t.Run("reads back gamma when only gAMA is present", func(t *testing.T) {
		data := &bytes.Buffer{}
		data.Write(pngSignature[:])
		writeIHDRChunk(data)
		writeGAMAChunk(data, srgbGammaValue)

		md, err := extractMetadata(data)
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}

		desc := md.ColorDescription()
		if expected, actual := meta.ColorDescriptionGamma, desc.Kind; expected != actual {
			t.Fatalf("Expected gamma colour description but got %v", actual)
		}
		if expected, actual := float64(srgbGammaValue)/100000.0, desc.Gamma; expected != actual {
			t.Errorf("Expected gamma %v but got %v", expected, actual)
		}
	})

	t.Run("combines gAMA and cHRM without mixing in sRGB", func(t *testing.T) {
		data := &bytes.Buffer{}
		data.Write(pngSignature[:])
		writeIHDRChunk(data)
		writeGAMAChunk(data, srgbGammaValue)
		writecHRMChunk(data, srgbChromaticities)

		md, err := extractMetadata(data)
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}

		desc := md.ColorDescription()
		if expected, actual := meta.ColorDescriptionGammaAndChromaticities, desc.Kind; expected != actual {
			t.Fatalf("Expected gamma+chromaticities colour description but got %v", actual)
		}
		if expected, actual := float64(srgbGammaValue)/100000.0, desc.Gamma; expected != actual {
			t.Errorf("Expected gamma %v but got %v", expected, actual)
		}
		if expected, actual := float64(31270)/100000.0, desc.Chromaticities.WhiteX; expected != actual {
			t.Errorf("Expected white point X %v but got %v", expected, actual)
		}
		if expected, actual := float64(6000)/100000.0, desc.Chromaticities.BlueY; expected != actual {
			t.Errorf("Expected blue Y %v but got %v", expected, actual)
		}
	})

	t.Run("reports chromaticities alone when no gAMA is present", func(t *testing.T) {
		data := &bytes.Buffer{}
		data.Write(pngSignature[:])
		writeIHDRChunk(data)
		writecHRMChunk(data, srgbChromaticities)

		md, err := extractMetadata(data)
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}

		desc := md.ColorDescription()
		if expected, actual := meta.ColorDescriptionChromaticities, desc.Kind; expected != actual {
			t.Fatalf("Expected chromaticities colour description but got %v", actual)
		}
		if desc.Gamma != 0 {
			t.Errorf("Expected zero gamma but got %v", desc.Gamma)
		}
		if expected, actual := float64(64000)/100000.0, desc.Chromaticities.RedX; expected != actual {
			t.Errorf("Expected red X %v but got %v", expected, actual)
		}
	})

	t.Run("prefers an embedded ICC profile over sRGB and gAMA", func(t *testing.T) {
		data := &bytes.Buffer{}
		data.Write(pngSignature[:])
		writeIHDRChunk(data)
		writeSRGBChunk(data, 0)
		writeGAMAChunk(data, conflictingGammaValue)
		writeValidICCPChunk(data, []byte{1, 2, 3, 4})

		md, err := extractMetadata(data)
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}

		desc := md.ColorDescription()
		if expected, actual := meta.ColorDescriptionICCProfile, desc.Kind; expected != actual {
			t.Fatalf("Expected ICC profile colour description but got %v", actual)
		}

		iccData, iccErr := md.ICCProfileData()
		if iccErr != nil {
			t.Fatalf("Expected ICC profile data but got error: %v", iccErr)
		}
		if expected, actual := 4, len(iccData); expected != actual {
			t.Errorf("Expected %d ICC profile bytes but got %d", expected, actual)
		}
	})

	t.Run("ignores duplicate colour chunks in favour of the first", func(t *testing.T) {
		data := &bytes.Buffer{}
		data.Write(pngSignature[:])
		writeIHDRChunk(data)
		writeGAMAChunk(data, srgbGammaValue)
		writeGAMAChunk(data, conflictingGammaValue)

		md, err := extractMetadata(data)
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}

		desc := md.ColorDescription()
		if expected, actual := meta.ColorDescriptionGamma, desc.Kind; expected != actual {
			t.Fatalf("Expected gamma colour description but got %v", actual)
		}
		if expected, actual := float64(srgbGammaValue)/100000.0, desc.Gamma; expected != actual {
			t.Errorf("Expected first gamma %v but got %v", expected, actual)
		}
	})

	t.Run("skips colour chunks of incorrect length and keeps parsing", func(t *testing.T) {
		data := &bytes.Buffer{}
		data.Write(pngSignature[:])
		writeIHDRChunk(data)

		// Malformed gAMA with the wrong length.
		writeChunk(data, chunkTypegAMA, []byte{0, 0})

		// A valid gAMA later on should still be honoured.
		writeGAMAChunk(data, srgbGammaValue)

		md, err := extractMetadata(data)
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}

		desc := md.ColorDescription()
		if expected, actual := meta.ColorDescriptionGamma, desc.Kind; expected != actual {
			t.Fatalf("Expected gamma colour description but got %v", actual)
		}
		if expected, actual := float64(srgbGammaValue)/100000.0, desc.Gamma; expected != actual {
			t.Errorf("Expected gamma %v but got %v", expected, actual)
		}
	})

	t.Run("rejects a zero gamma without discarding other declarations", func(t *testing.T) {
		data := &bytes.Buffer{}
		data.Write(pngSignature[:])
		writeIHDRChunk(data)
		writeGAMAChunk(data, 0)
		writecHRMChunk(data, srgbChromaticities)

		md, err := extractMetadata(data)
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}

		desc := md.ColorDescription()
		if expected, actual := meta.ColorDescriptionChromaticities, desc.Kind; expected != actual {
			t.Fatalf("Expected chromaticities-only description but got %v", actual)
		}
	})

	t.Run("skips unknown auxiliary chunks safely", func(t *testing.T) {
		data := &bytes.Buffer{}
		data.Write(pngSignature[:])
		writeIHDRChunk(data)

		unknownChunkType := [4]byte{'x', 'Y', 'Z', 'w'}
		writeChunk(data, unknownChunkType, []byte{9, 8, 7, 6, 5})

		writeSRGBChunk(data, 0)

		md, err := extractMetadata(data)
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}

		if expected, actual := meta.ColorDescriptionSRGB, md.ColorDescription().Kind; expected != actual {
			t.Errorf("Expected sRGB colour description but got %v", actual)
		}
	})

	t.Run("still replays the full pixel stream after metadata extraction", func(t *testing.T) {
		data := &bytes.Buffer{}
		data.Write(pngSignature[:])
		writeIHDRChunk(data)
		writeSRGBChunk(data, 0)

		imageData := []byte{1, 2, 3, 4, 5, 6, 7, 8}
		writeChunk(data, chunkTypeIDAT, imageData)
		originalData := append([]byte(nil), data.Bytes()...)

		md, stream, err := Load(data)
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}
		if expected, actual := meta.ColorDescriptionSRGB, md.ColorDescription().Kind; expected != actual {
			t.Fatalf("Expected sRGB colour description but got %v", actual)
		}

		// The replayed stream must contain the complete original image, starting
		// with the PNG signature.
		replayed, err := io.ReadAll(stream)
		if err != nil {
			t.Fatalf("Expected to replay the image stream but got error: %v", err)
		}
		prefix := append(pngSignature[:], []byte{0, 0, 0, 13}...)
		if !bytes.HasPrefix(replayed, prefix) {
			t.Errorf("Replayed stream does not start with the original PNG data")
		}
		if expected, actual := len(originalData), len(replayed); expected != actual {
			t.Errorf("Expected replayed stream of %d bytes but got %d", expected, actual)
		}
		if !bytes.Equal(originalData, replayed) {
			t.Errorf("Expected replayed stream to match the original image data")
		}
	})
}
