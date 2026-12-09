import { useEffect, useId, useRef, useState } from "react";
import { APIError, postJSON, practiceRoomPath, prepareHistoryBrowser, type Room } from "./api";
import { enterSoloRoom } from "./soloOpening";
import { newSoloId } from "./soloAttempt";
import { requestWithSession, type TokenGetter } from "./privateCoach";

// A lost reply can follow a committed game. Keep this request independent of
// any pending game the player already has in the regular lobby.
const pendingIds = new Map<string, string>();

function handoffId(key: string) {
  let id = pendingIds.get(key);
  try { id ??= sessionStorage.getItem(key) ?? undefined; } catch { /* Private browsing. */ }
  id ||= newSoloId();
  pendingIds.set(key, id);
  try { sessionStorage.setItem(key, id); } catch { /* Keep the in-memory ID. */ }
  return id;
}

function forgetHandoff(key: string) {
  pendingIds.delete(key);
  try { sessionStorage.removeItem(key); } catch { /* No saved copy. */ }
}

export function FullGameHandoff({ shortcut = false, coaching, practice }: { shortcut?: boolean; coaching?: TokenGetter; practice?: TokenGetter }) {
  const getToken = practice ?? coaching;
  const attemptKey = practice ? "azul.practice.beginner-attempt.v1" : coaching ? "azul.labs.beginner-attempt.v2" : "azul.learn.beginner-attempt.v1";
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const request = useRef<AbortController | null>(null);
  const description = useId();

  useEffect(() => {
    // A player may skip, replay, or navigate back during a slow response.
    const leave = () => { request.current?.abort(); request.current = null; };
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
    const token = new AbortController();
    request.current = token;
    setError("");
    setBusy(true);
    let submitted = false;
    try {
      if (practice) {
        const seat = await requestWithSession<{ ready: boolean }>(practice, "/api/practice/seat", {
          method: "POST", headers: { "Content-Type": "application/json" }, body: "{}", signal: token.signal,
        });
        if (seat.ready !== true) throw new Error("Couldn’t prepare your practice seat. Try again.");
      } else {
        await postJSON("/api/session/guest");
        if (request.current !== token) return;
        await prepareHistoryBrowser();
      }
      if (request.current !== token) return;
      const id = handoffId(attemptKey);
      submitted = true;
      const room = getToken ? await requestWithSession<Room>(getToken, practice ? "/api/practice/solo-games" : "/api/labs/solo-games", {
        method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ id }), signal: token.signal,
      }) : await postJSON<Room>("/api/solo-games", { id, level: "beginner" }, token.signal);
      if (request.current !== token) return;
      if (practice) window.location.assign(practiceRoomPath(room.slug));
      else enterSoloRoom(room, !!coaching);
      forgetHandoff(attemptKey);
    } catch (cause) {
      if (request.current !== token) return;
      if (submitted && cause instanceof APIError && (cause.status === 400 || cause.status === 409 || (practice && (cause.status === 403 || cause.status === 404)))) forgetHandoff(attemptKey);
      setError(cause instanceof Error ? cause.message : "Couldn’t start the game. Try again.");
      request.current = null;
      setBusy(false);
    }
  }

  return <div className={shortcut ? "full-game-handoff handoff-shortcut" : "full-game-handoff"}>
    <button type="button" className={shortcut ? "text-button" : practice ? "secondary" : undefined} disabled={busy}
      aria-busy={busy} aria-describedby={shortcut ? undefined : description} onClick={() => void play()}>
      {busy ? "Starting game…" : practice ? (error ? "Retry practice game" : "Start practice game") : coaching ? (error ? "Retry coaching game" : "Start coaching game") :
        error ? "Retry full game" : shortcut ? "Play against Beginner" : "Play a full game"}
    </button>
    {!shortcut && <small id={description}>{practice ? "Review each draft with Coach against Beginner. One undo per round." : coaching ? "Play Beginner on the Classic board with one undo per round. Compare drafts during play and review your moves afterward." :
      "A full wall row ends the game after that round. Highest score wins."}</small>}
    {error && <p role="alert" className="error">{error}</p>}
  </div>;
}
