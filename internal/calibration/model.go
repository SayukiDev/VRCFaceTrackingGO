package calibration

import "github.com/SayukiDev/VRCFaceTrackingGO/internal/mixer"

const (
	// minPoseNorm is the squared distance from neutral a recorded pose
	// needs to be told apart from noise.
	minPoseNorm = 0.0025
	// minDelta is the smallest reference change worth writing.
	minDelta = 0.03
)

// Build turns a profile into the model the mixer applies. It returns nil
// while the profile cannot correct anything: without a neutral face, or
// without any other usable pose.
func Build(p Profile) *mixer.Model {
	neutral, ok := p.Poses[Neutral]
	if !ok {
		return nil
	}
	m := &mixer.Model{Neutral: neutral}
	m.Base[mixer.ChannelOpennessLeft] = 1
	m.Base[mixer.ChannelOpennessRight] = 1

	for _, region := range []mixer.Region{mixer.RegionEyes, mixer.RegionBrows, mixer.RegionMouth} {
		r := mixer.ModelRegion{Region: region}
		for ch := range mixer.ChannelCount {
			if regionOf(ch) == region {
				r.Inputs = append(r.Inputs, ch)
			}
		}

		// The poses of this region the user recorded clearly enough.
		type anchor struct {
			dir  []float32
			norm float32
			ref  Sample
		}
		var anchors []anchor
		for _, pose := range Poses {
			sample, recorded := p.Poses[pose.ID]
			if !recorded || !inRegion(pose, region) {
				continue
			}
			a := anchor{ref: reference[pose.ID]}
			for _, ch := range r.Inputs {
				v := sample[ch] - neutral[ch]
				a.dir = append(a.dir, v)
				a.norm += v * v
			}
			if a.norm >= minPoseNorm {
				anchors = append(anchors, a)
			}
		}

		// Only channels one of those poses moves are written; the rest
		// keep the module's values.
		for _, ch := range r.Inputs {
			if passThrough(ch) {
				continue
			}
			for _, a := range anchors {
				if a.ref[ch] >= minDelta || a.ref[ch] <= -minDelta {
					r.Outputs = append(r.Outputs, ch)
					break
				}
			}
		}
		if len(r.Outputs) == 0 {
			continue
		}
		for _, a := range anchors {
			delta := make([]float32, len(r.Outputs))
			for j, ch := range r.Outputs {
				delta[j] = a.ref[ch]
			}
			r.Anchors = append(r.Anchors, mixer.Anchor{Dir: a.dir, Norm: a.norm, Delta: delta})
		}
		m.Regions = append(m.Regions, r)
	}
	if len(m.Regions) == 0 {
		return nil
	}
	return m
}

func inRegion(p Pose, region mixer.Region) bool {
	for _, r := range p.Regions {
		if r == region {
			return true
		}
	}
	return false
}
