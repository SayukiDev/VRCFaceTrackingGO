// Package chime plays the short sounds that tell the user how far a
// calibration recording is while they cannot look at the screen. The
// sounds are generated here and played through the system, as the web
// view cannot be relied on for audio (WebKitGTK needs GStreamer plugins
// that are often missing).
package chime

import (
	"bytes"
	"encoding/binary"
	"math"
)

// Cue is one sound.
type Cue int

const (
	// Tick marks one second of countdown.
	Tick Cue = iota
	// Start marks the beginning of the recording.
	Start
	// Done marks a recording that was saved.
	Done

	cueCount
)

func (c Cue) String() string {
	switch c {
	case Tick:
		return "tick"
	case Start:
		return "start"
	default:
		return "done"
	}
}

const (
	sampleRate = 44100
	amplitude  = 0.3
	// fade is the ramp at both ends of a tone, which avoids clicks.
	fadeSec = 0.01
)

// note is a sine tone, or silence when hz is 0.
type note struct {
	hz float64
	ms int
}

var scores = [cueCount][]note{
	Tick:  {{660, 120}},
	Start: {{990, 300}},
	Done:  {{880, 130}, {0, 30}, {1320, 260}},
}

// wavs holds every cue as a complete WAV file.
var wavs = func() (out [cueCount][]byte) {
	for c, score := range scores {
		out[c] = wav(score)
	}
	return
}()

// wav renders notes as 16 bit mono PCM in a WAV container.
func wav(notes []note) []byte {
	var pcm []int16
	for _, n := range notes {
		count := sampleRate * n.ms / 1000
		fade := int(fadeSec * sampleRate)
		for i := range count {
			var v float64
			if n.hz > 0 {
				env := min(1, float64(i)/float64(fade), float64(count-1-i)/float64(fade))
				v = amplitude * env * math.Sin(2*math.Pi*n.hz*float64(i)/sampleRate)
			}
			pcm = append(pcm, int16(v*math.MaxInt16))
		}
	}
	// Players may cut the very end off; a little silence keeps the tone whole.
	pcm = append(pcm, make([]int16, sampleRate/20)...)

	const headerSize = 44
	data := len(pcm) * 2
	var b bytes.Buffer
	le := binary.LittleEndian
	b.WriteString("RIFF")
	_ = binary.Write(&b, le, uint32(headerSize-8+data))
	b.WriteString("WAVEfmt ")
	_ = binary.Write(&b, le, uint32(16))           // fmt chunk size
	_ = binary.Write(&b, le, uint16(1))            // PCM
	_ = binary.Write(&b, le, uint16(1))            // mono
	_ = binary.Write(&b, le, uint32(sampleRate))   // sample rate
	_ = binary.Write(&b, le, uint32(sampleRate*2)) // byte rate
	_ = binary.Write(&b, le, uint16(2))            // block align
	_ = binary.Write(&b, le, uint16(16))           // bits per sample
	b.WriteString("data")
	_ = binary.Write(&b, le, uint32(data))
	_ = binary.Write(&b, le, pcm)
	return b.Bytes()
}

// Play starts a cue and returns at once. It reports why nothing can be
// played; problems of the player itself are not reported.
func Play(c Cue) error {
	if c < 0 || c >= cueCount {
		return nil
	}
	return play(c)
}
