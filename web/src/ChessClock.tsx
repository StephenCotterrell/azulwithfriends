import { useEffect, useRef, useState } from "react";
import { formatClockRules, runningMilliseconds, type ClockRules, type GameClock } from "./api";
import "./chess-clock.css";

export function clockRulesFromForm(form: HTMLFormElement): ClockRules | undefined {
  const data = new FormData(form);
  if (!data.has("useClock")) return undefined;
  return { initialMinutes: Number(data.get("initialMinutes")), incrementSeconds: Number(data.get("incrementSeconds")) };
}

export function ClockSetup({ disabled }: { disabled: boolean }) {
  const [enabled, setEnabled] = useState(false);
  return <fieldset className="clock-setup" disabled={disabled}>
    <legend className="sr-only">Private game clock</legend>
    <label className="clock-toggle"><input type="checkbox" name="useClock" checked={enabled}
      onChange={event => setEnabled(event.target.checked)} />Use a chess clock</label>
    {enabled && <>
      <div className="clock-fields">
        <label>Minutes per player<input name="initialMinutes" type="number" min={1} max={120} step={1} defaultValue={10} required /></label>
        <label>Seconds added per move<input name="incrementSeconds" type="number" min={0} max={60} step={1} defaultValue={5} required /></label>
      </div>
      <p>Only your turn uses your time. If it runs out, your opponent wins.</p>
    </>}
  </fieldset>;
}

export function ClockSummary({ rules }: { rules: ClockRules }) {
  return <div className="clock-summary">
    <strong>Chess clock</strong>
    <p>{formatClockRules(rules)}</p>
    <small>Running out of time loses the game, even with more points.</small>
  </div>;
}

function clockTime(milliseconds: number) {
  const seconds = Math.ceil(milliseconds / 1000);
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
}

export function MatchClocks({ clock, turn, yourSeat, names }: {
  clock: GameClock; turn: number; yourSeat: number; names: [string, string];
}) {
  const initial = runningMilliseconds(clock);
  const target = useRef<{ turn: number; deadline?: string; localDeadline: number } | null>(null);
  const [tick, setTick] = useState({ turn, deadline: clock.deadline, remaining: initial });
  const sameTurn = tick.turn === turn && tick.deadline === clock.deadline;
  const activeTime = sameTurn ? Math.min(tick.remaining, initial) : initial;

  useEffect(() => {
    // A slow poll for the same turn may arrive late. Only a new server deadline can restore time.
    const projected = performance.now() + initial;
    const previous = target.current;
    const localDeadline = previous?.turn === turn && previous.deadline === clock.deadline
      ? Math.min(previous.localDeadline, projected) : projected;
    target.current = { turn, deadline: clock.deadline, localDeadline };
    let timer: number;
    function update() {
      const remaining = Math.max(0, localDeadline - performance.now());
      setTick({ turn, deadline: clock.deadline, remaining });
      if (remaining > 0) timer = window.setTimeout(update, Math.ceil(remaining % 1000) || 1000);
    }
    update();
    return () => window.clearTimeout(timer);
  }, [clock.deadline, clock.serverNow, turn, initial]);

  return <div className="match-clocks" role="group" aria-label="Player clocks">
    {names.map((name, index) => {
      const seat = index + 1;
      const label = seat === yourSeat ? "You" : name;
      const active = turn === seat;
      const time = clockTime(active ? activeTime : clock.remainingMs[index]);
      return <div key={seat} className="player-clock" data-clock-seat={seat} data-running={active}
        role="timer" aria-live="off" aria-label={`${label}, ${active ? "running" : "waiting"}, ${time}`}
        title={`${name} · ${active ? "Running" : "Waiting"}`}>
        <span className="clock-player"><i aria-hidden="true" />{active ? seat === yourSeat ? "Your turn" : "Their turn" : label}</span>
        <b className="clock-time">{time}</b>
      </div>;
    })}
  </div>;
}
