// Package sender turns tracking data into OSC messages: it evaluates the
// parameters relevant to the current avatar or encodes VRChat's native
// tracking inputs, then hands the result to the OSC transport.
package sender

import (
	"bytes"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"github.com/SayukiDev/VRCFaceTrackingGO/internal/osc"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/params"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/vrchat"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// DefaultResendInterval is the default of SetResendInterval.
const DefaultResendInterval = 500 * time.Millisecond

// OutputMode selects how tracking data is sent to VRChat.
type OutputMode string

const (
	// OutputParameters drives avatar parameters (/avatar/parameters/v2/*).
	OutputParameters OutputMode = "parameters"
	// OutputNative feeds VRChat's built-in face tracking (/tracking/face/v1).
	OutputNative OutputMode = "native"
	// OutputAuto is OutputNative while the avatar reports that it takes the
	// native input, see SetNativeSupported, and OutputParameters otherwise.
	OutputAuto OutputMode = "auto"
)

// Valid reports whether m is a known mode.
func (m OutputMode) Valid() bool {
	switch m {
	case OutputParameters, OutputNative, OutputAuto:
		return true
	}
	return false
}

// OutputStatus is where the tracking data goes right now.
type OutputStatus struct {
	// Mode is the configured mode.
	Mode OutputMode `json:"mode"`
	// Native reports whether VRChat's native inputs are fed instead of the
	// avatar parameters: what Mode comes down to for the current avatar.
	Native bool `json:"native"`
	// NativeSupported is what the avatar last reported, see
	// SetNativeSupported.
	NativeSupported bool `json:"nativeSupported"`
	// NativeDetected is unset until VRChat reported NativeSupported for the
	// current avatar; builds without native face tracking never do.
	NativeDetected bool `json:"nativeDetected"`
	// Eye and Face report which kinds are tracking, and so which native
	// inputs are fed while Native is set.
	Eye  bool `json:"eye"`
	Face bool `json:"face"`
}

// ParameterStats summarises the relevant parameter set for the UI.
type ParameterStats struct {
	Count      int  `json:"count"`
	Deprecated int  `json:"deprecated"`
	HasNative  bool `json:"hasNative"`
}

// Sender evaluates parameters and sends them over OSC.
type Sender struct {
	logger    *zap.Logger
	status    params.StatusProvider
	transport *osc.Sender

	all        []params.Parameter
	outputMode atomic.Value // OutputMode
	// resendInterval is stored as nanoseconds; 0 switches resending off.
	resendInterval atomic.Int64

	mu sync.Mutex
	// nativeSupported is set while the avatar takes the native input.
	nativeSupported bool
	// nativeDetected is set once VRChat reported nativeSupported.
	nativeDetected bool
	defs           []params.Definition
	outputs        []params.Output
	allRelevant    bool
	stats          ParameterStats

	// last holds the value most recently sent by each output, indexed like
	// outputs; nil means nothing was sent yet. Keying by index rather than
	// address keeps outputs that share an address (e.g. the bool and float
	// variant of an EParam under forceRelevant) from defeating each other.
	last []any
	// lastNative holds the last value sent to each native endpoint.
	lastNative map[string]any
	// resentAt is when the unchanged values were last sent again, see
	// SetResendInterval.
	resentAt time.Time
	// now is time.Now; tests replace it.
	now func() time.Time

	// keep freezes the output: while it is set, Send sends kept, the data
	// of the first Send after keep was switched on, instead of its argument.
	keep bool
	kept *tracking.TrackingData

	// debug is nil unless debugging is on.
	debug *debugState
	// debugGeneration numbers the row lists handed to the debug view.
	debugGeneration int
	// lastRecording is the most recently ended recording.
	lastRecording *recorder

	// OnParametersChanged is called after every reset with the new stats.
	OnParametersChanged func(ParameterStats)
	// OnKeepChanged is called whenever keeping is switched on or off.
	OnKeepChanged func(bool)
}

// Keep reports whether the output is frozen.
func (s *Sender) Keep() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keep
}

// SetKeep freezes the output on the data of the next Send, or releases it.
// The modules keep running either way.
func (s *Sender) SetKeep(keep bool) {
	s.mu.Lock()
	changed := keep != s.keep
	s.keep = keep
	if !keep {
		s.kept = nil
	}
	s.mu.Unlock()
	if changed {
		s.logger.Info("Tracking keep changed", zap.Bool("keep", keep))
		if s.OnKeepChanged != nil {
			s.OnKeepChanged(keep)
		}
	}
}

