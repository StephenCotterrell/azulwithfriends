import { useContext, useId, useLayoutEffect, useRef, useState, type FormEvent } from "react";
import { APIError, type Move } from "./api";
import { AccountPracticeSession, requestWithSession, sameMove } from "./privateCoach";
import { stagePath, type StageIntent, type StageReview } from "./stagedCoach";

type Answer = { matchId: string; revision: number; move: Move; statements: string[] };
type QuestionState = { kind: "idle" | "sending" } | { kind: "error"; message: string; editable: boolean } |
  { kind: "answered"; statements: string[] };

function failure(error: unknown): QuestionState {
  if (error instanceof APIError) {
    if (error.status === 400) return { kind: "error", editable: true,
      message: "Ask about a line, the floor, the wall or your score. Leave out names and links." };
    if (error.status === 401 || error.status === 403 || error.status === 404) {
      return { kind: "error", editable: false, message: "Questions are unavailable for this account or game." };
    }
    if (error.status === 409) return { kind: "error", editable: false, message: "This draft can no longer accept a question." };
    if (error.status === 429) return { kind: "error", editable: false, message: "Questions are busy or the practice allowance has been reached." };
  }
  return { kind: "error", editable: false, message: "An answer is unavailable. You can still keep this move or try again." };
}

export function PracticeMoveQuestion({ roomId, intent, report, visible }: {
  roomId: string; intent: StageIntent; report: StageReview; visible: boolean;
}) {
  const session = useContext(AccountPracticeSession);
  const [open, setOpen] = useState(false);
  const [question, setQuestion] = useState("");
  const [state, setState] = useState<QuestionState>({ kind: "idle" });
  const field = useRef<HTMLTextAreaElement>(null);
  const request = useRef<AbortController | null>(null);
  const id = useId();
  const editable = state.kind === "idle" || (state.kind === "error" && state.editable);
  useLayoutEffect(() => () => request.current?.abort(), []);
  useLayoutEffect(() => { if (open && visible) field.current?.focus(); }, [open, visible]);
  if (!session || report.questionsAvailable !== true || !visible) return null;
  const { getToken } = session;

  async function ask(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const text = question.trim();
    if (!editable || request.current || !text || text.length > 320 || document.hidden) return;
    const controller = new AbortController();
    request.current = controller;
    setState({ kind: "sending" });
    try {
      const answer = await requestWithSession<Answer>(getToken, stagePath(roomId, true) + "/question", {
        method: "POST", headers: { "Content-Type": "application/json" }, signal: controller.signal,
        body: JSON.stringify({ ...intent, receipt: report.receipt, question: text }),
      });
      if (controller.signal.aborted) return;
      const offered = new Set([...report.facts, ...(report.lessons ?? [])].map(fact => fact.text));
      if (answer.matchId !== intent.matchId || answer.revision !== intent.revision || !answer.move || !sameMove(answer.move, intent.move) ||
        !Array.isArray(answer.statements) || answer.statements.length > 3 || new Set(answer.statements).size !== answer.statements.length ||
        !answer.statements.every(statement => typeof statement === "string" && statement.trim() && offered.has(statement))) throw new Error("Invalid practice answer");
      setState({ kind: "answered", statements: answer.statements });
    } catch (error) {
      if (controller.signal.aborted) return;
      const next = failure(error);
      if (next.kind === "error" && next.editable) request.current = null;
      setState(next);
    }
  }

  return <div className="stage-question">
    <button type="button" className="text-button" aria-expanded={open} aria-controls={id}
      onClick={() => setOpen(!open)}>Ask about this move</button>
    <div id={id}>{open && <form onSubmit={ask}>
      <label htmlFor={id + "-field"}>Your question</label>
      <textarea ref={field} id={id + "-field"} rows={2} maxLength={320} value={question} readOnly={!editable}
        placeholder="How would this affect my score?" aria-describedby={id + "-notice"} onChange={event => setQuestion(event.target.value)} />
      <p id={id + "-notice"}>Asking uses one paid OpenAI request from the practice allowance. Only the question topic and visible move facts are sent.</p>
      <button type="submit" className="secondary" aria-disabled={!editable || !question.trim()}>Ask with AI</button>
      <div role="status" aria-live="polite" data-stage-question-status>
        {state.kind === "sending" && "Asking about this move…"}
        {state.kind === "error" && state.message}
        {state.kind === "answered" && <section data-stage-question-answer aria-label="Coach answer">
          {state.statements.length ? state.statements.map(statement => <p key={statement}>{statement}</p>) :
            <p>The visible facts don’t answer that question.</p>}
        </section>}
      </div>
    </form>}</div>
  </div>;
}
