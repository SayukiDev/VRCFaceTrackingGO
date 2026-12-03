package main

import (
	"sync"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// bindings maps each PICO shape to the Unified Expressions it drives,
// without compensation. The inner brow is handled apart because X packets
// carry a separate right side.
var bindings = []struct {
	in  shape
	out []tracking.UnifiedExpression
}{
	{eyeSquintL, []tracking.UnifiedExpression{tracking.EyeSquintLeft}},
	{eyeSquintR, []tracking.UnifiedExpression{tracking.EyeSquintRight}},
	{eyeWideL, []tracking.UnifiedExpression{tracking.EyeWideLeft}},
	{eyeWideR, []tracking.UnifiedExpression{tracking.EyeWideRight}},
	{browDownL, []tracking.UnifiedExpression{tracking.BrowPinchLeft, tracking.BrowLowererLeft}},
	{browDownR, []tracking.UnifiedExpression{tracking.BrowPinchRight, tracking.BrowLowererRight}},
	{browOuterUpL, []tracking.UnifiedExpression{tracking.BrowOuterUpLeft}},
	{browOuterUpR, []tracking.UnifiedExpression{tracking.BrowOuterUpRight}},
	{cheekSquintL, []tracking.UnifiedExpression{tracking.CheekSquintLeft}},
	{cheekSquintR, []tracking.UnifiedExpression{tracking.CheekSquintRight}},
	{cheekPuff, []tracking.UnifiedExpression{tracking.CheekPuffLeft, tracking.CheekPuffRight}},
	{jawOpen, []tracking.UnifiedExpression{tracking.JawOpen}},
	{jawLeft, []tracking.UnifiedExpression{tracking.JawLeft}},
	{jawRight, []tracking.UnifiedExpression{tracking.JawRight}},
	{jawForward, []tracking.UnifiedExpression{tracking.JawForward}},
	{mouthClose, []tracking.UnifiedExpression{tracking.MouthClosed}},
	{mouthRollUpper, []tracking.UnifiedExpression{tracking.LipSuckUpperLeft, tracking.LipSuckUpperRight}},
	{mouthRollLower, []tracking.UnifiedExpression{tracking.LipSuckLowerLeft, tracking.LipSuckLowerRight}},
	{mouthFunnel, []tracking.UnifiedExpression{tracking.LipFunnelUpperLeft, tracking.LipFunnelUpperRight, tracking.LipFunnelLowerLeft, tracking.LipFunnelLowerRight}},
	{mouthPucker, []tracking.UnifiedExpression{tracking.LipPuckerUpperLeft, tracking.LipPuckerUpperRight, tracking.LipPuckerLowerLeft, tracking.LipPuckerLowerRight}},
	{mouthUpperUpL, []tracking.UnifiedExpression{tracking.MouthUpperUpLeft, tracking.MouthUpperDeepenLeft}},
	{mouthUpperUpR, []tracking.UnifiedExpression{tracking.MouthUpperUpRight, tracking.MouthUpperDeepenRight}},
	{noseSneerL, []tracking.UnifiedExpression{tracking.NoseSneerLeft}},
	{noseSneerR, []tracking.UnifiedExpression{tracking.NoseSneerRight}},
	{mouthLowerDownL, []tracking.UnifiedExpression{tracking.MouthLowerDownLeft}},
	{mouthLowerDownR, []tracking.UnifiedExpression{tracking.MouthLowerDownRight}},
	{mouthLeft, []tracking.UnifiedExpression{tracking.MouthUpperLeft, tracking.MouthLowerLeft}},
	{mouthRight, []tracking.UnifiedExpression{tracking.MouthUpperRight, tracking.MouthLowerRight}},
	{mouthSmileL, []tracking.UnifiedExpression{tracking.MouthCornerPullLeft, tracking.MouthCornerSlantLeft}},
	{mouthSmileR, []tracking.UnifiedExpression{tracking.MouthCornerPullRight, tracking.MouthCornerSlantRight}},
	{mouthFrownL, []tracking.UnifiedExpression{tracking.MouthFrownLeft}},
	{mouthFrownR, []tracking.UnifiedExpression{tracking.MouthFrownRight}},
	{mouthStretchL, []tracking.UnifiedExpression{tracking.MouthStretchLeft}},
	{mouthStretchR, []tracking.UnifiedExpression{tracking.MouthStretchRight}},
	{mouthDimpleL, []tracking.UnifiedExpression{tracking.MouthDimpleLeft}},
	{mouthDimpleR, []tracking.UnifiedExpression{tracking.MouthDimpleRight}},
	{mouthShrugUpper, []tracking.UnifiedExpression{tracking.MouthRaiserUpper}},
	{mouthShrugLower, []tracking.UnifiedExpression{tracking.MouthRaiserLower}},
	{mouthPressL, []tracking.UnifiedExpression{tracking.MouthPressLeft}},
	{mouthPressR, []tracking.UnifiedExpression{tracking.MouthPressRight}},
	{tongueOut, []tracking.UnifiedExpression{tracking.TongueOut}},
}

// The eye-region expressions belong to the eye tracking the host grants;
// everything else the module drives belongs to expression tracking.
var (
	leftEyeChannels = []tracking.UnifiedExpression{
		tracking.EyeSquintLeft, tracking.EyeWideLeft, tracking.BrowPinchLeft,
		tracking.BrowLowererLeft, tracking.BrowInnerUpLeft, tracking.BrowOuterUpLeft,
	}
	rightEyeChannels = []tracking.UnifiedExpression{
		tracking.EyeSquintRight, tracking.EyeWideRight, tracking.BrowPinchRight,
		tracking.BrowLowererRight, tracking.BrowInnerUpRight, tracking.BrowOuterUpRight,
	}
	faceChannels = func() (out []tracking.UnifiedExpression) {
		eye := make(map[tracking.UnifiedExpression]bool)
		for _, c := range leftEyeChannels {
			eye[c] = true
		}
		for _, c := range rightEyeChannels {
			eye[c] = true
		}
		for _, b := range bindings {
			for _, c := range b.out {
				if !eye[c] {
					out = append(out, c)
				}
			}
		}
		return out
	}()
)

// eyeWideGain is the only correction UnifiedPicoModule enables by default.
const eyeWideGain = 2

const (
	pupilMinMM = 1
	pupilMaxMM = 12
)

// frame holds the expressions mapped from one sample; shapes without a
// usable value stay 0.
type frame [tracking.ExpressionCount]float32

func clamp(v, lo, hi float32) float32 { return max(lo, min(v, hi)) }

func mapFace(f *rawFace) *frame {
	var out frame
	for _, b := range bindings {
		if !f.has(b.in) {
			continue
		}
		for _, c := range b.out {
			out[c] = clamp(f.values[b.in], 0, 1)
		}
	}
	if v, ok := f.innerBrow(true); ok {
		out[tracking.BrowInnerUpLeft] = clamp(v, 0, 1)
	}
	if v, ok := f.innerBrow(false); ok {
		out[tracking.BrowInnerUpRight] = clamp(v, 0, 1)
	}
	out[tracking.EyeWideLeft] = clamp(out[tracking.EyeWideLeft]*eyeWideGain, 0, 1)
	out[tracking.EyeWideRight] = clamp(out[tracking.EyeWideRight]*eyeWideGain, 0, 1)
	return &out
}

// eyeState is the gaze and openness last derived for one eye.
type eyeState struct {
	gazeX, gazeY float32
	openness     float32
	hasGaze      bool
	hasOpenness  bool
	// independent* say the value came from an X packet, where each eye has
	// its own quality state.
	independentGaze, independentOpenness bool
}

// output turns accepted samples into tracking data. Values are held until
// newer ones arrive; an unusable eye keeps its own last values and never
// borrows from the other eye.
type output struct {
	granted adapter.Support

	mu     sync.Mutex
	latest tracking.TrackingData
	left   eyeState
	right  eyeState
	// eyeHeld are the eye-region expressions last seen while their eye was
	// usable in an X packet.
	eyeHeld frame
}

func newOutput(granted adapter.Support) *output {
	o := &output{granted: granted}
	o.reset()
	return o
}

// reset returns the output to neutral.
func (o *output) reset() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.latest = *tracking.NewTrackingData()
	o.left, o.right = eyeState{}, eyeState{}
	o.eyeHeld = frame{}
}

