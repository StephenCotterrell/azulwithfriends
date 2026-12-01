import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { formatClockRules, isExperimentalVariant, roomPath, type ClockRules, type ExperimentalVariant, type RematchResponse, type Room } from "./api";
import "./human-rematch.css";

export type HumanRematchActions = {
  dialogBlocked: boolean;
  error: string;
  onRespond: (response: RematchResponse, attempt: number) => void;
};

function RematchInvitation({ opponent, variant, clockRules, previousResult, busy, networkPaused, error, onAccept, onDecline, onDismiss }: {
  opponent: string;
  variant?: ExperimentalVariant;
  clockRules?: ClockRules;
  previousResult?: string;
  busy: boolean;
  networkPaused: boolean;
  error: string;
  onAccept: () => void;
  onDecline: () => void;
  onDismiss: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  useLayoutEffect(() => {
    const element = dialog.current;
    element?.showModal();
    heading.current?.focus();
    return () => element?.close();
  }, []);

  return <dialog ref={dialog} className="close-room-dialog rematch-invitation" aria-labelledby="rematch-heading"
    aria-describedby="rematch-description" onCancel={event => {
      event.preventDefault();
      if (!busy) onDismiss();
    }}>
    <h2 ref={heading} tabIndex={-1} id="rematch-heading">Rematch offered</h2>
    <p id="rematch-description">{previousResult && previousResult + " "}{opponent} wants to play again{variant && ` on a ${variant} × ${variant} board`}.
      {clockRules && ` Accept to start with fresh clocks. ${formatClockRules(clockRules)}.`}</p>
    {error && <p className="game-error" role="alert">{error}</p>}
    <div className="actions">
      <button type="button" className="text-button" disabled={busy} onClick={onDismiss}>Decide later</button>
      <button type="button" className="secondary" disabled={busy || networkPaused} onClick={onDecline}>Decline</button>
      <button type="button" disabled={busy || networkPaused} onClick={onAccept}>Accept</button>
    </div>
  </dialog>;
}

export function HumanRematchControls({ room, busy, networkPaused, dialogBlocked, error, onRespond }: HumanRematchActions & {
  room: Room;
  busy: boolean;
  networkPaused: boolean;
}) {
  const [dismissedAttempt, setDismissedAttempt] = useState(0);
  const activeAttempt = useRef(0);
  const proposal = room.humanRematch;
  const status = proposal?.status;
  const variant = isExperimentalVariant(room.variant) ? room.variant : undefined;
  const rematchPath = proposal?.status === "ready" ? roomPath(proposal.roomSlug, variant) : null;
  const attempt = proposal?.attempt ?? 0;
  const offeredByYou = proposal?.offeredBy === room.yourSeat;
  const opponent = room.seats.find(seat => seat.number !== room.yourSeat)?.displayName ?? "Your opponent";
  const incoming = status === "offered" && !offeredByYou;
  const promptOpen = incoming && !dialogBlocked && dismissedAttempt !== attempt;

  useEffect(() => {
    if (status === "offered") {
      activeAttempt.current = attempt;
    } else if (rematchPath) {
      const shouldNavigate = activeAttempt.current === attempt && !dialogBlocked && !document.hidden;
      // A back navigation or a return from replay should show the original results.
      activeAttempt.current = 0;
      if (shouldNavigate) window.location.assign(rematchPath);
    }
  }, [status, attempt, rematchPath, dialogBlocked]);

  function respond(response: RematchResponse, target: number) {
    if (response === "offer" || response === "accept") activeAttempt.current = target;
    onRespond(response, target);
  }

  let message = "";
  if (status === "offered") message = offeredByYou ? `Waiting for ${opponent} to respond…` : `${opponent} offered a rematch.`;
  if (status === "declined") message = offeredByYou ? `${opponent} declined the rematch.` : "You declined the rematch.";
  if (status === "cancelled") message = offeredByYou ? "You cancelled the offer." : `${opponent} cancelled the offer.`;
  if (rematchPath) message = "Your rematch is ready.";

  return <div className="human-rematch">
    {room.clockRules && <p>Rematch clocks reset to {formatClockRules(room.clockRules)}.</p>}
    <p role="status" hidden={!message}>{message}</p>
    {rematchPath ? <a className="rematch-join" href={rematchPath}>Join rematch</a> :
      status !== "offered" ? <button type="button" disabled={busy || networkPaused} onClick={() => respond("offer", attempt + 1)}>Offer rematch</button> :
      offeredByYou ? <button type="button" className="secondary" disabled={busy || networkPaused} onClick={() => respond("cancel", attempt)}>Cancel offer</button> :
      <button type="button" className="secondary" aria-haspopup="dialog" onClick={() => setDismissedAttempt(0)}>Respond to rematch</button>}
    {promptOpen && <RematchInvitation opponent={opponent} variant={variant} clockRules={room.clockRules}
      previousResult={room.game?.timedOutSeat ? `${room.game.timedOutSeat === room.yourSeat ? opponent : "You"} won the last game on time.` : undefined}
      busy={busy} networkPaused={networkPaused} error={error}
      onAccept={() => respond("accept", attempt)} onDecline={() => respond("decline", attempt)}
      onDismiss={() => setDismissedAttempt(attempt)} />}
  </div>;
}
