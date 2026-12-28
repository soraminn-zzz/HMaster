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

// KeySpec describes a hardware scan code for SendInput (with KEYEVENTF_SCANCODE)
// and the corresponding VK code used only for physical key state queries via GetAsyncKeyState.
type KeySpec struct {
	ScanCode uint16
	Extended bool
	VKCode   uint16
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
	PID          uint32
	RootHWND     uintptr
	AppName      string
	IsSelf       bool
	Transient    bool // Alt+Tab, taskbar, desktop, Start menu, etc.
	InClientArea bool // For mouse destinations: true only inside the window's client rect
	Access       Access
}

// Default timing and validation limits.
const (
	DefaultHoldDuration         = 20 * time.Millisecond
	DefaultPollInterval         = 10 * time.Millisecond
	DefaultIdlePollInterval     = 30 * time.Millisecond
	DefaultUpRetryCount         = 10
	DefaultUpRetryWait          = 20 * time.Millisecond
	DefaultCaptureStable        = 300 * time.Millisecond
	DefaultSwitchStopDelay      = 300 * time.Millisecond
	DefaultTransientStopDelay   = 1000 * time.Millisecond
	DefaultAutoStopCooldown     = 700 * time.Millisecond
	DefaultHotkeyReleaseTimeout = 2 * time.Second
	DefaultMouseHoldRestore     = 150 * time.Millisecond
	DefaultHoldReassertDelay    = 200 * time.Millisecond
	DefaultConfigDebounce       = 500 * time.Millisecond

	MinIntervalMs   = 40      // 20ms hold + 20ms release
	MaxIntervalMs   = 3600000 // 1 hour
	DefaultInterval = 500

	MaxConcurrentActive = 8

	DefaultStopKey     = "f8"
	DefaultStartHotkey = ""

	vkLButton uint16 = 0x01
	vkRButton uint16 = 0x02
	vkShift   uint16 = 0x10
	vkControl uint16 = 0x11
	vkMenu    uint16 = 0x12 // Alt
)

// StopKeyTable lists allowed emergency stop keys and their Win32 virtual key codes.
var StopKeyTable = map[string]uint16{
	"f8":  0x77,
	"f9":  0x78,
	"esc": 0x1B,
}

// StartHotkeyTable lists allowed resume/toggle hotkeys (disjoint from StopKeyTable and KeyTable).
var StartHotkeyTable = map[string]uint16{
	"f6": 0x75,
	"f7": 0x76,
}

// KeyTable defines the supported keyboard keys, their hardware scan codes, and VK codes.
var KeyTable = map[string]KeySpec{
	"space": {ScanCode: 0x39, Extended: false, VKCode: 0x20},
	"enter": {ScanCode: 0x1C, Extended: false, VKCode: 0x0D},
	"shift": {ScanCode: 0x2A, Extended: false, VKCode: 0xA0},
	"ctrl":  {ScanCode: 0x1D, Extended: false, VKCode: 0xA2},

	"w": {ScanCode: 0x11, Extended: false, VKCode: 0x57},
	"a": {ScanCode: 0x1E, Extended: false, VKCode: 0x41},
	"s": {ScanCode: 0x1F, Extended: false, VKCode: 0x53},
	"d": {ScanCode: 0x20, Extended: false, VKCode: 0x44},

	"z": {ScanCode: 0x2C, Extended: false, VKCode: 0x5A},
	"x": {ScanCode: 0x2D, Extended: false, VKCode: 0x58},
	"c": {ScanCode: 0x2E, Extended: false, VKCode: 0x43},

	"up":    {ScanCode: 0x48, Extended: true, VKCode: 0x26},
	"down":  {ScanCode: 0x50, Extended: true, VKCode: 0x28},
	"left":  {ScanCode: 0x4B, Extended: true, VKCode: 0x25},
	"right": {ScanCode: 0x4D, Extended: true, VKCode: 0x27},
}

// InputVKCode returns the virtual key code used to inspect physical state for `in`.
func InputVKCode(in Input) (uint16, bool) {
	switch in.Kind {
	case KindKey:
		spec, ok := KeyTable[in.Name]
		return spec.VKCode, ok
	case KindMouse:
		if in.Name == "left" {
			return vkLButton, true
		}
		if in.Name == "right" {
			return vkRButton, true
		}
	}
	return 0, false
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

// IsValidStartHotkey reports whether keyName is "" (disabled) or a supported start hotkey.
func IsValidStartHotkey(keyName string) bool {
	if keyName == "" {
		return true
	}
	_, ok := StartHotkeyTable[keyName]
	return ok
}

// IsValidMode reports whether modeName is "repeat" or "hold".
func IsValidMode(modeName string) bool {
	return modeName == string(ModeRepeat) || modeName == string(ModeHold)
}

// SessionItem describes one input action saved in LastSession for hotkey resume.
type SessionItem struct {
	Kind       InputKind `json:"kind"`
	Key        string    `json:"key"`
	Mode       Mode      `json:"mode"`
	IntervalMs int       `json:"intervalMs,omitempty"`
}

// ActiveEntry represents the live state of one active automation item for the UI.
type ActiveEntry struct {
	Kind          InputKind `json:"kind"`
	Key           string    `json:"key"`
	Mode          Mode      `json:"mode"`
	IntervalMs    int       `json:"intervalMs,omitempty"`
	WaitingTarget bool      `json:"waitingTarget"`
}

// Preferences holds UI/user settings loaded once on startup so live Snapshot
// events never clobber in-progress form edits.
type Preferences struct {
	KeyIntervalMs   int    `json:"keyIntervalMs"`
	MouseIntervalMs int    `json:"mouseIntervalMs"`
	KeyboardMode    string `json:"keyboardMode"`
	MouseMode       string `json:"mouseMode"`
}

// Snapshot is a monotonic, immutable view of Engine runtime state sent to the frontend.
// Active and LastSession are always non-nil slices so JSON marshaling produces [] instead of null.
type Snapshot struct {
	Seq            uint64        `json:"seq"`
	Active         []ActiveEntry `json:"active"`
	LastSession    []SessionItem `json:"lastSession"`
	TargetApp      string        `json:"targetApp,omitempty"`
	StopKey        string        `json:"stopKey"`
	StartHotkey    string        `json:"startHotkey"`
	FocusGuard     bool          `json:"focusGuard"`
	UIPIWarning    string        `json:"uipiWarning,omitempty"`
	WarningSeq     uint64        `json:"warningSeq"`
	Notice         string        `json:"notice,omitempty"`
	NoticeKind     string        `json:"noticeKind,omitempty"`
	NoticeSeq      uint64        `json:"noticeSeq"`
	LastError      string        `json:"lastError,omitempty"`
	ErrorSeq       uint64        `json:"errorSeq"`
	PendingRelease int           `json:"pendingRelease"`
}
