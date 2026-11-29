import type { Board, Color, RoundScore } from "./api";
import snapshots from "./tutorialScenario.json";

export type TutorialTable = {
  factories: Color[][];
  center: Color[];
  markerInCenter: boolean;
  player: Board;
};

type TutorialOutcome = {
  beforeScoring: TutorialTable;
  scored: TutorialTable;
  points: RoundScore;
};

// TestTutorialRound rebuilds these snapshots by playing both drafts in Classic.
export const tutorialScenario = snapshots as {
  opening: TutorialTable;
  choice: TutorialTable;
  fit: TutorialOutcome;
  spill: TutorialOutcome;
};
