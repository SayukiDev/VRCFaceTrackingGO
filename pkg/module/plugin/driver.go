package plugin

import (
	"fmt"
	"slices"
	"strings"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
)

// DriverOps are the operations a driver program offers besides serving its
// modules.
type DriverOps struct {
	// Install adds the module at path to the driver (--install). It is
	// needed by a driver that is Driver.InstallAble.
	Install func(path string) error
	// Remove takes the module with the given ID out of the driver
	// (--remove). It is needed when a module is DriverModule.RemoveAble.
	Remove func(id string) error
}

// ServeDriver runs a driver program for mods. With --info it prints the
// driver and all of mods; serving the host it runs the module named by
// --source. It must be called from main and nothing else may write to
// stdout.
func ServeDriver(d Driver, mods ...adapter.Module) {
	ServeDriverOps(d, DriverOps{}, mods...)
}

// ServeDriverOps is ServeDriver for a driver whose modules the host can
// change: started with --install=<path> it calls ops.Install, if d is
// InstallAble, and started with --remove=<id> it calls ops.Remove for a
// module that implements adapter.Removable and says so. Both exit when
// they are done; a failure is printed to stderr.
func ServeDriverOps(d Driver, ops DriverOps, mods ...adapter.Module) {
	serveMain(Description{Driver: describeDriver(d, mods)}, ops, func(source string) (adapter.Module, error) { return pick(mods, source) })
}

// describeDriver returns d as a driver containing mods.
func describeDriver(d Driver, mods []adapter.Module) *Driver {
	d.Kind = KindDriver
	d.Modules = make([]DriverModule, 0, len(mods))
	for _, mod := range mods {
		m := DriverModule{Module: describe(mod)}
		if r, ok := mod.(adapter.Removable); ok {
			m.RemoveAble = r.RemoveAble()
		}
		d.Modules = append(d.Modules, m)
	}
	return &d
}

// change runs the --install or --remove a driver program was started with.
func (d *Driver) change(ops DriverOps, install, remove string) error {
	if install != "" {
		if !d.InstallAble || ops.Install == nil {
			return fmt.Errorf("driver %s cannot install modules", d.ID)
		}
		if !d.TakesModule(install) {
			return fmt.Errorf("driver %s installs %s files", d.ID, strings.Join(d.ModuleSuffix, ", "))
		}
		return ops.Install(install)
	}
	i := slices.IndexFunc(d.Modules, func(m DriverModule) bool { return m.ID == remove })
	if i < 0 {
		return fmt.Errorf("this driver contains no module %q", remove)
	}
	if !d.Modules[i].RemoveAble || ops.Remove == nil {
		return fmt.Errorf("module %s cannot be removed from driver %s", remove, d.ID)
	}
	return ops.Remove(remove)
}

// pick returns the module of mods with the given ID.
func pick(mods []adapter.Module, source string) (adapter.Module, error) {
	if source == "" {
		return nil, fmt.Errorf("no module selected: use --%s", SourceFlag)
	}
	if i := slices.IndexFunc(mods, func(m adapter.Module) bool { return m.ID() == source }); i >= 0 {
		return mods[i], nil
	}
	return nil, fmt.Errorf("this driver contains no module %q", source)
}
