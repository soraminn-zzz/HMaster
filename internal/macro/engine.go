package macro

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	uipiBlockedWarning = "前面のアプリは管理者権限で動いているため、操作を送れません。HMaster を閉じ、「管理者として実行」で開き直してください"
	uipiUnknownWarning = "このアプリには操作や停止キーが届かないことがあります"
)

// Options configures an Engine instance. Zero values fall back to safe defaults.
type Options struct {
	Sender             InputSender
	Keys               KeyStateReader
	Inspector          TargetInspector
	OnState            func(Snapshot)
	ConfigPath         string
	InitialConfig      *Config
	HoldDuration       time.Duration
	PollInterval       time.Duration
	UpRetryCount       int
	UpRetryWait        time.Duration
	CaptureStable      time.Duration
	SwitchStopDelay    time.Duration
	TransientStopDelay time.Duration
	Now                func() time.Time
}

type worker struct {
	input          Input
	mode           Mode
	cancel         context.CancelFunc
	done           chan struct{}
	err            error // written only before close(done), read only after <-done
	pendingRelease bool  // written only before close(done), read only after <-done
	waitingTgt     atomic.Bool
}

// Engine manages key/mouse automation workers with strict Down/Up pairing,
// input-level mutual exclusion, UIPI detection, focus guard, and deadlock-free shutdown.
type Engine struct {
	sender             InputSender
	keys               KeyStateReader
	inspector          TargetInspector
	onState            func(Snapshot)
	configPath         string
	holdDuration       time.Duration
	pollInterval       time.Duration
	upRetryCount       int
	upRetryWait        time.Duration
	captureStable      time.Duration
	switchStopDelay    time.Duration
	transientStopDelay time.Duration
	now                func() time.Time

	// Atomic mirrors read by worker goroutines without acquiring e.mu.
	stopKeyVK atomic.Uint32
	fgAllowed atomic.Bool

	saveMu sync.Mutex

	mu               sync.Mutex
	workers          map[Input]*worker
	pendingRelease   map[Input]struct{}
	stopKey          string
	focusGuard       bool
	targetPID        uint32
	targetApp        string
	warnedUnknownPID uint32
	seq              uint64
	uipiWarning      string
	warningSeq       uint64
	notice           string
	noticeKind       string
	noticeSeq        uint64
	lastError        string
	errorSeq         uint64
	shuttingDown     bool
	monitorGen       uint64
	monitorCancel    context.CancelFunc
	monitorDone      chan struct{}

	notifyCh     chan struct{}
	notifierStop chan struct{}
	notifierDone chan struct{}
	closeOnce    sync.Once
}

