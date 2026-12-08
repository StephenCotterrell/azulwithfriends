import { createContext } from "react";
import { APIError, requestJSON, type Move, type Room } from "./api";

export type TokenGetter = () => Promise<string | null>;
export const CoachSession = createContext<TokenGetter | null>(null);

export function sameMove(a: Move, b: Move) {
  return a.source === b.source && a.color === b.color && a.row === b.row;
}

export function isCoachingRoom(room: Room) {
  return room.yourSeat === 1 && room.game?.privateSolo === true && (room.game.variant ?? 5) === 5 && (room.variant ?? 5) === 5 &&
    !room.clockRules && !room.game.clock && room.seats.length === 2 &&
    room.seats.some(seat => seat.number === 1 && !seat.isBot) && room.seats.some(seat => seat.number === 2 && seat.isBot && seat.botLevel === "beginner");
}

type CoachRead = { action: "coach" | "bot-pick"; body: object } | { action: "history/explain"; params: URLSearchParams };

export async function requestLabs<T>(getToken: TokenGetter | null, path: string, options: RequestInit = {}) {
  const token = await getToken?.();
  if (options.signal?.aborted) throw new DOMException("Request cancelled", "AbortError");
  if (!token) throw new APIError(401, "Sign in again to use coaching.");
  const headers = new Headers(options.headers);
  headers.set("Authorization", `Bearer ${token}`);
  return requestJSON<T>(path, { ...options, headers, credentials: "same-origin", redirect: "error" });
}

export function requestCoaching<T>(getToken: TokenGetter | null, roomId: string, read: CoachRead, signal: AbortSignal) {
  const path = `/api/labs/rooms/${encodeURIComponent(roomId)}/${read.action}`;
  if (read.action === "history/explain") return requestLabs<T>(getToken, `${path}?${read.params}`, { signal });
  return requestLabs<T>(getToken, path, { signal, headers: { "Content-Type": "application/json" }, method: "POST", body: JSON.stringify(read.body) });
}

// An exact local ID only hints that a saved browser result could have a tip.
// The private endpoint still verifies the signed creator and the archived seat.
const practiceKey = "azul.labs.practice-matches.v1";
function practiceMatches(): string[] {
  try {
    const saved: unknown = JSON.parse(localStorage.getItem(practiceKey) || "[]");
    return Array.isArray(saved) ? saved.filter((id): id is string => typeof id === "string").slice(0, 64) : [];
  } catch { return []; }
}
export const knownPracticeMatch = (id: string) => practiceMatches().includes(id);

export function rememberPracticeMatch(id: string) {
  try { localStorage.setItem(practiceKey, JSON.stringify([id, ...practiceMatches().filter(item => item !== id)].slice(0, 64))); }
  catch { /* Account results can also rediscover an enrolled archive. */ }
}
