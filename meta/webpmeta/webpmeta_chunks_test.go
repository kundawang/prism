package webpmeta

import (
	"bytes"
	"io"
	"testing"

	"github.com/mandykoh/prism/meta/binary"
)

// unknownChunkType is a fourCC not defined by the WebP container
// specification, used to verify that legal unknown chunks are skipped.
var unknownChunkType = [4]byte{'p', 'r', 'i', 'Z'}

// writeChunk writes a FourCC chunk with the given payload, adding the odd
// length padding byte required by the RIFF container specification.
func writeChunk(buf *bytes.Buffer, fourCC [4]byte, payload []byte) {
	buf.Write(fourCC[:])
	binary.WriteU32Little(buf, uint32(len(payload)))
	buf.Write(payload)
	if len(payload)%2 != 0 {
		buf.WriteByte(0)
	}
}

// wrapRIFF wraps a WEBP chunk sequence in a RIFF container with an accurate
// declared size.
func wrapRIFF(inner *bytes.Buffer) *bytes.Buffer {
	out := &bytes.Buffer{}
	out.Write(chunkTypeRIFF[:])
	binary.WriteU32Little(out, uint32(4+inner.Len()))
	out.Write(chunkTypeWEBP[:])
	out.Write(inner.Bytes())
	return out
}

func buildSimpleVP8(width, height uint16) []byte {
	var inner bytes.Buffer
	var payload bytes.Buffer
	payload.Write([]byte{0xf0, 0x08, 0x00}) // frame tag
	payload.Write([]byte{0x9d, 0x01, 0x2a}) // start code
	payload.WriteByte(byte(width & 0xff))
	payload.WriteByte(byte(width >> 8))
	payload.WriteByte(byte(height & 0xff))
	payload.WriteByte(byte(height >> 8))
	payload.Write([]byte{0, 0, 0})
	writeChunk(&inner, chunkTypeVP8, payload.Bytes())
	return wrapRIFF(&inner).Bytes()
}

func TestSimpleVP8Dimensions(t *testing.T) {
	t.Run("reads width and height from a simple lossy VP8 stream", func(t *testing.T) {
		data := buildSimpleVP8(320, 240)

		md, err := extractMetadata(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}
		if expected, actual := uint32(320), md.PixelWidth; expected != actual {
			t.Errorf("Expected width %d but got %d", expected, actual)
		}
		if expected, actual := uint32(240), md.PixelHeight; expected != actual {
			t.Errorf("Expected height %d but got %d", expected, actual)
		}
		if expected, actual := uint32(8), md.BitsPerComponent; expected != actual {
			t.Errorf("Expected bits per component %d but got %d", expected, actual)
		}
	})

	t.Run("Load returns a stream that still reads from the beginning", func(t *testing.T) {
		data := buildSimpleVP8(320, 240)

		md, imgStream, err := Load(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}
		if expected, actual := uint32(240), md.PixelHeight; expected != actual {
			t.Errorf("Expected height %d but got %d", expected, actual)
		}
		first, err := io.ReadAll(imgStream)
		if err != nil {
			t.Fatalf("Expected to read the rewound stream but got: %v", err)
		}
		if !bytes.Equal(first, data) {
			t.Errorf("Rewound stream produced %d bytes but the input had %d bytes", len(first), len(data))
		}
	})

	t.Run("rejects a truncated VP8 frame header", func(t *testing.T) {
		var inner bytes.Buffer
		inner.Write(chunkTypeVP8[:])
		binary.WriteU32Little(&inner, 10)
		inner.Write([]byte{0xf0, 0x08, 0x00, 0x9d}) // header cut short
		data := wrapRIFF(&inner).Bytes()

		if _, err := extractMetadata(bytes.NewReader(data)); err == nil {
			t.Errorf("Expected an error for a truncated VP8 frame but succeeded")
		}
	})

	t.Run("rejects a VP8 chunk shorter than the frame header", func(t *testing.T) {
		var inner bytes.Buffer
		writeChunk(&inner, chunkTypeVP8, []byte{0xf0, 0x08})
		data := wrapRIFF(&inner).Bytes()

		if _, err := extractMetadata(bytes.NewReader(data)); err == nil {
			t.Errorf("Expected an error for an undersized VP8 chunk but succeeded")
		}
	})

	t.Run("rejects a corrupted start code", func(t *testing.T) {
		var inner bytes.Buffer
		var payload bytes.Buffer
		payload.Write([]byte{0xf0, 0x08, 0x00})
		payload.Write([]byte{0x00, 0x00, 0x00}) // bad start code
		payload.Write([]byte{0, 0, 0, 0, 0, 0, 0})
		writeChunk(&inner, chunkTypeVP8, payload.Bytes())
		data := wrapRIFF(&inner).Bytes()

		_, err := extractMetadata(bytes.NewReader(data))
		if err == nil || err.Error() != "corrupted WebP VP8 frame" {
			t.Errorf("Expected a corrupted frame error but got: %v", err)
		}
	})
}

