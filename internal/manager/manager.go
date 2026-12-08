// Package manager owns the installed module programs: it keeps the list of
// installed modules (read with --info), installs and uninstalls them, and
// starts and supervises the running ones.
package manager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/format"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/plugin"
)

const (
	// DefaultUpdateInterval is the default time between two Update calls
	// of one module.
	DefaultUpdateInterval = 10 * time.Millisecond
	// DefaultInitTimeout bounds a single module's Initialize so a
	// misbehaving device driver cannot stall the whole application.
	DefaultInitTimeout = 15 * time.Second

	// defaultUpdateTimeout is how long one Update may take before the
	// module is considered hung and restarted.
	defaultUpdateTimeout = 5 * time.Second
	// defaultRestartDelay is the wait before the first restart of a failed
	// module; it doubles with every further failure.
	defaultRestartDelay = time.Second
)

// ChangeTimeout bounds one --install or --remove of a driver program.
const ChangeTimeout = time.Minute

// ErrRunning is returned when a running module would be replaced or
// removed.
var ErrRunning = errors.New("module is running")

// Info is an installed module: a module program or one of the modules
// inside a driver program.
type Info struct {
	plugin.DriverModule `json:",inline"`
	// Path is the module program, or the driver program containing it.
	Path string `json:"path"`
	// Driver is the ID of the driver containing the module; empty for a
	// module program.
	Driver string `json:"driver,omitempty"`
}

// source returns the --source to start the module with: its ID inside a
// driver, nothing for a module program.
func (i Info) source() string {
	if i.Driver == "" {
		return ""
	}
	return i.ID
}

// DriverInfo is an installed driver program. Drivers are never started
// themselves; the modules they contain are listed by Installed.
type DriverInfo struct {
	plugin.Driver `json:",inline"`
	Path          string `json:"path"`
}

// programFile is a scanned module or driver program.
type programFile struct {
	desc plugin.Description
	loc  format.Location
}

// id returns the ID of the program itself: the module or the driver.
func (p programFile) id() string { return p.desc.Identity().ID }

// modules returns the loadable modules of p.
func (p programFile) modules() []Info {
	driver := ""
	if p.desc.IsDriver() {
		driver = p.id()
	}
	mods := p.desc.Modules()
	out := make([]Info, 0, len(mods))
	for _, m := range mods {
		out = append(out, Info{DriverModule: m, Path: p.loc.Program, Driver: driver})
	}
	return out
}

// ids returns every ID p claims: its own and those of its modules.
func (p programFile) ids() []string { return p.desc.IDs() }

// Manager manages the module programs in one directory.
type Manager struct {
	logger *zap.Logger
	dir    string
	// launch starts a module program; replaced in tests.
	launch func(path string, opts plugin.Options) (plugin.Conn, error)
	// Settings returns the stored setting values of a module or driver by
	// ID. Set it before starting modules; without it every setting has
	// its default.
	Settings func(id string) map[string]any
	// updateTimeout and restartDelay drive crash recovery; shortened in
	// tests.
	updateTimeout time.Duration
	restartDelay  time.Duration

	mu       sync.Mutex
	programs []programFile // file name order
	// running maps the IDs of the running modules to their instance.
	running map[string]*Instance

	// updateInterval and initTimeout are stored as nanoseconds so the UI
	// can change them while modules are running.
	updateInterval atomic.Int64
	initTimeout    atomic.Int64
}

// DefaultDir returns the Modules folder inside the application data
// folder, next to the settings file.
func DefaultDir(dataDir string) string { return filepath.Join(dataDir, "Modules") }

// New manages the module programs in dir. Module logs go to logger.
func New(logger *zap.Logger, dir string) *Manager {
	m := &Manager{
		logger:        logger.Named("ModuleManager"),
		dir:           dir,
		running:       map[string]*Instance{},
		updateTimeout: defaultUpdateTimeout,
		restartDelay:  defaultRestartDelay,
	}
	m.launch = func(path string, opts plugin.Options) (plugin.Conn, error) { return plugin.Start(path, opts, logger) }
	m.SetUpdateInterval(DefaultUpdateInterval)
	m.SetInitTimeout(DefaultInitTimeout)
	return m
}

