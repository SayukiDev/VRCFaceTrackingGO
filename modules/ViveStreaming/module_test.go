package main

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// fakeSDK records calls and lets tests send status updates.
type fakeSDK struct {
	mu            sync.Mutex
	cb            callbacks
	starts, stops int
	released      bool
	initErr       error
}

func (f *fakeSDK) Init(cb callbacks) (int, error) {
	f.cb = cb
	return 42, f.initErr
}

func (f *fakeSDK) StartFaceTracking() { f.mu.Lock(); f.starts++; f.mu.Unlock() }
func (f *fakeSDK) StopFaceTracking()  { f.mu.Lock(); f.stops++; f.mu.Unlock() }
func (f *fakeSDK) Release()           { f.released = true }

func (f *fakeSDK) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.starts, f.stops
}

func withFake(t *testing.T) (*Module, *fakeSDK) {
	t.Helper()
	f := &fakeSDK{}
	old := newSDK
	newSDK = func() (sdk, error) { return f, nil }
	t.Cleanup(func() { newSDK = old })
	m := New()
	if _, err := m.Initialize(context.Background(), zap.NewNop(), adapter.Support{Eye: true, Expression: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Teardown() })
	return m, f
}

// csv builds a data string of n values where values[i] is set from vals.
func csv(n int, vals map[int]float32) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = "0"
	}
	for i, v := range vals {
		parts[i] = strconv.FormatFloat(float64(v), 'f', -1, 32)
	}
	return strings.Join(parts, ",")
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestLifecycle(t *testing.T) {
	m, f := withFake(t)
	data := tracking.NewTrackingData()
	ctx := context.Background()

	// No headset: nothing starts.
	_ = m.Update(ctx, data)
	if s, _ := f.counts(); s != 0 {
		t.Fatalf("started without a headset: %d", s)
	}

	f.cb.status(statusServerState, serverStreaming)
	_ = m.Update(ctx, data)
	waitFor(t, func() bool { s, _ := f.counts(); return s == 1 })

	f.cb.status(statusEyeData, csv(eyeFullLength, map[int]float32{
		eyeLeftDirX: 0.1, eyeLeftDirY: 0.2, eyeLeftOpenness: 0.5, eyeRightOpenness: 0.75,
		eyeLeftWide: 0.3, eyeRightSqueeze: 0.4, eyeLeftPupil: 3, eyeRightPupil: 4,
	}))
	f.cb.status(statusLipData, csv(lipTongueDownLeftMorph+1, map[int]float32{
		lipJawOpen: 0.25, lipMouthApeShape: 0.5, lipMouthSmileLeft: 0.6,
	}))
	_ = m.Update(ctx, data)

	eye := data.Eye
	if eye.Left.Gaze != (tracking.Vector2{X: 0.1, Y: 0.2}) || eye.Left.Openness != 0.5 || eye.Right.Openness != 0.75 {
		t.Errorf("eye gaze/openness wrong: %+v", eye)
	}
	if eye.Left.PupilDiameterMM != 3 || eye.Right.PupilDiameterMM != 4 {
		t.Errorf("pupils wrong: %+v", eye)
	}
	for u, want := range map[tracking.UnifiedExpression]float32{
		tracking.EyeWideLeft:          0.3,
		tracking.BrowOuterUpLeft:      0.3,
		tracking.EyeSquintRight:       0.4,
		tracking.BrowLowererRight:     0.4,
		tracking.JawOpen:              0.75,
		tracking.MouthClosed:          0.5,
		tracking.MouthCornerPullLeft:  0.6,
		tracking.MouthDimpleLeft:      0.6,
		tracking.CheekSquintLeft:      0.6,
		tracking.MouthCornerPullRight: 0,
	} {
		if got := data.Shapes[u].Weight; got != want {
			t.Errorf("%v = %v, want %v", u, got, want)
		}
	}

	// Trackers run: no further starts.
	_ = m.Update(ctx, data)
	time.Sleep(20 * time.Millisecond)
	if s, _ := f.counts(); s != 1 {
		t.Fatalf("started again while running: %d", s)
	}

	// Headset gone: face tracking stops once.
	f.cb.status(statusServerState, serverStandby)
	_ = m.Update(ctx, data)
	_ = m.Update(ctx, data)
	if _, st := f.counts(); st != 1 {
		t.Fatalf("stops = %d", st)
	}

	_ = m.Teardown()
	if !f.released {
		t.Fatal("SDK not released")
	}
}

