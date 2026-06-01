package main

import (
	"syscall"
	"unsafe"
)

var (
	modUser32     = syscall.NewLazyDLL("user32.dll")
	ProcSendInput = modUser32.NewProc("SendInput")
)

type KEYBDINPUT struct {
	VkCode      uint16
	ScanCode    uint16
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

type INPUT struct {
	Type uint32
	KI   KEYBDINPUT
	_    [8]byte
}

func SimulateKeyDown(scanCode uint16) {
	var input INPUT
	input.Type = 1
	input.KI.ScanCode = scanCode
	input.KI.Flags = 0x0008
	_, _, _ = ProcSendInput.Call(
		uintptr(1),
		uintptr(unsafe.Pointer(&input)),
		uintptr(unsafe.Sizeof(input)),
	)
}

func SimulateKeyUp(scanCode uint16) {
	var input INPUT
	input.Type = 1
	input.KI.ScanCode = scanCode
	input.KI.Flags = 0x0008 | 0x0002
	_, _, _ = ProcSendInput.Call(
		uintptr(1),
		uintptr(unsafe.Pointer(&input)),
		uintptr(unsafe.Sizeof(input)),
	)
}
