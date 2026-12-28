package macro

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Config holds persisted user preferences and the last automation session.
type Config struct {
	StopKey         string        `json:"stopKey"`
	StartHotkey     string        `json:"startHotkey"`
	FocusGuard      bool          `json:"focusGuard"`
	KeyIntervalMs   int           `json:"keyIntervalMs"`
	MouseIntervalMs int           `json:"mouseIntervalMs"`
	KeyboardMode    string        `json:"keyboardMode"`
	MouseMode       string        `json:"mouseMode"`
	LastSession     []SessionItem `json:"lastSession,omitempty"`
}

// DefaultConfig returns safe default user preferences.
func DefaultConfig() Config {
	return Config{
		StopKey:         DefaultStopKey,
		StartHotkey:     DefaultStartHotkey,
		FocusGuard:      true,
		KeyIntervalMs:   DefaultInterval,
		MouseIntervalMs: DefaultInterval,
		KeyboardMode:    string(ModeRepeat),
		MouseMode:       string(ModeRepeat),
		LastSession:     []SessionItem{},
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

// ValidateSessionItems checks that every item is valid, has no duplicate Input,
// and does not exceed MaxConcurrentActive. Any single defect invalidates the entire slice.
func ValidateSessionItems(items []SessionItem) bool {
	if len(items) > MaxConcurrentActive {
		return false
	}
	seen := make(map[Input]struct{}, len(items))
	for _, it := range items {
		in := Input{Kind: it.Kind, Name: it.Key}
		if _, dup := seen[in]; dup {
			return false
		}
		seen[in] = struct{}{}

		switch it.Kind {
		case KindKey:
			if _, ok := KeyTable[it.Key]; !ok {
				return false
			}
		case KindMouse:
			if !IsValidMouseButton(it.Key) {
				return false
			}
		default:
			return false
		}

		switch it.Mode {
		case ModeRepeat:
			if it.IntervalMs < MinIntervalMs || it.IntervalMs > MaxIntervalMs {
				return false
			}
		case ModeHold:
			// IntervalMs ignored for hold.
		default:
			return false
		}
	}
	return true
}

// LoadConfig reads Config from path field-by-field so missing fields or wrong types
// in individual fields (including v1.1.0 configs) safely fall back to defaults.
// If any item in LastSession is invalid, LastSession is discarded as a whole.
func LoadConfig(path string) Config {
	cfg := DefaultConfig()
	if path == "" {
		return cfg
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return cfg
	}

	if v, ok := raw["stopKey"]; ok {
		var s string
		if json.Unmarshal(v, &s) == nil && IsValidStopKey(s) {
			cfg.StopKey = s
		}
	}
	if v, ok := raw["startHotkey"]; ok {
		var s string
		if json.Unmarshal(v, &s) == nil && IsValidStartHotkey(s) {
			cfg.StartHotkey = s
		}
	}
	if v, ok := raw["focusGuard"]; ok {
		var b *bool
		if json.Unmarshal(v, &b) == nil && b != nil {
			cfg.FocusGuard = *b
		}
	}
	if v, ok := raw["keyIntervalMs"]; ok {
		var n int
		if json.Unmarshal(v, &n) == nil && n >= MinIntervalMs && n <= MaxIntervalMs {
			cfg.KeyIntervalMs = n
		}
	}
	if v, ok := raw["mouseIntervalMs"]; ok {
		var n int
		if json.Unmarshal(v, &n) == nil && n >= MinIntervalMs && n <= MaxIntervalMs {
			cfg.MouseIntervalMs = n
		}
	}
	if v, ok := raw["keyboardMode"]; ok {
		var s string
		if json.Unmarshal(v, &s) == nil && IsValidMode(s) {
			cfg.KeyboardMode = s
		}
	}
	if v, ok := raw["mouseMode"]; ok {
		var s string
		if json.Unmarshal(v, &s) == nil && IsValidMode(s) {
			cfg.MouseMode = s
		}
	}
	if v, ok := raw["lastSession"]; ok {
		var items []SessionItem
		if json.Unmarshal(v, &items) == nil && ValidateSessionItems(items) {
			if items == nil {
				items = []SessionItem{}
			}
			cfg.LastSession = items
		}
	}

	return cfg
}

// SaveConfig atomically writes Config to path via a temp file.
func SaveConfig(path string, cfg Config) error {
	if path == "" {
		return nil
	}
	if !IsValidStopKey(cfg.StopKey) {
		cfg.StopKey = DefaultStopKey
	}
	if !IsValidStartHotkey(cfg.StartHotkey) {
		cfg.StartHotkey = DefaultStartHotkey
	}
	if cfg.KeyIntervalMs < MinIntervalMs || cfg.KeyIntervalMs > MaxIntervalMs {
		cfg.KeyIntervalMs = DefaultInterval
	}
	if cfg.MouseIntervalMs < MinIntervalMs || cfg.MouseIntervalMs > MaxIntervalMs {
		cfg.MouseIntervalMs = DefaultInterval
	}
	if !IsValidMode(cfg.KeyboardMode) {
		cfg.KeyboardMode = string(ModeRepeat)
	}
	if !IsValidMode(cfg.MouseMode) {
		cfg.MouseMode = string(ModeRepeat)
	}
	if !ValidateSessionItems(cfg.LastSession) {
		cfg.LastSession = []SessionItem{}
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
		_ = os.Remove(tmp)
		return os.WriteFile(path, data, 0o600)
	}
	return nil
}

// configWriter serializes and debounces disk writes off the hot path and guarantees
// a final flush on Close().
type configWriter struct {
	path     string
	debounce time.Duration

	mu      sync.Mutex
	pending *Config
	closed  bool

	wakeCh chan struct{}
	stopCh chan struct{}
	doneCh chan struct{}
}

func newConfigWriter(path string, debounce time.Duration) *configWriter {
	if debounce <= 0 {
		debounce = DefaultConfigDebounce
	}
	w := &configWriter{
		path:     path,
		debounce: debounce,
		wakeCh:   make(chan struct{}, 1),
		stopCh:   make(chan struct{}),
		doneCh:   make(chan struct{}),
	}
	if path != "" {
		go w.loop()
	} else {
		close(w.doneCh)
	}
	return w
}

func (w *configWriter) Schedule(cfg Config) {
	if w.path == "" {
		return
	}
	copied := cfg
	if cfg.LastSession != nil {
		copied.LastSession = make([]SessionItem, len(cfg.LastSession))
		copy(copied.LastSession, cfg.LastSession)
	}

	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.pending = &copied
	w.mu.Unlock()

	select {
	case w.wakeCh <- struct{}{}:
	default:
	}
}

func (w *configWriter) loop() {
	defer close(w.doneCh)
	var timer *time.Timer
	var timerC <-chan time.Time

	flush := func() {
		w.mu.Lock()
		cfg := w.pending
		w.pending = nil
		w.mu.Unlock()
		if cfg != nil {
			if err := SaveConfig(w.path, *cfg); err != nil {
				println("SaveConfig error:", err.Error())
			}
		}
	}

	for {
		select {
		case <-w.stopCh:
			if timer != nil {
				timer.Stop()
			}
			flush()
			return
		case <-w.wakeCh:
			if timer == nil {
				timer = time.NewTimer(w.debounce)
				timerC = timer.C
			} else {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(w.debounce)
			}
		case <-timerC:
			timer = nil
			timerC = nil
			flush()
		}
	}
}

func (w *configWriter) Close(timeout time.Duration) error {
	if w.path == "" {
		return nil
	}
	w.mu.Lock()
	already := w.closed
	w.closed = true
	w.mu.Unlock()
	if !already {
		close(w.stopCh)
	}
	if timeout <= 0 {
		timeout = time.Second
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-w.doneCh:
		return nil
	case <-t.C:
		return os.ErrDeadlineExceeded
	}
}
