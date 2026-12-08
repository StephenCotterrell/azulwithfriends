import { useId, useLayoutEffect, useRef, useState } from "react";
import { botPersonalities } from "./api";
import { RecentGamesData, type RecentGame, type RecentGamesState } from "./RecentGamesData";
import { TableIcon } from "./TableActions";
import "./recent-games.css";

const actions = { "in-progress": "Resume", waiting: "Open room", completed: "Replay" };
const results = { win: "Won", loss: "Lost", tie: "Tied" };

function RecentGameRow({ game }: { game: RecentGame }) {
  const title = useId();
  const status = useId();
  const opponent = game.botLevel ? botPersonalities[game.botLevel].name : game.opponentName;
  const label = game.status === "completed" ? `Finished · ${results[game.result]}`
    : game.status === "waiting" ? "Waiting room" : "In progress";

  return <li className="recent-game-row">
    <div className="recent-game-details">
      <strong id={title}>{game.status === "waiting" && !game.botLevel ? opponent : `vs. ${opponent}`}</strong>
      <small id={status}>{label}{game.boardSize !== 5 && ` · ${game.boardSize} × ${game.boardSize}`}</small>
    </div>
    {game.href ? <a className="recent-game-action" href={game.href} aria-describedby={`${title} ${status}`}>
      {actions[game.status]}
    </a> : <small className="recent-game-unavailable">Replay unavailable</small>}
  </li>;
}

function RecentGamesList({ games, loading, error, retry }: RecentGamesState) {
  return <div className="recent-games-body">
    {games.length > 0 && <ul className="recent-games-list" role="list" aria-label="Recent games">
      {games.map(game => <RecentGameRow key={game.id} game={game} />)}
    </ul>}
    {loading && <p className="recent-games-status" role="status">Loading recent games…</p>}
    {error && <div className="recent-games-error">
      <p role="alert">{error}</p>
      <button type="button" className="text-button" onClick={retry}>Retry</button>
    </div>}
    {!loading && !error && games.length === 0 && <p className="recent-games-status" role="status">No recent games yet.</p>}
  </div>;
}

export function RecentGamesMenu({ disabled }: { disabled: boolean }) {
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const dialog = useRef<HTMLDialogElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const panelId = useId();
  const headingId = useId();

  useLayoutEffect(() => {
    const panel = dialog.current;
    const button = trigger.current;
    if (!open || !panel || !button) return;

    const position = () => {
      const { bottom, right } = button.getBoundingClientRect();
      panel.style.setProperty("--recent-top", `${Math.max(8, Math.min(bottom + 6, window.innerHeight - 160))}px`);
      panel.style.setProperty("--recent-right", `${Math.max(8, window.innerWidth - right)}px`);
    };
    function onShow(event: PageTransitionEvent) {
      if (event.persisted) panel?.close();
    }

    position();
    panel.showModal();
    heading.current?.focus({ preventScroll: true });
    window.addEventListener("resize", position);
    window.addEventListener("scroll", position);
    window.addEventListener("pageshow", onShow);
    return () => {
      window.removeEventListener("resize", position);
      window.removeEventListener("scroll", position);
      window.removeEventListener("pageshow", onShow);
    };
  }, [open]);

  return <>
    <button type="button" className="entry-my-games text-button" ref={trigger} disabled={disabled}
      aria-haspopup="dialog" aria-expanded={open} aria-controls={open ? panelId : undefined}
      onClick={() => setOpen(true)}>
      <TableIcon name="history" />My Games<span className="recent-games-chevron" aria-hidden="true" />
    </button>
    {open && <dialog id={panelId} className="recent-games-menu" ref={dialog} aria-labelledby={headingId}
      onClose={() => {
        setOpen(false);
        trigger.current?.focus({ preventScroll: true });
      }}
      onClick={event => {
        const panel = event.currentTarget;
        if (event.target !== panel) return;
        const { left, right, top, bottom } = panel.getBoundingClientRect();
        if (event.clientX < left || event.clientX > right || event.clientY < top || event.clientY > bottom) panel.close();
      }}>
      <header className="recent-games-header">
        <h2 id={headingId} ref={heading} tabIndex={-1}>Recent games</h2>
        <button type="button" className="recent-games-close" aria-label="Close My Games"
          onClick={() => dialog.current?.close()}>×</button>
      </header>
      <RecentGamesData>{state => <RecentGamesList {...state} retry={() => {
        heading.current?.focus({ preventScroll: true });
        state.retry();
      }} />}</RecentGamesData>
      <footer className="recent-games-footer">
        <a href="/my-games">View all games<TableIcon name="forward" /></a>
      </footer>
    </dialog>}
  </>;
}