// buildExtendedWithUnknownChunkBeforeICCP builds a VP8X stream with the ICC
// profile flag set, where an unknown chunk (with odd-length padding) sits
// between VP8X and the ICCP chunk.
func buildExtendedWithUnknownChunkBeforeICCP(iccData []byte) []byte {
	var inner bytes.Buffer

	vp8x := make([]byte, 0, 10)
	vp8x = append(vp8x, 1<<5) // ICC profile flag
	vp8x = append(vp8x, 0, 0, 0)
	vp8x = append(vp8x, 0x3f, 0x01, 0) // width-1 = 319 (0x13f) -> 320
	vp8x = append(vp8x, 0xef, 0x00, 0) // height-1 = 239 (0xef) -> 240
	writeChunk(&inner, chunkTypeVP8X, vp8x)

	// An unknown, odd-length chunk that must be skipped, padding included.
	writeChunk(&inner, [4]byte{'p', 'r', 'i', 'Z'}, []byte{1, 2, 3})

	writeChunk(&inner, chunkTypeICCP, iccData)
	return wrapRIFF(&inner).Bytes()
}

func TestExtendedICCWithUnknownChunk(t *testing.T) {
	iccData := bytes.Repeat([]byte{0x49}, 7) // odd length to also exercise padding

	t.Run("finds the ICCP chunk after a legal unknown chunk", func(t *testing.T) {
		data := buildExtendedWithUnknownChunkBeforeICCP(iccData)

		md, err := extractMetadata(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}
		if expected, actual := uint32(320), md.PixelWidth; expected != actual {
			t.Errorf("Expected width %d but got %d", expected, actual)
		}
		if expected, actual := uint32(240), md.PixelHeight; expected != actual {
			t.Errorf("Expected height %d but got %d", expected, actual)
		}
		got, iccErr := md.ICCProfileData()
		if iccErr != nil {
			t.Fatalf("Expected no ICC profile error but got: %v", iccErr)
		}
		if !bytes.Equal(got, iccData) {
			t.Errorf("Expected ICC data %v but got %v", iccData, got)
		}
	})

	t.Run("Load still returns the full image stream from the beginning", func(t *testing.T) {
		data := buildExtendedWithUnknownChunkBeforeICCP(iccData)

		md, imgStream, err := Load(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}
		if _, iccErr := md.ICCProfileData(); iccErr != nil {
			t.Fatalf("Expected ICC data but got error: %v", iccErr)
		}
		all, err := io.ReadAll(imgStream)
		if err != nil {
			t.Fatalf("Expected to read the rewound stream but got: %v", err)
		}
		if !bytes.Equal(all, data) {
			t.Errorf("Rewound stream produced %d bytes but the input had %d bytes", len(all), len(data))
		}
	})
}

