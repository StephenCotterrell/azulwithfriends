import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { colorsForVariant, type Board, type Tile } from "./api";
import { Ceramic, TilePatterns } from "./Ceramic";
import { PlayerBoard, SupplyTiles, type TileGroup } from "./TableBoard";
import { TableIcon } from "./TableActions";
import { revealLessonControls } from "./lesson-scroll";
import { practiceScenario as practice, type PracticeReply } from "./practiceScenario";
import "./tutorial.css";
import "./tutorial-board.css";
import "./opponent-lesson.css";

const palette = colorsForVariant(5);
type Step = "guide-pick" | "guide-place" | "opponent" | "free-pick" | "free-place" | "last-turn" | "done";

function pieces({ count, color }: TileGroup) {
  return `${count} ${color} ${count === 1 ? "tile" : "tiles"}`;
}

function yourDraft(reply: PracticeReply) {
  const { row, color, count } = reply.move;
  if (!row) return `You put ${pieces(reply.move)} on the floor.`;
  const line = reply.afterPlayer.player.lines[row - 1];
  const placed = line.count - practice.afterBot.player.lines[row - 1].count;
  const overflow = count - placed;
  return `${placed} ${color} ${placed === 1 ? "tile" : "tiles"} ${line.count === row ? "filled" : "went on"} line ${row}.${overflow ? ` ${overflow === 1 ? "One extra went" : `${overflow} extras went`} to the floor.` : ""}`;
}

function OpponentStrip({ board, scored }: { board: Board; scored: boolean }) {
  const row = practice.botMove.row;
  const line = board.lines[row - 1];
  const slots = Array.from({ length: row }, (_, i) => i >= row - line.count ? line.color || undefined : undefined);
  const newWall: Tile[] = [];
  if (scored) {
    board.wall.forEach((cells, r) => cells.forEach((filled, c) => {
      if (filled && !practice.afterBot.opponent.wall[r][c]) newWall.push(palette[(c - r + 5) % 5]);
    }));
  }
  return <aside className="practice-opponent" aria-label="Beginner's board">
    <h2>Beginner <small>· computer</small></h2>
    <span className="practice-points">{board.score} pts</span>
    <div className="practice-mini-line" role="img" aria-label={scored ? `New wall tiles: ${newWall.join(", ")}` : `Beginner's line ${row}, ${line.count} of ${row} ${line.color}`}>
      {scored ? "New wall tiles" : `Line ${row}`}
      <span>{(scored ? newWall : slots).map((tile, i) => <Ceramic key={i} color={tile}/>)}</span>
    </div>
    <div className="practice-mini-line" role="img" aria-label={`Beginner's floor: ${board.floor.map(tile => tile === "first" ? "first-player marker" : tile).join(", ") || "empty"}`}>
      Floor <span>{board.floor.length ? board.floor.map((tile, i) => <Ceramic color={tile} key={i}/>) : "—"}</span>
    </div>
  </aside>;
}