// UpdateInterval returns the time between two Update calls of one module.
func (m *Manager) UpdateInterval() time.Duration { return time.Duration(m.updateInterval.Load()) }

// SetUpdateInterval changes the update interval. Running modules pick the
// new value up on their next tick. Non-positive values are ignored.
func (m *Manager) SetUpdateInterval(d time.Duration) {
	if d > 0 {
		m.updateInterval.Store(int64(d))
	}
}

// InitTimeout returns the maximum time one module may spend in Initialize.
func (m *Manager) InitTimeout() time.Duration { return time.Duration(m.initTimeout.Load()) }

// SetInitTimeout changes the Initialize timeout used for subsequent starts.
// Non-positive values are ignored.
func (m *Manager) SetInitTimeout(d time.Duration) {
	if d > 0 {
		m.initTimeout.Store(int64(d))
	}
}

// Installed returns the loadable modules found by the last Scan, in file
// name order; the modules of a driver follow each other.
func (m *Manager) Installed() []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Info
	for _, p := range m.programs {
		out = append(out, p.modules()...)
	}
	return out
}

// Drivers returns the driver programs found by the last Scan.
func (m *Manager) Drivers() []DriverInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []DriverInfo
	for _, p := range m.programs {
		if p.desc.IsDriver() {
			out = append(out, DriverInfo{Driver: *p.desc.Driver, Path: p.loc.Program})
		}
	}
	return out
}

// Info returns one installed module.
func (m *Manager) Info(id string) (Info, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.infoLocked(id)
}

func (m *Manager) infoLocked(id string) (Info, bool) {
	for _, p := range m.programs {
		for _, info := range p.modules() {
			if info.ID == id {
				return info, true
			}
		}
	}
	return Info{}, false
}

// indexLocked returns the program whose own ID (module or driver) is id.
func (m *Manager) indexLocked(id string) int {
	return slices.IndexFunc(m.programs, func(p programFile) bool { return p.id() == id })
}

// runningLocked reports whether a module of p is running.
func (m *Manager) runningLocked(p programFile) bool {
	return slices.ContainsFunc(p.modules(), func(info Info) bool { return m.running[info.ID] != nil })
}

// Scan reads the module directory again and runs every program with
// --info, so a reload picks up whatever changed in a module, including
// files a driver reads besides its program. Programs that fail --info,
// and programs claiming an ID already taken, are skipped.
func (m *Manager) Scan(ctx context.Context) []Info {
	entries, err := os.ReadDir(m.dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		m.logger.Warn("Cannot read module directory", zap.String("path", m.dir), zap.Error(err))
	}

	var scanned []*programFile
	var wg sync.WaitGroup
	for _, e := range entries {
		loc, ok := format.Locate(m.dir, e)
		if !ok {
			continue
		}
		if fi, err := os.Stat(loc.Program); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		path := loc.Program
		p := &programFile{loc: loc}
		scanned = append(scanned, p)
		wg.Go(func() {
			desc, err := format.Validate(ctx, path)
			if err != nil {
				m.logger.Warn("Skipping module program", zap.String("path", path), zap.Error(err))
				return
			}
			p.desc = desc
		})
	}
	wg.Wait()

	programs := make([]programFile, 0, len(scanned))
	taken := map[string]bool{}
	for _, p := range scanned {
		if p.id() == "" {
			continue
		}
		ids := p.ids()
		if i := slices.IndexFunc(ids, func(id string) bool { return taken[id] }); i >= 0 {
			m.logger.Warn("Skipping module program with duplicate ID", zap.String("id", ids[i]), zap.String("path", p.loc.Root))
			continue
		}
		for _, id := range ids {
			taken[id] = true
		}
		programs = append(programs, *p)
	}
	m.mu.Lock()
	m.programs = programs
	m.mu.Unlock()
	m.logger.Info("Modules scanned", zap.Int("programs", len(programs)))
	return m.Installed()
}

