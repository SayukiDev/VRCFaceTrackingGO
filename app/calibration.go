package app

import "github.com/SayukiDev/VRCFaceTrackingGO/internal/service"

func (a *App) GetCalibration() service.CalibrationState { return a.svc.CalibrationState() }

// StartCalibrationCapture records one pose after the countdown. Progress
// arrives as calibration:changed events.
func (a *App) StartCalibrationCapture(pose string) error {
	return a.svc.StartCalibrationCapture(pose)
}

func (a *App) CancelCalibrationCapture() { a.svc.CancelCalibrationCapture() }

// ClearCalibrationPose forgets one pose; the neutral pose takes every other
// pose with it.
func (a *App) ClearCalibrationPose(pose string) error { return a.svc.ClearCalibrationPose(pose) }

func (a *App) ResetCalibration() error { return a.svc.ResetCalibration() }

// SetCalibrationCountdown sets the seconds before a recording starts.
func (a *App) SetCalibrationCountdown(sec int) { a.svc.SetCalibrationCountdown(sec) }

// SetCalibrationSound switches the sounds that accompany a recording.
func (a *App) SetCalibrationSound(on bool) { a.svc.SetCalibrationSound(on) }
