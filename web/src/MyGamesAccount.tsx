import { Component, lazy, Suspense, useEffect, useEffectEvent, useRef, useState, type ReactNode } from "react";
import { APIError, requestJSON, type CompletedMatch, type MyGamesHistory } from "./api";
import { useAccountGameRequest, usePrivateGameData } from "./myGamesData";
import type { MyGamesSession } from "./MyGamesClerk";

const MyGamesClerk = lazy(() => import("./MyGamesClerk"));
const claimPath = "/api/my-games/account/claim";
type AccountConfig = { enabled: boolean; publishableKey?: string };
type ClaimOffer = { count: number; confirmation?: string };
type ConfirmedClaim = { count: number; confirmation: string };
type ClaimReceipt = { gameCount: number; addedCount: number };
type TransferState = { status: "checking" | "transferring" | "empty" } |
  { status: "added"; addedCount: number } |
  { status: "error"; message: string };

export const browserTransferNotice = "Signing in or creating an account automatically adds this browser’s completed games to that account.";

function readConfig<T>(path: string, options: RequestInit = {}) {
  return requestJSON<T>(path, { ...options, credentials: "omit" });
}

class MyGamesSignInBoundary extends Component<{ children: ReactNode; failure: ReactNode }, { failed: boolean }> {
  state = { failed: false };
  static getDerivedStateFromError() { return { failed: true }; }
  render() { return this.state.failed ? this.props.failure : this.props.children; }
}

export function MyGamesAccount({ redirectPath, fallback, loading = fallback, showFailure, signedOut, signedIn }: {
  redirectPath: string;
  fallback: ReactNode;
  loading?: ReactNode;
  showFailure?: (notice: ReactNode) => ReactNode;
  signedOut: (controls: ReactNode) => ReactNode;
  signedIn: (session: MyGamesSession) => ReactNode;
}) {
  const { result, retry } = usePrivateGameData<AccountConfig>("/api/my-games/account/config", readConfig);
  if (result.status === "loading") return loading;
  if (result.status === "ready" && !result.data.enabled) return fallback;
  function failure(notice: ReactNode) {
    return showFailure ? showFailure(notice) : <>{notice}{fallback}</>;
  }
  if (result.status === "error" || !result.data.publishableKey) return failure(
    <section className="my-games-account" aria-label="My Games account">
      <p role="alert">Couldn’t check account availability.</p>
      <button type="button" className="secondary" onClick={retry}>Retry account check</button>
    </section>);

  const sdkFailure = failure(
    <section className="my-games-account" aria-label="My Games account">
      <p role="alert">Sign-in could not be loaded.</p>
      <a href={redirectPath}>Retry sign-in</a>
    </section>);
  return <MyGamesSignInBoundary failure={sdkFailure}>
    <Suspense fallback={loading}>
      <MyGamesClerk publishableKey={result.data.publishableKey} redirectPath={redirectPath} loading={loading}
        failure={sdkFailure} signedOut={signedOut} signedIn={signedIn} />
    </Suspense>
  </MyGamesSignInBoundary>;
}

function gameCount(count: number) {
  return `${count} ${count === 1 ? "game" : "games"}`;
}

function staleOffer(error: unknown) {
  return error instanceof APIError && (error.status === 404 || error.status === 409);
}

export function useBrowserGameTransfer(request: typeof requestJSON, onTransferred: () => void) {
  const [state, setState] = useState<TransferState>({ status: "checking" });
  const [attempt, setAttempt] = useState(0);
  const pending = useRef<ConfirmedClaim | null>(null);
  const transferred = useEffectEvent(onTransferred);

  useEffect(() => {
    const controller = new AbortController();
    const options = { signal: controller.signal, credentials: "same-origin" } as const;
    let started = false;
    let refreshedOffer = false;
    let retriedTransport = false;

    async function readOffer() {
      const { count, confirmation } = await request<ClaimOffer>(claimPath, options);
      if (controller.signal.aborted) return null;
      if (count === 0) {
        setState({ status: "empty" });
        return null;
      }
      if (count < 1 || !confirmation) throw new Error("The browser transfer could not be prepared.");
      const offer = { count, confirmation };
      pending.current = offer;
      return offer;
    }

    async function submit(claim: ConfirmedClaim) {
      const post = {
        ...options, method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(claim),
      };
      try {
        return await request<ClaimReceipt>(claimPath, post);
      } catch (error) {
        if (retriedTransport || controller.signal.aborted || (error instanceof APIError && error.status < 500)) throw error;
        // Reuse the exact offer so a lost response can return the prior receipt.
        retriedTransport = true;
        return request<ClaimReceipt>(claimPath, post);
      }
    }

    function pauseWhenHidden() {
      if (!document.hidden) return false;
      started = false;
      return true;
    }

    async function transfer() {
      setState({ status: "checking" });
      try {
        const claim = pending.current ?? await readOffer();
        if (!claim || pauseWhenHidden()) return;

        setState({ status: "transferring" });
        let receipt: ClaimReceipt;
        try {
          receipt = await submit(claim);
        } catch (error) {
          if (refreshedOffer || controller.signal.aborted || !staleOffer(error)) throw error;
          refreshedOffer = true;
          pending.current = null;
          const fresh = await readOffer();
          if (!fresh) {
            if (!controller.signal.aborted) transferred();
            return;
          }
          if (pauseWhenHidden()) return;
          receipt = await submit(fresh);
        }
        if (controller.signal.aborted) return;
        pending.current = null;
        setState({ status: "added", addedCount: receipt.addedCount });
        transferred();
      } catch (error) {
        if (controller.signal.aborted) return;
        const stale = staleOffer(error);
        if (stale) pending.current = null;
        const message = stale ? "The browser’s saved games changed. Try the transfer again." :
          error instanceof Error ? error.message : "Try again in a moment.";
        setState({ status: "error", message });
      }
    }

    function start() {
      if (started || document.hidden) return;
      started = true;
      void transfer();
    }
    document.addEventListener("visibilitychange", start);
    start();
    return () => {
      document.removeEventListener("visibilitychange", start);
      controller.abort();
    };
  }, [request, attempt]);

  return { state, retry: () => setAttempt(value => value + 1) };
}

