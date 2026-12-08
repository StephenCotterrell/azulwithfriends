import { useId } from "react";
import { botUndoModes, type BotUndoMode } from "./api";

const chipLabels = { off: "Undo off", once: "Undo once per round", unlimited: "Unlimited undo" } satisfies Record<BotUndoMode, string>;

export function BotUndoPicker({ value, disabled, onChange, chip = false }: {
  value: BotUndoMode; disabled: boolean; onChange: (mode: BotUndoMode) => void; chip?: boolean;
}) {
  const id = useId();
  return <div className={chip ? "bot-undo-picker bot-undo-chip" : "bot-undo-picker"}>
    <label htmlFor={id} className={chip ? "sr-only" : undefined}>Undo</label>
    <select id={id} aria-describedby={`${id}-scope`} value={value} disabled={disabled}
      onChange={event => onChange(event.currentTarget.value as BotUndoMode)}>
      {Object.entries(chip ? chipLabels : botUndoModes).map(([mode, label]) => <option key={mode} value={mode}>{label}</option>)}
    </select>
    <small id={`${id}-scope`}>Current round only</small>
  </div>;
}
