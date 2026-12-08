package manager

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/SayukiDev/VRCFaceTrackingGO/internal/manager/testdriver"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/plugin"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// Copies of the test binary are module programs: program appends their
// identity ("<id>" or "<driver id>:<module>,<module>") after idTag, which
// survives renaming, copying and archiving. childFailEnv ("crash" or
// "hang") makes Update fail; with childMarkerEnv set it fails only until
// that file exists.
const (
	idTag          = "\n#vrcft-manager-test-id="
	childFailEnv   = "VRCFT_MANAGER_TEST_FAIL"
	childMarkerEnv = "VRCFT_MANAGER_TEST_MARKER"
	// childFileEnv names a file Initialize needs in its working directory.
	childFileEnv = "VRCFT_MANAGER_TEST_FILE"
	// childSettingsEnv names a file to which Initialize appends a line
	// "<id> <settings> <driver settings>" with what it was configured with.
	childSettingsEnv = "VRCFT_MANAGER_TEST_SETTINGS"
	// settingsPrefix marks the IDs of test modules and drivers that
	// declare settings (testSettings).
	settingsPrefix = "cfg"
	// openPrefix marks the IDs of test drivers that install and remove
	// modules (testdriver).
	openPrefix = "open"
)

// testSettings is what a module or driver with settingsPrefix declares.
func testSettings(id string) []adapter.Setting {
	if !strings.HasPrefix(id, settingsPrefix) {
		return nil
	}
	lo, hi := 1.0, 100.0
	return []adapter.Setting{{Key: "port", Type: adapter.SettingInt, Default: 7, Min: &lo, Max: &hi}}
}

func TestMain(m *testing.M) {
	if identity, ok := ownIdentity(); ok {
		if id, mods, ok := strings.Cut(identity, ":"); ok {
			var list []adapter.Module
			for _, m := range strings.Split(mods, ",") {
				list = append(list, &testModule{id: m})
			}
			d := plugin.Driver{Identity: plugin.Identity{ID: id, Metadata: adapter.Metadata{Name: "Driver " + id, Settings: testSettings(id)}}}
			if strings.HasPrefix(id, openPrefix) {
				testdriver.Serve(d, strings.Split(mods, ","), func(id string, removable bool) adapter.Module {
					return &testModule{id: id, removable: removable}
				})
				return
			}
			plugin.ServeDriver(d, list...)
			return
		}
		plugin.Serve(&testModule{id: identity})
		return
	}
	os.Exit(m.Run())
}

// ownIdentity reads the identity program appended to this executable. The
// tag is only looked for at the very end, where the test binary itself
// (which contains it as a constant) has none.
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

type testModule struct {
	id               string
	removable        bool
	settings, driver adapter.SettingValues
}

func (t *testModule) RemoveAble() bool { return t.removable }

func (t *testModule) ID() string { return t.id }
func (t *testModule) Metadata() adapter.Metadata {
	return adapter.Metadata{Name: "Module " + t.id, Settings: testSettings(t.id)}
}
func (t *testModule) Configure(values adapter.SettingValues)       { t.settings = values }
func (t *testModule) ConfigureDriver(values adapter.SettingValues) { t.driver = values }
func (t *testModule) Supported() adapter.Support                   { return adapter.Support{Eye: true, Expression: true} }
func (t *testModule) Initialize(_ context.Context, _ *zap.Logger, avail adapter.Support) (adapter.Support, error) {
	if name := os.Getenv(childFileEnv); name != "" {
		if _, err := os.Stat(name); err != nil {
			return adapter.Support{}, err
		}
	}
	if name := os.Getenv(childSettingsEnv); name != "" {
		settings, _ := json.Marshal(t.settings)
		driver, _ := json.Marshal(t.driver)
		f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return adapter.Support{}, err
		}
		defer f.Close()
		if _, err := fmt.Fprintf(f, "%s %s %s\n", t.id, settings, driver); err != nil {
			return adapter.Support{}, err
		}
	}
	return avail, nil
}
func (t *testModule) Update(_ context.Context, d *tracking.TrackingData) error {
	if fail := os.Getenv(childFailEnv); fail != "" && firstFailure() {
		if fail == "hang" {
			select {}
		}
		os.Exit(3)
	}
	d.Shapes[tracking.JawOpen].Weight = 0.5
	d.Eye.Left.Openness = 0.25
	return nil
}
func (t *testModule) Teardown() error { return nil }

