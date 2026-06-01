package main

import (
	"syscall"
	"time"
	"unsafe"
)

var (
	modUser32            = syscall.NewLazyDLL("user32.dll")
	ProcSendInput        = modUser32.NewProc("SendInput")
	procGetAsyncKeyState = modUser32.NewProc("GetAsyncKeyState")
)

type KEYBDINPUT struct {
	VkCode      uint16
	ScanCode    uint16
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

type MOUSEINPUT struct {
	Dx, Dy, MouseData uint32
	Flags             uint32
	Time              uint32
	DwExtraInfo       uintptr
}

type KEYBD_INPUT struct {
	Type uint32
	KI   KEYBDINPUT
	_    [8]byte
}

type MOUSE_INPUT struct {
	Type uint32
	MI   MOUSEINPUT
}

func SimulateKeyDown(keyInfo KeyInfo) {
	var input KEYBD_INPUT
	input.Type = 1
	input.KI.ScanCode = keyInfo.ScanCode
	input.KI.VkCode = keyInfo.VKCode
	input.KI.Flags = 0x0008
	_, _, _ = ProcSendInput.Call(
		uintptr(1),
		uintptr(unsafe.Pointer(&input)),
		uintptr(unsafe.Sizeof(input)),
	)
}

func SimulateKeyUp(keyInfo KeyInfo) {
	var input KEYBD_INPUT
	input.Type = 1
	input.KI.ScanCode = keyInfo.ScanCode
	input.KI.VkCode = keyInfo.VKCode
	input.KI.Flags = 0x0008 | 0x0002
	_, _, _ = ProcSendInput.Call(
		uintptr(1),
		uintptr(unsafe.Pointer(&input)),
		uintptr(unsafe.Sizeof(input)),
	)
}

func SimulateMouseClick(downFlags uint32, upFlags uint32) {
	var input MOUSE_INPUT
	input.Type = 0
	input.MI.Dx = 0
	input.MI.Dy = 0
	input.MI.MouseData = 0

	input.MI.Flags = downFlags
	_, _, _ = ProcSendInput.Call(
		uintptr(1),
		uintptr(unsafe.Pointer(&input)),
		uintptr(unsafe.Sizeof(input)),
	)

	time.Sleep(20 * time.Millisecond)

	input.MI.Flags = upFlags
	_, _, _ = ProcSendInput.Call(
		uintptr(1),
		uintptr(unsafe.Pointer(&input)),
		uintptr(unsafe.Sizeof(input)),
	)
}

func GetAsyncKeyState(v uint16) bool {
	ret, _, _ := procGetAsyncKeyState.Call(uintptr(v))
	return (ret & 0x8000) != 0
}