// Inspect reads the description of a module program or archive that is
// not installed (yet).
func (m *Manager) Inspect(ctx context.Context, src string) (plugin.Description, error) {
	staged, err := format.Stage(m.dir, src)
	if err != nil {
		return plugin.Description{}, err
	}
	defer staged.Close()
	return staged.Validate(ctx)
}

// Install installs the module or driver at src, replacing an installed
// program with the same ID. A program file is copied into the module
// directory as <id>.<GOOS>.<GOARCH>.vfgmod; a module archive
// (<name>.<GOOS>.<GOARCH>.vfgmodf, a zip file) is extracted into the
// folder <id>.<GOOS>.<GOARCH>.vfgmodf, whose index.vfgmod is run. Only
// modules named for the host's platform are accepted. A program whose
// modules are running cannot be replaced, and none of its IDs may belong
// to another installed program.
func (m *Manager) Install(ctx context.Context, src string) (plugin.Description, error) {
	staged, err := format.Stage(m.dir, src)
	if err != nil {
		return plugin.Description{}, err
	}
	defer staged.Close()
	desc, err := staged.Validate(ctx)
	if err != nil {
		return plugin.Description{}, err
	}
	p := programFile{desc: desc}
	id := p.id()

	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.indexLocked(id)
	if m.runningLocked(p) || i >= 0 && m.runningLocked(m.programs[i]) {
		return plugin.Description{}, fmt.Errorf("install %s: %w", id, ErrRunning)
	}
	if clash, other := m.clashLocked(p, i); clash != "" {
		return plugin.Description{}, fmt.Errorf("install %s: ID %s is already used by %s", id, clash, other)
	}
	if p.loc, err = staged.Install(m.dir, id); err != nil {
		return plugin.Description{}, fmt.Errorf("install %s: %w", id, err)
	}

	if i >= 0 {
		// The same program may have been installed under another name or
		// as the other kind (file or folder).
		if old := m.programs[i].loc.Root; !format.SameFile(old, p.loc.Root) {
			if err := os.RemoveAll(old); err != nil {
				m.logger.Warn("Failed to remove the previous module program", zap.String("path", old), zap.Error(err))
			}
		}
		m.programs[i] = p
	} else {
		m.programs = append(m.programs, p)
		slices.SortFunc(m.programs, func(a, b programFile) int { return strings.Compare(a.loc.Root, b.loc.Root) })
	}
	m.logger.Info("Module installed", zap.String("id", id), zap.String("name", desc.Identity().Metadata.Name), zap.Bool("driver", desc.IsDriver()))
	return desc, nil
}

// clashLocked returns an ID of p that another installed program claims,
// and the ID of that program. The program at index self is p itself.
func (m *Manager) clashLocked(p programFile, self int) (id, other string) {
	for j, o := range m.programs {
		if j == self {
			continue
		}
		taken := o.ids()
		if k := slices.IndexFunc(p.ids(), func(id string) bool { return slices.Contains(taken, id) }); k >= 0 {
			return p.ids()[k], o.id()
		}
	}
	return "", ""
}

