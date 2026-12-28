import { useState, useEffect, useRef, useCallback, useMemo } from 'react';
import {
    GetPreferences,
    GetState,
    SetFocusGuard,
    SetStartHotkey,
    SetStopKey,
    StartHold,
    StartMouseHold,
    StartMouseRepeat,
    StartRepeat,
    StopAll,
    StopKey,
    StopMouse,
    UpdatePreferences,
} from '../wailsjs/go/main/App';
import { macro } from '../wailsjs/go/models';
import { EventsOn } from '../wailsjs/runtime/runtime';
import { VirtualKeyboard, ActionMode } from './components/VirtualKeyboard';
import './App.css';

const MIN_INTERVAL_MS = 40;
const MAX_INTERVAL_MS = 3600000;
const MAX_CONCURRENT_ACTIVE = 8;

const STOP_KEY_OPTIONS = [
    { id: 'f8', label: 'F8' },
    { id: 'f9', label: 'F9' },
    { id: 'esc', label: 'Esc' },
] as const;

const START_HOTKEY_OPTIONS = [
    { id: '', label: 'なし' },
    { id: 'f6', label: 'F6' },
    { id: 'f7', label: 'F7' },
] as const;

const KEY_DISPLAY_LABELS: Record<string, string> = {
    space: 'Space',
    enter: 'Enter',
    shift: 'Shift',
    ctrl: 'Ctrl',
    up: '↑',
    down: '↓',
    left: '←',
    right: '→',
};

type BannerState = {
    kind: 'info' | 'warning' | 'error';
    text: string;
} | null;

type SnapshotState = {
    seq: number;
    active: macro.ActiveEntry[];
    lastSession: macro.SessionItem[];
    targetApp: string;
    stopKey: string;
    startHotkey: string;
    focusGuard: boolean;
    uipiWarning: string;
    warningSeq: number;
    notice: string;
    noticeKind: string;
    noticeSeq: number;
    lastError: string;
    errorSeq: number;
    pendingRelease: number;
};

const EMPTY_SNAPSHOT: SnapshotState = {
    seq: 0,
    active: [],
    lastSession: [],
    targetApp: '',
    stopKey: 'f8',
    startHotkey: '',
    focusGuard: true,
    uipiWarning: '',
    warningSeq: 0,
    notice: '',
    noticeKind: '',
    noticeSeq: 0,
    lastError: '',
    errorSeq: 0,
    pendingRelease: 0,
};

function normalizeSnapshot(raw: Partial<macro.Snapshot> | null | undefined): SnapshotState {
    if (!raw) return EMPTY_SNAPSHOT;
    return {
        seq: typeof raw.seq === 'number' ? raw.seq : 0,
        active: Array.isArray(raw.active) ? raw.active : [],
        lastSession: Array.isArray(raw.lastSession) ? raw.lastSession : [],
        targetApp: raw.targetApp ?? '',
        stopKey: raw.stopKey || 'f8',
        startHotkey: raw.startHotkey ?? '',
        focusGuard: typeof raw.focusGuard === 'boolean' ? raw.focusGuard : true,
        uipiWarning: raw.uipiWarning ?? '',
        warningSeq: typeof raw.warningSeq === 'number' ? raw.warningSeq : 0,
        notice: raw.notice ?? '',
        noticeKind: raw.noticeKind ?? '',
        noticeSeq: typeof raw.noticeSeq === 'number' ? raw.noticeSeq : 0,
        lastError: raw.lastError ?? '',
        errorSeq: typeof raw.errorSeq === 'number' ? raw.errorSeq : 0,
        pendingRelease: typeof raw.pendingRelease === 'number' ? raw.pendingRelease : 0,
    };
}

function formatError(err: unknown): string {
    if (typeof err === 'string') return err;
    if (err instanceof Error) return err.message;
    return String(err);
}

function formatStopKeyLabel(stopKey: string): string {
    const found = STOP_KEY_OPTIONS.find((opt) => opt.id === stopKey);
    return found ? found.label : stopKey.toUpperCase();
}

function formatStartHotkeyLabel(startHotkey: string): string {
    const found = START_HOTKEY_OPTIONS.find((opt) => opt.id === startHotkey);
    return found ? found.label : startHotkey.toUpperCase();
}

