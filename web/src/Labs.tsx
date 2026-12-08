import { Component, lazy, Suspense, useEffect, useState, type ReactNode } from "react";
import { requestJSON } from "./api";
import { LabsFrame, labsPath } from "./LabsFrame";
import "./labs.css";

const LabsAuth = lazy(() => import("./LabsAuth"));
type Config = { enabled: boolean; publishableKey?: string };
type Setup = { status: "loading" | "disabled" | "error" } | { status: "enabled"; key: string };

// A broken SDK chunk or invalid public key should still leave a way back to the game.
class SignInBoundary extends Component<{ children: ReactNode; roomId?: string }, { failed: boolean }> {
  state = { failed: false };
  static getDerivedStateFromError() { return { failed: true }; }
  render() {
    if (this.state.failed) return <LabsFrame roomId={this.props.roomId}><p role="alert">Sign-in could not be loaded.</p>
      <a href={labsPath(this.props.roomId)}>Retry sign-in</a></LabsFrame>;
    return this.props.children;
  }
}

export function Labs({ roomId }: { roomId?: string }) {
  const [setup, setSetup] = useState<Setup>({ status: "loading" });
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    async function load() {
      try {
        const config = await requestJSON<Config>("/api/labs/config", { signal: controller.signal, credentials: "omit" });
        if (controller.signal.aborted) return;
        if (config.enabled === false) setSetup({ status: "disabled" });
        else if (config.enabled === true && typeof config.publishableKey === "string" && config.publishableKey) {
          setSetup({ status: "enabled", key: config.publishableKey });
        } else setSetup({ status: "error" });
      } catch {
        if (!controller.signal.aborted) setSetup({ status: "error" });
      }
    }
    void load();
    return () => controller.abort();
  }, [attempt]);

  if (setup.status === "enabled") return <SignInBoundary roomId={roomId}>
    <Suspense fallback={<LabsFrame roomId={roomId}><p role="status">Loading sign-in…</p></LabsFrame>}>
      <LabsAuth publishableKey={setup.key} roomId={roomId} />
    </Suspense>
  </SignInBoundary>;
  return <LabsFrame roomId={roomId}>
      {setup.status === "loading" && <p role="status">Checking Labs availability…</p>}
      {setup.status === "disabled" && <p>Labs is turned off.</p>}
      {setup.status === "error" && <><p role="alert">Couldn’t check Labs availability.</p>
        <button type="button" className="secondary" onClick={() => { setSetup({ status: "loading" }); setAttempt(n => n + 1); }}>Retry</button></>}
  </LabsFrame>;
}