// NewEngine creates a new macro Engine.
func NewEngine(opts Options) *Engine {
	hold := opts.HoldDuration
	if hold <= 0 {
		hold = DefaultHoldDuration
	}
	poll := opts.PollInterval
	if poll <= 0 {
		poll = DefaultPollInterval
	}
	upRetryCount := opts.UpRetryCount
	if upRetryCount <= 0 {
		upRetryCount = DefaultUpRetryCount
	}
	upRetryWait := opts.UpRetryWait
	if upRetryWait <= 0 {
		upRetryWait = DefaultUpRetryWait
	}
	captureStable := opts.CaptureStable
	if captureStable <= 0 {
		captureStable = DefaultCaptureStable
	}
	switchStopDelay := opts.SwitchStopDelay
	if switchStopDelay <= 0 {
		switchStopDelay = DefaultSwitchStopDelay
	}
	transientStopDelay := opts.TransientStopDelay
	if transientStopDelay <= 0 {
		transientStopDelay = DefaultTransientStopDelay
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	cfg := DefaultConfig()
	if opts.InitialConfig != nil {
		cfg = *opts.InitialConfig
		if !IsValidStopKey(cfg.StopKey) {
			cfg.StopKey = DefaultStopKey
		}
	} else if opts.ConfigPath != "" {
		cfg = LoadConfig(opts.ConfigPath)
	}

	e := &Engine{
		sender:             opts.Sender,
		keys:               opts.Keys,
		inspector:          opts.Inspector,
		onState:            opts.OnState,
		configPath:         opts.ConfigPath,
		holdDuration:       hold,
		pollInterval:       poll,
		upRetryCount:       upRetryCount,
		upRetryWait:        upRetryWait,
		captureStable:      captureStable,
		switchStopDelay:    switchStopDelay,
		transientStopDelay: transientStopDelay,
		now:                nowFn,
		workers:            make(map[Input]*worker),
		pendingRelease:     make(map[Input]struct{}),
		stopKey:            cfg.StopKey,
		focusGuard:         cfg.FocusGuard,
		notifyCh:           make(chan struct{}, 1),
		notifierStop:       make(chan struct{}),
		notifierDone:       make(chan struct{}),
	}
	e.stopKeyVK.Store(uint32(StopKeyTable[cfg.StopKey]))
	if opts.Inspector == nil {
		e.fgAllowed.Store(true)
	}

	go e.runNotifier()
	return e
}

func (e *Engine) runNotifier() {
	defer close(e.notifierDone)
	for {
		select {
		case <-e.notifierStop:
			return
		case <-e.notifyCh:
			e.emitCurrentState()
		}
	}
}

func (e *Engine) triggerAsyncNotify() {
	select {
	case e.notifyCh <- struct{}{}:
	default:
	}
}

func (e *Engine) emitCurrentState() {
	e.mu.Lock()
	if e.shuttingDown || e.onState == nil {
		e.mu.Unlock()
		return
	}
	snap := e.snapshotLocked()
	cb := e.onState
	e.mu.Unlock()
	cb(snap)
}

// GetState returns the current Engine snapshot (without advancing Seq).
func (e *Engine) GetState() Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.buildSnapshotLocked(e.seq)
}

func (e *Engine) snapshotLocked() Snapshot {
	e.seq++
	return e.buildSnapshotLocked(e.seq)
}

func (e *Engine) buildSnapshotLocked(seq uint64) Snapshot {
	snap := Snapshot{
		Seq:            seq,
		TargetApp:      e.targetApp,
		StopKey:        e.stopKey,
		FocusGuard:     e.focusGuard,
		UIPIWarning:    e.uipiWarning,
		WarningSeq:     e.warningSeq,
		Notice:         e.notice,
		NoticeKind:     e.noticeKind,
		NoticeSeq:      e.noticeSeq,
		LastError:      e.lastError,
		ErrorSeq:       e.errorSeq,
		PendingRelease: len(e.pendingRelease),
	}
	for _, w := range e.workers {
		entry := &ActiveEntry{
			Key:           w.input.Name,
			WaitingTarget: w.waitingTgt.Load(),
		}
		switch {
		case w.input.Kind == KindKey && w.mode == ModeRepeat:
			snap.RepeatKey = entry
		case w.input.Kind == KindKey && w.mode == ModeHold:
			snap.HoldKey = entry
		case w.input.Kind == KindMouse && w.mode == ModeRepeat:
			snap.MouseClick = entry
		}
	}
	return snap
}

func (e *Engine) recordErrorLocked(err error) {
	if err == nil {
		return
	}
	e.lastError = err.Error()
	e.errorSeq++
}

func (e *Engine) recordWarningLocked(msg string) {
	if msg == "" {
		return
	}
	e.uipiWarning = msg
	e.warningSeq++
}

func (e *Engine) recordNoticeLocked(kind, msg string) {
	if msg == "" {
		return
	}
	e.noticeKind = kind
	e.notice = msg
	e.noticeSeq++
}

func (e *Engine) persistConfig(cfg Config) error {
	if e.configPath == "" {
		return nil
	}
	e.saveMu.Lock()
	defer e.saveMu.Unlock()
	return SaveConfig(e.configPath, cfg)
}

