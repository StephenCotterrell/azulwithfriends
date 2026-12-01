import type { Color, Game, Tile } from "./api";

export type TileAddress =
  | { kind: "factory"; source: number; index: number }
  | { kind: "center"; color: Color }
  | { kind: "centerMarker" }
  | { kind: "pattern"; row: number; index: number }
  | { kind: "floor"; index: number }
  | { kind: "freeMarker" }
  | { kind: "discard" };

export type TileTransfer = { tile: Tile; from: TileAddress; to: TileAddress };

const floorSize = 7;

function sameTiles(expected: readonly Tile[], actual: readonly Tile[]) {
  return actual.length === expected.length && expected.every((tile, index) => tile === actual[index]);
}

export function planOpponentDraft(before: Game, after: Game, yourSeat: number): TileTransfer[] {
  const move = after.lastMove;
  if ((yourSeat !== 1 && yourSeat !== 2) || !move || move.seat !== 3 - yourSeat ||
      before.turn !== move.seat || after.turn !== yourSeat || before.finished || after.finished ||
      !before.matchId || before.matchId !== after.matchId || after.revision !== before.revision + 1 ||
      before.round !== after.round || (before.variant ?? 5) !== (after.variant ?? 5)) return [];

  const { source, color, row } = move;
  if (!before.legalMoves.some(legal => legal.source === source && legal.color === color && legal.row === row)) return [];

  const offer = source === 0 ? before.center : before.factories[source - 1];
  const otherColors = offer.filter(tile => tile !== color);
  if (offer.length <= otherColors.length || move.count !== offer.length - otherColors.length) return [];

  const expectedCenter = source === 0 ? otherColors : [...before.center, ...otherColors];
  const takesMarker = source === 0 && before.markerInCenter;
  if (after.markerInCenter !== (before.markerInCenter && !takesMarker) ||
      !sameTiles(expectedCenter, after.center) || before.factories.length !== after.factories.length ||
      !before.factories.every((tiles, index) => sameTiles(index + 1 === source ? [] : tiles, after.factories[index]))) return [];

  const prior = before.players[move.seat - 1];
  const board = after.players[move.seat - 1];
  const line = row > 0 ? prior.lines[row - 1] : undefined;
  const open = line ? row - line.count : 0;
  const placed = Math.min(open, move.count);
  if (line && (board.lines[row - 1].color !== color || board.lines[row - 1].count !== line.count + placed)) return [];

  // The marker claims a floor space before any spilled tiles. If the floor is
  // full it still awards first turn next round without adding a penalty.
  const floor = [...prior.floor];
  const transfers: TileTransfer[] = [];
  if (takesMarker) {
    const to: TileAddress = floor.length < floorSize ? { kind: "floor", index: floor.length } : { kind: "freeMarker" };
    transfers.push({ tile: "first", from: { kind: "centerMarker" }, to });
    if (to.kind === "floor") floor.push("first");
  }

  let drafted = 0;
  offer.forEach((tile, index) => {
    const from: TileAddress = source === 0 ? { kind: "center", color } : { kind: "factory", source, index };
    if (tile !== color) {
      if (source !== 0) transfers.push({ tile, from, to: { kind: "center", color: tile } });
      return;
    }

    let to: TileAddress;
    if (drafted < placed) {
      // The rendered line fills from right to left.
      to = { kind: "pattern", row, index: open - 1 - drafted };
    } else if (floor.length < floorSize) {
      to = { kind: "floor", index: floor.length };
      floor.push(tile);
    } else {
      to = { kind: "discard" };
    }
    transfers.push({ tile, from, to });
    drafted++;
  });

  return sameTiles(floor, board.floor) ? transfers : [];
}
