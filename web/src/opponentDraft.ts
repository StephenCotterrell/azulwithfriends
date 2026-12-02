import type { Board, Color, HistoricalTable, Move, Tile } from "./api";

export type DraftPosition = HistoricalTable & { matchId?: string; revision: number; legalMoves?: readonly Move[] };

export type TileAddress =
  | { kind: "factory"; source: number; index: number }
  | { kind: "center"; color: Color }
  | { kind: "centerMarker" }
  | { kind: "pattern"; seat: number; row: number; index: number }
  | { kind: "floor"; seat: number; index: number }
  | { kind: "freeMarker"; seat: number }
  | { kind: "discard"; seat: number };

export type TileTransfer = { tile: Tile; from: TileAddress; to: TileAddress };

const floorSize = 7;

function sameItems<T>(expected: readonly T[], actual: readonly T[], equal: (a: T, b: T, index: number) => boolean = (a, b) => a === b) {
  return actual.length === expected.length && expected.every((item, index) => equal(item, actual[index], index));
}

function sameLine(a: Board["lines"][number], b: Board["lines"][number]) {
  return a.color === b.color && a.count === b.count;
}

function sameScoreAndWall(a: Board, b: Board) {
  return a.score === b.score && a.bonus.rows === b.bonus.rows && a.bonus.columns === b.bonus.columns &&
    a.bonus.colors === b.bonus.colors && sameItems(a.wall, b.wall, (row, nextRow) => sameItems(row, nextRow));
}

export function planOpponentDraft(before: DraftPosition, after: DraftPosition, yourSeat: number): TileTransfer[] {
  if ((yourSeat !== 1 && yourSeat !== 2) || after.lastMove?.seat !== 3 - yourSeat) return [];
  return planDraft(before, after);
}

export function planDraft(before: DraftPosition, after: DraftPosition): TileTransfer[] {
  const move = after.lastMove;
  if (!move || (move.seat !== 1 && move.seat !== 2) ||
      before.turn !== move.seat || after.turn !== 3 - move.seat || before.finished || after.finished ||
      !before.matchId || before.matchId !== after.matchId || after.revision !== before.revision + 1 ||
      before.round !== after.round || (before.variant ?? 5) !== (after.variant ?? 5)) return [];
  // History can show a round's last draft just before scoring and refill.
  if (!after.center.length && after.factories.every(tiles => !tiles.length)) return [];

  const { source, color, row, seat } = move;
  if (!Number.isInteger(source) || source < 0 || source > before.factories.length ||
      !Number.isInteger(row) || row < 0 || (before.legalMoves &&
      !before.legalMoves.some(legal => legal.source === source && legal.color === color && legal.row === row))) return [];

  const offer = source === 0 ? before.center : before.factories[source - 1];
  const otherColors = offer.filter(tile => tile !== color);
  if (offer.length <= otherColors.length || move.count !== offer.length - otherColors.length) return [];

  const expectedCenter = source === 0 ? otherColors : [...before.center, ...otherColors];
  const takesMarker = source === 0 && before.markerInCenter;
  if (after.markerInCenter !== (before.markerInCenter && !takesMarker) ||
      !sameItems(expectedCenter, after.center) ||
      !sameItems(before.factories, after.factories, (tiles, nextTiles, index) => sameItems(index + 1 === source ? [] : tiles, nextTiles))) return [];

  const prior = before.players[seat - 1];
  const board = after.players[seat - 1];
  const other = before.players[after.turn - 1];
  const nextOther = after.players[after.turn - 1];
  if (!prior || !board || !other || !nextOther || !sameScoreAndWall(prior, board) ||
      !sameScoreAndWall(other, nextOther) || !sameItems(other.lines, nextOther.lines, sameLine) ||
      !sameItems(other.floor, nextOther.floor)) return [];
  const line = row > 0 ? prior.lines[row - 1] : undefined;
  if (row > 0 && (!line || line.count >= row || (line.count > 0 && line.color !== color))) return [];
  const open = line ? row - line.count : 0;
  const placed = Math.min(open, move.count);
  if (!sameItems(prior.lines, board.lines, (prev, next, index) => index + 1 === row ?
    next.color === color && next.count === prev.count + placed : sameLine(prev, next))) return [];

  // The marker claims a floor space before any spilled tiles. If the floor is
  // full it still awards first turn next round without adding a penalty.
  const floor = [...prior.floor];
  const transfers: TileTransfer[] = [];
  if (takesMarker) {
    const to: TileAddress = floor.length < floorSize ? { kind: "floor", seat, index: floor.length } : { kind: "freeMarker", seat };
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
      to = { kind: "pattern", seat, row, index: open - 1 - drafted };
    } else if (floor.length < floorSize) {
      to = { kind: "floor", seat, index: floor.length };
      floor.push(tile);
    } else {
      to = { kind: "discard", seat };
    }
    transfers.push({ tile, from, to });
    drafted++;
  });

  return sameItems(floor, board.floor) ? transfers : [];
}