export function OpponentLesson({ handoff, onBack }: { handoff: ReactNode; onBack: () => void }) {
  const [step, setStep] = useState<Step>("guide-pick");
  const [selection, select] = useState<TileGroup | null>(null);
  const [reply, setReply] = useState<PracticeReply | null>(null);
  const page = useRef<HTMLElement>(null);
  const revealFromKeyboard = useRef<boolean | null>(null);
  const opening = step === "guide-pick" || step === "guide-place";
  const independent = step === "free-pick" || step === "free-place";
  const done = step === "done";
  const table = opening ? practice.opening : step === "opponent" ? practice.afterGuided :
    step === "last-turn" && reply ? reply.afterPlayer : done && reply ? reply.scored : practice.afterBot;
  const moves = opening ? [practice.guidedMove] : independent ? practice.replies.map(r => r.move) : [];
  // The inactive result card sizes the shared supply slot at the reader's text
  // size, including the full-game button and its description.
  const resultCard = reply ?? practice.replies[0];
  const guideId = opening ? "draft-selection" : undefined;

  useLayoutEffect(() => {
    page.current?.querySelector<HTMLElement>("h1")?.focus({ preventScroll: true });
  }, []);

  useLayoutEffect(() => {
    const keyboard = revealFromKeyboard.current;
    if (keyboard === null) return;
    revealFromKeyboard.current = null;
    const selector = step === "done" ? "[data-practice-result], .practice-result button" :
      step === "opponent" || step === "last-turn" ? ".practice-next" :
      step === "free-pick" ? ".supply button:enabled:not([tabindex='-1'])" :
      ".own [data-row]:enabled";
    revealLessonControls(page.current, selector, keyboard);
  }, [step]);

  function advance(next: Step, keyboard: boolean) {
    revealFromKeyboard.current = keyboard;
    setStep(next);
  }

  function pick(group: TileGroup, _button: HTMLButtonElement, keyboard: boolean) {
    select(group);
    advance(opening ? "guide-place" : "free-place", keyboard);
  }
  function place(row: number, clicks: number) {
    if (!selection || clicks > 1) return;
    if (step === "guide-place" && row === practice.guidedMove.row) {
      select(null);
      advance("opponent", clicks === 0);
    } else if (step === "free-place") {
      const result = practice.replies.find(({ move }) => move.source === selection.source && move.color === selection.color && move.row === row);
      if (!result) return;
      setReply(result);
      select(null);
      advance("last-turn", clicks === 0);
    }
  }
  function replay() {
    select(null);
    setReply(null);
    setStep("guide-pick");
    window.scrollTo(0, 0);
    page.current?.querySelector<HTMLElement>("h1")?.focus({ preventScroll: true });
  }

  const instructions: Record<Step, [string, string]> = {
    "guide-pick": ["Take both red diamonds from the factory.", "You and Beginner take turns choosing from these same tiles."],
    "guide-place": ["Put both reds on line 2.", "Then Beginner takes a turn."],
    opponent: ["Watch Beginner’s move", "Your reds filled line 2. The leftover blue and yellow moved to the center."],
    "free-pick": ["Your turn. Choose a center color.", "Beginner took all three blues for line 3. The ① went on its floor."],
    "free-place": [`Where will your ${selection?.color ?? ""} ${selection?.count === 1 ? "tile" : "tiles"} go?`, "Choose a line or the floor."],
    "last-turn": ["See round scores", reply ? yourDraft(reply) + " Beginner takes the last group." : ""],
    done: ["Round complete", reply?.botMove.color === "yellow" ?
      "You left Beginner two yellows for line 2. Its yellow, blue and white formed a column worth 6 wall points." :
      "You left Beginner one white for line 1. With the center and factories empty, both boards scored."],
  };
  const [title, detail] = instructions[step];
  const progress = opening ? 1 : step === "opponent" ? 2 : 3;
  return <main className="room-page playing lesson-page practice-page" data-exchange-step={step} ref={page}
    onKeyDown={event => { if (event.key === "Enter" && event.repeat) event.preventDefault(); }}>
    <TilePatterns/>
    <header className="lesson-header">
      <div className="lesson-heading"><p>Classic · Practice</p><h1 tabIndex={-1}>Play Beginner</h1></div>
      <a href="/">{done ? "Back to lobby" : "Skip practice"}</a>
    </header>
    <div className="lesson-progress"><span>{done ? "Practice complete" : opening ? "Your guided turn" : step === "opponent" ? "Beginner’s turn" : step === "last-turn" ? "Beginner’s last turn" : "Your practice turn"}</span>
      <div className="lesson-track" aria-hidden="true">{[1, 2, 3].map(n => <i key={n} className={n <= progress ? "filled" : undefined}/>)}</div></div>
    <div className="game-table playing tutorial-board practice-table">
      <OpponentStrip board={table.opponent} scored={done} />
      <div className="practice-supply-slot">
        <section className="supply" aria-label="Drafting area" aria-hidden={done || undefined} inert={done}>
          <h2 className="factory-title">Factories</h2>
          <SupplyTiles table={table} palette={palette} selected={selection} guideId={guideId}
            canPick={(source, color) => (step === "guide-pick" || step === "free-pick") && moves.some(move => move.source === source && move.color === color)}
            onPick={pick} />
        </section>
        <section key={done ? "result" : "sizer"} className="practice-result" aria-hidden={!done || undefined} inert={!done}>
          <h2 data-practice-result tabIndex={-1}>Round scores</h2>
          <dl>{(["You", "Beginner"] as const).map((who, i) =>
            <div key={who}><dt>{who}</dt><dd>+{resultCard.points[i].wall} wall · −{resultCard.points[i].penalty} floor</dd>
              <dd><strong>{i ? resultCard.scored.opponent.score : resultCard.scored.player.score}</strong> pts</dd></div>)}</dl>
          {handoff}
        </section>
      </div>
      {step === "opponent" || step === "last-turn" ?
        <button className="lesson-note lesson-score practice-next" type="button" data-tutorial-target={step === "opponent" || undefined}
          aria-labelledby="practice-next-label" aria-describedby="draft-selection"
          onClick={event => advance(step === "opponent" ? "free-pick" : "done", event.detail === 0)}>
          <strong id="practice-next-label">{title} <TableIcon name="forward"/></strong>
          <span id="draft-selection">{detail}</span>
        </button> :
        <section className="lesson-note practice-note" aria-label="Practice instruction">
          <div id="draft-selection" role="status" aria-atomic="true">
            <h2>{title}</h2>
            <p>{detail}</p>
          </div>
          {step === "free-place" && <button className="text-button" type="button" onClick={event => {
            select(null);
            advance("free-pick", event.detail === 0);
          }}>Change tiles</button>}
        </section>}
      <PlayerBoard player={table.player} palette={palette} seat={1} own name="Your board" alignedFloor guideId={guideId}
        selected={selection} legalMoves={moves} onPlace={place} previewMarker={selection?.source === 0 && table.markerInCenter}
        busy={false} saving={false} />
    </div>
    {done && <footer className="lesson-finish">
      <div className="lesson-actions">
        <button className="secondary" type="button" onClick={replay}>Replay practice</button>
        <button className="text-button" type="button" onClick={onBack}>Back to round 1</button>
      </div>
    </footer>}
  </main>;
}