func (o *output) read(data *tracking.TrackingData) {
	o.mu.Lock()
	defer o.mu.Unlock()
	data.CopyFrom(&o.latest)
}

func (o *output) write(f *frame, channels []tracking.UnifiedExpression) {
	for _, c := range channels {
		o.latest.Shapes[c].Weight = f[c]
	}
}

// applyEye takes the measured pupil diameter from a native eye sample. Gaze
// and openness always come from the expression shapes.
func (o *output) applyEye(e *rawEye) {
	if !o.granted.Eye {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if e.left.pupilValid && e.left.pupilMM >= pupilMinMM && e.left.pupilMM <= pupilMaxMM {
		o.latest.Eye.Left.PupilDiameterMM = e.left.pupilMM
	}
	if e.right.pupilValid && e.right.pupilMM >= pupilMinMM && e.right.pupilMM <= pupilMaxMM {
		o.latest.Eye.Right.PupilDiameterMM = e.right.pupilMM
	}
}

// applyFace takes a sample whose groups share one clock (A, F, X v1 and the
// legacy format).
func (o *output) applyFace(raw *rawFace) {
	f := raw.withValidity(o.granted.Eye, o.granted.Expression)
	out := mapFace(f)

	o.mu.Lock()
	defer o.mu.Unlock()
	if f.indep != nil && o.granted.Eye {
		o.holdEye(f, out, true, leftEyeChannels)
		o.holdEye(f, out, false, rightEyeChannels)
	} else {
		o.eyeHeld = frame{}
	}
	if o.granted.Expression {
		o.write(out, faceChannels)
	}
	if o.granted.Eye {
		o.write(out, leftEyeChannels)
		o.write(out, rightEyeChannels)
		o.resolveEye(raw, true)
		o.resolveEye(raw, false)
	}
}

// applyEyeGroup takes one eye of a grouped X packet.
func (o *output) applyEyeGroup(raw *rawFace, left bool) {
	if !o.granted.Eye {
		return
	}
	out := mapFace(raw.withValidity(true, false))
	channels := rightEyeChannels
	if left {
		channels = leftEyeChannels
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	o.holdEye(raw, out, left, channels)
	o.write(out, channels)
	o.resolveEye(raw, left)
}

// applyMouthGroup takes the non-eye shapes of a grouped X packet.
func (o *output) applyMouthGroup(raw *rawFace) {
	if !o.granted.Expression {
		return
	}
	out := mapFace(raw.withValidity(false, true))
	o.mu.Lock()
	defer o.mu.Unlock()
	o.write(out, faceChannels)
}

// holdEye keeps the eye-region expressions of an unusable eye at their last
// usable values.
func (o *output) holdEye(f *rawFace, out *frame, left bool, channels []tracking.UnifiedExpression) {
	available := f.eyeAvailable(left)
	for _, c := range channels {
		if available {
			o.eyeHeld[c] = out[c]
		} else {
			out[c] = o.eyeHeld[c]
		}
	}
}

// resolveEye derives the gaze from the EyeLook shapes and the openness from
// 1 - EyeBlink for one side.
func (o *output) resolveEye(f *rawFace, left bool) {
	state, eye := &o.right, &o.latest.Eye.Right
	in, out, up, down, blink := eyeLookInR, eyeLookOutR, eyeLookUpR, eyeLookDownR, eyeBlinkR
	if left {
		state, eye = &o.left, &o.latest.Eye.Left
		in, out, up, down, blink = eyeLookInL, eyeLookOutL, eyeLookUpL, eyeLookDownL, eyeBlinkL
	}

	// The first X packet must not inherit values from the shared validity
	// bit: an eye that starts unusable starts neutral.
	independent := f.indep != nil
	if independent && !state.independentGaze {
		state.hasGaze = false
	}
	if independent && !state.independentOpenness {
		state.hasOpenness = false
	}

	if f.has(in) && f.has(out) && f.has(up) && f.has(down) {
		state.gazeX = f.values[in] - f.values[out]
		if !left {
			state.gazeX = -state.gazeX
		}
		state.gazeY = f.values[up] - f.values[down]
		state.hasGaze, state.independentGaze = true, independent
	}
	if f.has(blink) {
		state.openness = 1 - f.values[blink]
		state.hasOpenness, state.independentOpenness = true, independent
	}

	eye.Gaze.X, eye.Gaze.Y, eye.Openness = 0, 0, 1
	if state.hasGaze {
		eye.Gaze.X, eye.Gaze.Y = clamp(state.gazeX, -1, 1), clamp(state.gazeY, -1, 1)
	}
	if state.hasOpenness {
		eye.Openness = clamp(state.openness, 0, 1)
	}
}
