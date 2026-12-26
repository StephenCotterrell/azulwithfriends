import { useContext, useEffect, useEffectEvent, useLayoutEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from "react";
import { colorsForVariant, isExperimentalVariant, seatName, type Color, type DraftMotion, type Game, type Move, type Room } from "./api";
import { Ceramic } from "./Ceramic";
import { MatchClocks } from "./ChessClock";
import { floorCosts, placementPrompt, PlayerBoard, sourceName, SupplyTiles, type TileGroup, type TileSupply } from "./TableBoard";
import { MatchReviewDialog, HistoryStatus, useMatchHistory } from "./MatchReview";
import { LiveCoach } from "./LiveCoach";
import { StagedDraftPanel } from "./StagedDraftPanel";
import { useStagedCoach, type StageProof } from "./stagedCoach";
import { AccountPracticeSession, CoachSession, isCoachingRoom } from "./privateCoach";
import { ScoreHistory } from "./ScoreHistory";
import { FinalScoreTip } from "./FinalScoreTip";
import { FinalScoreCard } from "./FinalScoreCard";
import { HumanRematchControls, type HumanRematchActions } from "./HumanRematch";
import { OpponentDraftMotion } from "./OpponentDraftMotion";
import "./table.css";
import { KeyboardShortcutGuide, TableIcon } from "./TableActions";
import "./match-controls.css";
import "./variant-game.css";

function coachingUndoNote(game: Game) {
  if (!game.undoMode || game.undoMode === "off") return "Undo is off. New coaching games allow one per round.";
  if (game.undoMode === "unlimited") return game.canUndo ? "Unlimited undo within this round." : "Unlimited undo after you draft this round.";
  if (game.undoUsedThisRound) return "Undo used. Resets next round.";
  return game.canUndo ? "Undo a draft and reply once per round." : "One undo per round after you draft.";
}

function firstPlayerNote(floorSize: number) {
  if (floorSize >= floorCosts.length) {
    return "Free marker. You start next round.";
  }
  return `Marker −${floorCosts[floorSize]}. You start next round.`;
}

type Pick = TileGroup & { matchId?: string; revision: number; keyboard: boolean };

const supplyTile = "button[data-source]:enabled";
const firstSupplyTile = `${supplyTile}:not([tabindex="-1"])`;
const placementButton = "button[data-row]:enabled";
const patternLineButton = `${placementButton}:not([data-row="0"])`;
const floorHeading = "[data-floor-only]";
const placementControls = `${floorHeading}, ${placementButton}`;
const draftControls = `${supplyTile}, ${placementControls}, .change-draft:enabled`;

type Direction = "left" | "down" | "up" | "right";
const focusDirections = new Map<string, Direction>([
  ["h", "left"], ["ArrowLeft", "left"], ["j", "down"], ["ArrowDown", "down"],
  ["k", "up"], ["ArrowUp", "up"], ["l", "right"], ["ArrowRight", "right"],
]);

function supplyNeighbor(root: HTMLElement, current: HTMLElement, direction: Direction) {
  const horizontal = direction === "left" || direction === "right";
  const sign = direction === "left" || direction === "up" ? -1 : 1;
  // The tile can be offset within its hit area, especially in a compact rack.
  const from = (horizontal ? current.querySelector(".ceramic") ?? current : current).getBoundingClientRect();
  let nearest: { button: HTMLButtonElement; inLane: boolean; distance: number; offset: number } | null = null;
  for (const button of root.querySelectorAll<HTMLButtonElement>(firstSupplyTile)) {
    if (button.dataset.source === current.dataset.source && button.dataset.color === current.dataset.color) continue;
    const to = (horizontal ? button.querySelector(".ceramic") ?? button : button).getBoundingClientRect();
    if (!to.width || !to.height || getComputedStyle(button).visibility !== "visible") continue;

    const dx = to.left + to.width / 2 - (from.left + from.width / 2);
    const dy = to.top + to.height / 2 - (from.top + from.height / 2);
    const forward = sign * (horizontal ? dx : dy);
    if (forward < 1) continue;

    if (horizontal) {
      const offset = Math.abs(dy);
      // Allow a slight stagger between tiles in the same visual row.
      if (offset > Math.min(from.height, to.height) / 2) continue;
      if (!nearest || forward < nearest.distance || (forward === nearest.distance && offset < nearest.offset)) {
        nearest = { button, inLane: true, distance: forward, offset };
      }
    } else {
      const offset = Math.abs(dx);
      const inLane = to.left < from.right && from.left < to.right;
      if (!inLane && offset > 2 * forward) continue;

      const distance = Math.hypot(forward, 2 * offset);
      if (!nearest || (inLane && !nearest.inLane) || (inLane === nearest.inLane && distance < nearest.distance)) {
        nearest = { button, inLane, distance, offset };
      }
    }
  }
  return nearest?.button;
}

function patternLineNeighbor(root: HTMLElement, current: HTMLElement, direction: Direction) {
  if (!current.matches(patternLineButton) || (direction !== "up" && direction !== "down")) return;
  const rows = Array.from(root.querySelectorAll<HTMLElement>(patternLineButton));
  return rows[rows.indexOf(current) + (direction === "up" ? -1 : 1)];
}

function draftFocusTarget(root: HTMLElement, target: HTMLElement, event: KeyboardEvent, neutral: boolean) {
  const { key } = event;
  const supply = target.matches(supplyTile);
  if (!event.repeat && /^[0-7]$/.test(key)) {
    if (neutral || supply) return root.querySelector<HTMLButtonElement>(`${firstSupplyTile}[data-source="${key}"]`);
    if (key !== "0" && target.matches(placementButton)) {
      return root.querySelector<HTMLButtonElement>(`${patternLineButton}[data-row="${key}"]`);
    }
    return;
  }
  const direction = focusDirections.get(key.length === 1 ? key.toLowerCase() : key);
  if (!direction || neutral || event.shiftKey) return;
  return supply ? supplyNeighbor(root, target, direction) : patternLineNeighbor(root, target, direction);
}

function draftKeyUnavailable(event: KeyboardEvent) {
  return event.defaultPrevented || event.isComposing || event.keyCode === 229 || event.ctrlKey ||
    event.metaKey || event.altKey || event.getModifierState("AltGraph");
}

function currentDestination(root: HTMLElement) {
  return root.querySelector<HTMLElement>(placementControls);
}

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
    <span>
      <strong>{count} {color} {count === 1 ? "tile" : "tiles"} <b aria-hidden="true">·</b> {sourceName(source)}</strong>
      {markerNote && <small>{markerNote}</small>}
    </span>
  </div>;
}

