import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { type Move } from "./api";
import { requestLabs, sameMove, type TokenGetter } from "./privateCoach";
import { postStage, stagePath, type StageIntent, type StageReview } from "./stagedCoach";
import { sourceName } from "./TableBoard";
import "./staged-draft.css";

function MoreExplanation({ getToken, roomId, intent, report }: {
  getToken: TokenGetter; roomId: string; intent: StageIntent; report: StageReview;
}) {
  const [state, setState] = useState<"idle" | "loading" | "done" | "failed">("idle");
  const [lines, setLines] = useState<string[]>([]);
  const request = useRef<AbortController | null>(null);
  const hint = useId();
  useEffect(() => () => request.current?.abort(), []);
  async function explain() {
    if (request.current) return;
    const controller = new AbortController();
    request.current = controller;
    setState("loading");
    try {
      const data = await requestLabs<{ matchId: string; revision: number; move: Move; statements: string[] }>(getToken,
        stagePath(roomId) + "/explain", postStage({ ...intent, receipt: report.receipt }, controller.signal));
      if (controller.signal.aborted) return;
      const facts = new Set(report.facts.map(fact => fact.text));
      if (data.matchId !== intent.matchId || data.revision !== intent.revision || !data.move || !sameMove(data.move, intent.move) ||
        !Array.isArray(data.statements) || !data.statements.length || !data.statements.every(text => facts.has(text))) throw new Error("No matching explanation");
      setLines(data.statements);
      setState("done");
    } catch { if (!controller.signal.aborted) setState("failed"); }
  }
  return <div className="stage-more">
    <button type="button" className="text-button" aria-disabled={state !== "idle"} aria-describedby={hint}
      onClick={() => void explain()}>Explain with AI</button>
    <span id={hint} className="stage-ai-hint">Uses one approved OpenAI request.</span>
    <div role="status" aria-live="polite" data-stage-explain-status>
      {state === "loading" && "Getting an explanation…"}
      {state === "failed" && "More detail is unavailable. You can still keep this move or try again."}
      {state === "done" && <div data-stage-explanation>{lines.map(text => <p key={text}>{text}</p>)}</div>}
    </div>
  </div>;
}

export function StagedDraftPanel({ getToken, roomId, intent, keyboard, report, failed, onKeep, onRetry }: {
  getToken: TokenGetter; roomId: string; intent: StageIntent; keyboard: boolean; report?: StageReview; failed?: boolean;
  onKeep: () => void; onRetry: () => void;
}) {
  const heading = useRef<HTMLHeadingElement>(null);
  const controls = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    heading.current?.focus({ preventScroll: true });
    if (keyboard) heading.current?.scrollIntoView({ block: "nearest" });
  }, [keyboard]);
  useLayoutEffect(() => {
    if ((!report && !failed) || !controls.current) return;
    const viewport = window.visualViewport;
    const bottom = viewport ? viewport.offsetTop + viewport.height : window.innerHeight;
    if (controls.current.getBoundingClientRect().bottom > bottom) controls.current.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [report, failed]);
  const { move } = intent;
  const lesson = report?.facts.find(f => f.id === "comparison") ?? report?.facts.find(f => f.id === "played.score") ??
    report?.facts.find(f => f.id === "played.placement");
  return <section className="staged-draft-panel" aria-label="Tentative draft" data-keep-draft
    onKeyDown={event => { if (event.key === "Enter" && event.repeat) event.preventDefault(); }}>
    <h3 ref={heading} tabIndex={-1}>Tentative draft</h3>
    <p aria-live="polite" className="stage-lesson">{failed ? "This draft couldn’t be reviewed. Try again to choose a move." : !report ? "Checking this draft…" :
      <><strong>{report.played.branch.taken} {move.color} · {sourceName(move.source)} → {move.row ? `Line ${move.row}` : "Floor"}</strong>
        {lesson?.text}</>}</p>
    <div className="stage-actions" ref={controls}>
      <button type="button" disabled={!report} onClick={onKeep}>Keep move</button>
      <button type="button" className="secondary" onClick={onRetry}>Try again</button>
    </div>
    {report?.explanationAvailable && <MoreExplanation getToken={getToken} roomId={roomId} report={report} intent={intent} />}
  </section>;
}
