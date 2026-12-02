import { Component, type RefObject } from "react";
import type { DraftMotion, Game } from "./api";
import { centerFlightBends, type TileBounds } from "./centerFlight";
import { planDraft, planOpponentDraft, type DraftPosition, type TileAddress, type TileTransfer } from "./opponentDraft";
import "./opponent-draft-motion.css";

type DraftPlan = { seat: number; revision: number; transfers: TileTransfer[] };
type FlightSource = { transfer: TileTransfer; start: TileBounds; ceramic: HTMLElement };
type CapturedDraft = { first: DraftPlan; sources: FlightSource[]; reply: DraftPlan | null };
type FlightFrame = {
  layer: HTMLDivElement;
  paths: { piece: HTMLSpanElement; keyframes: Keyframe[] }[];
  arriving: HTMLElement[];
};
type Props = {
  table: RefObject<HTMLDivElement | null>;
  game: Game;
  yourSeat: number;
  liveRoomUpdate: boolean;
  acceptedDraft?: DraftMotion;
  enabled: boolean;
};

const liveSupply = ".supply:not([data-draft-stage])";

function tileAt(table: HTMLElement, supply: HTMLElement, address: TileAddress) {
  switch (address.kind) {
    case "factory":
      return supply.querySelector<HTMLElement>(`[data-source="${address.source}"][data-draft-slot="${address.index}"] > .ceramic`);
    case "center":
      return supply.querySelector<HTMLElement>(`[data-source="0"][data-color="${address.color}"] > .ceramic`);
    case "centerMarker":
      return supply.querySelector<HTMLElement>(".first-marker:not(.draft-sizer) > .ceramic");
    case "pattern":
      return table.querySelectorAll<HTMLElement>(`[data-draft-seat="${address.seat}"] [data-draft-pattern="${address.row}"] .ceramic`)[address.index];
    case "floor":
      return table.querySelector<HTMLElement>(`[data-draft-seat="${address.seat}"] [data-draft-floor="${address.index}"] > .ceramic`);
    case "freeMarker":
      return table.querySelector<HTMLElement>(`[data-draft-seat="${address.seat}"] .board-header h2`);
    case "discard":
      return table.querySelector<HTMLElement>(`[data-draft-seat="${address.seat}"] .floor li:last-child > .ceramic`);
  }
}

function captureSources(table: HTMLElement, supply: HTMLElement, plan: DraftPlan) {
  const sources: FlightSource[] = [];
  for (const transfer of plan.transfers) {
    const tile = tileAt(table, supply, transfer.from);
    if (!tile?.classList.contains(transfer.tile)) return null;
    const start = tile.getBoundingClientRect();
    if (!start.width || !start.height) return null;
    sources.push({ transfer, start, ceramic: tile.cloneNode(true) as HTMLElement });
  }
  return sources;
}

function step(after: DraftPosition, transfers: TileTransfer[]): DraftPlan | null {
  return after.lastMove && transfers.length ? { seat: after.lastMove.seat, revision: after.revision, transfers } : null;
}

function transform(start: TileBounds, end: TileBounds) {
  return `translate3d(${end.x}px, ${end.y}px, 0) scale(${end.width / start.width}, ${end.height / start.height})`;
}

function prepareFrame(table: HTMLElement, supply: HTMLElement, plan: DraftPlan, sources: FlightSource[], showOwnBoard: boolean): FlightFrame | null {
  const layer = document.createElement("div");
  layer.className = "opponent-draft-flight";
  layer.dataset.seat = String(plan.seat);
  layer.dataset.revision = String(plan.revision);
  layer.setAttribute("aria-hidden", "true");
  layer.inert = true;

  const marker = tileAt(table, supply, { kind: "centerMarker" })?.getBoundingClientRect();
  const viewport = { width: document.documentElement.clientWidth, height: window.innerHeight };
  const paths: FlightFrame["paths"] = [];
  const arriving: HTMLElement[] = [];
  for (const { transfer, start, ceramic } of sources) {
    const target = tileAt(table, supply, transfer.to);
    if (!target) return null;
    const rect = target.getBoundingClientRect();
    if (!rect.width || !rect.height) return null;

    let end: TileBounds = rect;
    const { kind } = transfer.to;
    const exits = kind === "discard" || kind === "freeMarker";
    if (kind === "freeMarker") {
      // A full floor still awards first turn, but there is no penalty slot.
      const size = Math.min(rect.height, 24);
      end = { x: rect.x, y: rect.y, width: size, height: size };
    } else if (kind === "discard") {
      end = { x: rect.x + rect.width / 2, y: rect.y, width: rect.width, height: rect.height };
    } else {
      if (!target.classList.contains(transfer.tile)) return null;
      // Keep the final supply, and your board on your turn, visible for a quick reply.
      if (kind !== "center" && !showOwnBoard) arriving.push(target);
    }

    const piece = document.createElement("span");
    piece.className = "opponent-draft-tile";
    piece.dataset.tile = transfer.tile;
    piece.dataset.from = transfer.from.kind;
    piece.dataset.to = kind;
    piece.style.width = `${start.width}px`;
    piece.style.height = `${start.height}px`;
    piece.append(ceramic);
    layer.append(piece);
    const bends = kind === "center" && marker?.width && marker.height ? centerFlightBends(start, end, marker, viewport) : [];
    paths.push({ piece, keyframes: [
      { transform: transform(start, start), offset: 0 },
      ...bends.map(({ bounds, offset }) => ({ transform: transform(start, bounds), offset })),
      { transform: transform(start, end), opacity: exits ? 0 : 1, offset: 1 },
    ] });
  }
  return { layer, paths, arriving };
}

