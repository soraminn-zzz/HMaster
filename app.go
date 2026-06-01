package main

import (
	"context"
	"runtime"
	"time"
)

// App struct
type App struct {
	ctx          context.Context
	cancelRepeat context.CancelFunc
	cancelHold   context.CancelFunc
}

var keyScanCode = map[string]uint16{
	"a":     0x1E,
	"b":     0x30,
	"space": 0x39,
	"enter": 0x1c,
	"shift": 0x2A,
	"ctrl":  0x1D,
}

func NewApp() *App {
	return &App{}
}

// startup is called when the app starts. The context is saved
// so we can call the runtime methods
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
}

func (a *App) StartRepeat(codeName string) {
	if a.cancelRepeat != nil {
		return
	}

	println("Start Repeat")
	scanCode, exists := keyScanCode[codeName]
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
			case <-time.After(3 * time.Second):
				println("Repeat Now")
				SimulateKeyDown(scanCode)
				SimulateKeyUp(scanCode)
			}
		}
	}()
}

func (a *App) StartHold(codeName string) {
	if a.cancelHold != nil {
		return
	}
	println("Start Hold")
	scanCode, exists := keyScanCode[codeName]
	if !exists {
		println("Key not found")
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.cancelHold = cancel

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		SimulateKeyDown(scanCode)
		<-ctx.Done()
		println("Stop Hold")
		SimulateKeyUp(scanCode)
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
