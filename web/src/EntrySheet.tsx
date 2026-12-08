import { useLayoutEffect, useRef, useState } from "react";
import { BotUndoPicker } from "./BotUndoPicker";
import { Ceramic } from "./Ceramic";
import { ClockSetup, clockRulesFromForm } from "./ChessClock";
import { botPersonalities, type BotLevel, type ClockRules, type BotUndoMode, type Color } from "./api";
import type { SoloAttempt } from "./soloAttempt";

export type EntryChoice = { mode: "create" | "solo"; trigger: HTMLButtonElement };

type Props = {
  choice: EntryChoice;
  busy: boolean;
  error: string;
  pendingAttempt?: SoloAttempt;
  onClose: () => void;
  onCreate: (clockRules?: ClockRules) => void;
  onSolo: (level: BotLevel, undoMode: BotUndoMode) => void;
};

const levels = Object.keys(botPersonalities) as BotLevel[];
const swatches: Color[] = ["blue", "white", "yellow", "red", "black", "yellow", "blue"];

export function EntrySheet({ choice, busy, error, pendingAttempt, onClose, onCreate, onSolo }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const [level, setLevel] = useState<BotLevel>(pendingAttempt?.level ?? "beginner");
  const [undoMode, setUndoMode] = useState<BotUndoMode>(pendingAttempt?.undoMode ?? "off");
  const picking = choice.mode === "solo";

  useLayoutEffect(() => {
    const node = dialog.current!;
    node.showModal();
    heading.current?.focus({ preventScroll: true });
    return () => {
      node.close();
      choice.trigger.focus({ preventScroll: true });
    };
  }, [choice]);

  return <dialog className="entry-sheet" ref={dialog} aria-labelledby="entry-sheet-title"
    aria-describedby={picking ? undefined : "entry-sheet-intro"}
    onCancel={event => { if (busy) event.preventDefault(); }} onClose={onClose}
    onClick={event => {
      if (busy || event.target !== event.currentTarget) return;
      const bounds = event.currentTarget.getBoundingClientRect();
      if (event.clientX < bounds.left || event.clientX > bounds.right || event.clientY < bounds.top || event.clientY > bounds.bottom) {
        event.currentTarget.close();
      }
    }}>
    <form onSubmit={event => {
      event.preventDefault();
      if (picking) onSolo(level, undoMode);
      else onCreate(clockRulesFromForm(event.currentTarget));
    }}>
      <div className="entry-sheet-head">
        <h2 id="entry-sheet-title" ref={heading} tabIndex={-1}>{picking ? "Computer difficulty" : "Invite a friend"}</h2>
        <button className="entry-close" type="button" aria-label="Close" disabled={busy} onClick={() => dialog.current?.close()}>×</button>
      </div>
      {!picking && <p id="entry-sheet-intro">Share the invite link to fill the second seat.</p>}
      <div className="entry-options-scroll">
        {picking ? <fieldset className="entry-options opponents" disabled={busy || !!pendingAttempt}>
          <legend className="sr-only">Computer difficulty</legend>
          {levels.map((key, i) => <label key={key} className="entry-option">
            <Ceramic color={swatches[i % swatches.length]} />
            <span className="entry-option-text"><strong>{botPersonalities[key].name}</strong><small>{botPersonalities[key].description}</small></span>
            <input type="radio" name="opponent" value={key} checked={level === key} onChange={() => setLevel(key)} />
          </label>)}
        </fieldset> : <ClockSetup disabled={busy} />}
      </div>
      {picking && <BotUndoPicker value={undoMode} disabled={busy || !!pendingAttempt} onChange={setUndoMode} />}
      {error && <p className="error" role="alert">{error}</p>}
      <button type="submit" className="entry-submit" disabled={busy}>
        {picking ? (busy ? "Starting game…" : `${pendingAttempt ? "Retry" : "Start"} against ${botPersonalities[level].name}`)
          : (busy ? "Creating game…" : "Create private game")}
      </button>
    </form>
  </dialog>;
}
