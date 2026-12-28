import { useState, useEffect, useRef, useCallback } from 'react';
import {
    GetState,
    SetFocusGuard,
    SetStopKey,
    StartRepeat,
    StopRepeat,
    StartHold,
    StopHold,
    StartMouseRepeat,
    StopMouseRepeat,
    StopAll,
} from '../wailsjs/go/main/App';
import { macro } from '../wailsjs/go/models';
import { EventsOn } from '../wailsjs/runtime/runtime';
import { VirtualKeyboard, KeyboardMode } from './components/VirtualKeyboard';
import './App.css';

const MIN_INTERVAL_MS = 40;
const MAX_INTERVAL_MS = 3600000;

const STOP_KEY_OPTIONS = [
    { id: 'f8', label: 'F8' },
    { id: 'f9', label: 'F9' },
    { id: 'esc', label: 'Esc' },
] as const;

type BannerState = {
    kind: 'info' | 'warning' | 'error';
    text: string;
} | null;

type SnapshotState = {
    seq: number;
    repeatKey: macro.ActiveEntry | null;
    holdKey: macro.ActiveEntry | null;
    mouseClick: macro.ActiveEntry | null;
    targetApp: string;
    stopKey: string;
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
    repeatKey: null,
    holdKey: null,
    mouseClick: null,
    targetApp: '',
    stopKey: 'f8',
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
        repeatKey: raw.repeatKey ?? null,
        holdKey: raw.holdKey ?? null,
        mouseClick: raw.mouseClick ?? null,
        targetApp: raw.targetApp ?? '',
        stopKey: raw.stopKey || 'f8',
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
    const [mode, setMode] = useState<KeyboardMode>('repeat');
    const [msecInput, setMsecInput] = useState('500');
    const [mouseMsecInput, setMouseMsecInput] = useState('500');
    const [snapshot, setSnapshot] = useState<SnapshotState>(EMPTY_SNAPSHOT);
    const [banner, setBanner] = useState<BannerState>(null);

    const lastSeqRef = useRef(0);
    const lastErrorSeqRef = useRef(0);
    const lastWarningSeqRef = useRef(0);
    const lastNoticeSeqRef = useRef(0);
    const busyRef = useRef(false);

    const applySnapshot = useCallback((raw: Partial<macro.Snapshot> | null | undefined) => {
        const next = normalizeSnapshot(raw);
        if (next.seq < lastSeqRef.current) {
            return;
        }
        lastSeqRef.current = next.seq;
        setSnapshot(next);

        // Update all monotonic sequence counters first, then pick highest-priority message.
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
        }
    }, []);

    useEffect(() => {
        let active = true;

        const unsubscribe = EventsOn('stateChanged', (raw: macro.Snapshot) => {
            if (!active) return;
            applySnapshot(raw);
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

    const blurActiveElement = () => {
        if (document.activeElement instanceof HTMLElement) {
            document.activeElement.blur();
        }
    };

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
            // Clicking any currently active key stops it immediately, even from the other mode tab.
            if (snapshot.repeatKey?.key === keyName) {
                await StopRepeat();
            } else if (snapshot.holdKey?.key === keyName) {
                await StopHold();
            } else if (mode === 'repeat') {
                const { value, error } = parseIntervalMs(msecInput);
                if (error || value === undefined) {
                    setBanner({ kind: 'error', text: error ?? '連打間隔が不正です' });
                    return;
                }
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

    const handleMouseClick = async (buttonType: string) => {
        blurActiveElement();
        if (busyRef.current) return;
        busyRef.current = true;

        try {
            if (snapshot.mouseClick?.key === buttonType) {
                await StopMouseRepeat();
            } else {
                const { value, error } = parseIntervalMs(mouseMsecInput);
                if (error || value === undefined) {
                    setBanner({ kind: 'error', text: error ?? '連打間隔が不正です' });
                    return;
                }
                setBanner(null);
                await StartMouseRepeat(buttonType, value);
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

    const handleFocusGuardChange = async (enabled: boolean) => {
        blurActiveElement();
        try {
            await SetFocusGuard(enabled);
            applySnapshot(await GetState());
        } catch (err) {
            setBanner({ kind: 'error', text: formatError(err) });
        }
    };

    const { repeatKey, holdKey, mouseClick, targetApp, stopKey, focusGuard, pendingRelease } = snapshot;
    const stopKeyLabel = formatStopKeyLabel(stopKey);

    const activeEntries = [repeatKey, holdKey, mouseClick].filter(
        (e): e is macro.ActiveEntry => e !== null
    );
    const hasActive = activeEntries.length > 0;
    const allWaiting = hasActive && activeEntries.every((e) => e.waitingTarget);

    let statusText = '待機中';
    let statusState: 'idle' | 'waiting' | 'running' = 'idle';
    if (allWaiting) {
        statusText = targetApp
            ? `${targetApp} に戻ると再開します`
            : '使いたいアプリに切り替えると始まります';
        statusState = 'waiting';
    } else if (hasActive) {
        statusText = targetApp ? `${targetApp} に送信中` : '送信中';
        statusState = 'running';
    }

    const activeBanner: BannerState =
        pendingRelease > 0
            ? {
                  kind: 'warning',
                  text: '離せていないキーがあります。通常の画面へ戻るか、該当キーを一度押してください',
              }
            : banner;

    const renderMouseButton = (buttonType: 'left' | 'right', label: string) => {
        const isActive = mouseClick?.key === buttonType;
        const isWaiting = isActive && Boolean(mouseClick?.waitingTarget);
        const disabled = mouseClick !== null && !isActive;

        const classes = ['mouse-btn'];
        if (isActive) {
            classes.push(isWaiting ? 'is-repeat-waiting' : 'is-repeat-active');
        }
        if (disabled) classes.push('is-disabled');

        return (
            <button
                type="button"
                className={classes.join(' ')}
                disabled={disabled}
                aria-pressed={isActive}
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
                    <span className="status-text">{statusText}</span>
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

                    <label className="stop-key-control">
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

            {/* 通知用の固定行（表示切替でレイアウトがずれないよう常に2行分の高さを確保） */}
            <div className={`notice-slot ${activeBanner ? `kind-${activeBanner.kind}` : 'is-empty'}`} role="status" aria-live="polite">
                {activeBanner ? (
                    <>
                        <span className="notice-text">{activeBanner.text}</span>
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
                    </>
                ) : (
                    <span className="notice-placeholder">
                        {stopKey === 'esc'
                            ? 'Ctrl 長押し中の Esc はスタートメニューが開く場合があります'
                            : `作動中は ${stopKeyLabel} でいつでも停止できます`}
                    </span>
                )}
            </div>

            {/* メイン操作面（左: 統合キーボード / 右: マウス連打＆停止スイッチ） */}
            <main className="console-grid">
                <section className="plate keyboard-plate">
                    <div className="plate-header">
                        <div className="mode-switch" role="group" aria-label="キーボード操作モード">
                            <button
                                type="button"
                                aria-pressed={mode === 'repeat'}
                                className={`mode-tab mode-repeat ${mode === 'repeat' ? 'is-selected' : ''}`}
                                onClick={() => {
                                    blurActiveElement();
                                    setMode('repeat');
                                }}
                            >
                                <span className="legend-dash" aria-hidden="true" />
                                連打
                                {repeatKey && <span className="tab-active-key">{repeatKey.key.toUpperCase()}</span>}
                            </button>
                            <button
                                type="button"
                                aria-pressed={mode === 'hold'}
                                className={`mode-tab mode-hold ${mode === 'hold' ? 'is-selected' : ''}`}
                                onClick={() => {
                                    blurActiveElement();
                                    setMode('hold');
                                }}
                            >
                                <span className="legend-solid" aria-hidden="true" />
                                長押し
                                {holdKey && <span className="tab-active-key">{holdKey.key.toUpperCase()}</span>}
                            </button>
                        </div>

                        <label className={`interval-field ${mode === 'hold' ? 'is-hidden' : ''}`}>
                            <span className="control-label">間隔</span>
                            <input
                                type="number"
                                value={msecInput}
                                onChange={(e) => setMsecInput(e.target.value)}
                                min={MIN_INTERVAL_MS}
                                max={MAX_INTERVAL_MS}
                                step={10}
                                disabled={mode === 'hold'}
                            />
                            <span className="unit">ms</span>
                        </label>
                    </div>

                    <VirtualKeyboard
                        mode={mode}
                        repeatKey={repeatKey}
                        holdKey={holdKey}
                        onKeyClick={handleKeyClick}
                    />
                </section>

                <aside className="side-column">
                    <section className="plate mouse-plate">
                        <div className="plate-header">
                            <span className="plate-title">マウス連打</span>
                            <label className="interval-field">
                                <input
                                    type="number"
                                    value={mouseMsecInput}
                                    onChange={(e) => setMouseMsecInput(e.target.value)}
                                    min={MIN_INTERVAL_MS}
                                    max={MAX_INTERVAL_MS}
                                    step={10}
                                    aria-label="マウス連打間隔（ミリ秒）"
                                />
                                <span className="unit">ms</span>
                            </label>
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
