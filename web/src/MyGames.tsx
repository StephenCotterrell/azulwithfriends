import { useId, useState, type ReactNode } from "react";
import {
  botPersonalities, experimentalVariants, requestJSON,
  type BotLevel, type CompletedMatch, type MyGameResults, type MyGamesHistory, type MyGamesReplay, type Variant,
} from "./api";
import { FinalScoreCard, resultOutcome } from "./FinalScoreCard";
import { FinalScoreTip } from "./FinalScoreTip";
import { knownPracticeMatch } from "./privateCoach";
import { ScoreHistory } from "./ScoreHistory";
import { Ceramic, TilePatterns } from "./Ceramic";
import { HistoryBoard } from "./HistoryBoard";
import { BrowserGameTransferStatus, browserTransferNotice, MyGamesAccount, SignedInMyGames, useBrowserGameTransfer } from "./MyGamesAccount";
import type { MyGamesSession } from "./MyGamesClerk";
import { myGameReplayPath, myGameResultsPath, useAccountGameRequest, usePrivateGameData } from "./myGamesData";
import { TableIcon } from "./TableActions";
import { ThemeToggle } from "./ThemeToggle";
import "./my-games.css";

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

function MatchRow({ match, account }: { match: CompletedMatch; account: boolean }) {
  const rowId = useId();
  const opponent = match.opponentType === "human" ? "Person" :
    match.botLevel ? `Bot · ${botPersonalities[match.botLevel].name}` : "Bot";
  const opponentId = `${rowId}-opponent`;
  const dateId = `${rowId}-date`;
  return <li className="my-games-match">
    <a className="my-games-result-link" href={withFilters(myGameResultsPath(match.matchId, account))}
      aria-label={`Final scores against ${match.opponentName}`} aria-describedby={dateId}>
      <span className="my-games-opponent">
        <strong id={opponentId}>{match.opponentName}</strong>
        <small>{opponent} · {boardLabel(match.boardSize)}</small>
      </span>
      <time id={dateId} dateTime={match.completedAt}>{dateFormat.format(new Date(match.completedAt))}</time>
      <span className="my-games-outcome" data-result={match.result}>{outcomes[match.result]}</span>
    </a>
    {match.replayAvailable ?
      <a className="my-games-replay-link" href={withFilters(myGameReplayPath(match.matchId, account))}
        aria-describedby={`${opponentId} ${dateId}`}>Replay match<TableIcon name="forward" /></a> :
      <span className="my-games-replay-link">Replay unavailable</span>}
  </li>;
}

// Preserve only recognized match filters in list, result, and replay links.
function readFilters() {
  const params = new URLSearchParams(location.search);
  const rawOpponent = params.get("opponent");
  const rawDifficulty = params.get("difficulty") as BotLevel | null;
  const rawSize = Number(params.get("size")) as Variant;
  const difficulty = rawOpponent !== "human" && rawDifficulty && botLevels.includes(rawDifficulty) ? rawDifficulty : "";
  const opponent = difficulty ? "bot" : rawOpponent === "human" || rawOpponent === "bot" ? rawOpponent : "";
  return { opponent, difficulty, size: boardSizes.includes(rawSize) ? rawSize : "" } as const;
}

function withFilters(path: string, filters = readFilters()) {
  const params = new URLSearchParams();
  if (filters.opponent) params.set("opponent", filters.opponent);
  if (filters.difficulty) params.set("difficulty", filters.difficulty);
  if (filters.size) params.set("size", String(filters.size));
  return params.size ? `${path}?${params}` : path;
}

