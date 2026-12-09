import { createContext } from "react";
import { APIError, requestJSON, type Move, type Room } from "./api";

export type TokenGetter = () => Promise<string | null>;
export type PracticeSession = {
  getToken: TokenGetter;
  coachEnabled: boolean;
  setCoachEnabled: (enabled: boolean) => void;
};
export const AccountPracticeSession = createContext<PracticeSession | null>(null);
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

export async function requestWithSession<T>(getToken: TokenGetter | null, path: string, options: RequestInit = {}) {
  const token = await getToken?.();
  if (options.signal?.aborted) throw new DOMException("Request cancelled", "AbortError");
  if (!token) throw new APIError(401, "Sign in again to use coaching.");
  const headers = new Headers(options.headers);
  headers.set("Authorization", `Bearer ${token}`);
  return requestJSON<T>(path, { ...options, headers, credentials: "same-origin", redirect: "error" });
}

export const requestLabs = requestWithSession;

export function requestCoaching<T>(getToken: TokenGetter | null, roomId: string, read: CoachRead, signal: AbortSignal) {
  const path = `/api/labs/rooms/${encodeURIComponent(roomId)}/${read.action}`;
  if (read.action === "history/explain") return requestLabs<T>(getToken, `${path}?${read.params}`, { signal });
  return requestLabs<T>(getToken, path, { signal, headers: { "Content-Type": "application/json" }, method: "POST", body: JSON.stringify(read.body) });
}
