import { useLayoutEffect, useRef, useState } from "react";
import { TilePatterns } from "./Ceramic";
import { FullGameHandoff } from "./FullGameHandoff";
import { OpponentLesson } from "./OpponentLesson";
import { revealLessonControls } from "./lesson-scroll";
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
  const revealFromKeyboard = useRef<boolean | null>(null);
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
      revealLessonControls(page.current, "[data-practice-entry]", true);
      returnToPracticeButton.current = false;
      return;
    }
    const keyboard = revealFromKeyboard.current;
    if (keyboard === null) return;
    revealFromKeyboard.current = null;
    revealLessonControls(page.current, "[data-tutorial-target]:enabled:not([tabindex='-1']), [data-lesson-result]", keyboard);
  }, [step, practicing]);

  function advance(next: Step, keyboard: boolean) {
    revealFromKeyboard.current = keyboard;
    setStep(next);
  }

  function pick(keyboard: boolean) {
    setPracticeLine(null);
    advance(firstDraft ? "blues" : "choose", keyboard);
  }

  function place(row: number, keyboard: boolean) {
    if (step === "blues" && row === 3) advance("center", keyboard);
    if (step === "choose" && (row === 1 || row === 2)) {
      setYellowLine(row);
      advance("placed", keyboard);
    }
  }

  const [title, detail] = {
    factory: ["Tap a blue flower on the first factory.", "One tap takes all three blues from that plate."],
    blues: ["Put the three blues on line 3.", "A pattern line holds just one color."],
    center: ["Take the two center yellows.", "Your factory sent one yellow star here. Your opponent took red and left the other."],
    choose: practiceLine ? [`Try the same yellows on line ${practiceLine}.`, "Start with the same two tiles and marker."] :
      ["Choose line 1 or 2 for the yellows.", "You took from the center first. The ① costs 1 point on your floor. You start next round."],
    placed: ["Score the round", `${fits ? "Both yellows fit." : "One yellow went to the floor."} No tiles remain. Each full line adds a wall tile.`],
    scored: [`You earned ${outcome.scored.player.score} points.`, fits ?
      "Yellow scored 1. Blue touched it and scored 2. The marker cost 1." :
      "Yellow and blue scored 1 each. The marker and spare yellow cost 1 each."],
  }[step];

  const instruction = step === "placed" ? <button type="button" className="lesson-note lesson-score" data-tutorial-target
    aria-labelledby="lesson-score-label" aria-describedby="tutorial-instruction" onClick={event => advance("scored", event.detail === 0)}>
    <strong id="lesson-score-label">{title} <TableIcon name="forward" /></strong>
    <span id="tutorial-instruction">{detail}</span>
  </button> : <section className="lesson-note" aria-label="Lesson instruction">
    <div id="tutorial-instruction" role="status" aria-atomic="true">
      <h2 tabIndex={done ? -1 : undefined} data-lesson-result={done || undefined}>{title}</h2><p>{detail}</p>
    </div>
  </section>;

  if (practicing) return <OpponentLesson handoff={<FullGameHandoff />} onBack={() => {
    returnToPracticeButton.current = true;
    setPracticing(false);
  }} />;

  return <main className="room-page playing lesson-page" ref={page} data-lesson-step={step}
    onKeyDown={event => { if (event.key === "Enter" && event.repeat) event.preventDefault(); }}>
    <TilePatterns />
    <header className="lesson-header">
      <div className="lesson-heading">
        <p>Classic · Round 1</p>
        <h1>Learn to play</h1>
      </div>
      <a href="/">{done ? "Back to lobby" : "Skip lesson"}</a>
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
      instruction={instruction} scoredRows={done ? [yellowLine, 3] : undefined}
      onPick={pick} onPlace={place} />
    {done && <footer className="lesson-finish">
      <p>{fits ? "On line 1, the spare yellow would cost a point and the wall tiles would be apart." :
        "On line 2, both yellows fit and the new wall tiles touch."}</p>
      <div className="lesson-actions">
        <button type="button" data-practice-entry onClick={() => { setPracticing(true); window.scrollTo(0, 0); }}>Practice with Beginner</button>
        <button type="button" className="secondary" onClick={event => { setPracticeLine(fits ? 1 : 2); advance("choose", event.detail === 0); }}>Try line {fits ? 1 : 2}</button>
        <button type="button" className="secondary" onClick={event => { window.scrollTo(0, 0); advance("factory", event.detail === 0); }}>Replay lesson</button>
      </div>
      <p className="lesson-goal">A full wall row ends the game after that round. The highest score wins.</p>
    </footer>}
  </main>;
}