function formatSessionItem(item: macro.SessionItem): string {
    const name =
        item.kind === 'mouse'
            ? item.key === 'left'
                ? '左クリック'
                : '右クリック'
            : KEY_DISPLAY_LABELS[item.key] ?? item.key.toUpperCase();
    if (item.mode === 'hold') {
        return `${name} 長押し`;
    }
    return `${name} 連打 ${item.intervalMs ?? 500}ms`;
}

function formatSessionPreview(hotkeyLabel: string, items: macro.SessionItem[]): string {
    if (items.length === 0) {
        return `先にキーやマウスを 1 回動かすと、${hotkeyLabel} で再開できます`;
    }
    const head = items.slice(0, 2).map(formatSessionItem).join('、');
    const rest = items.length - 2;
    const body = rest > 0 ? `${head}、ほか${rest}件` : head;
    return `${hotkeyLabel} で再開: ${body}`;
}

function parseIntervalMs(raw: string): { value?: number; error?: string } {
    const trimmed = raw.trim();
    if (trimmed === '') {
        return { error: `${MIN_INTERVAL_MS}ms 以上で入力してください` };
    }
    const parsed = Number(trimmed);
    if (!Number.isFinite(parsed) || !Number.isInteger(parsed)) {
        return { error: `${MIN_INTERVAL_MS}ms 以上の整数で入力してください` };
    }
    if (parsed < MIN_INTERVAL_MS) {
        return { error: `${MIN_INTERVAL_MS}ms 以上で入力してください` };
    }
    if (parsed > MAX_INTERVAL_MS) {
        return { error: `${MAX_INTERVAL_MS}ms 以下で入力してください` };
    }
    return { value: parsed };
}

