package service

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"go.uber.org/zap"

	"github.com/SayukiDev/VRCFaceTrackingGO/internal/calibration"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/chime"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/mixer"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/router"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/settings"
)

// calibrationFile holds the calibration profile in a module's data folder.
// What a module reports for a face differs per device, so every module has
// its own.
const calibrationFile = "calibration.json"

// CalibrationPose is one pose and whether the user recorded it.
type CalibrationPose struct {
	ID string `json:"id"`
	// Regions are the face regions the pose corrects: "eyes", "brows"
	// and "mouth". The neutral pose has none.
	Regions  []string `json:"regions"`
	Recorded bool     `json:"recorded"`
}

// CalibrationState is everything the calibration UI shows.
type CalibrationState struct {
	// ModuleID and ModuleName are the module providing expressions, whose
	// profile this is. Both are "" while there is none.
	ModuleID   string `json:"moduleId"`
	ModuleName string `json:"moduleName"`
	// Tracking reports whether that module delivers data, without which
	// nothing can be recorded.
	Tracking bool              `json:"tracking"`
	Poses    []CalibrationPose `json:"poses"`
	// Phase is "idle", "countdown" or "recording". Pose is the pose being
	// recorded and Remaining the seconds of countdown left.
	Phase     string `json:"phase"`
	Pose      string `json:"pose"`
	Remaining int    `json:"remaining"`
	// CountdownSec is the countdown before a recording; 0 records at once.
	CountdownSec int `json:"countdownSec"`
	// Sound reports whether recordings are accompanied by sounds.
	Sound bool `json:"sound"`
}

// calibrationState is the calibration part of the Service. Nothing may call
// into the router while holding mu: the router reports module changes with
// its own lock held.
type calibrationState struct {
	mu         sync.Mutex
	moduleID   string
	moduleName string
	tracking   bool
	profile    calibration.Profile

	// The running recording. run identifies it, so a recording that was
	// replaced or cancelled cannot touch the state of its successor.
	run    int
	cancel context.CancelFunc
	phase  calibration.Phase
	pose   string
	left   int
}

var regionNames = map[mixer.Region]string{
	mixer.RegionEyes:  "eyes",
	mixer.RegionBrows: "brows",
	mixer.RegionMouth: "mouth",
}

// CalibrationState returns the current profile and recording progress.
func (s *Service) CalibrationState() CalibrationState {
	c := &s.calibration
	c.mu.Lock()
	defer c.mu.Unlock()
	cfg := s.store.Get()
	st := CalibrationState{
		ModuleID:     c.moduleID,
		ModuleName:   c.moduleName,
		Tracking:     c.tracking,
		Phase:        string(calibration.PhaseIdle),
		CountdownSec: cfg.CalibrationCountdownSec,
		Sound:        cfg.CalibrationSound,
	}
	if c.cancel != nil {
		st.Phase, st.Pose, st.Remaining = string(c.phase), c.pose, c.left
	}
	for _, p := range calibration.Poses {
		regions := make([]string, 0, len(p.Regions))
		for _, r := range p.Regions {
			regions = append(regions, regionNames[r])
		}
		_, recorded := c.profile.Poses[p.ID]
		st.Poses = append(st.Poses, CalibrationPose{ID: p.ID, Regions: regions, Recorded: recorded})
	}
	return st
}

func (s *Service) notifyCalibration() { s.listener.OnCalibrationChanged(s.CalibrationState()) }

// calibrationModulesChanged follows the module that provides expressions:
// its profile is the one applied and recorded into. It runs inside the
// router's change callback.
func (s *Service) calibrationModulesChanged(mods []router.ModuleInfo) {
	var id, name string
	var tracking bool
	for _, m := range mods {
		if m.UsingExpression {
			id, name = m.ID, m.Name
			tracking = m.ExpressionActive && !m.Stale
			break
		}
	}
	c := &s.calibration
	c.mu.Lock()
	if id == c.moduleID && name == c.moduleName && tracking == c.tracking {
		c.mu.Unlock()
		return
	}
	if id != c.moduleID {
		// A recording of the previous module's face is worthless now.
		s.stopCaptureLocked()
		c.profile = s.loadCalibration(id)
		s.mixer.SetCalibration(calibration.Build(c.profile))
	}
	c.moduleID, c.moduleName, c.tracking = id, name, tracking
	c.mu.Unlock()
	s.notifyCalibration()
}

func (s *Service) loadCalibration(id string) calibration.Profile {
	if id == "" {
		return calibration.Profile{}
	}
	raw, err := s.data.ReadFile(id, calibrationFile)
	if err != nil || raw == nil {
		if err != nil {
			s.logger.Warn("Failed to read calibration", zap.String("module", id), zap.Error(err))
		}
		return calibration.Profile{}
	}
	p, err := calibration.Decode(raw)
	if err != nil {
		s.logger.Warn("Ignoring unreadable calibration", zap.String("module", id), zap.Error(err))
		return calibration.Profile{}
	}
	return p
}