// SetStopKey updates the emergency stop key and persists it.
func (e *Engine) SetStopKey(keyName string) error {
	name := strings.ToLower(strings.TrimSpace(keyName))
	vk, ok := StopKeyTable[name]
	if !ok {
		return fmt.Errorf("未対応の停止キーです: %s", keyName)
	}
	if _, collides := KeyTable[name]; collides {
		return fmt.Errorf("送信対象と同じキーは停止キーに設定できません: %s", keyName)
	}

	e.mu.Lock()
	if e.shuttingDown {
		e.mu.Unlock()
		return errors.New("アプリ終了処理中のため変更できません")
	}
	e.stopKey = name
	e.stopKeyVK.Store(uint32(vk))
	cfg := Config{StopKey: e.stopKey, FocusGuard: e.focusGuard}
	snap := e.snapshotLocked()
	cb := e.onState
	e.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
	if err := e.persistConfig(cfg); err != nil {
		return fmt.Errorf("設定の保存に失敗しました: %w", err)
	}
	return nil
}

// SetFocusGuard toggles automatic stopping when switching to another application.
func (e *Engine) SetFocusGuard(enabled bool) error {
	e.mu.Lock()
	if e.shuttingDown {
		e.mu.Unlock()
		return errors.New("アプリ終了処理中のため変更できません")
	}
	e.focusGuard = enabled
	cfg := Config{StopKey: e.stopKey, FocusGuard: e.focusGuard}
	snap := e.snapshotLocked()
	cb := e.onState
	e.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
	if err := e.persistConfig(cfg); err != nil {
		return fmt.Errorf("設定の保存に失敗しました: %w", err)
	}
	return nil
}

func (e *Engine) validateInterval(intervalMs int) error {
	if intervalMs < MinIntervalMs {
		return fmt.Errorf("%dms 以上で入力してください（入力値: %dms）", MinIntervalMs, intervalMs)
	}
	if intervalMs > MaxIntervalMs {
		return fmt.Errorf("%dms 以下で入力してください", MaxIntervalMs)
	}
	return nil
}

// StartRepeat starts repeating a keyboard key at the given cycle interval (Down to next Down).
func (e *Engine) StartRepeat(keyName string, intervalMs int) error {
	if _, ok := KeyTable[keyName]; !ok {
		return fmt.Errorf("未対応のキーです: %s", keyName)
	}
	if err := e.validateInterval(intervalMs); err != nil {
		return err
	}

	in := Input{Kind: KindKey, Name: keyName}
	interval := time.Duration(intervalMs) * time.Millisecond
	return e.startWorker(in, ModeRepeat, func(ctx context.Context, w *worker) error {
		return e.runRepeat(ctx, w, interval)
	})
}

// StartHold starts holding a keyboard key down until stopped.
func (e *Engine) StartHold(keyName string) error {
	if _, ok := KeyTable[keyName]; !ok {
		return fmt.Errorf("未対応のキーです: %s", keyName)
	}

	in := Input{Kind: KindKey, Name: keyName}
	return e.startWorker(in, ModeHold, func(ctx context.Context, w *worker) error {
		return e.runHold(ctx, w)
	})
}

// StartMouseRepeat starts repeating a mouse click ("left" or "right") at the given cycle interval.
func (e *Engine) StartMouseRepeat(button string, intervalMs int) error {
	if !IsValidMouseButton(button) {
		return fmt.Errorf("未対応のマウスボタンです: %s", button)
	}
	if err := e.validateInterval(intervalMs); err != nil {
		return err
	}

	in := Input{Kind: KindMouse, Name: button}
	interval := time.Duration(intervalMs) * time.Millisecond
	return e.startWorker(in, ModeRepeat, func(ctx context.Context, w *worker) error {
		return e.runRepeat(ctx, w, interval)
	})
}

