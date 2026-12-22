package mixer

import (
	"math"
	"testing"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// smileModel is a mouth model of one pose: the user's smile reaches only
// 0.5 and leaks into the frown, and should be a full smile.
func smileModel() *Model {
	m := &Model{}
	m.Base[ChannelOpennessLeft], m.Base[ChannelOpennessRight] = 1, 1
	m.Neutral[tracking.MouthCornerPullLeft] = 0.1
	m.Regions = []ModelRegion{{
		Region:  RegionMouth,
		Inputs:  []int{int(tracking.MouthCornerPullLeft), int(tracking.MouthFrownLeft), int(tracking.TongueOut)},
		Outputs: []int{int(tracking.MouthCornerPullLeft), int(tracking.MouthFrownLeft)},
		Anchors: []Anchor{{
			Dir:   []float32{0.5, 0.2, 0},
			Norm:  0.5*0.5 + 0.2*0.2,
			Delta: []float32{1, 0},
		}},
	}}
	return m
}

func calibrated(t *testing.T, model *Model, edit func(*CalibrationConfig), in *tracking.TrackingData) *tracking.TrackingData {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Correctors.IsActive = false
	if edit != nil {
		edit(&cfg.Calibration)
	}
	m := New(cfg)
	m.SetCalibration(model)
	return m.Mix(in)
}

func near(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-4 }

func TestCalibrationWithoutModelPassesThrough(t *testing.T) {
	in := tracking.NewTrackingData()
	in.Shapes[tracking.MouthCornerPullLeft].Weight = 0.6
	in.Eye.Left.Openness = 0.3
	out := calibrated(t, nil, nil, in)
	if out.Shapes != in.Shapes || out.Eye.Left.Openness != 0.3 {
		t.Fatal("data changed without a model")
	}
}

func TestCalibrationMapsRecordedPoseToReference(t *testing.T) {
	in := tracking.NewTrackingData()
	// Neutral plus the full recorded smile, leak included.
	in.Shapes[tracking.MouthCornerPullLeft].Weight = 0.6
	in.Shapes[tracking.MouthFrownLeft].Weight = 0.2
	in.Shapes[tracking.TongueOut].Weight = 0
	in.Shapes[tracking.JawOpen].Weight = 0.4

	out := calibrated(t, smileModel(), nil, in)
	if got := out.Shapes[tracking.MouthCornerPullLeft].Weight; !near(got, 1) {
		t.Errorf("smile = %v, want 1", got)
	}
	if got := out.Shapes[tracking.MouthFrownLeft].Weight; !near(got, 0) {
		t.Errorf("leaked frown = %v, want 0", got)
	}
	if got := out.Shapes[tracking.JawOpen].Weight; got != 0.4 {
		t.Errorf("shape outside the model changed: %v", got)
	}
}

func TestCalibrationHalfPoseAndRest(t *testing.T) {
	in := tracking.NewTrackingData()
	in.Shapes[tracking.MouthCornerPullLeft].Weight = 0.35
	in.Shapes[tracking.MouthFrownLeft].Weight = 0.1
	out := calibrated(t, smileModel(), nil, in)
	if got := out.Shapes[tracking.MouthCornerPullLeft].Weight; !near(got, 0.5) {
		t.Errorf("half smile = %v, want 0.5", got)
	}

	// At rest the neutral offset disappears.
	in = tracking.NewTrackingData()
	in.Shapes[tracking.MouthCornerPullLeft].Weight = 0.1
	out = calibrated(t, smileModel(), nil, in)
	if got := out.Shapes[tracking.MouthCornerPullLeft].Weight; got != 0 {
		t.Errorf("rest = %v, want 0", got)
	}
}

func TestCalibrationStrength(t *testing.T) {
	in := tracking.NewTrackingData()
	in.Shapes[tracking.MouthCornerPullLeft].Weight = 0.6
	in.Shapes[tracking.MouthFrownLeft].Weight = 0.2

	out := calibrated(t, smileModel(), func(c *CalibrationConfig) { c.Strength = 0 }, in)
	if out.Shapes != in.Shapes {
		t.Error("strength 0 changed the data")
	}
	out = calibrated(t, smileModel(), func(c *CalibrationConfig) { c.Mouth = 0 }, in)
	if out.Shapes != in.Shapes {
		t.Error("region strength 0 changed the data")
	}
	out = calibrated(t, smileModel(), func(c *CalibrationConfig) { c.Strength = 0.5 }, in)
	if got := out.Shapes[tracking.MouthCornerPullLeft].Weight; !near(got, 0.8) {
		t.Errorf("half strength = %v, want 0.8", got)
	}
	out = calibrated(t, smileModel(), func(c *CalibrationConfig) { c.IsActive = false }, in)
	if out.Shapes != in.Shapes {
		t.Error("inactive stage changed the data")
	}
}

func TestCalibrationEyeOpenness(t *testing.T) {
	m := &Model{}
	m.Base[ChannelOpennessLeft], m.Base[ChannelOpennessRight] = 1, 1
	// This user's eye only reports 0.9 open and 0.3 closed.
	m.Neutral[ChannelOpennessLeft] = 0.9
	m.Regions = []ModelRegion{{
		Region:  RegionEyes,
		Inputs:  []int{ChannelOpennessLeft},
		Outputs: []int{ChannelOpennessLeft},
		Anchors: []Anchor{{Dir: []float32{-0.6}, Norm: 0.36, Delta: []float32{-1}}},
	}}
	in := tracking.NewTrackingData()
	in.Eye.Left.Openness = 0.3
	in.Eye.Right.Openness = 0.7
	out := calibrated(t, m, nil, in)
	if got := out.Eye.Left.Openness; !near(got, 0) {
		t.Errorf("closed eye = %v, want 0", got)
	}
	if got := out.Eye.Right.Openness; got != 0.7 {
		t.Errorf("eye outside the model changed: %v", got)
	}

	in.Eye.Left.Openness = 0.9
	if got := calibrated(t, m, nil, in).Eye.Left.Openness; got != 1 {
		t.Errorf("open eye = %v, want 1", got)
	}
}

func TestCalibrationConfigRoundTrip(t *testing.T) {
	m := New(DefaultConfig())
	if err := m.SetValue("Calibration", "Calibration Mouth", float64(0.25)); err != nil {
		t.Fatal(err)
	}
	if got := New(m.Config()).Config().Calibration; got.Mouth != 0.25 || !got.IsActive || got.Strength != 1 {
		t.Fatalf("calibration state not restored: %+v", got)
	}
	if first := m.Stages()[0].Name; first != "Calibration" {
		t.Fatalf("calibration must run first, got %q", first)
	}
}
