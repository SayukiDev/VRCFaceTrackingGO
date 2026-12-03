package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"net/netip"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

type values [shapeCount]float32

func appendFloat(b []byte, v float32) []byte {
	return binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
}

func splitHeader(tag byte, mask, flags int, epoch, timestamp uint64) []byte {
	b := []byte{tag, byte(mask), byte(flags)}
	b = binary.LittleEndian.AppendUint64(b, epoch)
	return binary.LittleEndian.AppendUint64(b, timestamp)
}

// shapePacket encodes an A (mask 1), F (mask 2 or 3) or, with tag 'X', the
// shape part of an X packet.
func shapePacket(tag byte, mask, flags int, epoch, timestamp uint64, v *values) []byte {
	b := splitHeader(tag, mask, flags, epoch, timestamp)
	switch mask {
	case maskEye:
		for _, s := range eyeShapes {
			b = appendFloat(b, v[s])
		}
	case maskFace:
		for _, s := range faceShapes {
			b = appendFloat(b, v[s])
		}
	default:
		for _, x := range v {
			b = appendFloat(b, x)
		}
	}
	return b
}

type extension struct {
	version               int32
	rightInnerUp          float32
	leftState, rightState int32
	updated               uint32
	mouthTS, rightTS      uint64
}

func xPacket(mask, flags int, epoch, leftTS uint64, v *values, e extension) []byte {
	b := shapePacket('X', mask, flags, epoch, leftTS, v)
	b = binary.LittleEndian.AppendUint32(b, uint32(e.version))
	b = appendFloat(b, e.rightInnerUp)
	b = binary.LittleEndian.AppendUint32(b, uint32(e.leftState))
	b = binary.LittleEndian.AppendUint32(b, uint32(e.rightState))
	if e.version == 2 {
		b = binary.LittleEndian.AppendUint32(b, e.updated)
		b = binary.LittleEndian.AppendUint64(b, e.mouthTS)
		b = binary.LittleEndian.AppendUint64(b, e.rightTS)
	}
	return b
}

func eyePacket(mask int, epoch, timestamp uint64, status uint32, leftPupilRaw, rightPupilRaw float32) []byte {
	b := splitHeader('E', mask, 0, epoch, timestamp)
	for range 3 {
		b = binary.LittleEndian.AppendUint32(b, status)
	}
	for range 9 + 2 { // three gaze vectors, two openness values
		b = appendFloat(b, 0.5)
	}
	b = appendFloat(b, leftPupilRaw)
	return appendFloat(b, rightPupilRaw)
}

func TestPacketLengths(t *testing.T) {
	var v values
	for name, tc := range map[string]struct {
		data []byte
		want int
	}{
		"E":       {eyePacket(3, 1, 1, 0, 0, 0), 83},
		"A":       {shapePacket('A', 1, 1, 1, 1, &v), 95},
		"F face":  {shapePacket('F', 2, 2, 1, 1, &v), 151},
		"F full":  {shapePacket('F', 3, 3, 1, 1, &v), 227},
		"X1 eye":  {xPacket(1, 1, 1, 1, &v, extension{version: 1}), 111},
		"X1 full": {xPacket(3, 3, 1, 1, &v, extension{version: 1}), 243},
		"X2 eye":  {xPacket(1, 1, 1, 1, &v, extension{version: 2}), 131},
		"X2 full": {xPacket(3, 3, 1, 1, &v, extension{version: 2}), 263},
	} {
		if len(tc.data) != tc.want {
			t.Errorf("%s: length = %d, want %d", name, len(tc.data), tc.want)
		}
		if _, ok := decodeSplit(tc.data); !ok {
			t.Errorf("%s: not decoded", name)
		}
		if _, ok := decodeSplit(tc.data[:len(tc.data)-1]); ok {
			t.Errorf("%s: truncated packet decoded", name)
		}
	}
}

