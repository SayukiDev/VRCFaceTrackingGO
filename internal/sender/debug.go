package sender

import (
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap"

	"github.com/SayukiDev/VRCFaceTrackingGO/internal/params"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/vrchat"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// nativeAddresses are the native endpoints, listed after the outputs in the
// debug view.
var nativeAddresses = [...]string{vrchat.FaceAddress, params.NativeGazeAddress, params.NativeEyesClosedAddress}

// DebugParameter describes one row of the debug view.
type DebugParameter struct {
	Name       string `json:"name"`
	Address    string `json:"address"`
	Deprecated bool   `json:"deprecated"`
	// Native marks VRChat's built-in tracking endpoints, which are not
	// avatar parameters.
	Native bool `json:"native"`
}

// DebugInfo is the row lists of the debug view. It only changes together
// with Generation.
type DebugInfo struct {
	Enabled    bool `json:"enabled"`
	Generation int  `json:"generation"`
	// Tracking names the values of the tracking data, the input every
	// output is evaluated against.
	Tracking []string `json:"tracking"`
	// Parameters lists what is sent to VRChat.
	Parameters []DebugParameter `json:"parameters"`
}

// DebugFrame holds the live values of the rows of the DebugInfo with the
// same Generation.
type DebugFrame struct {
	Enabled    bool `json:"enabled"`
	Generation int  `json:"generation"`
	// Tracking holds the tracking data of the last Send, in the order of
	// DebugInfo.Tracking; empty before the first Send.
	Tracking []float32 `json:"tracking"`
	// Values is the value each row last evaluated to; nil before the first
	// evaluation. Vectors arrive as objects, binary payloads as a size.
	Values []any `json:"values"`
	// Sends counts the messages sent for each row.
	Sends     []int           `json:"sends"`
	Recording RecordingStatus `json:"recording"`
}

// debugState exists only while debugging is on; Send touches nothing of it
// otherwise. It is guarded by Sender.mu.
type debugState struct {
	generation int
	// values and sends are indexed like Sender.outputs, followed by one
	// entry per nativeAddresses.
	values []any
	sends  []int
	// data is the tracking data of the last Send.
	data    tracking.TrackingData
	hasData bool
	rec     *recorder
}

// trackingNames names the values trackingValues returns, in its order.
func trackingNames() []string {
	names := []string{
		"Eye/Left/GazeX", "Eye/Left/GazeY", "Eye/Left/Openness", "Eye/Left/PupilDiameterMM",
		"Eye/Right/GazeX", "Eye/Right/GazeY", "Eye/Right/Openness", "Eye/Right/PupilDiameterMM",
		"Eye/MinDilation", "Eye/MaxDilation",
		"Head/Yaw", "Head/Pitch", "Head/Roll", "Head/PosX", "Head/PosY", "Head/PosZ",
	}
	for i := range tracking.ExpressionCount {
		names = append(names, tracking.UnifiedExpression(i).String())
	}
	return names
}

// trackingValues flattens d for the debug view.
func trackingValues(d *tracking.TrackingData) []float32 {
	l, r, h := d.Eye.Left, d.Eye.Right, d.Head
	values := []float32{
		l.Gaze.X, l.Gaze.Y, l.Openness, l.PupilDiameterMM,
		r.Gaze.X, r.Gaze.Y, r.Openness, r.PupilDiameterMM,
		d.Eye.MinDilation, d.Eye.MaxDilation,
		h.Yaw, h.Pitch, h.Roll, h.PosX, h.PosY, h.PosZ,
	}
	for _, s := range d.Shapes {
		values = append(values, s.Weight)
	}
	return values
}

func (d *debugState) reset(generation, outputs int) {
	d.generation = generation
	d.values = make([]any, outputs+len(nativeAddresses))
	d.sends = make([]int, len(d.values))
}

// nativeIndex returns the row of a native endpoint, or -1.
func (d *debugState) nativeIndex(address string) int {
	for i, a := range nativeAddresses {
		if a == address {
			return len(d.values) - len(nativeAddresses) + i
		}
	}
	return -1
}

// Debug reports whether debugging is on.
func (s *Sender) Debug() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.debug != nil
}

