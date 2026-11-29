package pngmeta

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/mandykoh/prism/meta"
	"github.com/mandykoh/prism/meta/binary"
)

// Format specifies the image format handled by this package
var Format = meta.ImageFormat("PNG")

var pngSignature = [8]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}

// Fixed sizes of the colour-related chunks, per the PNG specification.
const (
	sRGBChunkLength = uint32(1)
	gAMAChunkLength = uint32(4)
	cHRMChunkLength = uint32(32)
)

// Scaling factors applied to the fixed-point values in gAMA and cHRM chunks.
const (
	gammaScale        = 100000.0
	chromaticityScale = 100000.0
)

// Load loads the metadata for a PNG image stream.
//
// Only as much of the stream is consumed as necessary to extract the metadata;
// the returned stream contains a buffered copy of the consumed data such that
// reading from it will produce the same results as fully reading the input
// stream. This provides a convenient way to load the full image after loading
// the metadata.
//
// An error is returned if basic metadata could not be extracted. The returned
// stream still provides the full image data.
func Load(r io.Reader) (md *meta.Data, imgStream io.Reader, err error) {
	rewindBuffer := &bytes.Buffer{}
	tee := io.TeeReader(r, rewindBuffer)
	md, err = extractMetadata(bufio.NewReader(tee))
	return md, io.MultiReader(rewindBuffer, r), err
}

func extractMetadata(r binary.Reader) (md *meta.Data, err error) {
	metadataExtracted := false
	md = &meta.Data{Format: Format}

	defer func() {
		if r := recover(); r != nil {
			if !metadataExtracted {
				md = nil
			}
			err = fmt.Errorf("panic while extracting image metadata: %v", r)
		}
	}()

	// Colour declaration state. Each declaration type is recorded at most once:
	// a second chunk of the same type is a PNG specification violation and is
	// safely skipped. Keeping the declarations separate until the end ensures
	// that conflicting fields are never merged into a single description.
	var (
		sRGBIntent      uint8
		hasSRGB         bool
		gamma           float64
		hasGamma        bool
		chromaticities  meta.Chromaticities
		hasChromaticity bool
	)

	pngSig := [8]byte{}
	bytesRead, err := r.Read(pngSig[:])
	if err != nil {
		return nil, err
	}
	if bytesRead != len(pngSig) {
		return nil, fmt.Errorf("unexpected EOF reading PNG header")
	}
	if pngSig != pngSignature {
		return nil, fmt.Errorf("invalid PNG signature")
	}

parseChunks:
	for {
		ch, err := readChunkHeader(r)
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}

		switch ch.ChunkType {

		case chunkTypeIHDR:
			md.PixelWidth, err = binary.ReadU32Big(r)
			if err != nil {
				return nil, err
			}

			md.PixelHeight, err = binary.ReadU32Big(r)
			if err != nil {
				return nil, err
			}

			bitDepth, err := r.ReadByte()
			if err != nil {
				return nil, err
			}
			md.BitsPerComponent = uint32(bitDepth)

			// Skip remainder of header
			if err := skipBytes(r, ch.Length-9); err != nil {
				return nil, err
			}

			// Skip chunk CRC
			if _, err := binary.ReadU32Big(r); err != nil {
				return nil, err
			}

			metadataExtracted = true

		case chunkTypeiCCP:
			if err := readICCPChunk(r, md, ch.Length); err != nil {
				return nil, err
			}

			// An embedded ICC profile takes precedence over every other colour
			// declaration, so no further chunks need to be inspected.
			if iccData, iccErr := md.ICCProfileData(); iccData != nil || iccErr != nil {
				break parseChunks
			}

		case chunkTypesRGB:
			if ch.Length != sRGBChunkLength {
				if err := skipChunk(r, ch.Length); err != nil {
					return nil, err
				}
				break
			}

			intent, err := r.ReadByte()
			if err != nil {
				return nil, err
			}
			if _, err := binary.ReadU32Big(r); err != nil {
				return nil, err
			}

			if !hasSRGB {
				sRGBIntent = intent
				hasSRGB = true
			}

		case chunkTypegAMA:
			if ch.Length != gAMAChunkLength {
				if err := skipChunk(r, ch.Length); err != nil {
					return nil, err
				}
				break
			}

			rawGamma, err := binary.ReadU32Big(r)
			if err != nil {
				return nil, err
			}
			if _, err := binary.ReadU32Big(r); err != nil {
				return nil, err
			}

			g := float64(rawGamma) / gammaScale
			if !hasGamma && isFinite(g) && g > 0 {
				gamma = g
				hasGamma = true
			}

		case chunkTypecHRM:
			if ch.Length != cHRMChunkLength {
				if err := skipChunk(r, ch.Length); err != nil {
					return nil, err
				}
				break
			}

			var rawValues [8]uint32
			for i := range rawValues {
				rawValues[i], err = binary.ReadU32Big(r)
				if err != nil {
					return nil, err
				}
			}
			if _, err := binary.ReadU32Big(r); err != nil {
				return nil, err
			}

			parsed := meta.Chromaticities{
				WhiteX: float64(rawValues[0]) / chromaticityScale,
				WhiteY: float64(rawValues[1]) / chromaticityScale,
				RedX:   float64(rawValues[2]) / chromaticityScale,
				RedY:   float64(rawValues[3]) / chromaticityScale,
				GreenX: float64(rawValues[4]) / chromaticityScale,
				GreenY: float64(rawValues[5]) / chromaticityScale,
				BlueX:  float64(rawValues[6]) / chromaticityScale,
				BlueY:  float64(rawValues[7]) / chromaticityScale,
			}

			allFinite := true
			for _, v := range [8]float64{
				parsed.WhiteX, parsed.WhiteY,
				parsed.RedX, parsed.RedY,
				parsed.GreenX, parsed.GreenY,
				parsed.BlueX, parsed.BlueY,
			} {
				if !isFinite(v) {
					allFinite = false
					break
				}
			}

			if !hasChromaticity && allFinite {
				chromaticities = parsed
				hasChromaticity = true
			}

		case chunkTypeIDAT, chunkTypeIEND:
			break parseChunks

		default:
			// Unknown auxiliary chunk; skip its data and CRC safely.
			if err := skipChunk(r, ch.Length); err != nil {
				return nil, err
			}
		}
	}

	if !metadataExtracted {
		return nil, fmt.Errorf("no metadata found")
	}

	md.SetColorDescription(selectColorDescription(md, hasSRGB, sRGBIntent, hasGamma, gamma, hasChromaticity, chromaticities))

	return md, nil
}