func (e *Engine) startWorker(in Input, mode Mode, run func(context.Context, *worker) error) error {
	if e.sender == nil {
		return errors.New("入力送信アダプタが初期化されていません")
	}

	e.mu.Lock()
	if e.shuttingDown {
		e.mu.Unlock()
		return errors.New("アプリ終了処理中のため開始できません")
	}
	stopName := strings.ToUpper(e.stopKey)
	stopVK := uint16(e.stopKeyVK.Load())
	if e.keys != nil && e.keys.IsKeyDown(stopVK) {
		e.mu.Unlock()
		return fmt.Errorf("停止キー（%s）が押されているため開始できません", stopName)
	}
	if existing, exists := e.workers[in]; exists {
		e.mu.Unlock()
		return fmt.Errorf("%s はすでに %s で動作中です", in.Name, existing.mode)
	}
	for _, existing := range e.workers {
		if existing.input.Kind == in.Kind && existing.mode == mode {
			e.mu.Unlock()
			return fmt.Errorf("同じモードで別の入力（%s）が動作中です。先に停止してください", existing.input.Name)
		}
	}

	wasIdle := len(e.workers) == 0
	ctx, cancel := context.WithCancel(context.Background())
	w := &worker{
		input:  in,
		mode:   mode,
		cancel: cancel,
		done:   make(chan struct{}),
	}
	if e.inspector != nil && !e.fgAllowed.Load() {
		w.waitingTgt.Store(true)
	}
	e.workers[in] = w
	if wasIdle {
		e.lastError = ""
		e.uipiWarning = ""
		e.notice = ""
		e.noticeKind = ""
		e.warnedUnknownPID = 0
		if e.inspector != nil {
			e.targetPID = 0
			e.targetApp = ""
			e.fgAllowed.Store(false)
		}
	}
	e.ensureMonitorLocked()
	snap := e.snapshotLocked()
	cb := e.onState
	e.mu.Unlock()

	go func() {
		// Invariant: `run` must NEVER acquire e.mu and must release any pressed
		// input before returning. Writing w.err and w.pendingRelease before closing
		// w.done guarantees visibility to Stop/StopAll/Shutdown readers.
		w.err = run(ctx, w)
		close(w.done)
		e.reap(in, w)
	}()

	if cb != nil {
		cb(snap)
	}
	return nil
}

func (e *Engine) reap(in Input, w *worker) {
	e.mu.Lock()
	if e.workers[in] != w {
		e.mu.Unlock()
		return
	}
	delete(e.workers, in)
	e.recordErrorLocked(w.err)
	if w.pendingRelease {
		e.pendingRelease[in] = struct{}{}
	}
	if len(e.workers) == 0 {
		e.resetSessionTargetLocked()
	}
	e.stopMonitorIfIdleLocked()
	if e.shuttingDown || e.onState == nil {
		e.mu.Unlock()
		return
	}
	snap := e.snapshotLocked()
	cb := e.onState
	e.mu.Unlock()

	cb(snap)
}

func (e *Engine) resetSessionTargetLocked() {
	e.targetPID = 0
	e.targetApp = ""
	e.warnedUnknownPID = 0
	if e.inspector != nil {
		e.fgAllowed.Store(false)
	}
}

func (e *Engine) ensureMonitorLocked() {
	if (e.keys == nil && e.inspector == nil) || e.monitorCancel != nil {
		return
	}
	e.monitorGen++
	gen := e.monitorGen
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	e.monitorCancel = cancel
	e.monitorDone = done

	go e.runMonitor(ctx, done, gen)
}

func (e *Engine) stopMonitorIfIdleLocked() {
	if len(e.workers) == 0 && len(e.pendingRelease) == 0 && e.monitorCancel != nil {
		e.monitorGen++
		e.monitorCancel()
		e.monitorCancel = nil
		e.monitorDone = nil
	}
}

func (e *Engine) isCurrentMonitorLocked(gen uint64) bool {
	return e.monitorGen == gen
}

