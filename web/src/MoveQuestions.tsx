import { useContext, useEffect, useId, useRef, useState, type FormEvent } from "react";
import { APIError, type Move } from "./api";
import { CoachSession, requestCoaching, sameMove } from "./privateCoach";

type Reveal = { roomId: string; matchId: string; revision: number; prediction?: Move; choice: Move; chatToken: string };
type Answer = { matchId: string; revision: number; choice: Move; statements: string[] };
type QuestionState = { kind: "idle" | "sending" } | { kind: "answered"; question: string; statements: string[] } |
  { kind: "error"; message: string };

function questionError(error: unknown) {
  if (error instanceof APIError) {
    if (error.status === 400) return "Ask about a line, score or bot reply, for example “Why this line?” Leave out names and links.";
    if (error.status === 401 || error.status === 403) return "Your session no longer has access to questions.";
    if (error.status === 409) return "This comparison has expired. Reveal the coach’s pick again.";
    if (error.status === 429) return "Questions are busy or the usage limit has been reached. You can still use the move comparison.";
  }
  return "Questions are unavailable right now. You can still use the move comparison.";
}

function QuestionForm({ roomId, matchId, revision, prediction, choice, chatToken }: Reveal) {
  const getToken = useContext(CoachSession);
  const [draft, setDraft] = useState("");
  const [state, setState] = useState<QuestionState>({ kind: "idle" });
  const pending = useRef<AbortController | null>(null);
  const fieldId = useId();
  const sending = state.kind === "sending";
  useEffect(() => () => pending.current?.abort(), []);

  async function ask(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const question = draft.trim();
    if (pending.current || !question || question.length > 320) return;
    const controller = new AbortController();
    pending.current = controller;
    setState({ kind: "sending" });
    try {
      const answer = await requestCoaching<Answer>(getToken, roomId, {
        action: "coach/questions", body: { matchId, revision, prediction, choice, chatToken, question },
      }, controller.signal);
      if (controller.signal.aborted) return;
      if (answer.matchId !== matchId || answer.revision !== revision || !answer.choice || !sameMove(answer.choice, choice) ||
        !Array.isArray(answer.statements) ||
        !answer.statements.every(statement => typeof statement === "string" && statement.trim())) {
        throw new Error("Unexpected answer");
      }
      setState({ kind: "answered", question, statements: answer.statements });
      setDraft("");
    } catch (error) {
      if (!controller.signal.aborted) setState({ kind: "error", message: questionError(error) });
    } finally {
      pending.current = null;
    }
  }

  return <form className="move-question-form" onSubmit={ask}>
    <p id={fieldId + "-privacy"}>When you ask, OpenAI receives your question and the visible facts for this move. Leave out names and links.</p>
    <label htmlFor={fieldId}>Your question</label>
    <textarea id={fieldId} rows={2} maxLength={320} placeholder="Why this line?" aria-describedby={fieldId + "-privacy " + fieldId + "-limit"}
      value={draft} onChange={event => setDraft(event.target.value)} readOnly={sending} />
    <small id={fieldId + "-limit"}>Up to 320 characters</small>
    <button type="submit" className="secondary" aria-disabled={sending || !draft.trim()}>Ask coach</button>
    <p role="status" className={state.kind === "error" || sending ? "live-coach-status" : "sr-only"}>
      {sending ? "Asking about this move…" : state.kind === "error" ? state.message : state.kind === "answered" ? "Coach answer ready." : ""}
    </p>
    {state.kind === "answered" && <section aria-label="Coach answer" className="move-question-answer">
      <p><strong>You asked</strong> · {state.question}</p>
      {state.statements.length ? state.statements.map((statement, index) => <p key={index}>{statement}</p>) :
        <p>The facts for this move don’t answer that question.</p>}
    </section>}
  </form>;
}

export function MoveQuestions(props: Reveal) {
  const [open, setOpen] = useState(false);
  const panelId = useId();
  return <div className="move-questions">
    <button type="button" className="text-button" aria-expanded={open} aria-controls={panelId}
      onClick={() => setOpen(!open)}>Ask about this move</button>
    <div id={panelId}>{open && <QuestionForm {...props} />}</div>
  </div>;
}
