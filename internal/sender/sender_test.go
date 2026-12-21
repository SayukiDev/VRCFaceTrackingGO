package sender

import (
	"net"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/SayukiDev/VRCFaceTrackingGO/internal/osc"
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/params"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

type fakeStatus struct{ eye, expr adapter.State }

func (f *fakeStatus) EyeStatus() adapter.State        { return f.eye }
func (f *fakeStatus) ExpressionStatus() adapter.State { return f.expr }

func newTestSender(t *testing.T, status *fakeStatus) (*Sender, *int) {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })

	transport := osc.NewSender(zap.NewNop())
	if err := transport.SetTarget("127.0.0.1", conn.LocalAddr().(*net.UDPAddr).Port); err != nil {
		t.Fatal(err)
	}
	var dispatched int
	transport.OnDispatched = func(n int) { dispatched += n }
	return New(zap.NewNop(), status, transport), &dispatched
}

// sendCount sends d and returns how many messages went out.
func sendCount(s *Sender, dispatched *int, d *tracking.TrackingData) int {
	*dispatched = 0
	s.Send(d)
	return *dispatched
}

func TestSendSkipsUnchangedParameters(t *testing.T) {
	s, dispatched := newTestSender(t, &fakeStatus{eye: adapter.Active, expr: adapter.Active})
	s.SetDefinitions([]params.Definition{{Address: "/avatar/parameters/v2/JawOpen", Name: "v2/JawOpen", Type: params.TypeFloat}})

	d := tracking.NewTrackingData()
	d.Shapes[tracking.JawOpen].Weight = 0.3
	if n := sendCount(s, dispatched, d); n == 0 {
		t.Fatal("first send must emit values")
	}
	if n := sendCount(s, dispatched, d); n != 0 {
		t.Fatalf("unchanged data re-sent %d messages", n)
	}
	d.Shapes[tracking.JawOpen].Weight = 0.4
	if n := sendCount(s, dispatched, d); n != 1 {
		t.Fatalf("changed JawOpen sent %d messages, want 1", n)
	}

	// A new avatar gets everything again.
	s.SetDefinitions([]params.Definition{{Address: "/avatar/parameters/v2/JawOpen", Name: "v2/JawOpen", Type: params.TypeFloat}})
	if n := sendCount(s, dispatched, d); n == 0 {
		t.Fatal("reset must resend values")
	}
}

func TestKeepFreezesTheOutput(t *testing.T) {
	s, dispatched := newTestSender(t, &fakeStatus{eye: adapter.Active, expr: adapter.Active})
	s.SetDefinitions([]params.Definition{{Address: "/avatar/parameters/v2/JawOpen", Name: "v2/JawOpen", Type: params.TypeFloat}})
	var notified []bool
	s.OnKeepChanged = func(keep bool) { notified = append(notified, keep) }

	d := tracking.NewTrackingData()
	d.Shapes[tracking.JawOpen].Weight = 0.3
	sendCount(s, dispatched, d)

	// The first Send after switching keep on is what gets kept.
	s.SetKeep(true)
	d.Shapes[tracking.JawOpen].Weight = 0.5
	if n := sendCount(s, dispatched, d); n != 1 {
		t.Fatalf("data to keep sent %d messages, want 1", n)
	}
	d.Shapes[tracking.JawOpen].Weight = 0.9
	if n := sendCount(s, dispatched, d); n != 0 {
		t.Fatalf("kept data sent %d messages", n)
	}

	s.SetKeep(false)
	if n := sendCount(s, dispatched, d); n != 1 {
		t.Fatalf("released data sent %d messages, want 1", n)
	}
	if len(notified) != 2 || !notified[0] || notified[1] {
		t.Fatalf("notified = %v", notified)
	}
}

func TestSendForceRelevantSharedAddress(t *testing.T) {
	s, dispatched := newTestSender(t, &fakeStatus{eye: adapter.Active, expr: adapter.Active})
	s.SetAllRelevant(true)
	d := tracking.NewTrackingData()
	sendCount(s, dispatched, d)
	// The bool and float variants share an address; they must not keep
	// overwriting each other's last value.
	if n := sendCount(s, dispatched, d); n != 0 {
		t.Fatalf("unchanged data re-sent %d messages", n)
	}
}

func TestSendSkipsUnchangedNative(t *testing.T) {
	status := &fakeStatus{eye: adapter.Active, expr: adapter.Active}
	s, dispatched := newTestSender(t, status)
	s.SetOutputMode(OutputNative)

	d := tracking.NewTrackingData()
	if n := sendCount(s, dispatched, d); n != 3 {
		t.Fatalf("first native send emitted %d messages, want 3", n)
	}
	if n := sendCount(s, dispatched, d); n != 0 {
		t.Fatalf("unchanged native data re-sent %d messages", n)
	}
	d.Shapes[tracking.JawOpen].Weight = 1
	if n := sendCount(s, dispatched, d); n != 1 {
		t.Fatalf("face change sent %d messages, want 1", n)
	}

	// Eye tracking dropping out and coming back resends the eye endpoints.
	status.eye = adapter.Idle
	sendCount(s, dispatched, d)
	status.eye = adapter.Active
	if n := sendCount(s, dispatched, d); n != 2 {
		t.Fatalf("eye recovery sent %d messages, want 2", n)
	}
}

