export class APIError extends Error {
  constructor(readonly status: number, message: string) {
    super(message);
  }
}

export async function requestJSON<T>(path: string, options: RequestInit = {}): Promise<T> {
  // iOS 16.4 Home Screen apps support push, but lack AbortSignal.any.
  const controller = new AbortController();
  const abort = () => controller.abort();
  const timeout = window.setTimeout(abort, 15000);
  options.signal?.addEventListener("abort", abort, { once: true });
  if (options.signal?.aborted) abort();
  try {
    const response = await fetch(path, { cache: "no-store", ...options, signal: controller.signal }).catch(error => {
      if (options.signal?.aborted) throw error;
      throw new Error("Check your connection and try again.");
    });
    const data = await response.json().catch(() => null);
    if (!response.ok) {
      throw new APIError(response.status, typeof data?.error === "string" ? data.error : "The server couldn’t complete the request. Try again.");
    }
    if (data === null) throw new Error("The server response was incomplete. Check your connection and try again.");
    return data;
  } finally {
    window.clearTimeout(timeout);
    options.signal?.removeEventListener("abort", abort);
  }
}

export function postJSON<T>(path: string, body: object = {}, signal?: AbortSignal): Promise<T> {
  return requestJSON<T>(path, {
    method: "POST",
    signal,
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
}

export async function prepareHistoryBrowser() {
  const request = new AbortController();
  const timeout = window.setTimeout(() => request.abort(), 3000);
  const prepare = () => postJSON("/api/my-games/browser", {}, request.signal);
  try {
    // Serialize first-time issuance across tabs before they claim their seats.
    if (navigator.locks) {
      await navigator.locks.request("azul-history-browser", { signal: request.signal }, prepare);
    } else {
      await prepare();
    }
  } catch {
    // A failed history request should still allow the player to enter a game.
  } finally {
    window.clearTimeout(timeout);
  }
}

export const botPersonalities = {
  noob: { name: "First-timer", description: "Looks for a pattern line it can fill this turn." },
  beginner: { name: "Beginner", description: "Tries to fit more tiles onto its lines and keep extras off the floor." },
  intermediate: { name: "Intermediate", description: "Chooses the draft that looks best for its own board." },
  competitive: { name: "Competitive", description: "Weighs each draft against your strongest immediate reply." },
  tactical: { name: "Tactical", description: "Looks past your reply to plan a follow-up draft." },
  advanced: { name: "Advanced", description: "Looks several drafts ahead for scoring chances and opportunities to block you." },
  master: { name: "Master", description: "Searches furthest ahead, playing out the rest of the round when it can." },
} as const;
export type BotLevel = keyof typeof botPersonalities;
export const botUndoModes = { off: "Off", once: "Once per round", unlimited: "Unlimited" } as const;
export type BotUndoMode = keyof typeof botUndoModes;
export type Seat = { number: number; displayName: string; isBot: boolean; botLevel?: BotLevel };

export function seatName(seat: Seat) {
  return seat.isBot ? `${seat.displayName} (${botPersonalities[seat.botLevel ?? "competitive"].name})` : seat.displayName;
}

export type RematchResponse = "offer" | "accept" | "decline" | "cancel";

export const experimentalVariants = [4, 6, 7] as const;
export type ExperimentalVariant = typeof experimentalVariants[number];
export type Variant = 5 | ExperimentalVariant;

export function isExperimentalVariant(value: unknown): value is ExperimentalVariant {
  return value === 4 || value === 6 || value === 7;
}

export type HumanRematch = {
  attempt: number;
  offeredBy: number;
} & (
  { status: "offered" | "declined" | "cancelled" } |
  { status: "ready"; roomSlug: string }
);

export type ClockRules = { initialMinutes: number; incrementSeconds: number };
export type GameClock = { remainingMs: [number, number]; deadline?: string; serverNow: string };

export function formatClockRules(rules: ClockRules) {
  return `${rules.initialMinutes} min per player · +${rules.incrementSeconds} sec per move`;
}

export function runningMilliseconds(clock: GameClock) {
  return clock.deadline ? Math.max(0, Date.parse(clock.deadline) - Date.parse(clock.serverNow)) : 0;
}

export type Room = {
  id: string;
  slug: string;
  variant?: Variant;
  listed: boolean;
  seats: Seat[];
  yourSeat: number;
  game: Game | null;
  draftMotion?: DraftMotion;
  openingMotion?: RecordedPosition;
  clockRules?: ClockRules;
  humanRematch?: HumanRematch;
};

export type LobbyRoom = { slug: string; hostName: string; isHost: boolean };

const beginnerOnly = ["beginner"] as const;
const largerBoardLevels = ["beginner", "intermediate"] as const;

export function experimentalBotLevels(variant: ExperimentalVariant): readonly BotLevel[] {
  return variant === 4 ? beginnerOnly : largerBoardLevels;
}

export function roomPath(slug: string, variant?: Variant) {
  const section = isExperimentalVariant(variant) ? "/experimental" : "";
  return `${section}/room/${encodeURIComponent(slug)}`;
}

export const practiceRoomPath = (slug: string) => "/practice" + roomPath(slug);
export const practiceRoomAPI = (id: string) => "/api/practice/rooms/" + encodeURIComponent(id);

export function roomName(slug: string) {
  return slug.split("-").map(word => word.charAt(0).toUpperCase() + word.slice(1)).join(" ");
}

export function inviteURL(slug: string, variant?: Variant) {
  // A player on the old Railway host stays there to keep their guest cookie.
  // Invitations opened by a friend can use the public domain.
  const deployed = ["azulwithfriends.com", "www.azulwithfriends.com", "azulwithfriends-production.up.railway.app"];
  const origin = deployed.includes(window.location.hostname) ? "https://azulwithfriends.com" : window.location.origin;
  return new URL(roomPath(slug, variant), origin).href;
}

export const colors = ["blue", "yellow", "red", "black", "white", "green", "purple"] as const;
export type Color = typeof colors[number];
export function colorsForVariant(variant?: number): readonly Color[] {
  return colors.slice(0, isExperimentalVariant(variant) ? variant : 5);
}
export type Tile = Color | "first";
export type Move = { source: number; color: Color; row: number };
export type Board = {
  score: number;
  lines: { color: Color | ""; count: number }[];
  wall: boolean[][];
  floor: Tile[];
  bonus: { rows: number; columns: number; colors: number };
};
export type DraftPreview = Pick<Board, "lines" | "wall" | "floor"> & { move: Move };
export type RoundScore = { wall: number; penalty: number };
export type DraftBranch = {
  move: Move; taken: number; placed: number; toFloor: number; discarded: number;
  tookMarker: boolean; markerToFloor: boolean; completedLine: boolean; roundEnded: boolean; gameEnded: boolean;
  scoreBefore: number; scoreAfter: number; awarded: RoundScore; awardedBonus: Board["bonus"];
  ifScoredNow: RoundScore; bonusOnProjectedWall: Board["bonus"];
};
export type DraftAnalysis = { round: number; seat: number; actual: DraftBranch; alternatives: DraftBranch[] };

export type HistoricalTable = {
  variant?: Variant;
  round: number;
  turn: number;
  finished: boolean;
  factories: Color[][];
  center: Color[];
  markerInCenter: boolean;
  players: Board[];
  winners: number[];
  timedOutSeat?: number;
  lastMove?: (Move & { seat: number; count: number }) | null;
  lastRound?: { round: number; players: RoundScore[] } | null;
};

export type Game = HistoricalTable & {
  privateSolo?: boolean;
  matchId?: string;
  revision: number;
  anticipatedScores: [number, number];
  legalMoves: Move[];
  clock?: GameClock;
  undoMode?: BotUndoMode;
  canUndo?: boolean;
  undoUsedThisRound?: boolean;
};

export type RecordedPosition = HistoricalTable & { matchId: string; revision: number };
export type DraftMotion = {
  fromRevision: number;
  intermediate: RecordedPosition[];
};

export type HistoryEvent = {
  kind: "opening" | "baseline" | "draft" | "scoring" | "refill" | "final" | "timeout";
  table: HistoricalTable;
};

export type MatchHistory = {
  matchId: string;
  revision: number;
  complete: boolean;
  events: HistoryEvent[];
};

export type CompletedMatch = {
  matchId: string;
  completedAt: string;
  opponentName: string;
  opponentType: "human" | "bot";
  botLevel?: BotLevel;
  boardSize: Variant;
  result: "win" | "loss" | "tie";
  replayAvailable: boolean;
};

export type MyGamesHistory = { matches: CompletedMatch[]; practiceRoom?: string };
export type MyGameResults = {
  coachTipEligible?: true;
  botLevel?: BotLevel;
  completedAt: string;
  names: [string, string];
  yourSeat: number;
  winner: number;
  history?: MatchHistory;
};
export type MyGamesReplay = { history: MatchHistory; names: [string, string] };
