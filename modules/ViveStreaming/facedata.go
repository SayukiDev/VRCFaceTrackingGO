package main

import (
	"math"
	"strconv"
	"strings"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// Indexes into the comma separated eye data (FaceData.EyeDataIndex).
//
// The full eye data has 37 values: gaze and openness (0..19), eye
// expressions (20..33), a timestamp (34) and the pupil diameters (35, 36).
// Without eye expressions it has 23: gaze and openness, the timestamp (20)
// and the pupil diameters (21, 22). Older servers send only 21.
const (
	eyeLeftDirX      = 9
	eyeLeftDirY      = 10
	eyeRightDirX     = 15
	eyeRightDirY     = 16
	eyeLeftOpenness  = 18
	eyeRightOpenness = 19
	eyeLeftWide      = 21
	eyeRightWide     = 23
	eyeLeftSqueeze   = 24
	eyeRightSqueeze  = 25
	eyeLeftPupil     = 35
	eyeRightPupil    = 36
	eyeFullLength    = 37
	eyeNoExprLength  = 23
	eyeNoPupilLength = 21
	eyeNoExprPupilL  = 21
	eyeNoExprPupilR  = 22
)

// Indexes into the comma separated lip data (FaceData.LipDataIndex).
const (
	lipJawRight = iota
	lipJawLeft
	lipJawForward
	lipJawOpen
	lipMouthApeShape
	lipMouthUpperRight
	lipMouthUpperLeft
	lipMouthLowerRight
	lipMouthLowerLeft
	lipMouthUpperOverturn
	lipMouthLowerOverturn
	lipMouthPout
	lipMouthSmileRight
	lipMouthSmileLeft
	lipMouthSadRight
	lipMouthSadLeft
	lipCheekPuffRight
	lipCheekPuffLeft
	lipCheekSuck
	lipMouthUpperUpRight
	lipMouthUpperUpLeft
	lipMouthLowerDownRight
	lipMouthLowerDownLeft
	lipMouthUpperInside
	lipMouthLowerInside
	lipMouthLowerOverlay
	lipTongueLongStep1
	lipTongueLeft
	lipTongueRight
	lipTongueUp
	lipTongueDown
	lipTongueRoll
	lipTongueLongStep2
	lipTongueUpRightMorph
	lipTongueUpLeftMorph
	lipTongueDownRightMorph
	lipTongueDownLeftMorph
)

// values is one comma separated data string from the server.
type values []string

func split(s string) values { return strings.Split(s, ",") }

// get parses the value at i. It fails for a missing, empty or NaN value so
// the caller keeps the previous one (FaceData.SafeParse).
func (v values) get(i int) (float32, bool) {
	if i >= len(v) {
		return 0, false
	}
	s := strings.TrimSpace(v[i])
	if s == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 32)
	if err != nil || math.IsNaN(f) {
		return 0, false
	}
	return float32(f), true
}

// set writes the value at i into every shape when it parses.
func (v values) set(data *tracking.TrackingData, i int, shapes ...tracking.UnifiedExpression) {
	if f, ok := v.get(i); ok {
		for _, s := range shapes {
			data.Shapes[s].Weight = f
		}
	}
}

// updateEyeGaze writes gaze, openness and pupil diameters
// (FaceData.UpdateEyeGaze).
func updateEyeGaze(eye *tracking.EyeData, v values) {
	if len(v) > eyeRightOpenness {
		if x, ok := v.get(eyeLeftDirX); ok {
			if y, ok := v.get(eyeLeftDirY); ok {
				eye.Left.Gaze = tracking.Vector2{X: x, Y: y}
			}
		}
		if x, ok := v.get(eyeRightDirX); ok {
			if y, ok := v.get(eyeRightDirY); ok {
				eye.Right.Gaze = tracking.Vector2{X: x, Y: y}
			}
		}
		if f, ok := v.get(eyeLeftOpenness); ok {
			eye.Left.Openness = f
		}
		if f, ok := v.get(eyeRightOpenness); ok {
			eye.Right.Openness = f
		}
	}

	left, right := eyeLeftPupil, eyeRightPupil
	switch {
	case len(v) == eyeNoExprLength:
		left, right = eyeNoExprPupilL, eyeNoExprPupilR
	case len(v) <= eyeRightPupil:
		return
	}
	if f, ok := v.get(left); ok {
		eye.Left.PupilDiameterMM = f
	}
	if f, ok := v.get(right); ok {
		eye.Right.PupilDiameterMM = f
	}
}