function MatchList({ matches, account = false }: { matches: CompletedMatch[]; account?: boolean }) {
  const listId = useId();
  const opponentId = `${listId}-opponent`;
  const difficultyId = `${listId}-difficulty`;
  const sizeId = `${listId}-size`;
  const headingId = `${listId}-matches`;
  const [{ opponent, difficulty, size }, setFilters] = useState(readFilters);
  function updateFilters(filters: ReturnType<typeof readFilters>) {
    setFilters(filters);
    history.replaceState(history.state, "", withFilters("/my-games", filters));
  }
  const filtered = matches.filter(match => (!opponent || match.opponentType === opponent) &&
    (!difficulty || match.botLevel === difficulty) && (!size || match.boardSize === size));

  if (!matches.length) return <div className="my-games-empty">
    <p role="status"><strong>No completed games yet.</strong> Finish a match to see its result here.</p>
    <a href="/">Play a game</a>
  </div>;

  return <>
    <div className="my-games-filters" role="group" aria-label="Filter completed matches">
      <div>
        <label htmlFor={opponentId}>Opponent</label>
        <select id={opponentId} value={opponent} onChange={event => {
          const next = event.target.value as typeof opponent;
          updateFilters({ opponent: next, difficulty: next === "bot" ? difficulty : "", size });
        }}>
          <option value="">All opponents</option>
          <option value="human">People</option>
          <option value="bot">Bots</option>
        </select>
      </div>
      <div>
        <label htmlFor={difficultyId}>Bot difficulty</label>
        <select id={difficultyId} value={difficulty} disabled={opponent === "human"} onChange={event => {
          const next = event.target.value as typeof difficulty;
          updateFilters({ opponent: next ? "bot" : opponent, difficulty: next, size });
        }}>
          <option value="">Any difficulty</option>
          {botLevels.map(level => <option key={level} value={level}>{botPersonalities[level].name}</option>)}
        </select>
      </div>
      <div>
        <label htmlFor={sizeId}>Board size</label>
        <select id={sizeId} value={size} onChange={event => {
          const next = event.target.value;
          updateFilters({ opponent, difficulty, size: next === "" ? "" : Number(next) as Variant });
        }}>
          <option value="">All sizes</option>
          {boardSizes.map(board => <option key={board} value={board}>{boardLabel(board)}</option>)}
        </select>
      </div>
    </div>
    <section className="my-games-history">
      <h2 id={headingId}>Completed matches</h2>
      {filtered.length ? <ol className="my-games-list" role="list" aria-labelledby={headingId}>
        {filtered.map(match => <MatchRow key={match.matchId} match={match} account={account} />)}
      </ol> : <div className="my-games-empty">
        <p role="status">No games match these filters.</p>
        <button type="button" className="secondary" onClick={() => {
          updateFilters({ opponent: "", difficulty: "", size: "" });
        }}>Clear filters</button>
      </div>}
    </section>
    <MatchTotals matches={filtered} />
  </>;
}

function MyGamesHeader({ detail }: { detail?: "Match replay" | "Final scores" }) {
  return <header>
    <div className="masthead">
      <a href={detail ? withFilters("/my-games") : "/"} className="my-games-home-link">
        {detail ? <TableIcon name="back" /> : <Ceramic color="blue" />}
        {detail ? "My Games" : "Azul with friends"}
      </a>
      <span className="masthead-rule" />
      <ThemeToggle />
    </div>
    <h1>{detail ?? "My Games"}</h1>
  </header>;
}

