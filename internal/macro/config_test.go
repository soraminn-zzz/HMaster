package macro

import (
	"os"
	"path/filepath"
	"testing"
)

func TestKeyTablesAreMutuallyDisjoint(t *testing.T) {
	for stopName := range StopKeyTable {
		if _, exists := KeyTable[stopName]; exists {
			t.Fatalf("stop key %q overlaps with KeyTable", stopName)
		}
		if _, exists := StartHotkeyTable[stopName]; exists {
			t.Fatalf("stop key %q overlaps with StartHotkeyTable", stopName)
		}
	}
	for startName := range StartHotkeyTable {
		if _, exists := KeyTable[startName]; exists {
			t.Fatalf("start hotkey %q overlaps with KeyTable", startName)
		}
	}
}

func TestConfigSaveLoadV11CompatAndValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "HMaster", "config.json")

	// Missing file -> defaults
	got := LoadConfig(path)
	if got.StopKey != DefaultStopKey || got.StartHotkey != "" || !got.FocusGuard || got.KeyIntervalMs != 500 {
		t.Fatalf("unexpected default config: %+v", got)
	}

	// v1.1.0 format (only stopKey & focusGuard) -> preserves them, defaults new fields
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"stopKey":"f9","focusGuard":false}`), 0o600); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	got = LoadConfig(path)
	if got.StopKey != "f9" || got.FocusGuard != false || got.KeyIntervalMs != 500 || got.KeyboardMode != "repeat" || len(got.LastSession) != 0 {
		t.Fatalf("v1.1.0 compat failed: %+v", got)
	}

	// Missing or null focusGuard must stay true (not zero-value false)
	for _, rawJSON := range []string{`{"stopKey":"esc"}`, `{"stopKey":"esc","focusGuard":null}`} {
		if err := os.WriteFile(path, []byte(rawJSON), 0o600); err != nil {
			t.Fatalf("WriteFile failed: %v", err)
		}
		got = LoadConfig(path)
		if !got.FocusGuard || got.StopKey != "esc" {
			t.Fatalf("focusGuard should default to true for %s: %+v", rawJSON, got)
		}
	}

	// Type mismatch on individual fields should not break valid sibling fields
	if err := os.WriteFile(path, []byte(`{"stopKey":"f9","startHotkey":"f6","keyIntervalMs":"oops","mouseIntervalMs":120,"focusGuard":false}`), 0o600); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	got = LoadConfig(path)
	if got.StopKey != "f9" || got.StartHotkey != "f6" || got.KeyIntervalMs != 500 || got.MouseIntervalMs != 120 || got.FocusGuard != false {
		t.Fatalf("partial type mismatch recovery failed: %+v", got)
	}

	// Invalid LastSession item invalidates the ENTIRE LastSession (no partial playback)
	badSession := `{"lastSession":[{"kind":"key","key":"w","mode":"repeat","intervalMs":100},{"kind":"key","key":"w","mode":"hold"}]}`
	if err := os.WriteFile(path, []byte(badSession), 0o600); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	got = LoadConfig(path)
	if len(got.LastSession) != 0 {
		t.Fatalf("duplicate LastSession should be discarded as a whole, got %+v", got.LastSession)
	}

	// Save full valid config and reload
	want := Config{
		StopKey:         "f9",
		StartHotkey:     "f6",
		FocusGuard:      false,
		KeyIntervalMs:   120,
		MouseIntervalMs: 80,
		KeyboardMode:    "hold",
		MouseMode:       "hold",
		LastSession: []SessionItem{
			{Kind: KindKey, Key: "shift", Mode: ModeHold},
			{Kind: KindKey, Key: "w", Mode: ModeRepeat, IntervalMs: 120},
		},
	}
	if err := SaveConfig(path, want); err != nil {
		t.Fatalf("SaveConfig failed: %v", err)
	}
	got = LoadConfig(path)
	if got.StopKey != want.StopKey || got.StartHotkey != want.StartHotkey ||
		got.FocusGuard != want.FocusGuard || got.KeyIntervalMs != want.KeyIntervalMs ||
		got.MouseIntervalMs != want.MouseIntervalMs || got.KeyboardMode != want.KeyboardMode ||
		got.MouseMode != want.MouseMode || len(got.LastSession) != 2 {
		t.Fatalf("reloaded config mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}

	// Corrupt JSON -> defaults
	if err := os.WriteFile(path, []byte("{not valid json"), 0o600); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	got = LoadConfig(path)
	if got.StopKey != DefaultStopKey || !got.FocusGuard || len(got.LastSession) != 0 {
		t.Fatalf("corrupt config should fall back to default, got %+v", got)
	}
}
