package macro

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type recordedEvent struct {
	Input Input
	Down  bool
}

type fakeSender struct {
	mu      sync.Mutex
	events  []recordedEvent
	downErr error
	upErr   error
}

func (f *fakeSender) Down(in Input) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.downErr != nil {
		return f.downErr
	}
	f.events = append(f.events, recordedEvent{Input: in, Down: true})
	return nil
}

func (f *fakeSender) Up(in Input) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.upErr != nil {
		return f.upErr
	}
	f.events = append(f.events, recordedEvent{Input: in, Down: false})
	return nil
}

func (f *fakeSender) snapshotEvents() []recordedEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]recordedEvent, len(f.events))
	copy(out, f.events)
	return out
}

func (f *fakeSender) counts(in Input) (downs, ups int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, ev := range f.events {
		if ev.Input != in {
			continue
		}
		if ev.Down {
			downs++
		} else {
			ups++
		}
	}
	return downs, ups
}

func (f *fakeSender) assertBalanced(t *testing.T) {
	t.Helper()
	events := f.snapshotEvents()
	state := make(map[Input]int)
	for i, ev := range events {
		if ev.Down {
			state[ev.Input]++
			if state[ev.Input] > 1 {
				t.Fatalf("event %d: input %+v received consecutive Down without Up", i, ev.Input)
			}
		} else {
			state[ev.Input]--
			if state[ev.Input] < 0 {
				t.Fatalf("event %d: input %+v received Up without matching Down", i, ev.Input)
			}
		}
	}
	for in, count := range state {
		if count != 0 {
			t.Fatalf("input %+v left unbalanced (net=%d)", in, count)
		}
	}
}

type fakeKeys struct {
	mu   sync.Mutex
	down map[uint16]bool
}

func newFakeKeys() *fakeKeys {
	return &fakeKeys{down: make(map[uint16]bool)}
}

func (k *fakeKeys) SetDown(vk uint16, pressed bool) {
	k.mu.Lock()
	k.down[vk] = pressed
	k.mu.Unlock()
}

func (k *fakeKeys) IsKeyDown(vk uint16) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.down[vk]
}

type fakeInspector struct {
	mu   sync.Mutex
	fg   WindowInfo
	dest *WindowInfo
}

func (i *fakeInspector) SetForeground(w WindowInfo) {
	i.mu.Lock()
	i.fg = w
	i.mu.Unlock()
}

func (i *fakeInspector) SetDestination(w *WindowInfo) {
	i.mu.Lock()
	i.dest = w
	i.mu.Unlock()
}

func (i *fakeInspector) Foreground() WindowInfo {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.fg
}

func (i *fakeInspector) Destination(Input) WindowInfo {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.dest != nil {
		return *i.dest
	}
	return i.fg
}

