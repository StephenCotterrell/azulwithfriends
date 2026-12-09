import { Fragment, useCallback, type ReactNode } from "react";
import { ClerkFailed, ClerkLoaded, ClerkLoading, ClerkProvider, SignInButton, SignUpButton, useAuth, useClerk, useUser } from "@clerk/react";

export type MyGamesSession = {
  sessionId: string;
  accountLabel?: string;
  getToken: () => Promise<string | null>;
  signOut: () => Promise<void>;
};

type SessionView = {
  redirectPath: string;
  loading: ReactNode;
  signedOut: (controls: ReactNode) => ReactNode;
  signedIn: (session: MyGamesSession) => ReactNode;
};

function Session({ redirectPath, loading, signedOut, signedIn }: SessionView) {
  const { isLoaded, isSignedIn, sessionId, userId } = useAuth();
  const { user } = useUser();
  const clerk = useClerk();
  const getToken = useCallback(async () => {
    const session = clerk.session;
    if (!session || session.id !== sessionId || session.user.id !== userId) return null;
    const token = await session.getToken();
    const current = clerk.session;
    return current && current.id === sessionId && current.user.id === userId ? token : null;
  }, [clerk, sessionId, userId]);
  if (!isLoaded) return loading;
  if (!isSignedIn) return signedOut(<>
    <SignInButton mode="modal" forceRedirectUrl={redirectPath} signUpForceRedirectUrl={redirectPath}>
      <button type="button">Sign in</button>
    </SignInButton>
    <SignUpButton mode="modal" forceRedirectUrl={redirectPath} signInForceRedirectUrl={redirectPath}>
      <button type="button" className="secondary">Create account</button>
    </SignUpButton>
  </>);
  // Remount the private view on a Clerk account or session change.
  return <Fragment key={`${userId}:${sessionId}`}>{signedIn({
    sessionId,
    accountLabel: user && user.id === userId ?
      user.primaryEmailAddress?.emailAddress || user.fullName || user.username || user.firstName || undefined : undefined,
    getToken,
    signOut: () => clerk.signOut({ redirectUrl: "/my-games" }),
  })}</Fragment>;
}

export default function MyGamesClerk({ publishableKey, failure, ...view }: SessionView & {
  publishableKey: string;
  failure: ReactNode;
}) {
  return <ClerkProvider publishableKey={publishableKey} afterSignOutUrl="/my-games">
    <ClerkLoading>{view.loading}</ClerkLoading>
    <ClerkFailed>{failure}</ClerkFailed>
    <ClerkLoaded><Session {...view} /></ClerkLoaded>
  </ClerkProvider>;
}
