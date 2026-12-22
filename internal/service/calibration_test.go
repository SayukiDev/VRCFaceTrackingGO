package service

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/SayukiDev/VRCFaceTrackingGO/internal/calibration"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/chime"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/mixer"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/moduledata"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/router"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// expressionModule is the module list the router reports while id provides
// expressions.
func expressionModule(id string, active bool) []router.ModuleInfo {
	return []router.ModuleInfo{{
		ID: id, Name: "Module " + id,
		Activity: router.Activity{Active: active, UsingExpression: true, ExpressionActive: active},
	}}
}

func recorded(st CalibrationState, pose string) bool {
	for _, p := range st.Poses {
		if p.ID == pose {
			return p.Recorded
		}
	}
	return false
}

// waitIdle waits for a running recording to finish.
func waitIdle(t *testing.T, s *Service) CalibrationState {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st := s.CalibrationState(); st.Phase == string(calibration.PhaseIdle) {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("recording did not finish")
	return CalibrationState{}
}

func TestCalibrationCaptureIsStoredPerModule(t *testing.T) {
	s, dataDir := moduleService(t)
	s.SetCalibrationCountdown(0)

	if err := s.StartCalibrationCapture(calibration.Neutral); err == nil {
		t.Fatal("recorded without a face tracking module")
	}
	s.calibrationModulesChanged(expressionModule("a", false))
	if err := s.StartCalibrationCapture(calibration.Neutral); err == nil {
		t.Fatal("recorded while the module delivers no data")
	}
	s.calibrationModulesChanged(expressionModule("a", true))
	if err := s.StartCalibrationCapture("jawOpen"); err == nil {
		t.Fatal("recorded a pose before the neutral pose")
	}
	if err := s.StartCalibrationCapture("noSuchPose"); err == nil {
		t.Fatal("recorded an unknown pose")
	}

	var cueMu sync.Mutex
	var cues []chime.Cue
	s.playCue = func(c chime.Cue) error {
		cueMu.Lock()
		defer cueMu.Unlock()
		cues = append(cues, c)
		return nil
	}
	if err := s.StartCalibrationCapture(calibration.Neutral); err != nil {
		t.Fatal(err)
	}
	st := waitIdle(t, s)
	s.loading.Wait()
	// Without a countdown: the recording starts, then it is saved.
	if !slices.Equal(cues, []chime.Cue{chime.Start, chime.Done}) {
		t.Fatalf("cues: %v", cues)
	}
	s.SetCalibrationSound(false)
	if err := s.StartCalibrationCapture(calibration.Neutral); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s)
	s.loading.Wait()
	if len(cues) != 2 || s.CalibrationState().Sound {
		t.Fatalf("cues played while switched off: %v", cues)
	}
	if !recorded(st, calibration.Neutral) || st.ModuleID != "a" || !st.Tracking {
		t.Fatalf("neutral not recorded: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(moduledata.Dir(dataDir), "a", calibrationFile)); err != nil {
		t.Fatal(err)
	}

	// Another module starts with an empty profile; the first one keeps its own.
	s.calibrationModulesChanged(expressionModule("b", true))
	if st := s.CalibrationState(); recorded(st, calibration.Neutral) || st.ModuleID != "b" {
		t.Fatalf("profile leaked to another module: %+v", st)
	}
	s.calibrationModulesChanged(expressionModule("a", true))
	if !recorded(s.CalibrationState(), calibration.Neutral) {
		t.Fatal("profile not restored")
	}

	if err := s.ClearCalibrationPose(calibration.Neutral); err != nil {
		t.Fatal(err)
	}
	s.calibrationModulesChanged(nil)
	s.calibrationModulesChanged(expressionModule("a", true))
	if recorded(s.CalibrationState(), calibration.Neutral) {
		t.Fatal("cleared pose came back")
	}
}

func TestCalibrationCaptureCanBeCancelled(t *testing.T) {
	s, _ := moduleService(t)
	s.SetCalibrationCountdown(calibration.MaxCountdown + 5)
	if got := s.CalibrationState().CountdownSec; got != calibration.MaxCountdown {
		t.Fatalf("countdown = %d", got)
	}
	s.calibrationModulesChanged(expressionModule("a", true))
	if err := s.StartCalibrationCapture(calibration.Neutral); err != nil {
		t.Fatal(err)
	}
	if st := s.CalibrationState(); st.Phase != string(calibration.PhaseCountdown) || st.Pose != calibration.Neutral {
		t.Fatalf("state while counting down: %+v", st)
	}
	s.CancelCalibrationCapture()
	st := s.CalibrationState()
	if st.Phase != string(calibration.PhaseIdle) || recorded(st, calibration.Neutral) {
		t.Fatalf("state after cancelling: %+v", st)
	}
	s.loading.Wait()
}

func TestCalibrationModelFollowsModule(t *testing.T) {
	s, _ := moduleService(t)
	// Module a has a profile: the jaw rests at 0.05 and only reaches 0.6.
	neutral := calibration.SampleOf(tracking.NewTrackingData())
	neutral[tracking.JawOpen] = 0.05
	open := neutral
	open[tracking.JawOpen] = 0.6
	raw, err := calibration.Profile{}.With(calibration.Neutral, neutral).With("jawOpen", open).Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.data.WriteFile("a", calibrationFile, raw); err != nil {
		t.Fatal(err)
	}

	jaw := func() float32 {
		in := tracking.NewTrackingData()
		in.Shapes[tracking.JawOpen].Weight = 0.6
		return s.mixer.Mix(in).Shapes[tracking.JawOpen].Weight
	}
	s.mixer.SetConfig(mixer.Config{Enabled: true, Calibration: mixer.DefaultCalibrationConfig()})
	if got := jaw(); got != 0.6 {
		t.Fatalf("corrected without a module: %v", got)
	}
	s.calibrationModulesChanged(expressionModule("a", true))
	if got := jaw(); got < 0.9 {
		t.Fatalf("profile of the module not applied: %v", got)
	}
	s.calibrationModulesChanged(expressionModule("b", true))
	if got := jaw(); got != 0.6 {
		t.Fatalf("profile applied to another module: %v", got)
	}
}
