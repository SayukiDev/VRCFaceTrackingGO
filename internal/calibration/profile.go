package calibration

import (
	"encoding/json"
	"math"

	"github.com/SayukiDev/VRCFaceTrackingGO/internal/mixer"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// Sample is one value per calibration channel. It is stored as an object
// keyed by channel name; names missing from a file are zero and unknown
// names are ignored.
type Sample [mixer.ChannelCount]float32

func (s Sample) MarshalJSON() ([]byte, error) {
	m := make(map[string]float32, len(s))
	for ch, v := range s {
		m[ChannelName(ch)] = v
	}
	return json.Marshal(m)
}

func (s *Sample) UnmarshalJSON(data []byte) error {
	var m map[string]float32
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	*s = Sample{}
	for name, v := range m {
		if ch, ok := channelByName[name]; ok && !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0) {
			s[ch] = v
		}
	}
	return nil
}

// SampleOf reads the calibration channels of one frame.
func SampleOf(d *tracking.TrackingData) Sample {
	var s Sample
	for i := range d.Shapes {
		s[i] = d.Shapes[i].Weight
	}
	s[mixer.ChannelOpennessLeft] = d.Eye.Left.Openness
	s[mixer.ChannelOpennessRight] = d.Eye.Right.Openness
	return s
}

const profileVersion = 1

// Profile is what one user recorded with one module.
type Profile struct {
	Version int `json:"version"`
	// Poses holds the recorded input of each pose by Pose.ID.
	Poses map[string]Sample `json:"poses"`
}

// Decode reads a stored profile. Poses this version does not know are
// dropped.
func Decode(data []byte) (Profile, error) {
	var p Profile
	if err := json.Unmarshal(data, &p); err != nil {
		return Profile{}, err
	}
	for id := range p.Poses {
		if !Known(id) {
			delete(p.Poses, id)
		}
	}
	return p, nil
}

// Encode returns the profile as it is stored.
func (p Profile) Encode() ([]byte, error) {
	p.Version = profileVersion
	if p.Poses == nil {
		p.Poses = map[string]Sample{}
	}
	return json.MarshalIndent(p, "", "  ")
}

// With returns a copy of the profile with one pose replaced.
func (p Profile) With(id string, s Sample) Profile {
	poses := make(map[string]Sample, len(p.Poses)+1)
	for k, v := range p.Poses {
		poses[k] = v
	}
	poses[id] = s
	return Profile{Version: profileVersion, Poses: poses}
}

// Without returns a copy of the profile with one pose removed. Removing
// Neutral removes every pose, as the others are measured against it.
func (p Profile) Without(id string) Profile {
	poses := make(map[string]Sample, len(p.Poses))
	if id != Neutral {
		for k, v := range p.Poses {
			if k != id {
				poses[k] = v
			}
		}
	}
	return Profile{Version: profileVersion, Poses: poses}
}
