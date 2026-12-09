import { useContext, useEffect, useEffectEvent, useId, useLayoutEffect, useRef, useState } from "react";
import { APIError, botPersonalities, botUndoModes, experimentalBotLevels, inviteURL, isExperimentalVariant, postJSON, practiceRoomAPI, practiceRoomPath, prepareHistoryBrowser, requestJSON, roomName, roomPath, runningMilliseconds, seatName, type BotLevel, type BotUndoMode, type DraftMotion, type Move, type RematchResponse, type Room } from "./api";
import { rememberStartedBot } from "./botPreference";
import { BotUndoPicker } from "./BotUndoPicker";
import { AccountPracticeSession, CoachSession, isCoachingRoom, requestWithSession } from "./privateCoach";
import { postStage, stagePath, type StageProof } from "./stagedCoach";
import { TurnAlerts } from "./TurnAlerts";
import { ClockSummary } from "./ChessClock";
import { Ceramic, TilePatterns } from "./Ceramic";
import { ExperimentalBotPicker } from "./ExperimentalBotPicker";
import { GuestPanel } from "./GuestPanel";
import { forgetRecoveredAttempt } from "./soloAttempt";
import { openingForRoom } from "./soloOpening";
import { rememberGame } from "./recentGame";
import { GameTable, PlayGuide } from "./GameTable";
import { ThemeToggle } from "./ThemeToggle";
import { KeyboardShortcutGuide, TableActions, TableIcon, TableSwitch, useDraftHints, useKeyboardShortcuts, useTileAnimations } from "./TableActions";

function withOwnName(room: Room, displayName: string): Room {
  return { ...room, seats: room.seats.map(seat =>
    seat.number === room.yourSeat ? { ...seat, displayName } : seat) };
}

function canJoin(room: Room) {
  return room.yourSeat === 0 && room.seats.length === 1 && !room.game;
}

type BotSetup = { enabled: true; level: BotLevel } | { enabled: false };

type RoomAction =
  | { name: "join"; body?: never }
  | { name: "start"; body?: { undoMode: BotUndoMode } }
  | { name: "close"; roomPath: string }
  | { name: "moves"; body: Move & { revision: number }; staged?: StageProof }
  | { name: "rematch" | "undo"; body: { revision: number } }
  | { name: "rematch-offer"; body: { attempt: number; response: RematchResponse } }
  | { name: "listing"; body: { listed: boolean } }
  | { name: "bot"; body: BotSetup };

function roomReflectsAction(room: Room, action: RoomAction) {
  switch (action.name) {
    case "join": return !canJoin(room);
    case "start": return !!room.game && (!action.body || (room.game.undoMode ?? "off") === action.body.undoMode);
    case "moves":
      return (!action.staged || room.game?.matchId === action.staged.matchId) && (room.game?.revision ?? 0) > action.body.revision;
    case "undo":
    case "rematch": return (room.game?.revision ?? 0) > action.body.revision;
    case "rematch-offer": {
      const proposal = room.humanRematch;
      if (!proposal || proposal.attempt < action.body.attempt) return false;
      if (proposal.attempt > action.body.attempt) return true;
      switch (action.body.response) {
        case "offer": return true;
        case "accept": return proposal.status === "ready";
        case "decline": return proposal.status === "declined";
        case "cancel": return proposal.status === "cancelled";
      }
    }
    case "listing": return room.listed === action.body.listed;
    case "bot": {
      const bot = room.seats.find(seat => seat.isBot);
      return action.body.enabled ? bot?.botLevel === action.body.level : !bot;
    }
    case "close": return false; // A closed room returns 404.
  }
}

function rememberStartedRoomBot(room: Room, action: RoomAction) {
  if (action.name === "start") rememberStartedBot(room);
  else if (action.name === "rematch") rememberStartedBot(room, action.body.revision + 1);
}

function roomPageVisible() {
  return !document.hidden && !("prerendering" in document && document.prerendering === true);
}