export function MyGamesPage() {
  const { result, retry } = usePrivateGameData<MyGamesHistory>("/api/my-games", requestJSON, true);
  const [browserVisible, setBrowserVisible] = useState(true);
  const [accountBar, setAccountBar] = useState<HTMLDivElement | null>(null);
  return <main className="my-games-page">
    <TilePatterns />
    <MyGamesHeader />
    <div ref={setAccountBar} />
    <section aria-label="Browser game history" hidden={!browserVisible}>
      <p className="my-games-intro">Completed games saved to this browser.</p>
      {result.status === "ready" ? <MatchList matches={result.data.matches} /> :
        result.status === "loading" ? <p className="my-games-status" role="status">Loading your games…</p> :
          <div className="my-games-status"><p role="alert">Couldn’t load your games. {result.message}</p>
            <button type="button" className="secondary" onClick={retry}>Retry</button>
          </div>}
    </section>
    <MyGamesAccount redirectPath={withFilters("/my-games")} fallback={null}
      signedOut={controls => <section className="my-games-save" aria-label="Save your games">
        <p>Sign in or create an account to save games from this browser automatically and keep them if you switch devices or clear your browser data.</p>
        <div className="my-games-account-actions">{controls}</div>
      </section>}
      signedIn={session => <SignedInMyGames session={session} accountBar={accountBar} refreshBrowser={retry}
        preferBrowserUntilLinked={result.status === "loading" || (result.status === "ready" && result.data.matches.length > 0)}
        onBrowserVisibility={setBrowserVisible}
        showMatches={matches => <MatchList matches={matches} account />} />}
    />
    <p className="my-games-note" hidden={!browserVisible}>Anyone using this browser profile can see its games. Earlier games without saved ownership can’t be recovered.</p>
  </main>;
}

function ReplayMessage({ children }: { children: ReactNode }) {
  return <main className="my-games-page">
    <TilePatterns />
    <MyGamesHeader detail="Match replay" />
    {children}
  </main>;
}

function useGameReplay(matchId: string, request = requestJSON, account = false) {
  return usePrivateGameData<MyGamesReplay>(`/api/my-games/${account ? "account/" : ""}${matchId}/replay`, request, true);
}

function ReplayView({ replay, account = false, notice, addingGames = false }: {
  replay: ReturnType<typeof useGameReplay>; account?: boolean; notice?: ReactNode; addingGames?: boolean;
}) {
  const { result, retry } = replay;
  if (result.status === "ready" && result.data.history.events.length) {
    return <main className="my-games-replay">
      <TilePatterns />
      <HistoryBoard history={result.data.history} names={result.data.names} initialIndex={0} full
        backLink={{ href: withFilters("/my-games"), label: "My Games" }} notice={notice} />
    </main>;
  }

  return <ReplayMessage>
    {notice}
    {result.status === "loading" || (addingGames && result.status === "error" && result.missing) ?
      <p className="my-games-status" role="status">Loading replay…</p> :
      result.status === "error" && !result.missing ?
        <div className="my-games-status"><p role="alert">Couldn’t load the replay. {result.message}</p>
          <button type="button" className="secondary" onClick={retry}>Retry</button>
        </div> :
        <p className="my-games-status" role="status">{account ? "This replay is unavailable for this account." : "This replay is unavailable in this browser."}</p>}
  </ReplayMessage>;
}

function BrowserReplay({ matchId }: { matchId: string }) {
  return <ReplayView replay={useGameReplay(matchId)} />;
}

function AccountReplay({ matchId, session }: { matchId: string; session: MyGamesSession }) {
  const request = useAccountGameRequest(session.getToken);
  const replay = useGameReplay(matchId, request, true);
  const transfer = useBrowserGameTransfer(request, replay.retry);
  return <ReplayView replay={replay} account
    addingGames={transfer.state.status === "checking" || transfer.state.status === "transferring"}
    notice={<BrowserGameTransferStatus transfer={transfer} accountLabel={session.accountLabel} />} />;
}

export function MyGamesReplayPage({ matchId, account = false }: { matchId: string; account?: boolean }) {
  if (!account) return <BrowserReplay matchId={matchId} />;

  const redirectPath = withFilters(`/my-games/account/${matchId}/replay`);
  return <MyGamesAccount redirectPath={redirectPath}
    fallback={<ReplayMessage><p className="my-games-status" role="status">Account replay is unavailable.</p></ReplayMessage>}
    loading={<ReplayMessage><p className="my-games-status" role="status">Loading account replay…</p></ReplayMessage>}
    showFailure={notice => <ReplayMessage>{notice}</ReplayMessage>}
    signedOut={controls => <ReplayMessage>
      <section className="my-games-account" aria-label="My Games account">
        <p>Sign in to open account replays.</p>
        <p>{browserTransferNotice}</p>
        <div className="my-games-account-actions">{controls}</div>
      </section>
    </ReplayMessage>}
    signedIn={session => <AccountReplay matchId={matchId} session={session} />}
  />;
}