// InstallInto adds the module at src to the installed driver driverID,
// which must be InstallAble and take files named like src (ModuleSuffix):
// the driver program is run with --install and does the work. The driver's modules must not be running. The module list
// of the driver is read again; the new modules run after the next Start.
func (m *Manager) InstallInto(ctx context.Context, driverID, src string) (plugin.Driver, error) {
	src, err := filepath.Abs(src)
	if err != nil {
		return plugin.Driver{}, err
	}
	m.mu.Lock()
	i := m.indexLocked(driverID)
	if i < 0 || !m.programs[i].desc.IsDriver() {
		m.mu.Unlock()
		return plugin.Driver{}, fmt.Errorf("unknown driver %q", driverID)
	}
	p := m.programs[i]
	running := m.runningLocked(p)
	m.mu.Unlock()
	if !p.desc.Driver.InstallAble {
		return plugin.Driver{}, fmt.Errorf("driver %s cannot install modules", driverID)
	}
	if !p.desc.Driver.TakesModule(src) {
		return plugin.Driver{}, fmt.Errorf("driver %s installs %s files", driverID, strings.Join(p.desc.Driver.ModuleSuffix, ", "))
	}
	if running {
		return plugin.Driver{}, fmt.Errorf("install into %s: %w", driverID, ErrRunning)
	}

	// The driver runs without the lock: it may take a while.
	if err := change(ctx, plugin.RunInstall, p.loc.Program, src); err != nil {
		return plugin.Driver{}, fmt.Errorf("install into %s: %w", driverID, err)
	}
	clash, other, err := m.reread(ctx, p)
	if err != nil {
		return plugin.Driver{}, fmt.Errorf("install into %s: %w", driverID, err)
	}
	if clash != "" {
		// Take the module out again where the driver can; either way the
		// list is read once more so it matches what is on disk.
		if !slices.Contains(p.ids(), clash) {
			if err := change(ctx, plugin.RunRemove, p.loc.Program, clash); err != nil {
				m.logger.Warn("Failed to remove the clashing module again", zap.String("id", clash), zap.Error(err))
			}
			if _, _, err := m.reread(ctx, p); err != nil {
				m.logger.Warn("Failed to read the driver again", zap.String("id", driverID), zap.Error(err))
			}
		}
		return plugin.Driver{}, fmt.Errorf("install into %s: ID %s is already used by %s", driverID, clash, other)
	}
	m.logger.Info("Module installed into driver", zap.String("driver", driverID), zap.String("source", src))
	for _, d := range m.Drivers() {
		if d.ID == driverID {
			return d.Driver, nil
		}
	}
	return plugin.Driver{}, fmt.Errorf("unknown driver %q", driverID)
}

// Remove takes the module id out of the driver containing it. The module
// must be RemoveAble and not running; the driver program is run with
// --remove and does the work.
func (m *Manager) Remove(ctx context.Context, id string) error {
	m.mu.Lock()
	info, ok := m.infoLocked(id)
	i := m.indexLocked(info.Driver)
	var p programFile
	if i >= 0 {
		p = m.programs[i]
	}
	running := m.running[id] != nil
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("unknown module %q", id)
	}
	if info.Driver == "" || i < 0 || !info.RemoveAble {
		return fmt.Errorf("module %s cannot be removed on its own", id)
	}
	if running {
		return fmt.Errorf("remove %s: %w", id, ErrRunning)
	}
	if err := change(ctx, plugin.RunRemove, p.loc.Program, id); err != nil {
		return fmt.Errorf("remove %s: %w", id, err)
	}
	if _, _, err := m.reread(ctx, p); err != nil {
		return fmt.Errorf("remove %s: %w", id, err)
	}
	m.logger.Info("Module removed from driver", zap.String("id", id), zap.String("driver", info.Driver))
	return nil
}

// change runs one --install or --remove of the driver program at path.
func change(ctx context.Context, run func(ctx context.Context, path, arg string) error, path, arg string) error {
	ctx, cancel := context.WithTimeout(ctx, ChangeTimeout)
	defer cancel()
	return run(ctx, path, arg)
}

