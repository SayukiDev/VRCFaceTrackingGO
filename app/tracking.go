package app

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/SayukiDev/VRCFaceTrackingGO/internal/metadata"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/osc"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/oscquery"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/router"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/sender"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/service"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/settings"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/plugin"
)

func (a *App) GetModules() []router.ModuleInfo { return a.svc.Modules() }

func (a *App) SetModuleActive(id string, active bool) { a.svc.SetModuleActive(id, active) }

func (a *App) SetModuleTracking(id string, eye, expression bool) {
	a.svc.SetModuleTracking(id, eye, expression)
}

func (a *App) GetTrackingKeep() bool { return a.svc.TrackingKeep() }

// SetTrackingKeep freezes the output on the current tracking data, or
// releases it.
func (a *App) SetTrackingKeep(keep bool) { a.svc.SetTrackingKeep(keep) }

func (a *App) GetModuleCatalog() []router.Registered { return a.svc.ModuleCatalog() }

func (a *App) GetDriverCatalog() []service.Driver { return a.svc.DriverCatalog() }

func (a *App) SetModuleEnabled(id string, enabled bool) error {
	return a.svc.SetModuleEnabled(id, enabled)
}

func (a *App) SetModuleOrder(order []string) error { return a.svc.SetModuleOrder(order) }

func (a *App) SetModuleUse(id string, eye, expression bool) error {
	return a.svc.SetModuleUse(id, eye, expression)
}

func (a *App) GetModuleConfigDirty() bool { return a.svc.ModuleConfigDirty() }

// InstallModule asks for a module or driver program and installs it. It
// returns the installed program's name, or "" when cancelled.
func (a *App) InstallModule() (string, error) {
	path, err := a.app.Dialog.OpenFile().
		SetTitle("Install module").
		AddFilter("VRCFaceTracking module (*"+plugin.HostSuffix+", *"+plugin.HostLauncherSuffix+", *"+plugin.HostFolderSuffix+")",
			"*"+plugin.HostSuffix+";*"+plugin.HostLauncherSuffix+";*"+plugin.HostFolderSuffix).
		PromptForSingleSelection()
	// Cancelling returns an empty path together with an error.
	if path == "" {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	desc, err := a.svc.InstallModule(a.ctx, path)
	if err != nil {
		return "", err
	}
	return desc.Identity().Metadata.Name, nil
}

// InstallDriverModule asks for a module of the kind the driver takes and
// has the driver install it. The new module runs after ReloadModules. It
// reports false when cancelled.
func (a *App) InstallDriverModule(driverID string) (bool, error) {
	dialog := a.app.Dialog.OpenFile().SetTitle("Install module into driver")
	for _, d := range a.svc.DriverCatalog() {
		if d.ID == driverID && len(d.ModuleSuffix) > 0 {
			// The driver names the files it takes.
			dialog.AddFilter(d.Name+" module (*"+strings.Join(d.ModuleSuffix, ", *")+")", "*"+strings.Join(d.ModuleSuffix, ";*"))
		}
	}
	path, err := dialog.PromptForSingleSelection()
	// Cancelling returns an empty path together with an error.
	if path == "" {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, a.svc.InstallDriverModule(a.ctx, driverID, path)
}

// UninstallModule removes a module or driver; deleteData also deletes its
// stored settings.
func (a *App) UninstallModule(id string, deleteData bool) error {
	return a.svc.UninstallModule(a.ctx, id, deleteData)
}

// UninstallAllModules removes every module and driver; deleteData also
// deletes all stored module settings.
func (a *App) UninstallAllModules(deleteData bool) error {
	return a.svc.UninstallAllModules(deleteData)
}

// GetModuleSettings returns the setting values of a module or driver.
func (a *App) GetModuleSettings(id string) (map[string]any, error) {
	return a.svc.ModuleSettings(id)
}

// SetModuleSettings saves the setting values of a module or driver and
// returns them as stored. They apply after ReloadModules.
func (a *App) SetModuleSettings(id string, values map[string]any) (map[string]any, error) {
	return a.svc.SetModuleSettings(id, values)
}

func (a *App) GetTrackingAssignment() router.Assignment { return a.svc.TrackingAssignment() }

// SetTrackingAssignment picks the eye and face module by ID; "" means
// automatic.
func (a *App) SetTrackingAssignment(eye, expression string) error {
	return a.svc.SetTrackingAssignment(router.Assignment{Eye: eye, Expression: expression})
}

func (a *App) ReloadModules() { a.svc.ReloadModules() }

func (a *App) GetAvatar() oscquery.AvatarInfo { return a.svc.Avatar() }

func (a *App) GetParameterStats() sender.ParameterStats { return a.svc.ParameterStats() }

func (a *App) GetOscStatus() service.OscStatus { return a.svc.OscStatus() }

func (a *App) GetOscTarget() osc.Target { return a.svc.Target() }

func (a *App) SetOscTarget(t osc.Target) error { return a.svc.SetTarget(t) }

// GetOscMode returns "oscquery" or "osc".
func (a *App) GetOscMode() string { return string(a.svc.OSCMode()) }

func (a *App) SetOscMode(mode string) error { return a.svc.SetOSCMode(osc.Mode(mode)) }

func (a *App) GetAllParametersRelevant() bool { return a.svc.AllParametersRelevant() }

func (a *App) SetAllParametersRelevant(v bool) { a.svc.SetAllParametersRelevant(v) }

func (a *App) ForceReInit() { a.svc.Reinitialize() }

func (a *App) GetModuleTiming() settings.Timing { return a.svc.Timing() }

func (a *App) SetModuleTiming(t settings.Timing) error { return a.svc.SetTiming(t) }

// Output modes cross the binding as plain strings; Wails does not generate
// TypeScript types for named string types.
func (a *App) GetOutputMode() string { return string(a.svc.OutputMode()) }

func (a *App) SetOutputMode(m string) error { return a.svc.SetOutputMode(sender.OutputMode(m)) }

func (a *App) GetDebugEnabled() bool { return a.svc.Debug() }

// SetDebugEnabled switches the debug page and its bookkeeping on or off.
func (a *App) SetDebugEnabled(on bool) { a.svc.SetDebug(on) }

func (a *App) GetDebugInfo() sender.DebugInfo { return a.svc.DebugInfo() }

func (a *App) GetDebugFrame() sender.DebugFrame { return a.svc.DebugFrame() }

// StartDebugRecording asks for a destination and starts recording there. It
// returns the chosen file name, or "" when cancelled.
func (a *App) StartDebugRecording() (string, error) {
	path, err := a.app.Dialog.SaveFile().
		SetFilename(metadata.Info.Name+"-recording-"+time.Now().Format("2006-01-02-15-04-05")+".jsonl").
		AddFilter("JSON Lines", "*.jsonl").
		PromptForSingleSelection()
	// Cancelling returns an empty path together with an error.
	if path == "" {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if err := a.svc.StartRecording(path); err != nil {
		return "", err
	}
	return filepath.Base(path), nil
}

func (a *App) StopDebugRecording() sender.RecordingStatus { return a.svc.StopRecording() }
