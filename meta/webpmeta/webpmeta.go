package webpmeta

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/mandykoh/prism/meta"
	"github.com/mandykoh/prism/meta/binary"
)

// Format specifies the image format handled by this package
var Format = meta.ImageFormat("WebP")

// Signature is FourCC bytes in the RIFF chunk, "RIFF????WEBP"
var webpSignature = [4]byte{'W', 'E', 'B', 'P'}

type webpFormat int

const (
	webpFormatSimple = webpFormat(iota)
	webpFormatLossless
	webpFormatExtended
)

// Bits per component is fixed in WebP
const bitsPerComponent = 8

// Load loads the metadata for a WebP image stream.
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
	md = &meta.Data{Format: Format}

	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic while extracting image metadata: %v", r)
		}
	}()

	riffRemaining, err := verifySignature(r)
	if err != nil {
		return nil, err
	}

	ch, err := readChunkHeader(r)
	if err != nil {
		return nil, err
	}
	// riffRemaining covers everything after the WEBP fourCC, including this
	// first chunk's 8-byte header.
	payloadSpace, ok := saturatingSub(riffRemaining, 8)
	if !ok {
		return nil, fmt.Errorf("forged RIFF chunk length: %d byte(s) cannot hold the first chunk header", riffRemaining)
	}
	if _, err := chunkSpanWithin(payloadSpace, ch.Length); err != nil {
		return nil, err
	}

	switch ch.ChunkType {
	case chunkTypeVP8:
		err = parseWebpSimple(r, md, ch.Length)
	case chunkTypeVP8L:
		err = parseWebpLossless(r, md, ch.Length)
	case chunkTypeVP8X:
		err = parseWebpExtended(r, md, ch.Length, payloadSpace)
	default:
		return nil, fmt.Errorf("unexpected WEBP format: %s", string(ch.ChunkType[:]))
	}
	if err != nil {
		return nil, err
	}

	return md, nil
}

// parseWebpSimple reads the image dimensions from a lossy VP8 bitstream chunk.
//
// The chunk starts with a 3-byte frame tag, followed by the uncompressed
// chunk start code (0x9d012a) and the 14-bit frame width and height
// (RFC 6386, section 9.1).
func parseWebpSimple(r binary.Reader, md *meta.Data, chunkLen uint32) error {
	if chunkLen < 10 {
		return fmt.Errorf("truncated WebP VP8 chunk: length %d is shorter than the frame header", chunkLen)
	}
	// Skip the 3-byte frame tag.
	if err := discard(r, 3); err != nil {
		return err
	}
	var b [7]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return fmt.Errorf("truncated WebP VP8 frame: %w", err)
	}
	if b[0] != 0x9d || b[1] != 0x01 || b[2] != 0x2a {
		return errors.New("corrupted WebP VP8 frame")
	}
	md.PixelWidth = uint32(b[4]&((1<<6)-1))<<8 | uint32(b[3])
	md.PixelHeight = uint32(b[6]&((1<<6)-1))<<8 | uint32(b[5])
	md.BitsPerComponent = bitsPerComponent
	return nil
}
func parseWebpLossless(r binary.Reader, md *meta.Data, chunkLen uint32) error {
	if chunkLen < 5 {
		return fmt.Errorf("truncated WebP VP8L chunk: length %d is shorter than the frame header", chunkLen)
	}
	sig, err := r.ReadByte()
	if err != nil {
		return err
	}
	if sig != 0x2f {
		return errors.New("corrupted lossless WebP")
	}
	// Next 28 bits are width-1 and height-1.
	b0, err := r.ReadByte()
	if err != nil {
		return err
	}
	b1, err := r.ReadByte()
	if err != nil {
		return err
	}
	b2, err := r.ReadByte()
	if err != nil {
		return err
	}
	b3, err := r.ReadByte()
	if err != nil {
		return err
	}

	w := uint32(b0)
	w |= uint32(b1&((1<<6)-1)) << 8
	w &= 0x3FFF

	h := uint32((b1 >> 6) & ((1 << 2) - 1))
	h |= uint32(b2) << 2
	h |= uint32(b3&((1<<4)-1)) << 10
	h &= 0x3FFF

	md.PixelWidth = w + 1
	md.PixelHeight = h + 1
	md.BitsPerComponent = bitsPerComponent
	return nil
}

// parseWebpExtended reads a VP8X chunk and, when the ICC profile flag is set,
// locates the ICCP chunk among the chunks that follow.
//
// Chunks other than ICCP may legally precede it as long as the WebP chunk
// ordering rules are respected. Unknown chunk types and odd-length padding are
// skipped. Every declared length is validated against the remaining RIFF
// container bytes so forged lengths cannot drive unbounded reads or
// allocations.
func parseWebpExtended(r binary.Reader, md *meta.Data, chunkLen uint32, riffRemaining uint32) error {
	if chunkLen != 10 {
		return fmt.Errorf("unexpected VP8X chunk length: %d", chunkLen)
	}
	flags, err := r.ReadByte()
	if err != nil {
		return err
	}
	hasProfile := flags&(1<<5) != 0
	// Next 3 bytes are reserved, skip them.
	for i := 0; i < 3; i++ {
		if _, err = r.ReadByte(); err != nil {
			return err
		}
	}
	// Next 6 bytes are width-1 and height-1.
	w, err := binary.ReadU24Little(r)
	if err != nil {
		return err
	}
	h, err := binary.ReadU24Little(r)
	if err != nil {
		return err
	}
	md.PixelWidth = w + 1
	md.PixelHeight = h + 1
	md.BitsPerComponent = bitsPerComponent

	// riffRemaining counts the space after the VP8X header, including its
	// 10-byte payload. Hand the scan the space available for later chunks.
	remaining, ok := saturatingSub(riffRemaining, 10)
	if !ok {
		return fmt.Errorf("forged RIFF chunk length: VP8X payload overruns the RIFF container")
	}
	return scanChunks(r, remaining, hasProfile, md)
}

