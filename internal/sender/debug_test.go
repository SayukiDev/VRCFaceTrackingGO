package sender

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/SayukiDev/VRCFaceTrackingGO/internal/params"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

var jawOpen = []params.Definition{{Address: "/avatar/parameters/v2/JawOpen", Name: "v2/JawOpen", Type: params.TypeFloat}}

func TestDebugOffKeepsNoState(t *testing.T) {
	s, _ := newTestSender(t, &fakeStatus{eye: adapter.Active, expr: adapter.Active})
	s.SetDefinitions(jawOpen)
	s.Send(tracking.NewTrackingData())

	if s.debug != nil {
		t.Fatal("debug state exists while debugging is off")
	}
	if info := s.DebugInfo(); info.Enabled || len(info.Parameters) != 0 {
		t.Fatalf("DebugInfo while off = %+v", info)
	}
	if err := s.StartRecording(filepath.Join(t.TempDir(), "rec.jsonl"), nil); err == nil {
		t.Fatal("recording started while debugging is off")
	}
}

func TestDebugFrameFollowsValues(t *testing.T) {
	s, _ := newTestSender(t, &fakeStatus{eye: adapter.Active, expr: adapter.Active})
	s.SetDefinitions(jawOpen)
	s.SetDebug(true)

	info := s.DebugInfo()
	row := -1
	for i, p := range info.Parameters {
		if p.Address == "/avatar/parameters/v2/JawOpen" {
			row = i
		}
	}
	if row < 0 {
		t.Fatalf("JawOpen missing from %+v", info.Parameters)
	}

	d := tracking.NewTrackingData()
	d.Shapes[tracking.JawOpen].Weight = 0.3
	s.Send(d)
	s.Send(d) // unchanged: evaluated again, not sent again
	f := s.DebugFrame()
	if f.Generation != info.Generation || len(f.Values) != len(info.Parameters) {
		t.Fatalf("frame does not match info: %+v", f)
	}
	names := s.DebugInfo().Tracking
	if len(f.Tracking) != len(names) {
		t.Fatalf("%d tracking values for %d names", len(f.Tracking), len(names))
	}
	for i, n := range names {
		if n == "JawOpen" && f.Tracking[i] != 0.3 {
			t.Fatalf("tracking JawOpen = %v, want 0.3", f.Tracking[i])
		}
	}
	if f.Values[row] != float32(0.3) || f.Sends[row] != 1 {
		t.Fatalf("JawOpen = %v sent %d times, want 0.3 once", f.Values[row], f.Sends[row])
	}

	// A new avatar gets a new row list.
	s.SetDefinitions(nil)
	if g := s.DebugInfo().Generation; g == info.Generation {
		t.Fatal("generation did not change with the definitions")
	}
}

func TestRecording(t *testing.T) {
	s, _ := newTestSender(t, &fakeStatus{eye: adapter.Active, expr: adapter.Active})
	s.SetDefinitions(jawOpen)
	s.SetDebug(true)

	path := filepath.Join(t.TempDir(), "rec.jsonl")
	if err := s.StartRecording(path, map[string]any{"app": "test"}); err != nil {
		t.Fatal(err)
	}
	if err := s.StartRecording(path, nil); err == nil {
		t.Fatal("second recording started")
	}
	d := tracking.NewTrackingData()
	d.Shapes[tracking.JawOpen].Weight = 0.3
	s.Send(d)
	s.Send(d) // nothing changed: no line
	d.Shapes[tracking.JawOpen].Weight = 0.4
	s.Send(d)
	if !s.DebugFrame().Recording.Active {
		t.Fatal("recording not reported as active")
	}
	// Switching debugging off ends the recording.
	s.SetDebug(false)
	status := s.StopRecording()
	if status.Active || status.Frames != 2 || status.Dropped != 0 || status.Error != "" {
		t.Fatalf("final status = %+v", status)
	}

	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var types []string
	var inputs []recordInput
	var sent []recordSent
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var line struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
			t.Fatalf("bad line %q: %v", sc.Text(), err)
		}
		types = append(types, line.Type)
		var err error
		switch line.Type {
		case "input":
			var in recordInput
			err = json.Unmarshal(sc.Bytes(), &in)
			inputs = append(inputs, in)
		case "sent":
			var m recordSent
			err = json.Unmarshal(sc.Bytes(), &m)
			sent = append(sent, m)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	// The tracking data and the sent messages are separate streams.
	if len(types) < 2 || types[0] != "header" || types[1] != "parameters" || len(inputs) != 2 || len(sent) != 2 {
		t.Fatalf("line types = %v", types)
	}
	if got := inputs[1].Shapes[tracking.JawOpen]; got != 0.4 {
		t.Fatalf("recorded JawOpen = %v, want 0.4", got)
	}
	if inputs[1].T != sent[1].T {
		t.Fatalf("input and sent line of one Send differ in time: %v, %v", inputs[1].T, sent[1].T)
	}
	if len(sent[1].Messages) != 1 || sent[1].Messages[0][0] != "/avatar/parameters/v2/JawOpen" {
		t.Fatalf("second send recorded %v", sent[1].Messages)
	}
}