type fakeClock struct {
	mu  sync.Mutex
	cur time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{cur: time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.cur = c.cur.Add(d)
	c.mu.Unlock()
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for: %s", msg)
}

func hasActive(st Snapshot, kind InputKind, key string) bool {
	for _, a := range st.Active {
		if a.Kind == kind && a.Key == key {
			return true
		}
	}
	return false
}

func newTestEngine(sender InputSender, keys KeyStateReader, inspector TargetInspector, onState func(Snapshot)) *Engine {
	return NewEngine(Options{
		Sender:               sender,
		Keys:                 keys,
		Inspector:            inspector,
		OnState:              onState,
		HoldDuration:         2 * time.Millisecond,
		PollInterval:         2 * time.Millisecond,
		IdlePollInterval:     4 * time.Millisecond,
		UpRetryCount:         5,
		UpRetryWait:          1 * time.Millisecond,
		CaptureStable:        20 * time.Millisecond,
		SwitchStopDelay:      20 * time.Millisecond,
		TransientStopDelay:   60 * time.Millisecond,
		AutoStopCooldown:     700 * time.Millisecond,
		HotkeyReleaseTimeout: 2 * time.Second,
		MouseHoldRestore:     150 * time.Millisecond,
		HoldReassertDelay:    200 * time.Millisecond,
		ConfigDebounce:       20 * time.Millisecond,
	})
}

func TestSnapshotSlicesAreNonNilJSONArrays(t *testing.T) {
	sender := &fakeSender{}
	eng := newTestEngine(sender, nil, nil, nil)
	defer eng.Shutdown(time.Second)

	data, err := json.Marshal(eng.GetState())
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	s := string(data)
	if !strings.Contains(s, `"active":[]`) || !strings.Contains(s, `"lastSession":[]`) {
		t.Fatalf("expected non-null empty arrays in Snapshot JSON, got: %s", s)
	}
}

func TestValidation(t *testing.T) {
	sender := &fakeSender{}
	eng := newTestEngine(sender, nil, nil, nil)
	defer eng.Shutdown(time.Second)

	if err := eng.StartRepeat("unknown", 100); err == nil {
		t.Fatal("expected error for unknown key")
	}
	for _, badMs := range []int{-10, 0, 1, 39, MaxIntervalMs + 1} {
		if err := eng.StartRepeat("w", badMs); err == nil {
			t.Fatalf("expected error for intervalMs=%d", badMs)
		}
		if err := eng.StartMouseRepeat("left", badMs); err == nil {
			t.Fatalf("expected error for mouse intervalMs=%d", badMs)
		}
	}
	if err := eng.StartHold("unknown"); err == nil {
		t.Fatal("expected error for unknown hold key")
	}
	if err := eng.StartMouseRepeat("middle", 100); err == nil {
		t.Fatal("expected error for unsupported mouse button")
	}
	if err := eng.StartMouseHold("middle"); err == nil {
		t.Fatal("expected error for unsupported mouse hold button")
	}
	if err := eng.SetStartHotkey("f8"); err == nil {
		t.Fatal("expected error when setting start hotkey to f8 (reserved for stopKey)")
	}

	if len(sender.snapshotEvents()) != 0 {
		t.Fatalf("expected 0 events after validation failures, got %d", len(sender.snapshotEvents()))
	}
}

func TestMultiKeyConcurrentAndCapAtEight(t *testing.T) {
	sender := &fakeSender{}
	eng := newTestEngine(sender, nil, nil, nil)
	defer eng.Shutdown(time.Second)

	// Start 8 concurrent inputs (mix of key hold, key repeat, mouse repeat, mouse hold).
	if err := eng.StartHold("shift"); err != nil {
		t.Fatal(err)
	}
	if err := eng.StartHold("w"); err != nil {
		t.Fatal(err)
	}
	if err := eng.StartRepeat("a", 40); err != nil {
		t.Fatal(err)
	}
	if err := eng.StartRepeat("s", 40); err != nil {
		t.Fatal(err)
	}
	if err := eng.StartRepeat("d", 40); err != nil {
		t.Fatal(err)
	}
	if err := eng.StartRepeat("left", 40); err != nil {
		t.Fatal(err)
	}
	if err := eng.StartMouseRepeat("left", 40); err != nil {
		t.Fatal(err)
	}
	if err := eng.StartMouseHold("right"); err != nil {
		t.Fatal(err)
	}

	// Same input in another mode must still fail.
	if err := eng.StartRepeat("shift", 40); err == nil {
		t.Fatal("expected duplicate input rejection")
	}
	// 9th concurrent input must fail (MaxConcurrentActive == 8).
	if err := eng.StartHold("z"); err == nil {
		t.Fatal("expected error when exceeding MaxConcurrentActive=8")
	}

	if got := len(eng.GetState().Active); got != 8 {
		t.Fatalf("expected 8 active entries, got %d", got)
	}

	// StopKey is idempotent on non-active key.
	eng.StopKey("z")
	eng.StopKey("w")
	if hasActive(eng.GetState(), KindKey, "w") || len(eng.GetState().Active) != 7 {
		t.Fatalf("expected 7 active after StopKey(w), got %d", len(eng.GetState().Active))
	}

	eng.StopAll()
	if len(eng.GetState().Active) != 0 {
		t.Fatal("expected 0 active after StopAll")
	}
	sender.assertBalanced(t)
}

func TestLastSessionUpdateRules(t *testing.T) {
	sender := &fakeSender{}
	eng := newTestEngine(sender, nil, nil, nil)
	defer eng.Shutdown(time.Second)

	// Case 1: Start Shift & W -> Stop W -> Stop Shift => LastSession stays {Shift, W}.
	if err := eng.StartHold("shift"); err != nil {
		t.Fatal(err)
	}
	if err := eng.StartRepeat("w", 120); err != nil {
		t.Fatal(err)
	}
	eng.StopKey("w")
	eng.StopKey("shift")

	ls := eng.GetState().LastSession
	if len(ls) != 2 || ls[0].Key != "shift" || ls[1].Key != "w" || ls[1].IntervalMs != 120 {
		t.Fatalf("Case 1 failed: expected {shift, w(120)}, got %+v", ls)
	}

	// Case 2: Start Shift & W -> Stop W -> StopAll => LastSession becomes {Shift}.
	if err := eng.StartHold("shift"); err != nil {
		t.Fatal(err)
	}
	if err := eng.StartRepeat("w", 120); err != nil {
		t.Fatal(err)
	}
	eng.StopKey("w")
	eng.StopAll()

	ls = eng.GetState().LastSession
	if len(ls) != 1 || ls[0].Key != "shift" {
		t.Fatalf("Case 2 failed: expected {shift}, got %+v", ls)
	}

	// Case 3: Start Shift & W -> Stop W -> Start Z => LastSession becomes {Shift, Z}.
	if err := eng.StartHold("shift"); err != nil {
		t.Fatal(err)
	}
	if err := eng.StartRepeat("w", 120); err != nil {
		t.Fatal(err)
	}
	eng.StopKey("w")
	if err := eng.StartHold("z"); err != nil {
		t.Fatal(err)
	}
	ls = eng.GetState().LastSession
	if len(ls) != 2 || ls[0].Key != "shift" || ls[1].Key != "z" {
		t.Fatalf("Case 3 failed: expected {shift, z}, got %+v", ls)
	}

	eng.StopAll()
	sender.assertBalanced(t)
}

func TestPreferencesPersistAndFlushOnShutdown(t *testing.T) {
	sender := &fakeSender{}
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	eng := NewEngine(Options{
		Sender:         sender,
		ConfigPath:     cfgPath,
		ConfigDebounce: 5 * time.Second, // long debounce to prove Shutdown flushes immediately
	})

	want := Preferences{
		KeyIntervalMs:   150,
		MouseIntervalMs: 80,
		KeyboardMode:    "hold",
		MouseMode:       "hold",
	}
	if err := eng.UpdatePreferences(want); err != nil {
		t.Fatalf("UpdatePreferences failed: %v", err)
	}
	if got := eng.GetPreferences(); got != want {
		t.Fatalf("GetPreferences mismatch: got %+v, want %+v", got, want)
	}

	if err := eng.Shutdown(time.Second); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}
	loaded := LoadConfig(cfgPath)
	if loaded.KeyIntervalMs != 150 || loaded.MouseIntervalMs != 80 || loaded.KeyboardMode != "hold" || loaded.MouseMode != "hold" {
		t.Fatalf("Shutdown did not flush preferences: %+v", loaded)
	}
}

