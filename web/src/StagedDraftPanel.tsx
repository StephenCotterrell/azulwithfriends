import { useContext, useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { type Move } from "./api";
import { AccountPracticeSession, requestLabs, sameMove, type TokenGetter } from "./privateCoach";
import { postStage, stagePath, type StageIntent, type StageReview } from "./stagedCoach";
import { PracticeMoveQuestion } from "./PracticeMoveQuestion";
import { sourceName } from "./TableBoard";
import "./staged-draft.css";

const lessonIds = new Set(["lesson.floor", "lesson.wall", "lesson.score"]);

function offeredLessons(report: StageReview): string[] {
  if (!Array.isArray(report.lessons) || report.lessons.length > lessonIds.size) return [];
  const ids = new Set<string>();
  const seen = new Set(report.facts.map(fact => fact.text.trim()));
  const options: string[] = [];
  for (const lesson of report.lessons) {
    if (!lesson || !lessonIds.has(lesson.id) || ids.has(lesson.id) || typeof lesson.text !== "string") return [];
    const text = lesson.text.trim();
    if (!text || seen.has(text)) return [];
    ids.add(lesson.id);
    seen.add(text);
    options.push(lesson.text);
  }
  return options;
}

function MoreExplanation({ getToken, roomId, intent, report }: {
  getToken: TokenGetter | null; roomId: string; intent: StageIntent; report: StageReview;
}) {
  const [state, setState] = useState<"idle" | "loading" | "done" | "failed">("idle");
  const [lesson, setLesson] = useState<string | null>(null);
  const request = useRef<AbortController | null>(null);
  const hint = useId();
  const detail = useId();
  const practice = useContext(AccountPracticeSession);
  const options = offeredLessons(report);
  const canAskAI = !!getToken && options.length > 1 && report.explanationAvailable === true;
  useEffect(() => () => request.current?.abort(), []);
  if (!options.length) return null;

  async function explain() {
    if (request.current || !canAskAI) return;
    const controller = new AbortController();
    request.current = controller;
    setState("loading");
    try {
      const data = await requestLabs<{ matchId: string; revision: number; move: Move; statements: string[] }>(getToken,
        stagePath(roomId) + "/explain", postStage({ ...intent, receipt: report.receipt }, controller.signal));
      if (controller.signal.aborted) return;
      if (data.matchId !== intent.matchId || data.revision !== intent.revision || !data.move || !sameMove(data.move, intent.move) ||
        !Array.isArray(data.statements) || data.statements.length !== 1 || !options.includes(data.statements[0])) throw new Error("No matching lesson");
      setLesson(data.statements[0]);
      setState("done");
    } catch { if (!controller.signal.aborted) setState("failed"); }
  }
  return <div className="stage-more">
    {!canAskAI
      ? <button type="button" className="text-button" aria-expanded={lesson !== null} aria-controls={detail}
          onClick={() => setLesson(lesson ? null : options[0])}>Why this move?</button>
      : <><button type="button" className="text-button" aria-disabled={state !== "idle"} aria-describedby={hint}
          onClick={() => void explain()}>Explain with AI</button>
        <span id={hint} className="stage-ai-hint">Uses one approved OpenAI request.</span></>}
    <div id={detail} role="status" aria-live="polite" data-stage-explain-status>
      {state === "loading" && "Getting an explanation…"}
      {state === "failed" && "More detail is unavailable. You can still keep this move or try again."}
      {lesson && <div data-stage-explanation><h4>Why this matters</h4><p>{lesson}</p></div>}
    </div>
    {practice && report.questionsAvailable === true &&
      <PracticeMoveQuestion roomId={roomId} intent={intent} report={report} visible={lesson !== null} />}
  </div>;
}

export function StagedDraftPanel({ getToken, roomId, intent, keyboard, report, failed, onKeep, onRetry }: {
  getToken: TokenGetter | null; roomId: string; intent: StageIntent; keyboard: boolean; report?: StageReview; failed?: boolean;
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
    {report && <MoreExplanation key={report.receipt} getToken={getToken} roomId={roomId} report={report} intent={intent} />}
  </section>;
}
