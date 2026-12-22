package mixer

import "github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"

// The calibration works on one vector per frame: every Unified Expression
// followed by the openness of both eyes.
const (
	ChannelOpennessLeft  = int(tracking.ExpressionCount)
	ChannelOpennessRight = ChannelOpennessLeft + 1
	ChannelCount         = ChannelOpennessRight + 1
)

// Region is a part of the face that is matched against its own poses.
type Region int

const (
	RegionEyes Region = iota
	RegionBrows
	RegionMouth
)

// Anchor is one recorded pose of a region.
type Anchor struct {
	// Dir is how the user's input moves from neutral to the pose, one value
	// per ModelRegion.Inputs.
	Dir []float32
	// Norm is the squared length of Dir.
	Norm float32
	// Delta is how the output should move from Model.Base at the full pose,
	// one value per ModelRegion.Outputs.
	Delta []float32
}

// ModelRegion holds the anchors of one region and the channels they read
// and write.
type ModelRegion struct {
	Region  Region
	Inputs  []int
	Outputs []int
	Anchors []Anchor
}

// Model is a calibration ready to apply. It is built outside the mixer and
// never changed after SetCalibration.
type Model struct {
	// Neutral is the user's relaxed face as the module reports it.
	Neutral [ChannelCount]float32
	// Base is what a relaxed face should output.
	Base    [ChannelCount]float32
	Regions []ModelRegion
}

// CalibrationConfig is the persisted state of Calibration.
type CalibrationConfig struct {
	activeState
	// Strength blends between the raw data (0) and the calibrated data (1).
	// The region values scale it per region.
	Strength float32 `json:"strength"`
	Eyes     float32 `json:"eyes"`
	Brows    float32 `json:"brows"`
	Mouth    float32 `json:"mouth"`
}

func DefaultCalibrationConfig() CalibrationConfig {
	return CalibrationConfig{
		activeState: activeState{IsActive: true},
		Strength:    1, Eyes: 1, Brows: 1, Mouth: 1,
	}
}

// Thresholds of the pose match. Squared lengths are in weight units.
const (
	// calibrationRestSize is the squared distance from neutral below which
	// a region counts as relaxed.
	calibrationRestSize = 0.0004
	// calibrationMinTotal is the summed pose weight below which no pose
	// matches.
	calibrationMinTotal = 0.01
	// The best pose fades in between these amounts.
	calibrationFadeStart = 0.05
	calibrationFadeWidth = 0.05
)

type vote struct {
	weight, amount float32
	anchor         *Anchor
}

// Calibration replaces the data of each face region by a blend of reference
// poses, chosen by how close the input is to the poses the user recorded.
// Without a model it leaves the data alone.
type Calibration struct {
	CalibrationConfig

	model *Model
	// Scratch space, reused every frame.
	x, pred []float32
	votes   []vote
}

func (c *Calibration) Name() string { return "Calibration" }
func (c *Calibration) Description() string {
	return "Corrects expressions using the poses you recorded."
}
func (c *Calibration) Priority() Priority { return Preprocessor }

func (c *Calibration) regionStrength(r Region) float32 {
	switch r {
	case RegionEyes:
		return c.Eyes
	case RegionBrows:
		return c.Brows
	default:
		return c.Mouth
	}
}

func (c *Calibration) Mutate(d *tracking.TrackingData) {
	m := c.model
	if m == nil || c.Strength <= 0 {
		return
	}
	var in [ChannelCount]float32
	for i := range d.Shapes {
		in[i] = d.Shapes[i].Weight
	}
	in[ChannelOpennessLeft] = d.Eye.Left.Openness
	in[ChannelOpennessRight] = d.Eye.Right.Openness

	out := in
	for i := range m.Regions {
		r := &m.Regions[i]
		amount := min(1, c.Strength*c.regionStrength(r.Region))
		if amount <= 0 {
			continue
		}
		pred := c.predict(m, r, &in)
		for j, ch := range r.Outputs {
			out[ch] = in[ch] + (pred[j]-in[ch])*amount
		}
	}

	for i := range d.Shapes {
		d.Shapes[i].Weight = out[i]
	}
	d.Eye.Left.Openness = out[ChannelOpennessLeft]
	d.Eye.Right.Openness = out[ChannelOpennessRight]
}

// predict returns the calibrated value of every output of r. The result is
// only valid until the next call.
func (c *Calibration) predict(m *Model, r *ModelRegion, in *[ChannelCount]float32) []float32 {
	pred := c.pred[:0]
	for _, ch := range r.Outputs {
		pred = append(pred, m.Base[ch])
	}
	c.pred = pred

	x := c.x[:0]
	var size float32
	for _, ch := range r.Inputs {
		v := in[ch] - m.Neutral[ch]
		x = append(x, v)
		size += v * v
	}
	c.x = x
	if size < calibrationRestSize {
		return pred
	}

	votes := c.votes[:0]
	var total float32
	best := -1
	for i := range r.Anchors {
		a := &r.Anchors[i]
		var dot float32
		for j, v := range x {
			dot += v * a.Dir[j]
		}
		// How far along the pose the input is.
		t := min(1, dot/a.Norm)
		if t <= 0 {
			continue
		}
		// How much of the input the pose does not explain.
		var miss float32
		for j, v := range x {
			e := v - t*a.Dir[j]
			miss += e * e
		}
		miss /= size
		w := (1 - miss) / (1e-6 + miss)
		w *= w
		if best < 0 || w > votes[best].weight {
			best = len(votes)
		}
		votes = append(votes, vote{weight: w, amount: t, anchor: a})
		total += w
	}
	c.votes = votes
	if best < 0 || total < calibrationMinTotal || votes[best].amount <= calibrationFadeStart {
		return pred
	}
	gain := min(1, (votes[best].amount-calibrationFadeStart)/calibrationFadeWidth)
	for _, v := range votes {
		fraction := gain * v.weight / total * v.amount
		for j, delta := range v.anchor.Delta {
			pred[j] += fraction * delta
		}
	}
	for j := range pred {
		pred[j] = max(0, min(1, pred[j]))
	}
	return pred
}

func (c *Calibration) Components() []Component {
	return []Component{
		slider("Calibration Strength", 0, 1, &c.Strength),
		slider("Calibration Eyes", 0, 1, &c.Eyes),
		slider("Calibration Brows", 0, 1, &c.Brows),
		slider("Calibration Mouth", 0, 1, &c.Mouth),
	}
}