func TestDecodeSplit(t *testing.T) {
	var v values
	v[jawOpen], v[eyeBlinkL] = 0.75, 0.25

	p, ok := decodeSplit(shapePacket('F', 2, 2, 7, 9, &v))
	if !ok || p.epoch != 7 || p.mask != 2 || p.face.timestamp != 9 {
		t.Fatalf("face only: %+v ok=%v", p, ok)
	}
	if !p.face.has(jawOpen) || p.face.values[jawOpen] != 0.75 || p.face.has(eyeBlinkL) {
		t.Fatal("face only packet must carry the jaw but no eye shapes")
	}

	p, ok = decodeSplit(shapePacket('A', 1, 1, 7, 9, &v))
	if !ok || !p.face.has(eyeBlinkL) || p.face.values[eyeBlinkL] != 0.25 || p.face.has(jawOpen) {
		t.Fatalf("eye packet: %+v ok=%v", p, ok)
	}

	// The eye validity bit hides the eye shapes but not the face shapes.
	p, _ = decodeSplit(shapePacket('F', 3, 2, 7, 9, &v))
	if p.face.has(eyeBlinkL) || !p.face.has(jawOpen) {
		t.Fatal("validity bits not applied per group")
	}

	for name, data := range map[string][]byte{
		"zero epoch":      shapePacket('F', 3, 3, 0, 9, &v),
		"zero timestamp":  shapePacket('F', 3, 3, 7, 0, &v),
		"flags over mask": shapePacket('F', 2, 3, 7, 9, &v),
		"A with face":     shapePacket('A', 3, 1, 7, 9, &v)[:95],
		"unknown tag":     shapePacket('Q', 3, 3, 7, 9, &v),
		"X version":       xPacket(3, 3, 7, 9, &v, extension{version: 3}),
		"X state":         xPacket(3, 3, 7, 9, &v, extension{version: 1, leftState: 2}),
		"X mouth in eye":  xPacket(1, 1, 7, 9, &v, extension{version: 2, updated: groupMouth, mouthTS: 1}),
		"X missing clock": xPacket(3, 3, 7, 9, &v, extension{version: 2, updated: groupRight}),
		"E status":        eyePacket(3, 7, 9, 0x1000, 0, 0),
	} {
		if _, ok := decodeSplit(data); ok {
			t.Errorf("%s: decoded", name)
		}
	}

	v[jawOpen] = float32(math.NaN())
	if _, ok := decodeSplit(shapePacket('F', 3, 3, 7, 9, &v)); ok {
		t.Error("non-finite shape decoded")
	}
}

func TestDecodeEye(t *testing.T) {
	p, ok := decodeSplit(eyePacket(1, 7, 9, statusPupil, 42, 300))
	if !ok {
		t.Fatal("not decoded")
	}
	if !p.eye.left.pupilValid || p.eye.left.pupilMM != 4.2 {
		t.Errorf("left pupil = %+v", p.eye.left)
	}
	out := newOutput(adapter.Support{Eye: true})
	out.applyEye(p.eye)
	if got := out.latest.Eye.Left.PupilDiameterMM; got != 4.2 {
		t.Errorf("left pupil output = %v", got)
	}
	if got := out.latest.Eye.Right.PupilDiameterMM; got != 0 {
		t.Errorf("a 30 mm pupil must be ignored, got %v", got)
	}
}

func TestDecodeLegacy(t *testing.T) {
	data := make([]byte, legacyLen)
	put := func(offset int, v float32) { binary.LittleEndian.PutUint32(data[offset:], math.Float32bits(v)) }
	binary.LittleEndian.PutUint64(data, 123)
	put(8+int(jawOpen)*4, 0.5)
	put(8+int(eyeBlinkR)*4, float32(math.Inf(1)))
	put(296, 1)
	put(300, 1)
	binary.LittleEndian.PutUint32(data[384:], statusPupil)
	put(476, 35)

	p, ok := decodePacket(data)
	if !ok || p.protocol != protoLegacy {
		t.Fatalf("not decoded as legacy: %+v", p)
	}
	if p.face.timestamp != 123 || !p.face.has(jawOpen) || p.face.values[jawOpen] != 0.5 {
		t.Errorf("face = %+v", p.face)
	}
	if p.face.has(eyeBlinkR) {
		t.Error("a non-finite shape must be absent")
	}
	if !p.eye.left.pupilValid || p.eye.left.pupilMM != 3.5 || p.eye.right.pupilValid {
		t.Errorf("eye = %+v", p.eye)
	}
	if _, ok := decodePacket(data[:535]); ok {
		t.Error("short legacy packet decoded")
	}
}

