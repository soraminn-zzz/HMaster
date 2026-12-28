import { macro } from '../../wailsjs/go/models';

export type KeyboardMode = 'repeat' | 'hold';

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
    mode: KeyboardMode;
    repeatKey: macro.ActiveEntry | null;
    holdKey: macro.ActiveEntry | null;
    onKeyClick: (keyName: string) => void;
};

export function VirtualKeyboard({ mode, repeatKey, holdKey, onKeyClick }: Props) {
    const renderKey = (def: KeyDef) => {
        const isRepeat = repeatKey?.key === def.id;
        const isHold = holdKey?.key === def.id;
        const isActive = isRepeat || isHold;

        const isWaiting =
            (isRepeat && Boolean(repeatKey?.waitingTarget)) ||
            (isHold && Boolean(holdKey?.waitingTarget));

        const slotOccupied =
            (mode === 'repeat' && repeatKey !== null) ||
            (mode === 'hold' && holdKey !== null);

        // An active key is ALWAYS clickable to stop it, regardless of the selected mode tab.
        const disabled = !isActive && slotOccupied;

        const classes = ['keycap'];
        if (def.widthClass) classes.push(def.widthClass);
        if (isRepeat) {
            classes.push(isWaiting ? 'is-repeat-waiting' : 'is-repeat-active');
        } else if (isHold) {
            classes.push(isWaiting ? 'is-hold-waiting' : 'is-hold-active');
        }
        if (disabled) classes.push('is-disabled');

        let title = `${def.label} を${mode === 'repeat' ? '連打' : '長押し'}開始`;
        if (isRepeat) title = `${def.label} の連打を止める`;
        else if (isHold) title = `${def.label} の長押しを止める`;
        else if (disabled) title = '現在のモードで別のキーが作動中です';

        return (
            <button
                key={def.id}
                type="button"
                className={classes.join(' ')}
                disabled={disabled}
                aria-pressed={isActive}
                title={title}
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
