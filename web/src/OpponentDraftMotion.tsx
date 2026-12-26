import { Component, type RefObject } from "react";
import type { DraftMotion, Game, RecordedPosition } from "./api";
import { centerFlightBends, type TileBounds } from "./centerFlight";
import { planDraft, planOpponentDraft, type DraftPosition, type TileAddress, type TileTransfer } from "./opponentDraft";
import "./opponent-draft-motion.css";

type DraftPlan = { seat: number; revision: number; restingCenter: DraftPosition["center"]; transfers: TileTransfer[] };
type FlightSource = { transfer: TileTransfer; start: TileBounds; ceramic: HTMLElement };
type CapturedDraft = { first: DraftPlan; sources: FlightSource[]; reply: DraftPlan | null; scrollX: number; scrollY: number };
type FlightFrame = {
  layer: HTMLDivElement;
  paths: { piece: HTMLSpanElement; keyframes: Keyframe[] }[];
  arriving: HTMLElement[];
  endDelay?: number;
  centerMasks: HTMLElement[];
  priorCounts: { group: HTMLElement; badge: HTMLElement }[];
};
type Props = {
  table: RefObject<HTMLDivElement | null>;
  game: Game;
  yourSeat: number;
  liveRoomUpdate: boolean;
  acceptedDraft?: DraftMotion;
  opening?: RecordedPosition;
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
    const ceramic = tile.cloneNode(true) as HTMLElement;
    ceramic.removeAttribute("data-draft-arriving");
    sources.push({ transfer, start, ceramic });
  }
  return sources;
}

function step(before: DraftPosition, after: DraftPosition, transfers: TileTransfer[]): DraftPlan | null {
  const move = after.lastMove;
  if (!move || !transfers.length) return null;
  const restingCenter = move.source === 0 ? before.center.filter(color => color !== move.color) : before.center;
  return { seat: move.seat, revision: after.revision, restingCenter, transfers };
}

function transform(start: TileBounds, end: TileBounds) {
  return `translate3d(${end.x}px, ${end.y}px, 0) scale(${end.width / start.width}, ${end.height / start.height})`;
}

function holdAt(layer: HTMLElement, copy: HTMLElement, bounds: TileBounds, kind: string) {
  copy.dataset.draftResting = kind;
  Object.assign(copy.style, { left: `${bounds.x}px`, top: `${bounds.y}px`, width: `${bounds.width}px`, height: `${bounds.height}px` });
  layer.prepend(copy);
}

// Buttons and accessible labels always describe the playable final supply.
// Change only the painted ceramic and badge until this draft lands.
function prepareCenter(frame: FlightFrame, plan: DraftPlan, supply: HTMLElement, live: HTMLElement, game: Game) {
  for (const color of new Set([...plan.restingCenter, ...game.center])) {
    const resting = plan.restingCenter.filter(tile => tile === color).length;
    if (resting === game.center.filter(tile => tile === color).length) continue;
    const selector = `[data-source="0"][data-color="${color}"]`;
    const button = live.querySelector<HTMLElement>(selector);
    const group = button ?? supply.querySelector<HTMLElement>(selector);
    const ceramic = group?.querySelector<HTMLElement>(".ceramic");
    if (!group || !ceramic) return false;
    const count = group.querySelector<HTMLElement>(".tile-quantity");
    if (button) {
      if (!resting) frame.centerMasks.push(ceramic);
      if (count) frame.centerMasks.push(count);
    } else {
      // The queued bot draft takes this group. Keep any earlier tiles in place.
      holdAt(frame.layer, ceramic.cloneNode(true) as HTMLElement, ceramic.getBoundingClientRect(), "center");
    }
    if (resting > 1) {
      const badge = document.createElement("span");
      badge.className = "tile-quantity";
      badge.setAttribute("aria-hidden", "true");
      badge.textContent = `×${resting}`;
      if (button) frame.priorCounts.push({ group, badge });
      else if (count) holdAt(frame.layer, badge, count.getBoundingClientRect(), "count");
    }
  }
  return true;
}

