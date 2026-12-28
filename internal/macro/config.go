package macro

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Config holds persisted user preferences.
type Config struct {
	StopKey    string `json:"stopKey"`
	FocusGuard bool   `json:"focusGuard"`
}

// DefaultConfig returns safe default user preferences.
func DefaultConfig() Config {
	return Config{
		StopKey:    DefaultStopKey,
		FocusGuard: true,
	}
}

// DefaultConfigPath resolves the OS user config path for HMaster.
func DefaultConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "HMaster", "config.json"), nil
}

// LoadConfig reads Config from path. Missing, unreadable, corrupt, or invalid
// fields safely fall back to DefaultConfig.
func LoadConfig(path string) Config {
	cfg := DefaultConfig()
	if path == "" {
		return cfg
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg
	}
	var raw struct {
		StopKey    *string `json:"stopKey"`
		FocusGuard *bool   `json:"focusGuard"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return cfg
	}
	if raw.StopKey != nil && IsValidStopKey(*raw.StopKey) {
		cfg.StopKey = *raw.StopKey
	}
	if raw.FocusGuard != nil {
		cfg.FocusGuard = *raw.FocusGuard
	}
	return cfg
}

// SaveConfig atomically writes Config to path.
func SaveConfig(path string, cfg Config) error {
	if path == "" {
		return nil
	}
	if !IsValidStopKey(cfg.StopKey) {
		cfg.StopKey = DefaultStopKey
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		// On Windows os.Rename may fail if destination exists on older filesystems; fallback to direct write.
		_ = os.Remove(tmp)
		return os.WriteFile(path, data, 0o600)
	}
	return nil
}