func TestSendAutoFollowsAvatarSupport(t *testing.T) {
	s, dispatched := newTestSender(t, &fakeStatus{eye: adapter.Active, expr: adapter.Active})
	s.SetResendInterval(0)
	s.SetOutputMode(OutputAuto)
	s.SetDefinitions([]params.Definition{
		{Address: "/avatar/parameters/v2/JawOpen", Name: "v2/JawOpen", Type: params.TypeFloat},
		{Address: "/avatar/parameters/v2/EyeLeftX", Name: "v2/EyeLeftX", Type: params.TypeFloat},
		{Address: "/avatar/parameters/v2/EyeLidLeft", Name: "v2/EyeLidLeft", Type: params.TypeFloat},
		{Address: "/avatar/parameters/EyeTrackingActive", Name: "EyeTrackingActive", Type: params.TypeBool},
	})
	d := tracking.NewTrackingData()

	// An avatar that did not report support gets its four parameters.
	if st := s.OutputStatus(); st.Native || st.NativeSupported || st.NativeDetected || !st.Eye || !st.Face {
		t.Fatalf("status = %+v", st)
	}
	if n := sendCount(s, dispatched, d); n != 4 {
		t.Fatalf("parameter send emitted %d messages, want 4", n)
	}

	// Once it does: the face payload, gaze and eyelids, and nothing else.
	s.SetNativeSupported(true, true)
	if st := s.OutputStatus(); !st.Native || !st.NativeSupported || !st.NativeDetected {
		t.Fatalf("status = %+v", st)
	}
	if n := sendCount(s, dispatched, d); n != 3 {
		t.Fatalf("native send emitted %d messages, want 3", n)
	}
	if n := sendCount(s, dispatched, d); n != 0 {
		t.Fatalf("unchanged native data re-sent %d messages", n)
	}

	// Back on an avatar without it, every parameter is sent again.
	s.SetNativeSupported(false, true)
	if st := s.OutputStatus(); st.Native || !st.NativeDetected {
		t.Fatalf("status = %+v", st)
	}
	if n := sendCount(s, dispatched, d); n != 4 {
		t.Fatalf("parameter send after the switch emitted %d messages, want 4", n)
	}

	// The fixed modes ignore what the avatar reports.
	s.SetOutputMode(OutputNative)
	if st := s.OutputStatus(); !st.Native || st.NativeSupported {
		t.Fatalf("status = %+v", st)
	}
	s.SetNativeSupported(true, true)
	s.SetOutputMode(OutputParameters)
	if st := s.OutputStatus(); st.Native || !st.NativeSupported {
		t.Fatalf("status = %+v", st)
	}
}

func TestSendResendsUnchangedValues(t *testing.T) {
	defs := []params.Definition{
		{Address: "/avatar/parameters/v2/JawOpen", Name: "v2/JawOpen", Type: params.TypeFloat},
		{Address: "/avatar/parameters/v2/EyeLeftX", Name: "v2/EyeLeftX", Type: params.TypeFloat},
		{Address: "/avatar/parameters/v2/EyeLidLeft", Name: "v2/EyeLidLeft", Type: params.TypeFloat},
		{Address: "/avatar/parameters/EyeTrackingActive", Name: "EyeTrackingActive", Type: params.TypeBool},
	}
	// The messages a resend is made of: the tracking state, the two eye
	// parameters, JawOpen.
	const state, eyes, face = 1, 2, 1
	tests := []struct {
		name            string
		mode            OutputMode
		eye, expression adapter.State
		want            int
	}{
		{"both", OutputParameters, adapter.Active, adapter.Active, state + eyes + face},
		{"eye only", OutputParameters, adapter.Active, adapter.Idle, state + eyes},
		{"expression only", OutputParameters, adapter.Idle, adapter.Active, state + face},
		{"nothing", OutputParameters, adapter.Idle, adapter.Uninitialized, state},
		// Native: the face payload, gaze and eyelids.
		{"native both", OutputNative, adapter.Active, adapter.Active, 3},
		{"native eye only", OutputNative, adapter.Active, adapter.Idle, 3},
		{"native expression only", OutputNative, adapter.Idle, adapter.Active, 1},
		{"native nothing", OutputNative, adapter.Idle, adapter.Idle, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, dispatched := newTestSender(t, &fakeStatus{eye: tt.eye, expr: tt.expression})
			now := time.Now()
			s.now = func() time.Time { return now }
			s.SetOutputMode(tt.mode)
			s.SetDefinitions(defs)

			d := tracking.NewTrackingData()
			sendCount(s, dispatched, d)
			now = now.Add(DefaultResendInterval / 2)
			if n := sendCount(s, dispatched, d); n != 0 {
				t.Fatalf("unchanged data re-sent %d messages too early", n)
			}
			now = now.Add(DefaultResendInterval)
			if n := sendCount(s, dispatched, d); n != tt.want {
				t.Fatalf("resend sent %d messages, want %d", n, tt.want)
			}
			if n := sendCount(s, dispatched, d); n != 0 {
				t.Fatalf("unchanged data re-sent %d messages after the resend", n)
			}

			// Switched off, unchanged values are never sent again.
			s.SetResendInterval(0)
			now = now.Add(time.Minute)
			if n := sendCount(s, dispatched, d); n != 0 {
				t.Fatalf("switched off resend sent %d messages", n)
			}
		})
	}
}
