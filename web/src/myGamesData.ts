import { useCallback, useEffect, useRef, useState } from "react";
import { APIError, requestJSON } from "./api";

export type PrivateGameData<T> =
  { status: "loading" } |
  { status: "ready"; data: T } |
  { status: "error"; message: string; missing: boolean };

export function myGameReplayPath(matchId: string, account = false) {
  return `/my-games/${account ? "account/" : ""}${encodeURIComponent(matchId)}/replay`;
}

export function myGameResultsPath(matchId: string, account = false) {
  return `/my-games/${account ? "account/" : ""}${encodeURIComponent(matchId)}/results`;
}

export function usePrivateGameData<T>(path: string, request = requestJSON, revalidateOnVisibility = false) {
  const [result, setResult] = useState<PrivateGameData<T>>({ status: "loading" });
  const [attempt, setAttempt] = useState(0);
  const activeRead = useRef<AbortController | undefined>(undefined);

  useEffect(() => {
    function clear() {
      activeRead.current?.abort();
      setResult({ status: "loading" });
    }
    async function read() {
      clear();
      if (revalidateOnVisibility && document.hidden) return;
      const controller = new AbortController();
      activeRead.current = controller;
      const { signal } = controller;
      try {
        const data = await request<T>(path, { signal });
        if (!signal.aborted) setResult({ status: "ready", data });
      } catch (error) {
        if (!signal.aborted) setResult({
          status: "error",
          message: error instanceof Error ? error.message : "Try again in a moment.",
          missing: error instanceof APIError && error.status === 404,
        });
      }
    }
    function revalidate(event: PageTransitionEvent) {
      if (event.persisted) void read();
    }
    function visibilityChanged() { void read(); }
    window.addEventListener("pageshow", revalidate);
    if (revalidateOnVisibility) {
      window.addEventListener("pagehide", clear);
      document.addEventListener("visibilitychange", visibilityChanged);
    }
    void read();
    return () => {
      window.removeEventListener("pageshow", revalidate);
      window.removeEventListener("pagehide", clear);
      document.removeEventListener("visibilitychange", visibilityChanged);
      activeRead.current?.abort();
    };
  }, [path, request, revalidateOnVisibility, attempt]);

  return { result, retry: useCallback(() => {
    activeRead.current?.abort();
    setResult({ status: "loading" });
    setAttempt(value => value + 1);
  }, []) };
}

export function useAccountGameRequest(getToken: () => Promise<string | null>, credentials: RequestCredentials = "omit") {
  return useCallback(async <T,>(path: string, options: RequestInit = {}) => {
    const token = await getToken();
    if (options.signal?.aborted) throw new DOMException("Request cancelled.", "AbortError");
    if (!token) throw new APIError(401, "Your sign-in session couldn’t be verified. Sign in again to continue.");
    const headers = new Headers(options.headers);
    headers.set("Authorization", `Bearer ${token}`);
    return requestJSON<T>(path, { ...options, headers, credentials: options.credentials ?? credentials });
  }, [getToken, credentials]);
}
