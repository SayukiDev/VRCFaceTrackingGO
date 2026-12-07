package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/netip"
	"time"

	"go.uber.org/zap"
)

const (
	// port is used on both the headset and the PC.
	port = 9030

	// reconnectInterval is how often discovery is sent while no Bridge is
	// locked; a reply is only accepted within this time of a discovery.
	reconnectInterval = 2 * time.Second
	// controlTimeout is how long a locked Bridge may be completely silent
	// before it is given up and discovery restarts.
	controlTimeout = 30 * time.Second
	// modeTimeout is how long capabilities stay valid without a new
	// PXR_MODE; the Bridge announces every 10 seconds.
	modeTimeout = 20 * time.Second
	// subscribeInterval is the retry interval of PXR_SUB.
	subscribeInterval = time.Second
	// missingAfter is how long data may pause before it is reported.
	missingAfter = 250 * time.Millisecond
	// warnInterval limits how often the same warning is logged.
	warnInterval = 5 * time.Second
)

// session is the single-client session with a Bridge: discovery, locking
// onto the peer that answers, channel subscription, heartbeats and the
// filtering of tracking datagrams. It is driven by one goroutine through
// tick and receive.
type session struct {
	logger *zap.Logger
	out    *output
	// send writes a datagram and reports whether it was sent.
	send func(data []byte, to netip.AddrPort) bool
	// discover sends the discovery message. It returns the local networks
	// it went out on, one of which a reply must come from, and whether
	// anything was sent.
	discover func() (networks []netip.Prefix, sent bool)

	// requiredIP, when valid, is the only Bridge address accepted.
	requiredIP netip.Addr
	// requestedMask is the channels the host granted (maskEye, maskFace).
	requestedMask int

	networks []netip.Prefix
	peer     netip.AddrPort

	nextDiscovery, lastDiscovery  time.Time
	lastActivity, lastData        time.Time
	lastMode, nextSubscription    time.Time
	subscriptionID                string
	splitPeer, subscribed         bool
	streamEpoch                   uint64
	effectiveMask                 int
	protocol                      protocol
	caps                          capabilities
	connected                     bool
	grouped                       bool
	eyeTS, faceTS, rightTS, mouth uint64

	warned map[string]time.Time
}

func newSession(logger *zap.Logger, out *output, requestedMask int, requiredIP netip.Addr) *session {
	return &session{logger: logger, out: out, requestedMask: requestedMask, requiredIP: requiredIP, warned: make(map[string]time.Time)}
}

// warn logs msg at most once per warnInterval for each key.
func (s *session) warn(now time.Time, key, msg string) {
	if last, ok := s.warned[key]; ok && now.Sub(last) < warnInterval {
		return
	}
	s.warned[key] = now
	s.logger.Warn(msg)
}

// reset drops everything cached from the stream. A timeout keeps the output
// at its last values; any other reason returns it to neutral.
func (s *session) reset(proto protocol, caps capabilities, connected bool, reason string, timeout bool) {
	s.eyeTS, s.faceTS, s.rightTS, s.mouth = 0, 0, 0, 0
	s.protocol, s.caps, s.connected = proto, caps, connected
	s.grouped = timeout && s.grouped
	if !timeout {
		s.out.reset()
	}
	s.logger.Info(reason, zap.Stringer("protocol", proto))
}

// release forgets the locked peer and restarts discovery at once.
func (s *session) release(now time.Time, reason string, timeout bool) {
	s.peer = netip.AddrPort{}
	s.clearSubscription()
	s.lastData, s.lastMode = time.Time{}, time.Time{}
	s.reset(protoNone, capabilities{}, false, reason, timeout)
	s.nextDiscovery = now
}

// tick runs the timers: discovery while unlocked, otherwise subscription
// retries and timeouts.
func (s *session) tick(now time.Time) {
	if s.peer.IsValid() {
		if now.Sub(s.lastActivity) < controlTimeout {
			if s.splitPeer && !s.subscribed && !now.Before(s.nextSubscription) {
				s.sendSubscription(now)
			}
			if s.caps.modeKnown && now.Sub(s.lastMode) >= modeTimeout {
				s.reset(s.protocol, capabilities{}, s.connected, "Mode announcement expired; capabilities downgraded", true)
			}
			if s.connected && now.Sub(s.lastData) > missingAfter {
				s.connected = false
				s.logger.Debug("Bridge is alive but sends no tracking data", zap.Bool("paused", s.subscribed && s.effectiveMask == 0))
			}
			return
		}
		// A paused or briefly missing Bridge is not told to stop.
		s.release(now, "Bridge timed out; searching again", true)
	}
	if now.Before(s.nextDiscovery) {
		return
	}
	networks, sent := s.discover()
	s.networks = networks
	if sent {
		s.lastDiscovery = now
	}
	if !s.requiredIP.IsValid() && len(networks) == 0 {
		s.warn(now, "discovery", "No usable network interface for discovery; enter the headset's IP address in the settings of this module")
	}
	s.nextDiscovery = now.Add(reconnectInterval)
}

