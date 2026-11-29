package webpmeta

import (
	"fmt"
	"io"

	"github.com/mandykoh/prism/meta/binary"
)

type chunkHeader struct {
	ChunkType [4]byte
	Length    uint32
}

func (ch chunkHeader) String() string {
	return fmt.Sprintf("%c%c%c%c(%d)", ch.ChunkType[0], ch.ChunkType[1], ch.ChunkType[2], ch.ChunkType[3], ch.Length)
}

func readChunkHeader(r binary.Reader) (ch chunkHeader, err error) {
	if _, err := io.ReadFull(r, ch.ChunkType[:]); err != nil {
		if err == io.EOF {
			return ch, err
		}
		return ch, fmt.Errorf("unexpected EOF reading chunk type")
	}

	ch.Length, err = binary.ReadU32Little(r)
	if err != nil {
		return ch, err
	}

	return ch, nil
}