func TestMouseHoldBindsHWNDClientAreaAndRestoresAfter150ms(t *testing.T) {
	sender := &fakeSender{}
	inspector := &fakeInspector{}
	clock := newFakeClock()

	gameClient := WindowInfo{PID: 300, RootHWND: 0x1001, AppName: "MyGame", InClientArea: true, Access: AccessOK}
	gameTitleBar := WindowInfo{PID: 300, RootHWND: 0x1001, AppName: "MyGame", InClientArea: false, Access: AccessOK}
	otherWindow := WindowInfo{PID: 400, RootHWND: 0x2002, AppName: "Explorer", InClientArea: true, Access: AccessOK}

	inspector.SetForeground(gameClient)
	inspector.SetDestination(&gameTitleBar) // Start over title bar -> must NOT press!

	cfg := DefaultConfig()
	cfg.FocusGuard = false // Even with FocusGuard OFF, mouse hold must release outside bound HWND!

	eng := NewEngine(Options{
		Sender:           sender,
		Inspector:        inspector,
		InitialConfig:    &cfg,
		HoldDuration:     2 * time.Millisecond,
		PollInterval:     2 * time.Millisecond,
		CaptureStable:    10 * time.Millisecond,
		MouseHoldRestore: 150 * time.Millisecond,
		Now:              clock.Now,
	})
	defer eng.Shutdown(time.Second)

	if err := eng.StartMouseHold("left"); err != nil {
		t.Fatalf("StartMouseHold failed: %v", err)
	}
	time.Sleep(15 * time.Millisecond)
	clock.Advance(20 * time.Millisecond)
	time.Sleep(20 * time.Millisecond)
	if len(sender.snapshotEvents()) != 0 {
		t.Fatal("mouse hold must not Down on non-client area (title bar)")
	}

	// Move into client area -> binds HWND 0x1001 and sends Down.
	inspector.SetDestination(&gameClient)
	waitUntil(t, time.Second, func() bool {
		d, _ := sender.counts(Input{Kind: KindMouse, Name: "left"})
		return d == 1
	}, "mouse hold Down inside client area")

	// Move cursor over another HWND -> releases immediately even with FocusGuard OFF.
	inspector.SetDestination(&otherWindow)
	waitUntil(t, time.Second, func() bool {
		_, u := sender.counts(Input{Kind: KindMouse, Name: "left"})
		return u == 1
	}, "mouse hold Up when cursor leaves bound HWND")

	// Return to bound HWND -> must wait 150ms stability before re-Down.
	inspector.SetDestination(&gameClient)
	time.Sleep(15 * time.Millisecond)
	clock.Advance(100 * time.Millisecond)
	time.Sleep(15 * time.Millisecond)
	if d, _ := sender.counts(Input{Kind: KindMouse, Name: "left"}); d != 1 {
		t.Fatalf("should not re-Down before 150ms stability, got d=%d", d)
	}

	clock.Advance(60 * time.Millisecond)
	waitUntil(t, time.Second, func() bool {
		d, _ := sender.counts(Input{Kind: KindMouse, Name: "left"})
		return d == 2
	}, "mouse hold re-Down after 150ms stability on bound HWND")

	eng.StopAll()
	sender.assertBalanced(t)
}

