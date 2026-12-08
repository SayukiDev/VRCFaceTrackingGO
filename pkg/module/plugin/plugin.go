// Package plugin is the protocol between the host and a module program.
//
// A module program is a main package that calls Serve:
//
//	func main() { plugin.Serve(mymodule.New()) }
//
// Instead of a program, a module may ship a launcher file (*.vfgmod.json,
// see Launcher) naming the command that runs it; the host's flags follow
// the launcher's Args.
//
// Started with --info it prints its Description as JSON to stdout and
// exits, which is how the host inspects a module that is not running.
// Started by the host with --vfgmod=true it answers the requests of the
// host's protocol (see protocol.go) on its stdin/stdout, one at a time;
// its stderr carries its zap log as JSON lines, which the host re-logs. Without either flag it refuses to run, so a
// module program opened by accident does not touch any device.
//
// A driver program bundles several modules and calls ServeDriver instead.
// Its --info lists the modules, and the host starts it with --source
// naming the one module to serve.
//
// A driver may let the host change the modules it contains. One whose
// --info says "installable" is run with --install=<path> to add the module
// at path (a file ending in one of its "moduleSuffix", if it names any),
// and a module of it marked "removable" is taken out again with
// --remove=<id>. Either way the program does the work and exits: with
// status 0, or with another status and the reason on stderr. The host
// reads --info again afterwards. ServeDriverOps provides both.
//
// A module that declares settings (adapter.Metadata.Settings) is started
// with --settings=<json> holding the value of each; a module of a driver
// that declares settings also gets --driver-settings=<json>. Serve hands
// them to adapter.Configurable and adapter.DriverConfigurable. The host
// stores the values, and a change reaches the module the next time it is
// loaded.
package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

const (
	// Suffix is the file extension of module programs. They are ordinary
	// executables under a distinct name so they are not mistaken for
	// stand-alone applications. The file name also states the platform
	// the program was built for: <id>.<GOOS>.<GOARCH>.vfgmod (see
	// PlatformSuffix).
	Suffix = ".vfgmod"
	// FolderSuffix is the extension of module archives: a module program
	// that needs more files than its executable ships as a zip file named
	// <name>.<GOOS>.<GOARCH>.vfgmodf holding FolderEntry and those files at
	// its top level. The host extracts it on installation into a module
	// folder <id>.<GOOS>.<GOARCH>.vfgmodf.
	FolderSuffix = ".vfgmodf"
	// LauncherSuffix is the extension of launcher files, a module format
	// of its own beside program files and archives: a JSON file
	// <id>.<GOOS>.<GOARCH>.vfgmod.json naming the command that runs the
	// module (see Launcher), for modules that are not an executable of
	// their own.
	LauncherSuffix = Suffix + ".json"
	// FolderEntry is the program the host runs inside a module folder.
	FolderEntry = "index.vfgmod"
	// InfoFlag makes a module program print its Description and exit.
	InfoFlag = "info"
	// HostFlag must be set to true for a module program to serve the host.
	HostFlag = "vfgmod"
	// SourceFlag tells a driver program which of its modules to serve.
	SourceFlag = "source"
	// SettingsFlag carries the module's settings as a JSON object of
	// values by key. The host passes it only to a module that declares
	// settings.
	SettingsFlag = "settings"
	// DriverSettingsFlag carries the settings of the driver in the same
	// form, to a module of a driver that declares settings.
	DriverSettingsFlag = "driver-settings"
	// InstallFlag makes a driver program that is Driver.InstallAble add the
	// module at the given path to itself and exit.
	InstallFlag = "install"
	// RemoveFlag makes a driver program remove its module with the given
	// ID, which must be DriverModule.RemoveAble, and exit.
	RemoveFlag = "remove"

	// KindDriver is the Description.Kind of a driver program.
	KindDriver = "driver"
)

// HostSuffix is the file name suffix of module programs for the platform
// the host runs on. The host only recognises module programs ending in it.
var HostSuffix = PlatformSuffix(runtime.GOOS, runtime.GOARCH)

// HostLauncherSuffix is the file name suffix of launcher files for the
// platform the host runs on.
var HostLauncherSuffix = HostSuffix + ".json"

// HostFolderSuffix is the name suffix of module archives and installed
// module folders for the platform the host runs on.
var HostFolderSuffix = PlatformFolderSuffix(runtime.GOOS, runtime.GOARCH)

// PlatformSuffix returns the file name suffix of module programs built for
// goos and goarch (GOOS and GOARCH values), e.g. ".windows.amd64.vfgmod".
func PlatformSuffix(goos, goarch string) string {
	return "." + goos + "." + goarch + Suffix
}

// PlatformFolderSuffix returns the name suffix of module archives and
// folders built for goos and goarch, e.g. ".windows.amd64.vfgmodf".
func PlatformFolderSuffix(goos, goarch string) string {
	return "." + goos + "." + goarch + FolderSuffix
}

