package router

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/SayukiDev/VRCFaceTrackingGO/internal/manager"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/mixer"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/plugin"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// fakeModule is an installed module whose start behaviour tests script.
type fakeModule struct {
	id string
	// driver is the driver the module belongs to; such a module is
	// RemoveAble.
	driver string
	// start decides what is granted; nil grants avail.
	start func(avail adapter.Support) (adapter.Support, error)
	data  func(d *tracking.TrackingData)

	mu      sync.Mutex
	asked   adapter.Support
	running *fakeInstance
}

func (f *fakeModule) askedFor() adapter.Support {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked
}

func (f *fakeModule) instance() *fakeInstance {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running
}

// fakeInstance is a started fakeModule.
type fakeInstance struct {
	granted    adapter.Support
	latest     tracking.TrackingData
	done       chan struct{}
	lastChange time.Time

	mu      sync.Mutex
	polling bool
	crashed bool
	stopped bool
}

func (i *fakeInstance) Granted() adapter.Support      { return i.granted }
func (i *fakeInstance) Latest() tracking.TrackingData { return i.latest }
func (i *fakeInstance) Done() <-chan struct{}         { return i.done }
func (i *fakeInstance) LastChange() time.Time         { return i.lastChange }

func (i *fakeInstance) SetPolling(v bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.polling = v
}

func (i *fakeInstance) Crashed() bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.crashed
}

func (i *fakeInstance) Stop() {
	i.mu.Lock()
	defer i.mu.Unlock()
	if !i.stopped {
		i.stopped = true
		if !i.crashed {
			close(i.done)
		}
	}
}

func (i *fakeInstance) crash() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.crashed = true
	close(i.done)
}

func (i *fakeInstance) isPolling() bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.polling
}

// fakeHost serves fakeModules in the given order.
type fakeHost []*fakeModule

func (h fakeHost) Installed() []manager.Info {
	out := make([]manager.Info, 0, len(h))
	for _, m := range h {
		out = append(out, manager.Info{
			DriverModule: plugin.DriverModule{
				Module: plugin.Module{
					Identity:  plugin.Identity{ID: m.id, Metadata: adapter.Metadata{Name: m.id}},
					Supported: adapter.Support{Eye: true, Expression: true},
				},
				RemoveAble: m.driver != "",
			},
			Driver: m.driver,
		})
	}
	return out
}

func (h fakeHost) Start(_ context.Context, id string, avail adapter.Support) (Module, error) {
	for _, m := range h {
		if m.id != id {
			continue
		}
		granted := avail
		if m.start != nil {
			var err error
			if granted, err = m.start(avail); err != nil {
				return nil, err
			}
		}
		inst := &fakeInstance{granted: granted, latest: *tracking.NewTrackingData(), done: make(chan struct{}), lastChange: time.Now()}
		if m.data != nil {
			m.data(&inst.latest)
		}
		m.mu.Lock()
		m.asked, m.running = avail, inst
		m.mu.Unlock()
		return inst, nil
	}
	return nil, errors.New("unknown module")
}

func testRouter(mods ...*fakeModule) *Router {
	return newRouter(zap.NewNop(), mixer.New(mixer.DefaultConfig()), fakeHost(mods))
}

func jawOpen(v float32) func(*tracking.TrackingData) {
	return func(d *tracking.TrackingData) { d.Shapes[tracking.JawOpen].Weight = v }
}

func snapshot(r *Router) *tracking.TrackingData {
	d := tracking.NewTrackingData()
	r.Snapshot(d)
	return d
}

func TestInitializeSkipsFailingModules(t *testing.T) {
	failing := &fakeModule{id: "fail", start: func(adapter.Support) (adapter.Support, error) {
		return adapter.Support{}, errors.New("no device")
	}}
	nothing := &fakeModule{id: "nothing", start: func(adapter.Support) (adapter.Support, error) {
		return adapter.Support{}, nil
	}}
	good := &fakeModule{id: "good", data: jawOpen(1)}

	r := testRouter(failing, nothing, good)
	r.Initialize(context.Background())
	defer r.Teardown()

	if !nothing.instance().stopped {
		t.Fatal("a module that was granted nothing must be stopped")
	}
	mods := r.Modules()
	if len(mods) != 1 || mods[0].ID != "good" {
		t.Fatalf("modules = %+v", mods)
	}
	if got := snapshot(r).Shapes[tracking.JawOpen].Weight; got != 1 {
		t.Fatalf("JawOpen = %v", got)
	}
}

