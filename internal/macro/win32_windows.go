//go:build windows

package macro

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	inputMouse    uint32 = 0
	inputKeyboard uint32 = 1

	keyEventFExtendedKey uint32 = 0x0001
	keyEventFKeyUp       uint32 = 0x0002
	keyEventFScanCode    uint32 = 0x0008

	mouseEventFLeftDown  uint32 = 0x0002
	mouseEventFLeftUp    uint32 = 0x0004
	mouseEventFRightDown uint32 = 0x0008
	mouseEventFRightUp   uint32 = 0x0010

	gaRoot uintptr = 2

	processQueryLimitedInformation uintptr = 0x1000
	tokenQuery                     uintptr = 0x0008

	maxPIDCacheEntries = 64
	pidCacheTTL        = 3 * time.Second
	highIntegrityRID   = 0x3000
)

var (
	modUser32                    = syscall.NewLazyDLL("user32.dll")
	procSendInput                = modUser32.NewProc("SendInput")
	procGetAsyncKeyState         = modUser32.NewProc("GetAsyncKeyState")
	procGetForegroundWindow      = modUser32.NewProc("GetForegroundWindow")
	procGetCursorPos             = modUser32.NewProc("GetCursorPos")
	procWindowFromPoint          = modUser32.NewProc("WindowFromPoint")
	procGetAncestor              = modUser32.NewProc("GetAncestor")
	procGetWindowThreadProcessId = modUser32.NewProc("GetWindowThreadProcessId")
	procGetClassNameW            = modUser32.NewProc("GetClassNameW")
	procGetClientRect            = modUser32.NewProc("GetClientRect")
	procClientToScreen           = modUser32.NewProc("ClientToScreen")

	modKernel32                    = syscall.NewLazyDLL("kernel32.dll")
	procGetCurrentProcess          = modKernel32.NewProc("GetCurrentProcess")
	procOpenProcess                = modKernel32.NewProc("OpenProcess")
	procCloseHandle                = modKernel32.NewProc("CloseHandle")
	procQueryFullProcessImageNameW = modKernel32.NewProc("QueryFullProcessImageNameW")

	modAdvapi32          = syscall.NewLazyDLL("advapi32.dll")
	procOpenProcessToken = modAdvapi32.NewProc("OpenProcessToken")
)

var transientWindowClasses = map[string]struct{}{
	"Shell_TrayWnd":                {},
	"Shell_SecondaryTrayWnd":       {},
	"NotifyIconOverflowWindow":     {},
	"Progman":                      {},
	"WorkerW":                      {},
	"XamlExplorerHostIslandWindow": {},
	"MultitaskingViewFrame":        {},
	"TaskListThumbnailWnd":         {},
	"ForegroundStaging":            {},
	"Windows.UI.Core.CoreWindow":   {},
}