func (e *Engine) runMonitor(ctx context.Context, done chan struct{}, gen uint64) {
	defer close(done)
	ticker := time.NewTicker(e.pollInterval)
	defer ticker.Stop()

	var (
		prevStopVK        uint16 = uint16(e.stopKeyVK.Load())
		waitReleaseStopVK bool

		captureCandPID uint32
		captureSince   time.Time

		transientSince time.Time
		switchCandPID  uint32
		switchSince    time.Time
	)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ctx.Err() != nil {
				return
			}

			// 1. Emergency stop key polling (edge-safe on key change, fail-safe level while active).
			stopVK := uint16(e.stopKeyVK.Load())
			if stopVK != prevStopVK {
				prevStopVK = stopVK
				waitReleaseStopVK = e.keys != nil && e.keys.IsKeyDown(stopVK)
			}
			if e.keys != nil {
				pressed := e.keys.IsKeyDown(stopVK)
				if waitReleaseStopVK {
					if !pressed {
						waitReleaseStopVK = false
					}
				} else if pressed {
					e.stopAllFromMonitor(gen, "", "", false)
					continue
				}
			}

			if e.inspector == nil {
				continue
			}

			// 2. Retry pending releases for inputs whose target is now accessible.
			e.flushPendingReleases(gen)

			fg := e.inspector.Foreground()

			e.mu.Lock()
			if !e.isCurrentMonitorLocked(gen) {
				e.mu.Unlock()
				return
			}
			hasWorkers := len(e.workers) > 0
			targetPID := e.targetPID
			focusGuard := e.focusGuard
			e.mu.Unlock()

			if !hasWorkers {
				captureCandPID = 0
				transientSince = time.Time{}
				switchCandPID = 0
				e.mu.Lock()
				if e.isCurrentMonitorLocked(gen) {
					e.stopMonitorIfIdleLocked()
				}
				e.mu.Unlock()
				continue
			}

			now := e.now()

			// 3. UIPI check on foreground window (always stop on AccessBlocked, even if focusGuard is OFF).
			if fg.Access == AccessBlocked {
				e.setFGAllowedIfCurrent(gen, false)
				e.stopAllFromMonitor(gen, "warning", "", true)
				captureCandPID = 0
				transientSince = time.Time{}
				switchCandPID = 0
				continue
			}
			if fg.Access == AccessUnknown && fg.PID != 0 && !fg.IsSelf {
				e.recordUnknownAccessOnce(gen, fg.PID)
			}

			// 4. Session target capture & focus guard evaluation.
			if targetPID == 0 {
				transientSince = time.Time{}
				switchCandPID = 0
				if fg.PID != 0 && !fg.IsSelf && !fg.Transient {
					if captureCandPID != fg.PID {
						captureCandPID = fg.PID
						captureSince = now
					}
					if now.Sub(captureSince) >= e.captureStable {
						e.setSessionTarget(gen, fg.PID, fg.AppName, true)
						captureCandPID = 0
					} else {
						e.setFGAllowedIfCurrent(gen, false)
					}
				} else {
					captureCandPID = 0
					e.setFGAllowedIfCurrent(gen, false)
				}
				continue
			}

			// Target already captured.
			if fg.PID == targetPID && !fg.Transient {
				transientSince = time.Time{}
				switchCandPID = 0
				e.setFGAllowedIfCurrent(gen, true)
				continue
			}

			if fg.IsSelf {
				// Returning to HMaster pauses delivery (and releases held keys) without stopping the session.
				transientSince = time.Time{}
				switchCandPID = 0
				e.setFGAllowedIfCurrent(gen, false)
				continue
			}

			if fg.PID == 0 || fg.Transient {
				switchCandPID = 0
				e.setFGAllowedIfCurrent(gen, false)
				if transientSince.IsZero() {
					transientSince = now
				}
				if now.Sub(transientSince) >= e.transientStopDelay {
					if fg.PID == 0 || focusGuard {
						e.stopAllFromMonitor(gen, "info", "対象画面から離れたため、止めました", false)
						transientSince = time.Time{}
					}
				}
				continue
			}

			// Foreground is a different normal application.
			transientSince = time.Time{}
			if !focusGuard {
				switchCandPID = 0
				// Track the current foreground app so toggling guard ON mid-session has a valid baseline.
				e.setSessionTarget(gen, fg.PID, fg.AppName, true)
				continue
			}

			e.setFGAllowedIfCurrent(gen, false)
			if switchCandPID != fg.PID {
				switchCandPID = fg.PID
				switchSince = now
			}
			if now.Sub(switchSince) >= e.switchStopDelay {
				msg := "別のアプリに移ったため、止めました"
				if fg.AppName != "" {
					msg = fmt.Sprintf("別のアプリ（%s）に移ったため、止めました", fg.AppName)
				}
				e.stopAllFromMonitor(gen, "info", msg, false)
				switchCandPID = 0
			}
		}
	}
}

