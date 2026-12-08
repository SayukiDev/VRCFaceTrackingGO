// Package testdriver is a driver program for tests whose modules the host
// can change: it is InstallAble, and the modules installed into it are
// RemoveAble.
package testdriver

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/plugin"
)

// Suffix is the file name suffix of the modules the driver takes.
const Suffix = ".txt"

// Serve runs the driver d with the modules fixed, which stay, and those
// installed so far. module makes the module with an ID; an installed one
// must say it is removable (adapter.Removable).
//
// A module to install is a text file (Suffix) holding its ID. The installed IDs
// are kept in a file next to the program.
func Serve(d plugin.Driver, fixed []string, module func(id string, removable bool) adapter.Module) {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	list := exe + ".mods"
	installed := read(list)
	save := func(ids []string) error {
		return os.WriteFile(list, []byte(strings.Join(ids, "\n")), 0o644)
	}

	var mods []adapter.Module
	for _, id := range fixed {
		mods = append(mods, module(id, false))
	}
	for _, id := range installed {
		mods = append(mods, module(id, true))
	}
	d.InstallAble = true
	d.ModuleSuffix = []string{Suffix}
	plugin.ServeDriverOps(d, plugin.DriverOps{
		Install: func(path string) error {
			ids := read(path)
			if len(ids) != 1 {
				return errors.New("not a test module")
			}
			if slices.Contains(installed, ids[0]) {
				return nil
			}
			return save(append(installed, ids[0]))
		},
		Remove: func(id string) error {
			return save(slices.DeleteFunc(installed, func(i string) bool { return i == id }))
		},
	}, mods...)
}

// read returns the IDs in the file at path, one per line.
func read(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return strings.Fields(string(data))
}
