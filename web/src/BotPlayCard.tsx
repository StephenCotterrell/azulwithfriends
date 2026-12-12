import { useId, useLayoutEffect, useRef, useState } from "react";
import { botPersonalities, type BotLevel, type BotUndoMode } from "./api";
import { PlayGuide } from "./GameTable";
import { TableIcon } from "./TableActions";
import "./bot-play-card.css";

const opponents = Object.keys(botPersonalities) as BotLevel[];
const undoLabels: Record<BotUndoMode, string> = { off: "Undo off", once: "Undo once per round", unlimited: "Unlimited undo" };
const undoModes = Object.keys(undoLabels) as BotUndoMode[];

type Props = {
  level: BotLevel;
  undoMode: BotUndoMode;
  disabled: boolean;
  starting: boolean;
  error: string;
  retry?: { label: string; onClick: () => void };
  onLevelChange: (level: BotLevel) => void;
  onUndoChange: (mode: BotUndoMode) => void;
  onStart: () => void;
};

export function BotPlayCard({
  level, undoMode, disabled, starting, error, retry, onLevelChange, onUndoChange, onStart,
}: Props) {
  const [rulesOpen, setRulesOpen] = useState(false);
  const [picking, setPicking] = useState(false);
  const [undoOpen, setUndoOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const dialog = useRef<HTMLDialogElement>(null);
  const pickerHeading = useRef<HTMLHeadingElement>(null);
  const undoPicker = useRef<HTMLDivElement>(null);
  const undoTrigger = useRef<HTMLButtonElement>(null);
  const titleId = useId();
  const rulesId = useId();
  const boardId = useId();
  const pickerId = useId();
  const pickerTitleId = useId();
  const undoOptionsId = useId();
  const undoScopeId = useId();

  useLayoutEffect(() => {
    if (!picking) return;
    dialog.current?.showModal();
    pickerHeading.current?.focus({ preventScroll: true });
  }, [picking]);

  useLayoutEffect(() => {
    if (undoOpen) undoPicker.current?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [undoOpen]);

  function closeUndoOptions() {
    setUndoOpen(false);
    undoTrigger.current?.focus({ preventScroll: true });
  }

  return <section className="bot-play-card" aria-labelledby={titleId}>
    <h2 id={titleId}>Play the computer</h2>
    <div className="bot-play-actions">
      <button type="button" ref={trigger} className="bot-opponent" disabled={disabled}
        aria-label={`${botPersonalities[level].name}, computer opponent`}
        aria-haspopup="dialog" aria-expanded={picking} aria-controls={picking ? pickerId : undefined}
        onClick={() => setPicking(true)}>
        {botPersonalities[level].name}<span className="opponent-chevron" aria-hidden="true" />
      </button>
      <button type="button" className="bot-start" disabled={disabled} onClick={onStart}>
        {starting ? "Starting game…" : "Start game"}<TableIcon name="forward" />
      </button>
    </div>
    {error && <p className="error" role="alert">{error}</p>}
    {retry && <button type="button" className="text-button bot-retry" disabled={disabled} onClick={retry.onClick}>
      {retry.label}
    </button>}
    <div className="bot-board-details">
      <span id={boardId} className="bot-board-name">Classic board</span>
      <a href={disabled ? undefined : "/learn"} aria-disabled={disabled || undefined}>Learn to play</a>
      <button type="button" className="bot-rules-label" aria-describedby={boardId}
        aria-expanded={rulesOpen} aria-controls={rulesId} onClick={() => setRulesOpen(!rulesOpen)}>
        Game rules<TableIcon name="forward" />
      </button>
      <div id={rulesId} hidden={!rulesOpen}><PlayGuide /></div>
    </div>

    {picking && <dialog id={pickerId} className="entry-sheet bot-picker" ref={dialog} aria-labelledby={pickerTitleId}
      onCancel={event => {
        if (!undoOpen) return;
        event.preventDefault();
        closeUndoOptions();
      }}
      onClose={() => {
        setPicking(false);
        setUndoOpen(false);
        trigger.current?.focus({ preventScroll: true });
      }}
      onClick={event => {
        const panel = event.currentTarget;
        if (event.target !== panel) return;
        const { left, right, top, bottom } = panel.getBoundingClientRect();
        if (event.clientX < left || event.clientX > right || event.clientY < top || event.clientY > bottom) panel.close();
      }}>
      <div className="bot-picker-content">
        <div className="entry-sheet-head">
          <h2 id={pickerTitleId} ref={pickerHeading} tabIndex={-1}>Choose a bot</h2>
          <button type="button" className="entry-close" aria-label="Close computer difficulty"
            onClick={() => dialog.current?.close()}>×</button>
        </div>
        <div className="entry-options-scroll">
          <ul className="bot-picker-list" role="list" aria-label="Computer opponents">
            {opponents.map(opponent => {
              const { name, description } = botPersonalities[opponent];
              const detail = `${pickerId}-${opponent}`;
              return <li key={opponent}>
                <button type="button" className="bot-picker-choice" aria-label={name} aria-describedby={detail}
                  aria-pressed={opponent === level} onClick={() => {
                    onLevelChange(opponent);
                    dialog.current?.close();
                  }}>
                  <span className="bot-picker-label"><strong>{name}</strong><small id={detail}>{description}</small></span>
                  {opponent === level && <span className="bot-current" aria-hidden="true">✓</span>}
                </button>
              </li>;
            })}
          </ul>
          <div className="bot-undo-chip" ref={undoPicker}>
            <button type="button" className="bot-undo-trigger" ref={undoTrigger} disabled={disabled}
              aria-expanded={undoOpen} aria-controls={undoOptionsId} aria-describedby={undoMode !== "off" ? undoScopeId : undefined}
              onClick={() => setUndoOpen(!undoOpen)}>
              {undoLabels[undoMode]}<span className="opponent-chevron" aria-hidden="true" />
            </button>
            <div className="bot-undo-options" id={undoOptionsId} role="group" aria-label="Undo options"
              aria-describedby={undoOpen ? undoScopeId : undefined} hidden={!undoOpen}>
              {undoModes.map(mode => <button type="button" className="bot-picker-choice bot-undo-choice" key={mode}
                aria-pressed={mode === undoMode} disabled={disabled} onClick={() => {
                  onUndoChange(mode);
                  closeUndoOptions();
                }}>
                <span className="bot-picker-label">{undoLabels[mode]}</span>
                {mode === undoMode && <span className="bot-current" aria-hidden="true">✓</span>}
              </button>)}
            </div>
            {(undoOpen || undoMode !== "off") && <small id={undoScopeId} className="bot-undo-scope">Current round only</small>}
          </div>
        </div>
      </div>
    </dialog>}
  </section>;
}
