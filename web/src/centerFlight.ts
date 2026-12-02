export type TileBounds = Pick<DOMRect, "x" | "y" | "width" | "height">;

function crossesMarker(start: TileBounds, end: TileBounds, marker: TileBounds) {
  let enter = 0;
  let leave = 1;
  // Each edge moves linearly between keyframes. Find the interval in which
  // all four edges overlap the marker, even if the tile scales in flight.
  for (const [from, to] of [
    [start.x + start.width - marker.x, end.x + end.width - marker.x],
    [marker.x + marker.width - start.x, marker.x + marker.width - end.x],
    [start.y + start.height - marker.y, end.y + end.height - marker.y],
    [marker.y + marker.height - start.y, marker.y + marker.height - end.y],
  ]) {
    if (from <= 0 && to <= 0) return false;
    if (from <= 0) enter = Math.max(enter, -from / (to - from));
    if (to <= 0) leave = Math.min(leave, from / (from - to));
  }
  return enter < leave;
}

function distance(a: TileBounds, b: TileBounds) {
  return Math.hypot(b.x - a.x + (b.width - a.width) / 2, b.y - a.y + (b.height - a.height) / 2);
}

function position({ width, height }: TileBounds, x: number, y: number): TileBounds {
  return { x, y, width, height };
}

export function centerFlightBends(start: TileBounds, end: TileBounds, marker: TileBounds, viewport: Pick<TileBounds, "width" | "height">) {
  if (!crossesMarker(start, end, marker)) return [];

  const gap = 6;
  const lanes = [
    (tile: TileBounds) => position(tile, tile.x, marker.y + marker.height + gap),
    (tile: TileBounds) => position(tile, tile.x, marker.y - tile.height - gap),
    (tile: TileBounds) => position(tile, marker.x + marker.width + gap, tile.y),
    (tile: TileBounds) => position(tile, marker.x - tile.width - gap, tile.y),
  ];
  let shortest = Infinity;
  let best: { bounds: TileBounds; offset: number }[] = [];
  for (const lane of lanes) {
    const approach = lane(end);
    for (const bends of [[approach], [lane(start), approach]]) {
      if (bends.some(({ x, y, width, height }) => x < 0 || y < 0 || x + width > viewport.width || y + height > viewport.height)) continue;
      const points = [start, ...bends, end];
      const segments = points.slice(1);
      if (segments.some((point, index) => crossesMarker(points[index], point, marker))) continue;

      let length = 0;
      const distances = segments.map((point, index) => length += distance(points[index], point));
      if (length >= shortest) continue;
      shortest = length;
      best = bends.map((bounds, index) => ({ bounds, offset: distances[index] / length }));
    }
  }
  return best;
}
