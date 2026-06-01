import { useState, useEffect } from 'react'; // ★ useEffect を追加
import { StartRepeat, StopRepeat, StartHold, StopHold, StartMouseRepeat, StopMouseRepeat} from '../wailsjs/go/main/App';
import { EventsOn } from '../wailsjs/runtime/runtime'; // ★ Wailsのイベント受信機能をインポート
import './App.css';

function App() {
    const [msec, setMsec] = useState(500);
    const [mouseMsec, setMouseMsec] = useState(500);

    // 現在どのキー・マウスを連打しているかを記録する状態
    const [repeatingKey, setRepeatingKey] = useState<string | null>(null);
    const [repeatingMouse, setRepeatingMouse] = useState<string | null>(null);

    // 現在どのキーを長押し（ホールド）しているかを記録する状態
    const [holdingKey, setHoldingKey] = useState<string | null>(null);

    // 連打・長押しのすべてを安全に一括解除するブレーキ関数
    const handleAllStop = () => {
        StopRepeat();
        StopHold();
        StopMouseRepeat();
        setRepeatingKey(null);
        setRepeatingMouse(null);
        setHoldingKey(null); // 画面上の表示もすべてリセット
    };

    // ==========================================================================
    // 📡 【新設】Go側からの「Esc緊急停止イベント」を待ち受けるアンテナ
    // ==========================================================================
    useEffect(() => {
        // Go側の wailsRuntime.EventsEmit(a.ctx, "stopAll") をキャッチする
        EventsOn("stopAll", () => {
            console.log("Go側から緊急停止イベントを受信しました。画面表示をリセットします。");

            // すでにGo側で裏の処理は止まっているので、
            // ここではフロント側のステート（青い光）をお片付けする
            setRepeatingKey(null);
            setRepeatingMouse(null);
            setHoldingKey(null);
        });

        // 依存配列を空 [] にすることで、アプリ起動時にこの見張り番を1回だけ登録する
    }, []);

    // 連打のトグル（ON/OFF）切り替えロジック
    const handleToggleRepeat = (keyName: string) => {
        // ボタンからフォーカスを強制的に外す（Enter/Space連打による画面の誤爆防止）
        if (document.activeElement instanceof HTMLElement) {
            document.activeElement.blur();
        }

        if (repeatingKey === keyName) {
            StopRepeat();
            setRepeatingKey(null);
        } else if (repeatingKey === null) {
            StartRepeat(keyName, msec);
            setRepeatingKey(keyName);
        }
    };

    // マウス連打のトグル（ON/OFF）切り替えロジック
    const handleToggleMouse = (buttonType: string) => {
        if (document.activeElement instanceof HTMLElement) {
            document.activeElement.blur();
        }

        if (repeatingMouse === buttonType) {
            StopMouseRepeat();
            setRepeatingMouse(null);
        } else if (repeatingMouse === null) {
            StartMouseRepeat(buttonType, mouseMsec);
            setRepeatingMouse(buttonType);
        }
    };

    // 長押しのトグル（ON/OFF）切り替えロジック
    const handleToggleHold = (keyName: string) => {
        // ボタンからフォーカスを強制的に外す（Enter/Space長押しによる画面の誤爆防止）
        if (document.activeElement instanceof HTMLElement) {
            document.activeElement.blur();
        }

        if (holdingKey === keyName) {
            StopHold();
            setHoldingKey(null);
        } else if (holdingKey === null) {
            StartHold(keyName);
            setHoldingKey(keyName);
        }
    };

    return (
        <div className="app-container">
            {/* ヘッダーエリア */}
            <header className="app-header">
                <div className="title-bar">
                    <span className="title-text">キー連打・長押しマスター J</span>
                    <span className="status-badge">準備完了</span>
                </div>
            </header>

            {/* 2カラム構成の可変ダッシュボード */}
            <div className="dashboard-grid">

                {/* === 左カラム：メイン制御領域 === */}
                <div className="left-column">

                    {/* ① キーボード連打設定パネル */}
                    <section className="panel-box">
                        <div className="panel-header">
                            <span className="panel-title">▼ キーボード連打設定</span>
                            <div className="input-group">
                                <input
                                    type="number"
                                    value={msec}
                                    onChange={(e) => setMsec(Number(e.target.value))}
                                    min="1"
                                />
                                <span className="unit">ミリ秒</span>
                            </div>
                        </div>

                        <div className="virtual-keyboard">
                            <div className="real-keyboard-wrapper">
                                <div className="main-keyboard-block">
                                    <div className="kbd-row row-1">
                                        <div className="kbd-spacer spacer-w"></div>
                                        <button className={`key-btn btn-primary ${repeatingKey === 'w' ? 'active-repeat' : ''}`} onClick={() => handleToggleRepeat("w")}>W</button>
                                    </div>
                                    <div className="kbd-row row-2">
                                        <div className="kbd-spacer spacer-a"></div>
                                        <button className={`key-btn btn-primary ${repeatingKey === 'a' ? 'active-repeat' : ''}`} onClick={() => handleToggleRepeat("a")}>A</button>
                                        <button className={`key-btn btn-primary ${repeatingKey === 's' ? 'active-repeat' : ''}`} onClick={() => handleToggleRepeat("s")}>S</button>
                                        <button className={`key-btn btn-primary ${repeatingKey === 'd' ? 'active-repeat' : ''}`} onClick={() => handleToggleRepeat("d")}>D</button>
                                    </div>
                                    <div className="kbd-row row-3">
                                        <button className={`key-btn btn-secondary kbd-width-shift ${repeatingKey === 'shift' ? 'active-repeat' : ''}`} onClick={() => handleToggleRepeat("shift")}>Shift</button>
                                        <button className={`key-btn btn-primary ${repeatingKey === 'z' ? 'active-repeat' : ''}`} onClick={() => handleToggleRepeat("z")}>Z</button>
                                        <button className={`key-btn btn-primary ${repeatingKey === 'x' ? 'active-repeat' : ''}`} onClick={() => handleToggleRepeat("x")}>X</button>
                                        <button className={`key-btn btn-primary ${repeatingKey === 'c' ? 'active-repeat' : ''}`} onClick={() => handleToggleRepeat("c")}>C</button>
                                    </div>
                                    <div className="kbd-row row-4">
                                        <button className={`key-btn btn-secondary kbd-width-ctrl ${repeatingKey === 'ctrl' ? 'active-repeat' : ''}`} onClick={() => handleToggleRepeat("ctrl")}>Ctrl</button>
                                        <button className={`key-btn btn-secondary kbd-width-space ${repeatingKey === 'space' ? 'active-repeat' : ''}`} onClick={() => handleToggleRepeat("space")}>Space</button>
                                        <button className={`key-btn btn-secondary kbd-width-enter ${repeatingKey === 'enter' ? 'active-repeat' : ''}`} onClick={() => handleToggleRepeat("enter")}>Enter</button>
                                    </div>
                                </div>
                                <div className="arrow-keyboard-block">
                                    <div className="kbd-row arrow-row-top">
                                        <button className={`key-btn btn-primary ${repeatingKey === 'up' ? 'active-repeat' : ''}`} onClick={() => handleToggleRepeat("up")}>↑</button>
                                    </div>
                                    <div className="kbd-row arrow-row-bottom">
                                        <button className={`key-btn btn-primary ${repeatingKey === 'left' ? 'active-repeat' : ''}`} onClick={() => handleToggleRepeat("left")}>←</button>
                                        <button className={`key-btn btn-primary ${repeatingKey === 'down' ? 'active-repeat' : ''}`} onClick={() => handleToggleRepeat("down")}>↓</button>
                                        <button className={`key-btn btn-primary ${repeatingKey === 'right' ? 'active-repeat' : ''}`} onClick={() => handleToggleRepeat("right")}>→</button>
                                    </div>
                                </div>
                            </div>
                        </div>
                    </section>

                    {/* ② キーボード長押し設定パネル */}
                    <section className="panel-box">
                        <div className="panel-header">
                            <span className="panel-title">▼ キーボード長押し設定</span>
                        </div>

                        <div className="virtual-keyboard">
                            <div className="real-keyboard-wrapper">
                                <div className="main-keyboard-block">
                                    <div className="kbd-row row-1">
                                        <div className="kbd-spacer spacer-w"></div>
                                        <button className={`key-btn btn-primary ${holdingKey === 'w' ? 'active-hold' : ''}`} onClick={() => handleToggleHold("w")}>W</button>
                                    </div>
                                    <div className="kbd-row row-2">
                                        <div className="kbd-spacer spacer-a"></div>
                                        <button className={`key-btn btn-primary ${holdingKey === 'a' ? 'active-hold' : ''}`} onClick={() => handleToggleHold("a")}>A</button>
                                        <button className={`key-btn btn-primary ${holdingKey === 's' ? 'active-hold' : ''}`} onClick={() => handleToggleHold("s")}>S</button>
                                        <button className={`key-btn btn-primary ${holdingKey === 'd' ? 'active-hold' : ''}`} onClick={() => handleToggleHold("d")}>D</button>
                                    </div>
                                    <div className="kbd-row row-3">
                                        <button className={`key-btn btn-secondary kbd-width-shift ${holdingKey === 'shift' ? 'active-hold' : ''}`} onClick={() => handleToggleHold("shift")}>Shift</button>
                                        <button className={`key-btn btn-primary ${holdingKey === 'z' ? 'active-hold' : ''}`} onClick={() => handleToggleHold("z")}>Z</button>
                                        <button className={`key-btn btn-primary ${holdingKey === 'x' ? 'active-hold' : ''}`} onClick={() => handleToggleHold("x")}>X</button>
                                        <button className={`key-btn btn-primary ${holdingKey === 'c' ? 'active-hold' : ''}`} onClick={() => handleToggleHold("c")}>C</button>
                                    </div>
                                    <div className="kbd-row row-4">
                                        <button className={`key-btn btn-secondary kbd-width-ctrl ${holdingKey === 'ctrl' ? 'active-hold' : ''}`} onClick={() => handleToggleHold("ctrl")}>Ctrl</button>
                                        <button className={`key-btn btn-secondary kbd-width-space ${holdingKey === 'space' ? 'active-hold' : ''}`} onClick={() => handleToggleHold("space")}>Space</button>
                                        <button className={`key-btn btn-secondary kbd-width-enter ${holdingKey === 'enter' ? 'active-hold' : ''}`} onClick={() => handleToggleHold("enter")}>Enter</button>
                                    </div>
                                </div>
                                <div className="arrow-keyboard-block">
                                    <div className="kbd-row arrow-row-top">
                                        <button className={`key-btn btn-primary ${holdingKey === 'up' ? 'active-hold' : ''}`} onClick={() => handleToggleHold("up")}>↑</button>
                                    </div>
                                    <div className="kbd-row arrow-row-bottom">
                                        <button className={`key-btn btn-primary ${holdingKey === 'left' ? 'active-hold' : ''}`} onClick={() => handleToggleHold("left")}>←</button>
                                        <button className={`key-btn btn-primary ${holdingKey === 'down' ? 'active-hold' : ''}`} onClick={() => handleToggleHold("down")}>↓</button>
                                        <button className={`key-btn btn-primary ${holdingKey === 'right' ? 'active-hold' : ''}`} onClick={() => handleToggleHold("right")}>→</button>
                                    </div>
                                </div>
                            </div>
                        </div>
                    </section>
                </div>

                {/* === 右カラム：サブ機能領域 === */}
                <div className="right-column">

                    {/* マウス連打設定パネル */}
                    <section className="panel-box">
                        <div className="panel-header">
                            <span className="panel-title">▼ マウス連打設定</span>
                            <div className="input-group">
                                <input
                                    type="number"
                                    value={mouseMsec}
                                    onChange={(e) => setMouseMsec(Number(e.target.value))}
                                    min="1"
                                />
                                <span className="unit">ミリ秒</span>
                            </div>
                        </div>
                        <div className="virtual-keyboard">
                            <div className="keyboard-row">
                                <button className={`key-btn btn-primary ${repeatingMouse === 'left' ? 'active-repeat' : ''}`} onClick={() => handleToggleMouse("left")}>
                                    左クリック連打
                                </button>
                                <button className={`key-btn btn-primary ${repeatingMouse === 'right' ? 'active-repeat' : ''}`} onClick={() => handleToggleMouse("right")}>
                                    右クリック連打
                                </button>
                            </div>
                        </div>
                    </section>

                    {/* 緊急停止ボタン */}
                    <section className="stop-section">
                        <button className="btn-stop" onClick={handleAllStop}>
                            停止
                        </button>
                    </section>
                </div>

            </div>
        </div>
    );
}

export default App;