function Supply({ game, palette, active, selected, onPick, showHint, showFactoryKeys, markerNote, onChange, staged }: {
  showHint: boolean; showFactoryKeys: boolean; markerNote: string; onChange: (keyboard: boolean) => void;
  game: TileSupply & { matchId?: string; revision: number }; palette: readonly Color[];
  active: boolean; selected: Pick | null; staged?: boolean; onPick: (pick: Pick, button: HTMLButtonElement) => void;
}) {
  return <section className="supply" aria-label={staged ? undefined : "Drafting area"}
    data-draft-stage={staged || undefined} aria-hidden={staged || undefined} inert={staged || undefined}>
    <div className={`supply-bar ${selected ? "supply-summary" : showHint ? "supply-hint" : "supply-title"}`}>
      <div className="supply-copy">
        {/* Size the shared track to the longest draft label at the player's text size. */}
        <div className="draft-sizer" aria-hidden="true">
          <PickSummary count={20} color="yellow" source={0} markerNote={firstPlayerNote(floorCosts.length)} />
        </div>
        {selected ? <PickSummary {...selected} markerNote={markerNote} /> :
          <div className="supply-heading">{showHint ? <><TableIcon name="pick" />Pick a tile color</> : "Tile supply"}</div>}
      </div>
      <div className="supply-action">
        <small className={showHint && !selected ? undefined : "draft-sizer"}>Factories or center</small>
        <button type="button" className={`text-button change-draft${selected ? "" : " draft-sizer"}`}
          disabled={!active || !selected} aria-hidden={!selected || undefined}
          onClick={event => onChange(event.detail === 0)}>Change tiles</button>
      </div>
    </div>
    <SupplyTiles table={game} palette={palette} selected={selected} canPick={() => active} showFactoryKeys={showFactoryKeys}
      onPick={(group, button, keyboard) => onPick({ ...group, matchId: game.matchId, revision: game.revision, keyboard }, button)} />
    <p className={`draft-key-help${showFactoryKeys && active ? "" : " draft-sizer"}`} aria-hidden={!showFactoryKeys || !active || undefined}>
      <span data-keyboard-mode="source">Arrows or <kbd>hjkl</kbd> · Factories <kbd>1</kbd>–<kbd>{palette.length}</kbd> · Center <kbd>0</kbd></span>
      <span data-keyboard-mode="placement"><kbd>↑</kbd><kbd>↓</kbd> or <kbd>jk</kbd> · Pattern lines <kbd>1</kbd>–<kbd>{palette.length}</kbd> · <kbd>Esc</kbd> to change tiles</span>
    </p>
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

function Results({ game, name, yourSeat, busy, rematch, rematchControls, children }: {
  game: Game; name: (seat: number) => string; yourSeat: number; busy: boolean; rematch?: Rematch; rematchControls?: ReactNode; children: ReactNode;
}) {
  return <FinalScoreCard table={game} name={name} yourSeat={yourSeat} beforeBreakdown={<>
    {rematchControls}
    {rematch && <div className="result-rematch">
      <button type="button" disabled={busy} onClick={rematch.onStart}>{rematch.pending ? "Starting rematch…" : "Rematch"}</button>
    </div>}
  </>}>
    {children}
    <div className="actions">
      <a href={isExperimentalVariant(game.variant) ? "/experimental" : "/"}>Create another room</a>
      <a href="/my-games">My Games</a>
    </div>
  </FinalScoreCard>;
}

export function GameTable({ room, game, busy, savingMove, networkPaused, draftHints, keyboardShortcuts, tileAnimations, liveRoomUpdate, draftMotion, openingMotion, onMove, onUndo, onRefresh, rematch, humanRematch }: {
  room: Room; game: Game; busy: boolean; savingMove: boolean; networkPaused: boolean; draftHints: boolean;
  keyboardShortcuts: boolean; tileAnimations: boolean; liveRoomUpdate: boolean; draftMotion?: DraftMotion; openingMotion?: Room["openingMotion"];
  onRefresh: () => void; onMove: (move: Move & { revision: number }, staged?: StageProof) => void; onUndo?: (revision: number) => void; rematch?: Rematch; humanRematch?: HumanRematchActions;
}) {
  const [review, setReview] = useState<{ matchId: string; revision: number; full: boolean; trigger: HTMLButtonElement } | null>(null);
  const reviewOpen = !!review && review.matchId === game.matchId;
  const reader = reviewOpen ? "review" : game.finished ? "results" : "closed";
  const animateDrafts = tileAnimations && !networkPaused && !reviewOpen && (!busy || savingMove);
  const staged = animateDrafts && !game.finished ? openingMotion ?? draftMotion?.intermediate[0] : undefined;
  const { history, error, retry } = useMatchHistory(room.id, game.matchId, game.revision, reader, onRefresh);
  const resultHistory = history?.revision === game.revision ? history : null;
  const [pick, setPick] = useState<Pick | null>(null);
  const table = useRef<HTMLDivElement>(null);
  const motion = useRef<OpponentDraftMotion>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const opponent = useRef<HTMLElement>(null);
  const sourceButton = useRef<HTMLButtonElement | null>(null);
  const focusedPlacement = useRef<HTMLElement | null>(null);
  const submission = useRef<{ revision: number; keyboard: boolean } | null>(null);
  const wasFinished = useRef(game.finished);
  const name = (number: number) => {
    const seat = room.seats.find(player => player.number === number);
    return seat ? seatName(seat) : `Player ${number}`;
  };
  const palette = colorsForVariant(game.variant);
  const experimental = palette.length !== 5;
  const humanMatch = room.seats.length === 2 && room.seats.every(seat => !seat.isBot);
  const getCoachToken = useContext(CoachSession);
  const practiceSession = useContext(AccountPracticeSession);
  const coaching = !!getCoachToken && isCoachingRoom(room);
  const coachRoomId = game.finished && coaching ? room.id : undefined;
  const yourTurn = !game.finished && room.yourSeat > 0 && game.turn === room.yourSeat;
  const locked = busy || networkPaused;
  const active = yourTurn && !locked;
  const reviewDraft = useStagedCoach(practiceSession?.getToken ?? (coaching ? getCoachToken : null), room.id, game, active, practiceSession);
  const candidate = reviewDraft.pending;
  const played = candidate?.report?.played;
  const restoreRow = useRef<{ row: number; keyboard: boolean } | null>(null);
  const beforeReviewScroll = useRef<{ x: number; y: number } | null>(null);
  const selected = yourTurn && pick?.revision === game.revision && pick.matchId === game.matchId ? pick : null;
  const takesMarker = selected?.source === 0 && game.markerInCenter;

  const handleShortcut = useEffectEvent((event: KeyboardEvent) => {
    const { target, key } = event;
    const root = table.current;
    if (!root || !active || candidate || !keyboardShortcuts || reviewOpen || draftKeyUnavailable(event) ||
      !(target instanceof HTMLElement) || target !== document.activeElement || target.isContentEditable ||
      document.querySelector("dialog[open]")) return;

    // A resumed room may have no focused control. Interactive controls still own their keys.
    const neutral = target === document.body || target === heading.current;
    if (!neutral && (!root.contains(target) || !target.matches(draftControls))) return;
    if (key === "Escape" && !event.repeat && !neutral && !event.shiftKey && selected) {
      event.preventDefault();
      changeTiles(true);
      return;
    }
    const destination = draftFocusTarget(root, target, event, neutral);
    if (!destination) return;
    event.preventDefault();
    focusControl(destination, true);
  });

  useLayoutEffect(() => {
    if (!keyboardShortcuts || !active) return;
    // The first key can arrive as soon as the next turn's controls are enabled.
    const handleKey = (event: KeyboardEvent) => handleShortcut(event);
    document.addEventListener("keydown", handleKey);
    return () => document.removeEventListener("keydown", handleKey);
  }, [keyboardShortcuts, active]);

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
    focusControl(currentDestination(table.current), selected.keyboard);
  }, [selected]);

  useLayoutEffect(() => {
    const restore = restoreRow.current;
    if (candidate || !restore) return;
    restoreRow.current = null;
    if (selected) {
      const target = table.current?.querySelector<HTMLButtonElement>(`button[data-row="${restore.row}"]:enabled`);
      focusControl(target, false);
      const old = beforeReviewScroll.current;
      if (old) window.scrollTo(old.x, old.y);
      else if (restore.keyboard) target?.scrollIntoView({ block: "nearest" });
    }
    beforeReviewScroll.current = null;
  }, [candidate, selected]);

  useLayoutEffect(() => {
    const previous = focusedPlacement.current;
    if (!pick || selected || !previous || submission.current) return;
    focusedPlacement.current = null;
    // A remote update can disable or remove the focused placement control.
    if (document.querySelector("dialog[open]") ||
      (document.activeElement !== document.body && document.activeElement !== previous)) return;
    const next = active ? table.current?.querySelector<HTMLElement>(firstSupplyTile) : heading.current;
    focusControl(next, pick.keyboard);
  }, [pick, selected, active]);

  useLayoutEffect(() => {
    if (wasFinished.current && !game.finished && document.activeElement === document.body) heading.current?.focus();
    wasFinished.current = game.finished;
  }, [game.finished]);

  useEffect(() => {
    if (!selected || locked || candidate) return;
    function handleClickAway(event: MouseEvent) {
      if (event.target instanceof Element && (event.target.closest("[data-keep-draft], dialog") || table.current?.contains(event.target.closest("button")))) return;
      clearPick();
    }
    document.addEventListener("click", handleClickAway, true);
    return () => document.removeEventListener("click", handleClickAway, true);
  }, [selected, locked, candidate]);

  useLayoutEffect(() => {
    const submitted = submission.current;
    if (locked || !submitted || !table.current) return;
    submission.current = null;
    // Only hand off focus if the player is still at the placement controls.
    if (document.querySelector("dialog[open]") ||
      (document.activeElement !== document.body && !document.activeElement?.matches("[data-row]"))) return;
    const next = !active ? heading.current : game.revision === submitted.revision ? currentDestination(table.current) :
      table.current.querySelector<HTMLButtonElement>(firstSupplyTile);
    focusControl(next, submitted.keyboard);
  }, [locked, game.revision, active]);

  useLayoutEffect(() => { motion.current?.playAfterLayout(); });

  function clearPick() {
    setPick(null);
    submission.current = null;
  }

  function changeTiles(keyboard: boolean) {
    if (!selected) return;
    const source = keyboard || !sourceButton.current?.isConnected
      ? table.current?.querySelector<HTMLButtonElement>(
        `${firstSupplyTile}[data-source="${selected.source}"][data-color="${selected.color}"]`)
      : sourceButton.current;
    clearPick();
    focusControl(source ?? heading.current, keyboard);
  }

  function place(row: number, clickCount: number) {
    // Ignore the second click of a double tap while handing off to a destination.
    if (!selected || !active || candidate || clickCount > 1 || !destinations.includes(row)) return;
    const move = { source: selected.source, color: selected.color, row };
    if (reviewDraft.enabled) {
      beforeReviewScroll.current = { x: window.scrollX, y: window.scrollY };
      void reviewDraft.stage(move, clickCount === 0);
      return;
    }
    submission.current = { revision: selected.revision, keyboard: clickCount === 0 };
    onMove({ ...move, revision: selected.revision });
  }
  function tryAgain() {
    if (candidate) restoreRow.current = { row: candidate.intent.move.row, keyboard: candidate.keyboard };
    reviewDraft.cancel();
  }
  function keep() {
    const kept = reviewDraft.consume();
    if (!kept || !candidate || game.matchId !== kept.matchId || game.revision !== kept.revision) return;
    submission.current = { revision: kept.revision, keyboard: candidate.keyboard };
    onMove({ ...kept.move, revision: kept.revision }, { matchId: kept.matchId, receipt: kept.receipt });
  }
  function preventRepeatedEnter(event: ReactKeyboardEvent<HTMLDivElement>) {
    // Repeated Enter must not activate the destination reached by the original press.
    const { target } = event;
    if (event.key === "Enter" && event.repeat && active && !reviewOpen && !draftKeyUnavailable(event.nativeEvent) &&
      target instanceof HTMLElement && target === document.activeElement && event.currentTarget.contains(target) &&
      target.matches(draftControls) && !target.isContentEditable &&
      !document.querySelector("dialog[open]")) {
      event.preventDefault();
    }
  }
  const seatLabel = (seat: number) => room.seats.find(s => s.number === seat)?.displayName || name(seat);
  const names: [string, string] = [seatLabel(1), seatLabel(2)];
  function openReview(trigger: HTMLButtonElement, full: boolean) {
    if (game.matchId) setReview({ matchId: game.matchId, revision: game.revision, trigger, full });
  }
  const status = game.timedOutSeat ? game.timedOutSeat === room.yourSeat ? "You lost on time." : "You won on time." :
    yourTurn ? "Your turn" : `${seatLabel(game.turn)}’s turn`;
  const turnStatus = <p className={game.clock ? "turn sr-only" : "turn"} role="status"><i className={game.turn === room.yourSeat ? "active" : ""} /><span title={status}>{status}</span></p>;
  const canUndo = !locked && !candidate && game.canUndo;
  const undoNote = (coaching || practiceSession) && !game.finished ? coachingUndoNote(game) : "";
  const move = game.lastMove;
  const actor = move && move.seat !== room.yourSeat ? seatLabel(move.seat) : "You";
  const lastDraft = <LastDraft move={move} actor={actor} opponent={game.finished ? undefined : seatLabel(3 - room.yourSeat)} />;
  const destinations = selected ? game.legalMoves
    .filter(move => move.source === selected.source && move.color === selected.color)
    .map(move => move.row) : [];
  const rows = destinations.filter(row => row > 0);
  const floorOnly = destinations.length === 1 && destinations[0] === 0;
  const markerNote = takesMarker ? firstPlayerNote(game.players[room.yourSeat - 1].floor.length) : "";
  const instruction = draftHints && active
    ? (rows.length ? placementPrompt : "Place these tiles on the floor")
    : undefined;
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
  const modeSwitch = reviewDraft.available && <button type="button" className="stage-switch" role="switch" aria-label="Coach mode"
    aria-description="Review each draft before deciding whether to keep it." title="Review each draft before deciding whether to keep it."
    onKeyDown={event => { if (event.key === "Enter" && event.repeat) event.preventDefault(); }}
    aria-checked={reviewDraft.enabled} data-keep-draft onClick={reviewDraft.toggle}>Coach mode <span>{reviewDraft.enabled ? "On" : "Off"}</span></button>;
  const renderBoard = (seat: number, compact = false) => {
    const own = seat === room.yourSeat;
    const live = game.players[seat - 1];
    const player = own && played ? { ...live, lines: played.preview.lines, wall: played.preview.wall, floor: played.preview.floor } : live;
    return <PlayerBoard key={seat} palette={palette} seat={seat} name={name(seat)} own={own} player={player}
      tentative={own ? played?.branch : undefined} modeSwitch={own && modeSwitch}
      anticipatedScore={game.finished || (own && played) ? undefined : game.anticipatedScores?.[seat - 1]} alignedFloor={!game.finished && own}
      selected={own && !candidate ? selected : null} previewMarker={own && !candidate && takesMarker} legalMoves={game.legalMoves}
      compactSelection={own && !candidate && selected && <div className="compact-draft-selection">
        <PickSummary {...selected} markerNote={markerNote} />
        <button type="button" className="text-button change-draft" disabled={!active}
          onClick={event => changeTiles(event.detail === 0)}>Change tiles</button>
        <span className="compact-wall-label">Wall</span>
      </div>}
      floorOnlyFocus={seat === room.yourSeat && floorOnly && selected?.keyboard}
      busy={locked || !!candidate} saving={savingMove} instruction={instruction} onPlace={place} previous={game.lastRound?.players[seat - 1]} round={game.lastRound?.round} compact={compact}>
      {own && candidate && <StagedDraftPanel getToken={getCoachToken} roomId={room.id} {...candidate} onKeep={keep} onRetry={tryAgain} />}
    </PlayerBoard>;
  };
  const coach = coaching && active && !candidate && game.matchId ? <LiveCoach key={game.matchId + ":" + game.revision}
    roomId={room.id} matchId={game.matchId} game={game} selected={selected}
    onResumeDraft={selected ? () => { if (table.current) focusControl(currentDestination(table.current), true); } : undefined} /> : null;
  return <div ref={table} className="game-table" data-variant={experimental ? palette.length : undefined} data-game-revision={game.revision} data-turn={game.turn} data-hints={draftHints ? "on" : "off"}
    onKeyDown={preventRepeatedEnter}
    onFocus={event => { focusedPlacement.current = event.target.matches(placementControls) ? event.target : null; }}
    onBlur={event => { if (event.relatedTarget && event.relatedTarget !== document.body) focusedPlacement.current = null; }}>
    <div className="game-heading"><h1 ref={heading} tabIndex={-1}>{game.finished ? "Final scores" : `Round ${game.round}`}{experimental && <small className="game-size">{palette.length} colors</small>}</h1>
      {!game.finished && (onUndo || coach ? <div className="game-turn-controls">
        {coach}
        {onUndo && <button type="button" className="undo-draft" aria-disabled={!canUndo}
          aria-describedby={undoNote ? "coaching-undo-note" : undefined}
          title={canUndo ? "Undo your last draft and any computer reply" : undoNote || "Undo is unavailable in this position"}
          onKeyDown={event => { if (event.key === "Enter" && event.repeat) event.preventDefault(); }}
          onClick={() => { if (canUndo) onUndo(game.revision); }}><span>Undo</span></button>}
        {turnStatus}
      </div> : turnStatus)}
      {game.finished && Boolean(game.timedOutSeat) && turnStatus}
      {!game.finished && game.clock && <MatchClocks clock={game.clock} turn={game.turn} yourSeat={room.yourSeat} names={names} />}
    </div>
    {undoNote && <p id="coaching-undo-note" className="hint">{undoNote}</p>}
    {!game.finished && <div className="history-recap" data-keep-draft>
      {lastDraft}
      {game.matchId && <button type="button" aria-haspopup="dialog" className="text-button history-entry"
        onClick={event => openReview(event.currentTarget, false)}><TableIcon name="history" />History</button>}
    </div>}
    <span id="draft-selection" className="sr-only" role="status" aria-live="polite" aria-atomic="true">{candidate ? "" : selectionStatus}</span>
    <div className={game.finished ? "finished-table" : humanMatch ? "match-layout human-match" : "match-layout"}>
      {!game.finished && <aside ref={opponent} className="opponent-overview" aria-label="Opponent overview">
        {renderBoard(3 - room.yourSeat, true)}
      </aside>}
      <div className="match-main">
        {game.finished ? <Results game={game} name={name} yourSeat={room.yourSeat} busy={locked} rematch={rematch}
          rematchControls={humanRematch && <HumanRematchControls {...humanRematch} room={room} busy={busy} networkPaused={networkPaused}
            dialogBlocked={reviewOpen || humanRematch.dialogBlocked} />}>
          {resultHistory && <ScoreHistory history={resultHistory} names={names} yourSeat={room.yourSeat} />}
          {game.matchId && <HistoryStatus pending={!resultHistory} error={error} retry={retry} />}
          {resultHistory && <button type="button" className="secondary open-replay" aria-haspopup="dialog"
            onClick={event => openReview(event.currentTarget, true)}><TableIcon name="history" />Replay match</button>}
          {practiceSession && <a href="/my-games">Back to My Games</a>}
          {coaching && resultHistory && <FinalScoreTip history={resultHistory} names={names} yourSeat={room.yourSeat} />}
        </Results> :
          <Supply game={played ? { ...game, ...played.supply } : game} palette={palette} active={active && !candidate} selected={candidate ? null : selected} showHint={active && !candidate && draftHints} showFactoryKeys={keyboardShortcuts} markerNote={markerNote} onChange={changeTiles} onPick={(nextPick, button) => {
            sourceButton.current = button;
            setPick(nextPick);
          }} />}
        {staged && !candidate && <Supply game={staged} palette={palette} active={false} selected={null} showHint={false}
          showFactoryKeys={keyboardShortcuts} markerNote="" onChange={() => {}} onPick={() => {}} staged />}
        {game.finished && lastDraft}
        <div className="boards">{(game.finished ? [room.yourSeat, 3 - room.yourSeat] : [room.yourSeat]).map(seat => renderBoard(seat))}</div>
      </div>
    </div>
    {reviewOpen && <MatchReviewDialog key={review.matchId} full={review.full} coachRoomId={coachRoomId} trigger={review.trigger} fallback={heading}
      history={history && (history.revision >= review.revision || error) ? history : null} error={error} retry={retry} names={names} yourSeat={room.yourSeat}
      returnLabel={game.finished ? "Return to final scores" : yourTurn ? "Return to draft" : "Return to table"}
      interrupted={networkPaused} onClose={() => setReview(null)} />}
    <OpponentDraftMotion ref={motion} table={table} game={game} yourSeat={room.yourSeat} liveRoomUpdate={liveRoomUpdate}
      acceptedDraft={draftMotion} opening={openingMotion} enabled={animateDrafts && !candidate} />
  </div>;
}