function ResultsPageShell({ children }: { children: ReactNode }) {
  return <main className="my-games-page my-games-results">
    <TilePatterns />
    <MyGamesHeader detail="Final scores" />
    {children}
  </main>;
}

function SavedResults({ matchId, account = false, request = requestJSON }: {
  matchId: string; account?: boolean; request?: typeof requestJSON;
}) {
  const { result, retry } = usePrivateGameData<MyGameResults>(`/api/my-games/${account ? "account/" : ""}${matchId}/results`, request, true);
  if (result.status === "loading") return <ResultsPageShell>
    <p className="my-games-status" role="status">Loading final scores…</p>
  </ResultsPageShell>;
  if (result.status === "error") return <ResultsPageShell><div className="my-games-status">
    {result.missing ?
      <p role="status">{account ? "This result is unavailable for this account." : "This result is unavailable in this browser."}</p> :
      <><p role="alert">Couldn’t load final scores. {result.message}</p><button className="secondary" onClick={retry}>Retry</button></>}
  </div></ResultsPageShell>;

  const { completedAt, history, names, winner, yourSeat } = result.data;
  const final = history?.events?.at(-1)?.table;
  const exactMatch = history && (history.matchId === matchId || encodeURIComponent(history.matchId) === matchId);
  const showTip = exactMatch && (account ? result.data.coachTipEligible === true : knownPracticeMatch(history.matchId));
  const name = (seat: number) => names[seat - 1];
  const details = <>
    {history && final?.finished && <ScoreHistory history={history} names={names} yourSeat={yourSeat} />}
    {history?.events?.length ? <a className="open-replay" href={withFilters(myGameReplayPath(history.matchId, account))}>
      <TableIcon name="history" />Replay match
    </a> : null}
  </>;
  return <ResultsPageShell>
    <p className="my-games-intro"><time dateTime={completedAt}>{dateFormat.format(new Date(completedAt))}</time></p>
    <div className="saved-result-layout">{final?.finished ?
      <FinalScoreCard table={final} name={name} yourSeat={yourSeat}>{details}</FinalScoreCard> :
      <section className="results" aria-label="Game result">
        <h2>{resultOutcome(winner === 0, winner, yourSeat, name)}</h2>
        <p>Detailed final scores weren’t recorded for this match.</p>
        {details}
      </section>}
      {showTip && <FinalScoreTip history={history} names={names} yourSeat={yourSeat} />}
    </div>
  </ResultsPageShell>;
}

function AccountResults({ matchId, session }: { matchId: string; session: MyGamesSession }) {
  const request = useAccountGameRequest(session.getToken);
  return <SavedResults matchId={matchId} account request={request} />;
}

export function MyGameResultsPage({ matchId, account = false }: { matchId: string; account?: boolean }) {
  if (!account) return <SavedResults matchId={matchId} />;
  return <MyGamesAccount redirectPath={withFilters(`/my-games/account/${matchId}/results`)}
    fallback={<ResultsPageShell><p className="my-games-status" role="status">Account results are unavailable.</p></ResultsPageShell>}
    loading={<ResultsPageShell><p className="my-games-status" role="status">Loading final scores…</p></ResultsPageShell>}
    showFailure={notice => <ResultsPageShell>{notice}</ResultsPageShell>}
    signedOut={controls => <ResultsPageShell><section className="my-games-account" aria-label="My Games account">
      <p>Sign in to open account results.</p>
      <div className="my-games-account-actions">{controls}</div>
    </section></ResultsPageShell>}
    signedIn={session => <AccountResults matchId={matchId} session={session} />}
  />;
}
