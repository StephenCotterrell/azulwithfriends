import { useEffect, useState } from "react";
import {
  APIError, botPersonalities, experimentalVariants, requestJSON,
  type BotLevel, type CompletedMatch, type MyGamesHistory, type MyGamesReplay, type Variant,
} from "./api";
import { Ceramic, TilePatterns } from "./Ceramic";
import { HistoryBoard } from "./HistoryBoard";
import { TableIcon } from "./TableActions";
import { ThemeToggle } from "./ThemeToggle";
import "./my-games.css";

type PrivateGameData<T> =
  { status: "loading" } |
  { status: "ready"; data: T } |
  { status: "error"; message: string; missing: boolean };

function usePrivateGameData<T>(path: string) {
  const [result, setResult] = useState<PrivateGameData<T>>({ status: "loading" });
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    let controller: AbortController | undefined;
    async function read() {
      controller?.abort();
      controller = new AbortController();
      const { signal } = controller;
      setResult({ status: "loading" });
      try {
        const data = await requestJSON<T>(path, { signal });
        if (!signal.aborted) setResult({ status: "ready", data });
      } catch (error) {
        if (!signal.aborted) setResult({
          status: "error",
          message: error instanceof Error ? error.message : "Try again in a moment.",
          missing: error instanceof APIError && error.status === 404,
        });
      }
    }
    function revalidate(event: PageTransitionEvent) {
      if (event.persisted) void read();
    }
    window.addEventListener("pageshow", revalidate);
    void read();
    return () => {
      window.removeEventListener("pageshow", revalidate);
      controller?.abort();
    };
  }, [path, attempt]);

  return { result, retry: () => setAttempt(value => value + 1) };
}

const dateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: "medium" });
const percentFormat = new Intl.NumberFormat(undefined, { style: "percent", maximumFractionDigits: 0 });
const outcomes = { win: "Win", loss: "Loss", tie: "Tie" };
const boardSizes = [5, ...experimentalVariants] as const;
const botLevels = Object.keys(botPersonalities) as BotLevel[];

function boardLabel(size: Variant) {
  return size === 5 ? "Classic (5 × 5)" : `Experimental (${size} × ${size})`;
}

function MatchTotals({ matches }: { matches: CompletedMatch[] }) {
  const totals = { win: 0, loss: 0, tie: 0 };
  for (const match of matches) totals[match.result]++;
  const winRate = matches.length ? percentFormat.format(totals.win / matches.length) : "—";
  return <dl className="my-games-totals" aria-label="Stats for the selected filters">
    <div><dt>Completed</dt><dd>{matches.length}</dd></div>
    <div><dt>Wins</dt><dd>{totals.win}</dd></div>
    <div><dt>Losses</dt><dd>{totals.loss}</dd></div>
    <div><dt>Ties</dt><dd>{totals.tie}</dd></div>
    <div><dt>Win rate</dt><dd>{winRate}</dd></div>
  </dl>;
}

function MatchRow({ match }: { match: CompletedMatch }) {
  const opponent = match.opponentType === "human" ? "Person" :
    match.botLevel ? `Bot · ${botPersonalities[match.botLevel].name}` : "Bot";
  const opponentId = `match-opponent-${match.matchId}`;
  const dateId = `match-date-${match.matchId}`;
  return <li className="my-games-match">
    <div className="my-games-opponent">
      <strong id={opponentId}>{match.opponentName}</strong>
      <small>{opponent} · {boardLabel(match.boardSize)}</small>
    </div>
    <time id={dateId} dateTime={match.completedAt}>{dateFormat.format(new Date(match.completedAt))}</time>
    <span className="my-games-outcome" data-result={match.result}>{outcomes[match.result]}</span>
    {match.replayAvailable ?
      <a className="my-games-replay-link" href={`/my-games/${encodeURIComponent(match.matchId)}/replay`}
        aria-describedby={`${opponentId} ${dateId}`}>Replay match<TableIcon name="forward" /></a> :
      <span className="my-games-replay-link">Replay unavailable</span>}
  </li>;
}

