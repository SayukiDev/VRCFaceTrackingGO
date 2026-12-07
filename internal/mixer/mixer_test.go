package mixer

import (
	"encoding/json"
	"testing"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

func TestMixerAppliesCorrectors(t *testing.T) {
	m := New(DefaultConfig())

	in := tracking.NewTrackingData()
	in.Shapes[tracking.MouthClosed].Weight = 1
	in.Shapes[tracking.JawOpen].Weight = 0.2

	out := m.Mix(in)
	if out == in {
		t.Fatal("mixer must not return its input when enabled")
	}
	if got := out.Shapes[tracking.MouthClosed].Weight; got != 0.2 {
		t.Fatalf("MouthClosed clamp not applied: %v", got)
	}
	if in.Shapes[tracking.MouthClosed].Weight != 1 {
		t.Fatal("input must not be modified")
	}
}

func TestMixerConfigRoundTrip(t *testing.T) {
	m := New(DefaultConfig())
	if err := m.SetActive("Data Filter", true); err != nil {
		t.Fatal(err)
	}
	if err := m.SetValue("Data Filter", "Minimum Cutoff", float64(1.5)); err != nil {
		t.Fatal(err)
	}

	m2 := New(m.Config())
	if f := m2.Config().Filter; !f.IsActive || f.MinCutoff != 1.5 {
		t.Fatalf("filter state not restored: %+v", f)
	}
}

func TestMixerResetButton(t *testing.T) {
	m := New(DefaultConfig())
	if err := m.SetValue("Parameter Adjustment", "Jaw", Range{Floor: 0.2, Ceil: 0.8}); err != nil {
		t.Fatal(err)
	}
	if err := m.Invoke("Parameter Adjustment", "Reset Values"); err != nil {
		t.Fatal(err)
	}
	if got := m.Config().Adjustment.JawOpen; got != (Range{Floor: 0, Ceil: 1}) {
		t.Fatalf("range not reset: %+v", got)
	}
}

func TestComponentsCoverEveryKind(t *testing.T) {
	m := New(DefaultConfig())
	for _, s := range m.stages {
		for _, c := range s.Components() {
			switch c.Kind {
			case KindButton:
				if c.Invoke == nil {
					t.Errorf("%s/%s: button without Invoke", s.Name(), c.Name)
				}
			default:
				if c.Get == nil || c.Set == nil {
					t.Errorf("%s/%s: missing Get/Set", s.Name(), c.Name)
				}
			}
		}
	}
}

func TestAdjustmentPerShapeMode(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Adjustment.IsActive = true
	cfg.Correctors.IsActive = false
	m := New(cfg)

	if err := m.SetValue("Parameter Adjustment", "Adjust Per Parameter", true); err != nil {
		t.Fatal(err)
	}
	if err := m.SetValue("Parameter Adjustment", "MouthDimpleLeft", Range{Floor: 0, Ceil: 0.5}); err != nil {
		t.Fatal(err)
	}

	in := tracking.NewTrackingData()
	in.Shapes[tracking.MouthDimpleLeft].Weight = 0.25
	in.Shapes[tracking.MouthDimpleRight].Weight = 0.25
	out := m.Mix(in)
	if got := out.Shapes[tracking.MouthDimpleLeft].Weight; got != 0.5 {
		t.Fatalf("per shape range not applied: %v", got)
	}
	if got := out.Shapes[tracking.MouthDimpleRight].Weight; got != 0.25 {
		t.Fatalf("other side must be untouched: %v", got)
	}

	// Grouped mode ignores the per shape ranges and uses Mouth Dimple.
	if err := m.SetValue("Parameter Adjustment", "Adjust Per Parameter", false); err != nil {
		t.Fatal(err)
	}
	if got := m.Mix(in).Shapes[tracking.MouthDimpleLeft].Weight; got != 0.25 {
		t.Fatalf("grouped mode must not use per shape ranges: %v", got)
	}
	if err := m.SetValue("Parameter Adjustment", "Mouth Dimple", Range{Floor: 0, Ceil: 0.25}); err != nil {
		t.Fatal(err)
	}
	out = m.Mix(in)
	if out.Shapes[tracking.MouthDimpleLeft].Weight != 1 || out.Shapes[tracking.MouthDimpleRight].Weight != 1 {
		t.Fatalf("Mouth Dimple group not applied: %v %v", out.Shapes[tracking.MouthDimpleLeft].Weight, out.Shapes[tracking.MouthDimpleRight].Weight)
	}
}

func TestShapeRangesJSON(t *testing.T) {
	c := DefaultAdjustmentConfig()
	c.Shapes[tracking.JawOpen] = Range{Floor: 0.1, Ceil: 0.9}
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var back AdjustmentConfig
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back != c {
		t.Fatal("round trip changed the config")
	}

	// Entries missing from the file keep their defaults.
	partial := DefaultAdjustmentConfig()
	if err := json.Unmarshal([]byte(`{"shapes":{"JawOpen":{"floor":0.2,"ceil":0.8},"Unknown":{"floor":0,"ceil":0}}}`), &partial); err != nil {
		t.Fatal(err)
	}
	if partial.Shapes[tracking.JawOpen] != (Range{Floor: 0.2, Ceil: 0.8}) || partial.Shapes[tracking.EyeWideLeft] != (Range{Floor: 0, Ceil: 1}) {
		t.Fatalf("partial decode wrong: %+v %+v", partial.Shapes[tracking.JawOpen], partial.Shapes[tracking.EyeWideLeft])
	}
	if partial.PerParameter || partial.MouthDimple != (Range{Floor: 0, Ceil: 1}) {
		t.Fatal("missing fields must keep their defaults")
	}
}
