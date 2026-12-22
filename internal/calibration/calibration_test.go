package calibration

import (
	"context"
	"errors"
	"math"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SayukiDev/VRCFaceTrackingGO/internal/mixer"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

func neutralSample() Sample {
	var s Sample
	s[mixer.ChannelOpennessLeft], s[mixer.ChannelOpennessRight] = 1, 1
	return s
}

func region(m *mixer.Model, r mixer.Region) *mixer.ModelRegion {
	for i := range m.Regions {
		if m.Regions[i].Region == r {
			return &m.Regions[i]
		}
	}
	return nil
}

func TestReferenceIsSymmetric(t *testing.T) {
	for _, p := range Poses {
		if p.ID == Neutral {
			continue
		}
		ref, twin := reference[p.ID], p.ID
		if other, ok := sided[p.ID]; ok {
			twin = other
		}
		if ref != mirror(reference[twin]) {
			t.Errorf("%s is not the mirror image of %s", p.ID, twin)
		}
	}
	if got := reference["leftEyeClosed"]; got[mixer.ChannelOpennessLeft] != -1 || got[mixer.ChannelOpennessRight] != 0 {
		t.Errorf("left wink closes the wrong eye: %v %v", got[mixer.ChannelOpennessLeft], got[mixer.ChannelOpennessRight])
	}
	if got := reference["jawOpen"][tracking.JawOpen]; got < 0.9 {
		t.Errorf("jawOpen opens the jaw by %v", got)
	}
}

func TestBuildNeedsNeutralAndAPose(t *testing.T) {
	open := neutralSample()
	open[tracking.JawOpen] = 0.6
	if Build(Profile{Poses: map[string]Sample{"jawOpen": open}}) != nil {
		t.Error("model without a neutral pose")
	}
	if Build(Profile{Poses: map[string]Sample{Neutral: neutralSample()}}) != nil {
		t.Error("model without any pose to match")
	}
	// A pose that barely differs from neutral cannot be matched.
	faint := neutralSample()
	faint[tracking.JawOpen] = 0.01
	if Build(Profile{Poses: map[string]Sample{Neutral: neutralSample(), "jawOpen": faint}}) != nil {
		t.Error("model from a pose lost in noise")
	}
}

func TestBuildRegions(t *testing.T) {
	open := neutralSample()
	open[tracking.JawOpen] = 0.6
	closed := neutralSample()
	closed[mixer.ChannelOpennessLeft], closed[mixer.ChannelOpennessRight] = 0.2, 0.2
	m := Build(Profile{Poses: map[string]Sample{Neutral: neutralSample(), "jawOpen": open, "eyesClosed": closed}})
	if m == nil {
		t.Fatal("no model")
	}
	if region(m, mixer.RegionBrows) != nil {
		t.Error("brow region without a brow pose")
	}
	mouth, eyes := region(m, mixer.RegionMouth), region(m, mixer.RegionEyes)
	if mouth == nil || eyes == nil || len(mouth.Anchors) != 1 || len(eyes.Anchors) != 1 {
		t.Fatalf("regions: %+v", m.Regions)
	}
	for _, ch := range mouth.Outputs {
		if passThrough(ch) || regionOf(ch) != mixer.RegionMouth {
			t.Errorf("mouth writes %s", ChannelName(ch))
		}
	}
	has := func(list []int, ch int) bool {
		for _, v := range list {
			if v == ch {
				return true
			}
		}
		return false
	}
	if !has(mouth.Outputs, int(tracking.JawOpen)) || has(mouth.Outputs, int(tracking.MouthCornerPullLeft)) {
		t.Errorf("mouth outputs should follow the recorded poses: %v", mouth.Outputs)
	}
	if !has(mouth.Inputs, int(tracking.TongueOut)) {
		t.Error("the tongue should still be read")
	}
	if !has(eyes.Outputs, mixer.ChannelOpennessLeft) {
		t.Error("eyes should write the openness")
	}
}

func TestBuiltModelCorrects(t *testing.T) {
	// This user's jaw only reaches 0.6 and rests at 0.05.
	neutral := neutralSample()
	neutral[tracking.JawOpen] = 0.05
	open := neutral
	open[tracking.JawOpen] = 0.6
	cfg := mixer.DefaultConfig()
	cfg.Correctors.IsActive = false
	mix := mixer.New(cfg)
	mix.SetCalibration(Build(Profile{Poses: map[string]Sample{Neutral: neutral, "jawOpen": open}}))

	in := tracking.NewTrackingData()
	in.Shapes[tracking.JawOpen].Weight = 0.6
	in.Shapes[tracking.TongueOut].Weight = 0.3
	out := mix.Mix(in)
	want := reference["jawOpen"][tracking.JawOpen]
	if got := out.Shapes[tracking.JawOpen].Weight; math.Abs(float64(got-want)) > 1e-4 {
		t.Errorf("jaw = %v, want %v", got, want)
	}
	if got := out.Shapes[tracking.TongueOut].Weight; got != 0.3 {
		t.Errorf("tongue changed: %v", got)
	}
}

func TestProfileRoundTrip(t *testing.T) {
	s := neutralSample()
	s[tracking.JawOpen] = 0.25
	raw, err := Profile{}.With(Neutral, s).With("jawOpen", s).Encode()
	if err != nil {
		t.Fatal(err)
	}
	p, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Poses) != 2 || p.Poses["jawOpen"] != s {
		t.Fatalf("profile not restored: %v", p.Poses)
	}
	if got := p.Without("jawOpen"); len(got.Poses) != 1 || len(p.Poses) != 2 {
		t.Error("Without must drop one pose and leave the original alone")
	}
	if got := p.Without(Neutral); len(got.Poses) != 0 {
		t.Error("removing neutral must remove every pose")
	}

	p, err = Decode([]byte(`{"poses":{"neutral":{"JawOpen":0.5,"NoSuchShape":1},"noSuchPose":{}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Poses) != 1 || p.Poses[Neutral][tracking.JawOpen] != 0.5 {
		t.Fatalf("unknown names must be ignored: %v", p.Poses)
	}
}

func TestRecorderTakesMedian(t *testing.T) {
	var n atomic.Int32
	rec := Recorder{
		Window: 60 * time.Millisecond, Interval: time.Millisecond, Tick: time.Millisecond,
		Source: func(d *tracking.TrackingData) {
			*d = *tracking.NewTrackingData()
			d.Shapes[tracking.JawOpen].Weight = 0.4
			// A short blink must not end up in the pose.
			if n.Add(1) <= 3 {
				d.Eye.Left.Openness = 0
			}
		},
	}
	var phases []Phase
	s, err := rec.Record(context.Background(), 2, func(p Phase, left int) { phases = append(phases, p) })
	if err != nil {
		t.Fatal(err)
	}
	if s[tracking.JawOpen] != 0.4 || s[mixer.ChannelOpennessLeft] != 1 {
		t.Errorf("sample: jaw %v, openness %v", s[tracking.JawOpen], s[mixer.ChannelOpennessLeft])
	}
	if len(phases) != 3 || phases[0] != PhaseCountdown || phases[2] != PhaseRecording {
		t.Errorf("phases: %v", phases)
	}
}

func TestRecorderCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	rec := Recorder{Source: func(*tracking.TrackingData) {}}
	done := make(chan error, 1)
	go func() {
		_, err := rec.Record(ctx, 5, func(Phase, int) {})
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("recording did not stop")
	}
}
