package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLocalStorageRejectsEscapingPaths(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "uploads")
	if err := os.MkdirAll(base, 0755); err != nil {
		t.Fatal(err)
	}
	s := &LocalStorage{BasePath: base}
	outside := filepath.Join(root, "outside")
	if err := os.WriteFile(outside, []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../outside", outside, ""} {
		if err := s.Save([]byte("bad"), name); err == nil {
			t.Errorf("Save accepted %q", name)
		}
		if _, err := s.Load(name); err == nil {
			t.Errorf("Load accepted %q", name)
		}
		if err := s.Delete(name); err == nil {
			t.Errorf("Delete accepted %q", name)
		}
		if s.Exists(name) {
			t.Errorf("Exists accepted %q", name)
		}
	}
	data, err := os.ReadFile(outside)
	if err != nil || string(data) != "safe" {
		t.Fatalf("outside file changed: %q %v", data, err)
	}
}
