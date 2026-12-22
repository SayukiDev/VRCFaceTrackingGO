package calibration

import (
	_ "embed"
	"encoding/json"
	"strings"

	"github.com/SayukiDev/VRCFaceTrackingGO/internal/mixer"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// reference.json holds, for every pose, how far each channel should be
// from the relaxed face. It is Pinch's templates/standard.json (one
// person's face in Meta's 70 face tracking weights) converted to Unified
// Expressions the way the modules convert that data.
//
//go:embed reference.json
var referenceJSON []byte

// reference is the target of every pose: reference.json with the
// recorded person's quirks removed by idealize.
var reference = func() map[string]Sample {
	var file struct {
		Poses map[string]Sample `json:"poses"`
	}
	if err := json.Unmarshal(referenceJSON, &file); err != nil {
		panic("calibration: reference.json: " + err.Error())
	}
	for _, p := range Poses {
		if _, ok := file.Poses[p.ID]; !ok && p.ID != Neutral {
			panic("calibration: reference.json lacks pose " + p.ID)
		}
	}
	idealize(file.Poses)
	return file.Poses
}()

// mirrorOf maps every channel to the same channel of the other side of the
// face, or to itself when it has no side.
var mirrorOf = func() [mixer.ChannelCount]int {
	var m [mixer.ChannelCount]int
	for ch := range m {
		name := ChannelName(ch)
		var other string
		switch {
		case strings.HasSuffix(name, "Left"):
			other = strings.TrimSuffix(name, "Left") + "Right"
		case strings.HasSuffix(name, "Right"):
			other = strings.TrimSuffix(name, "Right") + "Left"
		}
		m[ch] = ch
		if o, ok := channelByName[other]; ok {
			m[ch] = o
		}
	}
	return m
}()

func mirror(s Sample) Sample {
	var out Sample
	for ch, v := range s {
		out[mirrorOf[ch]] = v
	}
	return out
}

func average(a, b Sample) Sample {
	for ch := range a {
		a[ch] = (a[ch] + b[ch]) / 2
	}
	return a
}

// sided pairs the poses that are each other's mirror image.
var sided = map[string]string{
	"mouthLeft":      "mouthRight",
	"mouthRight":     "mouthLeft",
	"leftEyeClosed":  "rightEyeClosed",
	"rightEyeClosed": "leftEyeClosed",
}

// idealize turns one person's recorded poses into targets for everyone.
func idealize(poses map[string]Sample) {
	// Nobody's face is symmetric, but the target should be: average both
	// sides of every pose, and one sided poses with their mirrored twin.
	out := make(map[string]Sample, len(poses))
	for id, s := range poses {
		if twin, ok := sided[id]; ok {
			out[id] = average(s, mirror(poses[twin]))
		} else {
			out[id] = average(s, mirror(s))
		}
	}
	for id, s := range out {
		poses[id] = s
	}

	set := func(id string, ch int, v float32) {
		s := poses[id]
		s[ch] = v
		poses[id] = s
	}
	const (
		left  = mixer.ChannelOpennessLeft
		right = mixer.ChannelOpennessRight
	)
	// A closed eye is fully closed, and a wink leaves the other eye alone.
	set("eyesClosed", left, -1)
	set("eyesClosed", right, -1)
	set("leftEyeClosed", left, -1)
	set("leftEyeClosed", right, 0)
	set("leftEyeClosed", int(tracking.EyeSquintRight), 0)
	set("rightEyeClosed", right, -1)
	set("rightEyeClosed", left, 0)
	set("rightEyeClosed", int(tracking.EyeSquintLeft), 0)
	// The source barely widened the eyes; ask for the full shape.
	set("eyesWide", int(tracking.EyeWideLeft), 1)
	set("eyesWide", int(tracking.EyeWideRight), 1)
	// Sticking the tongue out does not push the jaw forward.
	set("tongueOut", int(tracking.JawForward), 0)
}