function prepareFrame(table: HTMLElement, supply: HTMLElement, live: HTMLElement, plan: DraftPlan, sources: FlightSource[], game: Game): FlightFrame | null {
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
  const centerSlots = new Map<HTMLElement, DOMRect>();
  for (const { transfer, start, ceramic } of sources) {
    const target = (transfer.to.kind === "center" && tileAt(table, live, transfer.to)) || tileAt(table, supply, transfer.to);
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
      if (transfer.to.kind === "center") {
        if (!plan.restingCenter.includes(transfer.to.color)) centerSlots.set(target, rect);
      } else {
        arriving.push(target);
      }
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
  const frame: FlightFrame = { layer, paths, arriving, centerMasks: [], priorCounts: [] };
  if (!prepareCenter(frame, plan, supply, live, game)) return null;
  if (!centerSlots.size) return frame;
  // A bot can take a newly arrived group before it ever has a live button.
  // Use its measured landing space, which compact layouts may already reuse.
  const occupied = supply === live ? [] : Array.from(live.querySelectorAll<HTMLElement>(
    '.center-groups :is(button[data-source="0"], .first-marker:not(.draft-sizer)) > .ceramic'
  )).filter(tile => !frame.centerMasks.includes(tile)).map(tile => tile.getBoundingClientRect());
  for (const [target, rect] of centerSlots) {
    if (!live.contains(target) && occupied.some(tile =>
      rect.left < tile.right && tile.left < rect.right && rect.top < tile.bottom && tile.top < rect.bottom
    )) continue;
    const slot = document.createElement("span");
    slot.className = "ceramic blank";
    holdAt(layer, slot, rect, "centerSlot");
  }
  return frame;
}

export class OpponentDraftMotion extends Component<Props, object, CapturedDraft | null> {
  private reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)");
  private pending: CapturedDraft | "opening" | null = null;
  private stopFlight: (() => void) | null = null;

  private canPlay() {
    return this.props.enabled && !document.hidden && !this.reducedMotion.matches && typeof HTMLElement.prototype.animate === "function";
  }

  // Capture current tile geometry before React commits the authoritative board.
  getSnapshotBeforeUpdate(previous: Props): CapturedDraft | null {
    const { table, game, yourSeat, liveRoomUpdate, acceptedDraft } = this.props;
    const root = table.current;
    if (!root || !this.canPlay() || !previous.enabled || previous.yourSeat !== yourSeat || previous.game.revision === game.revision) return null;

    let first: DraftPlan | null;
    let reply: DraftPlan | null = null;
    if (acceptedDraft) {
      if (previous.game.turn !== yourSeat || acceptedDraft.fromRevision !== previous.game.revision ||
          acceptedDraft.intermediate.length > 1) return null;
      const intermediate = acceptedDraft.intermediate[0];
      const afterFirst = intermediate ?? game;
      first = step(previous.game, afterFirst, planDraft(previous.game, afterFirst));
      if (intermediate) {
        reply = step(intermediate, game, planDraft(intermediate, game));
        if (!reply) return null;
      }
    } else {
      if (!liveRoomUpdate) return null;
      first = step(previous.game, game, planOpponentDraft(previous.game, game, yourSeat));
    }
    const supply = root.querySelector<HTMLElement>(liveSupply);
    if (!first || !supply) return null;
    const sources = captureSources(root, supply, first);
    return sources ? { first, sources, reply, scrollX: window.scrollX, scrollY: window.scrollY } : null;
  }

  componentDidMount() {
    if (this.props.opening) this.pending = "opening";
  }

  componentDidUpdate(previous: Props, _state: object, captured: CapturedDraft | null) {
    const { game, enabled } = this.props;
    if (!enabled || game.revision !== previous.game.revision || game.matchId !== previous.game.matchId) this.stopFlight?.();
    this.pending = captured ?? (this.props.opening && game.matchId !== previous.game.matchId ? "opening" : null);
  }

  componentWillUnmount() {
    this.stopFlight?.();
  }

  // Called by the table after its focus and scroll layout effects and before paint.
  playAfterLayout() {
    const pending = this.pending;
    this.pending = null;
    const { opening, game } = this.props;
    const table = this.props.table.current;
    if (!pending || !table || !this.canPlay()) return;
    const live = table.querySelector<HTMLElement>(liveSupply);
    if (!live) return;
    const staged = table.querySelector<HTMLElement>("[data-draft-stage]");
    if (staged) {
      const { x, y, width } = live.getBoundingClientRect();
      Object.assign(staged.style, { left: `${x}px`, top: `${y}px`, width: `${width}px` });
    }
    if (pending !== "opening") {
      const dx = pending.scrollX - window.scrollX;
      const dy = pending.scrollY - window.scrollY;
      if (dx || dy) for (const source of pending.sources) {
        const { x, y, width, height } = source.start;
        source.start = { x: x + dx, y: y + dy, width, height };
      }
      this.play(table, live, staged, pending.first, pending.sources, pending.reply, Boolean(dx || dy));
    } else if (opening && staged) {
      const first = step(opening, game, planOpponentDraft(opening, game, this.props.yourSeat));
      const sources = first && captureSources(table, staged, first);
      if (first && sources) this.play(table, live, null, first, sources, null);
    }
  }

  private play(table: HTMLElement, supply: HTMLElement, staged: HTMLElement | null, first: DraftPlan, sources: FlightSource[], reply: DraftPlan | null, focusScrolled = false) {
    if (reply && !staged) return;
    const { game } = this.props;
    const firstFrame = prepareFrame(table, staged ?? supply, supply, first, sources, game);
    if (!firstFrame) return;
    const frames = [firstFrame];
    if (reply && staged) {
      const replySources = captureSources(table, staged, reply);
      if (!replySources) return;
      const replyFrame = prepareFrame(table, supply, supply, reply, replySources, game);
      if (!replyFrame) return;
      for (const { transfer, start, ceramic } of replySources) {
        if (transfer.from.kind !== "center") {
          holdAt(firstFrame.layer, ceramic.cloneNode(true) as HTMLElement, start, transfer.from.kind);
        }
      }
      // Hold only when the bot takes a group this draft just fed. The
      // completed first frame keeps the landed tile painted during the pause.
      const botTakesNewArrival = sources.some(({ transfer: own }) =>
        replySources.some(({ transfer: bot }) =>
          own.to.kind === "center" && bot.from.kind === "center" && own.to.color === bot.from.color));
      if (botTakesNewArrival) firstFrame.endDelay = 70;
      frames.push(replyFrame);
    }
    this.playFrames(table, frames, focusScrolled);
  }

  private playFrames(table: HTMLElement, frames: FlightFrame[], focusScrolled: boolean) {
    const listeners = new AbortController();
    const { signal } = listeners;
    let frame: FlightFrame | undefined;
    let animations: Animation[] = [];
    const clearFrame = () => {
      for (const animation of animations) {
        animation.cancel();
      }
      for (const tile of frame?.arriving ?? []) tile.removeAttribute("data-draft-arriving");
      for (const tile of frame?.centerMasks ?? []) tile.removeAttribute("data-draft-arriving");
      for (const { badge } of frame?.priorCounts ?? []) badge.remove();
      frame?.layer.remove();
    };
    const stop = () => {
      if (signal.aborted) return;
      listeners.abort();
      clearFrame();
      for (const pending of frames) for (const tile of pending.arriving) tile.removeAttribute("data-draft-arriving");
      this.stopFlight = null;
    };
    const playNext = (startTime?: number) => {
      if (signal.aborted) return;
      clearFrame();
      frame = frames.shift();
      if (!frame) {
        stop();
        return;
      }
      for (const tile of frame.centerMasks) tile.setAttribute("data-draft-arriving", "");
      for (const { group, badge } of frame.priorCounts) group.append(badge);
      table.append(frame.layer);
      try {
        const duration = 310;
        const endDelay = frame.endDelay ?? 0;
        // Cubic smoothstep, with progress 3t² − 2t³.
        animations = frame.paths.map(({ piece, keyframes }) => piece.animate(keyframes,
          { duration, endDelay, easing: "cubic-bezier(0.3333333333, 0, 0.6666666667, 1)", fill: "both" }));
        if (startTime !== undefined) for (const animation of animations) animation.startTime = startTime;
        const lead = animations[0];
        void lead.finished.then(() => {
          playNext(typeof lead.startTime === "number" ? lead.startTime + duration + endDelay : undefined);
        }, stop);
      } catch {
        stop();
      }
    };

    for (const flight of frames) for (const tile of flight.arriving) tile.setAttribute("data-draft-arriving", "");
    this.stopFlight = stop;
    this.reducedMotion.addEventListener("change", stop, { signal });
    document.addEventListener("visibilitychange", stop, { signal });
    window.addEventListener("pagehide", stop, { signal });
    window.addEventListener("offline", stop, { signal });
    let { scrollX, scrollY } = window;
    let canSettle = focusScrolled;
    if (focusScrolled) {
      const onInput = () => { canSettle = false; };
      for (const type of ["wheel", "touchmove", "pointerdown", "keydown"]) {
        window.addEventListener(type, onInput, { capture: true, passive: true, signal });
      }
    }
    window.addEventListener("scroll", event => {
      if (event.target !== document) return stop();
      const dx = scrollX - window.scrollX;
      const dy = scrollY - window.scrollY;
      if (!dx && !dy) return;
      // Firefox can settle a focus scroll by one CSS pixel on the next paint.
      // Move both decorative layers with the board. Further scrolling cancels.
      if (!canSettle || Math.abs(dx) > 1 || Math.abs(dy) > 1) return stop();
      canSettle = false;
      scrollX = window.scrollX;
      scrollY = window.scrollY;
      for (const part of [frame, ...frames]) {
        if (part) part.layer.style.translate = `${dx}px ${dy}px`;
      }
    }, { capture: true, passive: true, signal });
    window.addEventListener("resize", stop, { signal });
    const visualViewport = window.visualViewport;
    if (visualViewport) {
      const { offsetLeft, offsetTop } = visualViewport;
      // Ignore notifications that only mirror document scroll, including the
      // focus-settle event above. An independent visual viewport pan invalidates
      // the flight's captured coordinates even if layout scroll is unchanged.
      if (navigator.maxTouchPoints > 0) {
        visualViewport.addEventListener("scroll", () => {
          if (visualViewport.offsetLeft !== offsetLeft || visualViewport.offsetTop !== offsetTop) stop();
        }, { passive: true, signal });
      }
      visualViewport.addEventListener("resize", stop, { signal });
    }
    playNext();
  }

  render() {
    return null;
  }
}
