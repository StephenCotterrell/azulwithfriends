import { useId, useLayoutEffect, useRef, useState } from "react";
import { botPersonalities, type BotLevel, type BotUndoMode } from "./api";
import { BotUndoPicker } from "./BotUndoPicker";
import { PlayGuide } from "./GameTable";
import { TableIcon } from "./TableActions";
import "./bot-play-card.css";

const opponents = Object.keys(botPersonalities) as BotLevel[];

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
  const [picking, setPicking] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const dialog = useRef<HTMLDialogElement>(null);
  const pickerHeading = useRef<HTMLHeadingElement>(null);
  const titleId = useId();
  const boardId = useId();
  const pickerId = useId();
  const pickerTitleId = useId();

  useLayoutEffect(() => {
    if (!picking) return;
    dialog.current?.showModal();
    pickerHeading.current?.focus({ preventScroll: true });
  }, [picking]);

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
    <details className="bot-board-details">
      <summary aria-label="Game rules" aria-describedby={boardId}>
        <span id={boardId} className="bot-board-name">Classic board</span>
        <span className="bot-rules-label">Game rules<TableIcon name="forward" /></span>
      </summary>
      <PlayGuide />
    </details>

    {picking && <dialog id={pickerId} className="entry-sheet bot-picker" ref={dialog} aria-labelledby={pickerTitleId}
      onClose={() => {
        setPicking(false);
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
          <BotUndoPicker chip value={undoMode} disabled={disabled} onChange={onUndoChange} />
        </div>
      </div>
    </dialog>}
  </section>;
}
