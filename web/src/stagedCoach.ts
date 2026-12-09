import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { colorsForVariant, practiceRoomAPI, type DraftBranch, type DraftPreview, type Game, type Move } from "./api";
import { requestWithSession, sameMove, type PracticeSession, type TokenGetter } from "./privateCoach";
import type { TileSupply } from "./TableBoard";

export type StageProof = { matchId: string; receipt: string };
export type StageIntent = { matchId: string; revision: number; move: Move };
type StageChoice = { branch: DraftBranch; preview: DraftPreview };
type StageFact = { id: string; text: string };
export type StageReview = StageProof & {
  revision: number; round: number; played: StageChoice & { supply: TileSupply }; alternative?: StageChoice;
  facts: StageFact[]; lessons?: StageFact[]; explanationAvailable: boolean; questionsAvailable?: true;
};
type Draft = { intent: StageIntent; keyboard: boolean; report?: StageReview; failed?: boolean };
export const stagePath = (roomId: string, practice = false) =>
  (practice ? practiceRoomAPI(roomId) : `/api/labs/rooms/${encodeURIComponent(roomId)}`) + "/coach/stage";
export const postStage = (body: StageIntent | (StageIntent & StageProof), signal?: AbortSignal): RequestInit =>
  ({ method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body), signal });

function matchesReview(report: StageReview, intent: StageIntent, game: Game) {
  const choice = report?.played;
  const board = choice?.preview;
  const supply = choice?.supply;
  if (!board || !choice.branch?.move || !board.move || !supply) return false;
  const palette = colorsForVariant(5);
  return report.matchId === intent.matchId && report.revision === intent.revision && report.round === game.round &&
    typeof report.receipt === "string" && !!report.receipt && sameMove(choice.branch.move, intent.move) && sameMove(board.move, intent.move) &&
    Array.isArray(board.lines) && board.lines.length === 5 && board.lines.every((line, i) => line && Number.isInteger(line.count) &&
      line.count >= 0 && line.count <= i + 1 && (line.count === 0 ? !line.color : !!line.color && palette.includes(line.color))) &&
    Array.isArray(board.wall) && board.wall.length === 5 && board.wall.every(row => Array.isArray(row) && row.length === 5 && row.every(cell => typeof cell === "boolean")) &&
    Array.isArray(board.floor) && board.floor.length <= 7 && board.floor.every(tile => tile === "first" || palette.includes(tile)) &&
    Array.isArray(supply.factories) && supply.factories.length === 5 && supply.factories.every(factory =>
      Array.isArray(factory) && factory.every(tile => palette.includes(tile))) && Array.isArray(supply.center) &&
    supply.center.every(tile => palette.includes(tile)) && typeof supply.markerInCenter === "boolean" &&
    Array.isArray(report.facts) && report.facts.every(fact => fact && typeof fact.id === "string" && typeof fact.text === "string") &&
    report.facts.some(fact => fact.id === "played.placement" && fact.text.trim());
}

export function useStagedCoach(getToken: TokenGetter | null, roomId: string, game: Game, active: boolean, practice: PracticeSession | null) {
  const matchId = game.matchId;
  const [enrolled, setEnrolled] = useState<string | null>(null);
  const [modeMatch, setModeMatch] = useState<string | null>(null);
  const [draft, setDraft] = useState<Draft | null>(null);
  const current = useRef<AbortController | null>(null);
  const available = !!getToken && !!matchId && (practice || matchId === enrolled) && !game.finished;
  const enabled = available && (practice ? practice.coachEnabled : modeMatch === matchId);

  // The GET confirms this exact match was created in Labs. Shape alone also
  // matches ordinary solo games. Every stage and keep verifies ownership again.
  useEffect(() => {
    if (practice || !getToken || !matchId || !active || enrolled === matchId) return;
    const controller = new AbortController();
    const revision = game.revision;
    const params = new URLSearchParams({ matchId, revision: String(revision) });
    void requestWithSession<{ matchId: string; revision: number }>(getToken, `${stagePath(roomId)}?${params}`, { signal: controller.signal })
      .then(receipt => { if (!controller.signal.aborted && receipt.matchId === matchId && receipt.revision === revision) setEnrolled(matchId); })
      .catch(() => { /* Existing comparison and the ordinary game remain available. */ });
    return () => controller.abort();
  }, [getToken, roomId, matchId, game.revision, active, enrolled, practice]);

  const cancel = useCallback(() => {
    current.current?.abort();
    current.current = null;
    setDraft(null);
  }, []);
  const pending = enabled && active && draft?.intent.matchId === matchId && draft?.intent.revision === game.revision ? draft : null;
  useLayoutEffect(() => {
    if (draft && !pending) cancel();
  }, [draft, pending, cancel]);
  useEffect(() => {
    if (!enabled) return;
    const onVisibility = () => { if (document.hidden) cancel(); };
    document.addEventListener("visibilitychange", onVisibility);
    window.addEventListener("pagehide", cancel);
    window.addEventListener("offline", cancel);
    return () => {
      document.removeEventListener("visibilitychange", onVisibility);
      window.removeEventListener("pagehide", cancel);
      window.removeEventListener("offline", cancel);
      current.current?.abort();
      current.current = null;
    };
  }, [enabled, cancel]);

  function toggle() {
    cancel();
    if (!available) return;
    if (practice) practice.setCoachEnabled(!enabled);
    else setModeMatch(enabled ? null : matchId);
  }
  async function stage(move: Move, keyboard: boolean) {
    if (!enabled || !active || !matchId || current.current || document.hidden) return;
    const intent = { matchId, revision: game.revision, move };
    const controller = new AbortController();
    current.current = controller;
    setDraft({ intent, keyboard });
    try {
      const report = await requestWithSession<StageReview>(getToken, stagePath(roomId, !!practice), postStage(intent, controller.signal));
      if (controller.signal.aborted) return;
      if (!matchesReview(report, intent, game)) throw new Error("Mismatched draft");
      setDraft({ intent, keyboard, report });
    } catch {
      if (!controller.signal.aborted) setDraft({ intent, keyboard, failed: true });
    }
  }
  function consume() {
    if (!pending?.report || !current.current || current.current.signal.aborted || document.hidden) return;
    cancel(); // Latch synchronously before the parent hands off to the real move.
    return { ...pending.intent, receipt: pending.report.receipt };
  }
  return { available, enabled, pending, toggle, stage, cancel, consume };
}
