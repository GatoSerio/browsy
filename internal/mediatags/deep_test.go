package mediatags

import (
	"encoding/binary"
	"errors"
	"testing"
)

// nestedBoxes makes "trak" boxes one inside another.
func nestedBoxes(n int) []byte {
	b := make([]byte, 0, n*8)
	for i := range n {
		b = binary.BigEndian.AppendUint32(b, uint32((n-i)*8))
		b = append(b, "trak"...)
	}
	return b
}

func TestDeepBoxes(t *testing.T) {
	deep := nestedBoxes(1_000_000)
	if _, err := mp4Bones(deep); !errors.Is(err, ErrOdd) {
		t.Fatal(err)
	}
	if err := eachChunk(deep, func(at uint64) (uint64, error) { return at, nil }); !errors.Is(err, ErrOdd) {
		t.Fatal(err)
	}
	if _, err := mp4Bones(nestedBoxes(4)); err != nil {
		t.Fatal(err)
	}
}
