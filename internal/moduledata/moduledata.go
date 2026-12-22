// Package moduledata keeps the host-side data of modules and drivers: one
// folder per ID inside the ModuleData folder, holding the setting values
// the user chose. Modules never read these files; the host passes the
// values on the command line when it loads a module.
package moduledata

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// settingsFile holds the setting values of one module or driver as a JSON
// object of values by key.
const settingsFile = "settings.json"

// Dir returns the ModuleData folder inside the application data folder,
// next to the Modules folder and the settings file.
func Dir(dataDir string) string { return filepath.Join(dataDir, "ModuleData") }

// Store reads and writes the data folders below one directory.
type Store struct {
	dir string
	mu  sync.Mutex
}

// New keeps module data in dir. Nothing is created until a value is saved.
func New(dir string) *Store { return &Store{dir: dir} }

// folder returns the data folder of id, which must be a plain name.
func (s *Store) folder(id string) (string, error) {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\`) {
		return "", fmt.Errorf("invalid module ID %q", id)
	}
	return filepath.Join(s.dir, id), nil
}

// Settings returns the stored setting values of the module or driver id,
// or nil if none were saved. The values are as decoded from JSON and not
// checked against what the module declares.
func (s *Store) Settings(id string) (map[string]any, error) {
	dir, err := s.folder(id)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(filepath.Join(dir, settingsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var values map[string]any
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, fmt.Errorf("decode settings of %s: %w", id, err)
	}
	return values, nil
}

// SaveSettings replaces the stored setting values of id.
func (s *Store) SaveSettings(id string, values map[string]any) error {
	dir, err := s.folder(id)
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// Write beside the file and rename, so a crash never leaves half a file.
	path := filepath.Join(dir, settingsFile)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ReadFile returns the content of one file in the data folder of id, or
// nil if it does not exist. name must be a plain file name.
func (s *Store) ReadFile(id, name string) ([]byte, error) {
	path, err := s.file(id, name)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return raw, err
}

// WriteFile replaces one file in the data folder of id.
func (s *Store) WriteFile(id, name string, data []byte) error {
	path, err := s.file(id, name)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// Write beside the file and rename, so a crash never leaves half a file.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// file returns the path of name inside the data folder of id.
func (s *Store) file(id, name string) (string, error) {
	dir, err := s.folder(id)
	if err != nil {
		return "", err
	}
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("invalid file name %q", name)
	}
	return filepath.Join(dir, name), nil
}

// Remove deletes everything stored for id.
func (s *Store) Remove(id string) error {
	dir, err := s.folder(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return os.RemoveAll(dir)
}

// RemoveAll deletes the data of every module and driver, including those
// that are no longer installed.
func (s *Store) RemoveAll() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return os.RemoveAll(s.dir)
}
