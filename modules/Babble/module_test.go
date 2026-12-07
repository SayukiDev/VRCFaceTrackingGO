package main

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/hypebeast/go-osc/osc"
	"go.uber.org/zap"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

func message(addr string, v any) *osc.Message {
	m := osc.NewMessage(addr)
	m.Append(v)
	return m
}

func TestMappingCoversDistinctShapes(t *testing.T) {
	seen := map[tracking.UnifiedExpression]string{}
	for addr, shapes := range mapping {
		for _, u := range shapes {
			if prev, ok := seen[u]; ok {
				t.Fatalf("%v is mapped by both %s and %s", u, prev, addr)
			}
			seen[u] = addr
		}
	}
}

func TestApplySetsEveryMappedShape(t *testing.T) {
	m := New()
	b := osc.NewBundle(time.Now())
	for _, msg := range []*osc.Message{
		message("/mouthFunnel", float32(0.5)),
		message("/mouthLeft", float32(0.25)),
		message("/jawOpen", float32(0.75)),
		message("/unknown", float32(1)),
		message("/tongueOut", int32(1)), // not a float: ignored, as upstream
	} {
		if err := b.Append(msg); err != nil {
			t.Fatal(err)
		}
	}
	m.apply(b)

	data := tracking.NewTrackingData()
	data.Shapes[tracking.EyeWideLeft].Weight = 0.3 // not Babble's, must stay
	if err := m.Update(context.Background(), data); err != nil {
		t.Fatal(err)
	}
	want := map[tracking.UnifiedExpression]float32{
		tracking.LipFunnelLowerLeft:  0.5,
		tracking.LipFunnelLowerRight: 0.5,
		tracking.LipFunnelUpperLeft:  0.5,
		tracking.LipFunnelUpperRight: 0.5,
		tracking.MouthUpperLeft:      0.25,
		tracking.MouthLowerLeft:      0.25,
		tracking.JawOpen:             0.75,
		tracking.TongueOut:           0,
		tracking.EyeWideLeft:         0.3,
	}
	for u, v := range want {
		if got := data.Shapes[u].Weight; got != v {
			t.Errorf("%v = %v, want %v", u, got, v)
		}
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func TestReceiveOverUDP(t *testing.T) {
	port := freePort(t)
	m := New()
	m.Configure(adapter.SettingValues{settingHost: "127.0.0.1", settingPort: int64(port)})
	got, err := m.Initialize(context.Background(), zap.NewNop(), adapter.Support{Eye: true, Expression: true})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Teardown()
	if got != (adapter.Support{Expression: true}) {
		t.Fatalf("support = %+v", got)
	}

	client := osc.NewClient("127.0.0.1", port)
	data := tracking.NewTrackingData()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := client.Send(message("/mouthSmileLeft", float32(0.6))); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
		if err := m.Update(context.Background(), data); err != nil {
			t.Fatal(err)
		}
		if data.Shapes[tracking.MouthCornerPullLeft].Weight == 0.6 {
			return
		}
	}
	t.Fatal("message was not received")
}

func TestListenAddrValidation(t *testing.T) {
	if err := adapter.ValidateSettings(metadata.Settings); err != nil {
		t.Fatal(err)
	}
	if addr, err := New().listenAddr(); err != nil || addr.String() != "127.0.0.1:8888" {
		t.Fatalf("default address = %v, %v", addr, err)
	}
	for _, tc := range []struct {
		host string
		port int64
		ok   bool
	}{
		{"0.0.0.0", 9000, true},
		{"localhost", 8888, false},
		{"::1", 8888, false},
		{"", 8888, false},
		{"127.0.0.1", 0, false},
		{"127.0.0.1", 65536, false},
	} {
		m := New()
		m.Configure(adapter.SettingValues{settingHost: tc.host, settingPort: tc.port})
		_, err := m.listenAddr()
		if (err == nil) != tc.ok {
			t.Errorf("host %q port %d: err = %v", tc.host, tc.port, err)
		}
	}
}

func TestIdleWithoutExpression(t *testing.T) {
	m := New()
	got, err := m.Initialize(context.Background(), zap.NewNop(), adapter.Support{Eye: true})
	if err != nil || got != (adapter.Support{}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if err := m.Teardown(); err != nil {
		t.Fatal(err)
	}
}