func (e *Engine) setFGAllowedIfCurrent(gen uint64, allowed bool) {
	e.mu.Lock()
	if e.isCurrentMonitorLocked(gen) && len(e.workers) > 0 {
		e.fgAllowed.Store(allowed)
	}
	e.mu.Unlock()
}

func (e *Engine) setSessionTarget(gen uint64, pid uint32, appName string, allow bool) {
	e.mu.Lock()
	if !e.isCurrentMonitorLocked(gen) || len(e.workers) == 0 {
		e.mu.Unlock()
		return
	}
	e.fgAllowed.Store(allow)
	if e.targetPID == pid && e.targetApp == appName {
		e.mu.Unlock()
		return
	}
	e.targetPID = pid
	e.targetApp = appName
	if e.shuttingDown || e.onState == nil {
		e.mu.Unlock()
		return
	}
	snap := e.snapshotLocked()
	cb := e.onState
	e.mu.Unlock()
	cb(snap)
}

func (e *Engine) recordUnknownAccessOnce(gen uint64, pid uint32) {
	e.mu.Lock()
	if !e.isCurrentMonitorLocked(gen) || e.warnedUnknownPID == pid || e.uipiWarning == uipiBlockedWarning {
		e.mu.Unlock()
		return
	}
	e.warnedUnknownPID = pid
	e.recordWarningLocked(uipiUnknownWarning)
	if e.shuttingDown || e.onState == nil {
		e.mu.Unlock()
		return
	}
	snap := e.snapshotLocked()
	cb := e.onState
	e.mu.Unlock()
	cb(snap)
}

func (e *Engine) stopAllFromMonitor(gen uint64, noticeKind, noticeMsg string, uipiBlocked bool) {
	e.mu.Lock()
	if !e.isCurrentMonitorLocked(gen) || (len(e.workers) == 0 && !uipiBlocked) {
		e.mu.Unlock()
		return
	}
	e.stopAllLocked(noticeKind, noticeMsg, uipiBlocked)
}

func (e *Engine) flushPendingReleases(gen uint64) {
	e.mu.Lock()
	if !e.isCurrentMonitorLocked(gen) || len(e.pendingRelease) == 0 {
		e.mu.Unlock()
		return
	}

	changed := false
	for in := range e.pendingRelease {
		// Never send recovery Up for an input that already has a new active worker.
		if _, active := e.workers[in]; active {
			delete(e.pendingRelease, in)
			changed = true
			continue
		}
		if e.deliveryUncertain(in) {
			continue
		}
		if err := e.sender.Up(in); err == nil && !e.deliveryUncertain(in) {
			delete(e.pendingRelease, in)
			changed = true
		}
	}
	if !changed {
		e.mu.Unlock()
		return
	}
	e.stopMonitorIfIdleLocked()
	if e.shuttingDown || e.onState == nil {
		e.mu.Unlock()
		return
	}
	snap := e.snapshotLocked()
	cb := e.onState
	e.mu.Unlock()
	cb(snap)
}

// StopRepeat stops any active keyboard repeat worker and waits until Up completes.
func (e *Engine) StopRepeat() {
	e.stopSlot(KindKey, ModeRepeat)
}

// StopHold stops any active keyboard hold worker and waits until Up completes.
func (e *Engine) StopHold() {
	e.stopSlot(KindKey, ModeHold)
}

// StopMouseRepeat stops any active mouse repeat worker and waits until Up completes.
func (e *Engine) StopMouseRepeat() {
	e.stopSlot(KindMouse, ModeRepeat)
}