// SetDebug switches the bookkeeping behind the debug view on or off.
// Switching it off ends a running recording.
func (s *Sender) SetDebug(on bool) {
	s.mu.Lock()
	if on == (s.debug != nil) {
		s.mu.Unlock()
		return
	}
	var rec *recorder
	if on {
		s.debug = &debugState{}
		s.debugGeneration++
		s.debug.reset(s.debugGeneration, len(s.outputs))
	} else {
		rec = s.detachRecorderLocked()
		s.debug = nil
	}
	s.mu.Unlock()
	if rec != nil {
		rec.wait()
	}
	s.logger.Info("Debug mode changed", zap.Bool("debug", on))
}

// DebugInfo returns the rows of the debug view.
func (s *Sender) DebugInfo() DebugInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.debug == nil {
		return DebugInfo{Tracking: []string{}, Parameters: []DebugParameter{}}
	}
	return DebugInfo{Enabled: true, Generation: s.debug.generation, Tracking: trackingNames(), Parameters: s.debugParametersLocked()}
}

func (s *Sender) debugParametersLocked() []DebugParameter {
	rows := make([]DebugParameter, 0, len(s.outputs)+len(nativeAddresses))
	for _, o := range s.outputs {
		rows = append(rows, DebugParameter{Name: o.Name(), Address: o.Address(), Deprecated: o.Deprecated()})
	}
	for _, a := range nativeAddresses {
		rows = append(rows, DebugParameter{Name: a, Address: a, Native: true})
	}
	return rows
}

// DebugFrame returns the live values of the debug view.
func (s *Sender) DebugFrame() DebugFrame {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.debug == nil {
		return DebugFrame{Tracking: []float32{}, Values: []any{}, Sends: []int{}, Recording: s.recordingStatusLocked()}
	}
	f := DebugFrame{
		Enabled:    true,
		Generation: s.debug.generation,
		Tracking:   []float32{},
		Values:     make([]any, len(s.debug.values)),
		Sends:      append([]int{}, s.debug.sends...),
		Recording:  s.recordingStatusLocked(),
	}
	if s.debug.hasData {
		f.Tracking = trackingValues(&s.debug.data)
	}
	for i, v := range s.debug.values {
		// A binary payload is of no use as base64 in a table.
		if b, ok := v.([]byte); ok {
			v = fmt.Sprintf("%d bytes", len(b))
		}
		f.Values[i] = v
	}
	return f
}

// StartRecording records the tracking data and every sent message to path
// until StopRecording, a switched off debug mode or maxRecording. meta is
// written into the file header. It needs debugging to be on.
func (s *Sender) StartRecording(path string, meta map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.debug == nil {
		return errors.New("debug mode is off")
	}
	if s.debug.rec != nil {
		return errors.New("a recording is already running")
	}
	// Creating the file under the lock keeps a second start from
	// truncating the file of a running recording.
	rec, err := newRecorder(path, meta)
	if err != nil {
		return err
	}
	s.debug.rec = rec
	rec.parameters(s.debugParametersLocked())
	s.logger.Info("Recording started", zap.String("path", path))
	return nil
}

// StopRecording ends the running recording and returns its final state.
func (s *Sender) StopRecording() RecordingStatus {
	s.mu.Lock()
	rec := s.detachRecorderLocked()
	if rec == nil {
		defer s.mu.Unlock()
		return s.recordingStatusLocked()
	}
	s.mu.Unlock()
	status := rec.wait()
	s.logger.Info("Recording stopped", zap.String("path", status.Path), zap.Int64("frames", status.Frames))
	return status
}

// detachRecorderLocked takes the recorder out of Send's reach and lets it
// finish writing. The caller waits for it outside of s.mu.
func (s *Sender) detachRecorderLocked() *recorder {
	if s.debug == nil || s.debug.rec == nil {
		return nil
	}
	rec := s.debug.rec
	s.debug.rec = nil
	rec.close()
	s.lastRecording = rec
	return rec
}

func (s *Sender) recordingStatusLocked() RecordingStatus {
	if s.debug != nil && s.debug.rec != nil {
		return s.debug.rec.status(true)
	}
	if s.lastRecording != nil {
		return s.lastRecording.status(false)
	}
	return RecordingStatus{}
}

// recordLocked hands one Send to the recorder and ends the recording once
// it ran for maxRecording.
func (s *Sender) recordLocked(d *tracking.TrackingData, messages []params.Message) {
	rec := s.debug.rec
	rec.frame(d, messages)
	if time.Since(rec.start) >= maxRecording {
		s.detachRecorderLocked()
		s.logger.Info("Recording reached its time limit", zap.String("path", rec.path))
	}
}
