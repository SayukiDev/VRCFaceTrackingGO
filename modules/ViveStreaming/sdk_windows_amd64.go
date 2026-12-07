//go:build windows && amd64

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"golang.org/x/sys/windows"
)

// sdkLibrary is HTC's VS_PC_SDK. The module archive ships it, and the
// libraries it loads, next to the program.
const sdkLibrary = "VS_PC_SDK.dll"

// current receives the callbacks. The SDK takes plain function pointers,
// and windows.NewCallback can only make a limited number of them, so the
// pointers are made once and dispatch through it.
var current atomic.Pointer[callbacks]

var (
	callbacksOnce sync.Once
	statusCB      uintptr
	settingCB     uintptr
	logCB         uintptr
)

func makeCallbacks() {
	statusCB = windows.NewCallbackCDecl(func(status, value *uint16) uintptr {
		if cb := current.Load(); cb != nil {
			cb.status(windows.UTF16PtrToString(status), windows.UTF16PtrToString(value))
		}
		return 0
	})
	settingCB = windows.NewCallbackCDecl(func(*uint16) uintptr { return 0 })
	logCB = windows.NewCallbackCDecl(func(msg *uint16) uintptr {
		if cb := current.Load(); cb != nil {
			cb.log(windows.UTF16PtrToString(msg))
		}
		return 0
	})
}

// vsSDK calls VS_PC_SDK.dll. The library stays loaded until the process
// ends: its threads may still run after VS_Release.
type vsSDK struct {
	version, init, release, setCallback, startFT, stopFT *windows.Proc
}

func loadSDK() (sdk, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(exe)
	// VS_PC_SDK imports RRServerManageAPI.dll and loads
	// VSWPipeVarClient64U_MT.dll, both from this directory.
	if err := windows.SetDllDirectory(dir); err != nil {
		return nil, fmt.Errorf("SetDllDirectory: %w", err)
	}
	path := filepath.Join(dir, sdkLibrary)
	h, err := windows.LoadLibraryEx(path, 0, windows.LOAD_WITH_ALTERED_SEARCH_PATH)
	if err != nil {
		return nil, fmt.Errorf("load %s from %s (install the module archive, and the Microsoft Visual C++ Redistributable x64): %w", sdkLibrary, dir, err)
	}
	dll := &windows.DLL{Name: path, Handle: h}
	s := &vsSDK{}
	for _, p := range []struct {
		name string
		proc **windows.Proc
	}{
		{"VS_Version", &s.version},
		{"VS_Init", &s.init},
		{"VS_Release", &s.release},
		{"VS_SetCallbackFunction", &s.setCallback},
		{"VS_StartFaceTracking", &s.startFT},
		{"VS_StopFaceTracking", &s.stopFT},
	} {
		if *p.proc, err = dll.FindProc(p.name); err != nil {
			_ = dll.Release()
			return nil, err
		}
	}
	return s, nil
}

func (s *vsSDK) Init(cb callbacks) (int, error) {
	callbacksOnce.Do(makeCallbacks)
	current.Store(&cb)
	// Set the callbacks first so the SDK can report why VS_Init fails.
	_, _, _ = s.setCallback.Call(statusCB, settingCB, logCB)
	if r, _, _ := s.init.Call(); int32(r) != 0 {
		return 0, fmt.Errorf("VS_Init failed (%d)", int32(r))
	}
	v, _, _ := s.version.Call()
	return int(int32(v)), nil
}

func (s *vsSDK) StartFaceTracking() { _, _, _ = s.startFT.Call() }

func (s *vsSDK) StopFaceTracking() { _, _, _ = s.stopFT.Call() }

func (s *vsSDK) Release() {
	_, _, _ = s.release.Call()
	current.Store(nil)
}