// setProfileLocked stores a changed profile and applies it. The profile is
// applied even when it could not be saved.
func (s *Service) setProfileLocked(p calibration.Profile) error {
	c := &s.calibration
	c.profile = p
	s.mixer.SetCalibration(calibration.Build(p))
	raw, err := p.Encode()
	if err != nil {
		return err
	}
	return s.data.WriteFile(c.moduleID, calibrationFile, raw)
}

func (s *Service) stopCaptureLocked() {
	c := &s.calibration
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
	c.run++
}

// cue plays a recording sound if the user wants them. They let the user
// follow a recording with the eyes closed or the headset on.
func (s *Service) cue(c chime.Cue) {
	if s.playCue == nil || !s.store.Get().CalibrationSound {
		return
	}
	if err := s.playCue(c); err != nil {
		s.cueFailed.Do(func() { s.logger.Warn("Cannot play calibration sounds", zap.Error(err)) })
	}
}

// StartCalibrationCapture records one pose in the background: a countdown,
// then a short recording whose result becomes the pose. It replaces a
// recording that is still running. Progress and the result are reported
// through Listener.OnCalibrationChanged.
func (s *Service) StartCalibrationCapture(pose string) error {
	if !calibration.Known(pose) {
		return fmt.Errorf("unknown pose %q", pose)
	}
	countdown := s.store.Get().CalibrationCountdownSec
	c := &s.calibration
	c.mu.Lock()
	if c.moduleID == "" || !c.tracking {
		c.mu.Unlock()
		return errors.New("no face tracking data to record")
	}
	if _, ok := c.profile.Poses[calibration.Neutral]; !ok && pose != calibration.Neutral {
		c.mu.Unlock()
		return errors.New("record the neutral pose first")
	}
	s.stopCaptureLocked()
	ctx, cancel := context.WithCancel(s.ctx)
	run, moduleID := c.run, c.moduleID
	c.cancel, c.pose, c.left = cancel, pose, countdown
	c.phase = calibration.PhaseCountdown
	if countdown == 0 {
		c.phase = calibration.PhaseRecording
	}
	c.mu.Unlock()
	s.notifyCalibration()

	s.loading.Go(func() {
		defer cancel()
		rec := calibration.Recorder{Source: s.router.Snapshot}
		sample, err := rec.Record(ctx, countdown, func(phase calibration.Phase, left int) {
			c.mu.Lock()
			current := c.run == run
			if current {
				c.phase, c.left = phase, left
			}
			c.mu.Unlock()
			if current {
				if phase == calibration.PhaseCountdown {
					s.cue(chime.Tick)
				} else {
					s.cue(chime.Start)
				}
				s.notifyCalibration()
			}
		})

		c.mu.Lock()
		if c.run != run {
			// Cancelled or replaced; whoever did that reported it.
			c.mu.Unlock()
			return
		}
		c.cancel = nil
		saved := err == nil && c.moduleID == moduleID
		if saved {
			if err := s.setProfileLocked(c.profile.With(pose, sample)); err != nil {
				s.logger.Warn("Failed to save calibration", zap.String("module", moduleID), zap.Error(err))
			}
		}
		c.mu.Unlock()
		if saved {
			s.cue(chime.Done)
		}
		s.notifyCalibration()
	})
	return nil
}

// CancelCalibrationCapture stops a running recording without recording
// anything.
func (s *Service) CancelCalibrationCapture() {
	c := &s.calibration
	c.mu.Lock()
	s.stopCaptureLocked()
	c.mu.Unlock()
	s.notifyCalibration()
}

// ClearCalibrationPose forgets one recorded pose. Clearing the neutral pose
// forgets every pose, as the others are measured against it.
func (s *Service) ClearCalibrationPose(pose string) error {
	if !calibration.Known(pose) {
		return fmt.Errorf("unknown pose %q", pose)
	}
	return s.changeProfile(func(p calibration.Profile) calibration.Profile { return p.Without(pose) })
}

// ResetCalibration forgets every recorded pose of the current module.
func (s *Service) ResetCalibration() error {
	return s.changeProfile(func(calibration.Profile) calibration.Profile { return calibration.Profile{} })
}

func (s *Service) changeProfile(fn func(calibration.Profile) calibration.Profile) error {
	c := &s.calibration
	c.mu.Lock()
	if c.moduleID == "" {
		c.mu.Unlock()
		return errors.New("no face tracking module is in use")
	}
	s.stopCaptureLocked()
	err := s.setProfileLocked(fn(c.profile))
	c.mu.Unlock()
	s.notifyCalibration()
	return err
}

// SetCalibrationCountdown sets the countdown before a recording, in
// seconds, and persists it. 0 records at once.
func (s *Service) SetCalibrationCountdown(sec int) {
	sec = max(0, min(calibration.MaxCountdown, sec))
	s.store.Update(func(c *settings.Settings) { c.CalibrationCountdownSec = sec })
	s.notifyCalibration()
}

// SetCalibrationSound switches the recording sounds on or off and persists
// the choice.
func (s *Service) SetCalibrationSound(on bool) {
	s.store.Update(func(c *settings.Settings) { c.CalibrationSound = on })
	s.notifyCalibration()
}
