import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { colorsForVariant, isExperimentalVariant, seatName, type Color, type Game, type Move, type Room } from "./api";
import { Ceramic } from "./Ceramic";
import { floorCosts, placementPrompt, PlayerBoard, sourceName, SupplyTiles, type TileGroup } from "./TableBoard";
import { MatchReviewDialog, HistoryStatus, useMatchHistory } from "./MatchReview";
import { ScoreHistory } from "./ScoreHistory";
import { HumanRematchControls, type HumanRematchActions } from "./HumanRematch";
import "./table.css";
import { TableIcon } from "./TableActions";
import "./match-controls.css";
import "./variant-game.css";
import "./table-desktop.css";

function firstPlayerNote(floorSize: number) {
  if (floorSize >= floorCosts.length) {
    return "Free marker. Start next round.";
  }
  return `Marker −${floorCosts[floorSize]}. Start next round.`;
}

type Pick = TileGroup & { revision: number; keyboard: boolean };

function focusControl(control: HTMLElement | null | undefined, keyboard: boolean) {
  if (!control) return;
  control.focus({ preventScroll: true });
  if (keyboard) control.scrollIntoView({ block: "nearest", inline: "nearest" });
}

function PickSummary({ count, color, source, markerNote }: {
  count: number; color: Color; source: number; markerNote: string;
}) {
  return <div className="picked-info">
    <span className="picked-glaze"><Ceramic color={color} /></span>
    <strong>{count} {color}<span className="picked-unit"> {count === 1 ? "tile" : "tiles"}</span> <b aria-hidden="true">·</b> {sourceName(source)}</strong>
    {markerNote && <small>{markerNote}</small>}
  </div>;
}

function Supply({ game, palette, active, yourTurn, selected, onPick, showHint, markerNote, onChange, floorAction }: {
  showHint: boolean; markerNote: string; onChange: (keyboard: boolean) => void;
  game: Game; palette: readonly Color[]; active: boolean; yourTurn: boolean; selected: Pick | null;
  onPick: (pick: Pick, button: HTMLButtonElement) => void;
  floorAction?: ReactNode;
}) {
  return <section className="supply" aria-label="Drafting area">
    <div className={`supply-bar ${selected ? "supply-summary" : showHint ? "supply-hint" : "supply-title"}${floorAction ? " supply-floor-only" : ""}`}>
      <div className="supply-copy">
        {/* Size the shared track to the longest draft label at the player's text size. */}
        <div className="draft-sizer" aria-hidden="true">
          <PickSummary count={20} color="yellow" source={0} markerNote={firstPlayerNote(floorCosts.length)} />
        </div>
        {selected ? <PickSummary {...selected} markerNote={markerNote} /> :
          <div className="supply-heading">{showHint ? <><TableIcon name="pick" />Pick a color</> : <>
            <span className="supply-heading-wide">Tile supply</span>
            <span className="supply-heading-phone" aria-hidden="true">{yourTurn ? active ? "Ready to draft" : "Draft unavailable" : "Opponent’s turn"}</span>
          </>}</div>}
      </div>
      <div className="supply-action">
        <small className={showHint && !selected ? undefined : "draft-sizer"}>Factories or center</small>
        <button type="button" className={`text-button change-draft${selected ? "" : " draft-sizer"}`}
          disabled={!active || !selected} aria-hidden={!selected || undefined}
          aria-label="Change tiles" onClick={event => onChange(event.detail === 0)}>Change<span className="change-unit"> tiles</span></button>
      </div>
      {floorAction}
    </div>
    <SupplyTiles table={game} palette={palette} selected={selected} canPick={() => active} liveCenterOrder={palette.length > 5}
      onPick={(group, button, keyboard) => onPick({ ...group, revision: game.revision, keyboard }, button)} />
  </section>;
}

function DraftRoute({ move, actor }: { move: Move & { count: number }; actor: string }) {
  return <>
    <span className="recap-actor"><b>Last</b><span className="recap-dot">·</span>{actor}</span>
    <span className="recap-piece"><Ceramic color={move.color} /><b>{move.count} {move.color}</b></span>
    <span className="recap-route"><span className="recap-dot">·</span>{sourceName(move.source)} <span className="route-arrow">→</span> {move.row ? `Line ${move.row}` : "Floor"}</span>
  </>;
}

function LastDraft({ move, actor, opponent }: { move: Game["lastMove"]; actor: string; opponent?: string }) {
  return <p className="compact-recap" role="status" aria-atomic="true">
    {opponent && <span className="recap-visible draft-sizer" aria-hidden="true">
      <DraftRoute actor={opponent.length < 3 ? "You" : opponent} move={{ source: 5, color: "yellow", count: 20, row: 5 }} />
    </span>}
    {move ? <>
      <span className="sr-only">Last draft. {actor} took {move.count} {move.color} {move.count === 1 ? "tile" : "tiles"} from {sourceName(move.source)} for {move.row ? `line ${move.row}` : "the floor"}.</span>
      <span className="recap-visible" aria-hidden="true"><DraftRoute move={move} actor={actor} /></span>
    </> : <span>Opening draft</span>}
  </p>;
}