export function PlayGuide({ variant = 5 }: { variant?: number }) {
  return <div className="play-guide">
      <ol>
        <li>Take every tile of one color from a factory or the center. A factory’s other tiles move to the center. The first center draft also puts the start marker on your floor and gives you first turn next round.</li>
        <li>Choose one pattern line or the floor. A line holds one color and its wall row must still have room for that color. Extra tiles go to the floor.</li>
        <li>When the displays empty, each full line adds one tile to your wall. An isolated tile scores one point. Otherwise, score the length of each connected horizontal and vertical run through it. Floor spaces deduct the printed points.</li>
        <li>A complete wall row ends the game after scoring that round. Each full row earns 2 bonus points, each full column 7, and {variant === 5 ? "five" : variant} tiles of one color 10. Tied scores go to the player with more complete rows, then to a shared win.</li>
        <li>When you already have a wall bonus, the total in parentheses adds it to your current score. It counts completed wall rows, columns and colors. Pending placements and floor penalties are applied at the end of the round.</li>
      </ol>
      <p>Enable keyboard shortcuts in More → Room settings. <KeyboardShortcutGuide size={variant} /></p>
      <a href="https://cdn.svc.asmodee.net/production-nextmove/uploads/sites/4/2024/06/EN-Azul-Rules-Next-Move-web.pdf" target="_blank" rel="noreferrer">Publisher’s rulebook</a>
  </div>;
}
