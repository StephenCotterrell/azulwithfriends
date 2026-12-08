import { createContext } from "react";
import { APIError, requestJSON, type Move, type Room } from "./api";

type TokenGetter = () => Promise<string | null>;
export const CoachSession = createContext<TokenGetter | null>(null);

export function sameMove(a: Move, b: Move) {
  return a.source === b.source && a.color === b.color && a.row === b.row;
}

export function isCoachingRoom(room: Room) {
  return room.yourSeat === 1 && room.game?.privateSolo === true && (room.game.variant ?? 5) === 5 && (room.variant ?? 5) === 5 &&
    !room.clockRules && !room.game.clock && room.seats.length === 2 &&
    room.seats.some(seat => seat.number === 1 && !seat.isBot) && room.seats.some(seat => seat.number === 2 && seat.isBot && seat.botLevel === "beginner");
}

type CoachRead = { action: "coach" | "coach/questions" | "bot-pick"; body: object } | { action: "history/explain"; params: URLSearchParams };

export async function requestCoaching<T>(getToken: TokenGetter | null, roomId: string, read: CoachRead, signal: AbortSignal) {
  const token = await getToken?.();
  if (signal.aborted) throw new DOMException("Request cancelled", "AbortError");
  if (!token) throw new APIError(401, "Sign in again to use coaching.");
  const path = `/api/labs/rooms/${encodeURIComponent(roomId)}/${read.action}`;
  const headers = new Headers({ Authorization: `Bearer ${token}` });
  // The bearer grants Labs access. The existing same-origin cookie identifies the seat.
  const options = { headers, credentials: "same-origin", redirect: "error", signal } as const;
  if (read.action === "history/explain") return requestJSON<T>(`${path}?${read.params}`, options);
  headers.set("Content-Type", "application/json");
  return requestJSON<T>(path, { ...options, method: "POST", body: JSON.stringify(read.body) });
}