func TestEyeAndExpressionCanComeFromDifferentModules(t *testing.T) {
	a := &fakeModule{id: "a", data: jawOpen(0.7)}
	b := &fakeModule{id: "b", data: func(d *tracking.TrackingData) {
		d.Eye.Left.Openness = 0.3
		d.Shapes[tracking.JawOpen].Weight = 0.1 // not granted, must be ignored
	}}
	r := testRouter(a, b)
	// "a" first but restricted to expression; "b" gets eye.
	r.SetConfig([]Config{
		{ID: "a", Enabled: true, Eye: false, Expression: true},
		{ID: "b", Enabled: true, Eye: true, Expression: true},
	})
	r.Initialize(context.Background())
	defer r.Teardown()

	if got := a.askedFor(); got != (adapter.Support{Expression: true}) {
		t.Fatalf("a was asked for %+v", got)
	}
	if got := b.askedFor(); got != (adapter.Support{Eye: true}) {
		t.Fatalf("b was asked for %+v", got)
	}
	if r.EyeStatus() != adapter.Active || r.ExpressionStatus() != adapter.Active {
		t.Fatalf("status eye=%v expr=%v", r.EyeStatus(), r.ExpressionStatus())
	}
	d := snapshot(r)
	if d.Shapes[tracking.JawOpen].Weight != 0.7 || d.Eye.Left.Openness != 0.3 {
		t.Fatalf("merged jaw=%v openness=%v", d.Shapes[tracking.JawOpen].Weight, d.Eye.Left.Openness)
	}
}

func TestSetConfigOrderAndEnabled(t *testing.T) {
	r := testRouter(&fakeModule{id: "a"}, &fakeModule{id: "b"}, &fakeModule{id: "c"})
	both := func(id string, enabled bool) Config {
		return Config{ID: id, Enabled: enabled, Eye: true, Expression: true}
	}
	// Reverse the order, disable "a", forget "c" and mention a stranger.
	r.SetConfig([]Config{both("b", true), both("stranger", true), both("a", false)})
	r.Initialize(context.Background())
	defer r.Teardown()

	got := r.Config()
	want := []Config{both("b", true), both("a", false), both("c", true)}
	if len(got) != len(want) {
		t.Fatalf("config = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("config[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}

	// "b" is first and claims everything; "a" is disabled; "c" has nothing left.
	mods := r.Modules()
	if len(mods) != 1 || mods[0].ID != "b" {
		t.Fatalf("loaded = %+v", mods)
	}
	cat := r.Catalog()
	if len(cat) != 3 || !cat[0].Loaded || cat[1].Enabled || cat[2].Loaded {
		t.Fatalf("catalog = %+v", cat)
	}
}

func TestCatalogDescribesModules(t *testing.T) {
	r := testRouter(&fakeModule{id: "solo"}, &fakeModule{id: "inner", driver: "drv"})
	r.Initialize(context.Background())
	defer r.Teardown()
	cat := r.Catalog()
	if len(cat) != 2 || cat[0].ID != "solo" || cat[0].Name != "solo" || cat[0].Driver != "" || cat[0].RemoveAble {
		t.Fatalf("catalog = %+v", cat)
	}
	if cat[1].Driver != "drv" || !cat[1].RemoveAble {
		t.Fatalf("driver module = %+v", cat[1])
	}
	// The running state is the loaded module's.
	if !cat[0].Loaded || !cat[0].Active || !cat[0].UsingEye || !cat[0].EyeActive || cat[1].Loaded || cat[1].Active {
		t.Fatalf("activity = %+v", cat)
	}
	// The UI reads one flat object.
	raw, err := json.Marshal(cat[1])
	if err != nil {
		t.Fatal(err)
	}
	var flat map[string]any
	if err := json.Unmarshal(raw, &flat); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"id", "name", "icons", "settings", "driver", "removable", "loaded", "active", "usingEye"} {
		if _, ok := flat[key]; !ok {
			t.Fatalf("no %q in %s", key, raw)
		}
	}
}

func TestSetTrackingMasksOnlyTheSwitchedOffKind(t *testing.T) {
	mod := &fakeModule{id: "both", data: func(d *tracking.TrackingData) {
		d.Eye.Left.Openness = 0.2
		d.Shapes[tracking.JawOpen].Weight = 0.8
	}}
	r := testRouter(mod)
	r.Initialize(context.Background())
	defer r.Teardown()

	r.SetTracking("both", false, true)
	d := snapshot(r)
	if d.Eye.Left.Openness != 1 || d.Shapes[tracking.JawOpen].Weight != 0.8 {
		t.Fatalf("openness=%v jaw=%v", d.Eye.Left.Openness, d.Shapes[tracking.JawOpen].Weight)
	}
	if r.EyeStatus() != adapter.Idle || r.ExpressionStatus() != adapter.Active {
		t.Fatalf("status eye=%v expr=%v", r.EyeStatus(), r.ExpressionStatus())
	}

	r.SetTracking("both", false, false)
	if got := snapshot(r).Shapes[tracking.JawOpen].Weight; got != 0 {
		t.Fatalf("jaw = %v", got)
	}
	if r.Modules()[0].Active || mod.instance().isPolling() {
		t.Fatal("module should be inactive and not polled when both kinds are off")
	}

	r.SetTracking("both", true, true)
	if !mod.instance().isPolling() || snapshot(r).Eye.Left.Openness != 0.2 {
		t.Fatal("tracking did not resume")
	}
}

func TestCrashedModuleIsDropped(t *testing.T) {
	mod := &fakeModule{id: "crash", data: jawOpen(1)}
	r := testRouter(mod)
	r.Initialize(context.Background())
	defer r.Teardown()

	mod.instance().crash()
	deadline := time.Now().Add(time.Second)
	for len(r.Modules()) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("crashed module still listed: %+v", r.Modules())
		}
		time.Sleep(time.Millisecond)
	}
	if got := snapshot(r).Shapes[tracking.JawOpen].Weight; got != 0 {
		t.Fatalf("jaw = %v", got)
	}
	if r.ExpressionStatus() != adapter.Uninitialized {
		t.Fatalf("expression status = %v", r.ExpressionStatus())
	}
}

