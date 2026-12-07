// Command Babble is the tracking module program for Project Babble
// (https://babble.diy). The Babble app sends one OSC message per mouth
// expression to UDP port 8888. It follows VRCFT-Babble
// (https://github.com/dfgHiatus/VRCFT-Babble).
package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"net"
	"sync"

	"github.com/hypebeast/go-osc/osc"
	"go.uber.org/zap"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// files holds metadata.json and the icons it names.
//
//go:embed metadata.json babble.png
var files embed.FS

var metadata = adapter.MustLoadMetadata(files, "metadata.json")

const (
	// settingHost and settingPort are the settings (see metadata.json)
	// holding the address to listen on. They replace BabbleConfig.json of
	// the upstream module.
	settingHost = "host"
	settingPort = "port"

	maxDatagram = 4096
)

// Module receives the Babble app's OSC output.
type Module struct {
	logger *zap.Logger

	// host and port are the address to listen on, from the settings.
	host string
	port int

	conn *net.UDPConn
	done chan struct{}

	mu     sync.Mutex
	shapes [tracking.ExpressionCount]float32
}

var (
	_ adapter.Module       = (*Module)(nil)
	_ adapter.Configurable = (*Module)(nil)
)

// New returns an uninitialised Babble module with the default settings.
func New() *Module {
	m := &Module{}
	m.Configure(adapter.ResolveSettings(metadata.Settings, nil))
	return m
}

func (m *Module) ID() string { return "Babble" }

func (m *Module) Metadata() adapter.Metadata { return metadata }

func (m *Module) Supported() adapter.Support { return adapter.Support{Expression: true} }

// Configure takes the address to listen on from the settings.
func (m *Module) Configure(values adapter.SettingValues) {
	m.host = values.String(settingHost)
	m.port = values.Int(settingPort)
}

// listenAddr returns the configured address to listen on.
func (m *Module) listenAddr() (*net.UDPAddr, error) {
	ip := net.ParseIP(m.host)
	if ip == nil || ip.To4() == nil {
		return nil, fmt.Errorf("the host setting must be an IPv4 address, got %q", m.host)
	}
	if m.port < 1 || m.port > 65535 {
		return nil, fmt.Errorf("the port setting must be a port number, got %d", m.port)
	}
	return &net.UDPAddr{IP: ip, Port: m.port}, nil
}

// Initialize binds the OSC port and starts receiving in the background.
// The Babble app and the host can start in any order, so it does not wait
// for data.
func (m *Module) Initialize(_ context.Context, logger *zap.Logger, avail adapter.Support) (adapter.Support, error) {
	m.logger = logger.Named("Babble")
	if !avail.Expression {
		m.logger.Info("Expression tracking is not needed, staying idle")
		return adapter.Support{}, nil
	}

	addr, err := m.listenAddr()
	if err != nil {
		return adapter.Support{}, fmt.Errorf("Babble: %w", err)
	}
	conn, err := net.ListenUDP("udp4", addr)
	if err != nil {
		return adapter.Support{}, fmt.Errorf("Babble: listen on %s: %w", addr, err)
	}
	m.conn = conn
	m.done = make(chan struct{})
	go m.receive()
	m.logger.Info("Listening for Babble OSC", zap.Stringer("address", addr))
	return adapter.Support{Expression: true}, nil
}

// receive stores every OSC packet until the connection is closed.
func (m *Module) receive() {
	defer close(m.done)
	buf := make([]byte, maxDatagram)
	for {
		n, err := m.conn.Read(buf)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			m.logger.Warn("Receive failed", zap.Error(err))
			continue
		}
		packet, err := osc.ParsePacket(string(buf[:n]))
		if err != nil {
			m.logger.Debug("Ignoring malformed OSC packet", zap.Error(err))
			continue
		}
		m.mu.Lock()
		m.apply(packet)
		m.mu.Unlock()
	}
}

// apply stores the value of every known message in packet, recursing into
// bundles. Callers hold m.mu.
func (m *Module) apply(packet osc.Packet) {
	switch p := packet.(type) {
	case *osc.Bundle:
		for _, msg := range p.Messages {
			m.apply(msg)
		}
		for _, b := range p.Bundles {
			m.apply(b)
		}
	case *osc.Message:
		shapes, ok := mapping[p.Address]
		if !ok || len(p.Arguments) == 0 {
			return
		}
		// Upstream only accepts float arguments.
		v, ok := p.Arguments[0].(float32)
		if !ok {
			return
		}
		for _, u := range shapes {
			m.shapes[u] = v
		}
	}
}

// Update writes the latest received values of the mapped shapes into data.
func (m *Module) Update(_ context.Context, data *tracking.TrackingData) error {
	m.mu.Lock()
	shapes := m.shapes
	m.mu.Unlock()
	for _, us := range mapping {
		for _, u := range us {
			data.Shapes[u].Weight = shapes[u]
		}
	}
	return nil
}

func (m *Module) Teardown() error {
	if m.conn == nil {
		return nil
	}
	err := m.conn.Close()
	<-m.done
	m.conn = nil
	return err
}
