package icc

import (
	"bufio"
	"bytes"
	"fmt"
	"github.com/mandykoh/prism/meta/binary"
	"io"
	"math/rand"
	"os"
	"path"
	"strings"
	"testing"
)

// testHeaderBytes returns a syntactically valid 128-byte ICC header with the
// specified declared profile size.
func testHeaderBytes(profileSize uint32) []byte {
	buf := &bytes.Buffer{}

	_ = binary.WriteU32Big(buf, profileSize)
	_, _ = buf.Write([]byte{'t', 'e', 's', 't'})                 // Preferred CMM
	_, _ = buf.Write([]byte{4, 0, 0, 0})                         // Version
	_, _ = buf.Write([]byte{'t', 'e', 's', 't'})                 // Device class
	_, _ = buf.Write([]byte{'R', 'G', 'B', ' '})                 // Data colour space
	_, _ = buf.Write([]byte{'X', 'Y', 'Z', ' '})                 // Profile connection space
	_, _ = buf.Write([]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}) // Creation date/time
	_, _ = buf.Write([]byte{'a', 'c', 's', 'p'})                 // Profile signature
	_, _ = buf.Write([]byte{'t', 'e', 's', 't'})                 // Primary platform
	_, _ = buf.Write([]byte{0, 0, 0, 0})                         // Profile flags
	_, _ = buf.Write([]byte{0, 0, 0, 0})                         // Device manufacturer
	_, _ = buf.Write([]byte{0, 0, 0, 0})                         // Device model
	_, _ = buf.Write([]byte{0, 0, 0, 0, 0, 0, 0, 0})             // Device attributes
	_, _ = buf.Write([]byte{0, 0, 0, 0})                         // Rendering intent
	_, _ = buf.Write([]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}) // PCS illuminant
	_, _ = buf.Write([]byte{0, 0, 0, 0})                         // Profile creator
	_, _ = buf.Write(make([]byte, 16))                           // Profile ID
	_, _ = buf.Write(make([]byte, 28))                           // Reserved

	return buf.Bytes()
}

// buildTestProfile assembles a header, tag table and (optionally) tag data. Each
// entry is a {signature, offset, size} triple.
func buildTestProfile(profileSize uint32, entries [][3]uint32, tagData []byte) []byte {
	buf := &bytes.Buffer{}
	_, _ = buf.Write(testHeaderBytes(profileSize))
	_ = binary.WriteU32Big(buf, uint32(len(entries)))
	for _, entry := range entries {
		_ = binary.WriteU32Big(buf, entry[0])
		_ = binary.WriteU32Big(buf, entry[1])
		_ = binary.WriteU32Big(buf, entry[2])
	}
	_, _ = buf.Write(tagData)
	return buf.Bytes()
}

// countingReader records the size of the largest single Read request made
// against it, allowing tests to verify allocations are bounded.
type countingReader struct {
	reader     binary.Reader
	maxRequest int
}

func (r *countingReader) Read(p []byte) (int, error) {
	if len(p) > r.maxRequest {
		r.maxRequest = len(p)
	}
	return r.reader.Read(p)
}

func (r *countingReader) ReadByte() (byte, error) {
	return r.reader.ReadByte()
}

func readProfileFromBytes(t *testing.T, data []byte) (*Profile, error) {
	t.Helper()
	return NewProfileReader(bytes.NewReader(data)).ReadProfile()
}