func (e *Engine) stopSlot(kind InputKind, mode Mode) {
	e.mu.Lock()
	var target *worker
	for _, w := range e.workers {
		if w.input.Kind == kind && w.mode == mode {
			target = w
			break
		}
	}
	if target == nil {
		e.mu.Unlock()
		return
	}
	target.cancel()
	<-target.done
	e.recordErrorLocked(target.err)
	if target.pendingRelease {
		e.pendingRelease[target.input] = struct{}{}
	}
	delete(e.workers, target.input)
	if len(e.workers) == 0 {
		e.resetSessionTargetLocked()
	}
	e.stopMonitorIfIdleLocked()
	if e.shuttingDown || e.onState == nil {
		e.mu.Unlock()
		return
	}
	snap := e.snapshotLocked()
	cb := e.onState
	e.mu.Unlock()

	cb(snap)
}

// StopAll cancels all active workers in parallel and waits until every pressed
// input has been released.
func (e *Engine) StopAll() {
	e.mu.Lock()
	if len(e.workers) == 0 {
		e.mu.Unlock()
		return
	}
	e.stopAllLocked("", "", false)
}

// stopAllLocked requires e.mu to be held and releases e.mu before returning.
func (e *Engine) stopAllLocked(noticeKind, noticeMsg string, uipiBlocked bool) {
	active := make([]*worker, 0, len(e.workers))
	for _, w := range e.workers {
		active = append(active, w)
		w.cancel()
	}
	for _, w := range active {
		<-w.done
		e.recordErrorLocked(w.err)
		if w.pendingRelease {
			e.pendingRelease[w.input] = struct{}{}
		}
		delete(e.workers, w.input)
	}
	if uipiBlocked {
		e.recordWarningLocked(uipiBlockedWarning)
	}
	if noticeMsg != "" {
		e.recordNoticeLocked(noticeKind, noticeMsg)
	}
	e.resetSessionTargetLocked()
	e.stopMonitorIfIdleLocked()
	if e.shuttingDown || e.onState == nil {
		e.mu.Unlock()
		return
	}
	snap := e.snapshotLocked()
	cb := e.onState
	e.mu.Unlock()

	cb(snap)
}

// Shutdown rejects new starts, stops all workers without emitting UI events,
// and waits up to timeout for all input releases and background goroutines to finish.
func (e *Engine) Shutdown(timeout time.Duration) error {
	e.mu.Lock()
	e.shuttingDown = true
	active := make([]*worker, 0, len(e.workers))
	for _, w := range e.workers {
		active = append(active, w)
		w.cancel()
	}
	monCancel := e.monitorCancel
	monDone := e.monitorDone
	e.monitorGen++
	e.monitorCancel = nil
	e.monitorDone = nil
	e.mu.Unlock()

	if monCancel != nil {
		monCancel()
	}

	e.closeOnce.Do(func() {
		close(e.notifierStop)
	})

	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()

	var errs []error
	for _, w := range active {
		select {
		case <-w.done:
			if w.err != nil {
				errs = append(errs, w.err)
			}
			if w.pendingRelease {
				e.mu.Lock()
				e.pendingRelease[w.input] = struct{}{}
				e.mu.Unlock()
			}
		case <-deadline.C:
			return errors.New("ワーカーの停止待機がタイムアウトしました")
		}
	}

	if monDone != nil {
		select {
		case <-monDone:
		case <-deadline.C:
			return errors.New("監視ループの終了待機がタイムアウトしました")
		}
	}

	// Best-effort final release for any remaining pending inputs after monitor has stopped.
	e.mu.Lock()
	for _, w := range active {
		delete(e.workers, w.input)
	}
	for in := range e.pendingRelease {
		if e.sender != nil && !e.deliveryUncertain(in) {
			if err := e.sender.Up(in); err == nil && !e.deliveryUncertain(in) {
				delete(e.pendingRelease, in)
			}
		}
	}
	pendingCount := len(e.pendingRelease)
	e.mu.Unlock()

	if pendingCount > 0 {
		errs = append(errs, fmt.Errorf("未解放の可能性がある入力が %d 件残っています。該当キーを一度押して解除してください", pendingCount))
	}

	select {
	case <-e.notifierDone:
	case <-deadline.C:
		return errors.New("状態通知処理の終了待機がタイムアウトしました")
	}

	return errors.Join(errs...)
}

