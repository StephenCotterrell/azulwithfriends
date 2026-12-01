import { useState, type FormEvent } from "react";
import { TurnAlerts } from "./TurnAlerts";
import { ClockSummary } from "./ChessClock";
import { requestJSON, roomName, roomPath, type Room } from "./api";

function invitationKey(input: string) {
  try {
    const url = new URL(input.trim());
    if (url.origin !== window.location.origin || url.username || url.password) return null;
    return /^\/(?:room|r|experimental\/room)\/([a-z0-9-]+)\/?$/.exec(url.pathname)?.[1];
  } catch {
    return null;
  }
}

export function HomeScreenApp({ disabled }: { disabled: boolean }) {
  const [open, setOpen] = useState(false);
  const installed = window.matchMedia("(display-mode: standalone)").matches ||
    (navigator as Navigator & { standalone?: boolean }).standalone === true;
  const [invite, setInvite] = useState("");
  const [room, setRoom] = useState<Room | null>(null);
  const [checking, setChecking] = useState(false);
  const [error, setError] = useState("");

  async function checkInvitation(event: FormEvent) {
    event.preventDefault();
    setRoom(null);
    const key = invitationKey(invite);
    if (!key) {
      setError("Paste a room invitation from this site.");
      return;
    }
    setError("");
    setChecking(true);
    try {
      setRoom(await requestJSON<Room>(`/api/rooms/${key}`));
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Couldn’t check this invitation. Try again.");
    } finally {
      setChecking(false);
    }
  }

  return <details className="home-screen-app" onToggle={event => setOpen(event.currentTarget.open)}>
    <summary>Home Screen app</summary>
    {installed ? <>
      <p>To join a friend, paste their invitation here. Checking it leaves both seats as they are.</p>
      <form onSubmit={checkInvitation}>
        <label className="field-label" htmlFor="home-invite">Invite link</label>
        <input id="home-invite" type="url" required placeholder="Paste invite link" value={invite} disabled={disabled || checking}
          onChange={event => { setInvite(event.target.value); setRoom(null); setError(""); }} />
        <button type="submit" className="secondary" disabled={disabled || checking}>{checking ? "Checking…" : "Check invitation"}</button>
      </form>
      {error && <p role="alert">{error}</p>}
      {room && <div aria-live="polite">
        <strong>{roomName(room.slug)}</strong>
        {room.clockRules && <ClockSummary rules={room.clockRules} />}
        {room.yourSeat > 0 ? <p><a href={roomPath(room.slug, room.variant) + "?turn-alert=1"}>Resume your seat</a></p>
          : room.seats.length === 1 && !room.game ? <>
            <p>This app has no seat here. If you already play here in Safari, return there to keep your seat. Join only if the open seat is yours to take.</p>
            <button type="button" disabled={disabled} onClick={() => window.location.assign(roomPath(room.slug, room.variant))}>Join open seat</button>
          </> : <p>Both seats are taken. Open the game in the browser where you joined.</p>}
      </div>}
    </> : <p>On iPhone, open this lobby in Safari. Tap Share, then Add to Home Screen. If offered, keep Open as Web App on. Open the new icon before creating a game, or copy a friend’s invitation and check it under Home Screen app. For a game you already joined, keep using the browser that holds your seat.</p>}
    {open && <TurnAlerts />}
  </details>;
}