func readProfileFromFile(t *testing.T, data []byte) (*Profile, error) {
	t.Helper()

	f, err := os.CreateTemp(t.TempDir(), "profile-*.icc")
	if err != nil {
		t.Fatalf("Error creating temporary profile file: %v", err)
	}
	defer f.Close()

	if _, err := f.Write(data); err != nil {
		t.Fatalf("Error writing temporary profile file: %v", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatalf("Error seeking temporary profile file: %v", err)
	}

	return NewProfileReader(bufio.NewReader(f)).ReadProfile()
}

func TestProfileReader_TagTableValidation(t *testing.T) {
	const (
		descSig       = uint32(DescSignature)
		cprtSig       = uint32(0x63707274)
		descTagOffset = uint32(128 + 4 + 12)
	)

	// Minimal valid 'desc' tag data: signature, reserved, ASCII count (2), "X"
	// and a terminating null.
	validDescData := []byte{
		0x64, 0x65, 0x73, 0x63,
		0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x02,
		'X', 0x00,
	}

	t.Run("accepts a valid profile", func(t *testing.T) {
		data := buildTestProfile(128+4+12+uint32(len(validDescData)), [][3]uint32{
			{descSig, descTagOffset, uint32(len(validDescData))},
		}, validDescData)

		profile, err := readProfileFromBytes(t, data)
		if err != nil {
			t.Fatalf("Expected success but got error: %v", err)
		}

		desc, err := profile.Description()
		if err != nil {
			t.Fatalf("Expected description but got error: %v", err)
		}
		if desc != "X" {
			t.Errorf("Expected description 'X' but got '%s'", desc)
		}
	})

	t.Run("accepts tags sharing an identical data block", func(t *testing.T) {
		data := buildTestProfile(128+4+24+uint32(len(validDescData)), [][3]uint32{
			{descSig, 128 + 4 + 24, uint32(len(validDescData))},
			{cprtSig, 128 + 4 + 24, uint32(len(validDescData))},
		}, validDescData)

		if _, err := readProfileFromBytes(t, data); err != nil {
			t.Fatalf("Expected shared tag data block to be accepted but got error: %v", err)
		}
	})

	t.Run("rejects a tag offset before the tag table", func(t *testing.T) {
		// Offset 0 points inside the header. The sample ends immediately after
		// the tag table, so any attempt to read based on the forged offset must
		// fail rather than slice or allocate out of range.
		data := buildTestProfile(4096, [][3]uint32{
			{descSig, 0, 16},
		}, nil)

		_, err := readProfileFromBytes(t, data)
		if err == nil {
			t.Fatal("Expected error but operation succeeded")
		}
		if !strings.Contains(err.Error(), "overlaps tag table") {
			t.Errorf("Expected an overlap error but got: %v", err)
		}
	})

	t.Run("rejects a tag range past the declared profile size", func(t *testing.T) {
		// The tag ends beyond the declared profile size (and beyond EOF).
		data := buildTestProfile(200, [][3]uint32{
			{descSig, descTagOffset, 64},
		}, nil)

		_, err := readProfileFromBytes(t, data)
		if err == nil {
			t.Fatal("Expected error but operation succeeded")
		}
		if !strings.Contains(err.Error(), "beyond declared profile size") {
			t.Errorf("Expected a bounds error but got: %v", err)
		}
	})

	t.Run("rejects a short tag data read", func(t *testing.T) {
		// Declared size and offset are consistent, but the file is truncated so
		// the tag data cannot actually be read.
		data := buildTestProfile(4096, [][3]uint32{
			{descSig, descTagOffset, 64},
		}, nil)

		_, err := readProfileFromBytes(t, data)
		if err == nil {
			t.Fatal("Expected error but operation succeeded")
		}
		if !strings.Contains(err.Error(), "before end of file") {
			t.Errorf("Expected an unexpected-EOF error but got: %v", err)
		}
	})

	t.Run("rejects offset+size overflow without a large allocation", func(t *testing.T) {
		// offset+size wraps around when computed in 32 bits. This must be
		// detected rather than wrapping to a small value.
		data := buildTestProfile(0xFFFFFFFF, [][3]uint32{
			{descSig, 0xFFFFFFF0, 0x20},
		}, nil)

		_, err := readProfileFromBytes(t, data)
		if err == nil {
			t.Fatal("Expected error but operation succeeded")
		}
		if !strings.Contains(err.Error(), "beyond declared profile size") {
			t.Errorf("Expected a bounds error but got: %v", err)
		}
	})

	t.Run("bounds memory for a large claimed tag data region", func(t *testing.T) {
		// The claimed tag is 1 MiB but the file ends right after the tag table.
		// Reading must fail after a bounded number of bytes rather than
		// allocating the claimed size.
		data := buildTestProfile(1<<21, [][3]uint32{
			{descSig, descTagOffset, 1 << 20},
		}, nil)

		counting := &countingReader{reader: bytes.NewReader(data)}
		_, err := NewProfileReader(counting).ReadProfile()
		if err == nil {
			t.Fatal("Expected error but operation succeeded")
		}
		if counting.maxRequest > tagDataReadChunkSize {
			t.Errorf("Expected read requests of at most %d bytes but saw %d", tagDataReadChunkSize, counting.maxRequest)
		}
	})

	t.Run("rejects a huge tag count", func(t *testing.T) {
		data := buildTestProfile(0xFFFFFFFF, nil, nil)
		// Overwrite the zero tag count with a forged huge count.
		copy(data[128:132], []byte{0xFF, 0xFF, 0xFF, 0xFF})

		_, err := readProfileFromBytes(t, data)
		if err == nil {
			t.Fatal("Expected error but operation succeeded")
		}
		if !strings.Contains(err.Error(), "exceeds maximum supported tag count") {
			t.Errorf("Expected a tag count error but got: %v", err)
		}
	})

	t.Run("rejects duplicate tag signatures", func(t *testing.T) {
		data := buildTestProfile(1024, [][3]uint32{
			{descSig, 128 + 4 + 24, 4},
			{descSig, 128 + 4 + 24 + 4, 4},
		}, nil)

		_, err := readProfileFromBytes(t, data)
		if err == nil {
			t.Fatal("Expected error but operation succeeded")
		}
		if !strings.Contains(err.Error(), "duplicate tag signature") {
			t.Errorf("Expected a duplicate signature error but got: %v", err)
		}
	})

	t.Run("rejects partially overlapping tag data ranges", func(t *testing.T) {
		data := buildTestProfile(1024, [][3]uint32{
			{descSig, 128 + 4 + 24, 16},
			{cprtSig, 128 + 4 + 24 + 8, 16},
		}, nil)

		_, err := readProfileFromBytes(t, data)
		if err == nil {
			t.Fatal("Expected error but operation succeeded")
		}
		if !strings.Contains(err.Error(), "partially overlaps") {
			t.Errorf("Expected an overlap error but got: %v", err)
		}
	})

	t.Run("sequential and file readers agree", func(t *testing.T) {
		cases := []struct {
			name string
			data []byte
		}{
			{
				name: "valid profile",
				data: buildTestProfile(128+4+12+uint32(len(validDescData)), [][3]uint32{
					{descSig, descTagOffset, uint32(len(validDescData))},
				}, validDescData),
			},
			{
				name: "tag before header",
				data: buildTestProfile(4096, [][3]uint32{
					{descSig, 0, 16},
				}, nil),
			},
			{
				name: "tag past end of file",
				data: buildTestProfile(4096, [][3]uint32{
					{descSig, descTagOffset, 64},
				}, nil),
			},
		}

		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				seqProfile, seqErr := readProfileFromBytes(t, c.data)
				fileProfile, fileErr := readProfileFromFile(t, c.data)

				if (seqErr == nil) != (fileErr == nil) {
					t.Fatalf("Sequential reader error (%v) differs from file reader error (%v)", seqErr, fileErr)
				}
				if seqErr != nil {
					if seqErr.Error() != fileErr.Error() {
						t.Errorf("Sequential reader error '%v' differs from file reader error '%v'", seqErr, fileErr)
					}
					return
				}

				seqDesc, seqDescErr := seqProfile.Description()
				fileDesc, fileDescErr := fileProfile.Description()
				if (seqDescErr == nil) != (fileDescErr == nil) {
					t.Fatalf("Sequential reader description error (%v) differs from file reader description error (%v)", seqDescErr, fileDescErr)
				}
				if seqDesc != fileDesc {
					t.Errorf("Sequential reader description '%s' differs from file reader description '%s'", seqDesc, fileDesc)
				}
			})
		}
	})
}

