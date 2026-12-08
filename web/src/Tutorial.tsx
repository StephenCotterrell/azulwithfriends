import { useLayoutEffect, useRef, useState } from "react";
import { TilePatterns } from "./Ceramic";
import { FullGameHandoff } from "./FullGameHandoff";
import { OpponentLesson } from "./OpponentLesson";
import { TableIcon } from "./TableActions";
import { TutorialBoard } from "./TutorialBoard";
import { tutorialScenario } from "./tutorialScenario";
import "./tutorial.css";

const steps = ["factory", "blues", "center", "choose", "placed", "scored"] as const;
type Step = typeof steps[number];
type YellowLine = 1 | 2;

const blueDraft = { source: 1, color: "blue", count: 3 } as const;
const yellowDraft = { source: 0, color: "yellow", count: 2 } as const;

export function Tutorial() {
  const [step, setStep] = useState<Step>("factory");
  const [yellowLine, setYellowLine] = useState<YellowLine>(2);
  const [practiceLine, setPracticeLine] = useState<YellowLine | null>(null);
  const [practicing, setPracticing] = useState(false);
  const page = useRef<HTMLElement>(null);
  const keyboardAction = useRef(false);
  const returnToPracticeButton = useRef(false);
  const firstDraft = step === "factory" || step === "blues";
  const done = step === "scored";
  const fits = yellowLine === 2;
  const outcome = fits ? tutorialScenario.fit : tutorialScenario.spill;
  const table = firstDraft ? tutorialScenario.opening : step === "placed" ? outcome.beforeScoring :
    done ? outcome.scored : tutorialScenario.choice;
  const phase = step === "factory" || step === "center" ? "pick" :
    step === "blues" || step === "choose" ? "place" : "observe";
  const stepNumber = steps.indexOf(step) + 1;

  useLayoutEffect(() => {
    if (practicing) return;
    if (returnToPracticeButton.current) {
      page.current?.querySelector<HTMLButtonElement>("[data-practice-entry]")?.focus();
      returnToPracticeButton.current = false;
      keyboardAction.current = false;
      return;
    }
    if (!keyboardAction.current) return;
    const target = page.current?.querySelector<HTMLElement>(
      "[data-tutorial-target]:enabled:not([tabindex='-1']), [data-lesson-result]",
    );
    target?.focus({ preventScroll: true });
    target?.scrollIntoView({ block: "nearest" });
    keyboardAction.current = false;
  }, [step, practicing]);

  function pick() {
    setPracticeLine(null);
    setStep(firstDraft ? "blues" : "choose");
  }

  function place(row: number) {
    if (step === "blues" && row === 3) setStep("center");
    if (step === "choose" && (row === 1 || row === 2)) {
      setYellowLine(row);
      setStep("placed");
    }
  }

  const [title, detail] = {
    factory: ["Tap a blue flower on the first factory.", "One tap takes all three blues from that plate."],
    blues: ["Put the three blues on line 3.", "A pattern line holds just one color."],
    center: ["Take the two center yellows.", "Your factory sent one yellow star here. Your opponent took red and left the other."],
    choose: practiceLine ? [`Try the same yellows on line ${practiceLine}.`, "Start with the same two tiles and marker."] :
      ["Choose line 1 or 2 for the yellows.", "You took from the center first. The ① costs 1 point on your floor. You start next round."],
    placed: ["Score the round", `${fits ? "Both yellows fit." : "One yellow hit the floor."} No tiles remain. Full lines each add a wall tile.`],
    scored: [`You earned ${outcome.scored.player.score} points.`, fits ?
      "Yellow scored 1. Blue touched it and scored 2. The marker cost 1." :
      "Yellow and blue scored 1 each. The marker and spare yellow cost 1 each."],
  }[step];

  const instruction = done ? <div className="lesson-note" /> : step === "placed" ? <button type="button" className="lesson-note lesson-score" data-tutorial-target
    aria-labelledby="lesson-score-label" aria-describedby="tutorial-instruction" onClick={() => setStep("scored")}>
    <strong id="lesson-score-label">{title} <TableIcon name="forward" /></strong>
    <span id="tutorial-instruction">{detail}</span>
  </button> : <section className="lesson-note" aria-label="Lesson instruction">
    <div id="tutorial-instruction" role="status" aria-atomic="true">
      <h2>{title}</h2><p>{detail}</p>
    </div>
  </section>;
  const result = done ? <section className="lesson-note lesson-round-result" aria-labelledby="lesson-result-title">
    <div role="status" aria-atomic="true">
      <h2 id="lesson-result-title" tabIndex={-1} data-lesson-result>{title}</h2>
      <p>{detail}</p>
    </div>
    <p>{fits ? "Line 1 costs a point and leaves the tiles apart." :
      "Line 2 fits both and connects the wall tiles."}</p>
    <div className="lesson-actions">
      <button type="button" data-practice-entry onClick={() => { setPracticing(true); window.scrollTo(0, 0); }}>Practice with Beginner</button>
      <button type="button" className="secondary" onClick={() => { setPracticeLine(fits ? 1 : 2); setStep("choose"); }}>Try line {fits ? 1 : 2}</button>
      <button type="button" className="text-button" onClick={() => { setStep("factory"); window.scrollTo(0, 0); }}>Replay lesson</button>
    </div>
  </section> : undefined;

  if (practicing) return <OpponentLesson handoff={<FullGameHandoff />} onBack={() => {
    returnToPracticeButton.current = true;
    setPracticing(false);
  }} />;

  return <main className="room-page playing lesson-page" ref={page} data-lesson-step={step}
    onClickCapture={event => { keyboardAction.current = event.detail === 0; }}
    onKeyDown={event => { if (event.key === "Enter" && event.repeat) event.preventDefault(); }}>
    <TilePatterns />
    <header className="lesson-header">
      <div className="lesson-heading">
        <p>Classic · Round 1</p>
        <h1>Learn to play</h1>
      </div>
      <a href="/">Back to lobby</a>
    </header>
    <div className="lesson-rail">
      <div className="lesson-progress">
        <span>{done ? "Round complete" : `Step ${stepNumber} of ${steps.length}`}</span>
        <div className="lesson-track" aria-hidden="true">{steps.map((s, i) =>
          <i key={s} className={i < stepNumber ? "filled" : undefined} />)}</div>
      </div>
      <FullGameHandoff shortcut />
    </div>
    <TutorialBoard table={table} draft={firstDraft ? blueDraft : yellowDraft} phase={phase}
      rows={step === "blues" ? [3] : step === "choose" ? practiceLine ? [practiceLine] : [1, 2] : []}
      instruction={instruction} result={result} scoredRows={done ? [yellowLine, 3] : undefined}
      onPick={pick} onPlace={place} />
    {done && <p className="lesson-goal">A full wall row ends the game after that round. The highest score wins.</p>}
  </main>;
}
