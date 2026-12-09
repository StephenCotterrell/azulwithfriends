import { useEffect, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import { BotPlayCard } from "./BotPlayCard";
import { readBotPreference } from "./botPreference";
import { BotUndoPicker } from "./BotUndoPicker";
import { Ceramic, TilePatterns } from "./Ceramic";
import { ExperimentalBotPicker } from "./ExperimentalBotPicker";
import { ClockSetup, clockRulesFromForm } from "./ChessClock";
import { EntrySheet } from "./EntrySheet";
import { GuestPanel } from "./GuestPanel";
import { PlayerMenu } from "./PlayerMenu";
import { HomeScreenApp } from "./HomeScreenApp";
import { Lobby, type ResumeGame } from "./Lobby";
import { AccountPractice } from "./AccountPractice";
import { MyGameResultsPage, MyGamesPage, MyGamesReplayPage } from "./MyGames";
import { RecentGamesMenu } from "./RecentGamesMenu";
import { Tutorial } from "./Tutorial";
import { RoomPage } from "./RoomPage";
import { TableIcon } from "./TableActions";
import { findSoloAttempt, newSoloId, savedAttempts, storeAttempts, type SoloAttempt } from "./soloAttempt";
import { enterSoloRoom, takeOpeningHandoff } from "./soloOpening";
import { ThemeToggle } from "./ThemeToggle";
import { APIError, botPersonalities, colorsForVariant, experimentalBotLevels, experimentalVariants, postJSON, prepareHistoryBrowser, requestJSON, roomName, roomPath, type BotLevel, type BotUndoMode, type ClockRules, type ExperimentalVariant, type Room, type Variant } from "./api";
import "./styles.css";
import "./entry.css";
import "./bot-lobby.css";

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
  const [inviteTrigger, setInviteTrigger] = useState<HTMLButtonElement | null>(null);
  const [entering, setEntering] = useState<string | null>(null);
  const [savingName, setSavingName] = useState(false);
  const [createError, setCreateError] = useState("");
  const [soloError, setSoloError] = useState("");
  const roomWrite = useRef(false);
  const soloRequest = useRef<symbol | null>(null);
  const [soloAttempts, setSoloAttempts] = useState(() => savedAttempts(experimental));
  const [selectedVariant, setSelectedVariant] = useState<ExperimentalVariant>(() => soloAttempts.at(-1)?.variant ?? 4);
  const [selectedLevels, setSelectedLevels] = useState<Partial<Record<Variant, BotLevel>>>(() => {
    const latest = soloAttempts.at(-1);
    return latest?.variant ? { [latest.variant]: latest.level } : {};
  });
  const [selectedUndoMode, setSelectedUndoMode] = useState<BotUndoMode>("off");
  const variant = experimental ? selectedVariant : undefined;
  const boardSize = variant ?? 5;
  const levels = variant && experimentalBotLevels(variant);
  const selectedLevel = selectedLevels[boardSize] ?? readBotPreference(boardSize);
  const level = !levels || levels.includes(selectedLevel) ? selectedLevel : "beginner";
  const soloAttempt = findSoloAttempt(soloAttempts, variant, level);
  const undoMode = (experimental ? soloAttempt?.undoMode : undefined) ?? selectedUndoMode;
  const attemptStored = useRef(true);
  const [joinError, setJoinError] = useState("");
  const [refreshKey, setRefreshKey] = useState(0);
  const [resumeGame, setResumeGame] = useState<ResumeGame | null>(null);
  const busy = entering !== null || savingName;

  useEffect(() => {
    function onShow(event: PageTransitionEvent) {
      if (event.persisted) {
        roomWrite.current = false;
        soloRequest.current = null;
        setEntering(null);
        setInviteTrigger(null);
        setSelectedLevels({});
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

  function chooseLevel(next: BotLevel) {
    setSoloError("");
    setSelectedLevels(previous => ({ ...previous, [boardSize]: next }));
  }

  async function playComputer(settings: Omit<SoloAttempt, "id"> & { id?: string }) {
    const { variant: size, level: difficulty, id } = settings;
    if (!beginEntry(id ? `retry-${id}` : size ? `solo-${size}-${difficulty}` : "solo")) return;
    const request = Symbol();
    soloRequest.current = request;
    const priorAttempts = soloAttempts.filter(attempt => attempt.id !== id);
    const otherAttempts = experimental ? priorAttempts : [];
    let submitted = false;
    try {
      // Establish the host cookie before the request that commits the board.
      await postJSON("/api/session/guest");
      if (soloRequest.current !== request) return;
      await prepareHistoryBrowser();
      if (soloRequest.current !== request) return;
      const attempt = { ...settings, id: id ?? newSoloId() };
      rememberAttempts([...otherAttempts, attempt]);
      submitted = true;
      const room = await postJSON<Room>("/api/solo-games", attempt);
      if (soloRequest.current !== request) return;
      rememberAttempts(otherAttempts);
      enterSoloRoom(room);
    } catch (cause) {
      if (soloRequest.current !== request) return;
      // A lost reply or temporary failure can follow a committed game.
      if (submitted && cause instanceof APIError && (cause.status === 400 || cause.status === 409)) rememberAttempts(priorAttempts);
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

  const startingExperiment = variant && (entering === `solo-${variant}-${level}` || soloAttempt && entering === `retry-${soloAttempt.id}`);

  return (
    <main className={experimental ? "entry-home experimental-home" : "entry-home bot-first-home"}>
      <TilePatterns />
      <header>
        <div className="masthead">
          {experimental ? <a href="/" className="classic-home-link"><Ceramic color="blue" />Classic Azul</a> : <PlayerMenu disabled={entering !== null} appDisabled={busy} onSaving={setSavingName} onSaved={() => setRefreshKey(value => value + 1)} />}
          <span className="masthead-rule" />
          {experimental ? <a className="entry-my-games" href={busy ? undefined : "/my-games"} aria-disabled={busy || undefined}>
            <TableIcon name="history" />My Games
          </a> : <RecentGamesMenu disabled={busy} />}
          {experimental && <ThemeToggle />}
        </div>
        <h1>{experimental ? <>Experimental <em>boards</em></> : <>Azul <em>with friends</em></>}</h1>
      </header>
      <section className="entry-choices" aria-label="Play options">
        {experimental && resumeGame && <a className="entry-resume" href={busy ? undefined : roomPath(resumeGame.slug, resumeGame.variant)} aria-disabled={busy || undefined}>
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
        {variant && <form className="experimental-setup" aria-label="Friend game setup" onSubmit={event => {
          event.preventDefault();
          void createRoom(false, clockRulesFromForm(event.currentTarget));
        }}>
          <ClockSetup disabled={busy} />
          <button type="submit" className="entry-create" disabled={busy}>
            <span className="entry-create-title">{entering === "create" ? "Creating game…" : "Invite a friend"}</span>
            <span className="entry-create-copy">Create a private {variant} × {variant} game.</span>
            <span className="entry-mosaic" aria-hidden="true">
              {colorsForVariant(variant).map(color => <Ceramic color={color} key={color} />)}
            </span>
          </button>
          {createError && <p role="alert" className="error">{createError}</p>}
        </form>}
        {variant ? <section className="experimental-setup" aria-label="Computer game setup">
          {levels && levels.length > 1 && <ExperimentalBotPicker levels={levels} value={level} disabled={busy} onChange={chooseLevel} />}
          <BotUndoPicker value={undoMode} disabled={busy || !!soloAttempt}
            onChange={next => { setSoloError(""); setSelectedUndoMode(next); }} />
          <button type="button" className="entry-option-card entry-solo" disabled={busy}
            onClick={() => void playComputer(soloAttempt ?? { level, undoMode, variant })}>
            <span className="entry-bot-mark" aria-hidden="true">
              <svg width="23" height="23" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinejoin="round" strokeLinecap="round">
                <path d="M12 3v3m-7 3a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2zM3 12v3m18-3v3M9 12h.01M15 12h.01M10 16h4" />
              </svg>
            </span>
            <span className="entry-choice-text">
              <strong>{startingExperiment ? "Starting game…" : soloAttempt ? retryLabel(soloAttempt) : "Play the computer"}</strong>
              <small>Against {botPersonalities[level].name} on a {variant} × {variant} board.</small>
            </span>
            <TableIcon name="forward" />
          </button>
          {soloError && <p role="alert" className="error">{soloError}</p>}
          {soloAttempts.filter(attempt => attempt !== soloAttempt).map(attempt => <button key={attempt.id} type="button" className="secondary retry-solo" disabled={busy}
            onClick={() => void playComputer(attempt)}>{retryLabel(attempt)}</button>)}
        </section> : <>
          <BotPlayCard level={level} undoMode={undoMode} disabled={busy} starting={entering === "solo"} error={soloError}
            retry={soloAttempt && {
              label: entering === `retry-${soloAttempt.id}` ? "Retrying…" : `Retry against ${botPersonalities[soloAttempt.level].name}`,
              onClick: () => void playComputer(soloAttempt),
            }} onLevelChange={chooseLevel} onUndoChange={setSelectedUndoMode}
            onStart={() => void playComputer({ level, undoMode })} />
          <button type="button" className="entry-option-card entry-friend" aria-haspopup="dialog" disabled={busy} onClick={event => {
            setCreateError("");
            setInviteTrigger(event.currentTarget);
          }}>
            <span className="entry-choice-text">
              <strong>{entering === "create" ? "Creating game…" : "Invite a friend"}</strong>
              <small>Create a private game</small>
            </span>
            <TableIcon name="forward" />
          </button>
        </>}
      </section>
      {variant && <details className="board-size-rules"><summary>Board rules</summary>
        <p>{paletteNotes[variant]} The bag starts with 20 tiles of each color. Each factory holds four tiles. Completing a wall row triggers final scoring at the end of that round.</p>
      </details>}
      <div className="entry-community">
        {!experimental && <nav className="entry-links" aria-label="Other ways to play">
          <a href={busy ? undefined : "/learn"} aria-disabled={busy || undefined}>Learn to play</a>
          <a href={busy ? undefined : "/experimental"} aria-disabled={busy || undefined}>Experimental boards</a>
        </nav>}
        <Lobby experimental={experimental} entering={entering} disabled={busy} joinError={joinError} refreshKey={refreshKey}
          onJoin={joinRoom} onOpenPublic={() => createRoom(true)} onResumeGame={experimental ? setResumeGame : undefined} />
        {experimental && <>
          <GuestPanel disabled={entering !== null} onSaving={setSavingName} onSaved={() => setRefreshKey(value => value + 1)} />
          <HomeScreenApp disabled={busy} />
        </>}
      </div>
      {inviteTrigger && <EntrySheet trigger={inviteTrigger} busy={busy} error={createError}
        onClose={() => setInviteTrigger(null)} onCreate={clockRules => createRoom(false, clockRules)} />}
    </main>
  );
}

const route = /^\/(?:r|room|experimental\/room)\/([^/]+)\/?$/.exec(window.location.pathname);
const practice = /^\/practice\/room\/([^/]+)\/?$/.exec(window.location.pathname);
const experimental = /^\/experimental(?:\/|$)/.test(window.location.pathname);
const learning = /^\/learn\/?$/.test(window.location.pathname);
const myGames = /^\/my-games\/?$/.test(window.location.pathname);
const replay = /^\/my-games\/([^/]+)\/replay\/?$/.exec(window.location.pathname);
const accountReplay = /^\/my-games\/account\/([^/]+)\/replay\/?$/.exec(window.location.pathname);
const savedResults = /^\/my-games\/(account\/)?([^/]+)\/results\/?$/.exec(window.location.pathname);
const labs = /^\/labs\/?$/.test(window.location.pathname);
const coachRoom = route && window.location.pathname.startsWith("/room/") && new URLSearchParams(location.search).get("coach") === "1" ? route[1] : undefined;
const openingHandoff = coachRoom || practice ? null : takeOpeningHandoff();
const root = createRoot(document.getElementById("root")!);
if (practice) document.title = "Practice game · Azul with friends";
else if (route) document.title = "Room · Azul with friends";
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
  root.render(practice ? <AccountPractice id={practice[1]} /> : route ? <RoomPage id={route[1]} experimentalPath={experimental} openingHandoff={openingHandoff} /> :
    learning ? <Tutorial /> : myGames ? <MyGamesPage /> :
    savedResults ? <MyGameResultsPage matchId={savedResults[2]} account={Boolean(savedResults[1])} /> : replay ? <MyGamesReplayPage matchId={replay[1]} /> :
    accountReplay ? <MyGamesReplayPage matchId={accountReplay[1]} account /> : <Welcome experimental={experimental} />);
}
