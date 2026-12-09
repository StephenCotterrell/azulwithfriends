import { useEffect, useState, type ReactNode } from "react";
import { practiceRoomPath } from "./api";
import { MyGamesAccount } from "./MyGamesAccount";
import { AccountPracticeSession, type TokenGetter } from "./privateCoach";
import { RoomPage } from "./RoomPage";

function PracticeNotice({ children }: { children: ReactNode }) {
  return <main className="room-page"><h1>Practice game</h1>
    {children}<p><a href="/my-games">Back to My Games</a></p>
  </main>;
}

function PracticeTable({ id, getToken }: { id: string; getToken: TokenGetter }) {
  const [visible, setVisible] = useState(() => !document.hidden);
  const [coachEnabled, setCoachEnabled] = useState(true);
  useEffect(() => {
    const hide = () => setVisible(false);
    const resume = () => setVisible(!document.hidden);
    window.addEventListener("pagehide", hide);
    window.addEventListener("pageshow", resume);
    document.addEventListener("visibilitychange", resume);
    return () => {
      window.removeEventListener("pagehide", hide);
      window.removeEventListener("pageshow", resume);
      document.removeEventListener("visibilitychange", resume);
    };
  }, []);
  if (!visible) return <PracticeNotice><p role="status">Opening practice game…</p></PracticeNotice>;
  return <AccountPracticeSession.Provider value={{ getToken, coachEnabled, setCoachEnabled }}>
    <RoomPage id={id} experimentalPath={false} openingHandoff={null} />
  </AccountPracticeSession.Provider>;
}

export function AccountPractice({ id }: { id: string }) {
  const unavailable = <PracticeNotice><p>Account practice is unavailable.</p></PracticeNotice>;
  return <MyGamesAccount requirePractice redirectPath={practiceRoomPath(id)} fallback={unavailable}
    loading={<PracticeNotice><p role="status">Opening practice game…</p></PracticeNotice>}
    showFailure={notice => <PracticeNotice>{notice}</PracticeNotice>}
    signedOut={controls => <PracticeNotice><p>Sign in to open this practice game.</p>
      <div className="my-games-account-actions">{controls}</div></PracticeNotice>}
    signedIn={session => <PracticeTable key={id} id={id} getToken={session.getToken} />} />;
}
