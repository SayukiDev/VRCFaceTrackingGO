package moduledata

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSettingsRoundTrip(t *testing.T) {
	dir := Dir(t.TempDir())
	s := New(dir)

	if got, err := s.Settings("alpha"); err != nil || got != nil {
		t.Fatalf("nothing saved: got %v, %v", got, err)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("reading created the folder")
	}

	want := map[string]any{"host": "127.0.0.1", "port": 8888.0, "on": true}
	if err := s.SaveSettings("alpha", want); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "alpha", "settings.json")); err != nil {
		t.Fatal(err)
	}
	got, err := New(dir).Settings("alpha")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, %v", got, err)
	}
	if got, _ := s.Settings("beta"); got != nil {
		t.Fatalf("beta has %v", got)
	}
}

func TestSettingsUnreadable(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if err := os.MkdirAll(filepath.Join(dir, "alpha"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "alpha", "settings.json"), []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Settings("alpha"); err == nil || got != nil {
		t.Fatalf("broken file: got %v, %v", got, err)
	}
	// Saving replaces it.
	if err := s.SaveSettings("alpha", map[string]any{"a": 1.0}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Settings("alpha"); err != nil || got["a"] != 1.0 {
		t.Fatalf("after save: got %v, %v", got, err)
	}
}

func TestRemove(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	for _, id := range []string{"alpha", "beta"} {
		if err := s.SaveSettings(id, map[string]any{"a": true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Remove("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("never-saved"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Settings("alpha"); got != nil {
		t.Fatalf("alpha still has %v", got)
	}
	if got, _ := s.Settings("beta"); got == nil {
		t.Fatal("beta was removed too")
	}

	if err := s.RemoveAll(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("folder still exists")
	}
	if got, err := s.Settings("beta"); err != nil || got != nil {
		t.Fatalf("after RemoveAll: got %v, %v", got, err)
	}
}

func TestRejectsUnsafeID(t *testing.T) {
	root := t.TempDir()
	s := New(filepath.Join(root, "data"))
	for _, id := range []string{"", ".", "..", "../evil", `..\evil`, "a/b"} {
		if err := s.SaveSettings(id, map[string]any{}); err == nil {
			t.Errorf("save %q accepted", id)
		}
		if _, err := s.Settings(id); err == nil {
			t.Errorf("read %q accepted", id)
		}
		if err := s.Remove(id); err == nil {
			t.Errorf("remove %q accepted", id)
		}
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatalf("something was written: %v", entries)
	}
}
