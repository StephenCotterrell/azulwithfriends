import { roomPath, type RecordedPosition, type Room } from "./api";
import { rememberStartedBot } from "./botPreference";
import { planOpponentDraft } from "./opponentDraft";

// The lobby and room are separate documents. Carry the public deal across
// this navigation only. The room GET remains authoritative.
const key = "azul.solo-opening.v1";

export function enterSoloRoom(room: Room, coaching = false) {
  if (!coaching) rememberStartedBot(room);
  try {
    sessionStorage.removeItem(key);
    if (room.openingMotion && !document.hidden) {
      sessionStorage.setItem(key, JSON.stringify({ id: room.id, at: Date.now(), deal: room.openingMotion }));
    }
  } catch { /* The playable room does not require storage. */ }
  window.location.assign(roomPath(room.slug, room.variant) + (coaching ? "?coach=1" : ""));
}

export function takeOpeningHandoff() {
  try {
    const saved = sessionStorage.getItem(key);
    sessionStorage.removeItem(key);
    const navigation = performance.getEntriesByType("navigation")[0] as PerformanceNavigationTiming | undefined;
    if (navigation?.type === "navigate") return saved;
  } catch { /* No handoff on this navigation. */ }
  return null;
}

export function openingForRoom(saved: string | null, room: Room): RecordedPosition | undefined {
  if (!saved || !room.game || room.yourSeat !== 1 || !room.seats[1]?.isBot) return;
  try {
    const { id, at, deal } = JSON.parse(saved);
    // Bound the handoff to the navigation that followed the write, even if
    // the document or its initial room read then took a while to load.
    if (id === room.id && Math.abs(performance.timeOrigin - at) < 60_000 && deal.round === 1 && !deal.lastMove &&
        planOpponentDraft(deal, room.game, room.yourSeat).length) return deal;
  } catch { /* Stale, unavailable or malformed handoff. */ }
}