func TestProfileReader(t *testing.T) {
	var profileSize uint32
	var profileID [16]byte
	var reservedBytes [28]byte

	loadTestProfile := func(profileFileName string) (*Profile, error) {
		profileFile, err := os.Open(path.Join("../../test-profiles", profileFileName))
		if err != nil {
			return nil, fmt.Errorf("error opening '%s': %w", profileFileName, err)
		}

		defer profileFile.Close()

		reader := NewProfileReader(bufio.NewReader(profileFile))
		return reader.ReadProfile()
	}

	writeHeader := func(w io.Writer, profileSig [4]byte) {
		profileSize = uint32(rand.Int31())
		_ = binary.WriteU32Big(w, profileSize)

		_, _ = w.Write([]byte{'t', 'e', 's', 't'})                 // Preferred CMM
		_, _ = w.Write([]byte{4, 0, 0, 0})                         // Version
		_, _ = w.Write([]byte{'t', 'e', 's', 't'})                 // Device class
		_, _ = w.Write([]byte{'R', 'G', 'B', ' '})                 // Data colour space
		_, _ = w.Write([]byte{'X', 'Y', 'Z', ' '})                 // Profile connection space
		_, _ = w.Write([]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}) // Creation date/time
		_, _ = w.Write(profileSig[:])                              // Profile signature
		_, _ = w.Write([]byte{'t', 'e', 's', 't'})                 // Primary platform
		_, _ = w.Write([]byte{0, 0, 0, 0})                         // Profile flags
		_, _ = w.Write([]byte{0, 0, 0, 0})                         // Device manufacturer
		_, _ = w.Write([]byte{0, 0, 0, 0})                         // Device model
		_, _ = w.Write([]byte{0, 0, 0, 0, 0, 0, 0, 0})             // Device attributes
		_, _ = w.Write([]byte{0, 0, 0, 0})                         // Rendering intent
		_, _ = w.Write([]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}) // PCS illuminant
		_, _ = w.Write([]byte{0, 0, 0, 0})                         // Profile creator
		_, _ = w.Write(profileID[:])
		_, _ = w.Write(reservedBytes[:])
	}

	writeTagTable := func(w io.Writer, tags map[[4]byte][]byte) {
		_ = binary.WriteU32Big(w, uint32(len(tags)))

		offset := 128 + 4 + len(tags)*12

		tagTableData := &bytes.Buffer{}

		for tagSig, tagData := range tags {
			_, _ = w.Write(tagSig[:])
			_ = binary.WriteU32Big(w, uint32(offset))
			_ = binary.WriteU32Big(w, uint32(len(tagData)))
			offset += len(tagData)

			_, _ = tagTableData.Write(tagData)
		}

		_, _ = w.Write(tagTableData.Bytes())
	}

	t.Run("readHeader()", func(t *testing.T) {

		t.Run("parses valid header successfully", func(t *testing.T) {
			headerData := &bytes.Buffer{}
			writeHeader(headerData, [4]byte{'a', 'c', 's', 'p'})
			pr := NewProfileReader(headerData)

			header := Header{}
			err := pr.readHeader(&header)
			if err != nil {
				t.Fatalf("Expected success but got error: %v", err)
			}

			if expected, actual := profileSize, header.ProfileSize; expected != actual {
				t.Errorf("Expected profile size of %d but got %d", expected, actual)
			}
			if expected, actual := profileID, header.ProfileID; expected != actual {
				t.Errorf("Expected profile ID %v but got %v", expected, actual)
			}
		})

		t.Run("returns error with invalid profile signature", func(t *testing.T) {
			headerData := &bytes.Buffer{}
			writeHeader(headerData, [4]byte{'b', 'a', 'd', '!'})
			pr := NewProfileReader(headerData)

			header := Header{}
			err := pr.readHeader(&header)
			if err == nil {
				t.Errorf("Expected an error but succeeded")
			} else if expected, actual := "invalid profile file signature 'bad!'", err.Error(); expected != actual {
				t.Errorf("Expected error '%s' but got '%s'", expected, actual)
			}
		})
	})

	t.Run("ReadProfile()", func(t *testing.T) {

		t.Run("returns an error when header parsing fails", func(t *testing.T) {
			profileData := &bytes.Buffer{}
			writeHeader(profileData, [4]byte{'b', 'a', 'd', '!'})
			writeTagTable(profileData, map[[4]byte][]byte{
				[4]byte{'t', 'e', 's', 't'}: {},
			})

			reader := NewProfileReader(profileData)
			_, err := reader.ReadProfile()

			if err == nil {
				t.Errorf("Expected error but operation succeeded")
			} else if expected, actual := "invalid profile file signature 'bad!'", err.Error(); expected != actual {
				t.Errorf("Expected error '%s' but got '%s'", expected, actual)
			}
		})

		t.Run("returns an error when tag table parsing fails", func(t *testing.T) {
			profileData := &bytes.Buffer{}
			writeHeader(profileData, [4]byte{'a', 'c', 's', 'p'})

			_, _ = profileData.Write([]byte{
				0x00, 0x00, 0x00, 0x01, // Tag count
			})

			reader := NewProfileReader(profileData)
			_, err := reader.ReadProfile()

			if err == nil {
				t.Errorf("Expected error but operation succeeded")
			} else if expected, actual := "EOF", err.Error(); expected != actual {
				t.Errorf("Expected error '%s' but got '%s'", expected, actual)
			}
		})

		t.Run("successfully reads profile descriptions", func(t *testing.T) {
			cases := []struct {
				ProfileFileName     string
				ExpectedDescription string
			}{
				{ProfileFileName: "display-p3-v4-with-v2-desc.icc", ExpectedDescription: "Display P3"},
			}

			for _, c := range cases {
				profile, err := loadTestProfile(c.ProfileFileName)
				if err != nil {
					t.Errorf("Error reading profile '%s', %v", c.ProfileFileName, err)
					continue
				}

				desc, err := profile.Description()
				if err != nil {
					t.Errorf("Error reading profile description from '%s': %v", c.ProfileFileName, err)
					continue
				}

				if desc != c.ExpectedDescription {
					t.Errorf("Expected description '%s' for profile '%s' but got '%s'", c.ExpectedDescription, c.ProfileFileName, desc)
				}
			}
		})
	})
}

