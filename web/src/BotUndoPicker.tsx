import { useId } from "react";
import { botUndoModes, type BotUndoMode } from "./api";

export function BotUndoPicker({ value, disabled, onChange }: {
  value: BotUndoMode; disabled: boolean; onChange: (mode: BotUndoMode) => void;
}) {
  const id = useId();
  return <div className="bot-undo-picker">
    <label htmlFor={id}>Undo</label>
    <select id={id} aria-describedby={`${id}-scope`} value={value} disabled={disabled}
      onChange={event => onChange(event.currentTarget.value as BotUndoMode)}>
      {Object.entries(botUndoModes).map(([mode, label]) => <option key={mode} value={mode}>{label}</option>)}
    </select>
    <small id={`${id}-scope`}>Current round only</small>
  </div>;
}
