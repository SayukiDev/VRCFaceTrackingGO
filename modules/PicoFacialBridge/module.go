// Command PicoFacialBridge is the tracking module program for
// PicoFacialBridge (https://github.com/WolalaQAQ/PicoFacialBridge), which
// streams the face and eye tracking of a PICO 4 Pro / Enterprise over UDP.
// It follows the Bridge support of UnifiedPicoModule
// (https://github.com/WolalaQAQ/UnifiedPicoModule) and also accepts the
// older PicoFacialDataDaemon format.
package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"

	"go.uber.org/zap"
	"golang.org/x/net/ipv4"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// files holds metadata.json and the icons it names.
//
//go:embed metadata.json picofacialbridge.png
var files embed.FS

var metadata = adapter.MustLoadMetadata(files, "metadata.json")

const (
	// settingIP is the setting (see metadata.json) holding the headset's
	// IP address. When set, discovery goes to that address only instead
	// of to the multicast group.
	settingIP = "ip"

	// pollInterval bounds how long the receive goroutine waits for a
	// datagram before it runs the session timers again.
	pollInterval = 100 * time.Millisecond

	// maxDatagram is larger than every supported datagram.
	maxDatagram = 2048
)

var multicastGroup = netip.AddrPortFrom(netip.AddrFrom4([4]byte{239, 255, 255, 250}), port)

// virtualInterfaces are name fragments of interfaces that cannot lead to a
// headset.
var virtualInterfaces = []string{
	"virtual", "vpn", "tunnel", "wireguard", "zerotier", "tailscale", "tap-",
	"hyper-v", "vmware", "virtualbox", "docker", "veth", "virbr",
}

// Module receives PICO face and eye tracking from PicoFacialBridge.
type Module struct {
	logger *zap.Logger

	// ip is the headset's IP address from the settings; empty means
	// discovery by multicast.
	ip string

	conn    *net.UDPConn
	pconn   *ipv4.PacketConn
	session *session
	out     *output
	stop    chan struct{}
	done    chan struct{}
}

var (
	_ adapter.Module       = (*Module)(nil)
	_ adapter.Configurable = (*Module)(nil)
)

// New returns an uninitialised PicoFacialBridge module.
func New() *Module { return &Module{} }

func (m *Module) ID() string { return "PicoFacialBridge" }

func (m *Module) Metadata() adapter.Metadata { return metadata }

// Configure takes the headset's IP address from the settings.
func (m *Module) Configure(values adapter.SettingValues) {
	m.ip = strings.TrimSpace(values.String(settingIP))
}

func (m *Module) Supported() adapter.Support {
	return adapter.Support{Eye: true, Expression: true}
}

// Initialize binds the UDP port and starts looking for the Bridge in the
// background. The headset and the host can start in any order, so it does
// not wait for the Bridge to answer.
func (m *Module) Initialize(_ context.Context, logger *zap.Logger, avail adapter.Support) (adapter.Support, error) {
	m.logger = logger.Named("PicoFacialBridge")

	mask := 0
	if avail.Eye {
		mask |= maskEye
	}
	if avail.Expression {
		mask |= maskFace
	}
	if mask == 0 {
		return adapter.Support{}, errors.New("PicoFacialBridge: no tracking was requested")
	}

	var requiredIP netip.Addr
	if m.ip != "" {
		addr, err := netip.ParseAddr(m.ip)
		if err != nil || !isUnicast(addr) {
			return adapter.Support{}, fmt.Errorf("PicoFacialBridge: the headset IP address setting must be an IPv4 address, got %q", m.ip)
		}
		requiredIP = addr
	}

	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: port})
	if err != nil {
		return adapter.Support{}, fmt.Errorf("PicoFacialBridge: listen on port %d: %w", port, err)
	}
	m.conn = conn
	m.pconn = ipv4.NewPacketConn(conn)
	if err := m.pconn.SetMulticastTTL(1); err != nil {
		m.logger.Warn("Could not limit discovery to the local network", zap.Error(err))
	}

	granted := adapter.Support{Eye: avail.Eye, Expression: avail.Expression}
	m.out = newOutput(granted)
	m.session = newSession(m.logger, m.out, mask, requiredIP)
	m.session.send = m.send
	m.session.discover = m.discover
	m.stop = make(chan struct{})
	m.done = make(chan struct{})
	go m.run()

	if requiredIP.IsValid() {
		m.logger.Info("Looking for the Bridge", zap.Stringer("ip", requiredIP), zap.Int("port", port))
	} else {
		m.logger.Info("Looking for the Bridge on the local network", zap.Int("port", port))
	}
	return granted, nil
}

