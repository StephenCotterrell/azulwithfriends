import { useState, type ReactNode } from "react";
import { requestJSON, roomName, roomPath, type BotLevel, type CompletedMatch, type MyGamesHistory, type Variant } from "./api";
import { MyGamesAccount } from "./MyGamesAccount";
import type { MyGamesSession } from "./MyGamesClerk";
import { myGameReplayPath, useAccountGameRequest, usePrivateGameData, type PrivateGameData } from "./myGamesData";

type RecentRoom = {
  slug: string;
  variant: Variant;
  opponentName?: string;
  botLevel?: BotLevel;
  matchId?: string;
  state: "active" | "waiting";
  activityAt: string;
};

export type RecentGame = {
  id: string;
  opponentName: string;
  botLevel?: BotLevel;
  boardSize: Variant;
  date: string;
} & (
  { status: "in-progress" | "waiting"; href: string } |
  { status: "completed"; result: CompletedMatch["result"]; href?: string }
);

export type RecentGamesState = {
  games: RecentGame[];
  loading: boolean;
  error: string;
  retry: () => void;
};

function recentGames(rooms: RecentRoom[], browserMatches: CompletedMatch[], accountMatches: CompletedMatch[]) {
  const games = new Map<string, RecentGame>();
  for (const room of rooms) {
    const id = room.matchId || `room:${room.slug}`;
    games.set(id, {
      id,
      href: roomPath(room.slug, room.variant),
      opponentName: room.opponentName || roomName(room.slug),
      botLevel: room.botLevel,
      boardSize: room.variant,
      date: room.activityAt,
      status: room.state === "active" ? "in-progress" : "waiting",
    });
  }

  // A game can finish between the room and history reads. Prefer its completed
  // record, and use the account replay when that session can open it.
  for (const [matches, account] of [[browserMatches, false], [accountMatches, true]] as const) {
    for (const match of matches) {
      const previous = games.get(match.matchId);
      if (!match.replayAvailable && previous?.status === "completed" && previous.href) continue;
      games.set(match.matchId, {
        id: match.matchId,
        href: match.replayAvailable ? myGameReplayPath(match.matchId, account) : undefined,
        opponentName: match.opponentName,
        botLevel: match.botLevel,
        boardSize: match.boardSize,
        date: match.completedAt,
        status: "completed",
        result: match.result,
      });
    }
  }

  return [...games.values()].sort((a, b) => Date.parse(b.date) - Date.parse(a.date) || a.id.localeCompare(b.id)).slice(0, 3);
}

function SignedInRecentGames({ session, render }: {
  session: MyGamesSession;
  render: (account: PrivateGameData<MyGamesHistory>) => ReactNode;
}) {
  const request = useAccountGameRequest(session.getToken);
  const { result } = usePrivateGameData<MyGamesHistory>("/api/my-games/account", request, true);
  return render(result);
}

function RecentGamesLookup({ children, retry }: {
  children: (state: RecentGamesState) => ReactNode;
  retry: () => void;
}) {
  const { result: rooms } = usePrivateGameData<{ rooms: RecentRoom[] }>("/api/my-games/recent-rooms", requestJSON, true);
  const { result: browser } = usePrivateGameData<MyGamesHistory>("/api/my-games", requestJSON, true);

  function render(account?: PrivateGameData<MyGamesHistory>, accountFailed = false) {
    const reads = [rooms, browser, account];
    const loading = reads.some(result => result?.status === "loading");
    const failed = accountFailed || reads.some(result => result?.status === "error");
    const games = recentGames(rooms.status === "ready" ? rooms.data.rooms : [],
      browser.status === "ready" ? browser.data.matches : [], account?.status === "ready" ? account.data.matches : []);
    return children({ games, loading, error: failed ? `Couldn’t load ${games.length ? "all " : ""}recent games.` : "", retry });
  }

  return <MyGamesAccount redirectPath="/my-games" fallback={render()}
    loading={render({ status: "loading" })} showFailure={() => render(undefined, true)}
    signedOut={() => render()} signedIn={session => <SignedInRecentGames session={session} render={render} />} />;
}

export function RecentGamesData({ children }: { children: (state: RecentGamesState) => ReactNode }) {
  const [attempt, setAttempt] = useState(0);
  return <RecentGamesLookup key={attempt} retry={() => setAttempt(value => value + 1)}>{children}</RecentGamesLookup>;
}
