package macro

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	uipiBlockedWarning   = "前面のアプリは管理者権限で動いているため、操作を送れません。HMaster を閉じ、「管理者として実行」で開き直してください"
	uipiUnknownWarning   = "このアプリには操作や停止キーが届かないことがあります"
	ctrlEscComboWarning  = "停止キーが Esc のまま Ctrl を長押しすると、停止時にスタートメニューやタスクマネージャーが開くことがあります"
)

// Options configures an Engine instance. Zero values fall back to safe defaults.
type Options struct {
	Sender               InputSender
	Keys                 KeyStateReader
	Inspector            TargetInspector
	OnState              func(Snapshot)
	ConfigPath           string
	InitialConfig        *Config
	HoldDuration         time.Duration
	PollInterval         time.Duration
	IdlePollInterval     time.Duration
	UpRetryCount         int
	UpRetryWait          time.Duration
	CaptureStable        time.Duration
	SwitchStopDelay      time.Duration
	TransientStopDelay   time.Duration
	AutoStopCooldown     time.Duration
	HotkeyReleaseTimeout time.Duration
	MouseHoldRestore     time.Duration
	HoldReassertDelay    time.Duration
	ConfigDebounce       time.Duration
	Now                  func() time.Time
}

type worker struct {
	input          Input
	mode           Mode
	intervalMs     int
	cancel         context.CancelFunc
	done           chan struct{}
	err            error // written only before close(done), read only after <-done
	pendingRelease bool  // written only before close(done), read only after <-done
	waitingTgt     atomic.Bool
}

type hotkeyArming struct {
	targetPID uint32
	targetApp string
	fromSelf  bool
	items     []SessionItem
	startedAt time.Time
}

