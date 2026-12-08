import { useId, useLayoutEffect, useRef, useState } from "react";
import type { Color, DraftBranch, DraftPreview, Move } from "./api";
import { CoachBoardPreview } from "./CoachBoardPreview";
import { MoveQuestions } from "./MoveQuestions";
import { sameMove } from "./privateCoach";
import { sourceName } from "./TableBoard";

type Reply = { move: Move; taken: number; placed: number; completedLine: boolean };
export type Advice = {
  matchId: string; revision: number; round: number; pick: DraftBranch;
  prediction?: DraftBranch; alternatives: DraftBranch[]; replyToPick?: Reply; replyToPrediction?: Reply;
  previews?: DraftPreview[]; chatToken?: string;
};

type Choice = { kind: "pick" | "prediction" | "alternative"; label: string; branch: DraftBranch; reply?: Reply };

function outcomeScore(branch: DraftBranch) {
  return branch.roundEnded ? branch.scoreAfter : branch.scoreBefore + branch.ifScoredNow.wall - branch.ifScoredNow.penalty;
}

function DraftScore({ branch, comparedWith }: { branch: DraftBranch; comparedWith?: Choice }) {
  const points = branch.roundEnded ? branch.awarded : branch.ifScoredNow;
  const score = outcomeScore(branch);
  const difference = comparedWith ? score - outcomeScore(comparedWith.branch) : 0;
  const bonus = branch.awardedBonus;
  const bonuses = bonus.rows + bonus.columns + bonus.colors;
  return <div className="live-preview-scoring">
    <dl className="live-preview-totals">
      <div><dt>Current score</dt><dd>{branch.scoreBefore}</dd></div>
      <div><dt>{branch.gameEnded ? "Final score" : branch.roundEnded ? "Round-end score" : "If scored now"}</dt><dd>{score}</dd></div>
    </dl>
    <p>+{points.wall} wall · {points.penalty ? `−${points.penalty} floor` : "no floor penalty"}{branch.gameEnded && bonuses > 0 && ` · +${bonuses} endgame bonus`}</p>
    <p className="live-preview-comparison">{branch.roundEnded ? "This draft triggers scoring." : "Your score stays the same until the round ends."}
      {comparedWith && <><br />{difference === 0 ? "Tied with " :
        `${Math.abs(difference)} ${Math.abs(difference) === 1 ? "point" : "points"} ${difference > 0 ? "more" : "fewer"} than `}
        {comparedWith.label.toLowerCase()}{branch.roundEnded ? " after scoring." : " if scored now."}</>}
    </p>
  </div>;
}

function PossibleReply({ reply }: { reply: Reply }) {
  const { move } = reply;
  return <p className="coach-reply"><strong>Possible bot reply</strong> · {reply.taken} {move.color} from {sourceName(move.source).toLowerCase()} → {move.row ? `line ${move.row}` : "floor"}
    {move.row > 0 && reply.placed < reply.taken && ` · ${reply.placed} placed, ${reply.taken - reply.placed} extra`}{reply.completedLine && " · line filled"}</p>;
}

export function LiveCoachComparison({ advice, palette, roomId }: { advice: Advice; palette: readonly Color[]; roomId: string }) {
  const { pick, prediction } = advice;
  const choices: Choice[] = [{ kind: "pick", label: "Coach’s pick", branch: pick, reply: advice.replyToPick }];
  const matched = prediction && sameMove(prediction.move, pick.move);
  if (prediction && !matched) choices.push({ kind: "prediction", label: "Your prediction", branch: prediction, reply: advice.replyToPrediction });
  for (const branch of advice.alternatives) {
    if (!choices.some(choice => sameMove(choice.branch.move, branch.move))) {
      const n = choices.filter(choice => choice.kind === "alternative").length + 1;
      choices.push({ kind: "alternative", label: `Alternative ${n}`, branch });
    }
  }
  const [index, setIndex] = useState(0);
  const section = useRef<HTMLElement>(null);
  const moveSelect = useRef<HTMLSelectElement>(null);
  const titleId = useId();
  const branchId = useId();
  // Deliberate reveal brings the snapshot into the existing scrollable sheet.
  // Focus stays inside the native dialog; the page behind it never scrolls.
  useLayoutEffect(() => {
    const body = section.current?.closest(".live-coach-body");
    if (body) body.scrollTop = 0;
    if (document.activeElement?.matches("[data-coach-reveal]")) {
      (moveSelect.current ?? section.current)?.focus({ preventScroll: true });
    }
  }, []);
  const choice = choices[index];
  const { branch } = choice;
  const { move } = branch;
  const preview = advice.previews?.find(p => sameMove(p.move, move));
  const comparedWith = choice.kind === "pick" ? choices.find(c => c.kind === "prediction") : choices[0];
  const bonus = branch.gameEnded ? branch.awardedBonus : branch.bonusOnProjectedWall;
  return <section aria-label="Coach’s comparison" ref={section} tabIndex={-1} data-live-coach-report>
    {choices.length > 1 && <label className="live-preview-choice">Preview move
      <select ref={moveSelect} aria-controls={branchId} value={index} onChange={event => setIndex(Number(event.target.value))}>
        {choices.map((c, i) => <option key={c.label} value={i}>{c.label}</option>)}
      </select>
    </label>}
    <article id={branchId} className="live-preview-branch" data-coach-branch={choice.kind} aria-labelledby={titleId}>
      <h3 id={titleId} className={choices.length > 1 ? "sr-only" : undefined}>{choice.label}</h3>
      <p className="coach-move" aria-live="polite" aria-atomic="true"><strong>{branch.taken} {move.color}</strong> from {sourceName(move.source).toLowerCase()} → <strong>{move.row ? `line ${move.row}` : "floor"}</strong></p>
      {preview ? <CoachBoardPreview preview={preview} branch={branch} palette={palette} /> :
        <p>Board preview unavailable. {branch.placed} placed · {branch.toFloor} to floor · {branch.discarded} discarded.</p>}
      <DraftScore branch={branch} comparedWith={comparedWith} />
      {choice.reply && <PossibleReply reply={choice.reply} />}
      {typeof advice.chatToken === "string" && advice.chatToken.trim() && <MoveQuestions
        key={`${move.source}:${move.color}:${move.row}`} choice={move} prediction={prediction?.move}
        roomId={roomId} matchId={advice.matchId} revision={advice.revision} chatToken={advice.chatToken} />}
    </article>
    {matched && <p className="coach-match">Your prediction matches the coach’s pick.</p>}
    {choices.length === 1 && <p className="coach-match">This is the only legal move.</p>}
    <details className="live-preview-method"><summary>How the coach compares moves</summary>
      <p>The Competitive coach evaluates your draft and one possible reply from the visible tiles. Beginner may choose a different reply. Alternatives favor your score if the round ended here.</p>
      {(bonus.rows > 0 || bonus.columns > 0 || bonus.colors > 0) && <p>{branch.gameEnded ? "Endgame bonus included in the final score" : "Potential endgame bonus on the projected wall, unawarded"} · {bonus.rows} for rows, {bonus.columns} for columns, {bonus.colors} for colors.</p>}
    </details>
  </section>;
}
