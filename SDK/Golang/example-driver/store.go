package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
)

// definition is a module the user adds to the driver: a JSON file such as
// sample-module.json. It only chooses what the added module tracks; a real
// driver would install a plugin of the software it wraps here.
type definition struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Eye        bool   `json:"eye"`
	Expression bool   `json:"expression"`
}

// validID is what the host accepts as a module ID.
var validID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// store keeps the added modules in a file next to the driver program.
type store struct {
	path string
	defs []definition
}

// openStore reads the modules added so far.
func openStore() (*store, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	s := &store{path: exe + ".modules.json"}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &s.defs); err != nil {
		return nil, fmt.Errorf("read %s: %w", s.path, err)
	}
	return s, nil
}

func (s *store) save() error {
	data, err := json.MarshalIndent(s.defs, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, data, 0o644)
}

// modules returns the added modules. The host may remove each of them.
func (s *store) modules() []adapter.Module {
	out := make([]adapter.Module, 0, len(s.defs))
	for _, d := range s.defs {
		out = append(out, &Module{
			id:        d.ID,
			name:      d.Name,
			supported: adapter.Support{Eye: d.Eye, Expression: d.Expression},
			removable: true,
		})
	}
	return out
}

// install adds the module the file at path defines (--install). One with
// the same ID is replaced. What it returns is shown to the user.
func (s *store) install(path string, builtin []adapter.Module) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var d definition
	if err := json.Unmarshal(data, &d); err != nil {
		return fmt.Errorf("not a demo module file: %w", err)
	}
	if !validID.MatchString(d.ID) {
		return fmt.Errorf("invalid module ID %q", d.ID)
	}
	if !d.Eye && !d.Expression {
		return errors.New("the module tracks neither eye nor expression")
	}
	if slices.ContainsFunc(builtin, func(m adapter.Module) bool { return m.ID() == d.ID }) {
		return fmt.Errorf("%s is built into the driver", d.ID)
	}
	if d.Name == "" {
		d.Name = d.ID
	}
	s.defs = slices.DeleteFunc(s.defs, func(o definition) bool { return o.ID == d.ID })
	s.defs = append(s.defs, d)
	return s.save()
}

// remove takes an added module out again (--remove).
func (s *store) remove(id string) error {
	s.defs = slices.DeleteFunc(s.defs, func(d definition) bool { return d.ID == id })
	return s.save()
}
