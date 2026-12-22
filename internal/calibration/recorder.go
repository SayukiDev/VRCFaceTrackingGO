package calibration

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// Phase is what a recording is doing.
type Phase string

const (
	PhaseIdle      Phase = "idle"
	PhaseCountdown Phase = "countdown"
	PhaseRecording Phase = "recording"
)

const (
	// DefaultCountdown is the time the user gets to make the pose.
	DefaultCountdown = 3
	// MaxCountdown is the longest countdown the UI offers, in seconds.
	MaxCountdown = 10

	defaultWindow   = 500 * time.Millisecond
	defaultInterval = 10 * time.Millisecond
)

// Recorder captures one pose from live tracking data.
type Recorder struct {
	// Source writes the current unmixed tracking data into its argument.
	Source func(*tracking.TrackingData)
	// Window is how long frames are collected, Interval the time between
	// two of them and Tick the length of one countdown step. Zero values
	// mean the defaults.
	Window, Interval, Tick time.Duration
}

// Record waits countdown steps (seconds, unless Tick says otherwise), then
// collects frames for Window and returns the median of every channel, which
// shrugs off a blink or a dropped frame. progress is told the phase and,
// during the countdown, the steps left. Cancelling ctx stops the recording
// with ctx's error.
func (r *Recorder) Record(ctx context.Context, countdown int, progress func(Phase, int)) (Sample, error) {
	window, interval, tick := r.Window, r.Interval, r.Tick
	if window <= 0 {
		window = defaultWindow
	}
	if interval <= 0 {
		interval = defaultInterval
	}
	if tick <= 0 {
		tick = time.Second
	}

	for left := countdown; left > 0; left-- {
		progress(PhaseCountdown, left)
		select {
		case <-ctx.Done():
			return Sample{}, ctx.Err()
		case <-time.After(tick):
		}
	}

	progress(PhaseRecording, 0)
	var frames []Sample
	data := tracking.NewTrackingData()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	deadline := time.After(window)
	for done := false; !done; {
		r.Source(data)
		frames = append(frames, SampleOf(data))
		select {
		case <-ctx.Done():
			return Sample{}, ctx.Err()
		case <-deadline:
			done = true
		case <-ticker.C:
		}
	}
	if len(frames) == 0 {
		return Sample{}, errors.New("no tracking data")
	}

	var out Sample
	column := make([]float32, len(frames))
	for ch := range out {
		for i := range frames {
			column[i] = frames[i][ch]
		}
		slices.Sort(column)
		out[ch] = column[len(column)/2]
	}
	return out, nil
}