// HasHostSuffix reports whether name is a module program file for the
// platform the host runs on. Case is ignored.
func HasHostSuffix(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), HostSuffix)
}

// HasHostLauncherSuffix reports whether name is a launcher file for the
// platform the host runs on. Case is ignored.
func HasHostLauncherSuffix(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), HostLauncherSuffix)
}

// HasHostFolderSuffix reports whether name is a module archive or folder
// for the platform the host runs on. Case is ignored.
func HasHostFolderSuffix(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), HostFolderSuffix)
}

// ErrExited is returned once the module process is gone.
var ErrExited = errors.New("module process exited")

// Identity is what a module and a driver have in common. Kind tells which
// of the two a program's --info describes.
type Identity struct {
	// Kind is KindDriver for a driver program and empty for a module.
	Kind     string           `json:"kind,omitempty"`
	ID       string           `json:"id"`
	Metadata adapter.Metadata `json:"metadata"`
}

// Module is the static information of a module: what a module program
// reports with --info.
type Module struct {
	Identity  `json:",inline"`
	Supported adapter.Support `json:"supported,omitzero"`
}

// DriverModule is a module inside a driver program.
type DriverModule struct {
	Module `json:",inline"`
	// RemoveAble says the driver can remove this module on its own: the
	// host runs the driver with --remove=<id>.
	RemoveAble bool `json:"removable,omitempty"`
}

// Driver is the static information of a driver program: one program that
// bundles several modules, reported with --info. The host lists the driver
// separately and never loads it; it loads the modules inside it instead.
type Driver struct {
	Identity `json:",inline"`
	// InstallAble says modules can be added to the driver: the host runs
	// it with --install=<path>.
	InstallAble bool `json:"installable,omitempty"`
	// ModuleSuffix lists the file name suffixes of the modules an
	// InstallAble driver takes, such as ".zip". The host only offers and
	// passes files ending in one of them (case is ignored); without any it
	// passes whatever file the user picks.
	ModuleSuffix []string `json:"moduleSuffix,omitempty"`
	// Modules are the modules the driver contains. ServeDriver fills them
	// in.
	Modules []DriverModule `json:"modules,omitempty"`
}

// Description is what a program reports with --info: a Module, or a Driver
// when its Kind is KindDriver. Exactly one of the two is set.
type Description struct {
	Module *Module
	Driver *Driver
}

// TakesModule reports whether the file name may be passed to --install: it
// ends in one of ModuleSuffix, or the driver names none.
func (d Driver) TakesModule(name string) bool {
	name = strings.ToLower(name)
	return len(d.ModuleSuffix) == 0 || slices.ContainsFunc(d.ModuleSuffix, func(suffix string) bool {
		return strings.HasSuffix(name, strings.ToLower(suffix))
	})
}

// IsDriver reports whether d describes a driver program.
func (d Description) IsDriver() bool { return d.Driver != nil }

// Identity returns the ID and metadata of the program itself.
func (d Description) Identity() Identity {
	switch {
	case d.Driver != nil:
		return d.Driver.Identity
	case d.Module != nil:
		return d.Module.Identity
	}
	return Identity{}
}

// Modules returns the modules the host can load from the program: the
// module itself, or the modules of a driver.
func (d Description) Modules() []DriverModule {
	switch {
	case d.Driver != nil:
		return d.Driver.Modules
	case d.Module != nil:
		return []DriverModule{{Module: *d.Module}}
	}
	return nil
}

// IDs returns every ID the program claims: its own and, for a driver,
// those of its modules.
func (d Description) IDs() []string {
	ids := []string{d.Identity().ID}
	if d.Driver != nil {
		for _, m := range d.Driver.Modules {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

// MarshalJSON encodes the Module or Driver d holds, as --info prints it.
func (d Description) MarshalJSON() ([]byte, error) {
	if d.Driver != nil {
		return json.Marshal(d.Driver)
	}
	return json.Marshal(d.Module)
}

// UnmarshalJSON decodes the output of --info into a Module or a Driver,
// whichever its kind names.
func (d *Description) UnmarshalJSON(data []byte) error {
	var id Identity
	if err := json.Unmarshal(data, &id); err != nil {
		return err
	}
	*d = Description{}
	switch id.Kind {
	case "":
		d.Module = new(Module)
		return json.Unmarshal(data, d.Module)
	case KindDriver:
		d.Driver = new(Driver)
		return json.Unmarshal(data, d.Driver)
	}
	return fmt.Errorf("unknown kind %q", id.Kind)
}

// Conn is a running module program as seen by the host.
type Conn interface {
	// Initialize asks the module to start tracking what avail allows and
	// returns what it will provide.
	Initialize(ctx context.Context, avail adapter.Support) (adapter.Support, error)
	// Update returns the module's latest tracking data.
	Update(ctx context.Context) (tracking.TrackingData, error)
	Teardown(ctx context.Context) error
	// Close stops the module process.
	Close() error
}