func TestHoldReassertsAfterPhysicalRelease(t *testing.T) {
	sender := &fakeSender{}
	keys := newFakeKeys()
	clock := newFakeClock()

	eng := NewEngine(Options{
		Sender:            sender,
		Keys:              keys,
		HoldDuration:      2 * time.Millisecond,
		PollInterval:      2 * time.Millisecond,
		HoldReassertDelay: 200 * time.Millisecond,
		Now:               clock.Now,
	})
	defer eng.Shutdown(time.Second)

	vkW, _ := InputVKCode(Input{Kind: KindKey, Name: "w"})
	if err := eng.StartHold("w"); err != nil {
		t.Fatalf("StartHold failed: %v", err)
	}
	waitUntil(t, time.Second, func() bool {
		d, _ := sender.counts(Input{Kind: KindKey, Name: "w"})
		return d == 1
	}, "initial W Down")

	// Simulate OS reporting W pressed, then user physically releasing W.
	keys.SetDown(vkW, true)
	time.Sleep(15 * time.Millisecond)
	keys.SetDown(vkW, false)
	time.Sleep(15 * time.Millisecond)
	clock.Advance(250 * time.Millisecond)

	waitUntil(t, time.Second, func() bool {
		d, _ := sender.counts(Input{Kind: KindKey, Name: "w"})
		return d == 2
	}, "hold re-asserts Down 200ms after physical release")

	eng.StopAll()
}

