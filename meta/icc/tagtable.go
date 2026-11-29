package icc

import (
	"bytes"
	"fmt"
	"github.com/mandykoh/prism/meta/binary"
)

type TagTable struct {
	entries map[Signature][]byte
}

func (t *TagTable) add(sig Signature, data []byte) {
	t.entries[sig] = data
}

// get returns the data for the tag with the specified signature, and whether
// the tag exists.
func (t *TagTable) get(sig Signature) ([]byte, bool) {
	data, ok := t.entries[sig]
	return data, ok
}

// contains returns whether a tag with the specified signature exists.
func (t *TagTable) contains(sig Signature) bool {
	_, ok := t.entries[sig]
	return ok
}

func (t *TagTable) getProfileDescription() (string, error) {
	data := t.entries[DescSignature]

	sig, err := binary.ReadU32Big(bytes.NewReader(data))
	if err != nil {
		return "", err
	}

	switch Signature(sig) {

	case DescSignature:
		desc, err := parseTextDescription(data)
		if err != nil {
			return "", err
		}
		return desc.ASCII, nil

	case MultiLocalisedUnicodeSignature:
		mluc, err := parseMultiLocalisedUnicode(data)
		if err != nil {
			return "", err
		}
		if enUS := mluc.getStringForLanguage([2]byte{'e', 'n'}); enUS != "" {
			return enUS, nil
		}
		return mluc.getAnyString(), nil

	default:
		return "", fmt.Errorf("unknown profile description type (%v)", Signature(sig))
	}
}

func emptyTagTable() TagTable {
	return TagTable{
		entries: make(map[Signature][]byte),
	}
}