// Engine manages key/mouse automation workers with multi-key support, mouse hold,
// hotkey resume, focus guard, UIPI detection, and deadlock-free shutdown.
type Engine struct {
	sender               InputSender
	keys                 KeyStateReader
	inspector            TargetInspector
	onState              func(Snapshot)
	cfgWriter            *configWriter
	holdDuration         time.Duration
	pollInterval         time.Duration
	idlePollInterval     time.Duration
	upRetryCount         int
	upRetryWait          time.Duration
	captureStable        time.Duration
	switchStopDelay      time.Duration
	transientStopDelay   time.Duration
	autoStopCooldown     time.Duration
	hotkeyReleaseTimeout time.Duration
	mouseHoldRestore     time.Duration
	holdReassertDelay    time.Duration
	now                  func() time.Time

	// Atomic mirrors read by worker/monitor goroutines without acquiring e.mu.
	stopKeyVK     atomic.Uint32
	startHotkeyVK atomic.Uint32
	fgAllowed     atomic.Bool

	mu               sync.Mutex
	workers          map[Input]*worker
	pendingRelease   map[Input]struct{}
	lastSession      []SessionItem
	prefs            Preferences
	stopKey          string
	startHotkey      string
	focusGuard       bool
	targetPID        uint32
	targetApp        string
	warnedUnknownPID uint32
	autoStoppedAt    time.Time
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
	idlePoll := opts.IdlePollInterval
	if idlePoll <= 0 {
		idlePoll = DefaultIdlePollInterval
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
	autoStopCooldown := opts.AutoStopCooldown
	if autoStopCooldown <= 0 {
		autoStopCooldown = DefaultAutoStopCooldown
	}
	hotkeyReleaseTimeout := opts.HotkeyReleaseTimeout
	if hotkeyReleaseTimeout <= 0 {
		hotkeyReleaseTimeout = DefaultHotkeyReleaseTimeout
	}
	mouseHoldRestore := opts.MouseHoldRestore
	if mouseHoldRestore <= 0 {
		mouseHoldRestore = DefaultMouseHoldRestore
	}
	holdReassertDelay := opts.HoldReassertDelay
	if holdReassertDelay <= 0 {
		holdReassertDelay = DefaultHoldReassertDelay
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
		if !IsValidStartHotkey(cfg.StartHotkey) {
			cfg.StartHotkey = DefaultStartHotkey
		}
		if cfg.KeyIntervalMs < MinIntervalMs || cfg.KeyIntervalMs > MaxIntervalMs {
			cfg.KeyIntervalMs = DefaultInterval
		}
		if cfg.MouseIntervalMs < MinIntervalMs || cfg.MouseIntervalMs > MaxIntervalMs {
			cfg.MouseIntervalMs = DefaultInterval
		}
		if !IsValidMode(cfg.KeyboardMode) {
			cfg.KeyboardMode = string(ModeRepeat)
		}
		if !IsValidMode(cfg.MouseMode) {
			cfg.MouseMode = string(ModeRepeat)
		}
		if !ValidateSessionItems(cfg.LastSession) {
			cfg.LastSession = []SessionItem{}
		}
	} else if opts.ConfigPath != "" {
		cfg = LoadConfig(opts.ConfigPath)
	}
	if cfg.LastSession == nil {
		cfg.LastSession = []SessionItem{}
	}

	e := &Engine{
		sender:               opts.Sender,
		keys:                 opts.Keys,
		inspector:            opts.Inspector,
		onState:              opts.OnState,
		cfgWriter:            newConfigWriter(opts.ConfigPath, opts.ConfigDebounce),
		holdDuration:         hold,
		pollInterval:         poll,
		idlePollInterval:     idlePoll,
		upRetryCount:         upRetryCount,
		upRetryWait:          upRetryWait,
		captureStable:        captureStable,
		switchStopDelay:      switchStopDelay,
		transientStopDelay:   transientStopDelay,
		autoStopCooldown:     autoStopCooldown,
		hotkeyReleaseTimeout: hotkeyReleaseTimeout,
		mouseHoldRestore:     mouseHoldRestore,
		holdReassertDelay:    holdReassertDelay,
		now:                  nowFn,
		workers:              make(map[Input]*worker),
		pendingRelease:       make(map[Input]struct{}),
		lastSession:          cloneSessionItems(cfg.LastSession),
		prefs: Preferences{
			KeyIntervalMs:   cfg.KeyIntervalMs,
			MouseIntervalMs: cfg.MouseIntervalMs,
			KeyboardMode:    cfg.KeyboardMode,
			MouseMode:       cfg.MouseMode,
		},
		stopKey:      cfg.StopKey,
		startHotkey:  cfg.StartHotkey,
		focusGuard:   cfg.FocusGuard,
		notifyCh:     make(chan struct{}, 1),
		notifierStop: make(chan struct{}),
		notifierDone: make(chan struct{}),
	}
	e.stopKeyVK.Store(uint32(StopKeyTable[cfg.StopKey]))
	if vk, ok := StartHotkeyTable[cfg.StartHotkey]; ok {
		e.startHotkeyVK.Store(uint32(vk))
	}
	if opts.Inspector == nil {
		e.fgAllowed.Store(true)
	}

	go e.runNotifier()

	e.mu.Lock()
	if e.shouldRunMonitorLocked() {
		e.ensureMonitorLocked()
	}
	e.mu.Unlock()

	return e
}

func cloneSessionItems(items []SessionItem) []SessionItem {
	if len(items) == 0 {
		return []SessionItem{}
	}
	out := make([]SessionItem, len(items))
	copy(out, items)
	return out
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

// GetPreferences returns persisted UI preferences (loaded once on startup by the frontend).
func (e *Engine) GetPreferences() Preferences {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.prefs
}

// UpdatePreferences validates and schedules persistence of UI preferences.
func (e *Engine) UpdatePreferences(p Preferences) error {
	if err := e.validateInterval(p.KeyIntervalMs); err != nil {
		return err
	}
	if err := e.validateInterval(p.MouseIntervalMs); err != nil {
		return err
	}
	if !IsValidMode(p.KeyboardMode) {
		return fmt.Errorf("未対応のキーボードモードです: %s", p.KeyboardMode)
	}
	if !IsValidMode(p.MouseMode) {
		return fmt.Errorf("未対応のマウスモードです: %s", p.MouseMode)
	}

	e.mu.Lock()
	if e.shuttingDown {
		e.mu.Unlock()
		return errors.New("アプリ終了処理中のため変更できません")
	}
	e.prefs = p
	e.scheduleConfigSaveLocked()
	e.mu.Unlock()
	return nil
}

func (e *Engine) scheduleConfigSaveLocked() {
	e.cfgWriter.Schedule(Config{
		StopKey:         e.stopKey,
		StartHotkey:     e.startHotkey,
		FocusGuard:      e.focusGuard,
		KeyIntervalMs:   e.prefs.KeyIntervalMs,
		MouseIntervalMs: e.prefs.MouseIntervalMs,
		KeyboardMode:    e.prefs.KeyboardMode,
		MouseMode:       e.prefs.MouseMode,
		LastSession:     cloneSessionItems(e.lastSession),
	})
}

func (e *Engine) snapshotLocked() Snapshot {
	e.seq++
	return e.buildSnapshotLocked(e.seq)
}

func (e *Engine) buildSnapshotLocked(seq uint64) Snapshot {
	active := make([]ActiveEntry, 0, len(e.workers))
	for _, w := range e.workers {
		active = append(active, ActiveEntry{
			Kind:          w.input.Kind,
			Key:           w.input.Name,
			Mode:          w.mode,
			IntervalMs:    w.intervalMs,
			WaitingTarget: w.waitingTgt.Load(),
		})
	}
	sort.Slice(active, func(i, j int) bool {
		if active[i].Kind != active[j].Kind {
			return active[i].Kind < active[j].Kind
		}
		return active[i].Key < active[j].Key
	})

	return Snapshot{
		Seq:            seq,
		Active:         active,
		LastSession:    cloneSessionItems(e.lastSession),
		TargetApp:      e.targetApp,
		StopKey:        e.stopKey,
		StartHotkey:    e.startHotkey,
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
}

func (e *Engine) captureActiveAsSessionLocked() []SessionItem {
	items := make([]SessionItem, 0, len(e.workers))
	for _, w := range e.workers {
		items = append(items, SessionItem{
			Kind:       w.input.Kind,
			Key:        w.input.Name,
			Mode:       w.mode,
			IntervalMs: w.intervalMs,
		})
	}
	sortSessionItems(items)
	return items
}

// sortSessionItems orders modifiers-hold -> other-hold -> repeat so batch resume
// applies modifiers before regular keys.
func sortSessionItems(items []SessionItem) {
	rank := func(it SessionItem) int {
		if it.Mode == ModeHold && it.Kind == KindKey && (it.Key == "ctrl" || it.Key == "shift") {
			return 0
		}
		if it.Mode == ModeHold {
			return 1
		}
		return 2
	}
	sort.Slice(items, func(i, j int) bool {
		ri, rj := rank(items[i]), rank(items[j])
		if ri != rj {
			return ri < rj
		}
		if items[i].Kind != items[j].Kind {
			return items[i].Kind < items[j].Kind
		}
		return items[i].Key < items[j].Key
	})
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

// SetStopKey updates the emergency stop key and schedules persistence.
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
	if name == "esc" {
		if w, ok := e.workers[Input{Kind: KindKey, Name: "ctrl"}]; ok && w.mode == ModeHold {
			e.recordWarningLocked(ctrlEscComboWarning)
		}
	}
	e.scheduleConfigSaveLocked()
	snap := e.snapshotLocked()
	cb := e.onState
	e.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
	return nil
}

// SetStartHotkey updates the resume/toggle hotkey ("" to disable, "f6", or "f7").
func (e *Engine) SetStartHotkey(keyName string) error {
	name := strings.ToLower(strings.TrimSpace(keyName))
	if !IsValidStartHotkey(name) {
		return fmt.Errorf("未対応の再開キーです: %s", keyName)
	}

	e.mu.Lock()
	if e.shuttingDown {
		e.mu.Unlock()
		return errors.New("アプリ終了処理中のため変更できません")
	}
	e.startHotkey = name
	if name == "" {
		e.startHotkeyVK.Store(0)
	} else {
		e.startHotkeyVK.Store(uint32(StartHotkeyTable[name]))
	}
	if e.shouldRunMonitorLocked() {
		e.ensureMonitorLocked()
	} else {
		e.stopMonitorIfIdleLocked()
	}
	e.scheduleConfigSaveLocked()
	snap := e.snapshotLocked()
	cb := e.onState
	e.mu.Unlock()

	if cb != nil {
		cb(snap)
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
	e.scheduleConfigSaveLocked()
	snap := e.snapshotLocked()
	cb := e.onState
	e.mu.Unlock()

	if cb != nil {
		cb(snap)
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

// StartRepeat starts repeating a keyboard key at the given cycle interval.
func (e *Engine) StartRepeat(keyName string, intervalMs int) error {
	if _, ok := KeyTable[keyName]; !ok {
		return fmt.Errorf("未対応のキーです: %s", keyName)
	}
	if err := e.validateInterval(intervalMs); err != nil {
		return err
	}
	return e.startSingleManual(SessionItem{
		Kind:       KindKey,
		Key:        keyName,
		Mode:       ModeRepeat,
		IntervalMs: intervalMs,
	})
}

// StartHold starts holding a keyboard key down until stopped.
func (e *Engine) StartHold(keyName string) error {
	if _, ok := KeyTable[keyName]; !ok {
		return fmt.Errorf("未対応のキーです: %s", keyName)
	}
	return e.startSingleManual(SessionItem{
		Kind: KindKey,
		Key:  keyName,
		Mode: ModeHold,
	})
}

// StartMouseRepeat starts repeating a mouse click ("left" or "right").
func (e *Engine) StartMouseRepeat(button string, intervalMs int) error {
	if !IsValidMouseButton(button) {
		return fmt.Errorf("未対応のマウスボタンです: %s", button)
	}
	if err := e.validateInterval(intervalMs); err != nil {
		return err
	}
	return e.startSingleManual(SessionItem{
		Kind:       KindMouse,
		Key:        button,
		Mode:       ModeRepeat,
		IntervalMs: intervalMs,
	})
}

// StartMouseHold starts holding a mouse button ("left" or "right") down until stopped.
func (e *Engine) StartMouseHold(button string) error {
	if !IsValidMouseButton(button) {
		return fmt.Errorf("未対応のマウスボタンです: %s", button)
	}
	return e.startSingleManual(SessionItem{
		Kind: KindMouse,
		Key:  button,
		Mode: ModeHold,
	})
}

func (e *Engine) startSingleManual(item SessionItem) error {
	if e.sender == nil {
		return errors.New("入力送信アダプタが初期化されていません")
	}

	in := Input{Kind: item.Kind, Name: item.Key}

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
	if _, pending := e.pendingRelease[in]; pending {
		e.mu.Unlock()
		return fmt.Errorf("%s は解放待ちのため開始できません", in.Name)
	}
	if existing, exists := e.workers[in]; exists {
		e.mu.Unlock()
		return fmt.Errorf("%s はすでに %s で動作中です", in.Name, existing.mode)
	}
	if len(e.workers) >= MaxConcurrentActive {
		e.mu.Unlock()
		return fmt.Errorf("同時に作動できるのは最大 %d 件までです", MaxConcurrentActive)
	}

	wasIdle := len(e.workers) == 0
	if wasIdle {
		e.clearSessionFeedbackLocked()
		if e.inspector != nil {
			e.targetPID = 0
			e.targetApp = ""
			e.fgAllowed.Store(false)
		}
	}

	w, ctx, runFn := e.createWorkerLocked(item)
	e.workers[in] = w

	// Rule: update LastSession on manual start success.
	e.lastSession = e.captureActiveAsSessionLocked()
	if e.stopKey == "esc" && item.Kind == KindKey && item.Key == "ctrl" && item.Mode == ModeHold {
		e.recordWarningLocked(ctrlEscComboWarning)
	}
	e.scheduleConfigSaveLocked()
	e.ensureMonitorLocked()
	snap := e.snapshotLocked()
	cb := e.onState
	e.mu.Unlock()

	e.launchWorker(in, w, ctx, runFn)

	if cb != nil {
		cb(snap)
	}
	return nil
}

// startBatchFromHotkey validates all items upfront and starts them atomically
// without overwriting LastSession.
func (e *Engine) startBatchFromHotkey(gen uint64, items []SessionItem, targetPID uint32, targetApp string, immediate bool) error {
	if e.sender == nil {
		return errors.New("入力送信アダプタが初期化されていません")
	}
	ordered := cloneSessionItems(items)
	if len(ordered) == 0 || !ValidateSessionItems(ordered) {
		return errors.New("再開できる構成がありません")
	}
	sortSessionItems(ordered)

	e.mu.Lock()
	if !e.isCurrentMonitorLocked(gen) || e.shuttingDown || len(e.workers) > 0 {
		e.mu.Unlock()
		return errors.New("現在は一括開始できません")
	}
	if len(e.pendingRelease) > 0 {
		e.mu.Unlock()
		return errors.New("解放待ちのキーが残っているため開始できません")
	}
	stopVK := uint16(e.stopKeyVK.Load())
	if e.keys != nil && e.keys.IsKeyDown(stopVK) {
		e.mu.Unlock()
		return errors.New("停止キーが押されているため開始できません")
	}

	e.clearSessionFeedbackLocked()
	if e.inspector != nil {
		if immediate && targetPID != 0 {
			e.targetPID = targetPID
			e.targetApp = targetApp
			e.fgAllowed.Store(true)
		} else {
			e.targetPID = 0
			e.targetApp = ""
			e.fgAllowed.Store(false)
		}
	}

	isModifierHold := func(it SessionItem) bool {
		return it.Mode == ModeHold && it.Kind == KindKey && (it.Key == "ctrl" || it.Key == "shift")
	}
	hasModifierHold := false
	for _, it := range ordered {
		if isModifierHold(it) {
			hasModifierHold = true
			break
		}
	}

	type launchSpec struct {
		in  Input
		w   *worker
		ctx context.Context
		run func(context.Context, *worker) error
	}
	specs := make([]launchSpec, 0, len(ordered))
	for _, it := range ordered {
		in := Input{Kind: it.Kind, Name: it.Key}
		w, ctx, runFn := e.createWorkerLocked(it)
		if hasModifierHold && !isModifierHold(it) {
			inner := runFn
			runFn = func(c context.Context, wk *worker) error {
				if !e.sleepCtx(c, 2*e.pollInterval) {
					return nil
				}
				return inner(c, wk)
			}
		}
		e.workers[in] = w
		specs = append(specs, launchSpec{in: in, w: w, ctx: ctx, run: runFn})
		if e.stopKey == "esc" && it.Kind == KindKey && it.Key == "ctrl" && it.Mode == ModeHold {
			e.recordWarningLocked(ctrlEscComboWarning)
		}
	}

	e.ensureMonitorLocked()
	snap := e.snapshotLocked()
	cb := e.onState
	e.mu.Unlock()

	for _, sp := range specs {
		e.launchWorker(sp.in, sp.w, sp.ctx, sp.run)
	}
	if cb != nil {
		cb(snap)
	}
	return nil
}

func (e *Engine) clearSessionFeedbackLocked() {
	e.lastError = ""
	e.uipiWarning = ""
	e.notice = ""
	e.noticeKind = ""
	e.warnedUnknownPID = 0
}

func (e *Engine) createWorkerLocked(item SessionItem) (*worker, context.Context, func(context.Context, *worker) error) {
	in := Input{Kind: item.Kind, Name: item.Key}
	ctx, cancel := context.WithCancel(context.Background())
	w := &worker{
		input:      in,
		mode:       item.Mode,
		intervalMs: item.IntervalMs,
		cancel:     cancel,
		done:       make(chan struct{}),
	}
	if e.inspector != nil && !e.fgAllowed.Load() {
		w.waitingTgt.Store(true)
	}

	var runFn func(context.Context, *worker) error
	if item.Mode == ModeRepeat {
		interval := time.Duration(item.IntervalMs) * time.Millisecond
		runFn = func(c context.Context, wk *worker) error {
			return e.runRepeat(c, wk, interval)
		}
	} else {
		runFn = func(c context.Context, wk *worker) error {
			return e.runHold(c, wk)
		}
	}
	return w, ctx, runFn
}

func (e *Engine) launchWorker(in Input, w *worker, ctx context.Context, runFn func(context.Context, *worker) error) {
	go func() {
		// Invariant: `runFn` must NEVER acquire e.mu and must release any pressed
		// input before returning. Writing w.err and w.pendingRelease before closing
		// w.done guarantees visibility to Stop/StopAll/Shutdown readers.
		w.err = runFn(ctx, w)
		close(w.done)
		e.reap(in, w)
	}()
}

// reap collects abnormal worker termination. Does NOT overwrite LastSession.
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

func (e *Engine) shouldRunMonitorLocked() bool {
	if e.shuttingDown {
		return false
	}
	if e.keys == nil && e.inspector == nil {
		return false
	}
	return len(e.workers) > 0 || len(e.pendingRelease) > 0 || (e.startHotkey != "" && e.keys != nil)
}

func (e *Engine) ensureMonitorLocked() {
	if !e.shouldRunMonitorLocked() || e.monitorCancel != nil {
		return
	}
	e.monitorGen++
	gen := e.monitorGen
	stopVK := uint16(e.stopKeyVK.Load())
	startVK := uint16(e.startHotkeyVK.Load())
	initStartDown := startVK != 0 && e.keys != nil && e.keys.IsKeyDown(startVK)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	e.monitorCancel = cancel
	e.monitorDone = done

	go e.runMonitor(ctx, done, gen, stopVK, startVK, initStartDown)
}

func (e *Engine) stopMonitorIfIdleLocked() {
	if !e.shouldRunMonitorLocked() && e.monitorCancel != nil {
		e.monitorGen++
		e.monitorCancel()
		e.monitorCancel = nil
		e.monitorDone = nil
	}
}

func (e *Engine) isCurrentMonitorLocked(gen uint64) bool {
	return e.monitorGen == gen
}

func (e *Engine) runMonitor(ctx context.Context, done chan struct{}, gen uint64, initStopVK, initStartVK uint16, initStartDown bool) {
	defer close(done)

	var (
		prevStopVK        = initStopVK
		waitReleaseStopVK bool

		prevStartVK        = initStartVK
		prevStartPressed   = initStartDown
		waitReleaseStartVK = initStartDown
		arming             *hotkeyArming

		captureCandPID uint32
		captureSince   time.Time

		transientSince time.Time
		switchCandPID  uint32
		switchSince    time.Time
	)

	curInterval := e.pollInterval
	ticker := time.NewTicker(curInterval)
	defer ticker.Stop()

	setPollRate := func(fast bool) {
		want := e.idlePollInterval
		if fast {
			want = e.pollInterval
		}
		if want != curInterval {
			curInterval = want
			ticker.Reset(curInterval)
		}
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ctx.Err() != nil {
				return
			}

			// 1. Emergency stop key polling (highest priority; consumes start hotkey edge).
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
					arming = nil
					prevStartPressed = true
					e.stopAllFromMonitor(gen, "", "", false, false)
					continue
				}
			}

			// 2. Snapshot current state under lock; stop monitor if idle inside same lock.
			e.mu.Lock()
			if !e.isCurrentMonitorLocked(gen) {
				e.mu.Unlock()
				return
			}
			if !e.shouldRunMonitorLocked() {
				e.stopMonitorIfIdleLocked()
				e.mu.Unlock()
				return
			}
			hasWorkers := len(e.workers) > 0
			hasPending := len(e.pendingRelease) > 0
			targetPID := e.targetPID
			focusGuard := e.focusGuard
			autoStoppedAt := e.autoStoppedAt
			lastSession := cloneSessionItems(e.lastSession)
			e.mu.Unlock()

			setPollRate(hasWorkers || hasPending || arming != nil)

			// 3. Start/resume hotkey (rising edge only).
			startVK := uint16(e.startHotkeyVK.Load())
			if startVK != prevStartVK {
				prevStartVK = startVK
				arming = nil
				if startVK != 0 && e.keys != nil {
					waitReleaseStartVK = e.keys.IsKeyDown(startVK)
					prevStartPressed = waitReleaseStartVK
				} else {
					waitReleaseStartVK = false
					prevStartPressed = false
				}
			}

			if startVK != 0 && e.keys != nil {
				pressed := e.keys.IsKeyDown(startVK)
				if waitReleaseStartVK {
					if !pressed {
						waitReleaseStartVK = false
					}
					prevStartPressed = pressed
				} else {
					rising := pressed && !prevStartPressed
					prevStartPressed = pressed
					if rising {
						if arming != nil {
							// Second press while waiting for release cancels arming.
							arming = nil
							e.emitMonitorNotice(gen, "info", "再開を中止しました")
							continue
						}
						if hasWorkers {
							e.stopAllFromMonitor(gen, "", "", false, false)
							continue
						}
						// Idle rising edge -> start/arm resume.
						now := e.now()
						if !autoStoppedAt.IsZero() && now.Sub(autoStoppedAt) < e.autoStopCooldown {
							continue
						}
						if hasPending {
							e.emitMonitorNotice(gen, "warning", "解放待ちのキーがあるため開始できません")
							continue
						}
						if len(lastSession) == 0 {
							e.emitMonitorNotice(gen, "info", "先にキーやマウスを 1 回動かすと、再開キーで開始できます")
							continue
						}
						if e.inspector == nil {
							arming = &hotkeyArming{
								items:     lastSession,
								startedAt: now,
							}
							setPollRate(true)
						} else {
							fg := e.inspector.Foreground()
							switch {
							case fg.Access == AccessBlocked:
								waitReleaseStartVK = true
								e.emitMonitorWarning(gen, uipiBlockedWarning)
							case fg.PID == 0 || fg.Transient:
								e.emitMonitorNotice(gen, "info", "通常のアプリ画面で再開キーを押してください")
							case fg.IsSelf:
								arming = &hotkeyArming{
									fromSelf:  true,
									items:     lastSession,
									startedAt: now,
								}
								setPollRate(true)
							default:
								arming = &hotkeyArming{
									targetPID: fg.PID,
									targetApp: fg.AppName,
									items:     lastSession,
									startedAt: now,
								}
								setPollRate(true)
							}
						}
					}
				}
			}

			// 4. Advance hotkey arming (wait until hotkey, modifiers, and session inputs are physically released).
			if arming != nil {
				now := e.now()
				if now.Sub(arming.startedAt) >= e.hotkeyReleaseTimeout {
					arming = nil
					e.emitMonitorNotice(gen, "info", "キーが押されたままのため再開を中止しました")
					continue
				}
				if e.inspector != nil && !arming.fromSelf {
					fg := e.inspector.Foreground()
					if fg.Access == AccessBlocked {
						arming = nil
						waitReleaseStartVK = true
						e.emitMonitorWarning(gen, uipiBlockedWarning)
						continue
					}
					if fg.PID != arming.targetPID || fg.Transient {
						arming = nil
						e.emitMonitorNotice(gen, "info", "画面が切り替わったため再開を中止しました")
						continue
					}
				}
				if e.allHotkeyRelevantKeysReleased(startVK, arming.items) {
					a := arming
					arming = nil
					if err := e.startBatchFromHotkey(gen, a.items, a.targetPID, a.targetApp, !a.fromSelf); err != nil {
						e.emitMonitorNotice(gen, "warning", err.Error())
					}
				}
				continue
			}

			// Pure idle with only startHotkey enabled: avoid querying foreground/process APIs.
			if !hasWorkers && !hasPending {
				captureCandPID = 0
				transientSince = time.Time{}
				switchCandPID = 0
				continue
			}

			if e.inspector == nil {
				continue
			}

			// 5. Retry pending releases for inputs whose target is now accessible.
			if hasPending {
				e.flushPendingReleases(gen)
			}

			if !hasWorkers {
				captureCandPID = 0
				transientSince = time.Time{}
				switchCandPID = 0
				continue
			}

			fg := e.inspector.Foreground()
			now := e.now()

			// 6. UIPI check on foreground window (always stop on AccessBlocked, even if focusGuard is OFF).
			if fg.Access == AccessBlocked {
				waitReleaseStartVK = true
				e.setFGAllowedIfCurrent(gen, false)
				e.stopAllFromMonitor(gen, "warning", "", true, true)
				captureCandPID = 0
				transientSince = time.Time{}
				switchCandPID = 0
				continue
			}
			if fg.Access == AccessUnknown && fg.PID != 0 && !fg.IsSelf {
				e.recordUnknownAccessOnce(gen, fg.PID)
			}

			// 7. Session target capture & focus guard evaluation.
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
						e.stopAllFromMonitor(gen, "info", "対象画面から離れたため、止めました", false, true)
						transientSince = time.Time{}
					}
				}
				continue
			}

			// Foreground is a different normal application.
			transientSince = time.Time{}
			if !focusGuard {
				switchCandPID = 0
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
				e.stopAllFromMonitor(gen, "info", msg, false, true)
				switchCandPID = 0
			}
		}
	}
}

