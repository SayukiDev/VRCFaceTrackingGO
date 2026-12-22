package chime

import (
	"encoding/binary"
	"testing"
)

func TestCuesAreValidWAV(t *testing.T) {
	for c := range cueCount {
		w := wavs[c]
		if len(w) <= 44 || string(w[:4]) != "RIFF" || string(w[8:16]) != "WAVEfmt " || string(w[36:40]) != "data" {
			t.Fatalf("%v: bad header", c)
		}
		if got := binary.LittleEndian.Uint32(w[4:]); int(got) != len(w)-8 {
			t.Errorf("%v: RIFF size %d, file %d", c, got, len(w))
		}
		if got := binary.LittleEndian.Uint32(w[40:]); int(got) != len(w)-44 {
			t.Errorf("%v: data size %d, file %d", c, got, len(w))
		}
		// Loud enough to hear, and starting and ending in silence.
		var peak int16
		for i := 44; i+1 < len(w); i += 2 {
			if v := int16(binary.LittleEndian.Uint16(w[i:])); v > peak {
				peak = v
			}
		}
		if peak < 8000 {
			t.Errorf("%v: peak %d", c, peak)
		}
		if w[44] != 0 || w[45] != 0 || w[len(w)-1] != 0 || w[len(w)-2] != 0 {
			t.Errorf("%v: does not start and end silent", c)
		}
	}
}
