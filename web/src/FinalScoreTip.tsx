import { useRef, useState } from "react";
import { createPortal } from "react-dom";
import { colorsForVariant, type MatchHistory, type Move } from "./api";
import { MatchReviewDialog } from "./MatchReview";
import { usePrivateGameData } from "./myGamesData";
import { requestLabs, sameMove } from "./privateCoach";
import "./final-score-tip.css";

type Branch = {
  move: Move; taken: number; placed: number; toFloor: number; discarded: number; completedLine: boolean; score: number;
};
type Tip = {
  preEventIndex: number; draftEventIndex: number; round: number; actual: Branch; alternative: Branch;
  reason: string; horizon: "round-end" | "if-scored-now";
};
type TipResponse = { matchId: string; revision: number; tip?: Tip };
type Props = { history: MatchHistory; names: [string, string]; yourSeat: number };

function existingSession() {
  try {
    const cookie = document.cookie.split(";").map(part => part.trim()).find(part => part.startsWith("__session="));
    const jwt = cookie?.slice("__session=".length);
    return jwt && /^[\w-]+\.[\w-]+\.[\w-]+$/.test(jwt) ? jwt : null;
  } catch { return null; } // Cookie access may be blocked even when saved scores are readable.
}

// A result read never starts Clerk or refreshes a session. The existing short-
// lived first-party JWT is sent only to our server, which verifies it and ownership.
async function readTip<T>(path: string, options: RequestInit = {}) {
  const token = existingSession();
  const reply = await requestLabs<T>(async () => token, path, options);
  if (existingSession() !== token) throw new Error("The session changed.");
  return reply;
}

function whole(n: number) { return Number.isSafeInteger(n) && n >= 0; }

function anchoredTip(response: TipResponse, history: MatchHistory) {
  const tip = response?.tip;
  if (!tip || response.matchId !== history.matchId || response.revision !== history.revision ||
    !whole(tip.preEventIndex) || tip.draftEventIndex !== tip.preEventIndex + 1 || typeof tip.reason !== "string" || !tip.reason.trim()) return;
  const before = history.events[tip.preEventIndex];
  const draft = history.events[tip.draftEventIndex];
  const actual = draft?.table.lastMove;
  if (!before || !["opening", "refill", "draft"].includes(before.kind) || before.table.finished || before.table.turn !== 1 ||
    before.table.round !== tip.round || draft?.kind !== "draft" || draft.table.round !== tip.round || actual?.seat !== 1) return;
  for (const branch of [tip.actual, tip.alternative]) {
    if (!branch?.move) return;
    const { source, color, row } = branch.move;
    const supply = source === 0 ? before.table.center : before.table.factories[source - 1];
    if (!whole(source) || !whole(row) || row > 5 || !colorsForVariant(5).includes(color) ||
      !Array.isArray(supply) || !(branch.taken > 0) || supply.filter(tile => tile === color).length !== branch.taken ||
      ![branch.placed, branch.toFloor, branch.discarded, branch.score].every(whole) ||
      branch.placed + branch.toFloor + branch.discarded !== branch.taken) return;
  }
  if (!sameMove(actual, tip.actual.move) || actual.count !== tip.actual.taken ||
    sameMove(tip.actual.move, tip.alternative.move) || tip.alternative.score < tip.actual.score) return;
  const closesRound = history.events[tip.draftEventIndex + 1]?.kind === "scoring";
  if (tip.horizon === (closesRound ? "round-end" : "if-scored-now")) return tip;
}

function describeMove({ move, taken }: Branch) {
  const source = move.source === 0 ? "the center" : `factory ${move.source}`;
  const destination = move.row === 0 ? "the floor" : `line ${move.row}`;
  return `${taken} ${move.color} ${taken === 1 ? "tile" : "tiles"} from ${source} to ${destination}`;
}

function describeScores({ actual, alternative, horizon }: Tip, startingScore: number) {
  if (horizon === "round-end") {
    return actual.score === alternative.score ? `Your round-end score was ${actual.score}. The alternative would have matched it.` :
      `Your round-end score was ${actual.score}. The alternative would have left you on ${alternative.score}.`;
  }
  const totals = actual.score === alternative.score ? `${actual.score} with either move` :
    `${actual.score} with your move or ${alternative.score} with the alternative`;
  return `Your score stays at ${startingScore} after either draft. Scoring completed lines and floor penalties now would bring you to ${totals}, before endgame bonuses.`;
}

function TipCard({ history, names, tip }: Props & { tip: Tip }) {
  const [trigger, setTrigger] = useState<HTMLButtonElement | null>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  return <section className="final-score-tip" aria-label="Coach tip">
    <h3 tabIndex={-1} ref={heading}>Coach tip · Round {tip.round}</h3>
    <dl>
      <div data-tip-branch="actual"><dt>Your move</dt><dd>{describeMove(tip.actual)}</dd></div>
      <div data-tip-branch="alternative"><dt>Try instead</dt><dd>{describeMove(tip.alternative)}</dd></div>
    </dl>
    <p>{tip.reason}</p>
    <p data-tip-scores>{describeScores(tip, history.events[tip.preEventIndex].table.players[0].score)}</p>
    <button type="button" className="text-button" aria-haspopup="dialog" onClick={event => setTrigger(event.currentTarget)}>See this turn</button>
    {trigger && createPortal(<MatchReviewDialog full history={history} names={names} yourSeat={1}
      startAt={{ index: tip.preEventIndex, seat: 1, round: tip.round }} error="" retry={() => {}}
      returnLabel="Return to final scores" interrupted={false} trigger={trigger} fallback={heading} onClose={() => setTrigger(null)} />, document.body)}
  </section>;
}

function PrivateTip(props: Props) {
  const { history } = props;
  const { result } = usePrivateGameData<TipResponse>(`/api/labs/matches/${encodeURIComponent(history.matchId)}/final-score-tip`, readTip, true);
  const tip = result.status === "ready" ? anchoredTip(result.data, history) : undefined;
  return tip ? <TipCard {...props} tip={tip} /> : null;
}

export function FinalScoreTip(props: Props) {
  const { history, yourSeat } = props;
  if (yourSeat !== 1 || !history.complete || !Array.isArray(history.events) || !history.events.length) return null;
  const last = history.events.at(-1);
  if (history.events[0]?.kind !== "opening" || last?.kind !== "final" ||
    !last.table?.finished || last.table.timedOutSeat || (last.table.variant ?? 5) !== 5 || !existingSession()) return null;
  return <PrivateTip key={`${history.matchId}:${history.revision}`} {...props} />;
}