// scanChunks walks the RIFF container chunks following a VP8X chunk.
//
// When the ICC profile flag is set, every chunk up to and including the ICCP
// chunk is inspected; unknown chunks and their padding are skipped, while any
// other known chunk appearing before ICCP is an ordering violation. Without
// the flag, an ICCP chunk must not be present at all.
//
// ICC-specific failures are recorded on the metadata rather than returned, so
// the basic dimensions remain usable and the image stream can still be read
// from the beginning. Structural corruption (truncation and forged lengths)
// returns a hard error.
func scanChunks(r binary.Reader, riffRemaining uint32, hasProfile bool, md *meta.Data) error {
	for {
		if riffRemaining < 8 {
			// The declared container size leaves no room for another chunk
			// header. A clean end of stream is expected here; anything still
			// readable would be caught on the next chunk header read.
			if _, err := r.ReadByte(); err != nil {
				break
			}
			return errors.New("truncated WebP chunk header")
		}
		ch, err := readChunkHeader(r)
		if errors.Is(err, io.EOF) {
			// Clean end of stream: the RIFF container holds no more chunks.
			break
		} else if err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) && hasProfile {
				md.SetICCProfileError(fmt.Errorf("truncated WebP chunk header before ICCP chunk: %w", err))
				return nil
			}
			return err
		}
		riffRemaining -= 8

		span, err := chunkSpanWithin(riffRemaining, ch.Length)
		if err != nil {
			if hasProfile && ch.ChunkType == chunkTypeICCP {
				md.SetICCProfileError(err)
				return nil
			}
			return err
		}
		riffRemaining -= span

		if ch.ChunkType == chunkTypeICCP {
			if !hasProfile {
				md.SetICCProfileError(errors.New("ICCP chunk present but the VP8X ICC profile flag is not set"))
				return nil
			}

			data, err := readICCP(r, ch.Length)
			if err != nil {
				md.SetICCProfileError(err)
			} else {
				md.SetICCProfileData(data)
			}
			return nil
		}

		if hasProfile && isKnownChunkType(ch.ChunkType) {
			md.SetICCProfileError(fmt.Errorf("ICCP chunk must precede %s chunk", ch.String()))
			return nil
		}

		// Unknown (or, without the ICC flag, non-ICCP metadata) chunks are
		// legal here: skip the payload and any odd-length padding.
		if err := discard(r, span); err != nil {
			return err
		}
	}

	if hasProfile {
		md.SetICCProfileError(errors.New("ICC profile flag is set but no ICCP chunk was found"))
	}
	return nil
}

// readICCP reads exactly length bytes of ICC profile data incrementally, so a
// truncated stream never drives an allocation based on the untrusted declared
// chunk length. The caller has already validated length against the RIFF
// container bounds.
func readICCP(r binary.Reader, length uint32) ([]byte, error) {
	data := &bytes.Buffer{}
	if _, err := io.CopyN(data, r, int64(length)); err != nil {
		return nil, fmt.Errorf("truncated ICCP chunk: %w", err)
	}
	if length%2 != 0 {
		if err := discard(r, 1); err != nil {
			return nil, fmt.Errorf("missing odd-length padding after ICCP chunk: %w", err)
		}
	}
	return data.Bytes(), nil
}

// isKnownChunkType reports whether fourCC identifies a chunk defined by the
// WebP container specification. Unknown fourCCs are permitted and skipped.
func isKnownChunkType(fourCC [4]byte) bool {
	switch fourCC {
	case chunkTypeVP8,
		chunkTypeVP8L,
		chunkTypeVP8X,
		chunkTypeALPH,
		chunkTypeANIM,
		chunkTypeANMF,
		chunkTypeEXIF,
		chunkTypeXMP:
		return true
	default:
		return false
	}
}

func verifySignature(r binary.Reader) (riffRemaining uint32, err error) {
	ch, err := readChunkHeader(r)
	if err != nil {
		return 0, err
	}
	if ch.ChunkType != chunkTypeRIFF {
		return 0, errors.New("missing RIFF header")
	}
	if ch.Length < 4 {
		return 0, fmt.Errorf("forged RIFF chunk length: %d is shorter than the WEBP signature", ch.Length)
	}
	var fourcc [4]byte
	if _, err := io.ReadFull(r, fourcc[:]); err != nil {
		return 0, err
	}
	if fourcc != webpSignature {
		return 0, errors.New("not a WEBP file")
	}
	return ch.Length - 4, nil
}

// chunkSpanWithin validates that a chunk of the declared payload length fits
// in the bytes remaining in the RIFF container, including the padding byte
// added after odd-length payloads. It returns the total number of container
// bytes occupied by the payload (and padding).
func chunkSpanWithin(remaining, length uint32) (uint32, error) {
	pad := length & 1
	if length > remaining || pad > remaining-length {
		return 0, fmt.Errorf("chunk declares length %d but only %d byte(s) remain in the RIFF container", length, remaining)
	}
	return length + pad, nil
}

func discard(r binary.Reader, length uint32) error {
	if _, err := io.CopyN(io.Discard, r, int64(length)); err != nil {
		return fmt.Errorf("truncated WebP chunk payload: %w", err)
	}
	return nil
}

// saturatingSub returns v-n and true, or 0 and false when n exceeds v,
// avoiding uint32 underflow on untrusted length fields.
func saturatingSub(v, n uint32) (uint32, bool) {
	if v < n {
		return 0, false
	}
	return v - n, true
}