func TestUnloadStopsOneModule(t *testing.T) {
	a := &fakeModule{id: "a", start: func(adapter.Support) (adapter.Support, error) {
		return adapter.Support{Expression: true}, nil
	}}
	b := &fakeModule{id: "b"}
	r := testRouter(a, b)
	r.Initialize(context.Background())
	defer r.Teardown()

	r.Unload("a")
	if !a.instance().stopped || b.instance().stopped {
		t.Fatal("wrong module stopped")
	}
	if mods := r.Modules(); len(mods) != 1 || mods[0].ID != "b" {
		t.Fatalf("modules = %+v", mods)
	}
	if r.ExpressionStatus() != adapter.Uninitialized || r.EyeStatus() != adapter.Active {
		t.Fatalf("status eye=%v expr=%v", r.EyeStatus(), r.ExpressionStatus())
	}
}

func TestAssignmentOverridesPriority(t *testing.T) {
	a, b, c := &fakeModule{id: "a"}, &fakeModule{id: "b"}, &fakeModule{id: "c"}
	r := testRouter(a, b, c)
	r.Refresh()
	r.SetConfig([]Config{
		{ID: "a", Enabled: true, Eye: true, Expression: true},
		{ID: "b", Enabled: true, Eye: true, Expression: true},
		{ID: "c", Enabled: false, Eye: true, Expression: true},
	})
	// Eye from the lower "b", face from the disabled "c".
	if err := r.SetAssignment(Assignment{Eye: "b", Expression: "c"}); err != nil {
		t.Fatal(err)
	}
	r.Initialize(context.Background())

	if a.instance() != nil {
		t.Fatal("a has nothing left and must not start")
	}
	if got := b.askedFor(); got != (adapter.Support{Eye: true}) {
		t.Fatalf("b was asked for %+v", got)
	}
	if got := c.askedFor(); got != (adapter.Support{Expression: true}) {
		t.Fatalf("c was asked for %+v", got)
	}

	// Back to automatic: "a" takes everything again.
	if err := r.SetAssignment(Assignment{}); err != nil {
		t.Fatal(err)
	}
	r.Initialize(context.Background())
	defer r.Teardown()
	if mods := r.Modules(); len(mods) != 1 || mods[0].ID != "a" {
		t.Fatalf("modules = %+v", mods)
	}

	if err := r.SetAssignment(Assignment{Eye: "stranger"}); err == nil {
		t.Fatal("unknown module accepted")
	}
}