// selectColorDescription chooses the single colour declaration that applies to
// the image, following the PNG specification's precedence rules:
//
//   - an embedded ICC profile takes precedence over everything;
//   - otherwise an sRGB declaration wins over the older gAMA/cHRM chunks, and
//     any gAMA/cHRM data accompanying it is ignored rather than mixed in;
//   - otherwise gAMA and cHRM are reported together (either may be absent).
func selectColorDescription(
	md *meta.Data,
	hasSRGB bool,
	sRGBIntent uint8,
	hasGamma bool,
	gamma float64,
	hasChromaticity bool,
	chromaticities meta.Chromaticities,
) meta.ColorDescription {

	if iccData, iccErr := md.ICCProfileData(); iccData != nil || iccErr != nil {
		return meta.ColorDescription{Kind: meta.ColorDescriptionICCProfile}
	}

	if hasSRGB {
		return meta.ColorDescription{
			Kind:            meta.ColorDescriptionSRGB,
			RenderingIntent: sRGBIntent,
		}
	}

	switch {
	case hasGamma && hasChromaticity:
		return meta.ColorDescription{
			Kind:           meta.ColorDescriptionGammaAndChromaticities,
			Gamma:          gamma,
			Chromaticities: chromaticities,
		}
	case hasGamma:
		return meta.ColorDescription{
			Kind:  meta.ColorDescriptionGamma,
			Gamma: gamma,
		}
	case hasChromaticity:
		return meta.ColorDescription{
			Kind:           meta.ColorDescriptionChromaticities,
			Chromaticities: chromaticities,
		}
	default:
		return meta.ColorDescription{Kind: meta.ColorDescriptionUnknown}
	}
}

// readICCPChunk reads an iCCP chunk and records either the decompressed ICC
// profile bytes or the extraction error on the metadata.
func readICCPChunk(r binary.Reader, md *meta.Data, chunkLength uint32) error {
	profileName := strings.Builder{}
	for i := 0; i < 80; i++ {
		b, err := r.ReadByte()
		if err != nil {
			return err
		}
		if b == 0x00 {
			break
		}
		profileName.WriteByte(b)
	}
	if profileName.Len() > 79 {
		return fmt.Errorf("null terminator not found reading ICC profile name")
	}

	compressionMethod, err := r.ReadByte()
	if err != nil {
		return err
	}
	if compressionMethod != 0x00 {
		return fmt.Errorf("unknown compression method (%d)", compressionMethod)
	}

	offset := uint32(profileName.Len() + 2)
	if offset >= chunkLength {
		return fmt.Errorf("invalid ICC profile chunk length")
	}

	compressedLength := chunkLength - offset
	chunkData := &bytes.Buffer{}
	if _, err := io.CopyN(chunkData, r, int64(compressedLength)); err != nil {
		return err
	}

	// Skip chunk CRC
	if _, err := binary.ReadU32Big(r); err != nil {
		return err
	}

	// Decompress ICC profile data
	zReader, err := zlib.NewReader(bytes.NewReader(chunkData.Bytes()))
	if err != nil {
		md.SetICCProfileError(err)
		return nil
	}
	profileData := &bytes.Buffer{}
	_, err = io.Copy(profileData, zReader)
	_ = zReader.Close()
	if err != nil {
		md.SetICCProfileError(err)
		return nil
	}

	md.SetICCProfileData(profileData.Bytes())
	return nil
}

// isFinite reports whether v is neither NaN nor infinite. The fixed-point
// conversions used here cannot normally produce non-finite values, but the
// check keeps malformed declarations from being accepted.
func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// skipBytes discards the given number of bytes from the stream.
func skipBytes(r binary.Reader, count uint32) error {
	for i := uint32(0); i < count; i++ {
		if _, err := r.ReadByte(); err != nil {
			return err
		}
	}
	return nil
}

// skipChunk discards a chunk's data bytes and its trailing CRC.
func skipChunk(r binary.Reader, dataLength uint32) error {
	if err := skipBytes(r, dataLength); err != nil {
		return err
	}
	if _, err := binary.ReadU32Big(r); err != nil {
		return err
	}
	return nil
}