func New(logger *zap.Logger, status params.StatusProvider, transport *osc.Sender) *Sender {
	s := &Sender{
		logger:     logger.Named("ParameterSender"),
		status:     status,
		transport:  transport,
		all:        params.AllParameters(status),
		lastNative: map[string]any{},
		now:        time.Now,
	}
	s.SetOutputMode(OutputParameters)
	s.SetResendInterval(DefaultResendInterval)
	return s
}

// ResendInterval returns how often unchanged values are sent again. 0
// means never.
func (s *Sender) ResendInterval() time.Duration {
	return time.Duration(s.resendInterval.Load())
}

// SetResendInterval changes how often every value is sent again while it
// does not change; 0 or less switches that off. VRChat falls back to its
// own blinking and eye movement when its tracking inputs stay silent for a
// while, which would undo e.g. eyes that are held closed. Only the values
// of a kind that is tracking are sent again, so VRChat does take over once
// eye or expression tracking is switched off.
func (s *Sender) SetResendInterval(d time.Duration) {
	s.resendInterval.Store(int64(max(d, 0)))
}

// OutputMode returns where tracking data is sent.
func (s *Sender) OutputMode() OutputMode { return s.outputMode.Load().(OutputMode) }

// SetOutputMode changes where tracking data is sent. Invalid modes are
// ignored.
func (s *Sender) SetOutputMode(m OutputMode) {
	if !m.Valid() {
		return
	}
	s.outputMode.Store(m)
	// Resend everything for the new mode.
	s.mu.Lock()
	clear(s.last)
	clear(s.lastNative)
	s.mu.Unlock()
}

// SetNativeSupported tells the sender whether the current avatar takes
// VRChat's native face tracking input, which decides where OutputAuto
// sends. detected is unset when VRChat did not say; that counts as not
// supported.
func (s *Sender) SetNativeSupported(supported, detected bool) {
	supported = supported && detected
	s.mu.Lock()
	changed := supported != s.nativeSupported
	s.nativeSupported = supported
	s.nativeDetected = detected
	if changed {
		// OutputAuto may have switched over: resend everything.
		clear(s.last)
		clear(s.lastNative)
	}
	s.mu.Unlock()
	if changed {
		s.logger.Info("Avatar native face tracking support changed", zap.Bool("supported", supported))
	}
}

// nativeLocked reports whether mode feeds the native inputs for the current
// avatar. Callers hold s.mu.
func (s *Sender) nativeLocked(mode OutputMode) bool {
	return mode == OutputNative || mode == OutputAuto && s.nativeSupported
}

// OutputStatus returns where the tracking data goes right now.
func (s *Sender) OutputStatus() OutputStatus {
	mode := s.OutputMode()
	s.mu.Lock()
	defer s.mu.Unlock()
	return OutputStatus{
		Mode:            mode,
		Native:          s.nativeLocked(mode),
		NativeSupported: s.nativeSupported,
		NativeDetected:  s.nativeDetected,
		Eye:             s.status.EyeStatus() == adapter.Active,
		Face:            s.status.ExpressionStatus() == adapter.Active,
	}
}

// Send evaluates every relevant output against d and sends the changed
// values, and every ResendInterval the unchanged ones too.
func (s *Sender) Send(d *tracking.TrackingData) {
	mode := s.OutputMode()

	var messages []params.Message
	s.mu.Lock()
	dbg := s.debug
	if s.keep {
		if s.kept == nil {
			kept := *d
			s.kept = &kept
		}
		d = s.kept
	}
	if dbg != nil {
		dbg.data, dbg.hasData = *d, true
	}
	eye := s.status.EyeStatus() == adapter.Active
	expression := s.status.ExpressionStatus() == adapter.Active
	// resend is set when the unchanged values are due again.
	resend := false
	if every := s.ResendInterval(); every > 0 {
		if now := s.now(); now.Sub(s.resentAt) >= every {
			s.resentAt = now
			resend = true
			// The native block below only sends what is tracking.
			clear(s.lastNative)
		}
	}
	native := s.nativeLocked(mode)
	if !native {
		for i, out := range s.outputs {
			msg, ok := out.Process(d)
			if !ok {
				continue
			}
			if dbg != nil {
				dbg.values[i] = msg.Value
			}
			if s.last[i] != nil && valueEqual(s.last[i], msg.Value) &&
				!(resend && tracked(out, eye, expression)) {
				continue
			}
			s.last[i] = msg.Value
			messages = append(messages, msg)
			if dbg != nil {
				dbg.sends[i]++
			}
		}
	}
	// Only feed native tracking while a module is tracking, so an idle VRCFT
	// does not override VRChat's own sources (e.g. Selfie Expression) with
	// zeros.
	if native {
		if eye || expression {
			messages = s.appendNative(messages, vrchat.FaceAddress, vrchat.EncodeFace(d))
		} else {
			delete(s.lastNative, vrchat.FaceAddress)
		}
		// Bone-rotation gaze and the default eyelids read VRChat's eye
		// tracking input, not the face tracking EyeLook*/EyeClosed* keys.
		if eye {
			messages = s.appendNative(messages, params.NativeGazeAddress, params.NativeGaze(d))
			messages = s.appendNative(messages, params.NativeEyesClosedAddress, params.NativeEyesClosed(d))
		} else {
			// Resend as soon as eye tracking comes back.
			delete(s.lastNative, params.NativeGazeAddress)
			delete(s.lastNative, params.NativeEyesClosedAddress)
		}
	}
	if dbg != nil && dbg.rec != nil {
		s.recordLocked(d, messages)
	}
	s.mu.Unlock()

	if err := s.transport.Send(messages); err != nil {
		s.logger.Warn("Failed to send OSC bundle", zap.Error(err))
	}
}

