import { useEffect, useState } from "react";
import { isExperimentalVariant, requestJSON, roomName, roomPath, type ExperimentalVariant, type LobbyRoom } from "./api";
import { recentGame } from "./recentGame";
import { TableIcon } from "./TableActions";

export type ResumeGame = { slug: string; variant?: ExperimentalVariant };

type Props = {
  experimental: boolean;
  entering: string | null;
  disabled: boolean;
  joinError: string;
  refreshKey: number;
  onJoin: (slug: string) => void;
  onOpenPublic: () => void;
  onResumeGame?: (game: ResumeGame | null) => void;
};

export function Lobby({ experimental, entering, disabled, joinError, refreshKey, onJoin, onOpenPublic, onResumeGame }: Props) {
  const [rooms, setRooms] = useState<LobbyRoom[] | null>(null);
  const [loadError, setLoadError] = useState(false);
  const [paused, setPaused] = useState(false);
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    let timer: number | undefined;
    let request: AbortController | undefined;
    let deadline: number;

    async function read() {
      const controller = new AbortController();
      request = controller;
      try {
        const preferred = experimental ? recentGame(true) : null;
        const endpoint = experimental ? "/api/experimental/resume" : "/api/lobby";
        const data = await requestJSON<{ rooms?: LobbyRoom[]; resumeGame?: string; resumeVariant?: ExperimentalVariant }>(endpoint, {
          signal: controller.signal,
          headers: preferred ? { "X-Recent-Game": preferred } : undefined,
        });
        if (controller.signal.aborted) return;
        setRooms(data.rooms ?? []);
        const variant = data.resumeVariant;
        onResumeGame?.(data.resumeGame && isExperimentalVariant(variant) ? { slug: data.resumeGame, variant } : null);
        setLoadError(false);
      } catch {
        if (controller.signal.aborted) return;
        setLoadError(true);
        onResumeGame?.(null);
      }
      if (experimental) return; // There is no public directory to poll on the private boards page.
      if (Date.now() < deadline) timer = window.setTimeout(read, 15000);
      else setPaused(true);
    }
    function stop() {
      window.clearTimeout(timer);
      request?.abort();
    }
    function resume() {
      stop();
      if (document.hidden) {
        onResumeGame?.(null);
        return;
      }
      setPaused(false);
      deadline = Date.now() + 5 * 60 * 1000;
      void read();
    }
    function onShow(event: PageTransitionEvent) {
      if (event.persisted) {
        onResumeGame?.(null);
        resume();
      }
    }
    resume();
    document.addEventListener("visibilitychange", resume);
    window.addEventListener("pageshow", onShow);
    window.addEventListener("online", resume);
    return () => {
      stop();
      document.removeEventListener("visibilitychange", resume);
      window.removeEventListener("pageshow", onShow);
      window.removeEventListener("online", resume);
    };
  }, [attempt, refreshKey, onResumeGame, experimental]);

  if (experimental) return loadError ? <p className="error" role="status">Couldn’t check for an unfinished game. <button type="button" className="text-button" onClick={() => setAttempt(value => value + 1)}>Retry</button></p> : null;

  return (
    <details className="public-lobby">
      <summary>
        <span>Public lobby</span>
        {rooms && rooms.length > 0 && <small>{rooms.length} open</small>}
        <TableIcon name="forward" />
      </summary>
      <section className="lobby" aria-label="Public games">
        {joinError && <p className="error" role="alert">{joinError}</p>}
        {loadError && <p className="error" role="status">Couldn’t update the lobby. Refresh to try again.</p>}
        {rooms === null && !loadError && <p className="lobby-status" role="status">Looking for open seats…</p>}
        {rooms?.length === 0 && !loadError && <p className="lobby-status">No open games right now.</p>}
        {rooms && rooms.length > 0 && <ul className="lobby-list" aria-label="Open rooms">
          {rooms.map(({ slug, hostName, isHost }) => {
            const name = roomName(slug);
            return <li key={slug}>
              <div>
                <span className="lobby-room-name">{name}</span>
                <span className="lobby-host">{isHost ? "Your room" : `Hosted by ${hostName}`} · 1 seat open</span>
              </div>
              {isHost ? <a className="lobby-return" href={disabled ? undefined : roomPath(slug)} aria-disabled={disabled || undefined} aria-label={`Return to room ${name}`}>Return to room</a> :
                <button className="secondary" type="button" aria-label={`Join ${name}`} disabled={disabled} onClick={() => onJoin(slug)}>
                  {entering === slug ? "Joining…" : "Join"}
                </button>}
            </li>;
          })}
        </ul>}
        <div className="lobby-actions">
          <button className="secondary" type="button" onClick={onOpenPublic} disabled={disabled}>
            {entering === "public" ? "Opening game…" : "Open a public game"}
          </button>
          <button className="text-button" type="button" aria-label="Refresh lobby" onClick={() => setAttempt(value => value + 1)}>Refresh</button>
        </div>
        {paused && !loadError && <p className="hint" role="status">Live updates paused. Refresh for open seats.</p>}
      </section>
    </details>
  );
}