type keybdInput struct {
	VkCode      uint16
	ScanCode    uint16
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

type mouseInput struct {
	Dx          int32
	Dy          int32
	MouseData   uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

type keybdInputUnion struct {
	Type uint32
	KI   keybdInput
	_    [8]byte
}

type mouseInputUnion struct {
	Type uint32
	MI   mouseInput
}

type rect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type point struct {
	X int32
	Y int32
}

// Compile-time check: Win32 SendInput requires the full INPUT union size
// (40 bytes on amd64, 28 bytes on 386) for both keyboard and mouse events.
var _ [unsafe.Sizeof(mouseInputUnion{})]byte = [unsafe.Sizeof(keybdInputUnion{})]byte{}

type cachedProcessInfo struct {
	appName   string
	access    Access
	expiresAt time.Time
}

// Win32Platform implements InputSender, KeyStateReader, and TargetInspector using Win32 APIs.
type Win32Platform struct {
	selfPID uint32
	selfRID uint32

	cacheMu sync.Mutex
	cache   map[uint32]cachedProcessInfo
}

// NewWin32Platform constructs a Windows platform adapter bound to the current process.
func NewWin32Platform() *Win32Platform {
	p := &Win32Platform{
		selfPID: uint32(os.Getpid()),
		cache:   make(map[uint32]cachedProcessInfo),
	}
	hSelf, _, _ := procGetCurrentProcess.Call()
	if hSelf != 0 {
		if rid, ok := queryIntegrityRID(hSelf); ok {
			p.selfRID = rid
		}
	}
	return p
}

// Down sends a hardware key-down or mouse-button-down event via SendInput.
// Note: Per Microsoft Learn documentation, if input is blocked by UIPI, neither
// the return value nor GetLastError reliably distinguishes UIPI blocking.
func (p *Win32Platform) Down(in Input) error {
	switch in.Kind {
	case KindKey:
		spec, ok := KeyTable[in.Name]
		if !ok {
			return fmt.Errorf("未対応のキーです: %s", in.Name)
		}
		flags := keyEventFScanCode
		if spec.Extended {
			flags |= keyEventFExtendedKey
		}
		return sendKeyInput(spec.ScanCode, flags)
	case KindMouse:
		switch in.Name {
		case "left":
			return sendMouseInput(mouseEventFLeftDown)
		case "right":
			return sendMouseInput(mouseEventFRightDown)
		default:
			return fmt.Errorf("未対応のマウスボタンです: %s", in.Name)
		}
	default:
		return fmt.Errorf("未対応の入力種別です: %s", in.Kind)
	}
}

// Up sends a hardware key-up or mouse-button-up event via SendInput.
func (p *Win32Platform) Up(in Input) error {
	switch in.Kind {
	case KindKey:
		spec, ok := KeyTable[in.Name]
		if !ok {
			return fmt.Errorf("未対応のキーです: %s", in.Name)
		}
		flags := keyEventFScanCode | keyEventFKeyUp
		if spec.Extended {
			flags |= keyEventFExtendedKey
		}
		return sendKeyInput(spec.ScanCode, flags)
	case KindMouse:
		switch in.Name {
		case "left":
			return sendMouseInput(mouseEventFLeftUp)
		case "right":
			return sendMouseInput(mouseEventFRightUp)
		default:
			return fmt.Errorf("未対応のマウスボタンです: %s", in.Name)
		}
	default:
		return fmt.Errorf("未対応の入力種別です: %s", in.Kind)
	}
}

func sendKeyInput(scanCode uint16, flags uint32) error {
	var input keybdInputUnion
	input.Type = inputKeyboard
	input.KI.VkCode = 0 // Ignored when KEYEVENTF_SCANCODE is set.
	input.KI.ScanCode = scanCode
	input.KI.Flags = flags

	sent, _, err := procSendInput.Call(
		uintptr(1),
		uintptr(unsafe.Pointer(&input)),
		unsafe.Sizeof(input),
	)
	if sent == 0 {
		return fmt.Errorf("キー入力の送信に失敗しました: %w", err)
	}
	return nil
}

func sendMouseInput(flags uint32) error {
	var input mouseInputUnion
	input.Type = inputMouse
	input.MI.Flags = flags

	sent, _, err := procSendInput.Call(
		uintptr(1),
		uintptr(unsafe.Pointer(&input)),
		unsafe.Sizeof(input),
	)
	if sent == 0 {
		return fmt.Errorf("マウス入力の送信に失敗しました: %w", err)
	}
	return nil
}

// IsKeyDown checks whether the given virtual key is currently pressed.
// Note: Returns false if UIPI prevents access to an elevated foreground thread.
func (p *Win32Platform) IsKeyDown(vk uint16) bool {
	ret, _, _ := procGetAsyncKeyState.Call(uintptr(vk))
	return (ret & 0x8000) != 0
}

// Foreground returns OS-level facts about the current foreground window.
func (p *Win32Platform) Foreground() WindowInfo {
	hwnd, _, _ := procGetForegroundWindow.Call()
	info := p.inspectHWND(hwnd)
	info.InClientArea = true
	return info
}

// Destination returns OS-level facts about the window that would receive `in`.
func (p *Win32Platform) Destination(in Input) WindowInfo {
	switch in.Kind {
	case KindKey:
		return p.Foreground()
	case KindMouse:
		var pt point
		ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		if ok == 0 {
			return WindowInfo{Access: AccessUnknown}
		}
		hwnd := windowFromPoint(pt)
		info := p.inspectHWND(hwnd)
		if info.RootHWND != 0 {
			info.InClientArea = isPointInClientRect(info.RootHWND, pt)
		}
		return info
	default:
		return WindowInfo{}
	}
}

func (p *Win32Platform) inspectHWND(hwnd uintptr) WindowInfo {
	if hwnd == 0 {
		return WindowInfo{}
	}

	// Check only the top-level GA_ROOT window class so child controls such as
	// UWP's Windows.UI.Core.CoreWindow or Explorer's inner WorkerW are not misclassified.
	root := hwnd
	if r, _, _ := procGetAncestor.Call(hwnd, gaRoot); r != 0 {
		root = r
	}
	transient := isTransientClass(windowClassName(root))

	var pid uint32
	procGetWindowThreadProcessId.Call(root, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return WindowInfo{RootHWND: root, Transient: transient}
	}
	if pid == p.selfPID {
		return WindowInfo{
			PID:      pid,
			RootHWND: root,
			AppName:  "HMaster",
			IsSelf:   true,
			Access:   AccessOK,
		}
	}

	cached := p.lookupProcess(pid)
	return WindowInfo{
		PID:       pid,
		RootHWND:  root,
		AppName:   cached.appName,
		IsSelf:    false,
		Transient: transient,
		Access:    cached.access,
	}
}

func (p *Win32Platform) lookupProcess(pid uint32) cachedProcessInfo {
	now := time.Now()
	p.cacheMu.Lock()
	if info, ok := p.cache[pid]; ok && now.Before(info.expiresAt) {
		p.cacheMu.Unlock()
		return info
	}
	p.cacheMu.Unlock()

	info := p.queryProcess(pid)
	info.expiresAt = now.Add(pidCacheTTL)

	p.cacheMu.Lock()
	if len(p.cache) >= maxPIDCacheEntries {
		p.cache = make(map[uint32]cachedProcessInfo)
	}
	p.cache[pid] = info
	p.cacheMu.Unlock()
	return info
}

func (p *Win32Platform) queryProcess(pid uint32) cachedProcessInfo {
	hProc, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if hProc == 0 {
		// OpenProcess failure can occur for protected games / anti-cheat;
		// classify as AccessUnknown rather than hard-blocking.
		return cachedProcessInfo{access: AccessUnknown}
	}
	defer procCloseHandle.Call(hProc)

	appName := queryProcessAppName(hProc)

	var hToken uintptr
	ok, _, tokErr := procOpenProcessToken.Call(hProc, tokenQuery, uintptr(unsafe.Pointer(&hToken)))
	if ok == 0 {
		if tokErr == syscall.ERROR_ACCESS_DENIED && p.selfRID != 0 && p.selfRID < highIntegrityRID {
			return cachedProcessInfo{appName: appName, access: AccessBlocked}
		}
		return cachedProcessInfo{appName: appName, access: AccessUnknown}
	}
	defer procCloseHandle.Call(hToken)

	rid, ridOK := queryTokenIntegrityRID(hToken)
	if !ridOK {
		return cachedProcessInfo{appName: appName, access: AccessUnknown}
	}
	if p.selfRID != 0 && rid > p.selfRID {
		return cachedProcessInfo{appName: appName, access: AccessBlocked}
	}
	return cachedProcessInfo{appName: appName, access: AccessOK}
}

func queryIntegrityRID(hProc uintptr) (uint32, bool) {
	var hToken uintptr
	ok, _, _ := procOpenProcessToken.Call(hProc, tokenQuery, uintptr(unsafe.Pointer(&hToken)))
	if ok == 0 {
		return 0, false
	}
	defer procCloseHandle.Call(hToken)
	return queryTokenIntegrityRID(hToken)
}

func queryTokenIntegrityRID(hToken uintptr) (uint32, bool) {
	token := windows.Token(hToken)
	var needed uint32
	_ = windows.GetTokenInformation(token, windows.TokenIntegrityLevel, nil, 0, &needed)
	if needed == 0 || needed > 65536 {
		return 0, false
	}
	buf := make([]byte, needed)
	if err := windows.GetTokenInformation(token, windows.TokenIntegrityLevel, &buf[0], needed, &needed); err != nil {
		return 0, false
	}
	tml := (*windows.Tokenmandatorylabel)(unsafe.Pointer(&buf[0]))
	if tml.Label.Sid == nil {
		runtime.KeepAlive(buf)
		return 0, false
	}
	count := tml.Label.Sid.SubAuthorityCount()
	if count == 0 {
		runtime.KeepAlive(buf)
		return 0, false
	}
	rid := tml.Label.Sid.SubAuthority(uint32(count - 1))
	runtime.KeepAlive(buf)
	return rid, true
}

func queryProcessAppName(hProc uintptr) string {
	buf := make([]uint16, 512)
	size := uint32(len(buf))
	ok, _, _ := procQueryFullProcessImageNameW.Call(
		hProc,
		0,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if ok == 0 || size == 0 {
		return ""
	}
	base := filepath.Base(syscall.UTF16ToString(buf[:size]))
	ext := filepath.Ext(base)
	if strings.EqualFold(ext, ".exe") {
		base = strings.TrimSuffix(base, ext)
	}
	return base
}

func windowClassName(hwnd uintptr) string {
	var buf [128]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func isTransientClass(name string) bool {
	_, ok := transientWindowClasses[name]
	return ok
}

func isPointInClientRect(hwnd uintptr, pt point) bool {
	var rc rect
	ok, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	if ok == 0 {
		return false
	}
	tl := point{X: rc.Left, Y: rc.Top}
	br := point{X: rc.Right, Y: rc.Bottom}
	if ok1, _, _ := procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&tl))); ok1 == 0 {
		return false
	}
	if ok2, _, _ := procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&br))); ok2 == 0 {
		return false
	}
	return pt.X >= tl.X && pt.X < br.X && pt.Y >= tl.Y && pt.Y < br.Y
}

func windowFromPoint(pt point) uintptr {
	if unsafe.Sizeof(uintptr(0)) == 8 {
		// Microsoft x64 ABI passes 8-byte POINT structs by value in a single register.
		packed := uintptr(uint32(pt.X)) | (uintptr(uint32(pt.Y)) << 32)
		hwnd, _, _ := procWindowFromPoint.Call(packed)
		return hwnd
	}
	// x86 stdcall passes 8-byte POINT structs as two 32-bit stack arguments.
	hwnd, _, _ := procWindowFromPoint.Call(uintptr(uint32(pt.X)), uintptr(uint32(pt.Y)))
	return hwnd
}