type Rematch = { pending: boolean; onStart: () => void };

function Results({ game, name, yourSeat, busy, rematch, rematchControls, replay, children }: {
  game: Game; name: (seat: number) => string; yourSeat: number; busy: boolean; rematch?: Rematch; rematchControls?: ReactNode; replay: ReactNode; children: ReactNode;
}) {
  const tied = game.winners.length === 2;
  const winner = game.winners[0];
  const equalPoints = game.players[0].score === game.players[1].score;
  return <section className="results" aria-label="Game result">
    <h2>{tied ? "Shared victory" : winner === yourSeat ? "You win!" : `${name(winner)} wins`}</h2>
    <ul className="result-totals" aria-label="Final totals">
      {game.players.map((player, index) => <li key={index}>
        {index + 1 === yourSeat ? "You" : name(index + 1)} <strong>{player.score} pts</strong>
      </li>)}
    </ul>
    {equalPoints && <p>{tied ? "Both players tied on points and completed rows." : "Completed horizontal rows decided the tie."}</p>}
    <div className="result-actions">
      {rematchControls}
      {rematch && <button type="button" disabled={busy} onClick={rematch.onStart}>{rematch.pending ? "Starting rematch…" : "Rematch"}</button>}
      {replay}
      <a href={isExperimentalVariant(game.variant) ? "/experimental" : "/"}>Create another room</a>
    </div>
    {children}
    <table><caption className="sr-only">Scoring breakdown</caption><thead><tr><th scope="col">Points</th>
      {[1,2].map(seat => <th key={seat} scope="col"><span title={name(seat)}>{name(seat)}</span></th>)}</tr></thead>
      <tbody>{(["Wall & floor", "Row bonuses", "Column bonuses", "Color bonuses", "Total"] as const).map((label, index) =>
        <tr key={label}><th scope="row">{label}</th>{game.players.map((p, seat) => {
          const { rows, columns, colors } = p.bonus;
          return <td key={seat}>{[p.score - rows - columns - colors, rows, columns, colors, p.score][index]}</td>;
        })}</tr>
      )}</tbody>
    </table>
  </section>;
}