func TestStaleModuleIsReported(t *testing.T) {
	mod := &fakeModule{id: "a"}
	r := testRouter(mod)
	notified := 0
	r.OnChange = func([]ModuleInfo) { notified++ }
	r.Initialize(context.Background())
	defer r.Teardown()
	start := mod.instance().lastChange

	notified = 0
	r.checkStale(start.Add(staleAfter / 2))
	if r.Modules()[0].Stale || notified != 0 {
		t.Fatal("fresh module reported as stale")
	}
	r.checkStale(start.Add(2 * staleAfter))
	if !r.Modules()[0].Stale || notified != 1 {
		t.Fatalf("stale module not reported (notified %d)", notified)
	}
	r.checkStale(start.Add(3 * staleAfter))
	if notified != 1 {
		t.Fatal("unchanged staleness notified again")
	}

	// A module switched off is not stale.
	r.SetTracking("a", false, false)
	if r.Modules()[0].Stale {
		t.Fatal("inactive module reported as stale")
	}
}

// fallbackRouter starts mods with fallback switched on and returns a time
// past the fallback timeout.
func fallbackRouter(t *testing.T, mods ...*fakeModule) (*Router, time.Time) {
	t.Helper()
	r := testRouter(mods...)
	r.SetFallbackTimeout(DefaultFallbackTimeout)
	r.Initialize(context.Background())
	t.Cleanup(r.Teardown)
	return r, time.Now().Add(2 * DefaultFallbackTimeout)
}

// fallBackDue runs every fallback that is due at now and returns how many.
func fallBackDue(r *Router, now time.Time) int {
	due := r.checkFallback(now)
	for _, e := range due {
		r.fallBack(context.Background(), e)
	}
	return len(due)
}

func loadedIDs(r *Router) []string {
	var ids []string
	for _, m := range r.Modules() {
		ids = append(ids, m.ID)
	}
	return ids
}

func TestFallbackWalksThePriorityListAndWraps(t *testing.T) {
	a, b, c := &fakeModule{id: "a"}, &fakeModule{id: "b"}, &fakeModule{id: "c"}
	r, late := fallbackRouter(t, a, b, c)

	if n := fallBackDue(r, time.Now().Add(DefaultFallbackTimeout/2)); n != 0 {
		t.Fatal("fell back before the timeout")
	}
	for i, want := range []string{"b", "c", "a"} {
		if n := fallBackDue(r, late.Add(time.Duration(i)*2*DefaultFallbackTimeout)); n != 1 {
			t.Fatalf("step %d: %d fallbacks", i, n)
		}
		if got := loadedIDs(r); len(got) != 1 || got[0] != want {
			t.Fatalf("step %d: loaded %v, want %s", i, got, want)
		}
	}
	if !b.instance().stopped || !c.instance().stopped {
		t.Fatal("replaced modules must be stopped")
	}
}

func TestFallbackKeepsModuleThatReceivesData(t *testing.T) {
	a, b := &fakeModule{id: "a"}, &fakeModule{id: "b"}
	r, late := fallbackRouter(t, a, b)
	inst := a.instance()

	// One change alone is not data yet, but it is too fresh to give up on.
	inst.lastChange = late.Add(-time.Millisecond)
	if n := fallBackDue(r, late); n != 0 {
		t.Fatal("fell back right after a change")
	}
	inst.lastChange = late.Add(time.Second)
	if n := fallBackDue(r, late.Add(time.Second)); n != 0 {
		t.Fatal("fell back while data arrives")
	}
	// The data stopping later is not a reason to switch.
	if n := fallBackDue(r, late.Add(time.Hour)); n != 0 {
		t.Fatal("fell back after data had arrived")
	}
	if got := loadedIDs(r); len(got) != 1 || got[0] != "a" {
		t.Fatalf("loaded %v", got)
	}
}

func TestFallbackIgnoresASingleChange(t *testing.T) {
	a, b := &fakeModule{id: "a"}, &fakeModule{id: "b"}
	r, late := fallbackRouter(t, a, b)
	a.instance().lastChange = time.Now().Add(time.Second)

	if n := fallBackDue(r, late); n != 1 {
		t.Fatal("a module that only set its idle values was kept")
	}
	if got := loadedIDs(r); len(got) != 1 || got[0] != "b" {
		t.Fatalf("loaded %v", got)
	}
}

