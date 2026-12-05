import type { ReactNode } from "react";
import type { DraftBranch } from "./api";
import "./coach-cards.css";

function comparisonPoints(branch: DraftBranch) {
  if (branch.roundEnded) return branch.scoreAfter - branch.scoreBefore;
  return branch.ifScoredNow.wall - branch.ifScoredNow.penalty;
}

function pointCount(value: number) {
  return `${value} ${Math.abs(value) === 1 ? "point" : "points"}`;
}

function bonusBreakdown(bonus: DraftBranch["awardedBonus"]) {
  return [
    bonus.rows && `+${bonus.rows} rows`,
    bonus.columns && `+${bonus.columns} columns`,
    bonus.colors && `+${bonus.colors} color sets`,
  ].filter(Boolean).join(" · ");
}

function compareFloorCost(branch: DraftBranch, baseline: DraftBranch, live: boolean) {
  if (branch.move.source !== baseline.move.source || branch.move.color !== baseline.move.color || branch.taken !== baseline.taken ||
    branch.gameEnded !== baseline.gameEnded || branch.roundEnded !== baseline.roundEnded ||
    bonusBreakdown(branch.bonusOnProjectedWall) !== bonusBreakdown(baseline.bonusOnProjectedWall)) return null;
  const points = branch.roundEnded ? branch.awarded : branch.ifScoredNow;
  const actual = baseline.roundEnded ? baseline.awarded : baseline.ifScoredNow;
  if (points.wall !== actual.wall || points.penalty === actual.penalty) return null;
  const horizon = branch.roundEnded ? (live ? "Both choices would earn" : "Both choices earn") : "If scored now, both choices would earn";
  return `${horizon} ${points.wall} wall ${points.wall === 1 ? "point" : "points"}. The floor would cost ${pointCount(points.penalty)} instead of ${actual.penalty}.`;
}

type CardProps = {
  children?: ReactNode;
  branch: DraftBranch;
  kind: "actual" | "prediction" | "pick" | "alternative";
  label: string;
  compareTo?: DraftBranch;
  comparisonLabel?: string;
  live?: boolean;
};

export function CoachBranchCard({ branch, kind, label, children, compareTo, comparisonLabel = "your move", live = false }: CardProps) {
  const { move, roundEnded, gameEnded, awardedBonus } = branch;
  const { wall, penalty } = roundEnded ? branch.awarded : branch.ifScoredNow;
  const difference = compareTo ? comparisonPoints(branch) - comparisonPoints(compareTo) : 0;
  const delta = `${pointCount(Math.abs(difference))} ${difference > 0 ? "more" : "less"}`;
  let comparison = difference === 0 ? `Tied with ${comparisonLabel}` : delta;
  if (live) {
    if (difference !== 0) comparison += ` than ${comparisonLabel}`;
    comparison += roundEnded ? " if played" : " if scored now";
  } else if (!roundEnded) {
    comparison = difference === 0 ? "Tied if scored now" : `${delta} if scored now`;
  }
  const effects: string[] = [];
  if (move.row) effects.push(`${branch.placed} placed${branch.completedLine ? " · line filled" : ""}`);
  if (branch.toFloor) effects.push(`${branch.toFloor} to floor`);
  if (branch.discarded) effects.push(`${branch.discarded} discarded`);
  if (branch.tookMarker) {
    effects.push(branch.markerToFloor ? "first-player marker to floor" : "first-player marker taken on a full floor");
    if (!gameEnded) effects.push("first pick if another round starts");
  }
  const bonuses = bonusBreakdown(awardedBonus);
  const potentialBonus = !gameEnded && bonusBreakdown(branch.bonusOnProjectedWall);
  const floorTip = compareTo && compareFloorCost(branch, compareTo, live);

  return <li className="coach-branch" data-coach-branch={kind}>
    <div className="coach-branch-heading">
      <h4>{label}</h4>
      {compareTo && <span className="coach-difference">{comparison}</span>}
    </div>
    <p className="coach-move"><strong>{branch.taken} {move.color}</strong> from {move.source ? `factory ${move.source}` : "center"} → {move.row ? `line ${move.row}` : "floor"}</p>
    <p className="coach-effects">{effects.join(" · ")}</p>
    <p className="coach-score">{roundEnded ? <><strong>{live && "If played · "}{gameEnded ? "Final score" : "Round-end score"} {branch.scoreAfter}</strong> from {branch.scoreBefore}</> :
      <strong>{live ? "If played and scored now" : "If scored now"} · {pointCount(comparisonPoints(branch))}</strong>}
      <span>+{wall} wall · {penalty ? `−${penalty} floor` : "no floor penalty"}{bonuses && ` · ${live ? "would earn endgame bonus" : "endgame bonus"} ${bonuses}`}</span>
      {potentialBonus && <span>Potential endgame bonus on this wall · {potentialBonus} (unawarded)</span>}
    </p>
    {floorTip && <p className="coach-tip">{floorTip}</p>}
    {children}
  </li>;
}
