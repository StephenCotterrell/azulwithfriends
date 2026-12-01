import { Component, lazy, Suspense, useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { APIError, requestJSON, type CompletedMatch, type MyGamesHistory } from "./api";
import { useAccountGameRequest, usePrivateGameData } from "./myGamesData";
import type { MyGamesSession } from "./MyGamesClerk";

const MyGamesClerk = lazy(() => import("./MyGamesClerk"));
const claimPath = "/api/my-games/account/claim";
type AccountConfig = { enabled: boolean; publishableKey?: string };
type ClaimOffer = { count: number; confirmation?: string };
type ConfirmedClaim = { count: number; confirmation: string };
type ClaimReceipt = { gameCount: number; addedCount: number };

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

function ClaimBrowserGames({ request, onClaimed }: { request: typeof requestJSON; onClaimed: () => void }) {
  const withBrowser = useCallback<typeof requestJSON>((path, options) =>
    request(path, { ...options, credentials: "same-origin" }), [request]);
  const { result, retry } = usePrivateGameData<ClaimOffer>(claimPath, withBrowser, true);
  const [confirmed, setConfirmed] = useState<ConfirmedClaim | null>(null);
  const [receipt, setReceipt] = useState<ClaimReceipt | null>(null);
  const [retrying, setRetrying] = useState(false);
  const [error, setError] = useState("");
  const write = useRef<AbortController | null>(null);
  const confirmationHeading = useRef<HTMLHeadingElement>(null);
  useEffect(() => () => write.current?.abort(), []);
  useEffect(() => {
    if (confirmed) confirmationHeading.current?.focus();
  }, [confirmed]);

  async function confirm(claim: ConfirmedClaim) {
    if (write.current) return;
    const controller = new AbortController();
    write.current = controller;
    setError("");
    setRetrying(true);
    try {
      const claimed = await withBrowser<ClaimReceipt>(claimPath, {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify(claim), signal: controller.signal,
      });
      if (controller.signal.aborted) return;
      setReceipt(claimed);
      setConfirmed(null);
      retry();
      onClaimed();
    } catch (cause) {
      if (controller.signal.aborted) return;
      if (cause instanceof APIError && cause.status === 409) {
        setConfirmed(null);
        retry();
      }
      setError(cause instanceof Error ? cause.message : "The transfer couldn’t be confirmed.");
    } finally {
      write.current = null;
      if (!controller.signal.aborted) setRetrying(false);
    }
  }

  const offer = result.status === "ready" && result.data.count > 0 && result.data.confirmation ?
    { count: result.data.count, confirmation: result.data.confirmation } : null;
  return <>
    {receipt && <p role="status">{receipt.addedCount > 0 ?
      `Added ${gameCount(receipt.addedCount)} to your account.` :
      "These games are already in your account."}</p>}
    {error && <p role="alert">{error}</p>}
    {confirmed ? <div className="my-games-claim" role="group" aria-labelledby="confirm-my-games-transfer">
      <h3 ref={confirmationHeading} tabIndex={-1} id="confirm-my-games-transfer">Confirm transfer</h3>
      <p>Move {confirmed.count} completed {confirmed.count === 1 ? "game" : "games"} from this browser to your account. After the transfer, sign in to see them again. Finish any other games you want to add before confirming.</p>
      <div className="my-games-account-actions">
        <button type="button" disabled={retrying} onClick={() => void confirm(confirmed)}>
          {retrying ? "Transferring…" : error ? "Retry transfer" : "Confirm transfer"}
        </button>
        <button type="button" className="secondary" disabled={retrying} onClick={() => {
          setConfirmed(null);
          setError("");
          retry();
        }}>Cancel</button>
      </div>
    </div> : offer ? <div className="my-games-claim">
      <p>This browser has {offer.count} completed {offer.count === 1 ? "game" : "games"} available to add to your account.</p>
      <button type="button" className="secondary" onClick={() => { setError(""); setConfirmed(offer); }}>Add games to account</button>
    </div> : result.status === "error" && <div className="my-games-claim">
      <p role="alert">Couldn’t check this browser for games. {result.message}</p>
      <button type="button" className="secondary" onClick={retry}>Retry browser check</button>
    </div>}
  </>;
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
    showBrowser={showBrowser} onViewChange={setShowBrowser} onClaimed={() => { setShowBrowser(false); onClaimed(); }}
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
      <ClaimBrowserGames request={request} onClaimed={() => { retry(); onClaimed(); }} />
    </section>
    {showBrowser ? browserGames : <>
      <p className="my-games-intro">Completed games saved to your account.</p>
      {result.status === "ready" ? showMatches(result.data.matches) :
        result.status === "loading" ? <p className="my-games-status" role="status">Loading account games…</p> :
          <div className="my-games-status"><p role="alert">Couldn’t load account games. {result.message}</p>
            <button type="button" className="secondary" onClick={retry}>Retry account games</button>
          </div>}
    </>}
  </>;
}
