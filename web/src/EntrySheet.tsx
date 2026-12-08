import { useLayoutEffect, useRef } from "react";
import { ClockSetup, clockRulesFromForm } from "./ChessClock";
import type { ClockRules } from "./api";

type Props = {
  trigger: HTMLButtonElement;
  busy: boolean;
  error: string;
  onClose: () => void;
  onCreate: (clockRules?: ClockRules) => void;
};

export function EntrySheet({ trigger, busy, error, onClose, onCreate }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);

  useLayoutEffect(() => {
    const node = dialog.current!;
    node.showModal();
    heading.current?.focus({ preventScroll: true });
    return () => {
      node.close();
      trigger.focus({ preventScroll: true });
    };
  }, [trigger]);

  return <dialog className="entry-sheet" ref={dialog} aria-labelledby="entry-sheet-title"
    aria-describedby="entry-sheet-intro"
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
      onCreate(clockRulesFromForm(event.currentTarget));
    }}>
      <div className="entry-sheet-head">
        <h2 id="entry-sheet-title" ref={heading} tabIndex={-1}>Invite a friend</h2>
        <button className="entry-close" type="button" aria-label="Close" disabled={busy} onClick={() => dialog.current?.close()}>×</button>
      </div>
      <p id="entry-sheet-intro">Share the invite link to fill the second seat.</p>
      <div className="entry-options-scroll">
        <ClockSetup disabled={busy} />
      </div>
      {error && <p className="error" role="alert">{error}</p>}
      <button type="submit" className="entry-submit" disabled={busy}>
        {busy ? "Creating game…" : "Create private game"}
      </button>
    </form>
  </dialog>;
}