function App() {
    const [keyMode, setKeyMode] = useState<ActionMode>('repeat');
    const [mouseMode, setMouseMode] = useState<ActionMode>('repeat');
    const [msecInput, setMsecInput] = useState('500');
    const [mouseMsecInput, setMouseMsecInput] = useState('500');
    const [snapshot, setSnapshot] = useState<SnapshotState>(EMPTY_SNAPSHOT);
    const [banner, setBanner] = useState<BannerState>(null);

    const lastValidPrefsRef = useRef<macro.Preferences>({
        keyIntervalMs: 500,
        mouseIntervalMs: 500,
        keyboardMode: 'repeat',
        mouseMode: 'repeat',
    });
    const lastSeqRef = useRef(0);
    const lastErrorSeqRef = useRef(0);
    const lastWarningSeqRef = useRef(0);
    const lastNoticeSeqRef = useRef(0);
    const prevActiveCountRef = useRef(0);
    const busyRef = useRef(false);

    const keyIntervalCheck = useMemo(() => parseIntervalMs(msecInput), [msecInput]);
    const mouseIntervalCheck = useMemo(() => parseIntervalMs(mouseMsecInput), [mouseMsecInput]);

    const applySnapshot = useCallback((raw: Partial<macro.Snapshot> | null | undefined) => {
        const next = normalizeSnapshot(raw);
        if (next.seq < lastSeqRef.current) {
            return;
        }
        lastSeqRef.current = next.seq;
        const prevActiveCount = prevActiveCountRef.current;
        prevActiveCountRef.current = next.active.length;
        setSnapshot(next);

        let picked: BannerState = null;
        if (next.errorSeq > lastErrorSeqRef.current) {
            lastErrorSeqRef.current = next.errorSeq;
            if (next.lastError) {
                picked = { kind: 'error', text: next.lastError };
            }
        }
        if (next.warningSeq > lastWarningSeqRef.current) {
            lastWarningSeqRef.current = next.warningSeq;
            if (!picked && next.uipiWarning) {
                picked = { kind: 'warning', text: next.uipiWarning };
            }
        }
        if (next.noticeSeq > lastNoticeSeqRef.current) {
            lastNoticeSeqRef.current = next.noticeSeq;
            if (!picked && next.notice) {
                const kind = next.noticeKind === 'warning' ? 'warning' : 'info';
                picked = { kind, text: next.notice };
            }
        }
        if (picked) {
            setBanner(picked);
        } else if (prevActiveCount === 0 && next.active.length > 0) {
            // Clear stale previous-session banners when a new session starts (including via hotkey).
            setBanner(null);
        }
    }, []);

    useEffect(() => {
        let active = true;

        const unsubscribe = EventsOn('stateChanged', (raw: macro.Snapshot) => {
            if (!active) return;
            applySnapshot(raw);
        });

        // Load UI preferences once on startup so live state events never overwrite edits.
        GetPreferences()
            .then((prefs) => {
                if (!active || !prefs) return;
                const kMs = prefs.keyIntervalMs >= MIN_INTERVAL_MS ? prefs.keyIntervalMs : 500;
                const mMs = prefs.mouseIntervalMs >= MIN_INTERVAL_MS ? prefs.mouseIntervalMs : 500;
                const kMode: ActionMode = prefs.keyboardMode === 'hold' ? 'hold' : 'repeat';
                const mMode: ActionMode = prefs.mouseMode === 'hold' ? 'hold' : 'repeat';
                lastValidPrefsRef.current = {
                    keyIntervalMs: kMs,
                    mouseIntervalMs: mMs,
                    keyboardMode: kMode,
                    mouseMode: mMode,
                };
                setMsecInput(String(kMs));
                setMouseMsecInput(String(mMs));
                setKeyMode(kMode);
                setMouseMode(mMode);
            })
            .catch(() => {
                // Keep defaults on failure.
            });

        GetState()
            .then((raw) => {
                if (!active) return;
                applySnapshot(raw);
            })
            .catch((err) => {
                if (!active) return;
                setBanner({ kind: 'error', text: `状態の取得に失敗しました: ${formatError(err)}` });
            });

        return () => {
            active = false;
            unsubscribe();
        };
    }, [applySnapshot]);

    const persistPreferences = useCallback((patch: Partial<macro.Preferences>) => {
        const merged: macro.Preferences = {
            ...lastValidPrefsRef.current,
            ...patch,
        };
        lastValidPrefsRef.current = merged;
        UpdatePreferences(merged).catch(() => {
            // Validation/shutdown errors are handled on explicit start actions.
        });
    }, []);

    const commitKeyInterval = useCallback(() => {
        const check = parseIntervalMs(msecInput);
        if (check.value !== undefined) {
            persistPreferences({ keyIntervalMs: check.value });
        }
    }, [msecInput, persistPreferences]);

    const commitMouseInterval = useCallback(() => {
        const check = parseIntervalMs(mouseMsecInput);
        if (check.value !== undefined) {
            persistPreferences({ mouseIntervalMs: check.value });
        }
    }, [mouseMsecInput, persistPreferences]);

    const blurActiveElement = () => {
        if (document.activeElement instanceof HTMLElement) {
            document.activeElement.blur();
        }
    };

    const { activeKeys, activeMice, keyRepeatCount, keyHoldCount } = useMemo(() => {
        const keys = new Map<string, macro.ActiveEntry>();
        const mice = new Map<string, macro.ActiveEntry>();
        let kRep = 0;
        let kHold = 0;
        for (const item of snapshot.active) {
            if (item.kind === 'key') {
                keys.set(item.key, item);
                if (item.mode === 'repeat') kRep++;
                else if (item.mode === 'hold') kHold++;
            } else if (item.kind === 'mouse') {
                mice.set(item.key, item);
            }
        }
        return { activeKeys: keys, activeMice: mice, keyRepeatCount: kRep, keyHoldCount: kHold };
    }, [snapshot.active]);

    const handleAllStop = async () => {
        blurActiveElement();
        try {
            await StopAll();
            applySnapshot(await GetState());
        } catch (err) {
            setBanner({ kind: 'error', text: formatError(err) });
        }
    };

    const handleKeyClick = async (keyName: string) => {
        blurActiveElement();
        if (busyRef.current) return;
        busyRef.current = true;

        try {
            if (activeKeys.has(keyName)) {
                await StopKey(keyName);
            } else if (keyMode === 'repeat') {
                const { value, error } = parseIntervalMs(msecInput);
                if (error || value === undefined) {
                    setBanner({ kind: 'error', text: error ?? '連打間隔が不正です' });
                    return;
                }
                persistPreferences({ keyIntervalMs: value });
                setBanner(null);
                await StartRepeat(keyName, value);
            } else {
                setBanner(null);
                await StartHold(keyName);
            }
            applySnapshot(await GetState());
        } catch (err) {
            setBanner({ kind: 'error', text: formatError(err) });
        } finally {
            busyRef.current = false;
        }
    };

    const handleMouseClick = async (buttonType: 'left' | 'right') => {
        blurActiveElement();
        if (busyRef.current) return;
        busyRef.current = true;

        try {
            if (activeMice.has(buttonType)) {
                await StopMouse(buttonType);
            } else if (mouseMode === 'repeat') {
                const { value, error } = parseIntervalMs(mouseMsecInput);
                if (error || value === undefined) {
                    setBanner({ kind: 'error', text: error ?? '連打間隔が不正です' });
                    return;
                }
                persistPreferences({ mouseIntervalMs: value });
                setBanner(null);
                await StartMouseRepeat(buttonType, value);
            } else {
                setBanner(null);
                await StartMouseHold(buttonType);
            }
            applySnapshot(await GetState());
        } catch (err) {
            setBanner({ kind: 'error', text: formatError(err) });
        } finally {
            busyRef.current = false;
        }
    };

    const handleStopKeyChange = async (newStopKey: string) => {
        blurActiveElement();
        try {
            await SetStopKey(newStopKey);
            applySnapshot(await GetState());
        } catch (err) {
            setBanner({ kind: 'error', text: formatError(err) });
        }
    };

    const handleStartHotkeyChange = async (newStartHotkey: string) => {
        blurActiveElement();
        try {
            await SetStartHotkey(newStartHotkey);
            applySnapshot(await GetState());
        } catch (err) {
            setBanner({ kind: 'error', text: formatError(err) });
        }
    };

    const handleFocusGuardChange = async (enabled: boolean) => {
        blurActiveElement();
        try {
            await SetFocusGuard(enabled);
            applySnapshot(await GetState());
        } catch (err) {
            setBanner({ kind: 'error', text: formatError(err) });
        }
    };

    const handleKeyModeChange = (next: ActionMode) => {
        blurActiveElement();
        setKeyMode(next);
        persistPreferences({ keyboardMode: next });
    };

    const handleMouseModeChange = (next: ActionMode) => {
        blurActiveElement();
        setMouseMode(next);
        persistPreferences({ mouseMode: next });
    };

    const { active, lastSession, targetApp, stopKey, startHotkey, focusGuard, pendingRelease } = snapshot;
    const stopKeyLabel = formatStopKeyLabel(stopKey);
    const startHotkeyLabel = formatStartHotkeyLabel(startHotkey);
    const activeCount = active.length;
    const hasActive = activeCount > 0;
    const canStartMore = activeCount < MAX_CONCURRENT_ACTIVE;
    const allWaiting = hasActive && active.every((e) => e.waitingTarget);

    let statusState: 'idle' | 'waiting' | 'running' = 'idle';
    let statusApp = '';
    let statusSuffix = '待機中';
    if (allWaiting) {
        statusState = 'waiting';
        if (targetApp) {
            statusApp = targetApp;
            statusSuffix = ` に戻ると再開・${activeCount}件`;
        } else {
            statusSuffix = `使いたいアプリに切り替えると開始・${activeCount}件`;
        }
    } else if (hasActive) {
        statusState = 'running';
        if (targetApp) {
            statusApp = targetApp;
            statusSuffix = ` に送信中・${activeCount}件`;
        } else {
            statusSuffix = `送信中・${activeCount}件`;
        }
    }

    const activeBanner: BannerState =
        pendingRelease > 0
            ? {
                  kind: 'warning',
                  text: '離せていないキーがあります。通常の画面へ戻るか、該当キーを一度押してください',
              }
            : banner;

    let placeholderText = `作動中は ${stopKeyLabel} でいつでも停止できます`;
    if (hasActive) {
        placeholderText =
            stopKey === 'esc'
                ? 'Ctrl 長押し中の Esc はスタートメニューが開く場合があります'
                : `作動中は ${stopKeyLabel} でいつでも停止できます`;
    } else if (startHotkey !== '') {
        placeholderText = formatSessionPreview(startHotkeyLabel, lastSession);
    } else if (stopKey === 'esc') {
        placeholderText = 'Ctrl 長押し中の Esc はスタートメニューが開く場合があります';
    }

    const keyIntervalInvalid = keyMode === 'repeat' && keyIntervalCheck.value === undefined;
    const mouseIntervalInvalid = mouseMode === 'repeat' && mouseIntervalCheck.value === undefined;

    const renderMouseButton = (buttonType: 'left' | 'right', label: string) => {
        const entry = activeMice.get(buttonType);
        const isActive = entry !== undefined;
        const isRepeat = entry?.mode === 'repeat';
        const isHold = entry?.mode === 'hold';
        const isWaiting = Boolean(entry?.waitingTarget);
        const disabled = !isActive && (!canStartMore || mouseIntervalInvalid);

        const classes = ['mouse-btn'];
        if (isRepeat) {
            classes.push(isWaiting ? 'is-repeat-waiting' : 'is-repeat-active');
        } else if (isHold) {
            classes.push(isWaiting ? 'is-hold-waiting' : 'is-hold-active');
        }
        if (disabled) classes.push('is-disabled');

        let ariaLabel = `${label}を${mouseMode === 'repeat' ? '連打' : '長押し'}開始`;
        if (isRepeat) ariaLabel = `${label}連打中、押すと停止`;
        else if (isHold) ariaLabel = `${label}長押し中、押すと停止`;

        return (
            <button
                type="button"
                className={classes.join(' ')}
                disabled={disabled}
                aria-pressed={isActive}
                aria-label={ariaLabel}
                title={ariaLabel}
                onClick={() => handleMouseClick(buttonType)}
            >
                <span className="keycap-led" aria-hidden="true" />
                <span className="mouse-btn-label">{label}</span>
            </button>
        );
    };

    return (
        <div className="console-shell">
            {/* 上部ステータスバー */}
            <header className="top-bar">
                <div className="target-status" data-state={statusState}>
                    <span className="status-dot" aria-hidden="true" />
                    {statusApp && <span className="status-app">{statusApp}</span>}
                    <span className="status-suffix">{statusSuffix}</span>
                </div>

                <div className="top-controls">
                    <button
                        type="button"
                        role="switch"
                        aria-checked={focusGuard}
                        className={`guard-toggle ${focusGuard ? 'is-on' : ''}`}
                        title="別のアプリに切り替えたとき自動で停止します"
                        onClick={() => handleFocusGuardChange(!focusGuard)}
                    >
                        <span className="control-label">別アプリで停止</span>
                        <span className="toggle-track" aria-hidden="true">
                            <span className="toggle-thumb" />
                        </span>
                    </button>

                    <label className="key-select-control">
                        <span className="control-label">再開キー</span>
                        <select
                            value={startHotkey}
                            onChange={(e) => handleStartHotkeyChange(e.target.value)}
                        >
                            {START_HOTKEY_OPTIONS.map((opt) => (
                                <option key={opt.id || 'off'} value={opt.id}>
                                    {opt.label}
                                </option>
                            ))}
                        </select>
                    </label>

                    <label className="key-select-control">
                        <span className="control-label">停止キー</span>
                        <select
                            value={stopKey}
                            onChange={(e) => handleStopKeyChange(e.target.value)}
                        >
                            {STOP_KEY_OPTIONS.map((opt) => (
                                <option key={opt.id} value={opt.id}>
                                    {opt.label}
                                </option>
                            ))}
                        </select>
                    </label>
                </div>
            </header>

            {/* 通知用の固定2行スロット（バナーのみ aria-live、プレビューは読み上げ対象外） */}
            <div className={`notice-slot ${activeBanner ? `kind-${activeBanner.kind}` : 'is-empty'}`}>
                {activeBanner ? (
                    <div className="notice-live" role="status" aria-live="polite">
                        <span className="notice-text" title={activeBanner.text}>{activeBanner.text}</span>
                        {pendingRelease === 0 && (
                            <button
                                type="button"
                                className="notice-close"
                                aria-label="通知を閉じる"
                                onClick={() => setBanner(null)}
                            >
                                ×
                            </button>
                        )}
                    </div>
                ) : (
                    <span className="notice-placeholder">{placeholderText}</span>
                )}
            </div>

            {/* メイン操作面（左: 統合キーボード / 右: マウス＆停止スイッチ） */}
            <main className="console-grid">
                <section className="plate keyboard-plate">
                    <div className="plate-header">
                        <div className="mode-switch" role="group" aria-label="キーボード操作モード">
                            <button
                                type="button"
                                aria-pressed={keyMode === 'repeat'}
                                className={`mode-tab mode-repeat ${keyMode === 'repeat' ? 'is-selected' : ''}`}
                                onClick={() => handleKeyModeChange('repeat')}
                            >
                                <span className="legend-dash" aria-hidden="true" />
                                連打
                                <span className={`tab-count ${keyRepeatCount > 0 ? 'has-count' : ''}`}>
                                    {keyRepeatCount > 0 ? keyRepeatCount : ''}
                                </span>
                            </button>
                            <button
                                type="button"
                                aria-pressed={keyMode === 'hold'}
                                className={`mode-tab mode-hold ${keyMode === 'hold' ? 'is-selected' : ''}`}
                                onClick={() => handleKeyModeChange('hold')}
                            >
                                <span className="legend-solid" aria-hidden="true" />
                                長押し
                                <span className={`tab-count ${keyHoldCount > 0 ? 'has-count' : ''}`}>
                                    {keyHoldCount > 0 ? keyHoldCount : ''}
                                </span>
                            </button>
                        </div>

                        <label
                            className={`interval-field ${keyMode === 'hold' ? 'is-hidden' : ''} ${
                                keyIntervalInvalid ? 'is-invalid' : ''
                            }`}
                            title={keyIntervalInvalid ? keyIntervalCheck.error : undefined}
                        >
                            <span className="control-label">間隔</span>
                            <input
                                type="number"
                                value={msecInput}
                                onChange={(e) => setMsecInput(e.target.value)}
                                onBlur={commitKeyInterval}
                                onKeyDown={(e) => {
                                    if (e.key === 'Enter') {
                                        commitKeyInterval();
                                        blurActiveElement();
                                    }
                                }}
                                min={MIN_INTERVAL_MS}
                                max={MAX_INTERVAL_MS}
                                step={10}
                                disabled={keyMode === 'hold'}
                                aria-invalid={keyIntervalInvalid}
                            />
                            <span className="unit">ms</span>
                        </label>
                    </div>

                    <VirtualKeyboard
                        mode={keyMode}
                        activeKeys={activeKeys}
                        canStartMore={canStartMore}
                        startBlockedByInput={keyIntervalInvalid}
                        onKeyClick={handleKeyClick}
                    />
                </section>

                <aside className="side-column">
                    <section className="plate mouse-plate">
                        <div className="mouse-header">
                            <div className="mouse-header-row">
                                <span className="plate-title">マウス</span>
                                <div className="mode-switch mode-switch-compact" role="group" aria-label="マウス操作モード">
                                    <button
                                        type="button"
                                        aria-pressed={mouseMode === 'repeat'}
                                        className={`mode-tab mode-tab-compact mode-repeat ${
                                            mouseMode === 'repeat' ? 'is-selected' : ''
                                        }`}
                                        onClick={() => handleMouseModeChange('repeat')}
                                    >
                                        連打
                                    </button>
                                    <button
                                        type="button"
                                        aria-pressed={mouseMode === 'hold'}
                                        className={`mode-tab mode-tab-compact mode-hold ${
                                            mouseMode === 'hold' ? 'is-selected' : ''
                                        }`}
                                        onClick={() => handleMouseModeChange('hold')}
                                    >
                                        長押し
                                    </button>
                                </div>
                            </div>

                            <div className="mouse-interval-row">
                                <label
                                    className={`interval-field ${mouseMode === 'hold' ? 'is-hidden' : ''} ${
                                        mouseIntervalInvalid ? 'is-invalid' : ''
                                    }`}
                                    title={mouseIntervalInvalid ? mouseIntervalCheck.error : undefined}
                                >
                                    <span className="control-label">間隔</span>
                                    <input
                                        type="number"
                                        value={mouseMsecInput}
                                        onChange={(e) => setMouseMsecInput(e.target.value)}
                                        onBlur={commitMouseInterval}
                                        onKeyDown={(e) => {
                                            if (e.key === 'Enter') {
                                                commitMouseInterval();
                                                blurActiveElement();
                                            }
                                        }}
                                        min={MIN_INTERVAL_MS}
                                        max={MAX_INTERVAL_MS}
                                        step={10}
                                        disabled={mouseMode === 'hold'}
                                        aria-invalid={mouseIntervalInvalid}
                                        aria-label="マウス連打間隔（ミリ秒）"
                                    />
                                    <span className="unit">ms</span>
                                </label>
                            </div>
                        </div>

                        <div className="mouse-actions">
                            {renderMouseButton('left', '左クリック')}
                            {renderMouseButton('right', '右クリック')}
                        </div>
                    </section>

                    <button
                        type="button"
                        className={`stop-all-btn ${hasActive ? 'is-armed' : ''}`}
                        onClick={handleAllStop}
                    >
                        <span>すべて停止</span>
                        <kbd className="stop-kbd">{stopKeyLabel}</kbd>
                    </button>
                </aside>
            </main>
        </div>
    );
}

export default App;