// receive handles one datagram.
func (s *session) receive(from netip.AddrPort, data []byte, now time.Time) {
	if !s.allowed(from) {
		s.warn(now, "peer", "Ignoring a datagram that is not from the Bridge")
		return
	}
	if !s.peer.IsValid() && (s.lastDiscovery.IsZero() || now.Sub(s.lastDiscovery) > reconnectInterval) {
		s.warn(now, "unsolicited", "Ignoring a datagram outside the discovery response window")
		return
	}

	switch {
	case isPing(data):
		s.lockPeer(from, now, capabilities{})
		if s.send(msgPolo, from) {
			s.lastActivity = now
		}
	case isMode(data):
		s.receiveMode(from, data, now)
	case isSubAck(data):
		s.receiveSubAck(data, now)
	default:
		s.receiveTracking(from, data, now)
	}
}

func (s *session) receiveMode(from netip.AddrPort, data []byte, now time.Time) {
	caps, ok := parseMode(data)
	if !ok {
		s.warn(now, "mode", "Ignoring a malformed PXR_MODE")
		if s.peer.IsValid() && s.caps.modeKnown {
			s.reset(s.protocol, capabilities{}, s.connected, "Unknown mode; capabilities downgraded", false)
		}
		return
	}
	// The legacy format has no capability guarantee.
	if s.protocol == protoLegacy {
		caps = capabilities{}
	}
	changed := caps != s.caps
	s.lockPeer(from, now, caps)
	if caps != s.caps {
		s.reset(s.protocol, caps, s.connected, "Bridge mode changed", false)
	}
	if changed {
		s.logger.Info("Bridge mode", zap.Bool("enhanced", caps.enhanced), zap.Bool("independentPerEye", caps.independentPerEye), zap.String("plugin", caps.plugin))
	}
	s.lastActivity, s.lastMode = now, now
	// Only a BridgeSplit sender announces its mode. The legacy daemon must
	// never get PXR_SUB: it takes any reply but POLO as a failed heartbeat.
	if s.protocol == protoLegacy {
		return
	}
	if !s.splitPeer {
		s.logger.Info("Subscribing to the Bridge", zap.Int("mask", s.requestedMask))
	}
	s.splitPeer = true
	// Repeating the request on every announcement recovers a lost
	// request or acknowledgement.
	if !now.Before(s.nextSubscription) {
		s.sendSubscription(now)
	}
}

func (s *session) receiveSubAck(data []byte, now time.Time) {
	id, mask, epoch, ok := parseSubAck(data)
	if !s.peer.IsValid() || !s.splitPeer || !ok || id != s.subscriptionID || mask&^s.requestedMask != 0 {
		s.warn(now, "subscription", "Ignoring a malformed, stale or unsolicited subscription acknowledgement")
		return
	}
	if s.subscribed && epoch < s.streamEpoch {
		s.warn(now, "subscription", "Ignoring a subscription acknowledgement with an older epoch")
		// A rebooted headset restarts its epoch. Never adopt an old epoch;
		// if data has stopped, discover again with a fresh id.
		if s.lastData.IsZero() || now.Sub(s.lastData) > time.Second {
			s.release(now, "Epoch went back without fresh data; searching again", false)
		}
		return
	}
	if !s.subscribed || epoch != s.streamEpoch || mask != s.effectiveMask {
		if s.subscribed && epoch == s.streamEpoch {
			s.warn(now, "subscription", "Ignoring a channel mask change without a new epoch")
			return
		}
		s.subscribed, s.streamEpoch, s.effectiveMask = true, epoch, mask
		s.lastData = time.Time{}
		s.reset(protoSplit, s.caps, false, fmt.Sprintf("Subscription acknowledged: requested=%d effective=%d epoch=%016x", s.requestedMask, mask, epoch), false)
	}
	s.lastActivity = now
}

func (s *session) receiveTracking(from netip.AddrPort, data []byte, now time.Time) {
	p, ok := decodePacket(data)
	if !ok {
		s.warn(now, "format", "Ignoring a datagram of unknown format")
		return
	}
	if p.protocol == protoSplit && (!s.subscribed || p.epoch != s.streamEpoch || p.mask != s.effectiveMask) {
		// A packet of an older epoch must not revive a disabled channel.
		s.warn(now, "epoch", "Ignoring tracking data that does not match the acknowledged subscription")
		if s.splitPeer && !now.Before(s.nextSubscription) {
			s.sendSubscription(now)
		}
		return
	}
	if s.protocol != protoNone && p.protocol != s.protocol {
		s.warn(now, "protocol", "Ignoring tracking data of another protocol until the next session")
		return
	}
	if !s.peer.IsValid() && !p.usable() {
		s.warn(now, "invalid", "Ignoring tracking data without any valid field during discovery")
		return
	}
	s.lockPeer(from, now, capabilities{})
	if s.protocol == protoNone {
		caps := s.caps
		if p.protocol == protoLegacy {
			caps = capabilities{}
		}
		s.reset(p.protocol, caps, true, "Receiving tracking data", false)
	}
	if s.commit(p, now) {
		s.lastActivity, s.lastData = now, now
	}
}

