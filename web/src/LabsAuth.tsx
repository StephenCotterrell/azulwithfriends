import { useEffect, useState } from "react";
import { ClerkFailed, ClerkLoaded, ClerkLoading, ClerkProvider, SignInButton, useAuth, useClerk } from "@clerk/react";
import { APIError, requestJSON } from "./api";

type Access = { status: "checking" | "denied" | "expired" | "disabled" | "error" } | { status: "allowed"; title: string };

function PrivateLabs({ getToken }: { getToken: () => Promise<string | null> }) {
  const clerk = useClerk();
  const [access, setAccess] = useState<Access>({ status: "checking" });
  const [attempt, setAttempt] = useState(0);
  const [leaving, setLeaving] = useState(false);
  const [signOutError, setSignOutError] = useState(false);

  useEffect(() => {
    let current: AbortController | undefined;
    function clear() {
      current?.abort();
      setAccess({ status: "checking" });
    }
    async function check() {
      clear();
      if (document.hidden) return;
      const controller = new AbortController();
      current = controller;
      try {
        const token = await getToken();
        if (controller.signal.aborted) return;
        if (!token) { setAccess({ status: "expired" }); return; }
        const data = await requestJSON<{ title: string }>("/api/labs", {
          headers: { Authorization: `Bearer ${token}` }, credentials: "omit", signal: controller.signal,
        });
        if (controller.signal.aborted) return;
        if (typeof data.title !== "string" || !data.title.trim()) setAccess({ status: "error" });
        else setAccess({ status: "allowed", title: data.title });
      } catch (error) {
        if (controller.signal.aborted) return;
        if (error instanceof APIError && error.status === 401) setAccess({ status: "expired" });
        else if (error instanceof APIError && error.status === 403) setAccess({ status: "denied" });
        else if (error instanceof APIError && error.status === 404) setAccess({ status: "disabled" });
        else setAccess({ status: "error" });
      }
    }
    const recheck = () => { void check(); };
    const restored = (event: PageTransitionEvent) => { if (event.persisted) recheck(); };
    recheck();
    document.addEventListener("visibilitychange", recheck);
    window.addEventListener("pagehide", clear);
    window.addEventListener("pageshow", restored);
    return () => {
      current?.abort();
      document.removeEventListener("visibilitychange", recheck);
      window.removeEventListener("pagehide", clear);
      window.removeEventListener("pageshow", restored);
    };
  }, [getToken, attempt]);

  async function leave() {
    setLeaving(true);
    setSignOutError(false);
    try { await clerk.signOut({ redirectUrl: "/labs" }); }
    catch {
      setSignOutError(true);
      setLeaving(false);
      setAttempt(n => n + 1);
    }
  }
  if (leaving) return <p role="status">Signing out…</p>;
  const changeAccount = access.status === "denied" || access.status === "expired";
  return <>
    {access.status === "checking" && <p role="status">Checking your access…</p>}
    {access.status === "denied" && <><h2>Invite required</h2><p>This account hasn’t been invited to Labs.</p></>}
    {access.status === "expired" && <><h2>Sign in again</h2><p>Your session could not be verified.</p></>}
    {access.status === "disabled" && <p>Labs is turned off.</p>}
    {access.status === "error" && <p role="alert">Couldn’t check your access.</p>}
    {access.status === "allowed" && <h2>{access.title}</h2>}
    {signOutError && <p role="alert">Couldn’t sign out. Please try again.</p>}
    <div className="labs-actions">
      {access.status === "error" && <button type="button" className="secondary" onClick={() => setAttempt(n => n + 1)}>Retry</button>}
      <button type="button" className="secondary" onClick={() => void leave()}>{changeAccount ? "Use another account" : "Sign out"}</button>
    </div>
  </>;
}

function Session() {
  const { isLoaded, isSignedIn, sessionId, userId, getToken } = useAuth();
  if (!isLoaded) return <p role="status">Checking your session…</p>;
  if (!isSignedIn) return <><p>Sign in to check your Labs invitation.</p>
    <SignInButton mode="modal" forceRedirectUrl="/labs" signUpForceRedirectUrl="/labs"><button type="button">Sign in</button></SignInButton></>;
  // A different Clerk identity must never inherit another user's authorized render.
  return <PrivateLabs key={`${userId}:${sessionId}`} getToken={getToken} />;
}

export default function LabsAuth({ publishableKey }: { publishableKey: string }) {
  return <ClerkProvider publishableKey={publishableKey} afterSignOutUrl="/labs" prefetchUI={false}>
    <ClerkLoading><p role="status">Loading sign-in…</p></ClerkLoading>
    <ClerkFailed><p role="alert">Sign-in could not be loaded.</p><a href="/labs">Retry sign-in</a></ClerkFailed>
    <ClerkLoaded><Session /></ClerkLoaded>
  </ClerkProvider>;
}
