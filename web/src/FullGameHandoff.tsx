import { useEffect, useId, useRef, useState } from "react";
import { APIError, postJSON, prepareHistoryBrowser, type Room } from "./api";
import { enterSoloRoom } from "./soloOpening";
import { newSoloId } from "./soloAttempt";

// A lost reply can follow a committed game. Keep this request independent of
// any pending game the player already has in the regular lobby.
const attemptKey = "azul.learn.beginner-attempt.v1";
let pendingId: string | null = null;

function handoffId() {
  try { pendingId ??= sessionStorage.getItem(attemptKey); } catch { /* Private browsing. */ }
  pendingId ||= newSoloId();
  try { sessionStorage.setItem(attemptKey, pendingId); } catch { /* Keep the in-memory ID. */ }
  return pendingId;
}

function forgetHandoff() {
  pendingId = null;
  try { sessionStorage.removeItem(attemptKey); } catch { /* No saved copy. */ }
}

export function FullGameHandoff({ shortcut = false }: { shortcut?: boolean }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const request = useRef<symbol | null>(null);
  const description = useId();

  useEffect(() => {
    // A player may skip, replay, or navigate back during a slow response.
    const leave = () => { request.current = null; };
    const resume = (event: PageTransitionEvent) => {
      if (event.persisted) setBusy(false);
    };
    window.addEventListener("pagehide", leave);
    window.addEventListener("pageshow", resume);
    return () => {
      leave();
      window.removeEventListener("pagehide", leave);
      window.removeEventListener("pageshow", resume);
    };
  }, []);

  async function play() {
    if (request.current) return;
    const token = Symbol();
    request.current = token;
    setError("");
    setBusy(true);
    let submitted = false;
    try {
      await postJSON("/api/session/guest");
      if (request.current !== token) return;
      await prepareHistoryBrowser();
      if (request.current !== token) return;
      const id = handoffId();
      submitted = true;
      const room = await postJSON<Room>("/api/solo-games", { id, level: "beginner" });
      if (request.current !== token) return;
      enterSoloRoom(room);
      forgetHandoff();
    } catch (cause) {
      if (request.current !== token) return;
      if (submitted && cause instanceof APIError && (cause.status === 400 || cause.status === 409)) forgetHandoff();
      setError(cause instanceof Error ? cause.message : "Couldn’t start the game. Try again.");
      request.current = null;
      setBusy(false);
    }
  }

  return <div className={shortcut ? "full-game-handoff handoff-shortcut" : "full-game-handoff"}>
    <button type="button" className={shortcut ? "text-button" : undefined} disabled={busy}
      aria-busy={busy} aria-describedby={shortcut ? undefined : description} onClick={() => void play()}>
      {busy ? "Starting game…" : error ? "Retry full game" : shortcut ? "Play against Beginner" : "Play a full game"}
    </button>
    {!shortcut && <small id={description}>A full wall row ends the game after that round. Highest score wins.</small>}
    {error && <p role="alert" className="error">{error}</p>}
  </div>;
}
