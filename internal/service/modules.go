package service

import (
	"context"
	"errors"
	"fmt"

	"go.uber.org/zap"

	"github.com/SayukiDev/VRCFaceTrackingGO/internal/oscquery"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/router"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/sender"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/settings"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/plugin"
)

// Modules returns the loaded modules.
func (s *Service) Modules() []router.ModuleInfo { return s.router.Modules() }

// SetModuleActive pauses or resumes a loaded module.
func (s *Service) SetModuleActive(id string, active bool) { s.router.SetActive(id, active) }

// SetModuleTracking switches a loaded module's eye and expression output
// independently.
func (s *Service) SetModuleTracking(id string, eye, expression bool) {
	s.router.SetTracking(id, eye, expression)
}

// TrackingKeep reports whether the output is frozen.
func (s *Service) TrackingKeep() bool { return s.sender.Keep() }

// SetTrackingKeep freezes the output on the current tracking data, or
// releases it. The modules keep running. Keeping needs tracking: it cannot
// be switched on, and ends, while no module is tracking.
func (s *Service) SetTrackingKeep(keep bool) { s.sender.SetKeep(keep && s.tracking()) }

// tracking reports whether any module is tracking eye or expression.
func (s *Service) tracking() bool {
	return s.router.EyeStatus() == adapter.Active || s.router.ExpressionStatus() == adapter.Active
}

// modulesChanged is the router's change callback.
func (s *Service) modulesChanged(mods []router.ModuleInfo) {
	if !s.tracking() {
		s.sender.SetKeep(false)
	}
	s.calibrationModulesChanged(mods)
	s.listener.OnModulesChanged(mods)
}

// ModuleCatalog returns every installed module with its setting and state.
func (s *Service) ModuleCatalog() []router.Registered { return s.router.Catalog() }

// SetModuleConfig replaces the priority list / enabled flags and persists
// it. The running modules are left alone until ReloadModules is called, so
// the user can make several changes before the (slow) re-initialisation.
func (s *Service) SetModuleConfig(cfg []router.Config) error {
	s.router.SetConfig(cfg)
	cfg = s.router.Config()
	s.store.Update(func(c *settings.Settings) { c.Modules = cfg })
	s.moduleConfigDirty.Store(true)
	s.logger.Info("Module configuration changed; reload modules to apply", zap.Any("modules", cfg))
	return nil
}

// ModuleConfigDirty reports whether the module list changed since the
// modules were last (re)loaded.
func (s *Service) ModuleConfigDirty() bool { return s.moduleConfigDirty.Load() }

// ReloadModules re-initialises the modules with the current list in the
// background. Listener.OnModulesChanged fires when it is done.
func (s *Service) ReloadModules() {
	s.logger.Info("Reloading modules...")
	s.loadModules()
}

// loadModules rescans the installed modules and starts the enabled ones in
// the background, so slow modules never hold up the caller (or the window
// at startup). Listener.OnModulesChanged fires when it is done.
func (s *Service) loadModules() {
	s.moduleConfigDirty.Store(false)
	s.loading.Go(func() {
		s.modules.Scan(s.ctx)
		s.router.Initialize(s.ctx)
	})
}

// TrackingAssignment returns the manual eye / expression module choice.
func (s *Service) TrackingAssignment() router.Assignment { return s.router.Assignment() }

// SetTrackingAssignment picks the modules for eye and expression tracking
// by hand (an empty ID means automatic) and re-initialises the modules in
// the background. The choice is not persisted.
func (s *Service) SetTrackingAssignment(a router.Assignment) error {
	if err := s.router.SetAssignment(a); err != nil {
		return err
	}
	s.logger.Info("Tracking assignment changed", zap.String("eye", a.Eye), zap.String("expression", a.Expression))
	s.ReloadModules()
	return nil
}

// Driver describes an installed driver for the Modules page. A driver is
// never loaded itself; its modules appear in the module catalog.
type Driver struct {
	router.Details `json:",inline"`
	// InstallAble says modules can be added to the driver
	// (InstallDriverModule).
	InstallAble bool `json:"installable"`
	// ModuleSuffix lists the file name suffixes of the modules it takes;
	// empty means any file.
	ModuleSuffix []string `json:"moduleSuffix"`
}