// deliveryUncertain checks right now whether Up for `in` might be dropped by UIPI or PID 0.
// Must never acquire e.mu.
func (e *Engine) deliveryUncertain(in Input) bool {
	if e.inspector == nil {
		return false
	}
	bad := func(i WindowInfo) bool { return i.PID == 0 || i.Access == AccessBlocked }
	return bad(e.inspector.Foreground()) ||
		(in.Kind == KindMouse && bad(e.inspector.Destination(in)))
}

// releaseTracked sends Up and records whether delivery was uncertain before/after Up.
// Must never acquire e.mu.
func (e *Engine) releaseTracked(w *worker) error {
	before := e.deliveryUncertain(w.input)
	err := e.release(w.input)
	w.pendingRelease = err != nil || before || e.deliveryUncertain(w.input)
	return err
}

// release retries Up several times to minimize the chance of a stuck key/button
// on transient SendInput failures. Must never acquire e.mu.
func (e *Engine) release(in Input) error {
	var err error
	for i := 0; i < e.upRetryCount; i++ {
		if err = e.sender.Up(in); err == nil {
			return nil
		}
		if i+1 < e.upRetryCount {
			time.Sleep(e.upRetryWait)
		}
	}
	return fmt.Errorf("%s を離せませんでした。押されたままの可能性があります: %w", in.Name, err)
}

func (e *Engine) canDeliver(in Input) bool {
	if e.inspector == nil {
		return true
	}
	if !e.fgAllowed.Load() {
		return false
	}
	if in.Kind == KindMouse {
		dest := e.inspector.Destination(in)
		if dest.IsSelf || dest.PID == 0 || dest.Transient || dest.Access == AccessBlocked {
			return false
		}
	}
	return true
}

func (e *Engine) setWaitingTarget(w *worker, waiting bool) {
	if w.waitingTgt.Swap(waiting) != waiting {
		e.triggerAsyncNotify()
	}
}

func (e *Engine) sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}

func (e *Engine) runRepeat(ctx context.Context, w *worker, interval time.Duration) error {
	for {
		if ctx.Err() != nil {
			return nil
		}

		if !e.canDeliver(w.input) {
			e.setWaitingTarget(w, true)
			if !e.sleepCtx(ctx, e.pollInterval) {
				return nil
			}
			continue
		}
		e.setWaitingTarget(w, false)

		cycleStart := time.Now()
		if err := e.sender.Down(w.input); err != nil {
			return err
		}

		// Hold for holdDuration (or release immediately on cancel) and ALWAYS send Up.
		canceledDuringHold := !e.sleepCtx(ctx, e.holdDuration)
		if err := e.releaseTracked(w); err != nil {
			return err
		}
		if canceledDuringHold || ctx.Err() != nil {
			return nil
		}

		// Maintain cycle period (Down -> next Down) while guaranteeing a minimal release gap.
		remaining := interval - time.Since(cycleStart)
		if remaining < e.holdDuration {
			remaining = e.holdDuration
		}
		if !e.sleepCtx(ctx, remaining) {
			return nil
		}
	}
}

func (e *Engine) runHold(ctx context.Context, w *worker) error {
	isPressed := false
	releaseHeld := func() error {
		if !isPressed {
			return nil
		}
		isPressed = false
		return e.releaseTracked(w)
	}

	for {
		if ctx.Err() != nil {
			return releaseHeld()
		}

		if e.canDeliver(w.input) {
			e.setWaitingTarget(w, false)
			if !isPressed {
				if err := e.sender.Down(w.input); err != nil {
					return err
				}
				isPressed = true
			}
		} else {
			if err := releaseHeld(); err != nil {
				return err
			}
			e.setWaitingTarget(w, true)
		}

		if !e.sleepCtx(ctx, e.pollInterval) {
			return releaseHeld()
		}
	}
}
