package service

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.uber.org/zap"

	"github.com/SayukiDev/VRCFaceTrackingGO/internal/logging"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/manager"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/manager/testdriver"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/mixer"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/moduledata"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/oscquery"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/router"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/sender"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/settings"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/plugin"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// Copies of the test binary are module programs: install appends their
// identity ("<id>" or "<driver id>:<module>,<module>") after idTag. Every
// module and driver declares the setting "port".
const idTag = "\n#vrcft-service-test-id="

var testSettings = []adapter.Setting{{Key: "port", Type: adapter.SettingInt, Default: 7, Min: new(float64(1)), Max: new(float64(100))}}

func TestMain(m *testing.M) {
	if identity, ok := ownIdentity(); ok {
		if id, mods, ok := strings.Cut(identity, ":"); ok {
			var list []adapter.Module
			for _, m := range strings.Split(mods, ",") {
				list = append(list, testModule(m))
			}
			d := plugin.Driver{Identity: plugin.Identity{ID: id, Metadata: adapter.Metadata{Name: id, Settings: testSettings}}}
			if strings.HasPrefix(id, "open") {
				testdriver.Serve(d, strings.Split(mods, ","), func(id string, removable bool) adapter.Module {
					if removable {
						return removableModule{testModule(id)}
					}
					return testModule(id)
				})
				return
			}
			plugin.ServeDriver(d, list...)
			return
		}
		plugin.Serve(testModule(identity))
		return
	}
	os.Exit(m.Run())
}

func ownIdentity() (string, bool) {
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		return "", false
	}
	tail := string(data[max(0, len(data)-512):])
	i := strings.LastIndex(tail, idTag)
	if i < 0 {
		return "", false
	}
	return strings.TrimSpace(tail[i+len(idTag):]), true
}

type testModule string

func (t testModule) ID() string { return string(t) }
func (t testModule) Metadata() adapter.Metadata {
	return adapter.Metadata{Name: string(t), Settings: testSettings}
}
func (t testModule) Supported() adapter.Support { return adapter.Support{Eye: true} }
func (t testModule) Initialize(_ context.Context, _ *zap.Logger, avail adapter.Support) (adapter.Support, error) {
	return avail, nil
}
func (t testModule) Update(context.Context, *tracking.TrackingData) error { return nil }
func (t testModule) Teardown() error                                      { return nil }

// removableModule is a module installed into a driver named "open...".
type removableModule struct{ testModule }

func (removableModule) RemoveAble() bool { return true }

type nopListener struct{}

func (nopListener) OnLog(logging.Line)                        {}
func (nopListener) OnModulesChanged([]router.ModuleInfo)      {}
func (nopListener) OnAvatarChanged(oscquery.AvatarInfo)       {}
func (nopListener) OnParametersChanged(sender.ParameterStats) {}
func (nopListener) OnKeepChanged(bool)                        {}
func (nopListener) OnOscStats(OscStatus)                      {}
func (nopListener) OnCalibrationChanged(CalibrationState)     {}

