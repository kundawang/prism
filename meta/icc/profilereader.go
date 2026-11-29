package icc

import (
	"fmt"
	"github.com/mandykoh/prism/meta/binary"
	"io"
	"sort"
	"time"
)

const (
	// maxTagCount is the largest number of tag table entries that will be
	// processed. ICC profiles in the wild have a few dozen tags at most; this
	// bounds the work done for a forged tag count.
	maxTagCount = 4096

	// maxTagDataSize is the largest tag data region that will be read. This
	// prevents a forged profile size or tag offset from causing an arbitrarily
	// large allocation. Tag data is read incrementally, so memory use is also
	// bounded by the amount of data actually present.
	maxTagDataSize = 128 << 20

	// tagDataReadChunkSize is the increment in which tag data is read. Buffers
	// grow with the amount of data actually read rather than the claimed size.
	tagDataReadChunkSize = 32 * 1024
)

type ProfileReader struct {
	reader binary.Reader
}

func (pr *ProfileReader) ReadProfile() (p *Profile, err error) {
	defer func() {
		if r := recover(); r != nil {
			p = nil
			err = fmt.Errorf("panic while parsing ICC profile: %v", r)
		}
	}()

	profile := newProfile()

	err = pr.readHeader(&profile.Header)
	if err != nil {
		return nil, err
	}

	err = pr.readTagTable(&profile.TagTable, profile.Header.ProfileSize)
	if err != nil {
		return nil, err
	}

	return profile, nil
}

func (pr *ProfileReader) readDateTimeNumber() (result time.Time, err error) {
	year, err := binary.ReadU16Big(pr.reader)
	if err != nil {
		return
	}

	month, err := binary.ReadU16Big(pr.reader)
	if err != nil {
		return
	}

	day, err := binary.ReadU16Big(pr.reader)
	if err != nil {
		return
	}

	hour, err := binary.ReadU16Big(pr.reader)
	if err != nil {
		return
	}

	minute, err := binary.ReadU16Big(pr.reader)
	if err != nil {
		return
	}

	second, err := binary.ReadU16Big(pr.reader)
	if err != nil {
		return
	}

	return time.Date(int(year), time.Month(month), int(day), int(hour), int(minute), int(second), 0, time.UTC), nil
}

func (pr *ProfileReader) readHeader(header *Header) error {
	var err error

	header.ProfileSize, err = binary.ReadU32Big(pr.reader)
	if err != nil {
		return err
	}

	value, err := binary.ReadU32Big(pr.reader)
	if err != nil {
		return err
	}
	header.PreferredCMM = Signature(value)

	header.Version.Major, err = pr.reader.ReadByte()
	if err != nil {
		return err
	}
	header.Version.MinorAndRev, err = pr.reader.ReadByte()
	if err != nil {
		return err
	}

	// Reserved bytes in version field
	_, err = pr.reader.ReadByte()
	if err != nil {
		return err
	}
	_, err = pr.reader.ReadByte()
	if err != nil {
		return err
	}

	value, err = binary.ReadU32Big(pr.reader)
	if err != nil {
		return err
	}
	header.DeviceClass = DeviceClass(value)

	value, err = binary.ReadU32Big(pr.reader)
	if err != nil {
		return err
	}
	header.DataColorSpace = ColorSpace(value)

	value, err = binary.ReadU32Big(pr.reader)
	if err != nil {
		return err
	}
	header.ProfileConnectionSpace = ColorSpace(value)

	header.CreatedAt, err = pr.readDateTimeNumber()
	if err != nil {
		return err
	}

	value, err = binary.ReadU32Big(pr.reader)
	if err != nil {
		return err
	}
	if s := Signature(value); s != ProfileFileSignature {
		return fmt.Errorf("invalid profile file signature %s", s)
	}

	value, err = binary.ReadU32Big(pr.reader)
	if err != nil {
		return err
	}
	header.PrimaryPlatform = PrimaryPlatform(value)

	value, err = binary.ReadU32Big(pr.reader)
	if err != nil {
		return err
	}
	header.Embedded = (value >> 31) != 0
	header.DependsOnEmbeddedData = (value>>30)&1 != 0

	value, err = binary.ReadU32Big(pr.reader)
	if err != nil {
		return err
	}
	header.DeviceManufacturer = Signature(value)

	value, err = binary.ReadU32Big(pr.reader)
	if err != nil {
		return err
	}
	header.DeviceModel = Signature(value)

	header.DeviceAttributes, err = binary.ReadU64Big(pr.reader)
	if err != nil {
		return err
	}

	value, err = binary.ReadU32Big(pr.reader)
	if err != nil {
		return err
	}
	header.RenderingIntent = RenderingIntent(value)

	for i := 0; i < 3; i++ {
		header.PCSIlluminant[i], err = binary.ReadU32Big(pr.reader)
		if err != nil {
			return err
		}
	}

	value, err = binary.ReadU32Big(pr.reader)
	if err != nil {
		return err
	}
	header.ProfileCreator = Signature(value)

	bytesRead, err := pr.reader.Read(header.ProfileID[:])
	if err != nil {
		return err
	}
	if bytesRead < len(header.ProfileID) {
		return fmt.Errorf("unexpected EOF when reading profile ID")
	}

	// 28 reserved bytes
	for i := 0; i < 28/4; i++ {
		if _, err = binary.ReadU32Big(pr.reader); err != nil {
			return err
		}
	}

	return nil
}

