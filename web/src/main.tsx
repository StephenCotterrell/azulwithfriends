import { useEffect, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import { BotUndoPicker } from "./BotUndoPicker";
import { Ceramic, TilePatterns } from "./Ceramic";
import { ExperimentalBotPicker } from "./ExperimentalBotPicker";
import { ClockSetup, clockRulesFromForm } from "./ChessClock";
import { EntrySheet, type EntryChoice } from "./EntrySheet";
import { GuestPanel } from "./GuestPanel";
import { PlayerMenu } from "./PlayerMenu";
import { HomeScreenApp } from "./HomeScreenApp";
import { Lobby, type ResumeGame } from "./Lobby";
import { MyGameResultsPage, MyGamesPage, MyGamesReplayPage } from "./MyGames";
import { RecentGamesMenu } from "./RecentGamesMenu";
import { Tutorial } from "./Tutorial";
import { RoomPage } from "./RoomPage";
import { TableIcon } from "./TableActions";
import { findSoloAttempt, newSoloId, savedAttempts, storeAttempts, type SoloAttempt } from "./soloAttempt";
import { enterSoloRoom, takeOpeningHandoff } from "./soloOpening";
import { ThemeToggle } from "./ThemeToggle";
import { APIError, botPersonalities, colorsForVariant, experimentalBotLevels, experimentalVariants, postJSON, prepareHistoryBrowser, requestJSON, roomName, roomPath, type BotLevel, type BotUndoMode, type ClockRules, type Color, type ExperimentalVariant, type Room } from "./api";
import "./styles.css";
import "./entry.css";

const entryTiles: Color[] = ["blue", "yellow", "white", "red", "yellow", "black"];
const paletteNotes: Record<ExperimentalVariant, string> = {
  4: "The four-color board leaves out the white tiles from Classic.",
  6: "Green joins the five Classic colors.",
  7: "Green and purple join the five Classic colors.",
};

function retryLabel(attempt: SoloAttempt) {
  if (attempt.variant === 4) return "Retry 4 × 4 computer game";
  return `Retry ${attempt.variant} × ${attempt.variant} against ${botPersonalities[attempt.level].name}`;
}

function Welcome({ experimental }: { experimental: boolean }) {
  const [sheet, setSheet] = useState<EntryChoice | null>(null);
  const [entering, setEntering] = useState<string | null>(null);
  const [savingName, setSavingName] = useState(false);
  const [createError, setCreateError] = useState("");
  const [soloError, setSoloError] = useState("");
  const roomWrite = useRef(false);
  const [soloAttempts, setSoloAttempts] = useState(() => savedAttempts(experimental));
  const latestAttempt = soloAttempts.at(-1);
  const [selectedVariant, setSelectedVariant] = useState<ExperimentalVariant>(latestAttempt?.variant ?? 4);
  const [selectedLevel, setSelectedLevel] = useState<BotLevel>(latestAttempt?.level ?? "beginner");
  const [selectedUndoMode, setSelectedUndoMode] = useState<BotUndoMode>("off");
  const variant = experimental ? selectedVariant : undefined;
  const levels = variant && experimentalBotLevels(variant);
  const level = levels?.includes(selectedLevel) ? selectedLevel : "beginner";
  const soloAttempt = findSoloAttempt(soloAttempts, variant, level);
  const undoMode = soloAttempt?.undoMode ?? selectedUndoMode;
  const attemptStored = useRef(true);
  const [joinError, setJoinError] = useState("");
  const [refreshKey, setRefreshKey] = useState(0);
  const [resumeGame, setResumeGame] = useState<ResumeGame | null>(null);
  const busy = entering !== null || savingName;

  useEffect(() => {
    function onShow(event: PageTransitionEvent) {
      if (event.persisted) {
        roomWrite.current = false;
        setEntering(null);
        setSheet(null);
        if (attemptStored.current) setSoloAttempts(previous => savedAttempts(experimental, previous));
      }
    }
    window.addEventListener("pageshow", onShow);
    return () => window.removeEventListener("pageshow", onShow);
  }, [experimental]);

  function beginEntry(target: string) {
    if (busy || roomWrite.current) return false;
    roomWrite.current = true;
    setCreateError("");
    setSoloError("");
    setEntering(target);
    return true;
  }

  function finishEntry() {
    roomWrite.current = false;
    setEntering(null);
  }

  function rememberAttempts(attempts: SoloAttempt[]) {
    setSoloAttempts(attempts);
    attemptStored.current = storeAttempts(attempts, experimental);
  }

  async function playComputer(level: BotLevel, undoMode: BotUndoMode, boardSize = variant) {
    if (!beginEntry(boardSize ? `solo-${boardSize}-${level}` : "solo")) return;
    const pending = findSoloAttempt(soloAttempts, boardSize, level);
    const otherAttempts = soloAttempts.filter(attempt => attempt !== pending);
    let submitted = false;
    try {
      // Establish the host cookie before the request that commits the board.
      await postJSON("/api/session/guest");
      await prepareHistoryBrowser();
      const attempt = pending ?? { id: newSoloId(), level, variant: boardSize, undoMode };
      rememberAttempts([...otherAttempts, attempt]);
      submitted = true;
      const room = await postJSON<Room>("/api/solo-games", attempt);
      rememberAttempts(otherAttempts);
      enterSoloRoom(room);
    } catch (cause) {
      // A lost reply or temporary failure can follow a committed game.
      if (submitted && cause instanceof APIError && (cause.status === 400 || cause.status === 409)) rememberAttempts(otherAttempts);
      setSoloError(cause instanceof Error ? cause.message : "Couldn’t start the game. Try again.");
      finishEntry();
    }
  }

  async function createRoom(listed: boolean, clockRules?: ClockRules) {
    if (!beginEntry(listed ? "public" : "create")) return;
    const reportError = listed ? setJoinError : setCreateError;
    reportError("");
    try {
      await prepareHistoryBrowser();
      const room = await postJSON<Room>("/api/rooms", { listed, variant, clockRules });
      window.location.assign(roomPath(room.slug, room.variant));
    } catch (cause) {
      reportError(cause instanceof Error ? cause.message : "Couldn’t create the room. Try again.");
      finishEntry();
    }
  }

  async function joinRoom(slug: string) {
    if (!beginEntry(slug)) return;
    setJoinError("");
    const path = `/api/rooms/${encodeURIComponent(slug)}`;
    try {
      await prepareHistoryBrowser();
      await postJSON<Room>(`${path}/join`, { fromLobby: true });
      window.location.assign(roomPath(slug));
    } catch (cause) {
      if (!(cause instanceof APIError) || cause.status >= 500) {
        // If the reply was lost after joining, recover the seat without posting twice.
        const latest = await requestJSON<Room>(path).catch(() => null);
        if (latest?.yourSeat) {
          window.location.assign(roomPath(slug));
          return;
        }
      }
      setJoinError(cause instanceof Error ? cause.message : "Couldn’t join the room. Try again.");
      setRefreshKey(value => value + 1);
      finishEntry();
    }
  }

  const inviteButton = (
    <button type={experimental ? "submit" : "button"}
      className="entry-create" aria-haspopup={experimental ? undefined : "dialog"} disabled={busy}
      onClick={experimental ? undefined : event => {
        setCreateError("");
        setSheet({ mode: "create", trigger: event.currentTarget });
      }}>
      <span className="entry-create-title">{entering === "create" ? "Creating game…" : "Invite a friend"}</span>
      <span className="entry-create-copy">{variant ? `Create a private ${variant} × ${variant} game.` : "Create a game to share by link."}</span>
      <span className="entry-mosaic" aria-hidden="true">
        {(variant ? colorsForVariant(variant) : entryTiles).map((color, i) => <Ceramic color={color} key={i} />)}
      </span>
    </button>
  );
  const computerButton = (
    <button type="button" className="entry-option-card entry-solo" aria-haspopup={experimental ? undefined : "dialog"} disabled={busy}
      onClick={event => {
        if (experimental) {
          void playComputer(level, undoMode);
          return;
        }
        if (!soloAttempt) setSoloError("");
        setSheet({ mode: "solo", trigger: event.currentTarget });
      }}>
      <span className="entry-bot-mark" aria-hidden="true">
        <svg width="23" height="23" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinejoin="round" strokeLinecap="round">
          <path d="M12 3v3m-7 3a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2zM3 12v3m18-3v3M9 12h.01M15 12h.01M10 16h4" />
        </svg>
      </span>
      <span className="entry-choice-text"><strong>{variant && entering === `solo-${variant}-${level}` ? "Starting game…" : variant && soloAttempt ? retryLabel(soloAttempt) : "Play the computer"}</strong>
        <small>{variant ? `Against ${botPersonalities[level].name} on a ${variant} × ${variant} board.` : "Choose a difficulty."}</small></span>
      <TableIcon name="forward" />
    </button>
  );

  return (
    <main className={experimental ? "entry-home experimental-home" : "entry-home"}>
      <TilePatterns />
      <header>
        <div className="masthead">
          {experimental ? <a href="/" className="classic-home-link"><Ceramic color="blue" />Classic Azul</a> : <PlayerMenu disabled={entering !== null} onSaving={setSavingName} onSaved={() => setRefreshKey(value => value + 1)} />}
          <span className="masthead-rule" />
          {experimental ? <a className="entry-my-games" href={busy ? undefined : "/my-games"} aria-disabled={busy || undefined}>
            <TableIcon name="history" />My Games
          </a> : <RecentGamesMenu disabled={busy} />}
          {experimental && <ThemeToggle />}
        </div>
        <h1>{experimental ? <>Experimental <em>boards</em></> : <>Azul <em>with friends</em></>}</h1>
      </header>
      <section className="entry-choices" aria-label="Play options">
        {resumeGame && <a className="entry-resume" href={busy ? undefined : roomPath(resumeGame.slug, resumeGame.variant)} aria-disabled={busy || undefined}>
          <TableIcon name="history" />
          <span className="entry-choice-text"><strong>Resume {resumeGame.variant && `${resumeGame.variant} × ${resumeGame.variant} `}game</strong><small>{roomName(resumeGame.slug)}</small></span>
          <TableIcon name="forward" />
        </a>}
        {variant && <fieldset className="board-size-picker" disabled={busy}>
          <legend>Board size</legend>
          <div className="board-size-options">{experimentalVariants.map(size => <label key={size}>
            <input type="radio" name="board-size" value={size} checked={size === variant} onChange={() => { setSoloError(""); setSelectedVariant(size); }} />
            <span>{size} × {size}</span>
          </label>)}</div>
          <p>{variant} colors · {variant} factories · {variant} pattern lines</p>
        </fieldset>}
        {experimental ? <form className="experimental-setup" aria-label="Friend game setup" onSubmit={event => {
          event.preventDefault();
          void createRoom(false, clockRulesFromForm(event.currentTarget));
        }}>
          <ClockSetup disabled={busy} />
          {inviteButton}
          {createError && <p role="alert" className="error">{createError}</p>}
        </form> : inviteButton}
        {experimental ? <section className="experimental-setup" aria-label="Computer game setup">
          {levels && levels.length > 1 && <ExperimentalBotPicker levels={levels} value={level} disabled={busy}
            onChange={next => { setSoloError(""); setSelectedLevel(next); }} />}
          <BotUndoPicker value={undoMode} disabled={busy || !!soloAttempt}
            onChange={next => { setSoloError(""); setSelectedUndoMode(next); }} />
          {computerButton}
          {soloError && <p role="alert" className="error">{soloError}</p>}
          {soloAttempts.filter(attempt => attempt !== soloAttempt).map(attempt => <button key={attempt.id} type="button" className="secondary retry-solo" disabled={busy}
            onClick={() => void playComputer(attempt.level, attempt.undoMode, attempt.variant)}>{retryLabel(attempt)}</button>)}
        </section> : computerButton}
        {!experimental && <a className="entry-option-card entry-learn" href={busy ? undefined : "/learn"} aria-disabled={busy || undefined}>
          <span className="entry-bot-mark"><TableIcon name="help" /></span>
          <span className="entry-choice-text"><strong>Learn to play</strong><small>Try a guided Classic round.</small></span>
          <TableIcon name="forward" />
        </a>}
      </section>
      {variant && <details className="board-size-rules"><summary>Board rules</summary>
        <p>{paletteNotes[variant]} The bag starts with 20 tiles of each color. Each factory holds four tiles. Completing a wall row triggers final scoring at the end of that round.</p>
      </details>}
      <div className="entry-community">
        <Lobby experimental={experimental} entering={entering} disabled={busy} joinError={joinError} refreshKey={refreshKey}
          onJoin={joinRoom} onOpenPublic={() => createRoom(true)} onResumeGame={setResumeGame} />
        {experimental && <GuestPanel disabled={entering !== null} onSaving={setSavingName} onSaved={() => setRefreshKey(value => value + 1)} />}
        {!experimental && <nav className="experimental-entry" aria-label="Other ways to play"><a href="/experimental">Experimental boards</a></nav>}
        <HomeScreenApp disabled={busy} />
      </div>
      {sheet && <EntrySheet choice={sheet} busy={busy} error={sheet.mode === "solo" ? soloError : createError}
        pendingAttempt={soloAttempt} onClose={() => setSheet(null)} onCreate={clockRules => createRoom(false, clockRules)} onSolo={playComputer} />}
    </main>
  );
}

const route = /^\/(?:r|room|experimental\/room)\/([^/]+)\/?$/.exec(window.location.pathname);
const experimental = /^\/experimental(?:\/|$)/.test(window.location.pathname);
const learning = /^\/learn\/?$/.test(window.location.pathname);
const myGames = /^\/my-games\/?$/.test(window.location.pathname);
const replay = /^\/my-games\/([^/]+)\/replay\/?$/.exec(window.location.pathname);
const accountReplay = /^\/my-games\/account\/([^/]+)\/replay\/?$/.exec(window.location.pathname);
const savedResults = /^\/my-games\/(account\/)?([^/]+)\/results\/?$/.exec(window.location.pathname);
const labs = /^\/labs\/?$/.test(window.location.pathname);
const coachRoom = route && window.location.pathname.startsWith("/room/") && new URLSearchParams(location.search).get("coach") === "1" ? route[1] : undefined;
const openingHandoff = coachRoom ? null : takeOpeningHandoff();
const root = createRoot(document.getElementById("root")!);
if (route) document.title = "Room · Azul with friends";
else if (experimental) document.title = "Experimental boards · Azul with friends";
else if (learning) document.title = "Learn to play · Azul with friends";
else if (myGames) document.title = "My Games · Azul with friends";
else if (savedResults) document.title = "Final scores · Azul with friends";
else if (replay || accountReplay) document.title = "Match replay · Azul with friends";
if (labs || coachRoom) {
  const title = coachRoom ? "Private coaching" : "Labs";
  const exit = coachRoom ? <a href={roomPath(coachRoom)}>Play without coaching</a> : <a href="/">Back to game</a>;
  document.title = `${title} · Azul with friends`;
  root.render(<main className="room-page"><p role="status">Opening Labs…</p>{exit}</main>);
  void import("./Labs").then(({ Labs }) => root.render(<Labs roomId={coachRoom} />)).catch(() => {
    root.render(<main className="room-page"><h1>{title}</h1><p role="alert">Labs could not be loaded.</p>
      <a href={coachRoom ? roomPath(coachRoom) + "?coach=1" : "/labs"}>Retry</a> · {exit}</main>);
  });
} else {
  root.render(route ? <RoomPage id={route[1]} experimentalPath={experimental} openingHandoff={openingHandoff} /> :
    learning ? <Tutorial /> : myGames ? <MyGamesPage /> :
    savedResults ? <MyGameResultsPage matchId={savedResults[2]} account={Boolean(savedResults[1])} /> : replay ? <MyGamesReplayPage matchId={replay[1]} /> :
    accountReplay ? <MyGamesReplayPage matchId={accountReplay[1]} account /> : <Welcome experimental={experimental} />);
}
