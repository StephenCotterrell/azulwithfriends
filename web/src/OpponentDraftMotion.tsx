import { Component, type RefObject } from "react";
import type { Game } from "./api";
import { centerFlightBends, type TileBounds } from "./centerFlight";
import { planOpponentDraft, type TileAddress, type TileTransfer } from "./opponentDraft";
import "./opponent-draft-motion.css";

type FlightSource = { transfer: TileTransfer; start: TileBounds; ceramic: HTMLElement };
type Props = {
  table: RefObject<HTMLDivElement | null>;
  game: Game;
  yourSeat: number;
  liveRoomUpdate: boolean;
  enabled: boolean;
};

function tileAt(table: HTMLElement, address: TileAddress) {
  const opponent = ".opponent-overview .compact";
  let selector: string;
  switch (address.kind) {
    case "factory": selector = `.supply [data-source="${address.source}"][data-draft-slot="${address.index}"] > .ceramic`; break;
    case "center": selector = `.supply [data-source="0"][data-color="${address.color}"] > .ceramic`; break;
    case "centerMarker": selector = ".supply .first-marker:not(.draft-sizer) > .ceramic"; break;
    case "pattern": selector = `${opponent} [data-draft-pattern="${address.row}"] > .ceramic:nth-child(${address.index + 2})`; break;
    case "floor": selector = `${opponent} [data-draft-floor="${address.index}"] > .ceramic`; break;
    case "freeMarker": selector = `${opponent} .board-header h2`; break;
    case "discard": selector = `${opponent} .floor li:last-child > .ceramic`; break;
  }
  return table.querySelector<HTMLElement>(selector);
}

function transform(start: TileBounds, end: TileBounds) {
  return `translate3d(${end.x}px, ${end.y}px, 0) scale(${end.width / start.width}, ${end.height / start.height})`;
}

export class OpponentDraftMotion extends Component<Props, object, FlightSource[] | null> {
  private reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)");
  private stopFlight: (() => void) | null = null;

  // Read source geometry from the currently painted board just before React
  // replaces it. The destination is measured after the same state commit.
  getSnapshotBeforeUpdate(previous: Props) {
    const { table, game, yourSeat, liveRoomUpdate, enabled } = this.props;
    const root = table.current;
    if (!root || !enabled || !previous.enabled || !liveRoomUpdate || document.hidden ||
        this.reducedMotion.matches || previous.yourSeat !== yourSeat || !HTMLElement.prototype.animate) return null;
    const transfers = planOpponentDraft(previous.game, game, yourSeat);
    if (!transfers.length) return null;

    const sources: FlightSource[] = [];
    for (const transfer of transfers) {
      const tile = tileAt(root, transfer.from);
      if (!tile?.classList.contains(transfer.tile)) return null;
      const start = tile.getBoundingClientRect();
      if (!start.width || !start.height) return null;
      sources.push({ transfer, start, ceramic: tile.cloneNode(true) as HTMLElement });
    }
    return sources;
  }

  componentDidUpdate(previous: Props, _state: object, sources: FlightSource[] | null) {
    const { table, game, enabled } = this.props;
    if (!enabled || game.revision !== previous.game.revision || game.matchId !== previous.game.matchId) this.stopFlight?.();
    if (sources && table.current) this.play(table.current, sources);
  }

  componentWillUnmount() {
    this.stopFlight?.();
  }

  private play(table: HTMLElement, sources: FlightSource[]) {
    const layer = document.createElement("div");
    layer.className = "opponent-draft-flight";
    layer.setAttribute("aria-hidden", "true");
    layer.inert = true;

    const marker = tileAt(table, { kind: "centerMarker" })?.getBoundingClientRect();
    const viewport = { width: document.documentElement.clientWidth, height: window.innerHeight };
    const paths = [];
    const arriving: HTMLElement[] = [];
    for (const { transfer, start, ceramic } of sources) {
      const target = tileAt(table, transfer.to);
      if (!target) return;
      const rect = target.getBoundingClientRect();
      if (!rect.width || !rect.height) return;

      let end: TileBounds = rect;
      const { kind } = transfer.to;
      const exits = kind === "discard" || kind === "freeMarker";
      if (kind === "freeMarker") {
        // A full floor still awards first turn. The marker travels to the
        // opponent's name and fades because no penalty slot receives it.
        const size = Math.min(rect.height, 24);
        end = { x: rect.x, y: rect.y, width: size, height: size };
      } else if (kind === "discard") {
        end = { x: rect.x + rect.width / 2, y: rect.y, width: rect.width, height: rect.height };
      } else if (kind !== "center") {
        arriving.push(target);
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

      const bends = kind === "center" && marker?.width && marker.height
        ? centerFlightBends(start, end, marker, viewport) : [];
      paths.push({ piece, keyframes: [
        { transform: transform(start, start), offset: 0 },
        ...bends.map(({ bounds, offset }) => ({ transform: transform(start, bounds), offset })),
        { transform: transform(start, end), opacity: exits ? 0 : 1, offset: 1 },
      ] });
    }

    // The new supply stays visible and available for an immediate reply.
    // Mask only the opponent's arriving tiles while their copies are in flight.
    for (const tile of arriving) tile.setAttribute("data-draft-arriving", "");
    table.append(layer);
    const animations = paths.map(({ piece, keyframes }) => piece.animate(keyframes,
      { duration: 310, easing: "cubic-bezier(.2, .65, .35, 1)", fill: "both" }));

    const listeners = new AbortController();
    const { signal } = listeners;
    const stop = () => {
      listeners.abort();
      for (const animation of animations) animation.cancel();
      for (const tile of arriving) tile.removeAttribute("data-draft-arriving");
      layer.remove();
      this.stopFlight = null;
    };
    this.stopFlight = stop;
    animations[0].onfinish = stop;
    this.reducedMotion.addEventListener("change", stop, { signal });
    document.addEventListener("visibilitychange", stop, { signal });
    window.addEventListener("scroll", stop, { capture: true, passive: true, signal });
    window.addEventListener("resize", stop, { signal });
    window.visualViewport?.addEventListener("resize", stop, { signal });
  }

  render() {
    return null;
  }
}