// moduleService returns the module handling part of a Service, without
// the network side Start brings up, and its data folder. programs are the
// identities of the installed programs.
func moduleService(t *testing.T, programs ...string) (*Service, string) {
	t.Helper()
	dataDir := t.TempDir()
	modDir := manager.DefaultDir(dataDir)
	if err := os.MkdirAll(modDir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	for _, identity := range programs {
		id, _, _ := strings.Cut(identity, ":")
		path := filepath.Join(modDir, id+plugin.HostSuffix)
		if err := os.WriteFile(path, append(binary[:len(binary):len(binary)], idTag+identity+"\n"...), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	store, err := settings.Open(dataDir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{root: zap.NewNop(), logger: zap.NewNop(), dataDir: dataDir}
	s.ctx = context.Background()
	s.listener = nopListener{}
	s.store = store
	s.modules = manager.New(zap.NewNop(), modDir)
	s.data = moduledata.New(moduledata.Dir(dataDir))
	s.modules.Settings = s.storedModuleSettings
	s.mixer = mixer.New(mixer.DefaultConfig())
	s.router = router.New(zap.NewNop(), s.mixer, s.modules)
	s.modules.Scan(s.ctx)
	s.router.Refresh()
	return s, dataDir
}

// dataFolders returns the IDs that have a data folder.
func dataFolders(t *testing.T, dataDir string) string {
	t.Helper()
	entries, err := os.ReadDir(moduledata.Dir(dataDir))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return strings.Join(names, ",")
}

func installed(s *Service) string {
	var ids []string
	for _, m := range s.ModuleCatalog() {
		ids = append(ids, m.ID)
	}
	return strings.Join(ids, ",")
}

func TestModuleSettings(t *testing.T) {
	s, dataDir := moduleService(t, "alpha", "drv:eye,face")

	// Modules and drivers list what they declare.
	for _, m := range s.ModuleCatalog() {
		if len(m.Settings) != 1 || m.Settings[0].Key != "port" {
			t.Fatalf("%s declares %+v", m.ID, m.Settings)
		}
	}
	if d := s.DriverCatalog(); len(d) != 1 || len(d[0].Settings) != 1 {
		t.Fatalf("drivers = %+v", d)
	}

	// Nothing saved: the default, and nothing on disk.
	got, err := s.ModuleSettings("alpha")
	if err != nil || !reflect.DeepEqual(got, map[string]any(adapter.SettingValues{"port": int64(7)})) {
		t.Fatalf("defaults = %v, %v", got, err)
	}
	if folders := dataFolders(t, dataDir); folders != "" {
		t.Fatalf("data folders = %s", folders)
	}
	if s.ModuleConfigDirty() {
		t.Fatal("dirty before any change")
	}

	// Saving normalises, marks the modules for a reload and does not
	// reload by itself.
	got, err = s.SetModuleSettings("alpha", map[string]any{"port": 500.0, "junk": true})
	if err != nil || len(got) != 1 || got["port"] != int64(100) {
		t.Fatalf("saved = %v, %v", got, err)
	}
	if !s.ModuleConfigDirty() {
		t.Fatal("a changed setting must ask for a reload")
	}
	if len(s.Modules()) != 0 {
		t.Fatal("saving a setting loaded modules")
	}
	raw, err := os.ReadFile(filepath.Join(moduledata.Dir(dataDir), "alpha", "settings.json"))
	if err != nil || strings.Join(strings.Fields(string(raw)), "") != `{"port":100}` {
		t.Fatalf("settings.json = %q, %v", raw, err)
	}
	if got, _ := s.ModuleSettings("alpha"); got["port"] != int64(100) {
		t.Fatalf("read back %v", got)
	}

	// A driver and a module inside it keep their own values.
	if _, err := s.SetModuleSettings("drv", map[string]any{"port": 2.0}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetModuleSettings("eye", map[string]any{"port": 3.0}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ModuleSettings("drv"); got["port"] != int64(2) {
		t.Fatalf("driver settings = %v", got)
	}
	if got, _ := s.ModuleSettings("face"); got["port"] != int64(7) {
		t.Fatalf("face settings = %v", got)
	}

	if _, err := s.ModuleSettings("missing"); err == nil {
		t.Fatal("settings of an unknown module")
	}
	if _, err := s.SetModuleSettings("missing", map[string]any{"port": 1.0}); err == nil {
		t.Fatal("saved settings of an unknown module")
	}
	if folders := dataFolders(t, dataDir); folders != "alpha,drv,eye" {
		t.Fatalf("data folders = %s", folders)
	}
}

func TestUninstallKeepsOrDeletesData(t *testing.T) {
	s, dataDir := moduleService(t, "alpha", "beta", "drv:eye,face")
	for _, id := range []string{"alpha", "beta", "drv", "eye"} {
		if _, err := s.SetModuleSettings(id, map[string]any{"port": 9.0}); err != nil {
			t.Fatal(err)
		}
	}

	// Without deleteData the values survive for a reinstall.
	if err := s.UninstallModule(s.ctx, "alpha", false); err != nil {
		t.Fatal(err)
	}
	if got := installed(s); got != "beta,eye,face" {
		t.Fatalf("installed = %s", got)
	}
	if folders := dataFolders(t, dataDir); folders != "alpha,beta,drv,eye" {
		t.Fatalf("data folders = %s", folders)
	}

	if err := s.UninstallModule(s.ctx, "beta", true); err != nil {
		t.Fatal(err)
	}
	if folders := dataFolders(t, dataDir); folders != "alpha,drv,eye" {
		t.Fatalf("data folders = %s", folders)
	}

	// A module of a driver cannot go alone, and keeps its data then.
	if err := s.UninstallModule(s.ctx, "eye", true); err == nil {
		t.Fatal("uninstalled a module of a driver")
	}
	if folders := dataFolders(t, dataDir); folders != "alpha,drv,eye" {
		t.Fatalf("data folders = %s", folders)
	}
	// The driver takes the data of its modules with it.
	if err := s.UninstallModule(s.ctx, "drv", true); err != nil {
		t.Fatal(err)
	}
	if got := installed(s); got != "" {
		t.Fatalf("installed = %s", got)
	}
	if folders := dataFolders(t, dataDir); folders != "alpha" {
		t.Fatalf("data folders = %s", folders)
	}
}

func TestDriverModuleInstallAndRemove(t *testing.T) {
	s, dataDir := moduleService(t, "alpha", "open:eye", "shut:fixed")
	if d := s.DriverCatalog(); len(d) != 2 || !d[0].InstallAble || d[0].Name != "open" || d[1].InstallAble ||
		strings.Join(d[0].ModuleSuffix, ",") != ".txt" || len(d[1].ModuleSuffix) != 0 {
		t.Fatalf("drivers = %+v", d)
	}
	module := func(id string) string {
		path := filepath.Join(t.TempDir(), id+".txt")
		if err := os.WriteFile(path, []byte(id), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	loaded := func() string {
		s.loading.Wait()
		var ids []string
		for _, m := range s.Modules() {
			ids = append(ids, m.ID)
		}
		return strings.Join(ids, ",")
	}
	s.router.Initialize(s.ctx)

	if err := s.InstallDriverModule(s.ctx, "shut", module("face")); err == nil {
		t.Fatal("installed into a driver that is not InstallAble")
	}
	// Installing does not reload: the new module is listed and a reload
	// is asked for.
	if err := s.InstallDriverModule(s.ctx, "open", module("face")); err != nil {
		t.Fatal(err)
	}
	if got := loaded(); got != "alpha" || !s.ModuleConfigDirty() {
		t.Fatalf("loaded = %s, dirty = %v", got, s.ModuleConfigDirty())
	}
	if got := installed(s); got != "alpha,eye,fixed,face" {
		t.Fatalf("installed = %s", got)
	}
	for _, m := range s.ModuleCatalog() {
		if m.RemoveAble != (m.ID == "face") {
			t.Fatalf("%s removable = %v", m.ID, m.RemoveAble)
		}
	}

	if _, err := s.SetModuleSettings("face", map[string]any{"port": 9.0}); err != nil {
		t.Fatal(err)
	}
	// Only what the driver marks RemoveAble goes on its own.
	if err := s.UninstallModule(s.ctx, "eye", true); err == nil {
		t.Fatal("uninstalled a module the driver cannot remove")
	}
	if err := s.UninstallModule(s.ctx, "face", false); err != nil {
		t.Fatal(err)
	}
	if got := loaded(); got != "alpha" || !s.ModuleConfigDirty() {
		t.Fatalf("loaded = %s, dirty = %v", got, s.ModuleConfigDirty())
	}
	if got := installed(s); got != "alpha,eye,fixed" {
		t.Fatalf("installed = %s", got)
	}
	if folders := dataFolders(t, dataDir); folders != "face" {
		t.Fatalf("data folders = %s", folders)
	}

	// With deleteData the settings go too.
	if err := s.InstallDriverModule(s.ctx, "open", module("face")); err != nil {
		t.Fatal(err)
	}
	s.loading.Wait()
	if err := s.UninstallModule(s.ctx, "face", true); err != nil {
		t.Fatal(err)
	}
	s.loading.Wait()
	if folders := dataFolders(t, dataDir); folders != "" {
		t.Fatalf("data folders = %s", folders)
	}
	s.router.Teardown()
}

func TestUninstallAllModules(t *testing.T) {
	for _, deleteData := range []bool{false, true} {
		s, dataDir := moduleService(t, "alpha", "beta", "drv:eye,face")
		for _, id := range []string{"alpha", "drv", "eye"} {
			if _, err := s.SetModuleSettings(id, map[string]any{"port": 9.0}); err != nil {
				t.Fatal(err)
			}
		}
		// Left behind by a module that was uninstalled earlier.
		if err := s.data.SaveSettings("gone", map[string]any{"port": 1.0}); err != nil {
			t.Fatal(err)
		}
		// A running module is stopped first.
		s.router.Initialize(s.ctx)
		if len(s.Modules()) == 0 {
			t.Fatal("no module was loaded")
		}

		if err := s.UninstallAllModules(deleteData); err != nil {
			t.Fatal(err)
		}
		if got := installed(s); got != "" || len(s.DriverCatalog()) != 0 || len(s.Modules()) != 0 {
			t.Fatalf("left installed: %s, drivers %v, loaded %v", got, s.DriverCatalog(), s.Modules())
		}
		if entries, _ := os.ReadDir(manager.DefaultDir(dataDir)); len(entries) != 0 {
			t.Fatalf("module files left: %v", entries)
		}
		want := "alpha,drv,eye,gone"
		if deleteData {
			want = ""
		}
		if folders := dataFolders(t, dataDir); folders != want {
			t.Fatalf("deleteData=%v: data folders = %q, want %q", deleteData, folders, want)
		}
		// The settings file of the application is not module data.
		if _, err := os.Stat(filepath.Join(dataDir, "LocalSettings.json")); err != nil {
			t.Fatal(err)
		}
		s.router.Teardown()
	}
}