// updateEyeExpression writes the eye and brow shapes
// (FaceData.UpdateEyeExpression). Wide also raises the brows and squeeze
// lowers them.
func updateEyeExpression(data *tracking.TrackingData, v values) {
	if len(v) <= eyeRightSqueeze {
		return
	}
	v.set(data, eyeLeftWide, tracking.EyeWideLeft, tracking.BrowInnerUpLeft, tracking.BrowOuterUpLeft)
	v.set(data, eyeRightWide, tracking.EyeWideRight, tracking.BrowInnerUpRight, tracking.BrowOuterUpRight)
	v.set(data, eyeLeftSqueeze, tracking.EyeSquintLeft, tracking.BrowPinchLeft, tracking.BrowLowererLeft)
	v.set(data, eyeRightSqueeze, tracking.EyeSquintRight, tracking.BrowPinchRight, tracking.BrowLowererRight)
}

// updateLipExpression writes the mouth, cheek and tongue shapes
// (FaceData.UpdateLipExpression). Like upstream, sums and differences are
// not clamped.
func updateLipExpression(data *tracking.TrackingData, v values) {
	if len(v) < lipTongueDownLeftMorph {
		return
	}
	set := func(u tracking.UnifiedExpression, f float32) { data.Shapes[u].Weight = f }
	// combine writes op(a, b) into every shape when both values parse.
	combine := func(a, b int, op func(x, y float32) float32, shapes ...tracking.UnifiedExpression) {
		x, ok1 := v.get(a)
		y, ok2 := v.get(b)
		if ok1 && ok2 {
			for _, s := range shapes {
				set(s, op(x, y))
			}
		}
	}
	sum := func(x, y float32) float32 { return x + y }
	diff := func(x, y float32) float32 { return x - y }

	combine(lipJawOpen, lipMouthApeShape, sum, tracking.JawOpen)
	v.set(data, lipJawLeft, tracking.JawLeft)
	v.set(data, lipJawRight, tracking.JawRight)
	v.set(data, lipJawForward, tracking.JawForward)
	v.set(data, lipMouthApeShape, tracking.MouthClosed)

	combine(lipMouthUpperUpRight, lipMouthUpperOverturn, diff, tracking.MouthUpperUpRight, tracking.MouthUpperDeepenRight)
	combine(lipMouthUpperUpLeft, lipMouthUpperOverturn, diff, tracking.MouthUpperUpLeft, tracking.MouthUpperDeepenLeft)
	combine(lipMouthLowerDownLeft, lipMouthLowerOverturn, diff, tracking.MouthLowerDownLeft)
	combine(lipMouthLowerDownRight, lipMouthLowerOverturn, diff, tracking.MouthLowerDownRight)

	v.set(data, lipMouthPout, tracking.LipPuckerUpperLeft, tracking.LipPuckerLowerLeft, tracking.LipPuckerUpperRight, tracking.LipPuckerLowerRight)
	v.set(data, lipMouthUpperOverturn, tracking.LipFunnelUpperLeft, tracking.LipFunnelUpperRight, tracking.LipFunnelLowerLeft, tracking.LipFunnelLowerRight)
	v.set(data, lipMouthUpperInside, tracking.LipSuckUpperLeft, tracking.LipSuckUpperRight)
	v.set(data, lipMouthLowerInside, tracking.LipSuckLowerLeft, tracking.LipSuckLowerRight)

	v.set(data, lipMouthUpperLeft, tracking.MouthUpperLeft)
	v.set(data, lipMouthUpperRight, tracking.MouthUpperRight)
	v.set(data, lipMouthLowerLeft, tracking.MouthLowerLeft)
	v.set(data, lipMouthLowerRight, tracking.MouthLowerRight)

	v.set(data, lipMouthSmileLeft, tracking.MouthCornerPullLeft, tracking.MouthCornerSlantLeft, tracking.CheekSquintLeft, tracking.MouthDimpleLeft)
	v.set(data, lipMouthSmileRight, tracking.MouthCornerPullRight, tracking.MouthCornerSlantRight, tracking.CheekSquintRight, tracking.MouthDimpleRight)
	v.set(data, lipMouthSadLeft, tracking.MouthFrownLeft, tracking.MouthStretchLeft)
	v.set(data, lipMouthSadRight, tracking.MouthFrownRight, tracking.MouthStretchRight)

	if f, ok := v.get(lipMouthLowerOverlay); ok {
		set(tracking.MouthRaiserLower, f)
		if inside, ok := v.get(lipMouthUpperInside); ok {
			set(tracking.MouthRaiserUpper, f-inside)
		}
	}

	v.set(data, lipCheekPuffLeft, tracking.CheekPuffLeft)
	v.set(data, lipCheekPuffRight, tracking.CheekPuffRight)
	v.set(data, lipCheekSuck, tracking.CheekSuckLeft, tracking.CheekSuckRight)

	combine(lipTongueLongStep1, lipTongueLongStep2, func(x, y float32) float32 { return (x + y) / 2 }, tracking.TongueOut)
	v.set(data, lipTongueUp, tracking.TongueUp)
	v.set(data, lipTongueDown, tracking.TongueDown)
	v.set(data, lipTongueLeft, tracking.TongueLeft)
	v.set(data, lipTongueRight, tracking.TongueRight)
	v.set(data, lipTongueRoll, tracking.TongueRoll)
}
