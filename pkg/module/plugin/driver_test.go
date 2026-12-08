package plugin

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
)

func TestPick(t *testing.T) {
	a, b := &testModule{}, &namedModule{id: "b"}
	mods := []adapter.Module{a, b}
	for _, source := range []string{"", "missing"} {
		if _, err := pick(mods, source); err == nil {
			t.Fatalf("%q accepted", source)
		}
	}
	if m, _ := pick(mods, "b"); m != b {
		t.Fatalf("picked %v", m)
	}
}

// namedModule is a testModule with another ID.
type namedModule struct {
	testModule
	id string
}

func (m *namedModule) ID() string { return m.id }

func TestValidateDriver(t *testing.T) {
	mod := func(id string) DriverModule { return DriverModule{Module: Module{Identity: Identity{ID: id}}} }
	drv := func(md adapter.Metadata, mods ...DriverModule) Description {
		return Description{Driver: &Driver{Identity: Identity{Kind: KindDriver, ID: "d", Metadata: md}, Modules: mods}}
	}
	// A setting without a default.
	badSettings := adapter.Metadata{Settings: []adapter.Setting{{Key: "port", Type: adapter.SettingInt}}}
	goodSettings := adapter.Metadata{Settings: []adapter.Setting{{Key: "port", Type: adapter.SettingInt, Default: 1}}}
	withSettings := func(md adapter.Metadata) DriverModule {
		m := mod("a")
		m.Metadata = md
		return m
	}
	nested := mod("e")
	nested.Kind = KindDriver
	for name, d := range map[string]Description{
		"nothing":               {},
		"no ID":                 {Module: &Module{}},
		"empty driver":          drv(adapter.Metadata{}),
		"duplicate":             drv(adapter.Metadata{}, mod("a"), mod("a")),
		"driver ID reuse":       drv(adapter.Metadata{}, mod("d")),
		"nested":                drv(adapter.Metadata{}, nested),
		"module setting":        {Module: &Module{Identity: Identity{ID: "d", Metadata: badSettings}}},
		"driver setting":        drv(badSettings, mod("a")),
		"driver module setting": drv(adapter.Metadata{}, withSettings(badSettings)),
	} {
		if err := d.validate(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if err := drv(adapter.Metadata{}, mod("a"), mod("b")).validate(); err != nil {
		t.Fatal(err)
	}
	// A driver and its modules may use the same setting keys.
	if err := drv(goodSettings, withSettings(goodSettings)).validate(); err != nil {
		t.Fatal(err)
	}
	// A driver that installs modules may have none yet.
	empty := drv(adapter.Metadata{})
	empty.Driver.InstallAble = true
	empty.Driver.ModuleSuffix = []string{".zip", ".module.json"}
	if err := empty.validate(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "zip", "*.zip", ".", ".a/b", ".zip;.dll"} {
		empty.Driver.ModuleSuffix = []string{suffix}
		if err := empty.validate(); err == nil {
			t.Errorf("module suffix %q accepted", suffix)
		}
	}
}

func TestDescriptionJSON(t *testing.T) {
	var d Description
	// What programs built before DriverModule and InstallAble print.
	old := `{"kind":"driver","id":"d","metadata":{"name":"D"},"modules":[{"id":"a","metadata":{"name":"A"},"supported":{"eye":true,"expression":false}}]}`
	if err := json.Unmarshal([]byte(old), &d); err != nil {
		t.Fatal(err)
	}
	if !d.IsDriver() || d.Module != nil || d.Driver.InstallAble || d.Identity().Metadata.Name != "D" {
		t.Fatalf("driver = %+v", d.Driver)
	}
	if m := d.Modules(); len(m) != 1 || m[0].ID != "a" || !m[0].Supported.Eye || m[0].RemoveAble {
		t.Fatalf("modules = %+v", m)
	}
	if got := strings.Join(d.IDs(), ","); got != "d,a" {
		t.Fatalf("IDs = %s", got)
	}

	if err := json.Unmarshal([]byte(`{"id":"m","metadata":{"name":"M"},"supported":{"eye":false,"expression":true}}`), &d); err != nil {
		t.Fatal(err)
	}
	if d.IsDriver() || d.Module.ID != "m" || !d.Module.Supported.Expression || len(d.Modules()) != 1 {
		t.Fatalf("module = %+v", d)
	}
	if err := json.Unmarshal([]byte(`{"kind":"plugin","id":"m"}`), &d); err == nil {
		t.Fatal("unknown kind accepted")
	}

	// Embedded structs are written inline, and the new flags round-trip.
	drv := describeDriver(Driver{Identity: Identity{ID: "d"}, InstallAble: true}, []adapter.Module{&removableModule{namedModule{id: "a"}}, &namedModule{id: "b"}})
	raw, err := json.Marshal(Description{Driver: drv})
	if err != nil {
		t.Fatal(err)
	}
	var flat map[string]json.RawMessage
	if err := json.Unmarshal(raw, &flat); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"kind", "id", "metadata", "installable", "modules"} {
		if _, ok := flat[key]; !ok {
			t.Fatalf("no %q in %s", key, raw)
		}
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	if m := d.Modules(); !d.Driver.InstallAble || len(m) != 2 || !m[0].RemoveAble || m[1].RemoveAble {
		t.Fatalf("round trip = %s", raw)
	}
}

// removableModule is a module its driver can remove.
type removableModule struct{ namedModule }

func (*removableModule) RemoveAble() bool { return true }

func TestDriverChange(t *testing.T) {
	var installed, removed string
	ops := DriverOps{
		Install: func(path string) error { installed = path; return nil },
		Remove:  func(id string) error { removed = id; return nil },
	}
	mods := []adapter.Module{&removableModule{namedModule{id: "a"}}, &namedModule{id: "b"}}
	fixed := describeDriver(Driver{Identity: Identity{ID: "d"}}, mods)
	if err := fixed.change(ops, "/tmp/x", ""); err == nil || installed != "" {
		t.Fatal("a driver that is not InstallAble installed a module")
	}
	open := describeDriver(Driver{Identity: Identity{ID: "d"}, InstallAble: true}, mods)
	if err := open.change(DriverOps{}, "/tmp/x", ""); err == nil {
		t.Fatal("installed without an Install operation")
	}
	if err := open.change(ops, "/tmp/x", ""); err != nil || installed != "/tmp/x" {
		t.Fatalf("install = %q, %v", installed, err)
	}
	// With suffixes named, only such files are installed.
	open.ModuleSuffix = []string{".zip", ".dll"}
	if err := open.change(ops, "/tmp/y.txt", ""); err == nil || installed != "/tmp/x" {
		t.Fatalf("installed %q, %v", installed, err)
	}
	if err := open.change(ops, "/tmp/Y.ZIP", ""); err != nil || installed != "/tmp/Y.ZIP" {
		t.Fatalf("install = %q, %v", installed, err)
	}
	for _, id := range []string{"b", "missing"} {
		if err := open.change(ops, "", id); err == nil || removed != "" {
			t.Fatalf("removed %q", id)
		}
	}
	if err := open.change(ops, "", "a"); err != nil || removed != "a" {
		t.Fatalf("remove = %q, %v", removed, err)
	}
}
