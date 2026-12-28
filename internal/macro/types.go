package macro

import "time"

// InputKind distinguishes keyboard keys from mouse buttons so that names like
// "left" and "right" (arrow keys vs mouse buttons) never collide.
type InputKind string

const (
	KindKey   InputKind = "key"
	KindMouse InputKind = "mouse"
)

// Mode represents how an input is being automated.
type Mode string

const (
	ModeRepeat Mode = "repeat"
	ModeHold   Mode = "hold"
)

// Input uniquely identifies a single keyboard key or mouse button.
type Input struct {
	Kind InputKind
	Name string
}

// KeySpec describes a hardware scan code for SendInput with KEYEVENTF_SCANCODE.
// Extended must be true for keys such as arrow keys (0xE0 prefix) so Windows
// does not interpret them as NumPad keys when NumLock is enabled.
type KeySpec struct {
	ScanCode uint16
	Extended bool
}

// Access describes whether the current process can inject input into and read
// global key state alongside a target window under Windows UIPI.
type Access uint8

const (
	AccessOK Access = iota
	AccessBlocked
	AccessUnknown
)

// WindowInfo captures OS-level facts about a foreground or cursor-under window.
type WindowInfo struct {
	PID       uint32
	AppName   string
	IsSelf    bool
	Transient bool // Alt+Tab, taskbar, desktop, Start menu, etc.
	Access    Access
}

// Default timing and validation limits.
const (
	DefaultHoldDuration       = 20 * time.Millisecond
	DefaultPollInterval       = 10 * time.Millisecond
	DefaultUpRetryCount       = 10
	DefaultUpRetryWait        = 20 * time.Millisecond
	DefaultCaptureStable      = 300 * time.Millisecond
	DefaultSwitchStopDelay    = 300 * time.Millisecond
	DefaultTransientStopDelay = 1000 * time.Millisecond

	MinIntervalMs = 40      // 20ms hold + 20ms release
	MaxIntervalMs = 3600000 // 1 hour

	DefaultStopKey = "f8"
)

// StopKeyTable lists allowed emergency stop keys and their Win32 virtual key codes.
// Intentionally excludes Pause/F10/F12 and all keys in KeyTable.
var StopKeyTable = map[string]uint16{
	"f8":  0x77,
	"f9":  0x78,
	"esc": 0x1B,
}

// KeyTable defines the supported keyboard keys and their hardware scan codes.
var KeyTable = map[string]KeySpec{
	"space": {ScanCode: 0x39, Extended: false},
	"enter": {ScanCode: 0x1C, Extended: false},
	"shift": {ScanCode: 0x2A, Extended: false},
	"ctrl":  {ScanCode: 0x1D, Extended: false},

	"w": {ScanCode: 0x11, Extended: false},
	"a": {ScanCode: 0x1E, Extended: false},
	"s": {ScanCode: 0x1F, Extended: false},
	"d": {ScanCode: 0x20, Extended: false},

	"z": {ScanCode: 0x2C, Extended: false},
	"x": {ScanCode: 0x2D, Extended: false},
	"c": {ScanCode: 0x2E, Extended: false},

	"up":    {ScanCode: 0x48, Extended: true},
	"down":  {ScanCode: 0x50, Extended: true},
	"left":  {ScanCode: 0x4B, Extended: true},
	"right": {ScanCode: 0x4D, Extended: true},
}

// IsValidMouseButton reports whether button is a supported mouse button name.
func IsValidMouseButton(button string) bool {
	return button == "left" || button == "right"
}

// IsValidStopKey reports whether keyName is a supported emergency stop key.
func IsValidStopKey(keyName string) bool {
	_, ok := StopKeyTable[keyName]
	return ok
}

// ActiveEntry represents the live state of one active automation slot for the UI.
type ActiveEntry struct {
	Key           string `json:"key"`
	WaitingTarget bool   `json:"waitingTarget"`
}

// Snapshot is a monotonic, immutable view of Engine state sent to the frontend.
type Snapshot struct {
	Seq            uint64       `json:"seq"`
	RepeatKey      *ActiveEntry `json:"repeatKey"`
	HoldKey        *ActiveEntry `json:"holdKey"`
	MouseClick     *ActiveEntry `json:"mouseClick"`
	TargetApp      string       `json:"targetApp,omitempty"`
	StopKey        string       `json:"stopKey"`
	FocusGuard     bool         `json:"focusGuard"`
	UIPIWarning    string       `json:"uipiWarning,omitempty"`
	WarningSeq     uint64       `json:"warningSeq"`
	Notice         string       `json:"notice,omitempty"`
	NoticeKind     string       `json:"noticeKind,omitempty"`
	NoticeSeq      uint64       `json:"noticeSeq"`
	LastError      string       `json:"lastError,omitempty"`
	ErrorSeq       uint64       `json:"errorSeq"`
	PendingRelease int          `json:"pendingRelease"`
}