func TestStartHotkeyImmediateCaptureReleaseWaitToggleAndCooldown(t *testing.T) {
	sender := &fakeSender{}
	keys := newFakeKeys()
	inspector := &fakeInspector{}
	clock := newFakeClock()

	game := WindowInfo{PID: 300, RootHWND: 0x1001, AppName: "MyGame", InClientArea: true, Access: AccessOK}
	discord := WindowInfo{PID: 400, RootHWND: 0x2002, AppName: "Discord", InClientArea: true, Access: AccessOK}
	inspector.SetForeground(game)

	cfg := DefaultConfig()
	cfg.StartHotkey = "f6"
	cfg.LastSession = []SessionItem{
		{Kind: KindKey, Key: "w", Mode: ModeRepeat, IntervalMs: 40},
		{Kind: KindKey, Key: "shift", Mode: ModeHold},
	}

	eng := NewEngine(Options{
		Sender:               sender,
		Keys:                 keys,
		Inspector:            inspector,
		InitialConfig:        &cfg,
		HoldDuration:         2 * time.Millisecond,
		PollInterval:         2 * time.Millisecond,
		IdlePollInterval:     4 * time.Millisecond,
		CaptureStable:        300 * time.Millisecond,
		SwitchStopDelay:      20 * time.Millisecond,
		AutoStopCooldown:     700 * time.Millisecond,
		HotkeyReleaseTimeout: 2 * time.Second,
		Now:                  clock.Now,
	})
	defer eng.Shutdown(time.Second)

	vkF6 := StartHotkeyTable["f6"]
	vkW, _ := InputVKCode(Input{Kind: KindKey, Name: "w"})

	// User holds W and presses F6 -> arming starts, but nothing fires until BOTH F6 and W are released.
	keys.SetDown(vkW, true)
	keys.SetDown(vkF6, true)
	time.Sleep(25 * time.Millisecond)
	if len(eng.GetState().Active) != 0 || len(sender.snapshotEvents()) != 0 {
		t.Fatal("must wait for F6 and W physical release before starting")
	}

	// Release F6 only -> still waiting for W.
	keys.SetDown(vkF6, false)
	time.Sleep(20 * time.Millisecond)
	if len(eng.GetState().Active) != 0 {
		t.Fatal("must still wait while W is physically held")
	}

	// Release W -> immediate batch start on MyGame without waiting 300ms CaptureStable!
	keys.SetDown(vkW, false)
	waitUntil(t, time.Second, func() bool {
		st := eng.GetState()
		return len(st.Active) == 2 && st.TargetApp == "MyGame"
	}, "hotkey batch starts immediately once keys released")

	// Trigger focus guard auto-stop by switching to Discord.
	inspector.SetForeground(discord)
	time.Sleep(15 * time.Millisecond)
	clock.Advance(30 * time.Millisecond)
	waitUntil(t, time.Second, func() bool {
		return len(eng.GetState().Active) == 0
	}, "auto-stopped on Discord")

	// Pressing F6 within 700ms cooldown after auto-stop must be ignored!
	inspector.SetForeground(game)
	clock.Advance(200 * time.Millisecond)
	keys.SetDown(vkF6, true)
	time.Sleep(20 * time.Millisecond)
	keys.SetDown(vkF6, false)
	time.Sleep(20 * time.Millisecond)
	if len(eng.GetState().Active) != 0 {
		t.Fatal("F6 within 700ms auto-stop cooldown must be ignored")
	}

	// After 700ms cooldown passes, F6 works again.
	clock.Advance(600 * time.Millisecond)
	keys.SetDown(vkF6, true)
	time.Sleep(15 * time.Millisecond)
	keys.SetDown(vkF6, false)
	waitUntil(t, time.Second, func() bool {
		return len(eng.GetState().Active) == 2
	}, "F6 resumes after cooldown expires")

	// Pressing F6 + StopKey (F8) simultaneously -> StopKey wins and consumes F6 edge.
	keys.SetDown(StopKeyTable["f8"], true)
	keys.SetDown(vkF6, true)
	waitUntil(t, time.Second, func() bool {
		return len(eng.GetState().Active) == 0
	}, "StopKey wins when pressed together with F6")
	keys.SetDown(StopKeyTable["f8"], false)
	time.Sleep(25 * time.Millisecond)
	if len(eng.GetState().Active) != 0 {
		t.Fatal("consumed F6 edge must not restart when F8 is released")
	}
	keys.SetDown(vkF6, false)
	sender.assertBalanced(t)
}

func TestStartHotkeyTimesOutIfHeldForTwoSeconds(t *testing.T) {
	sender := &fakeSender{}
	keys := newFakeKeys()
	inspector := &fakeInspector{}
	clock := newFakeClock()

	inspector.SetForeground(WindowInfo{PID: 300, RootHWND: 0x1001, AppName: "MyGame", InClientArea: true, Access: AccessOK})

	cfg := DefaultConfig()
	cfg.StartHotkey = "f6"
	cfg.LastSession = []SessionItem{{Kind: KindKey, Key: "w", Mode: ModeHold}}

	eng := NewEngine(Options{
		Sender:               sender,
		Keys:                 keys,
		Inspector:            inspector,
		InitialConfig:        &cfg,
		HoldDuration:         2 * time.Millisecond,
		PollInterval:         2 * time.Millisecond,
		IdlePollInterval:     4 * time.Millisecond,
		HotkeyReleaseTimeout: 2 * time.Second,
		Now:                  clock.Now,
	})
	defer eng.Shutdown(time.Second)

	vkF6 := StartHotkeyTable["f6"]
	keys.SetDown(vkF6, true)
	time.Sleep(20 * time.Millisecond)
	clock.Advance(2100 * time.Millisecond)

	waitUntil(t, time.Second, func() bool {
		return strings.Contains(eng.GetState().Notice, "中止")
	}, "hotkey arming times out after 2s")
	if len(eng.GetState().Active) != 0 {
		t.Fatal("timed out hotkey arming must not start workers")
	}
}

func TestCtrlHoldWithEscStopKeyEmitsWarning(t *testing.T) {
	sender := &fakeSender{}
	cfg := DefaultConfig()
	cfg.StopKey = "esc"
	eng := NewEngine(Options{
		Sender:        sender,
		InitialConfig: &cfg,
		HoldDuration:  2 * time.Millisecond,
		PollInterval:  2 * time.Millisecond,
	})
	defer eng.Shutdown(time.Second)

	if err := eng.StartHold("ctrl"); err != nil {
		t.Fatal(err)
	}
	if st := eng.GetState(); st.UIPIWarning != ctrlEscComboWarning {
		t.Fatalf("expected ctrl+esc combo warning, got %q", st.UIPIWarning)
	}
	eng.StopAll()
}

