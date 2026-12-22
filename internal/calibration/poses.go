// Package calibration records the user's facial poses and turns them into
// the model the mixer's calibration stage applies.
//
// The method and the reference poses come from Pinch
// (https://github.com/Chinglem/Pinch, MIT, Copyright (c) 2026 Shen),
// rebuilt on Unified Expressions so it works with any module.
package calibration

import (
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/mixer"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// Neutral is the relaxed face every other pose is measured against.
const Neutral = "neutral"

// Pose is one face the user is asked to make.
type Pose struct {
	ID string
	// Regions are the face regions the pose is an anchor of. Neutral has
	// none.
	Regions []mixer.Region
}

var (
	eyes         = []mixer.Region{mixer.RegionEyes}
	brows        = []mixer.Region{mixer.RegionBrows}
	mouth        = []mixer.Region{mixer.RegionMouth}
	eyesAndMouth = []mixer.Region{mixer.RegionEyes, mixer.RegionMouth}
)

// Poses lists every pose in the order the UI shows them.
var Poses = []Pose{
	{ID: Neutral},
	{ID: "smileClosed", Regions: eyesAndMouth},
	{ID: "grin", Regions: eyesAndMouth},
	{ID: "laugh", Regions: eyesAndMouth},
	{ID: "frown", Regions: mouth},
	{ID: "mouthDown", Regions: mouth},
	{ID: "jawHalf", Regions: mouth},
	{ID: "jawOpen", Regions: mouth},
	{ID: "mouthLeft", Regions: mouth},
	{ID: "mouthRight", Regions: mouth},
	{ID: "pucker", Regions: mouth},
	{ID: "cheekPuff", Regions: mouth},
	{ID: "teeth", Regions: mouth},
	{ID: "lipTuck", Regions: mouth},
	{ID: "tongueOut", Regions: mouth},
	{ID: "eyesClosed", Regions: eyes},
	{ID: "leftEyeClosed", Regions: eyes},
	{ID: "rightEyeClosed", Regions: eyes},
	{ID: "eyesWide", Regions: eyes},
	{ID: "browRaise", Regions: brows},
	{ID: "browLower", Regions: brows},
}

// Known reports whether id names a pose.
func Known(id string) bool {
	for _, p := range Poses {
		if p.ID == id {
			return true
		}
	}
	return false
}

const (
	nameOpennessLeft  = "EyeOpennessLeft"
	nameOpennessRight = "EyeOpennessRight"
)

// ChannelName returns the name of a calibration channel as used in files.
func ChannelName(ch int) string {
	switch ch {
	case mixer.ChannelOpennessLeft:
		return nameOpennessLeft
	case mixer.ChannelOpennessRight:
		return nameOpennessRight
	}
	return tracking.UnifiedExpression(ch).String()
}

var channelByName = func() map[string]int {
	m := make(map[string]int, mixer.ChannelCount)
	for ch := range mixer.ChannelCount {
		m[ChannelName(ch)] = ch
	}
	return m
}()

// regionOf returns the region a channel belongs to. Everything that is
// neither eye nor brow is matched with the mouth, as cheeks, nose and jaw
// move with it.
func regionOf(ch int) mixer.Region {
	switch ch {
	case mixer.ChannelOpennessLeft, mixer.ChannelOpennessRight:
		return mixer.RegionEyes
	}
	switch e := tracking.UnifiedExpression(ch); {
	case e >= tracking.EyeSquintRight && e <= tracking.EyeWideLeft:
		return mixer.RegionEyes
	case e >= tracking.BrowPinchRight && e <= tracking.BrowOuterUpLeft:
		return mixer.RegionBrows
	}
	return mixer.RegionMouth
}

// passThrough reports whether the calibration never writes a channel. No
// pose teaches the tongue, throat or neck, so the module's values stay.
func passThrough(ch int) bool {
	return ch >= int(tracking.TongueOut) && ch < int(tracking.ExpressionCount)
}