// commit applies a packet to the output unless its source clock went back.
func (s *session) commit(p *packet, now time.Time) bool {
	if f := p.face; f != nil {
		grouped := f.indep != nil && f.indep.version == 2
		if grouped != s.grouped {
			s.reset(s.protocol, s.caps, s.connected, "Expression clock mode changed", false)
		}
		if grouped {
			return s.commitGrouped(f, now)
		}
	}
	eye, face := p.eye, p.face
	if eye != nil && !advance(eye.timestamp, &s.eyeTS) {
		eye = nil
	}
	if face != nil && !advance(face.timestamp, &s.faceTS) {
		face = nil
	}
	if eye == nil && face == nil {
		s.warn(now, "timestamp", "Ignoring tracking data with a duplicate or older timestamp")
		return false
	}
	// A new sample is applied even when all its fields are invalid, so that
	// the output does not keep showing the previous good one.
	if eye != nil {
		s.out.applyEye(eye)
	}
	if face != nil {
		s.out.applyFace(face)
	}
	s.connected = true
	return true
}

// commitGrouped applies an X v2 packet, whose left eye, right eye and mouth
// each have their own clock. A group with an older timestamp is skipped
// without affecting the others.
func (s *session) commitGrouped(f *rawFace, now time.Time) bool {
	s.grouped = true
	updated := f.indep.updated
	if updated == 0 {
		return true
	}
	accepted := false
	if updated&groupLeft != 0 && advance(f.timestamp, &s.faceTS) {
		s.out.applyEyeGroup(f.eyeObservation(true), true)
		accepted = true
	}
	if updated&groupRight != 0 && advance(f.indep.rightTS, &s.rightTS) {
		s.out.applyEyeGroup(f.eyeObservation(false), false)
		accepted = true
	}
	if updated&groupMouth != 0 && advance(f.indep.mouthTS, &s.mouth) {
		s.out.applyMouthGroup(f.mouthObservation())
		accepted = true
	}
	if !accepted {
		s.warn(now, "timestamp", "Ignoring tracking data with a duplicate or older timestamp")
		return false
	}
	s.connected = true
	return true
}

// advance accepts a timestamp newer than the previous one. Samples without
// a source clock (0) are ordered by arrival and always accepted.
func advance(timestamp uint64, previous *uint64) bool {
	if timestamp == 0 {
		return true
	}
	if timestamp <= *previous {
		return false
	}
	*previous = timestamp
	return true
}

func (s *session) lockPeer(from netip.AddrPort, now time.Time, caps capabilities) {
	if s.peer.IsValid() {
		return
	}
	s.clearSubscription()
	s.peer = from
	s.lastActivity = now
	s.lastData, s.lastMode = time.Time{}, time.Time{}
	if caps.modeKnown {
		s.lastMode = now
	}
	s.reset(protoNone, caps, false, "Bridge found at "+from.Addr().String(), false)
}

func (s *session) clearSubscription() {
	var id [8]byte
	_, _ = rand.Read(id[:])
	s.subscriptionID = hex.EncodeToString(id[:])
	s.splitPeer, s.subscribed = false, false
	s.streamEpoch, s.effectiveMask = 0, 0
	s.nextSubscription = time.Time{}
}

func (s *session) sendSubscription(now time.Time) {
	if !s.peer.IsValid() {
		return
	}
	s.send(subscribeMessage(s.subscriptionID, s.requestedMask), s.peer)
	s.nextSubscription = now.Add(subscribeInterval)
}

// allowed reports whether a datagram may come from this sender. Before a
// peer is locked, it must be on a network discovery went out on.
func (s *session) allowed(from netip.AddrPort) bool {
	addr := from.Addr()
	if from.Port() != port || !isUnicast(addr) {
		return false
	}
	if s.requiredIP.IsValid() && s.requiredIP != addr {
		return false
	}
	if s.peer.IsValid() {
		return s.peer == from
	}
	if s.requiredIP.IsValid() {
		return true
	}
	for _, network := range s.networks {
		// The local address itself is never a Bridge.
		if network.Bits() > 0 && network.Contains(addr) && network.Addr() != addr {
			return true
		}
	}
	return false
}

func isUnicast(addr netip.Addr) bool {
	if !addr.Is4() {
		return false
	}
	first := addr.As4()[0]
	return first > 0 && first < 224
}

// stop ends the session of the locked Bridge.
func (s *session) stop() {
	if !s.peer.IsValid() {
		return
	}
	s.send(msgStop, s.peer)
	s.peer = netip.AddrPort{}
	s.clearSubscription()
}