export function GameTable({ room, game, busy, savingMove, networkPaused, draftHints, onMove, onUndo, onRefresh, rematch, humanRematch }: {
  room: Room; game: Game; busy: boolean; savingMove: boolean; networkPaused: boolean; draftHints: boolean; onRefresh: () => void; onMove: (move: Move & { revision: number }) => void; onUndo?: (revision: number) => void; rematch?: Rematch; humanRematch?: HumanRematchActions;
}) {
  const [review, setReview] = useState<{ matchId: string; revision: number; full: boolean; trigger: HTMLButtonElement } | null>(null);
  const reviewOpen = !!review && review.matchId === game.matchId;
  const reader = reviewOpen ? "review" : game.finished ? "results" : "closed";
  const { history, error, retry } = useMatchHistory(room.id, game.matchId, game.revision, reader, onRefresh);
  const resultHistory = history?.revision === game.revision ? history : null;
  const [pick, setPick] = useState<Pick | null>(null);
  const table = useRef<HTMLDivElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const opponent = useRef<HTMLElement>(null);
  const sourceButton = useRef<HTMLButtonElement | null>(null);
  const submission = useRef<{ revision: number; keyboard: boolean } | null>(null);
  const wasFinished = useRef(game.finished);
  const name = (number: number) => {
    const seat = room.seats.find(player => player.number === number);
    return seat ? seatName(seat) : `Player ${number}`;
  };
  const palette = colorsForVariant(game.variant);
  const experimental = palette.length !== 5;
  const humanMatch = room.seats.length === 2 && room.seats.every(seat => !seat.isBot);
  const yourTurn = !game.finished && game.turn === room.yourSeat;
  const locked = busy || networkPaused;
  const active = yourTurn && !locked;
  const selected = yourTurn && pick?.revision === game.revision ? pick : null;
  const takesMarker = selected?.source === 0 && game.markerInCenter;
  const destinations = selected ? game.legalMoves
    .filter(move => move.source === selected.source && move.color === selected.color)
    .map(move => move.row) : [];
  const rows = destinations.filter(row => row > 0);
  const floorOnly = destinations.length === 1 && destinations[0] === 0;

  useLayoutEffect(() => {
    const panel = opponent.current;
    if (!panel) return;
    // Keep focused controls below the sticky board, including with larger text.
    const updateHeight = () => table.current?.style.setProperty("--opponent-height", `${panel.getBoundingClientRect().height}px`);
    updateHeight();
    const observer = new ResizeObserver(updateHeight);
    observer.observe(panel);
    return () => observer.disconnect();
  }, [game.finished]);

  useLayoutEffect(() => {
    if (!selected || !table.current) return;
    focusControl(table.current.querySelector<HTMLButtonElement>("button[data-row]:enabled"), selected.keyboard);
  }, [selected]);

  useLayoutEffect(() => {
    if (wasFinished.current && !game.finished && document.activeElement === document.body) heading.current?.focus();
    wasFinished.current = game.finished;
  }, [game.finished]);

  useEffect(() => {
    if (!selected || locked) return;
    function handleClickAway(event: MouseEvent) {
      if (event.target instanceof Element && (event.target.closest("[data-keep-draft], dialog") || table.current?.contains(event.target.closest("button")))) return;
      clearPick();
    }
    document.addEventListener("click", handleClickAway, true);
    return () => document.removeEventListener("click", handleClickAway, true);
  }, [selected, locked]);

  useLayoutEffect(() => {
    const submitted = submission.current;
    if (busy || !submitted || game.revision <= submitted.revision) return;
    submission.current = null;
    // Only hand off focus if the player is still at the placement controls.
    if (document.activeElement !== document.body && !document.activeElement?.matches("[data-row]")) return;
    const next = active ? table.current?.querySelector<HTMLButtonElement>(".supply button:enabled") :
      heading.current;
    focusControl(next, submitted.keyboard);
  }, [busy, game.revision, active]);

  function clearPick() {
    setPick(null);
    submission.current = null;
  }

  function changeTiles(keyboard: boolean) {
    clearPick();
    focusControl(sourceButton.current, keyboard);
  }

  function place(row: number, clickCount: number) {
    // Ignore the second click of a double tap while handing off to a destination.
    if (!selected || locked || clickCount > 1) return;
    submission.current = { revision: selected.revision, keyboard: clickCount === 0 };
    onMove({ source: selected.source, color: selected.color, row, revision: selected.revision });
  }
  const seatLabel = (seat: number) => room.seats.find(s => s.number === seat)?.displayName || name(seat);
  const names: [string, string] = [seatLabel(1), seatLabel(2)];
  function openReview(trigger: HTMLButtonElement, full: boolean) {
    if (game.matchId) setReview({ matchId: game.matchId, revision: game.revision, trigger, full });
  }
  const status = yourTurn ? "Your turn" : `${seatLabel(game.turn)}’s turn`;
  const turnStatus = <p className="turn" role="status" title={status}><i className={yourTurn ? "active" : ""} />
    <span className="turn-full">{status}</span>
    {!yourTurn && <span className="turn-short" aria-hidden="true">Opponent’s turn</span>}
  </p>;
  const canUndo = !locked && game.canUndo;
  const move = game.lastMove;
  const actor = move && move.seat !== room.yourSeat ? seatLabel(move.seat) : "You";
  const lastDraft = <LastDraft move={move} actor={actor} opponent={game.finished ? undefined : seatLabel(3 - room.yourSeat)} />;
  const markerNote = takesMarker ? firstPlayerNote(game.players[room.yourSeat - 1].floor.length) : "";
  const instruction = draftHints && active && rows.length ? placementPrompt : undefined;
  let selectionStatus = active && draftHints ? "Pick a tile color from one factory or the center." : "";
  if (selected) {
    const available = rows.length
      ? `Pattern ${rows.length === 1 ? "line" : "lines"} ${rows.join(", ")} and the floor are available.`
      : "Only the floor is available.";
    const next = savingMove ? "Saving your move." : networkPaused ? "Moves paused." : available;
    selectionStatus = [
      `${selected.count} ${selected.color} ${selected.count === 1 ? "tile" : "tiles"} from ${sourceName(selected.source)}.`,
      markerNote, instruction && instruction + ".", next,
    ].filter(Boolean).join(" ");
  }
  const renderBoard = (seat: number, compact = false) =>
    <PlayerBoard key={seat} palette={palette} seat={seat} name={name(seat)} own={seat === room.yourSeat} player={game.players[seat - 1]}
      anticipatedScore={game.finished ? undefined : game.anticipatedScores?.[seat - 1]} alignedFloor={!game.finished && seat === room.yourSeat}
      selected={seat === room.yourSeat ? selected : null} previewMarker={seat === room.yourSeat && takesMarker} legalMoves={game.legalMoves}
      busy={locked} saving={savingMove} instruction={instruction} onPlace={place} floorActionInSupply={floorOnly}
      previous={game.lastRound?.players[seat - 1]} round={game.lastRound?.round} compact={compact} />;
  return <div ref={table} className="game-table" data-variant={experimental ? palette.length : undefined} data-game-revision={game.revision} data-turn={game.turn} data-hints={draftHints ? "on" : "off"}
    onKeyDown={event => {
      // Holding Enter to pick must not also activate the newly focused destination.
      if (event.key === "Enter" && event.repeat) event.preventDefault();
    }}>
    <div className="game-heading"><h1 ref={heading} tabIndex={-1}>{game.finished ? "Final scores" : `Round ${game.round}`}{experimental && <small className="game-size">{palette.length} colors</small>}</h1>
      {!game.finished && (onUndo ? <div className="game-turn-controls">
        <button type="button" className="secondary undo-draft" aria-disabled={!canUndo}
          title={game.canUndo ? "Undo your last draft and any computer reply" : "Undo is unavailable in this position"}
          onClick={() => { if (canUndo) onUndo(game.revision); }}>Undo</button>
        {turnStatus}
      </div> : turnStatus)}
    </div>
    {!game.finished && <div className="history-recap" data-keep-draft>
      {lastDraft}
      {game.matchId && <button type="button" aria-haspopup="dialog" className="text-button history-entry"
        onClick={event => openReview(event.currentTarget, false)}><TableIcon name="history" />History</button>}
    </div>}
    <span id="draft-selection" className="sr-only" role="status" aria-live="polite" aria-atomic="true">{selectionStatus}</span>
    <div className={game.finished ? "finished-table" : humanMatch ? "match-layout human-match" : "match-layout"}>
      {!game.finished && <aside ref={opponent} className="opponent-overview" aria-label="Opponent overview">
        {renderBoard(3 - room.yourSeat, true)}
      </aside>}
      <div className="match-main">
        {game.finished ? <Results game={game} name={name} yourSeat={room.yourSeat} busy={locked} rematch={rematch}
          rematchControls={humanRematch && <HumanRematchControls {...humanRematch} room={room} busy={busy} networkPaused={networkPaused}
            dialogBlocked={reviewOpen || humanRematch.dialogBlocked} />}
          replay={resultHistory && <button type="button" className="secondary open-replay" aria-haspopup="dialog"
            onClick={event => openReview(event.currentTarget, true)}><TableIcon name="history" />Replay match</button>}>
          {resultHistory && <ScoreHistory history={resultHistory} names={names} yourSeat={room.yourSeat} />}
          {game.matchId && <HistoryStatus pending={!resultHistory} error={error} retry={retry} />}
        </Results> :
          <Supply game={game} palette={palette} active={active} yourTurn={yourTurn} selected={selected}
            showHint={active && draftHints} markerNote={markerNote} onChange={changeTiles}
            floorAction={floorOnly && <button type="button" className="floor-action supply-floor-action"
              data-row={0} disabled={locked} aria-describedby="draft-selection"
              onClick={event => place(0, event.detail)}>Place on floor</button>} onPick={(nextPick, button) => {
            sourceButton.current = button;
            setPick(nextPick);
          }} />}
        {game.finished && lastDraft}
        <div className="boards">{(game.finished ? [room.yourSeat, 3 - room.yourSeat] : [room.yourSeat]).map(seat => renderBoard(seat))}</div>
      </div>
    </div>
    {reviewOpen && <MatchReviewDialog key={review.matchId} full={review.full} trigger={review.trigger} fallback={heading}
      history={history && (history.revision >= review.revision || error) ? history : null} error={error} retry={retry} names={names} yourSeat={room.yourSeat}
      returnLabel={game.finished ? "Return to final scores" : yourTurn ? "Return to draft" : "Return to table"}
      interrupted={networkPaused} onClose={() => setReview(null)} />}
  </div>;
}

export function PlayGuide({ variant = 5 }: { variant?: number }) {
  return <div className="play-guide">
      <ol>
        <li>Take every tile of one color from a factory or the center. A factory’s other tiles move to the center. The first center draft also puts the start marker on your floor and gives you first turn next round.</li>
        <li>Choose one pattern line or the floor. A line holds one color and its wall row must still have room for that color. Extra tiles go to the floor.</li>
        <li>When the displays empty, each full line adds one tile to your wall. An isolated tile scores one point. Otherwise, score the length of each connected horizontal and vertical run through it. Floor spaces deduct the printed points.</li>
        <li>A complete wall row ends the game after scoring that round. Each full row earns 2 bonus points, each full column 7, and {variant === 5 ? "five" : variant} tiles of one color 10. Tied scores go to the player with more complete rows, then to a shared win.</li>
        <li>The score in brackets includes end-game bonuses from tiles already on your wall, but not pending placements or floor penalties.</li>
      </ol>
      <a href="https://cdn.svc.asmodee.net/production-nextmove/uploads/sites/4/2024/06/EN-Azul-Rules-Next-Move-web.pdf" target="_blank" rel="noreferrer">Publisher’s rulebook</a>
  </div>;
}
