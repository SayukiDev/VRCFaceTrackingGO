// Command ViveStreaming is the tracking module program for VIVE Focus
// Vision, VIVE XR Elite and VIVE Focus 3 streamed through VIVE Hub or VIVE
// Business Streaming. It talks to the streaming server through HTC's
// VS_PC_SDK, following ViveStreamingFaceTrackingModule
// (https://github.com/ViveSoftware/ViveStreamingFaceTrackingModule).
package main

import (
	"context"
	"embed"
	"fmt"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// files holds metadata.json and the icons it names.
//
//go:embed metadata.json vbs_xre.png
var files embed.FS

var metadata = adapter.MustLoadMetadata(files, "metadata.json")

// Status codes the SDK reports through its status callback.
const (
	statusHMDName       = "2004"
	statusServerVersion = "2007"
	statusServerState   = "2105"
	statusEyeData       = "5001"
	statusLipData       = "5002"
	statusEyeDataOld    = "2498"
	statusLipDataOld    = "2499"

	// serverStreaming and serverStandby are VS_SERVER_STATE values. The
	// others are 1 (no frame from SteamVR), 3 (driver not found) and 4
	// (SteamVR not running), which upstream ignores.
	serverStreaming = "0"
	serverStandby   = "2"
)

const (
	// maxRetries bounds how often face tracking is started again while
	// neither tracker delivers data.
	maxRetries = 5
	// startTimeout is how long one start waits for both trackers.
	startTimeout = 3 * time.Second
	startPoll    = 100 * time.Millisecond
)

// sdk is the part of VS_PC_SDK the module uses.
type sdk interface {
	// Init loads the SDK, registers the callbacks and connects to the
	// streaming server. It returns the SDK version.
	Init(cb callbacks) (version int, err error)
	StartFaceTracking()
	StopFaceTracking()
	Release()
}

// callbacks receive the SDK's events, on threads of the SDK.
type callbacks struct {
	status func(status, value string)
	log    func(msg string)
}

// newSDK is replaced in tests.
var newSDK = loadSDK

// Module receives VIVE Streaming eye and lip data.
type Module struct {
	logger   *zap.Logger
	granted  adapter.Support
	sdk      sdk
	throttle throttle

	mu        sync.Mutex
	eyeData   string
	lipData   string
	newEye    bool
	newLip    bool
	hasClient bool
	eyeInited bool
	lipInited bool
	retries   int
	starting  bool // a start goroutine runs

	stop chan struct{}
	wg   sync.WaitGroup
}

var _ adapter.Module = (*Module)(nil)

// New returns an uninitialised VIVE Streaming module.
func New() *Module { return &Module{} }

func (m *Module) ID() string { return "ViveStreaming" }

func (m *Module) Metadata() adapter.Metadata { return metadata }

func (m *Module) Supported() adapter.Support {
	return adapter.Support{Eye: true, Expression: true}
}

// Initialize loads the SDK and connects to the streaming server. Face
// tracking starts from Update once a headset streams.
func (m *Module) Initialize(_ context.Context, logger *zap.Logger, avail adapter.Support) (adapter.Support, error) {
	m.logger = logger.Named("ViveStreaming")
	m.granted = avail
	if !avail.Eye && !avail.Expression {
		m.logger.Info("Neither eye nor expression tracking is needed, staying idle")
		return avail, nil
	}

	s, err := newSDK()
	if err != nil {
		return adapter.Support{}, fmt.Errorf("ViveStreaming: %w", err)
	}
	version, err := s.Init(callbacks{status: m.onStatus, log: m.onLog})
	if err != nil {
		return adapter.Support{}, fmt.Errorf("ViveStreaming: %w", err)
	}
	m.sdk = s
	m.stop = make(chan struct{})
	m.logger.Info("VIVE Streaming SDK initialised, waiting for the server", zap.Int("sdkVersion", version))
	return avail, nil
}

func (m *Module) onLog(msg string) { m.logger.Info("VS_PC_SDK: " + msg) }

// onStatus stores data and follows the connection state
// (OnVSStatusUpdate).
func (m *Module) onStatus(status, value string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch status {
	case statusEyeData, statusEyeDataOld:
		if value != "" {
			m.eyeData, m.newEye, m.eyeInited = value, true, true
		}
	case statusLipData, statusLipDataOld:
		if value != "" {
			m.lipData, m.newLip, m.lipInited = value, true, true
		}
	case statusServerVersion:
		m.logger.Info("VIVE Streaming server connected", zap.String("version", value))
	case statusHMDName:
		if value != "" {
			m.logger.Info("Headset", zap.String("name", value))
		}
	case statusServerState:
		switch {
		case value == serverStreaming && !m.hasClient:
			m.hasClient = true
			m.logger.Info("Headset connected")
		case value == serverStandby && m.hasClient:
			m.hasClient = false
			m.logger.Info("Headset disconnected")
		}
	}
}

// Update starts face tracking while a headset streams, writes the data
// received since the last call and stops face tracking when the headset
// disconnects.
func (m *Module) Update(_ context.Context, data *tracking.TrackingData) error {
	if m.sdk == nil {
		return nil
	}
	m.mu.Lock()
	connected := m.hasClient
	if connected {
		m.startLocked()
	}
	eye, newEye := m.eyeData, m.newEye
	lip, newLip := m.lipData, m.newLip
	m.newEye, m.newLip = false, false
	m.mu.Unlock()

	if newEye && m.granted.Eye {
		v := split(eye)
		updateEyeGaze(&data.Eye, v)
		switch len(v) {
		case eyeFullLength:
			m.throttle.info(m.logger, "Current tracking: eye gaze, eye expression, pupils")
			updateEyeExpression(data, v)
		case eyeNoExprLength:
			m.throttle.info(m.logger, "Current tracking: eye gaze, pupils")
		case eyeNoPupilLength:
			m.throttle.info(m.logger, "Current tracking: eye gaze")
		}
	}
	if newLip && m.granted.Expression {
		updateLipExpression(data, split(lip))
		m.throttle.info(m.logger, "Current tracking: lip expression")
	}

	if !connected {
		m.stopFaceTracking()
	}
	return nil
}

// startLocked starts face tracking in the background when neither tracker
// delivers data (StartFaceTracking). Callers hold m.mu.
func (m *Module) startLocked() {
	if m.retries > maxRetries || m.eyeInited || m.lipInited || m.starting {
		return
	}
	m.starting = true
	m.retries++
	m.wg.Add(1)
	go m.start(m.retries)
}

// start asks the server for face tracking and waits for both trackers
// (InitFaceTracker).
func (m *Module) start(attempt int) {
	defer m.wg.Done()
	defer func() {
		m.mu.Lock()
		m.starting = false
		m.mu.Unlock()
	}()

	m.logger.Info("Starting face tracking")
	m.sdk.StartFaceTracking()

	inited := func() (eye, lip bool) {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.eyeInited, m.lipInited
	}
	ticker := time.NewTicker(startPoll)
	defer ticker.Stop()
	timeout := time.After(startTimeout)
wait:
	for {
		if eye, lip := inited(); eye && lip {
			break
		}
		select {
		case <-m.stop:
			return
		case <-timeout:
			break wait
		case <-ticker.C:
		}
	}

	eye, lip := inited()
	switch {
	case eye || lip:
		m.logger.Info("Face tracking started", zap.Bool("eye", eye), zap.Bool("lip", lip))
	case attempt < maxRetries:
		m.logger.Info("Face tracking failed to start, retrying", zap.Int("attempt", attempt))
	default:
		m.logger.Warn("Face tracking failed to start, giving up; reload the module to try again", zap.Int("attempts", attempt))
	}
}

// stopFaceTracking stops face tracking if a tracker ran and allows new
// starts (StopFaceTracking).
func (m *Module) stopFaceTracking() {
	m.mu.Lock()
	running := m.eyeInited || m.lipInited
	m.resetLocked()
	m.mu.Unlock()
	if running {
		m.sdk.StopFaceTracking()
		m.logger.Info("Face tracking stopped")
	}
}

func (m *Module) resetLocked() {
	m.eyeInited, m.newEye, m.eyeData = false, false, ""
	m.lipInited, m.newLip, m.lipData = false, false, ""
	m.retries = 0
}

func (m *Module) Teardown() error {
	if m.sdk == nil {
		return nil
	}
	close(m.stop)
	m.wg.Wait()
	m.sdk.StopFaceTracking()
	m.sdk.Release()
	m.mu.Lock()
	m.resetLocked()
	m.hasClient = false
	m.mu.Unlock()
	m.sdk = nil
	return nil
}

// throttle logs each message at most once a minute (LogThrottler).
type throttle struct {
	mu   sync.Mutex
	last map[string]time.Time
}

const throttlePeriod = time.Minute

func (t *throttle) info(logger *zap.Logger, msg string) {
	t.mu.Lock()
	now := time.Now()
	if last, ok := t.last[msg]; ok && now.Sub(last) < throttlePeriod {
		t.mu.Unlock()
		return
	}
	if t.last == nil {
		t.last = map[string]time.Time{}
	}
	t.last[msg] = now
	t.mu.Unlock()
	logger.Info(msg)
}