func (e *Engine) allHotkeyRelevantKeysReleased(startVK uint16, items []SessionItem) bool {
	if e.keys == nil {
		return true
	}
	if startVK != 0 && e.keys.IsKeyDown(startVK) {
		return false
	}
	for _, modVK := range []uint16{vkShift, vkControl, vkMenu} {
		if e.keys.IsKeyDown(modVK) {
			return false
		}
	}
	for _, it := range items {
		if vk, ok := InputVKCode(Input{Kind: it.Kind, Name: it.Key}); ok {
			if e.keys.IsKeyDown(vk) {
				return false
			}
		}
	}
	return true
}

func (e *Engine) emitMonitorNotice(gen uint64, kind, msg string) {
	e.mu.Lock()
	if !e.isCurrentMonitorLocked(gen) || e.shuttingDown {
		e.mu.Unlock()
		return
	}
	e.recordNoticeLocked(kind, msg)
	cb := e.onState
	var snap Snapshot
	if cb != nil {
		snap = e.snapshotLocked()
	}
	e.mu.Unlock()
	if cb != nil {
		cb(snap)
	}
}

func (e *Engine) emitMonitorWarning(gen uint64, msg string) {
	e.mu.Lock()
	if !e.isCurrentMonitorLocked(gen) || e.shuttingDown {
		e.mu.Unlock()
		return
	}
	e.recordWarningLocked(msg)
	cb := e.onState
	var snap Snapshot
	if cb != nil {
		snap = e.snapshotLocked()
	}
	e.mu.Unlock()
	if cb != nil {
		cb(snap)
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

func (e *Engine) stopAllFromMonitor(gen uint64, noticeKind, noticeMsg string, uipiBlocked bool, isAutoStop bool) {
	e.mu.Lock()
	if !e.isCurrentMonitorLocked(gen) || (len(e.workers) == 0 && !uipiBlocked) {
		e.mu.Unlock()
		return
	}
	e.stopAllLocked(noticeKind, noticeMsg, uipiBlocked, isAutoStop)
}

func (e *Engine) flushPendingReleases(gen uint64) {
	e.mu.Lock()
	if !e.isCurrentMonitorLocked(gen) || len(e.pendingRelease) == 0 {
		e.mu.Unlock()
		return
	}

	changed := false
	for in := range e.pendingRelease {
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

// StopKey stops a single active keyboard input (idempotent if not active).
// Does NOT overwrite LastSession.
func (e *Engine) StopKey(keyName string) {
	e.stopInput(Input{Kind: KindKey, Name: keyName})
}

// StopMouse stops a single active mouse input (idempotent if not active).
// Does NOT overwrite LastSession.
func (e *Engine) StopMouse(button string) {
	e.stopInput(Input{Kind: KindMouse, Name: button})
}

func (e *Engine) stopInput(in Input) {
	e.mu.Lock()
	target := e.workers[in]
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
	e.stopAllLocked("", "", false, false)
}

// stopAllLocked requires e.mu to be held and releases e.mu before returning.
func (e *Engine) stopAllLocked(noticeKind, noticeMsg string, uipiBlocked bool, isAutoStop bool) {
	// Rule: update LastSession right before full stop when >= 1 worker is active.
	if len(e.workers) > 0 {
		e.lastSession = e.captureActiveAsSessionLocked()
		e.scheduleConfigSaveLocked()
	}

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

	if isAutoStop {
		e.autoStoppedAt = e.now()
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
// flushes persisted config, and waits up to timeout for all input releases to finish.
func (e *Engine) Shutdown(timeout time.Duration) error {
	e.mu.Lock()
	e.shuttingDown = true
	if len(e.workers) > 0 {
		e.lastSession = e.captureActiveAsSessionLocked()
		e.scheduleConfigSaveLocked()
	}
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

	// Always flush pending config writes even if worker/monitor shutdown times out.
	var cfgFlushErr error
	cfgClosed := false
	flushConfig := func() {
		if !cfgClosed {
			cfgClosed = true
			if err := e.cfgWriter.Close(time.Second); err != nil {
				cfgFlushErr = fmt.Errorf("設定の保存待機がタイムアウトしました: %w", err)
			}
		}
	}
	defer flushConfig()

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
			flushConfig()
			return errors.Join(errors.New("ワーカーの停止待機がタイムアウトしました"), cfgFlushErr)
		}
	}

	if monDone != nil {
		select {
		case <-monDone:
		case <-deadline.C:
			flushConfig()
			return errors.Join(errors.New("監視ループの終了待機がタイムアウトしました"), cfgFlushErr)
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

	flushConfig()
	if cfgFlushErr != nil {
		errs = append(errs, cfgFlushErr)
	}

	select {
	case <-e.notifierDone:
	case <-deadline.C:
		errs = append(errs, errors.New("状態通知処理の終了待機がタイムアウトしました"))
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

// releaseTracked sends Up and records whether delivery was uncertain before/after Up.
// Must never acquire e.mu.
func (e *Engine) releaseTracked(w *worker) error {
	before := e.deliveryUncertain(w.input)
	err := e.release(w.input)
	w.pendingRelease = err != nil || before || e.deliveryUncertain(w.input)
	return err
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
	// Mouse hold binds to the RootHWND where Down was first sent, and requires
	// client-area placement + 150ms stability before re-pressing after leaving.
	var (
		boundHWND    uintptr
		restoreSince time.Time
	)
	// Physical release detection: only activates after observing IsKeyDown==true once.
	vk, hasVK := InputVKCode(w.input)
	var (
		sawPhysicalDown bool
		releasedSince   time.Time
	)

	releaseHeld := func() error {
		if !isPressed {
			return nil
		}
		isPressed = false
		sawPhysicalDown = false
		releasedSince = time.Time{}
		return e.releaseTracked(w)
	}

	for {
		if ctx.Err() != nil {
			return releaseHeld()
		}

		now := e.now()
		allowed := e.canDeliver(w.input)

		if allowed && w.input.Kind == KindMouse && e.inspector != nil {
			dest := e.inspector.Destination(w.input)
			validClient := dest.RootHWND != 0 && dest.InClientArea && !dest.IsSelf && !dest.Transient && dest.Access != AccessBlocked
			if !validClient {
				allowed = false
				restoreSince = time.Time{}
			} else if boundHWND != 0 && dest.RootHWND != boundHWND {
				// Left bound window: always release regardless of FocusGuard.
				allowed = false
				restoreSince = time.Time{}
			} else if !isPressed && boundHWND != 0 && dest.RootHWND == boundHWND {
				// Returning to the bound window requires 150ms stability before re-Down.
				if restoreSince.IsZero() {
					restoreSince = now
				}
				if now.Sub(restoreSince) < e.mouseHoldRestore {
					allowed = false
				}
			} else if !isPressed && boundHWND == 0 {
				// First bind must match the foreground app PID to avoid grabbing a window on another monitor.
				if dest.PID != e.inspector.Foreground().PID {
					allowed = false
				} else {
					boundHWND = dest.RootHWND
				}
			}
		} else if !allowed {
			restoreSince = time.Time{}
		}

		if allowed {
			e.setWaitingTarget(w, false)
			if !isPressed {
				if err := e.sender.Down(w.input); err != nil {
					return err
				}
				isPressed = true
				sawPhysicalDown = false
				releasedSince = time.Time{}
				restoreSince = time.Time{}
			} else if hasVK && e.keys != nil {
				// Re-assert hold if user physically pressed & released the same key/button.
				if e.keys.IsKeyDown(vk) {
					sawPhysicalDown = true
					releasedSince = time.Time{}
				} else if sawPhysicalDown {
					if releasedSince.IsZero() {
						releasedSince = now
					} else if now.Sub(releasedSince) >= e.holdReassertDelay {
						if err := e.sender.Down(w.input); err != nil {
							return errors.Join(err, releaseHeld())
						}
						sawPhysicalDown = false
						releasedSince = time.Time{}
					}
				}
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