// run drives the session until Teardown: it applies every datagram to the
// latest values, so no backlog builds up however fast the headset sends.
func (m *Module) run() {
	defer close(m.done)
	buf := make([]byte, maxDatagram)
	for {
		select {
		case <-m.stop:
			m.session.stop()
			return
		default:
		}
		m.session.tick(time.Now())

		_ = m.conn.SetReadDeadline(time.Now().Add(pollInterval))
		n, from, err := m.conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			var netErr net.Error
			switch {
			case errors.Is(err, net.ErrClosed):
				return
			case errors.As(err, &netErr) && netErr.Timeout():
			default:
				// Windows reports the ICMP error of an earlier send here;
				// a missing Bridge is not fatal.
				m.session.warn(time.Now(), "receive", "Receive failed: "+err.Error())
			}
			continue
		}
		m.session.receive(netip.AddrPortFrom(from.Addr().Unmap(), from.Port()), buf[:n], time.Now())
	}
}

func (m *Module) send(data []byte, to netip.AddrPort) bool {
	n, err := m.conn.WriteToUDPAddrPort(data, to)
	if err != nil {
		m.session.warn(time.Now(), "send", fmt.Sprintf("Send to %s failed: %v", to, err))
		return false
	}
	return n == len(data)
}

// discover sends the discovery message: to the configured address, or to
// the multicast group on every usable interface.
func (m *Module) discover() (networks []netip.Prefix, sent bool) {
	if m.session.requiredIP.IsValid() {
		return nil, m.send(msgDiscover, netip.AddrPortFrom(m.session.requiredIP, port))
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		m.session.warn(time.Now(), "interfaces", "Could not list network interfaces: "+err.Error())
		return nil, false
	}
	for i := range interfaces {
		prefixes := discoveryNetworks(&interfaces[i])
		if len(prefixes) == 0 {
			continue
		}
		if err := m.pconn.SetMulticastInterface(&interfaces[i]); err != nil {
			m.session.warn(time.Now(), "interface", fmt.Sprintf("Could not use interface %s for discovery: %v", interfaces[i].Name, err))
			continue
		}
		if m.send(msgDiscover, multicastGroup) {
			sent = true
		}
		networks = append(networks, prefixes...)
	}
	return networks, sent
}

// discoveryNetworks returns the IPv4 networks of an interface that may lead
// to a headset, or nil for interfaces that are down, loopback or virtual.
func discoveryNetworks(ifi *net.Interface) []netip.Prefix {
	const need = net.FlagUp | net.FlagMulticast
	if ifi.Flags&need != need || ifi.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
		return nil
	}
	name := strings.ToLower(ifi.Name)
	for _, fragment := range virtualInterfaces {
		if strings.Contains(name, fragment) {
			return nil
		}
	}
	addrs, err := ifi.Addrs()
	if err != nil {
		return nil
	}
	var out []netip.Prefix
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}
		ip4 := ipNet.IP.To4()
		if ip4 == nil || ip4.IsLoopback() {
			continue
		}
		bits, _ := ipNet.Mask.Size()
		out = append(out, netip.PrefixFrom(netip.AddrFrom4([4]byte(ip4)), bits))
	}
	return out
}

// Update writes the latest received values into data without waiting.
func (m *Module) Update(_ context.Context, data *tracking.TrackingData) error {
	if m.conn == nil {
		return errors.New("PicoFacialBridge: module not initialised")
	}
	m.out.read(data)
	return nil
}

// Teardown tells the Bridge to stop streaming and closes the port.
func (m *Module) Teardown() error {
	if m.conn == nil {
		return nil
	}
	close(m.stop)
	_ = m.conn.SetReadDeadline(time.Now()) // wake the receive goroutine
	<-m.done
	err := m.conn.Close()
	m.conn = nil
	return err
}