func TestUIPIBlockedStopsEvenWithGuardOffAndFlushesPendingRelease(t *testing.T) {
	sender := &fakeSender{}
	inspector := &fakeInspector{}
	clock := newFakeClock()

	inspector.SetForeground(WindowInfo{PID: 300, RootHWND: 0x1001, AppName: "MyGame", InClientArea: true, Access: AccessOK})

	cfg := DefaultConfig()
	cfg.FocusGuard = false
	eng := NewEngine(Options{
		Sender:        sender,
		Inspector:     inspector,
		InitialConfig: &cfg,
		HoldDuration:  2 * time.Millisecond,
		PollInterval:  2 * time.Millisecond,
		CaptureStable: 10 * time.Millisecond,
		Now:           clock.Now,
	})
	defer eng.Shutdown(time.Second)

	if err := eng.StartHold("ctrl"); err != nil {
		t.Fatalf("StartHold failed: %v", err)
	}
	time.Sleep(15 * time.Millisecond)
	clock.Advance(20 * time.Millisecond)
	waitUntil(t, time.Second, func() bool {
		d, _ := sender.counts(Input{Kind: KindKey, Name: "ctrl"})
		return d == 1
	}, "hold active on game")

	inspector.SetForeground(WindowInfo{PID: 500, RootHWND: 0x5000, AppName: "Taskmgr", Access: AccessBlocked})
	waitUntil(t, time.Second, func() bool {
		st := eng.GetState()
		return len(st.Active) == 0 && st.UIPIWarning != "" && st.PendingRelease == 1
	}, "UIPI blocked stops worker and records pendingRelease")

	// While PendingRelease has ctrl, starting ctrl again is rejected.
	if err := eng.StartHold("ctrl"); err == nil {
		t.Fatal("expected StartHold(ctrl) to be rejected while ctrl is in pendingRelease")
	}

	inspector.SetForeground(WindowInfo{PID: 100, RootHWND: 0x100, AppName: "HMaster", IsSelf: true, Access: AccessOK})
	waitUntil(t, time.Second, func() bool {
		return eng.GetState().PendingRelease == 0
	}, "pendingRelease flushed once normal window returns")
}

func TestRepeatDirectUIPIBlockedDuringHoldRecordsPendingRelease(t *testing.T) {
	inspector := &fakeInspector{}
	inspector.SetForeground(WindowInfo{PID: 300, RootHWND: 0x1001, AppName: "MyGame", InClientArea: true, Access: AccessOK})

	var switched atomic.Bool
	base := &fakeSender{}
	hookSender := &hookedSender{
		base: base,
		onDown: func() {
			if switched.CompareAndSwap(false, true) {
				inspector.SetForeground(WindowInfo{PID: 500, RootHWND: 0x5000, AppName: "Taskmgr", Access: AccessBlocked})
			}
		},
	}

	eng := NewEngine(Options{
		Sender:        hookSender,
		Inspector:     inspector,
		HoldDuration:  5 * time.Millisecond,
		PollInterval:  10 * time.Millisecond,
		CaptureStable: 5 * time.Millisecond,
	})
	defer eng.Shutdown(time.Second)

	if err := eng.StartRepeat("w", 40); err != nil {
		t.Fatalf("StartRepeat failed: %v", err)
	}
	waitUntil(t, time.Second, func() bool {
		return switched.Load() && eng.GetState().PendingRelease == 1
	}, "direct Up check records PendingRelease")

	inspector.SetForeground(WindowInfo{PID: 100, RootHWND: 0x100, AppName: "HMaster", IsSelf: true, Access: AccessOK})
	waitUntil(t, time.Second, func() bool {
		return eng.GetState().PendingRelease == 0
	}, "PendingRelease cleared")
}

type hookedSender struct {
	base   *fakeSender
	onDown func()
}

func (s *hookedSender) Down(in Input) error {
	err := s.base.Down(in)
	if err == nil && s.onDown != nil {
		s.onDown()
	}
	return err
}

func (s *hookedSender) Up(in Input) error {
	return s.base.Up(in)
}

