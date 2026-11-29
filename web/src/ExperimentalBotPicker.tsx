import { useId } from "react";
import { botPersonalities, type BotLevel } from "./api";

type Props = {
  levels: readonly BotLevel[];
  value: BotLevel;
  disabled: boolean;
  onChange: (level: BotLevel) => void;
};

export function ExperimentalBotPicker({ levels, value, disabled, onChange }: Props) {
  const group = useId();
  return <fieldset className="computer-difficulty" disabled={disabled}>
    <legend>Computer difficulty</legend>
    <div className="board-size-options">{levels.map(level => <label key={level}>
      <input type="radio" name={group} value={level} checked={level === value} onChange={() => onChange(level)} />
      <span>{botPersonalities[level].name}</span>
    </label>)}</div>
  </fieldset>;
}