// program copies the test binary to dir/name as a module program with the
// given ID.
func program(t *testing.T, dir, name, id string) string {
	t.Helper()
	return write(t, dir, name, id)
}

// driver copies the test binary to dir/name as a driver program
// containing mods.
func driver(t *testing.T, dir, name, id string, mods ...string) string {
	t.Helper()
	return write(t, dir, name, id+":"+strings.Join(mods, ","))
}

func write(t *testing.T, dir, name, identity string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	// Written beside its name and moved there: a program that ran a moment
	// ago may still be busy and cannot be written to, but it can be replaced.
	path := filepath.Join(dir, name)
	tmp := path + ".new"
	if err := os.WriteFile(tmp, append(data, idTag+identity+"\n"...), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	return path
}

func ids(infos []Info) []string {
	out := make([]string, 0, len(infos))
	for _, i := range infos {
		out = append(out, i.ID)
	}
	return out
}

func TestScanInstallUninstall(t *testing.T) {
	dir := t.TempDir()
	m := New(zap.NewNop(), dir)
	ctx := context.Background()

	if got := m.Scan(ctx); len(got) != 0 {
		t.Fatalf("empty dir scanned as %v", ids(got))
	}

	// Not a module program: ignored.
	if err := os.WriteFile(filepath.Join(dir, "readme.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	program(t, dir, "custom-name"+plugin.HostSuffix, "alpha")
	got := m.Scan(ctx)
	if len(got) != 1 || got[0].ID != "alpha" || got[0].Metadata.Name != "Module alpha" {
		t.Fatalf("scan = %+v", got)
	}

	// Installing the same ID again replaces the old file name.
	src := program(t, t.TempDir(), "download"+plugin.HostSuffix, "alpha")
	if _, err := m.Install(ctx, src); err != nil {
		t.Fatal(err)
	}
	if info, _ := m.Info("alpha"); info.Path != filepath.Join(dir, "alpha"+plugin.HostSuffix) {
		t.Fatalf("installed at %s", info.Path)
	}
	if _, err := os.Stat(filepath.Join(dir, "custom-name"+plugin.HostSuffix)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old program not removed: %v", err)
	}

	src = program(t, t.TempDir(), "beta"+plugin.HostSuffix, "beta")
	if _, err := m.Install(ctx, src); err != nil {
		t.Fatal(err)
	}
	if got := ids(m.Installed()); len(got) != 2 || got[0] != "alpha" || got[1] != "beta" {
		t.Fatalf("installed = %v", got)
	}

	if err := m.Uninstall("alpha"); err != nil {
		t.Fatal(err)
	}
	if got := ids(m.Scan(ctx)); len(got) != 1 || got[0] != "beta" {
		t.Fatalf("after uninstall = %v", got)
	}
}

func TestOtherPlatformIgnored(t *testing.T) {
	dir := t.TempDir()
	m := New(zap.NewNop(), dir)
	ctx := context.Background()

	other := plugin.PlatformSuffix("plan9", "mips")
	program(t, dir, "alpha"+other, "alpha")
	program(t, dir, "beta"+plugin.Suffix, "beta")
	if got := ids(m.Scan(ctx)); len(got) != 0 {
		t.Fatalf("scanned %v", got)
	}
	src := program(t, t.TempDir(), "gamma"+other, "gamma")
	if _, err := m.Install(ctx, src); err == nil {
		t.Fatal("program for another platform installed")
	}
}

func TestInstallRejectsUnsafeID(t *testing.T) {
	m := New(zap.NewNop(), t.TempDir())
	src := program(t, t.TempDir(), "evil"+plugin.HostSuffix, `..\evil`)
	if _, err := m.Install(context.Background(), src); err == nil {
		t.Fatal("unsafe ID accepted")
	}
}

func TestStartRunsModuleAndBlocksUninstall(t *testing.T) {
	dir := t.TempDir()
	m := New(zap.NewNop(), dir)
	program(t, dir, "alpha"+plugin.HostSuffix, "alpha")
	m.Scan(context.Background())

	inst, err := m.Start(context.Background(), "alpha", adapter.Support{Expression: true})
	if err != nil {
		t.Fatal(err)
	}
	if inst.Granted() != (adapter.Support{Expression: true}) {
		t.Fatalf("granted = %+v", inst.Granted())
	}
	deadline := time.Now().Add(5 * time.Second)
	for inst.Latest().Shapes[tracking.JawOpen].Weight != 0.5 {
		if time.Now().After(deadline) {
			t.Fatal("never received data")
		}
		time.Sleep(DefaultUpdateInterval)
	}

	if err := m.Uninstall("alpha"); !errors.Is(err, ErrRunning) {
		t.Fatalf("uninstall while running: %v", err)
	}
	if _, err := m.Start(context.Background(), "alpha", adapter.Support{Eye: true}); !errors.Is(err, ErrRunning) {
		t.Fatalf("second start: %v", err)
	}

	inst.Stop()
	if inst.Crashed() {
		t.Fatal("a stopped module is not a crash")
	}
	if err := m.Uninstall("alpha"); err != nil {
		t.Fatal(err)
	}
}

func TestScanRereadsEveryProgram(t *testing.T) {
	dir := t.TempDir()
	m := New(zap.NewNop(), dir)
	ctx := context.Background()
	path := driver(t, dir, "drv"+plugin.HostSuffix, "drv", "eye", "face")
	if got := ids(m.Scan(ctx)); strings.Join(got, ",") != "eye,face" {
		t.Fatalf("scan = %v", got)
	}

	// Same size and time, other modules: a reload still sees them.
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	driver(t, dir, "drv"+plugin.HostSuffix, "drv", "eye", "fac2")
	if err := os.Chtimes(path, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	if got := ids(m.Scan(ctx)); strings.Join(got, ",") != "eye,fac2" {
		t.Fatalf("rescan = %v", got)
	}
}

func TestDriverModules(t *testing.T) {
	dir := t.TempDir()
	m := New(zap.NewNop(), dir)
	ctx := context.Background()
	program(t, dir, "solo"+plugin.HostSuffix, "solo")
	m.Scan(ctx)
	driver(t, dir, "drv"+plugin.HostSuffix, "drv", "eye", "face")
	m.Scan(ctx)

	if got := ids(m.Installed()); strings.Join(got, ",") != "eye,face,solo" {
		t.Fatalf("installed = %v", got)
	}
	if info, _ := m.Info("face"); info.Driver != "drv" {
		t.Fatalf("face belongs to %q", info.Driver)
	}
	if d := m.Drivers(); len(d) != 1 || d[0].ID != "drv" || len(d[0].Modules) != 2 {
		t.Fatalf("drivers = %+v", d)
	}
	if _, err := m.Start(ctx, "drv", adapter.Support{Eye: true}); err == nil {
		t.Fatal("a driver itself was started")
	}
	if err := m.Uninstall("eye"); err == nil {
		t.Fatal("a module inside a driver was uninstalled on its own")
	}

	inst, err := m.Start(ctx, "face", adapter.Support{Expression: true})
	if err != nil {
		t.Fatal(err)
	}
	if inst.Granted() != (adapter.Support{Expression: true}) {
		t.Fatalf("granted = %+v", inst.Granted())
	}
	deadline := time.Now().Add(5 * time.Second)
	for inst.Latest().Shapes[tracking.JawOpen].Weight != 0.5 {
		if time.Now().After(deadline) {
			t.Fatal("never received data")
		}
		time.Sleep(DefaultUpdateInterval)
	}
	// Another module of the same driver runs in its own process.
	other, err := m.Start(ctx, "eye", adapter.Support{Eye: true})
	if err != nil {
		t.Fatal(err)
	}
	other.Stop()
	if err := m.Uninstall("drv"); !errors.Is(err, ErrRunning) {
		t.Fatalf("uninstall while running: %v", err)
	}

	inst.Stop()

	// Another program may not take a module ID of the driver.
	src := program(t, t.TempDir(), "face"+plugin.HostSuffix, "face")
	if _, err := m.Install(ctx, src); err == nil {
		t.Fatal("duplicate module ID installed")
	}
	if err := m.Uninstall("drv"); err != nil {
		t.Fatal(err)
	}
	if got := ids(m.Installed()); len(got) != 1 || got[0] != "solo" {
		t.Fatalf("after uninstall = %v", got)
	}
}

// folder creates dir/name as an installed module folder with the given ID:
// the test binary as its entry program and a data file next to it.
func folder(t *testing.T, dir, name, id string) string {
	t.Helper()
	root := filepath.Join(dir, name)
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	program(t, root, plugin.FolderEntry, id)
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// archive creates dir/name as a module archive (zip) of such a folder.
func archive(t *testing.T, dir, name, id string) string {
	t.Helper()
	root := folder(t, t.TempDir(), "content", id)
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	if err := w.AddFS(os.DirFS(root)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestModuleFolder(t *testing.T) {
	dir := t.TempDir()
	m := New(zap.NewNop(), dir)
	ctx := context.Background()
	t.Setenv(childFileEnv, "data.txt")

	folder(t, dir, "other"+plugin.PlatformFolderSuffix("plan9", "mips"), "ignored")
	folder(t, dir, "custom"+plugin.HostFolderSuffix, "alpha")
	if got := ids(m.Scan(ctx)); len(got) != 1 || got[0] != "alpha" {
		t.Fatalf("scan = %v", got)
	}

	// The program runs inside its folder, so it finds data.txt.
	inst, err := m.Start(ctx, "alpha", adapter.Support{Expression: true})
	if err != nil {
		t.Fatal(err)
	}
	inst.Stop()

	// An archive is extracted into a folder named after the ID.
	src := archive(t, t.TempDir(), "download"+plugin.HostFolderSuffix, "alpha")
	if desc, err := m.Inspect(ctx, src); err != nil || desc.Identity().ID != "alpha" {
		t.Fatalf("inspect = %+v, %v", desc, err)
	}
	if _, err := m.Install(ctx, src); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(dir, "alpha"+plugin.HostFolderSuffix)
	if _, err := os.Stat(filepath.Join(installed, "data.txt")); err != nil {
		t.Fatalf("archive not extracted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "custom"+plugin.HostFolderSuffix)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old folder not removed: %v", err)
	}
	if info, _ := m.Info("alpha"); info.Path != filepath.Join(installed, plugin.FolderEntry) {
		t.Fatalf("path = %s", info.Path)
	}
	// Installing again replaces the folder in place.
	if _, err := m.Install(ctx, src); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Fatalf("left behind: %v", entries)
	}

	// An archive without the entry program is refused and leaves nothing.
	bad := filepath.Join(t.TempDir(), "bad"+plugin.HostFolderSuffix)
	f, _ := os.Create(bad)
	zw := zip.NewWriter(f)
	_, _ = zw.Create("readme.txt")
	_ = zw.Close()
	_ = f.Close()
	if _, err := m.Install(ctx, bad); err == nil {
		t.Fatal("archive without index.vfgmod installed")
	}

	if err := m.Uninstall("alpha"); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("after uninstall: %v", entries)
	}
}

// firstFailure reports whether the child should fail now: always without
// a marker file, otherwise only until it created the marker.
func firstFailure() bool {
	marker := os.Getenv(childMarkerEnv)
	if marker == "" {
		return true
	}
	if _, err := os.Stat(marker); err == nil {
		return false
	}
	_ = os.WriteFile(marker, nil, 0o644)
	return true
}

// startFailing starts a module that fails as fail says.
func startFailing(t *testing.T, fail string, once bool) (*Manager, *Instance) {
	t.Helper()
	dir := t.TempDir()
	m := New(zap.NewNop(), dir)
	m.restartDelay = 10 * time.Millisecond
	m.updateTimeout = 500 * time.Millisecond
	program(t, dir, "alpha"+plugin.HostSuffix, "alpha")
	m.Scan(context.Background())

	t.Setenv(childFailEnv, fail)
	if once {
		t.Setenv(childMarkerEnv, filepath.Join(t.TempDir(), "failed"))
	}
	inst, err := m.Start(context.Background(), "alpha", adapter.Support{Eye: true, Expression: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(inst.Stop)
	return m, inst
}

// waitForData waits until the module delivers data again.
func waitForData(t *testing.T, inst *Instance) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for inst.Latest().Shapes[tracking.JawOpen].Weight != 0.5 {
		if time.Now().After(deadline) {
			t.Fatal("module never delivered data")
		}
		select {
		case <-inst.Done():
			t.Fatalf("instance stopped (crashed=%v)", inst.Crashed())
		case <-time.After(DefaultUpdateInterval):
		}
	}
}

func TestCrashedModuleIsRestarted(t *testing.T) {
	_, inst := startFailing(t, "crash", true)
	waitForData(t, inst)
	if inst.Crashed() {
		t.Fatal("restarted module reported as crashed")
	}
}

func TestHungModuleIsRestarted(t *testing.T) {
	_, inst := startFailing(t, "hang", true)
	waitForData(t, inst)
}

func TestModuleThatKeepsCrashingIsGivenUp(t *testing.T) {
	m, inst := startFailing(t, "crash", false)
	select {
	case <-inst.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("module was never given up")
	}
	if !inst.Crashed() {
		t.Fatal("Crashed() = false")
	}
	// A given up module no longer counts as running.
	if err := m.Uninstall("alpha"); err != nil {
		t.Fatal(err)
	}
}

// configured returns the lines the test modules appended to the file
// childSettingsEnv names.
func configured(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func TestSettingsArePassedOnStart(t *testing.T) {
	dir := t.TempDir()
	m := New(zap.NewNop(), dir)
	ctx := context.Background()
	program(t, dir, "cfg"+plugin.HostSuffix, "cfg")
	program(t, dir, "plain"+plugin.HostSuffix, "plain")
	driver(t, dir, "cfgdrv"+plugin.HostSuffix, "cfgdrv", "cfgeye", "face")
	m.Scan(ctx)

	stored := map[string]map[string]any{
		"cfg":    {"port": 500.0, "unknown": true}, // above the maximum of 100
		"cfgdrv": {"port": 42.0},
		"plain":  {"port": 3.0}, // declares nothing
	}
	m.Settings = func(id string) map[string]any { return stored[id] }
	out := filepath.Join(t.TempDir(), "settings")
	t.Setenv(childSettingsEnv, out)

	// cfgeye has no stored values of its own: it gets its default.
	for _, id := range []string{"cfg", "plain", "cfgeye", "face"} {
		inst, err := m.Start(ctx, id, adapter.Support{Eye: true})
		if err != nil {
			t.Fatalf("start %s: %v", id, err)
		}
		t.Cleanup(inst.Stop)
	}
	want := []string{
		`cfg {"port":100} null`,
		`plain {} null`,
		`cfgeye {"port":7} {"port":42}`,
		`face {} {"port":42}`,
	}
	if got := configured(t, out); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("modules were configured with\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A program that declares no settings may not know the flags at all.
func TestUndeclaredSettingsAreNotPassed(t *testing.T) {
	dir := t.TempDir()
	m := New(zap.NewNop(), dir)
	ctx := context.Background()
	program(t, dir, "plain"+plugin.HostSuffix, "plain")
	program(t, dir, "cfg"+plugin.HostSuffix, "cfg")
	driver(t, dir, "drv"+plugin.HostSuffix, "drv", "cfgeye", "face")
	m.Scan(ctx)
	m.Settings = func(string) map[string]any { return map[string]any{"port": 3.0} }

	var got []plugin.Options
	m.launch = func(_ string, opts plugin.Options) (plugin.Conn, error) {
		got = append(got, opts)
		return nil, errors.New("not started")
	}
	for _, id := range []string{"plain", "cfg", "cfgeye", "face"} {
		if _, err := m.Start(ctx, id, adapter.Support{Eye: true}); err == nil {
			t.Fatalf("%s started", id)
		}
	}
	want := []plugin.Options{
		{},
		{Settings: `{"port":3}`},
		{Source: "cfgeye", Settings: `{"port":3}`},
		{Source: "face"},
	}
	if len(got) != len(want) {
		t.Fatalf("launched %d times", len(got))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("launch %d: %+v, want %+v", i, got[i], want[i])
		}
	}
}

// Settings saved while a module runs wait for the next load, also when
// the module crashes and is restarted in between.
func TestRestartKeepsSettings(t *testing.T) {
	dir := t.TempDir()
	m := New(zap.NewNop(), dir)
	m.restartDelay = 10 * time.Millisecond
	m.updateTimeout = 500 * time.Millisecond
	program(t, dir, "cfg"+plugin.HostSuffix, "cfg")
	m.Scan(context.Background())

	var port atomic.Int64
	port.Store(5)
	m.Settings = func(string) map[string]any { return map[string]any{"port": float64(port.Load())} }
	out := filepath.Join(t.TempDir(), "settings")
	t.Setenv(childSettingsEnv, out)
	t.Setenv(childFailEnv, "crash")
	t.Setenv(childMarkerEnv, filepath.Join(t.TempDir(), "failed"))

	inst, err := m.Start(context.Background(), "cfg", adapter.Support{Eye: true, Expression: true})
	if err != nil {
		t.Fatal(err)
	}
	port.Store(9)
	waitForData(t, inst)
	if got := configured(t, out); len(got) != 2 || got[0] != `cfg {"port":5} null` || got[1] != got[0] {
		t.Fatalf("configured with %q", got)
	}

	// A new load picks the saved value up.
	inst.Stop()
	if inst, err = m.Start(context.Background(), "cfg", adapter.Support{Eye: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(inst.Stop)
	if got := configured(t, out); len(got) != 3 || got[2] != `cfg {"port":9} null` {
		t.Fatalf("configured with %q", got)
	}
}

// moduleFile writes a module for a testdriver: a file holding its ID.
func moduleFile(t *testing.T, id string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), id+".txt")
	if err := os.WriteFile(path, []byte(id), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestInstallIntoAndRemove(t *testing.T) {
	dir := t.TempDir()
	m := New(zap.NewNop(), dir)
	ctx := context.Background()
	program(t, dir, "solo"+plugin.HostSuffix, "solo")
	driver(t, dir, "open"+plugin.HostSuffix, "open", "eye")
	driver(t, dir, "shut"+plugin.HostSuffix, "shut", "fixed")
	m.Scan(ctx)
	if d := m.Drivers(); len(d) != 2 || !d[0].InstallAble || d[1].InstallAble {
		t.Fatalf("drivers = %+v", d)
	}

	if _, err := m.InstallInto(ctx, "shut", moduleFile(t, "face")); err == nil {
		t.Fatal("installed into a driver that is not InstallAble")
	}
	for _, id := range []string{"solo", "missing"} {
		if _, err := m.InstallInto(ctx, id, moduleFile(t, "face")); err == nil {
			t.Fatalf("installed into %s", id)
		}
	}
	// Only files with the suffix the driver names reach it.
	other := filepath.Join(t.TempDir(), "face.zip")
	if err := os.WriteFile(other, []byte("face"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.InstallInto(ctx, "open", other); err == nil || !strings.Contains(err.Error(), "installs .txt files") {
		t.Fatalf("other suffix: %v", err)
	}
	if d := m.Drivers(); len(d[0].ModuleSuffix) != 1 || d[0].ModuleSuffix[0] != testdriver.Suffix {
		t.Fatalf("suffixes = %v", d[0].ModuleSuffix)
	}
	// The driver refuses what is not a module of its kind.
	if _, err := m.InstallInto(ctx, "open", moduleFile(t, "two ids")); err == nil || !strings.Contains(err.Error(), "not a test module") {
		t.Fatalf("bad module: %v", err)
	}

	d, err := m.InstallInto(ctx, "open", moduleFile(t, "face"))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Modules) != 2 || d.Modules[1].ID != "face" || !d.Modules[1].RemoveAble || d.Modules[0].RemoveAble {
		t.Fatalf("driver = %+v", d)
	}
	if got := ids(m.Installed()); strings.Join(got, ",") != "eye,face,fixed,solo" {
		t.Fatalf("installed = %v", got)
	}
	if info, _ := m.Info("face"); info.Driver != "open" || !info.RemoveAble {
		t.Fatalf("face = %+v", info)
	}
	// The module list survives a rescan: it is the driver's own.
	if got := ids(m.Scan(ctx)); strings.Join(got, ",") != "eye,face,fixed,solo" {
		t.Fatalf("rescanned = %v", got)
	}

	// An ID another program uses is taken out again.
	if _, err := m.InstallInto(ctx, "open", moduleFile(t, "solo")); err == nil || !strings.Contains(err.Error(), "already used by solo") {
		t.Fatalf("clash: %v", err)
	}
	if got := ids(m.Scan(ctx)); strings.Join(got, ",") != "eye,face,fixed,solo" {
		t.Fatalf("after clash = %v", got)
	}

	// Running modules block both changes.
	inst, err := m.Start(ctx, "face", adapter.Support{Expression: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.InstallInto(ctx, "open", moduleFile(t, "more")); !errors.Is(err, ErrRunning) {
		t.Fatalf("install while running: %v", err)
	}
	if err := m.Remove(ctx, "face"); !errors.Is(err, ErrRunning) {
		t.Fatalf("remove while running: %v", err)
	}
	inst.Stop()

	for _, id := range []string{"eye", "fixed", "solo", "open", "missing"} {
		if err := m.Remove(ctx, id); err == nil {
			t.Fatalf("removed %s", id)
		}
	}
	if err := m.Remove(ctx, "face"); err != nil {
		t.Fatal(err)
	}
	if got := ids(m.Installed()); strings.Join(got, ",") != "eye,fixed,solo" {
		t.Fatalf("installed = %v", got)
	}
}