export function BrowserGameTransferStatus({ transfer, accountLabel }: {
  transfer: ReturnType<typeof useBrowserGameTransfer>;
  accountLabel?: string;
}) {
  const { state, retry } = transfer;
  if (state.status === "checking" || state.status === "empty") return null;
  return <div className="my-games-transfer">
    {accountLabel && <p className="my-games-account-profile">Signed in as <strong>{accountLabel}</strong></p>}
    {state.status === "transferring" && <p role="status">Adding browser games to your account…</p>}
    {state.status === "added" && <p role="status">{state.addedCount > 0 ?
      `Added ${gameCount(state.addedCount)} to your account.` :
      "These games are already in your account."}</p>}
    {state.status === "error" && <>
      <p role="alert">Couldn’t add browser games. {state.message}</p>
      <button type="button" className="secondary" onClick={retry}>Retry transfer</button>
    </>}
  </div>;
}

export function SignedInMyGames({ session, browserGames, showMatches, onClaimed, browserView }: {
  session: MyGamesSession;
  browserGames: ReactNode;
  showMatches: (matches: CompletedMatch[]) => ReactNode;
  onClaimed: () => void;
  browserView: boolean;
}) {
  const [showBrowser, setShowBrowser] = useState(browserView);
  const [signingOut, setSigningOut] = useState(false);
  const [signOutError, setSignOutError] = useState(false);
  if (signingOut) return <>
    <p className="my-games-status" role="status">Signing out…</p>
    {browserGames}
  </>;

  async function signOut() {
    setSigningOut(true);
    setSignOutError(false);
    try { await session.signOut(); }
    catch {
      setSigningOut(false);
      setSignOutError(true);
    }
  }

  return <SignedInHistory session={session} showMatches={showMatches} browserGames={browserGames}
    showBrowser={showBrowser} onViewChange={setShowBrowser} onClaimed={onClaimed}
    onSignOut={() => void signOut()} signOutError={signOutError} />;
}

function SignedInHistory({ session, showMatches, browserGames, showBrowser, onViewChange, onClaimed, onSignOut, signOutError }: {
  session: MyGamesSession;
  showMatches: (matches: CompletedMatch[]) => ReactNode;
  browserGames: ReactNode;
  showBrowser: boolean;
  onViewChange: (browser: boolean) => void;
  onClaimed: () => void;
  onSignOut: () => void;
  signOutError: boolean;
}) {
  const request = useAccountGameRequest(session.getToken);
  const { result, retry } = usePrivateGameData<MyGamesHistory>("/api/my-games/account", request, true);
  const transfer = useBrowserGameTransfer(request, () => { retry(); onClaimed(); });
  const addingGames = transfer.state.status === "checking" || transfer.state.status === "transferring";
  return <>
    <section className="my-games-account" aria-label="My Games account">
      {session.accountLabel && <p className="my-games-account-profile">Signed in as <strong>{session.accountLabel}</strong></p>}
      <div className="my-games-account-actions">
        <div role="group" aria-label="Choose a history source">
          <button type="button" className="secondary" aria-pressed={!showBrowser} onClick={() => onViewChange(false)}>Account games</button>
          <button type="button" className="secondary" aria-pressed={showBrowser} onClick={() => onViewChange(true)}>Browser games</button>
        </div>
        <button type="button" className="text-button my-games-sign-out" onClick={onSignOut}>Sign out</button>
      </div>
      {signOutError && <p role="alert">Couldn’t sign out. Please try again.</p>}
      <BrowserGameTransferStatus transfer={transfer} />
    </section>
    {showBrowser ? browserGames : <>
      <p className="my-games-intro">Completed games saved to your account.</p>
      {result.status === "error" ?
        <div className="my-games-status"><p role="alert">Couldn’t load account games. {result.message}</p>
          <button type="button" className="secondary" onClick={retry}>Retry account games</button>
        </div> :
        result.status === "ready" && (!addingGames || result.data.matches.length > 0) ? showMatches(result.data.matches) :
          <p className="my-games-status" role="status">Loading account games…</p>}
    </>}
  </>;
}
