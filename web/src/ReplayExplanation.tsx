import { useContext, useEffect, useId, useRef, useState } from "react";
import { APIError, type DraftAnalysis, type Move } from "./api";
import { CoachSession, requestCoaching } from "./privateCoach";

import { CoachBranchCard } from "./CoachBranchCard";

type LoadState = { status: "loading" } | { status: "ready"; report: DraftAnalysis } |
  { status: "error"; message: string; retry: boolean };

export function ReplayExplanation({ roomId, matchId, eventIndex, round, move }: {
  roomId: string; matchId: string; eventIndex: number; round: number; move: Move;
}) {
  const getToken = useContext(CoachSession);
  const [open, setOpen] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [result, setResult] = useState<LoadState>({ status: "loading" });
  const panelId = useId();
  const toggle = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!attempt) return;
    const controller = new AbortController();
    const params = new URLSearchParams({ matchId, event: String(eventIndex) });
    async function load() {
      try {
        const response = await requestCoaching<DraftAnalysis>(getToken, roomId, { action: "history/explain", params }, controller.signal);
        if (controller.signal.aborted) return;
        const actual = response.actual?.move;
        if (response.round !== round || response.seat !== 1 || !actual || actual.color !== move.color ||
          actual.source !== move.source || actual.row !== move.row || !Array.isArray(response.alternatives)) {
          throw new Error("The explanation did not match this recorded move.");
        }
        setResult({ status: "ready", report: response });
      } catch (e) {
        if (controller.signal.aborted) return;
        if (e instanceof APIError && [400, 403, 404, 409].includes(e.status)) {
          setResult({ status: "error", message: "This explanation is unavailable. You can still review the recorded board.", retry: false });
        } else {
          setResult({ status: "error", message: e instanceof Error ? e.message : "The explanation could not be loaded.", retry: true });
        }
      }
    }
    void load();
    return () => controller.abort();
  }, [getToken, roomId, matchId, eventIndex, round, move, attempt]);
  function request() {
    setResult({ status: "loading" });
    setAttempt(n => n + 1);
  }
  const report = result.status === "ready" ? result.report : null;
  return <div className="replay-coach">
    <button type="button" className="secondary coach-toggle" ref={toggle} data-explain-move aria-expanded={open} aria-controls={panelId}
      onClick={() => { if (!attempt) request(); setOpen(!open); }}>
      {open ? "Hide explanation" : "Explain this move"}
    </button>
    <section hidden={!open} id={panelId} aria-label="Move explanation" data-move-explanation>
      <span role="status" className={result.status === "ready" ? "sr-only" : "coach-status"}>
        {result.status === "loading" ? "Loading explanation…" : result.status === "error" ? result.message : "Move explanation ready."}
      </span>
      {result.status === "error" && result.retry &&
        <button type="button" className="secondary" onClick={() => { toggle.current?.focus({ preventScroll: true }); request(); }}>Retry explanation</button>}
      {report && <>
        <p className="coach-horizon">{report.actual.roundEnded ?
          "This draft emptied the table. Each score includes the wall placements and floor penalties for the whole round." :
          `Your score stayed at ${report.actual.scoreAfter}. Each projection scores the lines already full and deducts the current floor penalty. Later drafts can change the result.`}</p>
        <ul className="coach-branches">
          <CoachBranchCard branch={report.actual} kind="actual" label="Your move" />
          {report.alternatives.map((branch, i) => <CoachBranchCard key={i} branch={branch} kind="alternative" label={`Alternative ${i + 1}`} compareTo={report.actual} />)}
        </ul>
        <p className="coach-horizon">{report.alternatives.length ?
          (report.actual.roundEnded ? "Alternatives favor your score after this draft, including any final bonuses." :
            "Alternatives favor wall points minus floor penalties if scored now.") :
          "This was the only legal move."}</p>
      </>}
    </section>
  </div>;
}
