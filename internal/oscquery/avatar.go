// Package oscquery discovers VRChat through mDNS, serves the OSCQuery
// endpoint VRChat expects and resolves the current avatar's parameters.
package oscquery

import "github.com/SayukiDev/VRCFaceTrackingGO/internal/params"

// AvatarInfo describes the currently loaded avatar. Name and ID are empty
// until they are known; the zero value stands for no avatar resolved yet.
type AvatarInfo struct {
	Name string `json:"name"`
	ID   string `json:"id"`
	// FullFaceTracking reports whether the avatar takes VRChat's native
	// face tracking input: Face Tracking with "Use All Tracking Keys" in
	// its descriptor.
	FullFaceTracking bool `json:"fullFaceTracking"`
	// FullFaceTrackingDetected is unset while VRChat did not report
	// FullFaceTracking; builds without native face tracking never do.
	FullFaceTrackingDetected bool                `json:"fullFaceTrackingDetected"`
	Parameters               []params.Definition `json:"-"`
}