func TestFallbackOff(t *testing.T) {
	a, b := &fakeModule{id: "a"}, &fakeModule{id: "b"}
	r, late := fallbackRouter(t, a, b)
	r.SetFallbackTimeout(0)
	if n := fallBackDue(r, late); n != 0 {
		t.Fatal("fell back while switched off")
	}
}

func TestFallbackSkipsManualAssignment(t *testing.T) {
	a, b, c := &fakeModule{id: "a"}, &fakeModule{id: "b"}, &fakeModule{id: "c"}
	r := testRouter(a, b, c)
	r.SetFallbackTimeout(DefaultFallbackTimeout)
	r.Refresh()
	// Eye by hand from "b"; face stays automatic and goes to "a".
	if err := r.SetAssignment(Assignment{Eye: "b"}); err != nil {
		t.Fatal(err)
	}
	r.Initialize(context.Background())
	defer r.Teardown()
	bInst := b.instance()

	// Both are silent, but only the automatic "a" gives way, to "c".
	late := time.Now().Add(2 * DefaultFallbackTimeout)
	if n := fallBackDue(r, late); n != 1 {
		t.Fatalf("%d fallbacks, want only the automatic module", n)
	}
	if bInst.stopped || b.instance() != bInst {
		t.Fatal("the manually assigned module was replaced")
	}
	if got := c.askedFor(); got != (adapter.Support{Expression: true}) {
		t.Fatalf("c was asked for %+v", got)
	}
	if got := loadedIDs(r); len(got) != 2 || got[0] != "b" || got[1] != "c" {
		t.Fatalf("loaded %v", got)
	}
}

func TestFallbackOnlyTakesTheKindsOfTheSilentModule(t *testing.T) {
	a := &fakeModule{id: "a"}
	b, c := &fakeModule{id: "b"}, &fakeModule{id: "c"}
	r := testRouter(a, b, c)
	r.SetFallbackTimeout(DefaultFallbackTimeout)
	r.SetConfig([]Config{
		{ID: "a", Enabled: true, Expression: true},
		{ID: "b", Enabled: true, Eye: true, Expression: true},
		{ID: "c", Enabled: true, Eye: true, Expression: true},
	})
	r.Initialize(context.Background())
	defer r.Teardown()
	// "a" has the face and receives data, "b" has the eyes and is silent.
	aInst := a.instance()
	late := time.Now().Add(2 * DefaultFallbackTimeout)
	aInst.lastChange = time.Now().Add(time.Second)
	r.checkFallback(time.Now().Add(2 * time.Second))
	aInst.lastChange = time.Now().Add(3 * time.Second)

	if n := fallBackDue(r, late); n != 1 {
		t.Fatalf("%d fallbacks", n)
	}
	if aInst.stopped {
		t.Fatal("the module with data was replaced")
	}
	if got := c.askedFor(); got != (adapter.Support{Eye: true}) {
		t.Fatalf("c was asked for %+v", got)
	}
	if got := loadedIDs(r); len(got) != 2 || got[0] != "a" || got[1] != "c" {
		t.Fatalf("loaded %v", got)
	}
}

func TestFallbackNeedsAnotherModule(t *testing.T) {
	a := &fakeModule{id: "a"}
	r, late := fallbackRouter(t, a)
	inst := a.instance()
	if n := fallBackDue(r, late); n != 0 || inst.stopped {
		t.Fatal("the only module was restarted")
	}
}

func TestFallbackWaitsWhileSwitchedOff(t *testing.T) {
	a, b := &fakeModule{id: "a"}, &fakeModule{id: "b"}
	r, late := fallbackRouter(t, a, b)
	r.SetTracking("a", false, false)
	if n := fallBackDue(r, late); n != 0 {
		t.Fatal("fell back from a module the user switched off")
	}
	r.SetTracking("a", true, true)
	if n := fallBackDue(r, late.Add(DefaultFallbackTimeout/2)); n != 0 {
		t.Fatal("the wait did not start over on resume")
	}
	if n := fallBackDue(r, late.Add(2*DefaultFallbackTimeout)); n != 1 {
		t.Fatal("no fallback after resume")
	}
}
