package icc

import (
	"bytes"
	"fmt"
	"github.com/mandykoh/prism/meta/binary"
)

type TextDescription struct {
	ASCII string
}

func parseTextDescription(data []byte) (TextDescription, error) {
	desc := TextDescription{}

	reader := bytes.NewReader(data)

	sig, err := binary.ReadU32Big(reader)
	if err != nil {
		return desc, err
	}
	if s := Signature(sig); s != DescSignature {
		return desc, fmt.Errorf("expected %v but got %v", DescSignature, s)
	}

	// Reserved field
	_, err = binary.ReadU32Big(reader)
	if err != nil {
		return desc, err
	}

	asciiCount, err := binary.ReadU32Big(reader)
	if err != nil {
		return desc, err
	}

	// The ASCII string includes a terminating null byte, so the count must be
	// at least one and its contents must fit within the remaining tag data. The
	// comparison is done in 64 bits so a forged (or zero) count cannot wrap into
	// an enormous allocation.
	if asciiCount == 0 {
		return desc, fmt.Errorf("invalid ASCII description length 0")
	}
	if asciiLength := uint64(asciiCount - 1); asciiLength > uint64(reader.Len()) {
		return desc, fmt.Errorf("ASCII description length %d exceeds remaining tag data (%d bytes)", asciiLength, reader.Len())
	}

	asciiBytes := make([]byte, asciiCount-1)
	for i := 0; i < len(asciiBytes); i++ {
		asciiBytes[i], err = reader.ReadByte()
		if err != nil {
			return desc, err
		}
	}

	// Skip terminating null
	_, err = reader.ReadByte()
	if err != nil {
		return desc, err
	}

	desc.ASCII = string(asciiBytes)

	return desc, nil
}
