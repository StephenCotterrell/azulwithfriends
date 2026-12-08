import { useContext, useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { APIError, botPersonalities, type BotLevel, type DraftBranch, type Game, type Move } from "./api";
import { CoachSession, requestCoaching } from "./privateCoach";
import { CoachBranchCard } from "./CoachBranchCard";
import { MoveQuestions } from "./MoveQuestions";
import { sourceName, type TileGroup } from "./TableBoard";
import "./live-coach.css";

type Reply = { move: Move; taken: number; placed: number; completedLine: boolean };
type Advice = {
  matchId: string; revision: number; round: number; pick: DraftBranch;
  prediction?: DraftBranch; alternatives: DraftBranch[]; replyToPick?: Reply; replyToPrediction?: Reply; chatToken?: string;
};
type BotPick = { matchId: string; revision: number; difficulty: BotLevel; move: Move };
type RequestState<T> = { status: "idle" | "loading" } | { status: "ready"; value: T } |
  { status: "error"; message: string; retry: boolean };
type CoachProps = { roomId: string; matchId: string; game: Game; selected: TileGroup | null };

function groupKey(group: Pick<Move, "source" | "color">) {
  return `${group.source}:${group.color}`;
}

function sameMove(a: Move, b: Move) {
  return a.source === b.source && a.color === b.color && a.row === b.row;
}

function tileCount(game: Game, move: Move) {
  const tiles = move.source ? game.factories[move.source - 1] : game.center;
  return tiles.filter(color => color === move.color).length;
}

// Each reveal owns its request. Both are cancelled when the containing turn closes or changes.
function useTurnRequest<T>() {
  const [state, setState] = useState<RequestState<T>>({ status: "idle" });
  const request = useRef<AbortController | null>(null);
  useEffect(() => () => request.current?.abort(), []);
  function clear() {
    request.current?.abort();
    setState({ status: "idle" });
  }
  async function load(read: (signal: AbortSignal) => Promise<T>) {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setState({ status: "loading" });
    try {
      const value = await read(controller.signal);
      if (!controller.signal.aborted) setState({ status: "ready", value });
    } catch (error) {
      if (controller.signal.aborted) return;
      if (error instanceof APIError && [400, 403, 404, 409].includes(error.status)) {
        setState({ status: "error", message: "This position is unavailable. Check the current table.", retry: false });
      } else {
        setState({ status: "error", message: error instanceof Error ? error.message : "The request failed. Try again.", retry: true });
      }
    }
  }
  return { state, clear, load, unavailable: state.status === "loading" || (state.status === "error" && !state.retry) };
}

function PossibleReply({ reply }: { reply?: Reply }) {
  if (!reply) return null;
  const { move } = reply;
  return <p className="coach-reply"><strong>Possible bot reply</strong> · {reply.taken} {move.color} from {sourceName(move.source).toLowerCase()} → {move.row ? `line ${move.row}` : "floor"}
    {move.row > 0 && reply.placed < reply.taken && ` · ${reply.placed} placed, ${reply.taken - reply.placed} extra`}{reply.completedLine && " · line filled"}</p>;
}

function CoachComparison({ advice }: { advice: Advice }) {
  const { pick, prediction } = advice;
  const matched = prediction && sameMove(prediction.move, pick.move);
  const otherPrediction = matched ? undefined : prediction;
  const alternatives = advice.alternatives.filter(branch => !sameMove(branch.move, pick.move) &&
    (!prediction || !sameMove(branch.move, prediction.move)));
  return <section aria-label="Coach’s comparison" data-live-coach-report>
    <p className="coach-model"><strong>Competitive coach.</strong> It weighs your draft and the strongest immediate reply it can find on the visible board. Your bot may play differently.</p>
    <p className="coach-horizon">{pick.roundEnded ? "The last tiles trigger scoring. Each score shows where you would finish after that draft." :
      `Your score would stay at ${pick.scoreBefore} after this draft. “If scored now” counts completed lines and floor penalties before anyone drafts again.`}</p>
    {matched && <p className="coach-match">Your prediction matches the coach’s pick.</p>}
    <ul className="coach-branches">
      <CoachBranchCard kind="pick" label="Coach’s pick" branch={pick} compareTo={otherPrediction} comparisonLabel="your prediction" live>
        <PossibleReply reply={advice.replyToPick} />
      </CoachBranchCard>
      {otherPrediction && <CoachBranchCard kind="prediction" label="Your prediction" branch={otherPrediction} live>
        <PossibleReply reply={advice.replyToPrediction} />
      </CoachBranchCard>}
      {alternatives.map((branch, i) => <CoachBranchCard key={`${groupKey(branch.move)}:${branch.move.row}`} kind="alternative" label={`Alternative ${i + 1}`}
        branch={branch} compareTo={prediction ?? pick} comparisonLabel={prediction ? "your prediction" : "the coach’s pick"} live />)}
    </ul>
    {alternatives.length > 0 && <p className="coach-horizon">The alternatives favor your score if the round ended here.</p>}
    {!otherPrediction && alternatives.length === 0 && <p className="coach-horizon">This is the only legal move.</p>}
  </section>;
}

function OpponentPick({ roomId, matchId, game, coachMove }: Omit<CoachProps, "selected"> & { coachMove?: Move }) {
  const getToken = useContext(CoachSession);
  const { state, clear, load, unavailable } = useTurnRequest<BotPick>();
  const resultId = useId();
  const pick = state.status === "ready" ? state.value : undefined;
  function reveal() {
    if (pick) return clear();
    if (unavailable) return;
    void load(async signal => {
      const response = await requestCoaching<BotPick>(getToken, roomId, { action: "bot-pick", body: { matchId, revision: game.revision } }, signal);
      if (response.matchId !== matchId || response.revision !== game.revision || !Object.hasOwn(botPersonalities, response.difficulty) ||
        !response.move || !game.legalMoves.some(move => sameMove(move, response.move))) throw new Error("The bot’s response did not match this turn.");
      return response;
    });
  }
  return <div className="opponent-pick">
    <button type="button" className="text-button live-bot-toggle" data-live-bot-pick aria-expanded={!!pick} aria-controls={resultId}
      aria-disabled={unavailable || undefined} onClick={reveal}>
      {pick ? "Hide bot’s pick" : state.status === "error" && state.retry ? "Retry bot’s pick" : "What would this bot play?"}</button>
    <span role="status" className={state.status === "loading" || state.status === "error" ? "live-coach-status" : "sr-only"}>
      {state.status === "loading" ? "Checking the bot’s move…" : state.status === "error" ? state.message : pick ? "Bot’s pick ready." : ""}
    </span>
    <div id={resultId}>{pick && <section aria-label="Opponent’s pick" className="live-bot-result" data-live-bot-result>
      <p>Playing your seat on this board, <strong>{botPersonalities[pick.difficulty].name}</strong> would take <strong>{tileCount(game, pick.move)} {pick.move.color}</strong> from {sourceName(pick.move.source).toLowerCase()} → {pick.move.row ? `line ${pick.move.row}` : "floor"}.</p>
      {coachMove && <p data-live-coach-agreement>{sameMove(pick.move, coachMove) ? "This move matches the coach’s pick." : "This move differs from the coach’s pick."}</p>}
    </section>}</div>
  </div>;
}

function Practice({ roomId, matchId, game, selected }: CoachProps) {
  const getToken = useContext(CoachSession);
  const [group, setGroup] = useState(() => selected ? groupKey(selected) : "");
  const [row, setRow] = useState("");
  const { state: result, clear: clearResult, load, unavailable } = useTurnRequest<Advice>();
  const comparisonId = useId();

  // Every offered color can go to the floor; those moves identify the available groups once each.
  const groups = game.legalMoves.filter(move => move.row === 0);
  const destinations = game.legalMoves.filter(move => groupKey(move) === group);
  const prediction = destinations.find(move => String(move.row) === row);

  function reveal() {
    if (group && !prediction) return;
    void load(async signal => {
      const advice = await requestCoaching<Advice>(getToken, roomId, { action: "coach", body: { matchId, revision: game.revision, prediction } }, signal);
      if (advice.matchId !== matchId || advice.revision !== game.revision || advice.round !== game.round ||
        !advice.pick?.move || !game.legalMoves.some(move => sameMove(move, advice.pick.move)) ||
        !Array.isArray(advice.alternatives) || (prediction ? !advice.prediction || !sameMove(prediction, advice.prediction.move) : advice.prediction)) {
        throw new Error("The coach’s response did not match this turn.");
      }
      return advice;
    });
  }

  const advice = result.status === "ready" ? result.value : undefined;
  return <div className="live-coach-body">
    <p className="live-coach-intro">Predict a draft, or skip the prediction to see the coach’s choice. Your tiles stay where they are.</p>
    <div className="live-coach-fields">
      <label>Tile group<select data-coach-prediction-source value={group} onChange={event => {
        clearResult(); setGroup(event.target.value); setRow("");
      }}><option value="">Skip prediction</option>{groups.map(move => <option key={groupKey(move)} value={groupKey(move)}>
          {sourceName(move.source)} · {tileCount(game, move)} {move.color}</option>)}</select></label>
      <label>Destination<select data-coach-prediction-row disabled={!group} value={row} onChange={event => {
        clearResult(); setRow(event.target.value);
      }}><option value="">Choose a destination</option>{destinations.map(move => <option key={move.row} value={move.row}>
        {move.row ? `Pattern line ${move.row}` : "Floor"}</option>)}</select></label>
    </div>
    <button type="button" className="secondary live-coach-reveal" data-coach-reveal disabled={!!group && !prediction}
      aria-disabled={unavailable || undefined} aria-controls={comparisonId} aria-expanded={result.status === "ready"}
      onClick={() => {
        if (result.status === "ready") clearResult();
        else if (!unavailable) reveal();
      }}>{result.status === "ready" ? "Hide comparison" : result.status === "error" && result.retry ? "Try again" : "Reveal coach’s pick"}</button>
    <p role="status" className={result.status === "loading" || result.status === "error" ? "live-coach-status" : "sr-only"}>
      {result.status === "loading" ? "Comparing legal drafts…" : result.status === "error" ? result.message : result.status === "ready" ? "Coach’s comparison ready." : ""}
    </p>
    <OpponentPick roomId={roomId} matchId={matchId} game={game} coachMove={advice?.pick.move} />
    <div id={comparisonId}>{advice && <>
      <CoachComparison advice={advice} />
      {typeof advice.chatToken === "string" && advice.chatToken.trim() && <MoveQuestions key={advice.chatToken}
        roomId={roomId} matchId={advice.matchId} revision={advice.revision} prediction={advice.prediction?.move} chatToken={advice.chatToken} />}
    </>}</div>
  </div>;
}

export function LiveCoach({ onResumeDraft, ...props }: CoachProps & { onResumeDraft?: () => void }) {
  const [open, setOpen] = useState(false);
  const panelId = useId();
  const opener = useRef<HTMLButtonElement>(null);
  const dialog = useRef<HTMLDialogElement>(null);
  const title = useRef<HTMLHeadingElement>(null);

  useLayoutEffect(() => {
    if (!open) return;
    const node = dialog.current!;
    const roundHeading = opener.current?.closest(".game-heading")?.querySelector("h1");
    node.showModal();
    title.current?.focus({ preventScroll: true });
    return () => {
      // A changed turn or room can remove this sheet while it is still open.
      if (node.open) {
        node.close();
        if (roundHeading?.isConnected) roundHeading.focus({ preventScroll: true });
      }
    };
  }, [open]);

  function dismiss(resumeDraft = false) {
    if (!dialog.current?.open) return;
    // Closing releases the board from modal inertness before focus returns.
    // The native close event arrives later and must not change that focus.
    dialog.current.close();
    setOpen(false);
    if (resumeDraft && onResumeDraft) onResumeDraft();
    else opener.current?.focus({ preventScroll: true });
  }

  return <div className="live-coach" data-live-coach data-keep-draft>
    <button ref={opener} type="button" className="live-coach-toggle" aria-label="Practice with coach" aria-haspopup="dialog"
      aria-expanded={open} aria-controls={open ? panelId : undefined} onClick={() => setOpen(true)}>Coach</button>
    {open && <dialog ref={dialog} id={panelId} className="live-coach-sheet" aria-labelledby={panelId + "-title"}
      onCancel={event => { event.preventDefault(); dismiss(); }}
      onClick={event => {
        if (event.target !== event.currentTarget) return;
        const bounds = event.currentTarget.getBoundingClientRect();
        if (event.clientX < bounds.left || event.clientX > bounds.right || event.clientY < bounds.top || event.clientY > bounds.bottom) {
          dismiss();
        }
      }}>
      <header className="live-coach-heading">
        <h2 ref={title} id={panelId + "-title"} tabIndex={-1}>Practice with coach</h2>
        <button type="button" className="text-button" onClick={() => dismiss(true)}>
          {onResumeDraft ? "Back to draft" : "Back to game"}
        </button>
      </header>
      <Practice {...props} />
    </dialog>}
  </div>;
}
