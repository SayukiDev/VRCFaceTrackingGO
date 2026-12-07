package main

import "github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"

// mapping maps the OSC addresses the Babble app sends to Unified
// Expressions, following BabbleExpressions.cs of VRCFT-Babble.
//
// Upstream keeps the map in a dictionary that drops every expression after
// the first one sharing an address, so only LipFunnelLowerLeft,
// LipPuckerLowerLeft, MouthUpperLeft, MouthUpperRight, LipSuckUpperLeft and
// LipSuckLowerLeft are ever set, and funnel, pucker and mouthLeft/Right are
// multiplied by 4 or 2 to make up for the missing shapes. Here every listed
// expression gets the value as is.
var mapping = map[string][]tracking.UnifiedExpression{
	"/cheekPuffLeft":  {tracking.CheekPuffLeft},
	"/cheekPuffRight": {tracking.CheekPuffRight},
	"/cheekSuckLeft":  {tracking.CheekSuckLeft},
	"/cheekSuckRight": {tracking.CheekSuckRight},

	"/jawOpen":    {tracking.JawOpen},
	"/jawForward": {tracking.JawForward},
	"/jawLeft":    {tracking.JawLeft},
	"/jawRight":   {tracking.JawRight},

	"/noseSneerLeft":  {tracking.NoseSneerLeft},
	"/noseSneerRight": {tracking.NoseSneerRight},

	"/mouthFunnel": {tracking.LipFunnelLowerLeft, tracking.LipFunnelLowerRight, tracking.LipFunnelUpperLeft, tracking.LipFunnelUpperRight},
	"/mouthPucker": {tracking.LipPuckerLowerLeft, tracking.LipPuckerLowerRight, tracking.LipPuckerUpperLeft, tracking.LipPuckerUpperRight},
	"/mouthLeft":   {tracking.MouthUpperLeft, tracking.MouthLowerLeft},
	"/mouthRight":  {tracking.MouthUpperRight, tracking.MouthLowerRight},

	"/mouthRollUpper":  {tracking.LipSuckUpperLeft, tracking.LipSuckUpperRight},
	"/mouthRollLower":  {tracking.LipSuckLowerLeft, tracking.LipSuckLowerRight},
	"/mouthShrugUpper": {tracking.MouthRaiserUpper},
	"/mouthShrugLower": {tracking.MouthRaiserLower},
	"/mouthClose":      {tracking.MouthClosed},

	"/mouthSmileLeft":      {tracking.MouthCornerPullLeft},
	"/mouthSmileRight":     {tracking.MouthCornerPullRight},
	"/mouthFrownLeft":      {tracking.MouthFrownLeft},
	"/mouthFrownRight":     {tracking.MouthFrownRight},
	"/mouthDimpleLeft":     {tracking.MouthDimpleLeft},
	"/mouthDimpleRight":    {tracking.MouthDimpleRight},
	"/mouthUpperUpLeft":    {tracking.MouthUpperUpLeft},
	"/mouthUpperUpRight":   {tracking.MouthUpperUpRight},
	"/mouthLowerDownLeft":  {tracking.MouthLowerDownLeft},
	"/mouthLowerDownRight": {tracking.MouthLowerDownRight},
	"/mouthPressLeft":      {tracking.MouthPressLeft},
	"/mouthPressRight":     {tracking.MouthPressRight},
	"/mouthStretchLeft":    {tracking.MouthStretchLeft},
	"/mouthStretchRight":   {tracking.MouthStretchRight},

	"/tongueOut":        {tracking.TongueOut},
	"/tongueUp":         {tracking.TongueUp},
	"/tongueDown":       {tracking.TongueDown},
	"/tongueLeft":       {tracking.TongueLeft},
	"/tongueRight":      {tracking.TongueRight},
	"/tongueRoll":       {tracking.TongueRoll},
	"/tongueBendDown":   {tracking.TongueBendDown},
	"/tongueCurlUp":     {tracking.TongueCurlUp},
	"/tongueSquish":     {tracking.TongueSquish},
	"/tongueFlat":       {tracking.TongueFlat},
	"/tongueTwistLeft":  {tracking.TongueTwistLeft},
	"/tongueTwistRight": {tracking.TongueTwistRight},
}
