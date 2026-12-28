package main

import (
	"context"
	"sync"
	"time"

	"github.com/soraminn-zzz/HMaster/internal/macro"

	"github.com/wailsapp/wails/v2/pkg/options"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// App bridges the Wails frontend with the thread-safe macro Engine.
type App struct {
	ctxMu  sync.RWMutex
	ctx    context.Context
	engine *macro.Engine
}

// NewApp constructs an App with the Windows platform adapter and persisted settings.
func NewApp() *App {
	app := &App{}
	sender, keys, inspector := newPlatform()
	cfgPath, _ := macro.DefaultConfigPath()
	app.engine = macro.NewEngine(macro.Options{
		Sender:     sender,
		Keys:       keys,
		Inspector:  inspector,
		OnState:    app.emitState,
		ConfigPath: cfgPath,
	})
	return app
}

func (a *App) startup(ctx context.Context) {
	a.ctxMu.Lock()
	a.ctx = ctx
	a.ctxMu.Unlock()
}

// shutdown stops all active automation and waits up to 2 seconds for every
// pressed key/mouse button to be released and config to be flushed before exiting.
func (a *App) shutdown(ctx context.Context) {
	a.ctxMu.Lock()
	a.ctx = nil
	a.ctxMu.Unlock()

	if err := a.engine.Shutdown(2 * time.Second); err != nil {
		println("Shutdown error:", err.Error())
	}
}

func (a *App) onSecondInstanceLaunch(_ options.SecondInstanceData) {
	a.ctxMu.RLock()
	ctx := a.ctx
	a.ctxMu.RUnlock()
	if ctx == nil {
		return
	}
	wailsRuntime.WindowUnminimise(ctx)
	wailsRuntime.Show(ctx)
}

func (a *App) emitState(snap macro.Snapshot) {
	a.ctxMu.RLock()
	ctx := a.ctx
	a.ctxMu.RUnlock()
	if ctx == nil {
		return
	}
	wailsRuntime.EventsEmit(ctx, "stateChanged", snap)
}

func (a *App) StartRepeat(codeName string, intervalMs int) error {
	return a.engine.StartRepeat(codeName, intervalMs)
}

func (a *App) StartHold(codeName string) error {
	return a.engine.StartHold(codeName)
}

func (a *App) StartMouseRepeat(buttonType string, intervalMs int) error {
	return a.engine.StartMouseRepeat(buttonType, intervalMs)
}

func (a *App) StartMouseHold(buttonType string) error {
	return a.engine.StartMouseHold(buttonType)
}

func (a *App) StopKey(codeName string) {
	a.engine.StopKey(codeName)
}

func (a *App) StopMouse(buttonType string) {
	a.engine.StopMouse(buttonType)
}

func (a *App) StopAll() {
	a.engine.StopAll()
}

func (a *App) SetStopKey(keyName string) error {
	return a.engine.SetStopKey(keyName)
}

func (a *App) SetStartHotkey(keyName string) error {
	return a.engine.SetStartHotkey(keyName)
}

func (a *App) SetFocusGuard(enabled bool) error {
	return a.engine.SetFocusGuard(enabled)
}

func (a *App) GetPreferences() macro.Preferences {
	return a.engine.GetPreferences()
}

func (a *App) UpdatePreferences(prefs macro.Preferences) error {
	return a.engine.UpdatePreferences(prefs)
}

func (a *App) GetState() macro.Snapshot {
	return a.engine.GetState()
}