func TestParseMode(t *testing.T) {
	caps, ok := parseMode([]byte("PXR_MODE mode=enhance rooted=1 enhance=1 gate=1 plugin=dual"))
	if !ok || !caps.modeKnown || !caps.enhanced || !caps.independentPerEye || caps.plugin != "dual" {
		t.Fatalf("enhanced dual: %+v ok=%v", caps, ok)
	}
	caps, ok = parseMode([]byte("PXR_MODE mode=enhance rooted=0 enhance=1 gate=1 plugin=dual"))
	if !ok || caps.enhanced || caps.independentPerEye {
		t.Fatalf("not rooted: %+v ok=%v", caps, ok)
	}
	caps, ok = parseMode([]byte("PXR_MODE mode=normal rooted=0 enhance=0 gate=0 plugin=future"))
	if !ok || caps.plugin != "off" {
		t.Fatalf("unknown plugin: %+v ok=%v", caps, ok)
	}
	for _, bad := range []string{
		"PXR_MODE",
		"PXR_MODE mode=normal rooted=0 enhance=0 gate=0",
		"PXR_MODE mode=normal rooted=0 enhance=0 gate=0 plugin=off extra=1",
		"PXR_MODE mode=normal rooted=0 rooted=0 enhance=0 gate=0 plugin=off",
		"PXR_MODE mode=other rooted=0 enhance=0 gate=0 plugin=off",
		"PXR_MODE mode=normal rooted=2 enhance=0 gate=0 plugin=off",
		"PXR_MODE mode=normal rooted=0 enhance=0 gate=0 plugin=off\n",
	} {
		if _, ok := parseMode([]byte(bad)); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestParseSubAck(t *testing.T) {
	const good = "PXR_SUB_ACK id=0123456789abcdef mask=3 epoch=00000000000000ff"
	id, mask, epoch, ok := parseSubAck([]byte(good))
	if !ok || id != "0123456789abcdef" || mask != 3 || epoch != 0xff {
		t.Fatalf("got %q %d %d %v", id, mask, epoch, ok)
	}
	for _, bad := range []string{
		"PXR_SUB_ACK id=0123456789abcdef mask=4 epoch=00000000000000ff",
		"PXR_SUB_ACK id=0123456789ABCDEF mask=3 epoch=00000000000000ff",
		"PXR_SUB_ACK id=0123456789abcdef mask=3 epoch=0000000000000000",
		"PXR_SUB_ACK id=0123456789abcdef mask=3 epoch=8000000000000000",
		"PXR_SUB_ACK id=0123456789abcdef mask=3 epoch=00000000000000ff ",
		"PXR_SUB_ACK id=0123456789abcdef  mask=3 epoch=0000000000000ff",
	} {
		if _, _, _, ok := parseSubAck([]byte(bad)); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

// bridge is a test session with a fake network and clock.
type bridge struct {
	t    *testing.T
	s    *session
	out  *output
	now  time.Time
	peer netip.AddrPort
	sent []string
}

func newBridge(t *testing.T, granted adapter.Support) *bridge {
	mask := 0
	if granted.Eye {
		mask |= maskEye
	}
	if granted.Expression {
		mask |= maskFace
	}
	b := &bridge{
		t:    t,
		out:  newOutput(granted),
		now:  time.Unix(1000, 0),
		peer: netip.MustParseAddrPort("192.168.1.50:9030"),
	}
	b.s = newSession(zap.NewNop(), b.out, mask, netip.Addr{})
	b.s.send = func(data []byte, to netip.AddrPort) bool {
		b.sent = append(b.sent, fmt.Sprintf("%s>%s", to.Addr(), data))
		return true
	}
	b.s.discover = func() ([]netip.Prefix, bool) {
		b.sent = append(b.sent, "discover")
		return []netip.Prefix{netip.MustParsePrefix("192.168.1.10/24")}, true
	}
	return b
}

func (b *bridge) advance(d time.Duration) {
	b.now = b.now.Add(d)
	b.s.tick(b.now)
}

func (b *bridge) recv(data []byte) { b.s.receive(b.peer, data, b.now) }

func (b *bridge) takeSent() []string {
	sent := b.sent
	b.sent = nil
	return sent
}

func (b *bridge) data() *tracking.TrackingData {
	data := tracking.NewTrackingData()
	b.out.read(data)
	return data
}

// subscribe runs discovery, the mode announcement and the acknowledgement.
func (b *bridge) subscribe(mode string, mask int, epoch uint64) {
	b.t.Helper()
	b.advance(0)
	b.recv([]byte(mode))
	if !b.s.peer.IsValid() {
		b.t.Fatal("peer not locked by PXR_MODE")
	}
	b.recv(fmt.Appendf(nil, "PXR_SUB_ACK id=%s mask=%d epoch=%016x", b.s.subscriptionID, mask, epoch))
	if !b.s.subscribed {
		b.t.Fatal("subscription not acknowledged")
	}
	b.takeSent()
}

const (
	modeNormal = "PXR_MODE mode=normal rooted=0 enhance=0 gate=0 plugin=off"
	modeDual   = "PXR_MODE mode=enhance rooted=1 enhance=1 gate=1 plugin=dual"
)

func TestSessionHandshake(t *testing.T) {
	b := newBridge(t, adapter.Support{Eye: true, Expression: true})
	b.advance(0)
	if got := b.takeSent(); len(got) != 1 || got[0] != "discover" {
		t.Fatalf("sent %q, want discovery", got)
	}

	b.recv(msgPing)
	if got := b.takeSent(); len(got) != 1 || got[0] != "192.168.1.50>POLO" {
		t.Fatalf("sent %q, want POLO", got)
	}

	b.recv([]byte(modeNormal))
	want := "192.168.1.50>PXR_SUB id=" + b.s.subscriptionID + " mask=3"
	if got := b.takeSent(); len(got) != 1 || got[0] != want {
		t.Fatalf("sent %q, want %q", got, want)
	}

	// Tracking data is refused until the subscription is acknowledged.
	var v values
	v[jawOpen], v[eyeBlinkL], v[eyeLookInL], v[eyeWideR] = 0.5, 0.25, 0.4, 0.3
	b.recv(shapePacket('F', 3, 3, 5, 1, &v))
	if b.data().Shapes[tracking.JawOpen].Weight != 0 {
		t.Fatal("data applied before the acknowledgement")
	}

	// The unacknowledged request is repeated every second.
	b.advance(subscribeInterval)
	if got := b.takeSent(); len(got) != 1 || got[0] != want {
		t.Fatalf("sent %q, want a repeated subscription", got)
	}

	b.recv(fmt.Appendf(nil, "PXR_SUB_ACK id=%s mask=3 epoch=%016x", b.s.subscriptionID, 5))
	b.recv(shapePacket('F', 3, 3, 5, 2, &v))
	data := b.data()
	if got := data.Shapes[tracking.JawOpen].Weight; got != 0.5 {
		t.Errorf("JawOpen = %v", got)
	}
	if got := data.Eye.Left.Openness; got != 0.75 {
		t.Errorf("left openness = %v", got)
	}
	if got := data.Eye.Left.Gaze.X; got != 0.4 {
		t.Errorf("left gaze X = %v", got)
	}
	if got := data.Shapes[tracking.EyeWideRight].Weight; got != 0.6 {
		t.Errorf("EyeWideRight = %v, want the doubled 0.6", got)
	}

	// Older timestamps and other epochs are dropped.
	v[jawOpen] = 0.9
	b.recv(shapePacket('F', 3, 3, 5, 2, &v))
	b.recv(shapePacket('F', 3, 3, 4, 3, &v))
	b.recv(shapePacket('F', 2, 2, 5, 3, &v))
	if got := b.data().Shapes[tracking.JawOpen].Weight; got != 0.5 {
		t.Errorf("JawOpen = %v after stale packets", got)
	}

	b.takeSent()
	b.s.stop()
	if got := b.takeSent(); len(got) != 1 || got[0] != "192.168.1.50>STOP" {
		t.Fatalf("sent %q, want STOP", got)
	}
}

func TestSessionIgnoresStrangers(t *testing.T) {
	b := newBridge(t, adapter.Support{Eye: true, Expression: true})

	// Before any discovery went out nothing is accepted.
	b.recv(msgPing)
	if b.s.peer.IsValid() {
		t.Fatal("locked without discovery")
	}

	b.advance(0)
	for _, from := range []string{
		"192.168.1.50:9031", // wrong port
		"10.0.0.5:9030",     // another network
		"192.168.1.10:9030", // this PC
	} {
		b.s.receive(netip.MustParseAddrPort(from), msgPing, b.now)
		if b.s.peer.IsValid() {
			t.Fatalf("locked onto %s", from)
		}
	}

	b.recv(msgPing)
	b.s.receive(netip.MustParseAddrPort("192.168.1.51:9030"), []byte(modeNormal), b.now)
	if b.s.peer != b.peer || b.s.splitPeer {
		t.Fatal("a second sender changed the session")
	}
}

func TestSessionTimeoutKeepsOutput(t *testing.T) {
	b := newBridge(t, adapter.Support{Expression: true})
	b.subscribe(modeNormal, 2, 5)
	var v values
	v[jawOpen] = 0.5
	b.recv(shapePacket('F', 2, 2, 5, 1, &v))

	b.advance(controlTimeout)
	if b.s.peer.IsValid() {
		t.Fatal("peer still locked after the control timeout")
	}
	sent := b.takeSent()
	if len(sent) != 1 || sent[0] != "discover" {
		t.Fatalf("sent %q, want only discovery (no STOP)", sent)
	}
	if got := b.data().Shapes[tracking.JawOpen].Weight; got != 0.5 {
		t.Errorf("JawOpen = %v, a timeout must hold the output", got)
	}

	// A new session starts from neutral.
	b.recv([]byte(modeNormal))
	if got := b.data().Shapes[tracking.JawOpen].Weight; got != 0 {
		t.Errorf("JawOpen = %v after a new session", got)
	}
}

func TestSessionHonoursGrant(t *testing.T) {
	b := newBridge(t, adapter.Support{Expression: true})
	b.advance(0)
	b.recv([]byte(modeNormal))
	if got := b.takeSent(); len(got) != 2 || got[1] != "192.168.1.50>PXR_SUB id="+b.s.subscriptionID+" mask=2" {
		t.Fatalf("sent %q, want a face only subscription", got)
	}
	// An acknowledgement granting more than requested is refused.
	b.recv(fmt.Appendf(nil, "PXR_SUB_ACK id=%s mask=3 epoch=%016x", b.s.subscriptionID, 5))
	if b.s.subscribed {
		t.Fatal("accepted a mask beyond the request")
	}
}

func TestSessionLegacy(t *testing.T) {
	b := newBridge(t, adapter.Support{Eye: true, Expression: true})
	b.advance(0)

	data := make([]byte, legacyLen)
	put := func(offset int, v float32) { binary.LittleEndian.PutUint32(data[offset:], math.Float32bits(v)) }
	put(8+int(jawOpen)*4, 0.5)
	put(296, 1)
	put(300, 1)
	b.recv(data)
	if b.s.protocol != protoLegacy {
		t.Fatalf("protocol = %v", b.s.protocol)
	}
	if got := b.data().Shapes[tracking.JawOpen].Weight; got != 0.5 {
		t.Errorf("JawOpen = %v", got)
	}

	// The legacy daemon must never be sent PXR_SUB.
	b.takeSent()
	b.recv([]byte(modeNormal))
	if got := b.takeSent(); len(got) != 0 {
		t.Fatalf("sent %q to a legacy daemon", got)
	}
}

func TestIndependentEyes(t *testing.T) {
	b := newBridge(t, adapter.Support{Eye: true, Expression: true})
	b.subscribe(modeDual, 3, 5)

	var v values
	v[eyeBlinkL], v[eyeBlinkR] = 0.2, 0.4
	v[eyeSquintL], v[eyeSquintR] = 0.3, 0.6
	v[browInnerUp], v[jawOpen] = 0.1, 0.5
	all := uint32(groupLeft | groupRight | groupMouth)
	b.recv(xPacket(3, 2, 5, 10, &v, extension{version: 2, rightInnerUp: 0.7, leftState: 1, rightState: 1, updated: all, mouthTS: 10, rightTS: 10}))

	data := b.data()
	for name, got := range map[string][2]float32{
		"left openness":    {data.Eye.Left.Openness, 0.8},
		"right openness":   {data.Eye.Right.Openness, 0.6},
		"EyeSquintRight":   {data.Shapes[tracking.EyeSquintRight].Weight, 0.6},
		"BrowInnerUpLeft":  {data.Shapes[tracking.BrowInnerUpLeft].Weight, 0.1},
		"BrowInnerUpRight": {data.Shapes[tracking.BrowInnerUpRight].Weight, 0.7},
		"JawOpen":          {data.Shapes[tracking.JawOpen].Weight, 0.5},
	} {
		if got[0] != got[1] {
			t.Errorf("%s = %v, want %v", name, got[0], got[1])
		}
	}

	// The right eye becomes unusable and holds its own values; the left eye
	// and the mouth go on. The mouth clock did not advance, so the jaw stays.
	v[eyeBlinkL], v[eyeBlinkR], v[eyeSquintR], v[jawOpen] = 0.9, 0.9, 0.9, 0.9
	b.recv(xPacket(3, 2, 5, 11, &v, extension{version: 2, rightInnerUp: 0.9, leftState: 1, rightState: 0, updated: all, mouthTS: 10, rightTS: 11}))

	data = b.data()
	for name, got := range map[string][2]float32{
		"left openness":    {data.Eye.Left.Openness, float32(1) - 0.9},
		"right openness":   {data.Eye.Right.Openness, 0.6},
		"EyeSquintRight":   {data.Shapes[tracking.EyeSquintRight].Weight, 0.6},
		"BrowInnerUpRight": {data.Shapes[tracking.BrowInnerUpRight].Weight, 0.7},
		"JawOpen":          {data.Shapes[tracking.JawOpen].Weight, 0.5},
	} {
		if got[0] != got[1] {
			t.Errorf("after right eye loss: %s = %v, want %v", name, got[0], got[1])
		}
	}
}

// The module must start without a Bridge and stop promptly.
func TestInitializeAndTeardown(t *testing.T) {
	m := New()
	granted, err := m.Initialize(context.Background(), zap.NewNop(), adapter.Support{Eye: true, Expression: true})
	if err != nil {
		t.Skipf("port %d is not available: %v", port, err)
	}
	if !granted.Eye || !granted.Expression {
		t.Fatalf("granted = %+v", granted)
	}
	data := tracking.NewTrackingData()
	if err := m.Update(context.Background(), data); err != nil {
		t.Fatal(err)
	}
	if data.Eye.Left.Openness != 1 {
		t.Errorf("openness = %v before any data", data.Eye.Left.Openness)
	}
	start := time.Now()
	if err := m.Teardown(); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Teardown took %s", elapsed)
	}
}
