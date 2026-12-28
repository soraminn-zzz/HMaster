package macro

import (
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
	dest *WindowInfo // if nil, Destination returns fg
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

func newTestEngine(sender InputSender, keys KeyStateReader, inspector TargetInspector, onState func(Snapshot)) *Engine {
	return NewEngine(Options{
		Sender:             sender,
		Keys:               keys,
		Inspector:          inspector,
		OnState:            onState,
		HoldDuration:       2 * time.Millisecond,
		PollInterval:       2 * time.Millisecond,
		UpRetryCount:       5,
		UpRetryWait:        1 * time.Millisecond,
		CaptureStable:      20 * time.Millisecond,
		SwitchStopDelay:    20 * time.Millisecond,
		TransientStopDelay: 60 * time.Millisecond,
	})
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

	if len(sender.snapshotEvents()) != 0 {
		t.Fatalf("expected 0 events after validation failures, got %d", len(sender.snapshotEvents()))
	}
}

func TestInputMutualExclusionAndKindSeparation(t *testing.T) {
	sender := &fakeSender{}
	eng := newTestEngine(sender, nil, nil, nil)
	defer eng.Shutdown(time.Second)

	if err := eng.StartHold("space"); err != nil {
		t.Fatalf("StartHold failed: %v", err)
	}
	if err := eng.StartRepeat("space", 40); err == nil {
		t.Fatal("expected error when starting repeat on key already held")
	}
	if err := eng.StartRepeat("left", 40); err != nil {
		t.Fatalf("StartRepeat(left arrow) failed: %v", err)
	}
	if err := eng.StartMouseRepeat("left", 40); err != nil {
		t.Fatalf("StartMouseRepeat(left click) failed while left arrow active: %v", err)
	}

	eng.StopAll()
	sender.assertBalanced(t)
}

func TestRepeatAndHoldStrictPairingAndNoPostStopEvents(t *testing.T) {
	sender := &fakeSender{}
	eng := newTestEngine(sender, nil, nil, nil)
	defer eng.Shutdown(time.Second)

	if err := eng.StartRepeat("w", 40); err != nil {
		t.Fatalf("StartRepeat failed: %v", err)
	}
	if err := eng.StartHold("shift"); err != nil {
		t.Fatalf("StartHold failed: %v", err)
	}
	if err := eng.StartMouseRepeat("left", 40); err != nil {
		t.Fatalf("StartMouseRepeat failed: %v", err)
	}

	waitUntil(t, time.Second, func() bool {
		kd, _ := sender.counts(Input{Kind: KindKey, Name: "w"})
		hd, _ := sender.counts(Input{Kind: KindKey, Name: "shift"})
		md, _ := sender.counts(Input{Kind: KindMouse, Name: "left"})
		return kd >= 2 && hd == 1 && md >= 2
	}, "all three workers emit events")

	eng.StopAll()
	sender.assertBalanced(t)

	afterStop := len(sender.snapshotEvents())
	time.Sleep(80 * time.Millisecond)
	if got := len(sender.snapshotEvents()); got != afterStop {
		t.Fatalf("expected no events after StopAll, had %d then %d", afterStop, got)
	}
}

func TestStopThenImmediateRestartOrdering(t *testing.T) {
	sender := &fakeSender{}
	eng := newTestEngine(sender, nil, nil, nil)
	defer eng.Shutdown(time.Second)

	key := Input{Kind: KindKey, Name: "w"}
	for i := 0; i < 40; i++ {
		if err := eng.StartHold("w"); err != nil {
			t.Fatalf("iter %d StartHold: %v", i, err)
		}
		waitUntil(t, time.Second, func() bool {
			d, _ := sender.counts(key)
			return d == i+1
		}, "hold down")
		eng.StopHold()
		d, u := sender.counts(key)
		if d != i+1 || u != i+1 {
			t.Fatalf("iter %d expected (%d,%d), got (%d,%d)", i, i+1, i+1, d, u)
		}
	}
	sender.assertBalanced(t)
}

func TestStopKeyChangeAndPersistence(t *testing.T) {
	sender := &fakeSender{}
	keys := newFakeKeys()
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	eng := NewEngine(Options{
		Sender:       sender,
		Keys:         keys,
		ConfigPath:   cfgPath,
		HoldDuration: 2 * time.Millisecond,
		PollInterval: 2 * time.Millisecond,
	})
	defer eng.Shutdown(time.Second)

	if st := eng.GetState(); st.StopKey != "f8" {
		t.Fatalf("expected default stopKey=f8, got %q", st.StopKey)
	}
	if err := eng.SetStopKey("f10"); err == nil {
		t.Fatal("expected error for unsupported stop key f10")
	}
	if err := eng.SetStopKey("f9"); err != nil {
		t.Fatalf("SetStopKey(f9) failed: %v", err)
	}
	if st := eng.GetState(); st.StopKey != "f9" {
		t.Fatalf("expected stopKey=f9, got %q", st.StopKey)
	}

	if err := eng.StartHold("w"); err != nil {
		t.Fatalf("StartHold failed: %v", err)
	}
	waitUntil(t, time.Second, func() bool {
		d, _ := sender.counts(Input{Kind: KindKey, Name: "w"})
		return d == 1
	}, "hold active")

	// Old default F8 should no longer stop.
	keys.SetDown(StopKeyTable["f8"], true)
	time.Sleep(20 * time.Millisecond)
	if eng.GetState().HoldKey == nil {
		t.Fatal("F8 should not stop when stopKey is F9")
	}
	keys.SetDown(StopKeyTable["f8"], false)

	// New stop key F9 stops all workers.
	keys.SetDown(StopKeyTable["f9"], true)
	waitUntil(t, time.Second, func() bool {
		return eng.GetState().HoldKey == nil
	}, "F9 stops worker")
	sender.assertBalanced(t)

	// Starting while F9 is still pressed is rejected.
	if err := eng.StartHold("w"); err == nil {
		t.Fatal("expected StartHold to be rejected while stop key is pressed")
	}

	// Reload from persisted config confirms F9 was saved.
	loaded := LoadConfig(cfgPath)
	if loaded.StopKey != "f9" {
		t.Fatalf("expected persisted stopKey=f9, got %q", loaded.StopKey)
	}
}

func TestFocusGuardCapturePauseResumeAndSwitchStop(t *testing.T) {
	sender := &fakeSender{}
	inspector := &fakeInspector{}
	clock := newFakeClock()

	// Initially HMaster itself is foreground.
	inspector.SetForeground(WindowInfo{PID: 100, AppName: "HMaster", IsSelf: true, Access: AccessOK})

	eng := NewEngine(Options{
		Sender:             sender,
		Inspector:          inspector,
		HoldDuration:       2 * time.Millisecond,
		PollInterval:       2 * time.Millisecond,
		CaptureStable:      300 * time.Millisecond,
		SwitchStopDelay:    300 * time.Millisecond,
		TransientStopDelay: 1000 * time.Millisecond,
		Now:                clock.Now,
	})
	defer eng.Shutdown(time.Second)

	if err := eng.StartHold("shift"); err != nil {
		t.Fatalf("StartHold failed: %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	if len(sender.snapshotEvents()) != 0 {
		t.Fatal("should not send while HMaster is foreground")
	}

	// Passing over a transient Alt+Tab window must not capture or send.
	inspector.SetForeground(WindowInfo{PID: 200, AppName: "explorer", Transient: true, Access: AccessOK})
	clock.Advance(400 * time.Millisecond)
	time.Sleep(20 * time.Millisecond)
	if st := eng.GetState(); st.TargetApp != "" || len(sender.snapshotEvents()) != 0 {
		t.Fatalf("transient window should not be captured: %+v", st)
	}

	// Switch to Game (PID 300): before 300ms stability, not captured yet.
	inspector.SetForeground(WindowInfo{PID: 300, AppName: "MyGame", Access: AccessOK})
	time.Sleep(15 * time.Millisecond)
	clock.Advance(200 * time.Millisecond)
	time.Sleep(15 * time.Millisecond)
	if st := eng.GetState(); st.TargetApp != "" {
		t.Fatalf("should not capture before 300ms stable, got %q", st.TargetApp)
	}

	// After 300ms stable, Game is captured and Shift Down is sent.
	clock.Advance(150 * time.Millisecond)
	waitUntil(t, time.Second, func() bool {
		d, _ := sender.counts(Input{Kind: KindKey, Name: "shift"})
		return eng.GetState().TargetApp == "MyGame" && d == 1
	}, "game captured and hold down sent")

	// Returning to HMaster releases Shift (Up) without ending session.
	inspector.SetForeground(WindowInfo{PID: 100, AppName: "HMaster", IsSelf: true, Access: AccessOK})
	waitUntil(t, time.Second, func() bool {
		d, u := sender.counts(Input{Kind: KindKey, Name: "shift"})
		return d == 1 && u == 1 && eng.GetState().HoldKey != nil
	}, "returning to HMaster releases held key while keeping session")

	// Returning to Game re-presses Shift (second Down).
	inspector.SetForeground(WindowInfo{PID: 300, AppName: "MyGame", Access: AccessOK})
	waitUntil(t, time.Second, func() bool {
		d, _ := sender.counts(Input{Kind: KindKey, Name: "shift"})
		return d == 2
	}, "returning to game re-presses held key")

	// Switching to Discord (PID 400) immediately releases Shift and stops after 300ms.
	inspector.SetForeground(WindowInfo{PID: 400, AppName: "Discord", Access: AccessOK})
	waitUntil(t, time.Second, func() bool {
		d, u := sender.counts(Input{Kind: KindKey, Name: "shift"})
		return d == 2 && u == 2
	}, "switching away immediately releases held key")

	clock.Advance(350 * time.Millisecond)
	waitUntil(t, time.Second, func() bool {
		st := eng.GetState()
		return st.HoldKey == nil && strings.Contains(st.Notice, "Discord")
	}, "focus guard stops session after 300ms on another app")

	sender.assertBalanced(t)
}

func TestUIPIBlockedStopsEvenWithGuardOffAndFlushesPendingRelease(t *testing.T) {
	sender := &fakeSender{}
	inspector := &fakeInspector{}
	clock := newFakeClock()

	inspector.SetForeground(WindowInfo{PID: 300, AppName: "MyGame", Access: AccessOK})

	cfg := Config{StopKey: "f8", FocusGuard: false}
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

	// Elevated app (Taskmgr) comes to foreground -> stop even though FocusGuard is false.
	inspector.SetForeground(WindowInfo{PID: 500, AppName: "Taskmgr", Access: AccessBlocked})
	waitUntil(t, time.Second, func() bool {
		st := eng.GetState()
		return st.HoldKey == nil && st.UIPIWarning != "" && st.PendingRelease == 1
	}, "UIPI blocked stops worker, keeps warning, and records pendingRelease")

	// Returning to HMaster (AccessOK) flushes pendingRelease (re-sends Up) and keeps warning.
	inspector.SetForeground(WindowInfo{PID: 100, AppName: "HMaster", IsSelf: true, Access: AccessOK})
	waitUntil(t, time.Second, func() bool {
		st := eng.GetState()
		return st.PendingRelease == 0
	}, "pendingRelease flushed once normal window returns")

	if st := eng.GetState(); st.UIPIWarning == "" {
		t.Fatal("UIPI warning should remain visible after returning to HMaster")
	}
	// Down=1, Up=2 (initial best-effort Up during blocked + guaranteed Up after recovery).
	d, u := sender.counts(Input{Kind: KindKey, Name: "ctrl"})
	if d != 1 || u < 2 {
		t.Fatalf("expected Down=1 and recovery Up>=2, got (%d,%d)", d, u)
	}
}

func TestUIPIUnknownWarnsWithoutStopping(t *testing.T) {
	sender := &fakeSender{}
	inspector := &fakeInspector{}
	clock := newFakeClock()

	inspector.SetForeground(WindowInfo{PID: 700, AppName: "ProtectedGame", Access: AccessUnknown})

	eng := NewEngine(Options{
		Sender:        sender,
		Inspector:     inspector,
		HoldDuration:  2 * time.Millisecond,
		PollInterval:  2 * time.Millisecond,
		CaptureStable: 10 * time.Millisecond,
		Now:           clock.Now,
	})
	defer eng.Shutdown(time.Second)

	if err := eng.StartHold("w"); err != nil {
		t.Fatalf("StartHold failed: %v", err)
	}
	time.Sleep(15 * time.Millisecond)
	clock.Advance(20 * time.Millisecond)
	waitUntil(t, time.Second, func() bool {
		st := eng.GetState()
		d, _ := sender.counts(Input{Kind: KindKey, Name: "w"})
		return st.HoldKey != nil && st.UIPIWarning == uipiUnknownWarning && d == 1
	}, "AccessUnknown warns softly without stopping worker")

	eng.StopAll()
	sender.assertBalanced(t)
}

func TestMouseDestinationGuardPausesOnlyDelivery(t *testing.T) {
	sender := &fakeSender{}
	inspector := &fakeInspector{}
	clock := newFakeClock()

	game := WindowInfo{PID: 300, AppName: "MyGame", Access: AccessOK}
	self := WindowInfo{PID: 100, AppName: "HMaster", IsSelf: true, Access: AccessOK}
	inspector.SetForeground(game)
	inspector.SetDestination(&self) // Cursor still over HMaster

	eng := NewEngine(Options{
		Sender:        sender,
		Inspector:     inspector,
		HoldDuration:  2 * time.Millisecond,
		PollInterval:  2 * time.Millisecond,
		CaptureStable: 10 * time.Millisecond,
		Now:           clock.Now,
	})
	defer eng.Shutdown(time.Second)

	if err := eng.StartMouseRepeat("left", 40); err != nil {
		t.Fatalf("StartMouseRepeat failed: %v", err)
	}
	time.Sleep(15 * time.Millisecond)
	clock.Advance(20 * time.Millisecond)
	time.Sleep(25 * time.Millisecond)
	if len(sender.snapshotEvents()) != 0 {
		t.Fatal("mouse repeat must not click while cursor is over HMaster")
	}

	inspector.SetDestination(&game)
	waitUntil(t, time.Second, func() bool {
		d, _ := sender.counts(Input{Kind: KindMouse, Name: "left"})
		return d >= 1
	}, "mouse clicks once cursor enters game")

	eng.StopAll()
	sender.assertBalanced(t)
}

func TestShutdownReleasesKeysAndBlocksNewStartsAndCallbacks(t *testing.T) {
	sender := &fakeSender{}
	var callbackAfterShutdown atomic.Bool
	var shutdownFinished atomic.Bool

	eng := newTestEngine(sender, nil, nil, func(Snapshot) {
		if shutdownFinished.Load() {
			callbackAfterShutdown.Store(true)
		}
	})

	if err := eng.StartHold("shift"); err != nil {
		t.Fatalf("StartHold failed: %v", err)
	}
	waitUntil(t, time.Second, func() bool {
		d, _ := sender.counts(Input{Kind: KindKey, Name: "shift"})
		return d == 1
	}, "shift down before shutdown")

	if err := eng.Shutdown(time.Second); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}
	shutdownFinished.Store(true)

	sender.assertBalanced(t)
	if err := eng.StartRepeat("w", 40); err == nil {
		t.Fatal("expected StartRepeat to fail after Shutdown")
	}
	time.Sleep(20 * time.Millisecond)
	if callbackAfterShutdown.Load() {
		t.Fatal("onState callback was invoked after Shutdown")
	}
}

func TestSenderErrorReapsWorkerAndReportsLastError(t *testing.T) {
	sender := &fakeSender{downErr: errors.New("SendInput error")}
	eng := newTestEngine(sender, nil, nil, nil)
	defer eng.Shutdown(time.Second)

	if err := eng.StartRepeat("w", 40); err != nil {
		t.Fatalf("StartRepeat failed: %v", err)
	}
	waitUntil(t, time.Second, func() bool {
		st := eng.GetState()
		return st.RepeatKey == nil && st.LastError != "" && st.ErrorSeq > 0
	}, "worker reaped with error")
}

func TestUpRetryRecoversOnTransientFailure(t *testing.T) {
	sender := &fakeSender{}
	eng := newTestEngine(&transientUpSender{
		base:       sender,
		failRemain: 3,
		err:        errors.New("transient SendInput error"),
	}, nil, nil, nil)
	defer eng.Shutdown(time.Second)

	if err := eng.StartHold("shift"); err != nil {
		t.Fatalf("StartHold failed: %v", err)
	}
	waitUntil(t, time.Second, func() bool {
		d, _ := sender.counts(Input{Kind: KindKey, Name: "shift"})
		return d == 1
	}, "hold down")

	eng.StopHold()
	sender.assertBalanced(t)
	if st := eng.GetState(); st.LastError != "" {
		t.Fatalf("expected no LastError after retry recovery, got %q", st.LastError)
	}
}

type transientUpSender struct {
	base       *fakeSender
	mu         sync.Mutex
	failRemain int
	err        error
}

func (s *transientUpSender) Down(in Input) error {
	return s.base.Down(in)
}

func (s *transientUpSender) Up(in Input) error {
	s.mu.Lock()
	if s.failRemain > 0 {
		s.failRemain--
		s.mu.Unlock()
		return s.err
	}
	s.mu.Unlock()
	return s.base.Up(in)
}

func TestUpPersistentFailureReportsErrorOnStopHold(t *testing.T) {
	sender := &fakeSender{upErr: errors.New("persistent Up error")}
	eng := newTestEngine(sender, nil, nil, nil)
	defer eng.Shutdown(time.Second)

	if err := eng.StartHold("ctrl"); err != nil {
		t.Fatalf("StartHold failed: %v", err)
	}
	waitUntil(t, time.Second, func() bool {
		d, _ := sender.counts(Input{Kind: KindKey, Name: "ctrl"})
		return d == 1
	}, "hold down")

	eng.StopHold()
	st := eng.GetState()
	if st.LastError == "" || st.ErrorSeq == 0 {
		t.Fatalf("expected LastError and ErrorSeq > 0 after persistent Up failure, got %+v", st)
	}
}

func TestUpPersistentFailureReturnsErrorWithinShutdownTimeout(t *testing.T) {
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
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected Shutdown to return error when Up fails persistently")
	}
	if elapsed >= 500*time.Millisecond {
		t.Fatalf("Shutdown took too long (%v); should finish within retry budget", elapsed)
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
				switch (id + i) % 5 {
				case 0:
					_ = eng.StartRepeat("w", 40)
				case 1:
					_ = eng.StartHold("shift")
				case 2:
					_ = eng.StartMouseRepeat("left", 40)
				case 3:
					eng.StopAll()
				case 4:
					_ = eng.GetState()
				}
			}
		}(g)
	}
	wg.Wait()
	eng.StopAll()
	sender.assertBalanced(t)
}