// reread runs the driver program p with --info again after its modules
// changed and stores the new description. It also returns an ID of the
// driver that another installed program claims, and that program's ID.
func (m *Manager) reread(ctx context.Context, p programFile) (clash, other string, err error) {
	desc, err := format.Validate(ctx, p.loc.Program)
	if err != nil {
		return "", "", err
	}
	if !desc.IsDriver() || desc.Identity().ID != p.id() {
		return "", "", fmt.Errorf("%s no longer describes driver %s", p.loc.Program, p.id())
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.indexLocked(p.id())
	if i < 0 {
		return "", "", fmt.Errorf("unknown driver %q", p.id())
	}
	m.programs[i].desc = desc
	clash, other = m.clashLocked(m.programs[i], i)
	return clash, other, nil
}

// Uninstall deletes an installed module or driver program. The modules
// inside a driver can only be removed with the driver. A program whose
// modules are running cannot be removed.
//
// Remove takes a single module out of a driver, where the driver allows it.
func (m *Manager) Uninstall(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.indexLocked(id)
	if i < 0 {
		if info, ok := m.infoLocked(id); ok {
			return fmt.Errorf("module %s is part of driver %s and can only be uninstalled with it", id, info.Driver)
		}
		return fmt.Errorf("unknown module %q", id)
	}
	if m.runningLocked(m.programs[i]) {
		return fmt.Errorf("uninstall %s: %w", id, ErrRunning)
	}
	if err := os.RemoveAll(m.programs[i].loc.Root); err != nil {
		return fmt.Errorf("uninstall %s: %w", id, err)
	}
	m.programs = slices.Delete(m.programs, i, i+1)
	m.logger.Info("Module uninstalled", zap.String("id", id))
	return nil
}

// Start launches an installed module and initialises it with avail. A
// module inside a driver runs in its own process of the driver program. A
// module that fails or does not answer within InitTimeout is killed. The
// returned instance may have been granted nothing; the caller decides
// whether to keep it.
func (m *Manager) Start(ctx context.Context, id string, avail adapter.Support) (*Instance, error) {
	m.mu.Lock()
	info, ok := m.infoLocked(id)
	running := m.running[id] != nil
	var driver []adapter.Setting
	if i := m.indexLocked(info.Driver); ok && info.Driver != "" && i >= 0 {
		driver = m.programs[i].desc.Identity().Metadata.Settings
	}
	m.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("unknown module %q", id)
	}
	if running {
		return nil, fmt.Errorf("start %s: %w", id, ErrRunning)
	}

	opts := plugin.Options{
		Source:         info.source(),
		Settings:       m.settingsArg(id, info.Metadata.Settings),
		DriverSettings: m.settingsArg(info.Driver, driver),
	}
	conn, err := m.launch(info.Path, opts)
	if err != nil {
		return nil, err
	}
	timeout := m.InitTimeout()
	ictx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	granted, err := conn.Initialize(ictx, avail)
	if err != nil {
		_ = conn.Close()
		if errors.Is(err, context.DeadlineExceeded) {
			err = fmt.Errorf("initialize did not finish within %s: %w", timeout, err)
		}
		return nil, err
	}

	inst := newInstance(m, info, opts, conn, granted)
	m.mu.Lock()
	m.running[id] = inst
	m.mu.Unlock()
	inst.start(ctx)
	return inst, nil
}

// settingsArg returns the stored setting values of the module or driver id
// as the JSON the program is started with: one value for each of defs. It
// is empty without declared settings, because a program that declares
// none may not know the flag.
func (m *Manager) settingsArg(id string, defs []adapter.Setting) string {
	if len(defs) == 0 {
		return ""
	}
	var stored map[string]any
	if m.Settings != nil {
		stored = m.Settings(id)
	}
	raw, err := json.Marshal(adapter.ResolveSettings(defs, stored))
	if err != nil {
		// Resolved values are plain bools, numbers and strings.
		m.logger.Error("Failed to encode module settings", zap.String("id", id), zap.Error(err))
		return ""
	}
	return string(raw)
}

// release forgets a stopped or crashed instance.
func (m *Manager) release(inst *Instance) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running[inst.info.ID] == inst {
		delete(m.running, inst.info.ID)
	}
}