export class OpponentDraftMotion extends Component<Props, object, CapturedDraft | null> {
  private reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)");
  private stopFlight: (() => void) | null = null;

  // Capture current tile geometry before React commits the authoritative board.
  getSnapshotBeforeUpdate(previous: Props): CapturedDraft | null {
    const { table, game, yourSeat, liveRoomUpdate, acceptedDraft, enabled } = this.props;
    const root = table.current;
    if (!root || !enabled || !previous.enabled || document.hidden || this.reducedMotion.matches ||
        previous.yourSeat !== yourSeat || !HTMLElement.prototype.animate || previous.game.revision === game.revision) return null;

    let first: DraftPlan | null;
    let reply: DraftPlan | null = null;
    if (acceptedDraft) {
      if (previous.game.turn !== yourSeat || acceptedDraft.fromRevision !== previous.game.revision ||
          acceptedDraft.intermediate.length > 1) return null;
      const intermediate = acceptedDraft.intermediate[0];
      const afterFirst = intermediate ?? game;
      first = step(afterFirst, planDraft(previous.game, afterFirst));
      if (intermediate) {
        reply = step(game, planDraft(intermediate, game));
        if (!reply) return null;
      }
    } else {
      if (!liveRoomUpdate) return null;
      first = step(game, planOpponentDraft(previous.game, game, yourSeat));
    }
    const supply = root.querySelector<HTMLElement>(liveSupply);
    if (!first || !supply) return null;
    const sources = captureSources(root, supply, first);
    return sources ? { first, sources, reply } : null;
  }

  componentDidUpdate(previous: Props, _state: object, captured: CapturedDraft | null) {
    const { table, game, enabled } = this.props;
    if (!enabled || game.revision !== previous.game.revision || game.matchId !== previous.game.matchId) this.stopFlight?.();
    if (captured && table.current) this.play(table.current, captured);
  }

  componentWillUnmount() {
    this.stopFlight?.();
  }

  private play(table: HTMLElement, { first, sources, reply }: CapturedDraft) {
    const supply = table.querySelector<HTMLElement>(liveSupply);
    if (!supply) return;
    let staged: HTMLElement | null = null;
    if (reply) {
      // The actual Center position can depend on which groups exist, especially
      // on small boards. Measure a hidden rendering of the confirmed supply.
      staged = table.querySelector<HTMLElement>("[data-draft-stage]");
      if (!staged) return;
      const { x, y, width } = supply.getBoundingClientRect();
      Object.assign(staged.style, { left: `${x}px`, top: `${y}px`, width: `${width}px` });
    }
    const { yourSeat, game } = this.props;
    const firstFrame = prepareFrame(table, staged ?? supply, first, sources, first.seat === yourSeat && game.turn === yourSeat);
    if (!firstFrame) return;
    const frames = [firstFrame];
    if (reply && staged) {
      const replySources = captureSources(table, staged, reply);
      if (!replySources) return;
      const replyFrame = prepareFrame(table, supply, reply, replySources, false);
      if (!replyFrame) return;
      frames.push(replyFrame);
    }
    this.playFrames(table, frames);
  }

  private playFrames(table: HTMLElement, frames: FlightFrame[]) {
    const listeners = new AbortController();
    const { signal } = listeners;
    let frame: FlightFrame | undefined;
    let animations: Animation[] = [];
    const clearFrame = () => {
      for (const animation of animations) {
        animation.onfinish = null;
        animation.cancel();
      }
      for (const tile of frame?.arriving ?? []) tile.removeAttribute("data-draft-arriving");
      frame?.layer.remove();
    };
    const stop = () => {
      listeners.abort();
      clearFrame();
      for (const pending of frames) for (const tile of pending.arriving) tile.removeAttribute("data-draft-arriving");
      this.stopFlight = null;
    };
    const playNext = () => {
      if (signal.aborted) return;
      clearFrame();
      frame = frames.shift();
      if (!frame) {
        stop();
        return;
      }
      table.append(frame.layer);
      animations = frame.paths.map(({ piece, keyframes }) => piece.animate(keyframes,
        { duration: 310, easing: "cubic-bezier(.2, .65, .35, 1)", fill: "both" }));
      animations[0].onfinish = playNext;
    };

    for (const flight of frames) for (const tile of flight.arriving) tile.setAttribute("data-draft-arriving", "");
    this.stopFlight = stop;
    this.reducedMotion.addEventListener("change", stop, { signal });
    document.addEventListener("visibilitychange", stop, { signal });
    window.addEventListener("pagehide", stop, { signal });
    window.addEventListener("offline", stop, { signal });
    window.addEventListener("scroll", stop, { capture: true, passive: true, signal });
    window.addEventListener("resize", stop, { signal });
    window.visualViewport?.addEventListener("resize", stop, { signal });
    playNext();
  }

  render() {
    return null;
  }
}