// readTagTable reads and validates the tag table. profileSize is the total
// length declared in the profile header; the tag table and every tag's data
// range must fit within it.
func (pr *ProfileReader) readTagTable(tagTable *TagTable, profileSize uint32) error {
	const tagTableOffset = 128
	const tagTableHeaderSize = 4
	const tagEntrySize = 12

	tagCount, err := binary.ReadU32Big(pr.reader)
	if err != nil {
		return err
	}

	if tagCount > maxTagCount {
		return fmt.Errorf("tag count %d exceeds maximum supported tag count (%d)", tagCount, maxTagCount)
	}

	// The tag table (count field plus index entries) must itself fit within the
	// declared profile size. Use 64-bit arithmetic so a forged count cannot
	// wrap around the address space.
	tagTableEnd := uint64(tagTableOffset) + tagTableHeaderSize + uint64(tagCount)*tagEntrySize

	type tagIndexEntry struct {
		signature Signature
		offset    uint32
		size      uint32
	}
	tagIndex := make([]tagIndexEntry, 0, tagCount)
	seenSignatures := make(map[Signature]struct{}, tagCount)

	for i := uint32(0); i < tagCount; i++ {
		sig, err := binary.ReadU32Big(pr.reader)
		if err != nil {
			return err
		}

		offset, err := binary.ReadU32Big(pr.reader)
		if err != nil {
			return err
		}

		size, err := binary.ReadU32Big(pr.reader)
		if err != nil {
			return err
		}

		signature := Signature(sig)
		if _, ok := seenSignatures[signature]; ok {
			return fmt.Errorf("duplicate tag signature %s in tag table", signature)
		}
		seenSignatures[signature] = struct{}{}

		// Tag data must lie after the tag table and within the declared profile
		// size. Compute the end offset in 64 bits so offset+size cannot wrap.
		// Zero-length tags occupy no range, so their offset is ignored.
		if size != 0 {
			end := uint64(offset) + uint64(size)
			if uint64(offset) < tagTableEnd {
				return fmt.Errorf("tag %s offset %d overlaps tag table ending at offset %d", signature, offset, tagTableEnd)
			}
			if end > uint64(profileSize) {
				return fmt.Errorf("tag %s range [%d, %d) extends beyond declared profile size %d", signature, offset, end, profileSize)
			}
		}

		tagIndex = append(tagIndex, tagIndexEntry{
			signature: signature,
			offset:    offset,
			size:      size,
		})
	}

	// The tag table itself must fit within the declared profile size.
	if tagTableEnd > uint64(profileSize) {
		return fmt.Errorf("tag table with %d entries ends at offset %d, beyond declared profile size %d", tagCount, tagTableEnd, profileSize)
	}

	// Validate that tag data ranges do not partially overlap. Multiple tags are
	// allowed to share the exact same data block (common for e.g. TRC tags), and
	// a range fully contained within another is harmless, but a range that
	// straddles the end of another's data would make the table inconsistent.
	sort.Slice(tagIndex, func(i, j int) bool {
		if tagIndex[i].offset != tagIndex[j].offset {
			return tagIndex[i].offset < tagIndex[j].offset
		}
		return tagIndex[i].size > tagIndex[j].size
	})

	maxTagDataEnd := tagTableEnd
	var maxEndOffset uint64 // Largest end offset seen among preceding non-empty tags.
	var maxEndEntry *tagIndexEntry
	for i := range tagIndex {
		entry := &tagIndex[i]
		if entry.size == 0 {
			continue
		}

		entryEnd := uint64(entry.offset) + uint64(entry.size)
		if maxEndEntry != nil && uint64(entry.offset) < maxEndOffset && entryEnd > maxEndOffset {
			return fmt.Errorf("tag %s data range [%d, %d) partially overlaps tag %s data range [%d, %d)",
				entry.signature, entry.offset, entryEnd,
				maxEndEntry.signature, maxEndEntry.offset, uint64(maxEndEntry.offset)+uint64(maxEndEntry.size))
		}

		if entryEnd > maxTagDataEnd {
			maxTagDataEnd = entryEnd
		}
		if entryEnd > maxEndOffset {
			maxEndOffset = entryEnd
			maxEndEntry = entry
		}
	}

	// The amount of tag data that would be read is bounded both by the profile
	// size and by an absolute limit, so a forged offset cannot trigger an
	// enormous allocation.
	if tagDataSize := maxTagDataEnd - tagTableEnd; tagDataSize > maxTagDataSize {
		return fmt.Errorf("tag data region of %d bytes exceeds maximum supported size (%d)", tagDataSize, maxTagDataSize)
	}

	// Read tag data incrementally, growing the buffer only as bytes are
	// actually received. A forged offset or profile length therefore cannot
	// force an allocation larger than the data that is really present (up to
	// the chunk size). Short reads produce an explicit error.
	tagDataSize := maxTagDataEnd - tagTableEnd
	tagData := make([]byte, 0, minUint64(tagDataSize, tagDataReadChunkSize))
	for uint64(len(tagData)) < tagDataSize {
		chunkSize := minUint64(tagDataSize-uint64(len(tagData)), tagDataReadChunkSize)
		start := len(tagData)
		tagData = append(tagData, make([]byte, chunkSize)...)

		n, err := io.ReadFull(pr.reader, tagData[start:])
		if err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return fmt.Errorf("expected %d bytes of tag data but got %d before end of file", tagDataSize, uint64(start)+uint64(n))
			}
			return fmt.Errorf("error reading tag data: %w", err)
		}
	}

	for _, entry := range tagIndex {
		if entry.size == 0 {
			tagTable.add(entry.signature, []byte{})
			continue
		}

		start := uint64(entry.offset) - tagTableEnd
		end := start + uint64(entry.size)
		tagTable.add(entry.signature, tagData[start:end])
	}

	return nil
}

func minUint64(a, b uint64) uint64 {
	if a < b {
		return a
	}
	return b
}

func NewProfileReader(r binary.Reader) *ProfileReader {
	return &ProfileReader{
		reader: r,
	}
}
