import { useState } from 'react';
import { StartRepeat, StopRepeat } from '../wailsjs/go/main/App';
import './App.css';

function App() {
    // 連打速度（ミリ秒）の状態管理
    const [msec, setMsec] = useState(500);

    return (
        <div className="app-container">
            {/* ヘッダーエリア */}
            <header className="app-header">
                <div className="title-bar">
                    <span className="title-text">キー連打マスター J</span>
                </div>
            </header>

            {/* 2カラム構成のダッシュボードレイアウト */}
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

                        {/* フラットスタイルのキー配置 */}
                        <div className="virtual-keyboard">
                            {/* 1行目：文字キー */}
                            <div className="keyboard-row">
                                <button className="key-btn btn-primary" onClick={() => StartRepeat("a")}>A</button>
                                <button className="key-btn btn-primary" onClick={() => StartRepeat("b")}>B</button>
                            </div>

                            {/* 2行目：特殊キー */}
                            <div className="keyboard-row">
                                <button className="key-btn btn-secondary" onClick={() => StartRepeat("ctrl")}>Ctrl</button>
                                <button className="key-btn btn-secondary" onClick={() => StartRepeat("shift")}>Shift</button>
                                <button className="key-btn btn-secondary" onClick={() => StartRepeat("space")}>Space</button>
                                <button className="key-btn btn-secondary" onClick={() => StartRepeat("enter")}>Enter</button>
                            </div>
                        </div>
                    </section>

                    {/* マウス連打パネル（拡張用ダミー） */}
                    <section className="panel-box dimmed">
                        <div className="panel-header">
                            <span className="panel-title">▼ マウス連打（未実装）</span>
                        </div>
                        <div className="keyboard-row">
                            <button className="key-btn disabled" disabled>左クリック連打 [OFF]</button>
                            <button className="key-btn disabled" disabled>右クリック連打 [OFF]</button>
                        </div>
                    </section>
                </div>

                {/* === 右カラム：サブ機能領域 === */}
                <div className="right-column">

                    {/* 操作の記録パネル（拡張用ダミー） */}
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
                        <button className="btn-stop" onClick={StopRepeat}>
                            停止
                        </button>
                    </section>
                </div>

            </div>
        </div>
    );
}

export default App;