// DriverCatalog returns the installed drivers.
func (s *Service) DriverCatalog() []Driver {
	drivers := s.modules.Drivers()
	out := make([]Driver, 0, len(drivers))
	for _, d := range drivers {
		out = append(out, Driver{
			Details:      router.NewDetails(d.Identity),
			InstallAble:  d.InstallAble,
			ModuleSuffix: append([]string{}, d.ModuleSuffix...),
		})
	}
	return out
}

// InstallModule installs (or updates) the module or driver program at
// path and returns its description. Running modules of the program are
// stopped first. The new modules only run after ReloadModules.
func (s *Service) InstallModule(ctx context.Context, path string) (plugin.Description, error) {
	desc, err := s.modules.Inspect(ctx, path)
	if err != nil {
		return plugin.Description{}, err
	}
	s.unloadProgram(desc.Identity().ID)
	s.unloadModules(desc)
	desc, err = s.modules.Install(ctx, path)
	if err != nil {
		return plugin.Description{}, err
	}
	s.modulesInstalledChanged()
	return desc, nil
}

// InstallDriverModule adds the module at path to the installed driver
// driverID, which must be InstallAble; the driver lists its modules anew.
// The driver's running modules are stopped first. Like InstallModule it
// does not reload: the new module, and the stopped ones, only run after
// ReloadModules.
func (s *Service) InstallDriverModule(ctx context.Context, driverID, path string) error {
	s.unloadProgram(driverID)
	_, err := s.modules.InstallInto(ctx, driverID, path)
	// After a failure too: the driver's modules were stopped.
	s.modulesInstalledChanged()
	return err
}

// UninstallModule stops (if running) and removes an installed module or
// driver. A module inside a driver can only be removed on its own when the
// driver says it is RemoveAble; like every uninstall it does not reload. With
// deleteData the stored data of the program (and of every module of a
// driver) is deleted too; otherwise it is kept for a later reinstall.
func (s *Service) UninstallModule(ctx context.Context, id string, deleteData bool) error {
	if info, ok := s.modules.Info(id); ok && info.Driver != "" {
		if !info.RemoveAble {
			return fmt.Errorf("module %s is part of driver %s and can only be uninstalled with it", id, info.Driver)
		}
		s.router.Unload(id)
		err := s.modules.Remove(ctx, id)
		s.modulesInstalledChanged()
		if err != nil || !deleteData {
			return err
		}
		return s.data.Remove(id)
	}
	ids := s.programIDs(id)
	s.unloadProgram(id)
	if err := s.modules.Uninstall(id); err != nil {
		return err
	}
	s.modulesInstalledChanged()
	if !deleteData {
		return nil
	}
	var errs []error
	for _, id := range ids {
		errs = append(errs, s.data.Remove(id))
	}
	return errors.Join(errs...)
}

// UninstallAllModules stops and removes every installed module and driver.
// With deleteData all module data is deleted too, including what earlier
// uninstalls left behind. It removes as much as it can and reports what
// failed.
func (s *Service) UninstallAllModules(deleteData bool) error {
	s.logger.Info("Uninstalling all modules...", zap.Bool("deleteData", deleteData))
	var programs []string
	for _, d := range s.modules.Drivers() {
		programs = append(programs, d.ID)
	}
	for _, info := range s.modules.Installed() {
		if info.Driver == "" {
			programs = append(programs, info.ID)
		}
	}
	var errs []error
	for _, id := range programs {
		s.unloadProgram(id)
		errs = append(errs, s.modules.Uninstall(id))
	}
	s.modulesInstalledChanged()
	if deleteData {
		errs = append(errs, s.data.RemoveAll())
	}
	return errors.Join(errs...)
}

// programIDs returns every ID of the installed program id: the module, or
// a driver and its modules.
func (s *Service) programIDs(id string) []string {
	ids := []string{id}
	for _, d := range s.modules.Drivers() {
		if d.ID == id {
			for _, m := range d.Modules {
				ids = append(ids, m.ID)
			}
		}
	}
	return ids
}

// settingDefs returns the settings the installed module or driver id
// declares.
func (s *Service) settingDefs(id string) ([]adapter.Setting, error) {
	if info, ok := s.modules.Info(id); ok {
		return info.Metadata.Settings, nil
	}
	for _, d := range s.modules.Drivers() {
		if d.ID == id {
			return d.Metadata.Settings, nil
		}
	}
	return nil, fmt.Errorf("unknown module %q", id)
}