func TestRetriesAreBounded(t *testing.T) {
	m, f := withFake(t)
	f.cb.status(statusServerState, serverStreaming)
	// Each start without data waits startTimeout; let the goroutine finish
	// by pretending it ended so the bound can be checked quickly.
	for range maxRetries + 5 {
		_ = m.Update(context.Background(), tracking.NewTrackingData())
		m.mu.Lock()
		m.starting = false
		m.mu.Unlock()
	}
	waitFor(t, func() bool { s, _ := f.counts(); return s >= maxRetries+1 })
	time.Sleep(20 * time.Millisecond)
	if s, _ := f.counts(); s != maxRetries+1 {
		t.Fatalf("starts = %d, want %d", s, maxRetries+1)
	}
}

func TestEyeGazeOnlyAndBadValues(t *testing.T) {
	eye := tracking.NewTrackingData().Eye
	v := split(csv(eyeNoExprLength, map[int]float32{eyeRightDirX: 0.5, eyeRightDirY: -0.5, eyeNoExprPupilL: 2, eyeNoExprPupilR: 2.5}))
	v[eyeLeftOpenness] = "NaN" // keeps the previous value
	updateEyeGaze(&eye, v)
	if eye.Right.Gaze != (tracking.Vector2{X: 0.5, Y: -0.5}) || eye.Left.PupilDiameterMM != 2 || eye.Right.PupilDiameterMM != 2.5 {
		t.Fatalf("eye = %+v", eye)
	}
	if eye.Left.Openness != 1 {
		t.Fatalf("NaN must keep the previous openness: %v", eye.Left.Openness)
	}

	// Too short: nothing changes and nothing panics.
	before := eye
	updateEyeGaze(&eye, split("1,2,3"))
	if eye != before {
		t.Fatal("short data changed the eye")
	}
	data := tracking.NewTrackingData()
	updateLipExpression(data, split("1,2,3"))
	updateEyeExpression(data, split("1,2,3"))
	if data.Shapes != tracking.NewTrackingData().Shapes {
		t.Fatal("short data changed shapes")
	}
}

func TestLipDifferences(t *testing.T) {
	data := tracking.NewTrackingData()
	updateLipExpression(data, split(csv(lipTongueDownLeftMorph+1, map[int]float32{
		lipMouthUpperUpLeft: 0.8, lipMouthUpperOverturn: 0.3,
		lipMouthLowerOverlay: 0.5, lipMouthUpperInside: 0.2,
		lipTongueLongStep1: 0.4, lipTongueLongStep2: 0.8,
		lipMouthSadRight: 0.7, lipCheekSuck: 0.9,
	})))
	near := func(a, b float32) bool { d := a - b; return d < 1e-6 && d > -1e-6 }
	for u, want := range map[tracking.UnifiedExpression]float32{
		tracking.MouthUpperUpLeft:     0.5,
		tracking.MouthUpperDeepenLeft: 0.5,
		tracking.LipFunnelLowerRight:  0.3,
		tracking.MouthRaiserLower:     0.5,
		tracking.MouthRaiserUpper:     0.3,
		tracking.LipSuckUpperLeft:     0.2,
		tracking.TongueOut:            0.6,
		tracking.MouthFrownRight:      0.7,
		tracking.MouthStretchRight:    0.7,
		tracking.CheekSuckLeft:        0.9,
		tracking.CheekSuckRight:       0.9,
	} {
		if got := data.Shapes[u].Weight; !near(got, want) {
			t.Errorf("%v = %v, want %v", u, got, want)
		}
	}
}

func TestInitFailure(t *testing.T) {
	f := &fakeSDK{initErr: errTest}
	old := newSDK
	newSDK = func() (sdk, error) { return f, nil }
	defer func() { newSDK = old }()
	m := New()
	if _, err := m.Initialize(context.Background(), zap.NewNop(), adapter.Support{Eye: true}); err == nil {
		t.Fatal("expected an error")
	}
	if err := m.Teardown(); err != nil {
		t.Fatal(err)
	}
}

var errTest = errorString("init failed")

type errorString string

func (e errorString) Error() string { return string(e) }