function MatchList({ matches }: { matches: CompletedMatch[] }) {
  const [opponent, setOpponent] = useState<CompletedMatch["opponentType"] | "">("");
  const [difficulty, setDifficulty] = useState<BotLevel | "">("");
  const [size, setSize] = useState<Variant | "">("");
  const filtered = matches.filter(match => (!opponent || match.opponentType === opponent) &&
    (!difficulty || match.botLevel === difficulty) && (!size || match.boardSize === size));

  return <>
    <div className="my-games-filters" role="group" aria-label="Filter completed matches">
      <div>
        <label htmlFor="my-games-opponent">Opponent</label>
        <select id="my-games-opponent" value={opponent} onChange={event => {
          const next = event.target.value as typeof opponent;
          setOpponent(next);
          if (next !== "bot") setDifficulty("");
        }}>
          <option value="">All opponents</option>
          <option value="human">People</option>
          <option value="bot">Bots</option>
        </select>
      </div>
      <div>
        <label htmlFor="my-games-difficulty">Bot difficulty</label>
        <select id="my-games-difficulty" value={difficulty} disabled={opponent === "human"} onChange={event => {
          const next = event.target.value as typeof difficulty;
          setDifficulty(next);
          if (next) setOpponent("bot");
        }}>
          <option value="">Any difficulty</option>
          {botLevels.map(level => <option key={level} value={level}>{botPersonalities[level].name}</option>)}
        </select>
      </div>
      <div>
        <label htmlFor="my-games-size">Board size</label>
        <select id="my-games-size" value={size} onChange={event => {
          const next = event.target.value;
          setSize(next === "" ? "" : Number(next) as Variant);
        }}>
          <option value="">All sizes</option>
          {boardSizes.map(board => <option key={board} value={board}>{boardLabel(board)}</option>)}
        </select>
      </div>
    </div>
    <MatchTotals matches={filtered} />
    <section className="my-games-history">
      <h2 id="completed-matches">Completed matches</h2>
      {filtered.length ? <ol className="my-games-list" role="list" aria-labelledby="completed-matches">
        {filtered.map(match => <MatchRow key={match.matchId} match={match} />)}
      </ol> : <div className="my-games-empty">
        <p role="status">{matches.length ? "No games match these filters." : "No completed games yet."}</p>
        {matches.length ? <button type="button" className="secondary" onClick={() => {
          setOpponent(""); setDifficulty(""); setSize("");
        }}>Clear filters</button> : <a href="/">Play a game</a>}
      </div>}
    </section>
  </>;
}

function MyGamesHeader({ replay = false }: { replay?: boolean }) {
  return <header>
    <div className="masthead">
      <a href={replay ? "/my-games" : "/"} className="my-games-home-link">
        {replay ? <TableIcon name="back" /> : <Ceramic color="blue" />}
        {replay ? "My Games" : "Azul with friends"}
      </a>
      <span className="masthead-rule" />
      <ThemeToggle />
    </div>
    <h1>{replay ? "Match replay" : "My Games"}</h1>
  </header>;
}

export function MyGamesPage() {
  const { result, retry } = usePrivateGameData<MyGamesHistory>("/api/my-games");
  return <main className="my-games-page">
    <TilePatterns />
    <MyGamesHeader />
    <p className="my-games-intro">Completed games saved to this browser.</p>
    {result.status === "ready" ? <MatchList matches={result.data.matches} /> :
      result.status === "loading" ? <p className="my-games-status" role="status">Loading your games…</p> :
        <div className="my-games-status"><p role="alert">Couldn’t load your games. {result.message}</p>
          <button type="button" className="secondary" onClick={retry}>Retry</button>
        </div>}
    <p className="my-games-note">Anyone using this browser profile can see its games. Clearing this site’s cookies or switching browsers can cut off access. Earlier games without saved ownership can’t be recovered.</p>
  </main>;
}

export function MyGamesReplayPage({ matchId }: { matchId: string }) {
  const { result, retry } = usePrivateGameData<MyGamesReplay>(`/api/my-games/${matchId}/replay`);
  if (result.status === "ready" && result.data.history.events.length) {
    return <main className="my-games-replay">
      <TilePatterns />
      <HistoryBoard history={result.data.history} names={result.data.names} initialIndex={0} full
        backLink={{ href: "/my-games", label: "My Games" }} />
    </main>;
  }

  return <main className="my-games-page">
    <TilePatterns />
    <MyGamesHeader replay />
    {result.status === "loading" ? <p className="my-games-status" role="status">Loading replay…</p> :
      result.status === "error" && !result.missing ?
        <div className="my-games-status"><p role="alert">Couldn’t load the replay. {result.message}</p>
          <button type="button" className="secondary" onClick={retry}>Retry</button>
        </div> :
        <p className="my-games-status" role="status">This replay is unavailable in this browser.</p>}
  </main>;
}