func TestUpRetryAndShutdownFailure(t *testing.T) {
	sender := &fakeSender{upErr: errors.New("persistent Up error")}
	eng := newTestEngine(sender, nil, nil, nil)

	if err := eng.StartHold("ctrl"); err != nil {
		t.Fatalf("StartHold failed: %v", err)
	}
	waitUntil(t, time.Second, func() bool {
		d, _ := sender.counts(Input{Kind: KindKey, Name: "ctrl"})
		return d == 1
	}, "hold down")

	start := time.Now()
	err := eng.Shutdown(500 * time.Millisecond)
	if err == nil || time.Since(start) >= 500*time.Millisecond {
		t.Fatalf("expected timely error from Shutdown on persistent Up failure, err=%v", err)
	}
}

func TestConcurrentStartStopStressRace(t *testing.T) {
	sender := &fakeSender{}
	keys := newFakeKeys()
	var lastSeq atomic.Uint64

	eng := newTestEngine(sender, keys, nil, func(s Snapshot) {
		for {
			cur := lastSeq.Load()
			if s.Seq <= cur || lastSeq.CompareAndSwap(cur, s.Seq) {
				return
			}
		}
	})
	defer eng.Shutdown(time.Second)

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				switch (id + i) % 6 {
				case 0:
					_ = eng.StartRepeat("w", 40)
				case 1:
					_ = eng.StartHold("shift")
				case 2:
					_ = eng.StartMouseRepeat("left", 40)
				case 3:
					_ = eng.StartMouseHold("right")
				case 4:
					eng.StopAll()
				case 5:
					_ = eng.GetState()
				}
			}
		}(g)
	}
	wg.Wait()
	eng.StopAll()
	sender.assertBalanced(t)
}

