import type { ReactNode } from "react";
import { roomPath } from "./api";
import { ThemeToggle } from "./ThemeToggle";

export function labsPath(roomId?: string) {
  return roomId ? roomPath(roomId) + "?coach=1" : "/labs";
}

export function LabsFrame({ roomId, children }: { roomId?: string; children: ReactNode }) {
  return <main className="labs-page">
    <header className="labs-header">
      {roomId ? <a href={roomPath(roomId)}>Play without coaching</a> : <a href="/">Back to game</a>}
      <ThemeToggle />
    </header>
    <h1>{roomId ? "Private coaching" : "Labs"}</h1>
    <section className="labs-access" aria-label="Labs access">{children}</section>
  </main>;
}