// storedModuleSettings returns the saved setting values of id as they are
// on disk. Values that cannot be read count as not saved, so the module
// runs with its defaults.
func (s *Service) storedModuleSettings(id string) map[string]any {
	values, err := s.data.Settings(id)
	if err != nil {
		s.logger.Warn("Failed to read module settings; using the defaults", zap.String("id", id), zap.Error(err))
	}
	return values
}

// ModuleSettings returns the value of every setting the module or driver
// id declares: what the user saved, or the default.
func (s *Service) ModuleSettings(id string) (map[string]any, error) {
	defs, err := s.settingDefs(id)
	if err != nil {
		return nil, err
	}
	return adapter.ResolveSettings(defs, s.storedModuleSettings(id)), nil
}

// SetModuleSettings saves the setting values of the module or driver id
// and returns them as stored: invalid values fall back to the default and
// numbers are moved into range. Running modules are left alone; they get
// the new values the next time they are loaded (ReloadModules).
func (s *Service) SetModuleSettings(id string, values map[string]any) (map[string]any, error) {
	defs, err := s.settingDefs(id)
	if err != nil {
		return nil, err
	}
	resolved := adapter.ResolveSettings(defs, values)
	if err := s.data.SaveSettings(id, resolved); err != nil {
		return nil, fmt.Errorf("save settings of %s: %w", id, err)
	}
	s.moduleConfigDirty.Store(true)
	s.logger.Info("Module settings changed; reload modules to apply", zap.String("id", id))
	return resolved, nil
}

// unloadProgram stops the running modules of the installed program with
// the given ID: the module itself, or every module of a driver.
func (s *Service) unloadProgram(id string) {
	for _, d := range s.modules.Drivers() {
		if d.ID == id {
			s.unloadModules(plugin.Description{Driver: &d.Driver})
			return
		}
	}
	s.router.Unload(id)
}

// unloadModules stops the running modules desc describes.
func (s *Service) unloadModules(desc plugin.Description) {
	for _, m := range desc.Modules() {
		s.router.Unload(m.ID)
	}
}

// modulesInstalledChanged refreshes the module list after an install or
// uninstall and asks for a reload.
func (s *Service) modulesInstalledChanged() {
	s.router.Refresh()
	cfg := s.router.Config()
	s.store.Update(func(c *settings.Settings) { c.Modules = cfg })
	s.moduleConfigDirty.Store(true)
	s.listener.OnModulesChanged(s.router.Modules())
}

// updateModuleConfig applies fn to the entry with the given id and saves.
func (s *Service) updateModuleConfig(id string, fn func(*router.Config)) error {
	cfg := s.router.Config()
	for i := range cfg {
		if cfg[i].ID == id {
			fn(&cfg[i])
			return s.SetModuleConfig(cfg)
		}
	}
	return fmt.Errorf("unknown module %q", id)
}

// SetModuleEnabled toggles one module in the list.
func (s *Service) SetModuleEnabled(id string, enabled bool) error {
	return s.updateModuleConfig(id, func(c *router.Config) { c.Enabled = enabled })
}

// SetModuleUse chooses which tracking kinds a module may claim.
func (s *Service) SetModuleUse(id string, eye, expression bool) error {
	return s.updateModuleConfig(id, func(c *router.Config) {
		c.Eye = eye
		c.Expression = expression
	})
}

// SetModuleOrder reorders the list; every installed module must be named.
func (s *Service) SetModuleOrder(order []string) error {
	current := s.router.Config()
	byID := make(map[string]router.Config, len(current))
	for _, c := range current {
		byID[c.ID] = c
	}
	cfg := make([]router.Config, 0, len(current))
	for _, id := range order {
		c, ok := byID[id]
		if !ok {
			return fmt.Errorf("unknown module %q", id)
		}
		cfg = append(cfg, c)
	}
	return s.SetModuleConfig(cfg)
}

// Avatar returns the last resolved avatar.
func (s *Service) Avatar() oscquery.AvatarInfo { return s.query.Avatar() }

// ParameterStats summarises the relevant parameter set.
func (s *Service) ParameterStats() sender.ParameterStats { return s.sender.Stats() }
