package main

import (
	"context"
	"runtime"
	"time"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// App struct
type App struct {
	ctx               context.Context
	cancelRepeat      context.CancelFunc
	cancelHold        context.CancelFunc
	cancelMouseRepeat context.CancelFunc
}
type KeyInfo struct {
	ScanCode uint16
	VKCode   uint16
}

var keyScanCode = map[string]KeyInfo{
	"space": {0x39, 0x20},
	"enter": {0x1C, 0x0D},
	"shift": {0x2A, 0xA0},
	"ctrl":  {0x1D, 0xA2},

	"w": {0x11, 0x57},
	"a": {0x1E, 0x41},
	"s": {0x1F, 0x53},
	"d": {0x20, 0x44},

	"z": {0x2C, 0x5A},
	"x": {0x2D, 0x58},
	"c": {0x2E, 0x43},

	"up":    {0x48, 0x26},
	"down":  {0x50, 0x28},
	"left":  {0x4B, 0x25},
	"right": {0x4D, 0x27},
}

func NewApp() *App {
	return &App{}
}

// startup is called when the app starts. The context is saved
// so we can call the runtime methods
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
}

func (a *App) StartRepeat(codeName string, intervalMs int) {
	if a.cancelRepeat != nil {
		return
	}

	println("Start Repeat")
	keyInfo, exists := keyScanCode[codeName]
	if !exists {
		println("Key not found")
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.cancelRepeat = cancel

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		for {
			select {
			case <-ctx.Done():
				println("Stop Repeat")
				return
			case <-time.After(time.Duration(intervalMs) * time.Millisecond):
				println("Repeat Now")
				SimulateKeyDown(keyInfo)
				time.Sleep(20 * time.Millisecond)
				SimulateKeyUp(keyInfo)
			}
		}
	}()

	go func() {
		for {
			select {
			case <-ctx.Done():
				println("Stop Key Repeat")
				return
			default:
				if GetAsyncKeyState(0x1B) {
					a.StopAll()
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
	}()
}

func (a *App) StartHold(codeName string) {
	if a.cancelHold != nil {
		return
	}
	println("Start Hold")
	keyInfo, exists := keyScanCode[codeName]
	if !exists {
		println("Key not found")
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.cancelHold = cancel

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		SimulateKeyDown(keyInfo)
		<-ctx.Done()
		println("Stop Hold")
		SimulateKeyUp(keyInfo)
	}()

	go func() {
		for {
			select {
			case <-ctx.Done():
				println("Stop Key Hold")
				return
			default:
				if GetAsyncKeyState(0x1B) {
					a.StopAll()
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
	}()
}

func (a *App) StartMouseRepeat(buttonType string, intervalMs int) {
	if a.cancelMouseRepeat != nil {
		return
	}
	println("Start Mouse Repeat")
	if buttonType != "left" && buttonType != "right" {
		println("Button type not found")
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.cancelMouseRepeat = cancel

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		for {
			select {
			case <-ctx.Done():
				println("Stop Mouse Repeat")
				return
			case <-time.After(time.Duration(intervalMs) * time.Millisecond):
				println("Mouse Repeat Now")
				if buttonType == "left" {
					SimulateMouseClick(0x0002, 0x0004)
				} else if buttonType == "right" {
					SimulateMouseClick(0x0008, 0x0010)
				}
			}
		}
	}()

	go func() {
		for {
			select {
			case <-ctx.Done():
				println("Stop Mouse Repeat")
				return
			default:
				if GetAsyncKeyState(0x1B) {
					a.StopAll()
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
	}()
}

func (a *App) StopRepeat() {
	if a.cancelRepeat != nil {
		a.cancelRepeat()
		a.cancelRepeat = nil
	}
}

func (a *App) StopHold() {
	if a.cancelHold != nil {
		a.cancelHold()
		a.cancelHold = nil
	}
}

func (a *App) StopMouseRepeat() {
	if a.cancelMouseRepeat != nil {
		a.cancelMouseRepeat()
		a.cancelMouseRepeat = nil
	}
}

func (a *App) StopAll() {
	a.StopRepeat()
	a.StopHold()
	a.StopMouseRepeat()
	wailsRuntime.EventsEmit(a.ctx, "stopAll")
	println("Stop All")
}
