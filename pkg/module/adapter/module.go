// Package adapter defines the contract a tracking module implements. A
// module program passes its implementation to plugin.Serve; see the Go SDK
// in SDK/Golang.
package adapter

import (
	"context"
	"fmt"
	"slices"

	"go.uber.org/zap"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

// State is the host-side lifecycle state of a module.
type State int

const (
	// Uninitialized means the module has not (successfully) initialised.
	Uninitialized State = iota - 1
	// Idle means the module is initialised but tracking is paused.
	Idle
	// Active means the module is receiving Update calls.
	Active
)

func (s State) String() string {
	switch s {
	case Uninitialized:
		return "Uninitialized"
	case Idle:
		return "Idle"
	case Active:
		return "Active"
	}
	return "Unknown"
}

// Support describes which tracking kinds a module offers or was granted.
type Support struct {
	Eye        bool `json:"eye"`
	Expression bool `json:"expression"`
}

// Metadata is static, user facing information about a module.
type Metadata struct {
	Name string `json:"name"`
	// Description says what the module provides, in one sentence.
	Description string `json:"description"`
	Author      string `json:"author"`
	Version     string `json:"version"`
	// PageURL is the home page of the module or of the software it needs.
	PageURL string `json:"pageUrl"`
	// UsageInstructions tell the user what to set up before using it.
	UsageInstructions string `json:"usageInstructions"`
	// Icons are PNG encoded images shown next to the module.
	Icons [][]byte `json:"icons"`
	// Platforms lists the operating systems (GOOS values such as
	// "windows") the module is built and distributed for. Empty means all.
	Platforms []string `json:"platforms,omitempty"`
	// Format is how the module is built and distributed: FormatProgram
	// (also when empty) or FormatArchive.
	Format string `json:"format,omitempty"`
	// Settings are the values the user can change on the Modules page.
	// For a driver they are shared by all of its modules.
	Settings []Setting `json:"settings,omitempty"`
}

// Distribution formats of a module (Metadata.Format).
const (
	// FormatProgram is a single program file <id>.<GOOS>.<GOARCH>.vfgmod.
	FormatProgram = "vfgmod"
	// FormatArchive is a module archive <id>.<GOOS>.<GOARCH>.vfgmodf: a zip
	// file with the program as index.vfgmod and the files it needs.
	FormatArchive = "vfgmodf"
)

// SupportsPlatform reports whether the module is meant for the GOOS goos.
func (m Metadata) SupportsPlatform(goos string) bool {
	return len(m.Platforms) == 0 || slices.Contains(m.Platforms, goos)
}

// Archive reports whether the module is distributed as a module archive.
// It fails for an unknown Format.
func (m Metadata) Archive() (bool, error) {
	switch m.Format {
	case "", FormatProgram:
		return false, nil
	case FormatArchive:
		return true, nil
	}
	return false, fmt.Errorf("unknown format %q (want %q or %q)", m.Format, FormatProgram, FormatArchive)
}

// Module is implemented by every tracking backend.
//
// The host drives the module: Initialize once, Update repeatedly (only while
// the module is Active) and Teardown on shutdown. Update writes the latest
// tracking values into the supplied data.
type Module interface {
	// ID is a stable, machine friendly identifier used in settings. It must
	// not change between versions or with the module's runtime state.
	ID() string
	Metadata() Metadata
	// Supported reports what the module can provide before initialisation.
	Supported() Support
	// Initialize opens the underlying device. avail tells the module which
	// kinds of tracking the host still needs; the returned Support states what
	// the module will actually provide.
	Initialize(ctx context.Context, logger *zap.Logger, avail Support) (Support, error)
	// Update writes the latest values into data and returns at once. Receive
	// from the device in the background and keep only the newest values;
	// reading the device here lets data pile up when it sends faster than
	// the host asks.
	Update(ctx context.Context, data *tracking.TrackingData) error
	Teardown() error
}