func TestMouseHoldIgnoresOtherWindowUntilCursorEntersForegroundApp(t *testing.T) {
	// High regression: foreground is Game (PID 300), cursor is over Browser (PID 400) on another monitor.
	// Must NOT bind or press on Browser; binds only when cursor moves into PID 300 client area.
	sender := &fakeSender{}
	inspector := &fakeInspector{}
	clock := newFakeClock()

	game := WindowInfo{PID: 300, RootHWND: 0x1001, AppName: "MyGame", InClientArea: true, Access: AccessOK}
	browser := WindowInfo{PID: 400, RootHWND: 0x2002, AppName: "Browser", InClientArea: true, Access: AccessOK}
	inspector.SetForeground(game)
	inspector.SetDestination(&browser)

	eng := NewEngine(Options{
		Sender:        sender,
		Inspector:     inspector,
		HoldDuration:  2 * time.Millisecond,
		PollInterval:  2 * time.Millisecond,
		CaptureStable: 10 * time.Millisecond,
		Now:           clock.Now,
	})
	defer eng.Shutdown(time.Second)

	if err := eng.StartMouseHold("left"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(15 * time.Millisecond)
	clock.Advance(20 * time.Millisecond)
	time.Sleep(25 * time.Millisecond)
	if d, _ := sender.counts(Input{Kind: KindMouse, Name: "left"}); d != 0 {
		t.Fatalf("expected 0 Down while cursor is over non-foreground PID 400, got %d", d)
	}

	inspector.SetDestination(&game)
	waitUntil(t, time.Second, func() bool {
		d, _ := sender.counts(Input{Kind: KindMouse, Name: "left"})
		return d == 1
	}, "mouse hold binds once cursor enters foreground PID 300")

	eng.StopAll()
	sender.assertBalanced(t)
}

func TestStartHotkeyCancelBySecondPressAndWindowSwitch(t *testing.T) {
	sender := &fakeSender{}
	keys := newFakeKeys()
	inspector := &fakeInspector{}
	clock := newFakeClock()

	game := WindowInfo{PID: 300, RootHWND: 0x1001, AppName: "MyGame", InClientArea: true, Access: AccessOK}
	other := WindowInfo{PID: 400, RootHWND: 0x2002, AppName: "Other", InClientArea: true, Access: AccessOK}
	inspector.SetForeground(game)

	cfg := DefaultConfig()
	cfg.StartHotkey = "f6"
	cfg.LastSession = []SessionItem{{Kind: KindKey, Key: "w", Mode: ModeHold}}

	eng := NewEngine(Options{
		Sender:           sender,
		Keys:             keys,
		Inspector:        inspector,
		InitialConfig:    &cfg,
		HoldDuration:     2 * time.Millisecond,
		PollInterval:     2 * time.Millisecond,
		IdlePollInterval: 4 * time.Millisecond,
		Now:              clock.Now,
	})
	defer eng.Shutdown(time.Second)

	vkF6 := StartHotkeyTable["f6"]
	vkW, _ := InputVKCode(Input{Kind: KindKey, Name: "w"})

	// 1) Second press of F6 while W is still held cancels arming.
	keys.SetDown(vkW, true)
	keys.SetDown(vkF6, true)
	time.Sleep(15 * time.Millisecond)
	keys.SetDown(vkF6, false)
	time.Sleep(15 * time.Millisecond)
	keys.SetDown(vkF6, true)
	waitUntil(t, time.Second, func() bool {
		return strings.Contains(eng.GetState().Notice, "中止")
	}, "second F6 cancels arming")
	keys.SetDown(vkF6, false)
	keys.SetDown(vkW, false)
	time.Sleep(20 * time.Millisecond)
	if len(eng.GetState().Active) != 0 {
		t.Fatal("canceled arming must not start workers")
	}

	// 2) Switching foreground window while waiting for release cancels arming.
	keys.SetDown(vkW, true)
	keys.SetDown(vkF6, true)
	time.Sleep(15 * time.Millisecond)
	keys.SetDown(vkF6, false)
	inspector.SetForeground(other)
	waitUntil(t, time.Second, func() bool {
		return strings.Contains(eng.GetState().Notice, "切り替わった")
	}, "window switch cancels arming")
	keys.SetDown(vkW, false)
	time.Sleep(20 * time.Millisecond)
	if len(eng.GetState().Active) != 0 {
		t.Fatal("window-switched arming must not start workers")
	}
}

func TestStartHotkeyFromSelfUsesNormalCaptureAndPersistsLastSessionOnShutdown(t *testing.T) {
	sender := &fakeSender{}
	keys := newFakeKeys()
	inspector := &fakeInspector{}
	clock := newFakeClock()
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	self := WindowInfo{PID: 100, RootHWND: 0x100, AppName: "HMaster", IsSelf: true, Access: AccessOK}
	game := WindowInfo{PID: 300, RootHWND: 0x1001, AppName: "MyGame", InClientArea: true, Access: AccessOK}
	inspector.SetForeground(self)

	wantSession := []SessionItem{
		{Kind: KindKey, Key: "shift", Mode: ModeHold},
		{Kind: KindKey, Key: "z", Mode: ModeRepeat, IntervalMs: 80},
	}
	cfg := DefaultConfig()
	cfg.StartHotkey = "f6"
	cfg.LastSession = wantSession
	if err := SaveConfig(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}

	eng := NewEngine(Options{
		Sender:           sender,
		Keys:             keys,
		Inspector:        inspector,
		ConfigPath:       cfgPath,
		HoldDuration:     2 * time.Millisecond,
		PollInterval:     2 * time.Millisecond,
		IdlePollInterval: 4 * time.Millisecond,
		CaptureStable:    30 * time.Millisecond,
		ConfigDebounce:   5 * time.Second,
		Now:              clock.Now,
	})

	// Press F6 while HMaster itself is foreground -> starts in waiting state (not sending yet).
	vkF6 := StartHotkeyTable["f6"]
	keys.SetDown(vkF6, true)
	time.Sleep(15 * time.Millisecond)
	keys.SetDown(vkF6, false)
	waitUntil(t, time.Second, func() bool {
		return len(eng.GetState().Active) == 2 && eng.GetState().TargetApp == ""
	}, "fromSelf hotkey starts in waiting state")
	if len(sender.snapshotEvents()) != 0 {
		t.Fatal("must not send while HMaster is foreground")
	}

	// Switch to game and wait CaptureStable -> captures game and begins sending.
	inspector.SetForeground(game)
	time.Sleep(15 * time.Millisecond)
	clock.Advance(40 * time.Millisecond)
	waitUntil(t, time.Second, func() bool {
		return eng.GetState().TargetApp == "MyGame"
	}, "fromSelf session captures game after stability delay")

	// LastSession must remain unchanged by hotkey resume.
	if got := eng.GetState().LastSession; len(got) != 2 || got[0].Key != "shift" || got[1].Key != "z" {
		t.Fatalf("LastSession should be preserved, got %+v", got)
	}

	// Shutdown flushes LastSession to config.json.
	if err := eng.Shutdown(time.Second); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}
	reloaded := LoadConfig(cfgPath)
	if len(reloaded.LastSession) != 2 || reloaded.LastSession[0].Key != "shift" || reloaded.LastSession[1].Key != "z" {
		t.Fatalf("LastSession not persisted after Shutdown: %+v", reloaded.LastSession)
	}
}