func TestExtendedErrorBounds(t *testing.T) {
	t.Run("ICC flag set but no ICCP chunk records a bounded ICC error", func(t *testing.T) {
		var inner bytes.Buffer
		vp8x := []byte{1 << 5, 0, 0, 0, 0xaf, 0x04, 0, 0xaf, 0x04, 0}
		writeChunk(&inner, chunkTypeVP8X, vp8x)
		writeChunk(&inner, [4]byte{'p', 'r', 'i', 'Z'}, []byte{9, 9})
		data := wrapRIFF(&inner).Bytes()

		md, err := extractMetadata(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("Expected basic metadata to succeed but got: %v", err)
		}
		if data, iccErr := md.ICCProfileData(); data != nil || iccErr == nil {
			t.Errorf("Expected an ICC profile error with no data but got data=%v err=%v", data, iccErr)
		}
	})

	t.Run("ICCP present without the ICC flag is an inconsistent flag error", func(t *testing.T) {
		var inner bytes.Buffer
		vp8x := []byte{0, 0, 0, 0, 0xaf, 0x04, 0, 0xaf, 0x04, 0}
		writeChunk(&inner, chunkTypeVP8X, vp8x)
		writeChunk(&inner, chunkTypeICCP, []byte{1, 2, 3, 4})
		data := wrapRIFF(&inner).Bytes()

		md, err := extractMetadata(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("Expected basic metadata to succeed but got: %v", err)
		}
		if _, iccErr := md.ICCProfileData(); iccErr == nil {
			t.Errorf("Expected an inconsistent ICC flag error but got none")
		}
	})

	t.Run("a known chunk before ICCP is an ordering error", func(t *testing.T) {
		var inner bytes.Buffer
		vp8x := []byte{1 << 5, 0, 0, 0, 0xaf, 0x04, 0, 0xaf, 0x04, 0}
		writeChunk(&inner, chunkTypeVP8X, vp8x)
		writeChunk(&inner, chunkTypeEXIF, []byte("exif"))
		writeChunk(&inner, chunkTypeICCP, []byte{1, 2, 3, 4})
		data := wrapRIFF(&inner).Bytes()

		md, err := extractMetadata(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("Expected basic metadata to succeed but got: %v", err)
		}
		if _, iccErr := md.ICCProfileData(); iccErr == nil {
			t.Errorf("Expected a chunk ordering error but got none")
		}
	})

	t.Run("a forged chunk length exceeding the RIFF container is rejected", func(t *testing.T) {
		var inner bytes.Buffer
		vp8x := []byte{0, 0, 0, 0, 0xaf, 0x04, 0, 0xaf, 0x04, 0}
		writeChunk(&inner, chunkTypeVP8X, vp8x)
		inner.Write(unknownChunkType[:])
		binary.WriteU32Little(&inner, 0xfffffff0) // claims far more than the container holds
		inner.Write([]byte{1, 2})
		data := wrapRIFF(&inner).Bytes()

		if _, err := extractMetadata(bytes.NewReader(data)); err == nil {
			t.Errorf("Expected an error for a forged chunk length but succeeded")
		}
	})

	t.Run("a truncated unknown chunk payload is a bounded error", func(t *testing.T) {
		var inner bytes.Buffer
		vp8x := []byte{0, 0, 0, 0, 0xaf, 0x04, 0, 0xaf, 0x04, 0}
		writeChunk(&inner, chunkTypeVP8X, vp8x)
		inner.Write(unknownChunkType[:])
		binary.WriteU32Little(&inner, 100) // declares 100 bytes but provides none
		data := wrapRIFF(&inner).Bytes()

		if _, err := extractMetadata(bytes.NewReader(data)); err == nil {
			t.Errorf("Expected an error for a truncated chunk but succeeded")
		}
	})

	t.Run("a truncated ICCP chunk records an ICC error with bounded allocation", func(t *testing.T) {
		var inner bytes.Buffer
		vp8x := []byte{1 << 5, 0, 0, 0, 0xaf, 0x04, 0, 0xaf, 0x04, 0}
		writeChunk(&inner, chunkTypeVP8X, vp8x)
		inner.Write(chunkTypeICCP[:])
		binary.WriteU32Little(&inner, 4096) // declares 4 KiB but provides none
		data := wrapRIFF(&inner).Bytes()

		md, err := extractMetadata(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("Expected basic metadata to succeed but got: %v", err)
		}
		if data, iccErr := md.ICCProfileData(); data != nil || iccErr == nil {
			t.Errorf("Expected an ICC error with no data but got data=%v err=%v", data, iccErr)
		}
	})
}
