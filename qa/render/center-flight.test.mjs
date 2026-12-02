import assert from 'node:assert/strict';
import test from 'node:test';
import { centerFlightBends } from '../../web/src/centerFlight.ts';

const tile = (x, y, size = 34) => ({ x, y, width: size, height: size });
const viewport = { width: 1440, height: 940 };
const intersects = (a, b) => a.x < b.x + b.width && a.x + a.width > b.x &&
  a.y < b.y + b.height && a.y + a.height > b.y;

function checkClearPath(start, end, marker, bounds = viewport) {
  const bends = centerFlightBends(start, end, marker, bounds);
  assert.ok(bends.length > 0);
  const points = [{ bounds: start, offset: 0 }, ...bends, { bounds: end, offset: 1 }];
  for (let i = 1; i < points.length; i++) {
    const from = points[i - 1];
    const to = points[i];
    assert.ok(to.offset > from.offset);
    for (let step = 0; step <= 100; step++) {
      const position = Object.fromEntries(Object.keys(start).map(key =>
        [key, from.bounds[key] + (to.bounds[key] - from.bounds[key]) * step / 100]));
      assert.equal(intersects(position, marker), false);
    }
  }
  for (const { bounds: point } of bends) {
    assert.ok(point.x >= 0 && point.y >= 0);
    assert.ok(point.x + point.width <= bounds.width && point.y + point.height <= bounds.height);
  }
  return bends;
}

test('the desktop blue leftover takes a clear approach into its slot beside the marker', () => {
  const marker = tile(866.73, 318.81);
  // DOMRect readings expose their coordinates on the prototype.
  const slot = Object.create(tile(910.23, 318.81));
  const bends = checkClearPath(tile(221.22, 369.47), slot, marker);
  assert.equal(bends.length, 1);
  assert.ok(bends[0].bounds.y >= marker.y + marker.height);
});

test('a nearby flight uses a visible lane while scaling between different tile sizes', () => {
  const tightViewport = { width: 230, height: 120 };
  const marker = tile(94, 15, 25);
  checkClearPath(tile(54, 14, 30), tile(126, 16, 24), marker, tightViewport);
});

test('an unobstructed flight needs no bends', () => {
  assert.deepEqual(centerFlightBends(tile(210, 330), tile(910, 370, 24), tile(860, 300), viewport), []);
});
