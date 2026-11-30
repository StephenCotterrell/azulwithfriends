import { botPersonalities, botUndoModes, experimentalBotLevels, isExperimentalVariant, type BotLevel, type BotUndoMode, type ExperimentalVariant } from "./api";

export type SoloAttempt = { id: string; level: BotLevel; variant?: ExperimentalVariant; undoMode: BotUndoMode };
type StoredSoloAttempt = Omit<SoloAttempt, "undoMode"> & { undoMode?: BotUndoMode };
const classicKey = "azul.solo-attempt.v1";
const experimentalKey = "azul.experimental.solo-attempt.v1";
const idPattern = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;

export function newSoloId(): string {
  if (typeof crypto.randomUUID === "function") return crypto.randomUUID();
  // Local Wi-Fi previews can use HTTP. getRandomValues remains available there.
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  bytes[6] = (bytes[6] & 0x0f) | 0x40;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  const hex = Array.from(bytes, byte => byte.toString(16).padStart(2, "0")).join("");
  return [hex.slice(0, 8), hex.slice(8, 12), hex.slice(12, 16), hex.slice(16, 20), hex.slice(20)].join("-");
}

export function findSoloAttempt(attempts: SoloAttempt[], variant: ExperimentalVariant | undefined, level: BotLevel) {
  return attempts.find(attempt => attempt.variant === variant && (!variant || attempt.level === level));
}

export function savedAttempts(experimental: boolean, fallback: SoloAttempt[] = []): SoloAttempt[] {
  try {
    const stored = JSON.parse(sessionStorage.getItem(experimental ? experimentalKey : classicKey) ?? "null");
    // Classic stores a single recoverable request. Experiments can have one per board size and difficulty.
    const candidates = Array.isArray(stored) && experimental ? stored : [stored];
    return candidates.filter((value): value is StoredSoloAttempt => {
      if (!value || typeof value.id !== "string" || !idPattern.test(value.id)) return false;
      if (value.undoMode !== undefined && (typeof value.undoMode !== "string" || !Object.hasOwn(botUndoModes, value.undoMode))) return false;
      return experimental ? isExperimentalVariant(value.variant) && experimentalBotLevels(value.variant).includes(value.level)
        : value.variant === undefined && typeof value.level === "string" && Object.hasOwn(botPersonalities, value.level);
    }).map(attempt => ({ ...attempt, undoMode: attempt.undoMode ?? "off" }));
  } catch { return fallback; }
}

export function storeAttempts(attempts: SoloAttempt[], experimental: boolean) {
  try {
    const key = experimental ? experimentalKey : classicKey;
    if (attempts.length) sessionStorage.setItem(key, JSON.stringify(experimental ? attempts : attempts[0]));
    else sessionStorage.removeItem(key);
    return true;
  } catch { return false; }
}

export function forgetRecoveredAttempt(roomId: string, experimental: boolean) {
  const attempts = savedAttempts(experimental);
  const remaining = attempts.filter(attempt => attempt.id !== roomId);
  if (remaining.length !== attempts.length) storeAttempts(remaining, experimental);
}
