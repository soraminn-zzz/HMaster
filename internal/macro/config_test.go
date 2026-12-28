package macro

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStopKeyTableDoesNotOverlapKeyTable(t *testing.T) {
	for stopName := range StopKeyTable {
		if _, exists := KeyTable[stopName]; exists {
			t.Fatalf("stop key %q overlaps with KeyTable", stopName)
		}
	}
}

func TestConfigSaveLoadAndFallback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "HMaster", "config.json")

	// Missing file -> defaults
	got := LoadConfig(path)
	if got.StopKey != DefaultStopKey || !got.FocusGuard {
		t.Fatalf("unexpected default config: %+v", got)
	}

	// Save custom values and reload
	want := Config{StopKey: "f9", FocusGuard: false}
	if err := SaveConfig(path, want); err != nil {
		t.Fatalf("SaveConfig failed: %v", err)
	}
	got = LoadConfig(path)
	if got != want {
		t.Fatalf("reloaded config mismatch: got %+v, want %+v", got, want)
	}

	// Corrupt JSON -> defaults
	if err := os.WriteFile(path, []byte("{not valid json"), 0o600); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	got = LoadConfig(path)
	if got != DefaultConfig() {
		t.Fatalf("corrupt config should fall back to default, got %+v", got)
	}

	// Invalid stopKey -> stopKey falls back while valid focusGuard is kept
	if err := os.WriteFile(path, []byte(`{"stopKey":"f12","focusGuard":false}`), 0o600); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	got = LoadConfig(path)
	if got.StopKey != DefaultStopKey || got.FocusGuard != false {
		t.Fatalf("partial invalid config mismatch: %+v", got)
	}
}
