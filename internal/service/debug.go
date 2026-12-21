package service

import (
	"runtime"

	"github.com/SayukiDev/VRCFaceTrackingGO/internal/metadata"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/sender"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/settings"
)

// Gremlin reports whether the risky settings are unlocked.
func (s *Service) Gremlin() bool { return s.store.Get().Gremlin }

// SetGremlin locks or unlocks the risky settings. Locking them also
// switches off the ones that only apply while unlocked: debug mode and
// forcing every parameter to be sent.
func (s *Service) SetGremlin(on bool) {
	s.store.Update(func(c *settings.Settings) { c.Gremlin = on })
	if !on {
		s.SetDebug(false)
		s.SetAllParametersRelevant(false)
	}
}

// Debug reports whether debug mode is on.
func (s *Service) Debug() bool { return s.sender.Debug() }

// SetDebug persists and applies debug mode. While it is off the sender
// keeps no per-parameter state and nothing can be recorded.
func (s *Service) SetDebug(on bool) {
	s.sender.SetDebug(on)
	s.store.Update(func(c *settings.Settings) { c.Debug = on })
}

// DebugInfo returns the rows of the debug page.
func (s *Service) DebugInfo() sender.DebugInfo { return s.sender.DebugInfo() }

// DebugFrame returns the live values of the debug page.
func (s *Service) DebugFrame() sender.DebugFrame { return s.sender.DebugFrame() }

// StartRecording records the tracking data and every sent message to path.
// The file starts with the state someone reading it needs to make sense of
// the rest.
func (s *Service) StartRecording(path string) error {
	avatar := s.Avatar()
	return s.sender.StartRecording(path, map[string]any{
		"app":         metadata.Info.Name,
		"version":     metadata.Info.Info.ProductVersion,
		"os":          runtime.GOOS,
		"arch":        runtime.GOARCH,
		"outputMode":  s.OutputMode(),
		"output":      s.sender.OutputStatus(),
		"oscMode":     s.OSCMode(),
		"allRelevant": s.sender.AllRelevant(),
		"timing":      s.Timing(),
		"avatar":      map[string]string{"name": avatar.Name, "id": avatar.ID},
		"modules":     s.Modules(),
	})
}

// StopRecording ends the running recording and returns its final state.
func (s *Service) StopRecording() sender.RecordingStatus { return s.sender.StopRecording() }