function CloseRoomDialog({ busy, error, onConfirm, onCancel, practice = false }: {
  practice?: boolean; busy: boolean; error: string; onConfirm: () => void; onCancel: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  useEffect(() => { dialog.current?.showModal(); }, []);

  return (
    <dialog className="close-room-dialog" ref={dialog} aria-labelledby="close-room-heading"
      aria-describedby="close-room-description" onClose={onCancel} onCancel={event => { if (busy) event.preventDefault(); }}>
      <h2 id="close-room-heading">Leave and close this room?</h2>
      <p id="close-room-description">Closing the room permanently removes the game and its scores. You’ll return to {practice ? "My Games" : "the lobby"}.</p>
      {error && <p className="game-error" role="alert">{error}</p>}
      <div className="actions">
        <button type="button" className="secondary" disabled={busy} autoFocus onClick={() => dialog.current?.close()}>Cancel</button>
        <button type="button" className="confirm-close" disabled={busy} onClick={onConfirm}>{busy ? "Closing…" : "Leave and close room"}</button>
      </div>
    </dialog>
  );
}

function InviteLink({ url }: { url: string }) {
  const [notice, setNotice] = useState("");
  const [manual, setManual] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const fieldId = useId();

  useLayoutEffect(() => {
    if (manual) input.current?.focus();
  }, [manual]);

  async function copy() {
    try {
      await navigator.clipboard.writeText(url);
      setNotice("Link copied.");
    } catch {
      if (input.current) {
        input.current.focus();
        input.current.select();
      } else setManual(true);
      setNotice("Copy the selected link to share it.");
    }
  }

  return (
    <div className="invite">
      <button type="button" onClick={copy}>Copy invite link</button>
      {manual && <div className="invite-manual">
        <label className="field-label" htmlFor={fieldId}>Invite link</label>
        <input id={fieldId} type="text" value={url} ref={input} readOnly onFocus={event => event.currentTarget.select()} />
      </div>}
      <span className="hint" role="status">{notice}</span>
    </div>
  );
}

function ComputerDifficulty({ options, level, disabled, onChange }: {
  options: readonly BotLevel[] | undefined; level: BotLevel; disabled: boolean; onChange: (level: BotLevel) => void;
}) {
  if (options) return options.length > 1
    ? <ExperimentalBotPicker levels={options} value={level} disabled={disabled} onChange={onChange} />
    : null;
  return <>
    <label className="field-label" htmlFor="bot-level">Computer difficulty</label>
    <select id="bot-level" value={level} disabled={disabled} aria-describedby="bot-description"
      onChange={event => onChange(event.currentTarget.value as BotLevel)}>
      {Object.entries(botPersonalities).map(([value, profile]) => <option key={value} value={value}>{profile.name}</option>)}
    </select>
    <p className="hint" id="bot-description">{botPersonalities[level].description}</p>
  </>;
}

function Seats({ room, inviteLink, pending, onBot, onStart, onRefresh }: {
  room: Room; inviteLink: string; pending: RoomAction | null; onBot: (setup: BotSetup) => void;
  onStart: (undoMode?: BotUndoMode) => void; onRefresh: () => void;
}) {
  const levels = isExperimentalVariant(room.variant) ? experimentalBotLevels(room.variant) : undefined;
  const experimental = levels !== undefined;
  const [chosenLevel, setChosenLevel] = useState<BotLevel>(experimental ? "beginner" : "noob");
  const [undoMode, setUndoMode] = useState<BotUndoMode>("off");
  const botGame = room.seats.some(seat => seat.isBot);
  const addLevel = !levels || levels.includes(chosenLevel) ? chosenLevel : "beginner";
  const seatFocus = useRef<"start" | "add" | null>(null);
  const addControl = useRef<HTMLElement>(null);
  const startControl = useRef<HTMLButtonElement>(null);

  useLayoutEffect(() => {
    if (pending || !seatFocus.current) return;
    if (seatFocus.current === "start" && botGame) startControl.current?.focus();
    if (seatFocus.current === "add" && !botGame) addControl.current?.focus();
    seatFocus.current = null;
  }, [botGame, pending]);

  return (
    <section className="seats" data-experimental={experimental || undefined} aria-labelledby="players-heading">
      <div className="seats-inner">
        <div className="roster-heading">
          <h2 id="players-heading">Players</h2>
          <button className="text-button" onClick={onRefresh} type="button" aria-label="Refresh room">Refresh</button>
        </div>
        <ol aria-label="Players">
          {[1, 2].map(number => {
            const seat = room.seats.find(player => player.number === number);
            const own = number === room.yourSeat;
            const canEdit = room.yourSeat === 1 && number === 2 && !room.clockRules;
            const level = pending?.name === "bot" && pending.body.enabled ? pending.body.level : seat?.botLevel ?? "competitive";
            const fixedDifficulty = levels?.length === 1;
            const add = <button type="button" className="secondary add-computer" disabled={!!pending}
              ref={fixedDifficulty ? node => { addControl.current = node; } : undefined}
              onClick={() => {
                seatFocus.current = "start";
                onBot({ enabled: true, level: addLevel });
              }}>{pending?.name === "bot" ? "Adding…" : fixedDifficulty ? "Add Beginner computer" : "Add computer"}</button>;
            return (
              <li key={number} className={seat ? "occupied-seat" : "open-seat"}>
                <div className="seat-summary">
                  <span className="seat-number" aria-label={`Seat ${number}`}>{number}</span>
                  <span className="seat-name">{seat ? (canEdit && !experimental ? seat.displayName : seatName(seat)) : "Open seat"}</span>
                  {own && <span className="you">You</span>}
                  {canEdit && seat?.isBot && <button type="button" className="text-button seat-action" disabled={!!pending} onClick={() => {
                    seatFocus.current = "add";
                    onBot({ enabled: false });
                  }}>
                    {pending?.name === "bot" && !pending.body.enabled ? "Removing…" : "Remove computer"}
                  </button>}
                </div>
                {!seat && room.yourSeat === 1 && number === 2 && <div className="seat-settings"><InviteLink url={inviteLink} /></div>}
                {canEdit && seat?.isBot && !fixedDifficulty && <div className="seat-settings">
                  <ComputerDifficulty options={levels} level={level} disabled={!!pending} onChange={next => {
                    setChosenLevel(next);
                    onBot({ enabled: true, level: next });
                  }} />
                </div>}
                {canEdit && !seat && <div className="seat-settings">
                  {fixedDifficulty ? add : <details className="seat-computer">
                    <summary ref={node => { addControl.current = node; }}>Add a computer</summary>
                    <ComputerDifficulty options={levels} level={addLevel} disabled={!!pending} onChange={setChosenLevel} />
                    {add}
                  </details>}
                </div>}
              </li>
            );
          })}
        </ol>
        {room.yourSeat === 1 && room.seats.length === 2 && (
          <div className="roster-start">
            {botGame && <BotUndoPicker value={undoMode} disabled={!!pending} onChange={setUndoMode} />}
            <button type="button" ref={startControl} onClick={() => onStart(botGame ? undoMode : undefined)} disabled={!!pending}>{pending?.name === "start" ? "Starting…" : experimental ? `Start ${room.variant} × ${room.variant} game` : "Start game"}</button>
          </div>
        )}
      </div>
    </section>
  );
}

export function RoomPage({ id, experimentalPath, openingHandoff }: { id: string; experimentalPath: boolean; openingHandoff: string | null }) {
  const getCoachToken = useContext(CoachSession);
  const practice = useContext(AccountPracticeSession)?.getToken;
  const privateCoaching = !!getCoachToken;
  const path = practice ? practiceRoomAPI(id) : `/api/rooms/${encodeURIComponent(id)}`;
  const embedded = window.top !== window.self;
  const resumeOnly = new URLSearchParams(location.search).get("turn-alert") === "1";
  const [{ room, liveRoomUpdate, draftMotion, openingMotion }, setRoomSnapshot] = useState<{
    room: Room | null; liveRoomUpdate: boolean; draftMotion?: DraftMotion; openingMotion?: Room["openingMotion"];
  }>({ room: null, liveRoomUpdate: false });
  const waitingForClock = Boolean(room?.clockRules && !room.game);
  const hasClock = Boolean(room?.game?.clock);
  const wasWaitingForClock = useRef(false);
  useLayoutEffect(() => {
    // The Start button can sit below the fold. Show both clocks as the first turn begins.
    if (wasWaitingForClock.current && hasClock) window.scrollTo(0, 0);
    wasWaitingForClock.current = waitingForClock;
  }, [waitingForClock, hasClock]);
  const variant = isExperimentalVariant(room?.variant) ? room.variant : undefined;
  const sectionHome = practice ? "/my-games" : (room ? variant !== undefined : experimentalPath) ? "/experimental" : "/";
  const [missing, setMissing] = useState(false);
  const [readError, setReadError] = useState("");
  const [actionError, setActionError] = useState("");
  const [retryJoin, setRetryJoin] = useState(false);
  const [pending, setPending] = useState<RoomAction | null>(null);
  const [confirmClose, setConfirmClose] = useState(false);
  const [menuOpen, setMenuOpen] = useState(false);
  const [draftHints, setDraftHints] = useDraftHints();
  const [keyboardShortcuts, setKeyboardShortcuts] = useKeyboardShortcuts();
  const [tileAnimations, setTileAnimations] = useTileAnimations();
  const more = useRef<HTMLButtonElement>(null);
  const focusDraftAfterSettings = useRef(false);
  const [checkingMove, setCheckingMove] = useState(false);
  const [manualRetry, setManualRetry] = useState(false);
  const returnAfterRetry = useRef(false);
  useEffect(() => {
    if (readError || !returnAfterRetry.current) return;
    returnAfterRetry.current = false;
    if (document.activeElement !== document.body && !document.activeElement?.matches(".retry-now")) return;
    if (document.querySelector("dialog[open]")) return;
    const next = document.querySelector<HTMLElement>(".game-table :is([data-floor-only], button[data-row]:enabled)")
      ?? document.querySelector<HTMLElement>(".supply .tile-group:enabled")
      ?? document.querySelector<HTMLElement>(".game-heading h1");
    next?.focus({ preventScroll: true });
  }, [readError]);
  function closeMenu(confirmed: boolean) {
    setMenuOpen(false);
    const focusDraft = focusDraftAfterSettings.current;
    focusDraftAfterSettings.current = false;
    if (confirmed && focusDraft && keyboardShortcuts) {
      const tile = document.querySelector<HTMLElement>(".game-table button[data-source]:enabled:not([tabindex='-1'])");
      if (tile) {
        const next = document.querySelector<HTMLElement>(".game-table :is([data-floor-only], button[data-row]:enabled)") ?? tile;
        next.focus({ preventScroll: true });
        next.scrollIntoView({ block: "nearest", inline: "nearest" });
        return;
      }
    }
    more.current?.focus({ preventScroll: true });
  }
  const writing = useRef(false);
  const mounted = useRef(true);
  useLayoutEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);
  const triedInvite = useRef(false);
  const currentRead = useRef<AbortController | null>(null);
  const interruptedRead = useRef(true);
  const motionEpoch = useRef(0);
  const onEntry = useRef(openingHandoff);
  const uncertainWrite = useRef<RoomAction | null>(null);
  const [revision, setRevision] = useState(0);
  const [paused, setPaused] = useState(false);
  const refresh = () => setRevision(value => value + 1);
  const lastRename = useRef<{ displayName: string } | null>(null);
  function nameSaved(displayName: string) {
    lastRename.current = { displayName };
    currentRead.current?.abort();
    setRoomSnapshot(current => current.room ? { room: withOwnName(current.room, displayName), liveRoomUpdate: false } : current);
    refresh();
  }
  const joinFromInvite = useEffectEvent(() => { void act({ name: "join" }); });

  useEffect(() => {
    // The room's polling effect is suspended while a move is in flight.
    // Record interruptions even when waiting on that move's response.
    const controller = new AbortController();
    const { signal } = controller;
    const interrupt = () => { motionEpoch.current++; };
    document.addEventListener("visibilitychange", interrupt, { signal });
    window.addEventListener("pagehide", interrupt, { signal });
    window.addEventListener("offline", interrupt, { signal });
    window.addEventListener("online", interrupt, { signal });
    return () => controller.abort();
  }, []);

  const slug = room?.slug;
  const ownedSoloId = !practice && !embedded && room?.game && room.yourSeat === 1 && room.seats[1]?.isBot ? room.id : null;
  useEffect(() => {
    if (ownedSoloId) forgetRecoveredAttempt(ownedSoloId, variant !== undefined);
  }, [ownedSoloId, variant]);
  const activeGameSlug = !practice && room?.yourSeat && room.game && !room.game.finished ? room.slug : null;
  useEffect(() => {
    if (!activeGameSlug) return;
    function rememberVisibleGame() {
      if (activeGameSlug && roomPageVisible()) rememberGame(activeGameSlug, variant !== undefined);
    }
    rememberVisibleGame();
    document.addEventListener("visibilitychange", rememberVisibleGame);
    return () => document.removeEventListener("visibilitychange", rememberVisibleGame);
  }, [activeGameSlug, variant]);

  useEffect(() => {
    if (!slug || (privateCoaching && variant)) return;
    document.title = `${roomName(slug)} · ${variant ? `${variant} × ${variant} · ` : ""}Azul with friends`;
    const canonical = practice ? practiceRoomPath(slug) : roomPath(slug, variant);
    if (window.location.pathname !== canonical) {
      window.history.replaceState(window.history.state, "", canonical + window.location.search + window.location.hash);
    }
  }, [slug, variant, privateCoaching, practice]);

  useEffect(() => {
    if (pending || missing) return;
    let controller: AbortController | undefined;
    let timer: number | undefined;
    let deadline: number;
    function stop() {
      window.clearTimeout(timer);
      controller?.abort();
    }
    // A restored or embedded view may resume timers without delivering the
    // corresponding visibilitychange. Keep one local wake-up, with no network
    // reads or automatic seat claims while hidden.
    const idlePollMs = 7000;
    function waitWhileHidden() {
      if (roomPageVisible()) return false;
      interruptedRead.current = true;
      timer = window.setTimeout(resume, idlePollMs);
      return true;
    }
    async function read() {
      if (writing.current || waitWhileHidden()) return;
      const request = new AbortController();
      controller = currentRead.current = request;
      try {
        const uncertain = uncertainWrite.current;
        const lookup = uncertain?.name === "close" ? uncertain.roomPath : path;
        const snapshot = practice ? await requestWithSession<Room>(practice, lookup, { signal: request.signal }) :
          await requestJSON<Room>(lookup, { signal: request.signal });
        if (request.signal.aborted || waitWhileHidden()) return;
        const entry = onEntry.current;
        onEntry.current = null;
        setRoomSnapshot({ room: snapshot, liveRoomUpdate: !interruptedRead.current && !uncertain,
          openingMotion: !embedded && !resumeOnly && !uncertain && motionEpoch.current === 0 ? openingForRoom(entry, snapshot) : undefined });
        interruptedRead.current = false;
        setReadError("");
        if (uncertain) {
          const confirmed = roomReflectsAction(snapshot, uncertain);
          if (confirmed && !privateCoaching && !practice) rememberStartedRoomBot(snapshot, uncertain);
          if (uncertain.name === "join") {
            setRetryJoin(!confirmed);
            setActionError(confirmed ? "" : "Couldn’t join the room. Try again.");
          } else if (uncertain.name === "close") {
            setActionError("This room is still open. Try closing it again.");
          } else {
            setActionError(confirmed ? "" : "The room is up to date. You can try again.");
          }
          uncertainWrite.current = null;
          setCheckingMove(false);
        }
        // A coaching visit cannot claim a seat in another game.
        if ((privateCoaching || practice) && !isCoachingRoom(snapshot)) return;
        // Claim once per visit, only after a visible page has checked the guest's seat.
        if (!embedded && !resumeOnly && canJoin(snapshot) && !triedInvite.current) {
          triedInvite.current = true;
          joinFromInvite();
          return;
        }
        const finishedHumanGame = snapshot.yourSeat > 0 && snapshot.game?.finished &&
          snapshot.seats.length === 2 && snapshot.seats.every(seat => !seat.isBot);
        if (snapshot.game?.finished && (!finishedHumanGame || snapshot.humanRematch?.status === "ready")) return;
        if (snapshot.yourSeat === 0 && snapshot.seats.length === 2) return;
        if (!snapshot.game && snapshot.seats.length === 1 && !snapshot.listed && Date.now() >= deadline) {
          setPaused(true);
          return;
        }
        let delay = snapshot.seats.length === 2 && Date.now() < deadline ? 3500 : idlePollMs;
        if (snapshot.listed && !snapshot.game && Date.now() >= deadline) delay = 20000;
        if (finishedHumanGame) delay = Date.now() < deadline ? 2000 : 7000;
        else if (snapshot.game) delay = snapshot.game.turn === snapshot.yourSeat ? 12000 : 2000;
        if (snapshot.game?.clock?.deadline && !snapshot.game.finished) {
          // Ask the server for the outcome when the running clock reaches zero.
          delay = Math.min(delay, Math.max(250, runningMilliseconds(snapshot.game.clock)));
        }
        timer = window.setTimeout(read, delay);
      } catch (cause) {
        if (request.signal.aborted) return;
        onEntry.current = null;
        interruptedRead.current = true;
        if (cause instanceof APIError && (cause.status === 404 || (practice && (cause.status === 401 || cause.status === 403)))) {
          if (cause.status === 404 && uncertainWrite.current?.name === "close") {
            window.location.replace(sectionHome);
            return;
          }
          setRoomSnapshot({ room: null, liveRoomUpdate: false });
          setMissing(true);
        } else {
          setReadError("Connection interrupted. Reconnecting to the room…");
          timer = window.setTimeout(read, 5000);
        }
      } finally {
        if (!request.signal.aborted) setManualRetry(false);
      }
    }
    function interrupt() {
      interruptedRead.current = true;
    }
    function resume(event?: Event) {
      // Returning to the page or network catches the board up without replaying a draft.
      if (event && event.type !== "focus") interrupt();
      stop();
      if (waitWhileHidden()) return;
      deadline = Date.now() + 5 * 60 * 1000;
      setPaused(false);
      void read();
    }
    resume();
    document.addEventListener("visibilitychange", resume);
    document.addEventListener("prerenderingchange", resume);
    window.addEventListener("focus", resume);
    window.addEventListener("pageshow", resume);
    window.addEventListener("online", resume);
    window.addEventListener("offline", interrupt);
    return () => {
      stop();
      document.removeEventListener("visibilitychange", resume);
      document.removeEventListener("prerenderingchange", resume);
      window.removeEventListener("focus", resume);
      window.removeEventListener("pageshow", resume);
      window.removeEventListener("online", resume);
      window.removeEventListener("offline", interrupt);
    };
  }, [path, embedded, resumeOnly, pending, missing, revision, sectionHome, privateCoaching, practice]);

  async function act(action: RoomAction) {
    if (writing.current) return;
    if (action.name === "moves" && action.staged && (!(getCoachToken || practice) || !room?.game || !isCoachingRoom(room) ||
      room.game.matchId !== action.staged.matchId || room.game.revision !== action.body.revision)) return;
    const boardAction = action.name === "moves" || action.name === "undo" || action.name === "rematch";
    if ((boardAction || action.name === "rematch-offer") && (readError || uncertainWrite.current)) return;
    const renameAtStart = lastRename.current;
    const epochAtStart = motionEpoch.current;
    writing.current = true;
    currentRead.current?.abort();
    setPending(action);
    setActionError("");
    if (action.name === "join") setRetryJoin(false);
    if (action.name === "close") {
      uncertainWrite.current = null;
      setReadError("");
    }
    try {
      if (action.name === "close") {
        const closePath = `${action.roomPath}/close`;
        const result = practice && room?.game ? await requestWithSession<{ closed: boolean }>(practice, closePath, {
          method: "POST", headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ matchId: room.game.matchId, revision: room.game.revision }),
        }) : await postJSON<{ closed: boolean }>(closePath);
        if (practice && !mounted.current) return;
        if (result.closed !== true) throw new Error("Checking whether the room closed…");
        window.location.replace(sectionHome);
        return;
      }
      if (action.name === "join" || action.name === "rematch" || (action.name === "rematch-offer" &&
        (action.body.response === "offer" || action.body.response === "accept"))) await prepareHistoryBrowser();
      let updated: Room;
      if (action.name === "moves" && action.staged) {
        const { revision, ...move } = action.body;
        updated = await requestWithSession<Room>(practice ?? getCoachToken, stagePath(room!.id, !!practice) + "/keep", postStage({ ...action.staged, revision, move }));
      } else if (practice) {
        if (!room?.game || (action.name !== "moves" && action.name !== "undo")) return;
        updated = await requestWithSession<Room>(practice, `${path}/${action.name}`, {
          method: "POST", headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ ...action.body, matchId: room.game.matchId }),
        });
      } else {
        updated = await postJSON<Room>(`${path}/${action.name}`, action.body ?? {});
      }
      if (!practice && !privateCoaching) rememberStartedRoomBot(updated, action);
      // A concurrent room action may have taken its snapshot before the rename.
      const renamed = lastRename.current;
      setRoomSnapshot({
        room: renamed && renamed !== renameAtStart ? withOwnName(updated, renamed.displayName) : updated,
        liveRoomUpdate: false,
        draftMotion: action.name === "moves" && epochAtStart === motionEpoch.current && roomPageVisible() &&
          updated.draftMotion?.fromRevision === action.body.revision ? updated.draftMotion : undefined,
        openingMotion: (action.name === "start" || action.name === "rematch") &&
          epochAtStart === motionEpoch.current && roomPageVisible() ? updated.openingMotion : undefined,
      });
      setReadError("");
    } catch (cause) {
      if (practice && cause instanceof APIError && (cause.status === 401 || cause.status === 403 || cause.status === 404)) {
        setRoomSnapshot({ room: null, liveRoomUpdate: false });
        setMissing(true);
        return;
      }
      if (action.name === "join" && cause instanceof APIError && cause.status === 409) {
        // Another visitor took the last seat. The refresh below shows the full room.
        return;
      }
      if (!(cause instanceof APIError) || cause.status >= 500 || (action.name === "close" && cause.status === 404)) {
        uncertainWrite.current = action;
        setCheckingMove(boardAction);
        setActionError(action.name === "close" ? "Checking whether the room closed…" : "Checking the latest room state…");
      } else {
        setActionError(cause instanceof Error ? cause.message : "Couldn’t update this room. Try again.");
        if (action.name === "join") setRetryJoin(true);
      }
    } finally {
      writing.current = false;
      setPending(null);
      refresh();
    }
  }

  const full = room?.seats.length === 2;
  const seated = Boolean(room?.yourSeat);
  const host = room?.yourSeat === 1;
  const bot = room?.seats.find(seat => seat.isBot);
  const undoMode = host && bot ? room?.game?.undoMode : undefined;
  const closeRoomPath = host && bot && room?.game ? (practice ? practiceRoomAPI(room.id) : `/api/rooms/${encodeURIComponent(room.id)}`) : null;
  const finishedBotGame = host && bot && room?.game?.finished ? room.game : null;
  const finishedHumanGame = seated && full && !bot && room?.game?.finished;
  const roomLink = room ? inviteURL(room.slug, variant) : "";
  const title = missing ? "Room not found" : room ? roomName(room.slug) : "Room for two";
  let status = "";
  if (host && !full) status = "Waiting for a second player.";
  else if (host && bot) status = `${bot.displayName} is ready to play.`;
  else if (seated && !host) status = "Waiting for the host to start.";
  else if (!seated && full) status = "Both seats are taken.";
  else if (!seated && !embedded && !retryJoin) status = "Joining room…";

  if (practice && (missing || (room && !isCoachingRoom(room)))) return <main className="room-page">
    <h1>Practice game</h1><p>This practice game is unavailable for this account and browser.</p>
    <a href="/my-games">Back to My Games</a>
  </main>;

  if (practice && !room) return <main className="room-page"><h1>Practice game</h1>
    {readError ? <><p role="alert">{readError}</p><button type="button" className="secondary" onClick={refresh}>Retry</button></> :
      <p role="status">Opening practice game…</p>}<p><a href="/my-games">Back to My Games</a></p>
  </main>;

  if (privateCoaching && ((room && !isCoachingRoom(room)) || missing)) return <main className="room-page">
    <h1>Private coaching</h1><p>{missing ? "Room not found." : "Coaching is available in your own unlisted Classic solo games against Beginner."}</p>
    <a href={roomPath(room?.slug ?? id, variant)}>Play without coaching</a>
  </main>;

  if (resumeOnly && room && !seated) return <main className="room-page">
    <h1>This app has no seat in this room</h1>
    <p>Open the game in the browser or Home Screen app where you joined.</p>
    <a href={sectionHome}>Back to lobby</a>
  </main>;

  return (
    <main className={room?.game ? "room-page playing" : "room-page"}>
      <TilePatterns />
      <header className="room-header" data-waiting-size={room?.game ? undefined : variant} data-keep-draft>
        <a href={sectionHome} aria-label={practice ? "Back to My Games" : sectionHome === "/experimental" ? "Experimental boards home" : "Azul with friends home"}><Ceramic color="blue" />Azul <em>with friends</em></a>
        <ThemeToggle />
        {room?.game && <button type="button" ref={more} id="table-more" className="secondary table-more" aria-haspopup="dialog"
          aria-expanded={menuOpen} aria-controls={menuOpen ? "table-actions" : undefined}
          onClick={() => setMenuOpen(true)}><TableIcon name="more" />More</button>}
      </header>
      {menuOpen && room?.game && <TableActions trigger={more} busy={!!pending || checkingMove} hints={draftHints} onHints={setDraftHints} onDone={closeMenu}
        help={<PlayGuide variant={room.variant} />} settings={<div className="match-settings">
          <p className="settings-room-title">{title}</p>
          {practice && <p><a href="/my-games">Back to My Games</a></p>}
          {privateCoaching && <p><a href={roomPath(room.slug)}>Play without coaching</a> · <a href="/labs">Back to Labs</a></p>}
          {variant && <p className="room-variant">Experimental · {variant} × {variant}</p>}
          {room.clockRules && <ClockSummary rules={room.clockRules} />}
          {undoMode && undoMode !== "off" && <p className="hint">Undo · {botUndoModes[undoMode]}</p>}
          <TableSwitch id="tile-animations-detail" label="Tile animations" description="Animate drafts during live play."
            enabled={tileAnimations} onChange={setTileAnimations} />
          <TableSwitch id="keyboard-shortcuts-detail" label="Keyboard shortcuts"
            description="Pick and place tiles with the keyboard."
            enabled={keyboardShortcuts} onChange={enabled => {
              focusDraftAfterSettings.current = enabled;
              setKeyboardShortcuts(enabled);
            }} />
          <details className="keyboard-guide">
            <summary>Keyboard shortcut guide</summary>
            <p><KeyboardShortcutGuide size={room.game.variant ?? 5} /></p>
          </details>
          {!bot && <InviteLink url={roomLink} />}
          {seated && !bot && !room.game.finished && <TurnAlerts roomID={room.id} />}
          {!practice && <GuestPanel onSaved={nameSaved} />}
        </div>} onLeave={closeRoomPath ? () => {
          focusDraftAfterSettings.current = false;
          setMenuOpen(false);
          setActionError("");
          setConfirmClose(true);
        } : undefined} />}
      {confirmClose && closeRoomPath && <CloseRoomDialog practice={!!practice} busy={pending?.name === "close"} error={readError || actionError}
        onConfirm={() => void act({ name: "close", roomPath: closeRoomPath })} onCancel={() => { setConfirmClose(false); setActionError(""); setMenuOpen(true); }} />}
      {actionError && !confirmClose && <p className="game-error" role="alert">{actionError}</p>}
      {readError && !confirmClose && !missing && (room?.game ? <aside data-keep-draft className="update-notice">
        <TableIcon name="interruption" /><div role="alert"><strong>Updates interrupted</strong><p>{room.game.finished ? "Retrying automatically." : "Moves paused. Retrying automatically."}</p></div>
        <button type="button" className="secondary retry-now" disabled={manualRetry} onClick={() => {
          returnAfterRetry.current = true;
          setManualRetry(true);
          refresh();
        }}>{manualRetry ? "Retrying…" : "Retry now"}</button>
      </aside> : <div className="read-error"><p role="alert">{readError}</p><button className="secondary" type="button" onClick={refresh}>Refresh room</button></div>)}
      {room?.game ? <>
        <GameTable key={room.id} room={room} game={room.game} busy={!!pending} savingMove={pending?.name === "moves"} networkPaused={!!readError || checkingMove}
          draftHints={draftHints} keyboardShortcuts={keyboardShortcuts} tileAnimations={tileAnimations} liveRoomUpdate={liveRoomUpdate}
          draftMotion={draftMotion} openingMotion={openingMotion}
          onRefresh={refresh} onMove={(move, staged) => void act({ name: "moves", body: move, staged })}
          onUndo={undoMode && undoMode !== "off" ? revision => void act({ name: "undo", body: { revision } }) : undefined}
          rematch={finishedBotGame && !practice ? {
            pending: pending?.name === "rematch",
            onStart: () => void act({ name: "rematch", body: { revision: finishedBotGame.revision } }),
          } : undefined}
          humanRematch={finishedHumanGame ? {
            dialogBlocked: menuOpen,
            error: actionError || readError,
            onRespond: (response, attempt) => void act({ name: "rematch-offer", body: { attempt, response } }),
          } : undefined} />
      </> : <div className="room-layout">
        <div className="room-content">
          {variant && <p className="room-variant">Experimental · {variant} × {variant}</p>}
          <h1>{title}</h1>
          {missing && <p className="intro">Check the invitation link or <a href={sectionHome}>create a new room</a>.</p>}
          {!missing && !room && !readError && <p role="status">Opening room…</p>}
          {room && <>
            {status && <p className="intro" role="status">{status}</p>}
            {room.clockRules && <ClockSummary rules={room.clockRules} />}
            {seated ? <>
              {full && !bot && <InviteLink url={roomLink} />}
              {host && !full && !variant && !room.clockRules && <div className="listing-control">
                <label><input type="checkbox" checked={pending?.name === "listing" ? pending.body.listed : room.listed} disabled={!!pending}
                  onChange={event => void act({ name: "listing", body: { listed: event.target.checked } })} />List in public lobby</label>
                <p className="hint">Offer your open seat for one hour.</p>
              </div>}
              {!practice && <GuestPanel onSaved={nameSaved} />}
            </> : full ? <a href={sectionHome}>Create your own room</a> :
              embedded ? <a href={roomPath(room.slug, variant)} target="_blank" rel="noopener noreferrer">Open room</a> : retryJoin &&
              <button type="button" onClick={() => void act({ name: "join" })} disabled={!!pending}>Retry joining</button>}
          </>}
          {paused && !readError && <p className="hint">Automatic updates paused. Refresh to see the latest players.</p>}
        </div>
        {room && <Seats room={room} inviteLink={roomLink} pending={pending} onBot={body => void act({ name: "bot", body })}
          onStart={mode => void act({ name: "start", body: mode ? { undoMode: mode } : undefined })} onRefresh={refresh} />}
      </div>}
    </main>
  );
}
