import type { Board, Move, RoundScore } from "./api";
import type { TutorialTable } from "./tutorialScenario";
import snapshots from "./practiceScenario.json";

export type PracticeTable = TutorialTable & { opponent: Board };
export type PracticeDraft = Move & { seat: number; count: number };
export type PracticeReply = {
  move: PracticeDraft;
  afterPlayer: PracticeTable;
  botMove: PracticeDraft;
  scored: PracticeTable;
  points: RoundScore[];
};

// TestPracticeExchange records every legal learner reply with the live game's
// Beginner move selection and round scoring. The browser only reads snapshots.
export const practiceScenario = snapshots as {
  opening: PracticeTable;
  guidedMove: PracticeDraft;
  afterGuided: PracticeTable;
  botMove: PracticeDraft;
  afterBot: PracticeTable;
  replies: PracticeReply[];
};
