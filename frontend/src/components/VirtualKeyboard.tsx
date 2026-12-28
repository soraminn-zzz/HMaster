import { macro } from '../../wailsjs/go/models';

export type ActionMode = 'repeat' | 'hold';

type KeyDef = {
    id: string;
    label: string;
    widthClass?: string;
};

const ROW_2: KeyDef[] = [
    { id: 'a', label: 'A' },
    { id: 's', label: 'S' },
    { id: 'd', label: 'D' },
];

const ROW_3: KeyDef[] = [
    { id: 'shift', label: 'Shift', widthClass: 'key-shift' },
    { id: 'z', label: 'Z' },
    { id: 'x', label: 'X' },
    { id: 'c', label: 'C' },
];

const ROW_4: KeyDef[] = [
    { id: 'ctrl', label: 'Ctrl', widthClass: 'key-ctrl' },
    { id: 'space', label: 'Space', widthClass: 'key-space' },
    { id: 'enter', label: 'Enter', widthClass: 'key-enter' },
];

const ARROW_BOTTOM: KeyDef[] = [
    { id: 'left', label: '←' },
    { id: 'down', label: '↓' },
    { id: 'right', label: '→' },
];

type Props = {
    mode: ActionMode;
    activeKeys: Map<string, macro.ActiveEntry>;
    canStartMore: boolean;
    startBlockedByInput: boolean;
    onKeyClick: (keyName: string) => void;
};

export function VirtualKeyboard({
    mode,
    activeKeys,
    canStartMore,
    startBlockedByInput,
    onKeyClick,
}: Props) {
    const renderKey = (def: KeyDef) => {
        const entry = activeKeys.get(def.id);
        const isActive = entry !== undefined;
        const isRepeat = entry?.mode === 'repeat';
        const isHold = entry?.mode === 'hold';
        const isWaiting = Boolean(entry?.waitingTarget);

        // Any currently active key is always clickable to stop it, regardless of selected mode tab.
        const disabled = !isActive && (!canStartMore || startBlockedByInput);

        const classes = ['keycap'];
        if (def.widthClass) classes.push(def.widthClass);
        if (isRepeat) {
            classes.push(isWaiting ? 'is-repeat-waiting' : 'is-repeat-active');
        } else if (isHold) {
            classes.push(isWaiting ? 'is-hold-waiting' : 'is-hold-active');
        }
        if (disabled) classes.push('is-disabled');

        let ariaLabel = `${def.label} を${mode === 'repeat' ? '連打' : '長押し'}開始`;
        if (isRepeat) ariaLabel = `${def.label} 連打中、押すと停止`;
        else if (isHold) ariaLabel = `${def.label} 長押し中、押すと停止`;
        else if (!canStartMore) ariaLabel = '同時作動の上限（8件）に達しています';
        else if (startBlockedByInput) ariaLabel = '連打間隔を正しく入力してください';

        return (
            <button
                key={def.id}
                type="button"
                className={classes.join(' ')}
                disabled={disabled}
                aria-pressed={isActive}
                aria-label={ariaLabel}
                title={ariaLabel}
                onClick={() => onKeyClick(def.id)}
            >
                <span className="keycap-led" aria-hidden="true" />
                <span className="keycap-label">{def.label}</span>
            </button>
        );
    };

    return (
        <div className="keyboard-deck">
            <div className="keyboard-main">
                <div className="kbd-row">
                    <div className="kbd-spacer spacer-w" />
                    {renderKey({ id: 'w', label: 'W' })}
                </div>
                <div className="kbd-row">
                    <div className="kbd-spacer spacer-a" />
                    {ROW_2.map(renderKey)}
                </div>
                <div className="kbd-row">{ROW_3.map(renderKey)}</div>
                <div className="kbd-row">{ROW_4.map(renderKey)}</div>
            </div>

            <div className="keyboard-arrows">
                <div className="kbd-row arrow-top">{renderKey({ id: 'up', label: '↑' })}</div>
                <div className="kbd-row">{ARROW_BOTTOM.map(renderKey)}</div>
            </div>
        </div>
    );
}