func TestRepeatDirectUIPIBlockedDuringHoldRecordsPendingRelease(t *testing.T) {
	// H2 regression: even with a very slow monitor poll (5s), if foreground becomes
	// AccessBlocked between Down and Up, releaseTracked detects it directly.
	inspector := &fakeInspector{}
	inspector.SetForeground(WindowInfo{PID: 300, AppName: "MyGame", Access: AccessOK})

	var switched atomic.Bool
	base := &fakeSender{}
	hookSender := &hookedSender{
		base: base,
		onDown: func() {
			if switched.CompareAndSwap(false, true) {
				inspector.SetForeground(WindowInfo{PID: 500, AppName: "Taskmgr", Access: AccessBlocked})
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
	}, "direct Up check records PendingRelease even before monitor reacts")

	// Returning to normal window flushes PendingRelease.
	inspector.SetForeground(WindowInfo{PID: 100, AppName: "HMaster", IsSelf: true, Access: AccessOK})
	waitUntil(t, time.Second, func() bool {
		return eng.GetState().PendingRelease == 0
	}, "PendingRelease cleared after returning to AccessOK window")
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

func TestPendingReleaseFlagResetsAfterTransientPIDZeroRecovery(t *testing.T) {
	// H2 regression: transient PID 0 followed by recovery and normal stop must NOT leave
	// stale w.pendingRelease causing Shutdown to return an error.
	sender := &fakeSender{}
	inspector := &fakeInspector{}
	clock := newFakeClock()

	game := WindowInfo{PID: 300, AppName: "MyGame", Access: AccessOK}
	inspector.SetForeground(game)

	eng := NewEngine(Options{
		Sender:             sender,
		Inspector:          inspector,
		HoldDuration:       2 * time.Millisecond,
		PollInterval:       2 * time.Millisecond,
		CaptureStable:      10 * time.Millisecond,
		TransientStopDelay: 500 * time.Millisecond,
		Now:                clock.Now,
	})

	if err := eng.StartHold("shift"); err != nil {
		t.Fatalf("StartHold failed: %v", err)
	}
	time.Sleep(15 * time.Millisecond)
	clock.Advance(20 * time.Millisecond)
	waitUntil(t, time.Second, func() bool {
		d, _ := sender.counts(Input{Kind: KindKey, Name: "shift"})
		return d == 1
	}, "shift down on game")

	// Brief PID 0 releases Shift (marking pendingRelease on worker transiently), then game returns.
	inspector.SetForeground(WindowInfo{PID: 0, Access: AccessOK})
	waitUntil(t, time.Second, func() bool {
		_, u := sender.counts(Input{Kind: KindKey, Name: "shift"})
		return u == 1
	}, "shift released during brief PID 0")

	inspector.SetForeground(game)
	waitUntil(t, time.Second, func() bool {
		d, _ := sender.counts(Input{Kind: KindKey, Name: "shift"})
		return d == 2
	}, "shift re-pressed when game returns")

	// Normal stop while game is AccessOK overwrites w.pendingRelease = false.
	eng.StopHold()
	if err := eng.Shutdown(time.Second); err != nil {
		t.Fatalf("expected clean Shutdown after recovery, got error: %v", err)
	}
}

func TestMousePendingReleaseWaitsUntilDestinationIsAccessible(t *testing.T) {
	// H2 mouse destination check: foreground is OK, but cursor is over a Blocked window.
	// Recovery Up must wait until Destination(mouse) is no longer Blocked.
	inspector := &fakeInspector{}
	game := WindowInfo{PID: 300, AppName: "MyGame", Access: AccessOK}
	blocked := WindowInfo{PID: 500, AppName: "Taskmgr", Access: AccessBlocked}
	inspector.SetForeground(game)
	inspector.SetDestination(&game)

	var moved atomic.Bool
	base := &fakeSender{}
	hookSender := &hookedSender{
		base: base,
		onDown: func() {
			if moved.CompareAndSwap(false, true) {
				inspector.SetDestination(&blocked)
			}
		},
	}

	eng := NewEngine(Options{
		Sender:        hookSender,
		Inspector:     inspector,
		HoldDuration:  5 * time.Millisecond,
		PollInterval:  3 * time.Millisecond,
		CaptureStable: 5 * time.Millisecond,
	})
	defer eng.Shutdown(time.Second)

	if err := eng.StartMouseRepeat("left", 40); err != nil {
		t.Fatalf("StartMouseRepeat failed: %v", err)
	}
	waitUntil(t, time.Second, func() bool {
		return moved.Load()
	}, "mouse down triggered destination switch to blocked")

	eng.StopMouseRepeat()
	if st := eng.GetState(); st.PendingRelease != 1 {
		t.Fatalf("expected PendingRelease=1 while cursor destination is Blocked, got %d", st.PendingRelease)
	}

	// Still Blocked -> must NOT clear.
	time.Sleep(25 * time.Millisecond)
	if st := eng.GetState(); st.PendingRelease != 1 {
		t.Fatalf("PendingRelease should remain 1 while destination is Blocked, got %d", st.PendingRelease)
	}

	// Move cursor back over accessible window -> PendingRelease flushes to 0.
	inspector.SetDestination(&game)
	waitUntil(t, time.Second, func() bool {
		return eng.GetState().PendingRelease == 0
	}, "mouse PendingRelease clears once cursor leaves Blocked window")
}

func TestTransientTimeoutStopAndGuardOffTargetTracking(t *testing.T) {
	sender := &fakeSender{}
	inspector := &fakeInspector{}
	clock := newFakeClock()

	inspector.SetForeground(WindowInfo{PID: 300, AppName: "GameA", Access: AccessOK})
	eng := NewEngine(Options{
		Sender:             sender,
		Inspector:          inspector,
		HoldDuration:       2 * time.Millisecond,
		PollInterval:       2 * time.Millisecond,
		CaptureStable:      10 * time.Millisecond,
		SwitchStopDelay:    20 * time.Millisecond,
		TransientStopDelay: 100 * time.Millisecond,
		Now:                clock.Now,
	})
	defer eng.Shutdown(time.Second)

	if err := eng.StartHold("w"); err != nil {
		t.Fatalf("StartHold failed: %v", err)
	}
	time.Sleep(15 * time.Millisecond)
	clock.Advance(20 * time.Millisecond)
	waitUntil(t, time.Second, func() bool {
		return eng.GetState().TargetApp == "GameA"
	}, "captured GameA")

	// Disable FocusGuard and switch to GameB -> continues running and tracks GameB.
	if err := eng.SetFocusGuard(false); err != nil {
		t.Fatalf("SetFocusGuard(false) failed: %v", err)
	}
	inspector.SetForeground(WindowInfo{PID: 301, AppName: "GameB", Access: AccessOK})
	waitUntil(t, time.Second, func() bool {
		return eng.GetState().TargetApp == "GameB" && eng.GetState().HoldKey != nil
	}, "guard OFF tracks GameB without stopping")

	// PID 0 lasting >= transientStopDelay stops even with FocusGuard OFF.
	inspector.SetForeground(WindowInfo{PID: 0, Access: AccessOK})
	time.Sleep(15 * time.Millisecond)
	clock.Advance(150 * time.Millisecond)
	waitUntil(t, time.Second, func() bool {
		return eng.GetState().HoldKey == nil && eng.GetState().Notice != ""
	}, "PID 0 timeout stops session even when FocusGuard is OFF")
}