// tracked reports whether the tracking out follows is on. The tracking
// state itself always counts.
func tracked(out params.Output, eye, expression bool) bool {
	switch params.KindOf(out) {
	case params.KindEye:
		return eye
	case params.KindExpression:
		return expression
	}
	return true
}

// appendNative appends a native endpoint message when value differs from
// the one last sent there. Callers hold s.mu.
func (s *Sender) appendNative(messages []params.Message, address string, value any) []params.Message {
	row := -1
	if s.debug != nil {
		if row = s.debug.nativeIndex(address); row >= 0 {
			s.debug.values[row] = value
		}
	}
	if prev, ok := s.lastNative[address]; ok && valueEqual(prev, value) {
		return messages
	}
	s.lastNative[address] = value
	if row >= 0 {
		s.debug.sends[row]++
	}
	return append(messages, params.Message{Address: address, Value: value})
}

// valueEqual compares two message values. []byte is not comparable with ==
// (it would panic through any), so it is handled explicitly. Stored []byte
// values must not be reused by their producer.
func valueEqual(a, b any) bool {
	if x, ok := a.([]byte); ok {
		y, ok := b.([]byte)
		return ok && bytes.Equal(x, y)
	}
	return a == b
}

// SetDefinitions resets every parameter against a new avatar definition.
func (s *Sender) SetDefinitions(defs []params.Definition) {
	s.mu.Lock()
	s.defs = defs
	s.resetLocked()
	stats := s.stats
	s.mu.Unlock()
	if s.OnParametersChanged != nil {
		s.OnParametersChanged(stats)
	}
}

// AllRelevant reports whether every parameter is forced to be sent.
func (s *Sender) AllRelevant() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.allRelevant
}

// SetAllRelevant forces (or stops forcing) every parameter to be sent.
func (s *Sender) SetAllRelevant(v bool) {
	s.mu.Lock()
	if s.allRelevant == v {
		s.mu.Unlock()
		return
	}
	s.allRelevant = v
	s.resetLocked()
	stats := s.stats
	s.mu.Unlock()
	if s.OnParametersChanged != nil {
		s.OnParametersChanged(stats)
	}
}

// Stats returns the current parameter statistics.
func (s *Sender) Stats() ParameterStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

func (s *Sender) resetLocked() {
	s.outputs = params.ResetAll(s.all, s.defs, s.allRelevant)
	// A freshly loaded avatar gets every value once.
	s.last = make([]any, len(s.outputs))
	clear(s.lastNative)
	if s.debug != nil {
		s.debugGeneration++
		s.debug.reset(s.debugGeneration, len(s.outputs))
		if s.debug.rec != nil {
			s.debug.rec.parameters(s.debugParametersLocked())
		}
	}

	stats := ParameterStats{Count: len(s.outputs)}
	var deprecated []string
	for _, o := range s.outputs {
		if strings.HasPrefix(o.Address(), "/tracking/") {
			stats.HasNative = true
		}
		if o.Deprecated() {
			deprecated = append(deprecated, o.Name())
		}
	}
	stats.Deprecated = len(deprecated)
	s.stats = stats

	s.logger.Debug("Configuration loaded. Checking for native tracking parameters...")
	if stats.HasNative {
		s.logger.Warn("Native tracking parameters detected.")
	}
	s.logger.Info("Parameters loaded", zap.Int("count", stats.Count))
	if len(deprecated) > 0 {
		s.logger.Warn("Legacy parameters detected. Please consider updating the avatar to use the latest documented parameters.", zap.Int("count", len(deprecated)))
		s.logger.Debug("Loaded deprecated parameters", zap.Strings("parameters", deprecated))
	}
}
