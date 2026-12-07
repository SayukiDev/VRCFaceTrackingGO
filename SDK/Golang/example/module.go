package main

import (
	"context"
	"embed"
	"math"
	"time"

	"go.uber.org/zap"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// files holds metadata.json and the icons it names.
//
//go:embed metadata.json
var files embed.FS

var metadata = adapter.MustLoadMetadata(files, "metadata.json")

const blinkDuration = 150 * time.Millisecond

// Module animates the face from the clock.
type Module struct {
	logger  *zap.Logger
	granted adapter.Support
	start   time.Time

	// From the settings declared in metadata.json.
	blink      bool
	blinkEvery time.Duration
	gazeStill  bool
}

var (
	_ adapter.Module       = (*Module)(nil)
	_ adapter.Configurable = (*Module)(nil)
)

func New() *Module { return &Module{} }

// ID must never change: it is the settings key and the installed file name.
func (m *Module) ID() string { return "Demo" }

func (m *Module) Metadata() adapter.Metadata { return metadata }

func (m *Module) Supported() adapter.Support {
	return adapter.Support{Eye: true, Expression: true}
}

// Configure receives the value of every setting declared in metadata.json,
// once, before Initialize. The host stores what the user chose on the
// Modules page; the module keeps no settings file. A changed setting
// arrives when the host loads the module again.
func (m *Module) Configure(values adapter.SettingValues) {
	m.blink = values.Bool("blink")
	m.blinkEvery = time.Duration(values.Float("blinkInterval") * float64(time.Second))
	m.gazeStill = values.String("gaze") == "still"
}

// Initialize would open the device. avail is what the host still needs;
// return what this module will provide.
func (m *Module) Initialize(_ context.Context, logger *zap.Logger, avail adapter.Support) (adapter.Support, error) {
	m.logger = logger.Named("Demo")
	m.granted = avail
	m.start = time.Now()
	m.logger.Info("Demo module started", zap.Bool("eye", avail.Eye), zap.Bool("expression", avail.Expression))
	return avail, nil
}

// Update writes the current state into data. A real module would copy the
// newest values its receiving goroutine stored, without waiting.
func (m *Module) Update(_ context.Context, data *tracking.TrackingData) error {
	t := time.Since(m.start).Seconds()

	if m.granted.Expression {
		data.Shapes[tracking.JawOpen].Weight = float32(0.4 + 0.4*math.Sin(t*2))
		smile := float32(0.5 + 0.5*math.Sin(t*0.5))
		data.Shapes[tracking.MouthCornerPullLeft].Weight = smile
		data.Shapes[tracking.MouthCornerPullRight].Weight = smile
	}

	if m.granted.Eye {
		openness := float32(1)
		if m.blink && time.Duration(math.Mod(t, m.blinkEvery.Seconds())*float64(time.Second)) < blinkDuration {
			openness = 0
		}
		// Gaze is a tangent-space direction: X right, Y up.
		var gaze tracking.Vector2
		if !m.gazeStill {
			gaze = tracking.Vector2{X: float32(0.3 * math.Cos(t)), Y: float32(0.2 * math.Sin(t))}
		}
		for _, eye := range []*tracking.SingleEyeData{&data.Eye.Left, &data.Eye.Right} {
			eye.Openness = openness
			eye.Gaze = gaze
			eye.PupilDiameterMM = 4
		}
		data.Eye.MinDilation, data.Eye.MaxDilation = 2, 7
	}
	return nil
}

// Teardown would release the device.
func (m *Module) Teardown() error {
	m.logger.Info("Demo module stopped")
	return nil
}
