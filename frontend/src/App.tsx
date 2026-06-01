import { useState } from 'react';
import { StartRepeat, StopRepeat, StartHold, StopHold } from '../wailsjs/go/main/App';
import './App.css';

function App() {
    const [msec, setMsec] = useState(500);

    // 現在どのキーを長押し（ホールド）しているかを記録する状態（何もなければ null）
    const [holdingKey, setHoldingKey] = useState<string | null>(null);

    // 長押しのトグル（ON/OFF）切り替えロジック
    const handleToggleHold = (keyName: string) => {
        if (holdingKey === keyName) {
            // すでに自分が長押し中なら、解除する
            StopHold();
            setHoldingKey(null);
        } else if (holdingKey === null) {
            // 何も長押ししていないなら、新しく長押しを開始する
            StartHold(keyName);
            setHoldingKey(keyName);
        }
        // 他のキーが長押し中の場合は、安全のため一度それを解除するまで入力をガードします
    };

    // 連打・長押しのすべてを安全に一括解除するブレーキ関数
    const handleAllStop = () => {
        StopRepeat();
        StopHold();
        setHoldingKey(null); // 画面上の表示もすべてリセット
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

                    {/* キーボード連打設定パネル */}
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
                            <div className="keyboard-row">
                                <button className="key-btn btn-primary" onClick={() => StartRepeat("a")}>A 連打</button>
                                <button className="key-btn btn-primary" onClick={() => StartRepeat("b")}>B 連打</button>
                            </div>
                            <div className="keyboard-row">
                                <button className="key-btn btn-secondary" onClick={() => StartRepeat("ctrl")}>Ctrl 連打</button>
                                <button className="key-btn btn-secondary" onClick={() => StartRepeat("shift")}>Shift 連打</button>
                                <button className="key-btn btn-secondary" onClick={() => StartRepeat("space")}>Space 連打</button>
                                <button className="key-btn btn-secondary" onClick={() => StartRepeat("enter")}>Enter 連打</button>
                            </div>
                        </div>
                    </section>

                    {/* キーボード長押し設定パネル（トグル式） */}
                    <section className="panel-box">
                        <div className="panel-header">
                            <span className="panel-title">▼ キーボード長押し設定</span>
                        </div>

                        <div className="virtual-keyboard">
                            <div className="keyboard-row">
                                <button
                                    className={`key-btn btn-primary ${holdingKey === 'a' ? 'active-hold' : ''}`}
                                    onClick={() => handleToggleHold("a")}
                                >
                                    {holdingKey === 'a' ? 'A ［固定中］' : 'A 長押し'}
                                </button>
                                <button
                                    className={`key-btn btn-primary ${holdingKey === 'b' ? 'active-hold' : ''}`}
                                    onClick={() => handleToggleHold("b")}
                                >
                                    {holdingKey === 'b' ? 'B ［固定中］' : 'B 長押し'}
                                </button>
                            </div>
                            <div className="keyboard-row">
                                <button
                                    className={`key-btn btn-secondary ${holdingKey === 'ctrl' ? 'active-hold' : ''}`}
                                    onClick={() => handleToggleHold("ctrl")}
                                >
                                    {holdingKey === 'ctrl' ? 'Ctrl ［固定中］' : 'Ctrl ホールド'}
                                </button>
                                <button
                                    className={`key-btn btn-secondary ${holdingKey === 'shift' ? 'active-hold' : ''}`}
                                    onClick={() => handleToggleHold("shift")}
                                >
                                    {holdingKey === 'shift' ? 'Shift ［固定中］' : 'Shift ホールド'}
                                </button>
                                <button
                                    className={`key-btn btn-secondary ${holdingKey === 'space' ? 'active-hold' : ''}`}
                                    onClick={() => handleToggleHold("space")}
                                >
                                    {holdingKey === 'space' ? 'Space ［固定中］' : 'Space ホールド'}
                                </button>
                                <button
                                    className={`key-btn btn-secondary ${holdingKey === 'enter' ? 'active-hold' : ''}`}
                                    onClick={() => handleToggleHold("enter")}
                                >
                                    {holdingKey === 'enter' ? 'Enter ［固定中］' : 'Enter ホールド'}
                                </button>
                            </div>
                        </div>
                    </section>
                </div>

                {/* === 右カラム：サブ機能領域 === */}
                <div className="right-column">

                    {/* マウス操作の記録パネル（拡張用ダミー） */}
                    <section className="panel-box dimmed">
                        <div className="panel-header">
                            <span className="panel-title">▼ マウス操作の記録・実行</span>
                        </div>
                        <div className="dummy-vertical">
                            <div className="dummy-field">強制終了キー: <span className="highlight">Ctrl + S</span></div>
                            <div className="dummy-field">記録中キー: <span className="highlight">Shift</span></div>
                            <div className="dummy-field-status">記録1: 有効 [ ] 繰り返す [ ]</div>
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