// FuzzReadTagTable feeds arbitrary bytes into readTagTable directly. This
// bypasses the panic recovery in ReadProfile so that any panic, out-of-range
// slice, or unbounded allocation is reported as a test failure. The profile
// size is also derived from the input tail so forged offsets and sizes are
// exercised.
func FuzzReadTagTable(f *testing.F) {
	f.Add(buildTestProfile(128+4+12+14, [][3]uint32{
		{uint32(DescSignature), 128 + 4 + 12, 14},
	}, []byte{
		0x64, 0x65, 0x73, 0x63, 0, 0, 0, 0, 0, 0, 0, 2, 'X', 0,
	}))
	f.Add(buildTestProfile(0xFFFFFFFF, [][3]uint32{
		{uint32(DescSignature), 0xFFFFFFF0, 0x20},
	}, nil))
	f.Add(buildTestProfile(4096, [][3]uint32{
		{uint32(DescSignature), 0, 16},
	}, nil))

	f.Fuzz(func(t *testing.T, data []byte) {
		// Derive a profile size from the last 4 bytes so the fuzzer can explore
		// the interaction between declared length and tag ranges without
		// needing a fully valid header.
		var profileSize uint32
		if len(data) >= 4 {
			profileSize = uint32(data[len(data)-4])<<24 |
				uint32(data[len(data)-3])<<16 |
				uint32(data[len(data)-2])<<8 |
				uint32(data[len(data)-1])
		}

		tagTable := emptyTagTable()
		// Must return without panicking. Errors are expected for malformed input.
		_ = NewProfileReader(bytes.NewReader(data)).readTagTable(&tagTable, profileSize)
	})
}
