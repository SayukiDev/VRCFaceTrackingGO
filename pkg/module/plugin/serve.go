package plugin

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// Serve runs mod as a module program until the host closes stdin, or
// prints its Description when started with --info. Serving the host
// requires --vfgmod=true. It must be called from main and nothing else may
// write to stdout.
func Serve(mod adapter.Module) {
	m := describe(mod)
	serveMain(Description{Module: &m}, DriverOps{}, func(string) (adapter.Module, error) { return mod, nil })
}

// serveMain parses the command line and prints desc, changes the modules
// of a driver with ops, or serves the module that choose picks for the
// requested source.
func serveMain(desc Description, ops DriverOps, choose func(source string) (adapter.Module, error)) {
	self := desc.Identity()
	info := flag.Bool(InfoFlag, false, "print the module description as JSON and exit")
	host := flag.Bool(HostFlag, false, "serve the VRCFaceTracking host over stdio (set by the host)")
	settings := flag.String(SettingsFlag, "", "setting values of the module as JSON (set by the host)")
	var source, driverSettings, install, remove string
	if desc.IsDriver() {
		flag.StringVar(&source, SourceFlag, "", "ID of the module to serve (set by the host)")
		flag.StringVar(&driverSettings, DriverSettingsFlag, "", "setting values of the driver as JSON (set by the host)")
		flag.StringVar(&install, InstallFlag, "", "add the module at this path to the driver and exit (set by the host)")
		flag.StringVar(&remove, RemoveFlag, "", "remove the module with this ID from the driver and exit (set by the host)")
	}
	flag.Parse()
	if *info {
		if err := json.NewEncoder(os.Stdout).Encode(desc); err != nil {
			os.Exit(1)
		}
		return
	}
	if install != "" || remove != "" {
		if err := desc.Driver.change(ops, install, remove); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if !*host {
		kind := "module"
		if desc.IsDriver() {
			kind = "driver"
		}
		fmt.Fprintf(os.Stderr, "%s is a VRCFaceTracking %s. Install it from the Modules page instead of running it.\n", self.Metadata.Name, kind)
		os.Exit(2)
	}
	mod, err := choose(source)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	stdin, stdout := os.Stdin, os.Stdout
	// Stray prints must not corrupt the protocol stream.
	os.Stdout = os.Stderr

	logger := zap.New(zapcore.NewCore(
		zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()),
		zapcore.Lock(os.Stderr),
		zapcore.DebugLevel,
	))
	defer logger.Sync()
	watchParent(logger)

	if c, ok := mod.(adapter.DriverConfigurable); ok && desc.IsDriver() {
		c.ConfigureDriver(resolveSettings(self.Metadata.Settings, driverSettings, logger))
	}
	if c, ok := mod.(adapter.Configurable); ok {
		c.Configure(resolveSettings(mod.Metadata().Settings, *settings, logger))
	}

	ctx, cancel := context.WithCancel(context.Background())
	s := &server{ctx: ctx, mod: mod, logger: logger, data: tracking.NewTrackingData()}
	if err := s.serve(bufio.NewReader(stdin), stdout); err != nil {
		logger.Error("Protocol error", zap.Error(err))
	}

	// The host is gone (or asked us to stop); release the device.
	cancel()
	if err := s.teardownSafe(); err != nil {
		logger.Warn("Module teardown failed", zap.Error(err))
	}
}

// resolveSettings decodes the setting values the host passed in raw and
// completes them from defs. Without usable values (an older host passes
// none) every setting has its default.
func resolveSettings(defs []adapter.Setting, raw string, logger *zap.Logger) adapter.SettingValues {
	var values map[string]any
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &values); err != nil {
			logger.Warn("Ignoring unreadable settings", zap.Error(err))
		}
	}
	return adapter.ResolveSettings(defs, values)
}

func describe(mod adapter.Module) Module {
	return Module{Identity: Identity{ID: mod.ID(), Metadata: mod.Metadata()}, Supported: mod.Supported()}
}

// server answers the host's requests for one adapter.Module.
type server struct {
	ctx    context.Context
	mod    adapter.Module
	logger *zap.Logger
	data   *tracking.TrackingData

	initialized bool
}

// serve answers requests until r ends.
func (s *server) serve(r *bufio.Reader, w io.Writer) error {
	buf := make([]byte, 0, 1+dataSize)
	for {
		op, err := r.ReadByte()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		buf = buf[:0]
		switch op {
		case opInitialize:
			b, err := r.ReadByte()
			if err != nil {
				return err
			}
			granted, err := s.initialize(decodeSupport(b))
			buf = appendResult(buf, err, func(buf []byte) []byte { return append(buf, encodeSupport(granted)) })
		case opUpdate:
			err := s.update()
			buf = appendResult(buf, err, func(buf []byte) []byte { return appendData(buf, s.data) })
		case opTeardown:
			buf = appendResult(buf, s.teardownSafe(), nil)
		default:
			return fmt.Errorf("unknown request %q", op)
		}
		if _, err := w.Write(buf); err != nil {
			return err
		}
	}
}

// recoverPanic turns a panic in the module into an error for the host, so
// one bad call does not take the whole process down.
func (s *server) recoverPanic(method string, err *error) {
	if r := recover(); r != nil {
		s.logger.Error("Module panicked", zap.String("method", method), zap.Any("panic", r), zap.Stack("stack"))
		*err = fmt.Errorf("module panicked in %s: %v", method, r)
	}
}

func (s *server) initialize(avail adapter.Support) (granted adapter.Support, err error) {
	defer s.recoverPanic("Initialize", &err)
	granted, err = s.mod.Initialize(s.ctx, s.logger, avail)
	if err == nil {
		s.initialized = true
	}
	return granted, err
}

func (s *server) update() (err error) {
	defer s.recoverPanic("Update", &err)
	return s.mod.Update(s.ctx, s.data)
}

func (s *server) teardownSafe() (err error) {
	defer s.recoverPanic("Teardown", &err)
	return s.teardown()
}

func (s *server) teardown() error {
	if !s.initialized {
		return nil
	}
	s.initialized = false
	return s.mod.Teardown()
}
